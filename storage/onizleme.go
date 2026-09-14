// "Bu kural neleri kapatacak" onizlemesi ("patlama yaricapi").
//
// NEDEN GEREKLI: "benzeri" (marka kelimesi) modu genis kapsamli olabilir
// -- kullanici kaydetmeden ONCE ne kapanacagini gormeli, ozellikle kisa/
// riskli tokenlar icin ("mail" gibi). SALT OKUNUR: hicbir aksiyon
// UYGULAMAZ, yalniz GECMIS 7 GUNUN kayitlarindan bir tahmin doner.
//
// GERCEK DNS KARAR MANTIGIYLA TUTARLI OLMASI SART: onizleme "bunlari
// kapatacak" deyip gercek kural FARKLI seyleri kapatirsa (ozellikle
// bilinen marka kisayolu, bkz. dnsfilter/setup.go Grup 3.6) kullanici
// yanlis bilgiyle karar verir. Bu yuzden ayni domainmatch.PSL kimlik
// etiketi mantigi burada da kullaniliyor.
package storage

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
)

// onizlemePsl, "benzeri" onizlemesi icin PAKET DUZEYINDE TEK PSL ornegi
// -- dnsfilter/filter.go'daki pslOrnegi ile AYNI gerekce: statik veri,
// her cagrida yeniden ayristirmaya gerek yok.
var onizlemePsl = domainmatch.YeniPSL()

// patlamaYaricapiAdaySinir, OlasiEslesmeler'in OpenObserve'den cektigi
// aday qname sayisinin ust siniri. SQL tarafinda yalniz KABA bir LIKE
// filtresi var; genis tutuluyor ama sinirsiz degil -- COK genel bir
// token binlerce farkli qname dondurebilir, hepsini cekmek paneli
// yavaslatirdi.
const patlamaYaricapiAdaySinir = 500

// patlamaYaricapiGosterimSinir, KESIN eslesenlerin panelde GOSTERILECEK
// azami satir sayisi.
const patlamaYaricapiGosterimSinir = 20

// OlasiEslesmelerSonucu, bir "benzeri"/"tam"/"alt_alan_adlari" kuralinin
// SON 7 GUNDE hangi sorgulari etkileyecegine dair tahmin.
type OlasiEslesmelerSonucu struct {
	// Eslesenler, en cok sorulandan aza, gosterim sinirina (20) kadar.
	Eslesenler []DomainCount `json:"eslesenler"`

	// FarkliAlanAdi, KESILMEDEN ONCEKI benzersiz eslesen alan adi sayisi.
	FarkliAlanAdi int `json:"farkli_alan_adi"`

	// ToplamSorgu, KESILMEDEN ONCEKI toplam sorgu adedi (eslesen tum
	// alan adlari icin).
	ToplamSorgu int64 `json:"toplam_sorgu"`

	// AdayHavuzuTasti, OpenObserve'den cekilen aday qname sayisi
	// (patlamaYaricapiAdaySinir) DOLDUYSA true -- boyle bir durumda
	// FarkliAlanAdi/ToplamSorgu GERCEK degerden DUSUK olabilir, panel
	// bunu "en az" diye gostermeli.
	AdayHavuzuTasti bool `json:"aday_havuzu_tasti"`
}

// OlasiEslesmeler, bir kural KAYDEDILMEDEN ONCE onun tahmini etkisini
// hesaplar. hedef bosBOSsa (henuz yazilmamis form) bos sonuc doner,
// hata degil -- panel her tus vurusunda cagirabilmeli.
func (s *Store) OlasiEslesmeler(hedef, esleme string) (OlasiEslesmelerSonucu, error) {
	if hedef == "" {
		return OlasiEslesmelerSonucu{}, nil
	}

	b := s.bag()
	if b.o2 == nil {
		return OlasiEslesmelerSonucu{}, ErrObserveYok
	}

	// "benzeri" + BILINEN SERVIS icin gercek enforcement (Grup 3.6)
	// alt dize aramasini HIC KULLANMAZ -- servisin KENDI alan adlarini
	// kullanir. Onizleme TUTARLI kalmasi icin ayni kisayolu uyguluyor.
	var bilinenServisAlanlari []string
	if esleme == "benzeri" {
		girdiler, _, err := s.KategoriGirdileri(0, 0)
		if err != nil {
			return OlasiEslesmelerSonucu{}, fmt.Errorf("siniflandirmalar okunamadi: %w", err)
		}
		for _, g := range girdiler {
			if g.ServisID == hedef {
				bilinenServisAlanlari = append(bilinenServisAlanlari, g.Domain)
			}
		}
	}

	// gizli listesi BILEREK gecirilmiyor: bu uc tamamen yonetici-gerekir
	// (bkz. controlpanel/setup.go), yonetici gizlenen cihazlar dahil TUM
	// gecmisi gorebilmeli -- aksi halde onizleme "gercek kararla tutarli"
	// olma sozunu (bkz. paket yorumu) yanlis (dusuk) bir sayimla bozardi.
	simdi := time.Now()
	sonuc, err := b.o2.Ara(patlamaYaricapiSorgusu(hedef, nil), simdi.Add(-7*24*time.Hour), simdi,
		patlamaYaricapiAdaySinir, 0)
	if err != nil {
		return OlasiEslesmelerSonucu{}, fmt.Errorf("aday sorgu: %w", err)
	}

	var eslesenler []DomainCount
	var toplamAdet int64
	for _, h := range sonuc.Hits {
		qname := strings.TrimSuffix(strings.ToLower(metin(h["qname"])), ".")
		if !patlamaEslesiyorMu(qname, hedef, esleme, bilinenServisAlanlari) {
			continue
		}
		adet := int64(sayi(h["adet"]))
		eslesenler = append(eslesenler, DomainCount{Domain: qname, Count: adet})
		toplamAdet += adet
	}

	sort.Slice(eslesenler, func(i, j int) bool { return eslesenler[i].Count > eslesenler[j].Count })

	out := OlasiEslesmelerSonucu{
		FarkliAlanAdi:   len(eslesenler),
		ToplamSorgu:     toplamAdet,
		AdayHavuzuTasti: len(sonuc.Hits) >= patlamaYaricapiAdaySinir,
	}
	if len(eslesenler) > patlamaYaricapiGosterimSinir {
		eslesenler = eslesenler[:patlamaYaricapiGosterimSinir]
	}
	out.Eslesenler = eslesenler
	return out, nil
}

// patlamaEslesiyorMu, TEK bir aday qname'in verilen esleme moduyla
// gercekten eslesip eslesmeyecegini soyler -- dnsfilter/filter.go'nun
// cozumleKapsamda'siyla AYNI karar mantigi (bkz. paket yorumu VE
// dnsfilter/filter.go'daki ONCELIK SOZLESMESI, esleme modu bolumu).
func patlamaEslesiyorMu(qname, hedef, esleme string, bilinenServisAlanlari []string) bool {
	switch esleme {
	case "tam":
		return qname == hedef
	case "benzeri":
		// BILINEN SERVIS ALANLARI (varsa) ARTIK EK bir eslesme yolu,
		// YERINE GECEN degil -- enforcement (dnsfilter/setup.go) ile
		// AYNI hata bir zamanlar burada da vardi: token "bilinen" hale
		// gelince onizleme SADECE servisin kendi alanlarina bakiyor,
		// alt dize aramasini (asagidaki KimlikEtiketi kontrolu) hic
		// DENEMIYORDU -- gercek kural daha genis kapsarken onizleme
		// dar gosteriyordu.
		for _, alan := range bilinenServisAlanlari {
			if qname == alan || strings.HasSuffix(qname, "."+alan) {
				return true
			}
		}
		if len(hedef) < domainmatch.AsgariMarkaTokenUzunlugu {
			return false
		}
		etiket := onizlemePsl.KimlikEtiketi(qname)
		return etiket != "" && strings.Contains(etiket, hedef)
	default: // "alt_alan_adlari" ("tumu")
		return qname == hedef || strings.HasSuffix(qname, "."+hedef)
	}
}

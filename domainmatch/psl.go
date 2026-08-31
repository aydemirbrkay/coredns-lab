// Public Suffix List (PSL) destekli KIMLIK ETIKETI cikarma.
//
// NEDEN GEREKLI: "benzeri" (marka kelimesi) modunda bir sorgunun TUMUNDE
// alt dize aramak fazla genis olurdu -- "mail.google.com" sorgusunda
// "mail" markasini ararsak yanlislikla eslesir. Aranacak metni sorgunun
// TAMAMI degil, KAYITLI ALAN etiketine (public suffix'in hemen solundaki
// etiket, "google.com" icin "google") daraltmak bu sinifi tamamen
// ortadan kaldirir.
//
// NEDEN golang.org/x/net/publicsuffix DEGIL: o paket dogru ama DNS
// yolunda kullanilamaz -- PublicSuffix() cagri basina bellek ayirir
// (olculdu: ~290ns, 1 ayirma). Saniyede yuz binlerce sorguda bu, GC
// baskisi ve projenin "DNS yolunda sifir ayirma" altin kuraliyla
// celisir. Bu dosya AYNI veriyi (public_suffix_list.dat, resmi
// publicsuffix.org kaynagindan) domainmatch.Trie'nin string-indeks
// yurume teknigiyle SIFIR AYIRMALI okuyor.
//
// LISANS NOTU: public_suffix_list.dat, Mozilla Public License 2.0
// altinda publicsuffix.org'dan (https://publicsuffix.org/list/) oldugu
// gibi alinmistir. MPL zayif "dosya duzeyinde" copyleft'tir -- yalnizca
// BU DOSYANIN kendisi degistirilip dagitilirsa kaynagin acilmasini
// ister, cevresindeki kodu ETKILEMEZ (storage/katalog.go'daki GPL
// notuyla KARISTIRILMAMALI, o farkli ve daha kisitlayici bir lisans).
package domainmatch

import (
	_ "embed"
	"strings"
)

//go:embed public_suffix_list.dat
var pslVerisi string

// pslDugum, PSL agacinin tek dugumu. Etiketler trie.go ile AYNI yontemle
// (sagdan sola) yerlestirilir ama genel Trie[T]'nin ifade edemedigi UC
// kural tipini tasir:
//
//	sonek   : "com" gibi DUZ bir kural -- bu dugum bir public suffix siniridir
//	joker   : "*.ck" gibi bir kural -- bu dugumun ALTINDAKI HER TEK etiket
//	          de (baska bir yerde ayrica listelenmemis olsa bile) bir
//	          sinir sayilir
//	istisna : "!www.ck" gibi bir kural -- ustteki jokeri BU TEK dal icin
//	          EZER; sinir jokerin KENDI derinliginde (bir etiket yukarida) kalir
type pslDugum struct {
	cocuklar map[string]*pslDugum
	sonek    bool
	joker    bool
	istisna  bool
}

// PSL, Public Suffix List'in bellek ici agac hali.
//
// ES ZAMANLILIK: domainmatch.Trie ile AYNI sozlesme -- insa edildikten
// sonra SALT OKUNUR, KimlikEtiketi kilitsiz ve es zamanli guvenlidir.
// nil alici guvenli: dnsfilter kurallari yuklemeden once sorgu alabilir.
type PSL struct {
	kok pslDugum
}

// YeniPSL, gomulu public_suffix_list.dat dosyasini ayristirip agaci
// kurar. Kurulum SIRASINDA bellek ayirmasi serbesttir (Trie.Ekle ile
// ayni asimetri) -- yalnizca sonraki KimlikEtiketi cagrilari sifir
// ayirmali olmak zorunda.
func YeniPSL() *PSL {
	p := &PSL{}
	for _, satir := range strings.Split(pslVerisi, "\n") {
		satir = strings.TrimSpace(satir)
		if satir == "" || strings.HasPrefix(satir, "//") {
			continue
		}
		pslKuralEkle(&p.kok, strings.ToLower(satir))
	}
	return p
}

// pslKuralEkle, TEK bir PSL kural satirini agaca yerlestirir.
func pslKuralEkle(kok *pslDugum, satir string) {
	joker := false
	istisna := false
	switch {
	case strings.HasPrefix(satir, "*."):
		joker = true
		satir = satir[2:]
	case strings.HasPrefix(satir, "!"):
		istisna = true
		satir = satir[1:]
	}
	if satir == "" {
		return
	}

	etiketler := strings.Split(satir, ".")
	d := kok
	for i := len(etiketler) - 1; i >= 0; i-- {
		if etiketler[i] == "" {
			return // bozuk satir ("a..b" gibi), sessizce atla
		}
		if d.cocuklar == nil {
			d.cocuklar = make(map[string]*pslDugum, 1)
		}
		sonraki := d.cocuklar[etiketler[i]]
		if sonraki == nil {
			sonraki = &pslDugum{}
			d.cocuklar[etiketler[i]] = sonraki
		}
		d = sonraki
	}
	switch {
	case joker:
		d.joker = true
	case istisna:
		d.istisna = true
	default:
		d.sonek = true
	}
}

// azamiTakipEdilenEtiket, sinir arama sirasinda kayit tutulan azami
// etiket derinligi. Gercek alan adlari nadiren 6-7 etiketi asar; bu
// sinir yalnizca sabit boyutlu (yigin uzerinde, ayirmasiz) bir dizi
// icin ust sinir, gercek bir kisitlama degil -- asilirsa PSL eslesmesi
// o noktada durur ve o ana kadarki en derin sinir kullanilir.
const azamiTakipEdilenEtiket = 16

// KimlikEtiketi, bir DNS sorgusunun KAYITLI ALAN etiketini doner: public
// suffix sinirinin HEMEN SOLUNDAKI etiket ("cdn.instagram.com" ->
// "instagram", "video-edge.twitch.qql" -> "twitch"). Hedefin TAMAMI bir
// public suffix'se ("com", "co.uk", joker genisleyip tum alani
// kapladiysa) BOS doner -- kimlik yok demektir.
//
// SIFIR BELLEK AYIRIR: domainmatch.Trie.Bul ile AYNI teknik -- dilim
// uretmek yerine metinde bayt indeksiyle sagdan sola yuruyor.
func (p *PSL) KimlikEtiketi(qname string) string {
	if p == nil {
		return ""
	}
	ad := strings.ToLower(strings.TrimSpace(qname))
	ad = strings.TrimSuffix(ad, ".")
	if ad == "" {
		return ""
	}

	// sinirlar[k-1], TAM OLARAK k etiket tuketildikten SONRAKI "son"
	// degeri (bkz. asagidaki dongu) -- kesin derinlik belli olunca o
	// noktadan kimlik etiketini KAZMADAN kesebilmek icin.
	var sinirlar [azamiTakipEdilenEtiket]int

	node := &p.kok
	kesin := -1 // -1 = henuz belirlenmedi
	son := len(ad)
	depth := 0

	for son > 0 && depth < azamiTakipEdilenEtiket {
		bas := strings.LastIndexByte(ad[:son], '.') + 1
		etiket := ad[bas:son]
		if etiket == "" {
			son = bas - 1
			continue
		}
		if node.cocuklar == nil {
			break
		}
		cocuk := node.cocuklar[etiket]
		if cocuk == nil {
			break
		}
		node = cocuk
		depth++
		sinirlar[depth-1] = bas - 1

		if node.istisna {
			kesin = depth - 1
			break
		}
		if node.sonek {
			kesin = depth
		}
		if node.joker && bas-1 > 0 {
			sonrakiBas := strings.LastIndexByte(ad[:bas-1], '.') + 1
			sonrakiEtiket := ad[sonrakiBas : bas-1]
			sonrakiIstisna := false
			if node.cocuklar != nil {
				if sc := node.cocuklar[sonrakiEtiket]; sc != nil && sc.istisna {
					sonrakiIstisna = true
				}
			}
			if !sonrakiIstisna {
				kesin = depth + 1
				if depth < azamiTakipEdilenEtiket {
					sinirlar[depth] = sonrakiBas - 1
				}
			}
		}
		son = bas - 1
	}

	if depth == 0 {
		// Kok'un ilk cocugu bile eslesmedi: hicbir PSL kurali bu alan
		// adiyla ILGILI degil. PSL'in kendi "ortaya cikan kural"
		// (prevailing rule) varsayilani: en sagdaki TEK etiket suffix
		// sayilir.
		sonEtiketBas := strings.LastIndexByte(ad, '.') + 1
		if sonEtiketBas == 0 {
			return "" // ad zaten tek etiket, kimlik yok
		}
		sinirPos := sonEtiketBas - 1
		basKimlik := strings.LastIndexByte(ad[:sinirPos], '.') + 1
		return ad[basKimlik:sinirPos]
	}
	if kesin < 0 {
		kesin = 1
	}
	if kesin > depth+1 || kesin < 1 {
		// Guvenlik agi: azamiTakipEdilenEtiket sinirina carpip yeterli
		// kayit tutulamamis olabilir. Boyle bir alan adi zaten gercekci
		// degil (16'dan fazla etiket); kimlik aramayi vazgec.
		return ""
	}

	sinirPos := sinirlar[kesin-1]
	if sinirPos <= 0 {
		return "" // sinir ad'in en basinda -- kimlik icin etiket kalmadi
	}
	basKimlik := strings.LastIndexByte(ad[:sinirPos], '.') + 1
	return ad[basKimlik:sinirPos]
}

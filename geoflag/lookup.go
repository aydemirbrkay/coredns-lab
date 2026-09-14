package geoflag

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
)

// --------------------------------------------------------------------
// guncelle.go
// --------------------------------------------------------------------

// mmdbAzamiBoyut, arsivden cikarilacak .mmdb icin ust sinir.
//
// Neden gerekli: tar girisinin bildirdigi boyuta guvenip sinirsiz okumak,
// bozuk ya da kotu niyetli bir arsivin bellegi tuketmesine izin verirdi
// (zip bombasi). GeoLite2-Country bugun ~9 MB; 128 MB fazlasiyla genis bir
// tavan ama sinirsiz DEGIL.
const mmdbAzamiBoyut = 128 << 20

// mmdbCikar, MaxMind'in .tar.gz arsivinden .mmdb icerigini cikarir.
//
// Arsivin yapisi: GeoLite2-Country_<TARIH>/GeoLite2-Country.mmdb, yaninda
// COPYRIGHT.txt ve LICENSE.txt. Dizin adindaki TARIH her yayinda degistigi
// icin sabit bir yol aranamaz -- uzantiya bakiyoruz.
//
// Icerik bellege aliniyor, diske akitilmiyor: cagiran (Indir) once yeni
// veriyi DOGRULUYOR, ancak gecerliyse mevcut dosyanin ustune yaziyor.
// Bozuk bir indirme calisan kurulumu bozmamali.
func mmdbCikar(r io.Reader) ([]byte, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("arsiv acilamadi (gzip): %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		basli, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("arsiv okunamadi (tar): %w", err)
		}

		// Typeflag kontrolu ONEMLI: adi ".mmdb" ile biten bir DIZIN
		// girisi (bozuk ya da kotu niyetli arsiv) icerik sanilmamali --
		// okunacak bir govdesi yoktur, sessizce bos icerik dondururdu.
		if basli.Typeflag != tar.TypeReg {
			continue
		}
		if !strings.HasSuffix(strings.ToLower(basli.Name), ".mmdb") {
			continue
		}

		icerik, err := io.ReadAll(io.LimitReader(tr, mmdbAzamiBoyut+1))
		if err != nil {
			return nil, fmt.Errorf("mmdb okunamadi: %w", err)
		}
		if len(icerik) > mmdbAzamiBoyut {
			return nil, fmt.Errorf("mmdb beklenenden buyuk (>%d bayt)", mmdbAzamiBoyut)
		}
		return icerik, nil
	}

	return nil, errors.New("arsivde .mmdb dosyasi yok")
}

// ------------------------------------------------------------- indirme (HTTP)

const (
	// VarsayilanSurum, City degil COUNTRY: yalnizca ulke kodu/bayrak
	// gerekiyor. Country veritabani cok daha kucuk (birkac MB), yuklenme
	// suresi ve bellek ayak izi dusuk, agac derinligi az.
	VarsayilanSurum = "GeoLite2-Country"

	// indirmeAdresi, MaxMind'in hesap kimligi + lisans anahtariyla Temel
	// Kimlik Dogrulamasi kullanan guncel ucu.
	indirmeAdresi = "https://download.maxmind.com/geoip/databases"

	// indirmeZamanAsimi, tum indirme icin ust sinir. Guncelleme haftada
	// bir calisan arka plan isi; DNS yolunu etkilemez ama sonsuza kadar
	// asili kalmamali.
	indirmeZamanAsimi = 2 * time.Minute
)

// Guncelleyici, GeoLite2 veritabanini MaxMind'den indirir.
//
// Kimlik bilgisi (HesapID + Anahtar) DISARIDAN veriliyor: bu paket dosya
// ya da ortam degiskeni okumaz. Sir yonetimi cagiranin (querylog) isi ve
// orada zaten tek bir desen var (bkz. querylog/openobserve.go).
type Guncelleyici struct {
	HesapID string
	Anahtar string
	Surum   string // bos ise VarsayilanSurum

	// adres ve istemci yalnizca TEST icin degistirilebilir; uretimde
	// sifir degerleri kullanilir.
	adres   string
	istemci *http.Client
}

func (g *Guncelleyici) surum() string {
	if g.Surum == "" {
		return VarsayilanSurum
	}
	return g.Surum
}

// Indir, veritabanini indirip .mmdb icerigini BELLEKTE doner.
//
// Diske YAZMAZ ve calisan cozumleyiciye dokunmaz -- bunlar cagiranin isi.
// Sebep: bozuk bir indirme calisan kurulumu bozmamali. Cagiran once icerigi
// dogrular (OpenBytes), ancak gecerliyse devreye alir ve diske yazar.
func (g *Guncelleyici) Indir(ctx context.Context) ([]byte, error) {
	// Kimlik yoksa aga hic cikma: MaxMind kimliksiz istegi 401 ile
	// reddederdi, ama bosuna istek atmak hem gurultu hem de (tekrarlanan
	// guncelleme dongusunde) gereksiz oran tuketimi.
	if g.HesapID == "" || g.Anahtar == "" {
		return nil, errors.New("maxmind hesap kimligi veya lisans anahtari yok")
	}

	ctx, iptal := context.WithTimeout(ctx, indirmeZamanAsimi)
	defer iptal()

	adres := g.adres
	if adres == "" {
		adres = indirmeAdresi
	}
	tam := fmt.Sprintf("%s/%s/download?suffix=tar.gz", adres, g.surum())

	istek, err := http.NewRequestWithContext(ctx, http.MethodGet, tam, nil)
	if err != nil {
		return nil, fmt.Errorf("istek olusturulamadi: %w", err)
	}
	istek.SetBasicAuth(g.HesapID, g.Anahtar)

	istemci := g.istemci
	if istemci == nil {
		istemci = http.DefaultClient
	}
	cevap, err := istemci.Do(istek)
	if err != nil {
		// url.Error, istegin URL'sini hata metnine koyar. Anahtar
		// SORGU DIZESINDE DEGIL Authorization basliginda gittigi icin
		// buraya sizmaz -- eski "?license_key=" bicimi secilseydi
		// sizardi. Bu, adres bicimini secmenin gerekcelerinden biri.
		return nil, fmt.Errorf("indirme basarisiz: %w", err)
	}
	defer cevap.Body.Close()

	if cevap.StatusCode != http.StatusOK {
		// Govde OKUNMUYOR ve hataya KONULMUYOR: MaxMind'in hata govdesi
		// istegi yansitabilir. Yalnizca durum kodu bildiriliyor.
		return nil, fmt.Errorf("indirme reddedildi: HTTP %d (%s surumu, hesap kimligi/lisans anahtarini kontrol et)",
			cevap.StatusCode, g.surum())
	}

	return mmdbCikar(cevap.Body)
}

// --------------------------------------------------------------------
// lookup.go
// --------------------------------------------------------------------

// CountryResolver, IP adresini ISO 3166-1 alpha-2 ulke koduna cevirir.
//
// Es zamanli kullanim guvenli: okuyucu salt-okunurdur ve degistirilmesi
// atomik bir isaretci takasiyla yapilir. DNS yolundaki cagirici hicbir
// kilit beklemez.
type CountryResolver struct {
	// atomic.Pointer: haftalik guncelleme calisan sorgulari duraklatmadan
	// yeni veritabanini devreye alabilsin. RWMutex de is gorurdu ama her
	// aramada kilit almak, arama basina yuzlerce nanosaniyelik bir isi
	// olcusuz sekilde pahalilastirirdi.
	reader atomic.Pointer[maxminddb.Reader]
}

// ulkeKaydi, mmdb'den yalnizca ihtiyacimiz olan alani cozer.
//
// BILEREK dar: Country veritabani her kayitta ulke adlarini birkac dilde
// ve kita bilgisini de tasir. Hepsini cozmek arama basina gereksiz
// ayirma (allocation) demek olurdu; bize yalnizca iso_code lazim, ad ve
// bayrak istemcide/panelde uretiliyor.
type ulkeKaydi struct {
	Country struct {
		ISOCode string `maxminddb:"iso_code"`
	} `maxminddb:"country"`
}

// NewCountryResolver, mmdb dosyasini acar.
//
// Dosya BELLEGE OKUNUYOR (mmap DEGIL). Iki gerekce:
//
//  1. Windows'ta bellek-eslemeli bir dosya kilitli kalir; haftalik
//     guncelleme dosyanin ustune yazamaz ya da kullanici .mmdb'yi elle
//     degistiremezdi.
//  2. Reload'un KESINTISIZ olmasini saglar: yeni veri bellekte acilir,
//     isaretci takas edilir, eski okuyucu kapatilir. Dosya kilidi olmadigi
//     icin "kapat, degistir, yeniden ac" bosluguna hic girilmez.
//
// Bedeli ~9 MB bellek; Country veritabani City'ye gore cok daha kucuk
// oldugu icin bu odunlesim rahatlikla kabul edilebilir.
func NewCountryResolver(mmdbYolu string) (*CountryResolver, error) {
	veri, err := os.ReadFile(mmdbYolu)
	if err != nil {
		return nil, fmt.Errorf("mmdb okunamadi: %w", err)
	}

	cr := &CountryResolver{}
	if err := cr.Reload(veri); err != nil {
		return nil, err
	}
	return cr, nil
}

// Reload, yeni veritabani icerigini DOGRULAR ve ancak gecerliyse devreye
// alir. Hata donerse mevcut veritabani DOKUNULMADAN calismaya devam eder.
//
// Bu sira kritik: haftalik guncelleme kismi/bozuk bir dosya indirdiginde
// calisan kurulumu bozmak, guncellemeyi hic yapmamaktan cok daha kotudur.
func (cr *CountryResolver) Reload(veri []byte) error {
	if cr == nil {
		return nil
	}

	yeni, err := maxminddb.OpenBytes(veri)
	if err != nil {
		return fmt.Errorf("mmdb gecersiz: %w", err)
	}

	// Eski okuyucu KAPATILMIYOR ve bu bilincli.
	//
	// Close(), o an surmekte olan bir Lookup ile YARISIR: reader.buffer,
	// reader.decoder ve dataSectionSize alanlarini duz (atomik olmayan)
	// yazimla sifirlar (maxminddb reader.go:320-331). Kutuphanenin kendi
	// dokumani da acik: "Close must not be called concurrently with other
	// Reader or Result methods" (reader.go:110). Bu bir mantik hatasi
	// degil, BELLEK GUVENLIGI ihlalidir -- olculdu: -race raporu ve
	// -race'siz gercek segfault uretildi.
	//
	// Ustelik kapatmanin hicbir faydasi da yok: Close yalnizca
	// hasMappedFile true iken munmap yapar, o da SADECE Open() (mmap)
	// yolunda true olur (reader.go:285). Biz OpenBytes kullaniyoruz ve
	// orada hasMappedFile false kaliyor (reader.go:385) -- yani serbest
	// birakilacak isletim sistemi kaynagi YOK. Tampon duz bir []byte;
	// son arama da bitince GC topluyor.
	//
	// Kisacasi: cagrinin tek etkisi zarardi. TestReloadEszamanliAramaylaGuvenli
	// bu sinifi -race altinda koruyor.
	cr.reader.Store(yeni)
	return nil
}

// Lookup, adresin ulke kodunu doner. Bulunamazsa ("", false).
//
// nil alici ve okuyucusuz resolver GUVENLI: GeoIP hic kurulmamis olsa
// bile (dosya yok, kimlik yok) DNS yolu calismaya devam etmeli. Kayit
// tutmadaki bir eksiklik ASLA cozumlemeyi durdurmamali.
func (cr *CountryResolver) Lookup(ip netip.Addr) (isoKod string, ok bool) {
	if cr == nil {
		return "", false
	}
	r := cr.reader.Load()
	if r == nil {
		return "", false
	}

	sonuc := r.Lookup(ip)
	if !sonuc.Found() {
		return "", false
	}

	var kayit ulkeKaydi
	if err := sonuc.Decode(&kayit); err != nil {
		return "", false
	}
	if kayit.Country.ISOCode == "" {
		return "", false
	}
	return kayit.Country.ISOCode, true
}

// Close, cozumleyiciyi devre disi birakir. nil alici guvenli.
//
// Okuyucunun Close'unu CAGIRMAZ; gerekcesi Reload'da yazili (yaris +
// serbest birakilacak kaynak yoklugu). Isaretciyi dusurmek yeterli:
// bundan sonraki Lookup cagrilari ("", false) doner, o an surmekte olan
// aramalar kendi isaretci kopyalariyla guvenle biter, tampon GC'ye kalir.
func (cr *CountryResolver) Close() error {
	if cr == nil {
		return nil
	}
	cr.reader.Store(nil)
	return nil
}

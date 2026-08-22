package geoflag

import (
	"fmt"
	"net/netip"
	"os"
	"sync/atomic"

	"github.com/oschwald/maxminddb-golang/v2"
)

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

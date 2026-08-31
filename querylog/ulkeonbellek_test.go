package querylog

import (
	"net/netip"
	"testing"

	"github.com/aydemirbrkay/coredns-lab/geoflag"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// GRUP 7.3: ulkeKoduEkle, ServeDNS'ten TASINAN GeoIP mantiginin
// TAMAMINI tasiyan saf (pure) fonksiyon -- eskiden bu senaryolar
// sorgulaVeYakala (tam ServeDNS + sink kanal okuma) uzerinden test
// ediliyordu; artik fonksiyon dogrudan cagrilabildigi icin (goroutine/
// zamanlama karmasikligi olmadan) DAHA HIZLI ve DAHA NET test ediliyor.
func TestUlkeKoduEkleGercekAdresiCozer(t *testing.T) {
	geo := testCozumleyici(t)
	e := storage.Event{Answers: []string{"81.2.69.142"}}

	got := ulkeKoduEkle(geo, nil, e)

	if got.CountryCode != "GB" {
		t.Errorf("country_code = %q, GB bekleniyordu", got.CountryCode)
	}
}

// Ulke ILK cevap adresinden aliniyor -- cok cevapli bir sorguda
// (CDN'lerde tipik) hepsini aramak gereksiz is olurdu.
func TestUlkeKoduEkleIlkCevabinUlkesiniAlir(t *testing.T) {
	geo := testCozumleyici(t)
	e := storage.Event{Answers: []string{"81.2.69.142", "89.160.20.112"}}

	got := ulkeKoduEkle(geo, nil, e)

	if got.CountryCode != "GB" {
		t.Errorf("country_code = %q, ilk adresin (GB) ulkesi bekleniyordu", got.CountryCode)
	}
}

// Cevap yoksa (Answers bos) hicbir arama yapilmamali, CountryCode BOS
// kalmali -- bu bir hata degil, NXDOMAIN/HTTPS gibi cevapsiz sorgularin
// dogal hali.
func TestUlkeKoduEkleCevapYoksaBosKalir(t *testing.T) {
	geo := &geoflag.CountryResolver{}
	e := storage.Event{QName: "cevapsiz.example"}

	got := ulkeKoduEkle(geo, nil, e)

	if got.CountryCode != "" {
		t.Errorf("country_code = %q, bos olmaliydi", got.CountryCode)
	}
}

// GeoIP HIC KURULMAMISSA (geo nil) fonksiyon olayi DEGISTIRMEDEN
// dondurmeli, panik atmamali.
func TestUlkeKoduEkleGeoNilGuvenli(t *testing.T) {
	e := storage.Event{Answers: []string{"81.2.69.142"}}

	got := ulkeKoduEkle(nil, nil, e)

	if got.CountryCode != "" {
		t.Errorf("country_code = %q, bos olmaliydi", got.CountryCode)
	}
}

// Ayristirilamayan bir adres (bozuk kayit) panige donusmemeli.
func TestUlkeKoduEkleGecersizAdresPanikAtmaz(t *testing.T) {
	geo := &geoflag.CountryResolver{}
	e := storage.Event{Answers: []string{"bu-bir-ip-degil"}}

	got := ulkeKoduEkle(geo, nil, e)

	if got.CountryCode != "" {
		t.Errorf("country_code = %q, bos olmaliydi", got.CountryCode)
	}
}

// ONBELLEK ISABETI: ayni IP ikinci kez geldiginde mmdb'ye DEGIL,
// onbellege bakilmali. mmdb'siz bir CountryResolver ile geo.Lookup
// cagrilirsa kod BOS doner -- onbellege ONCEDEN dogru degeri elle
// yazip, geo'yu KASITLI OLARAK bozuk (nil-esdegeri) birakarak onbellek
// isabetinin GERCEKTEN kullanildigini kanitliyoruz.
func TestUlkeKoduEkleOnbellekIsabetindeMmdbyeBakmaz(t *testing.T) {
	onbellek := yeniUlkeOnbellegi(4)
	onbellek.koy(netip.MustParseAddr("81.2.69.142"), "GB")

	// gecersiz/bos bir cozumleyici -- gercek bir arama yapsaydi bos
	// donerdi, GB DEGIL. Onbellek isabet ederse bu hic onemli olmaz.
	bozukGeo := &geoflag.CountryResolver{}
	e := storage.Event{Answers: []string{"81.2.69.142"}}

	got := ulkeKoduEkle(bozukGeo, onbellek, e)

	if got.CountryCode != "GB" {
		t.Errorf("country_code = %q, onbellekteki GB bekleniyordu (mmdb'ye bakilmamaliydi)", got.CountryCode)
	}
}

// Onbellek ISABETSIZLIGINDE (ilk goruluş) sonuc mmdb'den alinip
// onbellege YAZILMALI -- sonraki cagrida isabet etsin.
func TestUlkeKoduEkleOnbellekIsabetsizliginiDoldurur(t *testing.T) {
	geo := testCozumleyici(t)
	onbellek := yeniUlkeOnbellegi(4)
	e := storage.Event{Answers: []string{"81.2.69.142"}}

	ulkeKoduEkle(geo, onbellek, e)

	kod, ok := onbellek.getir(netip.MustParseAddr("81.2.69.142"))
	if !ok || kod != "GB" {
		t.Errorf("onbellek doldurulmadi: (%q, %v)", kod, ok)
	}
}

func TestUlkeOnbellegiKoyupGetirebilir(t *testing.T) {
	c := yeniUlkeOnbellegi(4)
	ip := netip.MustParseAddr("81.2.69.142")

	if _, ok := c.getir(ip); ok {
		t.Fatal("bos onbellekte isabet olmamaliydi")
	}

	c.koy(ip, "GB")
	kod, ok := c.getir(ip)
	if !ok || kod != "GB" {
		t.Errorf("getir = (%q, %v), (\"GB\", true) olmaliydi", kod, ok)
	}
}

// Kapasite asilinca EN UZUN SUREDIR KULLANILMAYAN (least recently used)
// girdi atilmali -- her IP mmdb'de yeniden aranmaya devam ederse
// onbellegin varlik sebebi ortadan kalkar.
func TestUlkeOnbellegiKapasiteAsilincaEnEskiyiAtar(t *testing.T) {
	c := yeniUlkeOnbellegi(2)
	ip1 := netip.MustParseAddr("1.1.1.1")
	ip2 := netip.MustParseAddr("2.2.2.2")
	ip3 := netip.MustParseAddr("3.3.3.3")

	c.koy(ip1, "AA")
	c.koy(ip2, "BB")
	c.koy(ip3, "CC") // kapasite 2, ip1 ATILMALI (en eski kullanilan)

	if _, ok := c.getir(ip1); ok {
		t.Error("ip1 hala onbellekte, atilmis olmaliydi")
	}
	if kod, ok := c.getir(ip2); !ok || kod != "BB" {
		t.Errorf("ip2 = (%q, %v)", kod, ok)
	}
	if kod, ok := c.getir(ip3); !ok || kod != "CC" {
		t.Errorf("ip3 = (%q, %v)", kod, ok)
	}
}

// getir bir girdiye ERISTIGINDE onu "en yeni kullanilan" yapmali --
// aksi halde sik erisilen bir IP bile sirf ONCE eklendigi icin atilir.
func TestUlkeOnbellegiErisimTazeler(t *testing.T) {
	c := yeniUlkeOnbellegi(2)
	ip1 := netip.MustParseAddr("1.1.1.1")
	ip2 := netip.MustParseAddr("2.2.2.2")
	ip3 := netip.MustParseAddr("3.3.3.3")

	c.koy(ip1, "AA")
	c.koy(ip2, "BB")
	c.getir(ip1) // ip1'i tazele -- artik en yeni o

	c.koy(ip3, "CC") // ip2 ATILMALI (artik en eski), ip1 KALMALI

	if _, ok := c.getir(ip2); ok {
		t.Error("ip2 hala onbellekte, atilmis olmaliydi (ip1 taze tutuldu)")
	}
	if _, ok := c.getir(ip1); !ok {
		t.Error("ip1 atilmis, taze tutulmus olmaliydi")
	}
}

// Ayni IP'yi TEKRAR koymak yeni degeri yansitmali (guncelleme, cift
// girdi degil).
func TestUlkeOnbellegiAyniIPYenidenKoyuluncaGuncellenir(t *testing.T) {
	c := yeniUlkeOnbellegi(4)
	ip := netip.MustParseAddr("1.1.1.1")
	c.koy(ip, "AA")
	c.koy(ip, "BB")

	if kod, ok := c.getir(ip); !ok || kod != "BB" {
		t.Errorf("getir = (%q, %v), (\"BB\", true) olmaliydi", kod, ok)
	}
}

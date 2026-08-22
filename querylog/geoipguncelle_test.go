package querylog

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/geoflag"
)

// mmdbVerisi, MaxMind'in resmi test fixture'ini okur (Apache-2.0, ~19 KB).
// Gercek GeoLite2 dosyasi depoda olmadigi icin ona baglanan testler CI'da
// sessizce atlanirdi -- burada aranan sey zaten "gecerli bir mmdb", gercek
// dunya verisi degil.
func mmdbVerisi(t *testing.T) []byte {
	t.Helper()
	veri, err := os.ReadFile(
		filepath.Join("..", "geoflag", "testdata", "GeoIP2-Country-Test.mmdb"))
	if err != nil {
		t.Fatalf("test fixture okunamadi: %v", err)
	}
	return veri
}

// Basarili guncelleme: veri devreye alinmali VE diske yazilmali.
// Diske yazmak sart, aksi halde her yeniden baslatmada tekrar indirilirdi.
func TestGeoipGuncelleTurBasariliDurumdaDiskeYazar(t *testing.T) {
	veri := mmdbVerisi(t)
	hedef := filepath.Join(t.TempDir(), "GeoLite2-Country.mmdb")

	cozumleyici := &geoflag.CountryResolver{}
	indirici := func(context.Context) ([]byte, error) { return veri, nil }

	if err := geoipGuncelleTur(context.Background(), indirici, cozumleyici, hedef); err != nil {
		t.Fatalf("geoipGuncelleTur: %v", err)
	}

	diskte, err := os.ReadFile(hedef)
	if err != nil {
		t.Fatalf("hedef dosya yazilmadi: %v", err)
	}
	if len(diskte) != len(veri) {
		t.Errorf("diske %d bayt yazildi, %d beklenirdi", len(diskte), len(veri))
	}
}

// Indirme basarisiz olursa CALISAN kurulum bozulmamali: ne cozumleyici
// ne de diskteki dosya degismeli.
func TestGeoipGuncelleTurIndirmeHatasindaDiskiBozmaz(t *testing.T) {
	veri := mmdbVerisi(t)
	hedef := filepath.Join(t.TempDir(), "GeoLite2-Country.mmdb")
	if err := os.WriteFile(hedef, veri, 0o600); err != nil {
		t.Fatal(err)
	}

	cozumleyici, err := geoflag.NewCountryResolver(hedef)
	if err != nil {
		t.Fatalf("cozumleyici: %v", err)
	}
	defer cozumleyici.Close()

	indirici := func(context.Context) ([]byte, error) {
		return nil, errors.New("ag yok")
	}
	if err := geoipGuncelleTur(context.Background(), indirici, cozumleyici, hedef); err == nil {
		t.Fatal("indirme hatasinda hata beklenirdi")
	}

	diskte, rerr := os.ReadFile(hedef)
	if rerr != nil || len(diskte) != len(veri) {
		t.Errorf("diskteki dosya bozuldu (%d bayt, hata %v)", len(diskte), rerr)
	}
}

// Bozuk veri indirilirse diske YAZILMAMALI: bir sonraki acilista
// GeoIP'yi tamamen devre disi birakirdi.
func TestGeoipGuncelleTurBozukVeriyiDiskeYazmaz(t *testing.T) {
	veri := mmdbVerisi(t)
	hedef := filepath.Join(t.TempDir(), "GeoLite2-Country.mmdb")
	if err := os.WriteFile(hedef, veri, 0o600); err != nil {
		t.Fatal(err)
	}

	cozumleyici, err := geoflag.NewCountryResolver(hedef)
	if err != nil {
		t.Fatalf("cozumleyici: %v", err)
	}
	defer cozumleyici.Close()

	indirici := func(context.Context) ([]byte, error) {
		return []byte("bu bir mmdb degil"), nil
	}
	if err := geoipGuncelleTur(context.Background(), indirici, cozumleyici, hedef); err == nil {
		t.Fatal("bozuk veride hata beklenirdi")
	}

	diskte, _ := os.ReadFile(hedef)
	if len(diskte) != len(veri) {
		t.Errorf("bozuk veri diske yazildi (%d bayt)", len(diskte))
	}
}

// ------------------------------------------------------------------ kurulum

// geoipKur, cozumleyiciyi DISARIDAN alir ve doldurur. Boylece setup()
// bos bir cozumleyiciyi hemen QueryLog'a verebilir, dosya acma/indirme
// ise arka planda olur -- DNS acilisi GeoIP'yi beklemez.

// geoip blogu yoksa: cozumleyici bos kalir, guncelleyici yok.
// Mevcut kurulumlar yukseltmeden etkilenmemeli.
func TestGeoipKurBlokYoksaBosKalir(t *testing.T) {
	cr := &geoflag.CountryResolver{}
	g, _ := geoipKur(geoipConfig{}, t.TempDir(), cr)

	if g != nil {
		t.Errorf("guncelleyici = %v, nil olmaliydi", g)
	}
	if _, ok := cr.Lookup(netip.MustParseAddr("81.2.69.142")); ok {
		t.Error("cozumleyici dolduruldu, bos kalmaliydi")
	}
}

// Dosya yok ve kimlik de yok: GeoIP sessizce kapali kalir, DNS calisir.
func TestGeoipKurDosyaVeKimlikYoksaBosKalir(t *testing.T) {
	t.Setenv("MAXMIND_HESAP_ID", "")
	t.Setenv("MAXMIND_ANAHTAR", "")

	cr := &geoflag.CountryResolver{}
	_, _ = geoipKur(geoipConfig{dosya: "yok.mmdb"}, t.TempDir(), cr)

	if _, ok := cr.Lookup(netip.MustParseAddr("81.2.69.142")); ok {
		t.Error("dosya yokken cozumleyici dolmamaliydi")
	}
}

// Goreli yol Corefile dizinine gore cozulur -- .exe baska klasorden
// calistirildiginda dosya kaybolmasin (controlpanel'deki go:embed
// gerekcesiyle ayni sinif hata).
func TestGeoipKurGoreliYoluCorefileDizininegoreCozer(t *testing.T) {
	t.Setenv("MAXMIND_HESAP_ID", "")
	t.Setenv("MAXMIND_ANAHTAR", "")

	dizin := t.TempDir()
	if err := os.WriteFile(filepath.Join(dizin, "ulke.mmdb"), mmdbVerisi(t), 0o600); err != nil {
		t.Fatal(err)
	}

	cr := &geoflag.CountryResolver{}
	defer cr.Close()
	_, _ = geoipKur(geoipConfig{dosya: "ulke.mmdb"}, dizin, cr)

	kod, ok := cr.Lookup(netip.MustParseAddr("81.2.69.142"))
	if !ok || kod != "GB" {
		t.Errorf("cozumleyici goreli yoldan acilmadi: (%q, %v)", kod, ok)
	}
}

// Guncelleme dongusu kapanis sinyalinde HEMEN cikmali: CoreDNS
// kapanisini haftalik zamanlayici kadar bekletemez.
func TestGeoipGuncellemeDongusuKapanincaHizliCikar(t *testing.T) {
	dur := make(chan struct{})
	bitti := make(chan struct{})

	go func() {
		defer close(bitti)
		geoipGuncellemeDongusu(nil, nil, "", time.Hour, false, dur)
	}()

	close(dur)
	select {
	case <-bitti:
	case <-time.After(2 * time.Second):
		t.Fatal("dongu kapanis sinyalinden sonra cikmadi")
	}
}

// ------------------------------------------------- ilk indirme geri cekilmesi

// Ilk indirme basarisizsa dongu ARALIK KADAR (168h) beklememeli: Windows
// servisi agdan once acilirsa taze kurulumda ulke kolonu BIR HAFTA bos
// kalirdi. Basarisiz baslangicta kisa geri cekilmeli yeniden deneme,
// basarinin ardindan normal araliga gecis.
func TestGeoipSonrakiAralikBasarisizBaslangictaKisa(t *testing.T) {
	got := geoipSonrakiAralik(0, 168*time.Hour, false)
	if got != geoipIlkYenidenDeneme {
		t.Errorf("ilk basarisizlik sonrasi = %v, beklenen %v", got, geoipIlkYenidenDeneme)
	}
}

func TestGeoipSonrakiAralikBasarisizlikDevamEdersaIkiyeKatlanir(t *testing.T) {
	got := geoipSonrakiAralik(2*time.Minute, 168*time.Hour, false)
	if got != 4*time.Minute {
		t.Errorf("= %v, beklenen 4m", got)
	}
}

func TestGeoipSonrakiAralikGeriCekilmeTavandaDurur(t *testing.T) {
	got := geoipSonrakiAralik(geoipAzamiYenidenDeneme, 168*time.Hour, false)
	if got != geoipAzamiYenidenDeneme {
		t.Errorf("= %v, tavanda kalmaliydi (%v)", got, geoipAzamiYenidenDeneme)
	}
}

// Basarili turdan sonra yapilandirilmis araliga donulmeli -- her hafta
// bir kez, gereksiz istek yok.
func TestGeoipSonrakiAralikBasariliTurdaYapilandirmayaDoner(t *testing.T) {
	got := geoipSonrakiAralik(2*time.Minute, 168*time.Hour, true)
	if got != 168*time.Hour {
		t.Errorf("= %v, beklenen 168h", got)
	}
}

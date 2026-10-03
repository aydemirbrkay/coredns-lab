package ulke

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/coredns/caddy"

	"github.com/aydemirbrkay/coredns-lab/internal/geoflag"
)

func TestParseVarsayilanlar(t *testing.T) {
	a, err := parse(caddy.NewTestController("dns", "ulke {\n dosya a.mmdb\n}"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if a.dosya != "a.mmdb" || a.guncelle != 24*time.Hour {
		t.Fatalf("ayarlar = %+v", a)
	}
}

func TestParseGuncelleSifirKapatir(t *testing.T) {
	a, err := parse(caddy.NewTestController("dns", "ulke {\n dosya a.mmdb\n guncelle 0\n}"))
	if err != nil || a.guncelle != 0 {
		t.Fatalf("ayarlar=%+v err=%v", a, err)
	}
}

func TestParseHatalar(t *testing.T) {
	for _, girdi := range []string{
		"ulke",
		"ulke fazla",
		"ulke {\n dosya\n}",
		"ulke {\n dosya a b\n}",
		"ulke {\n dosya a\n guncelle abc\n}",
		"ulke {\n dosya a\n guncelle -1h\n}",
		"ulke {\n dosya a\n bilinmeyen x\n}",
	} {
		if _, err := parse(caddy.NewTestController("dns", girdi)); err == nil {
			t.Errorf("%q icin hata bekleniyordu", girdi)
		}
	}
}

// guncelle suresi 1 saatin ALTINDAYSA (0 haric) reddedilmeli -- aksi
// halde MaxMind'a dakikada/saniyede bir HEAD istegi gidebilirdi (bulgu
// 2c-10). Tam 1 saat ve 0 (kapali) KABUL edilmeli.
func TestGuncelleAltSinir(t *testing.T) {
	for _, girdi := range []string{
		"ulke {\n dosya a\n guncelle 1h\n}",
		"ulke {\n dosya a\n guncelle 2h\n}",
		"ulke {\n dosya a\n guncelle 0\n}",
		"ulke {\n dosya a\n}", // varsayilan (24h)
	} {
		if _, err := parse(caddy.NewTestController("dns", girdi)); err != nil {
			t.Errorf("%q icin hata beklenmiyordu: %v", girdi, err)
		}
	}
	for _, girdi := range []string{
		"ulke {\n dosya a\n guncelle 1m\n}",
		"ulke {\n dosya a\n guncelle 59m\n}",
	} {
		if _, err := parse(caddy.NewTestController("dns", girdi)); err == nil {
			t.Errorf("%q icin hata bekleniyordu (1 saatin altinda)", girdi)
		}
	}
}

// Review Focus: geoip.env yok ama mmdb var -> guncelleyici kapali, ulke
// ozellikleri dosyadan CALISIR. Corefile adi testte "Testfile", dizini
// calisma dizini.
func TestSetupDosyayiYuklerKimlikYokken(t *testing.T) {
	veri := fixture(t) // Chdir'den ONCE: fixture yolu paket dizinine gore goreli
	dizin := t.TempDir()
	t.Chdir(dizin)
	if err := os.WriteFile(filepath.Join(dizin, "ulke.mmdb"), veri, 0o600); err != nil {
		t.Fatal(err)
	}
	geoflag.Varsayilan().Close()
	t.Cleanup(func() { geoflag.Varsayilan().Close() })
	ilkYol.Store(nil) // her test BAGIMSIZ bir CoreDNS surecini taklit eder
	t.Cleanup(func() { ilkYol.Store(nil) })

	if err := setup(caddy.NewTestController("dns", "ulke {\n dosya ulke.mmdb\n}")); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if kod, ok := geoflag.Varsayilan().Lookup(netip.MustParseAddr("81.2.69.142")); !ok || kod != "GB" {
		t.Fatalf("Lookup = (%q, %v), beklenen GB", kod, ok)
	}
}

// Dosya da kimlik de yok: CoreDNS ACILMALI, ozellik kapali kalir.
func TestSetupDosyaVeKimlikYokkenAcilisDurmaz(t *testing.T) {
	t.Chdir(t.TempDir())
	geoflag.Varsayilan().Close()
	ilkYol.Store(nil) // her test BAGIMSIZ bir CoreDNS surecini taklit eder
	t.Cleanup(func() { ilkYol.Store(nil) })
	if err := setup(caddy.NewTestController("dns", "ulke {\n dosya yok.mmdb\n}")); err != nil {
		t.Fatalf("setup hata vermemeli: %v", err)
	}
	if geoflag.Varsayilan().Yuklu() {
		t.Fatal("dosya yokken cozumleyici yuklenmemeli")
	}
}

// Ikinci (ucuncu, ...) "ulke" blogu FARKLI bir dosya VEREMEZ: tum
// bloklar ayni surec-geneli cozumleyiciyi (geoflag.Varsayilan())
// paylasir -- aksi halde biri Reload ederken digeri farkli bir
// dosyanin guncelleme dongusunu kurar ve ikisi birbirinin
// cozumlemesini EZER (bulgu 2c-12).
func TestFarkliDosyaliIkinciBlokReddedilir(t *testing.T) {
	t.Chdir(t.TempDir())
	geoflag.Varsayilan().Close()
	ilkYol.Store(nil)
	t.Cleanup(func() { ilkYol.Store(nil) })

	if err := setup(caddy.NewTestController("dns", "ulke {\n dosya birinci.mmdb\n}")); err != nil {
		t.Fatalf("ilk blok basarili olmaliydi: %v", err)
	}
	if err := setup(caddy.NewTestController("dns", "ulke {\n dosya ikinci.mmdb\n}")); err == nil {
		t.Fatal("farkli dosyali ikinci blok reddedilmeliydi")
	}
	// AYNI dosyayla ucuncu bir blok ise KABUL edilmeli (coklu sunucu
	// blogu, ayni ulke yapilandirmasi -- bugunku kullanim).
	if err := setup(caddy.NewTestController("dns", "ulke {\n dosya birinci.mmdb\n}")); err != nil {
		t.Fatalf("ayni dosyali ucuncu blok kabul edilmeliydi: %v", err)
	}
}

func TestGuncelleyiciKurKimlikOkur(t *testing.T) {
	dizin := t.TempDir()
	if g := guncelleyiciKur(dizin); g != nil {
		t.Fatal("geoip.env yokken nil bekleniyordu")
	}
	env := filepath.Join(dizin, "geoip.env")
	if err := os.WriteFile(env, []byte("MAXMIND_HESAP_ID=12\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if g := guncelleyiciKur(dizin); g != nil {
		t.Fatal("anahtar eksikken nil bekleniyordu")
	}
	if err := os.WriteFile(env, []byte("MAXMIND_HESAP_ID=12\nMAXMIND_ANAHTAR=abc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	g := guncelleyiciKur(dizin)
	if g == nil || g.HesapID != "12" || g.Anahtar != "abc" {
		t.Fatalf("guncelleyici = %+v", g)
	}
}

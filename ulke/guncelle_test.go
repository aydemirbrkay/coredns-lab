package ulke

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/internal/geoflag"
)

var t0 = time.Date(2026, 9, 29, 17, 1, 8, 0, time.UTC)

func fixture(t *testing.T) []byte {
	t.Helper()
	veri, err := os.ReadFile(filepath.Join("..", "internal", "geoflag", "testdata", "GeoIP2-Country-Test.mmdb"))
	if err != nil {
		t.Fatalf("fixture okunamadi: %v", err)
	}
	return veri
}

// mmdbKur, gecici dizine icerigi yazar ve dosya zamanini ayarlar.
func mmdbKur(t *testing.T, icerik []byte, zaman time.Time) string {
	t.Helper()
	yol := filepath.Join(t.TempDir(), "ulke.mmdb")
	if err := os.WriteFile(yol, icerik, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(yol, zaman, zaman); err != nil {
		t.Fatal(err)
	}
	return yol
}

func yukluCozumleyici(t *testing.T) *geoflag.CountryResolver {
	t.Helper()
	cr := &geoflag.CountryResolver{}
	if err := cr.Reload(fixture(t)); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	return cr
}

type sahteKaynak struct {
	uzak          time.Time
	biliniyor     bool
	denetimHatasi error
	veri          []byte
	indirmeHatasi error
	indirme       int
}

func (s *sahteKaynak) SonDegisim(context.Context) (time.Time, bool, error) {
	return s.uzak, s.biliniyor, s.denetimHatasi
}

func (s *sahteKaynak) Indir(context.Context) ([]byte, error) {
	s.indirme++
	return s.veri, s.indirmeHatasi
}

func TestGuncelleTurYerelGuncelseIndirmez(t *testing.T) {
	yol := mmdbKur(t, fixture(t), t0)
	k := &sahteKaynak{uzak: t0.Add(-time.Hour), biliniyor: true, veri: fixture(t)}
	guncellendi, _, err := guncelleTur(context.Background(), k, yukluCozumleyici(t), yol, time.Time{})
	if err != nil || guncellendi || k.indirme != 0 {
		t.Fatalf("guncellendi=%v err=%v indirme=%d, beklenen false/nil/0", guncellendi, err, k.indirme)
	}
}

func TestGuncelleTurUzakYeniyseIndirirYazarVeZamaniEsitler(t *testing.T) {
	yol := mmdbKur(t, []byte("eski"), t0.Add(-48*time.Hour))
	k := &sahteKaynak{uzak: t0, biliniyor: true, veri: fixture(t)}
	guncellendi, _, err := guncelleTur(context.Background(), k, yukluCozumleyici(t), yol, time.Time{})
	if err != nil || !guncellendi || k.indirme != 1 {
		t.Fatalf("guncellendi=%v err=%v indirme=%d", guncellendi, err, k.indirme)
	}
	disk, _ := os.ReadFile(yol)
	if !bytes.Equal(disk, fixture(t)) {
		t.Fatal("yeni veritabani diske yazilmadi")
	}
	bilgi, _ := os.Stat(yol)
	if !bilgi.ModTime().Equal(t0) {
		t.Fatalf("dosya zamani %v, beklenen uzak yayin zamani %v", bilgi.ModTime(), t0)
	}
}

func TestGuncelleTurDosyaYoksaIndirir(t *testing.T) {
	yol := filepath.Join(t.TempDir(), "ulke.mmdb")
	cr := &geoflag.CountryResolver{}
	k := &sahteKaynak{uzak: t0, biliniyor: true, veri: fixture(t)}
	if guncellendi, _, err := guncelleTur(context.Background(), k, cr, yol, time.Time{}); err != nil || !guncellendi {
		t.Fatalf("guncellendi=%v err=%v", guncellendi, err)
	}
	if !cr.Yuklu() {
		t.Fatal("indirilen veritabani yuklenmeliydi")
	}
	if _, err := os.Stat(yol); err != nil {
		t.Fatalf("dosya yazilmadi: %v", err)
	}
}

func TestGuncelleTurZamanBilinmiyorsaIndirir(t *testing.T) {
	yol := mmdbKur(t, fixture(t), t0)
	k := &sahteKaynak{biliniyor: false, veri: fixture(t)}
	if _, _, err := guncelleTur(context.Background(), k, yukluCozumleyici(t), yol, time.Time{}); err != nil || k.indirme != 1 {
		t.Fatalf("err=%v indirme=%d, beklenen nil/1", err, k.indirme)
	}
}

// Bozuk indirme calisan kurulumu BOZMAMALI: dosya ve bellekteki veritabani
// oldugu gibi kalir.
func TestGuncelleTurGecersizIcerikteEskiDosyaVeVeritabaniKorunur(t *testing.T) {
	yol := mmdbKur(t, fixture(t), t0.Add(-48*time.Hour))
	cr := yukluCozumleyici(t)
	k := &sahteKaynak{uzak: t0, biliniyor: true, veri: []byte("bozuk")}
	if guncellendi, _, err := guncelleTur(context.Background(), k, cr, yol, time.Time{}); err == nil || guncellendi {
		t.Fatalf("guncellendi=%v err=%v, beklenen false ve hata", guncellendi, err)
	}
	if disk, _ := os.ReadFile(yol); !bytes.Equal(disk, fixture(t)) {
		t.Fatal("bozuk indirme diskteki dosyayi degistirdi")
	}
	if kod, ok := cr.Lookup(netip.MustParseAddr("81.2.69.142")); !ok || kod != "GB" {
		t.Fatalf("eski veritabani kaybedildi: (%q, %v)", kod, ok)
	}
}

// Review Focus: yerel dosya "guncel" gorunse de cozumleyici YUKLU DEGILSE
// (dosya bozuk) indirilmeli; aksi halde ozellik sonsuza dek kapali kalir.
func TestGuncelleTurYerelGuncelAmaYuklenmemisseIndirir(t *testing.T) {
	yol := mmdbKur(t, []byte("bozuk"), t0)
	cr := &geoflag.CountryResolver{}
	k := &sahteKaynak{uzak: t0.Add(-time.Hour), biliniyor: true, veri: fixture(t)}
	if _, _, err := guncelleTur(context.Background(), k, cr, yol, time.Time{}); err != nil || k.indirme != 1 || !cr.Yuklu() {
		t.Fatalf("err=%v indirme=%d yuklu=%v", err, k.indirme, cr.Yuklu())
	}
}

func TestGuncelleTurDenetimHatasindaIndirmez(t *testing.T) {
	yol := mmdbKur(t, fixture(t), t0)
	k := &sahteKaynak{denetimHatasi: errors.New("ag yok"), veri: fixture(t)}
	if _, _, err := guncelleTur(context.Background(), k, yukluCozumleyici(t), yol, time.Time{}); err == nil || k.indirme != 0 {
		t.Fatalf("err=%v indirme=%d, beklenen hata/0", err, k.indirme)
	}
}

// Diske yazilamayan (ya da Chtimes basarisiz olan) bir tur, AYNI
// uzak surumu HER turda yeniden INDIRMEMELI -- eskiden dosya mtime'i
// hic ilerlemedigi icin 24 saatte MaxMind'a ~29 istek gidiyordu
// (bulgu 2c-3, gunluk indirme sinirini tuketebilir). sonBasariliUzak,
// basarili BELLEK guncellemesini (dosyaya yazilamasa bile) hatirlar.
func TestDiskeYazilamayincaTekrarIndirmez(t *testing.T) {
	// yol'un DIZINI bir DOSYANIN icinde: mmdbYaz'daki MkdirAll HER
	// turda guvenilir sekilde (platform bagimsiz) basarisiz olur.
	engelDosyasi := filepath.Join(t.TempDir(), "engel")
	if err := os.WriteFile(engelDosyasi, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	yol := filepath.Join(engelDosyasi, "alt", "ulke.mmdb")

	cr := &geoflag.CountryResolver{}
	// Uzak surum GUN BOYU AYNI -- MaxMind gunde bir kac kez yayinlar,
	// saatlik HEAD kontrolleri COK turunde HICBIR DEGISIKLIK gormez.
	k := &sahteKaynak{uzak: t0, biliniyor: true, veri: fixture(t)}

	// Ilk turda bellek guncellenir ama diske yazilamadigi icin kismiHata
	// doner; sonraki turlarda sonBasariliUzak ZATEN uzak'a esit oldugu
	// icin indirme TAMAMEN ATLANIR (ne hata ne yeni indirme).
	var sonBasariliUzak time.Time
	for saat := 0; saat < 24; saat++ {
		_, yeni, err := guncelleTur(context.Background(), k, cr, yol, sonBasariliUzak)
		sonBasariliUzak = yeni
		var kh *kismiHata
		if saat == 0 && !errors.As(err, &kh) {
			t.Fatalf("saat %d: kismiHata bekleniyordu, gelen: %v", saat, err)
		}
		if saat > 0 && err != nil {
			t.Fatalf("saat %d: indirme ATLANMALIYDI (hatasiz), gelen hata: %v", saat, err)
		}
	}

	if k.indirme > 1 {
		t.Fatalf("24 saatlik simulasyonda %d indirme oldu, beklenen en fazla 1", k.indirme)
	}
	if !cr.Yuklu() {
		t.Fatal("bellek GUNCELLENMIS olmaliydi (ilk turda Reload basarili)")
	}
}

func TestSonrakiAralik(t *testing.T) {
	aralik := 24 * time.Hour
	testler := []struct {
		hata     int
		beklenen time.Duration
	}{
		{0, aralik},
		{1, time.Minute},
		{2, 2 * time.Minute},
		{6, 32 * time.Minute},
		{7, time.Hour},
		{50, time.Hour},
	}
	for _, tc := range testler {
		if got := sonrakiAralik(tc.hata, aralik); got != tc.beklenen {
			t.Errorf("sonrakiAralik(%d) = %v, beklenen %v", tc.hata, got, tc.beklenen)
		}
	}
}

package querylog

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coredns/caddy"
	"github.com/coredns/coredns/plugin/test"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/geoflag"
	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
	"github.com/aydemirbrkay/coredns-lab/storage/observetest"
)

// --------------------------------------------------------------------
// geoip_test.go
// --------------------------------------------------------------------

// Blok hic yazilmazsa GeoIP KAPALI olmali: mmdb dosyasi olmadan
// calisan bir kurulumu bozmadan yukseltme yapilabilsin.
func TestParseGeoipBlokYoksaKapali(t *testing.T) {
	c := caddy.NewTestController("dns", `querylog {
		dsn test.db
	}`)
	cfg, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.geoip.dosya != "" {
		t.Errorf("geoip dosyasi = %q, bos olmaliydi", cfg.geoip.dosya)
	}
}

func TestParseGeoipAyarlariOkunur(t *testing.T) {
	c := caddy.NewTestController("dns", `querylog {
		dsn test.db
		geoip {
			dosya    veri/GeoLite2-Country.mmdb
			guncelle 24h
		}
	}`)
	cfg, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.geoip.dosya != "veri/GeoLite2-Country.mmdb" {
		t.Errorf("dosya = %q", cfg.geoip.dosya)
	}
	if cfg.geoip.guncelle != 24*time.Hour {
		t.Errorf("guncelle = %v", cfg.geoip.guncelle)
	}
}

// Kisa bicim: "geoip <dosya>" -- alt blok yazmaya deger olmayan hali.
func TestParseGeoipKisaBicim(t *testing.T) {
	c := caddy.NewTestController("dns", `querylog {
		geoip GeoLite2-Country.mmdb
	}`)
	cfg, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.geoip.dosya != "GeoLite2-Country.mmdb" {
		t.Errorf("dosya = %q", cfg.geoip.dosya)
	}
	if cfg.geoip.guncelle != varsayilanGeoipGuncelleme {
		t.Errorf("guncelle = %v, varsayilan olmaliydi", cfg.geoip.guncelle)
	}
}

// Alt blok, DIS blogu erken kapatmamali -- parseOpenObserve'un cozdugu
// caddy NextBlock sorununun aynisi. Alt bloktan SONRA gelen ayar hala
// okunabilmeli.
func TestParseGeoipAltBlokDisBlogyuKapatmaz(t *testing.T) {
	c := caddy.NewTestController("dns", `querylog {
		geoip {
			dosya a.mmdb
		}
		buffer 4096
		console off
	}`)
	cfg, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.buffer != 4096 {
		t.Errorf("buffer = %d -- alt blok dis blogu erken kapatti", cfg.buffer)
	}
	if cfg.console {
		t.Error("console off okunmadi")
	}
}

func TestParseGeoipBilinmeyenAyarHataDoner(t *testing.T) {
	c := caddy.NewTestController("dns", `querylog {
		geoip {
			sacma deger
		}
	}`)
	if _, err := parse(c); err == nil {
		t.Fatal("bilinmeyen ayarda hata beklenirdi")
	}
}

func TestParseGeoipNegatifGuncellemeReddedilir(t *testing.T) {
	c := caddy.NewTestController("dns", `querylog {
		geoip {
			dosya    a.mmdb
			guncelle -1h
		}
	}`)
	_, err := parse(c)
	if err == nil {
		t.Fatal("negatif surede hata beklenirdi")
	}
	if !strings.Contains(err.Error(), "guncelle") {
		t.Errorf("hata hangi ayari kastettigini soylemeli: %v", err)
	}
}

// --------------------------------------------------------------------
// geoipguncelle_test.go
// --------------------------------------------------------------------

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

// --------------------------------------------------------------------
// geoipkimlik_test.go
// --------------------------------------------------------------------

// GeoIP kimligi, OpenObserve kimligiyle AYNI iki katmanli deseni izler:
// ortam degiskenlerinin IKISI de doluysa onlar, aksi halde TAMAMEN dosya.
// Yarim bir ortam degiskeni sessizce dosyayla birlestirilmez.
func TestGeoipKimlikOkuOrtamDegiskenleriOncelikli(t *testing.T) {
	t.Setenv("MAXMIND_HESAP_ID", "111")
	t.Setenv("MAXMIND_ANAHTAR", "ortamdan")

	dizin := t.TempDir()
	yaz(t, filepath.Join(dizin, geoipEnvDosyaAdi),
		"MAXMIND_HESAP_ID=222\nMAXMIND_ANAHTAR=dosyadan\n")

	hesap, anahtar, err := geoipKimlikOku(dizin)
	if err != nil {
		t.Fatalf("geoipKimlikOku: %v", err)
	}
	if hesap != "111" || anahtar != "ortamdan" {
		t.Errorf("(%q, %q) -- ortam degiskenleri kazanmaliydi", hesap, anahtar)
	}
}

func TestGeoipKimlikOkuDosyadanOkur(t *testing.T) {
	t.Setenv("MAXMIND_HESAP_ID", "")
	t.Setenv("MAXMIND_ANAHTAR", "")

	dizin := t.TempDir()
	yaz(t, filepath.Join(dizin, geoipEnvDosyaAdi),
		"# yorum satiri\n\nMAXMIND_HESAP_ID = 1397586 \nMAXMIND_ANAHTAR=\"tirnakli-anahtar\"\n")

	hesap, anahtar, err := geoipKimlikOku(dizin)
	if err != nil {
		t.Fatalf("geoipKimlikOku: %v", err)
	}
	if hesap != "1397586" {
		t.Errorf("hesap = %q", hesap)
	}
	if anahtar != "tirnakli-anahtar" {
		t.Errorf("anahtar = %q -- tirnaklar soyulmaliydi", anahtar)
	}
}

// Kimlik yoksa bu bir HATA DEGIL: otomatik guncelleme kapali kalir,
// elle konulmus bir .mmdb ile GeoIP calismaya devam eder. Cagiran bunu
// ayirt edebilmeli, bu yuzden bos deger + nil hata donuyor.
func TestGeoipKimlikOkuYoksaHatasizBosDoner(t *testing.T) {
	t.Setenv("MAXMIND_HESAP_ID", "")
	t.Setenv("MAXMIND_ANAHTAR", "")

	hesap, anahtar, err := geoipKimlikOku(t.TempDir())
	if err != nil {
		t.Fatalf("kimlik yoklugu hata olmamali: %v", err)
	}
	if hesap != "" || anahtar != "" {
		t.Errorf("(%q, %q) -- ikisi de bos olmaliydi", hesap, anahtar)
	}
}

// PowerShell'in "Out-File"/">" yonlendirmesi VARSAYILAN olarak BOM'lu
// dosya uretir; BOM soyulmazsa ilk anahtar hicbir case ile eslesmeyip
// sessizce yok sayilir.
func TestGeoipKimlikOkuBomluDosyayiDogruAyristirir(t *testing.T) {
	t.Setenv("MAXMIND_HESAP_ID", "")
	t.Setenv("MAXMIND_ANAHTAR", "")

	dizin := t.TempDir()
	yaz(t, filepath.Join(dizin, geoipEnvDosyaAdi),
		"\uFEFFMAXMIND_HESAP_ID=1397586\nMAXMIND_ANAHTAR=abc\n")

	hesap, _, err := geoipKimlikOku(dizin)
	if err != nil {
		t.Fatalf("geoipKimlikOku: %v", err)
	}
	if hesap != "1397586" {
		t.Errorf("BOM soyulmadi, hesap = %q", hesap)
	}
}

func yaz(t *testing.T, yol, icerik string) {
	t.Helper()
	if err := os.WriteFile(yol, []byte(icerik), 0o600); err != nil {
		t.Fatalf("dosya yazilamadi: %v", err)
	}
}

// Dosya VAR ama okunamiyorsa (izin hatasi, bozuk) bu "kimlik yok" ile
// AYNI SEY DEGIL: birincisinde operatorun duzeltmesi gereken bir sorun
// var. Hatayi yutmak, guncellemenin neden calismadigini gorunmez kilardi.
func TestGeoipKimlikOkuIzinHatasiniBildirir(t *testing.T) {
	t.Setenv("MAXMIND_HESAP_ID", "")
	t.Setenv("MAXMIND_ANAHTAR", "")

	dizin := t.TempDir()
	// Dosya yerine DIZIN olustur: os.Open basarili olur ama okuma
	// "is a directory" hatasi verir -- izin hatasinin tasinabilir karsiligi.
	if err := os.Mkdir(filepath.Join(dizin, geoipEnvDosyaAdi), 0o700); err != nil {
		t.Fatal(err)
	}

	if _, _, err := geoipKimlikOku(dizin); err == nil {
		t.Error("okunamayan dosya icin hata beklenirdi")
	}
}

// Dosya HIC YOKSA hata degil: otomatik guncelleme kapali, elle konulmus
// mmdb ile calisilir. Bu beklenen bir kurulum bicimi.
func TestGeoipKimlikOkuDosyaYoksaHatasiz(t *testing.T) {
	t.Setenv("MAXMIND_HESAP_ID", "")
	t.Setenv("MAXMIND_ANAHTAR", "")

	hesap, anahtar, err := geoipKimlikOku(t.TempDir())
	if err != nil {
		t.Fatalf("dosya yoklugu hata olmamali: %v", err)
	}
	if hesap != "" || anahtar != "" {
		t.Errorf("(%q, %q) -- ikisi de bos olmaliydi", hesap, anahtar)
	}
}

// --------------------------------------------------------------------
// kimlik_test.go
// --------------------------------------------------------------------

func TestKimlikOkuOrtamDegiskenleriOncelikli(t *testing.T) {
	t.Setenv("OPENOBSERVE_KULLANICI", "envuser")
	t.Setenv("OPENOBSERVE_PAROLA", "envpass")

	// Dosya HIC olmayan bir dizine isaret ediyor -- env degiskenleri
	// yeterliyse dosyaya hic bakilmamali.
	kullanici, parola, err := kimlikOku(filepath.Join(t.TempDir(), "olmayan-alt-dizin"))
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if kullanici != "envuser" || parola != "envpass" {
		t.Errorf("kullanici=%q parola=%q, ortam degiskenleri kullanilmadi", kullanici, parola)
	}
}

func TestKimlikOkuDosyadanOkur(t *testing.T) {
	t.Setenv("OPENOBSERVE_KULLANICI", "")
	t.Setenv("OPENOBSERVE_PAROLA", "")

	dizin := t.TempDir()
	icerik := "OPENOBSERVE_KULLANICI=admin\nOPENOBSERVE_PAROLA=gizli123\n"
	if err := os.WriteFile(filepath.Join(dizin, "openobserve.env"), []byte(icerik), 0o600); err != nil {
		t.Fatalf("dosya yazilamadi: %v", err)
	}

	kullanici, parola, err := kimlikOku(dizin)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if kullanici != "admin" || parola != "gizli123" {
		t.Errorf("kullanici=%q parola=%q, beklenen admin/gizli123", kullanici, parola)
	}
}

// Iki katmanin da dogru sirada oldugunu (once ortam, sonra dosya)
// dogrulayan test: SADECE bir ortam degiskeni set edilirse (digeri bos)
// katman TAMAMLANMAMIS sayilip dosyaya dusulmeli -- yarim kimlikle
// sessizce devam edilmemeli.
func TestKimlikOkuYariOrtamDegiskeniDosyayaDuser(t *testing.T) {
	t.Setenv("OPENOBSERVE_KULLANICI", "envuser")
	t.Setenv("OPENOBSERVE_PAROLA", "") // parola eksik

	dizin := t.TempDir()
	icerik := "OPENOBSERVE_KULLANICI=dosyauser\nOPENOBSERVE_PAROLA=dosyapass\n"
	if err := os.WriteFile(filepath.Join(dizin, "openobserve.env"), []byte(icerik), 0o600); err != nil {
		t.Fatalf("dosya yazilamadi: %v", err)
	}

	kullanici, parola, err := kimlikOku(dizin)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if kullanici != "dosyauser" || parola != "dosyapass" {
		t.Errorf("kullanici=%q parola=%q, yarim ortam degiskeni dosyaya dusmedi", kullanici, parola)
	}
}

func TestKimlikOkuDosyaAyristirmaDayanikli(t *testing.T) {
	t.Setenv("OPENOBSERVE_KULLANICI", "")
	t.Setenv("OPENOBSERVE_PAROLA", "")

	dizin := t.TempDir()
	icerik := strings.Join([]string{
		"# bu bir yorum satiri",
		"",
		"  OPENOBSERVE_KULLANICI = admin  ",
		`OPENOBSERVE_PAROLA="p=a=r=o=l=a"`,
		"BASKA_ANAHTAR=yoksayilmali",
	}, "\n")
	if err := os.WriteFile(filepath.Join(dizin, "openobserve.env"), []byte(icerik), 0o600); err != nil {
		t.Fatalf("dosya yazilamadi: %v", err)
	}

	kullanici, parola, err := kimlikOku(dizin)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if kullanici != "admin" {
		t.Errorf("kullanici = %q, beklenen \"admin\" (bosluklar kirpilmali)", kullanici)
	}
	if parola != "p=a=r=o=l=a" {
		t.Errorf("parola = %q, beklenen \"p=a=r=o=l=a\" (tirnak soyulmali, ilk '='den sonrasi korunmali)", parola)
	}
}

func TestKimlikOkuTekTirnakliDegerSoyulur(t *testing.T) {
	t.Setenv("OPENOBSERVE_KULLANICI", "")
	t.Setenv("OPENOBSERVE_PAROLA", "")

	dizin := t.TempDir()
	icerik := "OPENOBSERVE_KULLANICI='admin'\nOPENOBSERVE_PAROLA='tek tirnakli parola'\n"
	if err := os.WriteFile(filepath.Join(dizin, "openobserve.env"), []byte(icerik), 0o600); err != nil {
		t.Fatalf("dosya yazilamadi: %v", err)
	}

	kullanici, parola, err := kimlikOku(dizin)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if kullanici != "admin" || parola != "tek tirnakli parola" {
		t.Errorf("kullanici=%q parola=%q, tek tirnaklar soyulmedi", kullanici, parola)
	}
}

// PowerShell'in Out-File/> yonlendirmesi VARSAYILAN olarak BOM'lu (UTF-8
// BOM, EF BB BF) dosya uretir -- Gorev 9b'nin kurulum betigi openobserve.env
// dosyasini tam da bu sekilde yazacak. BOM soyulmezse ilk satirdaki anahtar
// BOM ile birlikte okunur, hicbir case ile eslesmez ve sessizce yok sayilir
// -- dosya gozle dogru gorunur ama sistem "kimlik yok" der.
func TestKimlikOkuBomluDosyayiDogruAyristirir(t *testing.T) {
	t.Setenv("OPENOBSERVE_KULLANICI", "")
	t.Setenv("OPENOBSERVE_PAROLA", "")

	dizin := t.TempDir()
	bom := "\xEF\xBB\xBF" // UTF-8 BOM, ham baytlar
	icerik := bom + "OPENOBSERVE_KULLANICI=admin\nOPENOBSERVE_PAROLA=gizli123\n"
	if err := os.WriteFile(filepath.Join(dizin, "openobserve.env"), []byte(icerik), 0o600); err != nil {
		t.Fatalf("dosya yazilamadi: %v", err)
	}

	kullanici, parola, err := kimlikOku(dizin)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if kullanici != "admin" || parola != "gizli123" {
		t.Errorf("kullanici=%q parola=%q, beklenen admin/gizli123 (BOM soyulmemis olabilir)", kullanici, parola)
	}
}

func TestKimlikOkuHicbirYerdeYoksaHataDoner(t *testing.T) {
	t.Setenv("OPENOBSERVE_KULLANICI", "")
	t.Setenv("OPENOBSERVE_PAROLA", "")

	_, _, err := kimlikOku(t.TempDir())
	if err == nil {
		t.Fatal("ne ortam degiskeni ne dosya varken hata beklenirdi")
	}
}

// Hata mesaji parolayi ASLA icermemeli -- loglarda gecmemesi gereken tek
// deger bu.
func TestKimlikOkuEksikAlanHataDonerParolaSizdirmaz(t *testing.T) {
	t.Setenv("OPENOBSERVE_KULLANICI", "")
	t.Setenv("OPENOBSERVE_PAROLA", "")

	dizin := t.TempDir()
	gizliParola := "cokGizliParola9x"
	icerik := "OPENOBSERVE_PAROLA=" + gizliParola + "\n" // kullanici eksik
	if err := os.WriteFile(filepath.Join(dizin, "openobserve.env"), []byte(icerik), 0o600); err != nil {
		t.Fatalf("dosya yazilamadi: %v", err)
	}

	kullanici, parola, err := kimlikOku(dizin)
	if err == nil {
		t.Fatal("kullanici eksikken hata beklenirdi")
	}
	if kullanici != "" || parola != "" {
		t.Errorf("hata durumunda kullanici/parola bos donmeliydi, aldi: %q/%q", kullanici, parola)
	}
	if strings.Contains(err.Error(), gizliParola) {
		t.Errorf("hata mesaji PAROLAYI SIZDIRIYOR: %v", err)
	}
}

// --------------------------------------------------------------------
// konsolsinir_test.go
// --------------------------------------------------------------------

// GRUP 7.4: "console on" acikken yuksek QPS'te printf/stdout yazma DNS
// sicak yolunu yavaslatabilir -- konsolSinirlayici saniyede basilacak
// satir sayisina bir TAVAN koyar.
func TestKonsolSinirlayiciIlkCagriIzinVerir(t *testing.T) {
	l := yeniKonsolSinirlayici(10)
	if !l.izinVer() {
		t.Error("ilk cagri izin vermeliydi")
	}
}

// Aralik icinde ARDISIK cagrilar (aralik gecmeden) ATLANMALI.
func TestKonsolSinirlayiciHizliArdisikCagrilariAtlar(t *testing.T) {
	l := yeniKonsolSinirlayici(10) // saniyede 10 -> 100ms araligi
	l.izinVer()                    // ilk cagri: izin

	izinVerilen := 0
	for i := 0; i < 5; i++ {
		if l.izinVer() {
			izinVerilen++
		}
	}
	if izinVerilen != 0 {
		t.Errorf("%d cagri izin verildi, 0 bekleniyordu (aralik henuz gecmedi)", izinVerilen)
	}
}

// Aralik GECTIKTEN sonra tekrar izin verilmeli.
func TestKonsolSinirlayiciAralikGecinceTekrarIzinVerir(t *testing.T) {
	l := yeniKonsolSinirlayici(1000) // saniyede 1000 -> 1ms araligi
	l.izinVer()

	time.Sleep(5 * time.Millisecond)

	if !l.izinVer() {
		t.Error("aralik gectikten sonra izin verilmeliydi")
	}
}

// nil sinirlayici (limit kapali/kurulmamis) HER ZAMAN izin vermeli --
// varsayilan davranis (sinirsiz) bozulmamali.
func TestKonsolSinirlayiciNilHerZamanIzinVerir(t *testing.T) {
	var l *konsolSinirlayici
	for i := 0; i < 100; i++ {
		if !l.izinVer() {
			t.Fatal("nil sinirlayici bir cagriyi reddetti")
		}
	}
}

// Azami satir/saniye <= 0 ise SINIRSIZ (nil) donmeli -- "0 = kapali"
// gibi kafa karistiran bir ozel durum yerine acik bir "sinirlama yok"
// semantigi.
func TestYeniKonsolSinirlayiciSifirVeyaNegatifSinirsizDoner(t *testing.T) {
	for _, n := range []int{0, -1} {
		l := yeniKonsolSinirlayici(n)
		if l != nil {
			t.Errorf("yeniKonsolSinirlayici(%d) = %+v, nil (sinirsiz) olmaliydi", n, l)
		}
	}
}

// --------------------------------------------------------------------
// openobserve_test.go
// --------------------------------------------------------------------

// ------------------------------------------------------------- ayristirma

// Blok hic yazilmasa da sistem calismali: makul varsayilanlar.
func TestParseOpenObserveVarsayilanlar(t *testing.T) {
	c := caddy.NewTestController("dns", `querylog {
		dsn test.db
	}`)
	cfg, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	want := defaultO2Config()
	if cfg.o2 != want {
		t.Errorf("o2 = %+v, varsayilan %+v olmaliydi", cfg.o2, want)
	}
}

func TestParseOpenObserveTumAlanlar(t *testing.T) {
	c := caddy.NewTestController("dns", `querylog {
		dsn querylog.db
		openobserve {
			adres http://127.0.0.1:5080
			org default
			stream dns_queries
			denetim_stream audit
			kuyruk spool
		}
	}`)
	cfg, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	want := o2Config{
		adres:         "http://127.0.0.1:5080",
		org:           "default",
		stream:        "dns_queries",
		denetimStream: "audit",
		kuyruk:        "spool",
	}
	if cfg.o2 != want {
		t.Errorf("o2 = %+v, beklenen %+v", cfg.o2, want)
	}
}

// Bilinmeyen anahtar SESSIZCE yutulmamali, hata donmeli -- setup.go'daki
// disaridaki (querylog blogunun kendisindeki) ayristirma da ayni deseni
// izliyor.
func TestParseOpenObserveBilinmeyenAnahtarHataVerir(t *testing.T) {
	c := caddy.NewTestController("dns", `querylog {
		openobserve {
			bilinmeyenayar deger
		}
	}`)
	_, err := parse(c)
	if err == nil {
		t.Fatal("bilinmeyen ayar icin hata beklenirdi")
	}
	if !strings.Contains(err.Error(), "bilinmeyenayar") {
		t.Errorf("hata mesaji anahtar adini icermeli: %v", err)
	}
}

// Yalnizca bir alan degistirildiginde digerleri varsayilanda kalmali --
// alt blok TAMAMEN ayri bir yapi degil, tek tek anahtarlar uzerine yaziyor.
func TestParseOpenObserveTekAlanDigerleriniEtkilemez(t *testing.T) {
	c := caddy.NewTestController("dns", `querylog {
		openobserve {
			adres http://baska-host:5080
		}
	}`)
	cfg, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.o2.adres != "http://baska-host:5080" {
		t.Errorf("adres = %q", cfg.o2.adres)
	}
	def := defaultO2Config()
	if cfg.o2.org != def.org || cfg.o2.stream != def.stream ||
		cfg.o2.denetimStream != def.denetimStream || cfg.o2.kuyruk != def.kuyruk {
		t.Errorf("degistirilmeyen alanlar varsayilandan sapmis: %+v", cfg.o2)
	}
}

// Disaridaki querylog blogunun geri kalani (dsn, sakla) openobserve
// alt blogundan ETKILENMEMELI -- ikisi ayni dongude ayristiriliyor.
func TestParseOpenObserveDisBlokAyarlariniBozmuyor(t *testing.T) {
	c := caddy.NewTestController("dns", `querylog {
		dsn ozel.db
		sakla 24h
		openobserve {
			adres http://x:5080
		}
		console off
	}`)
	cfg, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.dsn != "ozel.db" {
		t.Errorf("dsn = %q", cfg.dsn)
	}
	if cfg.sakla != 24*time.Hour {
		t.Errorf("sakla = %s", cfg.sakla)
	}
	if cfg.console {
		t.Error("console off olmaliydi")
	}
}

// --------------------------------------------------------------- baglama

// Bu, gorevin en kritik parcasini test ediyor: openobserveKur GERCEKTEN
// calisan bir ObserveIstemci + Kuyruk kurup Store'a bagliyor mu. Sahte bir
// OpenObserve sunucusuna (observetest) karsi uctan uca dogruluyoruz:
// WriteBatch cagrisi GERCEKTEN sahte sunucuya ulasmali ve Query onu geri
// okuyabilmeli. Bundan once Store.o2 hep nil kaliyordu ve panel hicbir
// veri gostermiyordu -- bu test tam olarak o durumu onluyor.
func TestOpenobserveKurBaglarVeUctanUcaCalisir(t *testing.T) {
	sunucu := observetest.Yeni(t)

	dizin := t.TempDir()
	t.Setenv("OPENOBSERVE_KULLANICI", "test")
	t.Setenv("OPENOBSERVE_PAROLA", "test")
	t.Cleanup(func() { _ = state.Close() })

	if err := state.Init(filepath.Join(dizin, "querylog.db")); err != nil {
		t.Fatalf("state.Init: %v", err)
	}

	cfg := o2Config{
		adres:  sunucu.URL,
		org:    "default",
		stream: "dns_queries",
		kuyruk: "spool", // GORELI -- corefileDir altina cozulmeli
	}
	openobserveKur(cfg, dizin)

	if !state.OpenObserveHazir() {
		t.Fatal("openobserveKur sonrasi OpenObserveHazir true olmaliydi")
	}

	kuyrukYolu := filepath.Join(dizin, "spool")
	if bilgi, err := os.Stat(kuyrukYolu); err != nil || !bilgi.IsDir() {
		t.Errorf("kuyruk dizini goreli yoldan corefileDir'e gore acilmali: %s (%v)", kuyrukYolu, err)
	}

	olay := storage.Event{
		TS:       time.Now(),
		ClientIP: "10.0.0.5",
		QName:    "example.com.",
		QType:    "A",
		Rcode:    "NOERROR",
	}
	yazilan, err := state.Store().WriteBatch([]storage.Event{olay})
	if err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	if yazilan != 1 {
		t.Errorf("yazilan = %d, 1 beklenirdi", yazilan)
	}

	sonuc, err := state.Store().Query(storage.QueryFilter{Limit: 10})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(sonuc) != 1 || sonuc[0].QName != "example.com." {
		t.Fatalf("kayit sahte OpenObserve sunucusuna ULASMADI, sonuc: %+v", sonuc)
	}
}

// Reload guvenligi: openobserveKur ikinci kez cagrilsa (state paketindeki
// guard sayesinde) OpenObserveHazir true KALMALI ve ilk baglanti
// BOZULMAMALI. store.go'nun ES ZAMANLILIK uyarisi tam olarak bunu
// gerektiriyor.
func TestOpenobserveKurIkinciCagriIlkBaglantiyiBozmaz(t *testing.T) {
	sunucu := observetest.Yeni(t)

	dizin := t.TempDir()
	t.Setenv("OPENOBSERVE_KULLANICI", "test")
	t.Setenv("OPENOBSERVE_PAROLA", "test")
	t.Cleanup(func() { _ = state.Close() })

	if err := state.Init(filepath.Join(dizin, "querylog.db")); err != nil {
		t.Fatalf("state.Init: %v", err)
	}

	cfg := o2Config{adres: sunucu.URL, org: "default", stream: "dns_queries", kuyruk: "spool"}
	openobserveKur(cfg, dizin)
	if !state.OpenObserveHazir() {
		t.Fatal("ilk cagridan sonra hazir olmaliydi")
	}

	// Ikinci "reload": farkli (gecersiz) bir adrese isaret eden config ile
	// tekrar cagriliyor. Guard bunu yok saymali; ilk (calisan) baglanti
	// kalmali.
	cfg2 := o2Config{adres: "http://127.0.0.1:1", org: "default", stream: "dns_queries", kuyruk: "spool"}
	openobserveKur(cfg2, dizin)

	olay := storage.Event{TS: time.Now(), ClientIP: "10.0.0.5", QName: "hala.calisiyor.", QType: "A", Rcode: "NOERROR"}
	if _, err := state.Store().WriteBatch([]storage.Event{olay}); err != nil {
		t.Fatalf("ikinci cagridan sonra WriteBatch basarisiz oldu (ilk baglanti kaybolmus olabilir): %v", err)
	}
}

// Bolum C: kimlik bilgisi HICBIR yerde bulunamasa bile openobserveKur
// BAGLAMAYA DEVAM ETMELI -- aksi halde Store.o2 nil kalir ve WriteBatch
// ErrObserveYok doner, bu da kaydin GERCEKTEN kaybolmasi demektir. Dogru
// davranis: DNS calismaya devam eder, kayitlar KUYRUGA yazilir (ertelenir,
// kaybolmaz) ve yapilandirma duzeltilince Task 7'nin tahliye dongusu
// onlari gonderir.
func TestOpenobserveKurKimlikYoksaYineDeBaglarKayitlarKuyruklanir(t *testing.T) {
	dizin := t.TempDir()
	t.Setenv("OPENOBSERVE_KULLANICI", "")
	t.Setenv("OPENOBSERVE_PAROLA", "")
	t.Cleanup(func() { _ = state.Close() })

	if err := state.Init(filepath.Join(dizin, "querylog.db")); err != nil {
		t.Fatalf("state.Init: %v", err)
	}

	// Adres kasten ERISILEMEZ (ag hatasi uretmek icin) ve openobserve.env
	// dizinde HIC yok -- kimlik hicbir katmanda bulunamiyor.
	cfg := o2Config{adres: "http://127.0.0.1:1", org: "default", stream: "dns_queries", kuyruk: "spool"}

	openobserveKur(cfg, dizin) // panik yok, hata dondurmuyor (void)

	if !state.OpenObserveHazir() {
		t.Fatal("kimlik bulunamasa da baglanti kurulmali; aksi halde kayitlar " +
			"ErrObserveYok ile GERCEKTEN kaybolur")
	}

	olay := storage.Event{TS: time.Now(), ClientIP: "10.0.0.5", QName: "x.com.", QType: "A", Rcode: "NOERROR"}
	_, err := state.Store().WriteBatch([]storage.Event{olay})
	if !errors.Is(err, storage.ErrKuyruklandi) {
		t.Fatalf("hata ErrKuyruklandi olmaliydi (kayip DEGIL, ertelenmis gonderim), aldi: %v", err)
	}
	if errors.Is(err, storage.ErrObserveYok) {
		t.Fatal("ErrObserveYok donmemeliydi -- bu baglantinin HIC kurulmadigi anlamina gelir")
	}
}

// Kuyruk dizini acilamadiginda (ornegin ayni adda bir DOSYA varsa)
// openobserveKur COKMEMELI, sadece loglayip geri donmeli.
func TestOpenobserveKurKuyrukAcilamazsaCokmez(t *testing.T) {
	dizin := t.TempDir()
	t.Setenv("OPENOBSERVE_KULLANICI", "test")
	t.Setenv("OPENOBSERVE_PAROLA", "test")
	t.Cleanup(func() { _ = state.Close() })

	if err := state.Init(filepath.Join(dizin, "querylog.db")); err != nil {
		t.Fatalf("state.Init: %v", err)
	}

	// "spool" ADINDA bir DOSYA olustur: YeniKuyruk MkdirAll bunu basarisiz
	// kilmali (ayni adda dosya varken dizin acilamaz).
	engelYolu := filepath.Join(dizin, "spool")
	if err := os.WriteFile(engelYolu, []byte("engel"), 0o600); err != nil {
		t.Fatalf("engel dosyasi yazilamadi: %v", err)
	}

	cfg := o2Config{adres: "http://127.0.0.1:1", org: "default", stream: "dns_queries", kuyruk: "spool"}

	openobserveKur(cfg, dizin) // panik atmamali

	if state.OpenObserveHazir() {
		t.Fatal("kuyruk acilamadiginda baglanti kurulmus GORUNMEMELI")
	}
}

// --------------------------------------------------------------------
// querylog_bench_test.go
// --------------------------------------------------------------------

// BenchmarkServeDNS, GRUP 7.1'in "sorgu basina sifir bellek ayirma"
// hedefine karsi GERCEK olcum -- recorder havuzu + netip.Addr + karar
// isaretcisinin paylasilan alani sonrasi ServeDNS'in kendisinin kac
// ayirma yaptigini raporlar. Next ZINCIRSIZ (Sink nil, console kapali):
// yalnizca querylog'un KENDI katkisi olculuyor, forward/cache/dnsfilter'in
// kendi maliyetleri DAHIL DEGIL.
func BenchmarkServeDNS(b *testing.B) {
	q := QueryLog{Next: cevapVeren{kayitlar: []dns.RR{
		test.A("ornek.com. 300 IN A 93.184.216.34"),
	}}}

	r := new(dns.Msg)
	r.SetQuestion("ornek.com.", dns.TypeA)
	w := &test.ResponseWriter{}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := q.ServeDNS(context.Background(), w, r); err != nil {
			b.Fatalf("ServeDNS: %v", err)
		}
	}
}

// BenchmarkServeDNSSinkli, YAZILACAK bir Sink varken (gercek uretim
// yapilandirmasina en yakin durum) -- Push'un kendisi ve answers/Category
// gibi alanlarin stringlestirilmesi de olcume dahil.
func BenchmarkServeDNSSinkli(b *testing.B) {
	sink := NewSink(nil, nil, nil, 1024, 256, 0)
	q := QueryLog{
		Next: cevapVeren{kayitlar: []dns.RR{
			test.A("ornek.com. 300 IN A 93.184.216.34"),
		}},
		Sink: sink,
	}

	r := new(dns.Msg)
	r.SetQuestion("ornek.com.", dns.TypeA)
	w := &test.ResponseWriter{}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := q.ServeDNS(context.Background(), w, r); err != nil {
			b.Fatalf("ServeDNS: %v", err)
		}
	}
}

// --------------------------------------------------------------------
// servedns_test.go
// --------------------------------------------------------------------

// cevapVeren, verilen cevap kayitlarini yazan sahte bir zincir halkasi.
type cevapVeren struct{ kayitlar []dns.RR }

func (h cevapVeren) Name() string { return "cevapVeren" }

func (h cevapVeren) ServeDNS(_ context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	m := new(dns.Msg)
	m.SetReply(r)
	m.Answer = h.kayitlar
	_ = w.WriteMsg(m)
	return dns.RcodeSuccess, nil
}

// panikliNext, alt zincirde (dnsfilter, cache, forward gibi bir eklentide)
// olusabilecek beklenmedik bir cokmeyi taklit eder.
type panikliNext struct{}

func (panikliNext) Name() string { return "panikliNext" }

func (panikliNext) ServeDNS(context.Context, dns.ResponseWriter, *dns.Msg) (int, error) {
	panic("beklenmedik cokme (test)")
}

// sorgulaVeYakala, bir sorguyu zincirden gecirip sink'e dusen HAM kaydi
// doner (Start CAGRILMIYOR: kanaldan elle okunuyor). GRUP 7.3'TEN SONRA
// bu HAM kayit CountryCode'u HENUZ TASIMAZ -- ulke cozumu artik Sink'in
// arka plan goroutine'inde yapiliyor (bkz. ulkeonbellek_test.go'daki
// TestUlkeKoduEkle* testleri, o mantigin dogrudan sinandigi yer).
func sorgulaVeYakala(t *testing.T, q QueryLog, ad string, kayitlar []dns.RR) storage.Event {
	t.Helper()

	sink := NewSink(nil, nil, nil, 8, 4, time.Second)
	q.Sink = sink
	q.Next = cevapVeren{kayitlar: kayitlar}

	r := new(dns.Msg)
	r.SetQuestion(dns.Fqdn(ad), dns.TypeA)
	if _, err := q.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	return testSinkOlayiOku(t, sink)
}

// testCozumleyici, MaxMind'in resmi test fixture'ini kullanir (Apache-2.0,
// geoflag/testdata). Gercek GeoLite2 dosyasi depoda olmadigi icin ona
// baglansaydi bu testler CI'da sessizce ATLANIRDI.
// Fixture adresleri: 81.2.69.142 -> GB, 89.160.20.112 -> SE.
func testCozumleyici(t *testing.T) *geoflag.CountryResolver {
	t.Helper()
	cr, err := geoflag.NewCountryResolver(
		filepath.Join("..", "geoflag", "testdata", "GeoIP2-Country-Test.mmdb"))
	if err != nil {
		t.Fatalf("cozumleyici: %v", err)
	}
	t.Cleanup(func() { _ = cr.Close() })
	return cr
}

// GRUP 7.3: ServeDNS ARTIK GeoIP'YE HIC DOKUNMUYOR -- ulke cozumu Sink'in
// arka plan goroutine'ine tasindi (bkz. sink.go:dongu, ulkeKoduEkle).
// Cevap adresleri dogru toplandigi surece (Answers dolu), CountryCode'un
// bu asamada BOS olmasi BEKLENEN davranis; asil cozum mantigi
// TestUlkeKoduEkle* testlerinde (ulkeonbellek_test.go) sinaniyor.
func TestServeDNSCevapVarsaAnswersDolarAmaUlkeHenuzBos(t *testing.T) {
	q := QueryLog{}

	e := sorgulaVeYakala(t, q, "ornek.uk", []dns.RR{
		test.A("ornek.uk. 300 IN A 81.2.69.142"),
	})

	if e.CountryCode != "" {
		t.Errorf("country_code = %q, ServeDNS asamasinda BOS olmaliydi (sink goroutine'inde doldurulur)", e.CountryCode)
	}
	if len(e.Answers) != 1 || e.Answers[0] != "81.2.69.142" {
		t.Errorf("kayit bozuldu: %+v", e)
	}
}

// Cevapsiz sorgu (NXDOMAIN, HTTPS/tip-65) Answers tasimaz -- bu bir hata
// degil, kayit yine yazilmali.
func TestServeDNSCevapYoksaAnswersBosKalir(t *testing.T) {
	q := QueryLog{}

	e := sorgulaVeYakala(t, q, "cevapsiz.example", nil)

	if len(e.Answers) != 0 {
		t.Errorf("answers = %v, bos olmaliydi", e.Answers)
	}
	if e.QName != "cevapsiz.example" {
		t.Errorf("kayit yazilmadi: %+v", e)
	}
}

// Ayristirilamayan bir cevap adresi (bozuk kayit) panige donusmemeli VE
// Answers'a cop bir deger EKLEMEMELI.
func TestServeDNSGecersizAdresPanikAtmazVeAtlanir(t *testing.T) {
	q := QueryLog{}

	bozuk := &dns.A{
		Hdr: dns.RR_Header{Name: "bozuk.example.", Rrtype: dns.TypeA, Class: dns.ClassINET},
		A:   net.IP{1, 2}, // gecersiz uzunluk
	}
	e := sorgulaVeYakala(t, q, "bozuk.example", []dns.RR{bozuk})

	if len(e.Answers) != 0 {
		t.Errorf("answers = %v, gecersiz adres icin bos olmaliydi", e.Answers)
	}
}

// Cok cevapli bir sorguda (CDN'ler tipik olarak boyle) TUM adresler
// Answers'a girmeli -- "ilkini al" karari artik SONRA (ulkeKoduEkle
// icinde) veriliyor, ServeDNS asamasinda DEGIL.
func TestServeDNSCokCevapliSorguTumAdresleriToplar(t *testing.T) {
	q := QueryLog{}

	e := sorgulaVeYakala(t, q, "cok.example", []dns.RR{
		test.A("cok.example. 300 IN A 81.2.69.142"),
		test.A("cok.example. 300 IN A 89.160.20.112"),
	})

	if len(e.Answers) != 2 || e.Answers[0] != "81.2.69.142" || e.Answers[1] != "89.160.20.112" {
		t.Errorf("answers = %v, [81.2.69.142 89.160.20.112] beklenirdi", e.Answers)
	}
}

// dnsfilter ZINCIRDE YOKSA karar tasiyicisi bos kalir. Kayda bos bir
// "decision" yazmak REGRESYON olurdu: panel karar etiketini "-" gosterir
// ve mevcut "izin" rozeti kaybolurdu. Hicbir kural uygulanmadiysa dogru
// deger "allow".
func TestServeDNSFiltreYokkenKararAllowYazilir(t *testing.T) {
	q := QueryLog{}

	e := sorgulaVeYakala(t, q, "ornek.com", []dns.RR{
		test.A("ornek.com. 300 IN A 93.184.216.34"),
	})

	if e.Decision != "allow" {
		t.Errorf("decision = %q, allow olmaliydi", e.Decision)
	}
	if e.RuleID != "" {
		t.Errorf("rule_id = %q, bos olmaliydi", e.RuleID)
	}
}

// dnsfilter karari yazdiysa kayda O gecmeli.
func TestServeDNSFiltreKarariniKaydaYazar(t *testing.T) {
	q := QueryLog{Next: kararYazan{aksiyon: "block", kuralID: "42"}}

	sink := NewSink(nil, nil, nil, 8, 4, time.Second)
	q.Sink = sink

	ctx := context.Background()
	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)
	if _, err := q.ServeDNS(ctx, &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	e := testSinkOlayiOku(t, sink)
	if e.Decision != "block" {
		t.Errorf("decision = %q, block olmaliydi", e.Decision)
	}
	if e.RuleID != "42" {
		t.Errorf("rule_id = %q, 42 olmaliydi", e.RuleID)
	}
}

// kararYazan, dnsfilter'i taklit eder: ctx tasiyicisina karar yazip
// NXDOMAIN dondurur.
type kararYazan struct {
	aksiyon  string
	kuralID  string
	kategori string
	servis   string
}

func (k kararYazan) Name() string { return "kararYazan" }

func (k kararYazan) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	if tasiyici := karar.Oku(ctx); tasiyici != nil {
		tasiyici.Aksiyon = k.aksiyon
		tasiyici.KuralID = k.kuralID
		tasiyici.Kategori = k.kategori
		tasiyici.Servis = k.servis
	}
	m := new(dns.Msg)
	m.SetRcode(r, dns.RcodeNameError)
	_ = w.WriteMsg(m)
	return dns.RcodeNameError, nil
}

// Siniflandirma da kayda gecmeli: panelin kategori dagilimi ve platform
// kirilimi bu alanlara dayaniyor.
func TestServeDNSSiniflandirmayiKaydaYazar(t *testing.T) {
	q := QueryLog{Next: kararYazan{aksiyon: "allow", kategori: "sosyal_medya", servis: "instagram"}}

	sink := NewSink(nil, nil, nil, 8, 4, time.Second)
	q.Sink = sink

	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)
	if _, err := q.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	e := testSinkOlayiOku(t, sink)
	if e.Category != "sosyal_medya" || e.Service != "instagram" {
		t.Errorf("siniflandirma kayda gecmedi: kategori=%q servis=%q", e.Category, e.Service)
	}
}

// GRUP 7.1: iki ayri sorgu (iki ayri recorder havuz cikisi) birbirinin
// KARARINI GORMEMELI -- sync.Pool'dan geri kazanilan recorder'in ONCEKI
// sorgunun karar/msg/hamYazildi degerlerini TASIMADIGINI (reset'in
// GERCEKTEN calistigini) kanitlayan regresyon testi.
func TestServeDNSHavuzdanGeriKazanilanRecorderOncekiKarariTasimaz(t *testing.T) {
	// Birinci sorgu: block karari yazar.
	q1 := QueryLog{Next: kararYazan{aksiyon: "block", kuralID: "1"}}
	sink1 := NewSink(nil, nil, nil, 8, 4, time.Second)
	q1.Sink = sink1
	r1 := new(dns.Msg)
	r1.SetQuestion("engelli.com.", dns.TypeA)
	if _, err := q1.ServeDNS(context.Background(), &test.ResponseWriter{}, r1); err != nil {
		t.Fatalf("ServeDNS (1): %v", err)
	}
	e1 := testSinkOlayiOku(t, sink1)
	if e1.Decision != "block" {
		t.Fatalf("ilk sorgu decision = %q, block olmaliydi", e1.Decision)
	}

	// Ikinci sorgu: HICBIR karar yazmaz (Next dogrudan bos cevap doner).
	// recorder havuzdan GERI KAZANILMIS OLABILIR (Put/Get ayni process
	// icinde) -- reset dogru calismiyorsa birinci sorgunun "block"
	// karari burada SIZARDI.
	q2 := QueryLog{Next: cevapVeren{}}
	sink2 := NewSink(nil, nil, nil, 8, 4, time.Second)
	q2.Sink = sink2
	r2 := new(dns.Msg)
	r2.SetQuestion("temiz.com.", dns.TypeA)
	if _, err := q2.ServeDNS(context.Background(), &test.ResponseWriter{}, r2); err != nil {
		t.Fatalf("ServeDNS (2): %v", err)
	}
	e2 := testSinkOlayiOku(t, sink2)
	if e2.Decision != "allow" {
		t.Errorf("ikinci sorgu decision = %q, allow olmaliydi (havuzdan sizinti supheli)", e2.Decision)
	}
	if e2.RuleID != "" {
		t.Errorf("ikinci sorgu rule_id = %q, bos olmaliydi (havuzdan sizinti supheli)", e2.RuleID)
	}
}

// netip.Addr'a donusum dogru calismali: net.IP -> netip.Addr -> String()
// zincirinin, cevap adresini KAYIPSIZ ve BEKLENEN metin bicimiyle
// tasidigini kanitlar (Grup 7.1'in netip.Addr degisikligi).
// K4 (denetim 2026-09-02): alt halkada panik olursa CoreDNS'in kendi
// ust-seviye kurtarmasi (core/dnsserver/server.go, Server.ServeDNS)
// SERVFAIL donuyordu ama q.Sink.Push'a hic sira gelmiyordu -- sorgu
// hicbir kayitta/sayacta gorunmeden kayboluyordu. Bu test ServeDNS'in
// (1) kaydi panik ONCESINDE Sink'e ittigini, (2) panik sayacini
// artirdigini, (3) panigi OLDUGU GIBI YENIDEN FIRLATTIGINI (CoreDNS'in
// SERVFAIL davranisi bozulmadi) kanitlar.
func TestServeDNSPanikYakalanirKaydedilirVeYenidenFirlatilir(t *testing.T) {
	eski := panikSayisi()

	q := QueryLog{Next: panikliNext{}}
	sink := NewSink(nil, nil, nil, 8, 4, time.Second)
	q.Sink = sink

	r := new(dns.Msg)
	r.SetQuestion("panik.example.", dns.TypeA)

	yakalanan := func() (p any) {
		defer func() { p = recover() }()
		_, _ = q.ServeDNS(context.Background(), &test.ResponseWriter{}, r)
		return nil
	}()

	if yakalanan == nil {
		t.Fatal("ServeDNS panigi yutmus olmamali -- CoreDNS'in SERVFAIL kurtarmasi buna dayaniyor")
	}

	e := testSinkOlayiOku(t, sink)
	if e.QName != "panik.example" {
		t.Errorf("qname = %q, panik.example olmaliydi", e.QName)
	}
	if e.Decision != panikKarari {
		t.Errorf("decision = %q, %q olmaliydi", e.Decision, panikKarari)
	}

	if got := panikSayisi(); got != eski+1 {
		t.Errorf("panikSayisi() = %d, %d olmaliydi", got, eski+1)
	}
}

func TestNetipAddrDonusumuIPv4VeIPv6ForDogru(t *testing.T) {
	ipv4 := net.ParseIP("192.0.2.1").To4()
	a4, ok := netip.AddrFromSlice(ipv4)
	if !ok || a4.String() != "192.0.2.1" {
		t.Errorf("ipv4 donusumu = (%q, %v)", a4, ok)
	}

	ipv6 := net.ParseIP("2001:db8::1").To16()
	a6, ok := netip.AddrFromSlice(ipv6)
	if !ok || a6.String() != "2001:db8::1" {
		t.Errorf("ipv6 donusumu = (%q, %v)", a6, ok)
	}
}

// --------------------------------------------------------------------
// setup_test.go
// --------------------------------------------------------------------

// defaultConfig().sakla 168 saat (7 gun) olmali -- Bulgu 1: bu deger daha
// once 720h (30 gun) idi ve docs/gizlilik-notu.md "7 gune dusuruldu" derken
// aslinda hicbir zaman dusurulmemis bir degisikligi anlatiyordu. Bu test o
// belgenin artik dogru oldugunu kilitliyor.
func TestDefaultConfigSaklaYediGun(t *testing.T) {
	got := defaultConfig().sakla
	want := 7 * 24 * time.Hour
	if got != want {
		t.Errorf("defaultConfig().sakla = %s, %s (168h) olmaliydi", got, want)
	}
}

// openobserveOnStartup, openobserveKurFn'i (ag baglantisi, dosya sistemi
// iceren gercek is) guvenliCalistir ile sarmali: panik ana goroutine'de
// senkron olustugu icin sarilmazsa dogrudan DNS baslangicini cokertirdi
// (bkz. Bulgu 2). Bu test openobserveKurFn'i panik atan bir kancayla
// degistirip openobserveOnStartup'in yine de nil donup donmedigini
// dogruluyor -- gercek ag/dosya sistemine hic dokunmadan.
func TestOpenobserveOnStartupPanigiYutar(t *testing.T) {
	dizin := t.TempDir()
	t.Cleanup(func() { _ = state.Close() })
	if err := state.Init(filepath.Join(dizin, "querylog.db")); err != nil {
		t.Fatalf("state.Init: %v", err)
	}

	eskiFn := openobserveKurFn
	defer func() { openobserveKurFn = eskiFn }()
	openobserveKurFn = func(o2Config, string) {
		panic("openobserveKur paniklendi (test)")
	}

	err := openobserveOnStartup(o2Config{}, dizin)
	if err != nil {
		t.Fatalf("openobserveOnStartup panik sonrasi hata donmemeliydi, DNS baslamali: %v", err)
	}
	if state.OpenObserveHazir() {
		t.Error("panik atan openobserveKurFn sonrasi OpenObserveHazir true olmamaliydi")
	}
}

// tahliyeSonrakiAralik: bir dosya gonderildiyse servis donmus demektir,
// aralik baslangica sifirlanir (hizlan). Aksi halde (bos ya da basarisiz
// tur) aralik ikiye katlanir, azami sinirda durur.
func TestTahliyeSonrakiAralikBasariliTurdaSifirlanir(t *testing.T) {
	got := tahliyeSonrakiAralik(4*time.Minute, 3)
	if got != tahliyeBaslangicAralik {
		t.Errorf("gonderilen>0: aralik = %s, %s olmaliydi", got, tahliyeBaslangicAralik)
	}
}

func TestTahliyeSonrakiAralikBosTurdaIkiyeKatlanir(t *testing.T) {
	got := tahliyeSonrakiAralik(30*time.Second, 0)
	if want := 60 * time.Second; got != want {
		t.Errorf("aralik = %s, %s olmaliydi", got, want)
	}
}

func TestTahliyeSonrakiAralikAzamiSinirdaDurur(t *testing.T) {
	got := tahliyeSonrakiAralik(8*time.Minute, 0)
	if got != tahliyeAzamiAralik {
		t.Errorf("aralik = %s, azami %s'i asmamali", got, tahliyeAzamiAralik)
	}

	// Zaten azamideyken bir tur daha bos gecerse azamide kalmali, asmamali.
	got2 := tahliyeSonrakiAralik(tahliyeAzamiAralik, 0)
	if got2 != tahliyeAzamiAralik {
		t.Errorf("aralik = %s, azami %s'te sabit kalmaliydi", got2, tahliyeAzamiAralik)
	}
}

// tahliyeDongusu, dur kanali kapatilinca hemen donmeli -- OnShutdown'da
// goroutine sizintisi olmamali. Ilk zamanlayici tahliyeBaslangicAralik
// (30sn) kadar beklese de dur kapaninca select onu beklemeden secilmeli.
func TestTahliyeDongusuKapaninceHizliCikar(t *testing.T) {
	dur := make(chan struct{})
	bitti := make(chan struct{})
	go func() {
		tahliyeDongusu(dur)
		close(bitti)
	}()
	close(dur)

	select {
	case <-bitti:
	case <-time.After(2 * time.Second):
		t.Fatal("tahliyeDongusu dur kapatildiktan sonra donmedi")
	}
}

// tahliyeDusenSayaciEkle, tahliyeTur'un okudugu "dusurulen" sayisini
// birikimli sayaca ekler -- gercek bir store/ag hatasi olusturmadan TEK
// BASINA sinanabilsin diye ayri bir fonksiyon (bkz. denetim K2).
func TestTahliyeDusenSayaciEkleBirikir(t *testing.T) {
	eski := tahliyeDusenToplam.Load()
	t.Cleanup(func() { tahliyeDusenToplam.Store(eski) })

	tahliyeDusenSayaciEkle(2)
	tahliyeDusenSayaciEkle(3)

	if got := tahliyeDusenSayisi(); got != eski+5 {
		t.Errorf("tahliyeDusenSayisi() = %d, %d olmaliydi", got, eski+5)
	}
}

func TestTahliyeDusenSayaciEkleSifiriYoksaymaz(t *testing.T) {
	eski := tahliyeDusenToplam.Load()
	t.Cleanup(func() { tahliyeDusenToplam.Store(eski) })

	tahliyeDusenSayaciEkle(0)

	if got := tahliyeDusenSayisi(); got != eski {
		t.Errorf("tahliyeDusenSayisi() = %d, degismemeliydi (baslangic %d)", got, eski)
	}
}

// --------------------------------------------------------------------
// sink_iscil_test.go
// --------------------------------------------------------------------

// 10 Eylul 2026: eski shardIcin (istemci IP -> sabit shard hash'i)
// KALDIRILDI -- bkz. sink.go sinkIscilSayisi yorumu. Bu iki test
// (TestShardIcinDeterministik/TestShardIcinFarkliIplerDagilir) artik
// var olmayan bir fonksiyonu test ediyordu, kaldirildi. Yerlerine asagida
// YENI mimarinin asil garantisini kanitlayan testler var:
// TestTekIstemciToplamKapasiteyiKullanabilir (eski "1/N shard'a sikisma"
// hatasinin duzeldigini) ve TestSinkFarkliIstemcilerdenGelenOlaylariYazar
// (paylasimli kanalin veri kaybina yol acmadigini).

// Eski tasarimda (8 sabit shard, istemci IP hash'iyle sabitlenmis) TEK
// bir istemci HER ZAMAN kendi shard'inin kapasitesiyle siniirliydi --
// canli olculen "40 push -> 4 kabul, 36 dusme" hatasi TAM OLARAK buydu
// (buffer=4 iken tek shard kapasitesi 4). Bu test o hatanin ARTIK
// olusmadigini kanitliyor: buffer=4 ile TOPLAM kanal kapasitesi
// 4*sinkIscilSayisi=32 (bkz. NewSink yorumu), TEK bir istemci bu
// TOPLAMIN TAMAMINI kullanabilmeli -- eskiden yalnizca 1/8'ini
// (4/32) kullanabiliyordu.
func TestTekIstemciToplamKapasiteyiKullanabilir(t *testing.T) {
	s, _, _ := newTestSink(t, 4, 4, time.Hour)
	// Start() KASITLI cagrilmiyor: kuyrugu bosaltan olmasin, kapasite
	// siniri NET gorulsun.
	toplamKapasite := 4 * sinkIscilSayisi
	for i := 0; i < toplamKapasite; i++ {
		s.Push(storage.Event{ClientIP: "10.0.0.1", QName: "tek-istemci.example"})
	}
	if _, dropped, _, _ := s.Stats(); dropped != 0 {
		t.Errorf("dropped = %d, 0 bekleniyordu (tek istemci TOPLAM kapasitenin (%d) tamamini kullanabilmeli -- "+
			"eski shard tasarımında bu noktada zaten cogu dusuyordu)", dropped, toplamKapasite)
	}

	// Kapasiteyi asan tek bir push fazlasi simdi dusmeli.
	s.Push(storage.Event{ClientIP: "10.0.0.1", QName: "tasan.example"})
	if _, dropped, _, _ := s.Stats(); dropped != 1 {
		t.Errorf("dropped = %d, kapasiteyi asan 1 push icin 1 bekleniyordu", dropped)
	}
}

// SHARDSIZ Sink (paylasimli tek kanal), FARKLI istemci IP'lerinden gelen
// olaylari da DOGRU sekilde depoya yazmali -- worker-pool'a gecisin
// kendisi veri kaybina yol acmamali.
func TestSinkFarkliIstemcilerdenGelenOlaylariYazar(t *testing.T) {
	s, store, _ := newTestSink(t, 128, 4, 50*time.Millisecond)
	s.Start()

	const n = 50
	for i := 0; i < n; i++ {
		s.Push(storage.Event{
			TS:       time.Now(),
			ClientIP: "10.0.0." + string(rune('0'+i%10)),
			QName:    "ornek.com",
			QType:    "A",
			Rcode:    "NOERROR",
		})
	}
	s.Close()

	got, err := store.Query(storage.QueryFilter{Limit: 200})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(got) != n {
		t.Errorf("%d kayit yazildi, %d bekleniyordu", len(got), n)
	}

	written, dropped, _, _ := s.Stats()
	if written != n || dropped != 0 {
		t.Errorf("written=%d dropped=%d, written=%d dropped=0 bekleniyordu", written, dropped, n)
	}
}

// testSinkOlayiOku (yalniz testler icin), sink'in paylasimli kanalindan
// bir sonraki olayi okur. Start() cagrilmadigi icin arka plan
// goroutine'i yok, kanaldan DOGRUDAN okumak guvenli.
func testSinkOlayiOku(t *testing.T, s *Sink) storage.Event {
	t.Helper()
	select {
	case e := <-s.ch:
		return e
	default:
	}
	t.Fatal("sink'e kayit dusmedi")
	return storage.Event{}
}

// --------------------------------------------------------------------
// sink_test.go
// --------------------------------------------------------------------

// newTestSink, dns_queries artik OpenObserve'de oldugu icin (bkz. Gorev 6b)
// SQLite deposunu bir sahte OpenObserve sunucusuyla baglayarak kurar --
// aksi halde Sink'in yazdigi her kayit ve testin okudugu her Query,
// storage.ErrObserveYok ile patlar.
func newTestSink(t *testing.T, buffer, batch int, flush time.Duration) (*Sink, *storage.Store, *state.EventBus) {
	t.Helper()

	store, err := storage.Open(filepath.Join(t.TempDir(), "sink.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	sunucu := observetest.Yeni(t)
	kuyruk, err := storage.YeniKuyruk(filepath.Join(t.TempDir(), "spool"), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	istemci := storage.YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	store.OpenObserveBagla(istemci, kuyruk, "dns_queries", "audit")

	bus := state.NewEventBus()
	return NewSink(store, bus, nil, buffer, batch, flush), store, bus
}

func TestSinkWritesToStore(t *testing.T) {
	s, store, _ := newTestSink(t, 128, 4, 50*time.Millisecond)
	s.Start()

	for i := 0; i < 10; i++ {
		s.Push(storage.Event{
			TS: time.Now(), ClientIP: "192.168.1.50",
			QName: "instagram.com", QType: "A", Rcode: "NOERROR",
		})
	}
	s.Close() // kalanlari diske doker

	got, err := store.Query(storage.QueryFilter{Limit: 100})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(got) != 10 {
		t.Errorf("%d kayit yazildi, 10 bekleniyordu", len(got))
	}

	written, dropped, failed, kuyruklanan := s.Stats()
	if written != 10 || dropped != 0 || failed != 0 || kuyruklanan != 0 {
		t.Errorf("sayaclar: written=%d dropped=%d failed=%d kuyruklanan=%d",
			written, dropped, failed, kuyruklanan)
	}
}

// Gorev 6b duzeltmesi: OpenObserve'e ulasilamayip kayitlar KUYRUGA
// alindiginda (storage.ErrKuyruklandi) bu "failed" DEGIL "kuyruklanan"
// sayilmali. Onceden ikisi ayni sayaca giriyordu ve panel/loglar kuyrugun
// tam olarak isini yaptigi anda "kayit kayboldu" diyordu.
func TestSinkKuyruklananFailedSayilmaz(t *testing.T) {
	dizin := t.TempDir()
	store, err := storage.Open(filepath.Join(dizin, "sink.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	// Ulasilamayan adres: baglanti reddi (kesin hata), sahte sunucu YOK.
	istemci := storage.YeniObserveIstemci("http://127.0.0.1:1", "default", "u", "p")
	kuyruk, err := storage.YeniKuyruk(filepath.Join(dizin, "spool"), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	store.OpenObserveBagla(istemci, kuyruk, "dns_queries", "audit")

	bus := state.NewEventBus()
	s := NewSink(store, bus, nil, 128, 4, 50*time.Millisecond)
	s.Start()
	s.Push(storage.Event{TS: time.Now(), ClientIP: "10.0.0.1", QName: "a.com"})
	s.Close()

	written, dropped, failed, kuyruklanan := s.Stats()
	if failed != 0 {
		t.Errorf("failed = %d, kuyruklanan kayit failed SAYILMAMALI", failed)
	}
	if kuyruklanan != 1 {
		t.Errorf("kuyruklanan = %d, 1 bekleniyordu", kuyruklanan)
	}
	if written != 0 || dropped != 0 {
		t.Errorf("written=%d dropped=%d, ikisi de 0 olmaliydi", written, dropped)
	}

	d, err := kuyruk.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}
	if len(d) != 1 {
		t.Fatalf("kayit kuyruga yazilmadi: %d dosya", len(d))
	}
}

// Altin kural testi: kuyruk dolu olsa bile Push bloklamamali, cunku Push
// ServeDNS'in icinden cagriliyor.
func TestPushNeverBlocksWhenFull(t *testing.T) {
	s, _, _ := newTestSink(t, 4, 4, time.Hour)
	// Start CAGIRILMIYOR: kuyrugu bosaltan kimse yok, kesin dolacak.
	// Push, Start() cagrilmis olsun ya da olmasin AYNI davranir (kanala
	// yazmayi DENER, kapasite biterse dropped'a sayar) -- bkz. Sink.Push
	// yorumu; Start()suz Push'un kendisi degil, Start()suzken SONRADAN
	// Close() cagrilmasi (bkz. TestPushBaslamadanOnceSessizceKaybolmaz)
	// ayri bir sorundu ve orada duzeltildi.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 100; i++ {
			s.Push(storage.Event{QName: "yuk.com"})
		}
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Push blokladi - DNS yolu kilitlenirdi")
	}

	// 10 Eylul 2026: kapasite artik buffer*sinkIscilSayisi (paylasimli tek
	// kanal, bkz. NewSink yorumu) -- buffer=4 ile toplam 4*sinkIscilSayisi.
	beklenenDusen := 100 - 4*sinkIscilSayisi
	if _, dropped, _, _ := s.Stats(); int(dropped) != beklenenDusen {
		t.Errorf("dropped = %d, %d bekleniyordu (100 push - %d toplam kapasite)",
			dropped, beklenenDusen, 4*sinkIscilSayisi)
	}
}

func TestSinkPublishesToBus(t *testing.T) {
	s, _, bus := newTestSink(t, 128, 256, 50*time.Millisecond)
	ch := bus.Subscribe()
	defer bus.Unsubscribe(ch)

	s.Start()
	defer s.Close()

	s.Push(storage.Event{TS: time.Now(), QName: "tiktok.com"})

	select {
	case e := <-ch:
		if e.QName != "tiktok.com" {
			t.Errorf("yanlis olay yayinlandi: %+v", e)
		}
	case <-time.After(2 * time.Second):
		// Canli akis batch'i beklememeli; olay kanaldan cikar cikmaz
		// yayinlanmali.
		t.Fatal("olay bus'a yayinlanmadi")
	}
}

func TestSinkFlushesOnInterval(t *testing.T) {
	s, store, _ := newTestSink(t, 128, 1000, 50*time.Millisecond)
	s.Start()
	defer s.Close()

	// batch (1000) asla dolmayacak; yaziyi tetikleyen tek sey zamanlayici.
	s.Push(storage.Event{TS: time.Now(), QName: "example.com"})

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		got, err := store.Query(storage.QueryFilter{Limit: 10})
		if err != nil {
			t.Fatalf("Query: %v", err)
		}
		if len(got) == 1 {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Error("flush suresi gectigi halde kayit diske yazilmadi")
}

func TestNilSinkIsSafe(t *testing.T) {
	var s *Sink
	s.Push(storage.Event{QName: "x.com"})
	s.Start()
	s.Close()
}

// REGRESYON (kanit tabanli denetimde bulundu, bkz.
// querylog/zzhakem_gecici_test.go HAKEM-Q3): Start() cagrilmadan Push
// edilen -- ve kanal kapasitesini ASMAYAN -- kayitlar ONCEDEN hicbir
// sayaca (written/dropped/failed/kuyruklanan) girmeden kanalda sessizce
// bekliyordu; Close() de started=false oldugu icin drenaj yapmadan erken
// donuyordu. Sonuc: Stats() "hicbir sey olmadi" derken kayitlar aslinda
// izsiz kaybolmustu. Artik started=false iken HER Push aninda dropped'a
// sayilir (bkz. Sink.Push yorumu) -- SESSIZ kayip yerine SAYILI kayip.
func TestPushBaslamadanOnceSessizceKaybolmaz(t *testing.T) {
	s, _, _ := newTestSink(t, 16, 4, time.Hour)
	// Start() KASITLI olarak cagrilmiyor.
	for i := 0; i < 5; i++ {
		s.Push(storage.Event{ClientIP: "10.0.0.1"})
	}
	s.Close() // started=false -> erken doner, drenaj yapmaz

	written, dropped, failed, kuyruklanan := s.Stats()
	toplam := written + dropped + failed + kuyruklanan
	if toplam != 5 {
		t.Errorf("5 kaydin %d tanesi hicbir sayacta gorunmuyor (sessiz kayip)", 5-toplam)
	}
	if dropped != 5 {
		t.Errorf("dropped = %d, 5 bekleniyordu (Start() hic cagrilmadi)", dropped)
	}
}

// REGRESYON: Close()'dan SONRA gelen Push'lar da (graceful shutdown
// sirasinda hala ucusta olan bir istek) SESSIZCE kaybolmamali -- kapali
// bir shard kanalina yazilmaya CALISILMAMALI (o kanal bir daha
// okunmuyor).
func TestPushKapandiktanSonraDaSayilir(t *testing.T) {
	s, _, _ := newTestSink(t, 16, 4, time.Hour)
	s.Start()
	s.Close()

	for i := 0; i < 5; i++ {
		s.Push(storage.Event{ClientIP: "10.0.0.1"})
	}

	if _, dropped, _, _ := s.Stats(); dropped < 5 {
		t.Errorf("dropped = %d, en az 5 bekleniyordu (Close() sonrasi tum push'lar sayilmali)", dropped)
	}
}

// K7 (kanit tabanli denetimde bulundu, bkz.
// querylog/zzhakem2_gecici_test.go HAKEM-Q7): reload benzeri senaryo --
// eski Sink kapanmadan yeni Sink baslatiliyor (Caddy yeni OnStartup'lari
// eskiyi durdurmadan ONCE calistirir). Close() TUM shard goroutine'lerini
// gercekten durdurmali, aksi halde her reload'da sinkIscilSayisi kadar
// goroutine sizar.
func TestSinkKapanincaGoroutineSizdirmaz(t *testing.T) {
	basta := runtime.NumGoroutine()

	eski := NewSink(nil, nil, nil, 8, 4, 10*time.Millisecond)
	eski.Start()
	yeni := NewSink(nil, nil, nil, 8, 4, 10*time.Millisecond)
	yeni.Start()

	eski.Close()
	yeni.Close()

	var son int
	for i := 0; i < 100; i++ {
		son = runtime.NumGoroutine()
		if son <= basta+1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if son > basta+1 {
		t.Errorf("%d goroutine sizdi (basta=%d, sonda=%d)", son-basta, basta, son)
	}
}

// K5: Go'da bir goroutine'deki kurtarilmamis panik TUM sureci oldurur.
// CoreDNS'in kendi recover'i yalnizca ServeDNS cagri yiginini korur, ayri
// goroutine'leri korumaz -- yani sink'teki bir panik evin DNS'ini
// dusururdu.
func TestGuvenliCalistirPanigiYutar(t *testing.T) {
	paniklendi := guvenliCalistir("test", func() {
		panic("kasitli panik")
	})
	if !paniklendi {
		t.Error("panik bildirilmedi")
	}

	// Panik yutuldugu icin buraya ulasabiliyoruz; ulasamasaydik surec
	// coktan olmustu.
	if p := guvenliCalistir("test", func() {}); p {
		t.Error("paniklemeyen fonksiyon icin panik bildirildi")
	}
}

// K4: veritabani acilamazsa querylog artik plugin.Error dondurmuyor, sink
// nil kaliyor. Nil sink uzerindeki her cagri guvenli olmali, yoksa DNS
// yolunda panik olur.
func TestNilSinkGuvenli(t *testing.T) {
	var s *Sink
	s.Start()
	s.Push(storage.Event{QName: "ornek.com"})
	s.Close()
	if w, d, f, k := s.Stats(); w != 0 || d != 0 || f != 0 || k != 0 {
		t.Errorf("nil sink sayaclari sifir olmaliydi: %d %d %d %d", w, d, f, k)
	}
}

// --------------------------------------------------------------------
// udpsayac_test.go
// --------------------------------------------------------------------

// Isletim sisteminin UDP giris hatasi sayaci okunabilmeli. Windows'ta
// (projenin hedef platformu) desteklenmeli; diger platformlarda sessizce
// "desteklenmiyor" donmeli -- DNS'i ya da paneli DURDURMAMALI.
func TestUDPGirisHatalariPlatformaGoreDavranir(t *testing.T) {
	deger, destekleniyor := udpGirisHatalari()

	if runtime.GOOS == "windows" {
		if !destekleniyor {
			t.Errorf("windows'ta UDP sayaci desteklenmeliydi")
		}
		return
	}
	if destekleniyor {
		t.Errorf("%s icin uygulama yok, destekleniyor=false olmaliydi (deger=%d)",
			runtime.GOOS, deger)
	}
}

// Sayac BIRIKIMLI: art arda iki okuma AZALMAMALI. Isletim sistemi
// sayaclari acilistan beri artan degerlerdir; azalan bir deger okuma
// hatasina (yanlis struct hizalamasi gibi) isaret eder ve paneldeki
// "test suresince kac paket dustu" farkini anlamsiz kilardi.
func TestUDPGirisHatalariAzalmaz(t *testing.T) {
	ilk, destekleniyor := udpGirisHatalari()
	if !destekleniyor {
		t.Skip("bu platformda UDP sayaci desteklenmiyor")
	}
	ikinci, _ := udpGirisHatalari()
	if ikinci < ilk {
		t.Errorf("birikimli sayac azaldi: %d -> %d", ilk, ikinci)
	}
}

// --------------------------------------------------------------------
// ulkeonbellek_test.go
// --------------------------------------------------------------------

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

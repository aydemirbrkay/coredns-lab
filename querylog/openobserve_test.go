package querylog

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coredns/caddy"

	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
	"github.com/aydemirbrkay/coredns-lab/storage/observetest"
)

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

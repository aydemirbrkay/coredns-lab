package webpanel

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coredns/caddy"

	"github.com/aydemirbrkay/coredns-lab/redis"
)

// --------------------------------------------------------------------
// setup -- port sahipligi
// --------------------------------------------------------------------

// Panel portunu baskasi tutuyorsa setup sessizce basarili olmamali:
// CoreDNS olu bir panelle acilirsa, hata ancak tarayici acildiginda
// fark edilir.
func TestSetupPortMesgulseHataDoner(t *testing.T) {
	// Isletim sisteminin verdigi bos bir portu, testi boyunca kapatmadan
	// tutuyoruz -- "baskasi zaten dinliyor" durumunu boyle kuruyoruz.
	mesgul, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("test dinleyicisi acilamadi: %v", err)
	}
	defer mesgul.Close()

	c := caddy.NewTestController("dns", "webpanel "+mesgul.Addr().String())
	if err := setup(c); err == nil {
		t.Fatal("port mesgulken setup hata dondurmeliydi, nil dondu")
	}
}

// Port bostayken setup hem hatasiz donmeli hem de panel gercekten
// istek karsilamali -- "hazir" dedigi an hazir olsun.
func TestSetupBosPorttaPanelIstegeCevapVerir(t *testing.T) {
	adres := bosAdresBul(t)

	c := caddy.NewTestController("dns", "webpanel "+adres)
	if err := setup(c); err != nil {
		t.Fatalf("setup: %v", err)
	}

	cevap, err := http.Get("http://" + adres + "/api/katalog")
	if err != nil {
		t.Fatalf("panele istek: %v", err)
	}
	defer cevap.Body.Close()

	if cevap.StatusCode != http.StatusOK {
		t.Errorf("durum kodu = %d, beklenen %d", cevap.StatusCode, http.StatusOK)
	}
}

// bosAdresBul, bos bir portu isletim sisteminden alip hemen birakir.
func bosAdresBul(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("bos port bulunamadi: %v", err)
	}
	adres := l.Addr().String()
	l.Close()
	return adres
}

type sahteOkuyucu struct {
	kayitlar []redis.CanliKayit
	tamam    bool
	istenenN int
}

func (s *sahteOkuyucu) SonKayitlar(ctx context.Context, n int) ([]redis.CanliKayit, bool) {
	s.istenenN = n
	return s.kayitlar, s.tamam
}

func TestHandleSorgularKayitlariJSONDoner(t *testing.T) {
	kayit := redis.CanliKayit{
		Zaman: time.Date(2026, 9, 16, 16, 1, 8, 0, time.UTC),
		Cihaz: "berkay telefon",
		Tip:   "A",
		Alan:  "bag.itunes.apple.com",
		Sonuc: "NOERROR",
		Ipler: []string{"151.101.3.6"},
	}
	okuyucu := &sahteOkuyucu{kayitlar: []redis.CanliKayit{kayit}, tamam: true}

	istek := httptest.NewRequest(http.MethodGet, "/api/sorgular", nil)
	kaydedici := httptest.NewRecorder()
	handleSorgular(okuyucu)(kaydedici, istek)

	if ct := kaydedici.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}

	var donenKayitlar []redis.CanliKayit
	if err := json.Unmarshal(kaydedici.Body.Bytes(), &donenKayitlar); err != nil {
		t.Fatalf("JSON coz: %v, govde: %s", err, kaydedici.Body.String())
	}
	if len(donenKayitlar) != 1 || donenKayitlar[0].Alan != "bag.itunes.apple.com" {
		t.Fatalf("beklenmeyen kayitlar: %+v", donenKayitlar)
	}
	if okuyucu.istenenN != sorgularLimiti {
		t.Errorf("SonKayitlar n=%d ile cagrildi, beklenen %d", okuyucu.istenenN, sorgularLimiti)
	}
}

// Redis'e erisilemezse uc nokta hata degil bos dizi dondurmeli.
func TestHandleSorgularRedisErisilemezBosDiziDoner(t *testing.T) {
	okuyucu := &sahteOkuyucu{tamam: false}

	istek := httptest.NewRequest(http.MethodGet, "/api/sorgular", nil)
	kaydedici := httptest.NewRecorder()
	handleSorgular(okuyucu)(kaydedici, istek)

	if got := kaydedici.Body.String(); got != "[]" {
		t.Errorf("govde = %q, beklenen []", got)
	}
}

func TestHandleSorgularOkuyucuNilIkenBosDiziDoner(t *testing.T) {
	istek := httptest.NewRequest(http.MethodGet, "/api/sorgular", nil)
	kaydedici := httptest.NewRecorder()
	handleSorgular(nil)(kaydedici, istek)

	if got := kaydedici.Body.String(); got != "[]" {
		t.Errorf("govde = %q, beklenen []", got)
	}
}

// --------------------------------------------------------------------
// handleTemizle
// --------------------------------------------------------------------

type sahteTemizleyici struct {
	basarili bool
	cagrildi bool
}

func (s *sahteTemizleyici) Temizle(ctx context.Context) bool {
	s.cagrildi = true
	return s.basarili
}

func TestHandleTemizleBasariliysaTamamTrueDoner(t *testing.T) {
	temizleyici := &sahteTemizleyici{basarili: true}

	istek := httptest.NewRequest(http.MethodPost, "/api/sorgular/temizle", nil)
	kaydedici := httptest.NewRecorder()
	handleTemizle(temizleyici)(kaydedici, istek)

	if !temizleyici.cagrildi {
		t.Fatal("Temizle cagrilmali")
	}
	var govde struct {
		Tamam bool `json:"tamam"`
	}
	if err := json.Unmarshal(kaydedici.Body.Bytes(), &govde); err != nil {
		t.Fatalf("JSON coz: %v, govde: %s", err, kaydedici.Body.String())
	}
	if !govde.Tamam {
		t.Fatal("tamam=true bekleniyordu")
	}
}

func TestHandleTemizleBasarisizsaTamamFalseDoner(t *testing.T) {
	temizleyici := &sahteTemizleyici{basarili: false}

	istek := httptest.NewRequest(http.MethodPost, "/api/sorgular/temizle", nil)
	kaydedici := httptest.NewRecorder()
	handleTemizle(temizleyici)(kaydedici, istek)

	var govde struct {
		Tamam bool `json:"tamam"`
	}
	if err := json.Unmarshal(kaydedici.Body.Bytes(), &govde); err != nil {
		t.Fatalf("JSON coz: %v, govde: %s", err, kaydedici.Body.String())
	}
	if govde.Tamam {
		t.Fatal("tamam=false bekleniyordu")
	}
}

func TestHandleTemizleTemizleyiciNilIkenTamamFalseDoner(t *testing.T) {
	istek := httptest.NewRequest(http.MethodPost, "/api/sorgular/temizle", nil)
	kaydedici := httptest.NewRecorder()
	handleTemizle(nil)(kaydedici, istek)

	var govde struct {
		Tamam bool `json:"tamam"`
	}
	if err := json.Unmarshal(kaydedici.Body.Bytes(), &govde); err != nil {
		t.Fatalf("JSON coz: %v, govde: %s", err, kaydedici.Body.String())
	}
	if govde.Tamam {
		t.Fatal("tamam=false bekleniyordu")
	}
}

func TestHandleTemizleGetIleCagrilirsaReddedilir(t *testing.T) {
	temizleyici := &sahteTemizleyici{basarili: true}

	istek := httptest.NewRequest(http.MethodGet, "/api/sorgular/temizle", nil)
	kaydedici := httptest.NewRecorder()
	handleTemizle(temizleyici)(kaydedici, istek)

	if temizleyici.cagrildi {
		t.Fatal("GET icin Temizle cagrilmamali")
	}
	if kaydedici.Code != http.StatusMethodNotAllowed {
		t.Fatalf("durum kodu = %d, beklenen %d", kaydedici.Code, http.StatusMethodNotAllowed)
	}
}

// --------------------------------------------------------------------
// handleKatalog
// --------------------------------------------------------------------

type sahteKatalogListeleyici struct {
	girdiler []redis.KatalogGirdi
	tamam    bool
}

func (s *sahteKatalogListeleyici) TumKatalog(ctx context.Context) ([]redis.KatalogGirdi, bool) {
	return s.girdiler, s.tamam
}

func TestHandleKatalogGirdileriJSONDoner(t *testing.T) {
	girdi := redis.KatalogGirdi{Alan: "instagram.com", Kategori: "sosyal_medya", Platform: "instagram"}
	listeleyici := &sahteKatalogListeleyici{girdiler: []redis.KatalogGirdi{girdi}, tamam: true}

	istek := httptest.NewRequest(http.MethodGet, "/api/katalog", nil)
	kaydedici := httptest.NewRecorder()
	handleKatalog(listeleyici)(kaydedici, istek)

	var donenGirdiler []redis.KatalogGirdi
	if err := json.Unmarshal(kaydedici.Body.Bytes(), &donenGirdiler); err != nil {
		t.Fatalf("JSON coz: %v, govde: %s", err, kaydedici.Body.String())
	}
	if len(donenGirdiler) != 1 || donenGirdiler[0].Alan != "instagram.com" {
		t.Fatalf("beklenmeyen girdiler: %+v", donenGirdiler)
	}
}

func TestHandleKatalogRedisErisilemezBosDiziDoner(t *testing.T) {
	listeleyici := &sahteKatalogListeleyici{tamam: false}

	istek := httptest.NewRequest(http.MethodGet, "/api/katalog", nil)
	kaydedici := httptest.NewRecorder()
	handleKatalog(listeleyici)(kaydedici, istek)

	if got := kaydedici.Body.String(); got != "[]" {
		t.Errorf("govde = %q, beklenen []", got)
	}
}

func TestHandleKatalogListeleyiciNilIkenBosDiziDoner(t *testing.T) {
	istek := httptest.NewRequest(http.MethodGet, "/api/katalog", nil)
	kaydedici := httptest.NewRecorder()
	handleKatalog(nil)(kaydedici, istek)

	if got := kaydedici.Body.String(); got != "[]" {
		t.Errorf("govde = %q, beklenen []", got)
	}
}

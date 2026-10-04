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
// setup -- Corefile ayristirma (parse)
// --------------------------------------------------------------------

// "redis" alt ayari verilmezse kural/sorgukaydi ile AYNI varsayilan
// kullanilmali -- eskiden webpanel bu adresi SABIT kodluyordu (bulgu Ö8).
func TestSetupVarsayilanRedisAdresi(t *testing.T) {
	c := caddy.NewTestController("dns", "webpanel "+bosAdresBul(t))
	a, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if a.redisAdresi != redis.VarsayilanAdres {
		t.Errorf("redisAdresi = %q, beklenen %q", a.redisAdresi, redis.VarsayilanAdres)
	}
}

// "webpanel ADRES { redis HOST:PORT }" ile farkli bir Redis'e isaret
// edilebilmeli -- "kural { redis BASKA-ADRES }" ile yapilandirilmis bir
// dagitimda panel ONU gormeli, varsayilani degil.
func TestSetupRedisAltAyari(t *testing.T) {
	c := caddy.NewTestController("dns", `webpanel `+bosAdresBul(t)+` {
    redis 10.0.0.5:6380
}`)
	a, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if a.redisAdresi != "10.0.0.5:6380" {
		t.Errorf("redisAdresi = %q, beklenen %q", a.redisAdresi, "10.0.0.5:6380")
	}
}

// "host AD" alt ayari birikmeli (guvenlikSarmalayici'nin Host denetimine
// gider).
func TestSetupHostAltAyari(t *testing.T) {
	c := caddy.NewTestController("dns", `webpanel `+bosAdresBul(t)+` {
    host panel.ic.ornek.com
    host panel2.ic.ornek.com
}`)
	a, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(a.hostlar) != 2 || a.hostlar[0] != "panel.ic.ornek.com" || a.hostlar[1] != "panel2.ic.ornek.com" {
		t.Errorf("hostlar = %v", a.hostlar)
	}
}

func TestSetupBilinmeyenAltAyarHataVerir(t *testing.T) {
	c := caddy.NewTestController("dns", `webpanel `+bosAdresBul(t)+` {
    bilinmeyen deger
}`)
	if _, err := parse(c); err == nil {
		t.Fatal("bilinmeyen alt ayar icin hata beklenirdi, nil dondu")
	}
}

// --------------------------------------------------------------------
// panelSunucusu -- dinleyici yasam dongusu
//
// Dinleyicinin acilip kapanmasi c.OnStartup/c.OnShutdown kancalarina
// BAGLI (metrics eklentisinin deseni, bkz. setup.go). caddy.NewTestController
// bu kancalari GERCEKTEN CALISTIRMAZ (yalnizca kaydeder) -- bu yuzden
// CoreDNS'in kendi metrics eklentisinin test dosyasindaki gibi, buradaki
// testler setup(c) UZERINDEN DEGIL, panelSunucusu.baslat()/.kapat()
// UZERINDEN DOGRUDAN calisir.
// --------------------------------------------------------------------

// Panel portunu baskasi tutuyorsa baslat() sessizce basarili olmamali:
// CoreDNS olu bir panelle acilirsa, hata ancak tarayici acildiginda
// fark edilir. c.OnStartup'a kaydedilen bu fonksiyonun hatasi CoreDNS'in
// KENDI acilisini da durdurur (caddy.startWithListenerFds).
func TestSetupPortMesgulseHataDoner(t *testing.T) {
	// Isletim sisteminin verdigi bos bir portu, testi boyunca kapatmadan
	// tutuyoruz -- "baskasi zaten dinliyor" durumunu boyle kuruyoruz.
	mesgul, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("test dinleyicisi acilamadi: %v", err)
	}
	defer mesgul.Close()

	p := &panelSunucusu{adres: mesgul.Addr().String(), handler: http.NotFoundHandler()}
	if err := p.baslat(); err == nil {
		t.Fatal("port mesgulken baslat() hata dondurmeliydi, nil dondu")
	}
}

// Port bostayken baslat() hem hatasiz donmeli hem de panel gercekten
// istek karsilamali -- "hazir" dedigi an hazir olsun.
func TestSetupBosPorttaPanelIstegeCevapVerir(t *testing.T) {
	adres := bosAdresBul(t)

	p := &panelSunucusu{adres: adres, handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})}
	if err := p.baslat(); err != nil {
		t.Fatalf("baslat: %v", err)
	}
	t.Cleanup(func() { p.kapat() })

	cevap, err := http.Get("http://" + adres + "/herhangi-bir-yol")
	if err != nil {
		t.Fatalf("panele istek: %v", err)
	}
	defer cevap.Body.Close()

	if cevap.StatusCode != http.StatusOK {
		t.Errorf("durum kodu = %d, beklenen %d", cevap.StatusCode, http.StatusOK)
	}
}

// Yeniden yukleme (reload) senaryosu: ESKI ornegin OnShutdown'u AYNI
// portu serbest birakmali, YENI ornegin baslat()'i onu hatasiz alabilmeli.
// Eskiden bu kanca HIC YOKTU: ikinci bir setup cagrisi "bind: ... yalnizca
// bir kullanima izin veriliyor" hatasiyla cakisiyordu (bulgu Ö7).
func TestYasamDongusuIkinciSetupPortCakismasiz(t *testing.T) {
	adres := bosAdresBul(t)

	p1 := &panelSunucusu{adres: adres, handler: http.NotFoundHandler()}
	if err := p1.baslat(); err != nil {
		t.Fatalf("ilk baslat: %v", err)
	}
	if err := p1.kapat(); err != nil {
		t.Fatalf("kapat: %v", err)
	}

	// reuseport.Listen Windows'ta SADECE net.Listen'a sarmalar (SO_REUSEPORT
	// yalnizca unix ailesinde ayarlanir -- coredns/plugin/pkg/reuseport'un
	// derleme etiketlerine bkz.): Close() SONRASI portun isletim sistemi
	// tarafindan GERCEKTEN serbest birakilmasi Windows'ta bir-iki tur
	// surebiliyor (bu test bazen "address already in use" ile flaky
	// cikiyordu). Gercek bir CoreDNS reload'u da bu kisa gecikmeye TABI;
	// test bunu KISA bir yeniden deneme ile tolere ediyor.
	p2 := &panelSunucusu{adres: adres, handler: http.NotFoundHandler()}
	var err error
	for deneme := 0; deneme < 20; deneme++ {
		if err = p2.baslat(); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("kapattiktan sonra AYNI portta ikinci baslat basarisiz oldu (bulgu Ö7): %v", err)
	}
	t.Cleanup(func() { p2.kapat() })
}

// caddy.Instance.Restart() (caddy.go) sirasi SABIT: ONCE ESKI ornegin
// OnRestart kancalari, SONRA YENI ornek kurulur (bu YENI ornegin
// OnStartup kancalarini CAGIRIR), ANCAK BUNDAN SONRA eski ornegin
// OnShutdown kancalari calisir. Yani "baslat OnStartup'ta, kapat
// OnShutdown'da" deseni (final inceleme oncesi) YANLIS SIRALANIYORDU:
// YENI ornek baslamaya calisirken ESKI dinleyici HALA ACIKTI. Bu test
// o YANLIS sirayi BILEREK kurup basarisiz oldugunu, SONRA DOGRU sirayla
// (once kapat, sonra baslat -- simdiki OnRestart/OnStartup eslestirmesi)
// basarili oldugunu gosteriyor.
func TestYenidenYuklemeSirasiOnemli(t *testing.T) {
	adres := bosAdresBul(t)

	p1 := &panelSunucusu{adres: adres, handler: http.NotFoundHandler()}
	if err := p1.baslat(); err != nil {
		t.Fatalf("ilk baslat: %v", err)
	}

	// YANLIS sira (eski OnStartup+OnShutdown deseni): YENI ornek,
	// ESKI dinleyici HENUZ KAPANMADAN bind etmeye calisir -- basarisiz
	// OLMALI.
	p2 := &panelSunucusu{adres: adres, handler: http.NotFoundHandler()}
	if err := p2.baslat(); err == nil {
		p2.kapat()
		t.Fatal("ESKI dinleyici acikken AYNI porta ikinci bind basarili oldu -- bu test ortami SO_REUSEPORT/SO_REUSEADDR davranisi beklenenden farkli, test gecersiz")
	}

	// DOGRU sira (simdiki OnRestart/OnStartup deseni): ESKI ornek ONCE
	// kapanir, SONRA yeni ornek bind eder.
	if err := p1.kapat(); err != nil {
		t.Fatalf("kapat: %v", err)
	}
	var err error
	for deneme := 0; deneme < 20; deneme++ {
		if err = p2.baslat(); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("eski ornek kapatildiktan SONRA bile ikinci baslat basarisiz oldu: %v", err)
	}
	t.Cleanup(func() { p2.kapat() })
}

// OnRestartFailed, basarisiz bir yeniden yuklemeden sonra AYNI
// panelSunucusu uzerinde baslat()'i YENIDEN cagirir (setup.go). Bu,
// srv alaninin HER baslat() cagrisinda TAZE kurulmasina bagli: Go'nun
// http.Server'i Shutdown()'dan SONRA yeniden Serve edilemez.
func TestOnRestartFailedSonrasiAyniOrnekYenidenBaslar(t *testing.T) {
	adres := bosAdresBul(t)
	p := &panelSunucusu{adres: adres, handler: http.NotFoundHandler()}

	if err := p.baslat(); err != nil {
		t.Fatalf("ilk baslat: %v", err)
	}
	if err := p.kapat(); err != nil { // OnRestart simulasyonu
		t.Fatalf("kapat: %v", err)
	}

	// OnRestartFailed simulasyonu: AYNI p uzerinde baslat() TEKRAR
	// cagrilir (yeniden yukleme basarisiz oldugu icin eski ornek
	// hizmete GERI doner).
	var err error
	for deneme := 0; deneme < 20; deneme++ {
		if err = p.baslat(); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("OnRestartFailed sonrasi AYNI ornek yeniden baslatilamadi: %v", err)
	}
	t.Cleanup(func() { p.kapat() })

	cevap, err := http.Get("http://" + adres + "/")
	if err != nil {
		t.Fatalf("yeniden baslatilan sunucuya istek: %v", err)
	}
	defer cevap.Body.Close()
	if cevap.StatusCode != http.StatusNotFound {
		t.Errorf("durum kodu = %d, beklenen %d (http.NotFoundHandler)", cevap.StatusCode, http.StatusNotFound)
	}
}

// --------------------------------------------------------------------
// setup -- Redis'e erisilemedigi tam yasam dongusu uzerinden dogrulanir.
// Canli bir Redis'e DEGIL, kasitli olarak KAPALI (bosAdresBul) bir porta
// isaret edilir -- gelistirme makinesinde TESADUFEN acik bir Redis
// olmasina BAGIMLI olmayan, DETERMINISTIK bir test (test kalitesi
// bulgusu).
// --------------------------------------------------------------------

func TestSetupTamYasamDongusuRedisErisilemezdeyken503(t *testing.T) {
	c := caddy.NewTestController("dns", `webpanel `+bosAdresBul(t)+` {
    redis `+bosAdresBul(t)+`
}`)
	a, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	istemci := redis.Yeni(a.redisAdresi)
	mux := http.NewServeMux()
	uclariBagla(mux, istemci, http.NotFoundHandler())

	p := &panelSunucusu{adres: a.adres, handler: guvenlikSarmalayici(a.hostlar, mux)}
	if err := p.baslat(); err != nil {
		t.Fatalf("baslat: %v", err)
	}
	t.Cleanup(func() { p.kapat() })

	// /api/katalog bilerek KULLANILMAZ: o uc (handleKatalog) Redis
	// erisilemezse de HER ZAMAN 200+[] doner (yukaridaki "Ortak ilke"
	// yorumuna bkz.) -- Ö2'nin 503 ayrimi SADECE /api/kurallar,
	// /api/gruplar, /api/zamanplanlari icin (parcaUcu uzerinden).
	cevap, err := http.Get("http://" + a.adres + "/api/kurallar")
	if err != nil {
		t.Fatalf("panele istek: %v", err)
	}
	defer cevap.Body.Close()

	if cevap.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("durum kodu = %d, beklenen %d", cevap.StatusCode, http.StatusServiceUnavailable)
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

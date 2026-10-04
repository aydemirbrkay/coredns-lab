package webpanel

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aydemirbrkay/coredns-lab/kural"
	"github.com/aydemirbrkay/coredns-lab/redis"
)

// sahteDepo, kural.Depo arayuzunu bellekte karsilar. okuHatasi ayarlanirsa
// UC okuma metodu da bu hatayi doner -- "Redis'e erisilemedi" (503)
// senaryosunu "kayit yok" (varMi=false, err=nil, 200+bos) senaryosundan
// AYRI test edebilmek icin (bulgu Ö2).
type sahteDepo struct {
	govde      []byte
	varMi      bool
	okuHatasi  error
	yazHatasi  error
	sonYazilan []byte

	gruplar, planlar, sonGruplar, sonPlanlar []byte
}

func (s *sahteDepo) ProfilJSON(ctx context.Context) ([]byte, bool, error) {
	if s.okuHatasi != nil {
		return nil, false, s.okuHatasi
	}
	return s.govde, s.varMi, nil
}
func (s *sahteDepo) ProfilJSONYaz(ctx context.Context, veri []byte) error {
	if s.yazHatasi != nil {
		return s.yazHatasi
	}
	s.sonYazilan = veri
	return nil
}

func (s *sahteDepo) GruplarJSON(context.Context) ([]byte, bool, error) {
	if s.okuHatasi != nil {
		return nil, false, s.okuHatasi
	}
	return s.gruplar, s.gruplar != nil, nil
}
func (s *sahteDepo) GruplarJSONYaz(_ context.Context, veri []byte) error {
	if s.yazHatasi != nil {
		return s.yazHatasi
	}
	s.sonGruplar = veri
	return nil
}
func (s *sahteDepo) PlanlarJSON(context.Context) ([]byte, bool, error) {
	if s.okuHatasi != nil {
		return nil, false, s.okuHatasi
	}
	return s.planlar, s.planlar != nil, nil
}
func (s *sahteDepo) PlanlarJSONYaz(_ context.Context, veri []byte) error {
	if s.yazHatasi != nil {
		return s.yazHatasi
	}
	s.sonPlanlar = veri
	return nil
}

func TestHandleKurallarGetProfilDoner(t *testing.T) {
	depo := &sahteDepo{govde: []byte(`{"ad":"varsayilan","kurallar":[]}`), varMi: true}

	istek := httptest.NewRequest(http.MethodGet, "/api/kurallar", nil)
	kaydedici := httptest.NewRecorder()
	handleKurallar(depo)(kaydedici, istek)

	if got := kaydedici.Body.String(); got != `{"ad":"varsayilan","kurallar":[]}` {
		t.Errorf("govde = %q", got)
	}
}

func TestHandleKurallarGetProfilYoksaBosProfilDoner(t *testing.T) {
	depo := &sahteDepo{varMi: false}

	istek := httptest.NewRequest(http.MethodGet, "/api/kurallar", nil)
	kaydedici := httptest.NewRecorder()
	handleKurallar(depo)(kaydedici, istek)

	if got := kaydedici.Body.String(); got != bosProfilJSON {
		t.Errorf("govde = %q, beklenen bos profil", got)
	}
}

func TestHandleKurallarGetDepoNilIkenBosProfilDoner(t *testing.T) {
	istek := httptest.NewRequest(http.MethodGet, "/api/kurallar", nil)
	kaydedici := httptest.NewRecorder()
	handleKurallar(nil)(kaydedici, istek)

	if got := kaydedici.Body.String(); got != bosProfilJSON {
		t.Errorf("govde = %q", got)
	}
}

func TestHandleKurallarPostGecerliProfiliKaydeder(t *testing.T) {
	depo := &sahteDepo{}
	govde := `{"ad":"varsayilan","kurallar":[{"id":1,"ad":"k","aksiyon":"allow","kosul":{"combinator":"and","rules":[{"field":"domain","operator":"=","value":"a.com"}]}}]}`

	istek := httptest.NewRequest(http.MethodPost, "/api/kurallar", strings.NewReader(govde))
	istek.Header.Set("Content-Type", "application/json")
	kaydedici := httptest.NewRecorder()
	handleKurallar(depo)(kaydedici, istek)

	if kaydedici.Code != http.StatusOK {
		t.Fatalf("durum kodu = %d, govde: %s", kaydedici.Code, kaydedici.Body.String())
	}
	if depo.sonYazilan == nil {
		t.Fatal("Redis'e yazilmis olmali")
	}
}

func TestHandleKurallarPostGecersizGovde400Doner(t *testing.T) {
	depo := &sahteDepo{}
	govde := `{"ad":"x","kurallar":[{"id":1,"ad":"k","aksiyon":"GECERSIZ","kosul":{"combinator":"and","rules":[]}}]}`

	istek := httptest.NewRequest(http.MethodPost, "/api/kurallar", strings.NewReader(govde))
	istek.Header.Set("Content-Type", "application/json")
	kaydedici := httptest.NewRecorder()
	handleKurallar(depo)(kaydedici, istek)

	if kaydedici.Code != http.StatusBadRequest {
		t.Fatalf("durum kodu = %d, beklenen %d", kaydedici.Code, http.StatusBadRequest)
	}
	if depo.sonYazilan != nil {
		t.Fatal("gecersiz govde Redis'e YAZILMAMALIYDI")
	}
}

func TestHandleKurallarPostDepoNilIken503Doner(t *testing.T) {
	istek := httptest.NewRequest(http.MethodPost, "/api/kurallar", strings.NewReader(`{}`))
	istek.Header.Set("Content-Type", "application/json")
	kaydedici := httptest.NewRecorder()
	handleKurallar(nil)(kaydedici, istek)

	if kaydedici.Code != http.StatusServiceUnavailable {
		t.Fatalf("durum kodu = %d, beklenen %d", kaydedici.Code, http.StatusServiceUnavailable)
	}
}

// GET okuma hatasi (Redis'e erisilemedi) 503 donmeli -- "kayit yok"
// (varMi=false, err=nil, 200+bos profil) ile AYNI govdeyi dondurup
// Redis cokmusken yapilan bir kaydin KAYITLI VERIYI SILMIS gibi
// gorunmesine yol acmamali (bulgu Ö2).
func TestGetRedisHatasi503(t *testing.T) {
	depo := &sahteDepo{okuHatasi: errors.New("dial tcp 10.0.0.5:6379: i/o timeout")}

	istek := httptest.NewRequest(http.MethodGet, "/api/kurallar", nil)
	kaydedici := httptest.NewRecorder()
	handleKurallar(depo)(kaydedici, istek)

	if kaydedici.Code != http.StatusServiceUnavailable {
		t.Fatalf("durum kodu = %d, beklenen %d, govde: %s", kaydedici.Code, http.StatusServiceUnavailable, kaydedici.Body.String())
	}
	if got := kaydedici.Body.String(); got != `{"hata":"redis okunamadi"}` {
		t.Errorf("govde = %q", got)
	}
}

// Redis'e YAZMA hatasi da 503 donmeli, ve ic hata metni (orn. Redis'in
// dial adresi/zaman asimi ayrintisi) istemciye SIZMAMALI -- yalnizca
// loga gitmeli (bulgu 3a).
func TestKayitRedisYazmaHatasi503IcMetinSizmaz(t *testing.T) {
	hassasMetin := "dial tcp 10.0.0.5:6379: i/o timeout"
	depo := &sahteDepo{yazHatasi: errors.New(hassasMetin)}
	govde := `{"ad":"varsayilan","kurallar":[{"id":1,"ad":"k","aksiyon":"allow","kosul":{"combinator":"and","rules":[{"field":"domain","operator":"=","value":"a.com"}]}}]}`

	istek := httptest.NewRequest(http.MethodPost, "/api/kurallar", strings.NewReader(govde))
	istek.Header.Set("Content-Type", "application/json")
	kaydedici := httptest.NewRecorder()
	handleKurallar(depo)(kaydedici, istek)

	if kaydedici.Code != http.StatusServiceUnavailable {
		t.Fatalf("durum kodu = %d, beklenen %d, govde: %s", kaydedici.Code, http.StatusServiceUnavailable, kaydedici.Body.String())
	}
	if govde := kaydedici.Body.String(); strings.Contains(govde, hassasMetin) || strings.Contains(govde, "10.0.0.5") {
		t.Fatalf("ic hata metni istemciye sizdi: %q", govde)
	}
	if kaydedici.Body.String() != `{"hata":"redis okunamadi"}` {
		t.Errorf("govde = %q", kaydedici.Body.String())
	}
}

// Depo ic kaydet() HATASI gercekten ErrDepoYazilamadi'ya SARILI mi --
// parcaUcu'nun 503/400 ayrimi bu sentinel'e dayaniyor, yanlis sarilirsa
// yazma hatasi 400'e DUSEBILIR (kullanicinin govdesiyle ilgisiymis gibi).
func TestKayitYazmaHatasiErrDepoYazilamadiSariyor(t *testing.T) {
	depo := &sahteDepo{yazHatasi: errors.New("baglanti koptu")}
	govde := `{"ad":"varsayilan","kurallar":[{"id":1,"ad":"k","aksiyon":"allow","kosul":{"combinator":"and","rules":[{"field":"domain","operator":"=","value":"a.com"}]}}]}`

	err := kural.ProfilKaydet(context.Background(), depo, []byte(govde))
	if !errors.Is(err, kural.ErrDepoYazilamadi) {
		t.Fatalf("ProfilKaydet hatasi ErrDepoYazilamadi'ya sarili degil: %v", err)
	}
}

func TestHandleKurallarDeleteMethodNotAllowed(t *testing.T) {
	depo := &sahteDepo{}
	istek := httptest.NewRequest(http.MethodDelete, "/api/kurallar", nil)
	kaydedici := httptest.NewRecorder()
	handleKurallar(depo)(kaydedici, istek)

	if kaydedici.Code != http.StatusMethodNotAllowed {
		t.Fatalf("durum kodu = %d, beklenen %d", kaydedici.Code, http.StatusMethodNotAllowed)
	}
}

// CSRF: panel 127.0.0.1'de ama o makinede acilan HERHANGI bir web sayfasi
// fetch(..., {mode:'no-cors'}) ile text/plain govde POST edebilir --
// tarayici bunu on-kontrolsuz ("simple request") gonderir. Kural govdesi
// "yonlendir" icerebildigi icin bu, agin DNS'ini saldirganin IP'sine
// cevirmek demek. application/json disi icerik tipi reddedilmeli.
func TestHandleKurallarPostJSONOlmayanIcerikTipi415Doner(t *testing.T) {
	depo := &sahteDepo{}
	govde := `{"ad":"varsayilan","kurallar":[{"id":1,"ad":"k","aksiyon":"allow","kosul":{"combinator":"and","rules":[{"field":"domain","operator":"=","value":"a.com"}]}}]}`

	istek := httptest.NewRequest(http.MethodPost, "/api/kurallar", strings.NewReader(govde))
	istek.Header.Set("Content-Type", "text/plain;charset=UTF-8")
	kaydedici := httptest.NewRecorder()
	handleKurallar(depo)(kaydedici, istek)

	if kaydedici.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("durum kodu = %d, beklenen %d", kaydedici.Code, http.StatusUnsupportedMediaType)
	}
	if depo.sonYazilan != nil {
		t.Fatal("JSON olmayan icerik tipiyle gelen govde Redis'e YAZILMAMALIYDI")
	}
}

type sahteUlkeOkuyucu struct {
	dagilim []redis.UlkeSayisi
	alanlar []string
	ulkeler []string
	sonKod  string
	sonN    int
	sonAlan string
}

func (s *sahteUlkeOkuyucu) UlkeDagilimi(context.Context) ([]redis.UlkeSayisi, bool) {
	return s.dagilim, true
}
func (s *sahteUlkeOkuyucu) UlkeAlanlari(_ context.Context, kod string, n int) ([]string, bool) {
	s.sonKod, s.sonN = kod, n
	return s.alanlar, true
}
func (s *sahteUlkeOkuyucu) AlanUlkeleri(_ context.Context, alan string) ([]string, bool) {
	s.sonAlan = alan
	return s.ulkeler, true
}

func getIstegi(t *testing.T, h http.HandlerFunc, yol string) *httptest.ResponseRecorder {
	t.Helper()
	kaydedici := httptest.NewRecorder()
	h(kaydedici, httptest.NewRequest(http.MethodGet, yol, nil))
	return kaydedici
}

func TestHandleUlkelerDagilimDoner(t *testing.T) {
	o := &sahteUlkeOkuyucu{dagilim: []redis.UlkeSayisi{{Ulke: "DE", AlanSayisi: 3}}}
	k := getIstegi(t, handleUlkeler(o), "/api/ulkeler")
	if govde := strings.TrimSpace(k.Body.String()); govde != `[{"ulke":"DE","alan_sayisi":3}]` {
		t.Fatalf("govde = %s", govde)
	}
}

// Kod kucuk harfle gelse de Redis anahtarlari BUYUK harfli: normallestirilir.
func TestHandleUlkelerKodIcinAlanlariDoner(t *testing.T) {
	o := &sahteUlkeOkuyucu{alanlar: []string{"a.com"}}
	k := getIstegi(t, handleUlkeler(o), "/api/ulkeler/de?n=5")
	if o.sonKod != "DE" || o.sonN != 5 {
		t.Fatalf("okuyucuya kod=%q n=%d gitti", o.sonKod, o.sonN)
	}
	if govde := strings.TrimSpace(k.Body.String()); govde != `["a.com"]` {
		t.Fatalf("govde = %s", govde)
	}
}

func TestHandleUlkelerNVerilmezse100(t *testing.T) {
	o := &sahteUlkeOkuyucu{}
	getIstegi(t, handleUlkeler(o), "/api/ulkeler/DE")
	if o.sonN != 100 {
		t.Fatalf("n = %d, beklenen 100", o.sonN)
	}
}

func TestHandleUlkelerGecersizKod400(t *testing.T) {
	if k := getIstegi(t, handleUlkeler(&sahteUlkeOkuyucu{}), "/api/ulkeler/deu"); k.Code != http.StatusBadRequest {
		t.Fatalf("durum = %d, beklenen 400", k.Code)
	}
}

func TestHandleUlkelerOkuyucuNilIkenBosDizi(t *testing.T) {
	if govde := strings.TrimSpace(getIstegi(t, handleUlkeler(nil), "/api/ulkeler").Body.String()); govde != "[]" {
		t.Fatalf("govde = %s", govde)
	}
}

func TestHandleAlanUlkeNormallestirir(t *testing.T) {
	o := &sahteUlkeOkuyucu{ulkeler: []string{"DE"}}
	k := getIstegi(t, handleAlanUlke(o), "/api/alan-ulke?alan=A.COM.")
	if o.sonAlan != "a.com" {
		t.Fatalf("okuyucuya alan=%q gitti", o.sonAlan)
	}
	if govde := strings.TrimSpace(k.Body.String()); govde != `{"alan":"a.com","ulkeler":["DE"]}` {
		t.Fatalf("govde = %s", govde)
	}
}

func TestHandleAlanUlkeAlanYoksa400(t *testing.T) {
	if k := getIstegi(t, handleAlanUlke(&sahteUlkeOkuyucu{}), "/api/alan-ulke"); k.Code != http.StatusBadRequest {
		t.Fatalf("durum = %d, beklenen 400", k.Code)
	}
}

func postIstegi(t *testing.T, h http.HandlerFunc, yol, govde, tip string) *httptest.ResponseRecorder {
	t.Helper()
	istek := httptest.NewRequest(http.MethodPost, yol, strings.NewReader(govde))
	istek.Header.Set("Content-Type", tip)
	kaydedici := httptest.NewRecorder()
	h(kaydedici, istek)
	return kaydedici
}

// Redis'e erisilemezse (okuHatasi) 503 doner -- "kayit yok" (bos dizi,
// zaten handleKurallar/handleZamanPlanlari testlerinde kapsanan AYNI
// parcaUcu davranisi) ile KARISTIRILMAMALI (bulgu Ö2).
func TestHandleGruplarGetRedisHatasi503(t *testing.T) {
	depo := &sahteDepo{okuHatasi: errors.New("dial tcp 10.0.0.5:6379: i/o timeout")}
	k := getIstegi(t, handleGruplar(depo), "/api/gruplar")
	if k.Code != http.StatusServiceUnavailable {
		t.Fatalf("durum kodu = %d, beklenen %d", k.Code, http.StatusServiceUnavailable)
	}
}

func TestHandleGruplarPostGecerliListeyiYazar(t *testing.T) {
	depo := &sahteDepo{}
	k := postIstegi(t, handleGruplar(depo), "/api/gruplar", `[{"id":1,"ad":"misafir","uyeler":["10.0.0.0/24"]}]`, "application/json")
	if k.Code != http.StatusOK || !strings.Contains(string(depo.sonGruplar), "misafir") {
		t.Fatalf("durum=%d yazilan=%s", k.Code, depo.sonGruplar)
	}
}

func TestHandleGruplarPostBozukUye400(t *testing.T) {
	depo := &sahteDepo{}
	k := postIstegi(t, handleGruplar(depo), "/api/gruplar", `[{"id":1,"ad":"a","uyeler":["kotu"]}]`, "application/json")
	if k.Code != http.StatusBadRequest || depo.sonGruplar != nil {
		t.Fatalf("durum=%d yazilan=%s, beklenen 400/hicbir sey", k.Code, depo.sonGruplar)
	}
}

func TestHandleGruplarPostJSONOlmayan415(t *testing.T) {
	k := postIstegi(t, handleGruplar(&sahteDepo{}), "/api/gruplar", `[]`, "text/plain")
	if k.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("durum = %d, beklenen 415", k.Code)
	}
}

func TestHandleZamanPlanlariPostGecerliListeyiYazar(t *testing.T) {
	depo := &sahteDepo{}
	govde := `[{"id":1,"ad":"ders","tur":"tekil","gunler":["pzt"],"baslangic":"08:30","bitis":"16:00"}]`
	k := postIstegi(t, handleZamanPlanlari(depo), "/api/zamanplanlari", govde, "application/json")
	if k.Code != http.StatusOK || !strings.Contains(string(depo.sonPlanlar), "ders") {
		t.Fatalf("durum=%d yazilan=%s govde=%s", k.Code, depo.sonPlanlar, k.Body.String())
	}
}

func TestHandleZamanPlanlariGetDepoNilIkenBosDizi(t *testing.T) {
	if govde := getIstegi(t, handleZamanPlanlari(nil), "/api/zamanplanlari").Body.String(); govde != "[]" {
		t.Fatalf("govde = %q", govde)
	}
}

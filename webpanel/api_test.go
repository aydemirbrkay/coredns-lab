package webpanel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// sahteDepo, kural.Depo arayuzunu bellekte karsilar.
type sahteDepo struct {
	govde      []byte
	varMi      bool
	yazHatasi  error
	sonYazilan []byte
}

func (s *sahteDepo) ProfilJSON(ctx context.Context) ([]byte, bool) {
	return s.govde, s.varMi
}
func (s *sahteDepo) ProfilJSONYaz(ctx context.Context, veri []byte) error {
	if s.yazHatasi != nil {
		return s.yazHatasi
	}
	s.sonYazilan = veri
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

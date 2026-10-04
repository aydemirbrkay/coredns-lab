package webpanel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aydemirbrkay/coredns-lab/redis"
)

// --------------------------------------------------------------------
// guvenlikSarmalayici -- guvenlik basliklari + Host denetimi
// --------------------------------------------------------------------

func TestGuvenlikBasliklari(t *testing.T) {
	iç := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	h := guvenlikSarmalayici(nil, iç)

	istek := httptest.NewRequest(http.MethodGet, "/api/katalog", nil)
	istek.Host = "127.0.0.1"
	kaydedici := httptest.NewRecorder()
	h.ServeHTTP(kaydedici, istek)

	gerekli := map[string]string{
		"X-Frame-Options":         "DENY",
		"Content-Security-Policy": "frame-ancestors 'none'",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
	}
	for baslik, beklenen := range gerekli {
		if got := kaydedici.Header().Get(baslik); got != beklenen {
			t.Errorf("%s = %q, beklenen %q", baslik, got, beklenen)
		}
	}
}

// Saldirganin kontrol ettigi bir alan adi DNS rebinding ile 127.0.0.1'e
// cozulse bile, Host basligi o alan adini tasir (tarayici bunu
// DEGISTIRMEZ) -- bu, izinli listede OLMAYAN bir Host'u reddetmeli
// (bulgu Ö10).
func TestYabanciHost421(t *testing.T) {
	iç := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	h := guvenlikSarmalayici(nil, iç)

	istek := httptest.NewRequest(http.MethodGet, "/api/katalog", nil)
	istek.Host = "saldirgan.ornek.com"
	kaydedici := httptest.NewRecorder()
	h.ServeHTTP(kaydedici, istek)

	if kaydedici.Code != http.StatusMisdirectedRequest {
		t.Fatalf("durum kodu = %d, beklenen %d", kaydedici.Code, http.StatusMisdirectedRequest)
	}
}

// localhost, IP literalleri ve webpanel { host AD } ile yapilandirilmis
// adlar KABUL edilmeli.
func TestGecerliHostlarKabulEdilir(t *testing.T) {
	durumlar := []struct {
		host   string
		izinli []string
	}{
		{"localhost:8080", nil},
		{"127.0.0.1:8080", nil},
		{"[::1]:8080", nil},
		{"panel.ic.ornek.com", []string{"panel.ic.ornek.com"}},
	}
	for _, d := range durumlar {
		if !hostGecerliMi(d.host, d.izinli) {
			t.Errorf("hostGecerliMi(%q, %v) = false, beklenen true", d.host, d.izinli)
		}
	}
}

// --------------------------------------------------------------------
// saltOkunur -- GET/HEAD disinda her metot 405 + Allow
// --------------------------------------------------------------------

func TestSaltOkunurUcMetot405Allow(t *testing.T) {
	cagrildi := false
	h := saltOkunur(func(w http.ResponseWriter, r *http.Request) { cagrildi = true })

	for _, metot := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		cagrildi = false
		istek := httptest.NewRequest(metot, "/api/katalog", nil)
		kaydedici := httptest.NewRecorder()
		h(kaydedici, istek)

		if kaydedici.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: durum kodu = %d, beklenen %d", metot, kaydedici.Code, http.StatusMethodNotAllowed)
		}
		if got := kaydedici.Header().Get("Allow"); got != "GET, HEAD" {
			t.Errorf("%s: Allow = %q, beklenen %q", metot, got, "GET, HEAD")
		}
		if cagrildi {
			t.Errorf("%s: ic handler cagrilmamaliydi", metot)
		}
	}
}

// --------------------------------------------------------------------
// handleUlkeler -- yol katiligi
// --------------------------------------------------------------------

type sahteUlkeOkuyucuBos struct{}

func (sahteUlkeOkuyucuBos) UlkeDagilimi(context.Context) ([]redis.UlkeSayisi, bool) { return nil, true }
func (sahteUlkeOkuyucuBos) UlkeAlanlari(context.Context, string, int) ([]string, bool) {
	return nil, true
}
func (sahteUlkeOkuyucuBos) AlanUlkeleri(context.Context, string) ([]string, bool) { return nil, true }

func TestUlkeYoluKatı(t *testing.T) {
	h := handleUlkeler(sahteUlkeOkuyucuBos{})

	durumlar := []struct {
		yol           string
		beklenenDurum int
	}{
		{"/api/ulkeler/DE", http.StatusOK},
		{"/api/ulkeler/de", http.StatusOK},
		// Sondaki "/" artik gecerli bir kodu gizlemiyor -- eskiden
		// Trim(cutset) bunu sessizce "/api/ulkeler/de"ye indirgerdi.
		{"/api/ulkeler/de/", http.StatusNotFound},
		// Tek harf / uc harf gecersiz.
		{"/api/ulkeler/d", http.StatusBadRequest},
		{"/api/ulkeler/deu", http.StatusBadRequest},
		// ASCII olmayan "noktasiz i" (U+0131) "I"ye BUYUMEMELI.
		{"/api/ulkeler/ıt", http.StatusBadRequest},
	}
	for _, d := range durumlar {
		istek := httptest.NewRequest(http.MethodGet, d.yol, nil)
		kaydedici := httptest.NewRecorder()
		h(kaydedici, istek)
		if kaydedici.Code != d.beklenenDurum {
			t.Errorf("%s: durum kodu = %d, beklenen %d", d.yol, kaydedici.Code, d.beklenenDurum)
		}
	}
}

// --------------------------------------------------------------------
// uclariBagla -- tum yollarin TEK yerde dogru handler'a baglandigini
// dogrulayan rota testi (handler'lari TEKER TEKER degil, gercek mux
// uzerinden).
// --------------------------------------------------------------------

func TestUclariBaglaYolYonlendirmesi(t *testing.T) {
	// Redis'e gercekten baglanilmiyor: her istek baglanti hatasiyla
	// (dial tcp ...) 503'e duser -- bu testin amaci YONLENDIRME, backend
	// davranisi degil.
	istemci := redis.Yeni(bosAdresBul(t))
	panelKoku := http.NotFoundHandler()

	mux := http.NewServeMux()
	uclariBagla(mux, istemci, panelKoku)

	// Salt-okunur uc: POST reddedilir (405), handler'a hic girmez.
	kaydedici := httptest.NewRecorder()
	mux.ServeHTTP(kaydedici, httptest.NewRequest(http.MethodPost, "/api/katalog", nil))
	if kaydedici.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /api/katalog: durum = %d, beklenen %d", kaydedici.Code, http.StatusMethodNotAllowed)
	}

	kaydedici = httptest.NewRecorder()
	mux.ServeHTTP(kaydedici, httptest.NewRequest(http.MethodGet, "/api/kurallar/", nil))
	if kaydedici.Code != http.StatusServiceUnavailable {
		t.Errorf("GET /api/kurallar/: durum = %d, beklenen %d (redis'e erisilemedi)", kaydedici.Code, http.StatusServiceUnavailable)
	}

	kaydedici = httptest.NewRecorder()
	mux.ServeHTTP(kaydedici, httptest.NewRequest(http.MethodGet, "/api/kurallar/x", nil))
	if kaydedici.Code != http.StatusNotFound {
		t.Errorf("GET /api/kurallar/x: durum = %d, beklenen %d", kaydedici.Code, http.StatusNotFound)
	}

	kaydedici = httptest.NewRecorder()
	mux.ServeHTTP(kaydedici, httptest.NewRequest(http.MethodGet, "/baska-bir-yol", nil))
	if kaydedici.Code != http.StatusNotFound {
		t.Errorf("GET /baska-bir-yol (panel koku): durum = %d, beklenen %d", kaydedici.Code, http.StatusNotFound)
	}
}

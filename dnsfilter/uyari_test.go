package dnsfilter

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Uyari sayfasi HANGI YOLDAN gelirse gelsin gosterilmeli: tarayici
// engellenen sitenin herhangi bir yolunu isteyebilir (/, /favicon.ico,
// /derin/bir/yol). 404 dondurmek kullaniciya bos bir sayfa gosterirdi.
func TestUyariSayfasiHerYoldaGosterilir(t *testing.T) {
	h := uyariSayfasi()

	for _, yol := range []string{"/", "/favicon.ico", "/a/b/c?x=1"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, yol, nil))

		if rec.Code != http.StatusOK {
			t.Errorf("%s icin kod = %d, 200 olmaliydi", yol, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "engellendi") {
			t.Errorf("%s icin sayfa engelleme metni icermiyor", yol)
		}
	}
}

// Sayfa, HTTPS sertifika uyarisini ACIKLAMALI. Bu, DNS tabanli her
// filtrenin (Pi-hole, Control D dahil) paylastigi mimari sinir: sinkhole
// sunucusu o alan adi icin gecerli bir sertifikaya sahip olamaz.
// Aciklanmazsa kullanici "virus mu kaptim" diye panige kapilir.
func TestUyariSayfasiSertifikaUyarisiniAciklar(t *testing.T) {
	rec := httptest.NewRecorder()
	uyariSayfasi().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	govde := rec.Body.String()
	for _, beklenen := range []string{"sertifika", "HTTPS"} {
		if !strings.Contains(govde, beklenen) {
			t.Errorf("sayfa %q gecmiyor", beklenen)
		}
	}
}

// Istenen host sayfada gorunmeli ki kullanici HANGI sitenin engellendigini
// bilsin. Ama KACISLANMIS olmali: host istemciden geliyor.
func TestUyariSayfasiHostuKacislar(t *testing.T) {
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Host = `<script>alert(1)</script>`
	uyariSayfasi().ServeHTTP(rec, r)

	govde := rec.Body.String()
	if strings.Contains(govde, "<script>") {
		t.Error("host kacislanmadan sayfaya konmus (XSS)")
	}
	if !strings.Contains(govde, "&lt;script&gt;") {
		t.Errorf("host sayfada hic gorunmuyor:\n%s", govde)
	}
}

// Onbellege ALINMAMALI: kural kaldirildiginda tarayici hala uyari
// sayfasini gosterirse kullanici "kaldirdim ama olmadi" der.
func TestUyariSayfasiOnbelleklenmez(t *testing.T) {
	rec := httptest.NewRecorder()
	uyariSayfasi().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("Cache-Control = %q, no-store icermeliydi", cc)
	}
}

func TestUyariSayfasiIcerikTipi(t *testing.T) {
	rec := httptest.NewRecorder()
	uyariSayfasi().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q", ct)
	}
	if !strings.Contains(ct(rec), "utf-8") {
		t.Errorf("karakter kumesi belirtilmemis: %q", ct(rec))
	}
}

func ct(rec *httptest.ResponseRecorder) string {
	return strings.ToLower(rec.Header().Get("Content-Type"))
}

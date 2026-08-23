package controlpanel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

func kuralIstegi(t *testing.T, yontem, yol, govde string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(yontem, yol, bytes.NewBufferString(govde))

	switch {
	case yontem == http.MethodGet:
		handleKurallar(rec, r)
	case yontem == http.MethodPost:
		handleKuralEkle(rec, r)
	default:
		r.SetPathValue("id", yol[len("/api/kurallar/"):])
		handleKuralSil(rec, r)
	}
	return rec
}

func kurallariTemizle(t *testing.T) {
	t.Helper()
	store := state.Store()
	if store == nil {
		t.Skip("store hazir degil")
	}
	kurallar, _ := store.Kurallar()
	for _, k := range kurallar {
		_ = store.KuralSil(k.ID)
	}
}

func TestKuralEkleVeListele(t *testing.T) {
	kurallariTemizle(t)
	t.Cleanup(func() { kurallariTemizle(t) })

	rec := kuralIstegi(t, http.MethodPost, "/api/kurallar",
		`{"hedef":"instagram.com","aksiyon":"block"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("ekleme %d dondu: %s", rec.Code, rec.Body)
	}

	rec = kuralIstegi(t, http.MethodGet, "/api/kurallar", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("listeleme %d dondu: %s", rec.Code, rec.Body)
	}

	var kurallar []storage.Kural
	if err := json.Unmarshal(rec.Body.Bytes(), &kurallar); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	if len(kurallar) != 1 || kurallar[0].Hedef != "instagram.com" {
		t.Errorf("kural listesi yanlis: %+v", kurallar)
	}
}

// Bos kural listesi JSON'da null DEGIL [] donmeli: panel .map cagiriyor
// ve null'da patlar.
func TestKurallarBosListeDiziDoner(t *testing.T) {
	kurallariTemizle(t)

	rec := kuralIstegi(t, http.MethodGet, "/api/kurallar", "")
	if got := rec.Body.String(); got != "[]\n" && got != "[]" {
		t.Errorf("bos liste %q dondu, [] olmaliydi", got)
	}
}

// Gecersiz aksiyon 400 donmeli, 500 DEGIL: bu bir istemci hatasi ve
// panelin kullaniciya anlamli mesaj gosterebilmesi gerekiyor.
func TestKuralEkleGecersizAksiyon400Doner(t *testing.T) {
	kurallariTemizle(t)

	rec := kuralIstegi(t, http.MethodPost, "/api/kurallar",
		`{"hedef":"ornek.com","aksiyon":"sil-hepsini"}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("kod = %d, 400 olmaliydi: %s", rec.Code, rec.Body)
	}
}

// Bos hedef, domainmatch'te KOK dugumu isaretleyip HER sorguyu
// eslestirirdi -- tek istekle tum internetin engellenmesi demek.
func TestKuralEkleBosHedef400Doner(t *testing.T) {
	kurallariTemizle(t)

	for _, govde := range []string{
		`{"hedef":"","aksiyon":"block"}`,
		`{"hedef":"   ","aksiyon":"block"}`,
		`{"hedef":".","aksiyon":"block"}`,
	} {
		rec := kuralIstegi(t, http.MethodPost, "/api/kurallar", govde)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s icin kod = %d, 400 olmaliydi", govde, rec.Code)
		}
	}
}

func TestKuralEkleBozukGovde400Doner(t *testing.T) {
	kurallariTemizle(t)

	rec := kuralIstegi(t, http.MethodPost, "/api/kurallar", `{bu json degil`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("kod = %d, 400 olmaliydi", rec.Code)
	}
}

func TestKuralSil(t *testing.T) {
	kurallariTemizle(t)
	t.Cleanup(func() { kurallariTemizle(t) })

	store := state.Store()
	id, err := store.KuralEkle(storage.Kural{Hedef: "silinecek.com", Aksiyon: "block"})
	if err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}

	rec := kuralIstegi(t, http.MethodDelete, "/api/kurallar/"+itoa(id), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("silme %d dondu: %s", rec.Code, rec.Body)
	}

	kurallar, _ := store.Kurallar()
	if len(kurallar) != 0 {
		t.Errorf("kural silinmedi: %+v", kurallar)
	}
}

// Olmayan id 404 donmeli: panel "silindi" deyip kural durmaya devam
// etmemeli.
func TestKuralSilOlmayanId404Doner(t *testing.T) {
	rec := kuralIstegi(t, http.MethodDelete, "/api/kurallar/999999", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("kod = %d, 404 olmaliydi: %s", rec.Code, rec.Body)
	}
}

func TestKuralSilGecersizId400Doner(t *testing.T) {
	rec := kuralIstegi(t, http.MethodDelete, "/api/kurallar/abc", "")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("kod = %d, 400 olmaliydi", rec.Code)
	}
}

// Kural degisikligi dnsfilter'a BILDIRILMELI: aksi halde kullanici
// "engelle" der, panel "tamam" der ama site acilmaya devam eder.
func TestKuralYazmaFiltreyiUyandirir(t *testing.T) {
	kurallariTemizle(t)
	t.Cleanup(func() {
		kurallariTemizle(t)
		state.KuralYenileyiciAyarla(nil)
	})

	var bildirim int
	state.KuralYenileyiciAyarla(func() { bildirim++ })

	rec := kuralIstegi(t, http.MethodPost, "/api/kurallar",
		`{"hedef":"bildirim.com","aksiyon":"block"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("ekleme %d dondu: %s", rec.Code, rec.Body)
	}
	if bildirim != 1 {
		t.Errorf("ekleme sonrasi bildirim sayisi %d, 1 olmaliydi", bildirim)
	}

	kurallar, _ := state.Store().Kurallar()
	rec = kuralIstegi(t, http.MethodDelete, "/api/kurallar/"+itoa(kurallar[0].ID), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("silme %d dondu: %s", rec.Code, rec.Body)
	}
	if bildirim != 2 {
		t.Errorf("silme sonrasi bildirim sayisi %d, 2 olmaliydi", bildirim)
	}
}

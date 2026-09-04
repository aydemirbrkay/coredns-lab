package controlpanel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aydemirbrkay/coredns-lab/storage"
)

func zpIstek(t *testing.T, yontem, yol, govde string, h http.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(yontem, yol, strings.NewReader(govde))
	if yontem == http.MethodDelete || yontem == http.MethodPut {
		parcalar := strings.Split(strings.TrimPrefix(yol, "/api/zaman-planlari/"), "/")
		if len(parcalar) > 0 && parcalar[0] != "" && parcalar[0] != yol {
			r.SetPathValue("id", parcalar[0])
		}
	}
	h(rec, r)
	return rec
}

func TestZamanPlanlariOlusturVeListele(t *testing.T) {
	govde := `{"isim":"ogle","tur":"tekil","araliklar":[{"gunler":["pzt"],"baslangic":"12:00","bitis":"13:00"}]}`
	rec := zpIstek(t, http.MethodPost, "/api/zaman-planlari", govde, handleZamanPlaniOlustur)
	if rec.Code != http.StatusOK {
		t.Fatalf("olustur kod = %d: %s", rec.Code, rec.Body)
	}

	rec2 := zpIstek(t, http.MethodGet, "/api/zaman-planlari", "", handleZamanPlanlari)
	if rec2.Code != http.StatusOK {
		t.Fatalf("listele kod = %d: %s", rec2.Code, rec2.Body)
	}
	var planlar []storage.ZamanPlani
	if err := json.Unmarshal(rec2.Body.Bytes(), &planlar); err != nil {
		t.Fatalf("govde cozulemedi: %v", err)
	}
	var bulundu bool
	for _, p := range planlar {
		if p.Isim == "ogle" {
			bulundu = true
		}
	}
	if !bulundu {
		t.Errorf("yeni plan listede yok: %+v", planlar)
	}
}

func TestZamanPlaniOlusturBakimPenceresindeBadRequestDoner(t *testing.T) {
	govde := `{"isim":"gece","tur":"tekil","araliklar":[{"gunler":["pzt"],"baslangic":"02:00","bitis":"04:00"}]}`
	rec := zpIstek(t, http.MethodPost, "/api/zaman-planlari", govde, handleZamanPlaniOlustur)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("kod = %d, 400 olmaliydi: %s", rec.Code, rec.Body)
	}
}

func TestZamanPlaniSilKullanimdaysaConflictDoner(t *testing.T) {
	store, err := readyStore()
	if err != nil {
		t.Skip("store hazir degil")
	}
	tekil, err := store.ZamanPlaniOlustur(storage.ZamanPlani{
		Isim: "ogle-conflict-test", Tur: storage.TurTekil,
		Araliklar: []storage.ZamanAraligi{{Gunler: []string{"pzt"}, Baslangic: "12:00", Bitis: "13:00"}},
	})
	if err != nil {
		t.Fatalf("ZamanPlaniOlustur: %v", err)
	}
	birlesikID, err := store.ZamanPlaniOlustur(storage.ZamanPlani{
		Isim: "birlesik-conflict-test", Tur: storage.TurBirlesik, Uyeler: []int64{tekil},
	})
	if err != nil {
		t.Fatalf("ZamanPlaniOlustur (birlesik): %v", err)
	}
	t.Cleanup(func() {
		_ = store.ZamanPlaniSil(birlesikID)
		_ = store.ZamanPlaniSil(tekil)
	})

	rec := zpIstek(t, http.MethodDelete, "/api/zaman-planlari/"+itoa(tekil), "", handleZamanPlaniSil)
	if rec.Code != http.StatusConflict {
		t.Errorf("kod = %d, 409 olmaliydi: %s", rec.Code, rec.Body)
	}
}

func TestZamanPlaniSilKullanimdaDegilseSilinir(t *testing.T) {
	store, err := readyStore()
	if err != nil {
		t.Skip("store hazir degil")
	}
	id, err := store.ZamanPlaniOlustur(storage.ZamanPlani{
		Isim: "tek-basina-test", Tur: storage.TurTekil,
		Araliklar: []storage.ZamanAraligi{{Gunler: []string{"pzt"}, Baslangic: "12:00", Bitis: "13:00"}},
	})
	if err != nil {
		t.Fatalf("ZamanPlaniOlustur: %v", err)
	}

	rec := zpIstek(t, http.MethodDelete, "/api/zaman-planlari/"+itoa(id), "", handleZamanPlaniSil)
	if rec.Code != http.StatusOK {
		t.Errorf("kod = %d, 200 olmaliydi: %s", rec.Code, rec.Body)
	}
}

func TestZamanPlaniGuncelleIsimDegistirir(t *testing.T) {
	store, err := readyStore()
	if err != nil {
		t.Skip("store hazir degil")
	}
	id, err := store.ZamanPlaniOlustur(storage.ZamanPlani{
		Isim: "eski-isim-test", Tur: storage.TurTekil,
		Araliklar: []storage.ZamanAraligi{{Gunler: []string{"pzt"}, Baslangic: "12:00", Bitis: "13:00"}},
	})
	if err != nil {
		t.Fatalf("ZamanPlaniOlustur: %v", err)
	}
	t.Cleanup(func() { _ = store.ZamanPlaniSil(id) })

	govde := `{"isim":"yeni-isim-test","tur":"tekil","araliklar":[{"gunler":["sal"],"baslangic":"14:00","bitis":"15:00"}]}`
	rec := zpIstek(t, http.MethodPut, "/api/zaman-planlari/"+itoa(id), govde, handleZamanPlaniGuncelle)
	if rec.Code != http.StatusOK {
		t.Fatalf("kod = %d: %s", rec.Code, rec.Body)
	}

	planlar, _ := store.ZamanPlanlari()
	var bulundu bool
	for _, p := range planlar {
		if p.ID == id && p.Isim == "yeni-isim-test" {
			bulundu = true
		}
	}
	if !bulundu {
		t.Error("guncelleme yansimadi")
	}
}

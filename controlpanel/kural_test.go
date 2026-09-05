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
	case yontem == http.MethodPut:
		r.SetPathValue("id", yol[len("/api/kurallar/"):])
		handleKuralGuncelle(rec, r)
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

// Platformlar ekranindaki servis-kurali secicisi (bkz. app.js
// katPolitikaSecici('servis', ...)) POST /api/kurallar'a hedef_tipi=servis
// gonderir. Bu test o TAM sozlesmeyi kanitlar: kayit olusuyor VE
// GET /api/kurallar'da hedef_tipi=servis olarak geri geliyor -- denetim
// bulgusu "backend destekliyor ama arayuzden hic olusturulamiyordu"
// (Platformlar, madde 6) artik gecersiz, cunku arayuz de ayni bu istegi
// gonderiyor.
func TestKuralEkleServisHedefTipiKaydedilirVeListelenir(t *testing.T) {
	kurallariTemizle(t)
	t.Cleanup(func() { kurallariTemizle(t) })

	rec := kuralIstegi(t, http.MethodPost, "/api/kurallar",
		`{"hedef_tipi":"servis","hedef":"spotify","aksiyon":"block"}`)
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

	bulundu := false
	for _, k := range kurallar {
		if k.HedefTipi == "servis" && k.Hedef == "spotify" && k.Aksiyon == "block" {
			bulundu = true
		}
	}
	if !bulundu {
		t.Errorf("hedef_tipi=servis kurali listede bulunamadi: %+v", kurallar)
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

// ------------------------------------------------------- kural guncelleme

// tekKural, tabloda tek kural oldugunu varsayip onu doner.
func tekKural(t *testing.T) storage.Kural {
	t.Helper()
	kurallar, err := state.Store().Kurallar()
	if err != nil {
		t.Fatalf("Kurallar: %v", err)
	}
	if len(kurallar) != 1 {
		t.Fatalf("%d kural var, 1 bekleniyordu: %+v", len(kurallar), kurallar)
	}
	return kurallar[0]
}

// Panelde bir kurala tiklayip adini/eslemesini/aksiyonunu degistirmek,
// kurali silip yeniden yazmadan calismali. POST bunu yapamaz: ustune
// yazmasi hedef adina bakiyor, ad degisince eskisi oldugu yerde kalirdi.
func TestKuralGuncelleUcuKuraliYerindeDegistirir(t *testing.T) {
	kurallariTemizle(t)
	t.Cleanup(func() { kurallariTemizle(t) })

	if rec := kuralIstegi(t, http.MethodPost, "/api/kurallar",
		`{"hedef":"instagram.com","aksiyon":"block"}`); rec.Code != http.StatusOK {
		t.Fatalf("ekleme %d dondu: %s", rec.Code, rec.Body)
	}
	once := tekKural(t)

	rec := kuralIstegi(t, http.MethodPut, "/api/kurallar/"+itoa(once.ID),
		`{"hedef":"twitter.com","aksiyon":"deny","esleme":"tam"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("guncelleme %d dondu: %s", rec.Code, rec.Body)
	}

	sonra := tekKural(t)
	if sonra.ID != once.ID {
		t.Errorf("id = %d, %d olmaliydi", sonra.ID, once.ID)
	}
	if sonra.Hedef != "twitter.com" || sonra.Aksiyon != "deny" || sonra.Esleme != "tam" {
		t.Errorf("kural guncellenmemis: %+v", sonra)
	}
}

// Silinmis (ya da hic olmayan) bir kural duzenlenirken kaydedilirse
// 404 donmeli -- panel "kaydedildi" deyip hicbir sey degismemis olmamali.
func TestKuralGuncelleOlmayanKurala404Doner(t *testing.T) {
	kurallariTemizle(t)
	t.Cleanup(func() { kurallariTemizle(t) })

	rec := kuralIstegi(t, http.MethodPut, "/api/kurallar/4242",
		`{"hedef":"instagram.com","aksiyon":"block"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("%d dondu, 404 bekleniyordu: %s", rec.Code, rec.Body)
	}
}

// Var olan baska bir kuralin hedefine tasima 409 donmeli: istemci bunu
// "gecersiz girdi"den ayirt edebilmeli.
func TestKuralGuncelleCakismada409Doner(t *testing.T) {
	kurallariTemizle(t)
	t.Cleanup(func() { kurallariTemizle(t) })

	kuralIstegi(t, http.MethodPost, "/api/kurallar", `{"hedef":"instagram.com","aksiyon":"block"}`)
	kuralIstegi(t, http.MethodPost, "/api/kurallar", `{"hedef":"twitter.com","aksiyon":"block"}`)

	kurallar, _ := state.Store().Kurallar()
	var hedefID int64
	for _, k := range kurallar {
		if k.Hedef == "instagram.com" {
			hedefID = k.ID
		}
	}
	if hedefID == 0 {
		t.Fatal("instagram.com kurali bulunamadi")
	}

	rec := kuralIstegi(t, http.MethodPut, "/api/kurallar/"+itoa(hedefID),
		`{"hedef":"twitter.com","aksiyon":"block"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("%d dondu, 409 bekleniyordu: %s", rec.Code, rec.Body)
	}
}

// Gecersiz girdi 400 donmeli (409/404 degil): dogrulama KuralEkle ile
// ayni yoldan geciyor.
func TestKuralGuncelleGecersizAksiyonda400Doner(t *testing.T) {
	kurallariTemizle(t)
	t.Cleanup(func() { kurallariTemizle(t) })

	kuralIstegi(t, http.MethodPost, "/api/kurallar", `{"hedef":"instagram.com","aksiyon":"block"}`)
	k := tekKural(t)

	rec := kuralIstegi(t, http.MethodPut, "/api/kurallar/"+itoa(k.ID),
		`{"hedef":"instagram.com","aksiyon":"sallama"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("%d dondu, 400 bekleniyordu: %s", rec.Code, rec.Body)
	}
}

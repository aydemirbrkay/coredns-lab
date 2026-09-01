package controlpanel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// kesifTemizle, onceki testlerden kalmis olabilecek bekleyen onerileri
// (kesif_onerileri, 'bekliyor') temizler -- store dogrudan sifirlanamadigi
// (SQLite dosyasi TestMain'de bir kez aciliyor, testler arasi paylasiliyor)
// icin store'un KENDI yontemleriyle (KesifOnerileri + KesifReddet)
// temizleniyor, tipki kategori_test.go'daki kategorileriTemizle deseninde.
func kesifTemizle(t *testing.T) {
	t.Helper()
	store := state.Store()
	if store == nil {
		t.Skip("store hazir degil")
	}
	oneriler, err := store.KesifOnerileri()
	if err != nil {
		t.Fatalf("KesifOnerileri (temizlik): %v", err)
	}
	for _, o := range oneriler {
		_ = store.KesifReddet(o.ID)
	}
}

// kesifIstek, katIstek (kategori_test.go) ile ayni desende: dogrudan
// handler'i cagirir, auth/CSRF katmanini atlar (onlar mux_test.go'daki
// gercekMux/cerezAl/muxIstek ile ayrica sinaniyor).
func kesifIstek(t *testing.T, yontem, yol, id, govde string, h http.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(yontem, yol, bytes.NewBufferString(govde))
	if id != "" {
		r.SetPathValue("id", id)
	}
	h(rec, r)
	return rec
}

// kesifAdayUret, servisler tablosuna yeni bir servis ekler, ona eslesecek
// bir DNS sorgusu yazar (sahte OpenObserve'e -- bkz. api_test.go'daki
// TestMain, tum paket testleri boyunca tek bir observeSunucu paylasiyor),
// sonra GERCEK /api/kesif/tara ucunu tetikleyip uretilen oneri id'sini
// doner. Boylece "bekliyor" durumunda bir oneri, dogrudan SQL yazmak
// yerine urunun kendi tarama yoluyla uretiliyor.
func kesifAdayUret(t *testing.T, servisID, kategori, domain string) int64 {
	t.Helper()
	store := state.Store()
	if err := store.ServisYaz([]storage.Servis{
		{ID: servisID, Ad: servisID, Kategori: kategori},
	}, storage.KaynakGomulu); err != nil {
		t.Fatalf("ServisYaz: %v", err)
	}
	if _, err := store.WriteBatch([]storage.Event{
		{TS: time.Now(), ClientIP: "192.168.50.50", QName: domain,
			QType: "A", Rcode: "NOERROR", Decision: "allow"},
	}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	rec := kesifIstek(t, http.MethodPost, "/api/kesif/tara", "", "", handleKesifTara)
	if rec.Code != http.StatusOK {
		t.Fatalf("tara: kod = %d: %s", rec.Code, rec.Body)
	}

	oneriler, err := store.KesifOnerileri()
	if err != nil {
		t.Fatalf("KesifOnerileri: %v", err)
	}
	for _, o := range oneriler {
		if o.Domain == domain {
			return o.ID
		}
	}
	t.Fatalf("tarama sonrasi %q icin oneri uretilmedi: %+v", domain, oneriler)
	return 0
}

func TestHandleKesifOnerileriBosListeDoner(t *testing.T) {
	kesifTemizle(t)
	t.Cleanup(func() { kesifTemizle(t) })

	rec := kesifIstek(t, http.MethodGet, "/api/kesif/oneriler", "", "", handleKesifOnerileri)
	if rec.Code != http.StatusOK {
		t.Fatalf("kod = %d: %s", rec.Code, rec.Body)
	}
	if govde := bytes.TrimSpace(rec.Body.Bytes()); string(govde) != "[]" {
		t.Errorf("bos dizi bekleniyordu, gelen: %s", govde)
	}
}

// Gecis A'nin (isim eslesmesi) manuel tetiklenmesi yeni bir oneri
// uretmeli ve o oneri listelemede gorunmeli.
func TestHandleKesifTaraOneriUretirVeListelenir(t *testing.T) {
	kesifTemizle(t)
	t.Cleanup(func() { kesifTemizle(t) })

	id := kesifAdayUret(t, "taratest", "test_kategori", "cdn-taratest.net")
	if id == 0 {
		t.Fatal("oneri id 0 donmemeliydi")
	}

	rec := kesifIstek(t, http.MethodGet, "/api/kesif/oneriler", "", "", handleKesifOnerileri)
	if rec.Code != http.StatusOK {
		t.Fatalf("kod = %d: %s", rec.Code, rec.Body)
	}
	var oneriler []storage.KesifOnerisi
	if err := json.Unmarshal(rec.Body.Bytes(), &oneriler); err != nil {
		t.Fatalf("json: %v", err)
	}
	var bulundu bool
	for _, o := range oneriler {
		if o.Domain == "cdn-taratest.net" {
			bulundu = true
			if o.ServisID != "taratest" || o.Durum != "bekliyor" {
				t.Errorf("oneri yanlis: %+v", o)
			}
		}
	}
	if !bulundu {
		t.Fatalf("uretilen oneri listede yok: %+v", oneriler)
	}
}

// Onaylama, kategori_domain'e ELLE kaynagiyla yazmali ve trie'yi
// yenilemeli (asagida ayrica "toplu onayda TEK yenileme" testi de var --
// burada tekli onay yolunun genel dogrulugu sinaniyor).
func TestHandleKesifOnaylaKategoriYazarVeListedenDuser(t *testing.T) {
	kesifTemizle(t)
	t.Cleanup(func() { kesifTemizle(t) })

	id := kesifAdayUret(t, "onaylatest", "test_kategori", "cdn-onaylatest.net")

	rec := kesifIstek(t, http.MethodPost, fmt.Sprintf("/api/kesif/%d/onayla", id),
		fmt.Sprintf("%d", id), "{}", handleKesifOnayla)
	if rec.Code != http.StatusOK {
		t.Fatalf("kod = %d: %s", rec.Code, rec.Body)
	}

	store := state.Store()
	girdiler, _, err := store.KategoriGirdileri(0, 0)
	if err != nil {
		t.Fatalf("KategoriGirdileri: %v", err)
	}
	var bulundu bool
	for _, g := range girdiler {
		if g.Domain == "cdn-onaylatest.net" {
			bulundu = true
			if g.Kaynak != storage.KaynakElle || g.ServisID != "onaylatest" {
				t.Errorf("girdi yanlis: %+v", g)
			}
		}
	}
	if !bulundu {
		t.Fatal("onaylanan domain kategori_domain'e yazilmadi")
	}
	t.Cleanup(func() { _ = store.KategoriSil("cdn-onaylatest.net") })

	oneriler, _ := store.KesifOnerileri()
	for _, o := range oneriler {
		if o.Domain == "cdn-onaylatest.net" {
			t.Errorf("onaylanan oneri hala bekliyor listesinde: %+v", o)
		}
	}
}

func TestHandleKesifOnaylaOlmayanIdIcin404Doner(t *testing.T) {
	rec := kesifIstek(t, http.MethodPost, "/api/kesif/999999/onayla", "999999", "{}", handleKesifOnayla)
	if rec.Code != http.StatusNotFound {
		t.Errorf("kod = %d, 404 olmaliydi: %s", rec.Code, rec.Body)
	}
}

func TestHandleKesifOnaylaGecersizIdIcin400Doner(t *testing.T) {
	rec := kesifIstek(t, http.MethodPost, "/api/kesif/abc/onayla", "abc", "{}", handleKesifOnayla)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("kod = %d, 400 olmaliydi: %s", rec.Code, rec.Body)
	}
}

// Reddetme bir daha hic onerilmemeli: ayni id'yi ikinci kez reddetmeye
// calismak (zaten 'bekliyor' olmadigi icin) 404 donmeli.
func TestHandleKesifReddetIslerVeIkinciSeferde404Doner(t *testing.T) {
	kesifTemizle(t)
	t.Cleanup(func() { kesifTemizle(t) })

	id := kesifAdayUret(t, "reddettest", "test_kategori", "cdn-reddettest.net")

	rec := kesifIstek(t, http.MethodPost, fmt.Sprintf("/api/kesif/%d/reddet", id),
		fmt.Sprintf("%d", id), "", handleKesifReddet)
	if rec.Code != http.StatusOK {
		t.Fatalf("kod = %d: %s", rec.Code, rec.Body)
	}

	rec2 := kesifIstek(t, http.MethodPost, fmt.Sprintf("/api/kesif/%d/reddet", id),
		fmt.Sprintf("%d", id), "", handleKesifReddet)
	if rec2.Code != http.StatusNotFound {
		t.Errorf("ikinci reddetme: kod = %d, 404 olmaliydi: %s", rec2.Code, rec2.Body)
	}
}

func TestHandleKesifReddetOlmayanIdIcin404Doner(t *testing.T) {
	rec := kesifIstek(t, http.MethodPost, "/api/kesif/999999/reddet", "999999", "", handleKesifReddet)
	if rec.Code != http.StatusNotFound {
		t.Errorf("kod = %d, 404 olmaliydi: %s", rec.Code, rec.Body)
	}
}

func TestHandleKesifTopluOnaylaIdlerBosIcin400Doner(t *testing.T) {
	rec := kesifIstek(t, http.MethodPost, "/api/kesif/toplu-onayla", "", `{"idler":[]}`, handleKesifTopluOnayla)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("kod = %d, 400 olmaliydi: %s", rec.Code, rec.Body)
	}
}

// EN ONEMLI TEST: Task 2'nin mimari duzeltmesiyle (storage internal/
// state'i import edemiyor, dongusel bagimlilik olurdu) trie yeniden kurma
// sorumlulugu KesifTopluOnayla'dan BU handler'a tasindi. Bu test o
// sorumlulugun GERCEKTEN burada oldugunu kanitliyor: 2 oneri TEK istekte
// onaylandiginda state.KurallariYenile() TAM OLARAK 1 kez cagrilmali --
// storage.kesifTopluOnaylaIc N oneriyi TEK KategoriYaz cagrisiyla yaziyor,
// yani reload da N kez degil TEK sefer olmali.
func TestHandleKesifTopluOnaylaTekSeferYenilerKurallari(t *testing.T) {
	kesifTemizle(t)
	t.Cleanup(func() { kesifTemizle(t) })

	id1 := kesifAdayUret(t, "topluone", "test_kategori", "cdn-topluone.net")
	id2 := kesifAdayUret(t, "toplutwo", "test_kategori", "cdn-toplutwo.net")

	var sayac int
	kaldir := state.KuralYenileyiciAyarla(func() { sayac++ })
	t.Cleanup(kaldir)

	govde := fmt.Sprintf(`{"idler":[%d,%d]}`, id1, id2)
	rec := kesifIstek(t, http.MethodPost, "/api/kesif/toplu-onayla", "", govde, handleKesifTopluOnayla)
	if rec.Code != http.StatusOK {
		t.Fatalf("kod = %d: %s", rec.Code, rec.Body)
	}

	if sayac != 1 {
		t.Errorf("KurallariYenile %d kez cagrildi, TAM OLARAK 1 bekleniyordu", sayac)
	}

	store := state.Store()
	girdiler, _, _ := store.KategoriGirdileri(0, 0)
	bulunan := map[string]bool{}
	for _, g := range girdiler {
		bulunan[g.Domain] = true
	}
	if !bulunan["cdn-topluone.net"] || !bulunan["cdn-toplutwo.net"] {
		t.Fatalf("her iki domain de kategori_domain'e yazilmis olmali: %+v", girdiler)
	}
	t.Cleanup(func() {
		_ = store.KategoriSil("cdn-topluone.net")
		_ = store.KategoriSil("cdn-toplutwo.net")
	})
}

// Kesif uclarinin hepsi yonetici yetkisi gerektirmeli -- otomatik bulunan
// adaylari onaylamak/reddetmek dogrudan siniflandirmayi (dolayisiyla
// engellemeyi) etkiler, izleyici rolunun isi degil. gercekMux/cerezAl/
// muxIstek yardimcilari mux_test.go'da tanimli, gercek buildMux/auth
// katmanini (YoneticiGerekir dahil) uzerinden gecirir -- TestBuildMuxYetkiTablosu
// ile ayni desen.
func TestKesifUclariYoneticiGerektirir(t *testing.T) {
	h, depo := gercekMux(t)
	izleyiciCerez := cerezAl(t, depo, "izleyici1")
	yoneticiCerez := cerezAl(t, depo, "yonetici1")

	tablo := []struct{ yontem, yol, govde string }{
		{"GET", "/api/kesif/oneriler", ""},
		{"POST", "/api/kesif/tara", ""},
		{"POST", "/api/kesif/999999/onayla", "{}"},
		{"POST", "/api/kesif/toplu-onayla", `{"idler":[999999]}`},
		{"POST", "/api/kesif/999999/reddet", ""},
	}

	for _, tc := range tablo {
		ad := tc.yontem + " " + tc.yol
		yazma := tc.yontem != http.MethodGet

		if rec := muxIstek(h, tc.yontem, tc.yol, tc.govde, nil, yazma); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s oturumsuz: kod = %d, 401 olmaliydi", ad, rec.Code)
		}
		if rec := muxIstek(h, tc.yontem, tc.yol, tc.govde, izleyiciCerez, yazma); rec.Code != http.StatusForbidden {
			t.Errorf("%s izleyici: kod = %d, 403 olmaliydi", ad, rec.Code)
		}
		if rec := muxIstek(h, tc.yontem, tc.yol, tc.govde, yoneticiCerez, yazma); rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized {
			t.Errorf("%s yonetici: kod = %d, yetki hatasi olmamaliydi", ad, rec.Code)
		}
	}
}

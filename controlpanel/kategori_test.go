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

func katIstek(t *testing.T, yontem, yol, govde string, h http.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(yontem, yol, bytes.NewBufferString(govde))
	if yontem == http.MethodDelete {
		r.SetPathValue("domain", yol[len("/api/kategoriler/"):])
	}
	h(rec, r)
	return rec
}

func kategorileriTemizle(t *testing.T) {
	t.Helper()
	store := state.Store()
	if store == nil {
		t.Skip("store hazir degil")
	}
	girdiler, _, _ := store.KategoriGirdileri(0, 0)
	for _, g := range girdiler {
		_ = store.KategoriSil(g.Domain)
	}
}

func TestKategorilerOzetDoner(t *testing.T) {
	kategorileriTemizle(t)
	t.Cleanup(func() { kategorileriTemizle(t) })

	store := state.Store()
	_ = store.KategoriYaz([]storage.KategoriGirdisi{
		{Domain: "instagram.com", Kategori: "sosyal_medya", ServisID: "instagram"},
		{Domain: "x.com", Kategori: "sosyal_medya", ServisID: "x"},
		{Domain: "youtube.com", Kategori: "video_yayin", ServisID: "youtube"},
	}, storage.KaynakGomulu)

	rec := katIstek(t, http.MethodGet, "/api/kategoriler", "", handleKategoriler)
	if rec.Code != http.StatusOK {
		t.Fatalf("kod = %d: %s", rec.Code, rec.Body)
	}

	var govde struct {
		Kategoriler map[string]int            `json:"kategoriler"`
		Toplam      int                       `json:"toplam"`
		Girdiler    []storage.KategoriGirdisi `json:"girdiler"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json: %v", err)
	}
	if govde.Kategoriler["sosyal_medya"] != 2 || govde.Kategoriler["video_yayin"] != 1 {
		t.Errorf("dagilim yanlis: %+v", govde.Kategoriler)
	}
	if govde.Toplam != 3 {
		t.Errorf("toplam = %d", govde.Toplam)
	}
	// Suzgec verilmediginde girdiler BOS gelmeli: katalog indirildiginde
	// binlerce satir olabilir, hepsini her istekte gondermek panelin
	// acilisini yavaslatirdi.
	if len(govde.Girdiler) != 0 {
		t.Errorf("suzgecsiz istekte %d girdi dondu, bos olmaliydi", len(govde.Girdiler))
	}
}

func TestKategorilerSuzgecleGirdiDoner(t *testing.T) {
	kategorileriTemizle(t)
	t.Cleanup(func() { kategorileriTemizle(t) })

	_ = state.Store().KategoriYaz([]storage.KategoriGirdisi{
		{Domain: "instagram.com", Kategori: "sosyal_medya"},
		{Domain: "youtube.com", Kategori: "video_yayin"},
	}, storage.KaynakGomulu)

	rec := katIstek(t, http.MethodGet, "/api/kategoriler?kategori=sosyal_medya", "", handleKategoriler)

	var govde struct {
		Girdiler []storage.KategoriGirdisi `json:"girdiler"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &govde)
	if len(govde.Girdiler) != 1 || govde.Girdiler[0].Domain != "instagram.com" {
		t.Errorf("suzgec calismadi: %+v", govde.Girdiler)
	}
}

// Sonsuz kaydirma: kategori icindeki girdiler `limit`/`offset` ile
// sayfalanmali, "girdiler_toplam" o kategorideki TUM eslesen sayisini
// (sayfadan bagimsiz) vermeli -- panel bunu "daha fazla sayfa var mi"
// kontrolu icin kullaniyor (bkz. controlpanel/web/app.js).
func TestKategorilerSayfalar(t *testing.T) {
	kategorileriTemizle(t)
	t.Cleanup(func() { kategorileriTemizle(t) })

	girdiler := make([]storage.KategoriGirdisi, 0, 5)
	for i := 0; i < 5; i++ {
		girdiler = append(girdiler, storage.KategoriGirdisi{
			Domain:   string(rune('a'+i)) + ".com",
			Kategori: "oyun",
		})
	}
	_ = state.Store().KategoriYaz(girdiler, storage.KaynakGomulu)

	rec := katIstek(t, http.MethodGet,
		"/api/kategoriler?kategori=oyun&limit=2&offset=0", "", handleKategoriler)

	var govde struct {
		Girdiler       []storage.KategoriGirdisi `json:"girdiler"`
		GirdilerToplam int                       `json:"girdiler_toplam"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json: %v", err)
	}
	if govde.GirdilerToplam != 5 {
		t.Errorf("girdiler_toplam = %d, 5 olmaliydi", govde.GirdilerToplam)
	}
	if len(govde.Girdiler) != 2 || govde.Girdiler[0].Domain != "a.com" || govde.Girdiler[1].Domain != "b.com" {
		t.Errorf("ilk sayfa yanlis: %+v", govde.Girdiler)
	}

	rec2 := katIstek(t, http.MethodGet,
		"/api/kategoriler?kategori=oyun&limit=2&offset=2", "", handleKategoriler)
	var govde2 struct {
		Girdiler []storage.KategoriGirdisi `json:"girdiler"`
	}
	_ = json.Unmarshal(rec2.Body.Bytes(), &govde2)
	if len(govde2.Girdiler) != 2 || govde2.Girdiler[0].Domain != "c.com" || govde2.Girdiler[1].Domain != "d.com" {
		t.Errorf("ikinci sayfa yanlis: %+v", govde2.Girdiler)
	}
}

// Asiri buyuk bir "limit" degeri (ornegin math.MaxInt64), "baslangic + limit"
// hesabinda int TASMASINA ve negatif bir "bitis" degeriyle slice panigine
// yol acmamali -- kirpma girdilerToplam'a gore, tasma olusmadan yapilmali.
func TestKategorilerAsiriBuyukLimitPanikYapmaz(t *testing.T) {
	kategorileriTemizle(t)
	t.Cleanup(func() { kategorileriTemizle(t) })

	_ = state.Store().KategoriYaz([]storage.KategoriGirdisi{
		{Domain: "a.com", Kategori: "oyun"},
		{Domain: "b.com", Kategori: "oyun"},
	}, storage.KaynakGomulu)

	rec := katIstek(t, http.MethodGet,
		"/api/kategoriler?kategori=oyun&limit=9223372036854775807&offset=1", "", handleKategoriler)
	if rec.Code != http.StatusOK {
		t.Fatalf("kod = %d: %s", rec.Code, rec.Body)
	}

	var govde struct {
		Girdiler       []storage.KategoriGirdisi `json:"girdiler"`
		GirdilerToplam int                       `json:"girdiler_toplam"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json: %v", err)
	}
	if govde.GirdilerToplam != 2 {
		t.Errorf("girdiler_toplam = %d, 2 olmaliydi", govde.GirdilerToplam)
	}
	if len(govde.Girdiler) != 1 || govde.Girdiler[0].Domain != "b.com" {
		t.Errorf("offset sonrasi kalan tek satir donmedi: %+v", govde.Girdiler)
	}
}

func TestKategoriYazElleKaynakla(t *testing.T) {
	kategorileriTemizle(t)
	t.Cleanup(func() { kategorileriTemizle(t) })

	rec := katIstek(t, http.MethodPost, "/api/kategoriler",
		`{"domain":"ornek.com","kategori":"egitim"}`, handleKategoriYaz)
	if rec.Code != http.StatusOK {
		t.Fatalf("kod = %d: %s", rec.Code, rec.Body)
	}

	girdiler, _, _ := state.Store().KategoriGirdileri(0, 0)
	if len(girdiler) != 1 {
		t.Fatalf("%d girdi", len(girdiler))
	}
	if girdiler[0].Kaynak != storage.KaynakElle {
		t.Errorf("kaynak = %q, elle olmaliydi", girdiler[0].Kaynak)
	}
}

func TestKategoriYazEksikAlan400Doner(t *testing.T) {
	for _, govde := range []string{
		`{"domain":"","kategori":"oyun"}`,
		`{"domain":"a.com","kategori":""}`,
		`{bozuk`,
	} {
		rec := katIstek(t, http.MethodPost, "/api/kategoriler", govde, handleKategoriYaz)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s icin kod = %d, 400 olmaliydi", govde, rec.Code)
		}
	}
}

func TestKategoriSilUcu(t *testing.T) {
	kategorileriTemizle(t)
	t.Cleanup(func() { kategorileriTemizle(t) })

	_ = state.Store().KategoriYaz([]storage.KategoriGirdisi{
		{Domain: "silinecek.com", Kategori: "oyun"},
	}, storage.KaynakElle)

	rec := katIstek(t, http.MethodDelete, "/api/kategoriler/silinecek.com", "", handleKategoriSil)
	if rec.Code != http.StatusOK {
		t.Fatalf("kod = %d: %s", rec.Code, rec.Body)
	}

	girdiler, _, _ := state.Store().KategoriGirdileri(0, 0)
	if len(girdiler) != 0 {
		t.Errorf("silinmedi: %+v", girdiler)
	}
}

func TestKategoriSilOlmayan404Doner(t *testing.T) {
	rec := katIstek(t, http.MethodDelete, "/api/kategoriler/yok.example", "", handleKategoriSil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("kod = %d, 404 olmaliydi", rec.Code)
	}
}

// Siniflandirma degisikligi dnsfilter'a BILDIRILMELI: aksi halde kategori
// kurallari eski siniflandirmayla eslesmeye devam ederdi.
func TestKategoriYazmaFiltreyiUyandirir(t *testing.T) {
	kategorileriTemizle(t)
	t.Cleanup(func() {
		kategorileriTemizle(t)
		state.KuralYenileyiciAyarla(nil)
	})

	var bildirim int
	state.KuralYenileyiciAyarla(func() { bildirim++ })

	katIstek(t, http.MethodPost, "/api/kategoriler",
		`{"domain":"bildirim.com","kategori":"oyun"}`, handleKategoriYaz)
	if bildirim != 1 {
		t.Errorf("yazma sonrasi bildirim = %d, 1 olmaliydi", bildirim)
	}

	katIstek(t, http.MethodDelete, "/api/kategoriler/bildirim.com", "", handleKategoriSil)
	if bildirim != 2 {
		t.Errorf("silme sonrasi bildirim = %d, 2 olmaliydi", bildirim)
	}
}

// Katalog indirme, DIS KAYNAK hatasinda 502 donmeli (500 degil): sorun
// bizim sunucumuzda degil, kullaniciya "tekrar dene" demek anlamli.
func TestKatalogIndirDisKaynakHatasinda502Doner(t *testing.T) {
	eski := katalogKaynagi
	t.Cleanup(func() { katalogKaynagi = eski })

	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer sunucu.Close()
	katalogKaynagi = &storage.KatalogKaynagi{Adres: sunucu.URL}

	rec := katIstek(t, http.MethodPost, "/api/katalog/indir", "", handleKatalogIndir)
	if rec.Code != http.StatusBadGateway {
		t.Errorf("kod = %d, 502 olmaliydi: %s", rec.Code, rec.Body)
	}
}

func TestKatalogIndirBasariliDurumdaSayilariDoner(t *testing.T) {
	kategorileriTemizle(t)
	eski := katalogKaynagi
	t.Cleanup(func() {
		katalogKaynagi = eski
		kategorileriTemizle(t)
	})

	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"blocked_services":[
			{"id":"instagram","name":"Instagram","group":"social_network",
			 "rules":["||instagram.com^","||cdninstagram.com^"]}]}`))
	}))
	defer sunucu.Close()
	katalogKaynagi = &storage.KatalogKaynagi{Adres: sunucu.URL}

	rec := katIstek(t, http.MethodPost, "/api/katalog/indir", "", handleKatalogIndir)
	if rec.Code != http.StatusOK {
		t.Fatalf("kod = %d: %s", rec.Code, rec.Body)
	}

	var govde struct {
		Servis  int `json:"servis"`
		AlanAdi int `json:"alan_adi"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &govde)
	if govde.Servis != 1 || govde.AlanAdi != 2 {
		t.Errorf("sayilar yanlis: %+v", govde)
	}
}

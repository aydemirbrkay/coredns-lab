package controlpanel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/auth"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// O11: yetkilendirme testleri KOPYA bir mux uzerinde kosuyordu; gercek
// buildMux hicbir testte kullanilmiyordu. buildMux'a YoneticiGerekir'i
// unutulmus bir yazma ucu ya da serbestYollar'a fazladan bir giris
// eklenirse hicbir test kirilmazdi. Bu tablo tam olarak onu koruyor.
func gercekMux(t *testing.T) (http.Handler, *auth.Store) {
	t.Helper()
	depo, err := auth.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("auth.Open: %v", err)
	}
	t.Cleanup(func() { depo.Close() })

	// KullaniciEkle parola_degistirmeli bayragini aciyor (parolayi yonetici
	// belirledi demek) ve o bayrak acikken kullanici panelin geri kalanini
	// kullanamiyor. Yetki tablosunun konusu bu degil: parolasini degistirmis
	// normal kullanicilar kuruyoruz.
	for _, k := range []struct{ ad, rol string }{
		{"yonetici1", auth.RolYonetici},
		{"izleyici1", auth.RolIzleyici},
	} {
		if _, err := depo.KullaniciEkle(k.ad, "cok-guclu-parola-42", k.rol); err != nil {
			t.Fatalf("%s: %v", k.ad, err)
		}
		if err := depo.ParolaDegistirmeBayraginiDusur(k.ad); err != nil {
			t.Fatalf("%s bayrak: %v", k.ad, err)
		}
	}
	// Prod'da setup.go bunu OnStartup'ta baglar (bkz. DenetimYaziciAyarla
	// cagrisi orada). Testte bagli degildi -- denetle() denetimYazici hic
	// ayarlanmadigi icin sessizce hicbir sey yapmiyordu ve GET /api/audit
	// hep bos donuyordu, mutasyon uclarinin denetim kaydi birakip
	// birakmadigi buradan HICBIR ZAMAN sinanmiyordu.
	DenetimYaziciAyarla(depo.Denetle)

	return buildMux(auth.NewHandlers(depo)), depo
}

func cerezAl(t *testing.T, depo *auth.Store, ad string) *http.Cookie {
	t.Helper()
	_, token, err := depo.Giris(ad, "cok-guclu-parola-42")
	if err != nil {
		t.Fatalf("giris (%s): %v", ad, err)
	}
	return &http.Cookie{Name: "panel_oturum", Value: token}
}

func muxIstek(h http.Handler, yontem, yol, govde string, cerez *http.Cookie, csrf bool) *httptest.ResponseRecorder {
	var r *http.Request
	if govde == "" {
		r = httptest.NewRequest(yontem, yol, nil)
	} else {
		r = httptest.NewRequest(yontem, yol, strings.NewReader(govde))
		r.Header.Set("Content-Type", "application/json")
	}
	r.Host = "127.0.0.1:8080"
	r.RemoteAddr = "127.0.0.1:54321"
	if csrf {
		r.Header.Set("X-Panel-Istek", "1")
	}
	if cerez != nil {
		r.AddCookie(cerez)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestBuildMuxYetkiTablosu(t *testing.T) {
	h, depo := gercekMux(t)
	yoneticiCerez := cerezAl(t, depo, "yonetici1")
	izleyiciCerez := cerezAl(t, depo, "izleyici1")

	const ad = `{"name":"telefon"}`

	tablo := []struct {
		yontem, yol, govde string
		oturumsuz          int // cerez yok
		izleyici           int
		yonetici           int
	}{
		{"GET", "/api/stats", "", 401, 200, 200},
		{"GET", "/api/queries", "", 401, 200, 200},
		{"GET", "/api/devices", "", 401, 200, 200},
		{"GET", "/api/reference", "", 401, 200, 200},
		{"GET", "/api/health", "", 401, 200, 200},

		// Ulke filtresi: gecerli kod normal cevap, gecersiz kod 400.
		// Dogrulama YETKIDEN ONCE degil SONRA calismali -- oturumsuz
		// istek gecersiz kodla bile 401 almali, aksi halde uc kimlik
		// dogrulamasindan once girdi isliyor demektir.
		{"GET", "/api/queries?country=TR", "", 401, 200, 200},
		{"GET", "/api/queries?country=GECERSIZ", "", 401, 400, 400},

		// Yazma uclari yalnizca yoneticiye acik.
		{"PUT", "/api/devices/192.168.1.5", ad, 401, 403, 200},

		// Gizli cihaz listesi ve gizlemeyi geri alma da yalnizca yoneticiye:
		// gizli IP listesi basli basina gizlilik acisindan hassas, izleyici
		// rolunun gormesi gizlemenin amacini kismen bosa cikarir.
		{"GET", "/api/devices/hidden", "", 401, 403, 200},
		{"DELETE", "/api/devices/192.168.1.9/hidden", "", 401, 403, 200},

		// Politika kurallari: hepsi yoneticiye. Kural yazmak agdaki
		// herkesi etkiler; listeleme de hassas (kimin neyi engelledigi).
		{"GET", "/api/kurallar", "", 401, 403, 200},
		{"POST", "/api/kurallar", `{"hedef":"yetki-testi.example","aksiyon":"watch"}`, 401, 403, 200},
		{"DELETE", "/api/kurallar/999999", "", 401, 403, 404},

		// Siniflandirma uclari: yoneticiye. Katalog indirme testte
		// gercek aga cikmasin diye BURADA YOK -- ayri testi var.
		{"GET", "/api/kategoriler", "", 401, 403, 200},
		{"POST", "/api/kategoriler", `{"domain":"yetki.example","kategori":"oyun"}`, 401, 403, 200},
		{"DELETE", "/api/kategoriler/yok.example", "", 401, 403, 404},

		// Kullanici yonetimi ve denetim kaydi yalnizca yoneticiye.
		{"GET", "/api/users", "", 401, 403, 200},
		{"GET", "/api/audit", "", 401, 403, 200},

		// Kimlik uclari: oturum ister.
		{"GET", "/api/auth/ben", "", 401, 200, 200},
	}

	for _, tc := range tablo {
		ad := tc.yontem + " " + tc.yol
		yazma := tc.yontem != "GET" && tc.yontem != "HEAD"

		if rec := muxIstek(h, tc.yontem, tc.yol, tc.govde, nil, yazma); rec.Code != tc.oturumsuz {
			t.Errorf("%s oturumsuz: %d bekleniyordu, gelen %d (%s)",
				ad, tc.oturumsuz, rec.Code, strings.TrimSpace(rec.Body.String()))
		}
		if rec := muxIstek(h, tc.yontem, tc.yol, tc.govde, izleyiciCerez, yazma); rec.Code != tc.izleyici {
			t.Errorf("%s izleyici: %d bekleniyordu, gelen %d (%s)",
				ad, tc.izleyici, rec.Code, strings.TrimSpace(rec.Body.String()))
		}
		if rec := muxIstek(h, tc.yontem, tc.yol, tc.govde, yoneticiCerez, yazma); rec.Code != tc.yonetici {
			t.Errorf("%s yonetici: %d bekleniyordu, gelen %d (%s)",
				ad, tc.yonetici, rec.Code, strings.TrimSpace(rec.Body.String()))
		}
	}
}

// Durum degistiren her istek CSRF basligi istemeli -- giris ucu dahil.
func TestBuildMuxCSRFBasligiZorunlu(t *testing.T) {
	h, depo := gercekMux(t)
	cerez := cerezAl(t, depo, "yonetici1")

	for _, tc := range []struct{ yontem, yol, govde string }{
		{"PUT", "/api/devices/192.168.1.5", `{"name":"x"}`},
		{"POST", "/api/users", `{"kullanici_adi":"yeni","parola":"cok-guclu-parola-42"}`},
		{"POST", "/api/auth/giris", `{"kullanici_adi":"yonetici1","parola":"cok-guclu-parola-42"}`},
		{"POST", "/api/auth/parola", `{"parola":"a","yeni_parola":"b"}`},
	} {
		rec := muxIstek(h, tc.yontem, tc.yol, tc.govde, cerez, false)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s: CSRF basligi olmadan 403 bekleniyordu, gelen %d",
				tc.yontem, tc.yol, rec.Code)
		}
	}
}

// O2: guvenlik basliklari her yanitta olmali.
func TestGuvenlikBasliklariGonderiliyor(t *testing.T) {
	h, depo := gercekMux(t)
	cerez := cerezAl(t, depo, "yonetici1")

	rec := muxIstek(h, "GET", "/api/stats", "", cerez, false)
	for baslik, bekle := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "no-referrer",
		"X-Frame-Options":        "DENY",
		"Cache-Control":          "no-store",
	} {
		if got := rec.Header().Get(baslik); got != bekle {
			t.Errorf("%s = %q, beklenen %q", baslik, got, bekle)
		}
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "default-src 'self'") {
		t.Errorf("CSP eksik: %q", csp)
	}
}

// O10: range ve offset tavanlari.
func TestRangeVeOffsetTavanlari(t *testing.T) {
	h, depo := gercekMux(t)
	cerez := cerezAl(t, depo, "yonetici1")

	if rec := muxIstek(h, "GET", "/api/stats?range=100000h", "", cerez, false); rec.Code != http.StatusBadRequest {
		t.Errorf("asiri range icin 400 bekleniyordu, gelen %d", rec.Code)
	}
	if rec := muxIstek(h, "GET", "/api/queries?offset=99999999", "", cerez, false); rec.Code != http.StatusBadRequest {
		t.Errorf("asiri offset icin 400 bekleniyordu, gelen %d", rec.Code)
	}
	// Makul degerler gecmeli.
	if rec := muxIstek(h, "GET", "/api/stats?range=24h", "", cerez, false); rec.Code != http.StatusOK {
		t.Errorf("normal range reddedildi: %d", rec.Code)
	}
}

// O12: cihaz adresi ayristirilmali.
func TestCihazAdresiDogrulaniyor(t *testing.T) {
	h, depo := gercekMux(t)
	cerez := cerezAl(t, depo, "yonetici1")

	if rec := muxIstek(h, "PUT", "/api/devices/bu-bir-ip-degil", `{"name":"x"}`, cerez, true); rec.Code != http.StatusBadRequest {
		t.Errorf("gecersiz adres icin 400 bekleniyordu, gelen %d", rec.Code)
	}
	if rec := muxIstek(h, "PUT", "/api/devices/192.168.1.5", `{"name":"telefon"}`, cerez, true); rec.Code != http.StatusOK {
		t.Errorf("gecerli adres reddedildi: %d", rec.Code)
	}
}

// Gorev 8: gizlemeyi geri alma ucu da mevcut gizleme ucuyla ayni desende
// IP dogrulamasi yapmali.
func TestGizlemeyiKaldirAdresiDogrulaniyor(t *testing.T) {
	h, depo := gercekMux(t)
	cerez := cerezAl(t, depo, "yonetici1")

	if rec := muxIstek(h, "DELETE", "/api/devices/bu-bir-ip-degil/hidden", "", cerez, true); rec.Code != http.StatusBadRequest {
		t.Errorf("gecersiz adres icin 400 bekleniyordu, gelen %d", rec.Code)
	}
	if rec := muxIstek(h, "DELETE", "/api/devices/192.168.1.5/hidden", "", cerez, true); rec.Code != http.StatusOK {
		t.Errorf("gecerli adres reddedildi: %d", rec.Code)
	}
}

// Y8: izleyicinin okuma kapsami sunucu tarafinda daraltilabilmeli ve
// kullanici "client" parametresiyle kapsam disina cikamamali.
func TestIzleyiciKapsamiSunucudaZorlaniyor(t *testing.T) {
	h, depo := gercekMux(t)

	// Kapsam yokken cihaz listesi acik.
	cerez := cerezAl(t, depo, "izleyici1")
	if rec := muxIstek(h, "GET", "/api/devices", "", cerez, false); rec.Code != http.StatusOK {
		t.Fatalf("kapsamsiz istek reddedildi: %d", rec.Code)
	}

	// Kapsam daraltiliyor.
	liste, err := depo.Kullanicilar()
	if err != nil {
		t.Fatalf("Kullanicilar: %v", err)
	}
	var id int64
	for _, u := range liste {
		if u.Ad == "izleyici1" {
			id = u.ID
		}
	}
	if id == 0 {
		t.Fatal("izleyici bulunamadi")
	}
	if err := depo.KullaniciKapsamiAyarla(id, []string{"10.9.9.9"}); err != nil {
		t.Fatalf("kapsam: %v", err)
	}

	// Kapsam ANINDA etkili olmali (oturum yenilenmeden).
	yeniCerez := cerezAl(t, depo, "izleyici1")
	rec := muxIstek(h, "GET", "/api/queries?client=192.168.1.50", "", yeniCerez, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("sorgu reddedildi: %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "192.168.1.50") {
		t.Error("kullanici kapsam disindaki cihazi client parametresiyle gordu")
	}

	// Gecersiz adres reddedilmeli: sessizce bosa dusup kisiti kaldirmasin.
	if err := depo.KullaniciKapsamiAyarla(id, []string{"bu-ip-degil"}); err == nil {
		t.Error("gecersiz adres kabul edildi")
	}
}

// Gorev 6b: cihaz gecmisi "silme" artik fiziksel silme degil GIZLEME
// (dns_queries OpenObserve'de, orada silme ERTELENMIS). Yanit metni bunu
// ACIKCA soylemeli, "silindi" YANILTICI olur.
func TestDeleteDeviceQueriesGizlerVeDurustMesajVerir(t *testing.T) {
	h, depo := gercekMux(t)
	cerez := cerezAl(t, depo, "yonetici1")

	ip := "192.168.77.10"
	now := time.Now()
	if _, err := state.Store().WriteBatch([]storage.Event{
		{TS: now, ClientIP: ip, QName: "gizli-test.example", QType: "A", Rcode: "NOERROR", Decision: "allow"},
	}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	// ONCE gorunur oldugunu kanitla: aksi halde asagidaki "artik gorunmuyor"
	// kontrolu bir 500/503'un bos govdesiyle de gecerdi (Rows hep bos kalir)
	// ve test hicbir sey kanitlamadan yesil doner.
	recOnce := muxIstek(h, "GET", "/api/queries?client="+ip+"&range=1h", "", cerez, false)
	if recOnce.Code != http.StatusOK {
		t.Fatalf("gizlemeden once beklenen 200, gelen %d: %s", recOnce.Code, recOnce.Body)
	}
	var oncekiCevap struct {
		Rows []map[string]any `json:"rows"`
	}
	if err := json.Unmarshal(recOnce.Body.Bytes(), &oncekiCevap); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	if len(oncekiCevap.Rows) == 0 {
		t.Fatal("gizlemeden once kayit gorunur olmaliydi, hic gelmedi")
	}

	rec := muxIstek(h, "DELETE", "/api/devices/"+ip+"/queries", "", cerez, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("beklenen 200, gelen %d: %s", rec.Code, rec.Body)
	}
	var cevap map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &cevap); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	if strings.Contains(cevap["mesaj"], "silindi") {
		t.Errorf("mesaj yaniltici bicimde 'silindi' diyor: %q", cevap["mesaj"])
	}
	if !strings.Contains(cevap["mesaj"], "gorunurlukten") {
		t.Errorf("mesaj gorunurlukten kaldirmadan bahsetmiyor: %q", cevap["mesaj"])
	}

	rec2 := muxIstek(h, "GET", "/api/queries?client="+ip+"&range=1h", "", cerez, false)
	if rec2.Code != http.StatusOK {
		t.Fatalf("gizlemeden sonra beklenen 200, gelen %d: %s", rec2.Code, rec2.Body)
	}
	var qcevap struct {
		Rows []map[string]any `json:"rows"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &qcevap); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	if len(qcevap.Rows) != 0 {
		t.Errorf("gizlenen cihazin kayitlari hala gorunuyor: %+v", qcevap.Rows)
	}
}

// Gorev 8: gizleme geri alinabilir olmali. Onceden GizlemeyiKaldir'in HTTP
// ucu yoktu; bir cihaz gizlendikten sonra panelden asla geri getirilemezdi
// ve GET /api/devices'ta gorunmedigi icin yonetici onu bulup "goster"e bile
// basamiyordu -- tek yanlis tiklamayla cihazin tum gecmisi panelden kalici
// olarak kayboluyordu.
func TestUnhideDeviceGosterirVeDenetlerVeDurustMesajVerir(t *testing.T) {
	h, depo := gercekMux(t)
	cerez := cerezAl(t, depo, "yonetici1")

	ip := "192.168.77.20"
	now := time.Now()
	if _, err := state.Store().WriteBatch([]storage.Event{
		{TS: now, ClientIP: ip, QName: "gizli-geri.example", QType: "A", Rcode: "NOERROR", Decision: "allow"},
	}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	// Once gizle.
	recGizle := muxIstek(h, "DELETE", "/api/devices/"+ip+"/queries", "", cerez, true)
	if recGizle.Code != http.StatusOK {
		t.Fatalf("gizleme beklenen 200, gelen %d: %s", recGizle.Code, recGizle.Body)
	}

	// Devices listesinden dustugunu dogrula: aksi halde asagidaki "yeniden
	// gorunur" kontrolu hicbir sey kanitlamadan gecebilirdi.
	recDevs := muxIstek(h, "GET", "/api/devices?range=1h", "", cerez, false)
	if recDevs.Code != http.StatusOK {
		t.Fatalf("devices beklenen 200, gelen %d", recDevs.Code)
	}
	if strings.Contains(recDevs.Body.String(), ip) {
		t.Fatalf("gizli cihaz hala Devices listesinde: %s", recDevs.Body.String())
	}

	// Gizli cihazlar ucunda gorunmeli: yonetici onu bulup geri alabilsin.
	recHidden := muxIstek(h, "GET", "/api/devices/hidden", "", cerez, false)
	if recHidden.Code != http.StatusOK {
		t.Fatalf("hidden beklenen 200, gelen %d", recHidden.Code)
	}
	if !strings.Contains(recHidden.Body.String(), ip) {
		t.Fatalf("gizli cihaz /api/devices/hidden listesinde yok: %s", recHidden.Body.String())
	}

	// Geri al.
	recUnhide := muxIstek(h, "DELETE", "/api/devices/"+ip+"/hidden", "", cerez, true)
	if recUnhide.Code != http.StatusOK {
		t.Fatalf("geri alma beklenen 200, gelen %d: %s", recUnhide.Code, recUnhide.Body)
	}
	var cevap map[string]string
	if err := json.Unmarshal(recUnhide.Body.Bytes(), &cevap); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	// Mesaj fazla vaat etmemeli: saklama suresi dolup diskten silinmis
	// kayitlar geri gelmiyor, "geri yuklendi" bunu yanlis anlatir.
	if strings.Contains(cevap["mesaj"], "geri yuklendi") {
		t.Errorf("mesaj fazla vaat ediyor ('geri yuklendi'): %q", cevap["mesaj"])
	}

	// Uctan uca dogrula: cihaz Devices'ta YENIDEN gorunuyor (yalnizca store
	// cagrisina degil, gercek HTTP yanitina bakiyoruz).
	recDevs2 := muxIstek(h, "GET", "/api/devices?range=1h", "", cerez, false)
	if recDevs2.Code != http.StatusOK {
		t.Fatalf("devices (sonra) beklenen 200, gelen %d", recDevs2.Code)
	}
	if !strings.Contains(recDevs2.Body.String(), ip) {
		t.Fatalf("cihaz geri alma sonrasi Devices listesinde yok: %s", recDevs2.Body.String())
	}

	// Gizli listesinden de dusmus olmali.
	recHidden2 := muxIstek(h, "GET", "/api/devices/hidden", "", cerez, false)
	if strings.Contains(recHidden2.Body.String(), ip) {
		t.Errorf("cihaz geri alma sonrasi hala gizli listesinde: %s", recHidden2.Body.String())
	}

	// Denetim kaydina dustu mu: gizleme denetleniyorsa geri alma da
	// denetlenmeli, aksi halde denetim izi tek tarafli kalir.
	recAudit := muxIstek(h, "GET", "/api/audit?limit=200", "", cerez, false)
	if recAudit.Code != http.StatusOK {
		t.Fatalf("audit beklenen 200, gelen %d", recAudit.Code)
	}
	if !strings.Contains(recAudit.Body.String(), "gecmis_goster") {
		t.Errorf("denetim kaydinda gecmis_goster yok: %s", recAudit.Body.String())
	}
}

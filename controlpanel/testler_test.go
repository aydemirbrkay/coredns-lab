package controlpanel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/auth"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
	"github.com/aydemirbrkay/coredns-lab/storage/observetest"
)

// --------------------------------------------------------------------
// api_test.go
// --------------------------------------------------------------------

// state paketi sync.Once ile tek ornek tuttugu icin veritabanini test
// binary'si basina bir kez kuruyoruz.
//
// dns_queries artik OpenObserve'de (bkz. Gorev 6b): state.Init yalnizca
// DURUM veritabanini (SQLite) acar, log tarafi hala baglanmamis olur. Panel
// testleri store.WriteBatch/Query/Stats/Devices'i gercekten kullandigi icin
// (bkz. ornekKayitlar) burada sahte bir OpenObserve sunucusu kurup
// OpenObserveBagla ile baglamamiz gerekiyor -- aksi halde her cagri
// storage.ErrObserveYok ile patlar.
var observeSunucu *observetest.Sunucu

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "controlpanel-test-*")
	if err != nil {
		panic(err)
	}
	if err := state.Init(filepath.Join(dir, "test.db")); err != nil {
		panic(err)
	}

	observeSunucu, err = observetest.YeniBagimsiz()
	if err != nil {
		panic(err)
	}
	kuyruk, err := storage.YeniKuyruk(filepath.Join(dir, "spool"), 1<<20)
	if err != nil {
		panic(err)
	}
	istemci := storage.YeniObserveIstemci(observeSunucu.URL, "default", "u", "p")
	state.Store().OpenObserveBagla(istemci, kuyruk, "dns_queries", "audit")

	kod := m.Run()

	observeSunucu.Kapat()
	state.Close()
	os.RemoveAll(dir)
	os.Exit(kod)
}

func ornekKayitlar(t *testing.T) {
	t.Helper()
	now := time.Now()
	_, err := state.Store().WriteBatch([]storage.Event{
		{TS: now.Add(-2 * time.Minute), ClientIP: "192.168.1.50", QName: "instagram.com",
			QType: "A", Rcode: "NOERROR", Answers: []string{"1.2.3.4"}, Decision: "allow", LatencyMS: 12},
		{TS: now.Add(-1 * time.Minute), ClientIP: "192.168.1.50", QName: "instagram.com",
			QType: "HTTPS", Rcode: "NOERROR", Decision: "allow", LatencyMS: 2013},
		{TS: now, ClientIP: "192.168.1.10", QName: "github.com",
			QType: "A", Rcode: "NOERROR", Answers: []string{"5.6.7.8"}, Decision: "allow", LatencyMS: 11},
	})
	if err != nil {
		t.Fatalf("ornek kayitlar yazilamadi: %v", err)
	}
}

func istek(t *testing.T, h http.HandlerFunc, yol string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, yol, nil))
	return rec
}

func TestReferenceUcuAciklamalariDoner(t *testing.T) {
	rec := istek(t, handleReference, "/api/reference")
	if rec.Code != http.StatusOK {
		t.Fatalf("beklenen 200, gelen %d: %s", rec.Code, rec.Body)
	}

	var ref storage.Reference
	if err := json.Unmarshal(rec.Body.Bytes(), &ref); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}

	// Aciklamalar schema.sql'den gelir; panel bunlari JS'e gommez.
	if !strings.Contains(ref.QType["HTTPS"], "65") {
		t.Errorf("HTTPS aciklamasi tip numarasini icermeli, gelen: %q", ref.QType["HTTPS"])
	}
	if ref.Rcode["NXDOMAIN"] == "" {
		t.Error("NXDOMAIN aciklamasi bos")
	}
}

func TestQueriesUcuFiltreyiAktarir(t *testing.T) {
	ornekKayitlar(t)

	rec := istek(t, handleQueries, "/api/queries?client=192.168.1.10&range=1h&limit=50")
	if rec.Code != http.StatusOK {
		t.Fatalf("beklenen 200, gelen %d: %s", rec.Code, rec.Body)
	}

	var cevap queriesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &cevap); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	if len(cevap.Rows) == 0 {
		t.Fatal("kayit bekleniyordu, hic gelmedi")
	}
	for _, r := range cevap.Rows {
		if r.ClientIP != "192.168.1.10" {
			t.Errorf("filtre uygulanmamis: %s", r.ClientIP)
		}
	}
}

func TestQueriesUcuAramaFiltresi(t *testing.T) {
	ornekKayitlar(t)

	rec := istek(t, handleQueries, "/api/queries?q=instagram&range=1h")
	var cevap queriesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &cevap); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	if len(cevap.Rows) == 0 {
		t.Fatal("instagram kaydi bekleniyordu")
	}
	for _, r := range cevap.Rows {
		if !strings.Contains(r.QName, "instagram") {
			t.Errorf("alan adi filtresi uygulanmamis: %s", r.QName)
		}
	}
}

func TestQueriesUcuBozukParametreyeHataDoner(t *testing.T) {
	rec := istek(t, handleQueries, "/api/queries?limit=abc")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("beklenen 400, gelen %d", rec.Code)
	}
}

func TestStatsUcuOzetDoner(t *testing.T) {
	ornekKayitlar(t)

	rec := istek(t, handleStats, "/api/stats?range=1h")
	if rec.Code != http.StatusOK {
		t.Fatalf("beklenen 200, gelen %d: %s", rec.Code, rec.Body)
	}

	var st storage.Stats
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	if st.Total == 0 {
		t.Error("toplam sorgu 0 gelmemeli")
	}
	if st.Devices < 2 {
		t.Errorf("en az 2 cihaz bekleniyordu, gelen %d", st.Devices)
	}
}

// Gorev 10: GERCEK OpenObserve'e karsi bulundu. Taze bir kurulumda
// dns_queries stream'i ilk DNS sorgusu ingest edilmeden var olmuyor;
// storage.Ara duzeltilmeden once bu durumda panel /api/stats ve
// /api/devices'ta hata donduruyordu ("bos gosterge panosu" yerine
// hata ekrani) -- kullanicinin "hicbir sekilde hata kabul edilmiyor"
// sartini ihlal ediyordu. Bu test observetest'in StreamYokOlarakIsaretle
// ile o davranisi taklit ederek ucun 200 + bos veri dondugunu dogrular.
func TestStatsVeDevicesUcuStreamHenuzYokkenHataVermez(t *testing.T) {
	observeSunucu.StreamYokOlarakIsaretle(true)
	defer observeSunucu.StreamYokOlarakIsaretle(false)

	rec := istek(t, handleStats, "/api/stats?range=1h")
	if rec.Code != http.StatusOK {
		t.Fatalf("stats: beklenen 200, gelen %d: %s", rec.Code, rec.Body)
	}
	var st storage.Stats
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("stats: json cozulemedi: %v", err)
	}
	if st.Total != 0 || st.Devices != 0 {
		t.Errorf("stats: bos sonuc bekleniyordu, gelen: %+v", st)
	}

	rec = istek(t, handleDevices, "/api/devices?range=1h")
	if rec.Code != http.StatusOK {
		t.Fatalf("devices: beklenen 200, gelen %d: %s", rec.Code, rec.Body)
	}
	if govde := strings.TrimSpace(rec.Body.String()); govde != "[]" {
		t.Errorf("devices: bos dizi bekleniyordu, gelen: %s", govde)
	}
}

func TestDevicesUcuBosDaOlsaDiziDoner(t *testing.T) {
	// Cok dar bir pencere: hicbir kayit dusmemeli ama JSON "null" degil "[]"
	// olmali, yoksa arayuzde .map patlar.
	rec := istek(t, handleDevices, "/api/devices?range=1ns")
	if rec.Code != http.StatusOK {
		t.Fatalf("beklenen 200, gelen %d", rec.Code)
	}
	if govde := strings.TrimSpace(rec.Body.String()); govde != "[]" {
		t.Errorf("bos dizi bekleniyordu, gelen: %s", govde)
	}
}

// Gorev 8: gizli cihazlar ucu bos donerse JSON "cihazlar":null DEGIL
// "cihazlar":[] olmali, yoksa arayuzde .map patlar. Diger testlerin
// birakmis olabilecegi gizli kayitlari once temizliyoruz ki bu test
// calisma sirasindan bagimsiz olsun.
func TestHiddenDevicesUcuBosDaOlsaDiziDoner(t *testing.T) {
	mevcut, err := state.Store().GizlenenCihazlar()
	if err != nil {
		t.Fatalf("GizlenenCihazlar: %v", err)
	}
	for _, ip := range mevcut {
		if err := state.Store().GizlemeyiKaldir(ip); err != nil {
			t.Fatalf("GizlemeyiKaldir (temizlik): %v", err)
		}
	}

	rec := istek(t, handleHiddenDevices, "/api/devices/hidden")
	if rec.Code != http.StatusOK {
		t.Fatalf("beklenen 200, gelen %d: %s", rec.Code, rec.Body)
	}
	if govde := strings.TrimSpace(rec.Body.String()); govde != `{"cihazlar":[]}` {
		t.Errorf("bos dizi bekleniyordu, gelen: %s", govde)
	}
}

func TestHiddenDevicesUcuGizliCihaziListeler(t *testing.T) {
	ip := "192.168.55.5"
	if err := state.Store().CihaziGizle(ip); err != nil {
		t.Fatalf("CihaziGizle: %v", err)
	}
	t.Cleanup(func() {
		if err := state.Store().GizlemeyiKaldir(ip); err != nil {
			t.Errorf("GizlemeyiKaldir (temizlik): %v", err)
		}
	})

	rec := istek(t, handleHiddenDevices, "/api/devices/hidden")
	if rec.Code != http.StatusOK {
		t.Fatalf("beklenen 200, gelen %d: %s", rec.Code, rec.Body)
	}
	var cevap struct {
		Cihazlar []string `json:"cihazlar"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &cevap); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	bulundu := false
	for _, v := range cevap.Cihazlar {
		if v == ip {
			bulundu = true
		}
	}
	if !bulundu {
		t.Errorf("gizli cihaz listede yok: %+v", cevap.Cihazlar)
	}
}

func TestStreamUcuYayinlananOlayiGonderir(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/stream", nil)

	ctx, iptal := context.WithCancel(req.Context())
	req = req.WithContext(ctx)

	bitti := make(chan struct{})
	go func() {
		handleStream(rec, req)
		close(bitti)
	}()

	// Abonelik kurulana kadar kisa bir bekleme; sonra olay yayinla.
	var gonderildi bool
	for i := 0; i < 50 && !gonderildi; i++ {
		time.Sleep(10 * time.Millisecond)
		if state.Bus().Subscribers() > 0 {
			state.Bus().Publish(storage.Event{
				TS: time.Now(), ClientIP: "192.168.1.50", QName: "test.example",
				QType: "A", Rcode: "NOERROR", Decision: "allow",
			})
			gonderildi = true
		}
	}
	if !gonderildi {
		iptal()
		<-bitti
		t.Fatal("abone kaydi olusmadi")
	}

	time.Sleep(100 * time.Millisecond)
	iptal()
	<-bitti

	govde := rec.Body.String()
	if !strings.Contains(govde, "data: ") {
		t.Fatalf("SSE olayi bekleniyordu, gelen: %q", govde)
	}
	if !strings.Contains(govde, "test.example") {
		t.Errorf("yayinlanan alan adi akista yok: %q", govde)
	}
}

// Gorev 6b duzeltmesi: gizleme (Query/Stats/Devices'ta zorlanan) canli
// akista da uygulanmali. Onceden handleStream yalnizca kapsamdaMi'ye
// bakiyordu, gizleme listesine hic bakmiyordu -- bir cihaz gizlendikten
// sonra acik bir SSE sekmesi o cihazin yeni sorgularini akitmaya devam
// ediyordu.
func TestStreamUcuGizlenenCihazinOlayiniAtlar(t *testing.T) {
	gizliIP := "192.168.1.222"
	acikIP := "192.168.1.223"
	if err := state.Store().CihaziGizle(gizliIP); err != nil {
		t.Fatalf("CihaziGizle: %v", err)
	}
	t.Cleanup(func() {
		if err := state.Store().GizlemeyiKaldir(gizliIP); err != nil {
			t.Errorf("GizlemeyiKaldir (temizlik): %v", err)
		}
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/stream", nil)
	ctx, iptal := context.WithCancel(req.Context())
	req = req.WithContext(ctx)

	bitti := make(chan struct{})
	go func() {
		handleStream(rec, req)
		close(bitti)
	}()

	var hazir bool
	for i := 0; i < 50 && !hazir; i++ {
		time.Sleep(10 * time.Millisecond)
		if state.Bus().Subscribers() > 0 {
			hazir = true
		}
	}
	if !hazir {
		iptal()
		<-bitti
		t.Fatal("abone kaydi olusmadi")
	}

	state.Bus().Publish(storage.Event{
		TS: time.Now(), ClientIP: gizliIP, QName: "gizli-akis.example",
		QType: "A", Rcode: "NOERROR", Decision: "allow",
	})
	state.Bus().Publish(storage.Event{
		TS: time.Now(), ClientIP: acikIP, QName: "acik-akis.example",
		QType: "A", Rcode: "NOERROR", Decision: "allow",
	})

	time.Sleep(150 * time.Millisecond)
	iptal()
	<-bitti

	govde := rec.Body.String()
	if strings.Contains(govde, "gizli-akis.example") {
		t.Errorf("gizlenen cihazin olayi SSE'den GECTI: %q", govde)
	}
	if !strings.Contains(govde, "acik-akis.example") {
		t.Errorf("gizlenmemis cihazin olayi SSE'den GECMEDI: %q", govde)
	}
}

func TestEmptyReasonAyrimi(t *testing.T) {
	// emptyReason artik bu ayrimin TEK kaynagi (bkz. api.go yorumu).
	testler := []struct {
		ad       string
		olay     storage.Event
		iceriyor string
	}{
		{"cevap varsa bos", storage.Event{QType: "A", Rcode: "NOERROR",
			Answers: []string{"1.2.3.4"}}, ""},
		{"servfail gercek kayip", storage.Event{QType: "HTTPS", Rcode: "SERVFAIL"},
			"gercek kayip"},
		{"https normal", storage.Event{QType: "HTTPS", Rcode: "NOERROR"}, "Normal"},
		{"aaaa nodata", storage.Event{QType: "AAAA", Rcode: "NOERROR"}, "IPv6"},
		{"nxdomain", storage.Event{QType: "PTR", Rcode: "NXDOMAIN"}, "Isim yok"},
	}

	for _, tt := range testler {
		t.Run(tt.ad, func(t *testing.T) {
			gelen := emptyReason(tt.olay)
			if tt.iceriyor == "" {
				if gelen != "" {
					t.Errorf("bos bekleniyordu, gelen %q", gelen)
				}
				return
			}
			if !strings.Contains(gelen, tt.iceriyor) {
				t.Errorf("%q icermeliydi, gelen %q", tt.iceriyor, gelen)
			}
		})
	}
}

func TestParseIntVarsayilanVeHata(t *testing.T) {
	if n, err := parseInt("", 100); err != nil || n != 100 {
		t.Errorf("bos deger varsayilani dondurmeli: %d %v", n, err)
	}
	if _, err := parseInt("-5", 100); err == nil {
		t.Error("negatif deger hata vermeli")
	}
	if _, err := parseInt("xyz", 100); err == nil {
		t.Error("sayi olmayan deger hata vermeli")
	}
}

func TestQueriesUcuSerbestTarihAraligi(t *testing.T) {
	ornekKayitlar(t)

	bas := time.Now().Add(-90 * time.Second).Format("2006-01-02T15:04:05")
	rec := istek(t, handleQueries, "/api/queries?since="+bas)
	if rec.Code != http.StatusOK {
		t.Fatalf("beklenen 200, gelen %d: %s", rec.Code, rec.Body)
	}
	var cevap queriesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &cevap); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	for _, r := range cevap.Rows {
		if r.TS.Before(time.Now().Add(-95 * time.Second)) {
			t.Errorf("araligin disindaki kayit dondu: %s", r.TS)
		}
	}
}

func TestQueriesUcuTersAraligiReddeder(t *testing.T) {
	bas := time.Now().Format("2006-01-02T15:04:05")
	bit := time.Now().Add(-time.Hour).Format("2006-01-02T15:04:05")
	rec := istek(t, handleQueries, "/api/queries?since="+bas+"&until="+bit)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("beklenen 400, gelen %d: %s", rec.Code, rec.Body)
	}
}

func TestParseZamanBicimleri(t *testing.T) {
	for _, v := range []string{
		"2026-08-19T13:45",     // datetime-local
		"2026-08-19T13:45:30",  // saniyeli
		"2026-08-19",           // yalniz tarih
		"2026-08-19T13:45:30Z", // RFC3339
	} {
		if _, err := parseZaman(v); err != nil {
			t.Errorf("parseZaman(%q) hata verdi: %v", v, err)
		}
	}
	if _, err := parseZaman("dun"); err == nil {
		t.Error("gecersiz tarih hata vermeliydi")
	}
}

// Gorev 6b: OpenObserve baglantisi kurulmadan (storage.ErrObserveYok) bir
// istek gelirse panel 503 dondurmeli -- veritabani BOZUK degil, henuz
// BAGLANMAMIS; istemcinin ayni "gecici, tekrar dene" davranisini
// (errNotReady ile) tetiklemesi gerekiyor. Diger tum hatalar 500 kalmali.
func TestWriteStoreErrObserveYokIcin503Doner(t *testing.T) {
	rec := httptest.NewRecorder()
	writeStoreErr(rec, fmt.Errorf("sorgu: %w", storage.ErrObserveYok))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("kod = %d, 503 bekleniyordu", rec.Code)
	}
}

func TestWriteStoreErrDigerHatalarIcin500Doner(t *testing.T) {
	rec := httptest.NewRecorder()
	writeStoreErr(rec, errors.New("beklenmeyen veritabani hatasi"))
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("kod = %d, 500 bekleniyordu", rec.Code)
	}
}

// --------------------------------------------------------------------
// denetim_sink_test.go
// --------------------------------------------------------------------

// Bu dosya Gorev 9c inceleme Bulgu 2'yi test eder: DenetimYaz -> Ingest
// SENKRON calisiyordu ve HTTP handler'inin (auth.Store.Denetle ->
// EkDenetimYazici) icinden tetikleniyordu. OpenObserve asilirsa/yavaslarsa
// panel istegi ingestZamanAsimi'na (15sn, bkz. storage/openobserve.go)
// kadar bloklanirdi. denetimSink, querylog.Sink ile AYNI desenle (kucuk
// tamponlu kanal + tek isci goroutine) gonderimi istek yolundan ayirir.

// yeniHangingSunucu, cevap vermeyen (bitir() cagrilana kadar) bir HTTP
// sunucusu kurar. OpenObserve'un "asili kaldigi" durumu deterministik
// olarak taklit etmek icin -- gercekten 15sn zaman asimini beklemeden.
//
// bitir(), donen kapanis fonksiyonu, ONCE bekleyen istekleri serbest
// birakir SONRA sunucuyu kapatir. SIRA KRITIK: httptest.Server.Close()
// bekleyen istekler bitene kadar bloklar; serbest birakmadan cagrilsaydi
// SONSUZA kadar (test zaman asimina kadar) beklerdi.
//
// CAGIRAN SORUMLULUGU: testler bitir()'i sink.Close()'dan ONCE cagirmali
// (bkz. asagidaki testler) -- aksi halde sink.Close() kanalda kalan
// olaylari bosaltirken hala asili duran sunucuya Ingest atmaya calisir ve
// gercek ag zaman asimi (15sn) kadar bekler. Go'da defer LIFO calistigi
// icin dogru sira: "defer sink.Close()" ONCE, "defer bitir()" SONRA
// yazilmali (son yazilan ilk calisir).
func yeniHangingSunucu(t *testing.T) (url string, bitir func()) {
	t.Helper()
	release := make(chan struct{})
	var kapandi bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"code":200,"status":[]}`))
	}))
	bitir = func() {
		if kapandi {
			return
		}
		kapandi = true
		close(release)
		srv.Close()
	}
	// Guvenlik agi: test bitir()'i unutursa bile (orn. erken Fatal) sunucu
	// yine de kapanir -- ama bu durumda Close() gercek zaman asimini
	// bekleyebilir, bu yuzden testler ASIL kapanisi kendileri yapmali.
	t.Cleanup(bitir)
	return srv.URL, bitir
}

func yeniDenetimSinkTestStore(t *testing.T, sunucuURL string, kuyrukDizin string) *storage.Store {
	t.Helper()
	s, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })

	kuyruk, err := storage.YeniKuyruk(kuyrukDizin, 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	istemci := storage.YeniObserveIstemci(sunucuURL, "default", "u", "p")
	s.OpenObserveBagla(istemci, kuyruk, "dns_queries", "audit")
	return s
}

// Push, kanal BOS/BOSTA iken ASLA network cagrisi beklemeden hemen
// donmeli -- yalnizca kanala eleman biraktigi icin.
func TestDenetimSinkPushKanalBostaykenHemenDoner(t *testing.T) {
	url, bitir := yeniHangingSunucu(t)
	store := yeniDenetimSinkTestStore(t, url, filepath.Join(t.TempDir(), "spool"))

	sink := yeniDenetimSink(store, 256)
	sink.Start()
	defer sink.Close()
	defer bitir()

	basla := time.Now()
	sink.Push("yonetici1", "giris", "basarili", "10.0.0.5")
	sure := time.Since(basla)

	if sure > 200*time.Millisecond {
		t.Errorf("Push %s surdu, kanal bostayken aninda donmesi bekleniyordu", sure)
	}
}

// Isci gorevi kaptiktan sonra (Ingest'in cevabini ASILI SUNUCUDA bekliyor)
// bile, kanal DOLU olmadigi surece sonraki Push cagrilari hizli donmeli --
// bu, gonderimin istek yolundan gercekten AYRILDIGININ kaniti (Bulgu 2).
func TestDenetimSinkIsciAsilaKalanSunucudaBileSonrakiPushlarHizliDoner(t *testing.T) {
	url, bitir := yeniHangingSunucu(t)
	store := yeniDenetimSinkTestStore(t, url, filepath.Join(t.TempDir(), "spool"))

	sink := yeniDenetimSink(store, 256)
	sink.Start()
	defer sink.Close()
	defer bitir()

	// Ilk Push isciyi asili sunucuya gonderir (isci onu kanaldan hemen
	// alip DenetimYaz -> Ingest cagirir ve bitir() cagrilana kadar orada
	// takilir).
	sink.Push("yonetici1", "giris", "basarili", "10.0.0.5")

	// Iscinin kanaldan almasi icin kisa bir sure taniyoruz.
	time.Sleep(50 * time.Millisecond)

	basla := time.Now()
	for i := 0; i < 10; i++ {
		sink.Push("yonetici1", "giris", "basarili", "10.0.0.5")
	}
	sure := time.Since(basla)

	if sure > 500*time.Millisecond {
		t.Errorf("10 Push cagrisi %s surdu, isci asili sunucuda takiliyken bile hizli donmesi bekleniyordu", sure)
	}
}

// Kanal DOLU oldugunda (isci asili sunucuda takiliyken tampon da
// tukendiginde) kayit DUSURULMEMELI -- dogrudan diske kuyruklanmali. Bu,
// gorevin ana ilkesi: denetim kaydi sessizce kaybolmamali.
func TestDenetimSinkKanalDoluysaKayitDusurulmezDogrudanKuyruklanir(t *testing.T) {
	url, bitir := yeniHangingSunucu(t)
	spool := filepath.Join(t.TempDir(), "spool")
	store := yeniDenetimSinkTestStore(t, url, spool)

	// Tampon KUCUK (1): isciyi asili sunucuyla mesgul ettikten sonra
	// kanali hizla doldurabilelim.
	sink := yeniDenetimSink(store, 1)
	sink.Start()
	defer sink.Close()
	defer bitir()

	// 1) isciyi asili sunucuya gonder.
	sink.Push("kullanici-A", "giris", "basarili", "10.0.0.1")
	time.Sleep(50 * time.Millisecond) // isci kanaldan alsin

	// 2) kanalin tek yerini doldur.
	sink.Push("kullanici-B", "giris", "basarili", "10.0.0.2")

	// 3) kanal artik DOLU (isci mesgul, tampon dolu) -- bu kayit
	// DOGRUDAN kuyruga gitmeli, Ingest'i HIC denemeden.
	basla := time.Now()
	sink.Push("kullanici-C", "cikis", "", "10.0.0.3")
	sure := time.Since(basla)

	if sure > 200*time.Millisecond {
		t.Errorf("kanal doluyken Push %s surdu, hizli donmesi bekleniyordu", sure)
	}

	// kullanici-C'nin kaydi kuyrukta olmali (kayip degil).
	kuyruk, err := storage.YeniKuyruk(spool, 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	var bulundu bool
	// Kisa bir yoklama: dogrudan-kuyrukla yazma senkron oldugu icin Push
	// dondugunde dosya zaten diskte olmali, ama dosya sistemi
	// gecikmelerine karsi kisa bir toleransla okuyoruz.
	for i := 0; i < 20; i++ {
		dosyalar, err := kuyruk.Dosyalar()
		if err != nil {
			t.Fatalf("Dosyalar: %v", err)
		}
		for _, d := range dosyalar {
			kayitlar, err := storage.KuyruktanOku(d.Yol)
			if err != nil {
				continue
			}
			for _, k := range kayitlar {
				if k["kullanici"] == "kullanici-C" && k["eylem"] == "cikis" {
					bulundu = true
				}
			}
		}
		if bulundu {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !bulundu {
		t.Error("kanal doluyken dusen kayit kuyrukta bulunamadi -- kayit KAYBOLDU")
	}
}

// nil sink guvenli: store hic baglanmadiysa (setup.go'da state.Store() nil
// donerse) yeniDenetimSink hic cagrilmaz, ama Push/Start/Close nil aliciyla
// da panik atmamali -- querylog.Sink ile AYNI desen.
func TestDenetimSinkNilAliciGuvenli(t *testing.T) {
	var sink *denetimSink
	sink.Start()
	sink.Push("x", "y", "z", "1.2.3.4")
	sink.Close()
}

// Isci goroutine'inde panik olursa (orn. store nil oldugu icin
// store.DenetimYaz nil pointer dereference'la patlarsa) surec COKMEMELI --
// querylog.Sink.guvenliCalistir ile AYNI korumayi bekliyoruz. Close()
// panikten sonra da HIZLA donmeli (sonsuza kadar bloklanmamali).
func TestDenetimSinkIsciPaniklerseKurtarilirSurecCokmez(t *testing.T) {
	sink := yeniDenetimSink(nil, 8) // store nil -> DenetimYaz cagrisi panikler
	sink.Start()

	sink.Push("x", "giris", "", "1.2.3.4")

	kapandi := make(chan struct{})
	go func() {
		sink.Close()
		close(kapandi)
	}()
	select {
	case <-kapandi:
	case <-time.After(2 * time.Second):
		t.Fatal("Close() panikten sonra donmedi -- kurtarma calismiyor gibi")
	}
}

// --------------------------------------------------------------------
// denetim_test.go
// --------------------------------------------------------------------

// Gorev 9c inceleme duzeltmesi: eskiden bu dosya denetimYazicisiOlustur adli
// bir sarmalayicinin authStore.Denetle VE store.DenetimYaz'i AYNI ANDA,
// SENKRON cagirdigini test ediyordu. Bu, iki inceleme bulgusuna yol acti:
//
//   - Bulgu 1: auth/api.go'nun DOGRUDAN h.store.Denetle cagirdigi 13 olay
//     (giris, cikis, parola_degistir, kullanici yonetimi, kurulum) bu
//     sarmalayicidan HIC gecmiyordu -- yalnizca controlpanel'in kendi 3
//     olayi (cihaz_adi, gecmis_gizle, gecmis_goster) OpenObserve'e ulasiyordu.
//   - Bulgu 2: store.DenetimYaz -> Ingest SENKRON ve HTTP handler icinden
//     cagriliyordu; OpenObserve asilirsa istek 15sn'ye kadar bloklanirdi.
//
// Duzeltme: OpenObserve kancasi artik auth.Store.EkDenetimYazici ile
// auth.Store.Denetle'nin ICINE baglaniyor (TUM olaylari kapsar) ve gonderim
// denetimSink (kucuk tamponlu kanal + isci goroutine) uzerinden ASENKRON
// yapiliyor (istek yolunu bloklamaz). controlpanel'in denetle() sarmalayicisi
// artik SADECE authStore.Denetle'yi cagiriyor -- ayrica store.DenetimYaz
// cagirmiyor, aksi halde authStore.Denetle'nin kendi kancasi zaten
// OpenObserve'e yazdigi icin ayni olay IKI KEZ gonderilirdi (cift yazma).
func TestDenetleSarmalayicisiHemSQLiteHemOpenObserveyeUlasirCiftYazmaYok(t *testing.T) {
	authStore, err := auth.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("auth.Open: %v", err)
	}
	t.Cleanup(func() { authStore.Close() })

	store, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	sunucu := observetest.Yeni(t)
	kuyruk, err := storage.YeniKuyruk(filepath.Join(t.TempDir(), "spool"), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	istemci := storage.YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	store.OpenObserveBagla(istemci, kuyruk, "dns_queries", "audit")

	// setup.go'daki GERCEK baglanti sirasi: EkDenetimYazici (asenkron sink)
	// + DenetimYaziciAyarla(authStore.Denetle) (SQLite/dosya, senkron).
	sink := yeniDenetimSink(store, denetimKanalTamponu)
	sink.Start()
	t.Cleanup(sink.Close)
	authStore.EkDenetimYazici(sink.Push)
	DenetimYaziciAyarla(authStore.Denetle)

	denetle("yonetici1", "cihaz_adi", "10.0.0.5 -> salon", "127.0.0.1")

	// SQLite kaydi SENKRON olusmus olmali.
	kayitlar, err := authStore.DenetimKayitlari(10)
	if err != nil {
		t.Fatalf("DenetimKayitlari: %v", err)
	}
	if len(kayitlar) != 1 || kayitlar[0].Eylem != "cihaz_adi" {
		t.Fatalf("SQLite'ta 1 denetim kaydi bekleniyordu, gelen: %+v", kayitlar)
	}

	// OpenObserve'e ASENKRON gider (denetimSink kanal+isci) -- kisa bir
	// yoklamayla bekleniyor.
	var istekler []observetest.IngestIstegi
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		istekler = sunucu.IngestIstekleriKopyasi()
		if len(istekler) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// TAM OLARAK 1 istek: cift yazma OLMAMALI (authStore.Denetle'nin kendi
	// kancasi zaten OpenObserve'e yaziyor; denetle() sarmalayicisi AYRICA
	// store.DenetimYaz cagirsaydi bu sayi 2 olurdu).
	if len(istekler) != 1 {
		t.Fatalf("TAM OLARAK 1 ingest istegi bekleniyordu (cift yazma olmamali), gelen: %d (%+v)",
			len(istekler), istekler)
	}
	if istekler[0].Stream != "audit" {
		t.Errorf("stream = %q, beklenen audit", istekler[0].Stream)
	}
	if len(istekler[0].Kayitlar) != 1 {
		t.Fatalf("1 kayit bekleniyordu, gelen: %d", len(istekler[0].Kayitlar))
	}
	k := istekler[0].Kayitlar[0]
	if k["kullanici"] != "yonetici1" || k["eylem"] != "cihaz_adi" {
		t.Errorf("kayit yanlis: %+v", k)
	}
}

// EkDenetimYazici hic baglanmadiysa (store nil, setup.go'daki savunmaci
// kontrol) denetle() -> authStore.Denetle YINE DE SQLite/dosya kopyalarina
// yazmali -- OpenObserve tarafi opsiyonel, SQLite/dosya kopyasi degil.
func TestDenetleSarmalayicisiEkDenetimYaziciYokkenYineDeSQLiteYazar(t *testing.T) {
	authStore, err := auth.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("auth.Open: %v", err)
	}
	t.Cleanup(func() { authStore.Close() })

	DenetimYaziciAyarla(authStore.Denetle)

	denetle("yonetici1", "giris", "", "127.0.0.1")

	kayitlar, err := authStore.DenetimKayitlari(10)
	if err != nil {
		t.Fatalf("DenetimKayitlari: %v", err)
	}
	if len(kayitlar) != 1 {
		t.Fatalf("SQLite'ta 1 denetim kaydi bekleniyordu, gelen: %d", len(kayitlar))
	}
}

// --------------------------------------------------------------------
// kategori_test.go
// --------------------------------------------------------------------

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

// "ad" alani verilirse kategoriye bir gorunen ad atanmali VE
// GET /api/kategoriler'in "kategori_adlari" alaninda gorunmeli -- bkz.
// storage.Store.KategoriAdiYaz, app.js kategoriYeniAc (10 Eylul 2026).
func TestKategoriYazAdAlaniKategoriAdiniYazar(t *testing.T) {
	kategorileriTemizle(t)
	t.Cleanup(func() { kategorileriTemizle(t) })

	rec := katIstek(t, http.MethodPost, "/api/kategoriler",
		`{"domain":"ozel.com","kategori":"ozel_test_kategorisi","ad":"Özel Test Kategorisi"}`, handleKategoriYaz)
	if rec.Code != http.StatusOK {
		t.Fatalf("kod = %d: %s", rec.Code, rec.Body)
	}

	recGet := katIstek(t, http.MethodGet, "/api/kategoriler", "", handleKategoriler)
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET kod = %d: %s", recGet.Code, recGet.Body)
	}
	var govde struct {
		KategoriAdlari map[string]string `json:"kategori_adlari"`
	}
	if err := json.Unmarshal(recGet.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	if govde.KategoriAdlari["ozel_test_kategorisi"] != "Özel Test Kategorisi" {
		t.Errorf("kategori_adlari[ozel_test_kategorisi] = %q, %q bekleniyordu",
			govde.KategoriAdlari["ozel_test_kategorisi"], "Özel Test Kategorisi")
	}
}

// "ad" verilmezse (mevcut bir kategoriye domain eklerken normal akis)
// kategori adi DEGISMEMELI/olusturulmamali -- var olan kategori-ekleme
// davranisi (TestKategoriYazElleKaynakla) BOZULMAMALI.
func TestKategoriYazAdVerilmezseKategoriAdiEklenmez(t *testing.T) {
	kategorileriTemizle(t)
	t.Cleanup(func() { kategorileriTemizle(t) })

	rec := katIstek(t, http.MethodPost, "/api/kategoriler",
		`{"domain":"adsiz.com","kategori":"ad_verilmeyen_kategori"}`, handleKategoriYaz)
	if rec.Code != http.StatusOK {
		t.Fatalf("kod = %d: %s", rec.Code, rec.Body)
	}

	adlar, err := state.Store().Kategoriler()
	if err != nil {
		t.Fatalf("Kategoriler: %v", err)
	}
	if _, varMi := adlar["ad_verilmeyen_kategori"]; varMi {
		t.Errorf("ad verilmemesine ragmen kategori adi olusturuldu: %+v", adlar)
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

// Katalog indirme, TUM kaynaklar basarisizken 502 donmeli (500 degil):
// sorun bizim sunucumuzda degil, kullaniciya "tekrar dene" demek
// anlamli. HaGeZi de kapali bir sunucuya yonlendiriliyor -- aksi halde
// (mock'lanmadan zaten basarisiz kaynak izolasyonu sayesinde) gercek
// aga giderdi ve TEK BASINA basarili olup testi 200'e cevirebilirdi.
func TestKatalogIndirDisKaynakHatasinda502Doner(t *testing.T) {
	eskiKatalog, eskiHagezi, eskiTurkAdfilter := katalogKaynagi, hageziKaynagi, turkAdfilterKaynagi
	t.Cleanup(func() { katalogKaynagi, hageziKaynagi, turkAdfilterKaynagi = eskiKatalog, eskiHagezi, eskiTurkAdfilter })

	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer sunucu.Close()
	katalogKaynagi = &storage.KatalogKaynagi{Adres: sunucu.URL}
	hageziKaynagi = &storage.HaGeZiKaynagi{Taban: sunucu.URL + "/"}             // ayni sunucu, hepsi 500
	turkAdfilterKaynagi = &storage.TurkAdfilterKaynagi{Taban: sunucu.URL + "/"} // ayni sunucu, hepsi 500

	rec := katIstek(t, http.MethodPost, "/api/katalog/indir", "", handleKatalogIndir)
	if rec.Code != http.StatusBadGateway {
		t.Errorf("kod = %d, 502 olmaliydi: %s", rec.Code, rec.Body)
	}
}

func TestKatalogIndirBasariliDurumdaSayilariDoner(t *testing.T) {
	kategorileriTemizle(t)
	eskiKatalog, eskiV2fly, eskiHagezi, eskiTurkAdfilter := katalogKaynagi, v2flyKaynagi, hageziKaynagi, turkAdfilterKaynagi
	t.Cleanup(func() {
		katalogKaynagi, v2flyKaynagi, hageziKaynagi, turkAdfilterKaynagi = eskiKatalog, eskiV2fly, eskiHagezi, eskiTurkAdfilter
		kategorileriTemizle(t)
	})

	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"blocked_services":[
			{"id":"instagram","name":"Instagram","group":"social_network",
			 "rules":["||instagram.com^","||cdninstagram.com^"]}]}`))
	}))
	defer sunucu.Close()
	katalogKaynagi = &storage.KatalogKaynagi{Adres: sunucu.URL}
	// v2fly/hagezi/turk-adfilter ASAMALARI bu testin konusu DEGIL --
	// gercek aga (GitHub) hic gitmesin diye, "her istek 404" doner sahte
	// bir sunucuya baglaniyor (ayrica: Servisler() gomulu katalogdaki
	// YUZLERCE servisi de donebilir, hepsi icin GERCEK ag istegi atmak
	// testi yavaslatir/kararsizlastirirdi).
	kapaliSunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer kapaliSunucu.Close()
	v2flyKaynagi = &storage.V2flyKaynagi{Taban: kapaliSunucu.URL + "/"}
	hageziKaynagi = &storage.HaGeZiKaynagi{Taban: kapaliSunucu.URL + "/"}
	turkAdfilterKaynagi = &storage.TurkAdfilterKaynagi{Taban: kapaliSunucu.URL + "/"}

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

// meta-rules-dat elle-tetikli uc: basarili indirmede sayi doner ve
// state.KurallariYenile() tetiklenir (dolayli olarak -- burada
// dogrudan olcemiyoruz ama 200 + dogru sayi bunun calistigini ima eder).
func TestMetaRulesIndirBasariliDurumdaSayilariDoner(t *testing.T) {
	kategorileriTemizle(t)
	eski := metaRulesKaynagi
	t.Cleanup(func() {
		metaRulesKaynagi = eski
		kategorileriTemizle(t)
	})

	dosyalar := map[string]string{
		"category-ai-chat-!cn.list": "+.openai.com\n+.chatgpt.com\n",
		"category-games-!cn.list":   "+.steampowered.com\n+.epicgames.com\n",
	}
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dosya := strings.TrimPrefix(r.URL.Path, "/")
		_, _ = w.Write([]byte(dosyalar[dosya]))
	}))
	defer sunucu.Close()
	metaRulesKaynagi = &storage.MetaRulesKaynagi{Taban: sunucu.URL + "/"}

	rec := katIstek(t, http.MethodPost, "/api/katalog/metarules-indir", "", handleMetaRulesIndir)
	if rec.Code != http.StatusOK {
		t.Fatalf("kod = %d: %s", rec.Code, rec.Body)
	}

	var govde struct {
		AlanAdi int `json:"alan_adi"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &govde)
	// metaRulesListeleri 2 dosya iceriyor (category-ai-chat-!cn.list,
	// category-games-!cn.list), her biri kendi 2 FARKLI alan adini
	// dondurur (gercekci: iki kategori ayni domain'i paylasmaz) = 4 toplam.
	if govde.AlanAdi != 4 {
		t.Errorf("alan_adi = %d, 4 bekleniyordu: %s", govde.AlanAdi, rec.Body)
	}

	mevcut, _, _ := state.Store().KategoriGirdileri(0, 0)
	if len(mevcut) != 4 {
		t.Errorf("DB'de %d girdi var, 4 olmaliydi: %+v", len(mevcut), mevcut)
	}
}

// DIS KAYNAK tam basarisizlikte 502 donmeli.
func TestMetaRulesIndirDisKaynakHatasinda502Doner(t *testing.T) {
	eski := metaRulesKaynagi
	t.Cleanup(func() { metaRulesKaynagi = eski })

	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer sunucu.Close()
	metaRulesKaynagi = &storage.MetaRulesKaynagi{Taban: sunucu.URL + "/"}

	rec := katIstek(t, http.MethodPost, "/api/katalog/metarules-indir", "", handleMetaRulesIndir)
	if rec.Code != http.StatusBadGateway {
		t.Errorf("kod = %d, 502 olmaliydi: %s", rec.Code, rec.Body)
	}
}

// Hata izolasyonu: AdGuard basarisiz olsa da (koda karsi dogrulanan
// eski asimetri, bkz. plan madde 8) v2fly YINE DE denenmeli, ve en az
// bir kaynak (kismen de olsa) basariliysa katalogYenile HATA
// DONDURMEMELI -- caller'in state.KurallariYenile()'yi cagirmasi
// engellenmemeli.
func TestKatalogYenileAdguardBasarisizOlsaDaV2flyDenenirVeKismiBasariHataVermez(t *testing.T) {
	kategorileriTemizle(t)
	eskiKatalog, eskiV2fly, eskiHagezi, eskiTurkAdfilter := katalogKaynagi, v2flyKaynagi, hageziKaynagi, turkAdfilterKaynagi
	t.Cleanup(func() {
		katalogKaynagi, v2flyKaynagi, hageziKaynagi, turkAdfilterKaynagi = eskiKatalog, eskiV2fly, eskiHagezi, eskiTurkAdfilter
		kategorileriTemizle(t)
	})

	store := state.Store()
	if store == nil {
		t.Skip("store hazir degil")
	}

	adguardSunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer adguardSunucu.Close()
	katalogKaynagi = &storage.KatalogKaynagi{Adres: adguardSunucu.URL}
	// hagezi/turk-adfilter de gercek aga gitmesin diye ayni (basarisiz)
	// sunucuya yonlendiriliyor -- bu testin konusu v2fly izolasyonu.
	hageziKaynagi = &storage.HaGeZiKaynagi{Taban: adguardSunucu.URL + "/"}
	turkAdfilterKaynagi = &storage.TurkAdfilterKaynagi{Taban: adguardSunucu.URL + "/"}

	// v2fly'in KullanimdakiServisler() ile secilmesi icin "instagram"
	// servisine (gomulu kataloktan gelir) atifta bulunan bir kural.
	id, err := store.KuralEkle(storage.Kural{HedefTipi: "servis", Hedef: "instagram", Aksiyon: "watch"})
	if err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}
	t.Cleanup(func() { _ = store.KuralSil(id) })

	v2flySunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("v2fly-ornek-domain.com\n"))
	}))
	defer v2flySunucu.Close()
	v2flyKaynagi = &storage.V2flyKaynagi{Taban: v2flySunucu.URL + "/"}

	_, _, v2flyAlanAdi, _, _, err := katalogYenile(context.Background(), store, false)
	if err != nil {
		t.Fatalf("AdGuard basarisiz olsa da v2fly basariliysa hata donmemeliydi: %v", err)
	}
	if v2flyAlanAdi == 0 {
		t.Error("v2fly zenginlestirmesi calismadi -- AdGuard hatasi v2fly'i da engellemis olabilir (izolasyon bozuk)")
	}
}

func kategoriOneriIstek(t *testing.T, domain string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/kategori-oneri?domain="+domain, nil)
	handleKategoriOneri(rec, r)
	return rec
}

func TestKategoriOneriBilinenMarkaOnerir(t *testing.T) {
	_ = state.Store().ServisYaz([]storage.Servis{
		{ID: "spotify-oneri-test", Ad: "Spotify", Kategori: "video_yayin"},
	}, storage.KaynakGomulu)

	rec := kategoriOneriIstek(t, "cdn.spotify-oneri-test.com")
	if rec.Code != http.StatusOK {
		t.Fatalf("kod = %d: %s", rec.Code, rec.Body)
	}
	var govde struct {
		Ok       bool   `json:"ok"`
		Kategori string `json:"kategori"`
		ServisID string `json:"servis_id"`
		Guven    string `json:"guven"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json: %v", err)
	}
	if !govde.Ok || govde.Kategori != "video_yayin" || govde.ServisID != "spotify-oneri-test" || govde.Guven != "marka" {
		t.Errorf("beklenmeyen oneri: %+v", govde)
	}
}

func TestKategoriOneriEslesmeYoksaOkFalse(t *testing.T) {
	rec := kategoriOneriIstek(t, "tamamen-alakasiz-bir-domain-adi-testi.com")
	if rec.Code != http.StatusOK {
		t.Fatalf("kod = %d: %s", rec.Code, rec.Body)
	}
	var govde struct {
		Ok bool `json:"ok"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &govde)
	if govde.Ok {
		t.Errorf("eslesme beklenmiyordu ama ok=true dondu")
	}
}

func TestKategoriOneriDomainBossaBadRequest(t *testing.T) {
	rec := kategoriOneriIstek(t, "")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("kod = %d, %d bekleniyordu", rec.Code, http.StatusBadRequest)
	}
}

func TestHandleKategoriTopluSilTumKaynaklariSiler(t *testing.T) {
	kategorileriTemizle(t)
	t.Cleanup(func() { kategorileriTemizle(t) })

	store := state.Store()
	_ = store.KategoriYaz([]storage.KategoriGirdisi{
		{Domain: "resmi-magaza-test.com", Kategori: "e_ticaret_test"},
	}, storage.KaynakGomulu)
	_ = store.KategoriYaz([]storage.KategoriGirdisi{
		{Domain: "kullanici-eklemesi-test.com", Kategori: "e_ticaret_test"},
	}, storage.KaynakElle)

	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodDelete, "/api/kategori-toplu/e_ticaret_test", nil)
	r.SetPathValue("kategori", "e_ticaret_test")
	handleKategoriTopluSil(rec, r)

	if rec.Code != http.StatusOK {
		t.Fatalf("kod = %d: %s", rec.Code, rec.Body)
	}
	var govde struct {
		Ok      bool `json:"ok"`
		Silinen int  `json:"silinen"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json: %v", err)
	}
	if !govde.Ok || govde.Silinen != 2 {
		t.Errorf("beklenmeyen sonuc: %+v", govde)
	}

	girdiler, _, _ := store.KategoriGirdileri(0, 0)
	if len(girdiler) != 0 {
		t.Errorf("hicbir girdi kalmamaliydi: %+v", girdiler)
	}

	// Kalici silme sonrasi ayni kategoriye YENIDEN gomulu kaynaktan
	// yazilmaya calisilsa bile geri gelmemeli (bkz.
	// storage.KategoriKaliciSil yorumu).
	_ = store.KategoriYaz([]storage.KategoriGirdisi{
		{Domain: "resmi-magaza-test.com", Kategori: "e_ticaret_test"},
	}, storage.KaynakGomulu)
	girdiler, _, _ = store.KategoriGirdileri(0, 0)
	if len(girdiler) != 0 {
		t.Errorf("kalici silinen kategori gomulu kaynaktan geri geldi: %+v", girdiler)
	}
}

// --------------------------------------------------------------------
// kural_test.go
// --------------------------------------------------------------------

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

// --------------------------------------------------------------------
// mux_test.go
// --------------------------------------------------------------------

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
		{"POST", "/api/users", `{"kullanici_adi":"yetki-testi-yeni","parola":"cok-guclu-parola-42"}`, 401, 403, 200},
		{"DELETE", "/api/users/999999", "", 401, 403, 404},
		{"PUT", "/api/users/999999/kapsam", `{"cihazlar":[]}`, 401, 403, 404},
		{"GET", "/api/audit", "", 401, 403, 200},

		// Kanit tabanli denetimde bulundu: asagidaki 13 uc izin
		// matrisinden EKSIKTI -- kod bugun hepsini dogru sardigi icin
		// aktif bir acik yok, ama tablo bunlari kapsamiyor olmasi
		// GELECEKTEKI bir regresyona (bir YoneticiGerekir sarmalayicisi
		// unutulursa) karsi koruma saglamiyordu (bkz. dosya basindaki
		// O11 yorumu). GET /api/stream BURADA YOK -- SSE oldugu icin bu
		// senkron tabloda calistirilamaz (asilir), ayri
		// TestBuildMuxStreamIzinKontrolu bunu kapsiyor.
		{"PUT", "/api/kurallar/999999", `{"hedef":"yetki-guncelle.example","aksiyon":"watch"}`, 401, 403, 404},
		{"GET", "/api/kurallar/onizleme", "", 401, 403, 200},
		{"PUT", "/api/cihaz-gruplari/192.168.1.77", `{"grup":""}`, 401, 403, 200},
		{"GET", "/api/kategori-presetleri", "", 401, 403, 200},
		{"POST", "/api/kategori-presetleri", `{"isim":"yetki-testi","taban_kategori":"oyun","varsayilan_aksiyon":"watch"}`, 401, 403, 200},
		{"PUT", "/api/kategori-presetleri/999999", `{"isim":"x","taban_kategori":"oyun","varsayilan_aksiyon":"watch"}`, 401, 403, 404},
		{"DELETE", "/api/kategori-presetleri/999999", "", 401, 403, 404},
		{"GET", "/api/filtre-atama", "", 401, 403, 200},
		{"PUT", "/api/filtre-atama", `{"kapsam_tipi":"global","kapsam":"","kategori":"oyun"}`, 401, 403, 200},
		{"DELETE", "/api/devices/192.168.1.88/queries", "", 401, 403, 200},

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

// GET /api/stream, TestBuildMuxYetkiTablosu'nun senkron muxIstek'iyle
// SINANAMAZ: yaziciyi asla kapatmayan bir SSE dongusu (bkz. api.go
// handleStream), sonsuz context'li bir httptest istegiyle cagrilirsa
// ServeHTTP hicbir zaman donmez, TUM test paketi asilir. Bu yuzden
// izin kontrolu (bkz. dosya basindaki O11 yorumu, kanit tabanli
// denetimde bu ucun tabloda EKSIK oldugu bulundu) burada AYRI, IPTAL
// EDILEBILIR bir context ile sinaniyor.
func TestBuildMuxStreamIzinKontrolu(t *testing.T) {
	h, depo := gercekMux(t)
	yoneticiCerez := cerezAl(t, depo, "yonetici1")
	izleyiciCerez := cerezAl(t, depo, "izleyici1")

	// Oturumsuz: Koru istegi handleStream'e hic ulastirmadan 401 doner --
	// senkron cagri GUVENLI (asilma riski yok).
	if rec := muxIstek(h, "GET", "/api/stream", "", nil, false); rec.Code != http.StatusUnauthorized {
		t.Errorf("oturumsuz: %d bekleniyordu, gelen %d", http.StatusUnauthorized, rec.Code)
	}

	// Izleyici VE yonetici: akis rol degil KAPSAM ile sinirlaniyor (bkz.
	// auth.User.GorebilecegiCihazlar yorumu), yani her ikisi de baglanti
	// KURABILMELI. Baglanti kurulduysa (200 basligi yazildiysa) hemen
	// iptal ediyoruz -- burada test edilen SADECE yetki, akis mekanigi
	// DEGIL (bkz. api_test.go TestStreamUcuYayinlananOlayiGonderir).
	dene := func(ad string, cerez *http.Cookie) {
		t.Helper()
		rec := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/stream", nil)
		r.Host = "127.0.0.1:8080"
		r.RemoteAddr = "127.0.0.1:54321"
		r.AddCookie(cerez)
		ctx, iptal := context.WithTimeout(r.Context(), 2*time.Second)
		defer iptal()
		r = r.WithContext(ctx)

		bitti := make(chan struct{})
		go func() {
			defer close(bitti)
			h.ServeHTTP(rec, r)
		}()
		iptal() // baglanti kurulur kurulmaz kapat, akisi beklemeye gerek yok
		select {
		case <-bitti:
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: handleStream context iptalinden sonra da donmedi", ad)
		}
		if rec.Code != http.StatusOK {
			t.Errorf("%s: %d bekleniyordu, gelen %d (%s)", ad, http.StatusOK, rec.Code, strings.TrimSpace(rec.Body.String()))
		}
	}
	dene("izleyici", izleyiciCerez)
	dene("yonetici", yoneticiCerez)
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
//
// 10 Eylul 2026 duzeltmesi: gizleme SADECE izleyici rolunu etkilemeli --
// yonetici (loglari fiilen inceleyecek kisi) HER ZAMAN gormeli. Onceden bu
// testin kendisi YANLIS beklentiyi (yonetici de gormemeli) dogruluyordu;
// asagida hem yoneticinin ETKILENMEDIGI hem izleyicinin ARTIK GORMEDIGI
// ayrica kanitlaniyor.
func TestDeleteDeviceQueriesGizlerVeDurustMesajVerir(t *testing.T) {
	h, depo := gercekMux(t)
	yoneticiCerez := cerezAl(t, depo, "yonetici1")
	izleyiciCerez := cerezAl(t, depo, "izleyici1")

	ip := "192.168.77.10"
	now := time.Now()
	if _, err := state.Store().WriteBatch([]storage.Event{
		{TS: now, ClientIP: ip, QName: "gizli-test.example", QType: "A", Rcode: "NOERROR", Decision: "allow"},
	}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	kayitVarMi := func(cerez *http.Cookie) bool {
		t.Helper()
		rec := muxIstek(h, "GET", "/api/queries?client="+ip+"&range=1h", "", cerez, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("beklenen 200, gelen %d: %s", rec.Code, rec.Body)
		}
		var cevap struct {
			Rows []map[string]any `json:"rows"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &cevap); err != nil {
			t.Fatalf("json cozulemedi: %v", err)
		}
		return len(cevap.Rows) > 0
	}

	// ONCE gorunur oldugunu kanitla (ikisine de): aksi halde asagidaki
	// "artik gorunmuyor" kontrolu bir 500/503'un bos govdesiyle de gecerdi
	// ve test hicbir sey kanitlamadan yesil doner.
	if !kayitVarMi(yoneticiCerez) {
		t.Fatal("gizlemeden once yonetici gormeliydi, gormedi")
	}
	if !kayitVarMi(izleyiciCerez) {
		t.Fatal("gizlemeden once izleyici gormeliydi, gormedi")
	}

	rec := muxIstek(h, "DELETE", "/api/devices/"+ip+"/queries", "", yoneticiCerez, true)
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

	if !kayitVarMi(yoneticiCerez) {
		t.Error("gizlemeden sonra YONETICI artik gormuyor -- gizleme yoneticiyi de korlestirmemeli")
	}
	if kayitVarMi(izleyiciCerez) {
		t.Error("gizlemeden sonra izleyici hala goruyor")
	}
}

// Gorev 8: gizleme geri alinabilir olmali. Onceden GizlemeyiKaldir'in HTTP
// ucu yoktu; bir cihaz gizlendikten sonra panelden asla geri getirilemezdi.
//
// 10 Eylul 2026 duzeltmesi: gizleme artik SADECE izleyici rolunu etkiliyor
// (bkz. gizliKapsam) -- yonetici GET /api/devices'ta HER ZAMAN gorur, gizli
// cihazi bulmak icin ayrica /api/devices/hidden'a ihtiyaci yok (o uc yine
// de var: gizli olan/olmayan tum cihazlarin tek bir yerden yonetimi icin).
// Izleyici ise gizliyken Devices()'ta gormemeli, geri alinca gormeli.
func TestUnhideDeviceGosterirVeDenetlerVeDurustMesajVerir(t *testing.T) {
	h, depo := gercekMux(t)
	cerez := cerezAl(t, depo, "yonetici1")
	izleyiciCerez := cerezAl(t, depo, "izleyici1")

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

	// Yonetici ETKILENMEMELI: gizlemeden sonra da Devices()'ta gormeye
	// devam etmeli (loglari inceleyecek olan kisi odur).
	recDevsYonetici := muxIstek(h, "GET", "/api/devices?range=1h", "", cerez, false)
	if recDevsYonetici.Code != http.StatusOK {
		t.Fatalf("devices (yonetici) beklenen 200, gelen %d", recDevsYonetici.Code)
	}
	if !strings.Contains(recDevsYonetici.Body.String(), ip) {
		t.Errorf("gizlemeden sonra YONETICI cihazi Devices'ta goremiyor: %s", recDevsYonetici.Body.String())
	}

	// Izleyici icin Devices listesinden dustugunu dogrula: aksi halde
	// asagidaki "yeniden gorunur" kontrolu hicbir sey kanitlamadan gecebilirdi.
	recDevs := muxIstek(h, "GET", "/api/devices?range=1h", "", izleyiciCerez, false)
	if recDevs.Code != http.StatusOK {
		t.Fatalf("devices (izleyici) beklenen 200, gelen %d", recDevs.Code)
	}
	if strings.Contains(recDevs.Body.String(), ip) {
		t.Fatalf("gizli cihaz izleyiciye hala Devices listesinde gorunuyor: %s", recDevs.Body.String())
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

	// Uctan uca dogrula: cihaz izleyiciye de Devices'ta YENIDEN gorunuyor
	// (yalnizca store cagrisina degil, gercek HTTP yanitina bakiyoruz).
	recDevs2 := muxIstek(h, "GET", "/api/devices?range=1h", "", izleyiciCerez, false)
	if recDevs2.Code != http.StatusOK {
		t.Fatalf("devices (sonra) beklenen 200, gelen %d", recDevs2.Code)
	}
	if !strings.Contains(recDevs2.Body.String(), ip) {
		t.Fatalf("cihaz geri alma sonrasi izleyiciye Devices listesinde yok: %s", recDevs2.Body.String())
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

// REGRESYON: kapsami daraltilmis bir YONETICI (izleyici DEGIL -- asagidaki
// uclarin hepsi zaten YoneticiGerekir ile sarili, izleyici bunlara hic
// giremiyordu) kapsam disindaki cihazlarla ilgili veriyi gormemeli/
// degistirmemeli. Onceden kural listesi, gizli cihaz listesi ve cihaz
// grubu atamasi kapsami HIC KONTROL ETMIYORDU -- Stats/Devices/Query
// (bkz. kullaniciKapsami) kapsami zaten uyguluyordu, bu ucler unutulmustu.
func TestKapsamDaraltilmisYoneticiKapsamDisiniGormez(t *testing.T) {
	h, depo := gercekMux(t)

	if _, err := depo.KullaniciEkle("kismi-yonetici", "cok-guclu-parola-42", auth.RolYonetici); err != nil {
		t.Fatalf("KullaniciEkle: %v", err)
	}
	if err := depo.ParolaDegistirmeBayraginiDusur("kismi-yonetici"); err != nil {
		t.Fatalf("bayrak: %v", err)
	}
	liste, err := depo.Kullanicilar()
	if err != nil {
		t.Fatalf("Kullanicilar: %v", err)
	}
	var id int64
	for _, u := range liste {
		if u.Ad == "kismi-yonetici" {
			id = u.ID
		}
	}
	if id == 0 {
		t.Fatal("kismi-yonetici bulunamadi")
	}
	// Yalniz 10.0.0.1'i gorebilsin; 10.0.0.2 kapsam DISINDA kalsin.
	if err := depo.KullaniciKapsamiAyarla(id, []string{"10.0.0.1"}); err != nil {
		t.Fatalf("kapsam: %v", err)
	}
	cerez := cerezAl(t, depo, "kismi-yonetici")

	store := state.Store()
	if _, err := store.KuralEkle(storage.Kural{
		HedefTipi: "domain", Hedef: "gorebilir.example", Aksiyon: "watch",
		KapsamTipi: "cihaz", Kapsam: "10.0.0.1", Olusturan: "test",
	}); err != nil {
		t.Fatalf("KuralEkle (kapsam icinde): %v", err)
	}
	if _, err := store.KuralEkle(storage.Kural{
		HedefTipi: "domain", Hedef: "goremez.example", Aksiyon: "watch",
		KapsamTipi: "cihaz", Kapsam: "10.0.0.2", Olusturan: "test",
	}); err != nil {
		t.Fatalf("KuralEkle (kapsam disi): %v", err)
	}
	if err := store.CihaziGizle("10.0.0.2"); err != nil {
		t.Fatalf("CihaziGizle: %v", err)
	}
	t.Cleanup(func() {
		kurallar, _ := store.Kurallar()
		for _, k := range kurallar {
			_ = store.KuralSil(k.ID)
		}
	})

	// 1) GET /api/kurallar: kapsam disindaki cihaza ozel kural GORUNMEMELI.
	recK := muxIstek(h, "GET", "/api/kurallar", "", cerez, false)
	if !strings.Contains(recK.Body.String(), "gorebilir.example") {
		t.Errorf("kapsam icindeki kural listede yok: %s", recK.Body.String())
	}
	if strings.Contains(recK.Body.String(), "goremez.example") {
		t.Errorf("kapsam disindaki kural listede GORUNUYOR: %s", recK.Body.String())
	}

	// 2) GET /api/devices/hidden: kapsam disindaki gizli cihaz GORUNMEMELI.
	recH := muxIstek(h, "GET", "/api/devices/hidden", "", cerez, false)
	if strings.Contains(recH.Body.String(), "10.0.0.2") {
		t.Errorf("kapsam disindaki gizli cihaz listede GORUNUYOR: %s", recH.Body.String())
	}

	// 3) PUT /api/cihaz-gruplari/{ip}: kapsam disindaki cihaza yazma
	// REDDEDILMELI (403), kapsam icindekine izin verilmeli.
	recCG1 := muxIstek(h, "PUT", "/api/cihaz-gruplari/10.0.0.2", `{"grup":"misafir"}`, cerez, true)
	if recCG1.Code != http.StatusForbidden {
		t.Errorf("kapsam disi cihaz grubu yazma: %d bekleniyordu, gelen %d", http.StatusForbidden, recCG1.Code)
	}
	recCG2 := muxIstek(h, "PUT", "/api/cihaz-gruplari/10.0.0.1", `{"grup":"misafir"}`, cerez, true)
	if recCG2.Code != http.StatusOK {
		t.Errorf("kapsam ici cihaz grubu yazma: %d bekleniyordu, gelen %d (%s)", http.StatusOK, recCG2.Code, recCG2.Body)
	}
}

// --------------------------------------------------------------------
// onizleme_test.go
// --------------------------------------------------------------------

func onizlemeIstegi(t *testing.T, hedef, esleme string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet,
		"/api/kurallar/onizleme?hedef="+hedef+"&esleme="+esleme, nil)
	handleKuralOnizleme(rec, r)
	return rec
}

// handleKuralOnizleme SALT OKUNUR calismali: gecmis sorgulardan eslesen
// alan adlarini gosterir, hicbir kural YAZMAZ.
func TestKuralOnizlemeEslesenleriGosterir(t *testing.T) {
	store := state.Store()
	if store == nil {
		t.Skip("store hazir degil")
	}
	simdi := time.Now().Add(-time.Minute)
	if _, err := store.WriteBatch([]storage.Event{
		{TS: simdi, ClientIP: "10.0.0.1", QName: "twitch.tv", QType: "A", Rcode: "NOERROR", Decision: "allow"},
		{TS: simdi, ClientIP: "10.0.0.1", QName: "www.twitch.tv", QType: "A", Rcode: "NOERROR", Decision: "allow"},
		{TS: simdi, ClientIP: "10.0.0.1", QName: "nottwitch.tv", QType: "A", Rcode: "NOERROR", Decision: "allow"},
	}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	// Kural sayisi ONCEDEN not ediliyor -- store PAKETTEKI TUM testler
	// arasinda PAYLASILIYOR (bkz. TestMain), bu yuzden "bos olmali"
	// varsayilamaz; yalniz "DEGISMEMELI" kanitlanabilir.
	oncekiKurallar, _ := store.Kurallar()

	rec := onizlemeIstegi(t, "twitch.tv", "alt_alan_adlari")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d dondu: %s", rec.Code, rec.Body)
	}

	var sonuc storage.OlasiEslesmelerSonucu
	if err := json.Unmarshal(rec.Body.Bytes(), &sonuc); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	if len(sonuc.Eslesenler) != 2 {
		t.Errorf("%d eslesen var, 2 olmaliydi (twitch.tv + www.twitch.tv): %+v", len(sonuc.Eslesenler), sonuc.Eslesenler)
	}
	for _, e := range sonuc.Eslesenler {
		if e.Domain == "nottwitch.tv" {
			t.Error("nottwitch.tv yanlislikla eslesti")
		}
	}

	// Kural YAZILMADI: onizleme sonrasi kural SAYISI DEGISMEMELI.
	sonrakiKurallar, _ := store.Kurallar()
	if len(sonrakiKurallar) != len(oncekiKurallar) {
		t.Errorf("onizleme kural yazmis: once=%d sonra=%d", len(oncekiKurallar), len(sonrakiKurallar))
	}
}

// Bos hedef 200 donmeli (bos sonucla), 400/500 DEGIL -- panel kullanici
// daha yazmaya BASLAMADAN bu ucu cagirabilir.
func TestKuralOnizlemeBosHedef200Doner(t *testing.T) {
	if state.Store() == nil {
		t.Skip("store hazir degil")
	}
	rec := onizlemeIstegi(t, "", "tam")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d dondu: %s", rec.Code, rec.Body)
	}
	var sonuc storage.OlasiEslesmelerSonucu
	if err := json.Unmarshal(rec.Body.Bytes(), &sonuc); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	if len(sonuc.Eslesenler) != 0 {
		t.Errorf("bos hedef icin eslesen donmemeliydi: %+v", sonuc.Eslesenler)
	}
}

// Buyuk/kucuk harf ve bosluk normallestirilmeli -- kullanici "  Twitch.tv "
// yazarken paneldeki onizleme de "twitch.tv" gibi davranmali.
func TestKuralOnizlemeHedefiNormallestirir(t *testing.T) {
	store := state.Store()
	if store == nil {
		t.Skip("store hazir degil")
	}
	simdi := time.Now().Add(-time.Minute)
	if _, err := store.WriteBatch([]storage.Event{
		{TS: simdi, ClientIP: "10.0.0.2", QName: "twitch.tv", QType: "A", Rcode: "NOERROR", Decision: "allow"},
	}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	rec := onizlemeIstegi(t, "%20TWITCH.TV%20", "tam")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d dondu: %s", rec.Code, rec.Body)
	}
	var sonuc storage.OlasiEslesmelerSonucu
	_ = json.Unmarshal(rec.Body.Bytes(), &sonuc)
	if len(sonuc.Eslesenler) != 1 || sonuc.Eslesenler[0].Domain != "twitch.tv" {
		t.Errorf("eslesenler = %+v, [twitch.tv] olmaliydi", sonuc.Eslesenler)
	}
}

// --------------------------------------------------------------------
// saglik_kuralmotoru_test.go
// --------------------------------------------------------------------

// Bulgu 4 (denetim 2026-09-06): "1M kural yuklendiginde bellekte ne
// oluyor" sorusunun canli sistemde cevabi yoktu -- DugumSayisi() yalnizca
// tools/ altinda, KuralSayisi() yalnizca acilis logunda gorunuyordu.
// Trie'nin heap payi Prometheus'un genel go_memstats metriginden de
// ayristirilamiyordu.
func TestHealthKuralMotoruAlaniDoner(t *testing.T) {
	t.Cleanup(func() { state.KuralMotoruAyarla(nil) })
	state.KuralMotoruAyarla(func() state.KuralMotoruDurumu {
		return state.KuralMotoruDurumu{
			AlanAdiKurali: 10, ServisKurali: 2, KategoriKurali: 1,
			BenzeriKurali: 3, Siniflandirma: 2279, TrieDugum: 4102,
			SonYuklemeMS: 12.5,
		}
	})

	rec := istek(t, handleHealth, "/api/health")
	var govde map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}

	motor, ok := govde["kural_motoru"].(map[string]any)
	if !ok {
		t.Fatalf("govdede kural_motoru alani yok: %v", govde)
	}
	for alan, beklenen := range map[string]float64{
		"alan_adi_kurali": 10, "servis_kurali": 2, "kategori_kurali": 1,
		"benzeri_kurali": 3, "siniflandirma": 2279, "trie_dugum": 4102,
		"son_yukleme_ms": 12.5,
	} {
		if motor[alan] != beklenen {
			t.Errorf("kural_motoru.%s = %v, %v olmaliydi", alan, motor[alan], beklenen)
		}
	}
}

// dnsfilter Corefile'da YOKSA kopru hic kurulmaz; panel bunu hata
// olarak degil "kural motoru yuklu degil" olarak gormeli (sifir degerler,
// eksik alan degil -- arayuz kosulsuz okuyabilsin).
func TestHealthKuralMotoruKopruYokkenSifirDoner(t *testing.T) {
	t.Cleanup(func() { state.KuralMotoruAyarla(nil) })
	state.KuralMotoruAyarla(nil)

	rec := istek(t, handleHealth, "/api/health")
	var govde map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	motor, ok := govde["kural_motoru"].(map[string]any)
	if !ok {
		t.Fatalf("kopru yokken de kural_motoru alani bulunmali: %v", govde)
	}
	if motor["alan_adi_kurali"] != float64(0) {
		t.Errorf("kopru yokken alan_adi_kurali sifir olmaliydi: %v", motor["alan_adi_kurali"])
	}
}

// --------------------------------------------------------------------
// saglik_test.go
// --------------------------------------------------------------------

// /api/health, kuyruk durumunu ve saklama suresini de dondurmeli.
//
// Neden: kayit kaybinin iki kaynagi var ve ikisi de panelde gorunmuyordu.
// (1) Sink tamponu dolunca Push kaydi duserir -- "dusen" sayaci vardi ama
// arayuzde hicbir yerde gosterilmiyordu. (2) Kuyruk 200 MB'i asinca en eski
// dosyalar SILINIR -- bunun sayaci hic yoktu. Ayrica kullanicinin "verim ne
// kadar duruyor" sorusunun cevabi (saklama suresi) de hicbir uctan
// okunamiyordu.
// K2 (denetim 2026-09-02): kuyruk tahliyesinde 3 basarisiz denemeden
// sonra KALICI OLARAK dusurulen dosya sayisi ne /api/health'te ne
// panelde gorunuyordu -- sistemin en buyuk kayip yolu, kaybi gostermek
// icin var olan yerde gorunmuyordu.
func TestHealthTahliyeDusenAlaniDoner(t *testing.T) {
	t.Cleanup(func() { state.TahliyeSayaclariAyarla(func() uint64 { return 0 }) })
	state.TahliyeSayaclariAyarla(func() uint64 { return 3 })

	rec := istek(t, handleHealth, "/api/health")
	var govde map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	kayit, ok := govde["kayit"].(map[string]any)
	if !ok {
		t.Fatalf("govdede kayit alani yok: %v", govde)
	}
	if kayit["tahliye_dusen"] != float64(3) {
		t.Errorf("kayit.tahliye_dusen = %v, 3 olmaliydi", kayit["tahliye_dusen"])
	}
}

// K4 (denetim 2026-09-02): alt eklentide panik olursa CoreDNS SERVFAIL
// donuyordu ama kayit hicbir sayacta gorunmuyordu.
func TestHealthPanikAlaniDoner(t *testing.T) {
	t.Cleanup(func() { state.PanikSayaclariAyarla(func() uint64 { return 0 }) })
	state.PanikSayaclariAyarla(func() uint64 { return 2 })

	rec := istek(t, handleHealth, "/api/health")
	var govde map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	kayit, ok := govde["kayit"].(map[string]any)
	if !ok {
		t.Fatalf("govdede kayit alani yok: %v", govde)
	}
	if kayit["panik"] != float64(2) {
		t.Errorf("kayit.panik = %v, 2 olmaliydi", kayit["panik"])
	}
}

func TestHealthKuyrukDurumuVeSaklamaDoner(t *testing.T) {
	t.Cleanup(func() { state.SaklamaAyarla(0) })
	state.SaklamaAyarla(168 * time.Hour)

	rec := istek(t, handleHealth, "/api/health")
	if rec.Code != http.StatusOK {
		t.Fatalf("beklenen 200, gelen %d: %s", rec.Code, rec.Body)
	}

	var govde map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}

	kuyruk, ok := govde["kuyruk"].(map[string]any)
	if !ok {
		t.Fatalf("govdede kuyruk alani yok: %v", govde)
	}
	for _, alan := range []string{"dosya", "bayt", "budanan_dosya", "budanan_bayt"} {
		if _, varmi := kuyruk[alan]; !varmi {
			t.Errorf("kuyruk.%s alani yok: %v", alan, kuyruk)
		}
	}

	if govde["saklama_saat"] != float64(168) {
		t.Errorf("saklama_saat = %v, 168 olmaliydi", govde["saklama_saat"])
	}
}

// Saklama ayarlanmadiysa (temizlik kapali) alan 0 donmeli, kaybolmamali --
// panel "suresiz" yazabilsin.
func TestHealthSaklamaAyarlanmadiysaSifir(t *testing.T) {
	t.Cleanup(func() { state.SaklamaAyarla(0) })
	state.SaklamaAyarla(0)

	rec := istek(t, handleHealth, "/api/health")
	var govde map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	if govde["saklama_saat"] != float64(0) {
		t.Errorf("saklama_saat = %v, 0 olmaliydi", govde["saklama_saat"])
	}
}

// Kuyruk durumu OKUNAMAZSA panel sifir gostermemeli.
//
// Bu commit'in tezi "sessiz kayip kabul edilemez". Hata durumunda alani
// govdeye hic koymamak, spool dizini okunamadiginda (izin sorunu, disk
// hatasi) panelin "Budanan: 0 dosya" yani "her sey yolunda" demesine yol
// acardi -- tam bir basarisizlik mukemmel saglik gibi gorunurdu.
func TestHealthKuyrukOkunamazsaHataAlaniDoner(t *testing.T) {
	govde := kuyrukGovdesi(storage.KuyrukDurumu{}, errors.New("spool dizini okunamadi"))

	if govde["hata"] == nil || govde["hata"] == "" {
		t.Errorf("hata alani bos: %v", govde)
	}
	if _, varmi := govde["dosya"]; varmi {
		t.Errorf("hata durumunda sayilar konmamali (sifir yaniltir): %v", govde)
	}
}

func TestHealthKuyrukOkunduysaSayilariDoner(t *testing.T) {
	govde := kuyrukGovdesi(storage.KuyrukDurumu{
		DosyaSayisi: 3, ToplamBayt: 1024, BudananDosya: 1, BudananBayt: 512,
		UstSinir: 200 << 20,
	}, nil)

	if govde["hata"] != nil {
		t.Errorf("hata olmamaliydi: %v", govde)
	}
	if govde["dosya"] != 3 || govde["budanan_dosya"] != uint64(1) {
		t.Errorf("sayilar yanlis: %v", govde)
	}
	// Ust sinir panelde SABIT KODLU olmamali; kaynak querylog'daki
	// kuyrukUstSinirBayt ve panel onu buradan okumali.
	if govde["ust_sinir"] == nil {
		t.Errorf("ust_sinir alani yok: %v", govde)
	}
}

// dsn (veritabani DOSYA YOLU) yalnizca yoneticiye gosterilir.
//
// Izleyici rolunun amaci "izle, isletme bilgisine karisma". Sunucunun
// dosya sistemi duzenini ogrenmek tek basina devralma degil ama kesif
// degeri var ve rol modelinin niyetiyle celisiyor. Sayaclar herkese acik
// kaliyor: Sistem durumu bolumu izleyici icin de anlamli.
func TestHealthDsnYalnizcaYoneticiye(t *testing.T) {
	rec := istek(t, handleHealth, "/api/health")

	var govde map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}

	// istek() Koru'yu atladigi icin context'te kullanici YOK -- yonetici
	// olmayan durumun ta kendisi.
	if _, varmi := govde["dsn"]; varmi {
		t.Errorf("dsn yonetici olmayana sizdi: %v", govde["dsn"])
	}
	// Sayaclar yine de donmeli.
	if _, varmi := govde["kayit"]; !varmi {
		t.Errorf("kayit sayaclari kayboldu: %v", govde)
	}
}

// --------------------------------------------------------------------
// saglik_udp_test.go
// --------------------------------------------------------------------

// Bulgu 3 (denetim 2026-09-06): UDP alma tamponu tastiginda paketler
// CEKIRDEKTE dusuyor. Surec o paketleri hic gormedigi icin Sink.dropped
// dahil projedeki HICBIR sayac bu kaybi yakalayamaz -- "her sorguyu
// goruyoruz" iddiasinin en sessiz kor noktasi.
func TestHealthUDPGirisHatasiAlaniDoner(t *testing.T) {
	t.Cleanup(func() { state.UDPSayaclariAyarla(nil) })
	state.UDPSayaclariAyarla(func() (uint64, bool) { return 17, true })

	rec := istek(t, handleHealth, "/api/health")
	var govde map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}

	udp, ok := govde["udp"].(map[string]any)
	if !ok {
		t.Fatalf("govdede udp alani yok: %v", govde)
	}
	if udp["giris_hatasi"] != float64(17) {
		t.Errorf("udp.giris_hatasi = %v, 17 olmaliydi", udp["giris_hatasi"])
	}
	if udp["destekleniyor"] != true {
		t.Errorf("udp.destekleniyor = %v, true olmaliydi", udp["destekleniyor"])
	}
}

// "0 hata" ile "olculemiyor" AYIRT EDILEBILMELI: ikisi de sifir
// gosterirse kor nokta kapatilmis gibi gorunur, oysa kapatilmamistir.
func TestHealthUDPOlculemediginde0IleAyrilir(t *testing.T) {
	t.Cleanup(func() { state.UDPSayaclariAyarla(nil) })
	state.UDPSayaclariAyarla(nil)

	rec := istek(t, handleHealth, "/api/health")
	var govde map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	udp, ok := govde["udp"].(map[string]any)
	if !ok {
		t.Fatalf("kopru yokken de udp alani bulunmali: %v", govde)
	}
	if udp["destekleniyor"] != false {
		t.Errorf("kopru yokken destekleniyor=false olmaliydi: %v", udp["destekleniyor"])
	}
}

// --------------------------------------------------------------------
// ulke_test.go
// --------------------------------------------------------------------

// Panel satiri ulke kodunu VE bayragi tasimali.
//
// Bayrak sunucuda uretiliyor, istemcide degil: bayrak formulu (harfleri
// Regional Indicator tabanina kaydirma) ve "gecersiz kodda beyaz bayrak"
// kurali tek yerde kalsin. Aksi halde ayni mantik hem geoflag'de hem
// app.js'te durur ve biri degisince digeri sessizce eskir.
func TestNewRowUlkeKoduVeBayragiTasir(t *testing.T) {
	r := newRow(storage.Event{
		QName:       "github.com",
		Answers:     []string{"140.82.121.3"},
		CountryCode: "DE",
	})

	if r.CountryCode != "DE" {
		t.Errorf("country_code = %q, beklenen DE", r.CountryCode)
	}
	if r.CountryFlag != "\U0001F1E9\U0001F1EA" {
		t.Errorf("country_flag = %q (% x)", r.CountryFlag, r.CountryFlag)
	}
}

// Ulke bilinmiyorsa (anycast, ozel adres, cevapsiz sorgu) bayrak alani
// BOS kalmali -- beyaz bayrak DEGIL. Panelde her satira bir sembol
// koymak, gercekten cozulmus ulkelerle bilinmeyenleri gorsel olarak
// birbirine karistirirdi; bos hucre daha durust.
func TestNewRowUlkeYoksaBayrakBosKalir(t *testing.T) {
	r := newRow(storage.Event{QName: "one.one.one.one", Answers: []string{"1.1.1.1"}})

	if r.CountryCode != "" {
		t.Errorf("country_code = %q, bos olmaliydi", r.CountryCode)
	}
	if r.CountryFlag != "" {
		t.Errorf("country_flag = %q, bos olmaliydi", r.CountryFlag)
	}
}

// Ulke kodu YAPISAL olarak dogrulanmali: tam iki ASCII harf.
//
// Kacislama tek basina yeterli bir savunma degil, cunku dogrulugu alttaki
// SQL lehcesinin davranisina bagli (bkz. storage/openobserve.go:sqlMetin). Iki
// harf kisiti lehceden BAGIMSIZ ve kesin: enjeksiyon icin gereken hicbir
// karakter gecemez. Bedeli sifir, cunku gecerli her alpha-2 kodu zaten
// iki harf.
func TestUlkeKoduDogrulama(t *testing.T) {
	testler := []struct {
		girdi   string
		gecerli bool
	}{
		{"TR", true},
		{"us", true},
		{"", true}, // bos = filtre yok
		{"USA", false},
		{"T", false},
		{"12", false},
		{"T'", false},
		{`\' OR 1=1 --`, false},
		{"T ", false},
	}

	for _, tc := range testler {
		if got := ulkeKoduGecerli(tc.girdi); got != tc.gecerli {
			t.Errorf("ulkeKoduGecerli(%q) = %v, beklenen %v", tc.girdi, got, tc.gecerli)
		}
	}
}

// --------------------------------------------------------------------
// zamanplani_test.go
// --------------------------------------------------------------------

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

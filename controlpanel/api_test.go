package controlpanel

import (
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

	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
	"github.com/aydemirbrkay/coredns-lab/storage/observetest"
)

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

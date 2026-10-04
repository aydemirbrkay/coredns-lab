package arsiv

import (
	"bytes"
	"encoding/json"
	"io"
	golog "log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/redis"
)

const basariliYanit = `{"code":200,"status":[{"name":"dns_sorgulari","successful":2,"failed":0}]}`

// sahteOO, OpenObserve ingest ucunu taklit eder; gelen her toplu isi
// ham satirlar olarak kanala koyar.
func sahteOO(t *testing.T, durum int, govde string) (*httptest.Server, chan []map[string]any) {
	t.Helper()
	gelen := make(chan []map[string]any, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var satirlar []map[string]any
		ham, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(ham, &satirlar)
		gelen <- satirlar
		w.WriteHeader(durum)
		io.WriteString(w, govde)
	}))
	t.Cleanup(srv.Close)
	return srv, gelen
}

func ornekKayit(alan string) redis.CanliKayit {
	return redis.CanliKayit{
		Zaman: time.Date(2026, 10, 1, 12, 0, 0, 123456000, time.UTC),
		Cihaz: "127.0.0.1", Tip: "A", Alan: alan,
		Kategori: "sosyal_medya", Platform: "instagram",
		Sonuc: "NOERROR", Karar: "block", Ipler: []string{"0.0.0.0"},
	}
}

func TestGonderDogruUcaBasicAuthIleDiziGonderir(t *testing.T) {
	var yol, kullanici, parola string
	var authVar bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		yol = r.URL.Path
		kullanici, parola, authVar = r.BasicAuth()
		var satirlar []map[string]any
		_ = json.NewDecoder(r.Body).Decode(&satirlar)
		if len(satirlar) != 2 || satirlar[0]["alan"] != "a.com" || satirlar[0]["karar"] != "block" {
			t.Errorf("govde beklenmedik: %+v", satirlar)
		}
		// _timestamp mikrosaniye: kaydin KENDI zamani, alim zamani degil.
		if ts, _ := satirlar[0]["_timestamp"].(float64); int64(ts) != ornekKayit("").Zaman.UnixMicro() {
			t.Errorf("_timestamp = %v", satirlar[0]["_timestamp"])
		}
		io.WriteString(w, basariliYanit)
	}))
	defer srv.Close()

	y := &OpenObserveYazici{istemci: srv.Client(), ingestURL: ingestAdresi(srv.URL+"/", "dns_sorgulari"),
		kullanici: "u", parola: "p"}
	kayip, err := y.gonder([]redis.CanliKayit{ornekKayit("a.com"), ornekKayit("b.com")})
	if err != nil || kayip != 0 {
		t.Fatalf("gonder: kayip=%d err=%v", kayip, err)
	}
	if yol != "/api/default/dns_sorgulari/_json" {
		t.Errorf("yol = %q", yol)
	}
	if !authVar || kullanici != "u" || parola != "p" {
		t.Errorf("Basic Auth eksik/yanlis: %q %q %v", kullanici, parola, authVar)
	}
}

// HTTP 200 tek basina YETMEZ: satir basina red govdedeki failed'da.
func TestGonderFailedVarsaKayipSayar(t *testing.T) {
	srv, _ := sahteOO(t, http.StatusOK, `{"code":200,"status":[{"name":"dns_sorgulari","successful":1,"failed":2}]}`)
	y := &OpenObserveYazici{istemci: srv.Client(), ingestURL: ingestAdresi(srv.URL, "dns_sorgulari")}
	kayip, err := y.gonder([]redis.CanliKayit{ornekKayit("a"), ornekKayit("b"), ornekKayit("c")})
	if err == nil || kayip != 2 {
		t.Fatalf("kayip=%d err=%v, beklenen kayip=2 ve hata", kayip, err)
	}
}

// OpenObserve'un kismi redde dondurdugu "error" metni loglanmaliydi --
// eskiden sadece "failed" SAYISI okunuyordu, NEDEN tamamen atiliyordu
// (bulgu 2b-8). Ayni neden art arda gelirse (bir dakika icinde)
// TEKRAR loglanmamali; farkli bir neden gelirse HEMEN loglanmali.
func TestKismiRedNedeniLoglanir(t *testing.T) {
	var buf bytes.Buffer
	golog.SetOutput(&buf)
	t.Cleanup(func() { golog.SetOutput(os.Stderr) })

	srv, _ := sahteOO(t, http.StatusOK, `{"code":200,"status":[{"name":"dns_sorgulari","successful":1,"failed":2,"error":"Too old data, retention period is 30 days"}]}`)
	y := &OpenObserveYazici{istemci: srv.Client(), ingestURL: ingestAdresi(srv.URL, "dns_sorgulari")}

	if _, err := y.gonder([]redis.CanliKayit{ornekKayit("a"), ornekKayit("b")}); err == nil {
		t.Fatal("kismi redde hata bekleniyordu")
	}
	if !strings.Contains(buf.String(), "Too old data") {
		t.Fatalf("red nedeni loglanmaliydi, gelen log: %q", buf.String())
	}

	// AYNI neden hemen tekrar gelirse (1 dakika icinde) TEKRAR loglanmaz.
	buf.Reset()
	if _, err := y.gonder([]redis.CanliKayit{ornekKayit("a")}); err == nil {
		t.Fatal("kismi redde hata bekleniyordu")
	}
	if buf.Len() != 0 {
		t.Fatalf("ayni neden bir dakika icinde TEKRAR loglanmamaliydi, gelen: %q", buf.String())
	}
}

func TestGonderHTTPHatasindaTumTopluKayip(t *testing.T) {
	srv, _ := sahteOO(t, http.StatusUnauthorized, `{"code":401,"message":"unauthorized"}`)
	y := &OpenObserveYazici{istemci: srv.Client(), ingestURL: ingestAdresi(srv.URL, "dns_sorgulari")}
	kayip, err := y.gonder([]redis.CanliKayit{ornekKayit("a"), ornekKayit("b")})
	if err == nil || kayip != 2 {
		t.Fatalf("kayip=%d err=%v, beklenen kayip=2 ve hata", kayip, err)
	}
}

// Yanit vermeyen sunucu gonderim goroutine'ini sonsuza kadar tutmamali:
// tutarsa kuyruk dolar ve TUM yeni kayitlar duser.
func TestGonderZamanAsimindaTakilmaz(t *testing.T) {
	birak := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-birak
	}))
	t.Cleanup(func() { close(birak); srv.Close() })

	y := &OpenObserveYazici{istemci: &http.Client{Timeout: 50 * time.Millisecond},
		ingestURL: ingestAdresi(srv.URL, "dns_sorgulari")}
	bas := time.Now()
	kayip, err := y.gonder([]redis.CanliKayit{ornekKayit("a")})
	if err == nil || kayip != 1 {
		t.Fatalf("kayip=%d err=%v", kayip, err)
	}
	if gecen := time.Since(bas); gecen > time.Second {
		t.Fatalf("gonder zaman asimina ragmen %v bekledi", gecen)
	}
}

// DNS sicak yolu: kuyruk doluysa KaydiYaz ANINDA donmeli ve saymali.
func TestKaydiYazKuyrukDoluysaBloklamazVeSayar(t *testing.T) {
	y := &OpenObserveYazici{kuyruk: make(chan redis.CanliKayit, 1)} // tuketici YOK
	y.KaydiYaz(ornekKayit("a"))
	bitti := make(chan struct{})
	go func() { y.KaydiYaz(ornekKayit("b")); close(bitti) }()
	select {
	case <-bitti:
	case <-time.After(time.Second):
		t.Fatal("KaydiYaz dolu kuyrukta blokladi")
	}
	if y.Dusurulen() != 1 {
		t.Fatalf("Dusurulen = %d, beklenen 1", y.Dusurulen())
	}
}

func TestCalistirTopluBoyutaUlasincaGonderir(t *testing.T) {
	srv, gelen := sahteOO(t, http.StatusOK, basariliYanit)
	y := yeni(srv.URL, "dns_sorgulari", "u", "p", 10, 3, time.Hour) // sure tetiklemesin
	for _, a := range []string{"a", "b", "c"} {
		y.KaydiYaz(ornekKayit(a))
	}
	select {
	case satirlar := <-gelen:
		if len(satirlar) != 3 {
			t.Fatalf("toplu boyut = %d, beklenen 3", len(satirlar))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("toplu boyuta ulasildi ama gonderilmedi")
	}
}

func TestCalistirSureDolunacaGonderir(t *testing.T) {
	srv, gelen := sahteOO(t, http.StatusOK, basariliYanit)
	y := yeni(srv.URL, "dns_sorgulari", "u", "p", 10, 100, 20*time.Millisecond)
	y.KaydiYaz(ornekKayit("tek"))
	select {
	case satirlar := <-gelen:
		if len(satirlar) != 1 || satirlar[0]["alan"] != "tek" {
			t.Fatalf("beklenmedik toplu: %+v", satirlar)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("bekleme suresi doldu ama gonderilmedi")
	}
}

// Log spam onlemi: kesinti boyunca her toplu iste degil, yalnizca durum
// DEGISINCE loglanir -- hatada bayragi bunu izler.
func TestGonderVeKaydetYalnizcaDurumDegisinceIsaretler(t *testing.T) {
	var mu sync.Mutex
	durum := http.StatusInternalServerError
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.WriteHeader(durum)
		io.WriteString(w, basariliYanit)
	}))
	defer srv.Close()
	y := &OpenObserveYazici{istemci: srv.Client(), ingestURL: ingestAdresi(srv.URL, "dns_sorgulari")}

	y.gonderVeKaydet([]redis.CanliKayit{ornekKayit("a")})
	if !y.hatada.Load() || y.Dusurulen() != 1 {
		t.Fatalf("hata sonrasi: hatada=%v dusurulen=%d", y.hatada.Load(), y.Dusurulen())
	}
	mu.Lock()
	durum = http.StatusOK
	mu.Unlock()
	y.gonderVeKaydet([]redis.CanliKayit{ornekKayit("a")})
	if y.hatada.Load() {
		t.Fatal("basarili gonderimden sonra hatada false olmali")
	}
}

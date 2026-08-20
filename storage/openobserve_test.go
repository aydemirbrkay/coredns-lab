package storage

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Adim 0 olcumu: ingest yaniti stream basina successful/failed sayisi
// veriyor. HTTP 200 tek basina yeterli DEGIL -- failed>0 sessiz veri
// kaybi demek.
func TestIngestGovdeyiDogruGonderir(t *testing.T) {
	var (
		yol   string
		yetki string
		govde []map[string]any
		ctype string
	)
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		yol = r.URL.Path
		yetki = r.Header.Get("Authorization")
		ctype = r.Header.Get("Content-Type")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &govde)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"code":200,"status":[{"name":"dns_queries","successful":2,"failed":0}]}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "root@ornek.local", "gizli")
	err := o.Ingest("dns_queries", []map[string]any{
		{"_timestamp": int64(1787213801000000), "client_ip": "10.0.0.1"},
		{"_timestamp": int64(1787213802000000), "client_ip": "10.0.0.2"},
	})
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}

	if yol != "/api/default/dns_queries/_json" {
		t.Errorf("yol = %q", yol)
	}
	if !strings.HasPrefix(yetki, "Basic ") {
		t.Errorf("Authorization basligi yok: %q", yetki)
	}
	if ctype != "application/json" {
		t.Errorf("Content-Type = %q", ctype)
	}
	if len(govde) != 2 || govde[0]["client_ip"] != "10.0.0.1" {
		t.Errorf("govde yanlis: %+v", govde)
	}
}

// failed>0 HTTP 200 ile birlikte gelebiliyor; sessizce gecilmemeli.
func TestIngestKismiBasarisizligiHataSayar(t *testing.T) {
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"code":200,"status":[{"name":"dns_queries","successful":1,"failed":2}]}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	err := o.Ingest("dns_queries", []map[string]any{{"a": 1}})
	if err == nil {
		t.Fatal("failed>0 icin hata bekleniyordu")
	}
	if !strings.Contains(err.Error(), "2") {
		t.Errorf("hata mesajinda basarisiz sayisi yok: %v", err)
	}
}

func TestIngestHTTPHatasiniDondurur(t *testing.T) {
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"code":401,"message":"unauthorized"}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	if err := o.Ingest("dns_queries", []map[string]any{{"a": 1}}); err == nil {
		t.Fatal("401 icin hata bekleniyordu")
	}
}

func TestIngestBosListeyeIstekAtmaz(t *testing.T) {
	var cagrildi bool
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cagrildi = true
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	if err := o.Ingest("dns_queries", nil); err != nil {
		t.Fatalf("bos liste hata dondurdu: %v", err)
	}
	if cagrildi {
		t.Error("bos liste icin HTTP istegi atildi")
	}
}

// Adim 0 olcumu: yanitta is_partial alani var. Sorgu kismi sonuc
// donebiliyor; sayima dayanan hicbir karar buna guvenmemeli.
func TestAraIsPartialGelinceHataDondurur(t *testing.T) {
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"hits":[{"n":1}],"total":1,"is_partial":true}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	_, err := o.Ara("SELECT 1", time.Unix(0, 0), time.Unix(100, 0), 10, 0)
	if err == nil {
		t.Fatal("is_partial=true icin hata bekleniyordu")
	}
	if !strings.Contains(err.Error(), "kismi") {
		t.Errorf("hata mesaji kismi sonuctan bahsetmiyor: %v", err)
	}
}

func TestAraSorguGovdesiniDogruKurar(t *testing.T) {
	var govde struct {
		Query struct {
			SQL       string `json:"sql"`
			StartTime int64  `json:"start_time"`
			EndTime   int64  `json:"end_time"`
			From      int    `json:"from"`
			Size      int    `json:"size"`
		} `json:"query"`
	}
	var yol string
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		yol = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &govde)
		io.WriteString(w, `{"hits":[],"total":0,"is_partial":false}`)
	}))
	defer sunucu.Close()

	bas := time.Unix(1000, 0)
	bit := time.Unix(2000, 0)
	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	if _, err := o.Ara("SELECT * FROM x", bas, bit, 50, 10); err != nil {
		t.Fatalf("Ara: %v", err)
	}

	if yol != "/api/default/_search" {
		t.Errorf("yol = %q", yol)
	}
	if govde.Query.SQL != "SELECT * FROM x" {
		t.Errorf("sql = %q", govde.Query.SQL)
	}
	// Mikrosaniye olmali.
	if govde.Query.StartTime != 1000*1000000 {
		t.Errorf("start_time = %d, mikrosaniye olmaliydi", govde.Query.StartTime)
	}
	if govde.Query.EndTime != 2000*1000000 {
		t.Errorf("end_time = %d", govde.Query.EndTime)
	}
	if govde.Query.Size != 50 || govde.Query.From != 10 {
		t.Errorf("size/from = %d/%d", govde.Query.Size, govde.Query.From)
	}
}

func TestAraSonuclariDondurur(t *testing.T) {
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"hits":[
			{"_timestamp":1787213801000000,"client_ip":"10.0.0.1","latency_ms":12.5},
			{"_timestamp":1787213802000000,"client_ip":"10.0.0.2","latency_ms":1.2}
		],"total":2,"is_partial":false}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s, err := o.Ara("SELECT 1", time.Unix(0, 0), time.Unix(100, 0), 10, 0)
	if err != nil {
		t.Fatalf("Ara: %v", err)
	}
	if s.Total != 2 || len(s.Hits) != 2 {
		t.Fatalf("total=%d hits=%d", s.Total, len(s.Hits))
	}
	if s.Hits[0]["client_ip"] != "10.0.0.1" {
		t.Errorf("ilk kayit: %+v", s.Hits[0])
	}
}

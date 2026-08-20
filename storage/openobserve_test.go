package storage

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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

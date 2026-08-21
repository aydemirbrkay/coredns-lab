package observetest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestSmokeIngestVeAra(t *testing.T) {
	s := Yeni(t)

	kayitlar := []map[string]any{
		{"_timestamp": int64(1787213801000000), "client_ip": "10.0.0.1", "qname": "a.com",
			"base_domain": "a.com", "qtype": "A", "rcode": "NOERROR", "answers": "1.2.3.4",
			"decision": "allow", "rule_id": "", "latency_ms": 12.5, "profile": "", "service": ""},
		{"_timestamp": int64(1787213802000000), "client_ip": "10.0.0.2", "qname": "b.com",
			"base_domain": "b.com", "qtype": "A", "rcode": "NOERROR", "answers": "",
			"decision": "block", "rule_id": "", "latency_ms": 1.0, "profile": "", "service": ""},
	}
	b, _ := json.Marshal(kayitlar)
	resp, err := http.Post(s.URL+"/api/default/dns_queries/_json", "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("ingest status: %d", resp.StatusCode)
	}

	istek := map[string]any{
		"query": map[string]any{
			"sql": `SELECT _timestamp, client_ip, qname FROM "dns_queries" WHERE client_ip = '10.0.0.1' ORDER BY _timestamp DESC`,
			// start_time BILEREK 0 DEGIL (1 mikrosaniye): bkz.
			// TestAramaBaslangicSifirIseGercekOpenObserveGibiHataVerir --
			// tam 0 GERCEK sunucuda 400 "invalid time range" doner, bu
			// smoke testin amaci o degil.
			"start_time": int64(1),
			"end_time":   time.Now().UnixMicro(),
			"from":       0,
			"size":       10,
		},
	}
	ib, _ := json.Marshal(istek)
	resp2, err := http.Post(s.URL+"/api/default/_search", "application/json", bytes.NewReader(ib))
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	defer resp2.Body.Close()
	var sonuc struct {
		Hits      []map[string]any `json:"hits"`
		Total     int              `json:"total"`
		IsPartial bool             `json:"is_partial"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&sonuc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if sonuc.IsPartial {
		t.Fatal("is_partial true")
	}
	if len(sonuc.Hits) != 1 {
		t.Fatalf("hits = %d, beklenen 1: %+v", len(sonuc.Hits), sonuc.Hits)
	}
	if sonuc.Hits[0]["client_ip"] != "10.0.0.1" {
		t.Errorf("client_ip = %v", sonuc.Hits[0]["client_ip"])
	}
}

func TestSmokeHistogram(t *testing.T) {
	s := Yeni(t)
	base := time.Date(2026, 8, 20, 8, 0, 0, 0, time.UTC)
	kayitlar := []map[string]any{
		{"_timestamp": base.UnixMicro(), "client_ip": "10.0.0.1", "decision": "allow"},
		{"_timestamp": base.Add(2 * time.Minute).UnixMicro(), "client_ip": "10.0.0.1", "decision": "allow"},
		{"_timestamp": base.Add(20 * time.Minute).UnixMicro(), "client_ip": "10.0.0.1", "decision": "allow"},
	}
	b, _ := json.Marshal(kayitlar)
	resp, err := http.Post(s.URL+"/api/default/dns_queries/_json", "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	resp.Body.Close()

	istek := map[string]any{
		"query": map[string]any{
			"sql":        `SELECT histogram(_timestamp, '5m') AS kova, count(*) AS adet FROM "dns_queries" GROUP BY kova ORDER BY kova`,
			"start_time": base.Add(-time.Hour).UnixMicro(),
			"end_time":   base.Add(time.Hour).UnixMicro(),
			"from":       0,
			"size":       100,
		},
	}
	ib, _ := json.Marshal(istek)
	resp2, err := http.Post(s.URL+"/api/default/_search", "application/json", bytes.NewReader(ib))
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	defer resp2.Body.Close()
	var sonuc struct {
		Hits []map[string]any `json:"hits"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&sonuc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(sonuc.Hits) != 2 {
		t.Fatalf("kova sayisi = %d, beklenen 2: %+v", len(sonuc.Hits), sonuc.Hits)
	}
	if sonuc.Hits[0]["kova"] != "2026-08-20T08:00:00" {
		t.Errorf("ilk kova = %v", sonuc.Hits[0]["kova"])
	}
	if fmt.Sprint(sonuc.Hits[0]["adet"]) != "2" {
		t.Errorf("ilk kova adet = %v", sonuc.Hits[0]["adet"])
	}
}

// TestAramaBaslangicSifirIseGercekOpenObserveGibiHataVerir, GERCEK
// OpenObserve v0.92.2 sunucusuna karsi Gorev 9b'de tools/dbcheck
// calistirilirken bulunan, belgelenmemis bir kisiti dogruluyor: start_time
// TAM OLARAK 0 ise sunucu "invalid time range" ile 400 donuyor -- ayni
// end_time gecerli olsa bile. 1 mikrosaniye gibi 0'dan farkli, pratikte
// "epoch"la ayni anlama gelen bir deger sorunsuz calisiyor.
//
// storage/store.go:aralik bu yuzden bos Since'i time.Unix(0,0) YERINE
// time.UnixMicro(1)'e cozuyor -- bu test o kalibrasyonun sahte sunucu
// tarafini kilitliyor.
func TestAramaBaslangicSifirIseGercekOpenObserveGibiHataVerir(t *testing.T) {
	s := Yeni(t)

	istek := map[string]any{
		"query": map[string]any{
			"sql":        `SELECT count(*) AS n FROM "dns_queries"`,
			"start_time": int64(0),
			"end_time":   time.Now().UnixMicro(),
			"from":       0,
			"size":       1,
		},
	}
	ib, _ := json.Marshal(istek)
	resp, err := http.Post(s.URL+"/api/default/_search", "application/json", bytes.NewReader(ib))
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, beklenen 400 (invalid time range)", resp.StatusCode)
	}
}

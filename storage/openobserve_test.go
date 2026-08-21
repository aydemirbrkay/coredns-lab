package storage

import (
	"encoding/json"
	"fmt"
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

// Gorev 10: GERCEK sunucuya karsi bulundu. Taze bir kurulumda dns_queries
// stream'i ilk DNS sorgusu ingest edilmeden var olmuyor; o ana kadar
// _search'e her cagri HTTP 400 + {"code":20002,...} donuyor. Bu VERI KAYBI
// degil -- henuz veri YOK demektir. Duzeltmeden once Ara() bunu genel bir
// HTTP hatasi sayip donduruyordu, panel taze kurulumda "bos gosterge
// panosu" yerine hata gosteriyordu.
func TestAraStreamYokBosSonucDoner(t *testing.T) {
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"code":20002,"message":"Search stream not found: dns_queries","error_detail":"","trace_id":"x"}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s, err := o.Ara(`SELECT count(*) FROM "dns_queries"`, time.Unix(0, 1), time.Unix(100, 0), 10, 0)
	if err != nil {
		t.Fatalf("stream henuz yokken hata donmemeliydi: %v", err)
	}
	if s == nil || len(s.Hits) != 0 || s.Total != 0 || s.IsPartial {
		t.Errorf("bos sonuc bekleniyordu, alinan: %+v", s)
	}
}

// Ayni HTTP durum kodu (400) baska bir govde koduyla gelirse ozel muamele
// GORMEMELI -- yalnizca 20002 "veri yok" anlamina gelir, baska bir 400
// gercek bir hatadir (orn. gecersiz SQL, gecersiz zaman araligi) ve
// sessizce yutulmamali.
func TestAraBaskaGovdeKoduHataOlarakKalir(t *testing.T) {
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"code":10000,"message":"Error# [file_list] invalid time range"}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	_, err := o.Ara(`SELECT count(*) FROM "dns_queries"`, time.Unix(0, 1), time.Unix(100, 0), 10, 0)
	if err == nil {
		t.Fatal("baska bir govde kodu icin hata bekleniyordu")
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

// Adim 0 olcumu (BELGELENMEMIS): data_by_time_range yalnizca saat basina
// hizali aralik kabul ediyor. Hizasiz deger:
//
//	{"code":400,"message":"Error# Start time must be with zero minute and second"}
func TestSaatBasinaYuvarlaAsagiYuvarlar(t *testing.T) {
	girdi := time.Date(2026, 8, 20, 14, 37, 52, 123456789, time.UTC)
	bekle := time.Date(2026, 8, 20, 14, 0, 0, 0, time.UTC)
	if got := SaatBasinaYuvarla(girdi); !got.Equal(bekle) {
		t.Errorf("SaatBasinaYuvarla = %v, beklenen %v", got, bekle)
	}
}

func TestAraligiSilHizaliGonderir(t *testing.T) {
	var sorgu string
	var yol string
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		yol = r.URL.Path
		sorgu = r.URL.RawQuery
		io.WriteString(w, `{"id":"3IAj6KXQdZYUxA5fyWDwU3TlPKS"}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	// Bilerek hizasiz degerler veriliyor.
	bas := time.Date(2026, 8, 20, 7, 41, 3, 0, time.UTC)
	bit := time.Date(2026, 8, 20, 9, 12, 44, 0, time.UTC)

	id, err := o.AraligiSil("dns_queries", bas, bit)
	if err != nil {
		t.Fatalf("AraligiSil: %v", err)
	}
	if id != "3IAj6KXQdZYUxA5fyWDwU3TlPKS" {
		t.Errorf("job id = %q", id)
	}
	if yol != "/api/default/streams/dns_queries/data_by_time_range" {
		t.Errorf("yol = %q", yol)
	}

	beklenenBas := time.Date(2026, 8, 20, 7, 0, 0, 0, time.UTC).UnixMicro()
	beklenenBit := time.Date(2026, 8, 20, 9, 0, 0, 0, time.UTC).UnixMicro()
	if !strings.Contains(sorgu, fmt.Sprintf("start=%d", beklenenBas)) {
		t.Errorf("start hizali degil: %s", sorgu)
	}
	if !strings.Contains(sorgu, fmt.Sprintf("end=%d", beklenenBit)) {
		t.Errorf("end hizali degil: %s", sorgu)
	}
}

func TestAraligiSilBosAralikIcinIstekAtmaz(t *testing.T) {
	var cagrildi bool
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cagrildi = true
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	// Yuvarlandiktan sonra baslangic == bitis: silinecek bir sey yok.
	an := time.Date(2026, 8, 20, 7, 10, 0, 0, time.UTC)
	if _, err := o.AraligiSil("dns_queries", an, an.Add(5*time.Minute)); err != nil {
		t.Fatalf("bos aralik hata dondurdu: %v", err)
	}
	if cagrildi {
		t.Error("bos aralik icin istek atildi")
	}
}

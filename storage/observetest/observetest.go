// Package observetest, storage ve controlpanel testleri icin OpenObserve
// API'sini taklit eden bir HTTP sunucusu saglar.
//
// Neden SQLite motoru: OpenObserve'un _search SQL diyalekti standart SQL'e
// yakin (DataFusion tabanli). Testler icin elle bir SQL yorumlayici yazmak
// yerine, projede zaten bulunan modernc.org/sqlite'i kullanip gelen sorgu
// metnini kucuk donusumlerle (zaman araligi filtresi ekleme, histogram()
// cagrisini strftime'a cevirme) calistiriyoruz. Boylece yeni bir bagimlilik
// eklenmiyor ve storage/openobserve.go'nun URETTIGI GERCEK SQL metni test ediliyor
// -- ayri bir sahte model degil.
//
// Bu paket "testing" ithal ediyor ve yalnizca test ikililerinden
// kullanilmasi amaclaniyor; uretim koduna asla bagli degildir.
package observetest

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	_ "modernc.org/sqlite"
)

// Sunucu, testler icin ayaga kaldirilan sahte OpenObserve servisi.
type Sunucu struct {
	URL string

	db *sql.DB
	hs *httptest.Server

	mu              sync.Mutex
	silmeIstekleri  []SilmeIstegi
	ingestIstekleri []IngestIstegi
	ingestBasarisiz bool
	streamYok       bool
}

// SilmeIstegi, data_by_time_range ucuna gelen bir istegin gozlemi.
type SilmeIstegi struct {
	Stream string
	Start  int64 // mikrosaniye
	End    int64 // mikrosaniye
}

// IngestIstegi, _json ucuna gelen bir istegin gozlemi. Hangi stream'e
// gonderildigini gormek icin var -- eklKilitsiz stream adindan bagimsiz
// hep ayni test tablosuna yazdigi icin (SQL sema tek stream taklidi), bu
// olmadan testler "audit" ile "dns_queries"i ayirt edemez.
type IngestIstegi struct {
	Stream   string
	Kayitlar []map[string]any
}

// Yeni, testin sonunda otomatik kapatilan bir sahte sunucu kurar.
func Yeni(t *testing.T) *Sunucu {
	t.Helper()
	s, err := YeniBagimsiz()
	if err != nil {
		t.Fatalf("observetest: %v", err)
	}
	t.Cleanup(s.Kapat)
	return s
}

// YeniBagimsiz, otomatik kapanmayan bir sahte sunucu kurar.
//
// controlpanel/testler_test.go gibi TestMain icinde kullanilir: orada *testing.T
// degil *testing.M vardir, t.Cleanup kullanilamaz. Cagiran Kapat()'i kendisi
// cagirmali.
func YeniBagimsiz() (*Sunucu, error) {
	db, err := sql.Open("sqlite", "file::memory:")
	if err != nil {
		return nil, fmt.Errorf("sqlite acilamadi: %w", err)
	}
	// :memory: veritabani BAGLANTI bazlidir; havuzda birden fazla baglanti
	// olursa her biri kendi bos veritabanini gorur. Tek baglantiya
	// sinirlayip bunu onluyoruz.
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(`CREATE TABLE dns_queries (
		_timestamp  INTEGER,
		client_ip   TEXT,
		qname       TEXT,
		base_domain TEXT,
		qtype       TEXT,
		rcode       TEXT,
		answers      TEXT,
		country_code TEXT,
		category    TEXT,
		decision    TEXT,
		rule_id     TEXT,
		latency_ms  REAL,
		profile     TEXT,
		service     TEXT
	)`); err != nil {
		db.Close()
		return nil, fmt.Errorf("sema kurulamadi: %w", err)
	}

	s := &Sunucu{db: db}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/{org}/{stream}/_json", s.ingest)
	mux.HandleFunc("POST /api/{org}/_search", s.search)
	mux.HandleFunc("DELETE /api/{org}/streams/{stream}/data_by_time_range", s.sil)

	s.hs = httptest.NewServer(mux)
	s.URL = s.hs.URL
	return s, nil
}

// Kapat, HTTP sunucusunu ve bellek ici veritabanini kapatir.
func (s *Sunucu) Kapat() {
	s.hs.Close()
	s.db.Close()
}

// IngestBasarisizOlustur, sonraki ingest isteklerinin 500 donmesini saglar.
// WriteBatch'in kuyruga alma yolunu test etmek icin.
func (s *Sunucu) IngestBasarisizOlustur(basarisiz bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ingestBasarisiz = basarisiz
}

// StreamYokOlarakIsaretle, sonraki _search isteklerinin GERCEK
// OpenObserve'un (v0.92.2) hic ingest edilmemis bir stream'e sorgu
// gelince dondugu davranisi taklit etmesini saglar: HTTP 400 +
// {"code":20002,"message":"Search stream not found: ..."}.
//
// Gorev 10'da GERCEK sunucuya karsi bulundu: taze bir kurulumda dns_queries
// stream'i ilk DNS sorgusu ingest edilmeden var olmuyor. Bu paketteki
// db her testin basinda tabloyu ONCEDEN olusturdugu icin (bkz. Yeni),
// bu bayrak olmadan testler bu senaryoyu hic goremezdi.
func (s *Sunucu) StreamYokOlarakIsaretle(yok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.streamYok = yok
}

// SilmeIstekleri, data_by_time_range ucuna gelen tum istekleri doner.
func (s *Sunucu) SilmeIstekleriKopyasi() []SilmeIstegi {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]SilmeIstegi, len(s.silmeIstekleri))
	copy(out, s.silmeIstekleri)
	return out
}

// IngestIstekleriKopyasi, _json ucuna gelen tum istekleri doner.
func (s *Sunucu) IngestIstekleriKopyasi() []IngestIstegi {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]IngestIstegi, len(s.ingestIstekleri))
	copy(out, s.ingestIstekleri)
	return out
}

// ------------------------------------------------------------------ ingest

func (s *Sunucu) ingest(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	basarisiz := s.ingestBasarisiz
	s.mu.Unlock()
	if basarisiz {
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, `{"code":500,"message":"observetest: zorlanmis hata"}`)
		return
	}

	stream := r.PathValue("stream")

	b, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"code":400,"message":"govde okunamadi"}`)
		return
	}
	var kayitlar []map[string]any
	if err := json.Unmarshal(b, &kayitlar); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"code":400,"message":"govde cozulemedi"}`)
		return
	}

	s.mu.Lock()
	s.ingestIstekleri = append(s.ingestIstekleri, IngestIstegi{Stream: stream, Kayitlar: kayitlar})
	err = s.eklKilitsiz(kayitlar)
	s.mu.Unlock()
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprintf(w, `{"code":500,"message":%q}`, err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"code":200,"status":[{"name":%q,"successful":%d,"failed":0}]}`,
		stream, len(kayitlar))
}

func (s *Sunucu) eklKilitsiz(kayitlar []map[string]any) error {
	for _, k := range kayitlar {
		_, err := s.db.Exec(`INSERT INTO dns_queries
			(_timestamp, client_ip, qname, base_domain, qtype, rcode, answers,
			 country_code, category, decision, rule_id, latency_ms, profile, service)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			int64(sayiDegeri(k["_timestamp"])),
			metinDegeri(k["client_ip"]),
			metinDegeri(k["qname"]),
			metinDegeri(k["base_domain"]),
			metinDegeri(k["qtype"]),
			metinDegeri(k["rcode"]),
			metinDegeri(k["answers"]),
			metinDegeri(k["country_code"]),
			metinDegeri(k["category"]),
			metinDegeri(k["decision"]),
			metinDegeri(k["rule_id"]),
			sayiDegeri(k["latency_ms"]),
			metinDegeri(k["profile"]),
			metinDegeri(k["service"]),
		)
		if err != nil {
			return fmt.Errorf("kayit eklenemedi: %w", err)
		}
	}
	return nil
}

func metinDegeri(v any) string {
	s, _ := v.(string)
	return s
}

func sayiDegeri(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	case int:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	}
	return 0
}

// ------------------------------------------------------------------ search

func (s *Sunucu) search(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	streamYok := s.streamYok
	s.mu.Unlock()
	if streamYok {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"code":20002,"message":"Search stream not found: dns_queries","error_detail":"","trace_id":"observetest"}`)
		return
	}

	var istek struct {
		Query struct {
			SQL       string `json:"sql"`
			StartTime int64  `json:"start_time"`
			EndTime   int64  `json:"end_time"`
			From      int    `json:"from"`
			Size      int    `json:"size"`
		} `json:"query"`
	}
	b, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"code":400,"message":"govde okunamadi"}`)
		return
	}
	if err := json.Unmarshal(b, &istek); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"code":400,"message":"govde cozulemedi"}`)
		return
	}

	// start_time TAM OLARAK 0 ise GERCEK OpenObserve (v0.92.2) "invalid time
	// range" ile 400 donuyor -- Gorev 9b'de tools/dbcheck GERCEK sunucuya
	// karsi calistirilirken bulundu (storage/store.go:aralik bos Since'i
	// eskiden time.Unix(0,0)'a cozuyordu). Belgelenmemis bir kisit,
	// data_by_time_range'in saat hizalamasi gibi -- sahte sunucu bunu
	// TASIMASA testler bu landmine'i bir daha yakalamaz.
	if istek.Query.StartTime == 0 {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"code":400,"message":"Error# [file_list] invalid time range"}`)
		return
	}

	sqlMetni, args := yenidenYaz(istek.Query.SQL, istek.Query.StartTime, istek.Query.EndTime)
	if istek.Query.Size > 0 {
		sqlMetni += " LIMIT ? OFFSET ?"
		args = append(args, istek.Query.Size, istek.Query.From)
	}

	s.mu.Lock()
	rows, err := s.db.Query(sqlMetni, args...)
	if err == nil {
		defer rows.Close()
	}
	var hits []map[string]any
	if err == nil {
		hits, err = satirlariHitlereCevir(rows)
	}
	s.mu.Unlock()

	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprintf(w, `{"code":500,"message":%q}`, err.Error())
		return
	}

	yanit := map[string]any{"hits": hits, "total": len(hits), "is_partial": false}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(yanit)
}

// histogramRe, kovaSorgusu'nun urettigi histogram(_timestamp, '5m') gibi
// cagrilari yakalar.
var histogramRe = regexp.MustCompile(`histogram\(_timestamp,\s*'(\d+)(m|h)'\)`)

// yenidenYaz, OpenObserve'e ozgu SQL metnini SQLite'in calistirabilecegi
// bicime cevirir:
//  1. histogram(_timestamp, 'Xm'/'Xh') -> strftime tabanli kova ifadesi.
//  2. FROM "dns_queries" -> zaman araligiyla ONCEDEN filtrelenmis alt sorgu.
//     Gercek OpenObserve zaman araligini SQL disinda (start_time/end_time)
//     uyguluyor; ayni davranisi burada tekrar ediyoruz.
//
// LIKE/ESCAPE cevirisi GEREKMIYOR: iki motor da ters boluyu metin
// literalinde ozel saymiyor ve ESCAPE icin tek karakter bekliyor, yani
// storage/openobserve.go'nun urettigi `... ESCAPE '\'` ikisinde de AYNI
// anlama geliyor. Bu, taklidin uretimden daha hosgorulu olmamasi icin
// onemli -- eskiden uretimin reddettigi `ESCAPE '!'` burada sessizce
// calisiyor ve panelin "Alan adi" filtresinin kirikligini gizliyordu.
func yenidenYaz(sqlMetni string, startUS, endUS int64) (string, []any) {

	sqlMetni = histogramRe.ReplaceAllStringFunc(sqlMetni, func(m string) string {
		g := histogramRe.FindStringSubmatch(m)
		n, _ := strconv.Atoi(g[1])
		var saniye int64
		if g[2] == "h" {
			saniye = int64(n) * 3600
		} else {
			saniye = int64(n) * 60
		}
		return fmt.Sprintf(
			"strftime('%%Y-%%m-%%dT%%H:%%M:%%S', ((_timestamp/1000000)/%d)*%d, 'unixepoch')",
			saniye, saniye)
	})

	sqlMetni = strings.Replace(sqlMetni, `FROM "dns_queries"`,
		`FROM (SELECT * FROM dns_queries WHERE _timestamp >= ? AND _timestamp <= ?) t`, 1)

	return sqlMetni, []any{startUS, endUS}
}

func satirlariHitlereCevir(rows *sql.Rows) ([]map[string]any, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		h := make(map[string]any, len(cols))
		for i, c := range cols {
			v := vals[i]
			if bs, ok := v.([]byte); ok {
				v = string(bs)
			}
			h[c] = v
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// -------------------------------------------------------------------- sil

func (s *Sunucu) sil(w http.ResponseWriter, r *http.Request) {
	stream := r.PathValue("stream")
	bas, _ := strconv.ParseInt(r.URL.Query().Get("start"), 10, 64)
	bit, _ := strconv.ParseInt(r.URL.Query().Get("end"), 10, 64)

	// Gercek OpenObserve (v0.92.2) TAM 0 baslangici "invalid time range"
	// diye REDDEDIYOR. Taklit bunu kabul ettigi surece, saklama
	// temizliginin uretimde HIC calismadigi bir hata testlerden
	// gecebiliyordu -- nitekim gecti. Taklidin gorevi uretimi taklit
	// etmek, ondan hosgorulu olmak degil.
	if bas <= 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"code":400,"message":"invalid time range: start must be > 0"}`)
		return
	}

	s.mu.Lock()
	s.silmeIstekleri = append(s.silmeIstekleri, SilmeIstegi{Stream: stream, Start: bas, End: bit})
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"id":"observetest-is-1"}`)
}

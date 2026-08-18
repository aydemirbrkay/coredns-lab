// Package storage, DNS kayitlarinin SQLite katmanidir.
//
// Surucu modernc.org/sqlite: saf Go ile yazilmis, cgo kullanmaz. Bu yuzden
// Windows'ta MinGW-w64 / gcc kurmak gerekmiyor. Dikkat: surucu adi "sqlite3"
// degil "sqlite".
package storage

import (
	"database/sql"
	_ "embed"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// schema.sql binary'nin icine gomuluyor; .exe'yi tasirken yaninda sema
// dosyasi tasimak zorunda kalmiyoruz.
//
//go:embed schema.sql
var schemaSQL string

// tsLayout, SQLite'in datetime() fonksiyonlarinin anladigi bicim. Zamanlari
// UTC olarak yaziyoruz cunku SQLite'ta datetime('now') de UTC dondurur;
// boylece M8'deki korelasyon sorgusu dogru calisir. Gosterim tarafinda
// (panel) yerel saate cevrilir.
const tsLayout = "2006-01-02 15:04:05.000"

// Event, tek bir DNS sorgusunun kaydi. JSON etiketleri M3'teki SSE akisi ve
// REST uclari icin.
type Event struct {
	ID         int64     `json:"id,omitempty"`
	TS         time.Time `json:"ts"`
	ClientIP   string    `json:"client_ip"`
	ClientName string    `json:"client_name,omitempty"`
	Profile    string    `json:"profile,omitempty"`
	QName      string    `json:"qname"`
	BaseDomain string    `json:"base_domain,omitempty"`
	Service    string    `json:"service,omitempty"`
	QType      string    `json:"qtype"`
	Rcode      string    `json:"rcode"`
	Answers    []string  `json:"answers,omitempty"`
	Decision   string    `json:"decision,omitempty"`
	RuleID     string    `json:"rule_id,omitempty"`
	LatencyMS  float64   `json:"latency_ms"`
}

// QueryFilter, M3'teki /api/queries ucunun parametrelerini karsilar.
// Bos alanlar filtreye eklenmez.
type QueryFilter struct {
	ClientIP  string
	Decision  string
	QNameLike string
	Since     time.Time
	Until     time.Time
	Limit     int
	Offset    int
}

// Stats, panelin metrik kartlari icin ozet.
type Stats struct {
	Since      time.Time     `json:"since"`
	Total      int64         `json:"total"`
	Blocked    int64         `json:"blocked"`
	Bypass     int64         `json:"bypass"`
	Devices    int64         `json:"devices"`
	Hourly     []HourBucket  `json:"hourly"`
	TopDomains []DomainCount `json:"top_domains"`
}

type HourBucket struct {
	Hour  string `json:"hour"`
	Count int64  `json:"count"`
}

type DomainCount struct {
	Domain string `json:"domain"`
	Count  int64  `json:"count"`
}

type Store struct {
	db *sql.DB
}

// Open, veritabanini acar ve semayi uygular.
//
// dsn genelde duz bir dosya yolu ("querylog.db"). Pragma'lari DSN'e ekliyoruz
// cunku PRAGMA baglanti bazlidir; database/sql havuzdaki her yeni baglantiya
// bunlari otomatik uygulasin istiyoruz.
func Open(dsn string) (*Store, error) {
	db, err := sql.Open("sqlite", withPragmas(dsn))
	if err != nil {
		return nil, fmt.Errorf("sqlite acilamadi: %w", err)
	}

	// WAL modunda cok sayida okuyucu + tek yazici sorunsuz calisir.
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(8)
	db.SetConnMaxIdleTime(5 * time.Minute)

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("sqlite ping: %w", err)
	}

	// Yazma islemi okumalari bloklamasin: panel canli akis yaparken
	// veritabani kilitlenmez. journal_mode dosya duzeyinde kalicidir.
	var mode string
	if err := db.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode); err != nil {
		db.Close()
		return nil, fmt.Errorf("journal_mode ayarlanamadi: %w", err)
	}

	if _, err := db.Exec(schemaSQL); err != nil {
		db.Close()
		return nil, fmt.Errorf("sema uygulanamadi: %w", err)
	}

	return &Store{db: db}, nil
}

// withPragmas, DSN'e modernc surucusunun anladigi pragma parametrelerini ekler.
func withPragmas(dsn string) string {
	const pragmas = "_pragma=journal_mode(WAL)" +
		"&_pragma=busy_timeout(5000)" +
		"&_pragma=synchronous(NORMAL)"

	if strings.Contains(dsn, "?") {
		return dsn + "&" + pragmas
	}
	return dsn + "?" + pragmas
}

// DB, alttaki baglantiyi doner. M8'deki sniffer gibi ayri araclar icin.
func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

const insertSQL = `INSERT INTO dns_queries
	(ts, client_ip, client_name, profile, qname, base_domain, service,
	 qtype, rcode, answers, decision, rule_id, latency_ms)
	VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`

// WriteBatch, kayitlari tek transaction icinde toplu yazar.
//
// Tek tek INSERT yerine toplu yazmanin sebebi: SQLite her transaction sonunda
// diske fsync eder. 256 kaydi tek transaction'da yazmak, 256 ayri
// transaction'dan iki-uc kat hizlidir.
func (s *Store) WriteBatch(events []Event) error {
	if len(events) == 0 {
		return nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("transaction acilamadi: %w", err)
	}
	defer tx.Rollback() // Commit basariliysa etkisiz.

	stmt, err := tx.Prepare(insertSQL)
	if err != nil {
		return fmt.Errorf("insert hazirlanamadi: %w", err)
	}
	defer stmt.Close()

	for _, e := range events {
		_, err := stmt.Exec(
			e.TS.UTC().Format(tsLayout),
			e.ClientIP,
			nullable(e.ClientName),
			nullable(e.Profile),
			e.QName,
			nullable(e.BaseDomain),
			nullable(e.Service),
			e.QType,
			e.Rcode,
			nullable(strings.Join(e.Answers, ",")),
			nullable(e.Decision),
			nullable(e.RuleID),
			e.LatencyMS,
		)
		if err != nil {
			return fmt.Errorf("insert: %w", err)
		}
	}

	return tx.Commit()
}

// Query, filtreye uyan kayitlari en yeniden eskiye dogru doner. M3'te panel
// bunu cagiracak.
func (s *Store) Query(f QueryFilter) ([]Event, error) {
	var (
		where []string
		args  []any
	)

	if f.ClientIP != "" {
		where = append(where, "client_ip = ?")
		args = append(args, f.ClientIP)
	}
	if f.Decision != "" {
		where = append(where, "decision = ?")
		args = append(args, f.Decision)
	}
	if f.QNameLike != "" {
		where = append(where, "qname LIKE ?")
		args = append(args, "%"+f.QNameLike+"%")
	}
	if !f.Since.IsZero() {
		where = append(where, "ts >= ?")
		args = append(args, f.Since.UTC().Format(tsLayout))
	}
	if !f.Until.IsZero() {
		where = append(where, "ts <= ?")
		args = append(args, f.Until.UTC().Format(tsLayout))
	}

	q := `SELECT id, ts, client_ip, client_name, profile, qname, base_domain,
	             service, qtype, rcode, answers, decision, rule_id, latency_ms
	      FROM dns_queries`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY ts DESC, id DESC"

	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	q += " LIMIT ?"
	args = append(args, limit)

	if f.Offset > 0 {
		q += " OFFSET ?"
		args = append(args, f.Offset)
	}

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("sorgu: %w", err)
	}
	defer rows.Close()

	out := make([]Event, 0, limit)
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Devices, kayit birakmis istemci IP'lerini son gorulme zamaniyla doner.
type Device struct {
	ClientIP   string    `json:"client_ip"`
	ClientName string    `json:"client_name,omitempty"`
	Queries    int64     `json:"queries"`
	LastSeen   time.Time `json:"last_seen"`
}

func (s *Store) Devices(since time.Time) ([]Device, error) {
	q := `SELECT client_ip, COALESCE(MAX(client_name), ''), COUNT(*), MAX(ts)
	      FROM dns_queries`
	var args []any
	if !since.IsZero() {
		q += " WHERE ts >= ?"
		args = append(args, since.UTC().Format(tsLayout))
	}
	q += " GROUP BY client_ip ORDER BY COUNT(*) DESC"

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("cihaz sorgusu: %w", err)
	}
	defer rows.Close()

	var out []Device
	for rows.Next() {
		var (
			d  Device
			ts string
		)
		if err := rows.Scan(&d.ClientIP, &d.ClientName, &d.Queries, &ts); err != nil {
			return nil, err
		}
		d.LastSeen = parseTS(ts)
		out = append(out, d)
	}
	return out, rows.Err()
}

// Stats, panelin metrik kartlari icin ozet uretir.
func (s *Store) Stats(since time.Time) (Stats, error) {
	st := Stats{Since: since}
	sinceStr := since.UTC().Format(tsLayout)

	row := s.db.QueryRow(`
		SELECT COUNT(*),
		       COALESCE(SUM(CASE WHEN decision = 'block'  THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN rule_id  = 'bypass' THEN 1 ELSE 0 END), 0),
		       COUNT(DISTINCT client_ip)
		FROM dns_queries WHERE ts >= ?`, sinceStr)
	if err := row.Scan(&st.Total, &st.Blocked, &st.Bypass, &st.Devices); err != nil {
		return st, fmt.Errorf("ozet: %w", err)
	}

	hRows, err := s.db.Query(`
		SELECT strftime('%Y-%m-%d %H:00', ts) AS h, COUNT(*)
		FROM dns_queries WHERE ts >= ?
		GROUP BY h ORDER BY h`, sinceStr)
	if err != nil {
		return st, fmt.Errorf("saatlik dagilim: %w", err)
	}
	defer hRows.Close()
	for hRows.Next() {
		var b HourBucket
		if err := hRows.Scan(&b.Hour, &b.Count); err != nil {
			return st, err
		}
		st.Hourly = append(st.Hourly, b)
	}
	if err := hRows.Err(); err != nil {
		return st, err
	}

	dRows, err := s.db.Query(`
		SELECT COALESCE(NULLIF(base_domain, ''), qname) AS d, COUNT(*) AS c
		FROM dns_queries WHERE ts >= ?
		GROUP BY d ORDER BY c DESC LIMIT 10`, sinceStr)
	if err != nil {
		return st, fmt.Errorf("top alan adlari: %w", err)
	}
	defer dRows.Close()
	for dRows.Next() {
		var d DomainCount
		if err := dRows.Scan(&d.Domain, &d.Count); err != nil {
			return st, err
		}
		st.TopDomains = append(st.TopDomains, d)
	}
	return st, dRows.Err()
}

// scanner, *sql.Row ve *sql.Rows'un ortak yuzu.
type scanner interface {
	Scan(dest ...any) error
}

func scanEvent(sc scanner) (Event, error) {
	var (
		e                                        Event
		ts                                       string
		name, profile, base, svc, ans, dec, rule sql.NullString
	)
	err := sc.Scan(&e.ID, &ts, &e.ClientIP, &name, &profile, &e.QName, &base,
		&svc, &e.QType, &e.Rcode, &ans, &dec, &rule, &e.LatencyMS)
	if err != nil {
		return e, fmt.Errorf("satir okunamadi: %w", err)
	}

	e.TS = parseTS(ts)
	e.ClientName = name.String
	e.Profile = profile.String
	e.BaseDomain = base.String
	e.Service = svc.String
	e.Decision = dec.String
	e.RuleID = rule.String
	if ans.String != "" {
		e.Answers = strings.Split(ans.String, ",")
	}
	return e, nil
}

// parseTS, veritabanindaki UTC damgasini yerel saate cevirir.
func parseTS(s string) time.Time {
	for _, layout := range []string{tsLayout, "2006-01-02 15:04:05", time.RFC3339Nano} {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t.Local()
		}
	}
	return time.Time{}
}

// nullable, bos stringi SQL NULL olarak yazar. Panelde "" ile NULL ayrimi
// olmasin, sorgular COALESCE ile sade kalsin diye.
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

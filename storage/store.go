// Package storage, DNS kayitlarinin SQLite katmanidir.
//
// Surucu modernc.org/sqlite: saf Go ile yazilmis, cgo kullanmaz. Bu yuzden
// Windows'ta MinGW-w64 / gcc kurmak gerekmiyor. Dikkat: surucu adi "sqlite3"
// degil "sqlite".
package storage

import (
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"sync"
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

	// OnlyIPs, YALNIZCA bu adreslerin gorulmesine izin verir. Bos ise
	// kisit yok (varsayilan davranis).
	//
	// Kapsam SUNUCU TARAFINDA zorlaniyor: kullaniciya "gorebilecegi
	// cihazlar" atandiginda, ClientIP filtresini elle degistirerek kapsam
	// disina cikamamali.
	OnlyIPs []string

	// GizliIPs, gizleme listesindeki adresler. Okuma sorgularindan
	// TAMAMEN dislanir. Bkz. gizleme.go.
	GizliIPs []string
}

// StatsFilter, ozet sorgusunun kapsamini belirler.
type StatsFilter struct {
	Since        time.Time     // pencerenin baslangici
	ClientIP     string        // bos ise tum cihazlar
	ActiveWithin time.Duration // "aktif" sayilma esigi; 0 ise varsayilan

	// ExcludeIPs, sayimin disinda tutulacak istemci adresleri. Panel buraya
	// sunucunun kendi adreslerini gecer: 127.0.0.1 uzerinden gelen sorgular
	// bizim test araclarimiz, gercek bir son kullanici cihazi degil.
	ExcludeIPs []string

	// OnlyIPs, YALNIZCA bu adreslerin gorulmesine izin verir. Bos ise
	// kisit yok (varsayilan davranis).
	//
	// Kapsam SUNUCU TARAFINDA zorlaniyor: kullaniciya "gorebilecegi
	// cihazlar" atandiginda, ClientIP filtresini elle degistirerek kapsam
	// disina cikamamali.
	OnlyIPs []string

	// GizliIPs, gizleme listesindeki adresler. Okuma sorgularindan
	// TAMAMEN dislanir. Bkz. gizleme.go.
	GizliIPs []string
}

// DeviceFilter, cihaz listesinin kapsamini belirler.
type DeviceFilter struct {
	Since      time.Time
	ExcludeIPs []string

	// OnlyIPs, YALNIZCA bu adreslerin gorulmesine izin verir. Bos ise
	// kisit yok (varsayilan davranis).
	//
	// Kapsam SUNUCU TARAFINDA zorlaniyor: kullaniciya "gorebilecegi
	// cihazlar" atandiginda, ClientIP filtresini elle degistirerek kapsam
	// disina cikamamali.
	OnlyIPs []string

	// GizliIPs, gizleme listesindeki adresler. Okuma sorgularindan
	// TAMAMEN dislanir. Bkz. gizleme.go.
	GizliIPs []string
}

// excludeClause, verilen adresleri disarida birakan SQL parcasini ve
// parametrelerini uretir. Bos listede hicbir sey eklemez.
func excludeClause(ips []string) (string, []any) {
	if len(ips) == 0 {
		return "", nil
	}
	args := make([]any, 0, len(ips))
	for _, ip := range ips {
		args = append(args, ip)
	}
	return " AND client_ip NOT IN (?" + strings.Repeat(",?", len(ips)-1) + ")", args
}

// onlyClause, gorunurlugu verilen adreslerle sinirlayan SQL parcasini
// uretir. Bos listede hicbir sey eklemez (kisit yok).
func onlyClause(ips []string) (string, []any) {
	if len(ips) == 0 {
		return "", nil
	}
	args := make([]any, 0, len(ips))
	for _, ip := range ips {
		args = append(args, ip)
	}
	return " AND client_ip IN (?" + strings.Repeat(",?", len(ips)-1) + ")", args
}

// defaultActiveWithin, bir cihazin "aktif" sayilmasi icin son sorgusunun ne
// kadar yeni olmasi gerektigi.
//
// DNS'te iyi bir olcut: bagli bir cihaz hicbir sey yapmasa da arka planda
// surekli sorgu uretir (olcumde gorundu). Sorgu kesildiyse cihaz agdan
// ayrilmis demektir. 5 dakika, uyku modundaki telefonu kacirmayacak kadar
// genis, ayrilmis cihazi aktif saymayacak kadar dar.
const defaultActiveWithin = 5 * time.Minute

// Stats, panelin metrik kartlari ve grafikleri icin ozet.
type Stats struct {
	Since  time.Time `json:"since"`
	Bucket string    `json:"bucket"` // kova genisligi, "1h" gibi

	Total   int64 `json:"total"`
	Blocked int64 `json:"blocked"`
	Bypass  int64 `json:"bypass"`

	// Devices, pencere boyunca GORULMUS cihaz sayisi.
	Devices int64 `json:"devices"`
	// Active, su anda bagli sayilan cihaz sayisi. Pencereden bagimsizdir.
	Active int64 `json:"active"`

	Buckets    []Bucket      `json:"buckets"`
	TopDomains []DomainCount `json:"top_domains"`
}

// Bucket, zaman serisindeki tek bir dilim.
type Bucket struct {
	Start time.Time `json:"start"`
	Count int64     `json:"count"`
}

type DomainCount struct {
	Domain string `json:"domain"`
	Count  int64  `json:"count"`
}

// bucketFor, pencere genisligine gore kova boyutunu secer. Amac her pencerede
// benzer sayida cubuk uretmek (12-28 arasi): daha azi bilgi kaybi, daha cogu
// okunmaz kalabalik olur.
func bucketFor(window time.Duration) time.Duration {
	switch {
	case window <= time.Hour:
		return 5 * time.Minute // 12 kova
	case window <= 6*time.Hour:
		return 15 * time.Minute // 24 kova
	case window <= 24*time.Hour:
		return time.Hour // 24 kova
	default:
		return 6 * time.Hour // 7 gun -> 28 kova
	}
}

type Store struct {
	db *sql.DB

	// Toplu yazimda kullanilan hazirlanmis ifade. Tembel uretiliyor ve
	// Store omru boyunca korunuyor.
	stmtOnce sync.Once
	stmt     *sql.Stmt
	stmtErr  error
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
	// foreign_keys: bugun semada FK kisiti yok, ama M4/M5'te profil ve kural
	// tablolari FK ile gelecek. Simdi acmak bedava; sonra acmak once veri
	// temizligi gerektirir, cunku kisitlar o ana kadar SESSIZCE uygulanmamis
	// olur ve yetim satirlar birikir.
	const pragmas = "_pragma=journal_mode(WAL)" +
		"&_pragma=busy_timeout(5000)" +
		"&_pragma=synchronous(NORMAL)" +
		"&_pragma=foreign_keys(1)"

	if strings.Contains(dsn, "?") {
		return dsn + "&" + pragmas
	}
	return dsn + "?" + pragmas
}

// DB, alttaki baglantiyi doner.
//
// YALNIZCA testler ve tools/dbcheck icin. Uretim kodu bunu kullanmamali:
// depolama katmanindaki filtre, limit ve yetki mantigini atlayan sorgular
// yazmayi kolaylastirir. M8'deki sniffer geldiginde ham erisim yerine
// ihtiyaca ozel dar bir metot eklenmeli (ornegin InsertSNIBatch).
func (s *Store) DB() *sql.DB { return s.db }

// insertStmt, toplu yazim icin hazirlanmis ifadeyi doner (tembel, tek kez).
func (s *Store) insertStmt() (*sql.Stmt, error) {
	s.stmtOnce.Do(func() {
		s.stmt, s.stmtErr = s.db.Prepare(insertSQL)
	})
	if s.stmtErr != nil {
		return nil, fmt.Errorf("insert hazirlanamadi: %w", s.stmtErr)
	}
	return s.stmt, nil
}

// likeKacis, LIKE kalibinda joker anlami tasiyan karakterleri kacislar.
func likeKacis(v string) string {
	r := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)
	return r.Replace(v)
}

// ------------------------------------------------------------ saklama suresi

// EskiKayitlariSil, verilen sureden eski sorgu kayitlarini siler ve
// silinen satir sayisini doner.
//
// Bir gozetim sisteminde saklama suresi teknik degil hukuki bir gereklilik
// (KVKK md.4: veri "islendikleri amac icin gerekli olan sure kadar"
// tutulabilir). Suresiz DNS gecmisi olculuLugu asar; ayrica tek bir dosya
// sizintisi yillarin gecmisini verirdi.
func (s *Store) EskiKayitlariSil(sakla time.Duration) (int64, error) {
	if sakla <= 0 {
		return 0, nil // 0 = temizlik kapali
	}
	sinir := time.Now().Add(-sakla).UTC().Format(tsLayout)

	res, err := s.db.Exec("DELETE FROM dns_queries WHERE ts < ?", sinir)
	if err != nil {
		return 0, fmt.Errorf("eski kayitlar silinemedi: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}

	if n > 0 {
		// Silinen sayfalar WAL'da kalmasin; dosya da kucululsun.
		if _, err := s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			return n, fmt.Errorf("%d kayit silindi ama checkpoint yapilamadi: %w", n, err)
		}
	}
	return n, nil
}

// CihazGecmisiniSil, tek bir istemcinin tum sorgu gecmisini siler.
//
// "Beni sil" talebinin teknik karsiligi. Cihaz ADI korunuyor: kullanici
// gecmisin silinmesini istedi, cihazin tanimlanmasini degil.
func (s *Store) CihazGecmisiniSil(clientIP string) (int64, error) {
	if strings.TrimSpace(clientIP) == "" {
		return 0, errors.New("istemci adresi bos olamaz")
	}
	res, err := s.db.Exec("DELETE FROM dns_queries WHERE client_ip = ?", clientIP)
	if err != nil {
		return 0, fmt.Errorf("cihaz gecmisi silinemedi: %w", err)
	}
	return res.RowsAffected()
}

func (s *Store) Close() error {
	if s.stmt != nil {
		_ = s.stmt.Close()
	}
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
// Donen deger, DISKE YAZILAN kayit sayisi. Toplu yazim basarisiz olursa
// kayitlar tek tek denenir: onceki surumde tek bir bozuk kayit defer
// tx.Rollback() ile tum batch'i geri aliyordu ve cagiran 256 kaydin
// hepsini kayip sayiyordu. Kalici bir sebep (sema uyusmazligi, disk dolu)
// varsa akis hic kendini toparlamiyordu.
func (s *Store) WriteBatch(events []Event) (int, error) {
	if len(events) == 0 {
		return 0, nil
	}

	if err := s.writeTx(events); err == nil {
		return len(events), nil
	} else {
		// Toplu yazim dustu: saglam kayitlari kurtar.
		var yazilan int
		for _, e := range events {
			if s.writeTx([]Event{e}) == nil {
				yazilan++
			}
		}
		if yazilan == len(events) {
			// Toplu yazim gecici bir sebeple dusmus (ornegin kilit), tek
			// tek hepsi gecti.
			return yazilan, nil
		}
		return yazilan, fmt.Errorf("%d/%d kayit yazilamadi: %w",
			len(events)-yazilan, len(events), err)
	}
}

// writeTx, verilen kayitlari tek transaction'da yazar.
func (s *Store) writeTx(events []Event) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("transaction acilamadi: %w", err)
	}
	defer tx.Rollback() // Commit basariliysa etkisiz.

	// Hazirlanmis ifade Store omru boyunca bir kez uretiliyor; onceden her
	// batch'te (saniyede ~2 kez) yeniden hazirlaniyordu. tx.Stmt onu bu
	// transaction'a baglar.
	hazir, err := s.insertStmt()
	if err != nil {
		return err
	}
	stmt := tx.Stmt(hazir)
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
	// Kapsam kisiti ClientIP'den SONRA ekleniyor: ikisi birlikte
	// calisir, yani kullanici kapsam disindaki bir cihazi elle isteyerek
	// kisiti asamaz.
	if on, onArgs := onlyClause(f.OnlyIPs); on != "" {
		where = append(where, strings.TrimPrefix(on, " AND "))
		args = append(args, onArgs...)
	}
	if f.QNameLike != "" {
		// ESCAPE sart: kullanicinin yazdigi % ve _ SQLite'ta joker
		// karakterdir. Kacislanmazsa "%" aramasi her seyi buluyordu ve
		// kullanici yanlis sonuc goruyordu.
		where = append(where, `qname LIKE ? ESCAPE '\'`)
		args = append(args, "%"+likeKacis(f.QNameLike)+"%")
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

	// Active, cihazin su anda agda oldugunu soyler. Esik burada hesaplanir ki
	// "aktif" tanimi tek yerde kalsin -- panel kendi esigini tutmaz.
	Active bool `json:"active"`
}

func (s *Store) Devices(f DeviceFilter) ([]Device, error) {
	// Isim device_names tablosundan geliyor, dns_queries'ten degil: cihaza
	// sonradan isim verilince gecmis kayitlari yeniden yazmak gerekmesin.
	q := `SELECT q.client_ip, COALESCE(n.name, ''), COUNT(*), MAX(q.ts)
	      FROM dns_queries q
	      LEFT JOIN device_names n ON n.client_ip = q.client_ip`

	var (
		where []string
		args  []any
	)
	if !f.Since.IsZero() {
		where = append(where, "q.ts >= ?")
		args = append(args, f.Since.UTC().Format(tsLayout))
	}
	if len(f.OnlyIPs) > 0 {
		where = append(where,
			"q.client_ip IN (?"+strings.Repeat(",?", len(f.OnlyIPs)-1)+")")
		for _, ip := range f.OnlyIPs {
			args = append(args, ip)
		}
	}
	if len(f.ExcludeIPs) > 0 {
		where = append(where,
			"q.client_ip NOT IN (?"+strings.Repeat(",?", len(f.ExcludeIPs)-1)+")")
		for _, ip := range f.ExcludeIPs {
			args = append(args, ip)
		}
	}
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " GROUP BY q.client_ip ORDER BY COUNT(*) DESC"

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
		d.Active = time.Since(d.LastSeen) <= defaultActiveWithin
		out = append(out, d)
	}
	return out, rows.Err()
}

// SetDeviceName, bir istemci adresine okunabilir bir ad atar. Bos ad, kaydi
// siler -- "ismi kaldir" ayri bir uc gerektirmesin.
func (s *Store) SetDeviceName(clientIP, name string) error {
	clientIP = strings.TrimSpace(clientIP)
	name = strings.TrimSpace(name)
	if clientIP == "" {
		return fmt.Errorf("istemci adresi bos")
	}

	if name == "" {
		_, err := s.db.Exec("DELETE FROM device_names WHERE client_ip = ?", clientIP)
		return err
	}
	if len(name) > 64 {
		return fmt.Errorf("ad en fazla 64 karakter olabilir")
	}

	_, err := s.db.Exec(`
		INSERT INTO device_names (client_ip, name, updated) VALUES (?,?,?)
		ON CONFLICT(client_ip) DO UPDATE SET name = excluded.name, updated = excluded.updated`,
		clientIP, name, time.Now().UTC().Format(tsLayout))
	if err != nil {
		return fmt.Errorf("cihaz adi yazilamadi: %w", err)
	}
	return nil
}

// Stats, panelin metrik kartlari ve grafikleri icin ozet uretir.
func (s *Store) Stats(f StatsFilter) (Stats, error) {
	now := time.Now()

	if f.ActiveWithin <= 0 {
		f.ActiveWithin = defaultActiveWithin
	}
	// Pencereyi dakikaya yuvarliyoruz: cagiran "son 24 saat" derken
	// now.Add(-24h) hesaplar, buraya gelene kadar birkac milisaniye gecer ve
	// ham fark 24 saati birkac ms asar. Yuvarlamazsak esik degerler bir ust
	// dilime kayar (24 saatlik pencere 6 saatlik kovaya duserdi).
	window := now.Sub(f.Since).Round(time.Minute)
	if window <= 0 {
		window = 24 * time.Hour
		f.Since = now.Add(-window)
	}
	bucket := bucketFor(window)

	st := Stats{Since: f.Since, Bucket: bucket.String()}

	// Pencere kosulu ve parametreleri tum alt sorgularda ortak.
	where := "ts >= ?"
	args := []any{f.Since.UTC().Format(tsLayout)}
	if f.ClientIP != "" {
		where += " AND client_ip = ?"
		args = append(args, f.ClientIP)
	}
	if on, onArgs := onlyClause(f.OnlyIPs); on != "" {
		where += on
		args = append(args, onArgs...)
	}
	if ex, exArgs := excludeClause(f.ExcludeIPs); ex != "" {
		where += ex
		args = append(args, exArgs...)
	}

	row := s.db.QueryRow(`
		SELECT COUNT(*),
		       COALESCE(SUM(CASE WHEN decision = 'block'  THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN rule_id  = 'bypass' THEN 1 ELSE 0 END), 0),
		       COUNT(DISTINCT client_ip)
		FROM dns_queries WHERE `+where, args...)
	if err := row.Scan(&st.Total, &st.Blocked, &st.Bypass, &st.Devices); err != nil {
		return st, fmt.Errorf("ozet: %w", err)
	}

	// Aktif cihaz sayimi secili pencereden BAGIMSIZDIR: "son 24 saatte
	// gorulmus" ile "su an bagli" ayri seylerdir. Telefon sabah sorgu attiysa
	// aksam hala aktif gorunmemeli.
	aktifWhere := "ts >= ?"
	aktifArgs := []any{now.Add(-f.ActiveWithin).UTC().Format(tsLayout)}
	if f.ClientIP != "" {
		aktifWhere += " AND client_ip = ?"
		aktifArgs = append(aktifArgs, f.ClientIP)
	}
	if on, onArgs := onlyClause(f.OnlyIPs); on != "" {
		aktifWhere += on
		aktifArgs = append(aktifArgs, onArgs...)
	}
	if ex, exArgs := excludeClause(f.ExcludeIPs); ex != "" {
		aktifWhere += ex
		aktifArgs = append(aktifArgs, exArgs...)
	}
	if err := s.db.QueryRow(
		"SELECT COUNT(DISTINCT client_ip) FROM dns_queries WHERE "+aktifWhere,
		aktifArgs...).Scan(&st.Active); err != nil {
		return st, fmt.Errorf("aktif cihaz: %w", err)
	}

	buckets, err := s.timeline(f.Since, now, bucket, f.ClientIP, f.ExcludeIPs)
	if err != nil {
		return st, err
	}
	st.Buckets = buckets

	dRows, err := s.db.Query(`
		SELECT COALESCE(NULLIF(base_domain, ''), qname) AS d, COUNT(*) AS c
		FROM dns_queries WHERE `+where+`
		GROUP BY d ORDER BY c DESC LIMIT 10`, args...)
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

// timeline, [since, now] araligini esit kovalara boler ve her kovadaki sorgu
// sayisini doner.
//
// Bos kovalar 0 degeriyle listede KALIR. Onceki surumde SQL dogrudan
// strftime ile gruplayip yalnizca dolu saatleri donduruyordu; grafikte
// "13, 08, 10" gibi kopuk saatler cikiyor ve zaman ekseni yaniltici sekilde
// sikisiyordu. Trafigin olmadigi saat de bir bulgudur, gosterilmeli.
func (s *Store) timeline(since, until time.Time, bucket time.Duration, clientIP string, excludeIPs []string) ([]Bucket, error) {
	// Kova sinirlarini saat basina hizala ki cubuklar takvim saatleriyle
	// ortussun.
	start := since.Truncate(bucket)
	n := int(until.Sub(start)/bucket) + 1
	if n < 1 {
		return []Bucket{}, nil
	}
	if n > 512 {
		return nil, fmt.Errorf("kova sayisi cok yuksek (%d)", n)
	}

	out := make([]Bucket, n)
	for i := range out {
		out[i] = Bucket{Start: start.Add(time.Duration(i) * bucket)}
	}

	// Kova indeksini SQL'de hesapliyoruz: (kaydin epoch'u - baslangic) / genislik.
	// ts UTC saklandigi icin strftime('%s') dogru mutlak zamani verir.
	q := `SELECT CAST((strftime('%s', ts) - ?) / ? AS INTEGER) AS kova, COUNT(*)
	      FROM dns_queries WHERE ts >= ?`
	args := []any{start.Unix(), int64(bucket.Seconds()), start.UTC().Format(tsLayout)}
	if clientIP != "" {
		q += " AND client_ip = ?"
		args = append(args, clientIP)
	}
	if ex, exArgs := excludeClause(excludeIPs); ex != "" {
		q += ex
		args = append(args, exArgs...)
	}
	q += " GROUP BY kova"

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("zaman serisi: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var idx int
		var c int64
		if err := rows.Scan(&idx, &c); err != nil {
			return nil, err
		}
		if idx >= 0 && idx < len(out) {
			out[idx].Count = c
		}
	}
	return out, rows.Err()
}

// Reference, sema dosyasindaki aciklama tablolarinin bellek karsiligi.
// Panel bunlari sorgu tipi ve sonuc kodu hucrelerinin yanindaki "?" ipucunda
// gosterir. Metinler JavaScript'e gomulmuyor: tek kaynak schema.sql, boylece
// ham veritabanina bakan da panele bakan da ayni aciklamayi goruyor.
type Reference struct {
	QType map[string]string `json:"qtype"`
	Rcode map[string]string `json:"rcode"`
}

func (s *Store) Reference() (Reference, error) {
	ref := Reference{
		QType: make(map[string]string),
		Rcode: make(map[string]string),
	}

	tables := []struct {
		name string
		key  string
		dst  map[string]string
	}{
		{"ref_qtype", "qtype", ref.QType},
		{"ref_rcode", "rcode", ref.Rcode},
	}

	for _, t := range tables {
		// Tablo ve sutun adlari sabit; kullanici girdisi degil.
		rows, err := s.db.Query("SELECT " + t.key + ", aciklama FROM " + t.name)
		if err != nil {
			return ref, fmt.Errorf("%s okunamadi: %w", t.name, err)
		}
		for rows.Next() {
			var k, v string
			if err := rows.Scan(&k, &v); err != nil {
				rows.Close()
				return ref, fmt.Errorf("%s satiri okunamadi: %w", t.name, err)
			}
			t.dst[k] = v
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return ref, err
		}
	}

	return ref, nil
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

// Package storage, DNS kayitlarinin depolama cephesidir.
//
// Ayrim log mu, durum mu uzerine kurulu:
//   - LOGLAR (dns_queries): OpenObserve'de. Yuksek hacimli, zaman serisi,
//     saklama suresi olan veri. Bu paket kendi SQLite'inda tutmuyor.
//   - DURUM (cihaz adlari, gizleme listesi, SNI olaylari): SQLite'ta kaliyor.
//     Kucuk hacimli, uzun omurlu, iliskisel veri.
//
// OpenObserve erisilemez oldugunda kayitlar KAYBOLMAZ: disk kuyruguna
// yazilir (storage/kuyruk.go) ve servis dondugunde arka planda gonderilir.
// Bu kuyrugun eskiden (KRITIK bulgu, bkz. docs/denetim-2026-09-02.md K1)
// 4 saatlik sessiz bir tazelik siniri vardi -- proje 7/24 kesintisiz
// calismali ilkesini ihlal ediyordu, cunku gelistirme ortaminda OpenObserve
// (Docker/WSL2) gunlerce kapali kalabiliyor. Sinir hem burada (kuyruk.go
// openObserveTazeSinir) hem OpenObserve'un kendi ingest penceresinde
// (tools/openobserve-baslat.ps1 ZO_INGEST_ALLOWED_UPTO) 720 saate (30 gun)
// genisletildi.
//
// Store bu ikisini TEK bir cephe arkasinda birlestiriyor: WriteBatch/Query/
// Stats/Devices/EskiKayitlariSil OpenObserve'e gidiyor, SetDeviceName/
// CihaziGizle/GizlemeyiKaldir/GizlenenCihazlar SQLite'a gidiyor. Cagiranlar
// (controlpanel, querylog) hangisinin nereye gittigini bilmek zorunda degil.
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
	"log"
	"strings"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

// schema.sql binary'nin icine gomuluyor; .exe'yi tasirken yaninda sema
// dosyasi tasimak zorunda kalmiyoruz.
//
//go:embed schema.sql
var schemaSQL string

// tsLayout, SQLite'in datetime() fonksiyonlarinin anladigi bicim. Zamanlari
// UTC olarak yaziyoruz cunku SQLite'ta datetime('now') de UTC dondurur.
// Yalnizca DURUM tablolarinda (device_names, gizlenen_cihazlar) kullaniliyor;
// dns_queries artik OpenObserve'de ve orada zaman mikrosaniye tamsayi.
const tsLayout = "2006-01-02 15:04:05.000"

// ErrObserveYok, OpenObserveBagla hic cagrilmadan bir log metodu
// (WriteBatch/Query/Stats/Devices/EskiKayitlariSil) cagrilirsa donen hata.
//
// Sessizce bos sonuc DONMUYORUZ: bos liste ile "baglanti yok" ayni gorunurse
// operator veri kaybini fark etmez. controlpanel bu hatayi errors.Is ile
// yakalayip 503 donduruyor.
var ErrObserveYok = errors.New("openobserve baglantisi kurulmadi")

// ErrKuyruklandi, WriteBatch OpenObserve'e ulasamayip kayitlari diske
// kuyrukladiginda donen sentinel hata (errors.Is ile yakalanir).
//
// Bu, "kayit KAYBOLDU" ile "kayit KUYRUKLANDI, diskte ve gonderilecek"
// ayrimini cagirana tasimak icin var. Onceden ikisi de duz bir hatayla
// donuyordu ve querylog/sink.go bunu "kayit kayboldu" olarak sayip
// /api/health'te yaniltici bicimde raporluyordu -- oysa kuyrugun VAR OLMA
// sebebi tam olarak bu senaryo.
var ErrKuyruklandi = errors.New("kuyruga alindi")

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

	// Category, alan adinin kategorisi (sosyal_medya, video_yayin...).
	// dnsfilter siniflandirma trie'sinden dolduruyor; kural OLMASA da
	// yaziliyor, cunku panelin kategori dagilimi buna dayaniyor.
	Category string   `json:"category,omitempty"`
	QType    string   `json:"qtype"`
	Rcode    string   `json:"rcode"`
	Answers  []string `json:"answers,omitempty"`

	// CountryCode, cevaptaki ILK A/AAAA adresinin ulkesi (ISO 3166-1
	// alpha-2). Bayrak bundan TURETILIR, ayrica saklanmaz.
	//
	// Bos olmasi siradan: ozel/yerel adresler, anycast bloklari
	// (orn. 1.1.1.1) ve cevapsiz sorgular (NXDOMAIN, HTTPS/tip-65)
	// GeoLite2'de ulke tasimaz. Ayrica kod, sirketin merkezini degil
	// cevap veren UC NOKTAYI gosterir (github.com -> DE olabilir).
	CountryCode string `json:"country_code,omitempty"`

	Decision  string  `json:"decision,omitempty"`
	RuleID    string  `json:"rule_id,omitempty"`
	LatencyMS float64 `json:"latency_ms"`
}

// QueryFilter, M3'teki /api/queries ucunun parametrelerini karsilar.
// Bos alanlar filtreye eklenmez.
type QueryFilter struct {
	ClientIP  string
	Decision  string
	QNameLike string

	// Country, ISO 3166-1 alpha-2 ulke kodu (ornek: "TR"). Bos ise
	// kisit yok. Karsilastirma buyuk harfe cevrilerek yapilir.
	Country string

	Since  time.Time
	Until  time.Time
	Limit  int
	Offset int

	// OnlyIPs, YALNIZCA bu adreslerin gorulmesine izin verir. Bos ise
	// kisit yok (varsayilan davranis).
	//
	// Kapsam SUNUCU TARAFINDA zorlaniyor: kullaniciya "gorebilecegi
	// cihazlar" atandiginda, ClientIP filtresini elle degistirerek kapsam
	// disina cikamamali.
	OnlyIPs []string

	// GizliIPs, gizleme listesindeki adresler. Okuma sorgularindan
	// TAMAMEN dislanir. CAGIRAN doldurur (controlpanel/api.go, bkz.
	// gizliKapsam) -- storage KENDISI doldurmaz, cunku gizlemenin kime
	// uygulanacagi bir ROL karari (yonetici HER ZAMAN gorur, izleyici
	// gormez) ve rol bilgisi bu paketin degil auth paketinin isi.
	// Onceden Store burada KENDISI zorluyordu ve yoneticiyi de
	// korlestiriyordu -- gizlenen bir cihazi gizleyen yoneticinin
	// KENDISI bile onun loglarini goremiyordu.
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
	OnlyIPs []string

	// GizliIPs, bkz. QueryFilter.GizliIPs -- CAGIRAN doldurur.
	GizliIPs []string
}

// DeviceFilter, cihaz listesinin kapsamini belirler.
type DeviceFilter struct {
	Since      time.Time
	ExcludeIPs []string

	// OnlyIPs, YALNIZCA bu adreslerin gorulmesine izin verir. Bos ise
	// kisit yok (varsayilan davranis).
	OnlyIPs []string

	// GizliIPs, bkz. QueryFilter.GizliIPs -- CAGIRAN doldurur.
	GizliIPs []string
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
	// Bypass, "sifreli_dns" kategorisine (Cloudflare/Google/Quad9/OpenDNS/
	// AdGuard/NextDNS DoH uc noktalari, iCloud Ozel Aktarma) giden sorgu
	// sayisi -- kural yazilmasa BILE sayilir (bkz. ozetSorgusu yorumu).
	// ONCEDEN rule_id='bypass' sayiyordu ama o degeri yazan hicbir kod
	// yolu yoktu, kart HER ZAMAN 0 gosteriyordu.
	Bypass int64 `json:"bypass"`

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
//
// Donen degerler BILEREK kovaSorgusu'nun beyaz listesiyle (5m/15m/1h/6h)
// birebir eslesiyor -- bkz. bucketEtiket.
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

// bucketEtiket, bucketFor'un donduregu sureyi kovaSorgusu'nun bekledigi
// beyaz liste etiketine cevirir.
func bucketEtiket(b time.Duration) string {
	switch b {
	case 5 * time.Minute:
		return "5m"
	case 15 * time.Minute:
		return "15m"
	case time.Hour:
		return "1h"
	default:
		return "6h"
	}
}

type Store struct {
	db *sql.DB

	// baglanti, OpenObserve baglantisinin DEGISMEZ anlik goruntusu.
	//
	// Neden tek atomik isaretci: bu alanlar kurulum sirasinda yazilip
	// (OpenObserveBagla) sonra hem DNS kayit yolundan hem panelin HTTP
	// goroutine'lerinden okunuyor. Dort ayri alan olarak tutulduklarinda
	// yazim ile okuma arasinda happens-before kenari yoktu ve gercek bir
	// veri yarisi olusuyordu (bkz. TestOpenObserveBaglaEszamanliOkumaylaGuvenli).
	//
	// Mutex yerine atomik anlik goruntu: okuma yolu (her batch yazimi,
	// her panel istegi) kilit beklemesin ve okuyucular her zaman TUTARLI
	// bir dortlu gorsun -- ayri atomikler kullanilsaydi yarim guncellenmis
	// bir kombinasyon (yeni o2, eski stream) gorulebilirdi.
	baglanti atomic.Pointer[o2Baglanti]
}

// o2Baglanti, OpenObserve baglantisinin degismez anlik goruntusu.
// Alanlari olusturulduktan sonra ASLA degistirilmez; guncelleme yeni bir
// ornek yaratip isaretciyi takas ederek yapilir.
type o2Baglanti struct {
	o2     *ObserveIstemci
	kuyruk *Kuyruk
	stream string

	// denetimStream, DenetimYaz'in kayitlari gonderecegi stream
	// (varsayilan "audit", bkz. querylog/openobserve.go:defaultO2Config).
	// Bos olabilir; bu durumda DenetimYaz sessizce hicbir sey yapmaz.
	denetimStream string
}

// bag, o anki baglantiyi doner. Hic baglanilmadiysa BOS bir anlik
// goruntu doner (nil degil) -- cagiranlarin her erisimde nil kontrolu
// yapmasi gerekmesin, alanlarin sifir degeri zaten "baglanti yok" demek.
func (s *Store) bag() *o2Baglanti {
	if s == nil {
		return &o2Baglanti{}
	}
	if b := s.baglanti.Load(); b != nil {
		return b
	}
	return &o2Baglanti{}
}

// Open, DURUM veritabanini acar ve semayi uygular.
//
// dsn genelde duz bir dosya yolu ("querylog.db"). Pragma'lari DSN'e ekliyoruz
// cunku PRAGMA baglanti bazlidir; database/sql havuzdaki her yeni baglantiya
// bunlari otomatik uygulasin istiyoruz.
//
// Imza BILEREK degismedi: internal/state/state.go, querylog/setup.go ve
// controlpanel/setup.go bunu cagiriyor. OpenObserve baglantisi ayri bir
// adimda, OpenObserveBagla ile kuruluyor (bkz. asagida).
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
	if err := eslemeSutununuEkle(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("esleme sutunu uygulanamadi: %w", err)
	}
	if err := eslemeKisitiniGenislet(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("esleme kisiti genisletilemedi: %w", err)
	}
	if err := kaynakKisitiniGenislet(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("kaynak kisiti genisletilemedi: %w", err)
	}
	if err := kaynakKisitineTurkAdfilterEkle(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("kaynak kisitine turkadfilter eklenemedi: %w", err)
	}
	if err := oncelikleriYeniSemayaTasi(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("kaynak oncelikleri tasinamadi: %w", err)
	}
	if err := oluSorguTablosunuDusur(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("olu sorgu tablosu dusurulemedi: %w", err)
	}
	if err := oluKesifTablolarinDusur(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("olu kesif tablolari dusurulemedi: %w", err)
	}
	for _, tablo := range []string{"politika_kurallari", "preset_atamalari", "kategori_preset_girdileri"} {
		if err := zamanPlaniIdSutunuEkle(db, tablo); err != nil {
			db.Close()
			return nil, fmt.Errorf("zaman_plani_id sutunu uygulanamadi: %w", err)
		}
	}

	return &Store{db: db}, nil
}

// eslemeSutununuEkle, politika_kurallari.esleme sutununu EKSIKSE ekler.
//
// ISTISNA: storage paketinin normalde goc mekanizmasi yok (schema.sql
// yalnizca CREATE TABLE IF NOT EXISTS icerir, var olan tablolari
// DEGISTIRMEZ). Ama "esittir / tum benzerleri" esleme secimi mevcut
// politika_kurallari tablosuna yeni bir sutun gerektiriyor; bu sutun
// olmadan onceden kurulmus (kural eklemis) veritabanlari yeni ozelligi
// hic goremezdi. SQLite'in ALTER TABLE ADD COLUMN'i (CHECK kisitiyla
// birlikte) guvenli -- yikici degil, var olan satirlari etkilemez.
// Idempotent olmasi icin once sutunun var olup olmadigi kontrol edilir.
func eslemeSutununuEkle(db *sql.DB) error {
	rows, err := db.Query("PRAGMA table_info(politika_kurallari)")
	if err != nil {
		return fmt.Errorf("tablo bilgisi okunamadi: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var cid, notNull, pk int
		var ad, tip string
		var def sql.NullString
		if err := rows.Scan(&cid, &ad, &tip, &notNull, &def, &pk); err != nil {
			return fmt.Errorf("tablo bilgisi cozulemedi: %w", err)
		}
		if ad == "esleme" {
			return nil // zaten var
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	_, err = db.Exec(`ALTER TABLE politika_kurallari
		ADD COLUMN esleme TEXT NOT NULL DEFAULT 'alt_alan_adlari'
		CHECK(esleme IN ('tam','alt_alan_adlari'))`)
	if err != nil {
		return fmt.Errorf("esleme sutunu eklenemedi: %w", err)
	}
	return nil
}

// eslemeKisitiniGenislet, esleme sutunundaki CHECK kisitina "benzeri"
// degerini ekler.
//
// eslemeSutununuEkle'DEN AYRI bir goc: o fonksiyon sutun YOKSA ekliyor
// (tek seferlik); bu fonksiyon ise sutun VAR ama ESKI (dar) kisitla
// olusturulmussa genisletiyor -- iki farkli veritabani nesli icin iki
// farkli goc adimi.
//
// SQLite'ta bir CHECK kisiti dogrudan ALTER EDILEMEZ (ALTER TABLE yalnizca
// sutun ekleme/yeniden adlandirma destekler). Tek dogru yol SQLite'in
// kendi belgeledigi "12 adimli ALTER TABLE" yontemidir: dogru kisitla
// yeni bir tablo olustur, veriyi (id'ler DAHIL, AUTOINCREMENT'e birakma)
// tasi, eskiyi sil, yeniyi eski adla degistir, indeksi yeniden kur.
//
// Idempotent: tablonun sqlite_master'daki guncel SQL tanimi zaten
// "benzeri" iceriyorsa (yeni kurulan bir veritabaninda ya da bu goc daha
// once calistiysa) SESSIZCE atlanir.
func eslemeKisitiniGenislet(db *sql.DB) error {
	var tanim string
	err := db.QueryRow(
		`SELECT sql FROM sqlite_master WHERE type='table' AND name='politika_kurallari'`,
	).Scan(&tanim)
	if err != nil {
		return fmt.Errorf("tablo tanimi okunamadi: %w", err)
	}
	if strings.Contains(tanim, "benzeri") {
		return nil // zaten genis kisitla
	}

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("kisit genisletme baslatilamadi: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // Commit basariliysa etkisiz

	if _, err := tx.Exec(`
		CREATE TABLE politika_kurallari_yeni (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			hedef_tipi  TEXT NOT NULL DEFAULT 'domain'
			            CHECK(hedef_tipi IN ('domain','kategori','servis')),
			hedef       TEXT NOT NULL,
			aksiyon     TEXT NOT NULL
			            CHECK(aksiyon IN ('allow','watch','block','deny')),
			kapsam_tipi TEXT NOT NULL DEFAULT 'global'
			            CHECK(kapsam_tipi IN ('global','cihaz','grup')),
			kapsam      TEXT NOT NULL DEFAULT '',
			oncelik     INTEGER NOT NULL DEFAULT 0,
			olusturuldu DATETIME NOT NULL,
			olusturan   TEXT NOT NULL DEFAULT '',
			esleme      TEXT NOT NULL DEFAULT 'alt_alan_adlari'
			            CHECK(esleme IN ('tam','alt_alan_adlari','benzeri'))
		)`); err != nil {
		return fmt.Errorf("yeni tablo olusturulamadi: %w", err)
	}

	if _, err := tx.Exec(`
		INSERT INTO politika_kurallari_yeni
			(id, hedef_tipi, hedef, aksiyon, kapsam_tipi, kapsam, oncelik, olusturuldu, olusturan, esleme)
		SELECT id, hedef_tipi, hedef, aksiyon, kapsam_tipi, kapsam, oncelik, olusturuldu, olusturan, esleme
		FROM politika_kurallari`); err != nil {
		return fmt.Errorf("veri tasinamadi: %w", err)
	}

	if _, err := tx.Exec(`DROP TABLE politika_kurallari`); err != nil {
		return fmt.Errorf("eski tablo silinemedi: %w", err)
	}
	if _, err := tx.Exec(`ALTER TABLE politika_kurallari_yeni RENAME TO politika_kurallari`); err != nil {
		return fmt.Errorf("yeni tablo yeniden adlandirilamadi: %w", err)
	}
	if _, err := tx.Exec(`
		CREATE UNIQUE INDEX idx_kural_hedef
			ON politika_kurallari(hedef_tipi, hedef, kapsam_tipi, kapsam)`); err != nil {
		return fmt.Errorf("indeks yeniden kurulamadi: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("kisit genisletme tamamlanamadi: %w", err)
	}
	return nil
}

// kaynakKisitiniGenislet, kategori_domain.kaynak sutunundaki CHECK
// kisitina kaynak-bazli katalog degerlerini (katalog_adguard/
// katalog_v2fly/katalog_hagezi/katalog_metarules) ekler.
//
// GOC STRATEJISI: eski bare 'katalog' degeri kisitta GECERLI KALIYOR,
// var olan satirlar donusturulmuyor. Neden CASE-WHEN ile orn.
// 'katalog'->'katalog_adguard' YAPILMIYOR: canli veritabaninda 'katalog'
// hem AdGuard hem v2fly'in UPSERT'le (KategoriYaz, "oncelik >= "
// kosulu) ic ice gectigi sonuc -- hangi satirin hangi kaynaktan geldigi
// bugunku veriden GUVENILIR sekilde geri cikarilamaz, sabit bir kaynaga
// atamak digerinden gelen satirlari SESSIZCE yanlis etiketlerdi. Bunun
// yerine: her kaynagin bir SONRAKI yenilemesi (nightly ya da elle) zaten
// kendi tam kapsamini yeniden yazacagi icin, ilgili satirlar DOGAL
// olarak kendi dogru kaynak-bazli degerine geciyor.
//
// DIKKAT -- BU STRATEJI TEK BASINA YETMEZ (kanit tabanli denetimde
// bulundu, bkz. docs/mimari-denetim-2026-09-06.md Bulgu 2): cakismayi
// cozen alan kaynak ADI DEGIL, ONCELIK SAYISIDIR (KategoriYaz'in UPSERT
// kosulu "excluded.oncelik >= kategori_domain.oncelik"). Eski satirlar
// ESKI oncelik semasinin (gomulu=0, katalog=1, elle=2) sayilarini
// tasidigi icin, kaynak adi dokunulmadan birakilinca bu sayilar YENI
// semayla (metarules=1, hagezi=2, v2fly=3, adguard=4, elle=5)
// CARPISIYORDU. Sayilarin tasinmasi AYRI bir goc: bkz.
// oncelikleriYeniSemayaTasi (Open icinde HEMEN bundan sonra kosar).
//
// eslemeKisitiniGenislet ile AYNI 12-adimli SQLite rebuild deseni
// (SQLite'ta CHECK kisiti dogrudan ALTER EDILEMEZ). Idempotent: tablonun
// guncel SQL tanimi zaten "katalog_adguard" iceriyorsa sessizce atlanir.
func kaynakKisitiniGenislet(db *sql.DB) error {
	var tanim string
	err := db.QueryRow(
		`SELECT sql FROM sqlite_master WHERE type='table' AND name='kategori_domain'`,
	).Scan(&tanim)
	if err != nil {
		return fmt.Errorf("tablo tanimi okunamadi: %w", err)
	}
	if strings.Contains(tanim, "katalog_adguard") {
		return nil // zaten genis kisitla
	}

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("kaynak kisiti genisletme baslatilamadi: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // Commit basariliysa etkisiz

	if _, err := tx.Exec(`
		CREATE TABLE kategori_domain_yeni (
			domain    TEXT PRIMARY KEY,
			kategori  TEXT NOT NULL,
			servis_id TEXT NOT NULL DEFAULT '',
			kaynak    TEXT NOT NULL
			          CHECK(kaynak IN ('gomulu','katalog','katalog_adguard',
			                'katalog_v2fly','katalog_hagezi','katalog_metarules','elle')),
			oncelik   INTEGER NOT NULL,
			eklendi   DATETIME NOT NULL
		)`); err != nil {
		return fmt.Errorf("yeni tablo olusturulamadi: %w", err)
	}

	if _, err := tx.Exec(`
		INSERT INTO kategori_domain_yeni (domain, kategori, servis_id, kaynak, oncelik, eklendi)
		SELECT domain, kategori, servis_id, kaynak, oncelik, eklendi
		FROM kategori_domain`); err != nil {
		return fmt.Errorf("veri tasinamadi: %w", err)
	}

	if _, err := tx.Exec(`DROP TABLE kategori_domain`); err != nil {
		return fmt.Errorf("eski tablo silinemedi: %w", err)
	}
	if _, err := tx.Exec(`ALTER TABLE kategori_domain_yeni RENAME TO kategori_domain`); err != nil {
		return fmt.Errorf("yeni tablo yeniden adlandirilamadi: %w", err)
	}
	if _, err := tx.Exec(`
		CREATE INDEX idx_kategori_domain_kategori ON kategori_domain(kategori)`); err != nil {
		return fmt.Errorf("indeks (kategori) yeniden kurulamadi: %w", err)
	}
	if _, err := tx.Exec(`
		CREATE INDEX idx_kategori_domain_servis ON kategori_domain(servis_id)`); err != nil {
		return fmt.Errorf("indeks (servis) yeniden kurulamadi: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("kaynak kisiti genisletme tamamlanamadi: %w", err)
	}
	return nil
}

// kaynakKisitineTurkAdfilterEkle, kategori_domain.kaynak CHECK kisitina
// 'katalog_turkadfilter' degerini ekler (10 Eylul 2026, Turk-Adfilter
// kaynagi eklendiginde).
//
// AYRI BIR GOC OLARAK YAZILDI, kaynakKisitiniGenislet'e KATILMADI: bu
// depoda ZATEN kaynakKisitiniGenislet'i calistirmis (yani 'katalog_adguard'
// zaten CHECK'inde olan) veritabanlari var -- o fonksiyonun kendi
// idempotans kontrolu ("katalog_adguard" iceriyor mu) byle bir
// veritabaninda HEP ERKEN doner, dolayisiyla o fonksiyonun GOVDESINI
// degistirip 'katalog_turkadfilter' eklesem bile CALISMAZDI. Bu yuzden
// kaynakKisitiniGenislet'ten HEMEN SONRA calisan, KENDI idempotans
// kontrolune ("katalog_turkadfilter" iceriyor mu) sahip yeni bir fonksiyon
// gerekti -- gelecekte yeni bir katalog kaynagi eklendiginde AYNI desen
// (yeni bir XKisitineEkle fonksiyonu, zincire eklenir) tekrarlanmali.
//
// eslemeKisitiniGenislet/kaynakKisitiniGenislet ile AYNI 12-adimli SQLite
// rebuild deseni (SQLite'ta CHECK kisiti dogrudan ALTER EDILEMEZ).
func kaynakKisitineTurkAdfilterEkle(db *sql.DB) error {
	var tanim string
	err := db.QueryRow(
		`SELECT sql FROM sqlite_master WHERE type='table' AND name='kategori_domain'`,
	).Scan(&tanim)
	if err != nil {
		return fmt.Errorf("tablo tanimi okunamadi: %w", err)
	}
	if strings.Contains(tanim, "katalog_turkadfilter") {
		return nil // zaten genis kisitla
	}

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("kaynak kisiti genisletme baslatilamadi: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // Commit basariliysa etkisiz

	if _, err := tx.Exec(`
		CREATE TABLE kategori_domain_yeni (
			domain    TEXT PRIMARY KEY,
			kategori  TEXT NOT NULL,
			servis_id TEXT NOT NULL DEFAULT '',
			kaynak    TEXT NOT NULL
			          CHECK(kaynak IN ('gomulu','katalog','katalog_adguard',
			                'katalog_v2fly','katalog_hagezi','katalog_metarules',
			                'katalog_turkadfilter','elle')),
			oncelik   INTEGER NOT NULL,
			eklendi   DATETIME NOT NULL
		)`); err != nil {
		return fmt.Errorf("yeni tablo olusturulamadi: %w", err)
	}

	if _, err := tx.Exec(`
		INSERT INTO kategori_domain_yeni (domain, kategori, servis_id, kaynak, oncelik, eklendi)
		SELECT domain, kategori, servis_id, kaynak, oncelik, eklendi
		FROM kategori_domain`); err != nil {
		return fmt.Errorf("veri tasinamadi: %w", err)
	}

	if _, err := tx.Exec(`DROP TABLE kategori_domain`); err != nil {
		return fmt.Errorf("eski tablo silinemedi: %w", err)
	}
	if _, err := tx.Exec(`ALTER TABLE kategori_domain_yeni RENAME TO kategori_domain`); err != nil {
		return fmt.Errorf("yeni tablo yeniden adlandirilamadi: %w", err)
	}
	if _, err := tx.Exec(`
		CREATE INDEX idx_kategori_domain_kategori ON kategori_domain(kategori)`); err != nil {
		return fmt.Errorf("indeks (kategori) yeniden kurulamadi: %w", err)
	}
	if _, err := tx.Exec(`
		CREATE INDEX idx_kategori_domain_servis ON kategori_domain(servis_id)`); err != nil {
		return fmt.Errorf("indeks (servis) yeniden kurulamadi: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("kaynak kisiti genisletme tamamlanamadi: %w", err)
	}
	return nil
}

// oncelikleriYeniSemayaTasi, ESKI oncelik semasiyla (gomulu=0,
// katalog=1, elle=2) yazilmis satirlarin ONCELIK SAYILARINI yeni semaya
// (bkz. storage/kategori.go kaynakOncelikleri) tasir. KAYNAK ADINA
// DOKUNMAZ -- onu bilerek birakiyoruz, gerekcesi kaynakKisitiniGenislet
// yorumunda.
//
// NEDEN GEREKLI (kanit tabanli denetimde bulundu, bkz.
// docs/mimari-denetim-2026-09-06.md Bulgu 2 ve storage/testler_test.go):
// KategoriYaz/ServisYaz cakismayi "excluded.oncelik >= mevcut.oncelik"
// ile cozuyor -- yani KARAR SAYIYA bakiyor, kaynak adina DEGIL. Eski
// semada 'elle' 2'ydi; yeni semada katalog_hagezi de 2, katalog_v2fly 3,
// katalog_adguard 4. Yani goc edilmemis bir 'elle' satirini gece calisan
// SIRADAN bir katalog yenilemesi SESSIZCE eziyordu -- storage/kategori.go
// paket yorumunun "kullanicinin duzeltmeleri korunur, aksi halde her
// senkrondan sonra ayni duzeltmeyi tekrar yapmak gerekirdi" sozlesmesi
// eski veritabanlarinda FIILEN KIRIKTI. Olculen canli veritabaninda
// (6 Eylul 2026) tam olarak bu durumdaki 3 'elle' satiri vardi.
//
// HEDEF DEGERLER:
//
//	elle    2 -> 5  Kullanicinin karari HER katalog kaynagindan ustte
//	                kalmali. Sozlesmenin kendisi bu.
//	katalog 1 -> 3  Eski bare 'katalog' satiri AdGuard'dan da v2fly'dan
//	                da gelmis olabilir (hangisi oldugu veriden geri
//	                cikarilamaz, bkz. kaynakKisitiniGenislet). Ikisinin
//	                DUSUGU (v2fly=3) seciliyor: boylece HER IKI olasi
//	                gercek sahip satiri hala yeniden yazabilir (3>=3 ve
//	                4>=3), ama ALTLARINDAKI kaynaklar (hagezi=2,
//	                metarules=1) curated katalog verisini ezemez.
//	                Yukari yuvarlamak (orn. 4) satiri v2fly'a kapatir,
//	                asagi birakmak metarules'e acardi.
//	gomulu  0 -> 0  Iki semada da ayni; DOKUNULMUYOR.
//
// IDEMPOTENT: WHERE kosullari yalnizca HEDEFTEN DUSUK satirlari secer,
// ikinci calistirmada hicbir satir eslesmez. Yeni semayla yazilmis
// satirlar (kaynak='katalog_adguard' gibi) WHERE'e zaten hic girmez.
func oncelikleriYeniSemayaTasi(db *sql.DB) error {
	// Iki tablo AYNI oncelik semasini paylasiyor (ServisYaz'in UPSERT
	// kosulu KategoriYaz ile birebir ayni), goc ikisini de kapsamali.
	adimlar := []struct {
		tablo   string
		kaynak  string
		oncelik int
	}{
		{"kategori_domain", KaynakElle, kaynakOncelikleri[KaynakElle]},
		{"kategori_domain", KaynakKatalog, kaynakOncelikleri[KaynakKatalogV2fly]},
		{"servisler", KaynakElle, kaynakOncelikleri[KaynakElle]},
		{"servisler", KaynakKatalog, kaynakOncelikleri[KaynakKatalogV2fly]},
	}

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("oncelik gocu baslatilamadi: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // Commit basariliysa etkisiz

	var toplam int64
	for _, a := range adimlar {
		sonuc, err := tx.Exec(
			`UPDATE `+a.tablo+` SET oncelik = ? WHERE kaynak = ? AND oncelik < ?`,
			a.oncelik, a.kaynak, a.oncelik)
		if err != nil {
			return fmt.Errorf("%s.%s onceligi tasinamadi: %w", a.tablo, a.kaynak, err)
		}
		if n, err := sonuc.RowsAffected(); err == nil {
			toplam += n
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("oncelik gocu tamamlanamadi: %w", err)
	}
	if toplam > 0 {
		log.Printf("kaynak oncelikleri yeni semaya tasindi: %d satir "+
			"(eski satirlar katalog yenilemeleri tarafindan eziliyordu)", toplam)
	}
	return nil
}

// oluSorguTablosunuDusur, OpenObserve gecisinden ARTAKALAN
// sorgu_kayitlari tablosunu (ve indekslerini) kaldirir.
//
// NEDEN (kanit tabanli denetimde bulundu, bkz.
// docs/mimari-denetim-2026-09-06.md Bulgu 1): tablo DNS sorgu kayitlarini
// tutuyordu; kayitlar OpenObserve'e tasindiktan sonra schema.sql'den
// CIKARILDI ama VAR OLAN veritabanlarindan DUSURULMEDI (schema.sql
// yalnizca CREATE TABLE IF NOT EXISTS calistirir, hicbir seyi silmez).
// Sonuc: hicbir kodun okumadigi, hicbir saklama suresi temizligine tabi
// OLMAYAN, gizlilik envanterinde GORUNMEYEN bir kisisel veri (istemci IP
// + alan adi + zaman) deposu diskte kaliyordu. Olculen canli
// veritabaninda (6 Eylul 2026) 2 cihaza ait 324 satir vardi.
//
// Bu, projedeki TEK YIKICI goc. Gerekcesi saklama suresi sozlesmesinin
// kendisi: "islendikleri amac icin gerekli olan sure kadar" (KVKK md.4,
// bkz. querylog/setup.go sakla varsayilani). Amaci kalmamis, silinme
// yolu olmayan bir kopyayi tutmak o sozlesmeyi ihlal eder.
//
// IDEMPOTENT: IF EXISTS, tablo yokken sessizce gecer. Indeksler tabloyla
// birlikte SQLite tarafindan zaten dusuruluyor; yine de acikca siliniyor
// ki tablo elle yeniden yaratilmis (indekssiz) bir veritabaninda da
// artik kalmasin.
func oluSorguTablosunuDusur(db *sql.DB) error {
	var vardi int
	if err := db.QueryRow(
		`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='sorgu_kayitlari'`,
	).Scan(&vardi); err != nil {
		return fmt.Errorf("olu tablo varligi okunamadi: %w", err)
	}
	if vardi == 0 {
		return nil
	}

	var satir int
	if err := db.QueryRow(`SELECT count(*) FROM sorgu_kayitlari`).Scan(&satir); err != nil {
		// Tablo bozuksa bile dusurmeye devam ediyoruz; sayim yalnizca log icin.
		satir = -1
	}

	for _, q := range []string{
		`DROP INDEX IF EXISTS idx_sorgu_gonderilmemis`,
		`DROP INDEX IF EXISTS idx_sorgu_client_ts`,
		`DROP INDEX IF EXISTS idx_sorgu_ts`,
		`DROP TABLE IF EXISTS sorgu_kayitlari`,
	} {
		if _, err := db.Exec(q); err != nil {
			return fmt.Errorf("olu tablo temizligi basarisiz (%s): %w", q, err)
		}
	}

	log.Printf("OpenObserve gecisinden kalan sorgu_kayitlari tablosu dusuruldu "+
		"(%d satir kisisel veri; saklama suresi disindaydi)", satir)
	return nil
}

// oluKesifTablolarinDusur, kaldirilan kesif (discovery) ozelliginden
// ARTAKALAN kesif_onerileri/kesif_durum tablolarini (ve indekslerini)
// kaldirir.
//
// NEDEN (10 Eylul 2026): kesif ozelligi tamamen kaldirildi -- kisa
// zaman penceresinde ayni istemciden birden fazla uygulamanin sorgu
// atabilmesi, "bu sorgu hangi uygulamadan geldi" varsayimini
// gecersiz kildi. kesif_onerileri domain+IP iceren kisisel veri
// tasiyordu (bkz. oluSorguTablosunuDusur'daki AYNI gerekce, Bulgu 1) --
// ozellik koddan cikinca bu tabloyu var olan veritabanlarinda ELDE
// kalmis birakmamak icin, ayni desenle acikca dusuruluyor.
//
// IDEMPOTENT: IF EXISTS, tablo yokken sessizce gecer.
func oluKesifTablolarinDusur(db *sql.DB) error {
	var vardi int
	if err := db.QueryRow(
		`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='kesif_onerileri'`,
	).Scan(&vardi); err != nil {
		return fmt.Errorf("olu kesif tablosu varligi okunamadi: %w", err)
	}
	if vardi == 0 {
		return nil
	}

	var satir int
	if err := db.QueryRow(`SELECT count(*) FROM kesif_onerileri`).Scan(&satir); err != nil {
		satir = -1
	}

	for _, q := range []string{
		`DROP INDEX IF EXISTS idx_kesif_domain_servis`,
		`DROP INDEX IF EXISTS idx_kesif_durum`,
		`DROP TABLE IF EXISTS kesif_onerileri`,
		`DROP TABLE IF EXISTS kesif_durum`,
	} {
		if _, err := db.Exec(q); err != nil {
			return fmt.Errorf("olu kesif tablosu temizligi basarisiz (%s): %w", q, err)
		}
	}

	log.Printf("kesif ozelligi kaldirildi: kesif_onerileri/kesif_durum tablolari dusuruldu "+
		"(%d satir kisisel veri)", satir)
	return nil
}

// zamanPlaniIdSutunuEkle, verilen tabloya (politika_kurallari/
// preset_atamalari/kategori_preset_girdileri) nullable bir
// zaman_plani_id sutunu ekler -- eslemeSutununuEkle ile AYNI idempotent
// desen (PRAGMA table_info kontrolu + ALTER TABLE ADD COLUMN). CHECK
// kisiti TASIMADIGI icin 12-adimli rebuild GEREKMEZ.
func zamanPlaniIdSutunuEkle(db *sql.DB, tablo string) error {
	rows, err := db.Query(fmt.Sprintf("PRAGMA table_info(%s)", tablo))
	if err != nil {
		return fmt.Errorf("tablo bilgisi okunamadi (%s): %w", tablo, err)
	}
	defer rows.Close()

	for rows.Next() {
		var cid, notNull, pk int
		var ad, tip string
		var def sql.NullString
		if err := rows.Scan(&cid, &ad, &tip, &notNull, &def, &pk); err != nil {
			return fmt.Errorf("tablo bilgisi cozulemedi (%s): %w", tablo, err)
		}
		if ad == "zaman_plani_id" {
			return nil // zaten var
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	if _, err := db.Exec(fmt.Sprintf(
		"ALTER TABLE %s ADD COLUMN zaman_plani_id INTEGER REFERENCES zaman_planlari(id)", tablo)); err != nil {
		return fmt.Errorf("zaman_plani_id sutunu eklenemedi (%s): %w", tablo, err)
	}
	return nil
}

// OpenObserveBagla, log kayitlari icin OpenObserve baglantisini kurar.
//
// Neden Open'in imzasina eklenmedi: Open iki ayri paket tarafindan cagriliyor
// (internal/state/state.go, tools/dbcheck/main.go); imza degisirse degisiklik
// ucune de yayilir. Bu ayrim ayrica testlerin SQLite kismini OpenObserve
// olmadan da acabilmesini sagliyor (ornegin Reference() testleri).
//
// ES ZAMANLILIK: bu metot o2/kuyruk/stream alanlarini KILITSIZ yazar,
// okuyan metotlar (WriteBatch/Query/Stats/Devices/EskiKayitlariSil) da
// kilitsiz okur. Bu yuzden YALNIZCA kurulum sirasinda, sunucu ve sink
// baslamadan once, TEK KEZ cagrilmalidir. Bugun bu kosul saglaniyor; ileride
// bu metot sunucu/sink calismaya basladiktan SONRA cagrilirsa gercek bir veri
// yarisi olusur.
// denetimStream, DNS kayitlarindan (stream) AYRI bir stream'e gider (bkz.
// tasarim belgesi bolum 1: "Denetim kaydi -> OpenObserve audit stream").
// Ayni Store uzerinden ikisi de kilitsiz yaziliyor/okunuyor -- ustteki
// ES ZAMANLILIK uyarisi (tek cagri, kurulum sirasinda) denetimStream icin
// de aynen gecerli.
func (s *Store) OpenObserveBagla(o2 *ObserveIstemci, kuyruk *Kuyruk, stream, denetimStream string) {
	s.baglanti.Store(&o2Baglanti{
		o2:            o2,
		kuyruk:        kuyruk,
		stream:        stream,
		denetimStream: denetimStream,
	})
}

// withPragmas, DSN'e modernc surucusunun anladigi pragma parametrelerini ekler.
func withPragmas(dsn string) string {
	// foreign_keys: bugun semada FK kisiti yok, ama ileride profil ve kural
	// tablolari FK ile gelirse simdi acmak bedava; sonra acmak once veri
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

// DB, alttaki SQLite baglantisini doner.
//
// YALNIZCA testler ve tools/dbcheck icin. Uretim kodu bunu kullanmamali.
// DIKKAT: bu yalnizca DURUM tablolarina (device_names, gizlenen_cihazlar,
// sni_events, politika_kurallari, kategori_domain...) erisir -- dns_queries
// burada YOK, o OpenObserve'de.
func (s *Store) DB() *sql.DB { return s.db }

// likeKacis, LIKE kalibinda joker anlami tasiyan karakterleri kacislar.
// sorgu.go:kosullar bunu QNameLike aramalarinda kullaniyor.
//
// Kacis karakteri TERS BOLU olmak ZORUNDA: OpenObserve (DataFusion)
// baskasini reddediyor -- "LIKE does not support escape_char other than
// the backslash". Onceden '!' kullaniliyordu; sonucu, qname ile suzen
// HER sorgunun (panelin "Alan adi" filtresi, kural onizlemesi) HTTP 400
// almasiydi, yani arama fiilen HIC calismiyordu.
//
// sqlMetin'in ters boluyu ikilemesiyle CAKISMAZ, onu tamamlar: buradaki
// tek ters bolu metin literalinde ikilenir, DataFusion ikisini tek ters
// bolu diye cozer ve kacis dogru uygulanir. Kullanicinin aradigi "50%"
// gercekten "50%" olarak aranir, her kaydi getirmez.
func likeKacis(v string) string {
	r := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)
	return r.Replace(v)
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// ------------------------------------------------------------- donusumler

// eventKayda, Event'i OpenObserve kaydina cevirir.
//
// client_name YAZILMIYOR: isim kaydin degil CIHAZIN ozelligi. Her satira
// yazilsaydi bir cihazi yeniden adlandirmak gecmisteki tum satirlari
// yeniden yazmayi gerektirirdi. Ayri tutulunca isim degisince gecmis
// kendiliginden guncelleniyor; birlestirme okuma aninda yapiliyor.
func eventKayda(e Event) map[string]any {
	return map[string]any{
		"_timestamp":   e.TS.UnixMicro(),
		"client_ip":    e.ClientIP,
		"qname":        e.QName,
		"base_domain":  e.BaseDomain,
		"qtype":        e.QType,
		"rcode":        e.Rcode,
		"answers":      strings.Join(e.Answers, ","),
		"category":     e.Category,
		"country_code": e.CountryCode,
		"decision":     e.Decision,
		"rule_id":      e.RuleID,
		"latency_ms":   e.LatencyMS,
		"profile":      e.Profile,
		"service":      e.Service,
	}
}

func kayitEvent(m map[string]any) Event {
	e := Event{
		ClientIP:    metin(m["client_ip"]),
		QName:       metin(m["qname"]),
		BaseDomain:  metin(m["base_domain"]),
		QType:       metin(m["qtype"]),
		Rcode:       metin(m["rcode"]),
		Category:    metin(m["category"]),
		CountryCode: metin(m["country_code"]),
		Decision:    metin(m["decision"]),
		RuleID:      metin(m["rule_id"]),
		Profile:     metin(m["profile"]),
		Service:     metin(m["service"]),
		LatencyMS:   sayi(m["latency_ms"]),
	}
	if us := int64(sayi(m["_timestamp"])); us != 0 {
		e.TS = time.UnixMicro(us)
	}
	if a := metin(m["answers"]); a != "" {
		e.Answers = strings.Split(a, ",")
	}
	return e
}

// metin ve sayi, JSON'dan gelen any degerleri guvenle cevirir.
func metin(v any) string {
	s, _ := v.(string)
	return s
}

func sayi(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	case int:
		return float64(n)
	}
	return 0
}

// ------------------------------------------------------------------ yazma

// WriteBatch, kayitlari OpenObserve'e yazar.
//
// Basarisizlikta kayitlar KUYRUGA aliniyor: OpenObserve kapali olabilir ve
// o suredeki kayitlarin kaybolmasi kabul edilemez. Uc farkli sonuc mumkun,
// cagiran (querylog/sink.go) bunlari ERRORS.IS ILE AYIRT ETMELI:
//   - err == nil: hepsi OpenObserve'e ulasti.
//   - errors.Is(err, ErrKuyruklandi): OpenObserve'e ulasilamadi AMA kayitlar
//     diske yazildi, kaybolmadi -- "basarisiz" DEGIL "ertelendi".
//   - baska bir hata: kayitlar GERCEKTEN kayboldu (kuyruk yok ya da kuyruk
//     yazmasi da basarisiz oldu).
//
// Kuyrugun kendisi SINIRSIZ bekler (bkz. kuyruk.go openObserveTazeSinir,
// 720 saate genisletildi) -- gelistirme ortaminda OpenObserve gunlerce
// kapali kalsa bile kayitlar diskte guvende kalir, servis donunce
// gonderilir (bkz. docs/denetim-2026-09-02.md K1, bu sinirin ONCEDEN 4
// saat oldugu ve neden yetersiz kaldigi).
func (s *Store) WriteBatch(events []Event) (int, error) {
	b := s.bag()
	if len(events) == 0 {
		return 0, nil
	}
	if b.o2 == nil {
		return 0, ErrObserveYok
	}

	kayitlar := make([]map[string]any, 0, len(events))
	for _, e := range events {
		kayitlar = append(kayitlar, eventKayda(e))
	}

	if err := b.o2.Ingest(b.stream, kayitlar); err != nil {
		if b.kuyruk == nil {
			// Kuyruk hic kurulmamis (ornegin OpenObserveBagla kuyruksuz
			// cagrildi): kayitlarin gidecegi hicbir yer yok, GERCEKTEN
			// kayboldular. "kuyruga alindi" demek burada YALAN olurdu.
			return 0, fmt.Errorf("gonderilemedi ve kuyruk yok: %w", err)
		}
		if kerr := b.kuyruk.Yaz(b.stream, kayitlar, 0); kerr != nil {
			return 0, fmt.Errorf("gonderilemedi (%v) ve kuyruga da yazilamadi: %w", err, kerr)
		}
		return 0, fmt.Errorf("%w: %v", ErrKuyruklandi, err)
	}
	return len(events), nil
}

// denetimKayda, bir denetim olayini OpenObserve kaydina cevirir.
//
// Alanlar auth.Store.denetimDosyasinaYaz'in yerel yalnizca-ekleme dosyaya
// yazdigiyla TUTARLI (ts, kullanici, eylem, detay, ip) -- ucu kopya ayni
// olayi farkli bicimde anlatmasin. _timestamp mikrosaniye donusumu
// eventKayda ile AYNI desen (yukarida) -- OpenObserve zaman indeksleme
// icin bu alani bekliyor.
func denetimKayda(ts time.Time, kullanici, eylem, detay, ip string) map[string]any {
	return map[string]any{
		"_timestamp": ts.UnixMicro(),
		"ts":         ts.Format(time.RFC3339Nano),
		"kullanici":  kullanici,
		"eylem":      eylem,
		"detay":      detay,
		"ip":         ip,
	}
}

// DenetimYaz, bir denetim olayini OpenObserve'deki denetim stream'ine
// (varsayilan "audit") gonderir.
//
// Bu UCUNCU bir kopya -- auth.Store.Denetle zaten SQLite audit tablosuna
// ve yerel yalnizca-ekleme JSONL dosyasina yaziyor (bkz. auth/auth.go);
// ikisi de KALIYOR, burasi onlarin yerini almiyor (tasarim belgesi bolum
// 2: "O3 yerinde kaliyor, ustune OpenObserve kopyasi ekleniyor").
//
// auth.Store.Denetle ile AYNI sozlesme: HATA DONMEZ, cagirani BLOKLAMAZ.
// Denetim kaydi OpenObserve'e gonderilemedi diye giris/islem reddedilmemeli
// -- SQLite ve yerel dosya kopyalari zaten birincil kanit.
//
// s.o2 nil ise (OpenObserveBagla hic cagrilmamis, ornegin testlerde ya da
// baglanti kurulamadiysa) ya da denetimStream bos ise (yapilandirilmamis)
// SESSIZCE hicbir sey yapmaz.
//
// Gonderilemezse (OpenObserve kapali) kayit KUYRUGA yazilir -- WriteBatch
// ile AYNI yol. Kuyruk stream adini dosya adinda tasidigi icin (bkz.
// kuyruk.go:Yaz/adiCoz) tahliye dongusu (TahliyeTuru) bunu ozel bir kod
// olmadan dogru stream'e (audit) gonderir.
func (s *Store) DenetimYaz(kullanici, eylem, detay, ip string) {
	b := s.bag()
	if b.o2 == nil || b.denetimStream == "" {
		return
	}

	kayitlar := []map[string]any{denetimKayda(time.Now().UTC(), kullanici, eylem, detay, ip)}

	if err := b.o2.Ingest(b.denetimStream, kayitlar); err != nil {
		if b.kuyruk == nil {
			log.Printf("denetim kaydi openobserve'e gonderilemedi ve kuyruk yok: %v", err)
			return
		}
		if kerr := b.kuyruk.Yaz(b.denetimStream, kayitlar, 0); kerr != nil {
			log.Printf("denetim kaydi gonderilemedi (%v) ve kuyruga da yazilamadi: %v", err, kerr)
		}
	}
}

// DenetimKuyrukla, bir denetim olayini Ingest'i HIC DENEMEDEN dogrudan
// diske kuyruklar (Gorev 9c inceleme Bulgu 2).
//
// DenetimYaz'dan (yukarida) FARKI: DenetimYaz once ag uzerinden Ingest'i
// dener, yalnizca BASARISIZ olursa kuyruga duser -- yani en kotu durumda
// ingestZamanAsimi (15sn, bkz. openobserve.go) kadar bloklayabilir.
// Bu metot ag'a HIC dokunmaz, dogrudan yerel bir dosya yazmasidir.
//
// Kullanim yeri: controlpanel'deki denetim gonderim kanali DOLDUGUNDA
// (cagiran HTTP handler'ini bloklamadan kaydi kaybetmemek icin) -- normal
// akiste kanal isciyisi DenetimYaz'i kullanmaya devam eder, bu metot yalnizca
// o ender "kanal dolu" durumunun kacis yolu.
//
// s.kuyruk nil ise (OpenObserveBagla hic cagrilmamis) ya da denetimStream
// bos ise (yapilandirilmamis) SESSIZCE hicbir sey yapmaz -- DenetimYaz ile
// AYNI guvenli-varsayilan davranis.
func (s *Store) DenetimKuyrukla(kullanici, eylem, detay, ip string) {
	b := s.bag()
	if b.kuyruk == nil || b.denetimStream == "" {
		return
	}

	kayitlar := []map[string]any{denetimKayda(time.Now().UTC(), kullanici, eylem, detay, ip)}
	if err := b.kuyruk.Yaz(b.denetimStream, kayitlar, 0); err != nil {
		log.Printf("denetim kaydi (kanal doluydu) kuyruga yazilamadi: %v", err)
	}
}

// ------------------------------------------------------------------ okuma

// aralik, bos birakilmis zaman sinirlarina OpenObserve'in kabul edecegi
// varsayilanlari verir. _search ucu zaman araligini ZORUNLU tutuyor; eski
// SQLite surumunde "sinirsiz" anlamina gelen sifir deger burada [epoch, su
// an] araligina cevriliyor.
//
// BAS ICIN time.Unix(0, 0) DEGIL time.UnixMicro(1) KULLANILIYOR: Gorev 9b'de
// tools/dbcheck GERCEK bir OpenObserve v0.92.2 sunucusuna karsi calistirilirken
// bulundu -- start_time TAM OLARAK 0 mikrosaniye ise sunucu "invalid time
// range" ile 400 doner (end_time gecerli olsa bile). Bu belgelenmemis bir
// kisit, data_by_time_range'in saat hizalamasi zorunlulugu gibi (bkz.
// openobserve.go:SaatBasinaYuvarla). 1 mikrosaniye pratikte "epoch"la ayni
// anlama geliyor (sistemde bu kadar eski kayit olamaz) ama bu landmine'a
// girmiyor. storage/observetest/observetest.go bu davranisi taklit edecek
// sekilde kalibre edildi (bkz. TestAramaBaslangicSifirIseGercekOpenObserveGibiHataVerir).
func aralik(bas, bit time.Time) (time.Time, time.Time) {
	if bas.IsZero() {
		bas = time.UnixMicro(1)
	}
	if bit.IsZero() {
		bit = time.Now()
	}
	return bas, bit
}

// Query, filtreye uyan kayitlari en yeniden eskiye dogru doner.
func (s *Store) Query(f QueryFilter) ([]Event, error) {
	b := s.bag()
	if b.o2 == nil {
		return nil, ErrObserveYok
	}

	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}

	bas, bit := aralik(f.Since, f.Until)
	sonuc, err := b.o2.Ara(kayitSorgusu(f), bas, bit, limit, f.Offset)
	if err != nil {
		return nil, fmt.Errorf("sorgu: %w", err)
	}

	out := make([]Event, 0, len(sonuc.Hits))
	for _, h := range sonuc.Hits {
		out = append(out, kayitEvent(h))
	}
	return out, nil
}

// Device, kayit birakmis bir istemci ve son gorulme bilgisi.
type Device struct {
	ClientIP   string    `json:"client_ip"`
	ClientName string    `json:"client_name,omitempty"`
	Queries    int64     `json:"queries"`
	LastSeen   time.Time `json:"last_seen"`

	// Active, cihazin su anda agda oldugunu soyler. Esik burada hesaplanir ki
	// "aktif" tanimi tek yerde kalsin -- panel kendi esigini tutmaz.
	Active bool `json:"active"`

	// Grup, Dilim 4: cihaz->grup atamasi (misafir/admin/calisan). Bos ise
	// cihazin atanmis bir grubu yok.
	Grup string `json:"grup,omitempty"`
}

// Devices, kayit birakmis istemci IP'lerini son gorulme zamaniyla doner.
//
// MELEZ sorgu: sayim ve son gorulme OpenObserve'den geliyor, isimler
// SQLite'taki device_names'ten. Birlestirme burada, Go'da yapiliyor --
// isim kaydin degil cihazin ozelligi, dns_queries'e hic yazilmiyor
// (bkz. eventKayda).
func (s *Store) Devices(f DeviceFilter) ([]Device, error) {
	b := s.bag()
	if b.o2 == nil {
		return nil, ErrObserveYok
	}

	bas, bit := aralik(f.Since, time.Time{})
	// Cihaz sayisi kucuk (evdeki ag), 10000 pratikte hicbir zaman asilmaz.
	sonuc, err := b.o2.Ara(cihazSorgusu(f), bas, bit, 10000, 0)
	if err != nil {
		return nil, fmt.Errorf("cihaz sorgusu: %w", err)
	}

	adlar, err := s.cihazAdlari()
	if err != nil {
		return nil, err
	}
	gruplar, err := s.CihazGruplari()
	if err != nil {
		return nil, err
	}

	out := make([]Device, 0, len(sonuc.Hits))
	for _, h := range sonuc.Hits {
		ip := metin(h["client_ip"])
		var lastSeen time.Time
		if us := int64(sayi(h["son"])); us != 0 {
			lastSeen = time.UnixMicro(us).Local()
		}
		out = append(out, Device{
			ClientIP:   ip,
			ClientName: adlar[ip],
			Queries:    int64(sayi(h["adet"])),
			LastSeen:   lastSeen,
			Active:     !lastSeen.IsZero() && time.Since(lastSeen) <= defaultActiveWithin,
			Grup:       gruplar[ip],
		})
	}
	return out, nil
}

// cihazAdlari, device_names tablosunun tamamini bir haritaya okur.
func (s *Store) cihazAdlari() (map[string]string, error) {
	rows, err := s.db.Query("SELECT client_ip, name FROM device_names")
	if err != nil {
		return nil, fmt.Errorf("cihaz adlari okunamadi: %w", err)
	}
	defer rows.Close()

	out := map[string]string{}
	for rows.Next() {
		var ip, name string
		if err := rows.Scan(&ip, &name); err != nil {
			return nil, err
		}
		out[ip] = name
	}
	return out, rows.Err()
}

// SetDeviceName, bir istemci adresine okunabilir bir ad atar. Bos ad, kaydi
// siler -- "ismi kaldir" ayri bir uc gerektirmesin.
//
// DURUM verisi -- SQLite'ta kaliyor, degismedi.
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

// ------------------------------------------------------------------ ozet

// ozetSorgusu, tek satirlik toplama sorgusu: toplam, engellenen, atlanan,
// gorulen cihaz sayisi. sorgu.go:kosullar/whereEkle'yi kullaniyor -- Task 5'in
// enjeksiyon guvenli kacis mekanizmasi burada da gecerli.
//
// "atlanan" (bkz. Stats.Bypass yorumu) category='sifreli_dns' ISABETLERINI
// sayar -- rule_id='bypass' DEGIL: o degeri yazan hicbir kod yolu yoktu
// (kart YAPISAL olarak her zaman 0 gosteriyordu, kanit tabanli denetimde
// bulundu). category alanini SINIFLANDIRMA (dnsfilter/setup.go
// d.Siniflandirmalar) dolduruyor -- kural olmasa BILE, yani bir cihaz
// hicbir sey engellenmeden Cloudflare/Google/Quad9 gibi bir DoH
// saglayicisina gitmeye calistiginda BILE goruluyor.
func ozetSorgusu(clientIP string, only, gizli, exclude []string) string {
	q := `SELECT count(*) AS toplam,
	             sum(case when decision = 'block' then 1 else 0 end) AS engellenen,
	             sum(case when category = 'sifreli_dns' then 1 else 0 end) AS atlanan,
	             count(distinct client_ip) AS cihaz
	      FROM "dns_queries"`
	return whereEkle(q, kosullar(clientIP, "", "", only, gizli, exclude))
}

// aktifSorgusu, verilen pencerede (cagiran zaman araligini Ara()'ya ayrica
// verir) gorulen tekil cihaz sayisi.
func aktifSorgusu(clientIP string, only, gizli, exclude []string) string {
	q := `SELECT count(distinct client_ip) AS aktif FROM "dns_queries"`
	return whereEkle(q, kosullar(clientIP, "", "", only, gizli, exclude))
}

// topAlanlarSorgusu, alan adi basina sorgu sayisi (en cok sorulandan aza).
//
// SQL metninde LIMIT YOK: OpenObserve _search'te sayfalama SQL disinda
// (istegin from/size alanlariyla) yapiliyor. Ara()'ya limit=10 verilerek
// "en cok sorulan 10" elde ediliyor -- SQL'e LIMIT eklemek CIFT limit
// demek olurdu.
func topAlanlarSorgusu(clientIP string, only, gizli, exclude []string) string {
	q := `SELECT COALESCE(NULLIF(base_domain, ''), qname) AS alan, count(*) AS adet
	      FROM "dns_queries"`
	q = whereEkle(q, kosullar(clientIP, "", "", only, gizli, exclude))
	return q + " GROUP BY alan ORDER BY adet DESC"
}

// Stats, panelin metrik kartlari ve grafikleri icin ozet uretir.
func (s *Store) Stats(f StatsFilter) (Stats, error) {
	b := s.bag()
	if b.o2 == nil {
		return Stats{}, ErrObserveYok
	}

	now := time.Now()
	if f.ActiveWithin <= 0 {
		f.ActiveWithin = defaultActiveWithin
	}
	// f.Since SIFIRSA (hic verilmemis) DEV bir pencereye (yil 1'den simdiye)
	// degil dogrudan varsayilana dusmeli -- StatsFilter{} ile dogrudan
	// cagrilirsa (orn. testler, ya da Since'i unutan bir cagiran) window
	// ~2026 yil cikar ve bucketFor/buckets'taki "kova sayisi cok yuksek"
	// korumasina carpardi. Bu ayrik kontrol olmadan da ONCEDEN bazi
	// senaryolarda gizlice maskeleniyordu (bkz. TestStatsAktifCihazVeCihazFiltresi
	// gibi testlerin daima aciklik Since gecmesi); acikca kontrol etmek
	// varsayima BAGIMLI KALMAMAK icin.
	var window time.Duration
	if f.Since.IsZero() {
		window = 24 * time.Hour
		f.Since = now.Add(-window)
	} else {
		// Pencereyi dakikaya yuvarliyoruz: cagiran "son 24 saat" derken
		// now.Add(-24h) hesaplar, buraya gelene kadar birkac milisaniye gecer ve
		// ham fark 24 saati birkac ms asar. Yuvarlamazsak esik degerler bir ust
		// dilime kayar (24 saatlik pencere 6 saatlik kovaya duserdi).
		window = now.Sub(f.Since).Round(time.Minute)
		if window <= 0 {
			window = 24 * time.Hour
			f.Since = now.Add(-window)
		}
	}
	bucket := bucketFor(window)
	st := Stats{Since: f.Since, Bucket: bucket.String()}

	ozet, err := b.o2.Ara(ozetSorgusu(f.ClientIP, f.OnlyIPs, f.GizliIPs, f.ExcludeIPs), f.Since, now, 1, 0)
	if err != nil {
		return st, fmt.Errorf("ozet: %w", err)
	}
	if len(ozet.Hits) > 0 {
		h := ozet.Hits[0]
		st.Total = int64(sayi(h["toplam"]))
		st.Blocked = int64(sayi(h["engellenen"]))
		st.Bypass = int64(sayi(h["atlanan"]))
		st.Devices = int64(sayi(h["cihaz"]))
	}

	// Aktif cihaz sayimi secili pencereden BAGIMSIZDIR: "son 24 saatte
	// gorulmus" ile "su an bagli" ayri seylerdir. Telefon sabah sorgu attiysa
	// aksam hala aktif gorunmemeli.
	aktif, err := b.o2.Ara(aktifSorgusu(f.ClientIP, f.OnlyIPs, f.GizliIPs, f.ExcludeIPs),
		now.Add(-f.ActiveWithin), now, 1, 0)
	if err != nil {
		return st, fmt.Errorf("aktif cihaz: %w", err)
	}
	if len(aktif.Hits) > 0 {
		st.Active = int64(sayi(aktif.Hits[0]["aktif"]))
	}

	buckets, err := s.buckets(f, now, bucket)
	if err != nil {
		return st, err
	}
	st.Buckets = buckets

	top, err := b.o2.Ara(topAlanlarSorgusu(f.ClientIP, f.OnlyIPs, f.GizliIPs, f.ExcludeIPs), f.Since, now, 10, 0)
	if err != nil {
		return st, fmt.Errorf("top alan adlari: %w", err)
	}
	for _, h := range top.Hits {
		st.TopDomains = append(st.TopDomains, DomainCount{
			Domain: metin(h["alan"]),
			Count:  int64(sayi(h["adet"])),
		})
	}
	return st, nil
}

// buckets, [since, until] araligini esit kovalara boler ve her kovadaki
// sorgu sayisini doner.
//
// Bos kovalar 0 degeriyle listede KALIR: trafigin olmadigi saat de bir
// bulgudur, grafikte gosterilmeli, aksi halde zaman ekseni yaniltici sekilde
// sikisir.
func (s *Store) buckets(f StatsFilter, until time.Time, bucket time.Duration) ([]Bucket, error) {
	b := s.bag()
	start := f.Since.Truncate(bucket)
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

	q := kovaSorgusu(f, bucketEtiket(bucket))
	sonuc, err := b.o2.Ara(q, start, until, 1000, 0)
	if err != nil {
		return nil, fmt.Errorf("zaman serisi: %w", err)
	}
	for _, h := range sonuc.Hits {
		etiket := metin(h["kova"])
		t, err := kovaZamani(etiket)
		if err != nil {
			continue // beklenmeyen etiket bicimi; bu kovayi atla
		}
		idx := int(t.Sub(start) / bucket)
		if idx >= 0 && idx < len(out) {
			out[idx].Count = int64(sayi(h["adet"]))
		}
	}
	return out, nil
}

// Reference, qtype/rcode aciklamalarinin bellek karsiligi.
// Panel bunlari sorgu tipi ve sonuc kodu hucrelerinin yanindaki "?" ipucunda
// gosterir. Metinler artik referans.go'daki Go sabitlerinden geliyor: bu
// veri STATIK oldugu icin veritabanina hic gitmeye gerek yok.
type Reference struct {
	QType map[string]string `json:"qtype"`
	Rcode map[string]string `json:"rcode"`
}

// Reference, referans.go'daki sabit haritalarin bir KOPYASINI doner.
// Kopya donuyoruz ki cagiran sonucu degistirirse sabitler ya da bir
// sonraki cagri bozulmasin. Imzadaki error hicbir zaman olusmaz; cagiran
// kodu (controlpanel/api.go) degistirmemek icin korunuyor.
func (s *Store) Reference() (Reference, error) {
	ref := Reference{
		QType: make(map[string]string, len(referansQType)),
		Rcode: make(map[string]string, len(referansRcode)),
	}
	for k, v := range referansQType {
		ref.QType[k] = v
	}
	for k, v := range referansRcode {
		ref.Rcode[k] = v
	}
	return ref, nil
}

// ------------------------------------------------------------- saklama suresi

// EskiKayitlariSil, verilen sureden eski sorgu kayitlarini silmek icin
// OpenObserve'de bir is baslatir.
//
// Bir gozetim sisteminde saklama suresi teknik degil hukuki bir gereklilik
// (KVKK md.4: veri "islendikleri amac icin gerekli olan sure kadar"
// tutulabilir). Suresiz DNS gecmisi olculuLugu asar; ayrica tek bir dosya
// sizintisi yillarin gecmisini verirdi.
//
// ARTIK BEKLEMIYOR: OpenObserve'de silme ERTELENMIS (AraligiSil, dosyalar en
// erken 1 saat sonra gider). Donen int64 bu yuzden artik GERCEK silinen
// kayit sayisi DEGIL -- her zaman 0. Isin gercekten yapilip yapilmadigi
// OpenObserve tarafinda takip edilir; burasi yalnizca isi baslatip loglar.
//
// SADECE s.stream (dns_queries) silinir -- s.denetimStream (audit) BILEREK
// bu fonksiyonun kapsamina ALINMADI. Denetim kaydi kurcalanma kaniti;
// saklama suresi dolunca DNS gecmisi gibi silinirse kanit da kaybolur.
// Gorev 9c: bu muafiyet ONCEDEN kazara dogruydu (fonksiyon zaten
// denetimStream'i hic bilmiyordu); artik BILINCLI -- bkz.
// TestEskiKayitlariSilDenetimStreamineDokunmaz.
func (s *Store) EskiKayitlariSil(sakla time.Duration) (int64, error) {
	b := s.bag()
	if sakla <= 0 {
		return 0, nil // 0 = temizlik kapali
	}
	if b.o2 == nil {
		return 0, ErrObserveYok
	}

	sinir := time.Now().Add(-sakla)
	// Baslangic EPOCH+1 SAAT, epoch'un kendisi DEGIL. Iki kisit birden var:
	// OpenObserve v0.92.2 tam 0 baslangici "invalid time range" ile
	// reddediyor, VE AraligiSil sinirlari saat basina yuvarliyor (ucun
	// dakika/saniyesi sifir olmayan siniri kabul etmemesi yuzunden).
	enErkenSinir := time.Unix(3600, 0).UTC() // 1970-01-01T01:00:00Z
	id, err := b.o2.AraligiSil(b.stream, enErkenSinir, sinir)
	if err != nil {
		return 0, fmt.Errorf("eski kayitlar silinemedi: %w", err)
	}
	if id != "" {
		log.Printf("saklama temizligi: openobserve is baslatildi id=%s stream=%s sinir=%s",
			id, b.stream, sinir.Format(time.RFC3339))
	}
	return 0, nil
}

// CihazGecmisiniSil, tek bir istemcinin sorgu gecmisini GORUNURLUKTEN
// KALDIRIR -- fiziksel olarak SILMEZ.
//
// Imza degismedi ama davranis degisti: dns_queries artik OpenObserve'de ve
// orada silme ERTELENMIS (bkz. AraligiSil). "Beni sil" talebine aninda cevap
// vermek icin cihaz gizleme listesine ekleniyor (bkz. gizleme.go); Query/
// Stats/Devices onu ANINDA disliyor. Gercek silme saklama suresi dolunca
// EskiKayitlariSil ile zaten gerceklesir.
//
// Donen deger artik silinen kayit sayisi DEGIL -- her zaman 0. Cagiran
// (controlpanel/api.go) bunu kullaniciya "silindi" olarak SUNMAMALI.
//
// DAVRANIS (bkz. CihaziGizle): bu gizleme GELECEGE de uygulanir. Cihaz
// yalnizca GECMIS kayitlardan degil, Devices() listesinden de dusuyor --
// yani yeni bir sorgu gelse bile gizli cihaz panelde GORUNMEZ. Ama bu
// KALICI degil: GET /api/devices/hidden gizli cihazlari listeler ve
// DELETE /api/devices/{ip}/hidden (handleUnhideDevice, GizlemeyiKaldir'i
// cagirir) gizlemeyi geri alir -- bkz. Gorev 8.
func (s *Store) CihazGecmisiniSil(clientIP string) (int64, error) {
	if strings.TrimSpace(clientIP) == "" {
		return 0, errors.New("istemci adresi bos olamaz")
	}
	if err := s.CihaziGizle(clientIP); err != nil {
		return 0, err
	}
	return 0, nil
}

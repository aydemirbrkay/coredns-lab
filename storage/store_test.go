package storage

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/storage/observetest"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// newTestStoreObserve, SQLite (durum) + sahte OpenObserve (log) ile TAM
// baglantili bir Store kurar. Log metotlarini (WriteBatch/Query/Stats/
// Devices/EskiKayitlariSil) test eden her test bunu kullanmali.
func newTestStoreObserve(t *testing.T) (*Store, *observetest.Sunucu) {
	t.Helper()
	s := newTestStore(t)
	sunucu := observetest.Yeni(t)

	kuyruk, err := YeniKuyruk(filepath.Join(t.TempDir(), "spool"), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	istemci := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s.OpenObserveBagla(istemci, kuyruk, "dns_queries", "audit")
	return s, sunucu
}

func TestOpenCreatesSchemaAndEnablesWAL(t *testing.T) {
	s := newTestStore(t)

	var mode string
	if err := s.DB().QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatalf("journal_mode okunamadi: %v", err)
	}
	if mode != "wal" {
		t.Errorf("journal_mode = %q, beklenen wal", mode)
	}

	for _, table := range []string{"sni_events", "device_names", "gizlenen_cihazlar"} {
		var n int
		q := "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?"
		if err := s.DB().QueryRow(q, table).Scan(&n); err != nil {
			t.Fatalf("sqlite_master: %v", err)
		}
		if n != 1 {
			t.Errorf("%s tablosu olusmamis", table)
		}
	}

	// dns_queries artik OpenObserve'de -- SQLite semasinda OLMAMALI.
	var n int
	q := "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='dns_queries'"
	if err := s.DB().QueryRow(q).Scan(&n); err != nil {
		t.Fatalf("sqlite_master: %v", err)
	}
	if n != 0 {
		t.Error("dns_queries tablosu SQLite'ta hala var; OpenObserve'e tasinmis olmali")
	}
}

// eslemeKisitiniGenislet ESKI (dar) kisitla kurulmus bir veritabanini
// GENISLETMELI: "benzeri" degeri artik kabul edilmeli, mevcut satirlar
// (id DAHIL) korunmali, benzersizlik indeksi calismaya devam etmeli.
// Elle kurulan tablo, bu goc yazilmadan onceki GERCEK bir veritabaninin
// (yalniz 'tam'/'alt_alan_adlari' kabul eden) birebir kopyasi.
func TestOpenEslemeKisitiniEskiVeritabanindaGenisletir(t *testing.T) {
	yol := filepath.Join(t.TempDir(), "eski.db")

	ham, err := sql.Open("sqlite", yol)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if _, err := ham.Exec(`
		CREATE TABLE politika_kurallari (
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
			            CHECK(esleme IN ('tam','alt_alan_adlari'))
		)`); err != nil {
		t.Fatalf("eski tablo olusturulamadi: %v", err)
	}
	if _, err := ham.Exec(`CREATE UNIQUE INDEX idx_kural_hedef
		ON politika_kurallari(hedef_tipi, hedef, kapsam_tipi, kapsam)`); err != nil {
		t.Fatalf("eski indeks olusturulamadi: %v", err)
	}
	if _, err := ham.Exec(`
		INSERT INTO politika_kurallari (id, hedef, aksiyon, olusturuldu, olusturan)
		VALUES (42, 'eski-kural.com', 'block', '2026-01-01 00:00:00.000', 'gecmis-yonetici')`); err != nil {
		t.Fatalf("eski satir eklenemedi: %v", err)
	}
	if err := ham.Close(); err != nil {
		t.Fatalf("ham baglanti kapatilamadi: %v", err)
	}

	// Paketin KENDI Open()'i ile ac -- goc otomatik calismali.
	s, err := Open(yol)
	if err != nil {
		t.Fatalf("Open (goc): %v", err)
	}
	defer s.Close()

	kurallar, err := s.Kurallar()
	if err != nil {
		t.Fatalf("Kurallar: %v", err)
	}
	if len(kurallar) != 1 || kurallar[0].ID != 42 || kurallar[0].Hedef != "eski-kural.com" ||
		kurallar[0].Olusturan != "gecmis-yonetici" {
		t.Errorf("eski veri korunmadi (id/hedef/olusturan): %+v", kurallar)
	}

	if _, err := s.KuralEkle(Kural{Hedef: "yenimarka", Esleme: "benzeri", Aksiyon: "block"}); err != nil {
		t.Errorf("goc sonrasi 'benzeri' hala reddediliyor: %v", err)
	}

	// Benzersizlik indeksi hala calisiyor mu: ayni hedefe ikinci kural
	// USTUNE YAZMALI, yeni satir eklememeli.
	if _, err := s.KuralEkle(Kural{Hedef: "eski-kural.com", Aksiyon: "watch"}); err != nil {
		t.Fatalf("ayni hedefe ikinci kural: %v", err)
	}
	kurallar2, _ := s.Kurallar()
	if len(kurallar2) != 2 {
		t.Errorf("%d kural var, 2 olmaliydi (indeks calismali): %+v", len(kurallar2), kurallar2)
	}
}

// Goc IDEMPOTENT olmali: zaten genis kisitla kurulmus (Open() bir kez
// calismis) bir veritabanini IKINCI kez acmak hataya ya da veri
// kaybina yol acmamali.
func TestOpenEslemeKisitiniGenisletmeIkinciCagridaGuvenli(t *testing.T) {
	yol := filepath.Join(t.TempDir(), "iki-kez.db")

	s1, err := Open(yol)
	if err != nil {
		t.Fatalf("ilk Open: %v", err)
	}
	if _, err := s1.KuralEkle(Kural{Hedef: "marka", Esleme: "benzeri", Aksiyon: "block"}); err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}
	if err := s1.Close(); err != nil {
		t.Fatalf("s1.Close: %v", err)
	}

	s2, err := Open(yol)
	if err != nil {
		t.Fatalf("ikinci Open (goc idempotent olmali): %v", err)
	}
	defer s2.Close()

	kurallar, _ := s2.Kurallar()
	if len(kurallar) != 1 || kurallar[0].Hedef != "marka" {
		t.Errorf("ikinci acilista veri bozuldu: %+v", kurallar)
	}
}

// zaman_plani_id sutunlari: politika_kurallari, preset_atamalari,
// kategori_preset_girdileri -- eski (sutunsuz) bir veritabaninda Open()
// otomatik eklemeli, veri kaybetmemeli.
func TestOpenZamanPlaniIdSutunlariniEskiVeritabanindaEkler(t *testing.T) {
	yol := filepath.Join(t.TempDir(), "eski-zaman-plani.db")

	ham, err := sql.Open("sqlite", yol)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if _, err := ham.Exec(`
		CREATE TABLE politika_kurallari (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			hedef_tipi TEXT NOT NULL DEFAULT 'domain',
			hedef TEXT NOT NULL,
			aksiyon TEXT NOT NULL,
			kapsam_tipi TEXT NOT NULL DEFAULT 'global',
			kapsam TEXT NOT NULL DEFAULT '',
			oncelik INTEGER NOT NULL DEFAULT 0,
			olusturuldu DATETIME NOT NULL,
			olusturan TEXT NOT NULL DEFAULT '',
			esleme TEXT NOT NULL DEFAULT 'alt_alan_adlari'
		)`); err != nil {
		t.Fatalf("eski politika_kurallari olusturulamadi: %v", err)
	}
	if _, err := ham.Exec(`
		INSERT INTO politika_kurallari (id, hedef, aksiyon, olusturuldu)
		VALUES (1, 'eski.com', 'block', '2026-01-01 00:00:00.000')`); err != nil {
		t.Fatalf("eski satir eklenemedi: %v", err)
	}
	if err := ham.Close(); err != nil {
		t.Fatalf("ham baglanti kapatilamadi: %v", err)
	}

	s, err := Open(yol)
	if err != nil {
		t.Fatalf("Open (goc): %v", err)
	}
	defer s.Close()

	kurallar, err := s.Kurallar()
	if err != nil {
		t.Fatalf("Kurallar: %v", err)
	}
	if len(kurallar) != 1 || kurallar[0].Hedef != "eski.com" {
		t.Fatalf("eski veri korunmadi: %+v", kurallar)
	}
	if kurallar[0].ZamanPlaniID != nil {
		t.Errorf("eski satirin ZamanPlaniID'si nil olmaliydi: %+v", kurallar[0].ZamanPlaniID)
	}

	// Goc sonrasi yeni sutun gercekten YAZILABILIR olmali.
	planID, err := s.ZamanPlaniOlustur(ZamanPlani{
		Isim: "test", Tur: TurTekil,
		Araliklar: []ZamanAraligi{{Gunler: []string{"pzt"}, Baslangic: "12:00", Bitis: "13:00"}},
	})
	if err != nil {
		t.Fatalf("ZamanPlaniOlustur: %v", err)
	}
	if _, err := s.db.Exec(
		`UPDATE politika_kurallari SET zaman_plani_id = ? WHERE id = 1`, planID); err != nil {
		t.Fatalf("zaman_plani_id yazilamadi (sutun eklenmemis olabilir): %v", err)
	}
}

func TestOpenZamanPlaniIdSutunuIkinciCagridaGuvenli(t *testing.T) {
	yol := filepath.Join(t.TempDir(), "zaman-plani-iki-kez.db")

	s1, err := Open(yol)
	if err != nil {
		t.Fatalf("ilk Open: %v", err)
	}
	if err := s1.Close(); err != nil {
		t.Fatalf("s1.Close: %v", err)
	}

	s2, err := Open(yol)
	if err != nil {
		t.Fatalf("ikinci Open (goc idempotent olmali): %v", err)
	}
	defer s2.Close()
}

// kategori_domain.kaynak CHECK kisiti genisletmesi: 'katalog' tek
// degerin yerini kaynak-bazli degerler (katalog_adguard/katalog_v2fly/
// katalog_hagezi/katalog_metarules) aliyor, ESKI 'katalog' degeri de
// GECERLI kaliyor (var olan satirlar donusturulmuyor -- bkz.
// storage/kategori.go paket yorumu, "goc stratejisi").
func TestOpenKaynakKisitiniEskiVeritabanindaGenisletir(t *testing.T) {
	yol := filepath.Join(t.TempDir(), "eski-kaynak.db")

	ham, err := sql.Open("sqlite", yol)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if _, err := ham.Exec(`
		CREATE TABLE kategori_domain (
			domain    TEXT PRIMARY KEY,
			kategori  TEXT NOT NULL,
			servis_id TEXT NOT NULL DEFAULT '',
			kaynak    TEXT NOT NULL
			          CHECK(kaynak IN ('gomulu','katalog','elle')),
			oncelik   INTEGER NOT NULL,
			eklendi   DATETIME NOT NULL
		)`); err != nil {
		t.Fatalf("eski tablo olusturulamadi: %v", err)
	}
	if _, err := ham.Exec(`CREATE INDEX idx_kategori_domain_kategori ON kategori_domain(kategori)`); err != nil {
		t.Fatalf("eski indeks (kategori) olusturulamadi: %v", err)
	}
	if _, err := ham.Exec(`CREATE INDEX idx_kategori_domain_servis ON kategori_domain(servis_id)`); err != nil {
		t.Fatalf("eski indeks (servis) olusturulamadi: %v", err)
	}
	if _, err := ham.Exec(`
		INSERT INTO kategori_domain (domain, kategori, servis_id, kaynak, oncelik, eklendi)
		VALUES ('eski-katalog.com', 'sosyal_medya', 'ornek', 'katalog', 1, '2026-01-01 00:00:00.000')`); err != nil {
		t.Fatalf("eski satir eklenemedi: %v", err)
	}
	if err := ham.Close(); err != nil {
		t.Fatalf("ham baglanti kapatilamadi: %v", err)
	}

	// Paketin KENDI Open()'i ile ac -- goc otomatik calismali.
	s, err := Open(yol)
	if err != nil {
		t.Fatalf("Open (goc): %v", err)
	}
	defer s.Close()

	girdiler, _, err := s.KategoriGirdileri(0, 0)
	if err != nil {
		t.Fatalf("KategoriGirdileri: %v", err)
	}
	if len(girdiler) != 1 || girdiler[0].Domain != "eski-katalog.com" || girdiler[0].Kaynak != "katalog" {
		t.Errorf("eski 'katalog' satiri donusturulmemis/korunmamis: %+v", girdiler)
	}

	// Goc sonrasi YENI kaynak-bazli degerler artik kabul edilmeli.
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "yeni-adguard.com", Kategori: "oyun", ServisID: "ornek2"},
	}, KaynakKatalogAdGuard); err != nil {
		t.Errorf("goc sonrasi %q hala reddediliyor: %v", KaynakKatalogAdGuard, err)
	}
	for _, k := range []string{KaynakKatalogV2fly, KaynakKatalogHaGeZi, KaynakKatalogMetaRules} {
		if err := s.KategoriYaz([]KategoriGirdisi{
			{Domain: "yeni-" + k + ".com", Kategori: "oyun", ServisID: "ornek3"},
		}, k); err != nil {
			t.Errorf("goc sonrasi %q hala reddediliyor: %v", k, err)
		}
	}
}

// Goc IDEMPOTENT olmali: zaten genis kisitla kurulmus bir veritabanini
// IKINCI kez acmak hataya ya da veri kaybina yol acmamali.
func TestOpenKaynakKisitiniGenisletmeIkinciCagridaGuvenli(t *testing.T) {
	yol := filepath.Join(t.TempDir(), "kaynak-iki-kez.db")

	s1, err := Open(yol)
	if err != nil {
		t.Fatalf("ilk Open: %v", err)
	}
	if err := s1.KategoriYaz([]KategoriGirdisi{
		{Domain: "ornek.com", Kategori: "oyun", ServisID: "ornek"},
	}, KaynakKatalogHaGeZi); err != nil {
		t.Fatalf("KategoriYaz: %v", err)
	}
	if err := s1.Close(); err != nil {
		t.Fatalf("s1.Close: %v", err)
	}

	s2, err := Open(yol)
	if err != nil {
		t.Fatalf("ikinci Open (goc idempotent olmali): %v", err)
	}
	defer s2.Close()

	girdiler, _, _ := s2.KategoriGirdileri(0, 0)
	if len(girdiler) != 1 || girdiler[0].Domain != "ornek.com" {
		t.Errorf("ikinci acilista veri bozuldu: %+v", girdiler)
	}
}

func TestWriteBatchRoundTrip(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	now := time.Now().Truncate(time.Millisecond)

	in := Event{
		TS:        now,
		ClientIP:  "192.168.1.50",
		QName:     "instagram.com",
		QType:     "A",
		Rcode:     "NOERROR",
		Answers:   []string{"157.240.253.174", "157.240.253.175"},
		Decision:  "allow",
		LatencyMS: 42.5,
	}
	if _, err := s.WriteBatch([]Event{in}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	got, err := s.Query(QueryFilter{})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("%d kayit dondu, 1 bekleniyordu", len(got))
	}

	out := got[0]
	if out.QName != in.QName || out.ClientIP != in.ClientIP || out.Rcode != in.Rcode {
		t.Errorf("alanlar uyusmuyor: %+v", out)
	}
	if len(out.Answers) != 2 || out.Answers[0] != in.Answers[0] {
		t.Errorf("answers = %v, beklenen %v", out.Answers, in.Answers)
	}
	if out.LatencyMS != in.LatencyMS {
		t.Errorf("latency = %v, beklenen %v", out.LatencyMS, in.LatencyMS)
	}
	// Zaman UTC olarak yazilip yerel saate cevrilerek okunuyor; milisaniye
	// hassasiyetinde ayni ani gostermeli.
	if d := out.TS.Sub(now); d > time.Millisecond || d < -time.Millisecond {
		t.Errorf("ts sapmasi %v (yazilan %v, okunan %v)", d, now, out.TS)
	}
}

func TestWriteBatchEmptyIsNoop(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.WriteBatch(nil); err != nil {
		t.Fatalf("bos batch hata verdi: %v", err)
	}
}

func TestQueryFilters(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	base := time.Now().Add(-time.Hour)

	events := []Event{
		{TS: base, ClientIP: "192.168.1.50", QName: "ads.tiktok.com", QType: "A", Rcode: "NXDOMAIN", Decision: "block", RuleID: "bypass"},
		{TS: base.Add(time.Minute), ClientIP: "192.168.1.50", QName: "instagram.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
		{TS: base.Add(2 * time.Minute), ClientIP: "192.168.1.10", QName: "github.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
	}
	if _, err := s.WriteBatch(events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	cases := []struct {
		name   string
		filter QueryFilter
		want   int
	}{
		{"filtresiz", QueryFilter{}, 3},
		{"istemciye gore", QueryFilter{ClientIP: "192.168.1.50"}, 2},
		{"karara gore", QueryFilter{Decision: "block"}, 1},
		{"alan adi aramasi", QueryFilter{QNameLike: "tiktok"}, 1},
		{"zaman araligi", QueryFilter{Since: base.Add(90 * time.Second)}, 1},
		{"limit", QueryFilter{Limit: 2}, 2},
		{"offset", QueryFilter{Limit: 10, Offset: 2}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.Query(tc.filter)
			if err != nil {
				t.Fatalf("Query: %v", err)
			}
			if len(got) != tc.want {
				t.Errorf("%d kayit dondu, %d bekleniyordu", len(got), tc.want)
			}
		})
	}

	// En yeni kayit basta olmali.
	got, err := s.Query(QueryFilter{})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if got[0].QName != "github.com" {
		t.Errorf("siralama yanlis, ilk kayit %q", got[0].QName)
	}
}

func TestStatsAndDevices(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	now := time.Now()

	events := []Event{
		{TS: now.Add(-30 * time.Minute), ClientIP: "192.168.1.50", QName: "a.com", Decision: "allow"},
		{TS: now.Add(-20 * time.Minute), ClientIP: "192.168.1.50", QName: "b.com", Decision: "block"},
		{TS: now.Add(-10 * time.Minute), ClientIP: "192.168.1.50", QName: "dns.google", Decision: "allow", Category: "sifreli_dns"},
		{TS: now.Add(-5 * time.Minute), ClientIP: "192.168.1.10", QName: "c.com", Decision: "allow"},
		// Pencerenin disinda kalmali.
		{TS: now.Add(-48 * time.Hour), ClientIP: "192.168.1.99", QName: "eski.com", Decision: "allow"},
	}
	if _, err := s.WriteBatch(events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	st, err := s.Stats(StatsFilter{Since: now.Add(-24 * time.Hour)})
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if st.Total != 4 {
		t.Errorf("Total = %d, 4 bekleniyordu", st.Total)
	}
	if st.Blocked != 1 {
		t.Errorf("Blocked = %d, 1 bekleniyordu", st.Blocked)
	}
	// dns.google (category=sifreli_dns) kural OLMADAN (decision=allow)
	// bile Bypass'a sayilmali -- asil amac tam bu: henuz engellenmemis
	// ama IZLENEBILEN bir sifreli-DNS denemesini gormek.
	if st.Bypass != 1 {
		t.Errorf("Bypass = %d, 1 bekleniyordu", st.Bypass)
	}
	if st.Devices != 2 {
		t.Errorf("Devices = %d, 2 bekleniyordu", st.Devices)
	}
	// 24 saatlik pencere saatlik kovaya bolunur; bos saatler de listede
	// kalmali, aksi halde grafikte zaman ekseni sikisir.
	if len(st.Buckets) < 24 {
		t.Errorf("24 saatlik pencerede en az 24 kova bekleniyordu, gelen %d", len(st.Buckets))
	}
	var bosVar bool
	for _, b := range st.Buckets {
		if b.Count == 0 {
			bosVar = true
			break
		}
	}
	if !bosVar {
		t.Error("bos kovalar listeden dusurulmus; sifir degerli kova kalmali")
	}
	if st.Bucket != "1h0m0s" {
		t.Errorf("24 saatlik pencerede kova 1h olmali, gelen %q", st.Bucket)
	}

	// Aktif cihaz penceredeki cihaz sayisindan farkli olmali: en son sorgu
	// 5 dakika once atildi, esik de 5 dakika -- sinirda kalmasin diye yalnizca
	// "gorulen"den kucuk ya da esit oldugunu dogruluyoruz.
	if st.Active > st.Devices {
		t.Errorf("aktif cihaz (%d) gorulen cihazdan (%d) fazla olamaz", st.Active, st.Devices)
	}
	if len(st.TopDomains) != 4 {
		t.Errorf("TopDomains = %d, 4 bekleniyordu", len(st.TopDomains))
	}

	devs, err := s.Devices(DeviceFilter{Since: now.Add(-24 * time.Hour)})
	if err != nil {
		t.Fatalf("Devices: %v", err)
	}
	if len(devs) != 2 {
		t.Fatalf("%d cihaz dondu, 2 bekleniyordu", len(devs))
	}
	if devs[0].ClientIP != "192.168.1.50" || devs[0].Queries != 3 {
		t.Errorf("en aktif cihaz yanlis: %+v", devs[0])
	}
}

func TestWithPragmas(t *testing.T) {
	cases := map[string]string{
		"querylog.db":            "querylog.db?_pragma=",
		"C:\\veri\\querylog.db":  "C:\\veri\\querylog.db?_pragma=",
		"querylog.db?_txlock=im": "querylog.db?_txlock=im&_pragma=",
	}
	for in, wantPrefix := range cases {
		got := withPragmas(in)
		if len(got) < len(wantPrefix) || got[:len(wantPrefix)] != wantPrefix {
			t.Errorf("withPragmas(%q) = %q, %q ile baslamaliydi", in, got, wantPrefix)
		}
	}
}

func TestStatsAktifCihazVeCihazFiltresi(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	now := time.Now()

	events := []Event{
		// Su an konusan cihaz: aktif sayilmali.
		{TS: now.Add(-30 * time.Second), ClientIP: "192.168.1.50", QName: "a.com", Decision: "allow"},
		{TS: now.Add(-1 * time.Minute), ClientIP: "192.168.1.50", QName: "b.com", Decision: "allow"},
		// Iki saat once ayrilmis cihaz: penceredeki listede kalmali ama
		// AKTIF sayilmamali. Onceki surumdeki hata tam olarak buydu.
		{TS: now.Add(-2 * time.Hour), ClientIP: "192.168.1.99", QName: "eski.com", Decision: "allow"},
	}
	if _, err := s.WriteBatch(events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	st, err := s.Stats(StatsFilter{Since: now.Add(-24 * time.Hour)})
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if st.Devices != 2 {
		t.Errorf("gorulen cihaz = %d, 2 bekleniyordu", st.Devices)
	}
	if st.Active != 1 {
		t.Errorf("aktif cihaz = %d, 1 bekleniyordu (2 saat once ayrilan aktif sayilmamali)", st.Active)
	}

	// Cihaz filtresi: yalnizca o istemcinin kayitlari sayilmali.
	tek, err := s.Stats(StatsFilter{Since: now.Add(-24 * time.Hour), ClientIP: "192.168.1.50"})
	if err != nil {
		t.Fatalf("Stats(filtreli): %v", err)
	}
	if tek.Total != 2 {
		t.Errorf("filtreli toplam = %d, 2 bekleniyordu", tek.Total)
	}
	if tek.Devices != 1 {
		t.Errorf("filtreli cihaz = %d, 1 bekleniyordu", tek.Devices)
	}

	// Zaman serisi de filtreye uymali.
	var toplam int64
	for _, b := range tek.Buckets {
		toplam += b.Count
	}
	if toplam != 2 {
		t.Errorf("filtreli kovalarin toplami = %d, 2 bekleniyordu", toplam)
	}
}

func TestBucketForPencereyeGoreSecer(t *testing.T) {
	cases := []struct {
		pencere time.Duration
		istenen time.Duration
	}{
		{time.Hour, 5 * time.Minute},
		{6 * time.Hour, 15 * time.Minute},
		{24 * time.Hour, time.Hour},
		{7 * 24 * time.Hour, 6 * time.Hour},
	}
	for _, c := range cases {
		if got := bucketFor(c.pencere); got != c.istenen {
			t.Errorf("bucketFor(%v) = %v, %v bekleniyordu", c.pencere, got, c.istenen)
		}
	}
}

// O8 NOT (Gorev 6b): eski surumde "tek bozuk kayit tum batch'i goturmesin"
// testi SQLite transaction/tetikleyici semantigine dayaniyordu. dns_queries
// artik OpenObserve'de; Ingest tum-ya-da-hic HTTP cagrisi, satir satir
// kurtarma yok. O davranis artik gecerli degil; kismi basarisizlik senaryosu
// storage/openobserve_test.go:TestIngestKismiBasarisizligiHataSayar'da,
// tam servis kesintisi de asagidaki TestWriteBatchServisKapaliykenKuyrugaYazar'da
// kapsaniyor.

func TestWriteBatchSaglamBatchiToplcaYazar(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	simdi := time.Now()
	events := []Event{
		{TS: simdi, ClientIP: "10.0.0.1", QName: "a.example.com", QType: "A", Rcode: "NOERROR"},
		{TS: simdi, ClientIP: "10.0.0.2", QName: "b.example.com", QType: "A", Rcode: "NOERROR"},
	}
	yazilan, err := s.WriteBatch(events)
	if err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	if yazilan != 2 {
		t.Errorf("yazilan %d, 2 olmaliydi", yazilan)
	}
}

// D10: auth.db foreign_keys'i aciyordu ama querylog.db acmiyordu. Bugun
// semada FK yok, ama M4/M5'te profil ve kural tablolari FK ile gelirse
// kisitlar SESSIZCE uygulanmaz ve yetim satirlar olusur.
func TestQuerylogVeritabaniForeignKeysAcik(t *testing.T) {
	s := newTestStore(t)
	var acik int
	if err := s.DB().QueryRow("PRAGMA foreign_keys").Scan(&acik); err != nil {
		t.Fatalf("pragma okunamadi: %v", err)
	}
	if acik != 1 {
		t.Error("foreign_keys kapali")
	}
}

// K8 + Gorev 6b: saklama suresi artik OpenObserve'e devrediliyor. Gercek
// silme ERTELENMIS (AraligiSil, dosyalar en erken 1 saat sonra gider), bu
// yuzden EskiKayitlariSil ARTIK BEKLEMIYOR -- isi baslatip donuyor. Donen
// sayi artik gercek silinen kayit sayisi DEGIL (bkz. store.go yorumu).
func TestEskiKayitlariSilIsiBaslatirVeBeklemez(t *testing.T) {
	s, sunucu := newTestStoreObserve(t)

	silinen, err := s.EskiKayitlariSil(30 * 24 * time.Hour)
	if err != nil {
		t.Fatalf("EskiKayitlariSil: %v", err)
	}
	if silinen != 0 {
		t.Errorf("silinen = %d, artik 0 donmeli (silme ertelenmis)", silinen)
	}

	istekler := sunucu.SilmeIstekleriKopyasi()
	if len(istekler) != 1 {
		t.Fatalf("1 silme istegi bekleniyordu, gelen: %d", len(istekler))
	}
	if istekler[0].Stream != "dns_queries" {
		t.Errorf("stream = %q", istekler[0].Stream)
	}
	// Sinir yaklasik simdi-30gun olmali (saat basina yuvarlanmis, bkz.
	// SaatBasinaYuvarla).
	beklenenSinir := time.Now().Add(-30 * 24 * time.Hour)
	fark := time.UnixMicro(istekler[0].End).Sub(beklenenSinir)
	if fark < -time.Hour || fark > time.Hour {
		t.Errorf("silme siniri %v civarinda bekleniyordu, gelen %v (fark %v)",
			beklenenSinir, time.UnixMicro(istekler[0].End), fark)
	}
}

// Denetim kaydi kurcalanma kaniti -- saklama temizligi ONA DOKUNMAMALI.
// Bu muafiyet BILINCLI: EskiKayitlariSil sadece s.stream'i (dns_queries)
// siliyor, denetim stream'i (s.denetimStream) hic gecmiyor. Bu test o
// bilinc kararini kilitliyor -- ileride biri "hepsini temizle" diye
// denetimStream'i de silme kapsamina eklerse burada kirilir.
func TestEskiKayitlariSilDenetimStreamineDokunmaz(t *testing.T) {
	s, sunucu := newTestStoreObserve(t)

	if _, err := s.EskiKayitlariSil(30 * 24 * time.Hour); err != nil {
		t.Fatalf("EskiKayitlariSil: %v", err)
	}

	for _, istek := range sunucu.SilmeIstekleriKopyasi() {
		if istek.Stream == "audit" {
			t.Errorf("saklama temizligi denetim stream'ine silme istegi gonderdi: %+v", istek)
		}
	}
}

func TestEskiKayitlariSilSaklamaKapaliysaIstekAtmaz(t *testing.T) {
	s, sunucu := newTestStoreObserve(t)
	if _, err := s.EskiKayitlariSil(0); err != nil {
		t.Fatalf("sakla=0 hata verdi: %v", err)
	}
	if len(sunucu.SilmeIstekleriKopyasi()) != 0 {
		t.Error("sakla=0 iken istek atilmamali")
	}
}

// Gorev 6b: "Beni sil" artik fiziksel silme degil GORUNURLUKTEN KALDIRMA.
// dns_queries OpenObserve'de ve orada silme ERTELENMIS; kullanici bunu
// bekleyemez. CihazGecmisiniSil cihazi gizleme listesine ekler, Query onu
// ANINDA disliyor -- veri fiziksel olarak orada duruyor.
func TestCihazGecmisiniSilGizlerSilmez(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	simdi := time.Now()
	if _, err := s.WriteBatch([]Event{
		{TS: simdi, ClientIP: "10.0.0.1", QName: "a.example.com", QType: "A", Rcode: "NOERROR"},
		{TS: simdi, ClientIP: "10.0.0.1", QName: "b.example.com", QType: "A", Rcode: "NOERROR"},
		{TS: simdi, ClientIP: "10.0.0.2", QName: "c.example.com", QType: "A", Rcode: "NOERROR"},
	}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	silinen, err := s.CihazGecmisiniSil("10.0.0.1")
	if err != nil {
		t.Fatalf("CihazGecmisiniSil: %v", err)
	}
	if silinen != 0 {
		t.Errorf("silinen = %d, artik 0 donmeli (fiziksel silme yok)", silinen)
	}

	kalan, err := s.Query(QueryFilter{Limit: 10})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(kalan) != 1 || kalan[0].ClientIP != "10.0.0.2" {
		t.Errorf("gizlenen cihaz hala gorunuyor: %+v", kalan)
	}

	liste, err := s.GizlenenCihazlar()
	if err != nil {
		t.Fatalf("GizlenenCihazlar: %v", err)
	}
	if len(liste) != 1 || liste[0] != "10.0.0.1" {
		t.Errorf("gizleme listesi yanlis: %v", liste)
	}
}

// D3: LIKE kalibinda % ve _ kacislanmiyordu; kullanici "%" arayinca her
// seyi buluyordu ve bastaki % indeksi kullanilamaz kiliyordu.
func TestQNameAramasiJokerKarakterleriKacisliyor(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	simdi := time.Now()
	if _, err := s.WriteBatch([]Event{
		{TS: simdi, ClientIP: "10.0.0.1", QName: "normal.example.com", QType: "A", Rcode: "NOERROR"},
		{TS: simdi, ClientIP: "10.0.0.1", QName: "yuzde%isaretli.com", QType: "A", Rcode: "NOERROR"},
	}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	// "%" aramasi joker olarak degil, DUZ METIN olarak islenmeli.
	bulunan, err := s.Query(QueryFilter{QNameLike: "%", Limit: 10})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(bulunan) != 1 || bulunan[0].QName != "yuzde%isaretli.com" {
		t.Errorf("%% duz metin olarak aranmali, bulunan: %+v", bulunan)
	}
}

// Y8: rol ayrimi yalnizca YAZMA islemlerindeydi; izleyici tum cihazlarin
// gecmisini okuyabiliyordu. Bir gozetim sisteminde asil hassas yetki
// okumadir. OnlyIPs, sunucu tarafinda zorlanan bir kapsam kisiti.
func TestOnlyIPsKapsamKisiti(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	simdi := time.Now()
	if _, err := s.WriteBatch([]Event{
		{TS: simdi, ClientIP: "10.0.0.1", QName: "a.example.com", QType: "A", Rcode: "NOERROR"},
		{TS: simdi, ClientIP: "10.0.0.2", QName: "b.example.com", QType: "A", Rcode: "NOERROR"},
		{TS: simdi, ClientIP: "10.0.0.3", QName: "c.example.com", QType: "A", Rcode: "NOERROR"},
	}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	// Bos liste = kisit yok (mevcut davranis korunur).
	hepsi, err := s.Query(QueryFilter{Limit: 10})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(hepsi) != 3 {
		t.Fatalf("kisitsiz sorgu %d kayit dondu, 3 olmaliydi", len(hepsi))
	}

	// Kapsam verilince yalnizca o cihazlar gorunmeli.
	kisitli, err := s.Query(QueryFilter{OnlyIPs: []string{"10.0.0.1", "10.0.0.3"}, Limit: 10})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(kisitli) != 2 {
		t.Fatalf("kapsamli sorgu %d kayit dondu, 2 olmaliydi", len(kisitli))
	}
	for _, k := range kisitli {
		if k.ClientIP == "10.0.0.2" {
			t.Error("kapsam disindaki cihaz gorundu")
		}
	}

	// Kapsam, ClientIP filtresiyle birlikte de gecerli olmali: kullanici
	// kapsam disindaki bir cihazi elle isteyemez.
	kacak, err := s.Query(QueryFilter{ClientIP: "10.0.0.2", OnlyIPs: []string{"10.0.0.1"}, Limit: 10})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(kacak) != 0 {
		t.Errorf("kapsam disi cihaz elle istenince %d kayit dondu, 0 olmaliydi", len(kacak))
	}

	// Cihaz listesi de kapsamli olmali.
	cihazlar, err := s.Devices(DeviceFilter{OnlyIPs: []string{"10.0.0.1"}})
	if err != nil {
		t.Fatalf("Devices: %v", err)
	}
	if len(cihazlar) != 1 || cihazlar[0].ClientIP != "10.0.0.1" {
		t.Errorf("cihaz listesi kapsam disina cikti: %+v", cihazlar)
	}
}

// Referans metinleri artik Go sabitlerinden geliyor, veritabanindan degil.
// Bu testte iki sey dogrulaniyor: (1) bilinen birkac aciklama dogru
// icerikte, (2) Reference() her cagrida taze bir kopya donuyor -- cagiran
// donen haritayi degistirirse sabitler ya da sonraki cagrilar bozulmamali.
func TestReferenceStatikVeriDonerVeKopyadir(t *testing.T) {
	s := newTestStore(t)

	ref, err := s.Reference()
	if err != nil {
		t.Fatalf("Reference: %v", err)
	}
	if got := ref.QType["A"]; !strings.Contains(got, "IPv4") {
		t.Errorf("QType[A] = %q, IPv4 icermeli", got)
	}
	if got := ref.QType["HTTPS"]; !strings.Contains(got, "65") {
		t.Errorf("QType[HTTPS] = %q, tip numarasini icermeli", got)
	}
	if got := ref.Rcode["NXDOMAIN"]; !strings.Contains(got, "boyle bir alan adi yok") {
		t.Errorf("Rcode[NXDOMAIN] = %q", got)
	}
	if got := ref.Rcode["SERVFAIL"]; !strings.Contains(got, "Kod 2") {
		t.Errorf("Rcode[SERVFAIL] = %q", got)
	}

	// Donen harita kopya olmali: uzerinde yapilan degisiklik sabitleri
	// ya da bir sonraki cagriyi etkilememeli.
	ref.QType["A"] = "bozuldu"
	ref.Rcode["NXDOMAIN"] = "bozuldu"

	ref2, err := s.Reference()
	if err != nil {
		t.Fatalf("Reference (2. cagri): %v", err)
	}
	if ref2.QType["A"] == "bozuldu" {
		t.Error("Reference() kopya donmuyor: ilk cagrinin mutasyonu ikinciyi etkiledi")
	}
	if ref2.Rcode["NXDOMAIN"] == "bozuldu" {
		t.Error("Reference() kopya donmuyor: ilk cagrinin mutasyonu ikinciyi etkiledi")
	}

	// Veri artik STATIK: veritabani baglantisi kapatilsa bile calismali.
	// Eski uygulama burada "sql: database is closed" hatasi verirdi.
	s.Close()
	if _, err := s.Reference(); err != nil {
		t.Errorf("Reference() DB kapaliyken de calismali (statik veri), hata: %v", err)
	}
}

// Gorev 6b adim 1: Event <-> OpenObserve kaydi donusumu.
func TestEventOlarakVeGeriDonusum(t *testing.T) {
	e := Event{
		TS: time.Unix(1787213801, 0).UTC(), ClientIP: "10.0.0.1",
		QName: "ornek.com", BaseDomain: "ornek.com", QType: "A",
		Rcode: "NOERROR", Answers: []string{"1.2.3.4", "5.6.7.8"},
		Decision: "allow", LatencyMS: 12.5,
	}
	m := eventKayda(e)
	if m["_timestamp"] != e.TS.UnixMicro() {
		t.Errorf("_timestamp = %v", m["_timestamp"])
	}
	if m["answers"] != "1.2.3.4,5.6.7.8" {
		t.Errorf("answers = %v", m["answers"])
	}

	geri := kayitEvent(m)
	if !geri.TS.Equal(e.TS) || geri.ClientIP != e.ClientIP {
		t.Errorf("geri donusum bozuk: %+v", geri)
	}
	if len(geri.Answers) != 2 || geri.Answers[0] != "1.2.3.4" {
		t.Errorf("answers geri donusumu: %+v", geri.Answers)
	}
	if geri.LatencyMS != 12.5 {
		t.Errorf("latency = %v", geri.LatencyMS)
	}
}

// WriteBatch basarisiz olursa kayitlar KUYRUGA yazilmali, kaybolmamali.
// Donen hata errors.Is(err, ErrKuyruklandi) ile ayirt edilebilmeli --
// cagiran (querylog/sink.go) bunu "kayit kayboldu" DEGIL "ertelendi" olarak
// saymali.
func TestWriteBatchServisKapaliykenKuyrugaYazar(t *testing.T) {
	dizin := t.TempDir()
	// Ulasilamayan adres: baglanti reddi (kesin hata).
	o := YeniObserveIstemci("http://127.0.0.1:1", "default", "u", "p")
	kuyruk, _ := YeniKuyruk(filepath.Join(dizin, "spool"), 1<<20)
	s := testStore(o, kuyruk, "dns_queries", "")

	yazilan, err := s.WriteBatch([]Event{
		{TS: time.Now(), ClientIP: "10.0.0.1", QName: "a.com"},
	})
	if err == nil {
		t.Error("servis kapaliyken hata bekleniyordu")
	}
	if !errors.Is(err, ErrKuyruklandi) {
		t.Errorf("ErrKuyruklandi bekleniyordu, gelen: %v", err)
	}
	if yazilan != 0 {
		t.Errorf("yazilan = %d", yazilan)
	}

	d, _ := kuyruk.Dosyalar()
	if len(d) != 1 {
		t.Fatalf("kayit kuyruga yazilmadi: %d dosya", len(d))
	}
}

// Onceden kuyruk nil'ken (hic kurulmamis) WriteBatch, hicbir yere
// yazilmamis kayitlar icin de "kuyruga alindi" diyordu -- yaniltici. Kuyruk
// gercekten yoksa mesaj bunu ACIKCA soylemeli ve ErrKuyruklandi ile
// ISARETLENMEMELI (cagiran bunu "kayip degil" sanmamali).
func TestWriteBatchKuyrukYokIseDurustHataVerir(t *testing.T) {
	// Ulasilamayan adres, kuyruk YOK.
	o := YeniObserveIstemci("http://127.0.0.1:1", "default", "u", "p")
	s := testStore(o, nil, "dns_queries", "")

	yazilan, err := s.WriteBatch([]Event{
		{TS: time.Now(), ClientIP: "10.0.0.1", QName: "a.com"},
	})
	if err == nil {
		t.Fatal("servis kapali ve kuyruk yokken hata bekleniyordu")
	}
	if errors.Is(err, ErrKuyruklandi) {
		t.Errorf("kuyruk yokken ErrKuyruklandi DONMEMELI (kayitlar gercekten kayboldu): %v", err)
	}
	if strings.Contains(err.Error(), "kuyruga alindi") {
		t.Errorf("mesaj hala 'kuyruga alindi' diyor ama hicbir yere yazilmadi: %v", err)
	}
	if yazilan != 0 {
		t.Errorf("yazilan = %d", yazilan)
	}
}

// Store.o2 hic baglanmadan (OpenObserveBagla cagrilmadan) log metotlari
// cagrilirsa acik bir hata donmeli -- sessizce bos sonuc DONMEMELI, aksi
// halde "baglanti yok" ile "veri yok" ayirt edilemez.
func TestLogMetotlariO2YokIseHataDoner(t *testing.T) {
	s := newTestStore(t) // OpenObserveBagla cagrilmadi

	if _, err := s.WriteBatch([]Event{{TS: time.Now(), ClientIP: "10.0.0.1", QName: "a.com"}}); !errors.Is(err, ErrObserveYok) {
		t.Errorf("WriteBatch: ErrObserveYok bekleniyordu, gelen: %v", err)
	}
	if _, err := s.Query(QueryFilter{}); !errors.Is(err, ErrObserveYok) {
		t.Errorf("Query: ErrObserveYok bekleniyordu, gelen: %v", err)
	}
	if _, err := s.Stats(StatsFilter{}); !errors.Is(err, ErrObserveYok) {
		t.Errorf("Stats: ErrObserveYok bekleniyordu, gelen: %v", err)
	}
	if _, err := s.Devices(DeviceFilter{}); !errors.Is(err, ErrObserveYok) {
		t.Errorf("Devices: ErrObserveYok bekleniyordu, gelen: %v", err)
	}
	if _, err := s.EskiKayitlariSil(24 * time.Hour); !errors.Is(err, ErrObserveYok) {
		t.Errorf("EskiKayitlariSil: ErrObserveYok bekleniyordu, gelen: %v", err)
	}
}

// Devices MELEZ: sayim OpenObserve'den, isim SQLite'taki device_names'ten,
// birlestirme Go'da. Isim dns_queries'e hic yazilmiyor (bkz. eventKayda).
func TestDevicesIsimBirlestirir(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	simdi := time.Now()
	if _, err := s.WriteBatch([]Event{
		{TS: simdi, ClientIP: "10.0.0.1", QName: "a.example.com", QType: "A", Rcode: "NOERROR"},
		{TS: simdi, ClientIP: "10.0.0.1", QName: "b.example.com", QType: "A", Rcode: "NOERROR"},
	}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	if err := s.SetDeviceName("10.0.0.1", "telefon"); err != nil {
		t.Fatalf("SetDeviceName: %v", err)
	}

	devs, err := s.Devices(DeviceFilter{})
	if err != nil {
		t.Fatalf("Devices: %v", err)
	}
	if len(devs) != 1 {
		t.Fatalf("%d cihaz dondu, 1 bekleniyordu", len(devs))
	}
	if devs[0].ClientName != "telefon" {
		t.Errorf("isim birlestirilmemis: %+v", devs[0])
	}
	if devs[0].Queries != 2 {
		t.Errorf("sayim = %d, 2 bekleniyordu", devs[0].Queries)
	}
}

// Gorev 6b duzeltmesi: Query'nin gizlemeyi uyguladigi zaten test ediliyordu
// (TestCihazGecmisiniSilGizlerSilmez) ama Stats ve Devices'inki DEGILDI --
// store.go:605/465'teki "f.GizliIPs = gizli" satirlarindan biri
// dusurulseydi hicbir test kirmazdi. Bu test tam olarak o senaryoyu kilitler.
func TestGizlemeStatsVeDevicesDenDeDisliyor(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	now := time.Now()
	if _, err := s.WriteBatch([]Event{
		{TS: now.Add(-2 * time.Minute), ClientIP: "10.0.0.1", QName: "gizli-cihaz.example", Decision: "allow"},
		{TS: now.Add(-1 * time.Minute), ClientIP: "10.0.0.2", QName: "acik-cihaz.example", Decision: "allow"},
	}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	if err := s.CihaziGizle("10.0.0.1"); err != nil {
		t.Fatalf("CihaziGizle: %v", err)
	}

	st, err := s.Stats(StatsFilter{Since: now.Add(-time.Hour)})
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if st.Total != 1 {
		t.Errorf("Total = %d, 1 bekleniyordu (gizli cihazin kaydi sayilmamali)", st.Total)
	}
	if st.Devices != 1 {
		t.Errorf("Devices sayaci = %d, 1 bekleniyordu", st.Devices)
	}
	for _, d := range st.TopDomains {
		if d.Domain == "gizli-cihaz.example" {
			t.Errorf("gizli cihazin alan adi TopDomains'te gorunuyor: %+v", st.TopDomains)
		}
	}
	var kovaToplami int64
	for _, b := range st.Buckets {
		kovaToplami += b.Count
	}
	if kovaToplami != 1 {
		t.Errorf("kova toplami = %d, 1 bekleniyordu (gizli cihazin kaydi histogramda gorunmemeli)", kovaToplami)
	}

	devs, err := s.Devices(DeviceFilter{Since: now.Add(-time.Hour)})
	if err != nil {
		t.Fatalf("Devices: %v", err)
	}
	if len(devs) != 1 || devs[0].ClientIP != "10.0.0.2" {
		t.Errorf("Devices listesi gizli cihazi dislamiyor: %+v", devs)
	}
}

func TestOpenCreatesDilim4Tables(t *testing.T) {
	s := newTestStore(t)

	tablolar := []string{
		"cihaz_gruplari", "kategori_presetleri",
		"kategori_preset_girdileri", "preset_atamalari",
	}
	for _, ad := range tablolar {
		var isim string
		err := s.DB().QueryRow(
			"SELECT name FROM sqlite_master WHERE type='table' AND name=?", ad,
		).Scan(&isim)
		if err != nil {
			t.Errorf("tablo yok: %s (%v)", ad, err)
		}
	}
}

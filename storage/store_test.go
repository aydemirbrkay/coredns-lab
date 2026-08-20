package storage

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestOpenCreatesSchemaAndEnablesWAL(t *testing.T) {
	s := newTestStore(t)

	var mode string
	if err := s.DB().QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatalf("journal_mode okunamadi: %v", err)
	}
	if mode != "wal" {
		t.Errorf("journal_mode = %q, beklenen wal", mode)
	}

	for _, table := range []string{"dns_queries", "sni_events"} {
		var n int
		q := "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?"
		if err := s.DB().QueryRow(q, table).Scan(&n); err != nil {
			t.Fatalf("sqlite_master: %v", err)
		}
		if n != 1 {
			t.Errorf("%s tablosu olusmamis", table)
		}
	}
}

func TestWriteBatchRoundTrip(t *testing.T) {
	s := newTestStore(t)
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
	s := newTestStore(t)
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
	s := newTestStore(t)
	now := time.Now()

	events := []Event{
		{TS: now.Add(-30 * time.Minute), ClientIP: "192.168.1.50", QName: "a.com", Decision: "allow"},
		{TS: now.Add(-20 * time.Minute), ClientIP: "192.168.1.50", QName: "b.com", Decision: "block"},
		{TS: now.Add(-10 * time.Minute), ClientIP: "192.168.1.50", QName: "dns.google", Decision: "block", RuleID: "bypass"},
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
	if st.Blocked != 2 {
		t.Errorf("Blocked = %d, 2 bekleniyordu", st.Blocked)
	}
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
	s := newTestStore(t)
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

// O8: toplu yazim hata alinca defer tx.Rollback() tum batch'i geri aliyordu
// ve sink 256 kaydin hepsini kayip sayiyordu. Kalici bir sebep (sema
// uyusmazligi, disk dolu) varsa akis hic kendini toparlamiyordu. Artik
// toplu yazim basarisiz olursa kayitlar tek tek yaziliyor.
func TestWriteBatchTekHataliKayitYuzundenHepsiniKaybetmez(t *testing.T) {
	s := newTestStore(t)

	// Tek bir kaydi reddeden tetikleyici: gercek hayattaki bozuk kaydin
	// yerine gecer.
	if _, err := s.DB().Exec(`
		CREATE TRIGGER test_reddet BEFORE INSERT ON dns_queries
		WHEN NEW.qname = 'reddet.example.com'
		BEGIN SELECT RAISE(ABORT, 'test amacli red'); END;`); err != nil {
		t.Fatalf("tetikleyici: %v", err)
	}

	simdi := time.Now()
	events := []Event{
		{TS: simdi, ClientIP: "10.0.0.1", QName: "iyi1.example.com", QType: "A", Rcode: "NOERROR"},
		{TS: simdi, ClientIP: "10.0.0.2", QName: "reddet.example.com", QType: "A", Rcode: "NOERROR"},
		{TS: simdi, ClientIP: "10.0.0.3", QName: "iyi2.example.com", QType: "A", Rcode: "NOERROR"},
	}

	yazilan, err := s.WriteBatch(events)
	if err == nil {
		t.Error("hatali kayit icin hata beklenirdi")
	}
	if yazilan != 2 {
		t.Errorf("2 saglam kayit yazilmaliydi, yazilan: %d", yazilan)
	}

	kayitlar, err := s.Query(QueryFilter{Limit: 10})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(kayitlar) != 2 {
		t.Errorf("veritabaninda %d kayit var, 2 olmaliydi", len(kayitlar))
	}
}

func TestWriteBatchSaglamBatchiToplcaYazar(t *testing.T) {
	s := newTestStore(t)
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

// K8: saklama suresi, otomatik temizlik ve silme yolu HIC yoktu. Veri
// suresiz birikiyordu (~2.7 GB/yil) ve biri "beni sil" dediginde
// yapilabilecek teknik bir sey yoktu.
func TestEskiKayitlariSil(t *testing.T) {
	s := newTestStore(t)
	simdi := time.Now()

	events := []Event{
		{TS: simdi.Add(-40 * 24 * time.Hour), ClientIP: "10.0.0.1", QName: "eski.example.com", QType: "A", Rcode: "NOERROR"},
		{TS: simdi.Add(-31 * 24 * time.Hour), ClientIP: "10.0.0.1", QName: "sinirda.example.com", QType: "A", Rcode: "NOERROR"},
		{TS: simdi.Add(-2 * time.Hour), ClientIP: "10.0.0.2", QName: "yeni.example.com", QType: "A", Rcode: "NOERROR"},
	}
	if _, err := s.WriteBatch(events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	silinen, err := s.EskiKayitlariSil(30 * 24 * time.Hour)
	if err != nil {
		t.Fatalf("EskiKayitlariSil: %v", err)
	}
	if silinen != 2 {
		t.Errorf("%d kayit silindi, 2 olmaliydi", silinen)
	}

	kalan, err := s.Query(QueryFilter{Limit: 10})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(kalan) != 1 || kalan[0].QName != "yeni.example.com" {
		t.Errorf("beklenmeyen kalan kayitlar: %+v", kalan)
	}
}

func TestCihazGecmisiniSil(t *testing.T) {
	s := newTestStore(t)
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
	if silinen != 2 {
		t.Errorf("%d kayit silindi, 2 olmaliydi", silinen)
	}

	kalan, err := s.Query(QueryFilter{Limit: 10})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(kalan) != 1 || kalan[0].ClientIP != "10.0.0.2" {
		t.Errorf("yanlis kayitlar silinmis: %+v", kalan)
	}
}

// D3: LIKE kalibinda % ve _ kacislanmiyordu; kullanici "%" arayinca her
// seyi buluyordu ve bastaki % indeksi kullanilamaz kiliyordu.
func TestQNameAramasiJokerKarakterleriKacisliyor(t *testing.T) {
	s := newTestStore(t)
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
	s := newTestStore(t)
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

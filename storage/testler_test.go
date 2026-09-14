package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/storage/observetest"
)

// --------------------------------------------------------------------
// baglanti_test.go
// --------------------------------------------------------------------

// OpenObserveBagla, o2/kuyruk/stream alanlarini yaziyor; panel ise
// KuyrukDurumu ile ayni alanlari HTTP goroutine'inden okuyor.
//
// Tetiklenme senaryosu: acilista state.Init basarisiz olur (dosya kilitli,
// disk dolu) -> OpenObserve hic baglanmaz. Panel dinleyicisi SUREC OMURLU
// oldugu icin (controlpanel/setup.go) reload'da kapanmaz ve istek servis
// etmeye devam eder. Operator sorunu duzeltip reload edince yeni instance
// OpenObserveBagla'yi cagirir -- tam o sirada gelen bir /api/health istegi
// ayni alanlari okur. Aralarinda happens-before kenari yoktur.
//
// Bu test -race altinda kosuyor; alanlar korunmazsa CI kirmizi olur.
func TestOpenObserveBaglaEszamanliOkumaylaGuvenli(t *testing.T) {
	s := newTestStore(t)

	kuyruk, err := YeniKuyruk(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	o2 := YeniObserveIstemci("http://127.0.0.1:1", "default", "u", "p")

	var wg sync.WaitGroup
	dur := make(chan struct{})

	// Panel tarafi: saglik ucunu doven okuyucular.
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-dur:
					return
				default:
				}
				_, _ = s.KuyrukDurumu()
			}
		}()
	}

	// Kurulum tarafi: reload'da yeniden baglama.
	for i := 0; i < 50; i++ {
		s.OpenObserveBagla(o2, kuyruk, "dns_queries", "audit")
	}

	close(dur)
	wg.Wait()
}

// testStore, OpenObserve baglantisi kurulmus bir Store uretir.
//
// Alanlar artik tek bir atomik anlik goruntude tutuldugu icin (bkz.
// o2Baglanti) testler struct literal'i ile dogrudan dolduramiyor;
// baglama URETIM YOLUYLA, OpenObserveBagla uzerinden yapiliyor -- bu
// ayni zamanda testlerin gercek kurulum yolunu kullanmasini sagliyor.
func testStore(o2 *ObserveIstemci, kuyruk *Kuyruk, stream, denetimStream string) *Store {
	s := &Store{}
	s.OpenObserveBagla(o2, kuyruk, stream, denetimStream)
	return s
}

// --------------------------------------------------------------------
// cihazgrup_test.go
// --------------------------------------------------------------------

func TestCihazGrubuYazVeOku(t *testing.T) {
	s := newTestStore(t)

	if err := s.CihazGrubuYaz("192.168.1.50", "misafir"); err != nil {
		t.Fatalf("CihazGrubuYaz: %v", err)
	}

	gruplar, err := s.CihazGruplari()
	if err != nil {
		t.Fatalf("CihazGruplari: %v", err)
	}
	if gruplar["192.168.1.50"] != "misafir" {
		t.Errorf("grup = %q, \"misafir\" bekleniyordu", gruplar["192.168.1.50"])
	}
}

func TestCihazGruplariBosHaritaDoner(t *testing.T) {
	s := newTestStore(t)
	gruplar, err := s.CihazGruplari()
	if err != nil {
		t.Fatalf("CihazGruplari: %v", err)
	}
	if len(gruplar) != 0 {
		t.Errorf("%d grup dondu, bos bekleniyordu", len(gruplar))
	}
}

func TestCihazGrubuYazAyniIPyiGunceller(t *testing.T) {
	s := newTestStore(t)
	if err := s.CihazGrubuYaz("192.168.1.50", "misafir"); err != nil {
		t.Fatalf("ilk yazma: %v", err)
	}
	if err := s.CihazGrubuYaz("192.168.1.50", "calisan"); err != nil {
		t.Fatalf("ikinci yazma: %v", err)
	}
	gruplar, _ := s.CihazGruplari()
	if len(gruplar) != 1 || gruplar["192.168.1.50"] != "calisan" {
		t.Errorf("guncelleme yerine ikinci satir olusmus olabilir: %+v", gruplar)
	}
}

// Bos grup, device_names'teki SetDeviceName ile ayni "bos = sil" deseni.
func TestCihazGrubuYazBosGrupKaydiSiler(t *testing.T) {
	s := newTestStore(t)
	if err := s.CihazGrubuYaz("192.168.1.50", "misafir"); err != nil {
		t.Fatalf("yazma: %v", err)
	}
	if err := s.CihazGrubuYaz("192.168.1.50", ""); err != nil {
		t.Fatalf("silme: %v", err)
	}
	gruplar, _ := s.CihazGruplari()
	if _, varMi := gruplar["192.168.1.50"]; varMi {
		t.Error("bos grup kaydi silmedi")
	}
}

func TestCihazGrubuYazGecersizGrupReddedilir(t *testing.T) {
	s := newTestStore(t)
	if err := s.CihazGrubuYaz("192.168.1.50", "ebeveyn"); err == nil {
		t.Error("gecersiz grup kabul edildi")
	}
}

func TestCihazGrubuYazBosIPReddedilir(t *testing.T) {
	s := newTestStore(t)
	if err := s.CihazGrubuYaz("", "misafir"); err == nil {
		t.Error("bos IP kabul edildi")
	}
}

// --------------------------------------------------------------------
// denetim_kuyrukla_test.go
// --------------------------------------------------------------------

// DenetimKuyrukla, Gorev 9c inceleme Bulgu 2 icin eklendi: denetim
// kanalinin (controlpanel'deki denetimSink) DOLU oldugu ender durumda,
// kaydi Ingest'i HIC denemeden dogrudan diske kuyruklar. Amac: senkron bir
// Ingest denemesi cagiran HTTP istegini (auth.Store.Denetle -> EkDenetimYazici
// -> ... -> burasi) ag zaman asimina (15sn) kadar bloklayabilirdi; bu yuzden
// kanal doldugunda ag'a HIC dokunulmuyor, yalnizca yerel bir dosya yazmasi
// yapiliyor.
//
// DenetimYaz'a (store.go) DOKUNULMADI -- bu YENI ve AYRI bir metot.

func TestDenetimKuyruklaAgaHicDokunmadanDiskeYazar(t *testing.T) {
	sunucu := observetest.Yeni(t)
	kuyruk, err := YeniKuyruk(filepath.Join(t.TempDir(), "spool"), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	istemci := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s := testStore(istemci, kuyruk, "dns_queries", "audit")

	s.DenetimKuyrukla("yonetici1", "giris", "basarili", "10.0.0.5")

	// Ingest HIC cagrilmamali -- kanal dolu senaryosunda amac tam olarak
	// ag cagrisindan KACINMAK.
	if n := len(sunucu.IngestIstekleriKopyasi()); n != 0 {
		t.Errorf("DenetimKuyrukla ag'a istek atmamali, gelen istek sayisi: %d", n)
	}

	dosyalar, err := kuyruk.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}
	if len(dosyalar) != 1 {
		t.Fatalf("kuyrukta 1 dosya bekleniyordu, gelen: %d", len(dosyalar))
	}
	if dosyalar[0].Stream != "audit" {
		t.Errorf("kuyruk dosyasi stream = %q, beklenen audit", dosyalar[0].Stream)
	}

	kayitlar, err := KuyruktanOku(dosyalar[0].Yol)
	if err != nil {
		t.Fatalf("KuyruktanOku: %v", err)
	}
	if len(kayitlar) != 1 {
		t.Fatalf("1 kayit bekleniyordu, gelen: %d", len(kayitlar))
	}
	k := kayitlar[0]
	if k["kullanici"] != "yonetici1" || k["eylem"] != "giris" || k["detay"] != "basarili" || k["ip"] != "10.0.0.5" {
		t.Errorf("kuyruktaki kayit yanlis: %+v", k)
	}
	if _, ok := k["ts"].(string); !ok {
		t.Errorf("ts alani string olmali, gelen: %#v", k["ts"])
	}
	if _, ok := k["_timestamp"]; !ok {
		t.Error("_timestamp alani eksik")
	}
}

// kuyruk nil ise (OpenObserveBagla hic cagrilmamis) DenetimKuyrukla
// SESSIZCE hicbir sey yapmamali -- panik yok.
func TestDenetimKuyruklaKuyrukYokIseGuvenli(t *testing.T) {
	s := newTestStore(t) // OpenObserveBagla cagrilmadi
	s.DenetimKuyrukla("x", "y", "z", "1.2.3.4")
}

// denetimStream bos ise (yapilandirilmamis) DenetimKuyrukla hicbir dosya
// yazmamali.
func TestDenetimKuyruklaDenetimStreamBosIseGuvenli(t *testing.T) {
	kuyruk, err := YeniKuyruk(filepath.Join(t.TempDir(), "spool"), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	s := testStore(nil, kuyruk, "dns_queries", "") // denetimStream BILEREK bos

	s.DenetimKuyrukla("x", "y", "z", "1.2.3.4")

	dosyalar, err := kuyruk.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}
	if len(dosyalar) != 0 {
		t.Errorf("denetimStream bosken %d dosya yazildi, 0 bekleniyordu", len(dosyalar))
	}
}

// --------------------------------------------------------------------
// denetim_test.go
// --------------------------------------------------------------------

// DenetimYaz, denetim kaydini OpenObserve'deki denetim stream'ine (varsayilan
// "audit") gonderir. Bu, auth.Store.Denetle'nin SQLite + yerel dosya
// kopyalarina EK ucuncu bir kopya -- ikisinin yerini almiyor (bkz. tasarim
// belgesi bolum 2: "O3 yerinde kaliyor, ustune OpenObserve kopyasi ekleniyor").
func TestDenetimYazBasariylaAuditStreamineGonderilir(t *testing.T) {
	s, sunucu := newTestStoreObserve(t)

	s.DenetimYaz("yonetici1", "cihaz_adi", "10.0.0.5 -> salon", "127.0.0.1")

	istekler := sunucu.IngestIstekleriKopyasi()
	if len(istekler) != 1 {
		t.Fatalf("1 ingest istegi bekleniyordu, gelen: %d", len(istekler))
	}
	if istekler[0].Stream != "audit" {
		t.Errorf("stream = %q, beklenen audit", istekler[0].Stream)
	}
	if len(istekler[0].Kayitlar) != 1 {
		t.Fatalf("1 kayit bekleniyordu, gelen: %d", len(istekler[0].Kayitlar))
	}

	k := istekler[0].Kayitlar[0]
	if k["kullanici"] != "yonetici1" {
		t.Errorf("kullanici = %v", k["kullanici"])
	}
	if k["eylem"] != "cihaz_adi" {
		t.Errorf("eylem = %v", k["eylem"])
	}
	if k["detay"] != "10.0.0.5 -> salon" {
		t.Errorf("detay = %v", k["detay"])
	}
	if k["ip"] != "127.0.0.1" {
		t.Errorf("ip = %v", k["ip"])
	}
	if _, ok := k["ts"].(string); !ok {
		t.Errorf("ts alani string olmali, gelen: %#v", k["ts"])
	}
	if _, ok := k["_timestamp"]; !ok {
		t.Error("_timestamp alani eksik")
	}
}

// OpenObserve erisilemezken DenetimYaz PANIK ATMAMALI ve kaydi kuyruga
// yazmali -- DNS kayitlarindaki (WriteBatch) yolun aynisi.
func TestDenetimYazErisilemezKenKuyrugaYazarPanikYok(t *testing.T) {
	dizin := t.TempDir()
	o := YeniObserveIstemci("http://127.0.0.1:1", "default", "u", "p")
	kuyruk, err := YeniKuyruk(filepath.Join(dizin, "spool"), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	s := testStore(o, kuyruk, "dns_queries", "audit")

	s.DenetimYaz("yonetici1", "giris", "", "127.0.0.1")

	d, err := kuyruk.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}
	if len(d) != 1 {
		t.Fatalf("denetim kaydi kuyruga yazilmadi: %d dosya", len(d))
	}
	if d[0].Stream != "audit" {
		t.Errorf("kuyruk dosyasi stream = %q, beklenen audit", d[0].Stream)
	}
}

// s.o2 nil ise (OpenObserveBagla hic cagrilmamis) DenetimYaz sessizce
// hicbir sey yapmamali -- panik yok, kuyruk erisimi yok.
func TestDenetimYazO2NilIseGuvenli(t *testing.T) {
	s := newTestStore(t) // OpenObserveBagla cagrilmadi
	s.DenetimYaz("x", "y", "z", "1.2.3.4")
}

// denetimStream bos ise (yapilandirilmamis) DenetimYaz sessizce hicbir
// sey yapmamali -- OpenObserve'e HICBIR istek gitmemeli.
func TestDenetimYazDenetimStreamBosIseGuvenli(t *testing.T) {
	sunucu := observetest.Yeni(t)
	// denetimStream BILEREK bos birakildi.
	s := testStore(YeniObserveIstemci(sunucu.URL, "default", "u", "p"), nil, "dns_queries", "")

	s.DenetimYaz("x", "y", "z", "1.2.3.4")

	if n := len(sunucu.IngestIstekleriKopyasi()); n != 0 {
		t.Errorf("denetimStream bosken %d istek atildi, 0 bekleniyordu", n)
	}
}

// Kuyruga elle yazilmis bir denetim kaydi, tahliye dongusunde (TahliyeTuru)
// DOGRU stream'e (audit) gonderilmeli. Kuyruk stream adini dosya adinda
// tasidigi icin (bkz. kuyruk.go:Yaz/adiCoz) bunun icin DenetimYaz'a ozel
// bir kod GEREKMEMELI -- bu test o varsayimi dogruluyor.
func TestDenetimYazKuyruktakiKayitTahliyeDongusundeDogruStreameGider(t *testing.T) {
	k, err := YeniKuyruk(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	if err := k.Yaz("audit", []map[string]any{{"kullanici": "y", "eylem": "giris"}}, 0); err != nil {
		t.Fatalf("Yaz: %v", err)
	}

	sunucu := observetest.Yeni(t)
	s := testStore(YeniObserveIstemci(sunucu.URL, "default", "u", "p"), k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 1 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d, (1,0) bekleniyordu", gonderilen, dusurulen)
	}

	istekler := sunucu.IngestIstekleriKopyasi()
	if len(istekler) != 1 || istekler[0].Stream != "audit" {
		t.Fatalf("audit stream'ine 1 ingest bekleniyordu, gelen: %+v", istekler)
	}
}

// --------------------------------------------------------------------
// gizleme_test.go
// --------------------------------------------------------------------

// Gizleme, "beni sil" talebine ANINDA cevap verirken veriyi fiziksel olarak
// silmiyor: dns_queries artik OpenObserve'de ve orada silme ERTELENMIS
// (bkz. AraligiSil). Gizlenen adres okuma sorgularindan disari cikartilir,
// gercek silme saklama suresi dolunca (EskiKayitlariSil) kendiliginden olur.
func TestCihaziGizleVeListele(t *testing.T) {
	s := newTestStore(t)

	liste, err := s.GizlenenCihazlar()
	if err != nil {
		t.Fatalf("GizlenenCihazlar: %v", err)
	}
	if len(liste) != 0 {
		t.Fatalf("baslangicta bos olmali, gelen: %v", liste)
	}

	if err := s.CihaziGizle("10.0.0.1"); err != nil {
		t.Fatalf("CihaziGizle: %v", err)
	}
	liste, err = s.GizlenenCihazlar()
	if err != nil {
		t.Fatalf("GizlenenCihazlar: %v", err)
	}
	if len(liste) != 1 || liste[0] != "10.0.0.1" {
		t.Fatalf("gizleme listesi yanlis: %v", liste)
	}
}

func TestCihaziGizleTekrarCagriTekilKalir(t *testing.T) {
	s := newTestStore(t)

	if err := s.CihaziGizle("10.0.0.1"); err != nil {
		t.Fatalf("CihaziGizle (1): %v", err)
	}
	if err := s.CihaziGizle("10.0.0.1"); err != nil {
		t.Fatalf("CihaziGizle (2): %v", err)
	}
	liste, err := s.GizlenenCihazlar()
	if err != nil {
		t.Fatalf("GizlenenCihazlar: %v", err)
	}
	if len(liste) != 1 {
		t.Fatalf("tekil kalmali, gelen: %v", liste)
	}
}

func TestGizlemeyiKaldir(t *testing.T) {
	s := newTestStore(t)

	if err := s.CihaziGizle("10.0.0.1"); err != nil {
		t.Fatalf("CihaziGizle: %v", err)
	}
	if err := s.GizlemeyiKaldir("10.0.0.1"); err != nil {
		t.Fatalf("GizlemeyiKaldir: %v", err)
	}
	liste, err := s.GizlenenCihazlar()
	if err != nil {
		t.Fatalf("GizlenenCihazlar: %v", err)
	}
	if len(liste) != 0 {
		t.Fatalf("kaldirdiktan sonra bos olmali, gelen: %v", liste)
	}
}

func TestCihaziGizleBosAdresHataVerir(t *testing.T) {
	s := newTestStore(t)
	if err := s.CihaziGizle(""); err == nil {
		t.Error("bos adres icin hata bekleniyordu")
	}
}

// --------------------------------------------------------------------
// goc_test.go
// --------------------------------------------------------------------

// eskiSemaKur, OpenObserve gecisinden ONCEKI (eski oncelik semasi:
// gomulu=0, katalog=1, elle=2) bir veritabani olusturur -- canli
// data/querylog.db'nin 6 Eylul 2026'da olculen halinin birebir kopyasi.
func eskiSemaKur(t *testing.T, yol string, ekstra ...string) {
	t.Helper()
	ham, err := sql.Open("sqlite", yol)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer ham.Close()

	ifadeler := []string{
		`CREATE TABLE kategori_domain (
			domain    TEXT PRIMARY KEY,
			kategori  TEXT NOT NULL,
			servis_id TEXT NOT NULL DEFAULT '',
			kaynak    TEXT NOT NULL
			          CHECK(kaynak IN ('gomulu','katalog','elle')),
			oncelik   INTEGER NOT NULL,
			eklendi   DATETIME NOT NULL
		)`,
		`CREATE INDEX idx_kategori_domain_kategori ON kategori_domain(kategori)`,
		`CREATE INDEX idx_kategori_domain_servis ON kategori_domain(servis_id)`,
		`CREATE TABLE servisler (
			id       TEXT PRIMARY KEY,
			ad       TEXT NOT NULL,
			kategori TEXT NOT NULL,
			kaynak   TEXT NOT NULL DEFAULT 'gomulu',
			oncelik  INTEGER NOT NULL DEFAULT 0
		)`,
	}
	ifadeler = append(ifadeler, ekstra...)
	for _, q := range ifadeler {
		if _, err := ham.Exec(q); err != nil {
			t.Fatalf("eski sema kurulamadi (%.40s...): %v", q, err)
		}
	}
}

// ---------------------------------------------------------------- Bulgu 1

// OpenObserve gecisinden kalan sorgu_kayitlari tablosu KISISEL VERI
// (istemci IP + alan adi) tasiyor ama artik hicbir kod okumuyor, hicbir
// saklama suresi temizligine tabi degil ve gizlilik envanterinde
// gorunmuyor. Acilista dusurulmeli.
func TestOpenOluSorguKayitlariTablosunuDusurur(t *testing.T) {
	yol := filepath.Join(t.TempDir(), "olu-tablo.db")
	eskiSemaKur(t, yol,
		`CREATE TABLE sorgu_kayitlari (
			id        INTEGER PRIMARY KEY AUTOINCREMENT,
			ts        TEXT NOT NULL,
			client_ip TEXT NOT NULL,
			qname     TEXT NOT NULL
		)`,
		`CREATE INDEX idx_sorgu_ts ON sorgu_kayitlari(ts)`,
		`CREATE INDEX idx_sorgu_client_ts ON sorgu_kayitlari(client_ip, ts)`,
		`INSERT INTO sorgu_kayitlari (ts, client_ip, qname)
		 VALUES ('2026-09-02 23:16:54.458', '192.168.1.55', 'instagram.com')`,
	)

	s, err := Open(yol)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	var n int
	err = s.DB().QueryRow(
		`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='sorgu_kayitlari'`).Scan(&n)
	if err != nil {
		t.Fatalf("tablo varligi sorgulanamadi: %v", err)
	}
	if n != 0 {
		t.Errorf("olu sorgu_kayitlari tablosu hala duruyor (kisisel veri saklama suresi disinda)")
	}

	// Indeksleri de gitmeli: SQLite tabloyla birlikte dusurur, ama artik
	// tablonun kendisi de yeniden yaratilmamali (schema.sql'de yok).
	if err := s.DB().QueryRow(
		`SELECT count(*) FROM sqlite_master WHERE type='index' AND name LIKE 'idx_sorgu_%'`).Scan(&n); err != nil {
		t.Fatalf("indeks varligi sorgulanamadi: %v", err)
	}
	if n != 0 {
		t.Errorf("olu sorgu_kayitlari indeksleri hala duruyor: %d adet", n)
	}
}

// Goc IDEMPOTENT olmali: tablo zaten yokken ikinci acilis hata vermemeli.
func TestOpenOluKesifTablolariniDusurur(t *testing.T) {
	yol := filepath.Join(t.TempDir(), "olu-kesif-tablo.db")
	eskiSemaKur(t, yol,
		`CREATE TABLE kesif_onerileri (
			id             INTEGER PRIMARY KEY AUTOINCREMENT,
			domain         TEXT NOT NULL,
			servis_id      TEXT NOT NULL,
			kategori       TEXT NOT NULL,
			yontem         TEXT NOT NULL,
			paylasimli_cdn INTEGER NOT NULL DEFAULT 0,
			gorulme        INTEGER NOT NULL DEFAULT 0,
			ilk_gorulen    DATETIME NOT NULL,
			son_gorulme    DATETIME NOT NULL,
			durum          TEXT NOT NULL DEFAULT 'bekliyor'
		)`,
		`CREATE UNIQUE INDEX idx_kesif_domain_servis ON kesif_onerileri(domain, servis_id)`,
		`CREATE INDEX idx_kesif_durum ON kesif_onerileri(durum)`,
		`CREATE TABLE kesif_durum (
			id            INTEGER PRIMARY KEY CHECK (id = 1),
			son_tarama_a  DATETIME,
			son_tarama_b  DATETIME
		)`,
		`INSERT INTO kesif_onerileri (domain, servis_id, kategori, yontem, ilk_gorulen, son_gorulme)
		 VALUES ('dualstack.twimg.twitter.map.fastly.net', 'twitter', 'sosyal_medya', 'isim_eslesmesi',
		         '2026-09-08 00:00:00.000', '2026-09-08 00:00:00.000')`,
	)

	s, err := Open(yol)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	var n int
	err = s.DB().QueryRow(
		`SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('kesif_onerileri','kesif_durum')`).Scan(&n)
	if err != nil {
		t.Fatalf("tablo varligi sorgulanamadi: %v", err)
	}
	if n != 0 {
		t.Errorf("olu kesif tablolari hala duruyor (kisisel veri: domain+IP)")
	}

	if err := s.DB().QueryRow(
		`SELECT count(*) FROM sqlite_master WHERE type='index' AND name LIKE 'idx_kesif_%'`).Scan(&n); err != nil {
		t.Fatalf("indeks varligi sorgulanamadi: %v", err)
	}
	if n != 0 {
		t.Errorf("olu kesif indeksleri hala duruyor: %d adet", n)
	}
}

func TestOpenOluTabloGocuIdempotent(t *testing.T) {
	yol := filepath.Join(t.TempDir(), "olu-idempotent.db")
	eskiSemaKur(t, yol)

	s1, err := Open(yol)
	if err != nil {
		t.Fatalf("ilk Open: %v", err)
	}
	s1.Close()

	s2, err := Open(yol)
	if err != nil {
		t.Fatalf("ikinci Open (goc idempotent olmali): %v", err)
	}
	s2.Close()
}

// ---------------------------------------------------------------- Bulgu 2

// KRITIK: eski semada 'elle' onceligi 2 idi; YENI semada katalog_hagezi
// de 2, katalog_v2fly 3, katalog_adguard 4. KategoriYaz'in UPSERT kosulu
// "excluded.oncelik >= kategori_domain.oncelik" oldugu icin goc edilmemis
// bir 'elle' satiri gece calisan bir katalog yenilemesiyle SESSIZCE
// EZILIR -- "kullanicinin elle duzeltmeleri korunur" sozlesmesi
// (storage/kategori.go paket yorumu) eski veritabanlarinda fiilen kirik.
func TestOpenEskiElleDuzeltmesiKatalogTarafindanEzilemez(t *testing.T) {
	yol := filepath.Join(t.TempDir(), "elle-oncelik.db")
	eskiSemaKur(t, yol,
		`INSERT INTO kategori_domain (domain, kategori, servis_id, kaynak, oncelik, eklendi)
		 VALUES ('elle-duzeltme.com', 'egitim', 'ornek', 'elle', 2, '2026-01-01 00:00:00.000')`,
	)

	s, err := Open(yol)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	// Her katalog kaynagi sirayla ayni alan adini kendi kategorisiyle
	// yazmayi denesin; HICBIRI elle duzeltmeyi ezmemeli.
	for _, kaynak := range []string{
		KaynakKatalogMetaRules, KaynakKatalogHaGeZi,
		KaynakKatalogV2fly, KaynakKatalogAdGuard,
	} {
		if err := s.KategoriYaz([]KategoriGirdisi{
			{Domain: "elle-duzeltme.com", Kategori: "kumar_bahis", ServisID: "katalogdan"},
		}, kaynak); err != nil {
			t.Fatalf("KategoriYaz(%s): %v", kaynak, err)
		}

		var kategori, kaynakSonuc string
		if err := s.DB().QueryRow(
			`SELECT kategori, kaynak FROM kategori_domain WHERE domain = 'elle-duzeltme.com'`,
		).Scan(&kategori, &kaynakSonuc); err != nil {
			t.Fatalf("satir okunamadi: %v", err)
		}
		if kategori != "egitim" || kaynakSonuc != KaynakElle {
			t.Errorf("%s elle duzeltmeyi EZDI: kategori=%q kaynak=%q (egitim/elle bekleniyordu)",
				kaynak, kategori, kaynakSonuc)
		}
	}
}

// Eski bare 'katalog' satiri (oncelik 1) YENI semada katalog_metarules
// ile ESIT onceliktedir; metarules "deneysel, elle tetikli" en dusuk
// katalog kaynagi oldugu icin curated AdGuard/v2fly verisini ezmemeli.
func TestOpenEskiKatalogSatiriMetaRulesTarafindanEzilemez(t *testing.T) {
	yol := filepath.Join(t.TempDir(), "katalog-oncelik.db")
	eskiSemaKur(t, yol,
		`INSERT INTO kategori_domain (domain, kategori, servis_id, kaynak, oncelik, eklendi)
		 VALUES ('eski-katalog.com', 'sosyal_medya', 'ornek', 'katalog', 1, '2026-01-01 00:00:00.000')`,
	)

	s, err := Open(yol)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "eski-katalog.com", Kategori: "oyun", ServisID: "metarulesten"},
	}, KaynakKatalogMetaRules); err != nil {
		t.Fatalf("KategoriYaz(metarules): %v", err)
	}

	var kategori string
	if err := s.DB().QueryRow(
		`SELECT kategori FROM kategori_domain WHERE domain = 'eski-katalog.com'`).Scan(&kategori); err != nil {
		t.Fatalf("satir okunamadi: %v", err)
	}
	if kategori != "sosyal_medya" {
		t.Errorf("metarules eski katalog satirini EZDI: kategori=%q (sosyal_medya bekleniyordu)", kategori)
	}
}

// Eski 'katalog' satiri, GERCEK sahibi olabilecek kaynaklar (v2fly ve
// AdGuard) tarafindan hala YENIDEN YAZILABILIR olmali -- goc onceligi
// asiri yukseltirse satir sonsuza dek donmus kalir ve katalog
// guncellemeleri ona hic ulasamaz.
func TestOpenEskiKatalogSatiriGercekSahibiTarafindanYazilabilir(t *testing.T) {
	for _, kaynak := range []string{KaynakKatalogV2fly, KaynakKatalogAdGuard} {
		t.Run(kaynak, func(t *testing.T) {
			yol := filepath.Join(t.TempDir(), "katalog-yazilabilir.db")
			eskiSemaKur(t, yol,
				`INSERT INTO kategori_domain (domain, kategori, servis_id, kaynak, oncelik, eklendi)
				 VALUES ('eski-katalog.com', 'sosyal_medya', 'ornek', 'katalog', 1, '2026-01-01 00:00:00.000')`,
			)

			s, err := Open(yol)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer s.Close()

			if err := s.KategoriYaz([]KategoriGirdisi{
				{Domain: "eski-katalog.com", Kategori: "oyun", ServisID: "guncel"},
			}, kaynak); err != nil {
				t.Fatalf("KategoriYaz(%s): %v", kaynak, err)
			}

			var kategori string
			if err := s.DB().QueryRow(
				`SELECT kategori FROM kategori_domain WHERE domain = 'eski-katalog.com'`).Scan(&kategori); err != nil {
				t.Fatalf("satir okunamadi: %v", err)
			}
			if kategori != "oyun" {
				t.Errorf("%s eski katalog satirini guncelleyemedi: kategori=%q (oyun bekleniyordu)",
					kaynak, kategori)
			}
		})
	}
}

// servisler tablosu AYNI oncelik semasini paylasiyor (ServisYaz'in UPSERT
// kosulu kategori_domain ile birebir ayni) -- goc orayi da kapsamali.
func TestOpenEskiServisOncelikleriniDeTasir(t *testing.T) {
	yol := filepath.Join(t.TempDir(), "servis-oncelik.db")
	eskiSemaKur(t, yol,
		`INSERT INTO servisler (id, ad, kategori, kaynak, oncelik)
		 VALUES ('eskiservis', 'Eski Servis', 'sosyal_medya', 'katalog', 1)`,
	)

	s, err := Open(yol)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	if err := s.ServisYaz([]Servis{
		{ID: "eskiservis", Ad: "MetaRules", Kategori: "oyun"},
	}, KaynakKatalogMetaRules); err != nil {
		t.Fatalf("ServisYaz(metarules): %v", err)
	}

	var kategori string
	if err := s.DB().QueryRow(
		`SELECT kategori FROM servisler WHERE id = 'eskiservis'`).Scan(&kategori); err != nil {
		t.Fatalf("servis okunamadi: %v", err)
	}
	if kategori != "sosyal_medya" {
		t.Errorf("metarules eski servis satirini EZDI: kategori=%q (sosyal_medya bekleniyordu)", kategori)
	}
}

// Goc, ZATEN yeni semada olan bir veritabanina dokunmamali: gomulu (0)
// ve yeni kaynak degerleri oldugu gibi kalmali.
func TestOpenOncelikGocuYeniSemayaDokunmaz(t *testing.T) {
	yol := filepath.Join(t.TempDir(), "yeni-sema.db")

	s1, err := Open(yol)
	if err != nil {
		t.Fatalf("ilk Open: %v", err)
	}
	if err := s1.KategoriYaz([]KategoriGirdisi{
		{Domain: "hagezi-satiri.com", Kategori: "sifreli_dns"},
	}, KaynakKatalogHaGeZi); err != nil {
		t.Fatalf("KategoriYaz(hagezi): %v", err)
	}
	s1.Close()

	s2, err := Open(yol)
	if err != nil {
		t.Fatalf("ikinci Open: %v", err)
	}
	defer s2.Close()

	var kaynak string
	var oncelik int
	if err := s2.DB().QueryRow(
		`SELECT kaynak, oncelik FROM kategori_domain WHERE domain = 'hagezi-satiri.com'`,
	).Scan(&kaynak, &oncelik); err != nil {
		t.Fatalf("satir okunamadi: %v", err)
	}
	if kaynak != KaynakKatalogHaGeZi || oncelik != kaynakOncelikleri[KaynakKatalogHaGeZi] {
		t.Errorf("goc yeni sema satirini bozdu: kaynak=%q oncelik=%d", kaynak, oncelik)
	}
}

// --------------------------------------------------------------------
// kacis_test.go
// --------------------------------------------------------------------

// OpenObserve'un _search ucu PARAMETRELI SORGU KABUL ETMIYOR: kullanici
// girdisi dogrudan SQL METNINE gomuluyor (bkz. openobserve.go SQL uretimi bolumu). Tek
// savunma kacislama, o yuzden kacislamanin tam olmasi sart.
//
// Tek tirnak ikilemek TEK BASINA YETMEZ: alttaki ayristirici (DataFusion /
// sqlparser-rs) tek tirnakli literal icinde ters bolu kacisini
// onurlandiriyorsa, "\'" dizisi literali KAPATIR ve kalan metin SQL'e
// donusur. Girdi "\' OR 1=1 --" ise sonuc "(kapsam AND ulke) OR TRUE",
// yani kapsami daraltilmis bir izleyici herkesin gecmisini gorur.
//
// Lehceye bagli olmasi savunmayi zayiflatmiyor: ters boluyu de ikilemek
// her iki lehcede de dogru sonuc verir ve bedeli yok.
func TestSqlMetinTersBoluyuIkiler(t *testing.T) {
	testler := []struct {
		ad      string
		girdi   string
		beklsen string
	}{
		{"duz metin", "TR", `'TR'`},
		{"tek tirnak ikilenir", "a'b", `'a''b'`},
		{"ters bolu ikilenir", `a\b`, `'a\\b'`},
		{"literal kacisi denemesi", `\' OR 1=1 --`, `'\\'' OR 1=1 --'`},
		{"ikisi birden", `\'`, `'\\'''`},
	}

	for _, tc := range testler {
		t.Run(tc.ad, func(t *testing.T) {
			if got := sqlMetin(tc.girdi); got != tc.beklsen {
				t.Errorf("sqlMetin(%q) = %s, beklenen %s", tc.girdi, got, tc.beklsen)
			}
		})
	}
}

// LIKE kacis karakteri TERS BOLU olmak zorunda: OpenObserve (DataFusion)
// baskasini reddediyor -- "LIKE does not support escape_char other than
// the backslash". Eskiden '!' kullaniliyordu ve qname ile suzen her
// sorgu uretimde HTTP 400 aliyordu.
//
// ESCAPE literali IKI ters bolu yazilir; DataFusion metin literalindeki
// bu ikilemeyi TEK ters boluya cozer. Tek yazmak "Invalid escape
// character in LIKE expression" hatasi verir.
func TestQNameLikeKacisiTersBoluKullanir(t *testing.T) {
	q := kayitSorgusu(QueryFilter{QNameLike: "50%_test"})

	if strings.Contains(q, `ESCAPE '!'`) {
		t.Errorf("LIKE hala '!' kacisi kullaniyor (uretimde 400 doner):\n%s", q)
	}
	if !strings.Contains(q, `ESCAPE '\'`) {
		t.Errorf(`ESCAPE '\' cumlesi yok:`+"\n%s", q)
	}
	// Joker anlami tasiyan karakterler TEK ters boluyla kacislanmali:
	// kalip sqlLikeMetin'den geciyor, sqlMetin'den DEGIL, yani ters bolu
	// ikilenmiyor ve motora kacis olarak ulasiyor.
	if !strings.Contains(q, `\%`) || !strings.Contains(q, `\_`) {
		t.Errorf("%% ve _ kacislanmamis:\n%s", q)
	}
}

// Kacis karakterinin KENDISI de kacislanmali, aksi halde kullanici ters
// bolu yazdiginda kalip bozulur.
func TestLikeKacisKendiKacisKarakteriniDeKacislar(t *testing.T) {
	got := likeKacis(`a\b`)
	if got != `a\\b` {
		t.Errorf("likeKacis(%q) = %q, beklenen %q", `a\b`, got, `a\\b`)
	}
}

// --------------------------------------------------------------------
// katalog_test.go
// --------------------------------------------------------------------

func sahteKatalog(t *testing.T, govde any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(govde)
	}))
}

var ornekKatalog = map[string]any{
	"blocked_services": []map[string]any{
		{"id": "instagram", "name": "Instagram", "group": "social_network",
			"rules": []string{"||instagram.com^", "||cdninstagram.com^"}},
		{"id": "netflix", "name": "Netflix", "group": "streaming",
			"rules": []string{"||netflix.com^", "||nflxvideo.net^"}},
		{"id": "steam", "name": "Steam", "group": "gaming",
			"rules": []string{"||steampowered.com^"}},
		{"id": "amazon", "name": "Amazon", "group": "shopping",
			"rules": []string{"||amazon.com^"}},
		{"id": "bet365", "name": "bet365", "group": "gambling",
			"rules": []string{"||bet365.com^"}},
		{"id": "openai", "name": "OpenAI", "group": "ai",
			"rules": []string{"||openai.com^"}},
		// "cdn"/"hosting" BILEREK kapsam DISI kaliyor -- Cloudflare/Akamai
		// gibi paylasilan altyapiyi bir kategoriye koyup engellemek
		// internetin buyuk bolumunu keserdi.
		{"id": "cloudflare", "name": "Cloudflare", "group": "cdn",
			"rules": []string{"||cloudflare.com^"}},
	},
}

func TestKatalogIndirVeCozumle(t *testing.T) {
	s := newTestStore(t)
	sunucu := sahteKatalog(t, ornekKatalog)
	defer sunucu.Close()

	k := &KatalogKaynagi{Adres: sunucu.URL}
	servisler, girdiler, _, err := k.Indir(context.Background(), s, false)
	if err != nil {
		t.Fatalf("Indir: %v", err)
	}

	// yalniz cdn (hala kapsam disi) ATLANMALI.
	if len(servisler) != 6 {
		t.Fatalf("%d servis, 6 bekleniyordu (yalniz cdn atlanmali): %+v", len(servisler), servisler)
	}

	kategoriler := map[string]string{}
	for _, sv := range servisler {
		kategoriler[sv.ID] = sv.Kategori
	}
	beklenen := map[string]string{
		"instagram": "sosyal_medya",
		"netflix":   "video_yayin",
		"steam":     "oyun",
		"amazon":    "e_ticaret",
		"bet365":    "kumar_bahis",
		"openai":    "ai_araclari",
	}
	for id, kat := range beklenen {
		if kategoriler[id] != kat {
			t.Errorf("%s kategorisi = %q, %q beklenirdi", id, kategoriler[id], kat)
		}
	}
	if _, varmi := kategoriler["cloudflare"]; varmi {
		t.Error("cdn grubu ice aktarildi, hala kapsam disi kalmaliydi")
	}

	// CDN alan adlari da gelmeli -- plan bolum 8.B'nin cozmek istedigi
	// kismi bypass tam olarak bu.
	alanlar := map[string]string{}
	for _, g := range girdiler {
		alanlar[g.Domain] = g.ServisID
	}
	if alanlar["cdninstagram.com"] != "instagram" {
		t.Errorf("cdninstagram.com = %q", alanlar["cdninstagram.com"])
	}
	if alanlar["nflxvideo.net"] != "netflix" {
		t.Errorf("nflxvideo.net = %q", alanlar["nflxvideo.net"])
	}
}

// Adblock kural bicimi cozumlenmeli. Alan adi OLMAYAN kaliplar
// (yol iceren, joker) ATLANMALI: bunlar DNS duzeyinde eslestirilemez ve
// veritabanina cop girdi olarak girerdi.
func TestKuralindanAlanAdi(t *testing.T) {
	testler := map[string]string{
		"||instagram.com^":       "instagram.com",
		"||cdn.instagram.com^":   "cdn.instagram.com",
		"|hammer.zendesk.com^":   "hammer.zendesk.com",
		"||ornek.com":            "ornek.com",
		"||UPPER.CoM^":           "upper.com",
		"||ornek.com^$important": "ornek.com",
		"":                       "",
		"||ornek.com/yol^":       "",
		"||*.ornek.com^":         "",
		"/regexp/":               "",
		"! yorum satiri":         "",
		"127.0.0.1 ornek.com":    "",
	}
	for girdi, beklenen := range testler {
		if got := kuralindanAlanAdi(girdi); got != beklenen {
			t.Errorf("kuralindanAlanAdi(%q) = %q, beklenen %q", girdi, got, beklenen)
		}
	}
}

func TestKatalogIndirBozukJsonHataDoner(t *testing.T) {
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("bu json degil"))
	}))
	defer sunucu.Close()

	k := &KatalogKaynagi{Adres: sunucu.URL}
	if _, _, _, err := k.Indir(context.Background(), newTestStore(t), false); err == nil {
		t.Error("bozuk json'da hata beklenirdi")
	}
}

func TestKatalogIndirHttpHatasiBildirilir(t *testing.T) {
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer sunucu.Close()

	k := &KatalogKaynagi{Adres: sunucu.URL}
	_, _, _, err := k.Indir(context.Background(), newTestStore(t), false)
	if err == nil {
		t.Fatal("404'te hata beklenirdi")
	}
	if !strings.Contains(err.Error(), "404") {
		t.Errorf("hata durum kodunu belirtmeli: %v", err)
	}
}

// Bos katalog, mevcut siniflandirmayi SILMEMELI: sunucu gecici olarak bos
// donerse tum kategori bilgisini kaybetmek kabul edilemez.
func TestKatalogBosCevapMevcutVeriyiSilmez(t *testing.T) {
	s := newTestStore(t)
	_ = s.KategoriYaz([]KategoriGirdisi{{Domain: "a.com", Kategori: "oyun"}}, KaynakGomulu)

	sunucu := sahteKatalog(t, map[string]any{"blocked_services": []any{}})
	defer sunucu.Close()

	k := &KatalogKaynagi{Adres: sunucu.URL}
	servisler, girdiler, _, err := k.Indir(context.Background(), s, false)
	if err != nil {
		t.Fatalf("Indir: %v", err)
	}
	if _, err := s.KatalogIceAktar(servisler, girdiler); err == nil {
		t.Error("bos katalog reddedilmeliydi")
	}

	mevcut, _, _ := s.KategoriGirdileri(0, 0)
	if len(mevcut) != 1 {
		t.Errorf("mevcut siniflandirma silindi: %+v", mevcut)
	}
}

func TestKatalogIceAktar(t *testing.T) {
	s := newTestStore(t)
	sunucu := sahteKatalog(t, ornekKatalog)
	defer sunucu.Close()

	k := &KatalogKaynagi{Adres: sunucu.URL}
	servisler, girdiler, _, err := k.Indir(context.Background(), s, false)
	if err != nil {
		t.Fatalf("Indir: %v", err)
	}

	n, err := s.KatalogIceAktar(servisler, girdiler)
	if err != nil {
		t.Fatalf("KatalogIceAktar: %v", err)
	}
	if n != len(girdiler) {
		t.Errorf("%d girdi yazildi, %d bekleniyordu", n, len(girdiler))
	}

	mevcut, _, _ := s.KategoriGirdileri(0, 0)
	if len(mevcut) != len(girdiler) {
		t.Errorf("%d girdi var, %d olmaliydi", len(mevcut), len(girdiler))
	}
	for _, g := range mevcut {
		if g.Kaynak != KaynakKatalogAdGuard {
			t.Errorf("%s kaynagi = %q, %q olmaliydi", g.Domain, g.Kaynak, KaynakKatalogAdGuard)
		}
	}
}

// AdGuard'in ISTISNA (allowlist, "@@") ve KOZMETIK ("##", "#@#", "#$#",
// "#?#") kural sozdizimleri DOMAIN BLOK ETMEZ -- istisna "bunu ENGELLEME"
// demek (tersi), kozmetik ise yalniz sayfa ogesi gizler/gosterir. Ikisi
// de bugun yanlislikla "alan adi" gibi ayristirilip siniflandirmaya
// giriyordu.
func TestKuralindanAlanAdiIstisnaVeKozmetikKurallariAtlar(t *testing.T) {
	testler := map[string]string{
		"@@||ornek.com^":           "",
		"@@||ornek.com^$important": "",
		"example.com##.reklam":     "",
		"example.com#@#.reklam":    "",
		"example.com#$#body{}":     "",
		"example.com#?#.reklam":    "",
	}
	for girdi, beklenen := range testler {
		if got := kuralindanAlanAdi(girdi); got != beklenen {
			t.Errorf("kuralindanAlanAdi(%q) = %q, beklenen %q", girdi, got, beklenen)
		}
	}
}

// Uctan uca: bir servisin kurallari hem GERCEK bir engelleme kurali hem
// istisna/kozmetik "curup" kurallari icerdiginde, yalniz gercek alan adi
// siniflandirmaya girmeli.
//
// Istisna kurali BILEREK yolsuz yazildi ("@@||gercekservis.com^", DEGIL
// "@@||gercekservis.com/yol^"): yollu hali zaten var olan "/" filtresine
// takilirdi, bu test ozellikle "@@" onekinin KENDI BASINA yakalandigini
// kanitlamali. Kozmetik kural da BASKA bir alan adi hedefliyor
// ("baskadomain.net") ki kirli sonuc GERCEK kuralinkiyle CAKISIP hatayi
// gizlemesin.
func TestKatalogIceAktarIstisnaVeKozmetikKurallariAtlar(t *testing.T) {
	s := newTestStore(t)
	karisikKatalog := map[string]any{
		"blocked_services": []map[string]any{
			{"id": "karisik", "name": "Karisik", "group": "social_network",
				"rules": []string{
					"||gercekservis.com^",
					"@@||gercekservis.com^",
					"baskadomain.net##.reklam-alani",
				}},
		},
	}
	sunucu := sahteKatalog(t, karisikKatalog)
	defer sunucu.Close()

	k := &KatalogKaynagi{Adres: sunucu.URL}
	servisler, girdiler, _, err := k.Indir(context.Background(), s, false)
	if err != nil {
		t.Fatalf("Indir: %v", err)
	}
	if _, err := s.KatalogIceAktar(servisler, girdiler); err != nil {
		t.Fatalf("KatalogIceAktar: %v", err)
	}

	mevcut, _, _ := s.KategoriGirdileri(0, 0)
	if len(mevcut) != 1 || mevcut[0].Domain != "gercekservis.com" {
		t.Errorf("siniflandirma = %+v, yalniz \"gercekservis.com\" olmaliydi", mevcut)
	}
}

// "~" negasyon oneki ve ":port" eki KURALINDANALANADI SEVIYESINDE ayrica
// islenmiyor -- bunlar zaten Grup 0'in paylasilan dogrulamasindan
// (hedefiNormallestir, KategoriYaz icinde cagriliyor) geciyor: "~" iceren
// bir hedef idna tarafindan REDDEDILIYOR (izinsiz karakter), ":port" ise
// hostCikar tarafindan SESSIZCE ATILIYOR (net/url ana bilgisayar adini
// porttan ayikliyor). Bu test o paylasilan savunmanin katalog ithalati
// icin de calistigini KANITLIYOR -- kuralindanAlanAdi'nin KENDISI bu
// karakterleri ELEMIYOR, bir alt katman eliyor.
func TestKatalogIceAktarTildeVePortluHedefleriDogruIsler(t *testing.T) {
	s := newTestStore(t)
	katalog := map[string]any{
		"blocked_services": []map[string]any{
			{"id": "karisik2", "name": "Karisik2", "group": "social_network",
				"rules": []string{
					"||servis.com^",
					"~digerdomain.com",
					"||portluservis.com:8080^",
				}},
		},
	}
	sunucu := sahteKatalog(t, katalog)
	defer sunucu.Close()

	k := &KatalogKaynagi{Adres: sunucu.URL}
	servisler, girdiler, _, err := k.Indir(context.Background(), s, false)
	if err != nil {
		t.Fatalf("Indir: %v", err)
	}
	if _, err := s.KatalogIceAktar(servisler, girdiler); err != nil {
		t.Fatalf("KatalogIceAktar: %v", err)
	}

	mevcut, _, _ := s.KategoriGirdileri(0, 0)
	alanlar := map[string]bool{}
	for _, g := range mevcut {
		alanlar[g.Domain] = true
	}
	if !alanlar["servis.com"] {
		t.Error("servis.com siniflandirmaya girmedi")
	}
	if !alanlar["portluservis.com"] {
		t.Errorf("portluservis.com (port temizlenmis hali) siniflandirmaya girmedi: %+v", mevcut)
	}
	if alanlar["digerdomain.com"] || alanlar["~digerdomain.com"] {
		t.Errorf("tilde onekli hedef sizdi: %+v", mevcut)
	}
	if len(mevcut) != 2 {
		t.Errorf("%d girdi var, 2 olmaliydi: %+v", len(mevcut), mevcut)
	}
}

// Ikinci Indir cagrisi (force=false), sunucu ETag DEGISMEDIYSE 304
// alip degisti=false donmeli -- govde INDIRILMEMIS/COZULMEMIS olmali.
func TestKatalogIndirEtagDegismediyseIkinciCagriAtlar(t *testing.T) {
	s := newTestStore(t)
	istekSayisi := 0
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		istekSayisi++
		if r.Header.Get("If-None-Match") == "sabit-etag" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", "sabit-etag")
		_ = json.NewEncoder(w).Encode(ornekKatalog)
	}))
	defer sunucu.Close()

	k := &KatalogKaynagi{Adres: sunucu.URL}
	servisler1, _, degisti1, err := k.Indir(context.Background(), s, false)
	if err != nil {
		t.Fatalf("ilk Indir: %v", err)
	}
	if !degisti1 || len(servisler1) == 0 {
		t.Fatalf("ilk cagri degisti=true + dolu sonuc donmeliydi: degisti=%v servisler=%+v", degisti1, servisler1)
	}

	servisler2, girdiler2, degisti2, err := k.Indir(context.Background(), s, false)
	if err != nil {
		t.Fatalf("ikinci Indir: %v", err)
	}
	if degisti2 || servisler2 != nil || girdiler2 != nil {
		t.Errorf("ikinci cagri (etag degismedi) degisti=false + bos sonuc donmeliydi: degisti=%v servisler=%+v", degisti2, servisler2)
	}
	if istekSayisi != 2 {
		t.Errorf("sunucuya %d istek atildi, 2 bekleniyordu", istekSayisi)
	}
}

// --------------------------------------------------------------------
// katalogmeta_test.go
// --------------------------------------------------------------------

// sahteEtagSunucu: her istekte If-None-Match'i "v1" ile karsilastirir --
// eslesirse 304, aksi halde ETag: v1 basligiyla 200 + govde doner.
func sahteEtagSunucu(t *testing.T, govde string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == "v1" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", "v1")
		_, _ = w.Write([]byte(govde))
	}))
}

func TestConditionalGetIlkCagridaKosulsuzIndirirVeOnbellekler(t *testing.T) {
	s := newTestStore(t)
	sunucu := sahteEtagSunucu(t, "merhaba")
	defer sunucu.Close()

	govde, degisti, err := s.ConditionalGet(context.Background(), nil, sunucu.URL, "test_kaynak", 1<<20, false)
	if err != nil {
		t.Fatalf("ConditionalGet: %v", err)
	}
	if !degisti || string(govde) != "merhaba" {
		t.Errorf("degisti=%v govde=%q, degisti=true govde=merhaba bekleniyordu", degisti, govde)
	}

	etag, _, bulundu, err := s.katalogMetaOku(sunucu.URL)
	if err != nil || !bulundu || etag != "v1" {
		t.Errorf("katalog_meta yazilmamis: etag=%q bulundu=%v err=%v", etag, bulundu, err)
	}
}

func TestConditionalGetIkinciCagridaEtagIleDegismediyseAtlar(t *testing.T) {
	s := newTestStore(t)
	sunucu := sahteEtagSunucu(t, "merhaba")
	defer sunucu.Close()

	if _, _, err := s.ConditionalGet(context.Background(), nil, sunucu.URL, "test_kaynak", 1<<20, false); err != nil {
		t.Fatalf("ilk ConditionalGet: %v", err)
	}

	govde, degisti, err := s.ConditionalGet(context.Background(), nil, sunucu.URL, "test_kaynak", 1<<20, false)
	if err != nil {
		t.Fatalf("ikinci ConditionalGet: %v", err)
	}
	if degisti || govde != nil {
		t.Errorf("degisti=%v govde=%q, degisti=false govde=nil bekleniyordu (304 atlanmadi)", degisti, govde)
	}
}

func TestConditionalGetForceKosulsuzIndirir(t *testing.T) {
	s := newTestStore(t)
	sunucu := sahteEtagSunucu(t, "merhaba")
	defer sunucu.Close()

	if _, _, err := s.ConditionalGet(context.Background(), nil, sunucu.URL, "test_kaynak", 1<<20, false); err != nil {
		t.Fatalf("ilk ConditionalGet: %v", err)
	}

	govde, degisti, err := s.ConditionalGet(context.Background(), nil, sunucu.URL, "test_kaynak", 1<<20, true)
	if err != nil {
		t.Fatalf("force ConditionalGet: %v", err)
	}
	if !degisti || string(govde) != "merhaba" {
		t.Errorf("force=true iken degisti=%v govde=%q, degisti=true govde=merhaba bekleniyordu (304'e ragmen)", degisti, govde)
	}
}

func TestConditionalGetHataliSunucuHataDoner(t *testing.T) {
	s := newTestStore(t)
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer sunucu.Close()

	if _, _, err := s.ConditionalGet(context.Background(), nil, sunucu.URL, "test_kaynak", 1<<20, false); err == nil {
		t.Error("HTTP 500 icin hata beklenirdi")
	}
}

// --------------------------------------------------------------------
// katalogmetarules_test.go
// --------------------------------------------------------------------

func sahteMetaRulesSunucu(t *testing.T, dosyalar map[string]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dosya := strings.TrimPrefix(r.URL.Path, "/")
		icerik, ok := dosyalar[dosya]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(icerik))
	}))
}

// v2fly'in TERSI sozdizimi: onek YOK = tam eslesme, "+." oneki = alan
// adi + alt alan adlari. kategori_domain'de satir-basina esleme ayrimi
// olmadigi icin ikisi de sonucta AYNI sekilde (temizlenmis domain
// string'i olarak) saklanir.
func TestMetaRulesIndirVeCozumle(t *testing.T) {
	sunucu := sahteMetaRulesSunucu(t, map[string]string{
		"category-ai-chat-!cn.list": "openaiapi-site.azureedge.net\n# yorum satiri\n+.chatgpt.com\n+.openai.com\n",
		"category-games-!cn.list":   "a.ppy.sh\n+.steampowered.com\n",
	})
	defer sunucu.Close()

	k := &MetaRulesKaynagi{Taban: sunucu.URL + "/"}
	girdiler, err := k.Indir(context.Background(), newTestStore(t), false)
	if err != nil {
		t.Fatalf("Indir: %v", err)
	}

	kategoriler := map[string]string{}
	for _, g := range girdiler {
		kategoriler[g.Domain] = g.Kategori
	}
	beklenen := map[string]string{
		"openaiapi-site.azureedge.net": "ai_araclari",
		"chatgpt.com":                  "ai_araclari", // "+." onekinin temizlenmis hali
		"openai.com":                   "ai_araclari",
		"a.ppy.sh":                     "oyun",
		"steampowered.com":             "oyun",
	}
	for domain, kat := range beklenen {
		if kategoriler[domain] != kat {
			t.Errorf("%s kategorisi = %q, %q bekleniyordu", domain, kategoriler[domain], kat)
		}
	}
	if len(girdiler) != len(beklenen) {
		t.Errorf("%d girdi dondu, %d bekleniyordu (yorum satiri atlanmali): %+v", len(girdiler), len(beklenen), girdiler)
	}
}

// Dosya duzeyinde hata izolasyonu: HaGeZiKaynagi ile AYNI ilke.
func TestMetaRulesIndirTekDosyaBasarisizOlsaDaDigeriniDoner(t *testing.T) {
	sunucu := sahteMetaRulesSunucu(t, map[string]string{
		"category-ai-chat-!cn.list": "+.openai.com\n",
		// category-games-!cn.list KASITLI OLARAK haritada yok -- 404.
	})
	defer sunucu.Close()

	k := &MetaRulesKaynagi{Taban: sunucu.URL + "/"}
	girdiler, err := k.Indir(context.Background(), newTestStore(t), false)
	if err == nil {
		t.Fatal("bir dosya basarisizken hata beklenirdi")
	}

	kategoriler := map[string]string{}
	for _, g := range girdiler {
		kategoriler[g.Domain] = g.Kategori
	}
	if kategoriler["openai.com"] != "ai_araclari" {
		t.Errorf("basarili dosyanin sonucu kayip: %+v", girdiler)
	}
}

// ETag/conditional-GET: degismeyen dosya ikinci cagrida girdi uretmemeli.
func TestMetaRulesIndirEtagDegismediyseIkinciCagridaAtlar(t *testing.T) {
	s := newTestStore(t)
	dosyalar := map[string]string{
		"category-ai-chat-!cn.list": "+.openai.com\n",
		"category-games-!cn.list":   "+.steampowered.com\n",
	}
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dosya := strings.TrimPrefix(r.URL.Path, "/")
		etag := "etag-" + dosya
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		_, _ = w.Write([]byte(dosyalar[dosya]))
	}))
	defer sunucu.Close()

	k := &MetaRulesKaynagi{Taban: sunucu.URL + "/"}
	girdiler1, err := k.Indir(context.Background(), s, false)
	if err != nil {
		t.Fatalf("ilk Indir: %v", err)
	}
	if len(girdiler1) != 2 {
		t.Fatalf("ilk cagri %d girdi dondu, 2 bekleniyordu", len(girdiler1))
	}

	girdiler2, err := k.Indir(context.Background(), s, false)
	if err != nil {
		t.Fatalf("ikinci Indir: %v", err)
	}
	if len(girdiler2) != 0 {
		t.Errorf("ikinci cagri (hicbir dosya degismedi) %d girdi dondu, 0 bekleniyordu", len(girdiler2))
	}
}

func TestMetaRulesGovdesiniAyristirYorumVeBosSatirlariAtlar(t *testing.T) {
	govde := []byte("# yorum\n\n   \nornek.com\n+.alt.ornek.com\n")
	girdiler := metaRulesGovdesiniAyristir(govde, "test_kategori")
	if len(girdiler) != 2 {
		t.Fatalf("%d girdi dondu, 2 bekleniyordu: %+v", len(girdiler), girdiler)
	}
	if girdiler[0].Domain != "ornek.com" || girdiler[1].Domain != "alt.ornek.com" {
		t.Errorf("girdiler yanlis: %+v", girdiler)
	}
}

// --------------------------------------------------------------------
// katalogv2fly_test.go
// --------------------------------------------------------------------

// KullanimdakiServisler, hicbir kuralla bagi olmayan servisleri
// DISLAMALI -- v2fly zenginlestirmesini gereksiz yere buyutmesinler diye.
func TestKullanimdakiServislerFiltrelenmisKumeDoner(t *testing.T) {
	s := newTestStore(t)
	if err := s.ServisYaz([]Servis{
		{ID: "netflix", Ad: "Netflix", Kategori: "video_yayin"},      // dogrudan "benzeri" kurali
		{ID: "spotify", Ad: "Spotify", Kategori: "video_yayin"},      // "servis" kurali
		{ID: "twitch", Ad: "Twitch", Kategori: "video_yayin"},        // kategori kurali uzerinden (dolayli)
		{ID: "kullanilmayan", Ad: "Kullanilmayan", Kategori: "oyun"}, // hicbir kurala baglanmiyor
	}, KaynakGomulu); err != nil {
		t.Fatalf("ServisYaz: %v", err)
	}

	if _, err := s.KuralEkle(Kural{HedefTipi: "domain", Hedef: "netflix", Esleme: "benzeri", Aksiyon: "block"}); err != nil {
		t.Fatalf("KuralEkle (benzeri): %v", err)
	}
	if _, err := s.KuralEkle(Kural{HedefTipi: "servis", Hedef: "spotify", Aksiyon: "block"}); err != nil {
		t.Fatalf("KuralEkle (servis): %v", err)
	}
	if _, err := s.KuralEkle(Kural{HedefTipi: "kategori", Hedef: "video_yayin", Aksiyon: "watch"}); err != nil {
		t.Fatalf("KuralEkle (kategori): %v", err)
	}

	kullanimda, err := s.KullanimdakiServisler()
	if err != nil {
		t.Fatalf("KullanimdakiServisler: %v", err)
	}
	bulunan := map[string]bool{}
	for _, sv := range kullanimda {
		bulunan[sv.ID] = true
	}
	// netflix + spotify dogrudan, twitch kategori kurali (video_yayin)
	// uzerinden dolayli olarak kullanimda sayilmali.
	for _, beklenen := range []string{"netflix", "spotify", "twitch"} {
		if !bulunan[beklenen] {
			t.Errorf("%q kullanimda sayilmadi: %+v", beklenen, kullanimda)
		}
	}
	if bulunan["kullanilmayan"] {
		t.Errorf("hicbir kurala bagli olmayan servis kullanimda sayildi: %+v", kullanimda)
	}
}

func TestV2flyGetirGecerliSatirlariAyiklar(t *testing.T) {
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/netflix" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`# yorum satiri
netflix.com
full:netflix.com.edgesuite.net
regexp:(^|\.)apiproxy\.amazonaws\.com$
keyword:netflixdnstest
include:baska-dosya

fast.com
`))
	}))
	defer sunucu.Close()

	k := &V2flyKaynagi{Taban: sunucu.URL + "/"}
	alanlar, err := k.Getir(context.Background(), "netflix")
	if err != nil {
		t.Fatalf("Getir: %v", err)
	}

	beklenen := map[string]bool{"netflix.com": true, "netflix.com.edgesuite.net": true, "fast.com": true}
	if len(alanlar) != len(beklenen) {
		t.Fatalf("beklenmeyen alan adi sayisi: %v", alanlar)
	}
	for _, a := range alanlar {
		if !beklenen[a] {
			t.Errorf("beklenmeyen alan adi: %q (regexp/keyword/include atlanmis olmali)", a)
		}
	}
}

func TestV2flyGetir404IseServisYokDoner(t *testing.T) {
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer sunucu.Close()

	k := &V2flyKaynagi{Taban: sunucu.URL + "/"}
	_, err := k.Getir(context.Background(), "hic-bilinmeyen-servis")
	if err != ErrV2flyServisYok {
		t.Errorf("hata = %v, ErrV2flyServisYok bekleniyordu", err)
	}
}

func TestV2flyZenginlestirBilinenServisleriGenisletir(t *testing.T) {
	s := newTestStore(t)

	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/netflix":
			_, _ = w.Write([]byte("netflix.com\nfast.com\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer sunucu.Close()

	servisler := []Servis{
		{ID: "netflix", Ad: "Netflix", Kategori: "video_yayin"},
		{ID: "bilinmeyen-servis", Ad: "Bilinmeyen", Kategori: "video_yayin"}, // v2fly'da yok -- sessizce atlanmali
	}

	sayi, err := s.V2flyZenginlestir(context.Background(), &V2flyKaynagi{Taban: sunucu.URL + "/"}, servisler)
	if err != nil {
		t.Fatalf("V2flyZenginlestir: %v", err)
	}
	if sayi != 2 {
		t.Errorf("sayi = %d, 2 bekleniyordu (netflix.com + fast.com)", sayi)
	}

	girdiler, _, err := s.KategoriGirdileri(0, 0)
	if err != nil {
		t.Fatalf("KategoriGirdileri: %v", err)
	}
	bulunan := map[string]string{}
	for _, g := range girdiler {
		bulunan[g.Domain] = g.Kaynak
	}
	if bulunan["netflix.com"] != KaynakKatalogV2fly || bulunan["fast.com"] != KaynakKatalogV2fly {
		t.Errorf("beklenmeyen girdiler: %+v", girdiler)
	}
}

// v2fly, kullanicinin "elle" duzelttigi bir domain'in UZERINE YAZMAMALI --
// katalog.go'daki AYNI oncelik ilkesi (elle > katalog > gomulu).
func TestV2flyZenginlestirElleKaydinUstuneYazmaz(t *testing.T) {
	s := newTestStore(t)
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "netflix.com", Kategori: "elle_duzeltilmis_kategori"},
	}, KaynakElle); err != nil {
		t.Fatalf("KategoriYaz: %v", err)
	}

	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("netflix.com\n"))
	}))
	defer sunucu.Close()

	if _, err := s.V2flyZenginlestir(context.Background(),
		&V2flyKaynagi{Taban: sunucu.URL + "/"},
		[]Servis{{ID: "netflix", Kategori: "video_yayin"}}); err != nil {
		t.Fatalf("V2flyZenginlestir: %v", err)
	}

	girdiler, _, _ := s.KategoriGirdileri(0, 0)
	if len(girdiler) != 1 || girdiler[0].Kategori != "elle_duzeltilmis_kategori" {
		t.Errorf("elle kaydin uzerine yazilmis: %+v", girdiler)
	}
}

// --------------------------------------------------------------------
// katalughagezi_test.go
// --------------------------------------------------------------------

func sahteHaGeZiSunucu(t *testing.T, dosyalar map[string]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dosya := strings.TrimPrefix(r.URL.Path, "/")
		icerik, ok := dosyalar[dosya]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(icerik))
	}))
}

func TestHaGeZiIndirVeCozumle(t *testing.T) {
	sunucu := sahteHaGeZiSunucu(t, map[string]string{
		"doh.txt":              "||doh.ornek.com^\n! yorum satiri\n||doh2.ornek.com^$important\n",
		"native.samsung.txt":   "||telemetri.samsung.ornek.com^\n",
		"native.xiaomi.txt":    "||telemetri.xiaomi.ornek.com^\n",
		"native.winoffice.txt": "||telemetri.office.ornek.com^\n",
		"native.apple.txt":     "||telemetri.apple.ornek.com^\n",
	})
	defer sunucu.Close()

	k := &HaGeZiKaynagi{Taban: sunucu.URL + "/"}
	girdiler, err := k.Indir(context.Background(), newTestStore(t), false)
	if err != nil {
		t.Fatalf("Indir: %v", err)
	}

	kategoriler := map[string]string{}
	for _, g := range girdiler {
		kategoriler[g.Domain] = g.Kategori
	}
	beklenen := map[string]string{
		"doh.ornek.com":               "sifreli_dns",
		"doh2.ornek.com":              "sifreli_dns", // $important modifier'i dogru ayristirilmali
		"telemetri.samsung.ornek.com": "cihaz_telemetri",
		"telemetri.xiaomi.ornek.com":  "cihaz_telemetri",
		"telemetri.office.ornek.com":  "cihaz_telemetri",
		"telemetri.apple.ornek.com":   "cihaz_telemetri",
	}
	for domain, kat := range beklenen {
		if kategoriler[domain] != kat {
			t.Errorf("%s kategorisi = %q, %q bekleniyordu", domain, kategoriler[domain], kat)
		}
	}
	if len(girdiler) != len(beklenen) {
		t.Errorf("%d girdi dondu, %d bekleniyordu (yorum satiri atlanmali): %+v", len(girdiler), len(beklenen), girdiler)
	}
}

// Dosya duzeyinde hata izolasyonu: bir dosya basarisiz olsa da
// digerleri denenmeli, kismi sonuc + birlestirilmis hata donmeli.
func TestHaGeZiIndirTekDosyaBasarisizOlsaDaDigerleriniDoner(t *testing.T) {
	sunucu := sahteHaGeZiSunucu(t, map[string]string{
		"doh.txt":           "||doh.ornek.com^\n",
		"native.xiaomi.txt": "||telemetri.xiaomi.ornek.com^\n",
		// native.samsung.txt, native.winoffice.txt, native.apple.txt
		// KASITLI OLARAK haritada yok -- sahte sunucu bunlara 404 doner.
	})
	defer sunucu.Close()

	k := &HaGeZiKaynagi{Taban: sunucu.URL + "/"}
	girdiler, err := k.Indir(context.Background(), newTestStore(t), false)
	if err == nil {
		t.Fatal("bazi dosyalar basarisizken hata beklenirdi")
	}

	kategoriler := map[string]string{}
	for _, g := range girdiler {
		kategoriler[g.Domain] = g.Kategori
	}
	if kategoriler["doh.ornek.com"] != "sifreli_dns" {
		t.Errorf("basarili dosyanin (doh.txt) sonucu kayip: %+v", girdiler)
	}
	if kategoriler["telemetri.xiaomi.ornek.com"] != "cihaz_telemetri" {
		t.Errorf("basarili dosyanin (native.xiaomi.txt) sonucu kayip: %+v", girdiler)
	}
}

// Bir dosyanin ETag'i DEGISMEDIYSE (304), o dosyanin girdileri ikinci
// cagrida DONMEMELI -- digerlerinin (degisen ya da ilk kez indirilen)
// girdileri yine gelmeli.
func TestHaGeZiIndirEtagDegismeyenDosyayiIkinciCagridaAtlar(t *testing.T) {
	s := newTestStore(t)
	dosyalar := map[string]string{
		"doh.txt":              "||doh.ornek.com^\n",
		"native.samsung.txt":   "||telemetri.samsung.ornek.com^\n",
		"native.xiaomi.txt":    "||telemetri.xiaomi.ornek.com^\n",
		"native.winoffice.txt": "||telemetri.office.ornek.com^\n",
		"native.apple.txt":     "||telemetri.apple.ornek.com^\n",
	}
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dosya := strings.TrimPrefix(r.URL.Path, "/")
		etag := "etag-" + dosya
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		_, _ = w.Write([]byte(dosyalar[dosya]))
	}))
	defer sunucu.Close()

	k := &HaGeZiKaynagi{Taban: sunucu.URL + "/"}
	girdiler1, err := k.Indir(context.Background(), s, false)
	if err != nil {
		t.Fatalf("ilk Indir: %v", err)
	}
	if len(girdiler1) != 5 {
		t.Fatalf("ilk cagri %d girdi dondu, 5 bekleniyordu: %+v", len(girdiler1), girdiler1)
	}

	girdiler2, err := k.Indir(context.Background(), s, false)
	if err != nil {
		t.Fatalf("ikinci Indir: %v", err)
	}
	if len(girdiler2) != 0 {
		t.Errorf("ikinci cagri (hicbir dosya degismedi) %d girdi dondu, 0 bekleniyordu: %+v", len(girdiler2), girdiler2)
	}
}

func TestHaGeZiIndirTumDosyalarBasarisizsaBosVeHataDoner(t *testing.T) {
	sunucu := sahteHaGeZiSunucu(t, map[string]string{}) // hepsi 404
	defer sunucu.Close()

	k := &HaGeZiKaynagi{Taban: sunucu.URL + "/"}
	girdiler, err := k.Indir(context.Background(), newTestStore(t), false)
	if err == nil {
		t.Fatal("tum dosyalar basarisizken hata beklenirdi")
	}
	if len(girdiler) != 0 {
		t.Errorf("%d girdi dondu, 0 bekleniyordu: %+v", len(girdiler), girdiler)
	}
}

// --------------------------------------------------------------------
// katalogturkadfilter_test.go
// --------------------------------------------------------------------

// TurkAdfilterKaynagi tek dosyalik (AdGuard/KatalogKaynagi ile ayni
// sekilli), HaGeZi'nin coklu-dosya deseninden farkli -- testler de buna
// gore AdGuard'in ConditionalGet testleriyle AYNI sekle sahip.

func TestTurkAdfilterIndirVeCozumle(t *testing.T) {
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("||reklam.ornek.com^\n! yorum satiri\n||izleyici.ornek.com^$important\n"))
	}))
	defer sunucu.Close()

	k := &TurkAdfilterKaynagi{Taban: sunucu.URL + "/"}
	girdiler, err := k.Indir(context.Background(), newTestStore(t), false)
	if err != nil {
		t.Fatalf("Indir: %v", err)
	}

	kategoriler := map[string]string{}
	for _, g := range girdiler {
		kategoriler[g.Domain] = g.Kategori
	}
	beklenen := map[string]string{
		"reklam.ornek.com":   "reklam_takip",
		"izleyici.ornek.com": "reklam_takip", // $important modifier'i dogru ayristirilmali
	}
	for domain, kat := range beklenen {
		if kategoriler[domain] != kat {
			t.Errorf("%s kategorisi = %q, %q bekleniyordu", domain, kategoriler[domain], kat)
		}
	}
	if len(girdiler) != len(beklenen) {
		t.Errorf("%d girdi dondu, %d bekleniyordu (yorum satiri atlanmali): %+v", len(girdiler), len(beklenen), girdiler)
	}
}

// ETag DEGISMEDIYSE (304), ikinci cagrida BOS girdi + hatasiz donmeli --
// onbellek gecerli, yeniden yazmaya gerek yok.
func TestTurkAdfilterIndirEtagDegismeyenIkinciCagridaBosDoner(t *testing.T) {
	s := newTestStore(t)
	icerik := "||reklam.ornek.com^\n"
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == "sabit-etag" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", "sabit-etag")
		_, _ = w.Write([]byte(icerik))
	}))
	defer sunucu.Close()

	k := &TurkAdfilterKaynagi{Taban: sunucu.URL + "/"}
	girdiler1, err := k.Indir(context.Background(), s, false)
	if err != nil {
		t.Fatalf("ilk Indir: %v", err)
	}
	if len(girdiler1) != 1 {
		t.Fatalf("ilk cagri %d girdi dondu, 1 bekleniyordu: %+v", len(girdiler1), girdiler1)
	}

	girdiler2, err := k.Indir(context.Background(), s, false)
	if err != nil {
		t.Fatalf("ikinci Indir: %v", err)
	}
	if len(girdiler2) != 0 {
		t.Errorf("ikinci cagri (degismedi) %d girdi dondu, 0 bekleniyordu: %+v", len(girdiler2), girdiler2)
	}
}

func TestTurkAdfilterIndirSunucuHatasindaHataDoner(t *testing.T) {
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer sunucu.Close()

	k := &TurkAdfilterKaynagi{Taban: sunucu.URL + "/"}
	girdiler, err := k.Indir(context.Background(), newTestStore(t), false)
	if err == nil {
		t.Fatal("sunucu hatasinda hata beklenirdi")
	}
	if len(girdiler) != 0 {
		t.Errorf("%d girdi dondu, 0 bekleniyordu: %+v", len(girdiler), girdiler)
	}
}

// --------------------------------------------------------------------
// kategori_test.go
// --------------------------------------------------------------------

func TestKategoriEkleVeAra(t *testing.T) {
	s := newTestStore(t)

	err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "instagram.com", Kategori: "sosyal_medya", ServisID: "instagram"},
		{Domain: "cdninstagram.com", Kategori: "sosyal_medya", ServisID: "instagram"},
	}, KaynakGomulu)
	if err != nil {
		t.Fatalf("KategoriYaz: %v", err)
	}

	girdiler, _, err := s.KategoriGirdileri(0, 0)
	if err != nil {
		t.Fatalf("KategoriGirdileri: %v", err)
	}
	if len(girdiler) != 2 {
		t.Fatalf("%d girdi dondu, 2 bekleniyordu", len(girdiler))
	}
	if girdiler[0].Kategori != "sosyal_medya" || girdiler[0].ServisID != "instagram" {
		t.Errorf("girdi yanlis: %+v", girdiler[0])
	}
}

// KategoriGirdileri SAYFALAMA: limit>0 verildiginde yalnizca o sayfa
// donmeli, "toplam" ise SAYFADAN BAGIMSIZ tum satir sayisini vermeli --
// panel "Sınıflandırma" tablosu sonsuz kaydirma icin bu ayrimi kullaniyor
// (bkz. controlpanel/kategori.go).
func TestKategoriGirdileriSayfalar(t *testing.T) {
	s := newTestStore(t)

	girdiler := make([]KategoriGirdisi, 0, 5)
	for i := 0; i < 5; i++ {
		girdiler = append(girdiler, KategoriGirdisi{
			Domain:   string(rune('a'+i)) + ".com",
			Kategori: "oyun",
		})
	}
	if err := s.KategoriYaz(girdiler, KaynakGomulu); err != nil {
		t.Fatalf("KategoriYaz: %v", err)
	}

	sayfa1, toplam, err := s.KategoriGirdileri(2, 0)
	if err != nil {
		t.Fatalf("KategoriGirdileri (sayfa 1): %v", err)
	}
	if toplam != 5 {
		t.Fatalf("toplam = %d, 5 olmaliydi", toplam)
	}
	if len(sayfa1) != 2 {
		t.Fatalf("sayfa1 %d girdi dondu, 2 olmaliydi", len(sayfa1))
	}
	if sayfa1[0].Domain != "a.com" || sayfa1[1].Domain != "b.com" {
		t.Errorf("sayfa1 sirasi yanlis: %+v", sayfa1)
	}

	sayfa2, toplam2, err := s.KategoriGirdileri(2, 2)
	if err != nil {
		t.Fatalf("KategoriGirdileri (sayfa 2): %v", err)
	}
	if toplam2 != 5 {
		t.Fatalf("toplam2 = %d, 5 olmaliydi", toplam2)
	}
	if len(sayfa2) != 2 || sayfa2[0].Domain != "c.com" || sayfa2[1].Domain != "d.com" {
		t.Errorf("sayfa2 yanlis: %+v", sayfa2)
	}

	// Son sayfa, kalan tek satiri donmeli (2 istense de).
	sayfa3, _, err := s.KategoriGirdileri(2, 4)
	if err != nil {
		t.Fatalf("KategoriGirdileri (sayfa 3): %v", err)
	}
	if len(sayfa3) != 1 || sayfa3[0].Domain != "e.com" {
		t.Errorf("son sayfa yanlis: %+v", sayfa3)
	}

	// limit<=0 sinirsiz: eski davranis, tum girdileri doner.
	tumu, toplam3, err := s.KategoriGirdileri(0, 0)
	if err != nil {
		t.Fatalf("KategoriGirdileri (sinirsiz): %v", err)
	}
	if len(tumu) != 5 || toplam3 != 5 {
		t.Fatalf("sinirsiz cagri %d girdi/%d toplam dondu, 5/5 olmaliydi", len(tumu), toplam3)
	}
}

// ONCELIK KURALI: dusuk oncelikli bir kaynak, yuksek oncelikli bir satirin
// UZERINE YAZAMAZ. Kullanici bir alan adini elle duzelttikten sonra katalog
// yeniden indirildiginde duzeltmesi KORUNMALI -- aksi halde her senkronda
// ayni duzeltmeyi tekrar yapmak gerekirdi.
func TestKategoriYazDusukOncelikYuksegiEzmez(t *testing.T) {
	s := newTestStore(t)

	// Kullanici elle duzeltti.
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "ornek.com", Kategori: "egitim"},
	}, KaynakElle); err != nil {
		t.Fatalf("elle yazim: %v", err)
	}

	// Katalog senkronu ayni alan adini baska bir kategoriye koymak istiyor.
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "ornek.com", Kategori: "oyun"},
	}, KaynakKatalogAdGuard); err != nil {
		t.Fatalf("katalog yazimi: %v", err)
	}

	girdiler, _, _ := s.KategoriGirdileri(0, 0)
	if len(girdiler) != 1 {
		t.Fatalf("%d girdi, 1 olmaliydi", len(girdiler))
	}
	if girdiler[0].Kategori != "egitim" {
		t.Errorf("kategori = %q, elle duzeltme korunmaliydi", girdiler[0].Kategori)
	}
}

// Yuksek oncelikli kaynak dusugu EZEBILIR: kullanici katalogdan gelen bir
// siniflandirmayi duzeltebilmeli.
func TestKategoriYazYuksekOncelikDusuguEzer(t *testing.T) {
	s := newTestStore(t)

	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "ornek.com", Kategori: "oyun"},
	}, KaynakKatalogAdGuard); err != nil {
		t.Fatalf("katalog yazimi: %v", err)
	}
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "ornek.com", Kategori: "egitim"},
	}, KaynakElle); err != nil {
		t.Fatalf("elle yazim: %v", err)
	}

	girdiler, _, _ := s.KategoriGirdileri(0, 0)
	if girdiler[0].Kategori != "egitim" {
		t.Errorf("kategori = %q, elle duzeltme kazanmaliydi", girdiler[0].Kategori)
	}
	if girdiler[0].Kaynak != KaynakElle {
		t.Errorf("kaynak = %q", girdiler[0].Kaynak)
	}
}

// Ayni kaynak kendi kaydini GUNCELLEYEBILIR: katalog yeniden
// indirildiginde bir servisin kategorisi degismis olabilir.
func TestKategoriYazAyniKaynakKendiniGunceller(t *testing.T) {
	s := newTestStore(t)

	_ = s.KategoriYaz([]KategoriGirdisi{{Domain: "a.com", Kategori: "oyun"}}, KaynakKatalogAdGuard)
	_ = s.KategoriYaz([]KategoriGirdisi{{Domain: "a.com", Kategori: "video_yayin"}}, KaynakKatalogAdGuard)

	girdiler, _, _ := s.KategoriGirdileri(0, 0)
	if girdiler[0].Kategori != "video_yayin" {
		t.Errorf("kategori = %q, ayni kaynak kendini guncelleyebilmeliydi", girdiler[0].Kategori)
	}
}

// Alan adi NORMALLESTIRILMELI: kullanici "  INSTAGRAM.com. " yazarsa bu,
// katalogdan gelen "instagram.com" ile AYNI satir olmali. Aksi halde iki
// kayit olusur ve hangisinin gecerli oldugu belirsizlesir.
func TestKategoriYazDomainiNormallestirir(t *testing.T) {
	s := newTestStore(t)

	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "  INSTAGRAM.com. ", Kategori: "sosyal_medya"},
	}, KaynakElle); err != nil {
		t.Fatalf("KategoriYaz: %v", err)
	}

	girdiler, _, _ := s.KategoriGirdileri(0, 0)
	if len(girdiler) != 1 || girdiler[0].Domain != "instagram.com" {
		t.Errorf("normallestirilmemis: %+v", girdiler)
	}
}

// Bos alan adi ya da bos kategori kabul EDILMEMELI: bos alan adi
// domainmatch'te kok dugumu isaretleyip her sorguyu eslestirirdi.
func TestKategoriYazGecersizGirdiyiAtlar(t *testing.T) {
	s := newTestStore(t)

	err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "", Kategori: "sosyal_medya"},
		{Domain: ".", Kategori: "sosyal_medya"},
		{Domain: "gecerli.com", Kategori: ""},
		{Domain: "gecerli.com", Kategori: "oyun"},
	}, KaynakGomulu)
	if err != nil {
		t.Fatalf("KategoriYaz: %v", err)
	}

	girdiler, _, _ := s.KategoriGirdileri(0, 0)
	if len(girdiler) != 1 || girdiler[0].Domain != "gecerli.com" {
		t.Errorf("gecersiz girdiler atlanmadi: %+v", girdiler)
	}
}

func TestServisYazVeListele(t *testing.T) {
	s := newTestStore(t)

	err := s.ServisYaz([]Servis{
		{ID: "instagram", Ad: "Instagram", Kategori: "sosyal_medya"},
		{ID: "youtube", Ad: "YouTube", Kategori: "video_yayin"},
	}, KaynakGomulu)
	if err != nil {
		t.Fatalf("ServisYaz: %v", err)
	}

	servisler, err := s.Servisler()
	if err != nil {
		t.Fatalf("Servisler: %v", err)
	}
	if len(servisler) != 2 {
		t.Fatalf("%d servis, 2 bekleniyordu", len(servisler))
	}
}

// Kategori kumesi degisince surum artmali: dnsfilter bunu izleyip
// siniflandirma trie'sini yeniden kuruyor (kural surumuyle ayni desen).
func TestKategoriSurumuDegisiklikteArtar(t *testing.T) {
	s := newTestStore(t)
	bas := s.KategoriSurumu()

	_ = s.KategoriYaz([]KategoriGirdisi{{Domain: "a.com", Kategori: "oyun"}}, KaynakGomulu)
	if s.KategoriSurumu() <= bas {
		t.Errorf("yazim surumu artirmadi: %d -> %d", bas, s.KategoriSurumu())
	}
}

// Elle konan bir siniflandirma silinebilmeli -- kullanici yanlis
// duzeltmesini geri alabilmeli.
func TestKategoriSil(t *testing.T) {
	s := newTestStore(t)
	_ = s.KategoriYaz([]KategoriGirdisi{{Domain: "a.com", Kategori: "oyun"}}, KaynakElle)

	if err := s.KategoriSil("a.com"); err != nil {
		t.Fatalf("KategoriSil: %v", err)
	}
	girdiler, _, _ := s.KategoriGirdileri(0, 0)
	if len(girdiler) != 0 {
		t.Errorf("silinmedi: %+v", girdiler)
	}
}

func TestKategoriSilOlmayanHataDoner(t *testing.T) {
	s := newTestStore(t)
	if err := s.KategoriSil("yok.com"); err == nil {
		t.Error("olmayan alan adi icin hata beklenirdi")
	}
}

// Bos batch hicbir sey yapmamali ve HATA VERMEMELI: katalog indirme bos
// bir sonuc dondurebilir.
func TestKategoriYazBosBatchGuvenli(t *testing.T) {
	s := newTestStore(t)
	if err := s.KategoriYaz(nil, KaynakKatalogAdGuard); err != nil {
		t.Errorf("bos batch hata verdi: %v", err)
	}
}

// KategoriYaz, hedefin TAMAMI bir public suffix ("edu.tr" gibi) olsa
// bile kabul etmeli: bu, TUM bir ust duzey uzantiyi bir kategoriye
// TOPLU olarak etiketlemek icin mesru bir kullanim (bkz. kategoriler.json
// "edu_tr" servisi). Fiilen ENGELLEME ancak kullanici ayrica
// hedef_tipi="kategori" bir politika kurali eklerse gerceklesir --
// siniflandirma tek basina davranisi degistirmez.
//
// KuralEkle (politika kurali) AYNI degeri REDDETMELI: orada dogrudan bir
// aksiyon (block/deny) bagli ve tum uzantiyi aninda kapatirdi.
func TestKategoriYazPublicSuffixDegeriKabulEderKuralEkleReddeder(t *testing.T) {
	s := newTestStore(t)

	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "edu.tr", Kategori: "egitim"},
	}, KaynakGomulu); err != nil {
		t.Fatalf("KategoriYaz: %v", err)
	}
	girdiler, _, _ := s.KategoriGirdileri(0, 0)
	if len(girdiler) != 1 || girdiler[0].Domain != "edu.tr" {
		t.Errorf("siniflandirma reddedildi/degisti: %+v", girdiler)
	}

	if _, err := s.KuralEkle(Kural{Hedef: "edu.tr", Aksiyon: "block"}); err == nil {
		t.Error("politika kurali 'edu.tr' kabul edildi, reddedilmeliydi")
	}
}

// KategoriGecersizleriTemizle: Grup 0/1 duzeltmelerinden ONCE yazilmis
// bozuk siniflandirma satirlarini (eski AdGuard ayristirici hatasinin
// urettigi "@@ornek.com" gibi cop kayitlar) veritabanindan siler.
// Dogrudan SQL ile yazildi -- KategoriYaz zaten bu girdileri REDDEDIYOR,
// eski/bozuk veriyi simule etmenin tek yolu dogrudan INSERT.
func TestKategoriGecersizleriTemizleBozukKayitlariSiler(t *testing.T) {
	s := newTestStore(t)

	simdi := time.Now()
	bozukVeGecerli := []struct {
		domain string
		bozuk  bool
	}{
		// "@@||ornek.com" -- eski (Grup 1'den ONCEKI) kuralindanAlanAdi'nin
		// "@@||ornek.com^" girdisinden GERCEKTEN uretecegi deger: "||"
		// oneki "@@" ile basladigi icin TrimPrefix'e YAKALANMAZ, sadece
		// sondaki "^" atilir.
		{"@@||ornek.com", true},
		{"ornek.com##.reklam", true},
		{"~digerdomain.com", true},
		{"1.2.3.4", true},
		{"gecerli.com", false},
		{"cdninstagram.com", false},
	}
	for _, g := range bozukVeGecerli {
		if _, err := s.db.Exec(
			`INSERT INTO kategori_domain (domain, kategori, servis_id, kaynak, oncelik, eklendi)
			 VALUES (?, 'sosyal_medya', '', ?, 1, ?)`,
			g.domain, KaynakKatalog, simdi); err != nil {
			t.Fatalf("dogrudan ekleme (%s): %v", g.domain, err)
		}
	}

	silinen, err := s.KategoriGecersizleriTemizle()
	if err != nil {
		t.Fatalf("KategoriGecersizleriTemizle: %v", err)
	}
	if silinen != 4 {
		t.Errorf("silinen = %d, 4 olmaliydi", silinen)
	}

	kalan, _, _ := s.KategoriGirdileri(0, 0)
	if len(kalan) != 2 {
		t.Fatalf("%d girdi kaldi, 2 olmaliydi: %+v", len(kalan), kalan)
	}
	kalanlar := map[string]bool{}
	for _, g := range kalan {
		kalanlar[g.Domain] = true
	}
	if !kalanlar["gecerli.com"] || !kalanlar["cdninstagram.com"] {
		t.Errorf("gecerli kayitlar da silinmis: %+v", kalan)
	}
}

// Idempotent: ikinci cagrida (temizlenecek bir sey kalmayinca) 0 donmeli
// ve gecerli veriye dokunulmamali.
func TestKategoriGecersizleriTemizleIkinciCagridaSifirDoner(t *testing.T) {
	s := newTestStore(t)
	_ = s.KategoriYaz([]KategoriGirdisi{{Domain: "gecerli.com", Kategori: "oyun"}}, KaynakGomulu)

	if _, err := s.KategoriGecersizleriTemizle(); err != nil {
		t.Fatalf("ilk cagri: %v", err)
	}
	ikinci, err := s.KategoriGecersizleriTemizle()
	if err != nil {
		t.Fatalf("ikinci cagri: %v", err)
	}
	if ikinci != 0 {
		t.Errorf("ikinci cagri %d sildi, 0 olmaliydi", ikinci)
	}

	kalan, _, _ := s.KategoriGirdileri(0, 0)
	if len(kalan) != 1 || kalan[0].Domain != "gecerli.com" {
		t.Errorf("gecerli veri bozuldu: %+v", kalan)
	}
}

// --------------------------------------------------------------------
// kategorikalicisil_test.go
// --------------------------------------------------------------------

// KategoriKaliciSil TUM kaynaklari (gomulu/katalog/elle) silmeli --
// kullanici yerlesik bir kategoriyi de tamamen kaldirabilmeli. Kategoriye
// bagli servis (platform) tanimlari da kalkmali.
func TestKategoriKaliciSilTumKaynaklariSiler(t *testing.T) {
	s := newTestStore(t)

	if err := s.ServisYaz([]Servis{
		{ID: "resmi", Ad: "Resmi Magaza", Kategori: "e_ticaret"},
	}, KaynakGomulu); err != nil {
		t.Fatalf("ServisYaz: %v", err)
	}
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "resmi-magaza.com", Kategori: "e_ticaret", ServisID: "resmi"},
	}, KaynakGomulu); err != nil {
		t.Fatalf("KategoriYaz (gomulu): %v", err)
	}
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "mahalle-bakkali.com", Kategori: "e_ticaret"},
		{Domain: "baska-dukkan.com", Kategori: "e_ticaret"},
	}, KaynakElle); err != nil {
		t.Fatalf("KategoriYaz (elle): %v", err)
	}

	silinen, err := s.KategoriKaliciSil("e_ticaret")
	if err != nil {
		t.Fatalf("KategoriKaliciSil: %v", err)
	}
	if silinen != 3 {
		t.Errorf("silinen = %d, 3 bekleniyordu", silinen)
	}

	girdiler, _, err := s.KategoriGirdileri(0, 0)
	if err != nil {
		t.Fatalf("KategoriGirdileri: %v", err)
	}
	if len(girdiler) != 0 {
		t.Errorf("hicbir girdi kalmamaliydi: %+v", girdiler)
	}

	servisler, err := s.Servisler()
	if err != nil {
		t.Fatalf("Servisler: %v", err)
	}
	for _, sv := range servisler {
		if sv.Kategori == "e_ticaret" {
			t.Errorf("kategoriye bagli servis silinmemis: %+v", sv)
		}
	}
}

// KategoriKaliciSil, kategorinin adini da (kategoriler tablosu)
// kaldirmali -- aksi halde "silinen" bir kategorinin adi panelde
// hayalet gibi kalirdi (bkz. schema.sql kategoriler yorumu).
func TestKategoriKaliciSilKategoriAdiniDaSiler(t *testing.T) {
	s := newTestStore(t)
	if err := s.KategoriAdiYaz("ozel_kategori", "Özel Kategori"); err != nil {
		t.Fatalf("KategoriAdiYaz: %v", err)
	}
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "ozel.com", Kategori: "ozel_kategori"},
	}, KaynakElle); err != nil {
		t.Fatalf("KategoriYaz: %v", err)
	}

	if _, err := s.KategoriKaliciSil("ozel_kategori"); err != nil {
		t.Fatalf("KategoriKaliciSil: %v", err)
	}

	adlar, err := s.Kategoriler()
	if err != nil {
		t.Fatalf("Kategoriler: %v", err)
	}
	if _, varMi := adlar["ozel_kategori"]; varMi {
		t.Errorf("kalici silinen kategorinin adi hala duruyor: %+v", adlar)
	}
}

// Boş kategori adı hata dönmeli, panik değil.
func TestKategoriKaliciSilBosKategoriHataDoner(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.KategoriKaliciSil("   "); err == nil {
		t.Errorf("bos kategori icin hata bekleniyordu")
	}
}

// Hicbir girdi yoksa 0 doner (hata degil), ama kategori YINE DE kalici
// isaretlenir -- "silinecek bir sey yok" bir hata durumu degil, ve
// kullanici ileride ayni kategoriyi kullanmaya kalksa bile gomulu/katalog
// kaynaklari onu bir daha otomatik doldurmamali (bkz. asagidaki
// TohumlamaylaGeriGelmez testi).
func TestKategoriKaliciSilGirdiYoksaSifirDoner(t *testing.T) {
	s := newTestStore(t)
	silinen, err := s.KategoriKaliciSil("e_ticaret")
	if err != nil {
		t.Fatalf("KategoriKaliciSil: %v", err)
	}
	if silinen != 0 {
		t.Errorf("silinen = %d, 0 bekleniyordu", silinen)
	}
}

// Kalici silinen bir kategori, sonraki bir tohumlama/katalog KategoriYaz
// cagrisiyla SESSIZCE GERI GELMEMELI -- bu, KategoriKaliciSil'in TUM
// amaci (bkz. o fonksiyonun yorumu).
func TestKategoriKaliciSilSonrasiOtomatikKaynakGeriGetirmez(t *testing.T) {
	s := newTestStore(t)

	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "resmi-magaza.com", Kategori: "e_ticaret"},
	}, KaynakGomulu); err != nil {
		t.Fatalf("KategoriYaz (gomulu): %v", err)
	}
	if _, err := s.KategoriKaliciSil("e_ticaret"); err != nil {
		t.Fatalf("KategoriKaliciSil: %v", err)
	}

	// Bir "tohumlama" ya da katalog indirmesini simule ediyoruz: ayni
	// kategoriye YENIDEN gomulu/katalog kaynakli yazim denemesi.
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "resmi-magaza.com", Kategori: "e_ticaret"},
		{Domain: "yeni-katalog-girdisi.com", Kategori: "e_ticaret"},
	}, KaynakGomulu); err != nil {
		t.Fatalf("KategoriYaz (gomulu, tekrar): %v", err)
	}
	if err := s.ServisYaz([]Servis{
		{ID: "resmi", Ad: "Resmi Magaza", Kategori: "e_ticaret"},
	}, KaynakKatalogAdGuard); err != nil {
		t.Fatalf("ServisYaz (katalog): %v", err)
	}

	girdiler, _, err := s.KategoriGirdileri(0, 0)
	if err != nil {
		t.Fatalf("KategoriGirdileri: %v", err)
	}
	if len(girdiler) != 0 {
		t.Errorf("kalici silinen kategori otomatik kaynaktan geri geldi: %+v", girdiler)
	}
	servisler, err := s.Servisler()
	if err != nil {
		t.Fatalf("Servisler: %v", err)
	}
	for _, sv := range servisler {
		if sv.Kategori == "e_ticaret" {
			t.Errorf("kalici silinen kategoriye servis otomatik kaynaktan geri geldi: %+v", sv)
		}
	}

	// AMA kullanicinin KENDI (elle) karariyla ayni kategoriye yeniden
	// siniflandirma eklemesi hala MUMKUN olmali.
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "kullanicinin-secimi.com", Kategori: "e_ticaret"},
	}, KaynakElle); err != nil {
		t.Fatalf("KategoriYaz (elle): %v", err)
	}
	girdiler, _, err = s.KategoriGirdileri(0, 0)
	if err != nil {
		t.Fatalf("KategoriGirdileri: %v", err)
	}
	if len(girdiler) != 1 || girdiler[0].Domain != "kullanicinin-secimi.com" || girdiler[0].Kaynak != KaynakElle {
		t.Errorf("elle yazim kalici silme sonrasi calismadi: %+v", girdiler)
	}
}

// --------------------------------------------------------------------
// kategorioneri_test.go
// --------------------------------------------------------------------

func TestKategoriOnerBilinenMarka(t *testing.T) {
	s := newTestStore(t)
	if err := s.ServisYaz([]Servis{
		{ID: "netflix", Ad: "Netflix", Kategori: "video_yayin"},
	}, KaynakGomulu); err != nil {
		t.Fatalf("ServisYaz: %v", err)
	}

	kategori, servisID, guven, ok := s.KategoriOner("cdn.netflix.com")
	if !ok {
		t.Fatalf("oneri bulunamadi, bulunmasi bekleniyordu")
	}
	if kategori != "video_yayin" || servisID != "netflix" || guven != KategoriOnerGuvenMarka {
		t.Errorf("beklenmeyen oneri: kategori=%q servisID=%q guven=%q", kategori, servisID, guven)
	}
}

// "benzeri" eslemede kullanicinin uzantisiz yazdigi ciplak marka
// kelimesi de (orn. "netflix") ayni sekilde eslesmeli.
func TestKategoriOnerCiplakMarka(t *testing.T) {
	s := newTestStore(t)
	if err := s.ServisYaz([]Servis{
		{ID: "netflix", Ad: "Netflix", Kategori: "video_yayin"},
	}, KaynakGomulu); err != nil {
		t.Fatalf("ServisYaz: %v", err)
	}

	kategori, _, guven, ok := s.KategoriOner("netflix")
	if !ok || kategori != "video_yayin" || guven != KategoriOnerGuvenMarka {
		t.Errorf("beklenmeyen oneri: kategori=%q guven=%q ok=%v", kategori, guven, ok)
	}
}

// Bilinen bir marka yoksa, jenerik kategori-kelimesi katmani devreye
// girmeli (dusuk guven).
func TestKategoriOnerAnahtarKelimeYedegi(t *testing.T) {
	s := newTestStore(t)

	kategori, servisID, guven, ok := s.KategoriOner("mahalle-pazar-shop.com")
	if !ok {
		t.Fatalf("oneri bulunamadi, anahtar kelime katmaninin bulmasi bekleniyordu")
	}
	if kategori != "e_ticaret" || guven != KategoriOnerGuvenAnahtarKelime {
		t.Errorf("beklenmeyen oneri: kategori=%q guven=%q", kategori, guven)
	}
	if servisID != "" {
		t.Errorf("anahtar kelime katmaninda servisID bos olmali, %q geldi", servisID)
	}
}

// Ne marka ne anahtar kelime eslesirse ok=false donmeli -- bu bir HATA
// degil, katalogda karsiligi olmayan bir domain icin beklenen sonuc.
func TestKategoriOnerHicEslesmeYoksaOkFalse(t *testing.T) {
	s := newTestStore(t)

	_, _, _, ok := s.KategoriOner("tamamen-alakasiz-bir-isim.com")
	if ok {
		t.Errorf("eslesme beklenmiyordu ama oneri geldi")
	}
}

func TestKategoriOnerBosDomain(t *testing.T) {
	s := newTestStore(t)

	_, _, _, ok := s.KategoriOner("   ")
	if ok {
		t.Errorf("bos domain icin oneri beklenmiyordu")
	}
}

// --------------------------------------------------------------------
// kuyruk_test.go
// --------------------------------------------------------------------

// sahteZamanAsimi, net.Error arayuzunu saglayan sahte bir zaman asimi
// hatasi. Gercek bir sunucuyu bekletip zaman asimina ugratmak yerine
// RoundTripper uzerinden dogrudan enjekte edilir -- testler deterministik
// ve hizli kalir.
type sahteZamanAsimi struct{}

func (sahteZamanAsimi) Error() string   { return "sahte zaman asimi" }
func (sahteZamanAsimi) Timeout() bool   { return true }
func (sahteZamanAsimi) Temporary() bool { return true }

// hataTasiyici, her istekte sabit bir hata donduren http.RoundTripper.
// belirsizMi/kesin ayrimini gercek ag kosullarini taklit etmeden test
// etmek icin kullanilir (syscall.ECONNRESET, syscall.ECONNREFUSED, vb).
type hataTasiyici struct{ err error }

func (h hataTasiyici) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, h.err
}

// sayanTasiyici, altindaki RoundTripper'i cagirmadan once atomik bir
// sayaci artiran bir http.RoundTripper. "kalan dosyalar denenmedi" gibi
// istek SAYISINA dayali iddialari dogrulamak icin kullanilir.
type sayanTasiyici struct {
	ic    http.RoundTripper
	sayac *int32
}

func (s sayanTasiyici) RoundTrip(r *http.Request) (*http.Response, error) {
	atomic.AddInt32(s.sayac, 1)
	return s.ic.RoundTrip(r)
}

func TestKuyrukYazVeOku(t *testing.T) {
	k, err := YeniKuyruk(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}

	kayitlar := []map[string]any{{"client_ip": "10.0.0.1"}, {"client_ip": "10.0.0.2"}}
	if err := k.Yaz("dns_queries", kayitlar, 0); err != nil {
		t.Fatalf("Yaz: %v", err)
	}

	dosyalar, err := k.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}
	if len(dosyalar) != 1 {
		t.Fatalf("%d dosya, 1 olmaliydi", len(dosyalar))
	}
	if dosyalar[0].Stream != "dns_queries" {
		t.Errorf("stream = %q", dosyalar[0].Stream)
	}
	if dosyalar[0].BelirsizDeneme != 0 {
		t.Errorf("deneme = %d", dosyalar[0].BelirsizDeneme)
	}

	okunan, err := KuyruktanOku(dosyalar[0].Yol)
	if err != nil {
		t.Fatalf("KuyruktanOku: %v", err)
	}
	if len(okunan) != 2 || okunan[0]["client_ip"] != "10.0.0.1" {
		t.Errorf("okunan: %+v", okunan)
	}
}

// Belirsiz deneme sayaci DOSYA ADINDA tutuluyor ki cokme sonrasi da
// korunsun; ayri bir durum kaydi gerekmiyor.
func TestKuyrukDenemeSayaciDosyaAdindaKorunur(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	if err := k.Yaz("audit", []map[string]any{{"a": 1}}, 2); err != nil {
		t.Fatalf("Yaz: %v", err)
	}
	d, _ := k.Dosyalar()
	if len(d) != 1 || d[0].BelirsizDeneme != 2 {
		t.Fatalf("deneme sayaci korunmadi: %+v", d)
	}
	if d[0].Stream != "audit" {
		t.Errorf("stream = %q", d[0].Stream)
	}
}

func TestKuyrukSil(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0)
	d, _ := k.Dosyalar()
	if err := k.Sil(d[0].Yol); err != nil {
		t.Fatalf("Sil: %v", err)
	}
	d2, _ := k.Dosyalar()
	if len(d2) != 0 {
		t.Errorf("dosya silinmedi: %+v", d2)
	}
}

// Ust sinir: disk dolmasi yuzunden DNS'in etkilenmesi kabul edilemez.
// Budama stratejisi: en eski dosyalari sil ama en yeni kayitlari asla
// atma. Tek batch kendi icinde ust siniri asiyorsa, kuyruk o batch
// boyutunca gecici olarak sinirin ustunde kalabilir.
//
// Test hesabi: her kayit (20x/batch) ~1060 bayt; ust sinir 3500.
// Beklenen: 3. yazma icin 3180, 4. yazma budama ile 3180 kalir.
// Sonuc: 5 yazma sonra 3 dosya, toplam 3180 < 3500.
func TestKuyrukUstSinirEnEskileriAtarEnYeniyiKorur(t *testing.T) {
	dizin := t.TempDir()
	k, _ := YeniKuyruk(dizin, 3500) // ust sinir: 3 dosya kadar

	buyuk := make([]map[string]any, 20)
	for i := range buyuk {
		buyuk[i] = map[string]any{"dolgu": "0123456789012345678901234567890123456789"}
	}
	for i := 0; i < 5; i++ {
		if err := k.Yaz("dns_queries", buyuk, 0); err != nil {
			t.Fatalf("Yaz %d: %v", i, err)
		}
	}

	d, _ := k.Dosyalar()

	// Davranis 1: 5 yazma sonra, 5'ten az dosya kaldir (budama calismis)
	if len(d) >= 5 {
		t.Errorf("budama basarisiz: %d dosya, 5'den az olmali", len(d))
	}

	// Davranis 2: en az 1 dosya kaldi (en yeni asla silinmez)
	if len(d) == 0 {
		t.Error("hepsi silinmis, en yenisi kalmaliydi")
	}

	// Davranis 3: en son yazilan dosya (sonuncu) kalir, onceki dosyalarin
	// toplami ust sinirin altinda. Dosyalar eskiden yeniye siralanir.
	var toplamSonHaric int64
	for i := 0; i < len(d)-1; i++ {
		bilgi, err := dosyaBoyutu(d[i].Yol)
		if err != nil {
			t.Fatal(err)
		}
		toplamSonHaric += bilgi
	}
	// Eski dosyalarin (son haric) toplami, ust sinir altinda olmali
	if toplamSonHaric > 3500 {
		t.Errorf("eski dosyalar %d bayt, ust sinir 3500", toplamSonHaric)
	}
}

// Ayni tikte (saat cozunurlugu kaba -- Windows'ta olculen adim ~0.5ms) art
// arda cagrilan Yaz, HER batch icin AYRI bir dosya uretmeli. Gercek saate
// guvenmek yerine "simdi" kancasi donduruluyor: bu, testi zamanlama
// sansina degil, gercekten ayni ana denk gelen bir carpismaya dayandirir.
// Ad carpismasi varsa eski os.WriteFile sessizce ustune yazar ve bir batch
// kaybolur -- bu test tam da bu veri kaybini yakalamak icin var.
func TestYazAyniTiktekiCagrilarBirbirininUstuneYazmaz(t *testing.T) {
	eskiSimdi := simdi
	defer func() { simdi = eskiSimdi }()
	simdi = func() int64 { return 1755781200000000000 }

	k, err := YeniKuyruk(t.TempDir(), 1<<30)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}

	const n = 500
	for i := 0; i < n; i++ {
		if err := k.Yaz("dns_queries", []map[string]any{{"idx": i}}, 0); err != nil {
			t.Fatalf("Yaz %d: %v", i, err)
		}
	}

	dosyalar, err := k.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}

	gorulen := make(map[int]bool, n)
	for _, d := range dosyalar {
		kayitlar, err := KuyruktanOku(d.Yol)
		if err != nil {
			t.Fatalf("KuyruktanOku(%s): %v", d.Yol, err)
		}
		for _, kayit := range kayitlar {
			idxF, ok := kayit["idx"].(float64)
			if !ok {
				t.Fatalf("beklenmeyen kayit: %+v", kayit)
			}
			gorulen[int(idxF)] = true
		}
	}

	if len(gorulen) != n {
		var eksik []int
		for i := 0; i < n; i++ {
			if !gorulen[i] {
				eksik = append(eksik, i)
			}
		}
		t.Fatalf("carpisma nedeniyle veri kayboldu: %d/%d batch bulundu, eksik idx: %v (dosya sayisi=%d)",
			len(gorulen), n, eksik, len(dosyalar))
	}
}

// Var olan bir dosya adiyla carpisma zorlandiginda (Yaz'in bir sonraki
// cagrida uretecegi tam adi elle onceden olusturarak) Yaz sessizce ustune
// yazmamali: sayaci artirip farkli bir ada yazmali. O_EXCL olmadan eski
// os.WriteFile bu durumda var olan dosyanin icerigini sessizce silerdi.
func TestYazVarOlanAdaCarpismaSessizceUstuneYazmaz(t *testing.T) {
	eskiSimdi := simdi
	defer func() { simdi = eskiSimdi }()
	simdi = func() int64 { return 42 }

	dizin := t.TempDir()
	k, err := YeniKuyruk(dizin, 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}

	// Yaz'in bir sonraki cagrida uretecegi TAM adi onceden tahmin edip o
	// dosyayi elle olusturarak carpismayi kesin olarak zorluyoruz.
	sonrakiSayac := dosyaSayaci.Load() + 1
	celismeYolu := filepath.Join(dizin, fmt.Sprintf("dns_queries-42-%020d-0.jsonl", sonrakiSayac))
	oncedenVarIcerik := []byte("onceden-var-olan-icerik\n")
	if err := os.WriteFile(celismeYolu, oncedenVarIcerik, 0o600); err != nil {
		t.Fatalf("on-hazirlik yazilamadi: %v", err)
	}

	if err := k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0); err != nil {
		t.Fatalf("Yaz: %v", err)
	}

	sonIcerik, err := os.ReadFile(celismeYolu)
	if err != nil {
		t.Fatalf("onceden var olan dosya kaybolmus: %v", err)
	}
	if string(sonIcerik) != string(oncedenVarIcerik) {
		t.Errorf("onceden var olan dosyanin ustune yazilmis: %q", sonIcerik)
	}

	d, err := k.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}
	// onceden var olan dosya + Yaz'in urettigi (carpismayi asip farkli
	// adla yazdigi) yeni dosya.
	if len(d) != 2 {
		t.Fatalf("2 dosya bekleniyordu (biri onceden var olan, biri yeni), bulundu: %+v", d)
	}
}

// adiCoz, dosya adini sondan sabit sayida (deneme, sayac, zaman) segment
// soyerek parcalar; kalan govde -- icinde '-' olsa bile -- stream sayilir.
// Bu tabloda hem duz bir stream adi hem de '-' iceren bir stream adi
// (dns-queries) doguruluyor.
func TestAdiCoz(t *testing.T) {
	durumlar := []struct {
		ad           string
		istenenOk    bool
		istenenAkis  string
		istenenZaman int64
		istenenSayac int64
		istenenDenem int
	}{
		{"dns_queries-1700000000000000000-000001-0.jsonl", true, "dns_queries", 1700000000000000000, 1, 0},
		{"dns-queries-1700000000000000000-000042-2.jsonl", true, "dns-queries", 1700000000000000000, 42, 2},
		{"a-b-c-1700000000000000000-000001-3.jsonl", true, "a-b-c", 1700000000000000000, 1, 3},
		{"eksik-segment.jsonl", false, "", 0, 0, 0},
		{"stream-zaman-sayac-deneme.jsonl", false, "", 0, 0, 0},                // deneme sayi degil
		{"not-a-queue-file-0.jsonl", false, "", 0, 0, 0},                       // zaman VE sayac segmenti sayi degil ("a-queue" / "file")
		{"dns_queries-1700000000000000000-abcdef-0.jsonl", false, "", 0, 0, 0}, // sayac segmenti sayi degil
		{"dns_queries-cokeski-000001-0.jsonl", false, "", 0, 0, 0},             // zaman segmenti sayi degil
	}
	for _, d := range durumlar {
		t.Run(d.ad, func(t *testing.T) {
			akis, zaman, sayac, deneme, ok := adiCoz(d.ad)
			if ok != d.istenenOk {
				t.Fatalf("ok = %v, %v bekleniyordu", ok, d.istenenOk)
			}
			if !ok {
				return
			}
			if akis != d.istenenAkis {
				t.Errorf("stream = %q, %q bekleniyordu", akis, d.istenenAkis)
			}
			if zaman != d.istenenZaman {
				t.Errorf("zaman = %d, %d bekleniyordu", zaman, d.istenenZaman)
			}
			if sayac != d.istenenSayac {
				t.Errorf("sayac = %d, %d bekleniyordu", sayac, d.istenenSayac)
			}
			if deneme != d.istenenDenem {
				t.Errorf("deneme = %d, %d bekleniyordu", deneme, d.istenenDenem)
			}
		})
	}
}

// REGRESYON: Dosyalar (dolayisiyla buda) dosyalari STREAM ADINA gore
// alfabetik DEGIL, YAZILMA ZAMANINA gore siralamali. Onceden Yol string'ine
// gore siraliyordu -- "audit-*" alfabetik olarak "dns_queries-*"ten ONCE
// geldigi icin, tavan asildiginda budama SANIYELER once yazilmis bir
// denetim dosyasini SAATLER once yazilmis bir DNS dosyasindan ONCE
// siliyordu (yani en yeni degil en YENI-ALFABETIK-OLMAYAN dosya "korunan
// son eleman" sayilabiliyordu).
func TestDosyalarZamanaGoreSiralarStreamAdinaGoreDegil(t *testing.T) {
	dizin := t.TempDir()
	k, err := YeniKuyruk(dizin, 1<<30)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}

	eskiSimdi := simdi
	defer func() { simdi = eskiSimdi }()

	// "audit" alfabetik olarak "dns_queries"ten ONCE gelir ama burada
	// SONRA yaziliyor -- dogru siralama zamana gore olmali, ada gore degil.
	simdi = func() int64 { return 1000 }
	if err := k.Yaz("dns_queries", []map[string]any{{"x": 1}}, 0); err != nil {
		t.Fatalf("Yaz (dns_queries, eski): %v", err)
	}
	simdi = func() int64 { return 2000 }
	if err := k.Yaz("audit", []map[string]any{{"x": 2}}, 0); err != nil {
		t.Fatalf("Yaz (audit, yeni): %v", err)
	}

	dosyalar, err := k.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}
	if len(dosyalar) != 2 {
		t.Fatalf("%d dosya bulundu, 2 bekleniyordu", len(dosyalar))
	}
	if dosyalar[0].Stream != "dns_queries" || dosyalar[1].Stream != "audit" {
		t.Errorf("sira = [%s, %s], [dns_queries, audit] (eskiden yeniye) bekleniyordu",
			dosyalar[0].Stream, dosyalar[1].Stream)
	}
}

// Ucdan uca: stream adinda '-' olan gercek bir Yaz/Dosyalar dongusu de
// dogru calismali (adiCoz'un sentetik tablo testinin otesinde).
func TestYazStreamAdindaTireOlanDurumuDogruCozer(t *testing.T) {
	k, err := YeniKuyruk(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	if err := k.Yaz("dns-queries", []map[string]any{{"a": 1}}, 1); err != nil {
		t.Fatalf("Yaz: %v", err)
	}
	d, err := k.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}
	if len(d) != 1 {
		t.Fatalf("%d dosya, 1 olmaliydi", len(d))
	}
	if d[0].Stream != "dns-queries" {
		t.Errorf("stream = %q, \"dns-queries\" bekleniyordu", d[0].Stream)
	}
	if d[0].BelirsizDeneme != 1 {
		t.Errorf("deneme = %d, 1 bekleniyordu", d[0].BelirsizDeneme)
	}
}

// Kuyruk dizinine dusmus, gercek bir Yaz cagrisiyla uretilmemis alakasiz
// bir dosya Dosyalar() ciktisina GIRMEMELI. "not-a-queue-file-0.jsonl"
// deneme segmentinde ("0") sayisal gorunse de zaman/sayac konumundaki
// segmentler ("a-queue" / "file") sayi DEGIL -- adiCoz bunlari da sayisal
// dogrulamazsa dosya yanlislikla bir kuyruk kaydi sanilir.
func TestDosyalarAlakasizDosyayiYokSayar(t *testing.T) {
	dizin := t.TempDir()
	k, err := YeniKuyruk(dizin, 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	if err := k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0); err != nil {
		t.Fatalf("Yaz: %v", err)
	}
	alakasizYol := filepath.Join(dizin, "not-a-queue-file-0.jsonl")
	if err := os.WriteFile(alakasizYol, []byte("{}\n"), 0o600); err != nil {
		t.Fatalf("alakasiz dosya yazilamadi: %v", err)
	}

	d, err := k.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}
	if len(d) != 1 {
		t.Fatalf("%d dosya bulundu, yalnizca gercek kuyruk dosyasi (1) beklenirdi: %+v", len(d), d)
	}
	for _, dosya := range d {
		if dosya.Yol == alakasizYol {
			t.Errorf("alakasiz dosya kuyruk kaydi sanilmis: %+v", dosya)
		}
	}
}

// Bulgu 1 (RED->GREEN): dosyaSayaci 999999 sinirinin iki yanina dusen iki
// dosya uretildiginde, dosya adi string siralamasi numerik siralamayla AYNI
// olmali. Sayac genisligi %06d iken 999999 -> 1000000 gecisinde string
// karsilastirmasi "999999..." > "1000000..." cikardigi (7. hane tasmasi,
// '9' > '1') icin numerik olarak SONRA uretilen dosya (sayac=1000000)
// Dosyalar()'de daha ONCE gorunurdu -- bu da buda()'nin en yeni dosyayi asla
// silmeme guvencesini kirip GERCEK en yeni dosyanin silinmesine yol acardi.
func TestDosyalarSayacTasmasiSiralamayiBozmaz(t *testing.T) {
	eskiSimdi := simdi
	defer func() { simdi = eskiSimdi }()
	simdi = func() int64 { return 777 } // her iki dosya da AYNI zaman damgasini alsin

	dizin := t.TempDir()
	k, err := YeniKuyruk(dizin, 1<<30)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}

	// sayaci sinirin hemen altina kur: ilk Yaz sayaci 999999'a, ikinci
	// Yaz 1000000'a tasir (7 haneye gecis).
	dosyaSayaci.Store(999998)

	if err := k.Yaz("dns_queries", []map[string]any{{"idx": 0}}, 0); err != nil {
		t.Fatalf("Yaz (idx=0, sayac=999999): %v", err)
	}
	if err := k.Yaz("dns_queries", []map[string]any{{"idx": 1}}, 0); err != nil {
		t.Fatalf("Yaz (idx=1, sayac=1000000): %v", err)
	}

	d, err := k.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}
	if len(d) != 2 {
		t.Fatalf("%d dosya, 2 olmaliydi: %+v", len(d), d)
	}

	// Dosyalar() eskiden yeniye doner: idx=0 (sayac 999999, ONCE uretildi)
	// idx=1'den (sayac 1000000, SONRA uretildi) ONCE gelmeli.
	ilkKayit, err := KuyruktanOku(d[0].Yol)
	if err != nil {
		t.Fatalf("KuyruktanOku(%s): %v", d[0].Yol, err)
	}
	if len(ilkKayit) != 1 {
		t.Fatalf("ilk dosyada %d kayit, 1 olmaliydi", len(ilkKayit))
	}
	ilkIdx, _ := ilkKayit[0]["idx"].(float64)
	if int(ilkIdx) != 0 {
		t.Errorf("siralama bozuldu: Dosyalar()[0].idx = %v, 0 olmaliydi "+
			"(sayac tasmasi (999999->1000000) string siralamasini bozdu, dosya=%s)",
			ilkIdx, d[0].Yol)
	}
}

// ------------------------------------------------------------- TahliyeTuru

// Basarili gonderim dosyayi siler.
func TestTahliyeBasariliOlunkaDosyayiSiler(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0)

	sunucu := observetest.Yeni(t)
	s := testStore(YeniObserveIstemci(sunucu.URL, "default", "u", "p"), k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 1 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d, (1,0) bekleniyordu", gonderilen, dusurulen)
	}

	d, _ := k.Dosyalar()
	if len(d) != 0 {
		t.Errorf("basarili gonderimden sonra dosya kalmis: %+v", d)
	}
}

// Kesin hata (bu testte 401 -- kimlik dogrulama hatasi): dosyaya
// dokunulmaz, deneme sayaci artmaz. Boyle bir hata sinirsiz yeniden
// denenecek cunku kopya riski yok.
func TestTahliyeKesinHatadaDosyaKorunurSayacArtmiyor(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0)

	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"code":401,"message":"yetkisiz"}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 0 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d, ikisi de 0 olmaliydi", gonderilen, dusurulen)
	}

	d, _ := k.Dosyalar()
	if len(d) != 1 {
		t.Fatalf("dosya sayisi = %d, 1 olmaliydi", len(d))
	}
	if d[0].BelirsizDeneme != 0 {
		t.Errorf("deneme sayaci artmis: %d", d[0].BelirsizDeneme)
	}
}

// Kesin hatada dosyaya dokunulmaz ama tur DEVAM EDER: bir dosyanin kesin
// hatayla reddedilmesi digerlerinin de erisilemez oldugu anlamina gelmez.
// Istek sayaciyla dogrulaniyor -- iki dosya kuyrukta, ikisi de denenmeli.
func TestTahliyeKesinHatadaDigerDosyalarDaDenenir(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 2}}, 0)

	var istekSayisi int32
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&istekSayisi, 1)
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"code":401,"message":"yetkisiz"}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s := testStore(o, k, "dns_queries", "")

	if _, _, err := s.TahliyeTuru(); err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}

	if got := atomic.LoadInt32(&istekSayisi); got != 2 {
		t.Errorf("istek sayisi = %d, 2 olmaliydi (her iki dosya da denenmeliydi)", got)
	}

	d, _ := k.Dosyalar()
	if len(d) != 2 {
		t.Fatalf("dosya sayisi = %d, 2 olmaliydi (hicbiri silinmemeli)", len(d))
	}
}

// Bir stream'deki kesin hata (kimlik/format sorunu) BASKA bir stream'in
// saglam dosyasini engellememeli -- tur devam ettigi icin ayni turda
// gonderilebiliyor olmali.
func TestTahliyeKesinHatadanSonraSaglamDosyaGonderilir(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0) // bu kesin hatayla reddedilecek
	_ = k.Yaz("audit", []map[string]any{{"a": 2}}, 0)       // bu basarili olmali

	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "dns_queries") {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"code":401,"message":"yetkisiz"}`)
			return
		}
		io.WriteString(w, `{"code":200,"status":[]}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 1 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d, (1,0) bekleniyordu", gonderilen, dusurulen)
	}

	d, _ := k.Dosyalar()
	if len(d) != 1 || d[0].Stream != "dns_queries" {
		t.Fatalf("yalnizca kesin hatali dns_queries dosyasi kalmaliydi, kalan: %+v", d)
	}
}

// OpenObserve'un kabul penceresinden (openObserveTazeSinir) eski bir dosya
// HIC gonderilmeye calisilmadan dusurulmeli -- gerci Ingest hic
// cagrilmadigi icin istek sayaciyla da dogrulaniyor. Gercek hayatta bu,
// uzun bir OpenObserve kesintisinden sonra kuyrukta biriken ve OpenObserve
// tarafindan "Too old data" diye sonsuza dek reddedilecek dosyalarin
// sonsuza dek KESIN hata olarak yeniden denenmesini onluyor.
func TestTahliyeCokEskiDosyaGonderilmedenDusurulur(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	eski := time.Now().Add(-2 * openObserveTazeSinir).UnixMicro()
	_ = k.Yaz("dns_queries", []map[string]any{{"_timestamp": eski, "a": 1}}, 0)

	var istekSayisi int32
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&istekSayisi, 1)
		io.WriteString(w, `{"code":200,"status":[]}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 0 || dusurulen != 1 {
		t.Errorf("gonderilen=%d dusurulen=%d, (0,1) bekleniyordu", gonderilen, dusurulen)
	}
	if got := atomic.LoadInt32(&istekSayisi); got != 0 {
		t.Errorf("istek sayisi = %d, 0 olmaliydi (Ingest hic cagrilmamaliydi)", got)
	}

	d, _ := k.Dosyalar()
	if len(d) != 0 {
		t.Errorf("cok eski dosya silinmeliydi, kalan: %+v", d)
	}
}

// Taze bir dosya (openObserveTazeSinir icinde) normal sekilde gonderilmeye
// calisilmali -- yas kontrolu YANLISLIKLA yeni kayitlari da dusurmuyor.
func TestTahliyeTazeDosyaNormalGonderilir(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	taze := time.Now().Add(-1 * time.Minute).UnixMicro()
	_ = k.Yaz("dns_queries", []map[string]any{{"_timestamp": taze, "a": 1}}, 0)

	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"code":200,"status":[]}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 1 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d, (1,0) bekleniyordu", gonderilen, dusurulen)
	}
}

// _timestamp alani olmayan (eski surumden kalma ya da bozuk) kayitlarda
// yas kontrolu ATLANMALI -- korkup dusurmek yerine normal gonderim yoluna
// devam etmeli. Mevcut testlerin cogu zaten _timestamp'siz kayit kullaniyor
// (orn. {"a": 1}); bu test o varsayimi ACIKCA dogruluyor.
func TestTahliyeZamanDamgasizKayitYasKontroluAtlar(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0)

	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"code":200,"status":[]}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 1 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d, (1,0) bekleniyordu (yas kontrolu atlanmali)", gonderilen, dusurulen)
	}
}

// Belirsiz hata (zaman asimi): sayac artar, dosya deneme sayisi guncel
// yeni bir adla yeniden yazilir, eskisi silinir.
//
// Zaman asimi RoundTripper enjeksiyonuyla taklit ediliyor: gercek bir
// sunucuyu bekletip zaman asimina ugratmak yerine deterministik ve hizli.
func TestTahliyeBelirsizDenemedeSayaciArtirirDosyayiYenidenYazar(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0)

	o := YeniObserveIstemci("http://sahte.invalid", "default", "u", "p")
	o.istemci.Transport = hataTasiyici{err: sahteZamanAsimi{}}
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 0 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d beklenmiyordu", gonderilen, dusurulen)
	}

	d, _ := k.Dosyalar()
	if len(d) != 1 {
		t.Fatalf("dosya sayisi = %d, 1 olmaliydi", len(d))
	}
	if d[0].BelirsizDeneme != 1 {
		t.Errorf("deneme sayaci = %d, 1 olmaliydi", d[0].BelirsizDeneme)
	}
}

// Kesin hata (baglanti reddi) sinirsiz yeniden denenir; BELIRSIZ hata
// (zaman asimi) sayaci artirir ve 3'te dusurulur.
func TestTahliyeBelirsizDenemede3teDusurur(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 2) // zaten 2 deneme

	o := YeniObserveIstemci("http://sahte.invalid", "default", "u", "p")
	o.istemci.Transport = hataTasiyici{err: sahteZamanAsimi{}}
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 0 || dusurulen != 1 {
		t.Errorf("gonderilen=%d dusurulen=%d, (0,1) bekleniyordu", gonderilen, dusurulen)
	}

	d, _ := k.Dosyalar()
	if len(d) != 0 {
		t.Errorf("3. belirsiz denemede dosya dusurulmeliydi, kalan: %+v", d)
	}
}

// Bos kuyrukta hata olmamali.
func TestTahliyeBosKuyrukHataVermez(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	o := YeniObserveIstemci("http://127.0.0.1:0", "default", "u", "p")
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil || gonderilen != 0 || dusurulen != 0 {
		t.Errorf("bos kuyrukta beklenmeyen sonuc: gonderilen=%d dusurulen=%d err=%v",
			gonderilen, dusurulen, err)
	}
}

// o2 ya da kuyruk nil iken TahliyeTuru sessizce (0,0,nil) donmeli --
// OpenObserveBagla hic cagrilmamis olabilir (adim 9'a kadar uretimde
// budur).
func TestTahliyeNilAlanlarGuvenli(t *testing.T) {
	var s Store
	if g, d, err := s.TahliyeTuru(); g != 0 || d != 0 || err != nil {
		t.Errorf("bos Store ile beklenmeyen sonuc: g=%d d=%d err=%v", g, d, err)
	}

	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	s2 := testStore(nil, k, "dns_queries", "") // o2 hala nil
	if g, d, err := s2.TahliyeTuru(); g != 0 || d != 0 || err != nil {
		t.Errorf("o2 nil ile beklenmeyen sonuc: g=%d d=%d err=%v", g, d, err)
	}
}

// ---------------------------------------------------------------- belirsizMi

// belirsizMi, akis ortasinda kopan baglantiyi (ECONNRESET, EPIPE, beklenmeyen
// EOF) belirsiz saymali -- bunlar "cevabi goremedim" durumudur, istek
// sunucuya ulasmis olabilir. Baglanti reddi ve duz HTTP hatalari KESIN
// kalmali -- istek hic islenmemistir, kopya riski yok.
func TestBelirsizMi(t *testing.T) {
	durumlar := []struct {
		ad       string
		ic       error
		belirsiz bool
	}{
		{"baglanti sifirlama", syscall.ECONNRESET, true},
		{"kirik boru", syscall.EPIPE, true},
		{"beklenmeyen EOF", io.ErrUnexpectedEOF, true},
		{"EOF", io.EOF, true},
		{"zaman asimi", sahteZamanAsimi{}, true},
		{"context deadline", context.DeadlineExceeded, true},
		{"baglanti reddi", syscall.ECONNREFUSED, false},
		{"duz 5xx", errors.New("openobserve 500: sunucu hatasi"), false},
	}
	for _, d := range durumlar {
		t.Run(d.ad, func(t *testing.T) {
			// istek() gercekte hatayi sarar (%w); sarili haliyle test
			// ederek gercek zinciri dogruluyoruz.
			sarili := fmt.Errorf("openobserve'e ulasilamadi: %w", d.ic)
			if got := belirsizMi(sarili); got != d.belirsiz {
				t.Errorf("belirsizMi(%v) = %v, %v bekleniyordu", d.ic, got, d.belirsiz)
			}
		})
	}
}

// ----------------------------------------------------- ECONNRESET/ECONNREFUSED

// Akis ortasinda kopan baglanti (ECONNRESET) BELIRSIZ muamele gormeli:
// sayac artar, dosya kesin hatadaki gibi dokunulmadan birakilmaz.
func TestTahliyeBaglantiSifirlamaBelirsizSayilirSayacArtar(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0)

	o := YeniObserveIstemci("http://sahte.invalid", "default", "u", "p")
	o.istemci.Transport = hataTasiyici{err: syscall.ECONNRESET}
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 0 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d, ikisi de 0 olmaliydi", gonderilen, dusurulen)
	}

	d, _ := k.Dosyalar()
	if len(d) != 1 {
		t.Fatalf("dosya sayisi = %d, 1 olmaliydi", len(d))
	}
	if d[0].BelirsizDeneme != 1 {
		t.Errorf("ECONNRESET kesin muamele gormus: deneme sayaci = %d, 1 olmaliydi", d[0].BelirsizDeneme)
	}
}

// Baglanti reddi (ECONNREFUSED) KESIN muamele gormeli: sayac artmaz,
// dosyaya dokunulmaz. Servis tamamen erisilemez oldugu icin ikinci dosya
// da ayni kesin hatayla karsilasir ama YINE DE DENENIR -- tur erken
// bitirilmez.
func TestTahliyeBaglantiReddiKesinSayilirDigerDosyalarDaDenenir(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 2}}, 0)

	var istekSayisi int32
	o := YeniObserveIstemci("http://sahte.invalid", "default", "u", "p")
	o.istemci.Transport = sayanTasiyici{ic: hataTasiyici{err: syscall.ECONNREFUSED}, sayac: &istekSayisi}
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 0 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d, ikisi de 0 olmaliydi", gonderilen, dusurulen)
	}
	if got := atomic.LoadInt32(&istekSayisi); got != 2 {
		t.Errorf("istek sayisi = %d, 2 olmaliydi (her iki dosya da denenmeliydi)", got)
	}

	d, _ := k.Dosyalar()
	if len(d) != 2 {
		t.Fatalf("dosya sayisi = %d, 2 olmaliydi (hicbiri silinmemeli)", len(d))
	}
	if d[0].BelirsizDeneme != 0 {
		t.Errorf("deneme sayaci artmis: %d", d[0].BelirsizDeneme)
	}
}

// -------------------------------------------------------------- bozuk dosya

// Tamami bozuk (JSON olarak cozulemeyen) bir kuyruk dosyasi kayip veri
// demektir. Ingest BOS govdeyle cagrilmamali -- bos govdeli istek sunucuya
// gidip basariyla donerse kayip veri "gonderildi" sayilirdi (bkz. Bulgu 3).
func TestTahliyeTamamenBozukDosyaIngestCagrilmaz(t *testing.T) {
	dizin := t.TempDir()
	k, _ := YeniKuyruk(dizin, 1<<20)
	bozukYol := filepath.Join(dizin, "dns_queries-1-000000-0.jsonl")
	if err := os.WriteFile(bozukYol, []byte("bu gecerli json degil\n{de gecersiz\n"), 0o600); err != nil {
		t.Fatalf("bozuk dosya yazilamadi: %v", err)
	}

	var istekSayisi int32
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&istekSayisi, 1)
		io.WriteString(w, `{"code":200,"status":[]}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if got := atomic.LoadInt32(&istekSayisi); got != 0 {
		t.Errorf("istek sayisi = %d, 0 olmaliydi (Ingest hic cagrilmamaliydi)", got)
	}
	if gonderilen != 0 || dusurulen != 1 {
		t.Errorf("gonderilen=%d dusurulen=%d, (0,1) bekleniyordu", gonderilen, dusurulen)
	}

	d, _ := k.Dosyalar()
	if len(d) != 0 {
		t.Errorf("bozuk dosya silinmeliydi, kalan: %+v", d)
	}
}

// Kismen bozuk bir dosyada saglam kayitlar gonderilmeye devam etmeli;
// yalnizca cozulemeyen satirlar atlanir.
func TestTahliyeKismenBozukDosyaSaglamKayitlariGonderir(t *testing.T) {
	dizin := t.TempDir()
	k, _ := YeniKuyruk(dizin, 1<<20)
	yol := filepath.Join(dizin, "dns_queries-1-000000-0.jsonl")
	icerik := "{\"client_ip\":\"10.0.0.1\"}\nbu satir gecersiz json\n{\"client_ip\":\"10.0.0.2\"}\n"
	if err := os.WriteFile(yol, []byte(icerik), 0o600); err != nil {
		t.Fatalf("dosya yazilamadi: %v", err)
	}

	sunucu := observetest.Yeni(t)
	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 1 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d, (1,0) bekleniyordu", gonderilen, dusurulen)
	}

	d, _ := k.Dosyalar()
	if len(d) != 0 {
		t.Errorf("saglam kayitlar gonderildikten sonra dosya kalmis: %+v", d)
	}
}

// ------------------------------------------------------------ kuyruk durumu

// Budama SESSIZ veri kaybiydi: buda() en eski dosyalari siliyor ama hicbir
// sayac artmiyor, hicbir log basilmiyordu (kod yorumu "gurultulu sekilde
// uyariyoruz" dedigi halde). Operatorun kuyrugun tastigini ve kayit
// kaybettigini gorebilecegi hicbir yer yoktu.
func TestBudamaSilinenDosyalariSayar(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 3500) // ust sinir: ~3 dosya kadar

	buyuk := make([]map[string]any, 20)
	for i := range buyuk {
		buyuk[i] = map[string]any{"dolgu": "0123456789012345678901234567890123456789"}
	}
	for i := 0; i < 5; i++ {
		if err := k.Yaz("dns_queries", buyuk, 0); err != nil {
			t.Fatalf("Yaz %d: %v", i, err)
		}
	}

	d, err := k.Durum()
	if err != nil {
		t.Fatalf("Durum: %v", err)
	}
	if d.BudananDosya == 0 {
		t.Error("budanan dosya sayaci 0; budama sessiz kaldi")
	}
	if d.BudananBayt == 0 {
		t.Error("budanan bayt sayaci 0; silinen dosyalarin boyutu sayilmadi")
	}
}

// Panelin "kuyrukta ne kadar veri bekliyor" sorusuna cevap verebilmesi icin
// dosya sayisi ve toplam boyut tek cagrida donmeli.
func TestKuyrukDurumuDosyaSayisiVeBoyutDoner(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	for i := 0; i < 3; i++ {
		if err := k.Yaz("dns_queries", []map[string]any{{"client_ip": "10.0.0.1"}}, 0); err != nil {
			t.Fatalf("Yaz %d: %v", i, err)
		}
	}

	d, err := k.Durum()
	if err != nil {
		t.Fatalf("Durum: %v", err)
	}
	if d.DosyaSayisi != 3 {
		t.Errorf("dosya sayisi = %d, 3 olmaliydi", d.DosyaSayisi)
	}
	if d.ToplamBayt <= 0 {
		t.Errorf("toplam bayt = %d, pozitif olmaliydi", d.ToplamBayt)
	}
	if d.BudananDosya != 0 {
		t.Errorf("budanan = %d, ust sinir asilmadi budama olmamaliydi", d.BudananDosya)
	}
}

// Kuyruk nil alici guvenli olmali: OpenObserveBagla hic cagrilmamissa
// (kimlik yok, kurulum yarim) /api/health yine de cevap vermeli.
func TestKuyrukDurumuNilAliciGuvenli(t *testing.T) {
	var k *Kuyruk
	d, err := k.Durum()
	if err != nil {
		t.Fatalf("Durum: %v", err)
	}
	if d.DosyaSayisi != 0 || d.ToplamBayt != 0 || d.BudananDosya != 0 {
		t.Errorf("nil kuyrukta sifir beklenirdi: %+v", d)
	}
}

// Store.KuyrukDurumu, kuyruk baglanmamissa panige dusmeden sifir donmeli.
func TestStoreKuyrukDurumuKuyrukYokkenSifirDoner(t *testing.T) {
	s := &Store{}
	d, err := s.KuyrukDurumu()
	if err != nil {
		t.Fatalf("KuyrukDurumu: %v", err)
	}
	if d.DosyaSayisi != 0 || d.ToplamBayt != 0 {
		t.Errorf("kuyruk yokken sifir olmali: %+v", d)
	}
}

// --------------------------------------------------------------------
// onizleme_test.go
// --------------------------------------------------------------------

// "tam": yalniz BIREBIR ayni qname eslesmeli.
func TestOlasiEslesmelerTamSadeceBirebirAyni(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	simdi := time.Now().Add(-time.Hour)
	seed(t, s, simdi,
		ev("twitch.tv", 5), ev("www.twitch.tv", 3), ev("nottwitch.tv", 1))

	sonuc, err := s.OlasiEslesmeler("twitch.tv", "tam")
	if err != nil {
		t.Fatalf("OlasiEslesmeler: %v", err)
	}
	if len(sonuc.Eslesenler) != 1 || sonuc.Eslesenler[0].Domain != "twitch.tv" || sonuc.Eslesenler[0].Count != 5 {
		t.Errorf("eslesenler = %+v, yalniz twitch.tv(5) olmaliydi", sonuc.Eslesenler)
	}
}

// "alt_alan_adlari" (tumu): hedef VE tum alt alan adlari eslesmeli,
// alakasiz benzer isimli bir alan adi (nottwitch.tv) ETKILENMEMELI.
func TestOlasiEslesmelerTumuAltAlanAdlariniKapsar(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	simdi := time.Now().Add(-time.Hour)
	seed(t, s, simdi,
		ev("twitch.tv", 5), ev("www.twitch.tv", 3), ev("video-edge.twitch.tv", 2), ev("nottwitch.tv", 1))

	sonuc, err := s.OlasiEslesmeler("twitch.tv", "alt_alan_adlari")
	if err != nil {
		t.Fatalf("OlasiEslesmeler: %v", err)
	}
	if len(sonuc.Eslesenler) != 3 {
		t.Fatalf("%d eslesen var, 3 olmaliydi: %+v", len(sonuc.Eslesenler), sonuc.Eslesenler)
	}
	for _, e := range sonuc.Eslesenler {
		if e.Domain == "nottwitch.tv" {
			t.Error("nottwitch.tv yanlislikla eslesti")
		}
	}
	if sonuc.ToplamSorgu != 10 {
		t.Errorf("ToplamSorgu = %d, 10 olmaliydi (5+3+2)", sonuc.ToplamSorgu)
	}
}

// "benzeri": PSL KIMLIK ETIKETI daraltmasi kullanilmali -- gercek DNS
// karar mantigiyla (dnsfilter/filter.go) AYNI sonucu vermeli.
//
//   - "mail.google.com" YAKALANMAMALI: kimlik etiketi "google" (mail bir
//     ALT ALAN ADI, kayitli alan degil).
//   - "hotmail.com" YAKALANMALI: kimlik etiketi "hotmail" ve "mail" onun
//     ALT DIZESI -- "notinstagram"/"instagram" ile AYNI kural, "benzeri"
//     modunun TANIMI geregi (alt dize arama).
//   - "yahoo.com" YAKALANMAMALI: kimlik etiketinde "mail" hic gecmiyor.
func TestOlasiEslesmelerBenzeriKimlikEtiketiDaraltmasi(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	simdi := time.Now().Add(-time.Hour)
	seed(t, s, simdi,
		ev("mail.com", 4), ev("mail.google.com", 9), ev("hotmail.com", 2), ev("yahoo.com", 6))

	sonuc, err := s.OlasiEslesmeler("mail", "benzeri")
	if err != nil {
		t.Fatalf("OlasiEslesmeler: %v", err)
	}
	alanlar := map[string]int64{}
	for _, e := range sonuc.Eslesenler {
		alanlar[e.Domain] = e.Count
	}
	if alanlar["mail.google.com"] != 0 {
		t.Errorf("mail.google.com yanlislikla eslesti (adet=%d) -- kimlik etiketi 'google' olmaliydi", alanlar["mail.google.com"])
	}
	if alanlar["mail.com"] != 4 {
		t.Errorf("mail.com = %d, 4 olmaliydi", alanlar["mail.com"])
	}
	if alanlar["hotmail.com"] != 2 {
		t.Errorf("hotmail.com = %d, 2 olmaliydi ('mail' onun alt dizesi -- benzeri modunun tanimi geregi eslesmeli)", alanlar["hotmail.com"])
	}
	if alanlar["yahoo.com"] != 0 {
		t.Error("yahoo.com yanlislikla eslesti -- kimlik etiketinde 'mail' hic gecmiyor")
	}
}

// "benzeri" + BILINEN SERVIS: token bir servis kimligiyle BIREBIR
// ayniysa servisin KENDI alan adlari eslesmeli -- VE alt dize aramasi
// da HALA devrede kalmali (bkz. dnsfilter/filter.go ONCELIK SOZLESMESI,
// esleme modu bolumu: "benzeri" kapsami bir markanin bilinip
// bilinmemesine gore KUCULMEZ). Onceden onizleme burada dnsfilter'daki
// (o zamanki) DAR davranisla "tutarli" olmak icin substring aramasini
// hic denemiyordu; iki yer de fiili engelleme mantigina uymak
// ZORUNDA -- mantik degisince ikisi BIRLIKTE degisti.
func TestOlasiEslesmelerBenzeriBilinenServisSadeceKendiAlanlari(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	simdi := time.Now().Add(-time.Hour)
	seed(t, s, simdi,
		ev("instagram.com", 7), ev("cdninstagram.com", 3), ev("notinstagram.com", 1))

	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "instagram.com", Kategori: "sosyal_medya", ServisID: "instagram"},
		{Domain: "cdninstagram.com", Kategori: "sosyal_medya", ServisID: "instagram"},
	}, KaynakGomulu); err != nil {
		t.Fatalf("KategoriYaz: %v", err)
	}

	sonuc, err := s.OlasiEslesmeler("instagram", "benzeri")
	if err != nil {
		t.Fatalf("OlasiEslesmeler: %v", err)
	}
	alanlar := map[string]bool{}
	for _, e := range sonuc.Eslesenler {
		alanlar[e.Domain] = true
	}
	if !alanlar["instagram.com"] || !alanlar["cdninstagram.com"] {
		t.Errorf("bilinen servis alan adlari eksik: %+v", sonuc.Eslesenler)
	}
	// "notinstagram.com" katalogda YOK ama kimlik etiketi "instagram"
	// kelimesini ICERIYOR -- alt dize aramasi hala devrede oldugu icin
	// bu da eslesmeli (dnsfilter/benzeri_test.go'daki
	// TestBenzeriBilinenMarkaServisAlanAdlarinaGenislerVeAltDizeyiKorur
	// ile SIMETRIK).
	if !alanlar["notinstagram.com"] {
		t.Error("notinstagram.com eslesmedi -- alt dize aramasi bilinen markalarda da devrede kalmaliydi")
	}
}

// Bos hedef ya da OpenObserve baglantisi yoksa GUVENLI davranmali.
func TestOlasiEslesmelerBosHedefBosSonucDoner(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	sonuc, err := s.OlasiEslesmeler("", "tam")
	if err != nil {
		t.Fatalf("OlasiEslesmeler: %v", err)
	}
	if len(sonuc.Eslesenler) != 0 {
		t.Errorf("bos hedef icin eslesen donmemeliydi: %+v", sonuc.Eslesenler)
	}
}

func TestOlasiEslesmelerBaglantiYokIseHataDoner(t *testing.T) {
	s := newTestStore(t) // OpenObserveBagla cagrilmadi
	if _, err := s.OlasiEslesmeler("twitch", "benzeri"); err == nil {
		t.Error("baglanti yokken hata beklenirdi")
	}
}

// ---- test yardimcilari ----

type tohumKayit struct {
	qname string
	adet  int
}

func ev(qname string, adet int) tohumKayit { return tohumKayit{qname: qname, adet: adet} }

// seed, her tohumKayit icin "adet" kadar tekrar eden Event yazar --
// OlasiEslesmeler'in GROUP BY ... count(*) sorgusunun gercek sorgu
// tekrarlarini dogru saydigini kanitlamak icin.
func seed(t *testing.T, s *Store, taban time.Time, kayitlar ...tohumKayit) {
	t.Helper()
	var events []Event
	for _, k := range kayitlar {
		for i := 0; i < k.adet; i++ {
			events = append(events, Event{
				TS:       taban.Add(time.Duration(i) * time.Second),
				ClientIP: "192.168.1.50", QName: k.qname, QType: "A", Rcode: "NOERROR", Decision: "allow",
			})
		}
	}
	if _, err := s.WriteBatch(events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
}

// --------------------------------------------------------------------
// openobserve_test.go
// --------------------------------------------------------------------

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

// --------------------------------------------------------------------
// politika_test.go
// --------------------------------------------------------------------

func TestKuralEkleVeListele(t *testing.T) {
	s := newTestStore(t)

	id, err := s.KuralEkle(Kural{Hedef: "instagram.com", Aksiyon: "block", Olusturan: "berkay"})
	if err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}
	if id == 0 {
		t.Error("id donmedi")
	}

	kurallar, err := s.Kurallar()
	if err != nil {
		t.Fatalf("Kurallar: %v", err)
	}
	if len(kurallar) != 1 {
		t.Fatalf("%d kural dondu, 1 bekleniyordu", len(kurallar))
	}

	k := kurallar[0]
	if k.Hedef != "instagram.com" || k.Aksiyon != "block" || k.Olusturan != "berkay" {
		t.Errorf("kural yanlis: %+v", k)
	}
	// Varsayilanlar: tekil alan adi, global kapsam.
	if k.HedefTipi != "domain" || k.KapsamTipi != "global" {
		t.Errorf("varsayilanlar uygulanmadi: %+v", k)
	}
	if k.Olusturuldu.IsZero() {
		t.Error("olusturuldu bos")
	}
}

// Bos kural tablosu = HICBIR SEY ENGELLI DEGIL. Projenin acik kurali bu;
// bir regresyon burada yakalanmali.
func TestKurallarBosTabloBosDoner(t *testing.T) {
	s := newTestStore(t)
	kurallar, err := s.Kurallar()
	if err != nil {
		t.Fatalf("Kurallar: %v", err)
	}
	if len(kurallar) != 0 {
		t.Errorf("%d kural dondu, bos olmaliydi", len(kurallar))
	}
}

// Ayni hedefe ikinci kez kural konursa ustune yazilmali. Aksi halde
// panelde ayni alan adi iki satir olarak gorunur ve hangisinin gecerli
// oldugu kayit sirasina kalirdi.
func TestKuralEkleAyniHedefiGunceller(t *testing.T) {
	s := newTestStore(t)

	if _, err := s.KuralEkle(Kural{Hedef: "instagram.com", Aksiyon: "watch"}); err != nil {
		t.Fatalf("ilk ekleme: %v", err)
	}
	if _, err := s.KuralEkle(Kural{Hedef: "instagram.com", Aksiyon: "block"}); err != nil {
		t.Fatalf("ikinci ekleme: %v", err)
	}

	kurallar, _ := s.Kurallar()
	if len(kurallar) != 1 {
		t.Fatalf("%d kural var, 1 olmaliydi (ustune yazilmaliydi)", len(kurallar))
	}
	if kurallar[0].Aksiyon != "block" {
		t.Errorf("aksiyon = %q, guncellenmis olmaliydi", kurallar[0].Aksiyon)
	}
}

// Alan adi NORMALLESTIRILEREK saklanmali: kullanici "  INSTAGRAM.com. "
// yazarsa bu, "instagram.com" ile AYNI kural olmali. Aksi halde ayni site
// icin birden fazla kural olusur ve biri silindiginde digeri kalir.
func TestKuralEkleHedefiNormallestirir(t *testing.T) {
	s := newTestStore(t)

	for _, girdi := range []string{"  INSTAGRAM.com. ", "instagram.COM", "instagram.com"} {
		if _, err := s.KuralEkle(Kural{Hedef: girdi, Aksiyon: "block"}); err != nil {
			t.Fatalf("KuralEkle(%q): %v", girdi, err)
		}
	}

	kurallar, _ := s.Kurallar()
	if len(kurallar) != 1 {
		t.Fatalf("%d kural var, normallestirme sonrasi 1 olmaliydi: %+v", len(kurallar), kurallar)
	}
	if kurallar[0].Hedef != "instagram.com" {
		t.Errorf("hedef = %q, normallestirilmis olmaliydi", kurallar[0].Hedef)
	}
}

func TestKuralSil(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.KuralEkle(Kural{Hedef: "ornek.com", Aksiyon: "block"})

	if err := s.KuralSil(id); err != nil {
		t.Fatalf("KuralSil: %v", err)
	}
	kurallar, _ := s.Kurallar()
	if len(kurallar) != 0 {
		t.Errorf("kural silinmedi: %+v", kurallar)
	}
}

// Olmayan bir id silinmeye calisilirsa bunu SESSIZ gecmemeli: panel
// "silindi" der ama kural durmaya devam ederdi.
func TestKuralSilOlmayanIdHataDoner(t *testing.T) {
	s := newTestStore(t)
	if err := s.KuralSil(9999); err == nil {
		t.Error("olmayan id icin hata beklenirdi")
	}
}

// Gecersiz aksiyon veritabanina GIRMEMELI: dnsfilter bilmedigi bir
// aksiyonla karsilastiginda ne yapacagini bilemez.
func TestKuralEkleGecersizAksiyonuReddeder(t *testing.T) {
	s := newTestStore(t)
	for _, a := range []string{"", "sil", "BLOCK", "engelle"} {
		if _, err := s.KuralEkle(Kural{Hedef: "ornek.com", Aksiyon: a}); err == nil {
			t.Errorf("aksiyon %q kabul edildi, reddedilmeliydi", a)
		}
	}
}

// Bos hedef, domainmatch'te KOK dugumu isaretler ve HER sorguyu
// eslestirirdi -- tek satirlik bir hata tum internetin engellenmesi
// demek olurdu. Depo katmani bunu kabul etmemeli.
func TestKuralEkleBosHedefiReddeder(t *testing.T) {
	s := newTestStore(t)
	for _, h := range []string{"", "   ", ".", "..."} {
		if _, err := s.KuralEkle(Kural{Hedef: h, Aksiyon: "block"}); err == nil {
			t.Errorf("hedef %q kabul edildi, reddedilmeliydi", h)
		}
	}
}

// Kural surumu her DEGISIKLIKTE artmali: dnsfilter bunu izleyip trie'yi
// yeniden kuruyor.
func TestKuralSurumuDegisiklikteArtar(t *testing.T) {
	s := newTestStore(t)
	bas := s.KuralSurumu()

	id, _ := s.KuralEkle(Kural{Hedef: "a.com", Aksiyon: "block"})
	sonraEkleme := s.KuralSurumu()
	if sonraEkleme <= bas {
		t.Errorf("ekleme surumu artirmadi: %d -> %d", bas, sonraEkleme)
	}

	_ = s.KuralSil(id)
	if s.KuralSurumu() <= sonraEkleme {
		t.Errorf("silme surumu artirmadi: %d -> %d", sonraEkleme, s.KuralSurumu())
	}
}

// Cok uzun hedef reddedilmeli: alan adi sinirlari belli (RFC 1035: 253
// bayt) ve sinirsiz metin hem veritabanini hem panel gorunumunu bozar.
func TestKuralEkleCokUzunHedefiReddeder(t *testing.T) {
	s := newTestStore(t)
	uzun := strings.Repeat("a", 300) + ".com"
	if _, err := s.KuralEkle(Kural{Hedef: uzun, Aksiyon: "block"}); err == nil {
		t.Error("300+ karakterlik hedef kabul edildi")
	}
}

// Tek etiketli hedef ("com", "net", "tr") ya da bir public suffix'in
// TAMAMI ("com.tr", "co.uk") reddedilmeli: boyle bir kural o uzantiyi
// tasiyan HER alan adini kapatirdi (windowsupdate.com dahil).
func TestKuralEkleTekEtiketliHedefiReddeder(t *testing.T) {
	s := newTestStore(t)
	for _, h := range []string{"com", "net", "tr", "com.tr", "co.uk"} {
		if _, err := s.KuralEkle(Kural{Hedef: h, Aksiyon: "block"}); err == nil {
			t.Errorf("hedef %q kabul edildi, reddedilmeliydi (public suffix)", h)
		}
	}
	kurallar, _ := s.Kurallar()
	if len(kurallar) != 0 {
		t.Errorf("reddedilen hedefler kaydedilmis: %+v", kurallar)
	}
}

// Bilinmeyen ama COK etiketli bir uzanti (ornegin "twitch.qgl") public
// suffix DEGIL -- kabul edilmeli. Sadece hedefin TAMAMI bir uzanti
// oldugunda reddediliyoruz.
func TestKuralEkleBilinmeyenUzantiliCokEtiketliHedefiKabulEder(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.KuralEkle(Kural{Hedef: "twitch.qgl", Aksiyon: "block"}); err != nil {
		t.Fatalf("twitch.qgl reddedildi: %v", err)
	}
}

// Panele URL yapistirilirsa (adres cubugundan kopyala-yapistir) sema,
// kullanici bilgisi, port ve yol/sorgu/parca temizlenip yalnizca ana
// bilgisayar adi saklanmali.
func TestKuralEkleURLYapistirilinciTemizler(t *testing.T) {
	s := newTestStore(t)
	girdi := "https://user:pass@www.instagram.com:443/accounts/login?x=1#f"
	if _, err := s.KuralEkle(Kural{Hedef: girdi, Aksiyon: "block"}); err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}
	kurallar, _ := s.Kurallar()
	if len(kurallar) != 1 || kurallar[0].Hedef != "www.instagram.com" {
		t.Errorf("hedef = %+v, \"www.instagram.com\" olmaliydi", kurallar)
	}
}

// Gorunmez Unicode karakterler (sifir genislikli bosluk, BOM, kirilmaz
// bosluk) sessizce gecerli bir kurali bozardi -- "instagram.com" ile
// gorunusce ayni ama ASLA eslesmeyen bir hedef olustururdu.
func TestKuralEkleGorunmezKarakterleriTemizler(t *testing.T) {
	s := newTestStore(t)
	girdi := "instagram​.com" // sifir genislikli bosluk
	if _, err := s.KuralEkle(Kural{Hedef: girdi, Aksiyon: "block"}); err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}
	kurallar, _ := s.Kurallar()
	if len(kurallar) != 1 || kurallar[0].Hedef != "instagram.com" {
		t.Errorf("hedef = %+v, \"instagram.com\" olmaliydi", kurallar)
	}
}

// Etiket icinde gecerli bir DNS karakteri olmayan bosluk gibi karakterler
// SESSIZCE kabul edilmemeli -- boyle bir kural hicbir zaman eslesmezdi.
func TestKuralEkleGecersizKarakterIcerenHedefiReddeder(t *testing.T) {
	s := newTestStore(t)
	for _, h := range []string{"instagram .com", "insta gram.com"} {
		if _, err := s.KuralEkle(Kural{Hedef: h, Aksiyon: "block"}); err == nil {
			t.Errorf("hedef %q kabul edildi, reddedilmeliydi", h)
		}
	}
}

// Turkce (ve genel olarak IDN) alan adlari punycode'a cevrilmeli: gercek
// DNS sorgusu punycode formuyla gelir ("xn--trkiye-3ya.com"), Turkce
// harfli kural bu sorguyla HICBIR ZAMAN eslesmezdi.
func TestKuralEkleIDNAlanAdiniPunycodeCevirir(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.KuralEkle(Kural{Hedef: "türkiye.com", Aksiyon: "block"}); err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}
	kurallar, _ := s.Kurallar()
	if len(kurallar) != 1 || kurallar[0].Hedef != "xn--trkiye-3ya.com" {
		t.Errorf("hedef = %+v, punycode'a cevrilmis olmaliydi", kurallar)
	}
}

// Saf bir IP adresi alan adi degildir; boyle bir kural domainmatch
// trie'sinde hicbir DNS sorgusuyla (qname her zaman bir isimdir)
// eslesmez, sessizce ise yaramayan bir kural olusturur.
func TestKuralEkleSafIPHedefiReddeder(t *testing.T) {
	s := newTestStore(t)
	for _, h := range []string{"1.1.1.1", "8.8.8.8"} {
		if _, err := s.KuralEkle(Kural{Hedef: h, Aksiyon: "block"}); err == nil {
			t.Errorf("hedef %q kabul edildi, reddedilmeliydi", h)
		}
	}
}

// Etiket basinda/sonunda tire ya da bos etiket (art arda nokta) RFC
// 1035'e gore gecersizdir -- boyle bir hedef hicbir gercek DNS sorgusuyla
// eslesmez.
func TestKuralEkleGecersizEtiketYapisiniReddeder(t *testing.T) {
	s := newTestStore(t)
	for _, h := range []string{"-instagram.com", "instagram-.com", "a..b.com"} {
		if _, err := s.KuralEkle(Kural{Hedef: h, Aksiyon: "block"}); err == nil {
			t.Errorf("hedef %q kabul edildi, reddedilmeliydi", h)
		}
	}
}

// "_" ile BASLAYAN etiketler gercek, yaygin DNS adlaridir (DDR kesfi,
// ACME sertifika dogrulama) -- IDNA'nin genel LDH kurali bunlari
// ONCEDEN sessizce reddediyordu, panelden hic yazilamiyorlardi.
func TestKuralEkleAltCizgiIleBaslayanEtiketiKabulEder(t *testing.T) {
	s := newTestStore(t)
	for _, h := range []string{"_dns.resolver.arpa", "_acme-challenge.ornek.com"} {
		if _, err := s.KuralEkle(Kural{Hedef: h, Aksiyon: "block"}); err != nil {
			t.Errorf("hedef %q reddedildi: %v", h, err)
		}
	}
}

// Muafiyet YALNIZCA etiketin BASINDAKI alt cizgi icin -- ortada gecen
// bir alt cizgi (gercek bir DNS etiketinde hala gecersiz) hala
// REDDEDILMELI. Asiri gevsetme, Grup 0'in kapattigi "sessiz bozuk
// kural" sinifini kismen geri acardi.
func TestKuralEkleEtiketOrtasindaAltCizgiOlaniHalaReddeder(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.KuralEkle(Kural{Hedef: "foo_bar.com", Aksiyon: "block"}); err == nil {
		t.Error("etiket ortasinda alt cizgi kabul edildi, reddedilmeliydi")
	}
}

// 63 baytlik etiket sinirini (RFC 1035) asan tek bir etiket, toplam hedef
// 253 bayt sinirinin ALTINDA kalsa bile reddedilmeli.
func TestKuralEkleAsiriUzunEtiketiReddeder(t *testing.T) {
	s := newTestStore(t)
	uzunEtiket := strings.Repeat("a", 64) + ".com" // etiket 64 bayt, sinir 63
	if _, err := s.KuralEkle(Kural{Hedef: uzunEtiket, Aksiyon: "block"}); err == nil {
		t.Error("64 baytlik etiket kabul edildi, reddedilmeliydi")
	}
}

// "benzeri" modu, hedef_tipi=domain icin UCUNCU esleme degeri: kullanici
// bir DOMAIN degil, noktasiz bir MARKA KELIMESI yazar ("instagram"). Bu
// yuzden normal alan adi ardisikligindan (URL ayiklama, IDN, public
// suffix) GECMEZ -- o denetimler bir kelime icin anlamsiz, hatta
// "instagram" gibi tek etiketli bir kelime public suffix korumasina
// takilip YANLISLIKLA reddedilirdi (bkz. TestKuralEkleTekEtiketliHedefiReddeder).
func TestKuralEkleBenzeriModuMarkaTokenKabulEder(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.KuralEkle(Kural{Hedef: "instagram", Esleme: "benzeri", Aksiyon: "block"}); err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}
	kurallar, _ := s.Kurallar()
	if len(kurallar) != 1 || kurallar[0].Hedef != "instagram" || kurallar[0].Esleme != "benzeri" {
		t.Errorf("kural = %+v, hedef=instagram esleme=benzeri olmaliydi", kurallar)
	}
}

// "benzeri" modunda NOKTA ICEREN bir hedef REDDEDILMELI: bu modun butun
// anlami noktasiz bir kelime uzerinden calismak (Aho-Corasick alt dize
// aramasi). Nokta iceren bir girdi kullanicinin yanlis modu sectigini
// gosterir -- "tumu" ya da "esittir" onerilerek reddedilir.
func TestKuralEkleBenzeriModuNoktaliHedefiReddeder(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.KuralEkle(Kural{Hedef: "instagram.com", Esleme: "benzeri", Aksiyon: "block"}); err == nil {
		t.Error("noktali hedef 'benzeri' modunda kabul edildi, reddedilmeliydi")
	}
}

// Buyuk harf ve bosluk normallestirilmeli -- diger tum hedef turleriyle
// AYNI tutarlilik beklentisi.
func TestKuralEkleBenzeriModuBuyukHarfVeBosluguNormallestirir(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.KuralEkle(Kural{Hedef: "  INSTAGRAM  ", Esleme: "benzeri", Aksiyon: "block"}); err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}
	kurallar, _ := s.Kurallar()
	if len(kurallar) != 1 || kurallar[0].Hedef != "instagram" {
		t.Errorf("hedef = %+v, \"instagram\"e normallestirilmis olmaliydi", kurallar)
	}
}

// Gecersiz karakter iceren bir "marka kelimesi" ("insta gram" ic bosluklu,
// "insta_gram" alt cizgili) reddedilmeli -- boyle bir deger hicbir gercek
// DNS etiketinde olusamaz.
func TestKuralEkleBenzeriModuGecersizKarakterIcerenTokenReddeder(t *testing.T) {
	s := newTestStore(t)
	for _, h := range []string{"insta gram", "insta_gram", "insta/gram", "insta@gram"} {
		if _, err := s.KuralEkle(Kural{Hedef: h, Esleme: "benzeri", Aksiyon: "block"}); err == nil {
			t.Errorf("hedef %q kabul edildi, reddedilmeliydi", h)
		}
	}
}

// Asgari uzunluk siniri BILINCLI OLARAK YOK (bkz. tasarim tartismasi:
// kisa markalar -- "x", "vk", "ok" -- gercek ve gecerli; risk kontrolu
// backend'de degil panelin "bu kural neleri kapatacak" onizlemesinde,
// bkz. 3.9).
// Kisa (asgari 3 karakterden az) bir "benzeri" token'i BILINEN bir
// servise (katalogda kayitli) ait olsa BILE reddedilmemeli: alt dize
// otomatina girmese de servisin KENDI katalog alan adlari icin AYRI,
// exact-match bir trie'ye eklenir (bkz. dnsfilter kurallariYukle,
// BenzeriBilinenDomainleri) -- bu yolda alt dize false-positive riski
// YOK, "x" (eski Twitter) gibi kisa ama gercek markalar hala calismali.
func TestKuralEkleBenzeriModuKisaTokenKatalogluysaKabulEder(t *testing.T) {
	s := newTestStore(t)
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "x.com", Kategori: "sosyal_medya", ServisID: "x"},
	}, KaynakKatalogAdGuard); err != nil {
		t.Fatalf("KategoriYaz: %v", err)
	}
	if _, err := s.KuralEkle(Kural{Hedef: "x", Esleme: "benzeri", Aksiyon: "block"}); err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}
}

// Kisa VE bilinmeyen (katalogda kayitli olmayan) bir "benzeri" token'i
// REDDEDILMELI: ne alt dize otomatina girer (asgari uzunluk altinda) ne
// de bilinen-servis trie'sine (katalogda yok) -- kaydedilse PANELDE aktif
// gorunur ama fiilen hicbir seyi eslestirmezdi (kanit tabanli denetimde
// bulundu, bkz. TestDenetimKisaMarkaTokeniSessizceEtkisizMi,
// dnsfilter/zzdenetim_gecici_test.go).
func TestKuralEkleBenzeriModuKisaTokenKatalogsuzsaReddeder(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.KuralEkle(Kural{Hedef: "vk", Esleme: "benzeri", Aksiyon: "block"}); err == nil {
		t.Fatal("KuralEkle: kisa/katalogsuz token kabul edildi, fiilen etkisiz bir kural sessizce kaydedildi")
	}
}

// ---------------------------------------------------------- KuralGuncelle

// Kuralin ADI degistiginde satir YERINDE guncellenmeli: id ayni kalmali,
// eski hedefle ikinci bir satir birakilmamali. Panelin "kurala tikla,
// duzenle" akisi buna dayaniyor -- KuralEkle bunu yapamaz, cunku ustune
// yazmasi hedef adina bakiyor.
func TestKuralGuncelleHedefiDegistirir(t *testing.T) {
	s := newTestStore(t)

	id, err := s.KuralEkle(Kural{Hedef: "instagram.com", Aksiyon: "block", Olusturan: "berkay"})
	if err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}

	if err := s.KuralGuncelle(id, Kural{
		Hedef: "twitter.com", Aksiyon: "deny", Esleme: "tam", Olusturan: "ayse",
	}); err != nil {
		t.Fatalf("KuralGuncelle: %v", err)
	}

	kurallar, _ := s.Kurallar()
	if len(kurallar) != 1 {
		t.Fatalf("%d kural var, 1 olmaliydi (eski satir kalmis)", len(kurallar))
	}
	k := kurallar[0]
	if k.ID != id {
		t.Errorf("id = %d, %d olmaliydi (satir yerinde guncellenmeliydi)", k.ID, id)
	}
	if k.Hedef != "twitter.com" || k.Aksiyon != "deny" || k.Esleme != "tam" {
		t.Errorf("kural guncellenmemis: %+v", k)
	}
	// Kurali en son kim birakti sorusunun cevabi panelde gorunuyor.
	if k.Olusturan != "ayse" {
		t.Errorf("olusturan = %q, %q olmaliydi", k.Olusturan, "ayse")
	}
}

// Guncelleme kuralin SIRASINI bozmamali: oncelik formda yok, surukle-birak
// ile ayarlaniyor. Bir kuralin aksiyonunu degistirmek onu listenin
// basina/sonuna atlatirsa siralama anlamini yitirirdi.
func TestKuralGuncelleOncelikleriKorur(t *testing.T) {
	s := newTestStore(t)

	id, err := s.KuralEkle(Kural{Hedef: "instagram.com", Aksiyon: "block", Oncelik: 7})
	if err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}
	if err := s.KuralGuncelle(id, Kural{Hedef: "instagram.com", Aksiyon: "deny"}); err != nil {
		t.Fatalf("KuralGuncelle: %v", err)
	}

	kurallar, _ := s.Kurallar()
	if kurallar[0].Oncelik != 7 {
		t.Errorf("oncelik = %d, 7 olmaliydi", kurallar[0].Oncelik)
	}
}

// Yalnizca aksiyonu degistirmek (en sik durum: engel -> yonlendir) tek
// satiri guncellemeli.
func TestKuralGuncelleYalnizAksiyonuDegistirir(t *testing.T) {
	s := newTestStore(t)

	id, _ := s.KuralEkle(Kural{Hedef: "instagram.com", Aksiyon: "block"})
	if err := s.KuralGuncelle(id, Kural{Hedef: "instagram.com", Aksiyon: "deny"}); err != nil {
		t.Fatalf("KuralGuncelle: %v", err)
	}

	kurallar, _ := s.Kurallar()
	if len(kurallar) != 1 || kurallar[0].Aksiyon != "deny" {
		t.Errorf("kurallar = %+v", kurallar)
	}
}

// Bir kural BASKA bir kuralin hedefine tasinamaz: benzersiz indeks zaten
// engelliyor ama hata ANLASILIR olmali ("UNIQUE constraint failed" degil).
func TestKuralGuncelleCakismayiBildirir(t *testing.T) {
	s := newTestStore(t)

	id, _ := s.KuralEkle(Kural{Hedef: "instagram.com", Aksiyon: "block"})
	if _, err := s.KuralEkle(Kural{Hedef: "twitter.com", Aksiyon: "block"}); err != nil {
		t.Fatalf("ikinci kural: %v", err)
	}

	err := s.KuralGuncelle(id, Kural{Hedef: "twitter.com", Aksiyon: "block"})
	if !errors.Is(err, ErrKuralCakismasi) {
		t.Fatalf("hata = %v, ErrKuralCakismasi bekleniyordu", err)
	}

	// Cakisma yazmayi TUMDEN geri almali: ilk kural eski hedefinde durmali.
	kurallar, _ := s.Kurallar()
	if len(kurallar) != 2 {
		t.Fatalf("%d kural var, 2 olmaliydi", len(kurallar))
	}
}

// Olmayan kurali guncellemek ErrKuralYok donmeli: panel "kaydedildi"
// deyip hicbir sey degismemis olmamali (silinmis bir kural duzenlenirken).
func TestKuralGuncelleOlmayanKuralaHataDoner(t *testing.T) {
	s := newTestStore(t)

	err := s.KuralGuncelle(4242, Kural{Hedef: "instagram.com", Aksiyon: "block"})
	if !errors.Is(err, ErrKuralYok) {
		t.Fatalf("hata = %v, ErrKuralYok bekleniyordu", err)
	}
}

// Dogrulama KuralEkle ile AYNI yoldan gecmeli: guncelleme, ekleme uctan
// reddedilen bir degeri arka kapidan sokamamali.
func TestKuralGuncelleGecersizAksiyonuReddeder(t *testing.T) {
	s := newTestStore(t)

	id, _ := s.KuralEkle(Kural{Hedef: "instagram.com", Aksiyon: "block"})
	if err := s.KuralGuncelle(id, Kural{Hedef: "instagram.com", Aksiyon: "sallama"}); err == nil {
		t.Fatal("gecersiz aksiyon kabul edildi")
	}

	kurallar, _ := s.Kurallar()
	if kurallar[0].Aksiyon != "block" {
		t.Errorf("aksiyon = %q, degismemeliydi", kurallar[0].Aksiyon)
	}
}

// Guncelleme kural SURUMUNU artirmali: dnsfilter degisikligi ancak boyle
// farkediyor. Bu satir olmadan kural veritabaninda degisir ama DNS
// yolunda eski hali gecerli kalirdi.
func TestKuralGuncelleSurumuArtirir(t *testing.T) {
	s := newTestStore(t)

	id, _ := s.KuralEkle(Kural{Hedef: "instagram.com", Aksiyon: "block"})
	once := s.KuralSurumu()
	if err := s.KuralGuncelle(id, Kural{Hedef: "instagram.com", Aksiyon: "deny"}); err != nil {
		t.Fatalf("KuralGuncelle: %v", err)
	}
	if s.KuralSurumu() == once {
		t.Error("kural surumu artmadi")
	}
}

// Kural guncellemesi OLUSTURULMA TARIHINI korumali. Aylar once yazilmis
// bir kuralin yalniz aksiyonunu degistirmek, paneldeki "Eklendi"
// tarihini bugune atlatmamali -- sessiz bir gecmis kaybi olurdu.
func TestKuralGuncelleOlusturulmaTarihiniKorur(t *testing.T) {
	s := newTestStore(t)

	eski := time.Now().Add(-90 * 24 * time.Hour).Truncate(time.Second)
	id, err := s.KuralEkle(Kural{
		Hedef: "instagram.com", Aksiyon: "block", Olusturan: "berkay", Olusturuldu: eski,
	})
	if err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}

	if err := s.KuralGuncelle(id, Kural{
		Hedef: "instagram.com", Aksiyon: "deny", Olusturan: "ayse",
	}); err != nil {
		t.Fatalf("KuralGuncelle: %v", err)
	}

	kurallar, _ := s.Kurallar()
	got := kurallar[0].Olusturuldu.UTC().Truncate(time.Second)
	if !got.Equal(eski.UTC().Truncate(time.Second)) {
		t.Errorf("olusturuldu = %v, %v olarak KORUNMALIYDI", got, eski.UTC().Truncate(time.Second))
	}
	// Buna karsilik "kim birakti" GUNCELLENMELI.
	if kurallar[0].Olusturan != "ayse" {
		t.Errorf("olusturan = %q, %q olmaliydi", kurallar[0].Olusturan, "ayse")
	}
}

// --------------------------------------------------------------------
// preset_test.go
// --------------------------------------------------------------------

func TestPresetOlusturVeListele(t *testing.T) {
	s := newTestStore(t)

	id, err := s.PresetOlustur(Preset{
		Isim:              "Sinirli E-ticaret",
		TabanKategori:     "e_ticaret",
		VarsayilanAksiyon: "allow",
		Girdiler:          []PresetGirdi{{ServisID: "aliexpress", Aksiyon: "block"}},
	})
	if err != nil {
		t.Fatalf("PresetOlustur: %v", err)
	}
	if id == 0 {
		t.Error("id donmedi")
	}

	presetler, err := s.Presetler()
	if err != nil {
		t.Fatalf("Presetler: %v", err)
	}
	if len(presetler) != 1 {
		t.Fatalf("%d preset dondu, 1 bekleniyordu", len(presetler))
	}
	p := presetler[0]
	if p.Isim != "Sinirli E-ticaret" || p.TabanKategori != "e_ticaret" || p.VarsayilanAksiyon != "allow" {
		t.Errorf("preset yanlis: %+v", p)
	}
	if len(p.Girdiler) != 1 || p.Girdiler[0].ServisID != "aliexpress" || p.Girdiler[0].Aksiyon != "block" {
		t.Errorf("girdiler yanlis: %+v", p.Girdiler)
	}
}

func TestPresetOlusturVarsayilanAksiyonWatch(t *testing.T) {
	s := newTestStore(t)
	id, err := s.PresetOlustur(Preset{Isim: "Test", TabanKategori: "haber"})
	if err != nil {
		t.Fatalf("PresetOlustur: %v", err)
	}
	presetler, _ := s.Presetler()
	for _, p := range presetler {
		if p.ID == id && p.VarsayilanAksiyon != "watch" {
			t.Errorf("varsayilan aksiyon = %q, \"watch\" bekleniyordu", p.VarsayilanAksiyon)
		}
	}
}

func TestPresetOlusturGecersizAksiyonReddedilir(t *testing.T) {
	s := newTestStore(t)
	_, err := s.PresetOlustur(Preset{
		Isim: "Test", TabanKategori: "haber", VarsayilanAksiyon: "sil",
	})
	if err == nil {
		t.Error("gecersiz varsayilan aksiyon kabul edildi")
	}

	_, err = s.PresetOlustur(Preset{
		Isim: "Test", TabanKategori: "haber", VarsayilanAksiyon: "allow",
		Girdiler: []PresetGirdi{{ServisID: "x", Aksiyon: "sil"}},
	})
	if err == nil {
		t.Error("gecersiz girdi aksiyonu kabul edildi")
	}
}

func TestPresetOlusturBosIsimReddedilir(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.PresetOlustur(Preset{TabanKategori: "haber"}); err == nil {
		t.Error("bos isim kabul edildi")
	}
}

func TestPresetGuncelleGirdileriDegistirir(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.PresetOlustur(Preset{
		Isim: "Test", TabanKategori: "e_ticaret", VarsayilanAksiyon: "allow",
		Girdiler: []PresetGirdi{{ServisID: "aliexpress", Aksiyon: "block"}},
	})

	err := s.PresetGuncelle(id, Preset{
		Isim: "Test", TabanKategori: "e_ticaret", VarsayilanAksiyon: "block",
		Girdiler: []PresetGirdi{{ServisID: "amazon", Aksiyon: "allow"}},
	}, "berkay")
	if err != nil {
		t.Fatalf("PresetGuncelle: %v", err)
	}

	presetler, _ := s.Presetler()
	if len(presetler) != 1 {
		t.Fatalf("%d preset dondu, 1 bekleniyordu", len(presetler))
	}
	p := presetler[0]
	if p.VarsayilanAksiyon != "block" {
		t.Errorf("varsayilan aksiyon guncellenmedi: %+v", p)
	}
	if len(p.Girdiler) != 1 || p.Girdiler[0].ServisID != "amazon" {
		t.Errorf("girdiler eskiyle yenisi karismis olabilir: %+v", p.Girdiler)
	}
}

func TestPresetGuncelleOlmayanIdHataDoner(t *testing.T) {
	s := newTestStore(t)
	err := s.PresetGuncelle(999, Preset{Isim: "x", TabanKategori: "haber"}, "berkay")
	if !errors.Is(err, ErrPresetYok) {
		t.Errorf("hata = %v, ErrPresetYok bekleniyordu", err)
	}
}

func TestPresetGuncelleAtanmisikenTabanKategoriDegistirmeReddedilir(t *testing.T) {
	s := newTestStore(t)
	s.KategorileriTohumla()
	id, _ := s.PresetOlustur(Preset{Isim: "Test", TabanKategori: "e_ticaret"})
	if err := s.AtamaYap(PresetAtama{
		KapsamTipi: "grup", Kapsam: "misafir", Kategori: "e_ticaret", PresetID: id,
	}, "berkay"); err != nil {
		t.Fatalf("AtamaYap: %v", err)
	}

	err := s.PresetGuncelle(id, Preset{Isim: "Test", TabanKategori: "haber"}, "berkay")
	if err == nil {
		t.Error("atanmis presetin taban kategorisi degistirilmesine izin verildi")
	}

	// Ayni preseti taban kategoriyi DEGISTIRMEDEN guncellemek hala calismali
	// (isim/varsayilan_aksiyon/girdiler serbest).
	if err := s.PresetGuncelle(id, Preset{
		Isim: "Test 2", TabanKategori: "e_ticaret", VarsayilanAksiyon: "block",
	}, "berkay"); err != nil {
		t.Errorf("ayni kategoriyle guncelleme reddedildi: %v", err)
	}
}

func TestPresetGuncelleAtanmamiskenTabanKategoriDegisir(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.PresetOlustur(Preset{Isim: "Test", TabanKategori: "e_ticaret"})

	if err := s.PresetGuncelle(id, Preset{Isim: "Test", TabanKategori: "haber"}, "berkay"); err != nil {
		t.Fatalf("PresetGuncelle: %v", err)
	}

	presetler, _ := s.Presetler()
	if len(presetler) != 1 || presetler[0].TabanKategori != "haber" {
		t.Errorf("taban kategori guncellenmedi: %+v", presetler)
	}
}

func TestPresetSilKullanilmiyorsaSilinir(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.PresetOlustur(Preset{Isim: "Test", TabanKategori: "haber"})

	if err := s.PresetSil(id); err != nil {
		t.Fatalf("PresetSil: %v", err)
	}
	presetler, _ := s.Presetler()
	if len(presetler) != 0 {
		t.Errorf("preset silinmedi: %+v", presetler)
	}
}

func TestPresetSilOlmayanIdHataDoner(t *testing.T) {
	s := newTestStore(t)
	if err := s.PresetSil(999); !errors.Is(err, ErrPresetYok) {
		t.Errorf("hata = %v, ErrPresetYok bekleniyordu", err)
	}
}

func TestAtamaYapPolitikaKurallariniMateryalizeEder(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.KategorileriTohumla(); err != nil {
		t.Fatalf("servis tohumu: %v", err)
	}
	id, _ := s.PresetOlustur(Preset{
		Isim: "Sinirli E-ticaret", TabanKategori: "e_ticaret", VarsayilanAksiyon: "allow",
		Girdiler: []PresetGirdi{{ServisID: "aliexpress", Aksiyon: "block"}},
	})

	err := s.AtamaYap(PresetAtama{
		KapsamTipi: "grup", Kapsam: "misafir", Kategori: "e_ticaret", PresetID: id,
	}, "berkay")
	if err != nil {
		t.Fatalf("AtamaYap: %v", err)
	}

	kurallar, err := s.Kurallar()
	if err != nil {
		t.Fatalf("Kurallar: %v", err)
	}

	var katKural, servisKural *Kural
	for i := range kurallar {
		k := &kurallar[i]
		if k.KapsamTipi != "grup" || k.Kapsam != "misafir" {
			continue
		}
		switch {
		case k.HedefTipi == "kategori" && k.Hedef == "e_ticaret":
			katKural = k
		case k.HedefTipi == "servis" && k.Hedef == "aliexpress":
			servisKural = k
		}
	}
	if katKural == nil || katKural.Aksiyon != "allow" {
		t.Errorf("kategori kurali yazilmadi ya da aksiyonu yanlis: %+v", katKural)
	}
	if servisKural == nil || servisKural.Aksiyon != "block" {
		t.Errorf("servis kurali yazilmadi ya da aksiyonu yanlis: %+v", servisKural)
	}
}

func TestAtamaKaldirMateryalizasyonuTemizler(t *testing.T) {
	s := newTestStore(t)
	s.KategorileriTohumla()
	id, _ := s.PresetOlustur(Preset{Isim: "Test", TabanKategori: "e_ticaret", VarsayilanAksiyon: "block"})
	s.AtamaYap(PresetAtama{KapsamTipi: "grup", Kapsam: "misafir", Kategori: "e_ticaret", PresetID: id}, "berkay")

	if err := s.AtamaKaldir("grup", "misafir", "e_ticaret"); err != nil {
		t.Fatalf("AtamaKaldir: %v", err)
	}

	kurallar, _ := s.Kurallar()
	for _, k := range kurallar {
		if k.KapsamTipi == "grup" && k.Kapsam == "misafir" {
			t.Errorf("atama kaldirilmasina ragmen kural kaldi: %+v", k)
		}
	}
	atamalar, err := s.PresetAtamalari("grup", "misafir")
	if err != nil {
		t.Fatalf("PresetAtamalari: %v", err)
	}
	if len(atamalar) != 0 {
		t.Errorf("atama tablosunda hala satir var: %+v", atamalar)
	}
}

func TestPresetGuncelleTumAtamalariYenidenMateryalizeEder(t *testing.T) {
	s := newTestStore(t)
	s.KategorileriTohumla()
	id, _ := s.PresetOlustur(Preset{
		Isim: "Test", TabanKategori: "e_ticaret", VarsayilanAksiyon: "allow",
		Girdiler: []PresetGirdi{{ServisID: "aliexpress", Aksiyon: "block"}},
	})
	s.AtamaYap(PresetAtama{KapsamTipi: "grup", Kapsam: "misafir", Kategori: "e_ticaret", PresetID: id}, "berkay")
	s.AtamaYap(PresetAtama{KapsamTipi: "grup", Kapsam: "calisan", Kategori: "e_ticaret", PresetID: id}, "berkay")

	err := s.PresetGuncelle(id, Preset{
		Isim: "Test", TabanKategori: "e_ticaret", VarsayilanAksiyon: "block",
		Girdiler: []PresetGirdi{{ServisID: "amazon", Aksiyon: "allow"}},
	}, "berkay")
	if err != nil {
		t.Fatalf("PresetGuncelle: %v", err)
	}

	kurallar, _ := s.Kurallar()
	for _, kapsam := range []string{"misafir", "calisan"} {
		var buldu bool
		for _, k := range kurallar {
			if k.KapsamTipi == "grup" && k.Kapsam == kapsam &&
				k.HedefTipi == "servis" && k.Hedef == "amazon" && k.Aksiyon == "allow" {
				buldu = true
			}
			if k.KapsamTipi == "grup" && k.Kapsam == kapsam &&
				k.HedefTipi == "servis" && k.Hedef == "aliexpress" {
				t.Errorf("%s: eski girdi (aliexpress) temizlenmemis", kapsam)
			}
		}
		if !buldu {
			t.Errorf("%s: yeni girdi (amazon) materyalize edilmemis", kapsam)
		}
	}
}

func TestPresetSilKullanimdaysaReddedilir(t *testing.T) {
	s := newTestStore(t)
	s.KategorileriTohumla()
	id, _ := s.PresetOlustur(Preset{Isim: "Test", TabanKategori: "e_ticaret"})
	s.AtamaYap(PresetAtama{KapsamTipi: "grup", Kapsam: "misafir", Kategori: "e_ticaret", PresetID: id}, "berkay")

	err := s.PresetSil(id)
	if !errors.Is(err, ErrPresetKullanimda) {
		t.Errorf("hata = %v, ErrPresetKullanimda bekleniyordu", err)
	}
}

func TestAtamaYapKategoriUyusmazsaReddedilir(t *testing.T) {
	s := newTestStore(t)
	s.KategorileriTohumla()
	id, _ := s.PresetOlustur(Preset{Isim: "Test", TabanKategori: "e_ticaret"})

	err := s.AtamaYap(PresetAtama{
		KapsamTipi: "grup", Kapsam: "misafir", Kategori: "haber", PresetID: id,
	}, "berkay")
	if err == nil {
		t.Error("kategori/preset uyusmazligi kabul edildi")
	}
}

// AtamaYap, atamanin KENDI zaman_plani_id'sini materyalize edilen
// 'kategori' satirina, HER girdinin KENDI zaman_plani_id'sini
// materyalize edilen 'servis' satirlarina kopyalamali.
func TestAtamaYapZamanPlaniIdMateryalizeEder(t *testing.T) {
	s := newTestStore(t)
	kategoriPlanID, err := s.ZamanPlaniOlustur(ZamanPlani{
		Isim: "kategori-plani", Tur: TurTekil,
		Araliklar: []ZamanAraligi{{Gunler: []string{"pzt"}, Baslangic: "08:00", Bitis: "18:00"}},
	})
	if err != nil {
		t.Fatalf("ZamanPlaniOlustur (kategori): %v", err)
	}
	servisPlanID, err := s.ZamanPlaniOlustur(ZamanPlani{
		Isim: "servis-plani", Tur: TurTekil,
		Araliklar: []ZamanAraligi{{Gunler: []string{"pzt"}, Baslangic: "12:00", Bitis: "13:00"}},
	})
	if err != nil {
		t.Fatalf("ZamanPlaniOlustur (servis): %v", err)
	}

	presetID, err := s.PresetOlustur(Preset{
		Isim: "test-preset", TabanKategori: "sosyal_medya", VarsayilanAksiyon: "block",
		Girdiler: []PresetGirdi{{ServisID: "instagram", Aksiyon: "allow", ZamanPlaniID: &servisPlanID}},
	})
	if err != nil {
		t.Fatalf("PresetOlustur: %v", err)
	}

	if err := s.AtamaYap(PresetAtama{
		KapsamTipi: "grup", Kapsam: "misafir", Kategori: "sosyal_medya",
		PresetID: presetID, ZamanPlaniID: &kategoriPlanID,
	}, "test"); err != nil {
		t.Fatalf("AtamaYap: %v", err)
	}

	kurallar, err := s.Kurallar()
	if err != nil {
		t.Fatalf("Kurallar: %v", err)
	}

	var kategoriKural, servisKural *Kural
	for i := range kurallar {
		k := &kurallar[i]
		if k.HedefTipi == "kategori" && k.Hedef == "sosyal_medya" {
			kategoriKural = k
		}
		if k.HedefTipi == "servis" && k.Hedef == "instagram" {
			servisKural = k
		}
	}
	if kategoriKural == nil || kategoriKural.ZamanPlaniID == nil || *kategoriKural.ZamanPlaniID != kategoriPlanID {
		t.Errorf("kategori kuralinin ZamanPlaniID'si yanlis: %+v", kategoriKural)
	}
	if servisKural == nil || servisKural.ZamanPlaniID == nil || *servisKural.ZamanPlaniID != servisPlanID {
		t.Errorf("servis kuralinin ZamanPlaniID'si yanlis: %+v", servisKural)
	}
}

// Atamanin zaman_plani_id'si nil ise materyalize edilen kategori satiri
// da nil olmali (plansiz = her zaman aktif, varsayilan davranis).
func TestAtamaYapZamanPlaniIdNilIsePlansizMateryalizeEder(t *testing.T) {
	s := newTestStore(t)
	presetID, err := s.PresetOlustur(Preset{
		Isim: "test-preset", TabanKategori: "oyun", VarsayilanAksiyon: "watch",
	})
	if err != nil {
		t.Fatalf("PresetOlustur: %v", err)
	}
	if err := s.AtamaYap(PresetAtama{
		KapsamTipi: "grup", Kapsam: "misafir", Kategori: "oyun", PresetID: presetID,
	}, "test"); err != nil {
		t.Fatalf("AtamaYap: %v", err)
	}

	kurallar, _ := s.Kurallar()
	for _, k := range kurallar {
		if k.HedefTipi == "kategori" && k.Hedef == "oyun" && k.ZamanPlaniID != nil {
			t.Errorf("plansiz atama ZamanPlaniID='%d' materyalize etti, nil olmaliydi", *k.ZamanPlaniID)
		}
	}
}

// --------------------------------------------------------------------
// sorgu_test.go
// --------------------------------------------------------------------

// SQL enjeksiyonu: OpenObserve'e parametreli sorgu gonderemiyoruz (API
// yalnizca duz SQL metni aliyor), bu yuzden kacis ELDE yapiliyor ve
// testi zorunlu.
func TestSqlMetinTekTirnagiKacislar(t *testing.T) {
	for girdi, bekle := range map[string]string{
		"normal":    "'normal'",
		"o'reilly":  "'o''reilly'",
		"a''b":      "'a''''b'",
		"; DROP --": "'; DROP --'",
	} {
		if got := sqlMetin(girdi); got != bekle {
			t.Errorf("sqlMetin(%q) = %q, beklenen %q", girdi, got, bekle)
		}
	}
}

func TestKayitSorgusuKapsamVeGizlemeEkler(t *testing.T) {
	f := QueryFilter{
		ClientIP:  "10.0.0.5",
		Decision:  "block",
		QNameLike: "insta",
		OnlyIPs:   []string{"10.0.0.5", "10.0.0.6"},
		GizliIPs:  []string{"10.0.0.9"},
		Limit:     50,
	}
	q := kayitSorgusu(f)

	for _, parca := range []string{
		"client_ip = '10.0.0.5'",
		"decision = 'block'",
		"qname LIKE '%insta%'",
		"client_ip IN ('10.0.0.5','10.0.0.6')",
		"client_ip NOT IN ('10.0.0.9')",
		"ORDER BY _timestamp DESC",
	} {
		if !strings.Contains(q, parca) {
			t.Errorf("sorguda %q yok:\n%s", parca, q)
		}
	}
}

func TestKayitSorgusuBosFiltredeKosulsuz(t *testing.T) {
	q := kayitSorgusu(QueryFilter{Limit: 10})
	if strings.Contains(q, "WHERE") {
		t.Errorf("bos filtrede WHERE olmamali:\n%s", q)
	}
}

func TestKovaSorgusuHistogramKullanir(t *testing.T) {
	q := kovaSorgusu(StatsFilter{Since: time.Unix(1000, 0)}, "5m")
	if !strings.Contains(q, "histogram(_timestamp, '5m')") {
		t.Errorf("histogram cagrisi yok:\n%s", q)
	}
	if !strings.Contains(q, "GROUP BY") {
		t.Errorf("GROUP BY yok:\n%s", q)
	}
}

// LIKE joker karakterleri (% ve _) kacislanmali; aksi takdirde
// kullanici "50%" ararsa her kaydi bulur.
func TestQNameAramasiJokerKarakterleriKacislanir(t *testing.T) {
	f := QueryFilter{
		QNameLike: "%test_",
		Limit:     10,
	}
	q := kayitSorgusu(f)

	// Kacis sonrasi, % ve _ literal karakterler olmali (tek tirnakli).
	// sqlLikeMetin() etrafinda tirnak koyar, likeKacis() icindeki % ve _
	// kacislar. Kacis karakteri TERS BOLU (OpenObserve baskasini kabul
	// etmiyor) ve TEK kaliyor -- sqlLikeMetin, sqlMetin'in aksine ters
	// boluyu ikilemez, yoksa motor kacisi joker diye okurdu.
	if !strings.Contains(q, `'%\%test\_%'`) {
		t.Errorf("joker karakterleri kacislanmamis:\n%s", q)
	}
	if !strings.Contains(q, `ESCAPE '\'`) {
		t.Errorf("ESCAPE cumlesi yok:\n%s", q)
	}
}

// cihazSorgusu uc IP filtresini de dogru eklemelidir.
func TestCihazSorgusuKapsamVeGizlemeEkler(t *testing.T) {
	f := DeviceFilter{
		OnlyIPs:    []string{"10.0.0.1", "10.0.0.2"},
		GizliIPs:   []string{"10.0.0.99"},
		ExcludeIPs: []string{"127.0.0.1"},
	}
	q := cihazSorgusu(f)

	for _, parca := range []string{
		"client_ip IN ('10.0.0.1','10.0.0.2')",
		"client_ip NOT IN ('10.0.0.99')",
		"client_ip NOT IN ('127.0.0.1')",
		"GROUP BY client_ip",
	} {
		if !strings.Contains(q, parca) {
			t.Errorf("sorguda %q yok:\n%s", parca, q)
		}
	}
}

// kovaSorgusu bilinmeyen aralikta varsayilan (1h) secmelidir.
func TestKovaSorgusuBeyazlisteKontrol(t *testing.T) {
	// Gecerli aralik
	q1 := kovaSorgusu(StatsFilter{Since: time.Unix(1000, 0)}, "5m")
	if !strings.Contains(q1, "histogram(_timestamp, '5m')") {
		t.Errorf("gecerli aralik kabul edilmedi: %s", q1)
	}

	// Bilinmeyen aralik -> 1h varsayilan
	q2 := kovaSorgusu(StatsFilter{Since: time.Unix(1000, 0)}, "invalid")
	if !strings.Contains(q2, "histogram(_timestamp, '1h')") {
		t.Errorf("bilinmeyen aralik 1h varsayilan olmaliydi: %s", q2)
	}
}

// bucketFor/bucketEtiket (store.go) BUGUN tam olarak kovaSorgusu'nun
// beyaz listesiyle (kovaBeyazListe) birebir eslesiyor -- ama bu eslesme
// KAZARA dogru, kilitleyen bir test yoktu. Eger biri ileride bucketFor'a
// yeni bir genislik eklerse (ya da beyazlisteyi daraltirsa) kovaSorgusu
// bunu SESSIZCE "1h" yedegine dusurur ve panelin histogrami operatore
// hicbir hata gorunmeden yanlis genislikte cizilir.
//
// Bu test bucketFor'un URETEBILECEGI HER genislik icin bucketEtiket'in
// donen etiketin GERCEKTEN kovaBeyazListe'de (kovaSorgusu'nun kullandigi
// TEK kaynak, sorgu.go) oldugunu dogruluyor. bucketFor dort dalli: <=1h,
// <=6h, <=24h, digerleri; her dalin sinirini ve icini sinayarak dordunu
// de kapsiyoruz.
func TestBucketEtiketHerZamanBeyazlistede(t *testing.T) {
	pencereler := []time.Duration{
		time.Minute,         // <=1h dali, ic
		time.Hour,           // <=1h dali, sinir
		3 * time.Hour,       // <=6h dali, ic
		6 * time.Hour,       // <=6h dali, sinir
		12 * time.Hour,      // <=24h dali, ic
		24 * time.Hour,      // <=24h dali, sinir
		48 * time.Hour,      // digerleri dali, ic
		30 * 24 * time.Hour, // digerleri dali, genis
	}
	for _, pencere := range pencereler {
		kova := bucketFor(pencere)
		etiket := bucketEtiket(kova)
		if !kovaBeyazListe[etiket] {
			t.Errorf("bucketFor(%s) = %s -> bucketEtiket = %q, kovaSorgusu'nun "+
				"beyaz listesinde YOK; kovaSorgusu bunu sessizce 1h'e dusurur",
				pencere, kova, etiket)
		}
	}
}

// --------------------------------------------------------------------
// store_test.go
// --------------------------------------------------------------------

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

	liste, err := s.GizlenenCihazlar()
	if err != nil {
		t.Fatalf("GizlenenCihazlar: %v", err)
	}
	if len(liste) != 1 || liste[0] != "10.0.0.1" {
		t.Errorf("gizleme listesi yanlis: %v", liste)
	}

	// 10 Eylul 2026: Store.Query artik GizliIPs'i KENDISI doldurmuyor --
	// bu artik CAGIRANIN (controlpanel/api.go:gizliKapsam) ROLE GORE karar
	// verdigi bir sey (yonetici HER ZAMAN gorur, izleyici gormez). Burada
	// caller'in gizli listeyi ACIKCA gectigi (izleyici senaryosu) durumu
	// test ediyoruz.
	kalan, err := s.Query(QueryFilter{Limit: 10, GizliIPs: liste})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(kalan) != 1 || kalan[0].ClientIP != "10.0.0.2" {
		t.Errorf("gizlenen cihaz hala gorunuyor: %+v", kalan)
	}

	// GizliIPs verilMEZSE (yonetici senaryosu) gizli cihaz da gorunmeli --
	// Store artik kendiliginden filtrelemiyor.
	tumu, err := s.Query(QueryFilter{Limit: 10})
	if err != nil {
		t.Fatalf("Query (gizli listesi olmadan): %v", err)
	}
	if len(tumu) != 3 {
		t.Errorf("GizliIPs verilmeden Query = %d kayit, 3 bekleniyordu (yonetici HER SEYI gormeli): %+v", len(tumu), tumu)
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
// (TestCihazGecmisiniSilGizlerSilmez) ama Stats ve Devices'inki DEGILDI.
//
// 10 Eylul 2026: gizleme artik SADECE caller'in ACIKCA GizliIPs verdigi
// durumda (izleyici) uygulaniyor -- Store kendiliginden doldurmuyor (bkz.
// QueryFilter.GizliIPs yorumu). Bu test hem "verilirse dislar" hem
// "verilmezse yonetici HER SEYI gorur" ikisini de kilitliyor.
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
	gizli, err := s.GizlenenCihazlar()
	if err != nil {
		t.Fatalf("GizlenenCihazlar: %v", err)
	}

	st, err := s.Stats(StatsFilter{Since: now.Add(-time.Hour), GizliIPs: gizli})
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

	devs, err := s.Devices(DeviceFilter{Since: now.Add(-time.Hour), GizliIPs: gizli})
	if err != nil {
		t.Fatalf("Devices: %v", err)
	}
	if len(devs) != 1 || devs[0].ClientIP != "10.0.0.2" {
		t.Errorf("Devices listesi gizli cihazi dislamiyor: %+v", devs)
	}

	// GizliIPs verilMEZSE (yonetici senaryosu) her iki cihaz da gorunmeli.
	stTumu, err := s.Stats(StatsFilter{Since: now.Add(-time.Hour)})
	if err != nil {
		t.Fatalf("Stats (gizli listesi olmadan): %v", err)
	}
	if stTumu.Total != 2 {
		t.Errorf("GizliIPs verilmeden Stats.Total = %d, 2 bekleniyordu (yonetici HER SEYI gormeli)", stTumu.Total)
	}
	devsTumu, err := s.Devices(DeviceFilter{Since: now.Add(-time.Hour)})
	if err != nil {
		t.Fatalf("Devices (gizli listesi olmadan): %v", err)
	}
	if len(devsTumu) != 2 {
		t.Errorf("GizliIPs verilmeden Devices = %d cihaz, 2 bekleniyordu (yonetici HER SEYI gormeli): %+v", len(devsTumu), devsTumu)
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

// --------------------------------------------------------------------
// tohum_test.go
// --------------------------------------------------------------------

func TestKategorileriTohumla(t *testing.T) {
	s := newTestStore(t)

	n, err := s.KategorileriTohumla()
	if err != nil {
		t.Fatalf("KategorileriTohumla: %v", err)
	}
	if n < 100 {
		t.Errorf("%d alan adi tohumlandi, curated liste daha genis olmali", n)
	}

	girdiler, _, _ := s.KategoriGirdileri(0, 0)
	bul := func(d string) KategoriGirdisi {
		for _, g := range girdiler {
			if g.Domain == d {
				return g
			}
		}
		return KategoriGirdisi{}
	}

	// CDN alan adlari da listede olmali: instagram.com engellenip
	// cdninstagram.com acik kalirsa engelleme fiilen delinir (plan 8.B).
	for _, d := range []string{"instagram.com", "cdninstagram.com"} {
		g := bul(d)
		if g.Kategori != "sosyal_medya" || g.ServisID != "instagram" {
			t.Errorf("%s yanlis siniflandirilmis: %+v", d, g)
		}
	}

	// fbcdn.net Meta'nin PAYLASILAN CDN'i: hem Facebook hem Instagram
	// icerigini tasiyor. Servis sahipligi "facebook" olarak dogru
	// isaretli, ama KATEGORI ayni oldugu icin kategori duzeyinde
	// engelleme ikisini de kapsiyor.
	//
	// Bilinen sinir: yalnizca "instagram" SERVISINI engellemek
	// fbcdn.net'i kapsamaz ve gorseller yuklenmeye devam edebilir. Bu
	// gercek bir altyapi ozelligi, siniflandirma hatasi degil -- yanlis
	// sahiplik yazarak "cozmek" paneli yalan soyler hale getirirdi.
	if g := bul("fbcdn.net"); g.Kategori != "sosyal_medya" {
		t.Errorf("fbcdn.net kategorisi = %q, sosyal_medya olmaliydi", g.Kategori)
	}
	if g := bul("youtube.com"); g.Kategori != "video_yayin" {
		t.Errorf("youtube.com = %+v", g)
	}
	if g := bul("binance.com"); g.Kategori != "finans" {
		t.Errorf("binance.com = %+v", g)
	}
	// Bankalar ve kripto AYNI kategoride (plan bolum 4 karari).
	if g := bul("ziraatbank.com.tr"); g.Kategori != "finans" {
		t.Errorf("ziraatbank.com.tr = %+v", g)
	}
}

// Tohumlama IDEMPOTENT: her acilista calisiyor, tekrar tekrar cagrilmasi
// zararsiz olmali.
func TestKategorileriTohumlaIdempotent(t *testing.T) {
	s := newTestStore(t)

	n1, err := s.KategorileriTohumla()
	if err != nil {
		t.Fatalf("ilk tohumlama: %v", err)
	}
	if _, err := s.KategorileriTohumla(); err != nil {
		t.Fatalf("ikinci tohumlama: %v", err)
	}

	girdiler, _, _ := s.KategoriGirdileri(0, 0)
	if len(girdiler) != n1 {
		t.Errorf("%d girdi var, %d olmaliydi -- tohumlama kopya uretti", len(girdiler), n1)
	}
}

// --------------------------------------------------------------------
// kategoriadi_test.go
// --------------------------------------------------------------------

func TestKategoriAdiYazVeOku(t *testing.T) {
	s := newTestStore(t)
	if err := s.KategoriAdiYaz("saglik", "Sağlık"); err != nil {
		t.Fatalf("KategoriAdiYaz: %v", err)
	}
	adlar, err := s.Kategoriler()
	if err != nil {
		t.Fatalf("Kategoriler: %v", err)
	}
	if adlar["saglik"] != "Sağlık" {
		t.Errorf("adlar[saglik] = %q, %q bekleniyordu", adlar["saglik"], "Sağlık")
	}
}

// Ayni anahtara ikinci KategoriAdiYaz cagrisi UZERINE yazmali (yeniden
// adlandirma senaryosu, bkz. app.js kategoriYeniAc).
func TestKategoriAdiYazUzerineYazar(t *testing.T) {
	s := newTestStore(t)
	if err := s.KategoriAdiYaz("saglik", "Sağlık"); err != nil {
		t.Fatalf("ilk yazim: %v", err)
	}
	if err := s.KategoriAdiYaz("saglik", "Sağlık ve Wellness"); err != nil {
		t.Fatalf("ikinci yazim: %v", err)
	}
	adlar, err := s.Kategoriler()
	if err != nil {
		t.Fatalf("Kategoriler: %v", err)
	}
	if adlar["saglik"] != "Sağlık ve Wellness" {
		t.Errorf("adlar[saglik] = %q, guncellenmis ad bekleniyordu", adlar["saglik"])
	}
}

func TestKategoriAdiYazBosAnahtarHataVerir(t *testing.T) {
	s := newTestStore(t)
	if err := s.KategoriAdiYaz("   ", "Bir Ad"); err == nil {
		t.Error("bos anahtar icin hata bekleniyordu")
	}
}

func TestKategoriAdiSil(t *testing.T) {
	s := newTestStore(t)
	if err := s.KategoriAdiYaz("saglik", "Sağlık"); err != nil {
		t.Fatalf("KategoriAdiYaz: %v", err)
	}
	if err := s.KategoriAdiSil("saglik"); err != nil {
		t.Fatalf("KategoriAdiSil: %v", err)
	}
	adlar, err := s.Kategoriler()
	if err != nil {
		t.Fatalf("Kategoriler: %v", err)
	}
	if _, varMi := adlar["saglik"]; varMi {
		t.Errorf("silinen kategori adi hala duruyor: %+v", adlar)
	}
}

// KategorileriTohumla, gomulu 15 kategorinin TUMUNU kategoriler
// tablosuna yazmali -- panelin KATEGORI_ADLARI sabitinin (kaldirildi,
// bkz. app.js) yerini bu tablo aliyor.
func TestKategorileriTohumlaGomuluAdlariDolduruyor(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.KategorileriTohumla(); err != nil {
		t.Fatalf("KategorileriTohumla: %v", err)
	}
	adlar, err := s.Kategoriler()
	if err != nil {
		t.Fatalf("Kategoriler: %v", err)
	}
	for anahtar, beklenenAd := range gomuluKategoriAdlari {
		if adlar[anahtar] != beklenenAd {
			t.Errorf("adlar[%s] = %q, %q bekleniyordu", anahtar, adlar[anahtar], beklenenAd)
		}
	}
}

// Kullanicinin KategoriAdiYaz ile verdigi OZEL ad, sonraki bir
// tohumlamada EZILMEMELI -- kategoriAdlariniTohumla INSERT OR IGNORE
// kullaniyor (bkz. o fonksiyonun yorumu).
func TestKategorileriTohumlaKullaniciAdiniEzmez(t *testing.T) {
	s := newTestStore(t)
	if err := s.KategoriAdiYaz("sosyal_medya", "Benim Özel Adım"); err != nil {
		t.Fatalf("KategoriAdiYaz: %v", err)
	}
	if _, err := s.KategorileriTohumla(); err != nil {
		t.Fatalf("KategorileriTohumla: %v", err)
	}
	adlar, err := s.Kategoriler()
	if err != nil {
		t.Fatalf("Kategoriler: %v", err)
	}
	if adlar["sosyal_medya"] != "Benim Özel Adım" {
		t.Errorf("tohumlama kullanicinin ozel adini EZDI: %q", adlar["sosyal_medya"])
	}
}

// Kalici silinen bir kategorinin adi, sonraki bir tohumlamada SESSIZCE
// GERI GELMEMELI -- aksi halde veri (domain/servis) gitmis olsa da ad
// panelde "hayalet" gibi kalirdi (bkz. kategoriAdlariniTohumla yorumu).
func TestKategorileriTohumlaKaliciSilinenAdiGeriGetirmez(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.KategorileriTohumla(); err != nil {
		t.Fatalf("ilk tohumlama: %v", err)
	}
	if _, err := s.KategoriKaliciSil("sosyal_medya"); err != nil {
		t.Fatalf("KategoriKaliciSil: %v", err)
	}
	if _, err := s.KategorileriTohumla(); err != nil {
		t.Fatalf("ikinci tohumlama: %v", err)
	}
	adlar, err := s.Kategoriler()
	if err != nil {
		t.Fatalf("Kategoriler: %v", err)
	}
	if _, varMi := adlar["sosyal_medya"]; varMi {
		t.Errorf("kalici silinen kategorinin adi tohumlamayla GERI GELDI: %+v", adlar)
	}
}

// Gomulu liste, kullanicinin ELLE duzeltmesini EZMEMELI. Bu, tohumlamanin
// her acilista calismasini guvenli kilan sey.
func TestTohumlamaElleDuzeltmeyiEzmez(t *testing.T) {
	s := newTestStore(t)

	// Kullanici instagram.com'u baska bir kategoriye tasidi.
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "instagram.com", Kategori: "egitim"},
	}, KaynakElle); err != nil {
		t.Fatalf("elle yazim: %v", err)
	}

	if _, err := s.KategorileriTohumla(); err != nil {
		t.Fatalf("tohumlama: %v", err)
	}

	girdiler, _, _ := s.KategoriGirdileri(0, 0)
	for _, g := range girdiler {
		if g.Domain == "instagram.com" {
			if g.Kategori != "egitim" {
				t.Errorf("elle duzeltme ezildi: %+v", g)
			}
			return
		}
	}
	t.Error("instagram.com bulunamadi")
}

func TestGomuluKategoriler(t *testing.T) {
	kategoriler := GomuluKategoriler()
	beklenen := map[string]bool{
		"sosyal_medya": true, "video_yayin": true, "oyun": true,
		"e_ticaret": true, "egitim": true, "haber": true, "finans": true,
	}
	for _, k := range kategoriler {
		delete(beklenen, k)
	}
	if len(beklenen) != 0 {
		t.Errorf("eksik kategoriler: %v (donen: %v)", beklenen, kategoriler)
	}
}

// Gomulu listede AYNI alan adi iki servise ait olmamali: hangisinin
// kazandigi yazim sirasina kalirdi ve panelde tutarsiz gorunurdu.
func TestGomuluListedeKopyaAlanAdiYok(t *testing.T) {
	liste, err := gomuluListeyiCoz()
	if err != nil {
		t.Fatalf("liste cozulemedi: %v", err)
	}

	sahip := map[string]string{}
	for _, sv := range liste.Servisler {
		for _, alan := range sv.Alanlar {
			if onceki, varmi := sahip[alan]; varmi {
				t.Errorf("%s hem %q hem %q servisinde", alan, onceki, sv.ID)
			}
			sahip[alan] = sv.ID
		}
	}
}

// Servis id'leri benzersiz olmali: SQLite birincil anahtar zaten zorlar
// ama sessizce ustune yazar; burada gorunur bir hata istiyoruz.
func TestGomuluListedeKopyaServisIdYok(t *testing.T) {
	liste, _ := gomuluListeyiCoz()
	gorulen := map[string]bool{}
	for _, sv := range liste.Servisler {
		if gorulen[sv.ID] {
			t.Errorf("kopya servis id: %q", sv.ID)
		}
		gorulen[sv.ID] = true
		if sv.ID == "" || sv.Ad == "" || sv.Kategori == "" || len(sv.Alanlar) == 0 {
			t.Errorf("eksik alanli servis: %+v", sv)
		}
	}
}

// --------------------------------------------------------------------
// ulke_test.go
// --------------------------------------------------------------------

// country_code, kaydin OpenObserve'e giden alanlarindan biri: cevaptaki
// ilk A/AAAA adresinin ulkesi. Panelde bayrak olarak gosteriliyor.
//
// Yeni bir log alani eklemenin ALTI DOSYALIK recetesi var (Event,
// eventKayda, kayitEvent, kayitSorgusu, observetest semasi+INSERT,
// controlpanel row/newRow). Bu test, storage tarafindaki dortunu birden
// zorluyor: alan yazilip geri okunabiliyor mu.
func TestCountryCodeYazilipGeriOkunur(t *testing.T) {
	s, _ := newTestStoreObserve(t)

	in := Event{
		TS:          time.Now().Truncate(time.Millisecond),
		ClientIP:    "192.168.1.50",
		QName:       "github.com",
		QType:       "A",
		Rcode:       "NOERROR",
		Answers:     []string{"140.82.121.3"},
		Decision:    "allow",
		CountryCode: "DE",
		LatencyMS:   12.5,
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
	if got[0].CountryCode != "DE" {
		t.Errorf("country_code = %q, beklenen %q", got[0].CountryCode, "DE")
	}
}

// Ulke bilinmiyorsa (ozel adres, anycast, cevapsiz sorgu) alan bos kalir.
// Bu bir hata DEGIL: yazma da okuma da sorunsuz calismali.
func TestCountryCodeBosOlabilir(t *testing.T) {
	s, _ := newTestStoreObserve(t)

	if _, err := s.WriteBatch([]Event{{
		TS:       time.Now(),
		ClientIP: "192.168.1.50",
		QName:    "one.one.one.one",
		QType:    "A",
		Rcode:    "NOERROR",
		Answers:  []string{"1.1.1.1"},
		Decision: "allow",
	}}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	got, err := s.Query(QueryFilter{})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(got) != 1 || got[0].CountryCode != "" {
		t.Errorf("bos ulke kodu beklenirdi: %+v", got)
	}
}

// Ulkeye gore suzme. Kullanici girdisi SQL METNINE gomuldugu icin
// (OpenObserve _search parametreli sorgu kabul etmiyor, bkz.
// storage/openobserve.go bas yorumu) kacislama ZORUNLU -- asagidaki enjeksiyon
// testi tam da bunu bekliyor.
func TestQueryUlkeyeGoreSuzer(t *testing.T) {
	s, _ := newTestStoreObserve(t)

	kayitlar := []Event{
		{TS: time.Now(), ClientIP: "192.168.1.1", QName: "a.example", QType: "A", Rcode: "NOERROR", CountryCode: "US"},
		{TS: time.Now(), ClientIP: "192.168.1.2", QName: "b.example", QType: "A", Rcode: "NOERROR", CountryCode: "DE"},
		{TS: time.Now(), ClientIP: "192.168.1.3", QName: "c.example", QType: "A", Rcode: "NOERROR", CountryCode: "US"},
	}
	if _, err := s.WriteBatch(kayitlar); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	got, err := s.Query(QueryFilter{Country: "US"})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("%d kayit dondu, 2 bekleniyordu: %+v", len(got), got)
	}
	for _, e := range got {
		if e.CountryCode != "US" {
			t.Errorf("suzme calismadi: %+v", e)
		}
	}
}

// Tek tirnak iceren bir ulke kodu sorguyu BOZMAMALI. Kacislama
// atlanirsa bu girdi SQL sozdizimini kirar ve hata doner; kacislanirsa
// yalnizca "eslesme yok" olur.
func TestQueryUlkeKoduEnjeksiyonaKapali(t *testing.T) {
	s, _ := newTestStoreObserve(t)

	if _, err := s.WriteBatch([]Event{
		{TS: time.Now(), ClientIP: "192.168.1.1", QName: "a.example", QType: "A", Rcode: "NOERROR", CountryCode: "US"},
	}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	got, err := s.Query(QueryFilter{Country: "US' OR '1'='1"})
	if err != nil {
		t.Fatalf("kacislanmis girdi hata vermemeli: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("enjeksiyon calisti, %d kayit dondu: %+v", len(got), got)
	}
}

// category, kaydin OpenObserve'e giden alanlarindan biri. dnsfilter
// dolduruyor, panel kategori dagilimini buna dayandiriyor.
func TestCategoryYazilipGeriOkunur(t *testing.T) {
	s, _ := newTestStoreObserve(t)

	if _, err := s.WriteBatch([]Event{{
		TS:       time.Now().Truncate(time.Millisecond),
		ClientIP: "192.168.1.50",
		QName:    "instagram.com",
		QType:    "A",
		Rcode:    "NOERROR",
		Category: "sosyal_medya",
		Service:  "instagram",
		Decision: "block",
	}}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	got, err := s.Query(QueryFilter{})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("%d kayit dondu", len(got))
	}
	if got[0].Category != "sosyal_medya" {
		t.Errorf("category = %q", got[0].Category)
	}
	if got[0].Service != "instagram" {
		t.Errorf("service = %q", got[0].Service)
	}
}

// --------------------------------------------------------------------
// zamanplani_test.go
// --------------------------------------------------------------------

func istanbulZamani(t *testing.T, isoBenzeri string) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Istanbul")
	if err != nil {
		t.Fatalf("Europe/Istanbul yuklenemedi: %v", err)
	}
	zaman, err := time.ParseInLocation("2006-01-02 15:04", isoBenzeri, loc)
	if err != nil {
		t.Fatalf("zaman ayristirilamadi: %v", err)
	}
	return zaman
}

func TestZamanAraligiAktifMiGunVeSaatEslesmeli(t *testing.T) {
	// 2026-09-07 Pazartesi.
	a := ZamanAraligi{Gunler: []string{"pzt", "sal"}, Baslangic: "12:00", Bitis: "13:00"}

	testler := []struct {
		ad    string
		zaman string
		aktif bool
	}{
		{"pazartesi 12:30 - aralik icinde", "2026-09-07 12:30", true},
		{"pazartesi 11:59 - aralik oncesi", "2026-09-07 11:59", false},
		{"pazartesi 13:00 - bitis HARIC", "2026-09-07 13:00", false},
		{"cuma 12:30 - gun listede yok", "2026-09-11 12:30", false},
	}
	for _, tt := range testler {
		t.Run(tt.ad, func(t *testing.T) {
			got := a.aktifMi(istanbulZamani(t, tt.zaman))
			if got != tt.aktif {
				t.Errorf("aktifMi(%s) = %v, %v bekleniyordu", tt.zaman, got, tt.aktif)
			}
		})
	}
}

// Gece yarisini saran araliklar: baslangic > bitis. Gun listesi, araligin
// BASLADIGI gune gore kontrol edilir -- ertesi gunun erken saatleri de
// (sonraki takvim gunune "cmt" eklemeden) kapsanmali.
func TestZamanAraligiAktifMiGeceYarisiniSarar(t *testing.T) {
	// Cuma 22:00 - 06:00, yalniz "cum" (Cuma) gun olarak isaretli.
	a := ZamanAraligi{Gunler: []string{"cum"}, Baslangic: "22:00", Bitis: "06:00"}

	testler := []struct {
		ad    string
		zaman string
		aktif bool
	}{
		{"cuma 23:00 - aksam kismi", "2026-09-11 23:00", true},
		{"cumartesi 02:00 - sabaha sarkan kisim", "2026-09-12 02:00", true},
		{"cumartesi 06:00 - bitis HARIC", "2026-09-12 06:00", false},
		{"cumartesi 10:00 - pencere disinda", "2026-09-12 10:00", false},
		{"persembe 23:00 - onceki gun, gun listede yok", "2026-09-10 23:00", false},
	}
	for _, tt := range testler {
		t.Run(tt.ad, func(t *testing.T) {
			got := a.aktifMi(istanbulZamani(t, tt.zaman))
			if got != tt.aktif {
				t.Errorf("aktifMi(%s) = %v, %v bekleniyordu", tt.zaman, got, tt.aktif)
			}
		})
	}
}

func TestZamanPlaniAktifMiTekil(t *testing.T) {
	p := ZamanPlani{
		Tur: TurTekil,
		Araliklar: []ZamanAraligi{
			{Gunler: []string{"pzt"}, Baslangic: "12:00", Bitis: "13:00"},
		},
	}
	if !p.AktifMi(istanbulZamani(t, "2026-09-07 12:30")) {
		t.Error("tekil plan aralik icindeyken aktif olmaliydi")
	}
	if p.AktifMi(istanbulZamani(t, "2026-09-07 14:00")) {
		t.Error("tekil plan aralik disindayken pasif olmaliydi")
	}
}

// Birlesik plan degerlendirmesi: dnsfilter tarafinda TEK argumanli
// AktifMi(simdi) cagrilabilsin diye, birlesik planin Araliklar alani
// YUKLEME ANINDA (ZamanPlanlariHaritasi, Task 2) uyelerinin araliklarinin
// BIRLESIMIYLE ONCEDEN DOLDURULUR -- AktifMi'nin kendisi tekil/birlesik
// ayrimi yapmaz, ikisi icin de AYNI "Araliklar'imdan herhangi biri aktif
// mi" mantigini kullanir.
func TestZamanPlaniAktifMiBirlesikOnceflattenedAraliklarlaCalisir(t *testing.T) {
	p := ZamanPlani{
		Tur: TurBirlesik,
		Araliklar: []ZamanAraligi{
			{Gunler: []string{"pzt", "sal", "car", "per", "cum"}, Baslangic: "08:00", Bitis: "15:00"},
			{Gunler: []string{"cmt", "paz"}, Baslangic: "10:00", Bitis: "12:00"},
		},
	}
	if !p.AktifMi(istanbulZamani(t, "2026-09-07 09:00")) { // Pazartesi, ilk uye
		t.Error("hafta ici araliginda aktif olmaliydi")
	}
	if !p.AktifMi(istanbulZamani(t, "2026-09-12 11:00")) { // Cumartesi, ikinci uye
		t.Error("hafta sonu araliginda aktif olmaliydi")
	}
	if p.AktifMi(istanbulZamani(t, "2026-09-12 15:00")) { // Cumartesi, ikisinde de yok
		t.Error("hicbir araliga girmiyorken pasif olmaliydi")
	}
}

func TestZamanPlaniOlusturBakimPenceresiyleCakisaniReddeder(t *testing.T) {
	s := newTestStore(t)
	_, err := s.ZamanPlaniOlustur(ZamanPlani{
		Isim: "gece", Tur: TurTekil,
		Araliklar: []ZamanAraligi{{Gunler: []string{"pzt"}, Baslangic: "02:00", Bitis: "04:00"}},
	})
	if err == nil {
		t.Fatal("bakim penceresiyle (03:00-05:00) cakisan aralik kabul edildi")
	}
}

func TestZamanPlaniOlusturBakimPenceresiDisindakiniKabulEder(t *testing.T) {
	s := newTestStore(t)
	id, err := s.ZamanPlaniOlustur(ZamanPlani{
		Isim: "ogle", Tur: TurTekil,
		Araliklar: []ZamanAraligi{{Gunler: []string{"pzt"}, Baslangic: "12:00", Bitis: "13:00"}},
	})
	if err != nil {
		t.Fatalf("ZamanPlaniOlustur: %v", err)
	}
	if id == 0 {
		t.Error("gecerli id donmedi")
	}
}

func TestZamanPlaniOlusturTekilVeOkur(t *testing.T) {
	s := newTestStore(t)
	id, err := s.ZamanPlaniOlustur(ZamanPlani{
		Isim: "ogle", Tur: TurTekil,
		Araliklar: []ZamanAraligi{{Gunler: []string{"pzt", "sal"}, Baslangic: "12:00", Bitis: "13:00"}},
	})
	if err != nil {
		t.Fatalf("ZamanPlaniOlustur: %v", err)
	}

	planlar, err := s.ZamanPlanlari()
	if err != nil {
		t.Fatalf("ZamanPlanlari: %v", err)
	}
	if len(planlar) != 1 {
		t.Fatalf("%d plan donuyor, 1 bekleniyordu", len(planlar))
	}
	p := planlar[0]
	if p.ID != id || p.Isim != "ogle" || p.Tur != TurTekil {
		t.Errorf("plan yanlis: %+v", p)
	}
	if len(p.Araliklar) != 1 || p.Araliklar[0].Baslangic != "12:00" {
		t.Errorf("araliklar yanlis: %+v", p.Araliklar)
	}
}

func TestZamanPlaniOlusturBirlesikUyeleriDogruTasir(t *testing.T) {
	s := newTestStore(t)
	haftaici, _ := s.ZamanPlaniOlustur(ZamanPlani{
		Isim: "hafta ici", Tur: TurTekil,
		Araliklar: []ZamanAraligi{{Gunler: []string{"pzt", "sal", "car", "per", "cum"}, Baslangic: "08:00", Bitis: "15:00"}},
	})
	haftasonu, _ := s.ZamanPlaniOlustur(ZamanPlani{
		Isim: "hafta sonu", Tur: TurTekil,
		Araliklar: []ZamanAraligi{{Gunler: []string{"cmt", "paz"}, Baslangic: "10:00", Bitis: "12:00"}},
	})

	birlesikID, err := s.ZamanPlaniOlustur(ZamanPlani{
		Isim: "ders saatleri", Tur: TurBirlesik,
		Uyeler: []int64{haftaici, haftasonu},
	})
	if err != nil {
		t.Fatalf("birlesik ZamanPlaniOlustur: %v", err)
	}

	planlar, _ := s.ZamanPlanlari()
	var birlesik ZamanPlani
	for _, p := range planlar {
		if p.ID == birlesikID {
			birlesik = p
		}
	}
	if len(birlesik.Uyeler) != 2 {
		t.Fatalf("%d uye donuyor, 2 bekleniyordu: %+v", len(birlesik.Uyeler), birlesik)
	}
}

// Ic ice birlesik plan YASAK: bir birlesik planin uyesi tur=tekil OLMALI.
// ictekiBirlesik'in kendisi GECERLI bir birlesik plan olmali (en az bir
// tekil uyeyle) ki test gercekten "uye birlesik" durumunu sinasin --
// bos-uyeli bir birlesik zaten planiDogrula'nin "en az bir uye" kuraliyla
// AYRI bir sebeple reddedilirdi.
func TestZamanPlaniOlusturBirlesikIcindeBirlesikUyeReddeder(t *testing.T) {
	s := newTestStore(t)
	tekil, err := s.ZamanPlaniOlustur(ZamanPlani{
		Isim: "temel", Tur: TurTekil,
		Araliklar: []ZamanAraligi{{Gunler: []string{"pzt"}, Baslangic: "12:00", Bitis: "13:00"}},
	})
	if err != nil {
		t.Fatalf("tekil ZamanPlaniOlustur: %v", err)
	}
	ictekiBirlesik, err := s.ZamanPlaniOlustur(ZamanPlani{Isim: "ic", Tur: TurBirlesik, Uyeler: []int64{tekil}})
	if err != nil {
		t.Fatalf("ic birlesik ZamanPlaniOlustur: %v", err)
	}

	_, err = s.ZamanPlaniOlustur(ZamanPlani{
		Isim: "dis", Tur: TurBirlesik, Uyeler: []int64{ictekiBirlesik},
	})
	if err == nil {
		t.Fatal("birlesik-icinde-birlesik uyeligi kabul edildi")
	}
}

func TestZamanPlaniSilKullanimdaOlmayaniSiler(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.ZamanPlaniOlustur(ZamanPlani{
		Isim: "ogle", Tur: TurTekil,
		Araliklar: []ZamanAraligi{{Gunler: []string{"pzt"}, Baslangic: "12:00", Bitis: "13:00"}},
	})
	if err := s.ZamanPlaniSil(id); err != nil {
		t.Fatalf("ZamanPlaniSil: %v", err)
	}
	planlar, _ := s.ZamanPlanlari()
	if len(planlar) != 0 {
		t.Errorf("silindikten sonra %d plan kaldi", len(planlar))
	}
}

// Kullanimda olan (bir birlesik planin uyesi olan) bir tekil plan
// SILINEMEMELI -- ErrPresetKullanimda ile ayni desen.
func TestZamanPlaniSilKullanimdakiniReddeder(t *testing.T) {
	s := newTestStore(t)
	tekil, _ := s.ZamanPlaniOlustur(ZamanPlani{
		Isim: "ogle", Tur: TurTekil,
		Araliklar: []ZamanAraligi{{Gunler: []string{"pzt"}, Baslangic: "12:00", Bitis: "13:00"}},
	})
	_, _ = s.ZamanPlaniOlustur(ZamanPlani{Isim: "birlesik", Tur: TurBirlesik, Uyeler: []int64{tekil}})

	err := s.ZamanPlaniSil(tekil)
	if !errors.Is(err, ErrZamanPlaniKullanimda) {
		t.Errorf("hata = %v, ErrZamanPlaniKullanimda bekleniyordu", err)
	}
}

func TestZamanPlaniGuncelleAraliklariDegistirir(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.ZamanPlaniOlustur(ZamanPlani{
		Isim: "ogle", Tur: TurTekil,
		Araliklar: []ZamanAraligi{{Gunler: []string{"pzt"}, Baslangic: "12:00", Bitis: "13:00"}},
	})

	if err := s.ZamanPlaniGuncelle(id, ZamanPlani{
		Isim: "ogle-yeni", Tur: TurTekil,
		Araliklar: []ZamanAraligi{{Gunler: []string{"sal"}, Baslangic: "14:00", Bitis: "15:00"}},
	}); err != nil {
		t.Fatalf("ZamanPlaniGuncelle: %v", err)
	}

	planlar, _ := s.ZamanPlanlari()
	if len(planlar) != 1 || planlar[0].Isim != "ogle-yeni" || planlar[0].Araliklar[0].Baslangic != "14:00" {
		t.Errorf("guncelleme yansimadi: %+v", planlar)
	}
}

func TestZamanPlanlariHaritasiBirlesikPlaniniUyeAraliklariylaDoldurur(t *testing.T) {
	s := newTestStore(t)
	haftaici, _ := s.ZamanPlaniOlustur(ZamanPlani{
		Isim: "hafta ici", Tur: TurTekil,
		Araliklar: []ZamanAraligi{{Gunler: []string{"pzt"}, Baslangic: "08:00", Bitis: "15:00"}},
	})
	birlesikID, _ := s.ZamanPlaniOlustur(ZamanPlani{
		Isim: "ders", Tur: TurBirlesik, Uyeler: []int64{haftaici},
	})

	harita, err := s.ZamanPlanlariHaritasi()
	if err != nil {
		t.Fatalf("ZamanPlanlariHaritasi: %v", err)
	}
	birlesik, ok := harita[birlesikID]
	if !ok {
		t.Fatal("birlesik plan haritada yok")
	}
	if len(birlesik.Araliklar) != 1 || birlesik.Araliklar[0].Baslangic != "08:00" {
		t.Errorf("birlesik planin araliklari uye araliklariyla doldurulmamis: %+v", birlesik)
	}
	if !birlesik.AktifMi(istanbulZamani(t, "2026-09-07 09:00")) {
		t.Error("flattened aralikla AktifMi calismaliydi")
	}
}

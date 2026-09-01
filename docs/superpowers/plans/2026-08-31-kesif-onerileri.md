# Keşif Önerileri Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Kullanıcının zaten ürettiği DNS sorgu geçmişini (OpenObserve)
analiz ederek, bilinen servislerin kataloğa girmemiş alan adlarını
(isim eşleşmesi + zamansal korelasyon) otomatik tespit edip admin
onayına sunan, onaylananları `kategori_domain`'e yazan bir keşif
sistemi kurmak.

**Architecture:** Tüm mantık `storage/kesif.go`'da yaşıyor (mevcut
`onizleme.go`/`kategori.go` desenleriyle aynı katman), `dnsfilter`in
`ServeDNS` yoluna hiç dokunmuyor. `controlpanel/kesif.go` HTTP uçlarını
sağlıyor. Panel arayüzü "Kategori ve servisler" sekmesine yeni bir bölüm
olarak ekleniyor. Geçiş A (isim eşleşmesi) mevcut `domainmatch.Otomat` +
`domainmatch.PSL` altyapısını, Geçiş B (zamansal korelasyon) ham olay
akışını client_ip bazlı pencereleyerek çalışıyor.

**Tech Stack:** Go (`storage`, `controlpanel` paketleri), mevcut
`domainmatch` paketi (Aho-Corasick + PSL), SQLite (`schema.sql`),
OpenObserve (`storage.ObserveIstemci.Ara`), vanilla JS/HTML panel.

**Spec:** [docs/superpowers/specs/2026-08-31-kesif-onerileri-design.md](../specs/2026-08-31-kesif-onerileri-design.md)

## Global Constraints

- DNS yolunda (`dnsfilter.ServeDNS`) hiçbir DB sorgusu/ağ çağrısı/kilit
  eklenemez — bu projenin altın kuralı ([filter.go](../../../dnsfilter/filter.go)
  paket yorumu). Bu özelliğin HİÇBİR parçası o yola dokunmuyor; her
  yeni fonksiyon bunu doğrulanabilir şekilde koruyor.
- `elle` kaynaklı (`storage.KaynakElle`) `kategori_domain` satırları asla
  otomatik ezilmez — `storage.KategoriYaz`'ın var olan öncelik
  mekanizması buna zaten uyuyor, yeni kod bunu BOZMAMALI.
- Yeni tablo eklemek göç (migration) gerektirmiyor (`CREATE TABLE IF NOT
  EXISTS`), ama MEVCUT bir tabloyu değiştirmek 12 adımlı özel bir SQLite
  işlemi gerektiriyor ([store.go:327](../../../storage/store.go#L327)
  yorumu) — bu plan hiçbir mevcut tabloyu ALTER etmiyor.
- Go kaynak dosyaları ASCII (Türkçe karaktersiz) yorum/tanımlayıcı
  kullanıyor; panel HTML/JS string literal'ları Türkçe karakter
  içerebilir — mevcut kod tabanı kuralı.
- Test kurulumunda `newTestStore(t)` / `newTestStoreObserve(t)` (SQLite +
  sahte OpenObserve) ve `seed(t, s, taban, ev(qname, adet), ...)`
  yardımcıları ZATEN VAR (`storage/store_test.go`,
  `storage/onizleme_test.go`) — yeniden yazma, kullan.

---

## Dosya yapısı

- **Değiştir:** `storage/schema.sql` — `kesif_onerileri` ve
  `kesif_durum` (checkpoint) tabloları.
- **Oluştur:** `storage/kesif.go` — CRUD, Geçiş A, Geçiş B, CDN
  işaretleme, pruning.
- **Oluştur:** `storage/kesif_test.go` — Task 2-4'ün testleri.
- **Oluştur:** `controlpanel/kesif.go` — HTTP handler'lar.
- **Oluştur:** `controlpanel/kesif_test.go` — uçtan uca HTTP testleri.
- **Değiştir:** `controlpanel/setup.go` — yeni route'ları kaydet.
- **Değiştir:** `storage/kategori.go` — `KategoriGirdileri` limit/offset
  alacak.
- **Değiştir:** `controlpanel/web/index.html` — "Keşif önerileri" bölümü,
  Platformlar tablosundan Kategori sütununu kaldırma, Sınıflandırma
  tablosu sonsuz kaydırma iskeleti.
- **Değiştir:** `controlpanel/web/app.js` — yukarıdakilerin render/olay
  mantığı.

---

### Task 1: Şema — `kesif_onerileri` ve `kesif_durum` tabloları

**Files:**
- Modify: `storage/schema.sql`
- Test: `storage/kesif_test.go` (yeni dosya, bu task'ta sadece şema
  smoke testi)

**Interfaces:**
- Consumes: yok
- Produces: `kesif_onerileri` tablosu (bkz. spec 4.1), `kesif_durum`
  tek satırlık checkpoint tablosu — Task 2+'nin tamamı buna yazıyor/
  okuyor.

- [ ] **Step 1: Şemayı `schema.sql`'e ekle**

`storage/schema.sql` dosyasının SONUNA ekle:

```sql
-- Kesif onerileri: dnsfilter'in dis, gozlemsel bir katmani (bkz.
-- docs/superpowers/specs/2026-08-31-kesif-onerileri-design.md). Yeni
-- tablo, goc GEREKMIYOR (CREATE TABLE IF NOT EXISTS her acilista calisir).
CREATE TABLE IF NOT EXISTS kesif_onerileri (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    domain         TEXT NOT NULL,
    servis_id      TEXT NOT NULL,
    kategori       TEXT NOT NULL,
    yontem         TEXT NOT NULL CHECK(yontem IN ('isim_eslesmesi','zamansal_korelasyon')),
    paylasimli_cdn INTEGER NOT NULL DEFAULT 0,
    gorulme        INTEGER NOT NULL DEFAULT 0,
    ilk_gorulen    DATETIME NOT NULL,
    son_gorulme    DATETIME NOT NULL,
    durum          TEXT NOT NULL DEFAULT 'bekliyor'
                   CHECK(durum IN ('bekliyor','onaylandi','reddedildi'))
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_kesif_domain_servis
    ON kesif_onerileri(domain, servis_id);
CREATE INDEX IF NOT EXISTS idx_kesif_durum ON kesif_onerileri(durum);

-- Tek satirlik checkpoint: Gecis A ve Gecis B en son ne zamana kadar
-- OpenObserve'i taradi. id=1 disinda satir olmamali (CHECK ile
-- zorlaniyor) -- birden fazla checkpoint satiri anlamsiz olurdu.
CREATE TABLE IF NOT EXISTS kesif_durum (
    id            INTEGER PRIMARY KEY CHECK (id = 1),
    son_tarama_a  DATETIME,
    son_tarama_b  DATETIME
);
```

- [ ] **Step 2: Şema smoke testini yaz**

`storage/kesif_test.go` dosyasını oluştur:

```go
package storage

import "testing"

func TestKesifSemaYuklenir(t *testing.T) {
	s := newTestStore(t)

	if _, err := s.db.Exec(
		`INSERT INTO kesif_onerileri (domain, servis_id, kategori, yontem, ilk_gorulen, son_gorulme)
		 VALUES (?,?,?,?,?,?)`,
		"igcdn2.net", "instagram", "sosyal_medya", "isim_eslesmesi", "2026-08-31", "2026-08-31"); err != nil {
		t.Fatalf("kesif_onerileri'ne yazilamadi: %v", err)
	}

	if _, err := s.db.Exec(`INSERT INTO kesif_durum (id) VALUES (1)`); err != nil {
		t.Fatalf("kesif_durum'a yazilamadi: %v", err)
	}
}
```

- [ ] **Step 3: Testi çalıştır**

Run: `go test ./storage/... -run TestKesifSemaYuklenir -v`
Expected: PASS

- [ ] **Step 4: Commit**

```bash
git add storage/schema.sql storage/kesif_test.go
git commit -m "storage: kesif_onerileri ve kesif_durum semasini ekle"
```

---

### Task 2: `storage/kesif.go` — veri tipleri ve CRUD

**Files:**
- Create: `storage/kesif.go`
- Modify: `storage/kesif_test.go`

**Interfaces:**
- Consumes: `Store.KategoriYaz([]KategoriGirdisi, kaynak string) error`
  (mevcut, `storage/kategori.go`).
- **MİMARİ DÜZELTME (Task 2'nin ilk uygulama denemesinde bulundu):**
  `internal/state` paketi zaten `storage`'ı import ediyor (`state.go`,
  `bus.go`) — `storage`'ın `internal/state`'i geri import etmesi bir
  DERLEME DÖNGÜSÜ (`import cycle`) olurdu, Go bunu asla kabul etmez. Var
  olan HER `state.KurallariYenile()` çağrısı zaten `controlpanel/*.go`
  içinde (`atama.go`, `cihazgrup.go`, `kategori.go`, `kural.go`,
  `preset.go`) — hiçbiri `storage` içinde değil. Bu, projenin zaten var
  olan mimari kuralı: `storage` katmanı saf veri işlemi yapar, reload
  tetiklemesi HTTP handler katmanının (`controlpanel`) işi. Bu yüzden
  `KesifOnayla`/`KesifTopluOnayla` `state.KurallariYenile()` ÇAĞIRMAZ —
  bunu çağırmak Task 6'nın (`controlpanel/kesif.go`) sorumluluğu, tıpkı
  `storage.KategoriYaz`'ın da bunu çağırmaması ve çağıranının
  (`controlpanel/kategori.go`) çağırması gibi.
- Produces:
  - `type KesifOnerisi struct { ID int64; Domain, ServisID, Kategori,
    Yontem string; PaylasimliCDN bool; Gorulme int; IlkGorulen,
    SonGorulme time.Time; Durum string }`
  - `func (s *Store) KesifOnerileri() ([]KesifOnerisi, error)`
  - `func (s *Store) KesifOnayla(id int64, kullanici, kapsamModu string) error`
  - `func (s *Store) KesifTopluOnayla(idler []int64, kullanici, kapsamModu string) error`
  - `func (s *Store) KesifReddet(id int64) error`
  - `var ErrKesifOnerisiYok = errors.New(...)`

Bu task, TARAMA MOTORLARI (Task 3/4) OLMADAN test edilebilir: aday
satırları doğrudan `s.db.Exec` ile ekleyip CRUD'u sınıyoruz.

- [ ] **Step 1: Başarısız testleri yaz**

`storage/kesif_test.go`'ya ekle:

```go
func kesifAdaySatiriEkle(t *testing.T, s *Store, domain, servisID, kategori string) int64 {
	t.Helper()
	simdi := time.Now().UTC().Format(tsLayout)
	res, err := s.db.Exec(
		`INSERT INTO kesif_onerileri (domain, servis_id, kategori, yontem, gorulme, ilk_gorulen, son_gorulme)
		 VALUES (?,?,?,'isim_eslesmesi',1,?,?)`,
		domain, servisID, kategori, simdi, simdi)
	if err != nil {
		t.Fatalf("aday eklenemedi: %v", err)
	}
	id, _ := res.LastInsertId()
	return id
}

func TestKesifOnerileriListelerBekleyenleri(t *testing.T) {
	s := newTestStore(t)
	kesifAdaySatiriEkle(t, s, "igcdn2.net", "instagram", "sosyal_medya")

	oneriler, err := s.KesifOnerileri()
	if err != nil {
		t.Fatalf("KesifOnerileri: %v", err)
	}
	if len(oneriler) != 1 || oneriler[0].Domain != "igcdn2.net" {
		t.Fatalf("oneriler = %+v", oneriler)
	}
}

func TestKesifOnaylaKategoriDomainYazarVeDurumGuncellenir(t *testing.T) {
	s := newTestStore(t)
	id := kesifAdaySatiriEkle(t, s, "igcdn2.net", "instagram", "sosyal_medya")

	if err := s.KesifOnayla(id, "berkay", "fqdn"); err != nil {
		t.Fatalf("KesifOnayla: %v", err)
	}

	girdiler, err := s.KategoriGirdileri()
	if err != nil {
		t.Fatalf("KategoriGirdileri: %v", err)
	}
	var bulundu bool
	for _, g := range girdiler {
		if g.Domain == "igcdn2.net" {
			bulundu = true
			if g.Kaynak != KaynakElle || g.ServisID != "instagram" {
				t.Errorf("girdi yanlis: %+v", g)
			}
		}
	}
	if !bulundu {
		t.Fatal("igcdn2.net kategori_domain'e yazilmadi")
	}

	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 0 {
		t.Fatalf("onaylanan oneri hala bekliyor listesinde: %+v", oneriler)
	}
}

func TestKesifOnaylaElleKaydinUzerineYazmaz(t *testing.T) {
	s := newTestStore(t)
	// onceden ELLE duzeltilmis bir kayit var
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "igcdn2.net", Kategori: "e_ticaret", ServisID: "baska-servis"},
	}, KaynakElle); err != nil {
		t.Fatalf("on kosul KategoriYaz: %v", err)
	}

	id := kesifAdaySatiriEkle(t, s, "igcdn2.net", "instagram", "sosyal_medya")
	if err := s.KesifOnayla(id, "berkay", "fqdn"); err != nil {
		t.Fatalf("KesifOnayla: %v", err)
	}

	girdiler, _ := s.KategoriGirdileri()
	for _, g := range girdiler {
		if g.Domain == "igcdn2.net" && g.ServisID != "baska-servis" {
			t.Errorf("elle kayit ezildi: %+v", g)
		}
	}

	// Siniflandirma yazilmasa da ADMININ ONAY KARARI gecerli olmali --
	// oneri 'bekliyor' listesinde KALMAMALI (final inceleme, Important #2).
	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 0 {
		t.Fatalf("elle korumasi nedeniyle yazilmayan oneri hala bekliyor listesinde: %+v", oneriler)
	}
}

func TestKesifReddetBirDahaOnerilmez(t *testing.T) {
	s := newTestStore(t)
	id := kesifAdaySatiriEkle(t, s, "igcdn2.net", "instagram", "sosyal_medya")

	if err := s.KesifReddet(id); err != nil {
		t.Fatalf("KesifReddet: %v", err)
	}
	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 0 {
		t.Fatalf("reddedilen hala bekliyor listesinde: %+v", oneriler)
	}
}

func TestKesifTopluOnaylaBirdenFazlaOneriyiTekSeferdeYazar(t *testing.T) {
	s := newTestStore(t)
	id1 := kesifAdaySatiriEkle(t, s, "igcdn2.net", "instagram", "sosyal_medya")
	id2 := kesifAdaySatiriEkle(t, s, "edge-x9.io", "facebook", "sosyal_medya")

	if err := s.KesifTopluOnayla([]int64{id1, id2}, "berkay", "fqdn"); err != nil {
		t.Fatalf("KesifTopluOnayla: %v", err)
	}

	girdiler, _ := s.KategoriGirdileri()
	bulunan := map[string]bool{}
	for _, g := range girdiler {
		bulunan[g.Domain] = true
	}
	if !bulunan["igcdn2.net"] || !bulunan["edge-x9.io"] {
		t.Fatalf("her iki domain de kategori_domain'e yazilmis olmali: %+v", girdiler)
	}
	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 0 {
		t.Fatalf("onaylanan oneriler hala bekliyor listesinde: %+v", oneriler)
	}
}
```

`storage/kesif_test.go`'nun import bloğuna `"time"` ekle (dosyanın en
üstüne) — `internal/state` BU DOSYADA KULLANILMIYOR (yukarıdaki mimari
düzeltmeye bkz.), import etme.

**Not (reload testi Task 6'da):** "N onayda `state.KurallariYenile()`
TEK sefer çağrılır" testi bu dosyada YOK — çağrı `controlpanel` katmanında
yaşadığı için o test Task 6'nın `controlpanel/kesif_test.go`'sunda.

- [ ] **Step 2: Testleri çalıştırıp başarısız olduklarını doğrula**

Run: `go test ./storage/... -run TestKesif -v`
Expected: FAIL (`s.KesifOnerileri` tanımlı değil, derleme hatası)

- [ ] **Step 3: `storage/kesif.go`'yu yaz**

```go
// Kesif onerileri: kullanicinin zaten uretttigi DNS sorgu gecmisinden
// bilinen servislerin katalogdaki eksik alan adlarini bulup admin
// onayina sunan katman. dnsfilter.ServeDNS yoluna hic dokunmuyor --
// tamamen bu paketin (storage) ve controlpanel'in isi.
//
// bkz. docs/superpowers/specs/2026-08-31-kesif-onerileri-design.md
package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// KesifOnerisi, bekleyen/islenmis bir kesif adayi.
type KesifOnerisi struct {
	ID            int64     `json:"id"`
	Domain        string    `json:"domain"`
	ServisID      string    `json:"servis_id"`
	Kategori      string    `json:"kategori"`
	Yontem        string    `json:"yontem"`
	PaylasimliCDN bool      `json:"paylasimli_cdn"`
	Gorulme       int       `json:"gorulme"`
	IlkGorulen    time.Time `json:"ilk_gorulen"`
	SonGorulme    time.Time `json:"son_gorulme"`
	Durum         string    `json:"durum"`
}

// ErrKesifOnerisiYok, var olmayan bir oneri id'sine islemekte
// kullanildiginda doner.
var ErrKesifOnerisiYok = errors.New("kesif onerisi bulunamadi")

// KesifOnerileri, "bekliyor" durumundaki tum onerileri en yeni gorulenden
// eskiye dogru doner (panel listesi icin).
func (s *Store) KesifOnerileri() ([]KesifOnerisi, error) {
	if s == nil || s.db == nil {
		return nil, ErrVeritabaniYok
	}
	rows, err := s.db.Query(`
		SELECT id, domain, servis_id, kategori, yontem, paylasimli_cdn,
		       gorulme, ilk_gorulen, son_gorulme, durum
		FROM kesif_onerileri WHERE durum = 'bekliyor' ORDER BY son_gorulme DESC`)
	if err != nil {
		return nil, fmt.Errorf("kesif onerileri okunamadi: %w", err)
	}
	defer rows.Close()

	var out []KesifOnerisi
	for rows.Next() {
		var k KesifOnerisi
		var cdn int
		var ilk, son string
		if err := rows.Scan(&k.ID, &k.Domain, &k.ServisID, &k.Kategori, &k.Yontem,
			&cdn, &k.Gorulme, &ilk, &son, &k.Durum); err != nil {
			return nil, fmt.Errorf("kesif onerisi cozulemedi: %w", err)
		}
		k.PaylasimliCDN = cdn != 0
		k.IlkGorulen, _ = time.Parse(tsLayout, ilk)
		k.SonGorulme, _ = time.Parse(tsLayout, son)
		out = append(out, k)
	}
	return out, rows.Err()
}

// kesifOneriGetir, tek bir oneriyi id'yle okur (KesifOnayla/Reddet
// icin -- domain/servis/kategori bilgisi kategori_domain yazimi icin
// gerekiyor).
func kesifOneriGetir(tx *sql.Tx, id int64) (KesifOnerisi, error) {
	var k KesifOnerisi
	err := tx.QueryRow(
		`SELECT id, domain, servis_id, kategori, durum FROM kesif_onerileri WHERE id = ?`, id,
	).Scan(&k.ID, &k.Domain, &k.ServisID, &k.Kategori, &k.Durum)
	if errors.Is(err, sql.ErrNoRows) {
		return KesifOnerisi{}, ErrKesifOnerisiYok
	}
	if err != nil {
		return KesifOnerisi{}, fmt.Errorf("kesif onerisi okunamadi: %w", err)
	}
	return k, nil
}

// KesifOnayla, TEK bir oneriyi onaylar: kategori_domain'e KaynakElle
// olarak yazar, oneriyi "onaylandi" isaretler.
//
// TRIE'YI YENIDEN KURDURMAZ: bu fonksiyon saf bir veri islemi katmani
// (storage), reload tetiklemesi CAGIRANIN (controlpanel/kesif.go, Task 6)
// sorumlulugunda -- internal/state zaten storage'i import ettigi icin
// storage'in internal/state'i geri import etmesi bir derleme dongusu
// olurdu. storage.KategoriYaz de ayni sebeple state.KurallariYenile()
// cagirmiyor, caniranlari (controlpanel/kategori.go) cagiriyor -- ayni
// desen.
//
// kapsamModu su an SADECE "fqdn" destekliyor -- "ust_alan_adi" (apex
// genisletme, paylasimli CDN korumasiyla birlikte) ayri bir gelecek
// adimda eklenecek (spec bolum 4.6, "kapsam DISI" degil ama bu ilk
// surumde YOK).
func (s *Store) KesifOnayla(id int64, kullanici, kapsamModu string) error {
	return s.kesifTopluOnaylaIc([]int64{id}, kullanici, kapsamModu)
}

// KesifTopluOnayla, BIRDEN FAZLA oneriyi TEK bir KategoriYaz cagrisiyla
// onaylar -- panelde bir admin N oneriyi art arda onayladiginda N ayri
// yazma islemi yerine tek toplu yazim yapmak icin (bkz. spec bolum 4.6/7).
// Trie reload'u yine CAGIRANIN sorumlulugunda (bkz. KesifOnayla yorumu).
func (s *Store) KesifTopluOnayla(idler []int64, kullanici, kapsamModu string) error {
	return s.kesifTopluOnaylaIc(idler, kullanici, kapsamModu)
}

func (s *Store) kesifTopluOnaylaIc(idler []int64, kullanici, kapsamModu string) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}
	if kapsamModu != "fqdn" {
		return fmt.Errorf("desteklenmeyen kapsam modu: %q", kapsamModu)
	}

	// ADIM 1: OKU + KARAR VER (yazma yok). Salt-okunur bir tx icinde --
	// birden fazla SELECT'in tutarli bir anlik goruntude kalmasi icin,
	// ama bu asamada hicbir UPDATE/INSERT yapilmiyor.
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("kesif onayi baslatilamadi: %w", err)
	}
	var girdiler []KategoriGirdisi
	var islenecekIdler []int64
	for _, id := range idler {
		k, err := kesifOneriGetir(tx, id)
		if err != nil {
			tx.Rollback() //nolint:errcheck
			return err
		}
		if k.Durum != "bekliyor" {
			continue // zaten islenmis, sessizce atla (idempotent)
		}

		// MIMARI DUZELTME (Task 2'nin ikinci uygulama denemesinde
		// bulundu): KategoriYaz'in ON CONFLICT kosulu
		// ("oncelik >= kategori_domain.oncelik", kategori.go:103) AYNI
		// oncelikteki (elle) bir kaydin UZERINE YAZILMASINA izin verir
		// -- bu, bir adminin KENDI onceki elle duzeltmesini
		// guncelleyebilmesi icin BILINCLI boyle (KategoriYaz'in genel
		// sozlesmesi, degistirilmiyor). Ama kesif onayi BASKA bir elle
		// kaydi (adminin ayrica ve bilerek yaptigi bir duzeltme) sessizce
		// ezerse spec bolum 4.6'nin "elle kaynakli MEVCUT
		// siniflandirmalar asla otomatik ezilmez" garantisi bozulur. Bu
		// yuzden BURADA, KategoriYaz'a girmeden ONCE, domain'in MEVCUT
		// kaynagi kontrol ediliyor: zaten 'elle' ise bu domain icin
		// YAZILMIYOR (oneri yine de "onaylandi" isaretleniyor -- adminin
		// onay karari gecerli, sadece veri zaten daha guclu bir kaynaktan
		// geliyor).
		var mevcutKaynak string
		err = tx.QueryRow(`SELECT kaynak FROM kategori_domain WHERE domain = ?`, k.Domain).Scan(&mevcutKaynak)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			tx.Rollback() //nolint:errcheck
			return fmt.Errorf("mevcut siniflandirma kontrol edilemedi: %w", err)
		}
		if mevcutKaynak != KaynakElle {
			girdiler = append(girdiler, KategoriGirdisi{
				Domain: k.Domain, Kategori: k.Kategori, ServisID: k.ServisID,
			})
		}
		islenecekIdler = append(islenecekIdler, id)
	}
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		return fmt.Errorf("kesif onayi okuma islemi kapatilamadi: %w", err)
	}

	// ADIM 2: SINIFLANDIRMAYI YAZ. Bu BASARISIZ olursa HICBIR oneri
	// 'onaylandi' isaretlenmedigi icin hepsi 'bekliyor' kalir -- admin
	// tekrar onaylamayi denedigi zaman islem sessizce atlanmiyor,
	// oldugu gibi yeniden denenir (bkz. asagidaki MIMARI DUZELTME notu).
	//
	// MIMARI DUZELTME (final inceleme, Important #1): onceki tasarimda
	// oneri durumu ONCE 'onaylandi' isaretlenip SONRA KategoriYaz ayri
	// bir islemde cagriliyordu -- KategoriYaz basarisiz olursa oneri
	// KALICI OLARAK 'onaylandi' isaretli ama siniflandirma HIC
	// yazilmamis kalirdi, VE bir sonraki deneme "zaten islenmis"
	// diyerek sessizce atlardi (veri kaybi, sessiz ve KURTARILAMAZ).
	// Sirayi degistirerek (once yaz, SONRA isaretle) bu risk ortadan
	// kalkiyor: yazma basarisiz olursa hicbir sey isaretlenmedigi icin
	// guvenli sekilde yeniden denenebilir.
	if len(girdiler) > 0 {
		if err := s.KategoriYaz(girdiler, KaynakElle); err != nil {
			return fmt.Errorf("kategori_domain yazilamadi: %w", err)
		}
	}

	// ADIM 3: ONERILERI ISARETLE. Bu noktada siniflandirma zaten
	// basariyla yazildi (ya da hic yazilacak bir sey yoktu) -- SADECE
	// simdi 'onaylandi' isaretleniyor. Bu adim basarisiz olsa bile
	// (cok dusuk ihtimal, ayni DB) en kotu durum zararsiz: oneri hala
	// 'bekliyor' gorunur, bir sonraki onay denemesi AYNI (zaten dogru)
	// veriyi tekrar yazar -- veri kaybi degil, zararsiz tekrar.
	if len(islenecekIdler) > 0 {
		tx2, err := s.db.Begin()
		if err != nil {
			return fmt.Errorf("kesif onayi isaretleme baslatilamadi: %w", err)
		}
		defer tx2.Rollback() //nolint:errcheck // Commit basariliysa etkisiz
		for _, id := range islenecekIdler {
			if _, err := tx2.Exec(`UPDATE kesif_onerileri SET durum = 'onaylandi' WHERE id = ?`, id); err != nil {
				return fmt.Errorf("oneri guncellenemedi: %w", err)
			}
		}
		if err := tx2.Commit(); err != nil {
			return fmt.Errorf("kesif onayi kaydedilemedi: %w", err)
		}
	}
	return nil
}

// KesifReddet, bir oneriyi "reddedildi" isaretler -- bir daha hic
// onerilmez (Gecis A/B upsert'i SADECE 'bekliyor' satirlari gunceller).
func (s *Store) KesifReddet(id int64) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}
	res, err := s.db.Exec(`UPDATE kesif_onerileri SET durum = 'reddedildi' WHERE id = ? AND durum = 'bekliyor'`, id)
	if err != nil {
		return fmt.Errorf("kesif onerisi reddedilemedi: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrKesifOnerisiYok
	}
	return nil
}
```

- [ ] **Step 4: Testleri çalıştır**

Run: `go test ./storage/... -run TestKesif -v`
Expected: PASS (hepsi)

- [ ] **Step 5: Tüm storage paketini çalıştırıp regresyon olmadığını
  doğrula**

Run: `go test ./storage/...`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add storage/kesif.go storage/kesif_test.go
git commit -m "storage: kesif onerileri CRUD (listele/onayla/toplu-onayla/reddet)"
```

---

### Task 3: Geçiş A — isim eşleşmesi tarama motoru

**Files:**
- Modify: `storage/kesif.go`
- Modify: `storage/kesif_test.go`

**Interfaces:**
- Consumes: `domainmatch.YeniOtomat[T]()`, `.Ekle`, `.Kur`, `.Bul`
  (mevcut, `domainmatch/otomat.go`); `domainmatch.YeniPSL()`,
  `.KimlikEtiketi` (mevcut, `domainmatch/psl.go`); `Store.Servisler()`
  (mevcut, `storage/kategori.go:319`); `Store.KategoriGirdileri()`
  (mevcut); `s.bag().o2.Ara(sql, baslangic, bitis, limit, offset)`
  (mevcut, `storage/openobserve.go:188`).
- Produces: `func (s *Store) KesifTaraIsimEslesmesi() (yeniAday int, err error)`

Not: `domainmatch.Otomat[T]` PAKET İÇİ (`domainmatch`) tanımlı ve
`storage` paketinden zaten `domainmatch.Otomat[Siniflandirma]` gibi
kullanılmıyor bugüne kadar (sadece `dnsfilter` kullanıyordu) — bu ilk
kez `storage`'ın `domainmatch`'i import etmesi. Bu, `domainmatch`'in
zaten "üç tüketicili ortak bileşen" olarak tasarlanmış olmasıyla tutarlı
(bkz. `domainmatch/trie.go` paket yorumu).

- [ ] **Step 1: Başarısız testi yaz**

`storage/kesif_test.go`'ya ekle (dosyanın importlarına `"strings"`
gerekmeyebilir, sadece mevcutları kullan):

```go
func TestKesifTaraIsimEslesmesiYeniDomainBulur(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	simdi := time.Now().Add(-time.Hour)

	// Checkpoint'i ONCEDEN 3 saat geriye ayarla -- taramanin "ilk
	// calistirma" ozel durumuna (checkpoint yok -> sadece son 1 dakika)
	// DUSMEMESI icin. Bu test STEADY-STATE (duzenli tekrarlanan tarama)
	// davranisini sinamak istiyor, "hic hic calismamis sistem" durumunu
	// DEGIL -- o ayri, kucuk bir teste ait (bkz.
	// TestKesifTaraIsimEslesmesiIlkCalistirmaKisaPencere asagida).
	if err := s.kesifCheckpointYaz("son_tarama_a", time.Now().Add(-3*time.Hour)); err != nil {
		t.Fatalf("checkpoint on kosulu: %v", err)
	}

	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "instagram.com", Kategori: "sosyal_medya", ServisID: "instagram"},
	}, KaynakKatalog); err != nil {
		t.Fatalf("on kosul KategoriYaz: %v", err)
	}
	if _, err := s.db.Exec(`INSERT INTO servisler (id, ad, kategori, kaynak) VALUES ('instagram','Instagram','sosyal_medya','katalog')`); err != nil {
		t.Fatalf("servis eklenemedi: %v", err)
	}

	seed(t, s, simdi,
		ev("instagram.com", 5),      // zaten katalogda, aday OLMAMALI
		ev("igcdn2.net", 8),         // "instagram" kimlik etiketinde YOK -- aday OLMAMALI
		ev("metadata.com", 3))       // ayri bir servis icin negatif kontrol asagida

	if _, err := s.db.Exec(`INSERT INTO servisler (id, ad, kategori, kaynak) VALUES ('meta','Meta','sosyal_medya','katalog')`); err != nil {
		t.Fatalf("servis eklenemedi: %v", err)
	}
	seed(t, s, simdi.Add(time.Minute),
		ev("digital-meta.com", 4),   // "meta" etiketin BASINDA degil ama '-' ile ayrilmis -- KABUL
		ev("metadatax.com", 2))      // "meta" etiketin ICINDE, sinirsiz -- RET

	yeni, err := s.KesifTaraIsimEslesmesi()
	if err != nil {
		t.Fatalf("KesifTaraIsimEslesmesi: %v", err)
	}
	if yeni != 1 {
		t.Fatalf("yeni aday sayisi = %d, 1 bekleniyordu (sadece digital-meta.com)", yeni)
	}

	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 1 || oneriler[0].Domain != "digital-meta.com" || oneriler[0].ServisID != "meta" {
		t.Fatalf("oneriler = %+v", oneriler)
	}
	if oneriler[0].Yontem != "isim_eslesmesi" {
		t.Errorf("yontem = %q, isim_eslesmesi bekleniyordu", oneriler[0].Yontem)
	}
}

func TestKesifTaraIsimEslesmesiCheckpointIlerler(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	if err := s.kesifCheckpointYaz("son_tarama_a", time.Now().Add(-3*time.Hour)); err != nil {
		t.Fatalf("checkpoint on kosulu: %v", err)
	}
	if _, err := s.db.Exec(`INSERT INTO servisler (id, ad, kategori, kaynak) VALUES ('netflix','Netflix','video_yayin','gomulu')`); err != nil {
		t.Fatalf("servis eklenemedi: %v", err)
	}
	seed(t, s, time.Now().Add(-time.Hour), ev("netflix-cdn2.net", 3))

	yeni1, err := s.KesifTaraIsimEslesmesi()
	if err != nil || yeni1 != 1 {
		t.Fatalf("ilk tarama: yeni=%d err=%v", yeni1, err)
	}

	// checkpoint ilerledigi icin AYNI kayitlar ikinci taramada TEKRAR
	// islenmemeli (yeni domain bulunmamali, ama var olan oneri de
	// silinmemeli).
	yeni2, err := s.KesifTaraIsimEslesmesi()
	if err != nil {
		t.Fatalf("ikinci tarama: %v", err)
	}
	if yeni2 != 0 {
		t.Errorf("ikinci tarama yeni=%d, 0 bekleniyordu (checkpoint ilerlemis olmali)", yeni2)
	}
	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 1 {
		t.Fatalf("oneri kayboldu: %+v", oneriler)
	}
}

// TestKesifTaraIsimEslesmesiIlkCalistirmaKisaPencere, checkpoint HIC
// yokken (sistem yeni acilmis) taramanin sadece son 1 dakikaya baktigini
// dogrular -- kullanicinin tasarim karari geregi ("sistem ilk acildiginda
// gecmise donuk buyuk bir tarama YAPMASIN, simdiden itibaren birikmeye
// baslasin", bkz. spec). Yukaridaki iki test bunun DISINDA, checkpoint
// ONCEDEN ayarlanmis "duzenli calisan sistem" durumunu sinar.
func TestKesifTaraIsimEslesmesiIlkCalistirmaKisaPencere(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	if _, err := s.db.Exec(`INSERT INTO servisler (id, ad, kategori, kaynak) VALUES ('spotify','Spotify','video_yayin','gomulu')`); err != nil {
		t.Fatalf("servis eklenemedi: %v", err)
	}
	// Cok yeni bir olay (10 saniye once) -- "son 1 dakika" penceresine
	// GIRMELI.
	seed(t, s, time.Now().Add(-10*time.Second), ev("spotify-cdn3.net", 2))

	yeni, err := s.KesifTaraIsimEslesmesi()
	if err != nil {
		t.Fatalf("KesifTaraIsimEslesmesi: %v", err)
	}
	if yeni != 1 {
		t.Fatalf("yeni aday = %d, 1 bekleniyordu (ilk calistirmanin kisa penceresi icinde)", yeni)
	}
}
```

- [ ] **Step 2: Testleri çalıştırıp başarısız olduklarını doğrula**

Run: `go test ./storage/... -run TestKesifTaraIsimEslesmesi -v`
Expected: FAIL (derleme hatası, `KesifTaraIsimEslesmesi` yok)

- [ ] **Step 3: `storage/kesif.go`'ya Geçiş A'yı ekle**

Dosyanın importlarına `"strings"` ve
`"github.com/aydemirbrkay/coredns-lab/domainmatch"` ekle, sonuna
şunu ekle:

```go
// kesifMinTokenUzunlugu, otomata eklenecek servis ID'lerinin asgari
// uzunlugu -- 3 karakterden kisa ID'ler ("x" gibi) asiri genel token
// gurultusu uretir (bkz. dnsfilter/setup.go'daki ayni gerekce,
// "bilinen marka kisayolu" yorumu).
const kesifMinTokenUzunlugu = 3

var kesifPsl = domainmatch.YeniPSL()

// kesifCheckpointOku, Gecis A/B'nin en son taradigi zamani doner. Hic
// taranmamissa (satir yok) SIFIR time.Time doner -- cagiran bunu "cok
// eski, siniri yok" olarak yorumlamali DEGIL, ilk calistirmada
// "simdiden baslasin" ilkesi geregi cagiran "simdi"yi kullanir (bkz.
// asagidaki KesifTaraIsimEslesmesi).
// NOT (Task 3 kendi-inceleme duzeltmesi, uygulamada ZATEN yapildi):
// sql.NullString + time.Parse(tsLayout, ...) YERINE dogrudan sql.NullTime
// kullaniliyor. DATETIME sutun affinitisine sahip bir sutunu
// modernc.org/sqlite otomatik time.Time'a cozup donduruyor; hedef *string
// (NullString icindeki) olunca database/sql'in convertAssign'i bunu
// RFC3339Nano ile YENIDEN bicimlendiriyor, tsLayout ile PARSE EDILEMEZ
// hale geliyor -- checkpoint yazildiktan hemen sonra okunmaya calisilinca
// hata verirdi (kategori.go:151'deki g.Eklendi time.Time alanina DOGRUDAN
// Scan eden AYNI projedeki desenle tutarli).
func (s *Store) kesifCheckpointOku(sutun string) (time.Time, error) {
	var deger sql.NullTime
	err := s.db.QueryRow(`SELECT ` + sutun + ` FROM kesif_durum WHERE id = 1`).Scan(&deger)
	if errors.Is(err, sql.ErrNoRows) || !deger.Valid {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("kesif checkpoint okunamadi: %w", err)
	}
	return deger.Time, nil
}

func (s *Store) kesifCheckpointYaz(sutun string, an time.Time) error {
	_, err := s.db.Exec(
		`INSERT INTO kesif_durum (id, `+sutun+`) VALUES (1, ?)
		 ON CONFLICT(id) DO UPDATE SET `+sutun+` = excluded.`+sutun,
		an.UTC().Format(tsLayout))
	return err
}

// kesifTokenEtiketSiniriKabul, bir token'in kimlik etiketi icinde SADECE
// basta ya da '-'/'.' ile ayrilmis bir sinirdan sonra baslamasi VE hemen
// ARDINDAN da (varsa) '-' ile ayrilmis ya da etiketin sonu olmasi
// gerektigini kontrol eder. Uretim yolundaki (onizleme.go
// patlamaEslesiyorMu) SINIRSIZ strings.Contains'ten BILEREK farkli --
// kesif DENETIMSIZ yeni veri urettigi icin ek bir suzgec burada gerekli
// (bkz. spec 4.2, adim 4). Uretim yolunda DEGISIKLIK YOK.
//
// NOT (Task 3 kendi-inceleme duzeltmesi, uygulamada ZATEN yapildi):
// SADECE bas sinirini kontrol etmek YETERSIZ -- "meta" token'i
// "metadata" etiketinin TAM BASINDA (idx==0) baslar ama hemen ardindan
// "data" gelir, bir ayirac veya etiket sonu DEGIL. Bu, gorevin kendi
// tasarim hedefinin ("meta" yanlislikla "metadata.com" icinde
// eslesmemeli) tam olarak onlemeye calistigi durum -- SADECE bas
// kontrolu bunu ONLEMEZ, bu yuzden eslesmenin HEMEN SONRASI da
// (etiketin sonu ya da '-') dogrulaniyor.
func kesifTokenEtiketSiniriKabul(etiket, token string) bool {
	idx := strings.Index(etiket, token)
	if idx < 0 {
		return false
	}
	if idx > 0 {
		onceki := etiket[idx-1]
		if onceki != '-' && onceki != '.' {
			return false
		}
	}
	sonrakiIdx := idx + len(token)
	if sonrakiIdx < len(etiket) && etiket[sonrakiIdx] != '-' {
		return false
	}
	return true
}

// KesifTaraIsimEslesmesi (Gecis A): servisler tablosundaki TUM ID'lerden
// tek bir Aho-Corasick otomati kurar, checkpoint'ten simdiye kadarki
// YENI sorgulanmis domainleri OpenObserve'den tek bir toplu sorguyla
// ceker, kimlik etiketi eslesen ama kategori_domain'de olmayanlari aday
// olarak isaretler. yeniAday, bu cagride EKLENEN (guncellenen degil)
// satir sayisidir.
func (s *Store) KesifTaraIsimEslesmesi() (yeniAday int, err error) {
	if s == nil || s.db == nil {
		return 0, ErrVeritabaniYok
	}
	b := s.bag()
	if b.o2 == nil {
		return 0, ErrObserveYok
	}

	servisler, err := s.Servisler()
	if err != nil {
		return 0, fmt.Errorf("servisler okunamadi: %w", err)
	}
	kategoriBySID := map[string]string{}
	otomat := domainmatch.YeniOtomat[string]()
	for _, sv := range servisler {
		kategoriBySID[sv.ID] = sv.Kategori
		if len(sv.ID) < kesifMinTokenUzunlugu {
			continue
		}
		otomat.Ekle(sv.ID, sv.ID)
	}
	otomat.Kur()

	bilinen := map[string]bool{}
	girdiler, err := s.KategoriGirdileri()
	if err != nil {
		return 0, fmt.Errorf("kategori girdileri okunamadi: %w", err)
	}
	for _, g := range girdiler {
		bilinen[g.Domain] = true
	}

	gizli, err := s.GizlenenCihazlar()
	if err != nil {
		return 0, fmt.Errorf("gizleme listesi okunamadi: %w", err)
	}

	baslangic, err := s.kesifCheckpointOku("son_tarama_a")
	if err != nil {
		return 0, err
	}
	simdi := time.Now()
	if baslangic.IsZero() {
		baslangic = simdi.Add(-time.Minute) // ilk calistirma: "simdiden baslasin"
	}

	sonuc, err := b.o2.Ara(kesifDistinctQnameSorgusu(gizli), baslangic, simdi, kesifAdayUstSinir, 0)
	if err != nil {
		return 0, fmt.Errorf("kesif aday sorgusu: %w", err)
	}

	simdiStr := simdi.UTC().Format(tsLayout)
	for _, h := range sonuc.Hits {
		qname := strings.TrimSuffix(strings.ToLower(metin(h["qname"])), ".")
		if qname == "" || bilinen[qname] {
			continue
		}
		etiket := kesifPsl.KimlikEtiketi(qname)
		if etiket == "" {
			continue
		}
		degerIfc, bulunduMu := otomat.Bul(etiket)
		if !bulunduMu {
			continue
		}
		servisID := degerIfc
		if !kesifTokenEtiketSiniriKabul(etiket, servisID) {
			continue
		}

		gorulme := int(sayi(h["adet"]))
		eklendiMi, err := s.kesifAdayUpsert(qname, servisID, kategoriBySID[servisID], "isim_eslesmesi", gorulme, simdiStr)
		if err != nil {
			return yeniAday, err
		}
		if eklendiMi {
			yeniAday++
		}
	}

	if err := s.kesifCheckpointYaz("son_tarama_a", simdi); err != nil {
		return yeniAday, fmt.Errorf("checkpoint yazilamadi: %w", err)
	}
	return yeniAday, nil
}

// kesifAdayUstSinir, OpenObserve'den cekilen aday qname sayisinin ust
// siniri -- onizleme.go'daki patlamaYaricapiAdaySinir ile ayni gerekce
// (asiri genis bir sonuc paneli/belllegi yormasin).
const kesifAdayUstSinir = 5000

func kesifDistinctQnameSorgusu(gizli []string) string {
	q := `SELECT qname, count(*) AS adet FROM "dns_queries"`
	q = whereEkle(q, kosullar("", "", "", nil, gizli, nil))
	return q + " GROUP BY qname ORDER BY adet DESC"
}

// kesifAdayUpsert, bir adayi kesif_onerileri'ne ekler ya da (SADECE
// 'bekliyor' durumundaysa) gorulme/son_gorulme'sini gunceller. Onaylanmis
// ya da reddedilmis bir onerinin uzerine ASLA yazilmaz -- reddedilen bir
// yanlis pozitif (bkz. spec riskler) bir sonraki taramada sessizce geri
// gelmemeli.
func (s *Store) kesifAdayUpsert(domain, servisID, kategori, yontem string, gorulme int, simdiStr string) (eklendiMi bool, err error) {
	res, err := s.db.Exec(`
		UPDATE kesif_onerileri SET gorulme = ?, son_gorulme = ?
		WHERE domain = ? AND servis_id = ? AND durum = 'bekliyor'`,
		gorulme, simdiStr, domain, servisID)
	if err != nil {
		return false, fmt.Errorf("kesif adayi guncellenemedi: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return false, nil
	}

	// Satir yok VEYA onaylanmis/reddedilmis (guncelleme 0 satir etkiledi)
	// -- ikisini ayirt etmek icin var olup olmadigina bak.
	var mevcut int
	err = s.db.QueryRow(`SELECT COUNT(*) FROM kesif_onerileri WHERE domain = ? AND servis_id = ?`, domain, servisID).Scan(&mevcut)
	if err != nil {
		return false, fmt.Errorf("kesif adayi kontrol edilemedi: %w", err)
	}
	if mevcut > 0 {
		return false, nil // onaylanmis/reddedilmis, dokunma
	}

	if _, err := s.db.Exec(`
		INSERT INTO kesif_onerileri (domain, servis_id, kategori, yontem, gorulme, ilk_gorulen, son_gorulme)
		VALUES (?,?,?,?,?,?,?)`,
		domain, servisID, kategori, yontem, gorulme, simdiStr, simdiStr); err != nil {
		return false, fmt.Errorf("kesif adayi eklenemedi: %w", err)
	}
	return true, nil
}
```

- [ ] **Step 4: Testleri çalıştır**

Run: `go test ./storage/... -run TestKesif -v`
Expected: PASS (Task 2 + Task 3 testlerinin tamamı)

- [ ] **Step 5: Tüm storage paketini çalıştır**

Run: `go test ./storage/...`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add storage/kesif.go storage/kesif_test.go
git commit -m "storage: gecis A (isim eslesmesi) tarama motorunu ekle"
```

---

### Task 4: Geçiş B — zamansal korelasyon tarama motoru

**Files:**
- Modify: `storage/kesif.go`
- Modify: `storage/kesif_test.go`

**Interfaces:**
- Consumes: Task 3'teki `kesifPsl`, `kesifAdayUpsert`,
  `kesifCheckpointOku/Yaz`, `kesifAdayUstSinir`.
- Produces: `func (s *Store) KesifTaraZamanselKorelasyon() (yeniAday int, err error)`

- [ ] **Step 1: Başarısız testleri yaz**

`storage/kesif_test.go`'ya ekle:

```go
func TestKesifZamanselKorelasyonEsikGecenAdayiOnerir(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	// Checkpoint'i ONCEDEN 3 saat geriye ayarla -- "ilk calistirma, son 1
	// dakika" ozel durumuna DUSMEMESI icin (bkz. Task 3'teki ayni gerekce).
	if err := s.kesifCheckpointYaz("son_tarama_b", time.Now().Add(-3*time.Hour)); err != nil {
		t.Fatalf("checkpoint on kosulu: %v", err)
	}
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "facebook.com", Kategori: "sosyal_medya", ServisID: "facebook"},
	}, KaynakKatalog); err != nil {
		t.Fatalf("on kosul: %v", err)
	}

	// AYNI cihazdan, 6 FARKLI "oturumda" (birbirinden en az 60sn uzak),
	// facebook.com ile birlikte "edge-x9.io" da soruluyor.
	var events []Event
	taban := time.Now().Add(-2 * time.Hour)
	for oturum := 0; oturum < 6; oturum++ {
		an := taban.Add(time.Duration(oturum) * 5 * time.Minute)
		events = append(events,
			Event{TS: an, ClientIP: "10.0.0.5", QName: "facebook.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
			Event{TS: an.Add(2 * time.Second), ClientIP: "10.0.0.5", QName: "edge-x9.io", QType: "A", Rcode: "NOERROR", Decision: "allow"},
		)
	}
	if _, err := s.WriteBatch(events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	yeni, err := s.KesifTaraZamanselKorelasyon()
	if err != nil {
		t.Fatalf("KesifTaraZamanselKorelasyon: %v", err)
	}
	if yeni != 1 {
		t.Fatalf("yeni aday = %d, 1 bekleniyordu", yeni)
	}
	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 1 || oneriler[0].Domain != "edge-x9.io" || oneriler[0].Yontem != "zamansal_korelasyon" {
		t.Fatalf("oneriler = %+v", oneriler)
	}
}

func TestKesifZamanselKorelasyonEsikAltiAdayiOnermez(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	if err := s.kesifCheckpointYaz("son_tarama_b", time.Now().Add(-3*time.Hour)); err != nil {
		t.Fatalf("checkpoint on kosulu: %v", err)
	}
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "facebook.com", Kategori: "sosyal_medya", ServisID: "facebook"},
	}, KaynakKatalog); err != nil {
		t.Fatalf("on kosul: %v", err)
	}

	// SADECE 2 farkli oturum -- K=5 esigini GECMIYOR.
	var events []Event
	taban := time.Now().Add(-2 * time.Hour)
	for oturum := 0; oturum < 2; oturum++ {
		an := taban.Add(time.Duration(oturum) * 5 * time.Minute)
		events = append(events,
			Event{TS: an, ClientIP: "10.0.0.5", QName: "facebook.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
			Event{TS: an.Add(2 * time.Second), ClientIP: "10.0.0.5", QName: "az-goruleyen.io", QType: "A", Rcode: "NOERROR", Decision: "allow"},
		)
	}
	if _, err := s.WriteBatch(events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	yeni, err := s.KesifTaraZamanselKorelasyon()
	if err != nil {
		t.Fatalf("KesifTaraZamanselKorelasyon: %v", err)
	}
	if yeni != 0 {
		t.Fatalf("yeni aday = %d, 0 bekleniyordu (esik gecilmedi)", yeni)
	}
}

func TestKesifZamanselKorelasyonArkaPlanGurultusunuEler(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	if err := s.kesifCheckpointYaz("son_tarama_b", time.Now().Add(-3*time.Hour)); err != nil {
		t.Fatalf("checkpoint on kosulu: %v", err)
	}
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "facebook.com", Kategori: "sosyal_medya", ServisID: "facebook"},
		{Domain: "netflix.com", Kategori: "video_yayin", ServisID: "netflix"},
	}, KaynakKatalog); err != nil {
		t.Fatalf("on kosul: %v", err)
	}

	// "telemetri.example.com", HEM facebook HEM netflix oturumlarinda
	// ESIT sikilikta goruluyor -- S'ye ozgu degil, genel arka plan
	// gurultusu. Ozgullux suzgeci bunu ELEMELI.
	var events []Event
	taban := time.Now().Add(-2 * time.Hour)
	for oturum := 0; oturum < 6; oturum++ {
		an := taban.Add(time.Duration(oturum) * 5 * time.Minute)
		events = append(events,
			Event{TS: an, ClientIP: "10.0.0.5", QName: "facebook.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
			Event{TS: an.Add(1 * time.Second), ClientIP: "10.0.0.5", QName: "telemetri.example.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
		)
	}
	for oturum := 0; oturum < 6; oturum++ {
		an := taban.Add(time.Duration(oturum)*5*time.Minute + 90*time.Second)
		events = append(events,
			Event{TS: an, ClientIP: "10.0.0.5", QName: "netflix.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
			Event{TS: an.Add(1 * time.Second), ClientIP: "10.0.0.5", QName: "telemetri.example.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
		)
	}
	if _, err := s.WriteBatch(events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	if _, err := s.KesifTaraZamanselKorelasyon(); err != nil {
		t.Fatalf("KesifTaraZamanselKorelasyon: %v", err)
	}
	oneriler, _ := s.KesifOnerileri()
	for _, o := range oneriler {
		if o.Domain == "telemetri.example.com" {
			t.Errorf("telemetri.example.com onerildi, arka plan gurultusu olarak elenmeliydi: %+v", o)
		}
	}
}

// TestKesifZamanselKorelasyonFarkliCihazlarinOturumlariKarismaz, final
// incelemede bulunan Critical hatayi hedefler: oturum sayimi
// (sonOturumAnkoru) FARKLI cihazlar arasinda PAYLASILMAMALI. client_ip
// alfabetik sirada "10.0.0.1" < "10.0.0.9" oldugu icin A once islenir;
// B'nin ILK oturumu A'nin SON ankorundan sadece 10 saniye sonra --
// paylasilan-ankor (hatali) kodda bu, "A oturumunun devami" sayilip
// YENI oturum olarak SAYILMAZDI.
func TestKesifZamanselKorelasyonFarkliCihazlarinOturumlariKarismaz(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	if err := s.kesifCheckpointYaz("son_tarama_b", time.Now().Add(-3*time.Hour)); err != nil {
		t.Fatalf("checkpoint on kosulu: %v", err)
	}
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "facebook.com", Kategori: "sosyal_medya", ServisID: "facebook"},
	}, KaynakKatalog); err != nil {
		t.Fatalf("on kosul: %v", err)
	}

	var events []Event
	taban := time.Now().Add(-2 * time.Hour)

	// Cihaz A ("10.0.0.1"): 2 oturum, 5 dakika arayla.
	for oturum := 0; oturum < 2; oturum++ {
		an := taban.Add(time.Duration(oturum) * 5 * time.Minute)
		events = append(events,
			Event{TS: an, ClientIP: "10.0.0.1", QName: "facebook.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
			Event{TS: an.Add(2 * time.Second), ClientIP: "10.0.0.1", QName: "shared-cdn.net", QType: "A", Rcode: "NOERROR", Decision: "allow"},
		)
	}
	cihazASonAnkoru := taban.Add(1 * 5 * time.Minute)

	// Cihaz B ("10.0.0.9"): 3 oturum, 5 dakika arayla, ILK oturumu
	// Cihaz A'nin SON ankorundan sadece 10 SANIYE sonra.
	cihazBIlkAnkor := cihazASonAnkoru.Add(10 * time.Second)
	for oturum := 0; oturum < 3; oturum++ {
		an := cihazBIlkAnkor.Add(time.Duration(oturum) * 5 * time.Minute)
		events = append(events,
			Event{TS: an, ClientIP: "10.0.0.9", QName: "facebook.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
			Event{TS: an.Add(2 * time.Second), ClientIP: "10.0.0.9", QName: "shared-cdn.net", QType: "A", Rcode: "NOERROR", Decision: "allow"},
		)
	}

	if _, err := s.WriteBatch(events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	yeni, err := s.KesifTaraZamanselKorelasyon()
	if err != nil {
		t.Fatalf("KesifTaraZamanselKorelasyon: %v", err)
	}
	// Dogru davranis: Cihaz A 2 + Cihaz B 3 = 5 farkli oturum (K=5 esigini
	// TAM karsiliyor) -- HER cihazin kendi ilk gorulmesi kosulsuz yeni
	// oturum sayilmali, digerinin son ankoruna BAKILMAKSIZIN.
	if yeni != 1 {
		t.Fatalf("yeni aday = %d, 1 bekleniyordu (farkli cihazlarin oturumlari yanlislikla birlestiriliyor olabilir)", yeni)
	}
	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 1 || oneriler[0].Domain != "shared-cdn.net" {
		t.Fatalf("oneriler = %+v", oneriler)
	}
}
```

- [ ] **Step 2: Testleri çalıştırıp başarısız olduklarını doğrula**

Run: `go test ./storage/... -run TestKesifZamansel -v`
Expected: FAIL (derleme hatası)

- [ ] **Step 3: `storage/kesif.go`'ya Geçiş B'yi ekle**

```go
const (
	// kesifPencere, bir servis domaininin gorulme aninin +-'i icindeki
	// hangi diger sorgularin "ayni oturumda" sayilacagini belirler.
	kesifPencere = 3 * time.Second

	// kesifOturumBosluk, iki servis-anchor arasinin FARKLI bir oturum
	// sayilmasi icin gereken asgari bosluk -- ayni uygulama oturumu
	// icinde ayni servis domaini saniyeler icinde defalarca sorulabilir,
	// bunlarin hepsini AYRI oturum saymak K esigini yapaylikla sisirirdi.
	kesifOturumBosluk = 60 * time.Second

	// kesifMinOturum, bir adayin onerilebilmesi icin gereken asgari
	// farkli oturum sayisi (bkz. spec 4.3, K).
	kesifMinOturum = 5

	// kesifOzgulOraniEsigi, bir adayin "S'ye ozgu" sayilmasi icin S ile
	// birlikte gorulme sayisinin TOPLAM (S'li + S'siz) gorulme sayisina
	// orani en az bu olmali. Altinda kalirsa (S olsun olmasin HER YERDE
	// esit sikilikta goruluyor) genel arka plan gurultusu sayilir ve
	// elenir (bkz. spec 4.3 adim 5).
	kesifOzgulOraniEsigi = 0.5
)

type kesifHamOlay struct {
	ts       time.Time
	clientIP string
	qname    string
}

func kesifHamOlaySorgusu(gizli []string) string {
	q := `SELECT _timestamp, client_ip, qname FROM "dns_queries"`
	q = whereEkle(q, kosullar("", "", "", nil, gizli, nil))
	return q + " ORDER BY client_ip, _timestamp"
}

// kesifAdayIstatistik, tek bir (domain, servis_id) cifti icin TUM
// CIHAZLARIN TOPLAMI olan oturum/gorulme sayaclari -- K esigi ve
// ozgulluk orani cihazlar ARASI birlesik kanitla hesaplaniyor.
// sonOturumAnkoru BURADA YOK (final inceleme, Critical bulgu): oturum
// sayimi SADECE bir cihazin KENDI zaman cizelgesinde anlamli, asagidaki
// sonOturumAnkorlari haritasina tasindi.
type kesifAdayIstatistik struct {
	servisID       string
	kategori       string
	oturumSayisi   int
	sVarkenGorulme int // S'nin +-pencere araliginda gorulme sayisi (TUM cihazlar)
	toplamGorulme  int // bu domainin HAM VERIDE, S olsun olmasin, TOPLAM gorulme sayisi
}

// KesifTaraZamanselKorelasyon (Gecis B): checkpoint'ten simdiye kadarki
// HAM olaylari (distinct degil, her sorgu) client_ip+zaman sirasiyla
// ceker, her cihazin KENDI zaman cizelgesinde bilinen servis
// domainlerinin +-kesifPencere araligindaki siniflandirilmamis
// domainleri aday isaretler, K farkli oturum + ozgullux esigini gecen
// adaylari onerir. SADECE gece calistirilmasi tasarlanan agir bir
// islem (bkz. spec 4.3) -- HAM olay hacmiyle olcekleniyor.
func (s *Store) KesifTaraZamanselKorelasyon() (yeniAday int, err error) {
	if s == nil || s.db == nil {
		return 0, ErrVeritabaniYok
	}
	b := s.bag()
	if b.o2 == nil {
		return 0, ErrObserveYok
	}

	bilinenServis := map[string]string{} // domain -> servis_id
	kategoriBySID := map[string]string{}
	girdiler, err := s.KategoriGirdileri()
	if err != nil {
		return 0, fmt.Errorf("kategori girdileri okunamadi: %w", err)
	}
	for _, g := range girdiler {
		if g.ServisID != "" {
			bilinenServis[g.Domain] = g.ServisID
		}
	}
	servisler, err := s.Servisler()
	if err != nil {
		return 0, fmt.Errorf("servisler okunamadi: %w", err)
	}
	for _, sv := range servisler {
		kategoriBySID[sv.ID] = sv.Kategori
	}

	gizli, err := s.GizlenenCihazlar()
	if err != nil {
		return 0, fmt.Errorf("gizleme listesi okunamadi: %w", err)
	}

	baslangic, err := s.kesifCheckpointOku("son_tarama_b")
	if err != nil {
		return 0, err
	}
	simdi := time.Now()
	if baslangic.IsZero() {
		baslangic = simdi.Add(-time.Minute)
	}

	sonuc, err := b.o2.Ara(kesifHamOlaySorgusu(gizli), baslangic, simdi, kesifAdayUstSinir, 0)
	if err != nil {
		return 0, fmt.Errorf("kesif ham olay sorgusu: %w", err)
	}

	var olaylar []kesifHamOlay
	for _, h := range sonuc.Hits {
		qname := strings.TrimSuffix(strings.ToLower(metin(h["qname"])), ".")
		if qname == "" {
			continue
		}
		olaylar = append(olaylar, kesifHamOlay{
			ts:       zamanDamgasiCoz(h["_timestamp"]),
			clientIP: metin(h["client_ip"]),
			qname:    qname,
		})
	}
	sort.Slice(olaylar, func(i, j int) bool {
		if olaylar[i].clientIP != olaylar[j].clientIP {
			return olaylar[i].clientIP < olaylar[j].clientIP
		}
		return olaylar[i].ts.Before(olaylar[j].ts)
	})

	// istatistikler[domain][servisID] -- ayni domain birden fazla
	// servisle korelasyona girebilir (bkz. spec 4.1, UNIQUE(domain,servis_id)),
	// TUM CIHAZLARIN TOPLAMI (K esigi ve ozgulluk orani cihazlar arasi
	// birlesik kanitla hesaplaniyor).
	istatistikler := map[string]map[string]*kesifAdayIstatistik{}

	// sonOturumAnkorlari, HER CIHAZIN KENDI "son oturum ankoru"
	// bilgisini AYRI tutuyor -- anahtar clientIP, deger ise
	// "domain\x00servisID" -> son ankor zamani.
	//
	// MIMARI DUZELTME (final inceleme, Critical bulgu): bu harita
	// OLMADAN (sonOturumAnkoru dogrudan kesifAdayIstatistik icinde,
	// TEK bir paylasilan alan olarak tutulsaydi), farkli cihazlarin
	// olaylari client_ip alfabetik sirasinda ISLENIRKEN bir onceki
	// cihazin son ankoru bir SONRAKI cihazin ilk ankoruyla
	// karsilastirilirdi -- iki alakasiz cihazin etkinligi yanlislikla
	// "ayni oturum" sayilabilir ya da rastgele sekilde sayilamazdi.
	// Oturum sayimi SADECE bir cihazin KENDI zaman cizelgesinde
	// anlamli (bkz. spec 4.3 adim 2) -- bu yuzden bu sayim AYRI, cihaz
	// bazli bir harita ile yapiliyor, sadece NIHAI toplam
	// (oturumSayisi/sVarkenGorulme) cihazlar arasi birlesiyor.
	sonOturumAnkorlari := map[string]map[string]time.Time{}

	adayEkle := func(clientIP, domain, servisID, kategori string, an time.Time) {
		if istatistikler[domain] == nil {
			istatistikler[domain] = map[string]*kesifAdayIstatistik{}
		}
		ist := istatistikler[domain][servisID]
		if ist == nil {
			ist = &kesifAdayIstatistik{servisID: servisID, kategori: kategori}
			istatistikler[domain][servisID] = ist
		}
		ist.sVarkenGorulme++

		if sonOturumAnkorlari[clientIP] == nil {
			sonOturumAnkorlari[clientIP] = map[string]time.Time{}
		}
		anahtar := domain + "\x00" + servisID
		son, varMi := sonOturumAnkorlari[clientIP][anahtar]
		if !varMi || an.Sub(son) > kesifOturumBosluk {
			ist.oturumSayisi++
		}
		sonOturumAnkorlari[clientIP][anahtar] = an
	}
	toplamGorulme := map[string]int{} // domain -> HER baglamda toplam gorulme

	// client_ip bazli pencereleme: ayni cihazin kendi zaman cizelgesi
	// ICINDE ilerliyoruz, farkli cihazlar ASLA karismiyor (bkz. spec 4.3
	// adim 2 -- bu, korelasyonun anlamli olmasi icin ZORUNLU).
	baslar := 0
	for i := 1; i <= len(olaylar); i++ {
		if i < len(olaylar) && olaylar[i].clientIP == olaylar[baslar].clientIP {
			continue
		}
		grup := olaylar[baslar:i]
		clientIP := grup[0].clientIP
		for _, o := range grup {
			toplamGorulme[o.qname]++
		}
		for j, anchor := range grup {
			servisID, biliniyor := bilinenServis[anchor.qname]
			if !biliniyor {
				continue
			}
			for k := j - 1; k >= 0 && anchor.ts.Sub(grup[k].ts) <= kesifPencere; k-- {
				aday := grup[k]
				if _, biliniyorMu := bilinenServis[aday.qname]; biliniyorMu {
					continue
				}
				adayEkle(clientIP, aday.qname, servisID, kategoriBySID[servisID], anchor.ts)
			}
			for k := j + 1; k < len(grup) && grup[k].ts.Sub(anchor.ts) <= kesifPencere; k++ {
				aday := grup[k]
				if _, biliniyorMu := bilinenServis[aday.qname]; biliniyorMu {
					continue
				}
				adayEkle(clientIP, aday.qname, servisID, kategoriBySID[servisID], anchor.ts)
			}
		}
		baslar = i
	}

	simdiStr := simdi.UTC().Format(tsLayout)
	for domain, servisMap := range istatistikler {
		for servisID, ist := range servisMap {
			if ist.oturumSayisi < kesifMinOturum {
				continue
			}
			ist.toplamGorulme = toplamGorulme[domain]
			if ist.toplamGorulme == 0 {
				continue
			}
			ozgulOran := float64(ist.sVarkenGorulme) / float64(ist.toplamGorulme)
			// NOT (Task 4 kendi-inceleme duzeltmesi, uygulamada ZATEN
			// yapildi): brief'in orijinal kosulu "< kesifOzgulOraniEsigi"
			// idi (SIKI kucuktur). Spec (4.3 adim 5) acikca "S ile
			// birlikte OLDUGU KADAR (ya da daha sik) S'siz de
			// goruluyorsa ele" diyor -- yani TAM ORTADA (0.5) kalan bir
			// aday da elenmeli. Bu yuzden "<=" kullaniliyor: aday
			// KESINLIKLE S'siz gorulmeden DAHA SIK gorulmeli (oran > 0.5).
			if ozgulOran <= kesifOzgulOraniEsigi {
				continue // genel arka plan gurultusu (bkz. spec 4.3 adim 5)
			}
			eklendiMi, err := s.kesifAdayUpsert(domain, servisID, ist.kategori, "zamansal_korelasyon", ist.sVarkenGorulme, simdiStr)
			if err != nil {
				return yeniAday, err
			}
			if eklendiMi {
				yeniAday++
			}
		}
	}

	if err := s.kesifCheckpointYaz("son_tarama_b", simdi); err != nil {
		return yeniAday, fmt.Errorf("checkpoint yazilamadi: %w", err)
	}
	return yeniAday, nil
}

// zamanDamgasiCoz, OpenObserve'nin "_timestamp" alanini (mikrosaniye
// epoch, float64 olarak JSON'dan geliyor) time.Time'a cevirir.
func zamanDamgasiCoz(v any) time.Time {
	mikro := int64(sayi(v))
	return time.UnixMicro(mikro).UTC()
}
```

Dosyanın import bloğuna `"sort"` ekle.

- [ ] **Step 4: Testleri çalıştır**

Run: `go test ./storage/... -run TestKesifZamansel -v`
Expected: PASS (hepsi)

- [ ] **Step 5: Tüm storage paketini çalıştır**

Run: `go test ./storage/...`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add storage/kesif.go storage/kesif_test.go
git commit -m "storage: gecis B (zamansal korelasyon) tarama motorunu ekle"
```

---

### Task 5: Paylaşımlı CDN işaretleme + TTL temizlik

**Files:**
- Modify: `storage/kesif.go`
- Modify: `storage/kesif_test.go`

**Interfaces:**
- Consumes: Task 3/4'teki `kesifAdayUpsert`.
- Produces: `kesifPaylasimliCDNMi(domain string) bool`,
  `func (s *Store) KesifEskiOnerileriTemizle(esikGun int) (silinen int, err error)`

- [ ] **Step 1: Başarısız testleri yaz**

```go
func TestKesifPaylasimliCDNIsaretlenir(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "netflix.com", Kategori: "video_yayin", ServisID: "netflix"},
	}, KaynakKatalog); err != nil {
		t.Fatalf("on kosul: %v", err)
	}
	if _, err := s.db.Exec(`INSERT INTO servisler (id, ad, kategori, kaynak) VALUES ('netflix','Netflix','video_yayin','katalog')`); err != nil {
		t.Fatalf("servis eklenemedi: %v", err)
	}
	// "cloudfront" kimlik etiketinde "netflix" gecmiyor, bu yuzden Gecis
	// A ile degil ZAMANSAL korelasyonla eslesmis gibi davranan bir test
	// kurulumu yerine, dogrudan upsert cagirip isaretlemeyi test ediyoruz
	// -- OpenObserve'e hic sorgu gitmiyor, bu yuzden bir seed() cagrisina
	// gerek YOK (Task 3/4'teki checkpoint-penceresi meselesi burada
	// gecerli degil).
	if _, err := s.kesifAdayUpsert("d111.cloudfront.net", "netflix", "video_yayin", "zamansal_korelasyon", 5, time.Now().UTC().Format(tsLayout)); err != nil {
		t.Fatalf("kesifAdayUpsert: %v", err)
	}
	if err := s.kesifPaylasimliCDNGuncelle(); err != nil {
		t.Fatalf("kesifPaylasimliCDNGuncelle: %v", err)
	}

	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 1 || !oneriler[0].PaylasimliCDN {
		t.Fatalf("cloudfront.net altindaki oneri isaretlenmedi: %+v", oneriler)
	}
}

func TestKesifEskiOnerileriTemizle(t *testing.T) {
	s := newTestStore(t)
	id := kesifAdaySatiriEkle(t, s, "eski-aday.net", "instagram", "sosyal_medya")

	// son_gorulme'yi 31 gun onceye cek
	eski := time.Now().Add(-31 * 24 * time.Hour).UTC().Format(tsLayout)
	if _, err := s.db.Exec(`UPDATE kesif_onerileri SET son_gorulme = ? WHERE id = ?`, eski, id); err != nil {
		t.Fatalf("son_gorulme guncellenemedi: %v", err)
	}

	silinen, err := s.KesifEskiOnerileriTemizle(30)
	if err != nil {
		t.Fatalf("KesifEskiOnerileriTemizle: %v", err)
	}
	if silinen != 1 {
		t.Fatalf("silinen = %d, 1 bekleniyordu", silinen)
	}
	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 0 {
		t.Fatalf("eski oneri hala duruyor: %+v", oneriler)
	}
}
```

- [ ] **Step 2: Testleri çalıştırıp başarısız olduklarını doğrula**

Run: `go test ./storage/... -run "TestKesifPaylasimli|TestKesifEski" -v`
Expected: FAIL (derleme hatası)

- [ ] **Step 3: `storage/kesif.go`'ya ekle**

```go
// kesifPaylasimliCDNKokleri, bilinen cok-kiracili (multi-tenant) CDN
// saglayicilarinin kok alanlari -- kucuk, elle tutulan bir liste (bkz.
// spec 4.5). Buyumesi beklenmiyor, ayri bir katalog indirme mekanizmasi
// GEREKMIYOR.
var kesifPaylasimliCDNKokleri = []string{
	"cloudfront.net", "fastly.net", "edgesuite.net", "akamaized.net", "cloudflare.net",
}

func kesifPaylasimliCDNMi(domain string) bool {
	for _, kok := range kesifPaylasimliCDNKokleri {
		if domain == kok || strings.HasSuffix(domain, "."+kok) {
			return true
		}
	}
	return false
}

// kesifPaylasimliCDNGuncelle, TUM bekleyen onerileri tarayip paylasimli
// CDN kok listesiyle eslesenleri isaretler. Gecis A/B'nin her ikisi de
// bunu son adim olarak cagirir -- ayri bir OpenObserve sorgusu
// GEREKTIRMIYOR, sadece kesif_onerileri uzerinde yerel bir guncelleme.
func (s *Store) kesifPaylasimliCDNGuncelle() error {
	oneriler, err := s.KesifOnerileri()
	if err != nil {
		return err
	}
	for _, o := range oneriler {
		if !kesifPaylasimliCDNMi(o.Domain) {
			continue
		}
		if _, err := s.db.Exec(`UPDATE kesif_onerileri SET paylasimli_cdn = 1 WHERE id = ?`, o.ID); err != nil {
			return fmt.Errorf("paylasimli cdn isaretlenemedi: %w", err)
		}
	}
	return nil
}

// KesifEskiOnerileriTemizle, esikGun'den uzun suredir son_gorulme'si
// guncellenmemis "bekliyor" durumundaki onerileri siler -- incelenmemis,
// artik tekrarlanmayan adaylarin tabloyu sissirmesini onler (bkz. spec
// 4.6 "Temizlik").
func (s *Store) KesifEskiOnerileriTemizle(esikGun int) (silinen int, err error) {
	if s == nil || s.db == nil {
		return 0, ErrVeritabaniYok
	}
	sinir := time.Now().Add(-time.Duration(esikGun) * 24 * time.Hour).UTC().Format(tsLayout)
	res, err := s.db.Exec(`DELETE FROM kesif_onerileri WHERE durum = 'bekliyor' AND son_gorulme < ?`, sinir)
	if err != nil {
		return 0, fmt.Errorf("eski oneriler silinemedi: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
```

- [ ] **Step 4: Geçiş A ve B'nin sonuna CDN güncellemesini bağla**

`KesifTaraIsimEslesmesi` ve `KesifTaraZamanselKorelasyon`
fonksiyonlarının HER İKİSİNDE de, checkpoint yazımından HEMEN ÖNCE
şu satırı ekle:

```go
	if err := s.kesifPaylasimliCDNGuncelle(); err != nil {
		return yeniAday, fmt.Errorf("paylasimli cdn guncellemesi: %w", err)
	}
```

- [ ] **Step 5: Testleri çalıştır**

Run: `go test ./storage/... -run TestKesif -v`
Expected: PASS (tüm Task 1-5 testleri)

- [ ] **Step 6: Tüm proje testlerini çalıştır**

Run: `go test ./...`
Expected: PASS (regresyon yok)

- [ ] **Step 7: Commit**

```bash
git add storage/kesif.go storage/kesif_test.go
git commit -m "storage: paylasimli CDN isaretleme ve eski oneri temizligi ekle"
```

---

### Task 6: `controlpanel/kesif.go` — HTTP uçları

**Files:**
- Create: `controlpanel/kesif.go`
- Create: `controlpanel/kesif_test.go`
- Modify: `controlpanel/setup.go`

**Interfaces:**
- Consumes: Task 2-5'teki tüm `Store.Kesif*` metotları,
  `internal/state.KurallariYenile()` (mevcut).
- Produces:
  - `GET /api/kesif/oneriler`
  - `POST /api/kesif/tara` (Geçiş A'yı tetikler)
  - `POST /api/kesif/{id}/onayla`
  - `POST /api/kesif/toplu-onayla`
  - `POST /api/kesif/{id}/reddet`

Mevcut `controlpanel/preset.go`/`atama.go` desenini (auth,
`readyStore()`, `denetle()`, `writeErr`/`writeJSON`) BİREBİR takip
ediyor.

**ÖNEMLİ (Task 2'nin ilk uygulama denemesinde bulunan mimari düzeltme
buraya taşındı):** `storage.KesifOnayla`/`KesifTopluOnayla`
`state.KurallariYenile()` ÇAĞIRMAZ (storage, internal/state'i import
edemez — döngüsel bağımlılık olurdu). Bu çağrıyı yapmak BU task'ın işi —
`handleKesifOnayla` VE `handleKesifTopluOnayla`, `store.Kesif*` çağrısı
BAŞARILI döndükten SONRA `state.KurallariYenile()` çağırmalı, tıpkı
`controlpanel/preset.go`/`atama.go`/`kategori.go`'nun zaten yaptığı gibi.
"N onayda tek reload" garantisinin gerçek testi de burada.

- [ ] **Step 1: `controlpanel/kesif.go`'yu yaz**

```go
// Kesif onerileri uclari: tarama tetikleme, listeleme, onaylama, toplu
// onaylama, reddetme. Is mantigi storage/kesif.go'da; burasi SADECE
// HTTP govde cozme/yazma ve yetkilendirme.
package controlpanel

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/aydemirbrkay/coredns-lab/auth"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// handleKesifOnerileri, bekleyen tum kesif onerilerini doner.
func handleKesifOnerileri(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	oneriler, err := store.KesifOnerileri()
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if oneriler == nil {
		oneriler = []storage.KesifOnerisi{}
	}
	writeJSON(w, oneriler)
}

// handleKesifTara, Gecis A'yi (isim eslesmesi) manuel tetikler.
func handleKesifTara(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	yeni, err := store.KesifTaraIsimEslesmesi()
	if err != nil {
		writeStoreErr(w, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "kesif_tara", fmt.Sprintf("yeni=%d", yeni), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true, "yeni": yeni})
}

type kesifOnayGovde struct {
	KapsamModu string `json:"kapsam_modu"`
}

// handleKesifOnayla, TEK bir oneriyi onaylar.
func handleKesifOnayla(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("gecersiz oneri id: %q", r.PathValue("id")))
		return
	}
	var govde kesifOnayGovde
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}
	if govde.KapsamModu == "" {
		govde.KapsamModu = "fqdn"
	}

	u, _ := auth.KullaniciCtx(r.Context())
	if err := store.KesifOnayla(id, u.Ad, govde.KapsamModu); err != nil {
		if errors.Is(err, storage.ErrKesifOnerisiYok) {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	state.KurallariYenile()
	denetle(u.Ad, "kesif_onayla", strconv.FormatInt(id, 10), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true})
}

type kesifTopluOnayGovde struct {
	Idler      []int64 `json:"idler"`
	KapsamModu string  `json:"kapsam_modu"`
}

// handleKesifTopluOnayla, birden fazla oneriyi TEK trie yeniden kurma
// maliyetiyle onaylar.
func handleKesifTopluOnayla(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	var govde kesifTopluOnayGovde
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}
	if govde.KapsamModu == "" {
		govde.KapsamModu = "fqdn"
	}
	if len(govde.Idler) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("idler bos olamaz"))
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	if err := store.KesifTopluOnayla(govde.Idler, u.Ad, govde.KapsamModu); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	state.KurallariYenile()
	denetle(u.Ad, "kesif_toplu_onayla", fmt.Sprintf("%d oneri", len(govde.Idler)), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true})
}

// handleKesifReddet, bir oneriyi reddeder.
func handleKesifReddet(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("gecersiz oneri id: %q", r.PathValue("id")))
		return
	}

	if err := store.KesifReddet(id); err != nil {
		if errors.Is(err, storage.ErrKesifOnerisiYok) {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		writeStoreErr(w, err)
		return
	}
	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "kesif_reddet", strconv.FormatInt(id, 10), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true})
}
```

- [ ] **Step 2: `controlpanel/setup.go`'ya route'ları kaydet**

`controlpanel/setup.go` içinde `mux.Handle("GET
/api/kategori-presetleri", ...)` satırlarının bulunduğu bloğa (preset
route'larının hemen yanına) ekle — mevcut route'lar nasıl
`YoneticiGerekir` ile sarmalanıyorsa AYNI şekilde:

```go
	mux.Handle("GET /api/kesif/oneriler",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKesifOnerileri)))
	mux.Handle("POST /api/kesif/tara",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKesifTara)))
	mux.Handle("POST /api/kesif/{id}/onayla",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKesifOnayla)))
	mux.Handle("POST /api/kesif/toplu-onayla",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKesifTopluOnayla)))
	mux.Handle("POST /api/kesif/{id}/reddet",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKesifReddet)))
```

(`auth.YoneticiGerekir`'in tam adı/imzası mevcut komşu satırlardan
BİREBİR kopyalanmalı — dosyadaki gerçek sarmalayıcı ne ise onu kullan.)

- [ ] **Step 3: Uçtan uca testleri yaz**

`controlpanel/kesif_test.go` dosyasını, `controlpanel/preset_test.go`
ile AYNI test kurulum desenini (test sunucusu, admin oturumu açma)
kullanarak oluştur — o dosyadaki `girisYap`/sunucu kurulum
yardımcılarını (tam adları `controlpanel/preset_test.go`'yu okuyarak
teyit et) kullan:

```go
package controlpanel

import (
	"testing"

	"github.com/aydemirbrkay/coredns-lab/storage"
)

func TestHandleKesifOnerileriBosListeDoner(t *testing.T) {
	// NOT: bu test, controlpanel/preset_test.go'daki sunucu kurulum
	// desenini (readyStore ayarlama, admin oturumu, istek atma
	// yardimcilari) BIREBIR kullanmali -- o dosyayi once oku, ayni
	// yardimcilarla (isimlerini degistirmeden) bu testi yaz.
}
```

(Bu adım, uygulayanın önce `controlpanel/preset_test.go`'yu tam olarak
okuyup oradaki gerçek yardımcı fonksiyon adlarıyla — placeholder değil —
en az şu dört testi yazmasını gerektirir: boş liste dönüşü, tarama sonrası
oneri listelenmesi bir sahte OpenObserve ile, onayla/reddet'in doğru
HTTP kodu döndüğü, yönetici olmayan bir kullanıcının 403 aldığı.

**Beşinci test — ZORUNLU, bu görevin en önemli testi:** `POST
/api/kesif/toplu-onayla`'ya 2+ id gönderildiğinde
`internal/state.KuralYenileyiciAyarla(func() { sayac++ })` ile kaydedilen
sayacın TAM OLARAK 1 kez arttığını doğrula (`defer kaldir()` ile temizle).
Bu, Task 2'nin mimari düzeltmesiyle (storage state'i import edemiyor)
sorumluluğun bu handler'a taşındığı garantinin GERÇEK testi — bu test
olmadan "N onayda tek reload" iddiası doğrulanmamış kalır.)

- [ ] **Step 4: Derle ve mevcut testleri çalıştır**

Run: `go build ./... && go test ./controlpanel/...`
Expected: hatasız derleme, PASS

- [ ] **Step 5: Commit**

```bash
git add controlpanel/kesif.go controlpanel/kesif_test.go controlpanel/setup.go
git commit -m "controlpanel: kesif onerileri HTTP uclarini ekle"
```

---

### Task 7: `Sınıflandırma` tablosuna sayfalama (keşif önkoşulu)

**Files:**
- Modify: `storage/kategori.go` (`KategoriGirdileri`)
- Modify: `controlpanel/kategori.go` (ilgili handler)
- Modify: `controlpanel/web/app.js`
- Modify: `controlpanel/web/index.html`

**Interfaces:**
- Consumes: yok
- Produces: `func (s *Store) KategoriGirdileri(limit, offset int) (girdiler []KategoriGirdisi, toplam int, err error)`
  — **imza değişiyor**, tüm çağıranlar güncellenmeli (Task 2-5'te
  yazılan `s.KategoriGirdileri()` çağrıları da bu görevden SONRA
  güncellenmeli — bu yüzden bu task, Task 2-5'in HEMEN ARDINDAN
  yapılmalı, atlanmamalı).

- [ ] **Step 1: `KategoriGirdileri` imzasını değiştir**

`storage/kategori.go:135` içindeki fonksiyonu bul ve SQL sorgusuna
`LIMIT ? OFFSET ?` ekle, ayrıca toplam satır sayısını AYRI bir
`SELECT COUNT(*)` ile döndür. `limit <= 0` ise sınırsız (eski davranış,
geriye uyumluluk için `storage/kesif.go`'nun kendi çağrıları
`limit=0` geçerek TÜM girdileri istemeye devam edebilsin).

```go
func (s *Store) KategoriGirdileri(limit, offset int) (girdiler []KategoriGirdisi, toplam int, err error) {
	if s == nil || s.db == nil {
		return nil, 0, ErrVeritabaniYok
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM kategori_domain`).Scan(&toplam); err != nil {
		return nil, 0, fmt.Errorf("kategori girdi sayisi okunamadi: %w", err)
	}

	q := `SELECT domain, kategori, servis_id, kaynak, eklendi FROM kategori_domain ORDER BY domain`
	var rows *sql.Rows
	if limit > 0 {
		q += ` LIMIT ? OFFSET ?`
		rows, err = s.db.Query(q, limit, offset)
	} else {
		rows, err = s.db.Query(q)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("kategori girdileri okunamadi: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var g KategoriGirdisi
		var eklendi string
		if err := rows.Scan(&g.Domain, &g.Kategori, &g.ServisID, &g.Kaynak, &eklendi); err != nil {
			return nil, 0, fmt.Errorf("kategori girdisi cozulemedi: %w", err)
		}
		g.Eklendi, _ = time.Parse(tsLayout, eklendi)
		girdiler = append(girdiler, g)
	}
	return girdiler, toplam, rows.Err()
}
```

(Gerçek eski SQL sütun listesi/tarama sırası `storage/kategori.go`'daki
MEVCUT `KategoriGirdileri` gövdesinden BİREBİR alınmalı — yukarıdaki
sadece LIMIT/OFFSET/toplam eklentisini gösteriyor, sütun adları gerçek
dosyayla karşılaştırılıp düzeltilmeli.)

- [ ] **Step 2: TÜM çağıranları güncelle**

Şu dosyalarda `KategoriGirdileri()` çağrılarını bul
(`grep -rn "KategoriGirdileri()" --include=*.go .`) ve HER BİRİNİ
`KategoriGirdileri(0, 0)` (sınırsız, eski davranış) olarak güncelle —
Task 2-5'te storage/kesif.go içine yazılan çağrılar, `storage/onizleme.go`
içindeki çağrı, ve `controlpanel` içindeki mevcut handler DAHİL.

- [ ] **Step 3: Panel handler'ını sayfalama parametrelerini kabul
  edecek şekilde güncelle**

`controlpanel/kategori.go` içinde `KategoriGirdileri` çağıran handler'ı
bul, `?limit=100&offset=0` query parametrelerini okuyup geçirecek ve
yanıta `{"girdiler": [...], "toplam": N}` şeklinde dönecek hale getir.

- [ ] **Step 4: Frontend'i sonsuz kaydırmaya çevir**

`controlpanel/web/app.js` içinde "Sınıflandırma" tablosunu dolduran
fonksiyonu bul (muhtemelen `kat-girdiler` tbody'sini dolduran bir
fonksiyon), sayfa başına 100 satır çekecek, `controlpanel/web/index.html`
içindeki tablonun ALTINA bir sentinel `<tr>` (veya `<div>`) ekleyip
`IntersectionObserver` ile görününce bir sonraki sayfayı çekip
EKLEYECEK (üzerine yazmadan) şekilde güncelle.

- [ ] **Step 5: Derle ve testleri çalıştır**

Run: `go build ./... && go test ./...`
Expected: hatasız derleme, PASS

- [ ] **Step 6: Tarayıcıda manuel doğrula**

"Kategori ve servisler" sekmesinde "Sınıflandırma" tablosunu aç,
aşağı kaydırınca yeni satırların yüklendiğini doğrula.

- [ ] **Step 7: Commit**

```bash
git add storage/kategori.go controlpanel/kategori.go controlpanel/web/app.js controlpanel/web/index.html storage/onizleme.go storage/kesif.go
git commit -m "panel: siniflandirma tablosuna sonsuz kaydirma (limit/offset) ekle"
```

---

### Task 8: Panel — "Keşif önerileri" bölümü

**Files:**
- Modify: `controlpanel/web/index.html`
- Modify: `controlpanel/web/app.js`
- Modify: `controlpanel/web/style.css`

**Interfaces:**
- Consumes: Task 6'daki HTTP uçları.
- Produces: yok (bu, zincirin son halkası)

- [ ] **Step 1: HTML'e bölümü ekle**

`controlpanel/web/index.html` içindeki `tab-siniflandirma` main
elemanında, "Özelleştirilmiş kategori filtreleri" bölümü ile
"Sınıflandırma" bölümü ARASINA ekle:

```html
  <section class="panelbox">
    <div class="panelbox-head">
      <h2>Keşif önerileri</h2>
      <div class="head-araclar">
        <span class="kova" id="kesif-toplam"></span>
        <button id="kesif-toplu-onayla" class="ghost" disabled>Toplu onayla</button>
        <button id="kesif-tara" class="ghost">Şimdi tara</button>
      </div>
    </div>
    <div class="tablewrap">
      <table class="grid">
        <thead>
          <tr>
            <th></th>
            <th>Alan adı</th>
            <th>Servis</th>
            <th>Yöntem</th>
            <th class="num">Görülme</th>
            <th></th>
          </tr>
        </thead>
        <tbody id="kesif-listesi"></tbody>
      </table>
    </div>
  </section>
```

- [ ] **Step 2: `app.js`'e render + olay fonksiyonlarını ekle**

`controlpanel/web/app.js` içine, `preset` bölümünden HEMEN SONRA ekle:

```javascript
// ------------------------------------------------------------------ kesif

async function kesifOnerileriCiz() {
  const oneriler = await getir('/api/kesif/oneriler');
  $('kesif-toplam').textContent = oneriler.length ? `${oneriler.length} bekliyor` : '';

  $('kesif-listesi').innerHTML = oneriler.length
    ? oneriler.map((o) => `<tr>
        <td><input type="checkbox" class="kesif-sec" data-id="${esc(o.id)}"></td>
        <td>${o.paylasimli_cdn ? '⚠ ' : ''}${esc(o.domain)}</td>
        <td>${esc(o.servis_id)}</td>
        <td>${esc(o.yontem === 'zamansal_korelasyon' ? 'zamansal korelasyon' : 'isim eşleşmesi')}</td>
        <td class="num">${sayi(o.gorulme)}</td>
        <td>
          <button class="ghost kesif-onayla" data-id="${esc(o.id)}" data-cdn="${o.paylasimli_cdn ? '1' : '0'}">Onayla</button>
          <button class="ghost kesif-reddet" data-id="${esc(o.id)}">Reddet</button>
        </td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="6">Bekleyen öneri yok.</td></tr>';
}

async function kesifOnayla(id, cdnMi) {
  if (cdnMi && !confirm('Bu alan adı paylaşımlı bir CDN/kök alan adı altında. Onaylamaya devam edilsin mi?')) {
    return;
  }
  await yolla('POST', `/api/kesif/${id}/onayla`, { kapsam_modu: 'fqdn' });
  await kesifOnerileriCiz();
}

async function kesifReddet(id) {
  await yolla('POST', `/api/kesif/${id}/reddet`, {});
  await kesifOnerileriCiz();
}
```

- [ ] **Step 3: Olay dinleyicilerini bağla**

`controlpanel/web/app.js` içindeki filtre atama bölümünün YANINA
ekle:

```javascript
  // ---------------------------------------------------------------- kesif
  $('kesif-tara').addEventListener('click', async () => {
    const dugme = $('kesif-tara');
    dugme.disabled = true;
    try {
      await yolla('POST', '/api/kesif/tara', {});
      hata(null);
      await kesifOnerileriCiz();
    } catch (err) {
      hata(err.message);
    } finally {
      dugme.disabled = false;
    }
  });

  document.addEventListener('click', (e) => {
    const onayla = e.target.closest('.kesif-onayla');
    if (onayla) {
      kesifOnayla(onayla.dataset.id, onayla.dataset.cdn === '1').catch((err) => hata(err.message));
      return;
    }
    const reddet = e.target.closest('.kesif-reddet');
    if (reddet) {
      kesifReddet(reddet.dataset.id).catch((err) => hata(err.message));
    }
  });

  document.addEventListener('change', (e) => {
    if (!e.target.classList.contains('kesif-sec')) return;
    const secili = document.querySelectorAll('.kesif-sec:checked').length;
    $('kesif-toplu-onayla').disabled = secili === 0;
  });

  $('kesif-toplu-onayla').addEventListener('click', async () => {
    const idler = [...document.querySelectorAll('.kesif-sec:checked')].map((el) => Number(el.dataset.id));
    if (idler.length === 0) return;
    await yolla('POST', '/api/kesif/toplu-onayla', { idler, kapsam_modu: 'fqdn' });
    await kesifOnerileriCiz();
  });
```

- [ ] **Step 4: Sekme açılışına bağla**

"Kategori ve servisler" sekmesi açılınca çağrılan yükleme fonksiyonuna
(muhtemelen `yukleKategoriler` ya da eşdeğeri — `Promise.all([...])`
içinde `yuklePresetler()` ile aynı yerde, [app.js:1108](../../../controlpanel/web/app.js#L1108)
civarında) `kesifOnerileriCiz()` çağrısını ekle.

- [ ] **Step 5: Derle ve çalıştır**

Run: `go build ./... && go test ./...`
Expected: hatasız derleme, PASS

- [ ] **Step 6: Tarayıcıda uçtan uca doğrula**

1. "Şimdi tara" butonuna bas — bekleyen öneri varsa listelendiğini
   doğrula.
2. Bir öneriyi Onayla — "Sınıflandırma" tablosunda göründüğünü,
   `kesif-listesi`'nden kaybolduğunu doğrula.
3. ⚠ işaretli (varsa, ya da test verisiyle simüle ederek) bir öneriyi
   onaylarken ek onay isteminin çıktığını doğrula.
4. İki öneriyi işaretleyip "Toplu onayla" ile birlikte onayla.

- [ ] **Step 7: Commit**

```bash
git add controlpanel/web/index.html controlpanel/web/app.js controlpanel/web/style.css
git commit -m "panel: kesif onerileri bolumunu ekle (listele/tara/onayla/toplu-onayla/reddet)"
```

---

### Task 9: Platformlar tablosundan gereksiz Kategori sütununu kaldır

**Files:**
- Modify: `controlpanel/web/index.html`
- Modify: `controlpanel/web/app.js`

**Interfaces:**
- Consumes: yok
- Produces: yok

- [ ] **Step 1: HTML'den sütun başlığını kaldır**

`controlpanel/web/index.html` içinde "Platformlar" tablosunun
`<thead>`'inden `<th>Kategori</th>` satırını sil.

- [ ] **Step 2: `app.js`'teki satır şablonundan kategori hücresini
  kaldır**

`controlpanel/web/app.js` içinde Platformlar tablosunu dolduran
fonksiyonu bul (kategori dropdown'ına göre filtrelenen servis listesini
üreten fonksiyon) ve satır şablonundan `<td>${esc(katAd(...))}</td>`
kısmını sil, sadece `<td>${esc(s.ad)}</td>` kalsın.

- [ ] **Step 3: Derle ve tarayıcıda doğrula**

Run: `go build ./...`

Panelde "Kategori ve servisler" → "Platformlar" tablosunu aç, sadece
"Platform" sütununun kaldığını doğrula.

- [ ] **Step 4: Commit**

```bash
git add controlpanel/web/index.html controlpanel/web/app.js
git commit -m "panel: platformlar tablosundan gereksiz kategori sutununu kaldir"
```

---

### Task 10: Arka plan zamanlayıcı — Geçiş A saatlik, Geçiş B gece

**Files:**
- Modify: `controlpanel/setup.go`

**Interfaces:**
- Consumes: `Store.KesifTaraIsimEslesmesi()`, `Store.KesifTaraZamanselKorelasyon()`,
  `Store.KesifEskiOnerileriTemizle(30)`.
- Produces: `kesifZamanlayiciBaslat(store *storage.Store) (durdur func())`

Bu görev DNS yoluna DOKUNMUYOR — `controlpanel` süreci zaten ayrı bir
goroutine'de HTTP sunucusu çalıştırıyor, aynı yerden bir `time.Ticker`
başlatmak mevcut mimariye yabancı değil (`querylog/geoip.go`'daki
periyodik güncelleme deseniyle aynı sınıf).

- [ ] **Step 1: Zamanlayıcı fonksiyonunu yaz**

`controlpanel/setup.go`'ya ekle:

```go
// kesifZamanlayiciBaslat, Gecis A'yi saatlik, Gecis B'yi (ve eski oneri
// temizligini) her gece 03:00'te calistiran iki ayri goroutine baslatir.
// DNS yoluna hic dokunmuyor -- bu tamamen controlpanel surecinin arka
// plan isi (bkz. spec 4.2/4.3 "Tetikleme").
func kesifZamanlayiciBaslat(store *storage.Store) (durdur func()) {
	durdurCh := make(chan struct{})

	go func() {
		tikTak := time.NewTicker(time.Hour)
		defer tikTak.Stop()
		for {
			select {
			case <-tikTak.C:
				if _, err := store.KesifTaraIsimEslesmesi(); err != nil {
					log.Warningf("kesif gecis A basarisiz: %v", err)
				}
			case <-durdurCh:
				return
			}
		}
	}()

	go func() {
		for {
			simdi := time.Now()
			hedef := time.Date(simdi.Year(), simdi.Month(), simdi.Day(), 3, 0, 0, 0, simdi.Location())
			if !hedef.After(simdi) {
				hedef = hedef.Add(24 * time.Hour)
			}
			select {
			case <-time.After(time.Until(hedef)):
				if _, err := store.KesifTaraZamanselKorelasyon(); err != nil {
					log.Warningf("kesif gecis B basarisiz: %v", err)
				}
				if _, err := store.KesifEskiOnerileriTemizle(30); err != nil {
					log.Warningf("kesif eski oneri temizligi basarisiz: %v", err)
				}
			case <-durdurCh:
				return
			}
		}
	}()

	return func() { close(durdurCh) }
}
```

(`log` değişkeninin `controlpanel` paketinde zaten var olan
`clog.NewWithPlugin(...)` örneği olduğunu doğrula — yoksa
`controlpanel/setup.go`'nun tepesindeki mevcut logger değişkenini
kullan, yeni bir tane oluşturma.)

- [ ] **Step 2: Panel başlatma akışına bağla**

`controlpanel/setup.go` içinde panel HTTP sunucusunun başlatıldığı
noktayı bul (mevcut `readyStore()`'un ilk kez set edildiği ya da
sunucunun `go http.Serve(...)` ile başlatıldığı satırın hemen
CİVARINI) ve şunu ekle:

```go
	kesifDurdur := kesifZamanlayiciBaslat(store)
	_ = kesifDurdur // surec kapanisina kadar calisir; kapanista cagirmak
	                // istersen mevcut graceful-shutdown akisina ekle
```

(Eğer `controlpanel/setup.go`'da zaten bir graceful-shutdown/`defer`
mekanizması varsa, `kesifDurdur()`'u ORAYA ekle, yeni bir mekanizma
icat etme.)

- [ ] **Step 3: Derle**

Run: `go build ./...`
Expected: hatasız

- [ ] **Step 4: Manuel doğrula**

CoreDNS'i başlat, log çıktısında zamanlayıcı goroutine'lerinin panik
atmadan çalıştığını (bir sonraki saatlik tetiklemeyi beklemeden, kodu
kısa süreliğine `time.Hour` yerine `5*time.Second` yapıp test etmek,
sonra geri almak pratik bir doğrulama yoludur — kalıcı koda BU DEĞİŞİKLİK
GİRMEMELİ, sadece yerel doğrulama için).

- [ ] **Step 5: Commit**

```bash
git add controlpanel/setup.go
git commit -m "controlpanel: kesif gecis A/B icin arka plan zamanlayici ekle"
```

---

## Self-Review Notu (plan yazarı için)

- **Spec kapsaması:** 4.1(şema)→T1, 4.2(Geçiş A)→T3, 4.3(Geçiş B)→T4,
  4.5(CDN)→T5, 4.6(onay/toplu/temizlik)→T2,T5,T6, 5.1(panel
  yerleşimi)→T8, 5.2(Platformlar/Sınıflandırma)→T7,T9. Tetikleme
  (4.2/4.3 sonu)→T10. Hepsi kapsandı.
- **Tip/isim tutarlılığı:** `KesifOnerisi`, `KesifOnayla`,
  `KesifTopluOnayla`, `KesifReddet`, `KesifTaraIsimEslesmesi`,
  `KesifTaraZamanselKorelasyon`, `KesifEskiOnerileriTemizle` isimleri
  T2-T10 boyunca aynı kullanıldı.
- **Bilinen risk:** Task 6'nın Step 3'ü (uçtan uca testler) ve Task 7'nin
  bazı adımları, uygulayanın MEVCUT komşu dosyaları (`preset_test.go`,
  `kategori.go`'nun gerçek `KategoriGirdileri` gövdesi) OKUYUP oradaki
  gerçek yardımcı/sütun adlarını kullanmasını gerektiriyor — bu,
  placeholder değil, kasıtlı bir "önce oku, sonra birebir uydur" adımı
  (dosyaların TAM içeriği bu plan yazılırken elde mevcut değildi).

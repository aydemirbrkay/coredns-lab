# Dilim 4 — Cihaz/Grup Bazlı Kişiselleştirilmiş Filtreler Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Yoneticinin cihaz gruplarina (misafir/admin/calisan) veya tek bir
cihaza, kategori bazinda adlandirilmis/yeniden kullanilabilir filtre
presetleri atayabilmesini saglamak; Kurallar+Kategoriler panel sekmelerini
tek bir "DNS sorgu kurallari" sayfasinda birlestirmek.

**Architecture:** 4 yeni SQLite tablosu (`cihaz_gruplari`,
`kategori_presetleri`, `kategori_preset_girdileri`, `preset_atamalari`) —
mevcut `politika_kurallari` DEGISMIYOR. Preset atamalari, `politika_kurallari`
uzerine MATERYALIZE edilir (preset degistiginde yeniden yazilir); dnsfilter
hâlâ TEK kaynagi (`politika_kurallari`) okuyor, ikinci bir eslesme yolu
eklenmiyor. dnsfilter'in `FiltreDurumu`'su kapsam-anahtarli hale gelip
cihaz > grup > global oncelik sirasini uyguluyor.

**Tech Stack:** Go 1.26, `database/sql` + SQLite (`modernc.org/sqlite`),
CoreDNS plugin API (`github.com/coredns/coredns`), gomulu HTML/CSS/vanilla
JS panel (derleme adimi yok).

**Spec:** [`docs/superpowers/specs/2026-08-24-dilim4-kisisel-filtreler-design.md`](../specs/2026-08-24-dilim4-kisisel-filtreler-design.md)

## Global Constraints

- `storage` paketinde goc mekanizmasi YOK: mevcut hicbir tabloya ALTER
  atilmaz, yalnizca yeni `CREATE TABLE IF NOT EXISTS` eklenir (spec §2).
- Yeni Go kodu ASCII-only olmali (`LC_ALL=C grep -rn '[^	 -~]' --include='*.go' .` temiz cikmali) — Turkce karakter yalniz `controlpanel/web/*.html` ve `*.js` icinde.
- Grup degerleri sabit uc tur: `misafir`, `admin`, `calisan` (ASCII, `ç` yok).
- `aksiyon` degerleri her yerde ayni dort deger: `allow`, `watch`, `block`, `deny`.
- Her yazma ucu `denetle(kullanici, eylem, detay, ip)` cagirmali (controlpanel/api.go:290).
- Kural kumesini degistiren her islem `state.KurallariYenile()` cagirmali, yoksa dnsfilter degisikligi hic gormez.
- DNS sicak yolunda (`dnsfilter.ServeDNS`, `dnsfilter.cozumle`) veritabani sorgusu, kilit ya da ag cagrisi YASAK — yalnizca bellekteki `FiltreDurumu` okunur.
- Test harness: `storage` paketinde `newTestStore(t)` (storage/store_test.go:13), `dnsfilter` paketinde `durumla`/`kurallarla` (dnsfilter/kategori_test.go, dnsfilter/filter_test.go:40).

---

## Task 1: Şema — 4 yeni tablo

**Files:**
- Modify: `storage/schema.sql`
- Test: `storage/store_test.go`

**Interfaces:**
- Produces: `cihaz_gruplari`, `kategori_presetleri`, `kategori_preset_girdileri`, `preset_atamalari` tablolari — Task 2-4 bunlari kullanir.

- [ ] **Step 1: Şemaya 4 tabloyu ekle**

`storage/schema.sql` dosyasinin SONUNA ekle (mevcut hicbir satiri degistirme):

```sql

-- Dilim 4: cihaz gruplari, kategori presetleri, preset atamalari.
--
-- Uc sabit grup: misafir/admin/calisan. "admin" panelin var olan
-- "yonetici" ROLUNDEN farkli bir kavram (biri panele giris, digeri bu
-- cihazin hangi guven katmaninda oldugu) -- kasitli isim benzerligi,
-- karistirilmasi arayuz tarafinda cozuluyor.
CREATE TABLE IF NOT EXISTS cihaz_gruplari (
    client_ip TEXT PRIMARY KEY,
    grup      TEXT NOT NULL CHECK(grup IN ('misafir','admin','calisan')),
    updated   DATETIME NOT NULL
);

-- Adlandirilmis, yeniden kullanilabilir kategori preseti. "varsayilan_aksiyon"
-- preset icinde ayrica belirtilmeyen platformlara uygulanir; "watch" (izle)
-- fiilen "engelleme yok, yalniz logla" ile ayni sey oldugu icin varsayilan
-- deger o. olusturan/olusturuldu YOK: provenance zaten denetim kaydinda.
CREATE TABLE IF NOT EXISTS kategori_presetleri (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    isim               TEXT NOT NULL,
    taban_kategori     TEXT NOT NULL,
    varsayilan_aksiyon TEXT NOT NULL DEFAULT 'watch'
                       CHECK(varsayilan_aksiyon IN ('allow','watch','block','deny'))
);

-- Preset icindeki platform bazli istisnalar ("AliExpress: engelle").
CREATE TABLE IF NOT EXISTS kategori_preset_girdileri (
    preset_id INTEGER NOT NULL REFERENCES kategori_presetleri(id),
    servis_id TEXT NOT NULL,
    aksiyon   TEXT NOT NULL CHECK(aksiyon IN ('allow','watch','block','deny')),
    PRIMARY KEY (preset_id, servis_id)
);

-- Bu kapsam (cihaz/grup) + bu kategori icin hangi preset aktif.
CREATE TABLE IF NOT EXISTS preset_atamalari (
    kapsam_tipi TEXT NOT NULL CHECK(kapsam_tipi IN ('cihaz','grup')),
    kapsam      TEXT NOT NULL,
    kategori    TEXT NOT NULL,
    preset_id   INTEGER NOT NULL REFERENCES kategori_presetleri(id),
    atandi      DATETIME NOT NULL,
    PRIMARY KEY (kapsam_tipi, kapsam, kategori)
);
```

- [ ] **Step 2: Yeni tablolarin acilista olustugunu dogrulayan test yaz**

`storage/store_test.go` sonuna ekle:

```go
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
```

- [ ] **Step 3: Testi çalıştır, geç olduğunu doğrula**

Run: `go test ./storage/ -run TestOpenCreatesDilim4Tables -v`
Expected: PASS (4 alt kontrol de gecmeli)

- [ ] **Step 4: Commit**

```bash
git add storage/schema.sql storage/store_test.go
git commit -m "storage: Dilim 4 semasi -- cihaz gruplari, kategori presetleri, atamalar"
```

---

## Task 2: `storage/cihazgrup.go` — cihaz→grup CRUD

**Files:**
- Create: `storage/cihazgrup.go`
- Test: `storage/cihazgrup_test.go`

**Interfaces:**
- Consumes: `Store.db *sql.DB` (mevcut alan), `ErrVeritabaniYok` (storage/politika.go:163)
- Produces: `func (s *Store) CihazGruplari() (map[string]string, error)`, `func (s *Store) CihazGrubuYaz(clientIP, grup string) error` — Task 5 (dnsfilter loader) ve Task 7 (controlpanel handler) bunlari cagirir.

- [ ] **Step 1: Başarısız testleri yaz (RED)**

`storage/cihazgrup_test.go`:

```go
package storage

import "testing"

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
```

- [ ] **Step 2: Testleri çalıştır, derleme hatasıyla FAIL ettiğini doğrula**

Run: `go test ./storage/ -run TestCihazGrubu -v`
Expected: FAIL — `undefined: (*Store).CihazGrubuYaz` (henuz yazilmadi)

- [ ] **Step 3: `storage/cihazgrup.go`'yu yaz**

```go
// Cihaz gruplari: Kullanicilar sekmesinden yonetilen, cihazi (IP) sabit
// bir gruba (misafir/admin/calisan) atayan durum verisi.
//
// device_names ile BIREBIR ayni kalip (storage/store.go:cihazAdlari):
// tek satir = tek cihaz, bos deger = kaydi sil.
package storage

import (
	"fmt"
	"strings"
	"time"
)

var gecerliGruplar = map[string]bool{
	"misafir": true, "admin": true, "calisan": true,
}

// CihazGruplari, client_ip -> grup haritasini doner.
func (s *Store) CihazGruplari() (map[string]string, error) {
	if s == nil || s.db == nil {
		return nil, ErrVeritabaniYok
	}
	rows, err := s.db.Query("SELECT client_ip, grup FROM cihaz_gruplari")
	if err != nil {
		return nil, fmt.Errorf("cihaz gruplari okunamadi: %w", err)
	}
	defer rows.Close()

	out := map[string]string{}
	for rows.Next() {
		var ip, grup string
		if err := rows.Scan(&ip, &grup); err != nil {
			return nil, fmt.Errorf("cihaz grubu cozulemedi: %w", err)
		}
		out[ip] = grup
	}
	return out, rows.Err()
}

// CihazGrubuYaz, bir cihazi bir gruba atar. Bos grup, atamayi kaldirir --
// "ismi kaldir" ayri bir uc gerektirmesin diye device_names'teki
// SetDeviceName ile ayni sozlesme.
func (s *Store) CihazGrubuYaz(clientIP, grup string) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}
	clientIP = strings.TrimSpace(clientIP)
	if clientIP == "" {
		return fmt.Errorf("cihaz IP'si bos olamaz")
	}

	if grup == "" {
		if _, err := s.db.Exec("DELETE FROM cihaz_gruplari WHERE client_ip = ?", clientIP); err != nil {
			return fmt.Errorf("cihaz grubu silinemedi: %w", err)
		}
		return nil
	}

	if !gecerliGruplar[grup] {
		return fmt.Errorf("gecersiz grup: %q (misafir, admin ya da calisan olmali)", grup)
	}

	_, err := s.db.Exec(`
		INSERT INTO cihaz_gruplari (client_ip, grup, updated) VALUES (?,?,?)
		ON CONFLICT(client_ip) DO UPDATE SET grup = excluded.grup, updated = excluded.updated`,
		clientIP, grup, time.Now())
	if err != nil {
		return fmt.Errorf("cihaz grubu yazilamadi: %w", err)
	}
	return nil
}
```

- [ ] **Step 4: Testleri çalıştır, geçtiğini doğrula (GREEN)**

Run: `go test ./storage/ -run TestCihazGrubu -v`
Expected: PASS (6/6)

- [ ] **Step 5: `go vet` ve `gofmt` temiz olduğunu doğrula**

Run: `gofmt -l storage/cihazgrup.go storage/cihazgrup_test.go && go vet ./storage/...`
Expected: bos cikti (gofmt), hata yok (vet)

- [ ] **Step 6: Commit**

```bash
git add storage/cihazgrup.go storage/cihazgrup_test.go
git commit -m "storage: cihaz->grup atamasi (Kullanicilar sekmesi icin)"
```

---

## Task 3: `storage/preset.go` — kategori preset CRUD

**Files:**
- Create: `storage/preset.go`
- Test: `storage/preset_test.go`

**Interfaces:**
- Consumes: `Servisler() ([]Servis, error)` (storage/kategori.go:243), `gecerliAksiyonlar` (storage/politika.go:30)
- Produces: `type Preset struct{ID int64; Isim, TabanKategori, VarsayilanAksiyon string; Girdiler []PresetGirdi}`, `type PresetGirdi struct{ServisID, Aksiyon string}`, `func (s *Store) Presetler() ([]Preset, error)`, `func (s *Store) PresetOlustur(p Preset) (int64, error)`, `func (s *Store) PresetGuncelle(id int64, p Preset, olusturan string) error`, `func (s *Store) PresetSil(id int64) error`, `ErrPresetYok`, `ErrPresetKullanimda` — Task 4 (atama/materyalizasyon) ve Task 8 (controlpanel) bunlari kullanir.

- [ ] **Step 1: Başarısız testleri yaz (RED)**

`storage/preset_test.go`:

```go
package storage

import (
	"errors"
	"testing"
)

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

// Kullanimdaki preset silinmeye calisilirsa reddedilmeli -- Task 4'te
// AtamaYap eklendikten sonra bu test gecerli hale gelir, simdiden
// TestPresetSilKullanimdaysaReddedilir olarak Task 4'e tasinacak.
```

- [ ] **Step 2: Testleri çalıştır, derleme hatasıyla FAIL ettiğini doğrula**

Run: `go test ./storage/ -run TestPreset -v`
Expected: FAIL — `undefined: Preset`

- [ ] **Step 3: `storage/preset.go`'yu yaz**

```go
// Kategori presetleri: adlandirilmis, yeniden kullanilabilir filtre
// profilleri. Bir preset bir TABAN KATEGORIYE baglidir; icinde platform
// bazli istisnalar (kategori_preset_girdileri) ve kalan platformlar icin
// bir varsayilan aksiyon tasir.
//
// Bu paket dosyasi yalniz preset TANIMINI yonetir (CRUD). Preset'in bir
// cihaza/gruba ATANMASI ve politika_kurallari'na MATERYALIZE edilmesi
// atama.go'da (bkz. AtamaYap/AtamaKaldir).
package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Preset, adlandirilmis bir kategori filtre profili.
type Preset struct {
	ID                int64         `json:"id"`
	Isim              string        `json:"isim"`
	TabanKategori     string        `json:"taban_kategori"`
	VarsayilanAksiyon string        `json:"varsayilan_aksiyon"`
	Girdiler          []PresetGirdi `json:"girdiler"`
}

// PresetGirdi, preset icindeki tek bir platform istisnasi.
type PresetGirdi struct {
	ServisID string `json:"servis_id"`
	Aksiyon  string `json:"aksiyon"`
}

// ErrPresetYok, var olmayan bir preset id'siyle islem yapilmaya
// calisildiginda doner.
var ErrPresetYok = errors.New("preset bulunamadi")

// ErrPresetKullanimda, kullanimdaki (preset_atamalari'nda referansi olan)
// bir preset silinmeye calisildiginda doner.
var ErrPresetKullanimda = errors.New("preset en az bir atamada kullaniliyor")

// presetiDogrula, varsayilanlari uygular ve girdiyi denetler. kuraliDogrula
// (politika.go) ile ayni desen: hata mesaji ANLASILIR olsun diye CHECK
// kisitindan once burada dogrulaniyor.
func presetiDogrula(p Preset) (Preset, error) {
	p.Isim = strings.TrimSpace(p.Isim)
	if p.Isim == "" {
		return p, errors.New("preset ismi bos olamaz")
	}
	p.TabanKategori = strings.TrimSpace(p.TabanKategori)
	if p.TabanKategori == "" {
		return p, errors.New("taban kategori bos olamaz")
	}
	if p.VarsayilanAksiyon == "" {
		p.VarsayilanAksiyon = "watch"
	}
	if !gecerliAksiyonlar[p.VarsayilanAksiyon] {
		return p, fmt.Errorf("gecersiz varsayilan aksiyon: %q", p.VarsayilanAksiyon)
	}
	for i, g := range p.Girdiler {
		if strings.TrimSpace(g.ServisID) == "" {
			return p, fmt.Errorf("girdi %d: servis id bos olamaz", i)
		}
		if !gecerliAksiyonlar[g.Aksiyon] {
			return p, fmt.Errorf("girdi %d: gecersiz aksiyon %q", i, g.Aksiyon)
		}
	}
	return p, nil
}

// Presetler, tum presetleri girdileriyle birlikte doner.
func (s *Store) Presetler() ([]Preset, error) {
	if s == nil || s.db == nil {
		return nil, ErrVeritabaniYok
	}

	satirlar, err := s.db.Query(`
		SELECT id, isim, taban_kategori, varsayilan_aksiyon
		FROM kategori_presetleri ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("presetler okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []Preset
	for satirlar.Next() {
		var p Preset
		if err := satirlar.Scan(&p.ID, &p.Isim, &p.TabanKategori, &p.VarsayilanAksiyon); err != nil {
			return nil, fmt.Errorf("preset cozulemedi: %w", err)
		}
		out = append(out, p)
	}
	if err := satirlar.Err(); err != nil {
		return nil, err
	}

	for i := range out {
		girdiler, err := s.presetGirdileri(out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Girdiler = girdiler
	}
	return out, nil
}

func (s *Store) presetGirdileri(presetID int64) ([]PresetGirdi, error) {
	satirlar, err := s.db.Query(
		"SELECT servis_id, aksiyon FROM kategori_preset_girdileri WHERE preset_id = ?", presetID)
	if err != nil {
		return nil, fmt.Errorf("preset girdileri okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []PresetGirdi
	for satirlar.Next() {
		var g PresetGirdi
		if err := satirlar.Scan(&g.ServisID, &g.Aksiyon); err != nil {
			return nil, fmt.Errorf("preset girdisi cozulemedi: %w", err)
		}
		out = append(out, g)
	}
	return out, satirlar.Err()
}

// PresetOlustur, yeni bir preset yazar (preset + girdileri tek islemde).
func (s *Store) PresetOlustur(p Preset) (int64, error) {
	if s == nil || s.db == nil {
		return 0, ErrVeritabaniYok
	}
	p, err := presetiDogrula(p)
	if err != nil {
		return 0, err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("islem baslatilamadi: %w", err)
	}
	defer tx.Rollback()

	sonuc, err := tx.Exec(`
		INSERT INTO kategori_presetleri (isim, taban_kategori, varsayilan_aksiyon)
		VALUES (?,?,?)`, p.Isim, p.TabanKategori, p.VarsayilanAksiyon)
	if err != nil {
		return 0, fmt.Errorf("preset yazilamadi: %w", err)
	}
	id, err := sonuc.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("preset id alinamadi: %w", err)
	}

	if err := girdileriYaz(tx, id, p.Girdiler); err != nil {
		return 0, err
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("islem tamamlanamadi: %w", err)
	}
	return id, nil
}

func girdileriYaz(tx *sql.Tx, presetID int64, girdiler []PresetGirdi) error {
	for _, g := range girdiler {
		if _, err := tx.Exec(`
			INSERT INTO kategori_preset_girdileri (preset_id, servis_id, aksiyon)
			VALUES (?,?,?)`, presetID, g.ServisID, g.Aksiyon); err != nil {
			return fmt.Errorf("preset girdisi yazilamadi: %w", err)
		}
	}
	return nil
}

// PresetGuncelle, var olan bir preseti gunceller: alanlari VE girdi
// listesini tumuyle degistirir (eski girdiler silinip yenileri yazilir --
// tekil girdi PATCH'i yok, panelin "New" diyalogu her seferinde tam
// listeyi gonderiyor). olusturan, cagiran controlpanel katmanindan gelen
// islemi yapan yonetici adi -- materyalizasyonda politika_kurallari.olusturan
// icin kullanilacak (Task 4).
func (s *Store) PresetGuncelle(id int64, p Preset, olusturan string) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}
	p, err := presetiDogrula(p)
	if err != nil {
		return err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("islem baslatilamadi: %w", err)
	}
	defer tx.Rollback()

	sonuc, err := tx.Exec(`
		UPDATE kategori_presetleri
		SET isim = ?, taban_kategori = ?, varsayilan_aksiyon = ?
		WHERE id = ?`, p.Isim, p.TabanKategori, p.VarsayilanAksiyon, id)
	if err != nil {
		return fmt.Errorf("preset guncellenemedi: %w", err)
	}
	n, err := sonuc.RowsAffected()
	if err != nil {
		return fmt.Errorf("preset guncellenemedi: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: id=%d", ErrPresetYok, id)
	}

	if _, err := tx.Exec("DELETE FROM kategori_preset_girdileri WHERE preset_id = ?", id); err != nil {
		return fmt.Errorf("eski preset girdileri silinemedi: %w", err)
	}
	if err := girdileriYaz(tx, id, p.Girdiler); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("islem tamamlanamadi: %w", err)
	}
	return nil
}

// PresetSil, kullanimda OLMAYAN bir preseti siler. Kullanimdaysa
// ErrPresetKullanimda doner -- projenin genel egilimi sessiz cascade
// yerine acik hata (bkz. ErrKuralYok/ErrKategoriYok deseni).
func (s *Store) PresetSil(id int64) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}

	var kullanim int
	if err := s.db.QueryRow(
		"SELECT COUNT(*) FROM preset_atamalari WHERE preset_id = ?", id,
	).Scan(&kullanim); err != nil {
		return fmt.Errorf("kullanim sayisi okunamadi: %w", err)
	}
	if kullanim > 0 {
		return fmt.Errorf("%w: %d atama", ErrPresetKullanimda, kullanim)
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("islem baslatilamadi: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.Exec("DELETE FROM kategori_preset_girdileri WHERE preset_id = ?", id); err != nil {
		return fmt.Errorf("preset girdileri silinemedi: %w", err)
	}
	sonuc, err := tx.Exec("DELETE FROM kategori_presetleri WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("preset silinemedi: %w", err)
	}
	n, err := sonuc.RowsAffected()
	if err != nil {
		return fmt.Errorf("preset silinemedi: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: id=%d", ErrPresetYok, id)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("islem tamamlanamadi: %w", err)
	}
	return nil
}
```

- [ ] **Step 4: Testleri çalıştır, geçtiğini doğrula (GREEN)**

Run: `go test ./storage/ -run TestPreset -v`
Expected: PASS (9/9)

- [ ] **Step 5: `go vet` ve `gofmt` temiz olduğunu doğrula**

Run: `gofmt -l storage/preset.go storage/preset_test.go && go vet ./storage/...`
Expected: bos cikti, hata yok

- [ ] **Step 6: Commit**

```bash
git add storage/preset.go storage/preset_test.go
git commit -m "storage: kategori preseti CRUD (olustur/guncelle/sil/listele)"
```

---

## Task 4: `storage/preset.go` — atama + materyalizasyon

**Files:**
- Modify: `storage/preset.go`
- Test: `storage/preset_test.go`

**Interfaces:**
- Consumes: `Preset`, `PresetGirdi` (Task 3), `Servisler() ([]Servis, error)` (storage/kategori.go:243), `kuralSurumu` (storage/politika.go:62, ayni surum sayacini kullaniyoruz — atama da kural kumesini degistiriyor)
- Produces: `type PresetAtama struct{KapsamTipi, Kapsam, Kategori string; PresetID int64}`, `func (s *Store) PresetAtamalari(kapsamTipi, kapsam string) ([]PresetAtama, error)`, `func (s *Store) AtamaYap(a PresetAtama, olusturan string) error`, `func (s *Store) AtamaKaldir(kapsamTipi, kapsam, kategori string) error` — Task 9 (controlpanel filtre-atama handler) bunlari kullanir.

- [ ] **Step 1: Başarısız testleri yaz (RED)**

`storage/preset_test.go` sonuna ekle:

```go
func TestAtamaYapPolitikaKurallariniMateryalizeEder(t *testing.T) {
	s := newTestStore(t)
	if err := s.KategorileriTohumla2Test(); err != nil {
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
	s.KategorileriTohumla2Test()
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
	s.KategorileriTohumla2Test()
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
	s.KategorileriTohumla2Test()
	id, _ := s.PresetOlustur(Preset{Isim: "Test", TabanKategori: "e_ticaret"})
	s.AtamaYap(PresetAtama{KapsamTipi: "grup", Kapsam: "misafir", Kategori: "e_ticaret", PresetID: id}, "berkay")

	err := s.PresetSil(id)
	if !errors.Is(err, ErrPresetKullanimda) {
		t.Errorf("hata = %v, ErrPresetKullanimda bekleniyordu", err)
	}
}

func TestAtamaYapKategoriUyusmazsaReddedilir(t *testing.T) {
	s := newTestStore(t)
	s.KategorileriTohumla2Test()
	id, _ := s.PresetOlustur(Preset{Isim: "Test", TabanKategori: "e_ticaret"})

	err := s.AtamaYap(PresetAtama{
		KapsamTipi: "grup", Kapsam: "misafir", Kategori: "haber", PresetID: id,
	}, "berkay")
	if err == nil {
		t.Error("kategori/preset uyusmazligi kabul edildi")
	}
}
```

Yukaridaki testlerde `s.KategorileriTohumla2Test()` cagrilarini
`s.KategorileriTohumla()` ile DEGISTIR (gercek fonksiyon adi budur, taslakta
yer tutucu olarak yanlis yazildi). Dogrulandi: `storage/kategoriler.json:76,82`
`amazon` ve `aliexpress`'i `kategori: "e_ticaret"` ile iceriyor,
`KategorileriTohumla()` (storage/tohum.go) bu gomulu JSON'u okuyup
`servisler` tablosuna yazar -- testlerdeki servis id'leri degistirilmeden
kullanilabilir.

- [ ] **Step 2: Testleri çalıştır, derleme hatasıyla FAIL ettiğini doğrula**

Run: `go test ./storage/ -run "TestAtama|TestPresetGuncelleTumAtamalari|TestPresetSilKullanimdaysa" -v`
Expected: FAIL — `undefined: PresetAtama`

- [ ] **Step 3: `storage/preset.go`'ya atama + materyalizasyon ekle**

Dosyanin sonuna ekle:

```go
// PresetAtama, bir kapsamin (cihaz/grup) bir kategori icin hangi
// preset'i kullandigini belirtir.
type PresetAtama struct {
	KapsamTipi string `json:"kapsam_tipi"`
	Kapsam     string `json:"kapsam"`
	Kategori   string `json:"kategori"`
	PresetID   int64  `json:"preset_id"`
}

var gecerliAtamaKapsamTipleri = map[string]bool{"cihaz": true, "grup": true}

// PresetAtamalari, bir kapsamin (bos ise HEPSININ) guncel atamalarini
// doner.
func (s *Store) PresetAtamalari(kapsamTipi, kapsam string) ([]PresetAtama, error) {
	if s == nil || s.db == nil {
		return nil, ErrVeritabaniYok
	}

	q := "SELECT kapsam_tipi, kapsam, kategori, preset_id FROM preset_atamalari"
	var args []any
	if kapsamTipi != "" || kapsam != "" {
		q += " WHERE kapsam_tipi = ? AND kapsam = ?"
		args = []any{kapsamTipi, kapsam}
	}

	satirlar, err := s.db.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("atamalar okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []PresetAtama
	for satirlar.Next() {
		var a PresetAtama
		if err := satirlar.Scan(&a.KapsamTipi, &a.Kapsam, &a.Kategori, &a.PresetID); err != nil {
			return nil, fmt.Errorf("atama cozulemedi: %w", err)
		}
		out = append(out, a)
	}
	return out, satirlar.Err()
}

// AtamaYap, bir presetin bir kapsama atanmasini kaydeder ve
// politika_kurallari uzerinde MATERYALIZE eder (dnsfilter'in okudugu tek
// kaynak budur -- bkz. paket basi yorum).
func (s *Store) AtamaYap(a PresetAtama, olusturan string) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}
	if !gecerliAtamaKapsamTipleri[a.KapsamTipi] {
		return fmt.Errorf("gecersiz kapsam tipi: %q (cihaz ya da grup olmali)", a.KapsamTipi)
	}
	if strings.TrimSpace(a.Kapsam) == "" {
		return errors.New("kapsam bos olamaz")
	}

	presetler, err := s.Presetler()
	if err != nil {
		return err
	}
	var p *Preset
	for i := range presetler {
		if presetler[i].ID == a.PresetID {
			p = &presetler[i]
			break
		}
	}
	if p == nil {
		return fmt.Errorf("%w: id=%d", ErrPresetYok, a.PresetID)
	}
	if a.Kategori != p.TabanKategori {
		return fmt.Errorf("kategori (%q) preset'in taban kategorisiyle (%q) uyusmuyor",
			a.Kategori, p.TabanKategori)
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("islem baslatilamadi: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`
		INSERT INTO preset_atamalari (kapsam_tipi, kapsam, kategori, preset_id, atandi)
		VALUES (?,?,?,?,?)
		ON CONFLICT(kapsam_tipi, kapsam, kategori) DO UPDATE SET
			preset_id = excluded.preset_id, atandi = excluded.atandi`,
		a.KapsamTipi, a.Kapsam, a.Kategori, a.PresetID, time.Now()); err != nil {
		return fmt.Errorf("atama yazilamadi: %w", err)
	}

	if err := s.materyalizeEt(tx, a.KapsamTipi, a.Kapsam, *p, olusturan); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("islem tamamlanamadi: %w", err)
	}
	kuralSurumu.Add(1)
	return nil
}

// AtamaKaldir, bir atamayi kaldirir ("varsayilan"a don): atama satiri VE
// materyalize edilmis politika_kurallari satirlari silinir, dnsfilter
// otomatik global kurala duser.
func (s *Store) AtamaKaldir(kapsamTipi, kapsam, kategori string) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("islem baslatilamadi: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`
		DELETE FROM preset_atamalari WHERE kapsam_tipi = ? AND kapsam = ? AND kategori = ?`,
		kapsamTipi, kapsam, kategori); err != nil {
		return fmt.Errorf("atama silinemedi: %w", err)
	}
	if err := s.temizleMateryalizasyon(tx, kapsamTipi, kapsam, kategori); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("islem tamamlanamadi: %w", err)
	}
	kuralSurumu.Add(1)
	return nil
}

// materyalizeEt, bir preset'i belirli bir (kapsam_tipi, kapsam) hedefine
// politika_kurallari uzerinde YENIDEN YAZAR: once temizler (bkz.
// temizleMateryalizasyon), sonra guncel preset'ten yazar.
//
// Neden servis satiri yalniz GIRDISI OLAN platformlar icin: dnsfilter
// servis > kategori oncelikli calisiyor, yani kategori satiri zaten
// "listelenmeyen tum platformlar" icin varsayilan_aksiyon'u kapsiyor.
func (s *Store) materyalizeEt(tx *sql.Tx, kapsamTipi, kapsam string, p Preset, olusturan string) error {
	if err := s.temizleMateryalizasyonTx(tx, kapsamTipi, kapsam, p.TabanKategori); err != nil {
		return err
	}

	now := time.Now()
	if _, err := tx.Exec(`
		INSERT INTO politika_kurallari
			(hedef_tipi, hedef, aksiyon, kapsam_tipi, kapsam, olusturuldu, olusturan)
		VALUES ('kategori', ?, ?, ?, ?, ?, ?)`,
		p.TabanKategori, p.VarsayilanAksiyon, kapsamTipi, kapsam, now, olusturan); err != nil {
		return fmt.Errorf("kategori kurali yazilamadi: %w", err)
	}
	for _, g := range p.Girdiler {
		if _, err := tx.Exec(`
			INSERT INTO politika_kurallari
				(hedef_tipi, hedef, aksiyon, kapsam_tipi, kapsam, olusturuldu, olusturan)
			VALUES ('servis', ?, ?, ?, ?, ?, ?)`,
			g.ServisID, g.Aksiyon, kapsamTipi, kapsam, now, olusturan); err != nil {
			return fmt.Errorf("servis kurali yazilamadi: %w", err)
		}
	}
	return nil
}

// temizleMateryalizasyon, disaridan (tx'siz) cagrilan kucuk sarmalayici --
// AtamaKaldir'in kendi tx'i icinde kullanir.
func (s *Store) temizleMateryalizasyon(tx *sql.Tx, kapsamTipi, kapsam, kategori string) error {
	return s.temizleMateryalizasyonTx(tx, kapsamTipi, kapsam, kategori)
}

// temizleMateryalizasyonTx, bir (kapsam_tipi, kapsam, kategori) icin daha
// once materyalize edilmis TUM politika_kurallari satirlarini siler:
// kategori satiri + o kategorideki TUM platformlarin servis satirlari
// (yalniz preset'in GUNCEL girdileri degil -- onceki bir duzenlemede
// kaldirilmis bir istisnanin izi kalmasin diye).
func (s *Store) temizleMateryalizasyonTx(tx *sql.Tx, kapsamTipi, kapsam, kategori string) error {
	if _, err := tx.Exec(`
		DELETE FROM politika_kurallari
		WHERE kapsam_tipi = ? AND kapsam = ? AND hedef_tipi = 'kategori' AND hedef = ?`,
		kapsamTipi, kapsam, kategori); err != nil {
		return fmt.Errorf("eski kategori kurali silinemedi: %w", err)
	}

	servisler, err := s.Servisler()
	if err != nil {
		return fmt.Errorf("servisler okunamadi: %w", err)
	}
	for _, sv := range servisler {
		if sv.Kategori != kategori {
			continue
		}
		if _, err := tx.Exec(`
			DELETE FROM politika_kurallari
			WHERE kapsam_tipi = ? AND kapsam = ? AND hedef_tipi = 'servis' AND hedef = ?`,
			kapsamTipi, kapsam, sv.ID); err != nil {
			return fmt.Errorf("eski servis kurali silinemedi: %w", err)
		}
	}
	return nil
}
```

`PresetGuncelle`'nin (Task 3) TUM atamalari yeniden materyalize etmesi
icin gövdesini güncelle — `tx.Commit()`'ten ONCE, `girdileriYaz`
cagrisindan sonra ekle:

```go
	atamalar, err := presetAtamalariTx(tx, id)
	if err != nil {
		return err
	}
	guncelPreset := p
	guncelPreset.ID = id
	for _, a := range atamalar {
		if err := s.materyalizeEt(tx, a.KapsamTipi, a.Kapsam, guncelPreset, olusturan); err != nil {
			return err
		}
	}
```

Ve bunun kullandigi kucuk yardimciyi ekle (ayni dosyada, `PresetGuncelle`'den once):

```go
// presetAtamalariTx, PresetGuncelle'nin kendi tx'i icinden bu preset'i
// kullanan atamalari okuyabilmesi icin (PresetAtamalari yeni bir baglanti
// acmiyor, ayni tx uzerinden calisiyor).
func presetAtamalariTx(tx *sql.Tx, presetID int64) ([]PresetAtama, error) {
	satirlar, err := tx.Query(
		"SELECT kapsam_tipi, kapsam, kategori FROM preset_atamalari WHERE preset_id = ?", presetID)
	if err != nil {
		return nil, fmt.Errorf("atamalar okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []PresetAtama
	for satirlar.Next() {
		var a PresetAtama
		a.PresetID = presetID
		if err := satirlar.Scan(&a.KapsamTipi, &a.Kapsam, &a.Kategori); err != nil {
			return nil, fmt.Errorf("atama cozulemedi: %w", err)
		}
		out = append(out, a)
	}
	return out, satirlar.Err()
}
```

`materyalizeEt`'in `kuralSurumu.Add(1)` cagirmadigina dikkat et --
`AtamaYap`/`AtamaKaldir` zaten tx COMMIT sonrasi bir kez artiriyor;
`PresetGuncelle` de kendi commit'inden sonra eklemeli:

`PresetGuncelle`'nin `tx.Commit()` satirindan hemen sonra ekle:
```go
	kuralSurumu.Add(1)
```

Testlerdeki `s.KategorileriTohumla2Test()` cagrilarini
`s.KategorileriTohumla()` ile degistir (bkz. Step 1 notu) ve
`aliexpress`/`amazon` servis id'lerinin `storage/tohum.go`'daki gomulu
listede gercekten var oldugunu `grep -n "aliexpress\|amazon" storage/tohum.go`
ile dogrula; yoksa testlerdeki id'leri gomulu listede var olan iki
e_ticaret platformuyla degistir.

- [ ] **Step 4: Testleri çalıştır, geçtiğini doğrula (GREEN)**

Run: `go test ./storage/ -v`
Expected: TUM storage paketi testleri PASS (yeni + eski, hicbiri kirilmamis)

- [ ] **Step 5: `-race` ile çalıştır**

Run: `go test ./storage/ -race -count=1`
Expected: PASS (tx kullanimi es zamanli erisimde de guvenli olmali)

- [ ] **Step 6: `go vet` ve `gofmt` temiz olduğunu doğrula**

Run: `gofmt -l storage/preset.go storage/preset_test.go && go vet ./storage/...`
Expected: bos cikti, hata yok

- [ ] **Step 7: Commit**

```bash
git add storage/preset.go storage/preset_test.go
git commit -m "storage: preset atama + politika_kurallari materyalizasyonu"
```

---

## Task 5: `dnsfilter` — kapsam-anahtarlı eşleşme

**Files:**
- Modify: `dnsfilter/filter.go`
- Modify: `dnsfilter/filter_test.go:151,199`
- Modify: `dnsfilter/kategori_test.go:12-32` (`durumla` yardımcısı)
- Test: `dnsfilter/filter_test.go` (yeni öncelik testleri)

**Interfaces:**
- Consumes: `storage.Kural{KapsamTipi, Kapsam}` (mevcut alanlar, storage/politika.go:48-49)
- Produces: `FiltreDurumu{Kurallar, ServisKurallari, KategoriKurallari map[string]...; CihazGruplari map[string]string}`, `const kapsamGlobal = "global"`, `func bosGlobalDurum() *FiltreDurumu` — Task 6 (dnsfilter/setup.go) bunlari kullanir.

- [ ] **Step 1: Öncelik matrisi için başarısız testler yaz (RED)**

`dnsfilter/filter_test.go` sonuna ekle:

```go
// Cihaz>grup>global oncelik matrisi. Her satir bagimsiz bir kombinasyon:
// hangi kapsamlarda kural var, hangisi kazanmali.
func TestCihazGrupGlobalOncelikMatrisi(t *testing.T) {
	kural := func(kapsamTipi, kapsam, aksiyon string) storage.Kural {
		return storage.Kural{
			HedefTipi: "domain", Hedef: "site.com", Aksiyon: aksiyon,
			KapsamTipi: kapsamTipi, Kapsam: kapsam,
		}
	}

	testler := []struct {
		ad            string
		kurallar      []storage.Kural
		cihazGruplari map[string]string
		clientIP      string
		beklenen      string // "" = kural yok, izin
	}{
		{
			ad:       "yalniz global -> global kazanir",
			kurallar: []storage.Kural{kural("global", "", "block")},
			clientIP: "10.0.0.5",
			beklenen: "block",
		},
		{
			ad: "cihaz + global -> cihaz kazanir",
			kurallar: []storage.Kural{
				kural("global", "", "block"),
				kural("cihaz", "10.0.0.5", "allow"),
			},
			clientIP: "10.0.0.5",
			beklenen: "allow",
		},
		{
			ad: "grup + global, cihazin grubu var -> grup kazanir",
			kurallar: []storage.Kural{
				kural("global", "", "allow"),
				kural("grup", "misafir", "block"),
			},
			cihazGruplari: map[string]string{"10.0.0.5": "misafir"},
			clientIP:      "10.0.0.5",
			beklenen:      "block",
		},
		{
			ad: "cihaz + grup + global -> cihaz kazanir",
			kurallar: []storage.Kural{
				kural("global", "", "block"),
				kural("grup", "misafir", "block"),
				kural("cihaz", "10.0.0.5", "allow"),
			},
			cihazGruplari: map[string]string{"10.0.0.5": "misafir"},
			clientIP:      "10.0.0.5",
			beklenen:      "allow",
		},
		{
			ad: "grup kurali var ama cihazin grubu yok -> global'e duser",
			kurallar: []storage.Kural{
				kural("global", "", "allow"),
				kural("grup", "misafir", "block"),
			},
			clientIP: "10.0.0.9", // cihazGruplari'nda yok
			beklenen: "allow",
		},
		{
			ad: "cihazin grubu var ama o grup icin kural yok -> global'e duser",
			kurallar: []storage.Kural{
				kural("global", "", "block"),
			},
			cihazGruplari: map[string]string{"10.0.0.5": "calisan"},
			clientIP:      "10.0.0.5",
			beklenen:      "block",
		},
	}

	for _, tt := range testler {
		t.Run(tt.ad, func(t *testing.T) {
			f, alt := kurallarlaCihaz(t, tt.kurallar, tt.cihazGruplari)
			_, k, _ := sorgulaIP(t, f, "site.com", tt.clientIP)
			_ = alt

			if tt.beklenen == "" {
				if k.Aksiyon != "allow" || k.KuralID != "" {
					t.Errorf("kural yok bekleniyordu, alindi: %+v", k)
				}
				return
			}
			gorunenAksiyon := k.Aksiyon
			if gorunenAksiyon == "" {
				gorunenAksiyon = "allow"
			}
			// watch aksiyon YAZMIYOR (bkz. ServeDNS): karar hala Watch
			// olarak gorunur, testte dogrudan k.Aksiyon karsilastirmasi
			// yeterli cunku hicbir test-case watch kullanmiyor.
			if gorunenAksiyon != tt.beklenen {
				t.Errorf("aksiyon = %q, %q bekleniyordu", gorunenAksiyon, tt.beklenen)
			}
		})
	}
}
```

`kurallarlaCihaz` ve `sorgulaIP` yardimcilarini `dnsfilter/kategori_test.go`'ya
ekle (mevcut `durumla`/`sorgulaTip` desenini izleyerek — Step 3'te
`durumla` guncellenecek, bu yardimcilar onu kullaniyor):

```go
// kurallarlaCihaz, durumla'nin cihaz gruplarini da ayarlayabilen surumu.
func kurallarlaCihaz(t *testing.T, kurallar []storage.Kural, cihazGruplari map[string]string) (*DNSFilter, *altHalka) {
	t.Helper()
	f, alt := durumla(t, kurallar, nil)
	d := f.suankiDurum()
	if cihazGruplari != nil {
		d.CihazGruplari = cihazGruplari
	}
	return f, alt
}

// sorgulaIP, belirli bir istemci IP'siyle sorgu gonderir (sorgulaTip'in
// IP belirtebilen surumu -- oncelik testleri hangi cihazdan geldigine
// bagli).
func sorgulaIP(t *testing.T, f *DNSFilter, ad, clientIP string) (*dns.Msg, *karar.Karar, int) {
	t.Helper()
	ctx, k := karar.Ekle(context.Background())
	r := new(dns.Msg)
	r.SetQuestion(dns.Fqdn(ad), dns.TypeA)
	y := &yakalayici{ResponseWriter: &test.ResponseWriter{RemoteIP: clientIP}}
	rcode, err := f.ServeDNS(ctx, y, r)
	if err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	return y.msg, k, rcode
}
```

`test.ResponseWriter{RemoteIP: clientIP}` dogrulandi: `github.com/coredns/coredns@v1.14.6/plugin/test/responsewriter.go`
icinde `ResponseWriter` struct'inin gercek bir `RemoteIP string` alani
var, `RemoteAddr()` bos degilse onu kullaniyor (varsayilan `10.240.0.1`).
Yukaridaki `sorgulaIP` taslagi ek degisiklik gerekmeden dogru.

- [ ] **Step 2: Testleri çalıştır, derleme hatasıyla FAIL ettiğini doğrula**

Run: `go test ./dnsfilter/ -run TestCihazGrupGlobalOncelikMatrisi -v`
Expected: FAIL (derleme hatasi: `d.CihazGruplari` tanimli degil)

- [ ] **Step 3: `dnsfilter/filter.go`'yu güncelle**

`FiltreDurumu` struct'ini (satir 86-91) degistir:

```go
// kapsamGlobal, dogrudan bir cihaz/gruba baglanmamis kurallarin anahtari.
const kapsamGlobal = "global"

// FiltreDurumu, DNS yolunda karar uretmek icin gereken her seyin
// degismez anlik goruntusu.
//
// Kurallar UC AYRI hedef tipine gore ayrilmis (domain/servis/kategori,
// ozgulluk sirasiyla) VE HER BIRI KAPSAMA GORE anahtarlanmis (Dilim 4):
// "global", "cihaz:<ip>", "grup:<ad>". Kapsam sirasi cozumle()'de: cihaza
// ozel kural varsa o kazanir, yoksa cihazin grubuna ait kural, yoksa
// global. Anahtar haritada yoksa o kapsamda hic kural yok demektir --
// domainmatch.Trie(nil) VE nil map okumasi guvenli, ekstra kontrol
// gerekmez.
type FiltreDurumu struct {
	Kurallar          map[string]*domainmatch.Trie[storage.Kural]
	Siniflandirmalar  *domainmatch.Trie[Siniflandirma]
	ServisKurallari   map[string]map[string]storage.Kural
	KategoriKurallari map[string]map[string]storage.Kural

	// CihazGruplari, client_ip -> grup. Cihazin grubu yoksa (haritada
	// yoksa) eslesme dogrudan global'e duser.
	CihazGruplari map[string]string
}

// bosGlobalDurum, yalnizca global kapsamda bos koleksiyonlarla baslayan
// bir FiltreDurumu kurar. Ilk acilis (setup.go) VE testler bunu kullanir.
func bosGlobalDurum() *FiltreDurumu {
	return &FiltreDurumu{
		Kurallar:          map[string]*domainmatch.Trie[storage.Kural]{kapsamGlobal: domainmatch.Yeni[storage.Kural]()},
		Siniflandirmalar:  domainmatch.Yeni[Siniflandirma](),
		ServisKurallari:   map[string]map[string]storage.Kural{kapsamGlobal: {}},
		KategoriKurallari: map[string]map[string]storage.Kural{kapsamGlobal: {}},
		CihazGruplari:     map[string]string{},
	}
}
```

`KuralSayisi` metodunu (satir 122-125) degistir:

```go
// KuralSayisi, o an yuklu GLOBAL kapsamdaki tekil alan adi kurali sayisi
// (log icin -- cihaz/grup kapsamli kurallar dahil degil).
func (f *DNSFilter) KuralSayisi() int {
	t := f.suankiDurum().Kurallar[kapsamGlobal]
	if t == nil {
		return 0
	}
	return t.Sayi()
}
```

`ServeDNS`'teki cozumle cagrisini (satir 137) degistir:

```go
	kural, varMi := d.cozumle(qname, sinif, st.IP())
```

`cozumle` metodunu (satir 190-205) degistir:

```go
// cozumle, bir sorgu icin gecerli kurali bulur.
//
// KAPSAM SIRASI (Dilim 4): cihaza ozel kural -> cihazin grubuna ait kural
// (cihazin grubu yoksa atlanir) -> global. HER KAPSAMIN KENDI ICINDE en
// ozgul kazanir:
//
//  1. tekil alan adi kurali  (instagram.com -> engelle)
//  2. servis kurali          (instagram    -> engelle)
//  3. kategori kurali        (sosyal_medya -> engelle)
//  4. kural yok              -> bir sonraki kapsama gec
func (d *FiltreDurumu) cozumle(qname string, sinif Siniflandirma, clientIP string) (storage.Kural, bool) {
	for _, kapsam := range d.kapsamSirasi(clientIP) {
		if k, ok := d.cozumleKapsamda(qname, sinif, kapsam); ok {
			return k, true
		}
	}
	return storage.Kural{}, false
}

// kapsamSirasi, bir istemci icin denenecek kapsam anahtarlarini EN
// OZGULDEN baslayarak doner: cihaz -> grup (varsa) -> global.
func (d *FiltreDurumu) kapsamSirasi(clientIP string) []string {
	sira := make([]string, 0, 3)
	if clientIP != "" {
		sira = append(sira, "cihaz:"+clientIP)
		if grup, ok := d.CihazGruplari[clientIP]; ok && grup != "" {
			sira = append(sira, "grup:"+grup)
		}
	}
	sira = append(sira, kapsamGlobal)
	return sira
}

func (d *FiltreDurumu) cozumleKapsamda(qname string, sinif Siniflandirma, kapsam string) (storage.Kural, bool) {
	if trie := d.Kurallar[kapsam]; trie != nil {
		if k, ok := trie.Bul(qname); ok {
			return k, true
		}
	}
	if sinif.ServisID != "" {
		if k, ok := d.ServisKurallari[kapsam][sinif.ServisID]; ok {
			return k, true
		}
	}
	if sinif.Kategori != "" {
		if k, ok := d.KategoriKurallari[kapsam][sinif.Kategori]; ok {
			return k, true
		}
	}
	return storage.Kural{}, false
}
```

- [ ] **Step 4: Mevcut testleri yeni şekle uyarla**

`dnsfilter/kategori_test.go`'daki `durumla` yardımcısını (satır 12-32) değiştir:

```go
// durumla, verilen kurallar ve siniflandirmalarla bir filtre kurar.
// Kurallar KENDI kapsam_tipi/kapsam alanlarina gore dogru haritaya
// dagitilir (Dilim 4) -- eskiden hepsi global sayilirdi, artik bosDurum
// ile ayni "kapsamGlobal" anahtarini kullaniyoruz.
func durumla(t *testing.T, kurallar []storage.Kural, siniflar map[string]Siniflandirma) (*DNSFilter, *altHalka) {
	t.Helper()

	d := bosGlobalDurum()
	for _, k := range kurallar {
		kapsam := kapsamGlobal
		if k.KapsamTipi != "" && k.KapsamTipi != "global" {
			kapsam = k.KapsamTipi + ":" + k.Kapsam
		}
		if d.Kurallar[kapsam] == nil {
			d.Kurallar[kapsam] = domainmatch.Yeni[storage.Kural]()
		}
		if d.ServisKurallari[kapsam] == nil {
			d.ServisKurallari[kapsam] = map[string]storage.Kural{}
		}
		if d.KategoriKurallari[kapsam] == nil {
			d.KategoriKurallari[kapsam] = map[string]storage.Kural{}
		}
		switch k.HedefTipi {
		case "servis":
			d.ServisKurallari[kapsam][k.Hedef] = k
		case "kategori":
			d.KategoriKurallari[kapsam][k.Hedef] = k
		default:
			d.Kurallar[kapsam].Ekle(k.Hedef, k)
		}
	}
	for alan, s := range siniflar {
		d.Siniflandirmalar.Ekle(alan, s)
	}

	alt := &altHalka{}
	f := &DNSFilter{Next: alt, UyariIP: net.ParseIP("192.168.1.10")}
	f.DurumuAyarla(d)
	return f, alt
}
```

`dnsfilter/filter_test.go:151` ve `:199`'daki dogrudan `FiltreDurumu{Kurallar: domainmatch.Yeni[storage.Kural]()}` kurulumlarini guncelle (bu iki test `kurallarla`'yi KASITLI kullanmiyor cunku UyariIP'yi FARKLI ayarliyorlar, o yuzden manuel kaliyor ama alan sekli degisti):

```go
	d := &FiltreDurumu{Kurallar: map[string]*domainmatch.Trie[storage.Kural]{
		kapsamGlobal: domainmatch.Yeni[storage.Kural](),
	}}
	d.Kurallar[kapsamGlobal].Ekle("instagram.com", storage.Kural{ID: 3, Hedef: "instagram.com", Aksiyon: "deny"})
```

(Ayni degisikligi ikinci konumda da uygula, `Aksiyon: "deny"` -> ayni satirdaki kural degismiyor, yalniz kurulum sekli.)

`dnsfilter/setup.go`'daki (Task 6'da tekrar dokunulacak ama derlemenin
kirilmamasi icin burada da guncellemen gerekebilir) `kurallariYukle`
fonksiyonundaki `d.Kurallar.Ekle`/`d.ServisKurallari[...]`/`d.KategoriKurallari[...]`
satirlari bu Task'ta DOKUNULMADAN kalsin -- Task 6 onlari ayrica ele
alacak, ama paket bu haliyle DERLENMEYECEK (setup.go hala eski alan
sekline gore yaziyor). Bu Task'in Step 5'inde `go build ./dnsfilter/...`
calistirinca setup.go'dan gelen derleme hatalarini GORMEN beklenir --
bunlar Task 6'da cozulecek, bu Task'i bitirmeden `go build ./...`
calistirma, yalniz `go test ./dnsfilter/ -run TestCihazGrup...` gibi
DAR bir desenle test et (Go, kullanilmayan paket hatalarini test
calistirirken de gosterir; eger `filter.go`+`filter_test.go`+`kategori_test.go`
DIsinda derleme hatasi cikarsa bu beklenen bir durumdur, Step 5'te
"expected" alaninda belirtildi).

- [ ] **Step 5: Testleri çalıştır**

Run: `go test ./dnsfilter/ -run "TestCihazGrupGlobalOncelikMatrisi|TestDeny|TestAllow" -v`
Expected: Eger `setup.go` henuz guncellenmediyse PAKET DERLENMEZ (setup.go
eski alan sekliyle yaziyor) — bu durumda bu adimi Task 6'nin Step 1-3'u
tamamlandiktan SONRA calistir. Iki task'i ayni oturumda arka arkaya
uygula; Task 5 GREEN olarak isaretlenmeden once Task 6'nin da bitmis
olmasi gerekiyor (paket butunlugu boyle).

- [ ] **Step 6: Commit (Task 6 ile birlikte)**

Bu adimi Task 6'nin commit'ine birak — ikisi ayni paketin derlenebilir
tek bir hali, ayri commit'lere bolmek ara adimi derlenmez birakir.

---

## Task 6: `dnsfilter/setup.go` — yükleyiciyi güncelle

**Files:**
- Modify: `dnsfilter/setup.go`
- Test: `dnsfilter/setup_test.go`

**Interfaces:**
- Consumes: `bosGlobalDurum()`, `kapsamGlobal`, `FiltreDurumu` (Task 5), `storage.Kural.KapsamTipi/Kapsam` (mevcut), `store.CihazGruplari()` (Task 2)
- Produces: `kurallariYukle` artik TUM kapsamlari yukluyor — dnsfilter paketi Task 5+6 birlikte TAM derlenir hale gelir.

- [ ] **Step 1: `dnsfilter/setup.go`'yu güncelle**

Ilk-acilis kurulumunu (satir 50-55) degistir:

```go
	// Bos bir kume ile basliyoruz: kurallar yuklenene kadar hicbir sey
	// engellenmez. Bu, "varsayilan izin" ilkesinin acilis anindaki
	// karsiligi -- veritabani gec acilirsa internet kesilmemeli.
	f.DurumuAyarla(bosGlobalDurum())
```

`kurallariYukle` fonksiyonunu (satir 132-190) degistir:

```go
// kurallariYukle, kurallari, siniflandirmalari VE cihaz gruplarini
// veritabanindan okuyup YENI bir anlik goruntu insa eder, sonra atomik
// olarak devreye alir.
//
// Hata durumunda MEVCUT kume dokunulmadan kalir: yarim ya da bos bir
// kume devreye almak, ya herkesi engellemek ya da tum engelleri kaldirmak
// olurdu.
func kurallariYukle(f *DNSFilter) {
	store := state.Store()
	if store == nil {
		log.Warning("kural veritabani hazir degil; kurallar yuklenmedi")
		return
	}

	kurallar, err := store.Kurallar()
	if err != nil {
		log.Errorf("kurallar okunamadi, mevcut kume kullanilmaya devam ediyor: %v", err)
		return
	}
	girdiler, err := store.KategoriGirdileri()
	if err != nil {
		log.Errorf("siniflandirmalar okunamadi, mevcut kume kullanilmaya devam ediyor: %v", err)
		return
	}
	cihazGruplari, err := store.CihazGruplari()
	if err != nil {
		log.Errorf("cihaz gruplari okunamadi, mevcut kume kullanilmaya devam ediyor: %v", err)
		return
	}

	d := bosGlobalDurum()
	d.CihazGruplari = cihazGruplari

	for _, g := range girdiler {
		d.Siniflandirmalar.Ekle(g.Domain, Siniflandirma{
			Kategori: g.Kategori,
			ServisID: g.ServisID,
		})
	}

	for _, k := range kurallar {
		kapsam := kapsamGlobal
		if k.KapsamTipi != "" && k.KapsamTipi != "global" {
			kapsam = k.KapsamTipi + ":" + k.Kapsam
		}
		if d.Kurallar[kapsam] == nil {
			d.Kurallar[kapsam] = domainmatch.Yeni[storage.Kural]()
		}
		if d.ServisKurallari[kapsam] == nil {
			d.ServisKurallari[kapsam] = map[string]storage.Kural{}
		}
		if d.KategoriKurallari[kapsam] == nil {
			d.KategoriKurallari[kapsam] = map[string]storage.Kural{}
		}
		switch k.HedefTipi {
		case "servis":
			d.ServisKurallari[kapsam][k.Hedef] = k
		case "kategori":
			d.KategoriKurallari[kapsam][k.Hedef] = k
		default:
			d.Kurallar[kapsam].Ekle(k.Hedef, k)
		}
	}

	f.DurumuAyarla(d)

	toplamAlanAdi, toplamServis, toplamKategori := 0, 0, 0
	for _, t := range d.Kurallar {
		toplamAlanAdi += t.Sayi()
	}
	for _, m := range d.ServisKurallari {
		toplamServis += len(m)
	}
	for _, m := range d.KategoriKurallari {
		toplamKategori += len(m)
	}
	log.Infof("kurallar yuklendi: %d alan adi, %d servis, %d kategori kurali (tum kapsamlar); "+
		"%d siniflandirma; %d cihaz grup uyeligi",
		toplamAlanAdi, toplamServis, toplamKategori, d.Siniflandirmalar.Sayi(), len(cihazGruplari))
}
```

(Eskiden "atlanan kural" logu vardi -- artik hicbir kural atlanmiyor, o
yuzden `atlanan` degiskeni ve ilgili log satiri tumuyle KALDIRILDI.)

- [ ] **Step 2: `dnsfilter` paketinin tamamının derlendiğini doğrula**

Run: `go build ./dnsfilter/...`
Expected: hata yok

- [ ] **Step 3: Tüm dnsfilter testlerini çalıştır (Task 5 + 6 birlikte)**

Run: `go test ./dnsfilter/ -v`
Expected: TUM testler PASS (mevcut + Task 5'te eklenen oncelik matrisi)

- [ ] **Step 4: `setup_test.go`'a `state.Store()` kurulumu ve cihaz grubu yükleme testi ekle**

ONEMLI: `dnsfilter/setup_test.go` bugun YALNIZCA `parse()` fonksiyonunu
test ediyor (Corefile ayrıştırma), `kurallariYukle`'yi hiç çağırmıyor --
`state.Store()` bu pakette şimdiye kadar hiç kurulmamış. `internal/state`
tek örnekli (singleton, `sync` ile korunan paket düzeyi değişken) olduğu
için `controlpanel/api_test.go:32` ile AYNI desen gerekiyor: paket test
binary'si başına bir kez `state.Init` çağıran bir `TestMain`. OpenObserve
BAĞLANMIYOR -- `kurallariYukle` yalnızca DURUM okumaları
(`Kurallar`/`KategoriGirdileri`/`CihazGruplari`) yapıyor, log tarafına
hiç dokunmuyor, controlpanel'deki `observetest` seremonisine gerek yok.

`dnsfilter/setup_test.go`'nun importlarini guncelle:

```go
import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coredns/caddy"

	"github.com/aydemirbrkay/coredns-lab/internal/state"
)
```

Dosyanin basina (import blogundan sonra) ekle:

```go
// TestMain, kurallariYukle'nin okudugu state.Store()'u test binary'si
// basina BIR KEZ kurar (state paketi tek ornek tutuyor, bkz.
// controlpanel/api_test.go:32 ile ayni gerekce/desen).
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "dnsfilter-test-*")
	if err != nil {
		panic(err)
	}
	if err := state.Init(filepath.Join(dir, "test.db")); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

// TestKurallariYukleCihazGruplariniYukler, kurallariYukle'nin
// store.CihazGruplari()'ni okuyup FiltreDurumu.CihazGruplari'e
// dogru aktardigini dogrular (cihaz>grup>global eslesmenin dayandigi
// verinin GERCEKTEN veritabanindan geldigini kanitlayan tek entegrasyon
// testi -- Task 5'teki oncelik matrisi FiltreDurumu'nu DOGRUDAN kuruyor,
// bu test ARADAKI kablolamayi kapatiyor).
func TestKurallariYukleCihazGruplariniYukler(t *testing.T) {
	store := state.Store()
	if err := store.CihazGrubuYaz("192.168.1.50", "misafir"); err != nil {
		t.Fatalf("CihazGrubuYaz: %v", err)
	}
	t.Cleanup(func() { store.CihazGrubuYaz("192.168.1.50", "") })

	f := &DNSFilter{}
	kurallariYukle(f)

	d := f.suankiDurum()
	if d.CihazGruplari["192.168.1.50"] != "misafir" {
		t.Errorf("cihaz grubu yuklenmedi: %+v", d.CihazGruplari)
	}
}
```

- [ ] **Step 5: `-race` ile tüm paketi çalıştır**

Run: `go test ./dnsfilter/ -race -count=1`
Expected: PASS

- [ ] **Step 6: `go vet` ve `gofmt` temiz olduğunu doğrula**

Run: `gofmt -l dnsfilter/*.go && go vet ./dnsfilter/...`
Expected: bos cikti, hata yok

- [ ] **Step 7: Tüm proje testlerini çalıştır (regresyon kontrolü)**

Run: `go test ./... -count=1`
Expected: TUM paketler PASS

- [ ] **Step 8: Commit (Task 5 + 6)**

```bash
git add dnsfilter/filter.go dnsfilter/filter_test.go dnsfilter/kategori_test.go dnsfilter/setup.go dnsfilter/setup_test.go
git commit -m "dnsfilter: cihaz>grup>global esleme onceligi (Dilim 4 devreye girdi)"
```

- [ ] **Step 9: `hakem-backend` incelemesi iste**

Bu, plandaki EN RISKLI degisiklik (DNS sicak yolu). Commit sonrasi
`hakem-backend` agent'ini `storage/cihazgrup.go`, `storage/preset.go`,
`dnsfilter/filter.go`, `dnsfilter/setup.go` uzerinde calistir; bulgular
varsa duzelt ve yeni bir commit olarak ekle (bu plani izleyen ajan icin:
`superpowers:receiving-code-review` sürecini kullan).

---

## Task 7: `controlpanel` — cihaz grubu ucu

**Files:**
- Create: `controlpanel/cihazgrup.go`
- Modify: `storage/store.go` (`Device` struct satır 641-650, `Devices()` satır 658-694)
- Modify: `controlpanel/setup.go` (buildMux)
- Modify: `controlpanel/mux_test.go` (yetki tablosu)
- Test: `controlpanel/cihazgrup_test.go`

**Interfaces:**
- Consumes: `storage.Store.CihazGruplari()/CihazGrubuYaz()` (Task 2), `readyStore()`, `writeErr`, `writeJSON`, `denetle`, `istemciIP` (controlpanel/api.go), `istek`/`ornekKayitlar` test yardımcıları (controlpanel/api_test.go)
- Produces: `PUT /api/cihaz-gruplari/{ip}`, `storage.Device.Grup` alanı (`GET /api/devices` yanıtında) — Task 10 (Kullanicilar UI) bunu tuketir.

**Not — dogrulanmis test deseni:** `controlpanel` paketindeki handler
testleri (bkz. `controlpanel/kural_test.go`) mux/HTTP-middleware'i
DEVREYE SOKMUYOR, handler fonksiyonunu DOGRUDAN cagiriyor (CSRF/oturum
kontrolu mux katmaninda, `buildMux`'ta oluyor — handler'in kendisi
bunlardan habersiz). Yetkilendirme (401/403/200) AYRI, TEK bir merkezi
tabloda test ediliyor: `controlpanel/mux_test.go:84` `TestBuildMuxYetkiTablosu`.
Bu Task o tabloya YENI SATIR ekliyor (Step 7), izleyici-reddedilir
testini burada AYRICA yazmiyoruz. `state` paketi tek ornek tuttugu icin
(bkz. `controlpanel/api_test.go:32` `TestMain`) her test kendi yazdigi
veriyi `t.Cleanup` ile temizlemeli.

- [ ] **Step 1: Başarısız testleri yaz (RED)**

`controlpanel/cihazgrup_test.go`:

```go
package controlpanel

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aydemirbrkay/coredns-lab/internal/state"
)

func cihazGrubuIstegi(t *testing.T, ip, govde string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPut, "/api/cihaz-gruplari/"+ip, bytes.NewBufferString(govde))
	r.SetPathValue("ip", ip)
	handleCihazGrupYaz(rec, r)
	return rec
}

func cihazGruplariniTemizle(t *testing.T) {
	t.Helper()
	store := state.Store()
	if store == nil {
		t.Skip("store hazir degil")
	}
	gruplar, _ := store.CihazGruplari()
	for ip := range gruplar {
		_ = store.CihazGrubuYaz(ip, "")
	}
}

func TestCihazGrubuYazVeOku(t *testing.T) {
	cihazGruplariniTemizle(t)
	t.Cleanup(func() { cihazGruplariniTemizle(t) })

	rec := cihazGrubuIstegi(t, "192.168.1.50", `{"grup":"misafir"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/cihaz-gruplari: %d, govde=%s", rec.Code, rec.Body)
	}

	gruplar, err := state.Store().CihazGruplari()
	if err != nil {
		t.Fatalf("CihazGruplari: %v", err)
	}
	if gruplar["192.168.1.50"] != "misafir" {
		t.Errorf("grup = %q, \"misafir\" bekleniyordu", gruplar["192.168.1.50"])
	}
}

// Devices() yanitina grup alaninin dogru katildigini dogrular --
// ornekKayitlar (api_test.go:60) 192.168.1.50 ve 192.168.1.10 icin
// sorgu kaydi seeder, biz onlardan birine grup atayip GET /api/devices'ta
// gorunup gorunmedigine bakiyoruz.
func TestHandleDevicesGrupAlaniDoner(t *testing.T) {
	ornekKayitlar(t)
	cihazGruplariniTemizle(t)
	t.Cleanup(func() { cihazGruplariniTemizle(t) })

	if rec := cihazGrubuIstegi(t, "192.168.1.50", `{"grup":"misafir"}`); rec.Code != http.StatusOK {
		t.Fatalf("grup atama basarisiz: %d, %s", rec.Code, rec.Body)
	}

	rec := istek(t, handleDevices, "/api/devices")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/devices: %d, %s", rec.Code, rec.Body)
	}
	var cihazlar []storage.Device
	if err := json.Unmarshal(rec.Body.Bytes(), &cihazlar); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	var buldu bool
	for _, c := range cihazlar {
		if c.ClientIP == "192.168.1.50" {
			buldu = true
			if c.Grup != "misafir" {
				t.Errorf("grup = %q, \"misafir\" bekleniyordu", c.Grup)
			}
		}
	}
	if !buldu {
		t.Error("192.168.1.50 devices listesinde yok")
	}
}

func TestCihazGrubuYazGecersizGrup400Doner(t *testing.T) {
	rec := cihazGrubuIstegi(t, "192.168.1.51", `{"grup":"ebeveyn"}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("kod = %d, 400 olmaliydi: %s", rec.Code, rec.Body)
	}
}

func TestCihazGrubuYazBozukGovde400Doner(t *testing.T) {
	rec := cihazGrubuIstegi(t, "192.168.1.52", `{bu json degil`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("kod = %d, 400 olmaliydi", rec.Code)
	}
}
```

`json.Unmarshal`/`storage` importlarini dosyanin basina ekle (`"encoding/json"`,
`"github.com/aydemirbrkay/coredns-lab/storage"`); `istek` ve `ornekKayitlar`
yardimcilari `controlpanel/api_test.go`'da zaten TANIMLI (paket ici
paylasilir, tekrar tanimlama).

- [ ] **Step 2: Testleri çalıştır, derleme hatasıyla FAIL ettiğini doğrula**

Run: `go test ./controlpanel/ -run "TestCihazGrubu|TestHandleDevicesGrupAlani" -v`
Expected: FAIL — `undefined: handleCihazGrupYaz`

- [ ] **Step 3: `controlpanel/cihazgrup.go`'yu yaz**

```go
// Cihaz grubu ucu: Kullanicilar sekmesinden cihazlari misafir/admin/calisan
// gruplarina atamak icin.
package controlpanel

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/aydemirbrkay/coredns-lab/auth"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
)

// handleCihazGrupYaz, bir cihazi bir gruba atar. Bos grup, atamayi kaldirir.
func handleCihazGrupYaz(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	ip := r.PathValue("ip")

	var govde struct {
		Grup string `json:"grup"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}

	if err := store.CihazGrubuYaz(ip, govde.Grup); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	detay := ip + " -> (kaldirildi)"
	if govde.Grup != "" {
		detay = ip + " -> " + govde.Grup
	}
	denetle(u.Ad, "cihaz_grubu", detay, istemciIP(r))

	// Grup atamasi bir kapsam degisikligi: dnsfilter'in cihaz/grup
	// kapsamli kurallari onceden var olsa bile bu cihaz artik farkli bir
	// grup uyeligiyle esleseceginden kural kumesi yeniden yuklenmeli.
	state.KurallariYenile()

	writeJSON(w, map[string]any{"ok": true})
}
```

- [ ] **Step 4: `storage.Device`'a `Grup` alanı ekle, `Devices()` içinde doldur**

`storage/store.go:641-650`'deki `Device` struct'ina `Grup` alanini ekle:

```go
type Device struct {
	ClientIP   string    `json:"client_ip"`
	ClientName string    `json:"client_name,omitempty"`
	Queries    int64     `json:"queries"`
	LastSeen   time.Time `json:"last_seen"`
	Active     bool      `json:"active"`

	// Grup, Dilim 4: cihaz->grup atamasi (misafir/admin/calisan). Bos ise
	// cihazin atanmis bir grubu yok.
	Grup string `json:"grup,omitempty"`
}
```

`storage/store.go:658-694` arasindaki `Devices` metodunda, `adlar, err :=
s.cihazAdlari()` satirindan hemen sonra ekle:

```go
	gruplar, err := s.CihazGruplari()
	if err != nil {
		return nil, err
	}
```

Ve dongu icinde (`out = append(out, Device{...})` cagrisinda) `Grup:
gruplar[ip],` alanini ekle -- `ClientName: adlar[ip],` satirinin hemen
yanina.

- [ ] **Step 5: `controlpanel/setup.go`'da rotayı kaydet**

`buildMux` icine, `mux.Handle("PUT /api/devices/{ip}", ...)` satirinin
hemen altina ekle:

```go
	// Cihaz grubu: Kullanicilar sekmesinden misafir/admin/calisan atamasi.
	// Yonetici yetkisi ister -- grup ataması dolayli olarak DNS filtrelemesini
	// degistirir.
	mux.Handle("PUT /api/cihaz-gruplari/{ip}",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleCihazGrupYaz)))
```

- [ ] **Step 6: Testleri çalıştır, geçtiğini doğrula (GREEN)**

Run: `go test ./controlpanel/ -run "TestCihazGrubu|TestHandleDevicesGrupAlani" -v`
Expected: PASS

- [ ] **Step 7: Yetki tablosuna satır ekle**

`controlpanel/mux_test.go:84` `TestBuildMuxYetkiTablosu` içindeki `tablo`
dizisine, `{"PUT", "/api/devices/192.168.1.5", ad, 401, 403, 200},`
satırının hemen altına ekle:

```go
		// Cihaz grubu: yalnizca yoneticiye. Grup ataması dolayli olarak
		// DNS filtrelemesini degistirir.
		{"PUT", "/api/cihaz-gruplari/192.168.1.50", `{"grup":"misafir"}`, 401, 403, 200},
```

- [ ] **Step 8: Tüm controlpanel testlerini çalıştır (regresyon)**

Run: `go test ./controlpanel/ -v`
Expected: TUM testler PASS (Device struct degisikligi baska testleri kirmamis olmali, yeni yetki satiri gecmeli)

- [ ] **Step 9: `go vet`, `gofmt` doğrula**

Run: `gofmt -l controlpanel/cihazgrup.go controlpanel/cihazgrup_test.go storage/store.go controlpanel/setup.go controlpanel/mux_test.go && go vet ./controlpanel/... ./storage/...`
Expected: bos cikti, hata yok

- [ ] **Step 10: Commit**

```bash
git add controlpanel/cihazgrup.go controlpanel/cihazgrup_test.go storage/store.go controlpanel/setup.go controlpanel/mux_test.go
git commit -m "controlpanel: cihaz grubu ucu (Kullanicilar sekmesi icin)"
```

---

## Task 8: `controlpanel` — preset uçları

**Files:**
- Create: `controlpanel/preset.go`
- Modify: `controlpanel/setup.go` (buildMux)
- Modify: `controlpanel/mux_test.go` (yetki tablosu)
- Test: `controlpanel/preset_test.go`

**Interfaces:**
- Consumes: `storage.Preset/PresetGirdi`, `storage.Presetler()/PresetOlustur()/PresetGuncelle()/PresetSil()` (Task 3), `storage.PresetAtamalari()` (Task 4, kullanım sayısı için), `storage.ErrPresetYok/ErrPresetKullanimda`
- Produces: `GET/POST /api/kategori-presetleri`, `PUT/DELETE /api/kategori-presetleri/{id}`, `presetYaniti` tipi (`kullanim` alanlı liste yanıtı) — Task 12 (preset builder UI) bunu tuketir.

Bu Task da Task 7'deki DOĞRULANMIŞ desen ile ilerliyor: handler'ları
doğrudan çağıran dispatch yardımcıları + `controlpanel/mux_test.go`'daki
merkezi yetki tablosuna satır ekleme (ayrı 403 testi yazılmıyor).

- [ ] **Step 1: Başarısız testleri yaz (RED)**

`controlpanel/preset_test.go`:

```go
package controlpanel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aydemirbrkay/coredns-lab/internal/state"
)

func presetIstegi(t *testing.T, yontem, yol, govde string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(yontem, yol, bytes.NewBufferString(govde))

	switch {
	case yontem == http.MethodGet:
		handlePresetler(rec, r)
	case yontem == http.MethodPost:
		handlePresetOlustur(rec, r)
	case yontem == http.MethodPut:
		r.SetPathValue("id", yol[len("/api/kategori-presetleri/"):])
		handlePresetGuncelle(rec, r)
	default:
		r.SetPathValue("id", yol[len("/api/kategori-presetleri/"):])
		handlePresetSil(rec, r)
	}
	return rec
}

func presetleriTemizle(t *testing.T) {
	t.Helper()
	store := state.Store()
	if store == nil {
		t.Skip("store hazir degil")
	}
	presetler, _ := store.Presetler()
	for _, p := range presetler {
		_ = store.PresetSil(p.ID) // kullanimdaysa hata doner, yok sayiliyor
	}
}

func TestPresetOlusturVeListele(t *testing.T) {
	presetleriTemizle(t)
	t.Cleanup(func() { presetleriTemizle(t) })

	rec := presetIstegi(t, http.MethodPost, "/api/kategori-presetleri", `{
		"isim": "Sinirli E-ticaret", "taban_kategori": "e_ticaret",
		"varsayilan_aksiyon": "allow",
		"girdiler": [{"servis_id": "aliexpress", "aksiyon": "block"}]
	}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/kategori-presetleri: %d, govde=%s", rec.Code, rec.Body)
	}

	rec = presetIstegi(t, http.MethodGet, "/api/kategori-presetleri", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/kategori-presetleri: %d", rec.Code)
	}
	var presetler []presetYaniti
	if err := json.Unmarshal(rec.Body.Bytes(), &presetler); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	if len(presetler) != 1 || presetler[0].Isim != "Sinirli E-ticaret" {
		t.Errorf("preset listesi yanlis: %+v", presetler)
	}
	if presetler[0].Kullanim != 0 {
		t.Errorf("kullanim = %d, 0 bekleniyordu (henuz atanmadi)", presetler[0].Kullanim)
	}
}

func TestPresetOlusturGecersizAksiyon400Doner(t *testing.T) {
	rec := presetIstegi(t, http.MethodPost, "/api/kategori-presetleri",
		`{"isim":"Test","taban_kategori":"haber","varsayilan_aksiyon":"sil-hepsini"}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("kod = %d, 400 olmaliydi: %s", rec.Code, rec.Body)
	}
}

func TestPresetSilOlmayanId404Doner(t *testing.T) {
	rec := presetIstegi(t, http.MethodDelete, "/api/kategori-presetleri/999999", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("kod = %d, 404 bekleniyordu: %s", rec.Code, rec.Body)
	}
}

func TestPresetGuncelleOlmayanId404Doner(t *testing.T) {
	rec := presetIstegi(t, http.MethodPut, "/api/kategori-presetleri/999999",
		`{"isim":"x","taban_kategori":"haber"}`)
	if rec.Code != http.StatusNotFound {
		t.Errorf("kod = %d, 404 bekleniyordu: %s", rec.Code, rec.Body)
	}
}
```

- [ ] **Step 2: Testleri çalıştır, derleme hatasıyla FAIL ettiğini doğrula**

Run: `go test ./controlpanel/ -run TestPreset -v`
Expected: FAIL — `undefined: handlePresetler`

- [ ] **Step 3: `controlpanel/preset.go`'yu yaz**

```go
// Kategori preseti uclari: adlandirilmis, yeniden kullanilabilir filtre
// profillerinin CRUD'u. Atama (bir preset'i bir cihaza/gruba baglama)
// atama.go'da (Task 9).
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

// presetYaniti, Preset'e panelin listede gosterdigi "kullanim sayisi"
// sutununu ekleyen sarma tipi. storage.Preset'e eklenmiyor: bu tumuyle
// sunum katmanina ait, hesaplanmis bir alan, veritabaninda karsiligi yok.
type presetYaniti struct {
	storage.Preset
	Kullanim int `json:"kullanim"`
}

// handlePresetler, tum presetleri kullanim sayilariyla birlikte listeler.
func handlePresetler(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	presetler, err := store.Presetler()
	if err != nil {
		writeStoreErr(w, err)
		return
	}

	// Tum atamalar tek sorguda (kapsam_tipi/kapsam bos = hepsi, bkz.
	// storage.PresetAtamalari), sonra preset_id'ye gore sayiliyor. N ayri
	// sorgu yerine tek tarama -- preset sayisi kucuk (dusunler onlarca),
	// ama bu yine de N+1 sorgudan daha temiz.
	atamalar, err := store.PresetAtamalari("", "")
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	sayilar := map[int64]int{}
	for _, a := range atamalar {
		sayilar[a.PresetID]++
	}

	out := make([]presetYaniti, 0, len(presetler))
	for _, p := range presetler {
		out = append(out, presetYaniti{Preset: p, Kullanim: sayilar[p.ID]})
	}
	writeJSON(w, out)
}

type presetGovde struct {
	Isim              string                `json:"isim"`
	TabanKategori     string                `json:"taban_kategori"`
	VarsayilanAksiyon string                `json:"varsayilan_aksiyon"`
	Girdiler          []storage.PresetGirdi `json:"girdiler"`
}

// handlePresetOlustur, yeni bir preset yazar.
func handlePresetOlustur(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	var govde presetGovde
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}

	id, err := store.PresetOlustur(storage.Preset{
		Isim: govde.Isim, TabanKategori: govde.TabanKategori,
		VarsayilanAksiyon: govde.VarsayilanAksiyon, Girdiler: govde.Girdiler,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "preset_olustur",
		fmt.Sprintf("%s (%s)", govde.Isim, govde.TabanKategori), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true, "id": id})
}

// handlePresetGuncelle, var olan bir preseti gunceller.
func handlePresetGuncelle(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("gecersiz preset id: %q", r.PathValue("id")))
		return
	}

	var govde presetGovde
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	if err := store.PresetGuncelle(id, storage.Preset{
		Isim: govde.Isim, TabanKategori: govde.TabanKategori,
		VarsayilanAksiyon: govde.VarsayilanAksiyon, Girdiler: govde.Girdiler,
	}, u.Ad); err != nil {
		if errors.Is(err, storage.ErrPresetYok) {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	denetle(u.Ad, "preset_guncelle", fmt.Sprintf("id=%d %s", id, govde.Isim), istemciIP(r))
	state.KurallariYenile()

	writeJSON(w, map[string]any{"ok": true})
}

// handlePresetSil, kullanimda olmayan bir preseti siler.
func handlePresetSil(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("gecersiz preset id: %q", r.PathValue("id")))
		return
	}

	if err := store.PresetSil(id); err != nil {
		if errors.Is(err, storage.ErrPresetYok) {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		if errors.Is(err, storage.ErrPresetKullanimda) {
			writeErr(w, http.StatusConflict, err)
			return
		}
		writeStoreErr(w, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "preset_sil", strconv.FormatInt(id, 10), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true})
}
```

- [ ] **Step 4: `controlpanel/setup.go`'da rotaları kaydet**

`buildMux` icine, kategoriler uclarinin hemen altina ekle:

```go
	// Kategori presetleri: adlandirilmis, yeniden kullanilabilir filtre
	// profilleri. Yonetici yetkisi ister.
	mux.Handle("GET /api/kategori-presetleri",
		kimlik.YoneticiGerekir(http.HandlerFunc(handlePresetler)))
	mux.Handle("POST /api/kategori-presetleri",
		kimlik.YoneticiGerekir(http.HandlerFunc(handlePresetOlustur)))
	mux.Handle("PUT /api/kategori-presetleri/{id}",
		kimlik.YoneticiGerekir(http.HandlerFunc(handlePresetGuncelle)))
	mux.Handle("DELETE /api/kategori-presetleri/{id}",
		kimlik.YoneticiGerekir(http.HandlerFunc(handlePresetSil)))
```

- [ ] **Step 5: Testleri çalıştır, geçtiğini doğrula (GREEN)**

Run: `go test ./controlpanel/ -run TestPreset -v`
Expected: PASS

- [ ] **Step 6: Yetki tablosuna satırlar ekle**

`controlpanel/mux_test.go`'daki `tablo` dizisine, kategoriler satırlarının
altına ekle:

```go
		// Kategori presetleri: yalnizca yoneticiye.
		{"GET", "/api/kategori-presetleri", "", 401, 403, 200},
		{"POST", "/api/kategori-presetleri", `{"isim":"yetki-testi","taban_kategori":"haber"}`, 401, 403, 200},
		{"PUT", "/api/kategori-presetleri/999999", `{"isim":"x","taban_kategori":"haber"}`, 401, 403, 404},
		{"DELETE", "/api/kategori-presetleri/999999", "", 401, 403, 404},
```

- [ ] **Step 7: `go vet`, `gofmt` doğrula, tüm controlpanel testlerini çalıştır**

Run: `gofmt -l controlpanel/preset.go controlpanel/preset_test.go controlpanel/setup.go controlpanel/mux_test.go && go vet ./controlpanel/... && go test ./controlpanel/ -v`
Expected: bos cikti, hata yok, tum testler PASS

- [ ] **Step 8: Commit**

```bash
git add controlpanel/preset.go controlpanel/preset_test.go controlpanel/setup.go controlpanel/mux_test.go
git commit -m "controlpanel: kategori preseti uclari (olustur/guncelle/sil/listele)"
```

---

## Task 9: `controlpanel` — filtre atama uçları

**Files:**
- Create: `controlpanel/atama.go`
- Modify: `controlpanel/setup.go` (buildMux)
- Modify: `controlpanel/mux_test.go` (yetki tablosu)
- Test: `controlpanel/atama_test.go` (Task 8'de ertelenen kullanimda-silme testi de burada)

**Interfaces:**
- Consumes: `storage.PresetAtama`, `storage.PresetAtamalari()/AtamaYap()/AtamaKaldir()` (Task 4)
- Produces: `GET /api/filtre-atama`, `PUT /api/filtre-atama` — Task 13 (Filtre atama UI) bunu tuketir.

- [ ] **Step 1: Başarısız testleri yaz (RED)**

`controlpanel/atama_test.go`:

```go
package controlpanel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aydemirbrkay/coredns-lab/storage"
)

func atamaIstegi(t *testing.T, yontem, yol, govde string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(yontem, yol, bytes.NewBufferString(govde))
	if yontem == http.MethodGet {
		handleFiltreAtama(rec, r)
	} else {
		handleFiltreAtamaYaz(rec, r)
	}
	return rec
}

func presetOlustur(t *testing.T, govde string) int64 {
	t.Helper()
	rec := presetIstegi(t, http.MethodPost, "/api/kategori-presetleri", govde)
	if rec.Code != http.StatusOK {
		t.Fatalf("preset olusturma basarisiz: %d, %s", rec.Code, rec.Body)
	}
	var sonuc struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sonuc); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	return sonuc.ID
}

func TestFiltreAtamaYapVeOku(t *testing.T) {
	presetleriTemizle(t)
	t.Cleanup(func() { presetleriTemizle(t) })

	id := presetOlustur(t, `{"isim":"Test","taban_kategori":"e_ticaret","varsayilan_aksiyon":"block"}`)

	rec := atamaIstegi(t, http.MethodPut, "/api/filtre-atama",
		fmt.Sprintf(`{"kapsam_tipi":"grup","kapsam":"misafir","kategori":"e_ticaret","preset_id":%d}`, id))
	if rec.Code != http.StatusOK {
		t.Fatalf("atama basarisiz: %d, %s", rec.Code, rec.Body)
	}

	rec = atamaIstegi(t, http.MethodGet, "/api/filtre-atama?kapsam_tipi=grup&kapsam=misafir", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/filtre-atama: %d", rec.Code)
	}
	var atamalar []storage.PresetAtama
	if err := json.Unmarshal(rec.Body.Bytes(), &atamalar); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	if len(atamalar) != 1 || atamalar[0].PresetID != id {
		t.Errorf("atama listesi yanlis: %+v", atamalar)
	}
}

func TestFiltreAtamaKaldirVarsayilanaDoner(t *testing.T) {
	presetleriTemizle(t)
	t.Cleanup(func() { presetleriTemizle(t) })

	id := presetOlustur(t, `{"isim":"Test","taban_kategori":"haber"}`)
	yap := fmt.Sprintf(`{"kapsam_tipi":"cihaz","kapsam":"10.0.0.5","kategori":"haber","preset_id":%d}`, id)
	if rec := atamaIstegi(t, http.MethodPut, "/api/filtre-atama", yap); rec.Code != http.StatusOK {
		t.Fatalf("ilk atama basarisiz: %d, %s", rec.Code, rec.Body)
	}

	kaldir := `{"kapsam_tipi":"cihaz","kapsam":"10.0.0.5","kategori":"haber","preset_id":null}`
	rec := atamaIstegi(t, http.MethodPut, "/api/filtre-atama", kaldir)
	if rec.Code != http.StatusOK {
		t.Fatalf("atama kaldirma basarisiz: %d, %s", rec.Code, rec.Body)
	}

	rec = atamaIstegi(t, http.MethodGet, "/api/filtre-atama?kapsam_tipi=cihaz&kapsam=10.0.0.5", "")
	var atamalar []storage.PresetAtama
	json.Unmarshal(rec.Body.Bytes(), &atamalar)
	if len(atamalar) != 0 {
		t.Errorf("atama hala duruyor: %+v", atamalar)
	}
}

// Task 8'de ertelenen kullanimda-silme testi: artik AtamaYap var.
func TestPresetSilKullanimdaysa409Doner(t *testing.T) {
	presetleriTemizle(t)
	t.Cleanup(func() { presetleriTemizle(t) })

	id := presetOlustur(t, `{"isim":"Test","taban_kategori":"haber"}`)
	yap := fmt.Sprintf(`{"kapsam_tipi":"grup","kapsam":"misafir","kategori":"haber","preset_id":%d}`, id)
	atamaIstegi(t, http.MethodPut, "/api/filtre-atama", yap)

	rec := presetIstegi(t, http.MethodDelete, fmt.Sprintf("/api/kategori-presetleri/%d", id), "")
	if rec.Code != http.StatusConflict {
		t.Errorf("kod = %d, 409 bekleniyordu: %s", rec.Code, rec.Body)
	}
}
```

`"fmt"` importunu dosyanin basina ekle. `presetIstegi`/`presetleriTemizle`
Task 8'de zaten tanimlandi, paket ici paylasilir.

- [ ] **Step 2: Testleri çalıştır, derleme hatasıyla FAIL ettiğini doğrula**

Run: `go test ./controlpanel/ -run "TestFiltreAtama|TestPresetSilKullanimdaysa409" -v`
Expected: FAIL — `undefined: handleFiltreAtama`

- [ ] **Step 3: `controlpanel/atama.go`'yu yaz**

```go
// Filtre atama uclari: bir preset'in bir cihaza/gruba baglanmasi/
// kaldirilmasi. Preset TANIMI preset.go'da (Task 8).
package controlpanel

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/aydemirbrkay/coredns-lab/auth"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// handleFiltreAtama, bir kapsamin (cihaz/grup) guncel atamalarini doner.
func handleFiltreAtama(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	kapsamTipi := r.URL.Query().Get("kapsam_tipi")
	kapsam := r.URL.Query().Get("kapsam")

	atamalar, err := store.PresetAtamalari(kapsamTipi, kapsam)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if atamalar == nil {
		atamalar = []storage.PresetAtama{}
	}
	writeJSON(w, atamalar)
}

// handleFiltreAtamaYaz, bir presetin atanmasini ya da kaldirilmasini
// (preset_id null) isler.
func handleFiltreAtamaYaz(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	var govde struct {
		KapsamTipi string `json:"kapsam_tipi"`
		Kapsam     string `json:"kapsam"`
		Kategori   string `json:"kategori"`
		PresetID   *int64 `json:"preset_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())

	if govde.PresetID == nil {
		if err := store.AtamaKaldir(govde.KapsamTipi, govde.Kapsam, govde.Kategori); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		denetle(u.Ad, "filtre_atama_kaldir",
			fmt.Sprintf("%s:%s / %s", govde.KapsamTipi, govde.Kapsam, govde.Kategori), istemciIP(r))
	} else {
		if err := store.AtamaYap(storage.PresetAtama{
			KapsamTipi: govde.KapsamTipi, Kapsam: govde.Kapsam,
			Kategori: govde.Kategori, PresetID: *govde.PresetID,
		}, u.Ad); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		denetle(u.Ad, "filtre_atama",
			fmt.Sprintf("%s:%s / %s -> preset %d", govde.KapsamTipi, govde.Kapsam, govde.Kategori, *govde.PresetID),
			istemciIP(r))
	}

	state.KurallariYenile()
	writeJSON(w, map[string]any{"ok": true})
}
```

- [ ] **Step 4: `controlpanel/setup.go`'da rotaları kaydet**

`buildMux` icine, preset uclarinin hemen altina ekle:

```go
	// Filtre atama: bir preset'in bir cihaza/gruba baglanmasi. Yonetici
	// yetkisi ister.
	mux.Handle("GET /api/filtre-atama",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleFiltreAtama)))
	mux.Handle("PUT /api/filtre-atama",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleFiltreAtamaYaz)))
```

- [ ] **Step 5: Testleri çalıştır, geçtiğini doğrula (GREEN)**

Run: `go test ./controlpanel/ -run "TestFiltreAtama|TestPresetSilKullanimdaysa409" -v`
Expected: PASS

- [ ] **Step 6: Yetki tablosuna satırlar ekle**

`controlpanel/mux_test.go`'daki `tablo` dizisine, preset satırlarının
altına ekle:

```go
		// Filtre atama: yalnizca yoneticiye.
		{"GET", "/api/filtre-atama?kapsam_tipi=grup&kapsam=misafir", "", 401, 403, 200},
		{"PUT", "/api/filtre-atama",
			`{"kapsam_tipi":"grup","kapsam":"yetki-testi","kategori":"haber","preset_id":null}`, 401, 403, 200},
```

(İkinci satırın `yonetici` sonucu 200: `preset_id:null` ile atama
"kaldırma" hiçbir şey silmese bile hata döndürmüyor, `AtamaKaldir` var
olmayan bir atamada no-op — bkz. Task 4 Step 3.)

- [ ] **Step 7: Tüm proje testlerini çalıştır (regresyon)**

Run: `go test ./... -count=1 && go test ./... -race -count=1`
Expected: TUM paketler PASS, `-race` temiz

- [ ] **Step 8: `go vet`, `gofmt` doğrula**

Run: `gofmt -l controlpanel/*.go storage/*.go && go vet ./...`
Expected: bos cikti, hata yok

- [ ] **Step 9: Commit**

```bash
git add controlpanel/atama.go controlpanel/atama_test.go controlpanel/preset_test.go controlpanel/setup.go controlpanel/mux_test.go
git commit -m "controlpanel: filtre atama uclari (preset->cihaz/grup baglama)"
```

- [ ] **Step 10: `hakem-panel` incelemesi iste**

Backend API yuzeyi tamamlandi. `hakem-panel` agent'ini
`controlpanel/cihazgrup.go`, `controlpanel/preset.go`,
`controlpanel/atama.go`, `controlpanel/setup.go` uzerinde calistir;
bulgular varsa duzelt ve ayri bir commit ekle.

---

## Task 10: Kullanıcılar sekmesi — "Cihaz grupları" bölümü

**Files:**
- Modify: `controlpanel/web/index.html`
- Modify: `controlpanel/web/app.js`

**Interfaces:**
- Consumes: `GET /api/devices` (`grup` alani, Task 7), `PUT /api/cihaz-gruplari/{ip}` (Task 7), `getir`/`yolla`/`esc`/`hata`/`$` (app.js mevcut yardimcilari)
- Produces: yok (uctaki UI dali)

- [ ] **Step 1: `index.html`'e "Cihaz grupları" bölümünü ekle**

`controlpanel/web/index.html`'de `<section class="panelbox">` "Gizli
cihazlar" bolumunden (mevcut, `#gizli-listesi` iceren) HEMEN ONCE ekle:

```html
  <section class="panelbox">
    <div class="panelbox-head">
      <h2>Cihaz grupları</h2>
      <span class="kova" data-ne="Bir gruba kural koymak, o gruptaki tüm cihazları kapsar. Tek bir cihazı ayırmak istersen Filtre atama sekmesinden ona ayrı kural koy — daha özgül olan kazanır.">misafir / admin / çalışan</span>
    </div>
    <div class="tablewrap">
      <table class="grid">
        <thead>
          <tr><th></th><th>İstemci IP</th><th>Ad</th><th>Grup</th></tr>
        </thead>
        <tbody id="cihazgrup-listesi"></tbody>
      </table>
    </div>
    <div class="filtreler">
      <label>Seçilenleri ata
        <select id="cihazgrup-toplu">
          <option value="">— grup seç —</option>
          <option value="misafir">misafir</option>
          <option value="admin">admin</option>
          <option value="calisan">çalışan</option>
        </select>
      </label>
      <button id="cihazgrup-uygula" class="ghost">Uygula</button>
    </div>
  </section>
```

("çalışan" GORUNEN metin Turkce kalabilir -- yalniz `<option value="calisan">`
DEGERI ASCII, bu zaten yazildi.)

- [ ] **Step 2: `app.js`'e yükleme fonksiyonunu ekle**

`controlpanel/web/app.js`'de `yukleGizliCihazlar` fonksiyonundan (satir
~717) hemen once ekle:

```js
// Cihaz gruplari listesini yukler. yukleCihazlar'dan BAGIMSIZ kendi
// istegini atar -- Kullanicilar sekmesi Panel sekmesiyle es zamanli
// yuklenmeyebilir (bkz. sekmeKur, her sekme kendi tazele cagrisini yapar).
async function yukleCihazGruplari() {
  const cihazlar = await getir(`/api/devices?range=${encodeURIComponent(pencere())}`);

  $('cihazgrup-listesi').innerHTML = cihazlar.length
    ? cihazlar.map((d) => `<tr>
        <td><input type="checkbox" class="cihazgrup-sec" data-ip="${esc(d.client_ip)}"></td>
        <td>${esc(d.client_ip)}</td>
        <td>${esc(d.client_name || '–')}</td>
        <td>${cihazGrupSecici(d.client_ip, d.grup || '')}</td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="4">Bu pencerede cihaz yok.</td></tr>';
}

function cihazGrupSecici(ip, mevcut) {
  const secenekler = [
    ['', '—'],
    ['misafir', 'misafir'],
    ['admin', 'admin'],
    ['calisan', 'çalışan'],
  ].map(([deger, etiket]) =>
    `<option value="${esc(deger)}"${deger === mevcut ? ' selected' : ''}>${esc(etiket)}</option>`
  ).join('');
  return `<select class="politika cihazgrup" data-ip="${esc(ip)}"
                  aria-label="${esc(ip)} için grup">${secenekler}</select>`;
}

async function cihazGrubunuUygula(ip, grup) {
  await yolla('PUT', '/api/cihaz-gruplari/' + encodeURIComponent(ip), { grup });
  await yukleCihazGruplari();
}
```

- [ ] **Step 3: `olaylariBagla()`'ya delegasyon ekle**

`controlpanel/web/app.js`'deki `.politika` degisim delegasyonunu (satir
~889-900) `cihazgrup` sinifini da ayirt edecek sekilde genislet:

```js
  document.addEventListener('change', (e) => {
    const sec = e.target.closest('.politika');
    if (!sec) return;
    // Kategori/servis/cihazgrup seciciler ile satir ici alan adi secicisi
    // ayni sinifi paylasiyor; hangisi oldugunu data ozniteligi soyluyor.
    if (sec.classList.contains('kat-politika')) {
      katPolitikaUygula(sec.dataset.tip, sec.dataset.hedef, sec.value)
        .catch((err) => hata(err.message));
    } else if (sec.classList.contains('cihazgrup')) {
      cihazGrubunuUygula(sec.dataset.ip, sec.value).catch((err) => hata(err.message));
    } else {
      kuralUygula(sec.dataset.qname, sec.value).catch((err) => hata(err.message));
    }
  });
```

(Bu, mevcut `document.addEventListener('change', ...)` bloğunu
DEĞİŞTİRİYOR — yeni bir tane EKLEME, var olanı genişlet.)

`$('cihazgrup-uygula')` için toplu atama düğmesini `olaylariBagla()`
sonuna ekle:

```js
  $('cihazgrup-uygula').addEventListener('click', async () => {
    const grup = $('cihazgrup-toplu').value;
    if (!grup) return;
    const secililer = [...document.querySelectorAll('.cihazgrup-sec:checked')]
      .map((el) => el.dataset.ip);
    if (secililer.length === 0) return;
    const dugme = $('cihazgrup-uygula');
    dugme.disabled = true;
    try {
      for (const ip of secililer) {
        await yolla('PUT', '/api/cihaz-gruplari/' + encodeURIComponent(ip), { grup });
      }
      await yukleCihazGruplari();
      hata(null);
    } catch (err) {
      hata(err.message);
    } finally {
      dugme.disabled = false;
    }
  });
```

- [ ] **Step 4: `sekmeKur()`'da Kullanıcılar sekmesi yükleyicisine ekle**

`controlpanel/web/app.js`'deki `sekmeKur()` icinde (satir ~857-860):

```js
      } else if (dugme.dataset.tab === 'kullanicilar') {
        Promise.all([yukleKullanicilar(), yukleGizliCihazlar(), yukleDenetim(), yukleCihazGruplari()])
          .catch((e) => hata(e.message));
      }
```

- [ ] **Step 5: Uygulamayı elle test et**

Run: `go build -o coredns-lab.exe . && ./coredns-lab.exe -conf Corefile` (arka
planda baslat), taraycida `http://127.0.0.1:8080` ac, Kullanicilar
sekmesine git, "Cihaz gruplari" bolumunun goruntulendigini, bir cihaza
grup atayip aninda kaydedildigini, "Secilenleri ata" toplu atamasinin
calistigini dogrula.
Expected: grup ataması yapıldıktan sonra sayfa yenilenince (`F5`) seçim
kalıcı kalır (`GET /api/devices` `grup` alanını doğru döndürüyor demektir).

- [ ] **Step 6: Commit**

```bash
git add controlpanel/web/index.html controlpanel/web/app.js
git commit -m "panel: Kullanicilar sekmesine cihaz grubu atamasi eklendi"
```

---

## Task 11: Birleşik "DNS sorgu kuralları" sayfası — birleştirme ve yeniden adlandırma

Bu görev, mevcut "Kurallar" ve "Kategoriler" sekmelerini TEK bir sekmede
birleştirir ve aynı geçişte, statik açıklama paragraflarının yanlışlıkla
dinamik ipucu kutusuyla (`.ipucu`, `position:fixed`) aynı CSS sınıfını
paylaşması yüzünden ekrandan gitmeyen metin hatasını düzeltir (bu markup
zaten yeniden yazılıyor, ayrı bir bounded-fix turuna gerek yok).

**Files:**
- Modify: `controlpanel/web/index.html`
- Modify: `controlpanel/web/app.js`
- Modify: `controlpanel/web/style.css`

**Interfaces:**
- Consumes: mevcut `/api/kurallar`, `/api/kategoriler` uçları (değişmiyor)
- Produces: tek `#tab-dns-kurallari` sekmesi — Task 12 (preset builder) buraya ekleniyor.

- [ ] **Step 1: `style.css`'te `.ipucu` sınıf çakışmasını çöz**

`controlpanel/web/style.css`'teki `.ipucu` kuralindan (satir ~295)
`position: fixed` VE `pointer-events: none` DINAMIK kutuya (`#ipucu`)
ozel kalsin; statik aciklama paragraflari icin yeni bir sinif ekle. `.ipucu`
kuralinin hemen ustune ekle:

```css
/* Statik aciklama paragraflari (Kurallar/Kategoriler formlarindaki
   yardim metni). .ipucu ile AYNI GORUNUMU paylasir ama normal akista
   kalir -- .ipucu position:fixed oldugu icin bu paragraflar yanlislikla
   ona atanirsa sayfa kaydirildikca ekranda sabit asili kalirdi. */
.aciklama-metni {
  max-width: 640px;
  padding: 8px 11px;
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: 7px;
  font-size: 12.5px;
  line-height: 1.45;
  color: var(--muted);
}
```

- [ ] **Step 2: `index.html`'de Kurallar+Kategoriler sekmelerini birleştir**

`controlpanel/web/index.html`'deki `<nav class="tabs">` blogunu (satir
57-63) guncelle -- `data-tab="kurallar"` VE `data-tab="kategoriler"`
dugmelerini TEK bir dugmeyle degistir:

```html
<nav class="tabs" role="tablist">
  <button class="tab is-active" data-tab="panel" role="tab">Panel</button>
  <button class="tab" data-tab="kayitlar" role="tab">Kayıtlar</button>
  <button class="tab" data-tab="dns-kurallari" role="tab" id="tab-dns-kurallari-dugme" hidden>DNS sorgu kuralları</button>
  <button class="tab" data-tab="filtreatama" role="tab" id="tab-filtreatama-dugme" hidden>Filtre atama</button>
  <button class="tab" data-tab="kullanicilar" role="tab" id="tab-kullanicilar-dugme" hidden>Kullanıcılar</button>
</nav>
```

(`tab-filtreatama-dugme` Task 13'te dolduruluyor, simdiden nav'a eklendi
ki iki ayri HTML degisikligi gerekmesin -- ilgili `<main>` gövdesi bu
Task'ta BOS/hidden kalabilir, Task 13 dolduracak.)

`<main id="tab-kurallar" ...>` (satir 248-295) VE
`<main id="tab-kategoriler" ...>` (satir 297-384) bloklarini TEK bir
`<main id="tab-dns-kurallari">` ile degistir:

```html
<!-- ---------------------------------------------- DNS SORGU KURALLARI (yonetici) -->
<main id="tab-dns-kurallari" class="tabpane" hidden>

  <section class="panelbox">
    <div class="panelbox-head">
      <h2>DNS sorgu kuralı</h2>
      <span class="kova" data-ne="Kural yoksa hiçbir şey engellenmez. Engelleme yalnızca buraya eklediğin satırlarla olur.">varsayılan: her şey izinli</span>
    </div>

    <form id="kural-form" class="filtreler" autocomplete="off">
      <label>DNS adı
        <input id="k-hedef" type="text" placeholder="örn. instagram.com" required>
      </label>
      <label>Aksiyon
        <select id="k-aksiyon">
          <option value="watch">izle — sadece etiketle</option>
          <option value="block" selected>engelle — site yok görünsün</option>
          <option value="deny">yönlendir — uyarı sayfası</option>
          <option value="allow">izin ver — istisna</option>
        </select>
      </label>
      <button type="submit">Kural ekle</button>
    </form>

    <p class="aciklama-metni">
      Elle girdiğin DNS adı için ayar: alt alan adlarını da kapsar
      (<code>instagram.com</code> engellenince <code>www.instagram.com</code>
      ve <code>cdn.instagram.com</code> da düşer). Daha özgül bir kural genel
      olanı ezer — <code>instagram.com</code> engelliyken
      <code>cdn.instagram.com</code> için &quot;izin ver&quot; koyabilirsin.
      Bu bölüm her zaman tüm ağı kapsar; belirli bir cihaz/gruba özel filtre
      için <strong>Filtre atama</strong> sekmesini kullan.
    </p>

    <div class="tablewrap">
      <table class="grid">
        <thead>
          <tr>
            <th>DNS adı</th>
            <th>Aksiyon</th>
            <th>Ekleyen</th>
            <th>Eklendi</th>
            <th></th>
          </tr>
        </thead>
        <tbody id="kural-listesi"></tbody>
      </table>
    </div>
  </section>

  <section class="panelbox">
    <div class="panelbox-head">
      <h2>Kategori dağılımı</h2>
      <span class="kova" id="kat-toplam"></span>
    </div>
    <p class="aciklama-metni">
      Bir kategoriye kural koymak, o kategorideki <strong>tüm</strong>
      platformları kapsar. Tek bir platformu ayırmak istersen aşağıdaki
      servis listesinden ona ayrı kural koy — daha özgül olan kazanır.
    </p>
    <div class="tablewrap">
      <table class="grid">
        <thead>
          <tr>
            <th>Kategori</th>
            <th class="num">Alan adı</th>
            <th>Kural</th>
          </tr>
        </thead>
        <tbody id="kat-dagilim"></tbody>
      </table>
    </div>
  </section>

  <section class="panelbox">
    <div class="panelbox-head">
      <h2>Platformlar</h2>
      <label class="range">
        Kategori
        <select id="kat-secim"></select>
      </label>
    </div>
    <div class="tablewrap">
      <table class="grid">
        <thead>
          <tr>
            <th>Platform</th>
            <th>Kategori</th>
            <th>Kural</th>
          </tr>
        </thead>
        <tbody id="kat-servisler"></tbody>
      </table>
    </div>
  </section>

  <section class="panelbox">
    <div class="panelbox-head">
      <h2>Sınıflandırma</h2>
      <button id="kat-katalog" class="ghost">Servis kataloğunu indir</button>
    </div>
    <p class="aciklama-metni">
      Gömülü liste her açılışta hazır ve çevrimdışı çalışır. Katalog indirmek
      kapsamı genişletir (AdGuard HostlistsRegistry, GPL-3.0 — veri depoya
      girmez, çalışma anında çekilir). Elle yaptığın düzeltmeler her iki
      kaynağı da ezer ve katalog yeniden indirilse bile korunur.
    </p>

    <form id="kat-form" class="filtreler" autocomplete="off">
      <label>Alan adı
        <input id="kat-domain" type="text" placeholder="örn. ornek.com" required>
      </label>
      <label>Kategori
        <select id="kat-form-kategori"></select>
      </label>
      <button type="submit">Sınıflandır</button>
    </form>

    <div class="tablewrap">
      <table class="grid">
        <thead>
          <tr>
            <th>Alan adı</th>
            <th>Kategori</th>
            <th>Platform</th>
            <th>Kaynak</th>
            <th></th>
          </tr>
        </thead>
        <tbody id="kat-girdiler"></tbody>
      </table>
    </div>
  </section>

</main>

<!-- ---------------------------------------------------- FILTRE ATAMA (yonetici) -->
<main id="tab-filtreatama" class="tabpane" hidden>
  <!-- Task 13'te dolduruluyor. -->
</main>
```

- [ ] **Step 3: `app.js`'te `sekmeKur()` ve tab-gizleme mantığını güncelle**

`controlpanel/web/app.js`'deki `sekmeKur()`'u (satir ~840-863) guncelle:

```js
function sekmeKur() {
  document.querySelectorAll('.tab').forEach((dugme) => {
    dugme.addEventListener('click', () => {
      document.querySelectorAll('.tab').forEach((d) => d.classList.remove('is-active'));
      dugme.classList.add('is-active');
      $('tab-panel').hidden          = dugme.dataset.tab !== 'panel';
      $('tab-kayitlar').hidden       = dugme.dataset.tab !== 'kayitlar';
      $('tab-dns-kurallari').hidden  = dugme.dataset.tab !== 'dns-kurallari';
      $('tab-filtreatama').hidden    = dugme.dataset.tab !== 'filtreatama';
      $('tab-kullanicilar').hidden   = dugme.dataset.tab !== 'kullanicilar';

      if (dugme.dataset.tab === 'kayitlar') {
        yukleKayitlar().catch((e) => hata(e.message));
      } else if (dugme.dataset.tab === 'dns-kurallari') {
        Promise.all([yukleKurallar(), yukleKategoriler()]).catch((e) => hata(e.message));
      } else if (dugme.dataset.tab === 'kullanicilar') {
        Promise.all([yukleKullanicilar(), yukleGizliCihazlar(), yukleDenetim(), yukleCihazGruplari()])
          .catch((e) => hata(e.message));
      }
      // filtreatama Task 13'te eklenecek.
    });
  });
}
```

`basla()`'daki yonetici-sekme-goster blogunu (satir ~1183-1187) guncelle:

```js
  if (yoneticiMi()) {
    $('tab-dns-kurallari-dugme').hidden = false;
    $('tab-filtreatama-dugme').hidden = false;
    $('tab-kullanicilar-dugme').hidden = false;
  }
```

- [ ] **Step 4: Uygulamayı elle test et**

Run: `go build -o coredns-lab.exe . && ./coredns-lab.exe -conf Corefile`,
taraycida ac. "Kurallar" ve "Kategoriler" artik TEK "DNS sorgu kuralları"
sekmesinde. Bir kural ekle, bir kategoriye kural koy, "Sınıflandırma"
formunu kullan — hepsi eskisi gibi calismali. Sayfayi asagi kaydir:
aciklama paragraflari ARTIK EKRANA YAPISMIYOR (eski `.ipucu` hatasi
gitti). "?" ile acilan HOVER ipucu kutusu (orn. "kayıt boru hattı
sağlığı") hala normal calisiyor.
Expected: gorsel hata (sabit-kalan metin) yok, tum eski islevsellik
korunmus.

- [ ] **Step 5: Commit**

```bash
git add controlpanel/web/index.html controlpanel/web/app.js controlpanel/web/style.css
git commit -m "panel: Kurallar+Kategoriler tek DNS sorgu kurallari sayfasinda birlesti, sabit-kalan ipucu metni duzeltildi"
```

---

## Task 12: DNS sorgu kuralları sayfası — preset oluşturucu diyalog

**Files:**
- Modify: `controlpanel/web/index.html`
- Modify: `controlpanel/web/app.js`

**Interfaces:**
- Consumes: `GET/POST/PUT/DELETE /api/kategori-presetleri` (Task 8), `GET /api/kategoriler?kategori=X` (mevcut)
- Produces: yok (uctaki UI dali)

- [ ] **Step 1: `index.html`'e preset listesi ve "New" diyaloğunu ekle**

`controlpanel/web/index.html`'de "Sınıflandırma" bolumunden ONCE, "Platformlar"
bolumunden SONRA ekle (Task 11'de olusturulan `#tab-dns-kurallari` icine):

```html
  <section class="panelbox">
    <div class="panelbox-head">
      <h2>Özelleştirilmiş kategori filtreleri</h2>
      <button id="preset-ac" class="ghost">New</button>
    </div>
    <div class="tablewrap">
      <table class="grid">
        <thead>
          <tr><th>İsim</th><th>Taban kategori</th><th class="num">Kullanım</th><th></th></tr>
        </thead>
        <tbody id="preset-listesi"></tbody>
      </table>
    </div>
  </section>
```

`</body>` etiketinden hemen once (mevcut `<dialog id="parola-kutu">`
bloğunun yanına) ekle:

```html
<dialog id="preset-kutu">
  <form id="preset-form">
    <h2>Yeni kategori filtresi</h2>
    <label>Filtre ismi
      <input id="preset-isim" type="text" required maxlength="64" placeholder="örn. Sınırlı E-ticaret">
    </label>
    <label>Taban kategori
      <select id="preset-kategori" required></select>
    </label>
    <label>Kalan platformlar için varsayılan
      <select id="preset-varsayilan">
        <option value="watch" selected>izle</option>
        <option value="block">engelle</option>
        <option value="deny">yönlendir</option>
        <option value="allow">izin ver</option>
      </select>
    </label>

    <div class="tablewrap">
      <table class="grid">
        <thead><tr><th>Platform</th><th>Aksiyon</th><th></th></tr></thead>
        <tbody id="preset-platformlar"></tbody>
      </table>
    </div>

    <div id="preset-hata" class="hata" hidden></div>
    <div class="dialog-dugmeler">
      <button type="button" id="preset-vazgec" class="ghost">Vazgeç</button>
      <button type="submit" id="preset-kaydet">Kaydet</button>
    </div>
  </form>
</dialog>
```

- [ ] **Step 2: `app.js`'e preset listeleme ve diyalog mantığını ekle**

`controlpanel/web/app.js`'de `yukleKurallar` fonksiyonundan sonra ekle:

```js
// ------------------------------------------------------------------- preset

let presetDizini = [];         // en son cekilen preset listesi (diyalog icin)
let presetPlatformSecim = new Map(); // servis_id -> aksiyon (diyalogda duzenlenen taslak)

async function yuklePresetler() {
  presetDizini = await getir('/api/kategori-presetleri');

  $('preset-listesi').innerHTML = presetDizini.length
    ? presetDizini.map((p) => `<tr>
        <td>${esc(p.isim)}</td>
        <td>${esc(katAd(p.taban_kategori))}</td>
        <td class="num">${sayi(p.kullanim)}</td>
        <td><button class="ghost preset-sil" data-id="${esc(p.id)}">Sil</button></td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="4">Henüz özelleştirilmiş filtre yok.</td></tr>';
}

function preskatSecenekleriDoldur() {
  const kategoriler = Object.keys(KATEGORI_ADLARI);
  $('preset-kategori').innerHTML = kategoriler
    .map((k) => `<option value="${esc(k)}">${esc(katAd(k))}</option>`).join('');
}

async function presetPlatformlariCiz() {
  const kategori = $('preset-kategori').value;
  const veri = await getir(`/api/kategoriler?kategori=${encodeURIComponent(kategori)}`);
  const servisler = (veri.servisler || []).filter((s) => s.kategori === kategori);

  $('preset-platformlar').innerHTML = servisler.length
    ? servisler.map((s) => `<tr>
        <td>${esc(s.ad)}</td>
        <td>${presetAksiyonSecici(s.id)}</td>
        <td><button type="button" class="ghost preset-genislet" data-servis="${esc(s.id)}">+</button></td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="3">Bu kategoride platform yok.</td></tr>';
}

function presetAksiyonSecici(servisId) {
  const mevcut = presetPlatformSecim.get(servisId) || '';
  const secenekler = [
    ['', 'varsayılanı kullan'],
    ['watch', 'izle'],
    ['block', 'engelle'],
    ['deny', 'yönlendir'],
    ['allow', 'izin ver'],
  ].map(([deger, etiket]) =>
    `<option value="${esc(deger)}"${deger === mevcut ? ' selected' : ''}>${esc(etiket)}</option>`
  ).join('');
  return `<select class="preset-aksiyon" data-servis="${esc(servisId)}">${secenekler}</select>`;
}
```

- [ ] **Step 3: `olaylariBagla()`'ya diyalog ve form olaylarını ekle**

`controlpanel/web/app.js`'deki `olaylariBagla()` icine, parola-kutu
bloğunun yanına ekle:

```js
  // ---------------------------------------------------- preset olusturucu
  $('preset-ac').addEventListener('click', async () => {
    $('preset-form').reset();
    $('preset-hata').hidden = true;
    presetPlatformSecim = new Map();
    preskatSecenekleriDoldur();
    await presetPlatformlariCiz().catch((e) => hata(e.message));
    $('preset-kutu').showModal();
  });

  $('preset-vazgec').addEventListener('click', () => $('preset-kutu').close());

  $('preset-kategori').addEventListener('change', () => {
    presetPlatformSecim = new Map();
    presetPlatformlariCiz().catch((e) => hata(e.message));
  });

  document.addEventListener('change', (e) => {
    const sec = e.target.closest('.preset-aksiyon');
    if (!sec) return;
    if (sec.value === '') presetPlatformSecim.delete(sec.dataset.servis);
    else presetPlatformSecim.set(sec.dataset.servis, sec.value);
  });

  $('preset-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const presetHata = (mesaj) => {
      $('preset-hata').textContent = mesaj || '';
      $('preset-hata').hidden = !mesaj;
    };
    const dugme = $('preset-kaydet');
    dugme.disabled = true;
    try {
      const girdiler = [...presetPlatformSecim.entries()]
        .map(([servis_id, aksiyon]) => ({ servis_id, aksiyon }));
      await yolla('POST', '/api/kategori-presetleri', {
        isim: $('preset-isim').value.trim(),
        taban_kategori: $('preset-kategori').value,
        varsayilan_aksiyon: $('preset-varsayilan').value,
        girdiler,
      });
      $('preset-kutu').close();
      hata(null);
      await yuklePresetler();
    } catch (err) {
      presetHata(err.message);
    } finally {
      dugme.disabled = false;
    }
  });

  document.addEventListener('click', async (e) => {
    const dugme = e.target.closest('.preset-sil');
    if (!dugme) return;
    try {
      await yolla('DELETE', `/api/kategori-presetleri/${dugme.dataset.id}`);
      hata(null);
      await yuklePresetler();
    } catch (err) {
      hata(err.message);
    }
  });
```

- [ ] **Step 4: `sekmeKur()`'da DNS sorgu kuralları yükleyicisine `yuklePresetler` ekle**

`controlpanel/web/app.js`'de Task 11'de guncellenen satiri tekrar guncelle:

```js
      } else if (dugme.dataset.tab === 'dns-kurallari') {
        Promise.all([yukleKurallar(), yukleKategoriler(), yuklePresetler()]).catch((e) => hata(e.message));
      }
```

- [ ] **Step 5: `style.css`'te diyalog düğmeleri için stil olduğunu doğrula**

`grep -n "dialog-dugmeler" controlpanel/web/style.css` — zaten
`parola-kutu` diyalogu icin tanimli oldugundan yeni stil GEREKMEZ,
`preset-kutu` da ayni sinifi kullaniyor. Eger sonuc bossa (stil yoksa),
mevcut `dialog#parola-kutu` blogunun yanina `dialog#preset-kutu` icin
esdeger genislik/padding ekle (mevcut `dialog#parola-kutu` kuralindan
kopyala, id'yi degistir).

- [ ] **Step 6: Uygulamayı elle test et**

Run: uygulamayi calistir, DNS sorgu kurallari sekmesinde "New" tıkla,
"Sınırlı E-ticaret" gibi bir isim ver, E-ticaret kategorisini sec,
AliExpress'i "engelle" yap, Kaydet'e bas. Preset listesinde gorunmeli.
Sil ile kaldirilabildigini dogrula.
Expected: preset olusturma/silme calisiyor, diyalog Vazgec ile kapaniyor.

- [ ] **Step 7: Commit**

```bash
git add controlpanel/web/index.html controlpanel/web/app.js controlpanel/web/style.css
git commit -m "panel: DNS sorgu kurallari sayfasina preset olusturucu eklendi"
```

---

## Task 13: "Filtre atama" sekmesi

**Files:**
- Modify: `controlpanel/web/index.html`
- Modify: `controlpanel/web/app.js`

**Interfaces:**
- Consumes: `GET/PUT /api/filtre-atama` (Task 9), `GET /api/kategori-presetleri` (Task 8), `KATEGORI_ADLARI` (app.js mevcut)
- Produces: yok (son UI dali)

- [ ] **Step 1: `index.html`'de Filtre atama sekmesini doldur**

Task 11'de bos birakilan `<main id="tab-filtreatama">` govdesini doldur:

```html
<!-- ---------------------------------------------------- FILTRE ATAMA (yonetici) -->
<main id="tab-filtreatama" class="tabpane" hidden>

  <section class="panelbox">
    <div class="panelbox-head">
      <h2>Filtre atama</h2>
    </div>
    <form id="atama-hedef-form" class="filtreler" autocomplete="off">
      <label>Hedef türü
        <select id="atama-tip">
          <option value="grup">Grup</option>
          <option value="cihaz">Cihaz</option>
        </select>
      </label>
      <label id="atama-grup-alani">Grup
        <select id="atama-grup">
          <option value="misafir">misafir</option>
          <option value="admin">admin</option>
          <option value="calisan">çalışan</option>
        </select>
      </label>
      <label id="atama-cihaz-alani" hidden>Cihaz
        <select id="atama-cihaz"></select>
      </label>
      <button type="submit">New</button>
    </form>
    <p class="aciklama-metni" id="atama-secili-hedef" hidden></p>
  </section>

  <section class="panelbox" id="atama-kategoriler-bolum" hidden>
    <div class="panelbox-head">
      <h2>Kategori filtreleri</h2>
    </div>
    <div class="tablewrap">
      <table class="grid">
        <thead><tr><th>Kategori</th><th>Filtre</th></tr></thead>
        <tbody id="atama-listesi"></tbody>
      </table>
    </div>
  </section>

</main>
```

- [ ] **Step 2: `app.js`'e Filtre atama sekmesi mantığını ekle**

`controlpanel/web/app.js`'de `yuklePresetler` fonksiyonundan sonra ekle:

```js
// --------------------------------------------------------------- filtre atama

let atamaHedef = null; // {kapsam_tipi, kapsam} -- "New" secildikten sonra dolar

async function atamaCihazSecenekleriniDoldur() {
  const cihazlar = await getir(`/api/devices?range=${encodeURIComponent(pencere())}`);
  $('atama-cihaz').innerHTML = cihazlar
    .map((d) => `<option value="${esc(d.client_ip)}">${esc(cihazGoster(d.client_ip))}</option>`).join('');
}

async function atamaHedefiUygula(kapsamTipi, kapsam) {
  atamaHedef = { kapsam_tipi: kapsamTipi, kapsam };
  $('atama-secili-hedef').hidden = false;
  $('atama-secili-hedef').textContent =
    `Şu an düzenlenen: ${kapsamTipi === 'grup' ? 'grup' : 'cihaz'} — ${kapsam}`;
  $('atama-kategoriler-bolum').hidden = false;
  await atamaKategorileriCiz();
}

async function atamaKategorileriCiz() {
  if (!atamaHedef) return;
  const p = new URLSearchParams({ kapsam_tipi: atamaHedef.kapsam_tipi, kapsam: atamaHedef.kapsam });
  const atamalar = await getir('/api/filtre-atama?' + p.toString());
  const atamaMap = new Map(atamalar.map((a) => [a.kategori, a.preset_id]));

  if (!presetDizini.length) presetDizini = await getir('/api/kategori-presetleri');

  const kategoriler = Object.keys(KATEGORI_ADLARI);
  $('atama-listesi').innerHTML = kategoriler.map((k) => {
    const buKategorininPresetleri = presetDizini.filter((p) => p.taban_kategori === k);
    const mevcut = atamaMap.get(k) || '';
    const secenekler = ['<option value="">varsayılan (izleniyor)</option>']
      .concat(buKategorininPresetleri.map((p) =>
        `<option value="${esc(p.id)}"${String(p.id) === String(mevcut) ? ' selected' : ''}>${esc(p.isim)}</option>`))
      .join('');
    return `<tr>
      <td>${esc(katAd(k))}</td>
      <td><select class="politika atama-preset" data-kategori="${esc(k)}">${secenekler}</select></td>
    </tr>`;
  }).join('');
}

async function atamaUygula(kategori, presetId) {
  await yolla('PUT', '/api/filtre-atama', {
    kapsam_tipi: atamaHedef.kapsam_tipi,
    kapsam: atamaHedef.kapsam,
    kategori,
    preset_id: presetId === '' ? null : Number(presetId),
  });
}
```

- [ ] **Step 3: `olaylariBagla()`'ya Filtre atama olaylarını ekle**

`controlpanel/web/app.js`'deki `olaylariBagla()` icine ekle:

```js
  // -------------------------------------------------------- filtre atama
  $('atama-tip').addEventListener('change', () => {
    const cihazMi = $('atama-tip').value === 'cihaz';
    $('atama-grup-alani').hidden = cihazMi;
    $('atama-cihaz-alani').hidden = !cihazMi;
    if (cihazMi) atamaCihazSecenekleriniDoldur().catch((e) => hata(e.message));
  });

  $('atama-hedef-form').addEventListener('submit', (e) => {
    e.preventDefault();
    const kapsamTipi = $('atama-tip').value;
    const kapsam = kapsamTipi === 'grup' ? $('atama-grup').value : $('atama-cihaz').value;
    if (!kapsam) return;
    atamaHedefiUygula(kapsamTipi, kapsam).catch((err) => hata(err.message));
  });

  document.addEventListener('change', (e) => {
    const sec = e.target.closest('.atama-preset');
    if (!sec) return;
    atamaUygula(sec.dataset.kategori, sec.value).catch((err) => hata(err.message));
  });
```

- [ ] **Step 4: `sekmeKur()`'a Filtre atama yükleyicisini ekle**

`controlpanel/web/app.js`'deki `sekmeKur()`'u guncelle (Task 11'de eklenen
yorum satirinin yerine):

```js
      } else if (dugme.dataset.tab === 'filtreatama') {
        atamaCihazSecenekleriniDoldur().catch((e) => hata(e.message));
        if (!presetDizini.length) {
          getir('/api/kategori-presetleri').then((p) => { presetDizini = p; }).catch((e) => hata(e.message));
        }
      }
```

- [ ] **Step 5: Uygulamayı elle test et**

Run: uygulamayi calistir, DNS sorgu kurallari sekmesinde bir preset
olustur (Task 12'deki gibi), Filtre atama sekmesine git, "Grup: misafir"
sec, New'e bas — kategori listesi gorunmeli, olusturdugun preset
E-ticaret satirinin dropdown'inda cikmali. Sec, sayfayi yenile
(atama-hedef-form'u tekrar doldurup New'e bas), secimin korundugunu
dogrula.
Expected: atama kalici, "varsayilan (izleniyor)"'a geri donunce atama
API'den de kalkiyor (`GET /api/filtre-atama` bos donuyor).

- [ ] **Step 6: Tüm proje testlerini son kez çalıştır**

Run: `go build ./... && go test ./... -count=1 && go vet ./... && gofmt -l .`
Expected: derleme hatasi yok, tum testler PASS, vet/gofmt temiz

- [ ] **Step 7: Commit**

```bash
git add controlpanel/web/index.html controlpanel/web/app.js
git commit -m "panel: Filtre atama sekmesi (grup/cihaz -> kategori -> preset)"
```

- [ ] **Step 8: `hakem-panel` ile son inceleme iste**

Tum UI yuzeyi tamamlandi. `hakem-panel` agent'ini
`controlpanel/web/index.html`, `controlpanel/web/app.js`,
`controlpanel/web/style.css` uzerinde son kez calistir; bulgular varsa
duzelt ve ayri bir commit ekle. Ardindan
`superpowers:finishing-a-development-branch` ile dalin nasil
entegre edilecegine (PR / merge / vs.) karar ver.

---

## Self-Review Notları (bu plan yazılırken kontrol edildi)

- **Spec kapsama:** design.md §2 (veri modeli) -> Task 1-4; §4 (dnsfilter) ->
  Task 5-6; §5 (arayuz+API) -> Task 7-13. Tum bolumler bir Task'a bagli.
- **Tip tutarlılığı:** `Preset`/`PresetGirdi`/`PresetAtama` alan adlari
  Task 3-4-8-9 arasinda ayni; `FiltreDurumu` alan adlari Task 5-6 arasinda
  ayni; JS tarafinda `atama-preset`/`cihazgrup`/`kat-politika` sinif
  adlari tanim (Task 10/12/13) ile kullanim (`olaylariBagla` delegasyonu)
  arasinda eslesiyor.
- **Doğrulanmış (tahmin değil):** bu planı yazarken gerçek kaynak kod
  okunarak şu noktalar netleştirildi, executor'ın ayrıca araştırmasına
  gerek yok: `controlpanel` paketindeki handler testleri mux/CSRF/oturum
  KULLANMIYOR, `handleX(rec, r)` doğrudan çağrılıyor (bkz.
  `controlpanel/kural_test.go`); yetkilendirme TEK merkezi tabloda
  (`controlpanel/mux_test.go:84` `TestBuildMuxYetkiTablosu`) test
  ediliyor, Task 7/8/9 buna satır ekliyor; `test.ResponseWriter.RemoteIP`
  gerçek bir alan (coredns@v1.14.6/plugin/test/responsewriter.go:14);
  `dnsfilter/setup_test.go`'da `kurallariYukle`/`state.Store()` için
  önceden HİÇBİR test yoktu, Task 6 kendi `TestMain`'ini kuruyor
  (`controlpanel/api_test.go:32` ile aynı desen); `storage.Device` ve
  `Devices()` storage/store.go:641-694'te.
- Task 4'teki `aliexpress`/`amazon` servis id'leri de doğrulandı:
  `storage/kategoriler.json:76,82`'de `kategori: "e_ticaret"` ile
  gömülü, `KategorileriTohumla()` bunları yükler — testler ek değişiklik
  gerektirmeden çalışır.

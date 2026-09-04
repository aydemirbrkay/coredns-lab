# Zaman Planları (M6 Zamanlama) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** Kategori/servis filtrelerinin yalnızca belirli gün+saat aralığında aktif olmasını sağlayan bir zaman planı (schedule) sistemi eklemek — kategori-seviyeli atamalar VE preset içi servis istisnaları için, mevcut özgüllük kademesini bozmadan.

**Architecture:** Yeni `zaman_planlari`/`zaman_plani_araliklari`/`zaman_plani_uyeleri` tabloları + `politika_kurallari`/`preset_atamalari`/`kategori_preset_girdileri`'ye nullable `zaman_plani_id`. Karar motoru (`dnsfilter/filter.go`) yalnızca TEK bir noktada ("kural şu an aktif mi") genişler; özgüllük kademesi (tekil>benzeri>servis>kategori) değişmez, plansız/pasif kurallar "eşleşme yok" sayılıp bir alt katmana düşer. Preset materyalizasyonu (`storage/preset.go`) atamanın ve girdilerin `zaman_plani_id`'sini `politika_kurallari`'ya kopyalar.

**Tech Stack:** Go (storage/dnsfilter/controlpanel paketleri), SQLite (modernc.org/sqlite), vanilla JS/HTML panel.

**Spec:** `docs/superpowers/specs/2026-09-04-zaman-planlari-design.md` — bu plan spec'in argümanı, spec bağlayıcı otorite; her görev spec'in ilgili bölümüne atıfta bulunur.

## Global Constraints

- Saat dilimi: `time.LoadLocation("Europe/Istanbul")` — sunucunun kendi saat dilimi ne olursa olsun.
- Gün kısaltmaları TAM OLARAK: `pzt, sal, car, per, cum, cmt, paz` (Türkçe, aksansız, küçük harf).
- `tur` değerleri TAM OLARAK: `"tekil"`, `"birlesik"` — `"grup"` KULLANILMAZ (mevcut `kapsam_tipi='grup'` ile çakışmasın diye, bkz. spec "Adlandırma notu").
- Bakım penceresi: `03:00`–`05:00` (dakika cinsinden 180–300) — yeni `zaman_plani_araliklari` satırlarıyla çakışan aralıklar reddedilir.
- İç içe birleşik plan YASAK: bir birleşik planın üyesi yalnızca `tur='tekil'` olabilir.
- Hiçbir mevcut CHECK kısıtına yeni değer EKLENMİYOR (yalnızca nullable `ADD COLUMN`) — bu yüzden 12 adımlı SQLite rebuild GEREKMİYOR, yalnızca `storage/store.go:eslemeSutununuEkle` deseni (idempotent `PRAGMA table_info` kontrolü + `ALTER TABLE ADD COLUMN`) 3 kez tekrarlanır.
- Her görev sonunda: `go build ./... && go vet ./... && go test ./...` (panel görevlerinde ayrıca `node --check controlpanel/web/app.js`).
- Worktree KULLANILMIYOR — bu oturumun tüm önceki işi gibi doğrudan `main` branch üzerinde, TDD ile (önce başarısız test, sonra minimal kod).

---

## File Structure

- **Create `storage/zamanplani.go`** — `ZamanPlani`/`ZamanAraligi` tipleri, `AktifMi`, gün/saat ayrıştırma yardımcıları, tüm CRUD (`ZamanPlaniOlustur`/`Guncelle`/`Sil`/`ZamanPlanlari`/`ZamanPlanlariHaritasi`), bakım penceresi doğrulaması.
- **Create `storage/zamanplani_test.go`**
- **Modify `storage/schema.sql`** — 3 yeni tablo (Task 1).
- **Modify `storage/store.go`** — 3 yeni idempotent `ADD COLUMN` göçü + `Open()`'a kayıt (Task 3).
- **Modify `storage/store_test.go`** — göç testleri (Task 3).
- **Modify `storage/politika.go`** — `Kural.ZamanPlaniID` alanı, `Kurallar()` SELECT genişlemesi (Task 3).
- **Modify `storage/preset.go`** — `PresetAtama.ZamanPlaniID`, `PresetGirdi.ZamanPlaniID`, `presetGirdileri`/`PresetAtamalari` SELECT genişlemesi, `materyalizeEt` imza+gövde genişlemesi, `AtamaYap`/`PresetGuncelle` çağrı güncellemesi (Task 5).
- **Modify `storage/preset_test.go`** — materyalizasyon testleri (Task 5).
- **Modify `dnsfilter/filter.go`** — `FiltreDurumu.ZamanPlanlari` alanı, `bosGlobalDurum`, `kuralZamanAktif`, `cozumleKapsamda` sarmalama (Task 4).
- **Modify `dnsfilter/setup.go`** — `kurallariYukle`'de `ZamanPlanlariHaritasi()` yüklemesi (Task 4).
- **Create `dnsfilter/zamanplani_test.go`** — Instagram/Sosyal-medya uçtan uca senaryosu (Task 4).
- **Create `controlpanel/zamanplani.go`** — `GET/POST/PUT/DELETE /api/zaman-planlari` handler'ları (Task 6).
- **Create `controlpanel/zamanplani_test.go`** (Task 6).
- **Modify `controlpanel/setup.go`** — yeni rotaların kaydı (Task 6).
- **Modify `controlpanel/atama.go`** — `handleFiltreAtamaYaz` gövdesine opsiyonel `zaman_plani_id` (Task 6).
- **Modify `controlpanel/preset.go`** — `presetGovde`/`presetYaniti` ve girdi tipine opsiyonel `zaman_plani_id` (Task 6).
- **Modify `controlpanel/web/index.html`** — yeni "Zaman planları" sekmesi + 📆 UI (Task 7).
- **Modify `controlpanel/web/app.js`** — yeni sekmenin mantığı + 📆 seçiciler (Task 7).

---

### Task 1: Veri modeli — `ZamanPlani`/`ZamanAraligi` tipleri ve `AktifMi`

**Files:**
- Create: `storage/zamanplani.go`
- Create: `storage/zamanplani_test.go`
- Modify: `storage/schema.sql`

**Interfaces:**
- Produces: `type ZamanPlani struct{ ID int64; Isim string; Tur string; Araliklar []ZamanAraligi; Uyeler []int64 }`, `type ZamanAraligi struct{ Gunler []string; Baslangic string; Bitis string }`, `const TurTekil = "tekil"`, `const TurBirlesik = "birlesik"`, `func (p ZamanPlani) AktifMi(simdi time.Time) bool` — bu iterasyonda saf, DB'siz mantık; Task 2 CRUD'u üstüne kurar.

- [x] **Step 1: Şemaya 3 yeni tablo ekle**

`storage/schema.sql` dosyasının sonuna (mevcut `kesif_durum` tablosundan sonra) ekle:

```sql
-- M6 zamanlama: adlandirilmis, yeniden kullanilabilir zaman planlari.
-- tur='tekil': coklu gun secimi + TEK saat araligi (zaman_plani_araliklari).
-- tur='birlesik': birden fazla tekil planin birlesimi (zaman_plani_uyeleri,
-- OR semantigi). "grup" DEGIL "birlesik" -- kapsam_tipi='grup' (cihaz
-- gruplari) ile ayni kelimeyi paylasip karismasin diye (bkz.
-- docs/superpowers/specs/2026-09-04-zaman-planlari-design.md).
CREATE TABLE IF NOT EXISTS zaman_planlari (
    id   INTEGER PRIMARY KEY AUTOINCREMENT,
    isim TEXT NOT NULL,
    tur  TEXT NOT NULL CHECK(tur IN ('tekil','birlesik'))
);

CREATE TABLE IF NOT EXISTS zaman_plani_araliklari (
    plan_id   INTEGER NOT NULL REFERENCES zaman_planlari(id),
    gunler    TEXT NOT NULL,
    baslangic TEXT NOT NULL,
    bitis     TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_zaman_plani_araliklari_plan
    ON zaman_plani_araliklari(plan_id);

CREATE TABLE IF NOT EXISTS zaman_plani_uyeleri (
    birlesik_id INTEGER NOT NULL REFERENCES zaman_planlari(id),
    uye_id      INTEGER NOT NULL REFERENCES zaman_planlari(id)
);
CREATE INDEX IF NOT EXISTS idx_zaman_plani_uyeleri_birlesik
    ON zaman_plani_uyeleri(birlesik_id);
```

- [x] **Step 2: Türleri ve saf yardımcıları yaz (test önce)**

`storage/zamanplani_test.go`:

```go
package storage

import (
	"testing"
	"time"
)

func istanbulZamani(t *testing.T, isoBenzeri string) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Istanbul")
	if err != nil {
		t.Fatalf("Europe/Istanbul yuklenemedi: %v", err)
	}
	// isoBenzeri: "2026-09-07 12:30" (Pazartesi), "2006-01-02 15:04" bicimi.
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
		ad     string
		zaman  string
		aktif  bool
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
// YUKLEME ANINDA (ZamanPlanlariHaritasi, bkz. Task 2) uyelerinin
// araliklarinin BIRLESIMIYLE ONCEDEN DOLDURULUR -- AktifMi'nin kendisi
// tekil/birlesik ayrimi yapmaz, ikisi icin de AYNI "Araliklar'imdan
// herhangi biri aktif mi" mantigini kullanir.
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
```

- [x] **Step 2: Testi çalıştır, başarısız olduğunu doğrula**

Çalıştır: `go test ./storage/... -run TestZamanPlani -v`
Beklenen: derleme hatası (`ZamanAraligi`/`ZamanPlani`/`TurTekil`/`TurBirlesik` tanımsız).

- [x] **Step 3: `storage/zamanplani.go` — türler + saf mantığı yaz**

```go
// M6 zamanlama: adlandirilmis, yeniden kullanilabilir zaman planlari.
// Referans: FortiGate'in "Recurring Schedule" + "Schedule Group" modeli,
// Turkiye gunleri/saat dilimine uyarlanmis (bkz.
// docs/superpowers/specs/2026-09-04-zaman-planlari-design.md).
package storage

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	TurTekil    = "tekil"
	TurBirlesik = "birlesik"
)

// ZamanPlani, adlandirilmis bir zaman plani.
//
// Araliklar: yalniz tur=tekil icin DOLU -- CRUD'dan (ZamanPlanlari)
// donerken KENDI aralik satirlarini tasir; DNS karar motoruna yuklenirken
// (ZamanPlanlariHaritasi) tur=birlesik planlar icin de bu alan uyelerin
// araliklarinin BIRLESIMIYLE doldurulur (bkz. AktifMi yorumu).
//
// Uyeler: yalniz tur=birlesik icin ve yalniz CRUD (ZamanPlanlari)
// donerken DOLU -- panelin "bu birlesik plan sunlardan olusuyor"
// gosterimi icin. ZamanPlanlariHaritasi bu alani doldurmaz (AktifMi ona
// bakmiyor).
type ZamanPlani struct {
	ID        int64          `json:"id"`
	Isim      string         `json:"isim"`
	Tur       string         `json:"tur"`
	Araliklar []ZamanAraligi `json:"araliklar,omitempty"`
	Uyeler    []int64        `json:"uyeler,omitempty"`
}

// ZamanAraligi, bir tekil planin coklu gun secimi + tek saat araligi.
type ZamanAraligi struct {
	Gunler    []string `json:"gunler"`
	Baslangic string   `json:"baslangic"`
	Bitis     string   `json:"bitis"`
}

var (
	ErrZamanPlaniYok        = errors.New("zaman plani bulunamadi")
	ErrZamanPlaniKullanimda = errors.New("zaman plani en az bir yerde kullaniliyor")
)

// gunKisaltmalari, time.Weekday sirasiyla (Pazar=0) Turkce kisaltmalar.
var gunKisaltmalari = [7]string{"paz", "pzt", "sal", "car", "per", "cum", "cmt"}

func gunKisaltmasi(g time.Weekday) string { return gunKisaltmalari[g] }

func gunlerdeVarMi(gunler []string, aranan string) bool {
	for _, g := range gunler {
		if g == aranan {
			return true
		}
	}
	return false
}

// dakikayaCevir, "HH:MM" bicimini gun-ici dakikaya (0-1439) cevirir.
func dakikayaCevir(hhmm string) (int, error) {
	parcalar := strings.Split(hhmm, ":")
	if len(parcalar) != 2 {
		return 0, fmt.Errorf("gecersiz saat bicimi: %q", hhmm)
	}
	saat, err1 := strconv.Atoi(parcalar[0])
	dakika, err2 := strconv.Atoi(parcalar[1])
	if err1 != nil || err2 != nil || saat < 0 || saat > 23 || dakika < 0 || dakika > 59 {
		return 0, fmt.Errorf("gecersiz saat bicimi: %q", hhmm)
	}
	return saat*60 + dakika, nil
}

// aktifMi, verilen zaman (Europe/Istanbul'a cevrilmis) icin bu tek
// araligin aktif olup olmadigini soyler.
//
// GECE YARISINI SARAN ARALIKLAR (baslangic > bitis, orn. 22:00-06:00):
// gun listesi araligin BASLADIGI gune gore kontrol edilir. Bu yuzden iki
// ayri kontrol var: (1) BUGUN gun listesindeyse VE simdi baslangictan
// sonraysa (aksam kismi), (2) DUN gun listesindeyse VE simdi bitisten
// onceyse (sabaha sarkan kisim) -- boylece "Cuma 22:00-06:00" kullanicisi
// gun listesine ayrica "Cumartesi" eklemek ZORUNDA KALMAZ.
func (a ZamanAraligi) aktifMi(simdi time.Time) bool {
	bDk, err1 := dakikayaCevir(a.Baslangic)
	eDk, err2 := dakikayaCevir(a.Bitis)
	if err1 != nil || err2 != nil {
		return false
	}
	simdiDk := simdi.Hour()*60 + simdi.Minute()
	sariyor := bDk > eDk

	bugun := gunKisaltmasi(simdi.Weekday())
	if gunlerdeVarMi(a.Gunler, bugun) {
		if !sariyor {
			if simdiDk >= bDk && simdiDk < eDk {
				return true
			}
		} else if simdiDk >= bDk {
			return true
		}
	}
	if sariyor {
		dun := gunKisaltmasi(simdi.Add(-24 * time.Hour).Weekday())
		if gunlerdeVarMi(a.Gunler, dun) && simdiDk < eDk {
			return true
		}
	}
	return false
}

// AktifMi, plan icindeki araliklardan HERHANGI BIRI aktifse true doner.
//
// tur=tekil VE tur=birlesik icin AYNI mantik: birlesik planlar
// ZamanPlanlariHaritasi tarafindan yuklenirken Araliklar alanlari
// uyelerinin BIRLESIMIYLE (OR semantigi, FortiGate'teki schedule group
// birlesimiyle ayni) onceden doldurulur -- burada ayrica tur kontrolu ya
// da uye cozumlemesi GEREKMEZ.
func (p ZamanPlani) AktifMi(simdi time.Time) bool {
	for _, a := range p.Araliklar {
		if a.aktifMi(simdi) {
			return true
		}
	}
	return false
}
```

- [x] **Step 4: Testi çalıştır, geçtiğini doğrula**

Çalıştır: `go test ./storage/... -run TestZamanPlani -v`
Beklenen: PASS (5 test fonksiyonu, alt testleriyle).

- [x] **Step 5: Commit**

```bash
git add storage/schema.sql storage/zamanplani.go storage/zamanplani_test.go
git commit -m "storage: zaman plani veri modeli ve AktifMi mantigi ekle"
```

---

### Task 2: Zaman planı CRUD + bakım penceresi doğrulaması

**Files:**
- Modify: `storage/zamanplani.go`
- Modify: `storage/zamanplani_test.go`

**Interfaces:**
- Consumes: Task 1'in `ZamanPlani`/`ZamanAraligi`/`ErrZamanPlaniYok`/`ErrZamanPlaniKullanimda`/`dakikayaCevir`.
- Produces: `func (s *Store) ZamanPlaniOlustur(p ZamanPlani) (int64, error)`, `func (s *Store) ZamanPlaniGuncelle(id int64, p ZamanPlani) error`, `func (s *Store) ZamanPlaniSil(id int64) error`, `func (s *Store) ZamanPlanlari() ([]ZamanPlani, error)`, `func (s *Store) ZamanPlanlariHaritasi() (map[int64]ZamanPlani, error)` — Task 4 (dnsfilter) ve Task 6 (API) bunlara dayanır.

- [x] **Step 1: Bakım penceresi + CRUD testlerini yaz**

`storage/zamanplani_test.go`'ya ekle:

```go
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
```

Not: `errors` paketi zaten test dosyasında import edilmemişse ekle (`"errors"`).

- [x] **Step 2: Testleri çalıştır, başarısız olduklarını doğrula**

Çalıştır: `go test ./storage/... -run TestZamanPlani -v`
Beklenen: derleme hatası (CRUD fonksiyonları tanımsız).

- [x] **Step 3: CRUD'u ve bakım penceresi doğrulamasını yaz**

`storage/zamanplani.go`'ya ekle (dosyanın sonuna):

```go
// bakimPenceresiBaslangicDk / bakimPenceresiBitisDk: kesifZamanlayiciBaslat
// (03:00) ve katalogZamanlayiciBaslat (04:00) icin guvenli tampon --
// docs/superpowers/specs/2026-09-04-zaman-planlari-design.md, "Bakim
// penceresi dogrulamasi".
const (
	bakimPenceresiBaslangicDk = 3 * 60
	bakimPenceresiBitisDk     = 5 * 60
)

// araliklarCakisiyorMu, iki (muhtemelen gece yarisini saran) dakika
// araligi [b1,e1) ve [b2,e2) kesisiyor mu soyler. b2<e2 varsayilir
// (bakim penceresi hic sarmiyor).
func araliklarCakisiyorMu(b1, e1, b2, e2 int) bool {
	if b1 < e1 {
		return b1 < e2 && e1 > b2
	}
	return b1 < e2 || e1 > b2
}

// araligiDogrula, bir ZamanAraligi'nin gun/saat alanlarini ve bakim
// penceresiyle cakismadigini kontrol eder.
func araligiDogrula(a ZamanAraligi) error {
	if len(a.Gunler) == 0 {
		return errors.New("en az bir gun secilmeli")
	}
	gecerliGun := map[string]bool{}
	for _, g := range gunKisaltmalari {
		gecerliGun[g] = true
	}
	for _, g := range a.Gunler {
		if !gecerliGun[g] {
			return fmt.Errorf("gecersiz gun: %q", g)
		}
	}
	bDk, err := dakikayaCevir(a.Baslangic)
	if err != nil {
		return fmt.Errorf("baslangic: %w", err)
	}
	eDk, err := dakikayaCevir(a.Bitis)
	if err != nil {
		return fmt.Errorf("bitis: %w", err)
	}
	if bDk == eDk {
		return errors.New("baslangic ve bitis ayni olamaz")
	}
	if araliklarCakisiyorMu(bDk, eDk, bakimPenceresiBaslangicDk, bakimPenceresiBitisDk) {
		return errors.New("bakim penceresiyle (03:00-05:00) cakisan bir zaman plani olusturulamaz")
	}
	return nil
}

// ZamanPlaniOlustur, yeni bir plan yazar (tekil: araliklarla, birlesik:
// uyelerle).
func (s *Store) ZamanPlaniOlustur(p ZamanPlani) (int64, error) {
	if s == nil || s.db == nil {
		return 0, ErrVeritabaniYok
	}
	if err := planiDogrula(s, p); err != nil {
		return 0, err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("islem baslatilamadi: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	sonuc, err := tx.Exec(`INSERT INTO zaman_planlari (isim, tur) VALUES (?,?)`, p.Isim, p.Tur)
	if err != nil {
		return 0, fmt.Errorf("plan yazilamadi: %w", err)
	}
	id, err := sonuc.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("plan id alinamadi: %w", err)
	}

	if err := planIcerigiYazTx(tx, id, p); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("islem tamamlanamadi: %w", err)
	}
	return id, nil
}

// planiDogrula, tur'a gore araliklari/uyeleri dogrular; birlesik
// uyelerinin GERCEKTEN tur=tekil oldugunu kontrol eder (ic ice birlesik
// yasagi).
func planiDogrula(s *Store, p ZamanPlani) error {
	if strings.TrimSpace(p.Isim) == "" {
		return errors.New("plan ismi bos olamaz")
	}
	switch p.Tur {
	case TurTekil:
		if len(p.Araliklar) == 0 {
			return errors.New("tekil plan en az bir aralik icermeli")
		}
		for _, a := range p.Araliklar {
			if err := araligiDogrula(a); err != nil {
				return err
			}
		}
	case TurBirlesik:
		if len(p.Uyeler) == 0 {
			return errors.New("birlesik plan en az bir uye icermeli")
		}
		for _, uyeID := range p.Uyeler {
			var uyeTur string
			err := s.db.QueryRow(`SELECT tur FROM zaman_planlari WHERE id = ?`, uyeID).Scan(&uyeTur)
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: uye id=%d", ErrZamanPlaniYok, uyeID)
			}
			if err != nil {
				return fmt.Errorf("uye plani okunamadi: %w", err)
			}
			if uyeTur != TurTekil {
				return fmt.Errorf("birlesik planin uyesi tekil olmali (id=%d, tur=%q)", uyeID, uyeTur)
			}
		}
	default:
		return fmt.Errorf("gecersiz tur: %q", p.Tur)
	}
	return nil
}

func planIcerigiYazTx(tx *sql.Tx, planID int64, p ZamanPlani) error {
	if p.Tur == TurTekil {
		for _, a := range p.Araliklar {
			if _, err := tx.Exec(
				`INSERT INTO zaman_plani_araliklari (plan_id, gunler, baslangic, bitis) VALUES (?,?,?,?)`,
				planID, strings.Join(a.Gunler, ","), a.Baslangic, a.Bitis); err != nil {
				return fmt.Errorf("aralik yazilamadi: %w", err)
			}
		}
		return nil
	}
	for _, uyeID := range p.Uyeler {
		if _, err := tx.Exec(
			`INSERT INTO zaman_plani_uyeleri (birlesik_id, uye_id) VALUES (?,?)`,
			planID, uyeID); err != nil {
			return fmt.Errorf("uye yazilamadi: %w", err)
		}
	}
	return nil
}

// ZamanPlaniGuncelle, var olan bir planin alanlarini VE icerigini
// (araliklar/uyeler) tumuyle degistirir -- PresetGuncelle ile ayni
// desen: eski icerik silinip yenisi yazilir.
func (s *Store) ZamanPlaniGuncelle(id int64, p ZamanPlani) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}
	if err := planiDogrula(s, p); err != nil {
		return err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("islem baslatilamadi: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	sonuc, err := tx.Exec(`UPDATE zaman_planlari SET isim = ?, tur = ? WHERE id = ?`, p.Isim, p.Tur, id)
	if err != nil {
		return fmt.Errorf("plan guncellenemedi: %w", err)
	}
	n, err := sonuc.RowsAffected()
	if err != nil {
		return fmt.Errorf("plan guncellenemedi: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: id=%d", ErrZamanPlaniYok, id)
	}

	if _, err := tx.Exec(`DELETE FROM zaman_plani_araliklari WHERE plan_id = ?`, id); err != nil {
		return fmt.Errorf("eski araliklar silinemedi: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM zaman_plani_uyeleri WHERE birlesik_id = ?`, id); err != nil {
		return fmt.Errorf("eski uyeler silinemedi: %w", err)
	}
	if err := planIcerigiYazTx(tx, id, p); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("islem tamamlanamadi: %w", err)
	}
	return nil
}

// ZamanPlaniSil, kullanimda OLMAYAN bir plani siler -- ErrPresetKullanimda
// ile ayni desen (bkz. storage/preset.go PresetSil). "Kullanimda" UC
// yerde kontrol edilir: baska bir birlesik planin uyesi, ya da
// politika_kurallari/preset_atamalari/kategori_preset_girdileri'nde
// referansi olan bir satir.
func (s *Store) ZamanPlaniSil(id int64) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("islem baslatilamadi: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	kullanim := 0
	for _, sorgu := range []string{
		`SELECT COUNT(*) FROM zaman_plani_uyeleri WHERE uye_id = ?`,
		`SELECT COUNT(*) FROM politika_kurallari WHERE zaman_plani_id = ?`,
		`SELECT COUNT(*) FROM preset_atamalari WHERE zaman_plani_id = ?`,
		`SELECT COUNT(*) FROM kategori_preset_girdileri WHERE zaman_plani_id = ?`,
	} {
		var sayi int
		if err := tx.QueryRow(sorgu, id).Scan(&sayi); err != nil {
			return fmt.Errorf("kullanim sayisi okunamadi: %w", err)
		}
		kullanim += sayi
	}
	if kullanim > 0 {
		return fmt.Errorf("%w: %d yerde", ErrZamanPlaniKullanimda, kullanim)
	}

	if _, err := tx.Exec(`DELETE FROM zaman_plani_araliklari WHERE plan_id = ?`, id); err != nil {
		return fmt.Errorf("araliklar silinemedi: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM zaman_plani_uyeleri WHERE birlesik_id = ?`, id); err != nil {
		return fmt.Errorf("uyeler silinemedi: %w", err)
	}
	sonuc, err := tx.Exec(`DELETE FROM zaman_planlari WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("plan silinemedi: %w", err)
	}
	n, err := sonuc.RowsAffected()
	if err != nil {
		return fmt.Errorf("plan silinemedi: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: id=%d", ErrZamanPlaniYok, id)
	}

	return tx.Commit()
}

// ZamanPlanlari, TUM planlari (tekil: kendi araliklariyla, birlesik: uye
// id listesiyle) doner -- panelin "Zaman planlari" ekrani icin.
func (s *Store) ZamanPlanlari() ([]ZamanPlani, error) {
	if s == nil || s.db == nil {
		return nil, ErrVeritabaniYok
	}
	satirlar, err := s.db.Query(`SELECT id, isim, tur FROM zaman_planlari ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("planlar okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []ZamanPlani
	for satirlar.Next() {
		var p ZamanPlani
		if err := satirlar.Scan(&p.ID, &p.Isim, &p.Tur); err != nil {
			return nil, fmt.Errorf("plan cozulemedi: %w", err)
		}
		out = append(out, p)
	}
	if err := satirlar.Err(); err != nil {
		return nil, err
	}

	for i := range out {
		if out[i].Tur == TurTekil {
			araliklar, err := s.planAraliklariOku(out[i].ID)
			if err != nil {
				return nil, err
			}
			out[i].Araliklar = araliklar
		} else {
			uyeler, err := s.planUyeleriOku(out[i].ID)
			if err != nil {
				return nil, err
			}
			out[i].Uyeler = uyeler
		}
	}
	return out, nil
}

func (s *Store) planAraliklariOku(planID int64) ([]ZamanAraligi, error) {
	satirlar, err := s.db.Query(
		`SELECT gunler, baslangic, bitis FROM zaman_plani_araliklari WHERE plan_id = ?`, planID)
	if err != nil {
		return nil, fmt.Errorf("araliklar okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []ZamanAraligi
	for satirlar.Next() {
		var gunlerCSV string
		var a ZamanAraligi
		if err := satirlar.Scan(&gunlerCSV, &a.Baslangic, &a.Bitis); err != nil {
			return nil, fmt.Errorf("aralik cozulemedi: %w", err)
		}
		a.Gunler = strings.Split(gunlerCSV, ",")
		out = append(out, a)
	}
	return out, satirlar.Err()
}

func (s *Store) planUyeleriOku(birlesikID int64) ([]int64, error) {
	satirlar, err := s.db.Query(
		`SELECT uye_id FROM zaman_plani_uyeleri WHERE birlesik_id = ?`, birlesikID)
	if err != nil {
		return nil, fmt.Errorf("uyeler okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []int64
	for satirlar.Next() {
		var uyeID int64
		if err := satirlar.Scan(&uyeID); err != nil {
			return nil, fmt.Errorf("uye cozulemedi: %w", err)
		}
		out = append(out, uyeID)
	}
	return out, satirlar.Err()
}

// ZamanPlanlariHaritasi, DNS karar motoruna (dnsfilter) yuklenecek
// haritayi doner -- tur=birlesik planlarin Araliklar alani UYELERININ
// BIRLESIMIYLE ONCEDEN DOLDURULUR (bkz. ZamanPlani.AktifMi yorumu), boylece
// sicak yolda tek-argumanli AktifMi(simdi) tur ayrimi yapmadan calisir.
func (s *Store) ZamanPlanlariHaritasi() (map[int64]ZamanPlani, error) {
	planlar, err := s.ZamanPlanlari()
	if err != nil {
		return nil, err
	}
	harita := make(map[int64]ZamanPlani, len(planlar))
	for _, p := range planlar {
		harita[p.ID] = p
	}
	for id, p := range harita {
		if p.Tur != TurBirlesik {
			continue
		}
		var flattened []ZamanAraligi
		for _, uyeID := range p.Uyeler {
			if uye, ok := harita[uyeID]; ok {
				flattened = append(flattened, uye.Araliklar...)
			}
		}
		p.Araliklar = flattened
		harita[id] = p
	}
	return harita, nil
}
```

Step 3'teki `planiDogrula`, `sql.ErrNoRows` ve `strings.TrimSpace` kullandığı için `storage/zamanplani.go`'nun en üstündeki `import` bloğunu (Task 1, Step 3'te yazılan haliyle) şu hale getir:

```go
import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)
```

- [x] **Step 4: Testleri çalıştır, geçtiklerini doğrula**

Çalıştır: `go test ./storage/... -run TestZamanPlani -v`
Beklenen: PASS (tüm alt testler).

- [x] **Step 5: Tüm proje testlerini çalıştır (regresyon kontrolü)**

Çalıştır: `go build ./... && go vet ./... && go test ./...`
Beklenen: tüm paketler PASS.

- [x] **Step 6: Commit**

```bash
git add storage/zamanplani.go storage/zamanplani_test.go
git commit -m "storage: zaman plani CRUD + bakim penceresi dogrulamasi ekle"
```

---

### Task 3: Şema göçü — `zaman_plani_id` sütunları + `Kural`/`PresetAtama`/`PresetGirdi` genişlemesi

**Files:**
- Modify: `storage/store.go`
- Modify: `storage/store_test.go`
- Modify: `storage/politika.go`
- Modify: `storage/preset.go`

**Interfaces:**
- Consumes: `storage/store.go:eslemeSutununuEkle` deseni (referans, bkz. mevcut kod).
- Produces: `Kural.ZamanPlaniID *int64`, `PresetAtama.ZamanPlaniID *int64`, `PresetGirdi.ZamanPlaniID *int64` — Task 4/5/6 bunlara dayanır.

- [x] **Step 1: Göç testini yaz**

`storage/store_test.go`'ya ekle (mevcut `TestOpenKaynakKisitiniGenisletmeIkinciCagridaGuvenli`'den sonra):

```go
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
```

- [x] **Step 2: Testi çalıştır, başarısız olduğunu doğrula**

Çalıştır: `go test ./storage/... -run TestOpenZamanPlaniId -v`
Beklenen: `kurallar[0].ZamanPlaniID` derleme hatası (alan yok) ya da `zaman_plani_id sutunu yok` SQL hatası.

- [x] **Step 3: `Kural`/`PresetAtama`/`PresetGirdi` struct'larına alan ekle**

`storage/politika.go`, `Kural` struct'ına (mevcut `Esleme` alanından hemen sonra) ekle:

```go
	// ZamanPlaniID, bu kuralin YALNIZCA belirli gun/saatlerde aktif
	// olmasini saglayan zaman plani -- nil ise kural her zaman aktif
	// (mevcut davranis, degismedi). Yalniz materyalizasyon (bkz.
	// storage/preset.go materyalizeEt) tarafindan yazilir; "DNS sorgu
	// kurallari" ekranindan eklenen dogrudan kurallar (KuralEkle) bu
	// alani hic set etmez (bkz.
	// docs/superpowers/specs/2026-09-04-zaman-planlari-design.md, Kapsam).
	ZamanPlaniID *int64 `json:"zaman_plani_id,omitempty"`
```

`storage/politika.go`'daki `Kurallar()` fonksiyonunun SELECT/Scan'ini genişlet:

```go
	satirlar, err := s.db.Query(`
		SELECT id, hedef_tipi, hedef, aksiyon, kapsam_tipi, kapsam,
		       oncelik, olusturuldu, olusturan, esleme, zaman_plani_id
		FROM politika_kurallari
		ORDER BY oncelik ASC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("kurallar okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []Kural
	for satirlar.Next() {
		var k Kural
		if err := satirlar.Scan(&k.ID, &k.HedefTipi, &k.Hedef, &k.Aksiyon,
			&k.KapsamTipi, &k.Kapsam, &k.Oncelik, &k.Olusturuldu, &k.Olusturan, &k.Esleme,
			&k.ZamanPlaniID); err != nil {
			return nil, fmt.Errorf("kural cozulemedi: %w", err)
		}
		out = append(out, k)
	}
	return out, satirlar.Err()
```

`storage/preset.go`, `PresetAtama` struct'ına ekle:

```go
	ZamanPlaniID *int64 `json:"zaman_plani_id,omitempty"`
```

`PresetGirdi` struct'ına ekle:

```go
	ZamanPlaniID *int64 `json:"zaman_plani_id,omitempty"`
```

`storage/preset.go`'daki `presetGirdileri` fonksiyonunun SELECT/Scan'ini genişlet:

```go
func (s *Store) presetGirdileri(presetID int64) ([]PresetGirdi, error) {
	satirlar, err := s.db.Query(
		"SELECT servis_id, aksiyon, zaman_plani_id FROM kategori_preset_girdileri WHERE preset_id = ?", presetID)
	if err != nil {
		return nil, fmt.Errorf("preset girdileri okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []PresetGirdi
	for satirlar.Next() {
		var g PresetGirdi
		if err := satirlar.Scan(&g.ServisID, &g.Aksiyon, &g.ZamanPlaniID); err != nil {
			return nil, fmt.Errorf("preset girdisi cozulemedi: %w", err)
		}
		out = append(out, g)
	}
	return out, satirlar.Err()
}
```

`storage/preset.go`'daki `PresetAtamalari` fonksiyonunun SELECT/Scan'ini genişlet:

```go
	q := "SELECT kapsam_tipi, kapsam, kategori, preset_id, zaman_plani_id FROM preset_atamalari"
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
		if err := satirlar.Scan(&a.KapsamTipi, &a.Kapsam, &a.Kategori, &a.PresetID, &a.ZamanPlaniID); err != nil {
			return nil, fmt.Errorf("atama cozulemedi: %w", err)
		}
		out = append(out, a)
	}
	return out, satirlar.Err()
```

- [x] **Step 4: `storage/store.go`'ya 3 idempotent göç fonksiyonu ekle**

`eslemeKisitiniGenislet` fonksiyonundan hemen sonra ekle (fonksiyonun kapanış `}`'ından sonra, `OpenObserveBagla`'dan önce):

```go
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
```

`Open()` fonksiyonundaki mevcut göç çağrılarının hemen ardına (yani `kaynakKisitiniGenislet(db)` çağrısından sonra, `return &Store{db: db}, nil`'dan önce) ekle:

```go
	for _, tablo := range []string{"politika_kurallari", "preset_atamalari", "kategori_preset_girdileri"} {
		if err := zamanPlaniIdSutunuEkle(db, tablo); err != nil {
			db.Close()
			return nil, fmt.Errorf("zaman_plani_id sutunu uygulanamadi: %w", err)
		}
	}
```

**ÖNEMLİ SIRALAMA:** `zaman_planlari` tablosu bu 3 sütunun REFERENCES hedefi olduğu için, `schema.sql`'deki `CREATE TABLE IF NOT EXISTS zaman_planlari` ifadesinin (Task 1, Step 1) `db.Exec(schemaSQL)` çağrısıyla ZATEN çalışmış olması gerekir — bu doğal olarak sağlanıyor çünkü `zamanPlaniIdSutunuEkle` çağrıları `Open()` içinde `db.Exec(schemaSQL)`'den SONRA geliyor (mevcut kod sırası korunuyor, sadece yeni döngü ekleniyor).

- [x] **Step 5: Testleri çalıştır, geçtiklerini doğrula**

Çalıştır: `go test ./storage/... -run "TestOpenZamanPlaniId|TestZamanPlani" -v`
Beklenen: PASS.

- [x] **Step 6: Tüm proje testlerini çalıştır**

Çalıştır: `go build ./... && go vet ./... && go test ./...`
Beklenen: tüm paketler PASS (özellikle `storage` paketindeki `Kural`/`PresetAtama`/`PresetGirdi` kullanan mevcut testler regresyon vermemeli — struct'a alan eklemek geriye dönük uyumlu).

- [x] **Step 7: Commit**

```bash
git add storage/store.go storage/store_test.go storage/politika.go storage/preset.go
git commit -m "storage: zaman_plani_id sutunlarini politika_kurallari/preset_atamalari/kategori_preset_girdileri'ne ekle"
```

---

### Task 4: Karar motoru entegrasyonu

**Files:**
- Modify: `dnsfilter/filter.go`
- Modify: `dnsfilter/setup.go`
- Create: `dnsfilter/zamanplani_test.go`

**Interfaces:**
- Consumes: Task 2/3'ün `storage.ZamanPlani`, `storage.ZamanPlaniHaritasi()`, `storage.Kural.ZamanPlaniID`.
- Produces: `FiltreDurumu.ZamanPlanlari map[int64]storage.ZamanPlani`, `func (d *FiltreDurumu) kuralZamanAktif(k storage.Kural) bool` — Task 5 sonrası uçtan uca senaryo bunlara dayanır.

- [x] **Step 1: Instagram/Sosyal-medya senaryosunu test olarak yaz**

`dnsfilter/zamanplani_test.go`:

```go
package dnsfilter

import (
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/storage"
)

// istanbulZamaniDNS, testin AYNI yardimcisi (storage paketindeki
// istanbulZamani ile ayni mantik, dnsfilter paketinden erisim icin
// tekrarlaniyor -- paketler arasi test yardimcisi paylasimi projede
// yok).
func istanbulZamaniDNS(t *testing.T, isoBenzeri string) time.Time {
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

// Instagram/Sosyal-medya senaryosu (spec'in "Amac" ornegi, birebir):
// Sosyal medya kategorisi HER ZAMAN engelli (plansiz kategori kurali),
// Instagram servis kurali yalniz 12:00-13:00 aktif bir plana bagli.
// Pencere ICINDE Instagram kurali (izin) kazanmali; pencere DISINDA
// kategori kuralina (engel) dusmeli.
func TestKuralZamanAktifInstagramOrnegiPencereIcindeIzinKazanir(t *testing.T) {
	planID := int64(1)
	d := &FiltreDurumu{
		ZamanPlanlari: map[int64]storage.ZamanPlani{
			planID: {
				ID: planID, Tur: storage.TurTekil,
				Araliklar: []storage.ZamanAraligi{
					{Gunler: []string{"pzt"}, Baslangic: "12:00", Bitis: "13:00"},
				},
			},
		},
	}

	instagramKural := storage.Kural{HedefTipi: "servis", Hedef: "instagram", Aksiyon: "allow", ZamanPlaniID: &planID}

	// Pencere ICINDE.
	simdiIcinde = func() time.Time { return istanbulZamaniDNS(t, "2026-09-07 12:30") }
	defer func() { simdiIcinde = time.Now }()
	if !d.kuralZamanAktif(instagramKural) {
		t.Error("pencere icindeyken kural aktif olmaliydi")
	}

	// Pencere DISINDA.
	simdiIcinde = func() time.Time { return istanbulZamaniDNS(t, "2026-09-07 15:00") }
	if d.kuralZamanAktif(instagramKural) {
		t.Error("pencere disindayken kural pasif olmaliydi")
	}
}

// Plansiz kural (ZamanPlaniID nil) HER ZAMAN aktif -- mevcut davranis
// degismemeli.
func TestKuralZamanAktifPlansizKuralHerZamanAktif(t *testing.T) {
	d := &FiltreDurumu{ZamanPlanlari: map[int64]storage.ZamanPlani{}}
	kategoriKural := storage.Kural{HedefTipi: "kategori", Hedef: "sosyal_medya", Aksiyon: "block"}
	if !d.kuralZamanAktif(kategoriKural) {
		t.Error("plansiz kural her zaman aktif olmaliydi")
	}
}

// Cozunmeyen plan referansi (pratikte erisilemez -- kullanimdaki plan
// silinemez, bkz. storage.ZamanPlaniSil) FAIL-SAFE olarak PASIF sayilir.
func TestKuralZamanAktifCozunmeyenPlanPasifSayilir(t *testing.T) {
	d := &FiltreDurumu{ZamanPlanlari: map[int64]storage.ZamanPlani{}}
	planID := int64(999)
	kural := storage.Kural{HedefTipi: "servis", Hedef: "instagram", Aksiyon: "allow", ZamanPlaniID: &planID}
	if d.kuralZamanAktif(kural) {
		t.Error("cozunmeyen plan referansi PASIF sayilmaliydi (fail-safe)")
	}
}

// UCTAN UCA: cozumleKapsamda seviyesinde -- pencere disindayken servis
// kurali "yok sayilip" kategori kuraline DUSMELI (ozgulluk kademesi
// bozulmadan).
func TestCozumleKapsamdaZamanPasifServisKuraliniAtlarKategoriyeDuser(t *testing.T) {
	planID := int64(1)
	instagramKural := storage.Kural{HedefTipi: "servis", Hedef: "instagram", Aksiyon: "allow", ZamanPlaniID: &planID}
	sosyalMedyaKural := storage.Kural{HedefTipi: "kategori", Hedef: "sosyal_medya", Aksiyon: "block"}

	d := bosGlobalDurum()
	d.ZamanPlanlari = map[int64]storage.ZamanPlani{
		planID: {
			ID: planID, Tur: storage.TurTekil,
			Araliklar: []storage.ZamanAraligi{
				{Gunler: []string{"pzt"}, Baslangic: "12:00", Bitis: "13:00"},
			},
		},
	}
	d.ServisKurallari[kapsamGlobal]["instagram"] = instagramKural
	d.KategoriKurallari[kapsamGlobal]["sosyal_medya"] = sosyalMedyaKural

	sinif := Siniflandirma{Kategori: "sosyal_medya", ServisID: "instagram"}

	simdiIcinde = func() time.Time { return istanbulZamaniDNS(t, "2026-09-07 12:30") } // ICINDE
	defer func() { simdiIcinde = time.Now }()
	k, ok := d.cozumleKapsamda("instagram.com", sinif, kapsamGlobal)
	if !ok || k.Aksiyon != "allow" {
		t.Errorf("pencere icinde servis kurali (izin) kazanmaliydi: %+v ok=%v", k, ok)
	}

	simdiIcinde = func() time.Time { return istanbulZamaniDNS(t, "2026-09-07 15:00") } // DISINDA
	k, ok = d.cozumleKapsamda("instagram.com", sinif, kapsamGlobal)
	if !ok || k.Aksiyon != "block" {
		t.Errorf("pencere disinda kategori kurali (engel) kazanmaliydi: %+v ok=%v", k, ok)
	}
}
```

- [x] **Step 2: Testleri çalıştır, başarısız olduklarını doğrula**

Çalıştır: `go test ./dnsfilter/... -run "TestKuralZamanAktif|TestCozumleKapsamdaZaman" -v`
Beklenen: derleme hatası (`FiltreDurumu.ZamanPlanlari`, `kuralZamanAktif`, `simdiIcinde` tanımsız).

- [x] **Step 3: `dnsfilter/filter.go`'yu genişlet**

`FiltreDurumu` struct'ına (mevcut `BenzeriBilinenDomainleri` alanından sonra) ekle:

```go
	// ZamanPlanlari, zaman planlarinin GLOBAL (kapsamdan bagimsiz)
	// haritasi -- bir plan tanimi hangi kapsamdan sorgulanirsa
	// sorgulansin AYNI. bkz. kuralZamanAktif.
	ZamanPlanlari map[int64]storage.ZamanPlani
```

`bosGlobalDurum()` fonksiyonuna (`CihazGruplari: map[string]string{},` satırından hemen sonra) ekle:

```go
		ZamanPlanlari:            map[int64]storage.ZamanPlani{},
```

Dosyanın en üstüne (paket düzeyinde, `import` bloğundan sonra) ekle:

```go
// simdiIcinde, "su an" icin gosterge -- testler Europe/Istanbul disinda
// sabit bir zamana ihtiyac duydugunda degistirir (bkz.
// dnsfilter/zamanplani_test.go). Uretimde time.Now.
var simdiIcinde = time.Now
```

**Not:** `dnsfilter/filter.go` zaten `"time"` paketini import etmiyorsa dosyanın en üstündeki `import` bloğuna `"time"` ekle (mevcut importları kontrol et, muhtemelen zaten yok çünkü bu paket zaman aritmetiği yapmıyordu).

`cozumleKapsamda` fonksiyonunun servis/kategori bloklarını değiştir:

```go
	if sinif.ServisID != "" {
		if k, ok := d.ServisKurallari[kapsam][sinif.ServisID]; ok && d.kuralZamanAktif(k) {
			return k, true
		}
	}
	if sinif.Kategori != "" {
		if k, ok := d.KategoriKurallari[kapsam][sinif.Kategori]; ok && d.kuralZamanAktif(k) {
			return k, true
		}
	}
	return storage.Kural{}, false
}

// kuralZamanAktif, verilen kuralin SU AN aktif olup olmadigini soyler.
// ZamanPlaniID nil ise (cogu kural) HER ZAMAN true -- mevcut davranis
// degismedi. Plan cozulemezse (pratikte erisilemez, bkz.
// storage.ZamanPlaniSil'in kullanim kontrolu) fail-safe PASIF sayilir --
// "bilinmeyen zaman plani = kisitlama uygulanamaz" ilkesi.
func (d *FiltreDurumu) kuralZamanAktif(k storage.Kural) bool {
	if k.ZamanPlaniID == nil {
		return true
	}
	plan, ok := d.ZamanPlanlari[*k.ZamanPlaniID]
	if !ok {
		return false
	}
	return plan.AktifMi(simdiIcinde())
}
```

(Yukarıdaki blok, mevcut `cozumleKapsamda`'nın SON iki `if` bloğunu ve kapanış `}`'ını değiştirip hemen ardından yeni `kuralZamanAktif` fonksiyonunu ekliyor — dosyanın geri kalanı aynen kalıyor.)

- [x] **Step 4: `dnsfilter/setup.go`'daki `kurallariYukle`'yi genişlet**

`cihazGruplari, err := store.CihazGruplari()` bloğundan hemen sonra ekle:

```go
	zamanPlanlari, err := store.ZamanPlanlariHaritasi()
	if err != nil {
		log.Errorf("zaman planlari okunamadi, mevcut kume kullanilmaya devam ediyor: %v", err)
		return
	}
```

`d := bosGlobalDurum()` satırından hemen sonra (`d.CihazGruplari = cihazGruplari` satırının yanına) ekle:

```go
	d.ZamanPlanlari = zamanPlanlari
```

- [x] **Step 5: Testleri çalıştır, geçtiklerini doğrula**

Çalıştır: `go test ./dnsfilter/... -run "TestKuralZamanAktif|TestCozumleKapsamdaZaman" -v`
Beklenen: PASS (4 test).

- [x] **Step 6: Tüm proje testlerini çalıştır**

Çalıştır: `go build ./... && go vet ./... && go test ./...`
Beklenen: tüm paketler PASS — özellikle `dnsfilter` paketinin MEVCUT `cozumleKapsamda` testleri (plansız kurallar) regresyon vermemeli.

- [x] **Step 7: Commit**

```bash
git add dnsfilter/filter.go dnsfilter/setup.go dnsfilter/zamanplani_test.go
git commit -m "dnsfilter: zaman plani kontrolu karar motoruna ekle (kuralZamanAktif)"
```

---

### Task 5: Materyalizasyon — `zaman_plani_id`'nin `politika_kurallari`'ya kopyalanması

**Files:**
- Modify: `storage/preset.go`
- Modify: `storage/preset_test.go`

**Interfaces:**
- Consumes: Task 3'ün `PresetAtama.ZamanPlaniID`, `PresetGirdi.ZamanPlaniID`.
- Produces: `materyalizeEt`'in yeni imzası — Task 6 (API) `AtamaYap`/`PresetGuncelle` çağrılarını bu imzaya göre günceller (aynı dosyada, aynı görevde zaten güncelleniyor).

- [x] **Step 1: Materyalizasyon testini yaz**

`storage/preset_test.go`'ya ekle:

```go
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
```

- [x] **Step 2: Testi çalıştır, başarısız olduğunu doğrula**

Çalıştır: `go test ./storage/... -run TestAtamaYapZamanPlaniId -v`
Beklenen: derleme hatası (`PresetAtama.ZamanPlaniID`'yi `AtamaYap`'a geçirmek derlenir ama `materyalizeEt` onu KULLANMADIĞI için satırlar `nil` kalır — Scan sonrası `ZamanPlaniID` beklenmedik şekilde `nil` çıkar, test FAIL verir, derleme hatası değil mantık hatası olarak).

- [x] **Step 3: `materyalizeEt`'i genişlet**

`storage/preset.go`'daki `materyalizeEt` fonksiyonunu değiştir:

```go
// materyalizeEt, bir preset'i belirli bir (kapsam_tipi, kapsam) hedefine
// politika_kurallari uzerinde YENIDEN YAZAR: once temizler (bkz.
// temizleMateryalizasyon), sonra guncel preset'ten yazar.
//
// zamanPlaniID: ATAMANIN kendi zaman plani (kategori satirina kopyalanir,
// preset TANIMININ degil -- ayni preset farkli kapsamlara farkli
// zamanlamayla atanabilmeli, bkz.
// docs/superpowers/specs/2026-09-04-zaman-planlari-design.md,
// "Materyalizasyon"). Her girdinin KENDI ZamanPlaniID'si (preset TANIMININ
// parcasi) servis satirina kopyalanir.
//
// Neden servis satiri yalniz GIRDISI OLAN platformlar icin: dnsfilter
// servis > kategori oncelikli calisiyor, yani kategori satiri zaten
// "listelenmeyen tum platformlar" icin varsayilan_aksiyon'u kapsiyor.
func (s *Store) materyalizeEt(tx *sql.Tx, kapsamTipi, kapsam string, p Preset, zamanPlaniID *int64, olusturan string) error {
	if err := s.temizleMateryalizasyonTx(tx, kapsamTipi, kapsam, p.TabanKategori); err != nil {
		return err
	}

	now := time.Now()
	if _, err := tx.Exec(`
		INSERT INTO politika_kurallari
			(hedef_tipi, hedef, aksiyon, kapsam_tipi, kapsam, olusturuldu, olusturan, zaman_plani_id)
		VALUES ('kategori', ?, ?, ?, ?, ?, ?, ?)`,
		p.TabanKategori, p.VarsayilanAksiyon, kapsamTipi, kapsam, now, olusturan, zamanPlaniID); err != nil {
		return fmt.Errorf("kategori kurali yazilamadi: %w", err)
	}
	for _, g := range p.Girdiler {
		if _, err := tx.Exec(`
			INSERT INTO politika_kurallari
				(hedef_tipi, hedef, aksiyon, kapsam_tipi, kapsam, olusturuldu, olusturan, zaman_plani_id)
			VALUES ('servis', ?, ?, ?, ?, ?, ?, ?)`,
			g.ServisID, g.Aksiyon, kapsamTipi, kapsam, now, olusturan, g.ZamanPlaniID); err != nil {
			return fmt.Errorf("servis kurali yazilamadi: %w", err)
		}
	}
	return nil
}
```

İki çağrı sitesini güncelle. `PresetGuncelle` içinde (`for _, a := range atamalar { if err := s.materyalizeEt(...`):

```go
	for _, a := range atamalar {
		if err := s.materyalizeEt(tx, a.KapsamTipi, a.Kapsam, guncelPreset, a.ZamanPlaniID, olusturan); err != nil {
			return err
		}
	}
```

`AtamaYap` içinde:

```go
	if err := s.materyalizeEt(tx, a.KapsamTipi, a.Kapsam, *p, a.ZamanPlaniID, olusturan); err != nil {
		return err
	}
```

`AtamaYap`'ın kendi INSERT'ünü de (`preset_atamalari`'ya yazan kısım) genişlet:

```go
	if _, err := tx.Exec(`
		INSERT INTO preset_atamalari (kapsam_tipi, kapsam, kategori, preset_id, atandi, zaman_plani_id)
		VALUES (?,?,?,?,?,?)
		ON CONFLICT(kapsam_tipi, kapsam, kategori) DO UPDATE SET
			preset_id = excluded.preset_id, atandi = excluded.atandi, zaman_plani_id = excluded.zaman_plani_id`,
		a.KapsamTipi, a.Kapsam, a.Kategori, a.PresetID, time.Now(), a.ZamanPlaniID); err != nil {
		return fmt.Errorf("atama yazilamadi: %w", err)
	}
```

`kategori_preset_girdileri`'na yazan `girdileriYaz` fonksiyonunu genişlet:

```go
func girdileriYaz(tx *sql.Tx, presetID int64, girdiler []PresetGirdi) error {
	for _, g := range girdiler {
		if _, err := tx.Exec(`
			INSERT INTO kategori_preset_girdileri (preset_id, servis_id, aksiyon, zaman_plani_id)
			VALUES (?,?,?,?)`, presetID, g.ServisID, g.Aksiyon, g.ZamanPlaniID); err != nil {
			return fmt.Errorf("preset girdisi yazilamadi: %w", err)
		}
	}
	return nil
}
```

- [x] **Step 4: Testleri çalıştır, geçtiklerini doğrula**

Çalıştır: `go test ./storage/... -run "TestAtamaYapZamanPlaniId|TestPreset|TestAtama" -v`
Beklenen: PASS (yeni 2 test + mevcut preset/atama testleri regresyon vermeden).

- [x] **Step 5: Tüm proje testlerini çalıştır**

Çalıştır: `go build ./... && go vet ./... && go test ./...`
Beklenen: tüm paketler PASS.

- [x] **Step 6: Commit**

```bash
git add storage/preset.go storage/preset_test.go
git commit -m "storage: materyalizasyona zaman_plani_id kopyalamasi ekle"
```

---

### Task 6: API yüzeyi — `/api/zaman-planlari` + `filtre-atama`/`kategori-presetleri` genişlemesi

**Files:**
- Create: `controlpanel/zamanplani.go`
- Create: `controlpanel/zamanplani_test.go`
- Modify: `controlpanel/setup.go`
- Modify: `controlpanel/atama.go`
- Modify: `controlpanel/preset.go`

**Interfaces:**
- Consumes: Task 2'nin `storage.ZamanPlaniOlustur/Guncelle/Sil/ZamanPlanlari`, Task 3'ün `storage.ErrZamanPlaniYok/ErrZamanPlaniKullanimda`.
- Produces: `GET/POST/PUT/DELETE /api/zaman-planlari[/{id}]` — Task 7 (panel UI) bu uçları çağırır.

- [x] **Step 1: Handler testlerini yaz**

`controlpanel/zamanplani_test.go`:

```go
package controlpanel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aydemirbrkay/coredns-lab/storage"
)

func zpIstek(t *testing.T, yontem, yol, govde string, h http.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	return katIstek(t, yontem, yol, govde, h)
}

func TestZamanPlanlariOlusturVeListele(t *testing.T) {
	govde := `{"isim":"ogle","tur":"tekil","araliklar":[{"gunler":["pzt"],"baslangic":"12:00","bitis":"13:00"}]}`
	rec := zpIstek(t, http.MethodPost, "/api/zaman-planlari", govde, handleZamanPlaniOlustur)
	if rec.Code != http.StatusOK {
		t.Fatalf("olustur kod = %d: %s", rec.Code, rec.Body)
	}

	rec2 := zpIstek(t, http.MethodGet, "/api/zaman-planlari", "", handleZamanPlanlari)
	if rec2.Code != http.StatusOK {
		t.Fatalf("listele kod = %d: %s", rec2.Code, rec2.Body)
	}
	var planlar []storage.ZamanPlani
	if err := json.Unmarshal(rec2.Body.Bytes(), &planlar); err != nil {
		t.Fatalf("govde cozulemedi: %v", err)
	}
	if len(planlar) != 1 || planlar[0].Isim != "ogle" {
		t.Errorf("planlar yanlis: %+v", planlar)
	}
}

func TestZamanPlaniOlusturBakimPenceresindeBadRequestDoner(t *testing.T) {
	govde := `{"isim":"gece","tur":"tekil","araliklar":[{"gunler":["pzt"],"baslangic":"02:00","bitis":"04:00"}]}`
	rec := zpIstek(t, http.MethodPost, "/api/zaman-planlari", govde, handleZamanPlaniOlustur)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("kod = %d, 400 olmaliydi: %s", rec.Code, rec.Body)
	}
}

func TestZamanPlaniSilKullanimdaysaConflictDoner(t *testing.T) {
	store, err := readyStore()
	if err != nil {
		t.Skip("store hazir degil")
	}
	tekil, err := store.ZamanPlaniOlustur(storage.ZamanPlani{
		Isim: "ogle", Tur: storage.TurTekil,
		Araliklar: []storage.ZamanAraligi{{Gunler: []string{"pzt"}, Baslangic: "12:00", Bitis: "13:00"}},
	})
	if err != nil {
		t.Fatalf("ZamanPlaniOlustur: %v", err)
	}
	birlesikID, err := store.ZamanPlaniOlustur(storage.ZamanPlani{
		Isim: "birlesik", Tur: storage.TurBirlesik, Uyeler: []int64{tekil},
	})
	if err != nil {
		t.Fatalf("ZamanPlaniOlustur (birlesik): %v", err)
	}
	t.Cleanup(func() {
		_ = store.ZamanPlaniSil(birlesikID)
		_ = store.ZamanPlaniSil(tekil)
	})

	rec := zpIstek(t, http.MethodDelete, "/api/zaman-planlari/"+itoa(tekil), "", handleZamanPlaniSil)
	if rec.Code != http.StatusConflict {
		t.Errorf("kod = %d, 409 olmaliydi: %s", rec.Code, rec.Body)
	}
}
```

`controlpanel/zamanplani_test.go`'nun kullandığı `itoa` yardımcısı yoksa (kontrol et — `katIstek` DELETE isteklerinde `r.SetPathValue("domain", ...)` yapıyor, zaman planı `{id}` path parametresi FARKLI isimde) `katIstek`'i DEĞİŞTİRMEDEN, bu test dosyasına küçük bir yerel yardımcı ekle:

```go
func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}
```

ve dosyanın importuna `"strconv"` ekle. **AYRICA:** `katIstek` şu an yalnızca `domain` path değerini set ediyor (`DELETE /api/kategoriler/{domain}` için) — zaman planı `DELETE /api/zaman-planlari/{id}` ve `PUT /api/zaman-planlari/{id}` için `{id}` path değeri set edilmeli. `controlpanel/kategori_test.go`'daki `katIstek` fonksiyonunu DEĞİŞTİRME (başka testler ona bağlı) — bunun yerine `zpIstek`'i genişlet:

```go
func zpIstek(t *testing.T, yontem, yol, govde string, h http.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(yontem, yol, strings.NewReader(govde))
	if yontem == http.MethodDelete || yontem == http.MethodPut {
		parcalar := strings.Split(strings.TrimPrefix(yol, "/api/zaman-planlari/"), "/")
		if len(parcalar) > 0 && parcalar[0] != "" && parcalar[0] != yol {
			r.SetPathValue("id", parcalar[0])
		}
	}
	h(rec, r)
	return rec
}
```

(ve `"strings"` importunu ekle, `zpIstek` artık `katIstek`'i çağırmıyor, kendi tam gövdesini taşıyor — yukarıdaki ilk taslaktaki `katIstek`'e delege eden versiyonu SİL.)

- [x] **Step 2: Testleri çalıştır, başarısız olduklarını doğrula**

Çalıştır: `go test ./controlpanel/... -run TestZamanPlan -v`
Beklenen: derleme hatası (handler'lar tanımsız).

- [x] **Step 3: `controlpanel/zamanplani.go` handler'larını yaz**

```go
// Zaman planlari uclari: M6 zamanlama CRUD'u. Atama/preset girdisine
// BAGLAMA (zaman_plani_id) ayri uclarda DEGIL, mevcut filtre-atama ve
// kategori-presetleri govdelerinin genisletilmis halinde (bkz.
// controlpanel/atama.go, controlpanel/preset.go).
package controlpanel

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/aydemirbrkay/coredns-lab/auth"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// handleZamanPlanlari, tum zaman planlarini doner.
func handleZamanPlanlari(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	planlar, err := store.ZamanPlanlari()
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if planlar == nil {
		planlar = []storage.ZamanPlani{}
	}
	writeJSON(w, planlar)
}

type zamanPlaniGovde struct {
	Isim      string                 `json:"isim"`
	Tur       string                 `json:"tur"`
	Araliklar []storage.ZamanAraligi `json:"araliklar"`
	Uyeler    []int64                `json:"uyeler"`
}

// handleZamanPlaniOlustur, yeni bir plan (tekil ya da birlesik) yazar.
func handleZamanPlaniOlustur(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	var govde zamanPlaniGovde
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}

	id, err := store.ZamanPlaniOlustur(storage.ZamanPlani{
		Isim: govde.Isim, Tur: govde.Tur, Araliklar: govde.Araliklar, Uyeler: govde.Uyeler,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "zaman_plani_olustur", fmt.Sprintf("%s (%s)", govde.Isim, govde.Tur), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true, "id": id})
}

// handleZamanPlaniGuncelle, var olan bir plani gunceller.
func handleZamanPlaniGuncelle(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("gecersiz plan id: %q", r.PathValue("id")))
		return
	}

	var govde zamanPlaniGovde
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}

	if err := store.ZamanPlaniGuncelle(id, storage.ZamanPlani{
		Isim: govde.Isim, Tur: govde.Tur, Araliklar: govde.Araliklar, Uyeler: govde.Uyeler,
	}); err != nil {
		if errors.Is(err, storage.ErrZamanPlaniYok) {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "zaman_plani_guncelle", fmt.Sprintf("id=%d %s", id, govde.Isim), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true})
}

// handleZamanPlaniSil, kullanimda olmayan bir plani siler.
func handleZamanPlaniSil(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("gecersiz plan id: %q", r.PathValue("id")))
		return
	}

	if err := store.ZamanPlaniSil(id); err != nil {
		if errors.Is(err, storage.ErrZamanPlaniYok) {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		if errors.Is(err, storage.ErrZamanPlaniKullanimda) {
			writeErr(w, http.StatusConflict, err)
			return
		}
		writeStoreErr(w, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "zaman_plani_sil", strconv.FormatInt(id, 10), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true})
}
```

- [x] **Step 4: Rotaları kaydet**

`controlpanel/setup.go`'ya (`mux.Handle("GET /api/kategori-oneri", ...)` satırından sonra) ekle:

```go
	mux.Handle("GET /api/zaman-planlari",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleZamanPlanlari)))
	mux.Handle("POST /api/zaman-planlari",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleZamanPlaniOlustur)))
	mux.Handle("PUT /api/zaman-planlari/{id}",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleZamanPlaniGuncelle)))
	mux.Handle("DELETE /api/zaman-planlari/{id}",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleZamanPlaniSil)))
```

- [x] **Step 5: `filtre-atama` ve `kategori-presetleri` gövdelerini genişlet**

`controlpanel/atama.go`'daki `handleFiltreAtamaYaz`'ın gövde struct'ını genişlet:

```go
	var govde struct {
		KapsamTipi   string `json:"kapsam_tipi"`
		Kapsam       string `json:"kapsam"`
		Kategori     string `json:"kategori"`
		PresetID     *int64 `json:"preset_id"`
		ZamanPlaniID *int64 `json:"zaman_plani_id"`
	}
```

`AtamaYap` çağrısını genişlet:

```go
		if err := store.AtamaYap(storage.PresetAtama{
			KapsamTipi: govde.KapsamTipi, Kapsam: govde.Kapsam,
			Kategori: govde.Kategori, PresetID: *govde.PresetID,
			ZamanPlaniID: govde.ZamanPlaniID,
		}, u.Ad); err != nil {
```

`controlpanel/preset.go`'daki `presetGovde` struct'ı zaten `Girdiler []storage.PresetGirdi` taşıyor — `storage.PresetGirdi`'ye Task 3'te eklenen `ZamanPlaniID *int64 json:"zaman_plani_id,omitempty"` alanı JSON (de)serileştirmede OTOMATİK olarak akar, `presetGovde`'de EK bir değişiklik GEREKMİYOR.

- [x] **Step 6: Testleri çalıştır, geçtiklerini doğrula**

Çalıştır: `go test ./controlpanel/... -run TestZamanPlan -v`
Beklenen: PASS (3 test).

- [x] **Step 7: Tüm proje testlerini çalıştır**

Çalıştır: `go build ./... && go vet ./... && go test ./...`
Beklenen: tüm paketler PASS.

- [x] **Step 8: Commit**

```bash
git add controlpanel/zamanplani.go controlpanel/zamanplani_test.go controlpanel/setup.go controlpanel/atama.go
git commit -m "controlpanel: /api/zaman-planlari uclari + filtre-atama zaman_plani_id gecisi"
```

---

### Task 7: Panel UI — "Zaman planları" sekmesi + 📆 seçiciler

**Files:**
- Modify: `controlpanel/web/index.html`
- Modify: `controlpanel/web/app.js`

**Interfaces:**
- Consumes: Task 6'nın `/api/zaman-planlari` uçları, mevcut `/api/filtre-atama` ve `/api/kategori-presetleri` (artık `zaman_plani_id` taşıyor).

Bu görev projenin GERÇEK sekme mekanizmasını kullanır (`class="tab" data-tab="X"` + `id="tab-X"` panel + `sekmeKur()`'daki hidden-liste/if-else zinciri, `app.js:1932`) — genel bir "DOMContentLoaded" sarmalayıcı YOK, tüm olay dinleyicileri TEK bir `olaylariBagla()` fonksiyonunun (`app.js:1977`) içinde toplanıyor.

- [x] **Step 1: Yeni sekme butonunu ve panelini `index.html`'e ekle**

`controlpanel/web/index.html`'deki `<nav class="tabs" role="tablist">` bloğunda (satır 57-70), `kullanicilar` düğmesinden hemen önce ekle:

```html
  <button class="tab" data-tab="zaman-planlari" role="tab" id="tab-zaman-planlari-dugme"
          aria-selected="false" aria-controls="tab-zaman-planlari" hidden>Zaman planları</button>
```

Yeni bir `<main>` sekme paneli ekle (dosyadaki `tab-kullanicilar` panelinin (satır ~539'dan başlar) HEMEN ÖNÜNE ya da ARDINA, diğer `<main id="tab-X" class="tabpane" ...>` bloklarıyla AYNI üst düzeyde):

```html
<main id="tab-zaman-planlari" class="tabpane" role="tabpanel" aria-labelledby="tab-zaman-planlari-dugme" hidden>
  <div class="panelbox">
    <div class="panelbox-head">
      <h2>Zaman planları</h2>
      <button type="button" id="zp-yeni-tekil" class="ghost">+ Yeni tekil plan</button>
      <button type="button" id="zp-yeni-birlesik" class="ghost">+ Yeni birleşik plan</button>
    </div>
    <div class="tablewrap">
      <table class="grid">
        <thead><tr><th>İsim</th><th>Tür</th><th>İçerik</th><th></th></tr></thead>
        <tbody id="zp-liste"></tbody>
      </table>
    </div>
  </div>
</main>

<dialog id="zp-tekil-kutu">
  <form id="zp-tekil-form">
    <div class="dialog-baslik">
      <h2>Yeni tekil plan</h2>
      <button type="button" class="dialog-kapat" id="zp-tekil-kapat" aria-label="Kapat">×</button>
    </div>
    <div class="dialog-govde">
      <label>Plan ismi
        <input id="zp-tekil-isim" type="text" required maxlength="64" placeholder="örn. Ders saatleri">
      </label>
      <fieldset>
        <legend>Günler</legend>
        <label><input type="checkbox" class="zp-gun" value="pzt"> Pazartesi</label>
        <label><input type="checkbox" class="zp-gun" value="sal"> Salı</label>
        <label><input type="checkbox" class="zp-gun" value="car"> Çarşamba</label>
        <label><input type="checkbox" class="zp-gun" value="per"> Perşembe</label>
        <label><input type="checkbox" class="zp-gun" value="cum"> Cuma</label>
        <label><input type="checkbox" class="zp-gun" value="cmt"> Cumartesi</label>
        <label><input type="checkbox" class="zp-gun" value="paz"> Pazar</label>
      </fieldset>
      <label>Başlangıç saati
        <input id="zp-tekil-baslangic" type="time" required>
      </label>
      <label>Bitiş saati
        <input id="zp-tekil-bitis" type="time" required>
      </label>
    </div>
    <div id="zp-tekil-hata" class="hata" hidden></div>
    <div class="dialog-dugmeler">
      <button type="button" id="zp-tekil-vazgec" class="ghost">Vazgeç</button>
      <button type="submit" id="zp-tekil-kaydet">Kaydet</button>
    </div>
  </form>
</dialog>

<dialog id="zp-birlesik-kutu">
  <form id="zp-birlesik-form">
    <div class="dialog-baslik">
      <h2>Yeni birleşik plan</h2>
      <button type="button" class="dialog-kapat" id="zp-birlesik-kapat" aria-label="Kapat">×</button>
    </div>
    <div class="dialog-govde">
      <label>Plan ismi
        <input id="zp-birlesik-isim" type="text" required maxlength="64" placeholder="örn. Ders saatleri (tümü)">
      </label>
      <label>Üye planlar (tekil)
        <select id="zp-birlesik-uyeler" multiple size="6" required></select>
      </label>
    </div>
    <div id="zp-birlesik-hata" class="hata" hidden></div>
    <div class="dialog-dugmeler">
      <button type="button" id="zp-birlesik-vazgec" class="ghost">Vazgeç</button>
      <button type="submit" id="zp-birlesik-kaydet">Kaydet</button>
    </div>
  </form>
</dialog>
```

- [x] **Step 2: `sekmeKur()`'u genişlet — yeni sekmenin görünürlüğü + veri yükleme**

`app.js:1941-1946`'daki hidden-atama listesine ekle (satır 1946'nın hemen ardına):

```js
      $('tab-zaman-planlari').hidden = dugme.dataset.tab !== 'zaman-planlari';
```

`app.js:1963-1972`'deki if/else-if zincirinin SONUNA (`kullanicilar` dalından hemen önce ya da sonra, fark etmez, sırası önemli değil) yeni bir dal ekle:

```js
      } else if (dugme.dataset.tab === 'zaman-planlari') {
        zamanPlanlariniYukle().catch((e) => hata(e.message));
```

(mevcut `} else if (dugme.dataset.tab === 'kullanicilar') { ... }` dalının HEMEN ÜSTÜNE ya da ALTINA eklenip zincirin bütünlüğü korunmalı — tam söz dizimi için mevcut dalların `} else if (...) {\n  ...\n}` yapısını birebir taklit et.)

`app.js:2896-2901`'deki `if (yoneticiMi()) { ... }` bloğuna ekle:

```js
    $('tab-zaman-planlari-dugme').hidden = false;
```

- [x] **Step 3: `zamanPlaniDizini` durumunu ve render/CRUD fonksiyonlarını ekle**

`app.js`'e, `presetPlatformlariCiz` fonksiyonundan (satır 856) HEMEN ÖNCE ekle:

```js
// ------------------------------------------------------------------ zaman planlari

let zamanPlaniDizini = [];

// zamanPlaniDizininiGarantiEt: atamaKategorileriCiz/presetPlatformlariCiz
// zamanPlaniSecenekleri'ni cagirmadan ONCE zamanPlaniDizini'nin dolu
// olmasi gerekiyor -- presetDizini'nin "if (!presetDizini.length) ..."
// kendi-kendini-dolduran deseniyle AYNI ilke.
async function zamanPlaniDizininiGarantiEt() {
  if (!zamanPlaniDizini.length) zamanPlaniDizini = await getir('/api/zaman-planlari');
}

async function zamanPlanlariniYukle() {
  zamanPlaniDizini = await getir('/api/zaman-planlari');
  $('zp-liste').innerHTML = zamanPlaniDizini.length
    ? zamanPlaniDizini.map(zamanPlaniSatiri).join('')
    : '<tr class="bos"><td colspan="4">Henüz zaman planı yok.</td></tr>';
}

function zamanPlaniIcerikOzeti(p) {
  if (p.tur === 'tekil') {
    return (p.araliklar || [])
      .map((a) => `${a.gunler.join(',')} ${a.baslangic}-${a.bitis}`)
      .join(' · ');
  }
  const isimler = (p.uyeler || [])
    .map((id) => zamanPlaniDizini.find((x) => x.id === id)?.isim || `#${id}`);
  return isimler.join(' + ');
}

function zamanPlaniSatiri(p) {
  return `<tr>
    <td>${esc(p.isim)}</td>
    <td>${p.tur === 'tekil' ? 'Tekil' : 'Birleşik'}</td>
    <td>${esc(zamanPlaniIcerikOzeti(p))}</td>
    <td><button type="button" class="ghost zp-sil" data-id="${esc(p.id)}">Sil</button></td>
  </tr>`;
}

// zamanPlaniSecenekleri: Filtre atama satirlari VE preset servis
// girdileri icin ORTAK <option> listesi -- bos = "her zaman aktif".
function zamanPlaniSecenekleri(secili) {
  const seciliStr = secili == null ? '' : String(secili);
  const bos = `<option value=""${seciliStr === '' ? ' selected' : ''}>her zaman aktif</option>`;
  const digerleri = zamanPlaniDizini.map((p) =>
    `<option value="${esc(p.id)}"${String(p.id) === seciliStr ? ' selected' : ''}>${esc(p.isim)}</option>`
  ).join('');
  return bos + digerleri;
}
```

- [x] **Step 4: Olay dinleyicilerini `olaylariBagla()` içine ekle**

`app.js:1977`'deki `olaylariBagla()` fonksiyonu içinde, `$('preset-vazgec').addEventListener(...)` satırının (fonksiyon içinde ~satır 2236, kesin konum Step'i uygularken `grep -n "preset-vazgec" controlpanel/web/app.js` ile doğrulanır) HEMEN ÖNÜNE ekle:

```js
  $('zp-yeni-tekil').addEventListener('click', () => {
    $('zp-tekil-form').reset();
    $('zp-tekil-hata').hidden = true;
    $('zp-tekil-kutu').showModal();
  });
  $('zp-tekil-vazgec').addEventListener('click', () => $('zp-tekil-kutu').close());
  $('zp-tekil-kapat').addEventListener('click', () => $('zp-tekil-kutu').close());

  $('zp-tekil-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const gunler = [...document.querySelectorAll('.zp-gun:checked')].map((c) => c.value);
    try {
      await yolla('POST', '/api/zaman-planlari', {
        isim: $('zp-tekil-isim').value.trim(),
        tur: 'tekil',
        araliklar: [{ gunler, baslangic: $('zp-tekil-baslangic').value, bitis: $('zp-tekil-bitis').value }],
      });
      hata(null);
      await zamanPlanlariniYukle();
      $('zp-tekil-kutu').close();
    } catch (err) {
      $('zp-tekil-hata').textContent = err.message;
      $('zp-tekil-hata').hidden = false;
    }
  });

  $('zp-yeni-birlesik').addEventListener('click', async () => {
    $('zp-birlesik-form').reset();
    $('zp-birlesik-hata').hidden = true;
    await zamanPlaniDizininiGarantiEt();
    $('zp-birlesik-uyeler').innerHTML = zamanPlaniDizini
      .filter((p) => p.tur === 'tekil')
      .map((p) => `<option value="${esc(p.id)}">${esc(p.isim)}</option>`)
      .join('');
    $('zp-birlesik-kutu').showModal();
  });
  $('zp-birlesik-vazgec').addEventListener('click', () => $('zp-birlesik-kutu').close());
  $('zp-birlesik-kapat').addEventListener('click', () => $('zp-birlesik-kutu').close());

  $('zp-birlesik-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const uyeler = [...$('zp-birlesik-uyeler').selectedOptions].map((o) => Number(o.value));
    try {
      await yolla('POST', '/api/zaman-planlari', {
        isim: $('zp-birlesik-isim').value.trim(), tur: 'birlesik', uyeler,
      });
      hata(null);
      await zamanPlanlariniYukle();
      $('zp-birlesik-kutu').close();
    } catch (err) {
      $('zp-birlesik-hata').textContent = err.message;
      $('zp-birlesik-hata').hidden = false;
    }
  });

  document.addEventListener('click', async (e) => {
    const dugme = e.target.closest('.zp-sil');
    if (!dugme) return;
    if (!confirm('Bu zaman planı silinsin mi?')) return;
    try {
      await yolla('DELETE', `/api/zaman-planlari/${dugme.dataset.id}`);
      hata(null);
      await zamanPlanlariniYukle();
    } catch (err) {
      hata(err.message);
    }
  });

```

- [x] **Step 5: Filtre atama satırlarına 📆 seçici ekle — `atamaKategorileriCiz`/`atamaBekleyen` birleşik state'e geçir**

`app.js:1030-1072`'deki `atamaKategorileriCiz` fonksiyonunu TÜMÜYLE şu haliyle değiştir (mevcut fonksiyonun aynısı, yalnızca `<td>` HTML'i ve bekleyen-geri-uygulama bloğu genişletildi):

```js
async function atamaKategorileriCiz(bekleyenleriKoru) {
  if (!atamaHedef) return;
  const korunan = bekleyenleriKoru ? new Map(atamaBekleyen) : new Map();
  const p = new URLSearchParams({ kapsam_tipi: atamaHedef.kapsam_tipi, kapsam: atamaHedef.kapsam });
  const atamalar = await getir('/api/filtre-atama?' + p.toString());
  const atamaMap = new Map(atamalar.map((a) => [a.kategori, a.preset_id]));
  const zamanMap = new Map(atamalar.map((a) => [a.kategori, a.zaman_plani_id || '']));

  if (!presetDizini.length) presetDizini = await getir('/api/kategori-presetleri');
  await zamanPlaniDizininiGarantiEt();

  // bkz. tumKategorileriGetir: PANELDEKI HER kategori listesi bu TEK
  // kaynaktan gelmeli -- aksi halde ozel bir kategoriye ASLA cihaz/grup
  // bazli bir filtre atanamazdi.
  const kategoriler = await tumKategorileriGetir();
  $('atama-listesi').innerHTML = kategoriler.map(({ id: k, ad }) => {
    const buKategorininPresetleri = presetDizini.filter((p) => p.taban_kategori === k);
    const mevcut = atamaMap.get(k) || '';
    const zamanMevcut = zamanMap.get(k) || '';
    const secenekler = ['<option value="">varsayılan (izleniyor)</option>']
      .concat(buKategorininPresetleri.map((p) =>
        `<option value="${esc(p.id)}"${String(p.id) === String(mevcut) ? ' selected' : ''}>${esc(p.isim)}</option>`))
      .join('');
    return `<tr>
      <td>${esc(ad)}</td>
      <td>
        <select class="politika atama-preset" data-kategori="${esc(k)}"
                data-kayitli-deger="${esc(mevcut)}">${secenekler}</select>
      </td>
      <td>
        📆 <select class="politika atama-zaman-plani" data-kategori="${esc(k)}"
                data-kayitli-deger="${esc(zamanMevcut)}">${zamanPlaniSecenekleri(zamanMevcut)}</select>
      </td>
    </tr>`;
  }).join('');

  // Bekleyen secimleri tabloya geri uygula. Arada silinmis bir preseti
  // gosteren secim DUSURULUYOR: <select> onu zaten kabul etmezdi.
  atamaBekleyen = new Map();
  for (const [kategori, deger] of korunan) {
    const presetSec = document.querySelector(
      `.atama-preset[data-kategori="${CSS.escape(kategori)}"]`);
    const zamanSec = document.querySelector(
      `.atama-zaman-plani[data-kategori="${CSS.escape(kategori)}"]`);
    if (!presetSec || !zamanSec) continue;
    presetSec.value = deger.presetId;
    zamanSec.value = deger.zamanPlaniId;
    atamaSatirBekleyeniGuncelle(kategori);
  }
  atamaDugmeleriTazele();
}

// atamaSatirBekleyeniGuncelle: bir kategori satirinin preset VE zaman
// plani secicilerinin GUNCEL degerlerini okuyup, kayitli degerlerden
// FARKLIYSA atamaBekleyen'e yazar, ikisi de kayitliyle ayniysa
// bekleyenden CIKARIR -- PUT /api/filtre-atama TEK istekte ikisini
// BIRDEN tasidigi icin (preset_id + zaman_plani_id), degisen HANGISI
// olursa olsun satirin TUM guncel durumu birlikte gonderilmeli.
function atamaSatirBekleyeniGuncelle(kategori) {
  const presetSec = document.querySelector(`.atama-preset[data-kategori="${CSS.escape(kategori)}"]`);
  const zamanSec = document.querySelector(`.atama-zaman-plani[data-kategori="${CSS.escape(kategori)}"]`);
  if (!presetSec || !zamanSec) return;
  const presetId = presetSec.value;
  const zamanPlaniId = zamanSec.value;
  const presetKayitli = presetSec.dataset.kayitliDeger || '';
  const zamanKayitli = zamanSec.dataset.kayitliDeger || '';
  if (presetId === presetKayitli && zamanPlaniId === zamanKayitli) {
    atamaBekleyen.delete(kategori);
  } else {
    atamaBekleyen.set(kategori, { presetId, zamanPlaniId });
  }
}
```

`app.js:1004-1023`'deki `atamaBekleyenleriKaydet` fonksiyonunu değiştir (`atamaUygula(kategori, presetId)` çağrısı artık TEK bir `deger` nesnesi alıyor):

```js
async function atamaBekleyenleriKaydet() {
  const kalan = new Map(atamaBekleyen);
  for (const [kategori, deger] of atamaBekleyen) {
    const oldu = await atamaUygula(kategori, deger);
    if (!oldu) break;
    kalan.delete(kategori);
  }
  const basarisiz = kalan.size > 0;
  atamaBekleyen = kalan;

  if (basarisiz) {
    atamaDugmeleriTazele();
    return false;
  }
  await atamaKategorileriCiz();
  atamaDurumYaz('Kaydedildi.', 'tamam');
  return true;
}
```

`app.js:1086-1099`'daki `atamaUygula` fonksiyonunu değiştir:

```js
async function atamaUygula(kategori, deger) {
  try {
    await yolla('PUT', '/api/filtre-atama', {
      kapsam_tipi: atamaHedef.kapsam_tipi,
      kapsam: atamaHedef.kapsam,
      kategori,
      preset_id: deger.presetId === '' ? null : Number(deger.presetId),
      zaman_plani_id: deger.zamanPlaniId === '' ? null : Number(deger.zamanPlaniId),
    });
    return true;
  } catch (err) {
    hata(err.message);
    return false;
  }
}
```

`app.js:2176-2197`'deki paylaşılan `.politika` değişiklik dinleyicisindeki `.atama-preset` dalını (satır 2187-2195) değiştir:

```js
    } else if (sec.classList.contains('atama-preset') || sec.classList.contains('atama-zaman-plani')) {
      // Yazma YOK: secim yalnizca bekleyene giriyor, "Kaydet" gonderiyor.
      // Satirin TUM guncel durumu (preset + zaman plani) birlikte
      // degerlendiriliyor -- bkz. atamaSatirBekleyeniGuncelle yorumu.
      atamaSatirBekleyeniGuncelle(sec.dataset.kategori);
      atamaDugmeleriTazele();
    }
```

- [x] **Step 6: Preset düzenleme diyaloğundaki servis satırlarına 📆 seçici ekle**

`app.js:856-867`'deki `presetPlatformlariCiz` fonksiyonunu değiştir:

```js
async function presetPlatformlariCiz() {
  const kategori = $('preset-kategori').value;
  const veri = await getir(`/api/kategoriler?kategori=${encodeURIComponent(kategori)}`);
  const servisler = (veri.servisler || []).filter((s) => s.kategori === kategori);
  await zamanPlaniDizininiGarantiEt();

  $('preset-platformlar').innerHTML = servisler.length
    ? servisler.map((s) => `<tr>
        <td>${esc(s.ad)}</td>
        <td>${presetAksiyonSecici(s.id)}</td>
        <td>📆 ${presetZamanPlaniSecici(s.id)}</td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="3">Bu kategoride platform yok.</td></tr>';
}
```

`presetAksiyonSecici` fonksiyonunun HEMEN ALTINA ekle:

```js
let presetZamanSecim = new Map(); // servis_id -> zaman_plani_id (string)

function presetZamanPlaniSecici(servisId) {
  const mevcut = presetZamanSecim.get(servisId) || '';
  return `<select class="preset-zaman-plani" data-servis="${esc(servisId)}">${zamanPlaniSecenekleri(mevcut)}</select>`;
}
```

`app.js:2199-2205`'teki `.preset-aksiyon` değişiklik dinleyicisinin HEMEN ARDINA (aynı `olaylariBagla()` içinde, ayrı bir `document.addEventListener('change', ...)` bloğu olarak) ekle:

```js
  document.addEventListener('change', (e) => {
    const sec = e.target.closest('.preset-zaman-plani');
    if (!sec) return;
    if (sec.value === '') presetZamanSecim.delete(sec.dataset.servis);
    else presetZamanSecim.set(sec.dataset.servis, sec.value);
  });
```

`presetDialogAc` fonksiyonunda (`app.js:2210` civarı), `presetPlatformSecim = new Map();` satırının yanına ekle:

```js
    presetZamanSecim = new Map();
```

ve var olan preset düzenlenirken çalışan `for (const g of (preset.girdiler || []))` döngüsüne ekle:

```js
      for (const g of (preset.girdiler || [])) {
        presetPlatformSecim.set(g.servis_id, g.aksiyon);
        if (g.zaman_plani_id) presetZamanSecim.set(g.servis_id, String(g.zaman_plani_id));
      }
```

`preset-form` submit dinleyicisindeki (`presetDialogAc`'tan hemen sonraki `$('preset-form').addEventListener('submit', ...)` bloğu) `girdiler` üretimini değiştir:

```js
      const girdiler = [...presetPlatformSecim.entries()]
        .map(([servis_id, aksiyon]) => ({
          servis_id, aksiyon,
          zaman_plani_id: presetZamanSecim.has(servis_id) ? Number(presetZamanSecim.get(servis_id)) : null,
        }));
```

- [x] **Step 7: JS sözdizimini doğrula**

Çalıştır: `node --check controlpanel/web/app.js`
Beklenen: hata yok.

- [x] **Step 8: Go tarafında regresyon olmadığını doğrula**

Çalıştır: `go build ./... && go vet ./... && go test ./...`
Beklenen: tüm paketler PASS (bu görev yalnızca HTML/JS değiştirdi, Go regresyon riski yok ama tutarlılık için çalıştırılır).

- [x] **Step 9: Tarayıcıda elle doğrula**

Panel dev sunucusunu başlat (kullanıcının kendi yöntemiyle, bkz. proje CLAUDE.md/README), giriş yap, şunları kontrol et:
- "Zaman planları" sekmesi nav'da görünüyor mu (yönetici girişinde).
- Tekil plan oluşturma: gün seçimi + saat aralığı ile kaydediliyor mu, listede görünüyor mu.
- Bakım penceresiyle (03:00-05:00) çakışan bir aralık denenirse hata gösteriliyor mu.
- Birleşik plan oluşturma: var olan tekil planlardan çoklu seçimle kaydediliyor mu.
- Filtre atama ekranında her kategori satırının yanında 📆 seçici görünüyor mu; bir plan seçilip "Kaydet"e basılınca kalıcı oluyor mu (preset seçimiyle AYNI anda, TEK PUT isteğinde).
- Preset düzenleme diyaloğunda her servis satırının yanında 📆 seçici görünüyor mu, kaydedilince kalıcı oluyor mu.
- Kullanımdaki bir planı silmeye çalışınca engelleniyor mu (409/hata mesajı).

- [x] **Step 10: Commit**

```bash
git add controlpanel/web/index.html controlpanel/web/app.js
git commit -m "panel: Zaman planlari sekmesi + Filtre atama/Preset duzenleme 📆 secicileri"
```

## Self-Review Notları (plan yazarının kendi kontrolü)

- **Spec kapsaması:** Amaç/Kapsam (Task 1,4), Veri modeli (Task 1,3), Zaman değerlendirmesi (Task 1), Karar motoru entegrasyonu (Task 4), Materyalizasyon (Task 5), Bakım penceresi (Task 2), Panel değişiklikleri (Task 7), API yüzeyi (Task 6), Test planı (her task kendi testini taşıyor) — spec'in TÜM bölümleri bir task'a karşılık geliyor.
- **Tip tutarlılığı:** `ZamanPlani`/`ZamanAraligi`/`TurTekil`/`TurBirlesik` Task 1'de tanımlanıp Task 2-7 boyunca AYNI isimlerle kullanıldı; `kuralZamanAktif`/`ZamanPlanlari` (FiltreDurumu alanı) Task 4'te tanımlanıp değişmedi; `ZamanPlaniOlustur/Guncelle/Sil/ZamanPlanlari/ZamanPlanlariHaritasi` imzaları Task 2'de sabitlenip Task 4/5/6'da AYNEN kullanıldı.
- **Yer tutucu taraması:** Kod bloklarının hepsi çalıştırılabilir Go/JS/SQL — hiçbir yerde "TODO"/"benzer şekilde ekle" yok. İlk taslakta Task 7, projenin gerçek sekme/olay-dinleyici mekanizmasını (`data-tab` + `sekmeKur()` + tek `olaylariBagla()`) bilmeden varsayımsal bir `data-sekme`/`DOMContentLoaded` deseni kullanıyordu — `index.html`/`app.js` okunup gerçek satır numaralarıyla (nav satır 57-70, `sekmeKur()` satır 1932, `olaylariBagla()` satır 1977, `atamaKategorileriCiz` satır 1030 vb.) düzeltildi, kod blokları artık projenin mevcut haliyle doğrudan uygulanabilir.

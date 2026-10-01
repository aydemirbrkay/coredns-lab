# Dilim 4 — Gruplar ve Zaman Planları Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Kural ağacına `grup` (istemci bir cihaz grubunun üyesi mi) ve `zaman` (şu an bir zaman planının içinde mi) koşullarını eklemek. Bunlar için Redis deposu, `/api/gruplar` ve `/api/zamanplanlari` uçları ile panelde "Gruplar" ve "Zaman planları" sekmeleri gelir.

**Architecture:** `kural` paketine `Grup` (IP/CIDR üyeleri `/32`-`/128` ağlara derlenir) ve `ZamanPlani` (tekil: gün maskesi + dakika aralığı, gece yarısını aşabilir; birleşik: tekil üyelerin dilimleri) eklenir. Profil, gruplar ve planlar her kayıtta BİRLİKTE derlenir. `Dugum.Grubu`/`Dugum.Plan` derlenmiş nesnelere işaret eder ve hepsi tek `Takas(*Profil)` ile devreye girer. Böylece bir sorgu eski ağacı yeni grup tablosuyla göremez (spec §9.2). Redis'te `dns:gruplar` ve `dns:zaman_planlari` hash'leri (id → JSON) kullanılır.

**Tech Stack:** Go 1.26.6, CoreDNS 1.14.6, go-redis v9 + miniredis, React 19 + react-querybuilder 8.24.1.

**Spec:** `docs/superpowers/specs/2026-09-21-kural-motoru-design.md` — §0.3, §3.2, §3.3, §3.7 (`Simdi`), §5.1-5.2 (`grup`/`zaman` operatörleri), §9 (anahtarlar), §9.2 (tek işaretçi), §10, §11, §12.4.

## Global Constraints

- Go kaynaklarında yorum ve dizgiler ASCII.
- Operatörler: `grup` → `=` (üyesi) / `!=` (üyesi değil). `zaman` → `icinde` / `disinda` (spec §5.2). Değer, grubun/planın ID'si (dizgi: `"3"`).
- Gün kısaltmaları `pzt sal car per cum cmt paz`. Bit 0 = Pazartesi … bit 6 = Pazar. Saat biçimi `SS:DD` (`00:00`–`23:59`). `baslangic == bitis` geçersiz. `baslangic > bitis` gece yarısını aşar ve gün maskesi BAŞLANGIÇ gününe aittir (spec §3.3).
- Birleşik planın üyesi yalnızca TEKİL olabilir (spec §3.3, §10).
- Saat: sunucunun yerel saati. `QueryContext.Simdi` sorgu başına BİR KEZ, `sorgukaydi`'de doldurulur (spec §3.7).
- Bulunamayan grup/plan ID'si, bozuk üye, geçersiz saat ya da gün → YÜKLEME/POST HATASI (spec §10). Boş grup → yaprak `false`.
- Tek atomik işaretçi: `Takas(*Profil)` korunur. Gruplar ve planlar ayrı takas EDİLMEZ, derlenmiş profil onlara işaret eder (spec §9.2'nin "tek işaretçi, üç veri" ilkesi, `Politika` adı yerine mevcut `Profil` tutucusuyla).
- Kayıt: üç parçadan biri değişince diğer ikisi Redis'teki mevcut hâliyle birlikte derlenir. Geçersizse HİÇBİR ŞEY yazılmaz. Kayıtlar bir kilitle sıralanır.
- `POST /api/gruplar` ve `/api/zamanplanlari` yalnızca `application/json` kabul eder (CSRF, `/api/kurallar` ile aynı). Redis kapalıyken GET → 200 + `[]`.
- Sekme sırası: `Panel · Kayıtlar · DNS sorgu kuralları · Kategori ve servisler · Gruplar · Zaman planları · Kullanıcılar` (spec §12.4).

## Review Focus

- **Gece yarısını aşan plan:** "Cuma 22:00–06:00", Cumartesi 02:00'de DOĞRU, Cumartesi 06:00'da ve Cuma 02:00'de YANLIŞ olmalı. → Task 2 `TestTekilPlanGeceYarisiniAsar`.
- **Bir kuralın kullandığı grubu silmek:** 400 dönmeli, Redis'e hiçbir şey yazılmamalı, motor eski hâliyle çalışmaya devam etmeli. → Task 4 `TestGruplarKaydetKullanilanGrubuSilmeyiReddeder`.
- **Kayıt sürerken sorgu değerlendirmesi** (panel grup üyelerini değiştirirken DNS çalışıyor): yarış olmamalı. → Task 4 `TestKayitVeDegerlendirmeEszamanliYarissiz` (`-race`).
- **Redis'teki profil eski/bozukken grup kaydetmek:** grup kaydı reddedilir (motor üç parçayı birlikte derler). Hata mesajı sorunlu kuralı adıyla söylemeli, kullanıcı ne düzelteceğini bilmeli. → Task 4 `TestGruplarKaydetBozukMevcutProfildeKuraliAdlandirir`.
- **Liste sırası:** panel planları ve grupları id sırasıyla görmeli (hash sırası rastgele). → Task 5 `TestListeOkuIdSirasiyla`.

---

## Dosya yapısı

| Dosya | Sorumluluk |
|---|---|
| `kural/grup.go` (+test) | `Grup`, üye derleme, `Icerir` |
| `kural/zaman.go` (+test) | `ZamanPlani`, `dilim`, `Icerir` (gece yarısı), derleme |
| `kural/dugum.go` (değişir), `kural/grupzaman_test.go` | `Grubu`/`Plan` bağları, `baglaIle`, `grup`/`zaman` değerlendirmesi |
| `internal/sorgubaglam/context.go` (değişir) | `Simdi` |
| `kural/dogrula.go` (değişir), `kural/parca_test.go` | `Depo` genişlemesi, `derle`, `kaydet` + kilit, yükleme |
| `kural/*_test.go`, `webpanel/api_test.go` sahte depolar (değişir) | yeni dört metot |
| `redis/politika.go` (+test) | `dns:gruplar` / `dns:zaman_planlari` |
| `sorgukaydi/sorgukaydi.go` (değişir) | `qc.Simdi` |
| `webpanel/api.go` (değişir) | ortak `parcaUcu`, `/api/gruplar`, `/api/zamanplanlari` |
| `ui/src/uclar.js`, `ui/src/sekmeler/GruplarSekmesi.jsx` (yeni), `Sekmeler.jsx`, `App.jsx`, `KullanicilarSekmesi.jsx` | Gruplar sekmesi |
| `ui/src/sekmeler/ZamanPlanlariSekmesi.jsx`, `ui/src/bilesenler/OluDiyaloglar.jsx`, `ui/src/style.css` | Zaman planları sekmesi + diyaloglar |
| `ui/src/sekmeler/DnsKurallariSekmesi.jsx`, `ui/src/bilesenler/KosulDegerKutusu.jsx` | RQB `grup`/`zaman` alanları |

---

### Task 1: `kural/grup.go` — cihaz grubu

**Files:**
- Create: `kural/grup.go`, `kural/grup_test.go`

**Interfaces:**
- Produces: `type Grup struct { ID int; Ad string; Uyeler []string; aglar []*net.IPNet }` (JSON `id`, `ad`, `uyeler`), `func (g *Grup) Icerir(ip net.IP) bool`, `func gruplariDerle(liste []Grup) (map[int]*Grup, error)`

- [ ] **Step 1: Failing testleri yaz** — `kural/grup_test.go`

```go
package kural

import (
	"net"
	"slices"
	"testing"
)

func TestGrupTekIPVeCIDRUyesi(t *testing.T) {
	liste := []Grup{{ID: 1, Ad: " misafir ", Uyeler: []string{"10.38.0.14", " 10.38.1.0/24 ", "", "2001:db8::1"}}}
	gruplar, err := gruplariDerle(liste)
	if err != nil {
		t.Fatalf("gruplariDerle: %v", err)
	}
	g := gruplar[1]
	if g.Ad != "misafir" || !slices.Equal(g.Uyeler, []string{"10.38.0.14", "10.38.1.0/24", "2001:db8::1"}) {
		t.Fatalf("normallestirme: ad=%q uyeler=%v", g.Ad, g.Uyeler)
	}
	testler := []struct {
		ip       string
		beklenen bool
	}{
		{"10.38.0.14", true},
		{"10.38.1.77", true},
		{"10.38.0.15", false},
		{"2001:db8::1", true},
		{"2001:db8::2", false},
	}
	for _, tc := range testler {
		if got := g.Icerir(net.ParseIP(tc.ip)); got != tc.beklenen {
			t.Errorf("Icerir(%s) = %v, beklenen %v", tc.ip, got, tc.beklenen)
		}
	}
	if g.Icerir(nil) {
		t.Error("nil IP icerilmemeli")
	}
}

func TestBosGrupHicbirIPIcermez(t *testing.T) {
	gruplar, err := gruplariDerle([]Grup{{ID: 1, Ad: "bos"}})
	if err != nil {
		t.Fatalf("gruplariDerle: %v", err)
	}
	if gruplar[1].Icerir(net.ParseIP("10.0.0.1")) {
		t.Fatal("bos grup hicbir IP'yi icermemeli")
	}
	if gruplar[1].Uyeler == nil {
		t.Fatal("Uyeler nil degil bos dilim olmali (JSON'da [] yazilsin)")
	}
}

func TestGruplariDerleHatalar(t *testing.T) {
	testler := map[string][]Grup{
		"id sifir":     {{ID: 0, Ad: "a"}},
		"ad bos":       {{ID: 1, Ad: "  "}},
		"tekrar id":    {{ID: 1, Ad: "a"}, {ID: 1, Ad: "b"}},
		"bozuk ip":     {{ID: 1, Ad: "a", Uyeler: []string{"kotu-ip"}}},
		"bozuk cidr":   {{ID: 1, Ad: "a", Uyeler: []string{"10.0.0.0/33"}}},
	}
	for ad, liste := range testler {
		if _, err := gruplariDerle(liste); err == nil {
			t.Errorf("%s: hata bekleniyordu", ad)
		}
	}
}
```

- [ ] **Step 2: Çalıştır, düştüğünü gör**

Run: `go test ./kural/ -run 'Grup' -count=1`
Expected: FAIL — `undefined: gruplariDerle`, `undefined: Grup`

- [ ] **Step 3: Uygula** — `kural/grup.go`

```go
package kural

import (
	"fmt"
	"net"
	"strings"
)

// Grup, bir cihaz kumesi (spec S3.2). Uyeler tek IP ya da CIDR olabilir;
// ikisi de ayni alanda durur cunku "10.38.0.14" ve "10.38.1.0/24"
// kullanicinin gozunde ayni seyin iki yazilisi.
type Grup struct {
	ID     int      `json:"id"`
	Ad     string   `json:"ad"`
	Uyeler []string `json:"uyeler"`

	// aglar, ACILISTA derlenir. Tek IP'ler de /32 (ya da /128) ag olarak
	// durur -- Icerir tek bir dongu gezer, "bu CIDR mi" diye bakmaz.
	aglar []*net.IPNet
}

// Icerir, ip bu gruba ait mi. Sicak yol: ayirma YOK.
func (g *Grup) Icerir(ip net.IP) bool {
	if g == nil || ip == nil {
		return false
	}
	for _, ag := range g.aglar {
		if ag.Contains(ip) {
			return true
		}
	}
	return false
}

// gruplariDerle, grup listesini dogrular ve derler. Ad ve uyeler
// bosluktan kirpilir, bos uye atlanir -- Redis'e bu TEMIZ liste yazilir.
// Bozuk uye, tekrar eden id, bos ad HATA (spec S10).
func gruplariDerle(liste []Grup) (map[int]*Grup, error) {
	gruplar := make(map[int]*Grup, len(liste))
	for i := range liste {
		g := &liste[i]
		g.Ad = strings.TrimSpace(g.Ad)
		if g.ID <= 0 {
			return nil, fmt.Errorf("grup %q: gecersiz id %d", g.Ad, g.ID)
		}
		if g.Ad == "" {
			return nil, fmt.Errorf("grup %d: ad bos olamaz", g.ID)
		}
		if _, varMi := gruplar[g.ID]; varMi {
			return nil, fmt.Errorf("grup id %d iki kez kullanilmis", g.ID)
		}
		temiz := make([]string, 0, len(g.Uyeler))
		g.aglar = nil
		for _, u := range g.Uyeler {
			u = strings.TrimSpace(u)
			if u == "" {
				continue
			}
			ag, err := uyeAgi(u)
			if err != nil {
				return nil, fmt.Errorf("grup %q: %w", g.Ad, err)
			}
			temiz = append(temiz, u)
			g.aglar = append(g.aglar, ag)
		}
		g.Uyeler = temiz
		gruplar[g.ID] = g
	}
	return gruplar, nil
}

// uyeAgi, "10.38.0.14" ya da "10.38.1.0/24" bicimindeki uyeyi aga cevirir.
func uyeAgi(u string) (*net.IPNet, error) {
	if strings.Contains(u, "/") {
		_, ag, err := net.ParseCIDR(u)
		if err != nil {
			return nil, fmt.Errorf("gecersiz uye %q (CIDR cozulemedi)", u)
		}
		return ag, nil
	}
	ip := net.ParseIP(u)
	if ip == nil {
		return nil, fmt.Errorf("gecersiz uye %q (IP ya da CIDR olmali)", u)
	}
	if ip4 := ip.To4(); ip4 != nil {
		return &net.IPNet{IP: ip4, Mask: net.CIDRMask(32, 32)}, nil
	}
	return &net.IPNet{IP: ip, Mask: net.CIDRMask(128, 128)}, nil
}
```

- [ ] **Step 4: Geçtiğini gör**

Run: `gofmt -l kural/grup.go kural/grup_test.go; go test ./kural/ -run 'Grup' -count=1 -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: 3 test PASS

- [ ] **Step 5: Commit**

```bash
git add kural/grup.go kural/grup_test.go
git commit -m "kural: Grup -- IP/CIDR uyeleri aga derlenir, Icerir (spec S3.2)"
```

---

### Task 2: `kural/zaman.go` — tekil ve birleşik zaman planı

**Files:**
- Create: `kural/zaman.go`, `kural/zaman_test.go`

**Interfaces:**
- Produces: `const TekilPlan = "tekil"`, `const BirlesikPlan = "birlesik"`, `type ZamanPlani struct { ID int; Ad, Tur string; Gunler []string; Baslangic, Bitis string; UyeIDler []int; dilimler []dilim }` (JSON `id`, `ad`, `tur`, `gunler`, `baslangic`, `bitis`, `uye_idler`), `func (z *ZamanPlani) Icerir(t time.Time) bool`, `func planlariDerle(liste []ZamanPlani) (map[int]*ZamanPlani, error)`

- [ ] **Step 1: Failing testleri yaz** — `kural/zaman_test.go`

```go
package kural

import (
	"testing"
	"time"
)

// an, 2026-09-28 Pazartesi ile baslayan haftada gun + "SS:DD" anini
// yerel saatle kurar.
func an(t *testing.T, gun, saat string) time.Time {
	t.Helper()
	sira := map[string]int{"pzt": 0, "sal": 1, "car": 2, "per": 3, "cum": 4, "cmt": 5, "paz": 6}
	s, err := time.ParseInLocation("15:04", saat, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	return time.Date(2026, 9, 28+sira[gun], s.Hour(), s.Minute(), 0, 0, time.Local)
}

func tekPlan(t *testing.T, liste ...ZamanPlani) map[int]*ZamanPlani {
	t.Helper()
	planlar, err := planlariDerle(liste)
	if err != nil {
		t.Fatalf("planlariDerle: %v", err)
	}
	return planlar
}

func TestTekilPlanGunIci(t *testing.T) {
	z := tekPlan(t, ZamanPlani{ID: 1, Ad: "ders", Tur: TekilPlan,
		Gunler: []string{"pzt", "sal", "car", "per", "cum"}, Baslangic: "08:30", Bitis: "16:00"})[1]
	testler := []struct {
		gun, saat string
		beklenen  bool
	}{
		{"pzt", "08:30", true},
		{"pzt", "15:59", true},
		{"pzt", "16:00", false},
		{"pzt", "08:29", false},
		{"cmt", "10:00", false},
	}
	for _, tc := range testler {
		if got := z.Icerir(an(t, tc.gun, tc.saat)); got != tc.beklenen {
			t.Errorf("%s %s: Icerir = %v, beklenen %v", tc.gun, tc.saat, got, tc.beklenen)
		}
	}
}

// Spec S3.3: gun maskesi BASLANGIC gunune aittir. "Cuma 22:00-06:00"
// Cumartesi 02:00'de dogru (Cuma'nin diliminde), Cuma 02:00'de yanlis.
func TestTekilPlanGeceYarisiniAsar(t *testing.T) {
	z := tekPlan(t, ZamanPlani{ID: 1, Ad: "gece", Tur: TekilPlan,
		Gunler: []string{"cum"}, Baslangic: "22:00", Bitis: "06:00"})[1]
	testler := []struct {
		gun, saat string
		beklenen  bool
	}{
		{"cum", "23:00", true},
		{"cmt", "02:00", true},
		{"cmt", "06:00", false},
		{"cum", "02:00", false},
		{"cmt", "23:00", false},
	}
	for _, tc := range testler {
		if got := z.Icerir(an(t, tc.gun, tc.saat)); got != tc.beklenen {
			t.Errorf("%s %s: Icerir = %v, beklenen %v", tc.gun, tc.saat, got, tc.beklenen)
		}
	}
}

func TestBirlesikPlanUyeleriBirlestirir(t *testing.T) {
	planlar := tekPlan(t,
		ZamanPlani{ID: 3, Ad: "ikisi", Tur: BirlesikPlan, UyeIDler: []int{1, 2}},
		ZamanPlani{ID: 1, Ad: "sabah", Tur: TekilPlan, Gunler: []string{"pzt"}, Baslangic: "08:00", Bitis: "12:00"},
		ZamanPlani{ID: 2, Ad: "ogle", Tur: TekilPlan, Gunler: []string{"sal"}, Baslangic: "13:00", Bitis: "14:00"},
	)
	z := planlar[3]
	if !z.Icerir(an(t, "pzt", "09:00")) || !z.Icerir(an(t, "sal", "13:30")) {
		t.Error("birlesik plan uyelerinin dilimlerini kapsamali")
	}
	if z.Icerir(an(t, "sal", "09:00")) {
		t.Error("hicbir uyenin kapsamadigi an icerilmemeli")
	}
}

func TestPlanlariDerleHatalar(t *testing.T) {
	tekil := func(ad string, gunler []string, bas, bit string) ZamanPlani {
		return ZamanPlani{ID: 1, Ad: ad, Tur: TekilPlan, Gunler: gunler, Baslangic: bas, Bitis: bit}
	}
	testler := map[string][]ZamanPlani{
		"id sifir":              {{ID: 0, Ad: "a", Tur: TekilPlan, Gunler: []string{"pzt"}, Baslangic: "01:00", Bitis: "02:00"}},
		"ad bos":                {tekil(" ", []string{"pzt"}, "01:00", "02:00")},
		"tekrar id":             {tekil("a", []string{"pzt"}, "01:00", "02:00"), tekil("b", []string{"pzt"}, "01:00", "02:00")},
		"bilinmeyen tur":        {{ID: 1, Ad: "a", Tur: "haftalik"}},
		"bilinmeyen gun":        {tekil("a", []string{"pazartesi"}, "01:00", "02:00")},
		"gun yok":               {tekil("a", nil, "01:00", "02:00")},
		"gecersiz saat":         {tekil("a", []string{"pzt"}, "25:00", "02:00")},
		"tek haneli saat":       {tekil("a", []string{"pzt"}, "8:30", "09:00")},
		"bas bit esit":          {tekil("a", []string{"pzt"}, "09:00", "09:00")},
		"birlesik uyesiz":       {{ID: 1, Ad: "a", Tur: BirlesikPlan}},
		"uye bulunamadi":        {{ID: 1, Ad: "a", Tur: BirlesikPlan, UyeIDler: []int{9}}},
		"birlesik uye birlesik": {{ID: 1, Ad: "a", Tur: BirlesikPlan, UyeIDler: []int{2}}, {ID: 2, Ad: "b", Tur: BirlesikPlan, UyeIDler: []int{1}}},
	}
	for ad, liste := range testler {
		if _, err := planlariDerle(liste); err == nil {
			t.Errorf("%s: hata bekleniyordu", ad)
		}
	}
}
```

- [ ] **Step 2: Çalıştır, düştüğünü gör**

Run: `go test ./kural/ -run 'Plan' -count=1`
Expected: FAIL — `undefined: planlariDerle`, `undefined: ZamanPlani`

- [ ] **Step 3: Uygula** — `kural/zaman.go`

```go
package kural

import (
	"fmt"
	"strings"
	"time"
)

// Plan turleri (spec S3.3).
const (
	TekilPlan    = "tekil"
	BirlesikPlan = "birlesik"
)

// gunBitleri, panel kisaltmasi -> bit. Bit 0 = Pazartesi ... bit 6 = Pazar.
var gunBitleri = map[string]uint8{
	"pzt": 1 << 0, "sal": 1 << 1, "car": 1 << 2, "per": 1 << 3,
	"cum": 1 << 4, "cmt": 1 << 5, "paz": 1 << 6,
}

// ZamanPlani. Iki tur:
//
//	"tekil"    -> Gunler + Baslangic..Bitis
//	"birlesik" -> UyeIDler'deki TEKIL planlarin BIRLESIMI
type ZamanPlani struct {
	ID  int    `json:"id"`
	Ad  string `json:"ad"`
	Tur string `json:"tur"`

	// --- tekil ---
	Gunler    []string `json:"gunler,omitempty"`
	Baslangic string   `json:"baslangic,omitempty"`
	Bitis     string   `json:"bitis,omitempty"`

	// --- birlesik ---
	UyeIDler []int `json:"uye_idler,omitempty"`

	// dilimler, ACILISTA derlenir. Birlesik plan uyelerinin dilimlerinin
	// birlesimidir -- Icerir'in iki ayri dali yok, tur farki yalnizca
	// derleme aninda var.
	dilimler []dilim
}

// dilim, tek bir gun kumesi + saat araligi (gun basindan DAKIKA).
type dilim struct {
	gunler    uint8
	baslangic int
	bitis     int
}

// gunBiti, Go'nun Weekday'ini (Pazar=0) bizim bit duzenimize cevirir.
func gunBiti(g time.Weekday) uint8 {
	return 1 << ((uint(g) + 6) % 7)
}

// icerir: gun ici aralik ya da gece yarisini asan aralik. Asan aralikta
// gun maskesi BASLANGIC gunune aittir -- "Cuma 22:00-06:00" Cumartesi
// 02:00'de DUN (Cuma) maskede oldugu icin dogrudur (spec S3.3).
func (d dilim) icerir(bugun, dun uint8, m int) bool {
	if d.baslangic < d.bitis {
		return d.gunler&bugun != 0 && d.baslangic <= m && m < d.bitis
	}
	return (d.gunler&bugun != 0 && m >= d.baslangic) || (d.gunler&dun != 0 && m < d.bitis)
}

// Icerir, t bu planin icinde mi. Saat t'nin kendi konumundaki duvar
// saatidir (sorgukaydi time.Now() verir: sunucunun yerel saati). Sicak
// yol: ayirma YOK.
func (z *ZamanPlani) Icerir(t time.Time) bool {
	if z == nil {
		return false
	}
	bugun := gunBiti(t.Weekday())
	dun := gunBiti((t.Weekday() + 6) % 7)
	m := t.Hour()*60 + t.Minute()
	for _, d := range z.dilimler {
		if d.icerir(bugun, dun, m) {
			return true
		}
	}
	return false
}

// saatDakika, "SS:DD"yi gun basindan dakikaya cevirir.
func saatDakika(s string) (int, error) {
	t, err := time.Parse("15:04", s)
	if err != nil || len(s) != 5 {
		return 0, fmt.Errorf("gecersiz saat %q (SS:DD olmali)", s)
	}
	return t.Hour()*60 + t.Minute(), nil
}

// planlariDerle, plan listesini dogrular ve derler (spec S3.3, S10). Iki
// gecis: once tekil planlar (dilimleri hesaplanir), sonra birlesik planlar
// uyelerinin dilimlerini toplar -- liste sirasindan bagimsiz.
func planlariDerle(liste []ZamanPlani) (map[int]*ZamanPlani, error) {
	planlar := make(map[int]*ZamanPlani, len(liste))
	for i := range liste {
		z := &liste[i]
		z.Ad = strings.TrimSpace(z.Ad)
		if z.ID <= 0 {
			return nil, fmt.Errorf("plan %q: gecersiz id %d", z.Ad, z.ID)
		}
		if z.Ad == "" {
			return nil, fmt.Errorf("plan %d: ad bos olamaz", z.ID)
		}
		if _, varMi := planlar[z.ID]; varMi {
			return nil, fmt.Errorf("plan id %d iki kez kullanilmis", z.ID)
		}
		planlar[z.ID] = z
		z.dilimler = nil

		switch z.Tur {
		case TekilPlan:
			var maske uint8
			for _, g := range z.Gunler {
				bit, ok := gunBitleri[g]
				if !ok {
					return nil, fmt.Errorf("plan %q: gecersiz gun %q", z.Ad, g)
				}
				maske |= bit
			}
			if maske == 0 {
				return nil, fmt.Errorf("plan %q: en az bir gun secilmeli", z.Ad)
			}
			bas, err := saatDakika(z.Baslangic)
			if err != nil {
				return nil, fmt.Errorf("plan %q: %w", z.Ad, err)
			}
			bit, err := saatDakika(z.Bitis)
			if err != nil {
				return nil, fmt.Errorf("plan %q: %w", z.Ad, err)
			}
			if bas == bit {
				return nil, fmt.Errorf("plan %q: baslangic ve bitis ayni olamaz", z.Ad)
			}
			z.UyeIDler = nil
			z.dilimler = []dilim{{gunler: maske, baslangic: bas, bitis: bit}}
		case BirlesikPlan:
			z.Gunler, z.Baslangic, z.Bitis = nil, "", ""
			if len(z.UyeIDler) == 0 {
				return nil, fmt.Errorf("plan %q: birlesik plan en az bir uye icermeli", z.Ad)
			}
		default:
			return nil, fmt.Errorf("plan %q: gecersiz tur %q", z.Ad, z.Tur)
		}
	}

	for i := range liste {
		z := &liste[i]
		if z.Tur != BirlesikPlan {
			continue
		}
		for _, uid := range z.UyeIDler {
			uye := planlar[uid]
			if uye == nil {
				return nil, fmt.Errorf("plan %q: uye plan %d bulunamadi", z.Ad, uid)
			}
			if uye.Tur != TekilPlan {
				return nil, fmt.Errorf("plan %q: birlesik planin uyesi birlesik olamaz (%q)", z.Ad, uye.Ad)
			}
			z.dilimler = append(z.dilimler, uye.dilimler...)
		}
	}
	return planlar, nil
}
```

- [ ] **Step 4: Geçtiğini gör**

Run: `gofmt -l kural/zaman.go kural/zaman_test.go; go test ./kural/ -run 'Plan' -count=1 -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: 4 test PASS

- [ ] **Step 5: Commit**

```bash
git add kural/zaman.go kural/zaman_test.go
git commit -m "kural: ZamanPlani -- tekil/birlesik, gece yarisini asan aralik (spec S3.3)"
```

---

### Task 3: `grup`/`zaman` yaprakları ve `QueryContext.Simdi`

**Files:**
- Modify: `internal/sorgubaglam/context.go` (`Simdi`)
- Modify: `kural/dugum.go` (`Grubu`/`Plan` alanları, `Bagla` → `baglaIle`, iki yeni `case`)
- Test: `kural/grupzaman_test.go`

**Interfaces:**
- Consumes: `Grup`, `ZamanPlani`, `gruplariDerle`, `planlariDerle` (Task 1-2), `qcTam` (`kural/dugum_test.go`), `an` (Task 2)
- Produces: `QueryContext.Simdi time.Time`. `Dugum.Grubu *Grup`, `Dugum.Plan *ZamanPlani`. `func (d *Dugum) baglaIle(gruplar map[int]*Grup, planlar map[int]*ZamanPlani) error`. `Bagla()` = `baglaIle(nil, nil)`.

- [ ] **Step 1: Failing testleri yaz** — `kural/grupzaman_test.go`

```go
package kural

import (
	"encoding/json"
	"fmt"
	"testing"
)

func bagliYaprak(t *testing.T, alan, op, deger string, gruplar map[int]*Grup, planlar map[int]*ZamanPlani) *Dugum {
	t.Helper()
	var d Dugum
	if err := json.Unmarshal([]byte(fmt.Sprintf(`{"field":%q,"operator":%q,"value":%q}`, alan, op, deger)), &d); err != nil {
		t.Fatal(err)
	}
	if err := d.baglaIle(gruplar, planlar); err != nil {
		t.Fatalf("baglaIle: %v", err)
	}
	return &d
}

func TestGrupYapragiUyelik(t *testing.T) {
	gruplar, err := gruplariDerle([]Grup{{ID: 1, Ad: "misafir", Uyeler: []string{"10.38.0.0/24"}}})
	if err != nil {
		t.Fatal(err)
	}
	uye, disari := qcTam("a.com", "10.38.0.5", "", ""), qcTam("a.com", "10.0.0.1", "", "")
	esit := bagliYaprak(t, "grup", "=", "1", gruplar, nil)
	degil := bagliYaprak(t, "grup", "!=", "1", gruplar, nil)
	if !esit.Degerlendir(uye) || esit.Degerlendir(disari) {
		t.Error("'=' uyelik demek")
	}
	if degil.Degerlendir(uye) || !degil.Degerlendir(disari) {
		t.Error("'!=' uye degil demek")
	}
}

func TestZamanYapragiIcindeDisinda(t *testing.T) {
	planlar, err := planlariDerle([]ZamanPlani{{ID: 1, Ad: "mesai", Tur: TekilPlan, Gunler: []string{"pzt"}, Baslangic: "08:00", Bitis: "17:00"}})
	if err != nil {
		t.Fatal(err)
	}
	icinde := bagliYaprak(t, "zaman", "icinde", "1", nil, planlar)
	disinda := bagliYaprak(t, "zaman", "disinda", "1", nil, planlar)
	q := qcTam("a.com", "10.0.0.1", "", "")
	q.Simdi = an(t, "pzt", "09:00")
	if !icinde.Degerlendir(q) || disinda.Degerlendir(q) {
		t.Error("pzt 09:00 mesai icinde")
	}
	q.Simdi = an(t, "pzt", "18:00")
	if icinde.Degerlendir(q) || !disinda.Degerlendir(q) {
		t.Error("pzt 18:00 mesai disinda")
	}
}

func TestBaglaBulunamayanGrupVePlanHataVerir(t *testing.T) {
	for _, ham := range []string{
		`{"field":"grup","operator":"=","value":"9"}`,
		`{"field":"grup","operator":"=","value":"x"}`,
		`{"field":"zaman","operator":"icinde","value":"9"}`,
	} {
		var d Dugum
		if err := json.Unmarshal([]byte(ham), &d); err != nil {
			t.Fatal(err)
		}
		if err := d.Bagla(); err == nil {
			t.Errorf("tablosuz Bagla hata vermeliydi: %s", ham)
		}
	}
}
```

- [ ] **Step 2: Çalıştır, düştüğünü gör**

Run: `go vet ./kural/ 2>&1 | head -3`
Expected: `d.baglaIle undefined`, `q.Simdi undefined`

- [ ] **Step 3: Uygula**

`internal/sorgubaglam/context.go` — import'a `"time"`. `QueryContext`'in son alanından sonra:

```go
	// Simdi, sorgunun ani -- SORGU BASINA BIR KEZ (sorgukaydi doldurur).
	// Ayni agacin iki zaman yapragi farkli anlari gormesin (spec S3.7).
	Simdi time.Time
```

`kural/dugum.go` — `Dugum` struct'ının `Agi *net.IPNet` alanından sonra:

```go
	// Grubu/Plan -- grup/zaman yapraklari icin, baglaIle'de ACILISTA
	// derlenmis politikadan cozulur (spec S3.1). Deger bir ID'dir.
	Grubu *Grup
	Plan  *ZamanPlani
```

`func (d *Dugum) Bagla() error {` satırını şu iki fonksiyon başlığıyla değiştir (gövde aynı kalır, yalnızca özyinelemeli çağrı değişir):

```go
func (d *Dugum) Bagla() error { return d.baglaIle(nil, nil) }

// baglaIle, Bagla'nin grup/zaman tablolariyla calisan hali: grup ve
// zaman yapraklari verilen tablolardan cozulur; bulunamayan ID HATA.
func (d *Dugum) baglaIle(gruplar map[int]*Grup, planlar map[int]*ZamanPlani) error {
```

Gövdedeki `if err := d.Cocuklar[i].Bagla(); err != nil {` → `if err := d.Cocuklar[i].baglaIle(gruplar, planlar); err != nil {`.

`baglaIle`'nin `switch d.Alan`'ına `default`'tan ÖNCE (import'a `"strconv"`):

```go
	case "grup":
		id, err := strconv.Atoi(d.Deger)
		if err != nil || gruplar[id] == nil {
			return fmt.Errorf("grup %q bulunamadi", d.Deger)
		}
		d.Grubu = gruplar[id]
		if d.Operator != "=" && d.Operator != "!=" {
			log.Warningf("bilinmeyen grup operatoru: %q", d.Operator)
		}

	case "zaman":
		id, err := strconv.Atoi(d.Deger)
		if err != nil || planlar[id] == nil {
			return fmt.Errorf("zaman plani %q bulunamadi", d.Deger)
		}
		d.Plan = planlar[id]
		if d.Operator != "icinde" && d.Operator != "disinda" {
			log.Warningf("bilinmeyen zaman operatoru: %q", d.Operator)
		}
```

`yapragiDegerlendir`'in `switch d.Alan`'ına `case "cevap_ulke":` dalından SONRA:

```go
	// grup: "=" UYELIK demektir (spec S5.2).
	case "grup":
		if d.Grubu == nil {
			return false
		}
		uye := d.Grubu.Icerir(qc.IstemciIP)
		if d.Operator == "!=" {
			return !uye
		}
		return uye

	case "zaman":
		if d.Plan == nil {
			return false
		}
		icinde := d.Plan.Icerir(qc.Simdi)
		if d.Operator == "disinda" {
			return !icinde
		}
		return icinde
```

- [ ] **Step 4: Geçtiğini gör**

Run: `gofmt -l kural/ internal/sorgubaglam/ | grep -v yanit.go; go vet ./kural/ ./internal/sorgubaglam/ && go test ./kural/ ./internal/sorgubaglam/ -count=1 -race`
Expected: iki paket `ok`

- [ ] **Step 5: Commit**

```bash
git add internal/sorgubaglam/context.go kural/
git commit -m "kural: grup/zaman yapraklari (Grubu/Plan baglari), QueryContext.Simdi (spec S3.1, S3.7, S5.2)"
```

---

### Task 4: Üç parçalı politika — derleme, kayıt, yükleme

**Files:**
- Modify: `kural/dogrula.go` (`Depo`, `YuklePolitika`, `ProfilBekle`, kayıt, `derle`, `profiliDerle`)
- Modify: `kural/dogrula_test.go` (`sahteDepo`), `kural/bekle_test.go` (`esZamanliDepo`), `webpanel/api_test.go` (`sahteDepo`)
- Test: `kural/parca_test.go`

**Interfaces:**
- Consumes: `gruplariDerle`, `planlariDerle`, `(*Dugum).baglaIle` (Task 1-3)
- Produces:
  - `Depo` interface'ine `GruplarJSON(ctx) ([]byte, bool)`, `GruplarJSONYaz(ctx, []byte) error`, `PlanlarJSON(ctx) ([]byte, bool)`, `PlanlarJSONYaz(ctx, []byte) error` eklenir.
  - `func GruplarKaydet(ctx context.Context, dep Depo, ham []byte) error`, `func PlanlarKaydet(ctx context.Context, dep Depo, ham []byte) error`. `ProfilKaydet` aynı imza.
  - paket içi: `func derle(profilHam, gruplarHam, planlarHam []byte) (*Profil, []Grup, []ZamanPlani, error)`, `func profiliDerle(ham []byte, gruplar map[int]*Grup, planlar map[int]*ZamanPlani) (*Profil, error)`. `ayristirVeDogrula(ham)` = `profiliDerle(ham, nil, nil)` (mevcut testler için).

- [ ] **Step 1: Sahte depolara yeni metotları ekle** (derleme bunlarsız kırılır, test değildir)

`kural/dogrula_test.go` ve `webpanel/api_test.go`'daki `sahteDepo`'ya alanlar `gruplar, planlar, sonGruplar, sonPlanlar []byte` ve şu metotlar:

```go
func (s *sahteDepo) GruplarJSON(context.Context) ([]byte, bool) { return s.gruplar, s.gruplar != nil }
func (s *sahteDepo) GruplarJSONYaz(_ context.Context, veri []byte) error {
	if s.yazHatasi != nil {
		return s.yazHatasi
	}
	s.sonGruplar = veri
	return nil
}
func (s *sahteDepo) PlanlarJSON(context.Context) ([]byte, bool) { return s.planlar, s.planlar != nil }
func (s *sahteDepo) PlanlarJSONYaz(_ context.Context, veri []byte) error {
	if s.yazHatasi != nil {
		return s.yazHatasi
	}
	s.sonPlanlar = veri
	return nil
}
```

`kural/bekle_test.go`'daki `esZamanliDepo`'ya alanlar `gruplar, planlar []byte` ve (yazılan, okunanın yerine geçer):

```go
func (s *esZamanliDepo) GruplarJSON(context.Context) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gruplar, s.gruplar != nil
}
func (s *esZamanliDepo) GruplarJSONYaz(_ context.Context, veri []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gruplar = veri
	return nil
}
func (s *esZamanliDepo) PlanlarJSON(context.Context) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.planlar, s.planlar != nil
}
func (s *esZamanliDepo) PlanlarJSONYaz(_ context.Context, veri []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.planlar = veri
	return nil
}
```

- [ ] **Step 2: Failing testleri yaz** — `kural/parca_test.go`

```go
package kural

import (
	"context"
	"strings"
	"sync"
	"testing"
)

const (
	grupluProfil = `{"ad":"varsayilan","yonlendirmeler":[],"kurallar":[{"id":1,"ad":"misafir engel","aksiyon":"block","block_bicimi":"ZERO_IP",` +
		`"kosul":{"combinator":"and","rules":[{"field":"grup","operator":"=","value":"1"}]}}]}`
	birGrup = `[{"id":1,"ad":"misafir","uyeler":["10.38.0.0/24"]}]`
)

// Review Focus: kuralin kullandigi grup silinemez; hicbir sey yazilmaz.
func TestGruplarKaydetKullanilanGrubuSilmeyiReddeder(t *testing.T) {
	depo := &sahteDepo{govde: []byte(grupluProfil), varMi: true, gruplar: []byte(birGrup)}
	err := GruplarKaydet(context.Background(), depo, []byte(`[]`))
	if err == nil || !strings.Contains(err.Error(), "grup") {
		t.Fatalf("kullanilan grup silinememeli, err=%v", err)
	}
	if depo.sonGruplar != nil {
		t.Fatal("gecersiz kayitta Redis'e yazilmamali")
	}
}

func TestProfilKaydetBulunamayanGrubaBakanKuraliReddeder(t *testing.T) {
	depo := &sahteDepo{gruplar: []byte(`[]`)}
	if err := ProfilKaydet(context.Background(), depo, []byte(grupluProfil)); err == nil {
		t.Fatal("olmayan gruba bakan kural reddedilmeli")
	}
	if depo.sonYazilan != nil {
		t.Fatal("gecersiz profil yazilmamali")
	}
}

// Grup uyeleri degisince AYNI kural yeni uyeleri gormeli: profil
// yeniden derlenip tek isaretcide takas edilir.
func TestGruplarKaydetYeniUyelerHemenDevrede(t *testing.T) {
	depo := &sahteDepo{govde: []byte(grupluProfil), varMi: true, gruplar: []byte(birGrup)}
	t.Cleanup(func() { Takas(nil) })
	if err := GruplarKaydet(context.Background(), depo, []byte(`[{"id":1,"ad":" misafir ","uyeler":[" 192.168.5.0/24 "]}]`)); err != nil {
		t.Fatalf("GruplarKaydet: %v", err)
	}
	if !strings.Contains(string(depo.sonGruplar), `"ad":"misafir","uyeler":["192.168.5.0/24"]`) {
		t.Fatalf("normallestirilmis liste yazilmali: %s", depo.sonGruplar)
	}
	kosul := &Aktif().Kurallar[0].Kosul
	if !kosul.Degerlendir(qcTam("a.com", "192.168.5.9", "", "")) || kosul.Degerlendir(qcTam("a.com", "10.38.0.5", "", "")) {
		t.Fatal("yeni uyeler devrede olmali, eskiler olmamali")
	}
}

func TestPlanlarKaydetBirlesikUyesiBirlesikReddedilir(t *testing.T) {
	depo := &sahteDepo{}
	ham := `[{"id":1,"ad":"a","tur":"birlesik","uye_idler":[2]},{"id":2,"ad":"b","tur":"birlesik","uye_idler":[1]}]`
	if err := PlanlarKaydet(context.Background(), depo, []byte(ham)); err == nil || !strings.Contains(err.Error(), "birlesik") {
		t.Fatalf("birlesik uye reddedilmeli, err=%v", err)
	}
	if depo.sonPlanlar != nil {
		t.Fatal("gecersiz plan listesi yazilmamali")
	}
}

func TestYuklePolitikaUcParcayiBirlikteYukler(t *testing.T) {
	profil := `{"ad":"varsayilan","yonlendirmeler":[],"kurallar":[{"id":1,"ad":"k","aksiyon":"block","block_bicimi":"ZERO_IP",` +
		`"kosul":{"combinator":"and","rules":[{"field":"grup","operator":"=","value":"1"},{"field":"zaman","operator":"icinde","value":"1"}]}}]}`
	planlar := `[{"id":1,"ad":"hep","tur":"tekil","gunler":["pzt","sal","car","per","cum","cmt","paz"],"baslangic":"00:00","bitis":"23:59"}]`
	depo := &sahteDepo{govde: []byte(profil), varMi: true, gruplar: []byte(birGrup), planlar: []byte(planlar)}
	t.Cleanup(func() { Takas(nil) })
	if err := YuklePolitika(context.Background(), depo); err != nil {
		t.Fatalf("YuklePolitika: %v", err)
	}
	q := qcTam("a.com", "10.38.0.5", "", "")
	q.Simdi = an(t, "car", "12:00")
	if !Aktif().Kurallar[0].Kosul.Degerlendir(q) {
		t.Fatal("grup + zaman kurali eslesmeliydi")
	}
}

// Review Focus: Redis'teki profil bozukken (eski panelin block_bicimi'siz
// kurali) grup kaydi reddedilir -- hata sorunlu kurali ADIYLA soyler.
func TestGruplarKaydetBozukMevcutProfildeKuraliAdlandirir(t *testing.T) {
	eski := `{"ad":"varsayilan","kurallar":[{"id":1,"ad":"ytb veya tw","aksiyon":"block",` +
		`"kosul":{"combinator":"or","rules":[{"field":"platform","operator":"=","value":"youtube"}]}}]}`
	depo := &sahteDepo{govde: []byte(eski), varMi: true}
	if err := GruplarKaydet(context.Background(), depo, []byte(birGrup)); err == nil || !strings.Contains(err.Error(), "ytb veya tw") {
		t.Fatalf("hata sorunlu kurali adlandirmali, err=%v", err)
	}
}

// Review Focus / spec S11: N goroutine surekli Degerlendir cagirirken
// politika kaydedilip takas edilir; -race temiz kalmali.
func TestKayitVeDegerlendirmeEszamanliYarissiz(t *testing.T) {
	depo := &esZamanliDepo{govde: []byte(grupluProfil), varMi: true, gruplar: []byte(birGrup)}
	t.Cleanup(func() { Takas(nil) })
	if err := YuklePolitika(context.Background(), depo); err != nil {
		t.Fatalf("YuklePolitika: %v", err)
	}
	var wg sync.WaitGroup
	dur := make(chan struct{})
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			q := qcTam("a.com", "10.38.0.5", "", "")
			for {
				select {
				case <-dur:
					return
				default:
				}
				if p := Aktif(); p != nil && len(p.Kurallar) > 0 {
					p.Kurallar[0].Kosul.Degerlendir(q)
				}
			}
		}()
	}
	for i := 0; i < 50; i++ {
		uye := "10.38.0.0/24"
		if i%2 == 1 {
			uye = "192.168.0.0/16"
		}
		if err := GruplarKaydet(context.Background(), depo, []byte(`[{"id":1,"ad":"misafir","uyeler":["`+uye+`"]}]`)); err != nil {
			t.Fatal(err)
		}
	}
	close(dur)
	wg.Wait()
}
```

- [ ] **Step 3: Çalıştır, düştüğünü gör**

Run: `go vet ./kural/ 2>&1 | head -3`
Expected: `undefined: GruplarKaydet`, `undefined: PlanlarKaydet`

- [ ] **Step 4: Uygula** — `kural/dogrula.go`

Import'a `"sync"` ekle. `type Depo interface {...}` tanımını ve doc yorumunu şununla değiştir:

```go
// Depo, politikanin uc parcasinin (profil, gruplar, planlar) HAM JSON'unu
// tasir. Tipler (Profil vb.) DEGIL -- redis paketinin bu tipleri
// TANIMASINI gerektirmemek icin (import dongusu onlemi, spec S9).
// *redis.Client bu arayuzu YAPISAL olarak karsilar. Gruplar ve planlar
// birer JSON DIZISI olarak gidip gelir.
type Depo interface {
	ProfilJSON(ctx context.Context) ([]byte, bool)
	ProfilJSONYaz(ctx context.Context, veri []byte) error
	GruplarJSON(ctx context.Context) ([]byte, bool)
	GruplarJSONYaz(ctx context.Context, veri []byte) error
	PlanlarJSON(ctx context.Context) ([]byte, bool)
	PlanlarJSONYaz(ctx context.Context, veri []byte) error
}
```

`YuklePolitika` gövdesindeki son dört satırı (`pol, err := ayristirVeDogrula(ham)` … `return nil`) şununla değiştir:

```go
	return politikayiYukle(ctx, dep, ham)
}

// politikayiYukle, kayitli profili Redis'teki gruplar ve planlarla
// BIRLIKTE derleyip takas eder; gecersizse eskisi kalir (spec S10).
func politikayiYukle(ctx context.Context, dep Depo, profilHam []byte) error {
	gruplarHam, _ := dep.GruplarJSON(ctx)
	planlarHam, _ := dep.PlanlarJSON(ctx)
	pol, _, _, err := derle(profilHam, gruplarHam, planlarHam)
	if err != nil {
		return fmt.Errorf("profil yuklenemedi: %w", err)
	}
	Takas(pol)
	return nil
```

`ProfilBekle`'deki şu bloğu:

```go
		pol, err := ayristirVeDogrula(ham)
		if err != nil {
			log.Errorf("profil yuklenemedi: %v -- kurallar UYGULANMIYOR, panelden duzeltilip kaydedilene kadar her sey izinli", err)
			return
		}
		Takas(pol)
```

şununla değiştir:

```go
		if err := politikayiYukle(ctx, dep, ham); err != nil {
			log.Errorf("%v -- kurallar UYGULANMIYOR, panelden duzeltilip kaydedilene kadar her sey izinli", err)
			return
		}
```

`ProfilKaydet`'in doc yorumu ve gövdesini tümüyle şununla değiştir:

```go
// Parca, politikanin panelden AYRI AYRI kaydedilen uc parcasi.
type Parca int

const (
	ParcaProfil Parca = iota
	ParcaGruplar
	ParcaPlanlar
)

// kaydetKilit, kayitlari SIRALAR: iki eszamanli kayit (orn. grup silme +
// o gruba bakan kural ekleme) birbirinin ESKI halini okuyup birlikte
// gecersiz bir duruma yazmasin.
var kaydetKilit sync.Mutex

// ProfilKaydet, GruplarKaydet, PlanlarKaydet: panelin uc POST'u. Dogrulama
// basarisizsa NE Redis'e NE RAM'e hicbir sey yazilmaz (spec S12.2).
func ProfilKaydet(ctx context.Context, dep Depo, ham []byte) error {
	return kaydet(ctx, dep, ParcaProfil, ham)
}

func GruplarKaydet(ctx context.Context, dep Depo, ham []byte) error {
	return kaydet(ctx, dep, ParcaGruplar, ham)
}

func PlanlarKaydet(ctx context.Context, dep Depo, ham []byte) error {
	return kaydet(ctx, dep, ParcaPlanlar, ham)
}

// kaydet, degisen parcayi digerlerinin Redis'teki MEVCUT halleriyle
// BIRLIKTE derler (bir grup silinince ona bakan kural da yakalanir).
// Gecerliyse YALNIZCA degisen parca -- normallestirilmis haliyle --
// yazilir ve politika tek isaretcide takas edilir (spec S9.2).
func kaydet(ctx context.Context, dep Depo, parca Parca, ham []byte) error {
	kaydetKilit.Lock()
	defer kaydetKilit.Unlock()

	profilHam, _ := dep.ProfilJSON(ctx)
	gruplarHam, _ := dep.GruplarJSON(ctx)
	planlarHam, _ := dep.PlanlarJSON(ctx)
	switch parca {
	case ParcaProfil:
		profilHam = ham
	case ParcaGruplar:
		gruplarHam = ham
	case ParcaPlanlar:
		planlarHam = ham
	}

	pol, gruplar, planlar, err := derle(profilHam, gruplarHam, planlarHam)
	if err != nil {
		return err
	}

	// Yonlendirmeler FILTRELENMIS, uyeler/adlar KIRPILMIS: Redis'e
	// admin'in gonderdigi HAM govde degil, temizlenmis govde yazilir.
	var veri []byte
	switch parca {
	case ParcaProfil:
		veri, err = json.Marshal(pol)
	case ParcaGruplar:
		veri, err = json.Marshal(gruplar)
	case ParcaPlanlar:
		veri, err = json.Marshal(planlar)
	}
	if err != nil {
		return fmt.Errorf("serilestirilemedi: %w", err)
	}
	switch parca {
	case ParcaProfil:
		err = dep.ProfilJSONYaz(ctx, veri)
	case ParcaGruplar:
		err = dep.GruplarJSONYaz(ctx, veri)
	case ParcaPlanlar:
		err = dep.PlanlarJSONYaz(ctx, veri)
	}
	if err != nil {
		return fmt.Errorf("redis'e yazilamadi: %w", err)
	}

	if parca == ParcaProfil {
		profilGoruldu.Store(true)
	}
	Takas(pol)
	return nil
}

// derle, uc parcayi BIRLIKTE derler: once gruplar ve planlar, sonra
// profilin agaci onlara baglanir. Bos parca bos sayilir. Herhangi biri
// gecersizse ya da profil olmayan bir grup/plana bakiyorsa HATA (S10).
func derle(profilHam, gruplarHam, planlarHam []byte) (*Profil, []Grup, []ZamanPlani, error) {
	gruplarListe := []Grup{}
	if len(gruplarHam) > 0 {
		if err := json.Unmarshal(gruplarHam, &gruplarListe); err != nil {
			return nil, nil, nil, fmt.Errorf("gruplar JSON gecersiz: %w", err)
		}
	}
	if gruplarListe == nil {
		gruplarListe = []Grup{}
	}
	gruplar, err := gruplariDerle(gruplarListe)
	if err != nil {
		return nil, nil, nil, err
	}

	planlarListe := []ZamanPlani{}
	if len(planlarHam) > 0 {
		if err := json.Unmarshal(planlarHam, &planlarListe); err != nil {
			return nil, nil, nil, fmt.Errorf("planlar JSON gecersiz: %w", err)
		}
	}
	if planlarListe == nil {
		planlarListe = []ZamanPlani{}
	}
	planlar, err := planlariDerle(planlarListe)
	if err != nil {
		return nil, nil, nil, err
	}

	if len(profilHam) == 0 {
		profilHam = []byte(`{"ad":"varsayilan","yonlendirmeler":[],"kurallar":[]}`)
	}
	pol, err := profiliDerle(profilHam, gruplar, planlar)
	if err != nil {
		return nil, nil, nil, err
	}
	return pol, gruplarListe, planlarListe, nil
}

// ayristirVeDogrula, profili grup/plan tablosu OLMADAN derler (grup/zaman
// yapragi varsa hata). Yalnizca profil-icin testler kullanir.
func ayristirVeDogrula(ham []byte) (*Profil, error) {
	return profiliDerle(ham, nil, nil)
}
```

Mevcut `ayristirVeDogrula`'nın doc yorumu ve imzası:

```go
// ayristirVeDogrula, HAM JSON'u coker, derler ve spec S12.2'nin TAM
// listesini uygular. Basarili donerse pol TAMAMEN derlenmis ve
// Takas'a hazirdir.
func ayristirVeDogrula(ham []byte) (*Profil, error) {
```

şuna dönüşür:

```go
// profiliDerle, HAM profil JSON'unu coker, verilen grup/plan tablolarina
// baglayarak derler ve spec S12.2'nin TAM listesini uygular. Basarili
// donerse pol TAMAMEN derlenmis ve Takas'a hazirdir.
func profiliDerle(ham []byte, gruplar map[int]*Grup, planlar map[int]*ZamanPlani) (*Profil, error) {
```

ve gövdesindeki `if err := k.Kosul.Bagla(); err != nil {` → `if err := k.Kosul.baglaIle(gruplar, planlar); err != nil {`.

- [ ] **Step 5: Tüm kural testleri geçsin (race dahil)**

Run: `gofmt -l kural/ webpanel/ | grep -v yanit.go; go vet ./kural/ ./webpanel/ && go test ./kural/ ./webpanel/ -count=1 -race`
Expected: iki paket `ok` (mevcut tüm `ProfilKaydet`/`YuklePolitika`/`ProfilBekle` testleri dahil)

- [ ] **Step 6: Commit**

```bash
git add kural/ webpanel/api_test.go
git commit -m "kural: uc parcali politika -- profil+gruplar+planlar birlikte derlenir, kilitli kayit, tek takas (spec S9.2, S10)"
```

---

### Task 5: Redis deposu — `dns:gruplar`, `dns:zaman_planlari`

**Files:**
- Create: `redis/politika.go`, `redis/politika_test.go`

**Interfaces:**
- Produces: `const GruplarAnahtari = "dns:gruplar"`, `const PlanlarAnahtari = "dns:zaman_planlari"`, `(*Client).GruplarJSON/GruplarJSONYaz/PlanlarJSON/PlanlarJSONYaz` (Task 4'teki `kural.Depo` imzaları)

- [ ] **Step 1: Failing testleri yaz** — `redis/politika_test.go`

```go
package redis

import (
	"context"
	"slices"
	"testing"
)

// Review Focus: hash sirasi rastgele; panel listeyi id sirasiyla gormeli.
func TestListeOkuIdSirasiyla(t *testing.T) {
	mr := miniredisSunucusu(t)
	c := Yeni(mr.Addr())
	ctx := context.Background()
	if err := c.GruplarJSONYaz(ctx, []byte(`[{"id":10,"ad":"b"},{"id":2,"ad":"a"}]`)); err != nil {
		t.Fatalf("GruplarJSONYaz: %v", err)
	}
	veri, ok := c.GruplarJSON(ctx)
	if !ok || string(veri) != `[{"id":2,"ad":"a"},{"id":10,"ad":"b"}]` {
		t.Fatalf("GruplarJSON = %s (%v)", veri, ok)
	}
}

func TestListeYazEskiAlanlariSiler(t *testing.T) {
	mr := miniredisSunucusu(t)
	c := Yeni(mr.Addr())
	ctx := context.Background()
	c.PlanlarJSONYaz(ctx, []byte(`[{"id":1,"ad":"a"},{"id":2,"ad":"b"}]`))
	if err := c.PlanlarJSONYaz(ctx, []byte(`[{"id":2,"ad":"b"}]`)); err != nil {
		t.Fatal(err)
	}
	anahtarlar, _ := mr.HKeys(PlanlarAnahtari)
	if !slices.Equal(anahtarlar, []string{"2"}) {
		t.Fatalf("hash alanlari = %v, beklenen [2]", anahtarlar)
	}
}

func TestListeYazBosListeAnahtariSiler(t *testing.T) {
	mr := miniredisSunucusu(t)
	c := Yeni(mr.Addr())
	ctx := context.Background()
	c.GruplarJSONYaz(ctx, []byte(`[{"id":1,"ad":"a"}]`))
	if err := c.GruplarJSONYaz(ctx, []byte(`[]`)); err != nil {
		t.Fatal(err)
	}
	if mr.Exists(GruplarAnahtari) {
		t.Fatal("bos liste anahtari silmeli")
	}
	if veri, ok := c.GruplarJSON(ctx); !ok || string(veri) != "[]" {
		t.Fatalf("bos okuma = %s (%v), beklenen [] / true", veri, ok)
	}
}

func TestListeYazIdsizVeBozukGovdeyiReddeder(t *testing.T) {
	mr := miniredisSunucusu(t)
	c := Yeni(mr.Addr())
	for _, govde := range []string{`[{"ad":"x"}]`, `{bozuk`, `[{"id":0}]`} {
		if err := c.GruplarJSONYaz(context.Background(), []byte(govde)); err == nil {
			t.Errorf("%s icin hata bekleniyordu", govde)
		}
	}
}

func TestListeOkuRedisYokkenBasarisiz(t *testing.T) {
	if _, ok := Yeni("127.0.0.1:1").PlanlarJSON(context.Background()); ok {
		t.Fatal("Redis yokken ok=false olmali")
	}
}
```

- [ ] **Step 2: Çalıştır, düştüğünü gör**

Run: `go vet ./redis/ 2>&1 | head -2`
Expected: `c.GruplarJSONYaz undefined`

- [ ] **Step 3: Uygula** — `redis/politika.go`

```go
package redis

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
)

// Gruplar ve zaman planlari: id -> JSON hash'leri (spec S9). kural.Depo
// bunlari JSON DIZISI olarak gorur; donusum burada.
const (
	GruplarAnahtari = "dns:gruplar"
	PlanlarAnahtari = "dns:zaman_planlari"
)

func (c *Client) GruplarJSON(ctx context.Context) ([]byte, bool) {
	return c.listeOku(ctx, GruplarAnahtari)
}

func (c *Client) GruplarJSONYaz(ctx context.Context, veri []byte) error {
	return c.listeYaz(ctx, GruplarAnahtari, veri)
}

func (c *Client) PlanlarJSON(ctx context.Context) ([]byte, bool) {
	return c.listeOku(ctx, PlanlarAnahtari)
}

func (c *Client) PlanlarJSONYaz(ctx context.Context, veri []byte) error {
	return c.listeYaz(ctx, PlanlarAnahtari, veri)
}

// listeOku, hash'i id SIRASIYLA bir JSON dizisine cevirir. Anahtar yoksa
// "[]" (bos liste, hata degil); Redis erisilemezse (nil, false).
func (c *Client) listeOku(ctx context.Context, anahtar string) ([]byte, bool) {
	if c == nil || c.rdb == nil {
		return nil, false
	}
	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	alanlar, err := c.rdb.HGetAll(ctx, anahtar).Result()
	if err != nil {
		return nil, false
	}
	idler := make([]int, 0, len(alanlar))
	for k := range alanlar {
		if id, err := strconv.Atoi(k); err == nil {
			idler = append(idler, id)
		}
	}
	slices.Sort(idler)
	ogeler := make([]json.RawMessage, 0, len(idler))
	for _, id := range idler {
		ogeler = append(ogeler, json.RawMessage(alanlar[strconv.Itoa(id)]))
	}
	veri, err := json.Marshal(ogeler)
	if err != nil {
		return nil, false
	}
	return veri, true
}

// listeYaz, JSON dizisinin her ogesini kendi "id"siyle yazar; eski alanlar
// silinir. DEL + HSET TEK MULTI'de: okuyan taraf yarim liste gormez.
// Cagiran (kural.kaydet) yalnizca DOGRULANMIS govde verir.
func (c *Client) listeYaz(ctx context.Context, anahtar string, veri []byte) error {
	if c == nil || c.rdb == nil {
		return fmt.Errorf("redis istemcisi yok")
	}
	var ogeler []json.RawMessage
	if err := json.Unmarshal(veri, &ogeler); err != nil {
		return fmt.Errorf("liste JSON gecersiz: %w", err)
	}
	alanlar := make(map[string]any, len(ogeler))
	for _, o := range ogeler {
		var kimlik struct {
			ID int `json:"id"`
		}
		if err := json.Unmarshal(o, &kimlik); err != nil || kimlik.ID <= 0 {
			return fmt.Errorf("liste ogesinde gecerli id yok: %s", o)
		}
		alanlar[strconv.Itoa(kimlik.ID)] = string(o)
	}

	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()
	pipe := c.rdb.TxPipeline()
	pipe.Del(ctx, anahtar)
	if len(alanlar) > 0 {
		pipe.HSet(ctx, anahtar, alanlar)
	}
	_, err := pipe.Exec(ctx)
	return err
}
```

- [ ] **Step 4: Geçtiğini gör + Depo uyumu**

Run: `gofmt -l redis/; go vet ./redis/ && go test ./redis/ -run 'Liste' -count=1 -race -v 2>&1 | grep -E '^(--- |ok|FAIL)' && go build ./...`
Expected: 5 test PASS. `go build` hatasız: `kural/setup.go` `redis.Yeni(...)`'yi `Depo` olarak verdiği için `*redis.Client`'ın yeni dört metodu derleyici tarafından denetlenir.

- [ ] **Step 5: Commit**

```bash
git add redis/politika.go redis/politika_test.go
git commit -m "redis: dns:gruplar ve dns:zaman_planlari -- id->JSON hash, id sirali okuma, atomik yazim (spec S9)"
```

---

### Task 6: `sorgukaydi` — `QueryContext.Simdi`

**Files:**
- Modify: `sorgukaydi/sorgukaydi.go`
- Test: `sorgukaydi/sorgukaydi_test.go` (ekleme)

**Interfaces:**
- Consumes: `QueryContext.Simdi` (Task 3), `aNext` test yardımcısı (GeoIP planından, `sorgukaydi_test.go`'da var)

- [ ] **Step 1: Failing test** — `sorgukaydi/sorgukaydi_test.go` sonuna

```go
// zaman yapragi sorgunun anina bakar: sorgukaydi Simdi'yi NextOrFailure'dan
// ONCE ve sorgu basina BIR KEZ doldurur (spec S3.7).
func TestServeDNSSimdiBaglamaGirer(t *testing.T) {
	var gorulen time.Time
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		if qc := sorgubaglam.Oku(ctx); qc != nil {
			gorulen = qc.Simdi
		}
		return aNext("1.2.3.4")(ctx, w, r)
	})
	once := time.Now()
	p := SorguKaydi{Next: next, Cikti: &bytes.Buffer{}}
	r := new(dns.Msg)
	r.SetQuestion("ornek.com.", dns.TypeA)
	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	if gorulen.Before(once) || time.Since(gorulen) > time.Minute {
		t.Fatalf("Simdi = %v, sorgu anina yakin olmali", gorulen)
	}
}
```

- [ ] **Step 2: Çalıştır, düştüğünü gör**

Run: `go test ./sorgukaydi/ -run TestServeDNSSimdiBaglamaGirer -count=1`
Expected: FAIL — `Simdi = 0001-01-01 ...`

- [ ] **Step 3: Uygula** — `qc.IstemciUlke = istemciUlkesi(state.IP())` satırının altına:

```go
	qc.Simdi = time.Now()
```

- [ ] **Step 4: Geçtiğini gör**

Run: `go test ./sorgukaydi/ -count=1 -race`
Expected: `ok`

- [ ] **Step 5: Commit**

```bash
git add sorgukaydi/
git commit -m "sorgukaydi: QueryContext.Simdi sorgu basina bir kez (spec S3.7)"
```

---

### Task 7: `webpanel` — `/api/gruplar`, `/api/zamanplanlari`

**Files:**
- Modify: `webpanel/api.go` (`handleKurallar` → ortak `parcaUcu`, iki yeni uç, `uclariBagla`)
- Test: `webpanel/api_test.go` (ekleme)

**Interfaces:**
- Consumes: `kural.GruplarKaydet`, `kural.PlanlarKaydet`, `kural.Depo` (Task 4)
- Produces: `GET/POST /api/gruplar`, `GET/POST /api/zamanplanlari`. Sözleşme `/api/kurallar` ile aynı: GET → kayıtlı liste ya da `[]`. POST → 200 / 400 (gövde mesajlı) / 415 / 503.

- [ ] **Step 1: Failing testler** — `webpanel/api_test.go` sonuna

```go
func postIstegi(t *testing.T, h http.HandlerFunc, yol, govde, tip string) *httptest.ResponseRecorder {
	t.Helper()
	istek := httptest.NewRequest(http.MethodPost, yol, strings.NewReader(govde))
	istek.Header.Set("Content-Type", tip)
	kaydedici := httptest.NewRecorder()
	h(kaydedici, istek)
	return kaydedici
}

func TestHandleGruplarGetBosDizi(t *testing.T) {
	if govde := getIstegi(t, handleGruplar(&sahteDepo{}), "/api/gruplar").Body.String(); govde != "[]" {
		t.Fatalf("govde = %q", govde)
	}
}

func TestHandleGruplarPostGecerliListeyiYazar(t *testing.T) {
	depo := &sahteDepo{}
	k := postIstegi(t, handleGruplar(depo), "/api/gruplar", `[{"id":1,"ad":"misafir","uyeler":["10.0.0.0/24"]}]`, "application/json")
	if k.Code != http.StatusOK || !strings.Contains(string(depo.sonGruplar), "misafir") {
		t.Fatalf("durum=%d yazilan=%s", k.Code, depo.sonGruplar)
	}
}

func TestHandleGruplarPostBozukUye400(t *testing.T) {
	depo := &sahteDepo{}
	k := postIstegi(t, handleGruplar(depo), "/api/gruplar", `[{"id":1,"ad":"a","uyeler":["kotu"]}]`, "application/json")
	if k.Code != http.StatusBadRequest || depo.sonGruplar != nil {
		t.Fatalf("durum=%d yazilan=%s, beklenen 400/hicbir sey", k.Code, depo.sonGruplar)
	}
}

func TestHandleGruplarPostJSONOlmayan415(t *testing.T) {
	k := postIstegi(t, handleGruplar(&sahteDepo{}), "/api/gruplar", `[]`, "text/plain")
	if k.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("durum = %d, beklenen 415", k.Code)
	}
}

func TestHandleZamanPlanlariPostGecerliListeyiYazar(t *testing.T) {
	depo := &sahteDepo{}
	govde := `[{"id":1,"ad":"ders","tur":"tekil","gunler":["pzt"],"baslangic":"08:30","bitis":"16:00"}]`
	k := postIstegi(t, handleZamanPlanlari(depo), "/api/zamanplanlari", govde, "application/json")
	if k.Code != http.StatusOK || !strings.Contains(string(depo.sonPlanlar), "ders") {
		t.Fatalf("durum=%d yazilan=%s govde=%s", k.Code, depo.sonPlanlar, k.Body.String())
	}
}

func TestHandleZamanPlanlariGetDepoNilIkenBosDizi(t *testing.T) {
	if govde := getIstegi(t, handleZamanPlanlari(nil), "/api/zamanplanlari").Body.String(); govde != "[]" {
		t.Fatalf("govde = %q", govde)
	}
}
```

- [ ] **Step 2: Çalıştır, düştüğünü gör**

Run: `go vet ./webpanel/ 2>&1 | head -2`
Expected: `undefined: handleGruplar`

- [ ] **Step 3: Uygula** — `webpanel/api.go`

Import'a `"context"`. `handleKurallar`'ı doc yorumuyla birlikte tümüyle şununla değiştir:

```go
// parcaUcu, /api/kurallar, /api/gruplar ve /api/zamanplanlari'nin ORTAK
// davranisi. depo nil olabilir (Redis kapali): GET bos varsayilani doner,
// POST 503 ile basarisiz olur.
//
// Diger handle* fonksiyonlarinin aksine POST bir HATA KODU dondurebilir
// (400/415/503): buradaki "hata" panelin degil KULLANICININ girdisinin
// gecersizligi -- panelin gostermesi gereken bir mesaj.
func parcaUcu(depo kural.Depo, oku func(kural.Depo, context.Context) ([]byte, bool), bos string,
	kaydet func(context.Context, kural.Depo, []byte) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			if depo == nil {
				w.Write([]byte(bos))
				return
			}
			ham, tamam := oku(depo, r.Context())
			if !tamam {
				w.Write([]byte(bos))
				return
			}
			w.Write(ham)

		case http.MethodPost:
			// CSRF kalkani: tarayici application/json govdeyi baska bir
			// kokenden ON-KONTROLSUZ gonderemez (CORS preflight gerekir,
			// bu sunucu izin vermez). text/plain kabul edilseydi makinede
			// acilan herhangi bir sayfa kurallari -- "yonlendir" dahil --
			// yeniden yazabilirdi.
			if tip, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); tip != "application/json" {
				http.Error(w, "icerik tipi application/json olmali", http.StatusUnsupportedMediaType)
				return
			}
			if depo == nil {
				http.Error(w, "redis baglantisi yok", http.StatusServiceUnavailable)
				return
			}
			ham, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "govde okunamadi", http.StatusBadRequest)
				return
			}
			if err := kaydet(r.Context(), depo, ham); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusOK)

		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}
}

// handleKurallar, /api/kurallar: profil (kural listesi + adres defteri).
func handleKurallar(depo kural.Depo) http.HandlerFunc {
	return parcaUcu(depo, kural.Depo.ProfilJSON, bosProfilJSON, kural.ProfilKaydet)
}

// handleGruplar, /api/gruplar: cihaz gruplarinin TAM listesi (spec S12.4).
func handleGruplar(depo kural.Depo) http.HandlerFunc {
	return parcaUcu(depo, kural.Depo.GruplarJSON, "[]", kural.GruplarKaydet)
}

// handleZamanPlanlari, /api/zamanplanlari: zaman planlarinin TAM listesi.
func handleZamanPlanlari(depo kural.Depo) http.HandlerFunc {
	return parcaUcu(depo, kural.Depo.PlanlarJSON, "[]", kural.PlanlarKaydet)
}
```

`uclariBagla`'da `/api/kurallar` satırının altına:

```go
	mux.HandleFunc("/api/gruplar", handleGruplar(istemci))
	mux.HandleFunc("/api/zamanplanlari", handleZamanPlanlari(istemci))
```

- [ ] **Step 4: Geçtiğini gör**

Run: `gofmt -l webpanel/; go vet ./webpanel/ && go test ./webpanel/ -count=1 -race`
Expected: `ok` (mevcut `/api/kurallar` testleri dahil)

- [ ] **Step 5: Commit**

```bash
git add webpanel/api.go webpanel/api_test.go
git commit -m "webpanel: /api/gruplar ve /api/zamanplanlari -- /api/kurallar ile ortak parcaUcu (spec S12.4)"
```

---

### Task 8: Panel — "Gruplar" sekmesi

**Files:**
- Modify: `ui/src/uclar.js`, `ui/src/bilesenler/Sekmeler.jsx`, `ui/src/App.jsx`, `ui/src/sekmeler/KullanicilarSekmesi.jsx`, `ui/src/style.css`
- Create: `ui/src/sekmeler/GruplarSekmesi.jsx`

**Interfaces:**
- Consumes: `GET/POST /api/gruplar` (Task 7)
- Produces (JS): `gruplariGetir()`, `gruplariKaydet(liste)`, `planlariGetir()`, `planlariKaydet(liste)`

`ui/` altında test çalıştırıcı yok. Doğrulama derleme ile ve Task 11'deki tarayıcı adımlarıyla yapılır.

- [ ] **Step 1: API istemcisi** — `ui/src/uclar.js` sonuna

```js
// Gruplar ve zaman planlari: /api/kurallar ile ayni sozlesme. GET hatada
// ATAR (sekme hata gosterir); POST basarisizsa govdedeki mesajla atar
// (orn. "kural ... kosulu: grup "3" bulunamadi").
async function listeGetir(yol) {
  const cevap = await fetch(yol)
  if (!cevap.ok) throw new Error(cevap.statusText)
  return (await cevap.json()) || []
}

async function listeKaydet(yol, liste) {
  const cevap = await fetch(yol, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(liste),
  })
  if (!cevap.ok) {
    const govde = await cevap.text()
    throw new Error(govde || cevap.statusText)
  }
}

export const gruplariGetir = () => listeGetir('/api/gruplar')
export const gruplariKaydet = (liste) => listeKaydet('/api/gruplar', liste)
export const planlariGetir = () => listeGetir('/api/zamanplanlari')
export const planlariKaydet = (liste) => listeKaydet('/api/zamanplanlari', liste)
```

- [ ] **Step 2: Sekme** — `ui/src/sekmeler/GruplarSekmesi.jsx`

```jsx
import { useCallback, useEffect, useState } from 'react'

import { gruplariGetir, gruplariKaydet } from '../uclar.js'

// GruplarSekmesi, cihaz gruplarini (ad + uye IP/CIDR listesi) duzenler.
// Kural agacindaki "grup" kosulu bu gruplara ID ile bakar (spec S3.2,
// S12.4). Kaydet TUM listeyi gonderir; bir kuralin kullandigi grup
// silinirse sunucu 400 doner ve mesaj burada gosterilir.
function uyeleriAyir(metin) {
  return metin.split(/[\s,]+/).filter(Boolean)
}

export default function GruplarSekmesi() {
  const [gruplar, setGruplar] = useState([])
  const [degisti, setDegisti] = useState(false)
  const [durum, setDurum] = useState('')
  const [hata, setHata] = useState('')

  const yukle = useCallback(async () => {
    try {
      const liste = await gruplariGetir()
      setGruplar(liste.map((g) => ({ ...g, uyeMetni: (g.uyeler || []).join('\n') })))
      setDegisti(false)
      setHata('')
      setDurum('')
    } catch {
      setHata('Gruplar yüklenemedi (sunucuya ulaşılamadı).')
    }
  }, [])

  useEffect(() => { yukle() }, [yukle])

  const degistir = (yeni) => {
    setGruplar(yeni)
    setDegisti(true)
    setDurum('')
  }
  const guncelle = (id, degisiklik) => degistir(gruplar.map((g) => (g.id === id ? { ...g, ...degisiklik } : g)))
  const ekle = () => {
    const id = gruplar.reduce((enB, g) => Math.max(enB, g.id), 0) + 1
    degistir([...gruplar, { id, ad: '', uyeler: [], uyeMetni: '' }])
  }
  const sil = (id) => degistir(gruplar.filter((g) => g.id !== id))

  const kaydet = async () => {
    setHata('')
    setDurum('kaydediliyor…')
    try {
      await gruplariKaydet(gruplar.map(({ id, ad, uyeMetni }) => ({ id, ad: ad.trim(), uyeler: uyeleriAyir(uyeMetni) })))
      setDegisti(false)
      setDurum('kaydedildi')
    } catch (e) {
      setHata(`Kaydedilemedi: ${e.message}`)
      setDurum('')
    }
  }

  return (
    <main id="tab-gruplar" className="tabpane" role="tabpanel" aria-labelledby="tab-gruplar-dugme">
      <section className="panelbox">
        <div className="panelbox-head">
          <h2>Cihaz grupları</h2>
          <div className="head-araclar">
            <span
              className="kova"
              data-ne="Kural yazarken 'İstemci grubu' koşuluyla seçilir. Üye tek IP (10.38.0.14) ya da ağ (10.38.1.0/24) olabilir; her satıra bir tane."
            >IP / CIDR</span>
            <button type="button" id="grup-yeni" className="ghost" onClick={ekle}>+ Yeni grup</button>
          </div>
        </div>

        {hata && <p className="hata">{hata}</p>}

        {gruplar.length === 0 ? (
          <p className="empty-metin">Henüz grup yok. &quot;+ Yeni grup&quot; ile başla.</p>
        ) : (
          <div className="tablewrap">
            <table className="grid grup-tablo">
              <thead><tr><th>Ad</th><th>Üyeler (her satıra bir IP ya da ağ)</th><th></th></tr></thead>
              <tbody id="grup-listesi">
                {gruplar.map((g) => (
                  <tr key={g.id}>
                    <td>
                      <input
                        type="text" value={g.ad} aria-label="Grup adı" placeholder="örn. misafir"
                        onChange={(e) => guncelle(g.id, { ad: e.target.value })}
                      />
                    </td>
                    <td>
                      <textarea
                        className="grup-uyeleri" value={g.uyeMetni} aria-label="Grup üyeleri"
                        placeholder={'10.38.0.14\n10.38.1.0/24'}
                        onChange={(e) => guncelle(g.id, { uyeMetni: e.target.value })}
                      />
                    </td>
                    <td className="num">
                      <button type="button" className="ghost" aria-label={`${g.ad || 'Grup'} grubunu sil`} onClick={() => sil(g.id)}>Sil</button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}

        <div className="kural-arac-cubugu">
          <button type="button" id="grup-kaydet" disabled={!degisti} onClick={kaydet}>Kaydet</button>
          <button type="button" className="ghost" hidden={!degisti} onClick={yukle}>Değişiklikleri geri al</button>
          <span id="grup-durum" className="atama-durum" role="status">
            {degisti ? 'kaydedilmemiş değişiklik var' : durum}
          </span>
        </div>
      </section>
    </main>
  )
}
```

- [ ] **Step 3: Sekme listesi, App, Kullanıcılar**

`ui/src/bilesenler/Sekmeler.jsx` — `SEKMELER` (yorumdaki "alti sekmenin" → "yedi sekmenin"):

```js
export const SEKMELER = [
  { anahtar: 'panel', etiket: 'Panel' },
  { anahtar: 'kayitlar', etiket: 'Kayıtlar' },
  { anahtar: 'dns-kurallari', etiket: 'DNS sorgu kuralları' },
  { anahtar: 'siniflandirma', etiket: 'Kategori ve servisler' },
  { anahtar: 'gruplar', etiket: 'Gruplar' },
  { anahtar: 'zaman-planlari', etiket: 'Zaman planları' },
  { anahtar: 'kullanicilar', etiket: 'Kullanıcılar' },
]
```

`ui/src/App.jsx` — import: `import GruplarSekmesi from './sekmeler/GruplarSekmesi.jsx'`. `{aktifSekme === 'kullanicilar' && <KullanicilarSekmesi />}` satırının ÜSTÜNE:

```jsx
      {aktifSekme === 'gruplar' && <GruplarSekmesi />}
```

`ui/src/sekmeler/KullanicilarSekmesi.jsx` — `<h2>Cihaz grupları</h2>` başlıklı `<section className="panelbox">…</section>` bloğunun tamamı silinir (spec §12.4: o bölüm Gruplar sekmesine taşındı).

`ui/src/style.css` sonuna:

```css
/* -------------------------------------------------------------- gruplar */
.grup-tablo td { vertical-align: top; }
.grup-tablo input { width: 100%; min-width: 10em; }
.grup-uyeleri {
  width: 100%;
  min-height: 4.5em;
  resize: vertical;
  font-family: var(--mono);
  font-size: 12px;
}
```

- [ ] **Step 4: Derle**

Run: `npm --prefix ui run build 2>&1 | grep -E 'built in|rror'; grep -c "Cihaz grupları" ui/src/sekmeler/KullanicilarSekmesi.jsx`
Expected: `✓ built in ...`. `grep` çıktısı `0`.

- [ ] **Step 5: Commit**

```bash
git add ui/src/ webpanel/web/
git commit -m "ui: Gruplar sekmesi -- ad + IP/CIDR uyeleri, /api/gruplar (spec S12.4)"
```

---

### Task 9: Panel — "Zaman planları" sekmesi ve diyalogları

**Files:**
- Modify: `ui/src/sekmeler/ZamanPlanlariSekmesi.jsx` (tümüyle yeniden yazılır), `ui/src/bilesenler/OluDiyaloglar.jsx` (`zp-*` diyalogları çıkar), `ui/src/style.css`

**Interfaces:**
- Consumes: `planlariGetir()`, `planlariKaydet(liste)` (Task 8), `GET/POST /api/zamanplanlari` (Task 7)

- [ ] **Step 1: Sekme** — `ui/src/sekmeler/ZamanPlanlariSekmesi.jsx` (tümüyle)

```jsx
import { useCallback, useEffect, useRef, useState } from 'react'

import { planlariGetir, planlariKaydet } from '../uclar.js'

// GUNLER, panel kisaltmasi -> ad. Go tarafi (kural/zaman.go) ayni
// kisaltmalari bekler.
const GUNLER = [
  ['pzt', 'Pazartesi'], ['sal', 'Salı'], ['car', 'Çarşamba'], ['per', 'Perşembe'],
  ['cum', 'Cuma'], ['cmt', 'Cumartesi'], ['paz', 'Pazar'],
]
const GUN_KISA = Object.fromEntries(GUNLER.map(([k, ad]) => [k, ad.slice(0, 3)]))

function icerikMetni(plan, planlar) {
  if (plan.tur === 'birlesik') {
    return (plan.uye_idler || []).map((id) => planlar.find((p) => p.id === id)?.ad ?? `#${id}`).join(' + ')
  }
  const gece = plan.baslangic > plan.bitis ? ' (ertesi gün)' : ''
  return `${(plan.gunler || []).map((g) => GUN_KISA[g]).join(', ')} · ${plan.baslangic}–${plan.bitis}${gece}`
}

// PlanKutusu, tekil ya da birlesik plan diyalogu -- eski olu markup'taki
// zp-tekil-kutu / zp-birlesik-kutu (spec S12.4). showModal ile acilir;
// kaydetme sonucu hata metni donerse diyalog acik kalir ve gosterir.
function PlanKutusu({ plan, tekilPlanlar, onKaydet, onKapat }) {
  const ref = useRef(null)
  const tekil = plan.tur === 'tekil'
  const [ad, setAd] = useState(plan.ad || '')
  const [gunler, setGunler] = useState(() => new Set(plan.gunler || []))
  const [baslangic, setBaslangic] = useState(plan.baslangic || '')
  const [bitis, setBitis] = useState(plan.bitis || '')
  const [uyeler, setUyeler] = useState(() => new Set(plan.uye_idler || []))
  const [hata, setHata] = useState('')

  useEffect(() => { ref.current?.showModal() }, [])

  const degistir = (setter, deger) => setter((onceki) => {
    const yeni = new Set(onceki)
    if (yeni.has(deger)) yeni.delete(deger)
    else yeni.add(deger)
    return yeni
  })

  const gonder = async (e) => {
    e.preventDefault()
    const yeni = tekil
      ? { id: plan.id, ad: ad.trim(), tur: 'tekil', gunler: GUNLER.map(([g]) => g).filter((g) => gunler.has(g)), baslangic, bitis }
      : { id: plan.id, ad: ad.trim(), tur: 'birlesik', uye_idler: tekilPlanlar.map((p) => p.id).filter((id) => uyeler.has(id)) }
    const sonuc = await onKaydet(yeni)
    if (sonuc) setHata(sonuc)
  }

  const onek = tekil ? 'zp-tekil' : 'zp-birlesik'
  const baslik = plan.ad ? 'Planı düzenle' : tekil ? 'Yeni tekil plan' : 'Yeni birleşik plan'
  return (
    <dialog ref={ref} id={`${onek}-kutu`} className="zp-kutu" onClose={onKapat}>
      <form onSubmit={gonder}>
        <div className="dialog-baslik">
          <h2>{baslik}</h2>
          <button type="button" className="dialog-kapat" aria-label="Kapat" onClick={() => ref.current?.close()}>×</button>
        </div>
        <div className="dialog-govde">
          <label>Plan ismi
            <input
              id={`${onek}-isim`} type="text" required maxLength={64} value={ad}
              placeholder={tekil ? 'örn. Ders saatleri' : 'örn. Ders saatleri (tümü)'}
              onChange={(e) => setAd(e.target.value)}
            />
          </label>
          {tekil ? (
            <>
              <fieldset>
                <legend>Günler</legend>
                {GUNLER.map(([g, gunAdi]) => (
                  <label key={g}>
                    <input type="checkbox" className="zp-gun" value={g} checked={gunler.has(g)} onChange={() => degistir(setGunler, g)} /> {gunAdi}
                  </label>
                ))}
              </fieldset>
              <label>Başlangıç saati
                <input id="zp-tekil-baslangic" type="time" required value={baslangic} onChange={(e) => setBaslangic(e.target.value)} />
              </label>
              <label>Bitiş saati
                <input id="zp-tekil-bitis" type="time" required value={bitis} onChange={(e) => setBitis(e.target.value)} />
              </label>
              <p className="kova">Bitiş başlangıçtan önceyse aralık gece yarısını aşar (örn. 22:00–06:00); günler başlangıç gününe göre seçilir.</p>
            </>
          ) : (
            <fieldset>
              <legend>Üye planlar (yalnızca tekil)</legend>
              {tekilPlanlar.length === 0 ? (
                <p className="empty-metin">Önce bir tekil plan oluştur.</p>
              ) : (
                tekilPlanlar.map((p) => (
                  <label key={p.id}>
                    <input type="checkbox" checked={uyeler.has(p.id)} onChange={() => degistir(setUyeler, p.id)} /> {p.ad}
                  </label>
                ))
              )}
            </fieldset>
          )}
        </div>
        {hata && <div className="hata">{hata}</div>}
        <div className="dialog-dugmeler">
          <button type="button" className="ghost" onClick={() => ref.current?.close()}>Vazgeç</button>
          <button type="submit" id={`${onek}-kaydet`}>Kaydet</button>
        </div>
      </form>
    </dialog>
  )
}

// ZamanPlanlariSekmesi, planlari listeler; ekleme/duzenleme diyalogla,
// silme satirdan. Her degisiklik TUM listeyi hemen kaydeder -- bir kuralin
// kullandigi plan silinirse sunucu 400 doner ve mesaj gosterilir.
export default function ZamanPlanlariSekmesi() {
  const [planlar, setPlanlar] = useState([])
  const [hata, setHata] = useState('')
  const [duzenlenen, setDuzenlenen] = useState(null)

  const yukle = useCallback(async () => {
    try {
      setPlanlar(await planlariGetir())
      setHata('')
    } catch {
      setHata('Zaman planları yüklenemedi (sunucuya ulaşılamadı).')
    }
  }, [])

  useEffect(() => { yukle() }, [yukle])

  // kaydetListe, TUM listeyi gonderir; hata metnini doner (null = basarili).
  const kaydetListe = async (liste) => {
    try {
      await planlariKaydet(liste)
      setPlanlar(liste)
      setHata('')
      return null
    } catch (e) {
      return e.message
    }
  }

  const yeniId = () => planlar.reduce((enB, p) => Math.max(enB, p.id), 0) + 1

  const planKaydet = async (plan) => {
    const varMi = planlar.some((p) => p.id === plan.id)
    const sonuc = await kaydetListe(varMi ? planlar.map((p) => (p.id === plan.id ? plan : p)) : [...planlar, plan])
    if (!sonuc) setDuzenlenen(null)
    return sonuc
  }

  const sil = async (id) => {
    const sonuc = await kaydetListe(planlar.filter((p) => p.id !== id))
    if (sonuc) setHata(`Silinemedi: ${sonuc}`)
  }

  return (
    <main id="tab-zaman-planlari" className="tabpane" role="tabpanel" aria-labelledby="tab-zaman-planlari-dugme">
      <div className="panelbox">
        <div className="panelbox-head">
          <h2>Zaman planları</h2>
          <div className="head-araclar">
            <button type="button" id="zp-yeni-tekil" className="ghost" onClick={() => setDuzenlenen({ id: yeniId(), tur: 'tekil' })}>+ Yeni tekil plan</button>
            <button type="button" id="zp-yeni-birlesik" className="ghost" onClick={() => setDuzenlenen({ id: yeniId(), tur: 'birlesik' })}>+ Yeni birleşik plan</button>
          </div>
        </div>
        {hata && <p className="hata">{hata}</p>}
        <div className="tablewrap">
          <table className="grid">
            <thead><tr><th>İsim</th><th>Tür</th><th>İçerik</th><th></th></tr></thead>
            <tbody id="zp-liste">
              {planlar.length === 0 ? (
                <tr className="bos"><td colSpan={4}>Henüz zaman planı yok.</td></tr>
              ) : (
                planlar.map((p) => (
                  <tr key={p.id}>
                    <td>{p.ad}</td>
                    <td>{p.tur === 'birlesik' ? 'birleşik' : 'tekil'}</td>
                    <td>{icerikMetni(p, planlar)}</td>
                    <td className="num">
                      <button type="button" className="ghost" onClick={() => setDuzenlenen(p)}>Düzenle</button>{' '}
                      <button type="button" className="ghost" aria-label={`${p.ad} planını sil`} onClick={() => sil(p.id)}>Sil</button>
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </div>
      {duzenlenen && (
        <PlanKutusu
          key={duzenlenen.id}
          plan={duzenlenen}
          tekilPlanlar={planlar.filter((p) => p.tur === 'tekil' && p.id !== duzenlenen.id)}
          onKaydet={planKaydet}
          onKapat={() => setDuzenlenen(null)}
        />
      )}
    </main>
  )
}
```

- [ ] **Step 2: Ölü diyalogları kaldır, stil ekle**

`ui/src/bilesenler/OluDiyaloglar.jsx` — `<dialog id="zp-tekil-kutu">` ile başlayıp `zp-birlesik-kutu`'nun kapanan `</dialog>`'u ile biten blok silinir. Dosyanın başındaki yorumdaki zaman planı diyaloglarından söz eden cümle "artık ZamanPlanlariSekmesi.jsx'te" olur. `ZamanPlanlariSekmesi.jsx`'in eski "OLU SEKME" yorumu Step 1'de zaten gitti.

`ui/src/style.css` sonuna:

```css
/* --------------------------------------------- zaman plani diyaloglari */
dialog.zp-kutu {
  border: 1px solid var(--line);
  border-radius: 10px;
  background: var(--surface);
  color: var(--text);
  padding: 20px;
  width: min(460px, calc(100vw - 32px));
}
dialog.zp-kutu::backdrop { background: rgb(0 0 0 / 45%); }
dialog.zp-kutu h2 { margin: 0; font-size: 14px; font-weight: 650; }
dialog.zp-kutu form, dialog.zp-kutu .dialog-govde { display: flex; flex-direction: column; gap: 12px; }
dialog.zp-kutu label { display: flex; flex-direction: column; gap: 4px; font-size: 12px; color: var(--muted); }
dialog.zp-kutu fieldset {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 14px;
  margin: 0;
  padding: 8px 10px;
  border: 1px solid var(--line);
  border-radius: 8px;
}
dialog.zp-kutu fieldset label { flex-direction: row; align-items: center; gap: 6px; color: var(--text); font-size: 13px; }
```

- [ ] **Step 3: Derle**

Run: `npm --prefix ui run build 2>&1 | grep -E 'built in|rror'; grep -c "zp-tekil-kutu" ui/src/bilesenler/OluDiyaloglar.jsx`
Expected: `✓ built in ...`. `grep` çıktısı `0`.

- [ ] **Step 4: Commit**

```bash
git add ui/src/ webpanel/web/
git commit -m "ui: Zaman planlari sekmesi canlandi -- tekil/birlesik plan diyaloglari, /api/zamanplanlari (spec S12.4)"
```

---

### Task 10: Panel — kural ağacında `grup` ve `zaman` alanları

**Files:**
- Modify: `ui/src/sekmeler/DnsKurallariSekmesi.jsx`, `ui/src/bilesenler/KosulDegerKutusu.jsx`

**Interfaces:**
- Consumes: `gruplariGetir()`, `planlariGetir()` (Task 8). Alan adları `grup`/`zaman`, operatörler `=`/`!=` ve `icinde`/`disinda` (Task 3).

- [ ] **Step 1: Sekme** — `ui/src/sekmeler/DnsKurallariSekmesi.jsx`

Import satırı `import { kurallariGetir, kurallariKaydet } from '../uclar.js'` → `import { gruplariGetir, kurallariGetir, kurallariKaydet, planlariGetir } from '../uclar.js'`.

Dosya başındaki şu iki satırlık yorum:

```js
// Bu turda grup/zaman alanlari YOK (spec S12.1: motor tarafi Dilim 4'e
// kadar yok, erken eklemek panelde calismayan bir secenek gosterirdi).
```

şuna dönüşür:

```js
// grup/zaman alanlarinin degerleri Gruplar ve Zaman planlari sekmelerinden
// gelir (ID ile); listeler kurallarla birlikte yuklenir (spec S12.4).
```

`IP_OPERATORS` tanımının altına:

```js
const GRUP_OPERATORS = [
  { name: '=', label: 'üyesi' },
  { name: '!=', label: 'üyesi değil' },
]
const ZAMAN_OPERATORS = [
  { name: 'icinde', label: 'içinde' },
  { name: 'disinda', label: 'dışında' },
]
```

State'lere (`yonlendirmeler`'in altına):

```js
  const [gruplar, setGruplar] = useState([])
  const [planlar, setPlanlar] = useState([])
```

`rqbAlanlar`'a `cevap_ulke`'den sonra:

```js
    { name: 'grup', label: 'İstemci grubu', operators: GRUP_OPERATORS, defaultOperator: '=' },
    { name: 'zaman', label: 'Zaman', operators: ZAMAN_OPERATORS, defaultOperator: 'icinde' },
```

`DegerKutusu` şöyle olur:

```js
  const DegerKutusu = useCallback(
    (props) => (
      <KosulDegerKutusu
        {...props} kategoriler={kategoriler} platformlar={platformlar} gruplar={gruplar} planlar={planlar}
      />
    ),
    [kategoriler, platformlar, gruplar, planlar],
  )
```

`yukle`'de `setYonlendirmeler(profil.yonlendirmeler ?? [])` satırının altına:

```js
      // Gruplar/planlar yalnizca deger kutusu icin: yuklenemezse bos liste,
      // kural listesi yine gorunur.
      const [g, z] = await Promise.all([gruplariGetir().catch(() => []), planlariGetir().catch(() => [])])
      setGruplar(g)
      setPlanlar(z)
```

- [ ] **Step 2: Değer kutusu** — `ui/src/bilesenler/KosulDegerKutusu.jsx`

İmza: `export default function KosulDegerKutusu({ field, operator, value, handleOnChange, kategoriler, platformlar, gruplar = [], planlar = [] }) {`. `if (field === 'istemci_ulke' || field === 'cevap_ulke') {` satırından ÖNCE:

```jsx
  if (field === 'grup' || field === 'zaman') {
    // Deger ID'dir; secenek etiketi grubun/planin adi. Liste bossa uyari:
    // once ilgili sekmeden olusturulmali.
    const secenekler = field === 'grup' ? gruplar : planlar
    return (
      <span className="kosul-deger-kutusu">
        <select value={String(value ?? '')} aria-label="Değer" onChange={(e) => handleOnChange(e.target.value)}>
          <option value="">{field === 'grup' ? '— grup seç —' : '— plan seç —'}</option>
          {secenekler.map((s) => <option key={s.id} value={String(s.id)}>{s.ad}</option>)}
        </select>
        {secenekler.length === 0 && (
          <span
            className="kova kosul-uyari"
            data-ne={field === 'grup'
              ? 'Henüz grup yok: önce Gruplar sekmesinden oluştur.'
              : 'Henüz zaman planı yok: önce Zaman planları sekmesinden oluştur.'}
          >⚠</span>
        )}
      </span>
    )
  }
```

Bileşenin doc yorumuna "grup/zaman ID'li acilir liste" eklenir.

- [ ] **Step 3: Derle**

Run: `npm --prefix ui run build 2>&1 | grep -E 'built in|rror'`
Expected: `✓ built in ...`

- [ ] **Step 4: Commit**

```bash
git add ui/src/ webpanel/web/
git commit -m "ui: kural agacinda Istemci grubu ve Zaman alanlari (spec S5.2, S12.4)"
```

---

### Task 11: Uçtan uca doğrulama

**Files:** yok (çalıştırma + gözlem; scratchpad'de Playwright sürücüsü)

- [ ] **Step 1: Canlı Redis durumunu yedekle, CoreDNS'i başlat**

```bash
M="/c/Program Files/Memurai/memurai-cli.exe"
"$M" HGET dns:profiller varsayilan > "$SCRATCH/profil-yedek-d4.json"
"$M" EXISTS dns:gruplar dns:zaman_planlari   # beklenen 0: geri yuklemede silinecekler
go build -o "$SCRATCH/coredns-d4.exe" . && "$SCRATCH/coredns-d4.exe" -conf Corefile.test   # arka planda
```

- [ ] **Step 2: API ile grup, planlar ve kurallar**

```bash
J='Content-Type: application/json'; U=http://127.0.0.1:8080
curl -s -o /dev/null -w "grup %{http_code}\n" -X POST -H "$J" $U/api/gruplar --data '[{"id":1,"ad":"bu bilgisayar","uyeler":["127.0.0.1"]}]'
if [ "$(date +%H)" -lt 12 ]; then B=18:00; E=19:00; else B=06:00; E=07:00; fi
curl -s -o /dev/null -w "planlar %{http_code}\n" -X POST -H "$J" $U/api/zamanplanlari --data '[{"id":1,"ad":"her an","tur":"tekil","gunler":["pzt","sal","car","per","cum","cmt","paz"],"baslangic":"00:00","bitis":"23:59"},{"id":2,"ad":"simdi degil","tur":"tekil","gunler":["pzt","sal","car","per","cum","cmt","paz"],"baslangic":"'$B'","bitis":"'$E'"},{"id":3,"ad":"ikisi","tur":"birlesik","uye_idler":[1,2]}]'
curl -s -o /dev/null -w "profil %{http_code}\n" -X POST -H "$J" $U/api/kurallar --data '{"ad":"varsayilan","yonlendirmeler":[],"kurallar":[{"id":1,"ad":"bilgisayar her an","aksiyon":"block","block_bicimi":"ZERO_IP","kosul":{"combinator":"and","rules":[{"field":"grup","operator":"=","value":"1"},{"field":"zaman","operator":"icinde","value":"1"},{"field":"domain","operator":"=","value":"example.com"}]}},{"id":2,"ad":"simdi degil","aksiyon":"block","block_bicimi":"ZERO_IP","kosul":{"combinator":"and","rules":[{"field":"zaman","operator":"icinde","value":"2"},{"field":"domain","operator":"=","value":"example.org"}]}}]}'
echo -n "kullanilan grubu sil -> "; curl -s -w " [%{http_code}]\n" -X POST -H "$J" $U/api/gruplar --data '[]'
echo -n "birlesik uyesi birlesik -> "; curl -s -w " [%{http_code}]\n" -X POST -H "$J" $U/api/zamanplanlari --data '[{"id":1,"ad":"a","tur":"birlesik","uye_idler":[2]},{"id":2,"ad":"b","tur":"birlesik","uye_idler":[1]}]'
```

Expected: `grup 200`, `planlar 200`, `profil 200`. Grup silme `400` (mesajda `grup "1" bulunamadi`). Birleşik-birleşik `400` (mesajda `birlesik`).

- [ ] **Step 3: Gerçek sorgular**

```bash
go run ./tools/dnssonda 127.0.0.1:15353 example.com A
go run ./tools/dnssonda 127.0.0.1:15353 example.org A
```

Expected: `example.com` → `A 0.0.0.0` (grup + "her an" + alan adı). `example.org` → gerçek IP ("simdi degil" planı şu an dışında).

- [ ] **Step 4: Tarayıcı** — `$SCRATCH/pw/d4.mjs`

```js
import { chromium } from 'playwright-core'

const sonuc = []
const kontrol = async (ad, fn) => {
  try { await fn(); sonuc.push(`PASS ${ad}`) } catch (e) { sonuc.push(`FAIL ${ad} -- ${String(e.message).split('\n')[0]}`) }
}
const tarayici = await chromium.launch({ channel: 'chrome', headless: true })
const sayfa = await tarayici.newPage({ viewport: { width: 1400, height: 1000 } })
const hatalar = []
sayfa.on('pageerror', (e) => hatalar.push(e.message))
await sayfa.goto('http://127.0.0.1:8080/')

await kontrol('sekme sirasi spec S12.4', async () => {
  const adlar = await sayfa.getByRole('tab').allInnerTexts()
  const beklenen = ['Panel', 'Kayıtlar', 'DNS sorgu kuralları', 'Kategori ve servisler', 'Gruplar', 'Zaman planları', 'Kullanıcılar']
  if (JSON.stringify(adlar.map((a) => a.trim())) !== JSON.stringify(beklenen)) throw new Error(adlar.join(' | '))
})

await sayfa.getByRole('tab', { name: 'Gruplar' }).click()
await kontrol('kayitli grup listede', async () => {
  await sayfa.getByLabel('Grup adı').first().waitFor()
  if (await sayfa.getByLabel('Grup adı').first().inputValue() !== 'bu bilgisayar') throw new Error('ad')
  if (await sayfa.getByLabel('Grup üyeleri').first().inputValue() !== '127.0.0.1') throw new Error('uyeler')
})
await kontrol('panelden yeni grup kaydedilir', async () => {
  await sayfa.getByRole('button', { name: '+ Yeni grup' }).click()
  await sayfa.getByLabel('Grup adı').nth(1).fill('misafir')
  await sayfa.getByLabel('Grup üyeleri').nth(1).fill('10.38.0.0/24\n10.38.1.5')
  await sayfa.locator('#grup-kaydet').click()
  await sayfa.locator('#grup-durum', { hasText: 'kaydedildi' }).waitFor({ timeout: 3000 })
})

await sayfa.getByRole('tab', { name: 'Zaman planları' }).click()
await kontrol('planlar listede, birlesik icerigi uye adlari', async () => {
  await sayfa.locator('#zp-liste tr', { hasText: 'her an' }).first().waitFor()
  const ikisi = await sayfa.locator('#zp-liste tr', { hasText: 'ikisi' }).innerText()
  if (!ikisi.includes('her an + simdi degil')) throw new Error(ikisi)
})
await kontrol('yeni tekil plan diyalogla eklenir (gece yarisini asan)', async () => {
  await sayfa.getByRole('button', { name: '+ Yeni tekil plan' }).click()
  await sayfa.locator('#zp-tekil-isim').fill('gece')
  await sayfa.locator('#zp-tekil-kutu .zp-gun[value="cum"]').check()
  await sayfa.locator('#zp-tekil-baslangic').fill('22:00')
  await sayfa.locator('#zp-tekil-bitis').fill('06:00')
  await sayfa.locator('#zp-tekil-kaydet').click()
  const satir = sayfa.locator('#zp-liste tr', { hasText: 'gece' })
  await satir.waitFor({ timeout: 3000 })
  if (!(await satir.innerText()).includes('ertesi gün')) throw new Error(await satir.innerText())
})
await kontrol('kullanilan plani silmek hata gosterir', async () => {
  await sayfa.getByRole('button', { name: 'her an planını sil' }).click()
  await sayfa.locator('#tab-zaman-planlari .hata', { hasText: 'Silinemedi' }).waitFor({ timeout: 3000 })
})

await sayfa.getByRole('tab', { name: 'DNS sorgu kuralları' }).click()
await kontrol('kural agacinda grup ve zaman secili gelir', async () => {
  const satir = sayfa.locator('li.kural-satir').first()
  await satir.locator('.kural-ac-kapa').click()
  const kurallar = satir.locator('.rule')
  if (await kurallar.nth(0).locator('.rule-fields').inputValue() !== 'grup') throw new Error('alan 0')
  if (await kurallar.nth(0).getByLabel('Değer').inputValue() !== '1') throw new Error('grup degeri')
  const grupMetni = await kurallar.nth(0).getByLabel('Değer').locator('option:checked').innerText()
  if (grupMetni !== 'bu bilgisayar') throw new Error(grupMetni)
  if (await kurallar.nth(1).locator('.rule-operators').inputValue() !== 'icinde') throw new Error('zaman op')
  if (await kurallar.nth(1).getByLabel('Değer').locator('option:checked').innerText() !== 'her an') throw new Error('plan adi')
})
await sayfa.screenshot({ path: 'd4.png', fullPage: true })
console.log(sonuc.join('\n'))
console.log(hatalar.length ? 'SAYFA HATALARI: ' + hatalar.join(' | ') : 'sayfa hatasi yok')
await tarayici.close()
```

Run: `cd $SCRATCH/pw && node d4.mjs`
Expected: 7 PASS, "sayfa hatasi yok".

- [ ] **Step 5: Geri yükle**

```bash
printf '%s' "$(cat "$SCRATCH/profil-yedek-d4.json")" | "$M" -x HSET dns:profiller varsayilan
"$M" DEL dns:gruplar dns:zaman_planlari     # Step 1'de yoktular
diff <("$M" HGET dns:profiller varsayilan) "$SCRATCH/profil-yedek-d4.json" && echo "geri yuklendi"
```

Ardından CoreDNS sürecini durdur.

---

## Self-Review (bu plan yazılırken yapıldı)

**Spec kapsamı:**
- §0.3 (grup/zaman koşul alanı) → Task 3, 10.
- §3.2 → Task 1. §3.3 (tekil/birleşik, gece yarısı, döngüsüzlük) → Task 2. §3.7 `Simdi` → Task 3, 6.
- §5.1-5.2 operatörler → Task 3.
- §9 anahtarlar → Task 5. §9.2 tek işaretçi → Task 4 (`Takas(*Profil)`, üç parça birlikte derlenir) + race testi.
- §10 hata satırları (bulunamayan grup/plan ID, birleşik üye birleşik, geçersiz saat/gün, bozuk CIDR) → Task 1, 2, 3, 4.
- §11 (HTTP doğrulama, `-race`) → Task 4, 7.
- §12.4 (Gruplar sekmesi, Zaman planları canlanır, `/api/gruplar`, `/api/zamanplanlari`, RQB alanları, sekme sırası) → Task 7-11.

**Bilinçli spec farkı:** spec §9.2 `Politika{Profil, Gruplar, Planlar}` tutucusunu öneriyor. Plan mevcut `atomic.Pointer[Profil]`'ü koruyor: `Dugum.Grubu/Plan` derlenmiş nesnelere işaret ettiği için tek işaretçi üç veriyi zaten birlikte taşıyor. İlke ("bir sorgu eski ağacı yeni grup tablosuyla göremez") aynı, API ve onlarca test değişmiyor.

**Placeholder taraması:** "silinir"/"dönüşür" denen yerler dosyada var olan blokları adıyla işaret ediyor. Tüm yeni kod blokları tam.

**Tip tutarlılığı:**
- `Grup`/`ZamanPlani` JSON alanları (`id, ad, uyeler` / `id, ad, tur, gunler, baslangic, bitis, uye_idler`): Task 1-2 ↔ Task 8-10 UI ↔ Task 11 cURL aynı.
- `Depo` dört metodu: Task 4 ↔ Task 5 (`*redis.Client`) ↔ sahteler.
- `parcaUcu` method expression'ları `kural.Depo.GruplarJSON` imzasıyla uyumlu.

# Dilim 3 — OpenObserve Arşivi Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `sorgukaydi`'nin ürettiği her DNS kaydı, canlı akışa (Redis LIST) ek olarak OpenObserve'e asenkron, toplu ve DNS yolunu asla bloklamadan kalıcı arşiv olarak yazılır.

**Architecture:** Yeni `internal/arsiv` paketi: bloklamayan bir kuyruk (10.000) + arka plan goroutine'i. Goroutine kayıtları 500'lük ya da 1 saniyelik toplu işler hâlinde `POST /api/default/<akim>/_json`'a Basic Auth ile gönderir. `sorgukaydi` bu yazıcıyı `redis.CanliYazici` ile aynı desende kullanır. URL ve akım Corefile'dan (`sorgukaydi { openobserve <url> <akim> }`), kimlik ise Corefile'ın yanındaki `openobserve.env`'den okunur.

**Tech Stack:** Go 1.26.6, CoreDNS 1.14.6 eklenti API'si, `net/http`, `httptest`. OpenObserve `openobserve/openobserve:v0.92.2` (Docker, `tools/openobserve-baslat.ps1`).

**Spec:** `docs/superpowers/specs/2026-09-21-kural-motoru-design.md` — §8.2 (tasarım), §12.3 (dilim kapsamı), §10 (fail-open ilkesi).

## Global Constraints

- Go kaynaklarında yorumlar ve dizgiler ASCII (Türkçe karaktersiz). Kod tabanının mevcut deseni bu.
- Kimlik bilgileri Corefile'a GİRMEZ. Kullanıcı/parola yalnızca `openobserve.env`'den okunur (`OPENOBSERVE_KULLANICI`, `OPENOBSERVE_PAROLA`), dosya `.gitignore`'da (spec §8.2 tablosu).
- `KaydiYaz` HİÇ BLOKLAMAZ. Kuyruk doluysa kayıt sessizce düşer ve sayılır (spec §8.2).
- Retry YOK, kapanışta boşaltma (drain) YOK. Başarısız toplu iş kaybolur ve sayılır (spec §8.2 "Fail-open, kaybı belgelenmiş" tablosu).
- Sabitler: kuyruk kapasitesi `10000`, toplu boyut `500`, azami bekleme `1 * time.Second` (spec §8.2). HTTP zaman aşımı `5 * time.Second`.
- Kayıt biçimi tekrarlanmaz: gönderilen satır `redis.CanliKayit`'in kendisi (gömülü). Tek ek alan OpenObserve'ün zaman ekseni için `_timestamp` (mikrosaniye).
- Org sabit `default` (OpenObserve OSS tek org). Akım adı Corefile'dan gelir, bu projede `dns_sorgulari`.
- HTTP 200 tek başına başarı DEĞİL: yanıt gövdesindeki `status[].failed` toplamı > 0 ise o kadar kayıt kayıp sayılır. Bu, eski OpenObserve çalışmasında (`.superpowers/sdd/2026-08-20-openobserve-gecisi/task-1-brief.md`) canlı kapsayıcıya karşı ölçülmüştü.
- Direktif verilmiş ama `openobserve.env` yok ya da eksikse: ERROR loglanır, arşiv KAPALI kalır, CoreDNS AÇILIR. Bu spec §10'daki "hiçbir hata DNS çözümlemesini durdurmaz" ilkesi, kural motorundaki Task 23 kararıyla aynı.
- Panelde görsel değişiklik YOK (spec §12.3). "Kayıtlar" sekmesi bu dilimde bağlanmaz.

## Review Focus

- **OpenObserve çalışma sırasında kapalı/erişilemez:** DNS yanıtları etkilenmemeli. Log her toplu işte değil, yalnızca durum değişince yazılmalı (başarılı→hatalı bir WARNING, hatalı→başarılı bir INFO). Aksi hâlde kesinti boyunca saniyede bir satır çıkar. → Task 2 `TestGonderVeKaydetYalnizcaDurumDegisinceIsaretler`.
- **OpenObserve yavaş (yanıt vermiyor):** gönderim goroutine'i zaman aşımından sonra serbest kalmalı. Takılırsa kuyruk dolar ve tüm yeni kayıtlar düşer. → Task 2 `TestGonderZamanAsimindaTakilmaz`.
- **HTTP 200 ama bazı satırlar reddedildi (şema çakışması vb.):** kayıp sayılmalı, sessizce "başarılı" geçilmemeli. → Task 2 `TestGonderFailedVarsaKayipSayar`.
- **Yoğun trafikte kuyruk dolu:** `KaydiYaz` anında dönmeli, düşen kayıt sayılmalı. → Task 2 `TestKaydiYazKuyrukDoluysaBloklamazVeSayar`.
- **`openobserve.env` yok ya da bir anahtar eksik:** CoreDNS açılmalı, arşiv kapalı kalmalı, sebep logda görünmeli. → Task 1 `TestKimlikOkuEksikAnahtarHataVerir`, Task 3 `TestSetupOpenObserveEnvYoksaAcilisDurmaz`.

---

## Dosya yapısı

| Dosya | Sorumluluk |
|---|---|
| `internal/arsiv/kimlik.go` (yeni) | `openobserve.env` ayrıştırma → `Kimlik` |
| `internal/arsiv/kimlik_test.go` (yeni) | ayrıştırıcı testleri |
| `internal/arsiv/arsiv.go` (yeni) | `Yazici` arayüzü, `OpenObserveYazici`: kuyruk, toplu döngü, HTTP gönderim, düşen sayacı |
| `internal/arsiv/arsiv_test.go` (yeni) | `httptest` sahte OpenObserve ile testler |
| `sorgukaydi/setup.go` (değişir) | `openobserve <url> <akim>` alt direktifi, env okuma, yazıcıyı enjekte etme |
| `sorgukaydi/setup_test.go` (değişir) | parse + setup testleri |
| `sorgukaydi/sorgukaydi.go` (değişir) | `Arsiv arsiv.Yazici` alanı, kaydı arşive de gönderme |
| `sorgukaydi/sorgukaydi_test.go` (değişir) | arşive giden kayıt testi |
| `Corefile`, `Corefile.test` (değişir) | `openobserve` alt direktifi |
| `tools/dnssonda/main.go` (daldan alınır) | canlı doğrulama için miekg/dns sondası |

---

### Task 1: `internal/arsiv/kimlik.go` — `openobserve.env` okuyucu

**Files:**
- Create: `internal/arsiv/kimlik.go`
- Test: `internal/arsiv/kimlik_test.go`

**Interfaces:**
- Produces: `type Kimlik struct { Kullanici, Parola string }`, `func KimlikOku(yol string) (Kimlik, error)`

- [ ] **Step 1: Failing testleri yaz**

```go
package arsiv

import (
	"os"
	"path/filepath"
	"testing"
)

func envYaz(t *testing.T, icerik string) string {
	t.Helper()
	yol := filepath.Join(t.TempDir(), "openobserve.env")
	if err := os.WriteFile(yol, []byte(icerik), 0o600); err != nil {
		t.Fatal(err)
	}
	return yol
}

func TestKimlikOkuIkiAnahtariOkur(t *testing.T) {
	yol := envYaz(t, "OPENOBSERVE_KULLANICI=admin@ev.local\nOPENOBSERVE_PAROLA=a=b#c\n")
	k, err := KimlikOku(yol)
	if err != nil {
		t.Fatalf("KimlikOku: %v", err)
	}
	if k.Kullanici != "admin@ev.local" {
		t.Errorf("Kullanici = %q", k.Kullanici)
	}
	// Deger ILK '=' isaretinden sonrasi -- parolada '=' ve '#' olabilir.
	if k.Parola != "a=b#c" {
		t.Errorf("Parola = %q, beklenen a=b#c", k.Parola)
	}
}

// Elle duzenlenen dosyada CRLF, BOM, bos satir ve yorum olabilir.
func TestKimlikOkuCRLFBOMYorumVeBosSatiriTolereEder(t *testing.T) {
	// BOM dosya basinda, yani ILK ANAHTAR satirinin onunde olur.
	yol := envYaz(t, "\ufeffOPENOBSERVE_KULLANICI=u\r\n# yorum\r\n\r\nOPENOBSERVE_PAROLA=p\r\n")
	k, err := KimlikOku(yol)
	if err != nil {
		t.Fatalf("KimlikOku: %v", err)
	}
	if k.Kullanici != "u" || k.Parola != "p" {
		t.Errorf("kimlik = %+v", k)
	}
}

func TestKimlikOkuEksikAnahtarHataVerir(t *testing.T) {
	yol := envYaz(t, "OPENOBSERVE_KULLANICI=u\n")
	if _, err := KimlikOku(yol); err == nil {
		t.Fatal("OPENOBSERVE_PAROLA eksikken hata bekleniyordu")
	}
}

func TestKimlikOkuDosyaYoksaHataVerir(t *testing.T) {
	if _, err := KimlikOku(filepath.Join(t.TempDir(), "yok.env")); err == nil {
		t.Fatal("olmayan dosya icin hata bekleniyordu")
	}
}
```

- [ ] **Step 2: Testleri çalıştır, derleme hatasıyla düştüğünü gör**

Run: `go test ./internal/arsiv/ -count=1`
Expected: FAIL — `undefined: KimlikOku`

- [ ] **Step 3: Uygulamayı yaz**

```go
package arsiv

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

// Kimlik, OpenObserve Basic Auth bilgisi. Corefile'a GIRMEZ (git'te
// takip ediliyor); .gitignore'daki openobserve.env'den okunur (spec S8.2).
type Kimlik struct {
	Kullanici string
	Parola    string
}

// KimlikOku, openobserve.env'i (ANAHTAR=DEGER satirlari) okur. Deger
// ILK '='den sonrasi -- parolada '=' olabilir. Bos satir ve '#' ile
// baslayan satir atlanir; CRLF ve bastaki UTF-8 BOM tolere edilir (dosya
// elle duzenlenebilir). Iki anahtar da dolu olmali.
func KimlikOku(yol string) (Kimlik, error) {
	f, err := os.Open(yol)
	if err != nil {
		return Kimlik{}, err
	}
	defer f.Close()

	var k Kimlik
	tarayici := bufio.NewScanner(f)
	for tarayici.Scan() {
		satir := strings.TrimSpace(strings.TrimPrefix(tarayici.Text(), "\ufeff"))
		if satir == "" || strings.HasPrefix(satir, "#") {
			continue
		}
		anahtar, deger, varMi := strings.Cut(satir, "=")
		if !varMi {
			continue
		}
		switch strings.TrimSpace(anahtar) {
		case "OPENOBSERVE_KULLANICI":
			k.Kullanici = deger
		case "OPENOBSERVE_PAROLA":
			k.Parola = deger
		}
	}
	if err := tarayici.Err(); err != nil {
		return Kimlik{}, err
	}
	if k.Kullanici == "" || k.Parola == "" {
		return Kimlik{}, fmt.Errorf("%s: OPENOBSERVE_KULLANICI ve OPENOBSERVE_PAROLA dolu olmali", yol)
	}
	return k, nil
}
```

- [ ] **Step 4: Testleri çalıştır, geçtiğini gör**

Run: `go test ./internal/arsiv/ -count=1 -v`
Expected: 4 test PASS

- [ ] **Step 5: Commit**

```bash
git add internal/arsiv/kimlik.go internal/arsiv/kimlik_test.go
git commit -m "arsiv: openobserve.env kimlik okuyucu (spec S8.2)"
```

---

### Task 2: `internal/arsiv/arsiv.go` — bloklamayan toplu OpenObserve yazıcısı

**Files:**
- Create: `internal/arsiv/arsiv.go`
- Test: `internal/arsiv/arsiv_test.go`

**Interfaces:**
- Consumes: `redis.CanliKayit` (`redis/redisdepo.go`: `Zaman time.Time "zaman"`, `Cihaz`, `Tip`, `Alan`, `Kategori`, `Platform`, `Sonuc`, `Karar string`, `Ipler []string`)
- Produces:
  - `type Yazici interface { KaydiYaz(kayit redis.CanliKayit) }`
  - `type OpenObserveYazici struct{...}`, `func Yeni(url, akim, kullanici, parola string) *OpenObserveYazici`
  - `func (y *OpenObserveYazici) KaydiYaz(kayit redis.CanliKayit)`, `func (y *OpenObserveYazici) Dusurulen() uint64`
  - paket içi (testler için): `func yeni(url, akim, kullanici, parola string, kapasite, topluBoyut int, bekleme time.Duration) *OpenObserveYazici`, `func (y *OpenObserveYazici) gonder(toplu []redis.CanliKayit) (int, error)`, `func (y *OpenObserveYazici) gonderVeKaydet(toplu []redis.CanliKayit)`, alanlar `kuyruk chan redis.CanliKayit`, `istemci *http.Client`, `hatada atomic.Bool`

- [ ] **Step 1: Failing testleri yaz**

```go
package arsiv

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/redis"
)

const basariliYanit = `{"code":200,"status":[{"name":"dns_sorgulari","successful":2,"failed":0}]}`

// sahteOO, OpenObserve ingest ucunu taklit eder; gelen her toplu isi
// ham satirlar olarak kanala koyar.
func sahteOO(t *testing.T, durum int, govde string) (*httptest.Server, chan []map[string]any) {
	t.Helper()
	gelen := make(chan []map[string]any, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var satirlar []map[string]any
		ham, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(ham, &satirlar)
		gelen <- satirlar
		w.WriteHeader(durum)
		io.WriteString(w, govde)
	}))
	t.Cleanup(srv.Close)
	return srv, gelen
}

func ornekKayit(alan string) redis.CanliKayit {
	return redis.CanliKayit{
		Zaman: time.Date(2026, 10, 1, 12, 0, 0, 123456000, time.UTC),
		Cihaz: "127.0.0.1", Tip: "A", Alan: alan,
		Kategori: "sosyal_medya", Platform: "instagram",
		Sonuc: "NOERROR", Karar: "block", Ipler: []string{"0.0.0.0"},
	}
}

func TestGonderDogruUcaBasicAuthIleDiziGonderir(t *testing.T) {
	var yol, kullanici, parola string
	var authVar bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		yol = r.URL.Path
		kullanici, parola, authVar = r.BasicAuth()
		var satirlar []map[string]any
		_ = json.NewDecoder(r.Body).Decode(&satirlar)
		if len(satirlar) != 2 || satirlar[0]["alan"] != "a.com" || satirlar[0]["karar"] != "block" {
			t.Errorf("govde beklenmedik: %+v", satirlar)
		}
		// _timestamp mikrosaniye: kaydin KENDI zamani, alim zamani degil.
		if ts, _ := satirlar[0]["_timestamp"].(float64); int64(ts) != ornekKayit("").Zaman.UnixMicro() {
			t.Errorf("_timestamp = %v", satirlar[0]["_timestamp"])
		}
		io.WriteString(w, basariliYanit)
	}))
	defer srv.Close()

	y := &OpenObserveYazici{istemci: srv.Client(), ingestURL: ingestAdresi(srv.URL+"/", "dns_sorgulari"),
		kullanici: "u", parola: "p"}
	kayip, err := y.gonder([]redis.CanliKayit{ornekKayit("a.com"), ornekKayit("b.com")})
	if err != nil || kayip != 0 {
		t.Fatalf("gonder: kayip=%d err=%v", kayip, err)
	}
	if yol != "/api/default/dns_sorgulari/_json" {
		t.Errorf("yol = %q", yol)
	}
	if !authVar || kullanici != "u" || parola != "p" {
		t.Errorf("Basic Auth eksik/yanlis: %q %q %v", kullanici, parola, authVar)
	}
}

// HTTP 200 tek basina YETMEZ: satir basina red govdedeki failed'da.
func TestGonderFailedVarsaKayipSayar(t *testing.T) {
	srv, _ := sahteOO(t, http.StatusOK, `{"code":200,"status":[{"name":"dns_sorgulari","successful":1,"failed":2}]}`)
	y := &OpenObserveYazici{istemci: srv.Client(), ingestURL: ingestAdresi(srv.URL, "dns_sorgulari")}
	kayip, err := y.gonder([]redis.CanliKayit{ornekKayit("a"), ornekKayit("b"), ornekKayit("c")})
	if err == nil || kayip != 2 {
		t.Fatalf("kayip=%d err=%v, beklenen kayip=2 ve hata", kayip, err)
	}
}

func TestGonderHTTPHatasindaTumTopluKayip(t *testing.T) {
	srv, _ := sahteOO(t, http.StatusUnauthorized, `{"code":401,"message":"unauthorized"}`)
	y := &OpenObserveYazici{istemci: srv.Client(), ingestURL: ingestAdresi(srv.URL, "dns_sorgulari")}
	kayip, err := y.gonder([]redis.CanliKayit{ornekKayit("a"), ornekKayit("b")})
	if err == nil || kayip != 2 {
		t.Fatalf("kayip=%d err=%v, beklenen kayip=2 ve hata", kayip, err)
	}
}

// Yanit vermeyen sunucu gonderim goroutine'ini sonsuza kadar tutmamali:
// tutarsa kuyruk dolar ve TUM yeni kayitlar duser.
func TestGonderZamanAsimindaTakilmaz(t *testing.T) {
	birak := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-birak
	}))
	t.Cleanup(func() { close(birak); srv.Close() })

	y := &OpenObserveYazici{istemci: &http.Client{Timeout: 50 * time.Millisecond},
		ingestURL: ingestAdresi(srv.URL, "dns_sorgulari")}
	bas := time.Now()
	kayip, err := y.gonder([]redis.CanliKayit{ornekKayit("a")})
	if err == nil || kayip != 1 {
		t.Fatalf("kayip=%d err=%v", kayip, err)
	}
	if gecen := time.Since(bas); gecen > time.Second {
		t.Fatalf("gonder zaman asimina ragmen %v bekledi", gecen)
	}
}

// DNS sicak yolu: kuyruk doluysa KaydiYaz ANINDA donmeli ve saymali.
func TestKaydiYazKuyrukDoluysaBloklamazVeSayar(t *testing.T) {
	y := &OpenObserveYazici{kuyruk: make(chan redis.CanliKayit, 1)} // tuketici YOK
	y.KaydiYaz(ornekKayit("a"))
	bitti := make(chan struct{})
	go func() { y.KaydiYaz(ornekKayit("b")); close(bitti) }()
	select {
	case <-bitti:
	case <-time.After(time.Second):
		t.Fatal("KaydiYaz dolu kuyrukta blokladi")
	}
	if y.Dusurulen() != 1 {
		t.Fatalf("Dusurulen = %d, beklenen 1", y.Dusurulen())
	}
}

func TestCalistirTopluBoyutaUlasincaGonderir(t *testing.T) {
	srv, gelen := sahteOO(t, http.StatusOK, basariliYanit)
	y := yeni(srv.URL, "dns_sorgulari", "u", "p", 10, 3, time.Hour) // sure tetiklemesin
	for _, a := range []string{"a", "b", "c"} {
		y.KaydiYaz(ornekKayit(a))
	}
	select {
	case satirlar := <-gelen:
		if len(satirlar) != 3 {
			t.Fatalf("toplu boyut = %d, beklenen 3", len(satirlar))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("toplu boyuta ulasildi ama gonderilmedi")
	}
}

func TestCalistirSureDolunacaGonderir(t *testing.T) {
	srv, gelen := sahteOO(t, http.StatusOK, basariliYanit)
	y := yeni(srv.URL, "dns_sorgulari", "u", "p", 10, 100, 20*time.Millisecond)
	y.KaydiYaz(ornekKayit("tek"))
	select {
	case satirlar := <-gelen:
		if len(satirlar) != 1 || satirlar[0]["alan"] != "tek" {
			t.Fatalf("beklenmedik toplu: %+v", satirlar)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("bekleme suresi doldu ama gonderilmedi")
	}
}

// Log spam onlemi: kesinti boyunca her toplu iste degil, yalnizca durum
// DEGISINCE loglanir -- hatada bayragi bunu izler.
func TestGonderVeKaydetYalnizcaDurumDegisinceIsaretler(t *testing.T) {
	var mu sync.Mutex
	durum := http.StatusInternalServerError
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.WriteHeader(durum)
		io.WriteString(w, basariliYanit)
	}))
	defer srv.Close()
	y := &OpenObserveYazici{istemci: srv.Client(), ingestURL: ingestAdresi(srv.URL, "dns_sorgulari")}

	y.gonderVeKaydet([]redis.CanliKayit{ornekKayit("a")})
	if !y.hatada.Load() || y.Dusurulen() != 1 {
		t.Fatalf("hata sonrasi: hatada=%v dusurulen=%d", y.hatada.Load(), y.Dusurulen())
	}
	mu.Lock()
	durum = http.StatusOK
	mu.Unlock()
	y.gonderVeKaydet([]redis.CanliKayit{ornekKayit("a")})
	if y.hatada.Load() {
		t.Fatal("basarili gonderimden sonra hatada false olmali")
	}
}
```

- [ ] **Step 2: Testleri çalıştır, derleme hatasıyla düştüğünü gör**

Run: `go test ./internal/arsiv/ -count=1`
Expected: FAIL — `undefined: OpenObserveYazici`, `undefined: ingestAdresi`, `undefined: yeni`

- [ ] **Step 3: Uygulamayı yaz**

```go
// Package arsiv, DNS kayitlarini UZUN VADELI arsive (OpenObserve) tasir.
//
// Neden AYRI paket, sorgukaydi/openobserve.go DEGIL: internal/karar ve
// internal/sorgubaglam ile AYNI ilke -- tek sorumluluklu, dar arayuzlu
// paketler. sorgukaydi zaten iki is yapiyor (kayit uret + Redis canli
// yaz); ucuncu bir sorumluluk (HTTP toplu gonderim, arka plan goroutine
// yasam dongusu) onu sisirirdi (spec S8.2).
package arsiv

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	clog "github.com/coredns/coredns/plugin/pkg/log"

	"github.com/aydemirbrkay/coredns-lab/redis"
)

var log = clog.NewWithPlugin("arsiv")

const (
	kuyrukKapasitesi = 10000
	azamiToplu       = 500
	azamiBekleme     = 1 * time.Second
	gonderZamanAsimi = 5 * time.Second
	// OpenObserve OSS tek org ile gelir.
	org = "default"
)

// Yazici, DNS kayitlarini arsive tasir. sorgukaydi bunu redis.CanliYazici
// ile AYNI CAGRI BICIMINDE kullanir -- farkli hedef, ayni desen.
//
// KaydiYaz HIC BLOKLAMAZ: DNS sicak yolu arsivin yavasligindan ya da
// kapaliligindan ETKILENMEMELI (redis.KaydiYaz'in fail-open ilkesi).
type Yazici interface {
	KaydiYaz(kayit redis.CanliKayit)
}

// OpenObserveYazici, kayitlari bir kuyrukta biriktirip arka planda toplu
// halde OpenObserve'un _json alim ucuna gonderir. Kayip BILINCLI ve
// sayilir: kuyruk doluysa, gonderim basarisizsa ya da CoreDNS kapanirken
// kuyrukta bekleyen kayit varsa (retry yok, drain yok -- spec S8.2).
type OpenObserveYazici struct {
	kuyruk     chan redis.CanliKayit
	istemci    *http.Client // SERT zaman asimi: takilan gonderim kuyrugu doldurur
	ingestURL  string
	kullanici  string
	parola     string
	topluBoyut int
	bekleme    time.Duration

	dusurulen atomic.Uint64 // arsive HIC ulasmayan kayit sayisi
	hatada    atomic.Bool   // son gonderim basarisiz miydi -- log yalnizca DEGISINCE
}

var _ Yazici = (*OpenObserveYazici)(nil)

// Yeni, kuyrugu kurar ve arka plan toplu-gonderim goroutine'ini baslatir.
// url OpenObserve'un kok adresi (orn. http://127.0.0.1:5080), akim stream adi.
func Yeni(url, akim, kullanici, parola string) *OpenObserveYazici {
	return yeni(url, akim, kullanici, parola, kuyrukKapasitesi, azamiToplu, azamiBekleme)
}

func yeni(url, akim, kullanici, parola string, kapasite, topluBoyut int, bekleme time.Duration) *OpenObserveYazici {
	y := &OpenObserveYazici{
		kuyruk:     make(chan redis.CanliKayit, kapasite),
		istemci:    &http.Client{Timeout: gonderZamanAsimi},
		ingestURL:  ingestAdresi(url, akim),
		kullanici:  kullanici,
		parola:     parola,
		topluBoyut: topluBoyut,
		bekleme:    bekleme,
	}
	go y.calistir()
	return y
}

// ingestAdresi, OpenObserve'un toplu JSON alim ucu: /api/<org>/<akim>/_json.
func ingestAdresi(url, akim string) string {
	return strings.TrimRight(url, "/") + "/api/" + org + "/" + akim + "/_json"
}

// KaydiYaz, kaydi kuyruga koyar; kuyruk DOLUYSA kaydi dusurur ve sayar.
func (y *OpenObserveYazici) KaydiYaz(kayit redis.CanliKayit) {
	select {
	case y.kuyruk <- kayit:
	default:
		y.dusurulen.Add(1)
	}
}

// Dusurulen, kuyruk dolu oldugu ya da gonderim basarisiz oldugu icin
// arsive HIC ulasmayan kayit sayisi.
func (y *OpenObserveYazici) Dusurulen() uint64 { return y.dusurulen.Load() }

// calistir, iki tetikleyiciden hangisi once gelirse toplu isi gonderir:
// toplu boyut dolar ya da bekleme suresi gecer.
func (y *OpenObserveYazici) calistir() {
	toplu := make([]redis.CanliKayit, 0, y.topluBoyut)
	tik := time.NewTicker(y.bekleme)
	defer tik.Stop()
	for {
		select {
		case k := <-y.kuyruk:
			toplu = append(toplu, k)
			if len(toplu) >= y.topluBoyut {
				y.gonderVeKaydet(toplu)
				toplu = toplu[:0]
			}
		case <-tik.C:
			if len(toplu) > 0 {
				y.gonderVeKaydet(toplu)
				toplu = toplu[:0]
			}
		}
	}
}

// arsivSatiri, OpenObserve'e giden tek satir. Alanlar redis.CanliKayit'in
// KENDISI (gomulu -- ikinci bir DTO yok, spec S8.2); yalnizca zaman ekseni
// icin _timestamp (mikrosaniye) eklenir. Yoksa OpenObserve ALIM zamanini
// kullanirdi ve toplu gonderim her kaydi 1 saniyeye kadar kaydirirdi.
type arsivSatiri struct {
	redis.CanliKayit
	Timestamp int64 `json:"_timestamp"`
}

// ingestYaniti, _json alim ucunun govdesi:
//
//	{"code":200,"status":[{"name":"dns_sorgulari","successful":3,"failed":0}]}
type ingestYaniti struct {
	Status []struct {
		Failed int `json:"failed"`
	} `json:"status"`
}

// gonder, bir toplu isi POST eder ve arsive YAZILAMAYAN kayit sayisini
// doner. HTTP 200 tek basina YETMEZ: OpenObserve satir basina reddi
// govdedeki "failed" ile bildirir.
func (y *OpenObserveYazici) gonder(toplu []redis.CanliKayit) (int, error) {
	satirlar := make([]arsivSatiri, len(toplu))
	for i, k := range toplu {
		satirlar[i] = arsivSatiri{CanliKayit: k, Timestamp: k.Zaman.UnixMicro()}
	}
	govde, err := json.Marshal(satirlar)
	if err != nil {
		return len(toplu), err
	}
	istek, err := http.NewRequest(http.MethodPost, y.ingestURL, bytes.NewReader(govde))
	if err != nil {
		return len(toplu), err
	}
	istek.Header.Set("Content-Type", "application/json")
	istek.SetBasicAuth(y.kullanici, y.parola)

	yanit, err := y.istemci.Do(istek)
	if err != nil {
		return len(toplu), err
	}
	defer yanit.Body.Close()
	if yanit.StatusCode < 200 || yanit.StatusCode >= 300 {
		return len(toplu), fmt.Errorf("HTTP %d", yanit.StatusCode)
	}

	var iy ingestYaniti
	if err := json.NewDecoder(yanit.Body).Decode(&iy); err != nil {
		return len(toplu), fmt.Errorf("alim yaniti cozulemedi: %w", err)
	}
	basarisiz := 0
	for _, s := range iy.Status {
		basarisiz += s.Failed
	}
	if basarisiz > 0 {
		return basarisiz, fmt.Errorf("%d kayit reddedildi", basarisiz)
	}
	return 0, nil
}

// gonderVeKaydet, gonderir, kaybi sayar ve YALNIZCA DURUM DEGISINCE loglar:
// OpenObserve kapaliyken her saniye bir satir basmak logu bogardi.
func (y *OpenObserveYazici) gonderVeKaydet(toplu []redis.CanliKayit) {
	kayip, err := y.gonder(toplu)
	y.dusurulen.Add(uint64(kayip))
	if err != nil {
		if !y.hatada.Swap(true) {
			log.Warningf("openobserve'e yazilamadi (%v) -- arsiv kayitlari dusuyor, DNS etkilenmiyor", err)
		}
		return
	}
	if y.hatada.Swap(false) {
		log.Infof("openobserve'e yazim yeniden basarili (toplam dusen: %d)", y.Dusurulen())
	}
}
```

- [ ] **Step 4: Testleri çalıştır, geçtiğini gör (race dahil)**

Run: `go test ./internal/arsiv/ -count=1 -race -v`
Expected: 11 test PASS (Task 1'in 4'ü + bu görevin 7'si), race uyarısı yok

- [ ] **Step 5: Commit**

```bash
git add internal/arsiv/arsiv.go internal/arsiv/arsiv_test.go
git commit -m "arsiv: bloklamayan toplu OpenObserve yazicisi (spec S8.2)"
```

---

### Task 3: `sorgukaydi` — `openobserve` alt direktifi ve arşive yazma

**Files:**
- Modify: `sorgukaydi/setup.go`
- Modify: `sorgukaydi/sorgukaydi.go` (struct + ServeDNS kayıt bloğu)
- Test: `sorgukaydi/setup_test.go`, `sorgukaydi/sorgukaydi_test.go`

**Interfaces:**
- Consumes: `arsiv.Yazici`, `arsiv.Yeni(url, akim, kullanici, parola string) *arsiv.OpenObserveYazici`, `arsiv.KimlikOku(yol string) (arsiv.Kimlik, error)`
- Produces: `type ayarlar struct { redisAdresi, ooURL, ooAkim string }`, `func parse(c *caddy.Controller) (ayarlar, error)`, `SorguKaydi.Arsiv arsiv.Yazici`

- [ ] **Step 1: Failing testleri yaz**

`sorgukaydi/setup_test.go` — mevcut iki test `adres, err := parse(c)` kullanıyor. Onları yeni dönüş tipine çevir (`a, err := parse(c)` ve `a.redisAdresi`), sonra şunları ekle. `import`'a `"os"`, `"path/filepath"`, `"github.com/coredns/coredns/core/dnsserver"` eklenir.

```go
func TestParseOpenObserveOkunur(t *testing.T) {
	c := caddy.NewTestController("dns", `sorgukaydi {
		openobserve http://127.0.0.1:5080 dns_sorgulari
	}`)
	a, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if a.ooURL != "http://127.0.0.1:5080" || a.ooAkim != "dns_sorgulari" {
		t.Errorf("ayarlar = %+v", a)
	}
}

func TestParseOpenObserveEksikArgumanHataVerir(t *testing.T) {
	c := caddy.NewTestController("dns", `sorgukaydi {
		openobserve http://127.0.0.1:5080
	}`)
	if _, err := parse(c); err == nil {
		t.Fatal("akim adi eksikken hata bekleniyordu")
	}
}

// kurulanEklenti, setup'in zincire ekledigi SorguKaydi'yi doner.
func kurulanEklenti(t *testing.T, c *caddy.Controller) SorguKaydi {
	t.Helper()
	eklentiler := dnsserver.GetConfig(c).Plugin
	if len(eklentiler) != 1 {
		t.Fatalf("1 eklenti bekleniyordu, %d var", len(eklentiler))
	}
	return eklentiler[0](nil).(SorguKaydi)
}

// Kimlik dosyasi yoksa arsiv KAPALI ama CoreDNS ACILIR (spec S10).
// redis 127.0.0.1:1 -- test gercek yerel Redis'e dokunmasin.
func TestSetupOpenObserveEnvYoksaAcilisDurmaz(t *testing.T) {
	t.Chdir(t.TempDir())
	c := caddy.NewTestController("dns", `sorgukaydi {
		redis 127.0.0.1:1
		openobserve http://127.0.0.1:5080 dns_sorgulari
	}`)
	if err := setup(c); err != nil {
		t.Fatalf("env yokken setup hata vermemeli: %v", err)
	}
	if kurulanEklenti(t, c).Arsiv != nil {
		t.Fatal("kimlik yokken arsiv kurulmamali")
	}
}

// openobserve.env Corefile'in dizininden okunur. NewTestController'da
// Corefile adi "Testfile" oldugu icin dizin calisma dizinidir.
func TestSetupOpenObserveEnvVarsaArsivKurulur(t *testing.T) {
	dizin := t.TempDir()
	t.Chdir(dizin)
	icerik := "OPENOBSERVE_KULLANICI=u\nOPENOBSERVE_PAROLA=p\n"
	if err := os.WriteFile(filepath.Join(dizin, "openobserve.env"), []byte(icerik), 0o600); err != nil {
		t.Fatal(err)
	}
	c := caddy.NewTestController("dns", `sorgukaydi {
		redis 127.0.0.1:1
		openobserve http://127.0.0.1:5080 dns_sorgulari
	}`)
	if err := setup(c); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if kurulanEklenti(t, c).Arsiv == nil {
		t.Fatal("kimlik varken arsiv kurulmaliydi")
	}
}

func TestSetupOpenObserveVerilmezseArsivKapali(t *testing.T) {
	c := caddy.NewTestController("dns", `sorgukaydi {
		redis 127.0.0.1:1
	}`)
	if err := setup(c); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if kurulanEklenti(t, c).Arsiv != nil {
		t.Fatal("openobserve direktifi yokken arsiv kapali olmali")
	}
}
```

`sorgukaydi/sorgukaydi_test.go` sonuna ekle (`"sync"` import'a eklenir):

```go
type sahteArsiv struct {
	mu      sync.Mutex
	kayitlar []redis.CanliKayit
}

func (s *sahteArsiv) KaydiYaz(kayit redis.CanliKayit) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kayitlar = append(s.kayitlar, kayit)
}

// Arsiv, canli akis yazicisi OLMASA bile ayni kaydi (karar dahil) almali:
// iki hedef birbirinden bagimsiz (spec S8.2 "paralel ikinci hedef").
func TestServeDNSArsiveKaydiGonderir(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		m := new(dns.Msg)
		m.SetRcode(r, dns.RcodeNameError)
		w.WriteMsg(m)
		return dns.RcodeSuccess, nil
	})
	arsiv := &sahteArsiv{}
	p := SorguKaydi{Next: next, Cikti: &bytes.Buffer{}, Arsiv: arsiv}

	r := new(dns.Msg)
	r.SetQuestion("arsivlenen.com.", dns.TypeA)
	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	arsiv.mu.Lock()
	defer arsiv.mu.Unlock()
	if len(arsiv.kayitlar) != 1 {
		t.Fatalf("arsive %d kayit gitti, beklenen 1", len(arsiv.kayitlar))
	}
	k := arsiv.kayitlar[0]
	if k.Alan != "arsivlenen.com" || k.Sonuc != "NXDOMAIN" || k.Karar != karar.Allow || k.Tip != "A" {
		t.Errorf("arsiv kaydi beklenmedik: %+v", k)
	}
}
```

- [ ] **Step 2: Testleri çalıştır, düştüğünü gör**

Run: `go test ./sorgukaydi/ -count=1`
Expected: FAIL — derleme hatası: `a.redisAdresi undefined`, `unknown field Arsiv in struct literal`

- [ ] **Step 3: `sorgukaydi/sorgukaydi.go`'yu değiştir**

Struct'a alan ekle (import'a `"github.com/aydemirbrkay/coredns-lab/internal/arsiv"`):

```go
type SorguKaydi struct {
	Next        plugin.Handler
	Cikti       io.Writer // logların yazılacağı yer
	Redis       redis.Istemci
	CanliYazici redis.CanliYazici
	// Arsiv, kalici arsiv (OpenObserve). nil: arsivleme kapali. KaydiYaz
	// bloklamaz, bu yuzden goroutine'siz cagrilir.
	Arsiv arsiv.Yazici
}
```

`ServeDNS`'teki `if p.CanliYazici != nil {` bloğunun koşulunu ve sonunu şöyle değiştir (içerideki `kararDegeri`, `sonucKodu`, `kayit := redis.CanliKayit{...}` satırları AYNEN kalır):

```go
	if p.CanliYazici != nil || p.Arsiv != nil {
		// ... kararDegeri, sonucKodu ve kayit AYNEN ...

		if p.CanliYazici != nil {
			go p.CanliYazici.KaydiYaz(context.WithoutCancel(ctx), kayit)
		}
		if p.Arsiv != nil {
			p.Arsiv.KaydiYaz(kayit)
		}
	}
```

- [ ] **Step 4: `sorgukaydi/setup.go`'yu değiştir**

```go
package sorgukaydi

import (
	"path/filepath"

	"github.com/coredns/caddy"
	"github.com/coredns/coredns/core/dnsserver"
	"github.com/coredns/coredns/plugin"
	clog "github.com/coredns/coredns/plugin/pkg/log"

	"github.com/aydemirbrkay/coredns-lab/internal/arsiv"
	"github.com/aydemirbrkay/coredns-lab/redis"
)

func init() { plugin.Register("sorgukaydi", setup) }

var log = clog.NewWithPlugin("sorgukaydi")

const varsayilanRedisAdresi = redis.VarsayilanAdres

// ayarlar, Corefile'daki "sorgukaydi" blogunun icerigi. ooURL bossa
// arsivleme kapali (spec S12.3: alt direktif opsiyonel).
type ayarlar struct {
	redisAdresi string
	ooURL       string
	ooAkim      string
}

// parse, "sorgukaydi" satirini/blogunu okur:
//
//	sorgukaydi
//	sorgukaydi {
//	    redis 127.0.0.1:6379
//	    openobserve http://127.0.0.1:5080 dns_sorgulari
//	}
//
// Kimlik bilgisi BURADA YOK: Corefile git'te takip ediliyor, parola
// .gitignore'daki openobserve.env'den okunur (spec S8.2).
func parse(c *caddy.Controller) (ayarlar, error) {
	a := ayarlar{redisAdresi: varsayilanRedisAdresi}
	for c.Next() {
		if len(c.RemainingArgs()) > 0 {
			return ayarlar{}, c.ArgErr()
		}
		for c.NextBlock() {
			switch c.Val() {
			case "redis":
				args := c.RemainingArgs()
				if len(args) != 1 {
					return ayarlar{}, c.ArgErr()
				}
				a.redisAdresi = args[0]
			case "openobserve":
				args := c.RemainingArgs()
				if len(args) != 2 {
					return ayarlar{}, c.ArgErr()
				}
				a.ooURL, a.ooAkim = args[0], args[1]
			default:
				return ayarlar{}, c.Errf("bilinmeyen sorgukaydi ayari %q", c.Val())
			}
		}
	}
	return a, nil
}

func setup(c *caddy.Controller) error {
	a, err := parse(c)
	if err != nil {
		return plugin.Error("sorgukaydi", err)
	}

	// canliIstemci: canli akis kaydi (dns:canli LIST). katalog: RAM
	// onbellekli katalog aramasi (spec S0.4). AYRI baglantilar --
	// KatalogOnbellek kendi ic Client'ini tutuyor; go-redis havuzlari
	// ucuz oldugu icin paylasima gerek yok, basitlik tercih edildi.
	canliIstemci := redis.Yeni(a.redisAdresi)
	katalog := redis.YeniKatalogOnbellek(a.redisAdresi)

	// Arsiv yazicisi interface olarak tutulur: kimlik okunamazsa nil
	// INTERFACE kalmali, nil *OpenObserveYazici degil.
	var arsivYazici arsiv.Yazici
	if a.ooURL != "" {
		// openobserve.env Corefile'in yaninda: tools/openobserve-baslat.ps1
		// onu oraya yazar. Okunamazsa arsiv KAPALI, DNS ACILIR (spec S10).
		envYolu := filepath.Join(filepath.Dir(c.File()), "openobserve.env")
		kimlik, err := arsiv.KimlikOku(envYolu)
		if err != nil {
			log.Errorf("openobserve arsivi KAPALI: %v", err)
		} else {
			arsivYazici = arsiv.Yeni(a.ooURL, a.ooAkim, kimlik.Kullanici, kimlik.Parola)
		}
	}

	dnsserver.GetConfig(c).AddPlugin(func(next plugin.Handler) plugin.Handler {
		return SorguKaydi{Next: next, Redis: katalog, CanliYazici: canliIstemci, Arsiv: arsivYazici}
	})
	return nil
}
```

`redis` dalı `c.NextArg()` yerine `c.RemainingArgs()` kullanıyor. Davranış aynı: tam 1 argüman. Mevcut `TestParseFazlaArgumanHataVerir` bunu hâlâ doğruluyor.

- [ ] **Step 5: Testleri çalıştır, geçtiğini gör**

Run: `go test ./sorgukaydi/ -count=1 -race -v`
Expected: tüm sorgukaydi testleri PASS (yeni 6 test dahil)

- [ ] **Step 6: Tüm paketleri çalıştır**

Run: `go vet ./... && go test ./... -count=1`
Expected: tüm paketler `ok`

- [ ] **Step 7: Commit**

```bash
git add sorgukaydi/
git commit -m "sorgukaydi: openobserve alt direktifi, kayitlar arsive de yazilir (spec S8.2, S12.3)"
```

---

### Task 4: Corefile'lar + gerçek OpenObserve'e karşı uçtan uca doğrulama

**Files:**
- Modify: `Corefile`, `Corefile.test`
- Add (başka daldan): `tools/dnssonda/main.go`

**Interfaces:**
- Consumes: Task 3'ün `openobserve <url> <akim>` alt direktifi

- [ ] **Step 1: `Corefile`'daki iki `sorgukaydi` satırını bloka çevir**

`intersys.local:53` ve `.:53` bloklarında `sorgukaydi` tek satırını şununla değiştir (üstündeki yorum kalır):

```
    sorgukaydi {
        openobserve http://127.0.0.1:5080 dns_sorgulari
    }
```

`Corefile.test`'teki `sorgukaydi` satırını da aynı blokla değiştir.

- [ ] **Step 2: Doğrulama sondasını main'e al**

`paralel-kural-taslagi` dalındaki sonda, Corefile.test yorumunun işaret ettiği miekg/dns sondası:

```bash
git checkout paralel-kural-taslagi -- tools/dnssonda/main.go
go build ./tools/dnssonda/
```

Expected: hatasız derlenir.

- [ ] **Step 3: OpenObserve'ü ayağa kaldır**

```powershell
if (-not (docker info 2>$null)) { Start-Process "C:\Program Files\Docker\Docker\Docker Desktop.exe" }
# docker info basarili olana kadar yokla (en fazla ~3 dk), sonra:
.\tools\openobserve-baslat.ps1
```

Expected: betik kapsayıcının hazır olduğunu söyler, `http://127.0.0.1:5080` yanıt verir.

- [ ] **Step 4: CoreDNS'i Corefile.test ile başlat, sorgu at**

```bash
go build -o coredns-lab.exe . && ./coredns-lab.exe -conf Corefile.test   # arka planda
go run ./tools/dnssonda 127.0.0.1:15353 www.instagram.com A
go run ./tools/dnssonda 127.0.0.1:15353 google.com A
```

Expected: CoreDNS logunda `openobserve arsivi KAPALI` YOK. Sonda iki yanıt da döner.

- [ ] **Step 5: Kayıtların OpenObserve'e ulaştığını sorgula**

2 saniye bekle (toplu gönderim en fazla 1 sn), sonra:

```powershell
$env_ = Get-Content openobserve.env | ConvertFrom-StringData
$kimlik = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes("$($env_.OPENOBSERVE_KULLANICI):$($env_.OPENOBSERVE_PAROLA)"))
$simdi = [DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds() * 1000
$govde = @{ query = @{ sql = "SELECT alan, karar, sonuc FROM dns_sorgulari ORDER BY _timestamp DESC"; start_time = $simdi - 600000000; end_time = $simdi + 1000000; from = 0; size = 10 } } | ConvertTo-Json -Depth 4
Invoke-RestMethod -Method Post -Uri http://127.0.0.1:5080/api/default/_search -Headers @{ Authorization = "Basic $kimlik" } -ContentType 'application/json' -Body $govde | Select-Object -ExpandProperty hits
```

Expected: `www.instagram.com` ve `google.com` satırları, `karar` ve `sonuc` alanları dolu. `_timestamp` sorgu anına yakın.

- [ ] **Step 6: Fail-open'ı canlı doğrula**

```powershell
docker stop openobserve
```

Sonra `go run ./tools/dnssonda 127.0.0.1:15353 example.com A`.
Expected: DNS yanıtı normal gelir. CoreDNS logunda TEK bir `openobserve'e yazilamadi` WARNING'i çıkar, her saniye tekrarlanmaz. `docker start openobserve` ve yeni bir sorgudan sonra tek bir `yeniden basarili` INFO'su çıkar.

- [ ] **Step 7: Commit**

```bash
git add Corefile Corefile.test tools/dnssonda/main.go
git commit -m "Dilim 3: Corefile'lara openobserve arsivi; uctan uca dogrulama sondasi"
```

---

## Self-Review (bu plan yazılırken yapıldı)

**Spec kapsamı:** §8.2 `Yazici` arayüzü + `OpenObserveYazici` → Task 2. Kuyruk 10.000, toplu 500/1 sn, bloklamayan `KaydiYaz`, düşen sayacı → Task 2. Kimlik env'den, URL/akım Corefile'dan → Task 1 + 3. Fail-open tablosu (kuyruk dolu, gönderim hatası, drain yok) → Task 2 (ilk ikisi test edildi, drain yokluğu bilinçli). "Kayıt biçimi tekrarlanmıyor" → `arsivSatiri` gömme, Task 2. "Uygulamada teyit edilecek" ingest ucu → Task 4 Step 5 canlı sorgu. §12.3 madde 1–3 → Task 2, 3, 4.

**Placeholder taraması:** Task 3 Step 3'te "AYNEN" denen satırlar dosyada zaten var ve değişmiyor. Yeni kod olarak tekrar yazılmadıklarının nedeni bu. Diğer tüm kod blokları tam.

**Tip tutarlılığı:** `arsiv.Yazici.KaydiYaz(redis.CanliKayit)` Task 2'de tanımlı, Task 3'teki `sahteArsiv` ve `SorguKaydi.Arsiv` aynı imzayı kullanıyor. `arsiv.Yeni(url, akim, kullanici, parola)` Task 2 ↔ Task 3 aynı. `arsiv.KimlikOku(yol) (Kimlik, error)` Task 1 ↔ Task 3 aynı. `ayarlar{redisAdresi, ooURL, ooAkim}` yalnızca Task 3 içinde.

**Bilinçli dışarıda bırakılanlar:** `/metrics`'e düşen sayacı (spec "eklenebilir" diyor, zorunlu değil). Panelin "Kayıtlar" sekmesini OpenObserve'e bağlamak (spec §12.3: bu dilimde görsel değişiklik yok). İki sunucu bloğunun iki ayrı yazıcı kurması: aynı akıma iki bağımsız kuyruk, doğrulukta sorun yok.

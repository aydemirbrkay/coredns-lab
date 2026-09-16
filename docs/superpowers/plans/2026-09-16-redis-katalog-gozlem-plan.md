# Redis Katalog Gözlem Dilimi Implementation Plan

> **Sonradan not (16 Eylül 2026, uygulama sonrası):** Bu planda geçen
> `internal/redisdepo` paketi, kullanıcı isteğiyle uygulamadan hemen sonra
> köke `redis/` olarak taşındı (paket adı `redisdepo` olarak kaldı, go-redis
> importu `goredis` takma adıyla ayrıldı -- iki "redis" kelimesi
> karışmasın diye). `tools/gecici-tohum` de kaldırıldı: kurulu Memurai'nin
> kendi `memurai-cli.exe`'si aynı işi (elle HSET/HGET) zaten görüyor. Bu
> belge aşağıda **o değişiklikten önceki** haliyle duruyor -- yürütme
> sırasında gerçekten yazılan kod budur, güncel dosya yolları için
> `redis/` dizinine bakın.

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `canlipanel` eklentisine, her DNS sorgusunda Redis'teki `dns:rules`
hash'ine bakıp kategori/platform/aksiyon bilgisini terminal log satırına
ekleyen bir katalog araması kazandırmak — kullanıcı elle Redis'e ~10 örnek
domain yazıp eşleşmenin uçtan uca çalıştığını gözlemleyebilsin.

**Architecture:** Yeni, CoreDNS'ten tamamen bağımsız bir `internal/redisdepo`
paketi tek bir sorumluluk taşır: verilen alan adı için `dns:rules`
hash'inden tek bir `HGET` yapıp JSON değeri çözmek (tam eşleşme, önbellek
yok). `canlipanel` bu paketi bir arayüz (`redisdepo.Istemci`) üzerinden
kullanır — alan `nil` olabilir, o zaman katalog sütunları `-` basılır ve
DNS yanıtı hiç etkilenmez (fail-open).

**Tech Stack:** Go (stdlib `encoding/json`), `github.com/redis/go-redis/v9`
(Redis istemcisi), `github.com/alicebob/miniredis/v2` (test-only, saf Go
sahte Redis sunucusu).

**Spec:** `docs/superpowers/specs/2026-09-16-redis-katalog-gozlem-design.md`

## Global Constraints

- CGo tamamen yasak — `CGO_ENABLED=0` ile `go build ./...` CI'da
  doğrulanıyor (`.github/workflows/ci.yml`). Yalnızca saf Go bağımlılıklar
  kullanılabilir (go-redis ve miniredis ikisi de saf Go).
- CI `windows-latest`'te çalışıyor, Docker servis konteynerleri yok —
  Redis'e karşı testler gerçek sunucu gerektirmeyen `miniredis` ile
  yazılmalı.
- Redis, DNS'in **senkron sıcak yolunda** sorgulanıyor — `Ara()` kısa
  zaman aşımlı olmalı (100ms) ve **her** hata türünde (bağlantı hatası,
  zaman aşımı, kayıt yok, bozuk JSON) aynı şekilde "bulunamadı" (`false`)
  dönmeli. DNS çözümlemesi Redis'in durumundan hiçbir zaman etkilenmemeli.
- Bu dilimde **tam eşleşme** — sonek/alt-domain yürüyüşü yok, `kaynak`
  alanı yok, kural motoru/engelleme yok.
- `go test -race -count=1 ./...` şartı korunuyor.

---

### Task 1: `internal/redisdepo` paketi

**Files:**
- Create: `internal/redisdepo/redisdepo.go`
- Create: `internal/redisdepo/redisdepo_test.go`
- Modify: `go.mod`, `go.sum` (bağımlılık eklenmesiyle otomatik)

**Interfaces:**
- Consumes: yok (bu, projenin geri kalanından bağımsız ilk katman).
- Produces:
  - `const KatalogAnahtari = "dns:rules"`
  - `type Kayit struct { Kategori string; Platform string; Aksiyon string }` (JSON etiketleri `kategori`/`platform`/`aksiyon`)
  - `type Istemci interface { Ara(ctx context.Context, alanAdi string) (Kayit, bool) }`
  - `type Client struct{ ... }` — `Istemci`'yi karşılar
  - `func Yeni(adres string) *Client`
  - `func (c *Client) Ara(ctx context.Context, alanAdi string) (Kayit, bool)`

- [ ] **Step 1: Bağımlılıkları ekle**

```bash
go get github.com/redis/go-redis/v9
go get github.com/alicebob/miniredis/v2
```

- [ ] **Step 2: Başarısız olacak testi yaz**

`internal/redisdepo/redisdepo_test.go`:

```go
package redisdepo

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func miniredisSunucusu(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis baslatilamadi: %v", err)
	}
	t.Cleanup(mr.Close)
	return mr
}

// tohumla, test verisini miniredis'in kendi Go API'sine bagimli kalmadan,
// GERCEK go-redis istemcisiyle (RESP protokolu uzerinden) yazar --
// boylece Ara() ile ayni yoldan dogrulanmis olur.
func tohumla(t *testing.T, adres, alanAdi, deger string) {
	t.Helper()
	c := redis.NewClient(&redis.Options{Addr: adres})
	defer c.Close()
	if err := c.HSet(context.Background(), KatalogAnahtari, alanAdi, deger).Err(); err != nil {
		t.Fatalf("tohumlama basarisiz: %v", err)
	}
}

func TestAraKayitBulunur(t *testing.T) {
	mr := miniredisSunucusu(t)
	tohumla(t, mr.Addr(), "instagram.com",
		`{"kategori":"sosyal_medya","platform":"instagram","aksiyon":"block"}`)

	istemci := Yeni(mr.Addr())
	kayit, bulundu := istemci.Ara(context.Background(), "instagram.com")

	if !bulundu {
		t.Fatal("kayit bulunmali, bulunamadi=false bekleniyordu ama true/false ters cikti")
	}
	if kayit.Kategori != "sosyal_medya" || kayit.Platform != "instagram" || kayit.Aksiyon != "block" {
		t.Fatalf("beklenmeyen kayit: %+v", kayit)
	}
}

func TestAraKayitYoksaBulunamadiDoner(t *testing.T) {
	mr := miniredisSunucusu(t)

	istemci := Yeni(mr.Addr())
	_, bulundu := istemci.Ara(context.Background(), "olmayan-domain.com")

	if bulundu {
		t.Fatal("kayit olmamali ama bulundu=true dondu")
	}
}

func TestAraBozukJSONFailOpen(t *testing.T) {
	mr := miniredisSunucusu(t)
	tohumla(t, mr.Addr(), "bozuk.com", "{ gecerli olmayan json")

	istemci := Yeni(mr.Addr())
	_, bulundu := istemci.Ara(context.Background(), "bozuk.com")

	if bulundu {
		t.Fatal("bozuk json icin bulundu=false donmeli")
	}
}

func TestAraRedisErisilemezFailOpenVeHizli(t *testing.T) {
	istemci := Yeni("127.0.0.1:1") // bu portta hicbir sey dinlemiyor

	ctx, iptal := context.WithTimeout(context.Background(), 2*time.Second)
	defer iptal()

	basla := time.Now()
	_, bulundu := istemci.Ara(ctx, "instagram.com")
	sure := time.Since(basla)

	if bulundu {
		t.Fatal("erisilemeyen redis icin bulundu=false donmeli")
	}
	if sure > time.Second {
		t.Fatalf("fail-open cok yavas: %v (kisa zaman asimi bekleniyordu)", sure)
	}
}

func TestAraNilClientPanikAtmaz(t *testing.T) {
	var istemci *Client
	_, bulundu := istemci.Ara(context.Background(), "instagram.com")
	if bulundu {
		t.Fatal("nil client icin bulundu=false donmeli")
	}
}
```

- [ ] **Step 3: Testin başarısız olduğunu doğrula**

Run: `go test ./internal/redisdepo/... -v`
Expected: derleme hatası (`package redisdepo: no Go files` veya `undefined: Yeni/Client/Kayit/KatalogAnahtari`)

- [ ] **Step 4: Minimal implementasyonu yaz**

`internal/redisdepo/redisdepo.go`:

```go
// Package redisdepo, "bu alan adı ne?" sorusunu Redis'teki dns:rules
// hash'ine sorar. CoreDNS'e veya caddy'ye HİÇ bağımlı değil -- yalnızca
// Redis + stdlib. Bkz. tasarım belgesi:
// docs/superpowers/specs/2026-09-16-redis-katalog-gozlem-design.md
package redisdepo

import (
	"context"
	"encoding/json"
	"time"

	"github.com/redis/go-redis/v9"
)

// KatalogAnahtari, tüm kayıtların tutulduğu Redis Hash'inin adı.
const KatalogAnahtari = "dns:rules"

// kisaZamanAsimi, DNS sıcak yolunun Redis erişilemezken uzun süre
// beklememesi için bağlantı/okuma zaman aşımı. Fail-open ilkesi bu
// sürenin kısa kalmasına bağlı.
const kisaZamanAsimi = 100 * time.Millisecond

// Kayit, dns:rules hash'indeki bir alan adı kaydının JSON karşılığı.
//
// Bilerek YOK: "kaynak" alanı (henüz tek kaynak var, çakışma çözümü
// gerekmiyor) ve gerçek bir kural motoru (aksiyon burada sadece
// GÖZLEMLENIYOR, hiçbir yerde uygulanmıyor).
type Kayit struct {
	Kategori string `json:"kategori"`
	Platform string `json:"platform"`
	Aksiyon  string `json:"aksiyon"`
}

// Istemci, katalog araması yapan herhangi bir tür. canlipanel bunu
// kullanır; testlerde sahte bir implementasyonla değiştirilebilir.
type Istemci interface {
	Ara(ctx context.Context, alanAdi string) (Kayit, bool)
}

// Client, gerçek Redis bağlantısını saran Istemci implementasyonu.
type Client struct {
	rdb *redis.Client
}

var _ Istemci = (*Client)(nil)

// Yeni, verilen adrese (örn. "127.0.0.1:6379") bağlanan bir Client
// oluşturur. Bağlantı tembel kurulur -- Yeni asla hata döndürmez, ilk
// gerçek komutta (Ara) başarısız olursa fail-open davranır.
func Yeni(adres string) *Client {
	return &Client{
		rdb: redis.NewClient(&redis.Options{
			Addr:         adres,
			DialTimeout:  kisaZamanAsimi,
			ReadTimeout:  kisaZamanAsimi,
			WriteTimeout: kisaZamanAsimi,
		}),
	}
}

// Ara, alanAdi için dns:rules hash'inden tek bir HGET yapar (bu dilimde
// TAM eşleşme -- sonek yürüyüşü yok).
//
// FAIL-OPEN: bağlantı hatası, zaman aşımı, kayıt yok, bozuk JSON --
// hepsi aynı şekilde "bulunamadı" (false) olarak dönüyor. DNS
// çözümlemesi hiçbir zaman bu fonksiyonun başarısızlığı yüzünden
// etkilenmemeli.
func (c *Client) Ara(ctx context.Context, alanAdi string) (Kayit, bool) {
	if c == nil || c.rdb == nil {
		return Kayit{}, false
	}

	deger, err := c.rdb.HGet(ctx, KatalogAnahtari, alanAdi).Result()
	if err != nil {
		return Kayit{}, false
	}

	var kayit Kayit
	if err := json.Unmarshal([]byte(deger), &kayit); err != nil {
		return Kayit{}, false
	}
	return kayit, true
}
```

- [ ] **Step 5: Testlerin geçtiğini doğrula**

Run: `go test ./internal/redisdepo/... -v`
Expected: PASS (5 test)

- [ ] **Step 6: Biçimlendirmeyi düzelt, modül dosyalarını ve derlemeyi doğrula**

Run:
```bash
gofmt -w .
go mod tidy
go build ./...
```
Expected: hepsi sessizce başarılı (fark/hata yok). `git status` ile
`go.mod`/`go.sum` ve `internal/redisdepo/` dışında beklenmeyen bir
değişiklik olmadığını kontrol et (`gofmt -w .` başka dosyalara dokunduysa
onlar bu dilimin kapsamı dışındaki önceden var olan biçimlendirme
sorunlarıdır, ayrıca incelenmeli).

- [ ] **Step 7: Commit**

```bash
git add go.mod go.sum internal/redisdepo/
git commit -m "internal/redisdepo: Redis katalog aramasi (tam eslesme, fail-open)"
```

---

### Task 2: `canlipanel` entegrasyonu

**Files:**
- Modify: `canlipanel/setup.go`
- Modify: `canlipanel/canlipanel.go`
- Modify: `canlipanel/yaz.go`
- Create: `canlipanel/setup_test.go`
- Create: `canlipanel/canlipanel_test.go`

**Interfaces:**
- Consumes: `redisdepo.Istemci`, `redisdepo.Client`, `redisdepo.Yeni`, `redisdepo.Kayit` (Task 1).
- Produces:
  - `CanliPanel{ Next plugin.Handler; Cikti io.Writer; Redis redisdepo.Istemci }` (yeni `Redis` alanı)
  - `func satirYaz(w io.Writer, zaman time.Time, cihaz, alan string, ipler []net.IP, kategori, platform, aksiyon string)` (imza değişti: üç yeni string parametre)
  - `const varsayilanRedisAdresi = "127.0.0.1:6379"`
  - `func parse(c *caddy.Controller) (redisAdresi string, err error)` (imza değişti: artık string + error döndürüyor)

- [ ] **Step 1: setup.go için başarısız olacak testi yaz**

`canlipanel/setup_test.go`:

```go
package canlipanel

import (
	"testing"

	"github.com/coredns/caddy"
)

func TestParseVarsayilanRedisAdresi(t *testing.T) {
	c := caddy.NewTestController("dns", `canlipanel`)
	adres, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if adres != varsayilanRedisAdresi {
		t.Errorf("adres = %q, beklenen %q", adres, varsayilanRedisAdresi)
	}
}

func TestParseRedisAdresiOkunur(t *testing.T) {
	c := caddy.NewTestController("dns", `canlipanel {
		redis 10.0.0.5:6379
	}`)
	adres, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if adres != "10.0.0.5:6379" {
		t.Errorf("adres = %q, beklenen 10.0.0.5:6379", adres)
	}
}

func TestParseBilinmeyenAltDirektifHataVerir(t *testing.T) {
	c := caddy.NewTestController("dns", `canlipanel {
		bilinmeyen deger
	}`)
	if _, err := parse(c); err == nil {
		t.Fatal("bilinmeyen alt direktif icin hata bekleniyordu, nil dondu")
	}
}

func TestParseFazlaArgumanHataVerir(t *testing.T) {
	c := caddy.NewTestController("dns", `canlipanel {
		redis 10.0.0.5:6379 fazladan
	}`)
	if _, err := parse(c); err == nil {
		t.Fatal("fazla arguman icin hata bekleniyordu, nil dondu")
	}
}
```

- [ ] **Step 2: setup.go testinin başarısız olduğunu doğrula**

Run: `go test ./canlipanel/... -run TestParse -v`
Expected: derleme hatası (`parse` şu an `error` tek değer dönüyor, `varsayilanRedisAdresi` tanımsız)

- [ ] **Step 3: setup.go'yu güncelle**

`canlipanel/setup.go` (tamamının yeni hali):

```go
package canlipanel

import (
	"github.com/coredns/caddy"
	"github.com/coredns/coredns/core/dnsserver"
	"github.com/coredns/coredns/plugin"

	"github.com/aydemirbrkay/coredns-lab/internal/redisdepo"
)

func init() { plugin.Register("canlipanel", setup) }

// varsayilanRedisAdresi, "redis" alt direktifi verilmezse kullanilan
// adres (yerel Memurai/Redis, varsayilan port).
const varsayilanRedisAdresi = "127.0.0.1:6379"

// parse, Corefile'daki "canlipanel" satirini/blogunu okur:
//
//	canlipanel
//	canlipanel {
//	    redis 127.0.0.1:6379
//	}
//
// "redis" verilmezse varsayilanRedisAdresi kullanilir -- eski, bloksuz
// Corefile'lar (bkz. Corefile.test) hala calisir.
func parse(c *caddy.Controller) (redisAdresi string, err error) {
	redisAdresi = varsayilanRedisAdresi
	for c.Next() {
		if len(c.RemainingArgs()) > 0 {
			return "", c.ArgErr()
		}
		for c.NextBlock() {
			switch c.Val() {
			case "redis":
				if !c.NextArg() {
					return "", c.ArgErr()
				}
				redisAdresi = c.Val()
				if c.NextArg() {
					return "", c.ArgErr()
				}
			default:
				return "", c.Errf("bilinmeyen canlipanel ayari %q", c.Val())
			}
		}
	}
	return redisAdresi, nil
}

func setup(c *caddy.Controller) error {
	redisAdresi, err := parse(c)
	if err != nil {
		return plugin.Error("canlipanel", err)
	}

	istemci := redisdepo.Yeni(redisAdresi)

	dnsserver.GetConfig(c).AddPlugin(func(next plugin.Handler) plugin.Handler {
		return CanliPanel{Next: next, Redis: istemci}
	})
	return nil
}
```

- [ ] **Step 4: setup.go testlerinin geçtiğini doğrula**

Run: `go test ./canlipanel/... -run TestParse -v`
Expected: PASS (4 test)

- [ ] **Step 5: canlipanel.go/yaz.go için başarısız olacak testleri yaz**

`canlipanel/canlipanel_test.go`:

```go
package canlipanel

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/coredns/coredns/plugin/test"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/internal/redisdepo"
)

func cevapMsg() *dns.Msg {
	m := new(dns.Msg)
	m.Answer = []dns.RR{test.A("instagram.com.	60	IN	A	157.240.221.174")}
	return m
}

// --------------------------------------------------------------------
// satirYaz
// --------------------------------------------------------------------

func TestSatirYazKatalogBilgisiniBasar(t *testing.T) {
	var buf bytes.Buffer
	zaman := time.Date(2026, 9, 16, 14, 30, 0, 0, time.UTC)

	satirYaz(&buf, zaman, "10.38.0.5", "instagram.com", answerIPler(cevapMsg()),
		"sosyal_medya", "instagram", "block")

	cikti := buf.String()
	for _, beklenen := range []string{
		"10.38.0.5", "instagram.com", "157.240.221.174",
		"kategori=sosyal_medya", "platform=instagram", "aksiyon=block",
	} {
		if !strings.Contains(cikti, beklenen) {
			t.Errorf("cikti %q icermeliydi: %q", cikti, beklenen)
		}
	}
}

// Redis'te kayit yoksa (bos string) sutunlar "-" basmali -- terminalde
// "veri yok" acikca gorunsun.
func TestSatirYazBosKatalogTireBasar(t *testing.T) {
	var buf bytes.Buffer
	satirYaz(&buf, time.Now(), "10.38.0.5", "bilinmeyen.example", nil, "", "", "")

	cikti := buf.String()
	for _, beklenen := range []string{"kategori=-", "platform=-", "aksiyon=-"} {
		if !strings.Contains(cikti, beklenen) {
			t.Errorf("cikti %q icermeliydi: %q", cikti, beklenen)
		}
	}
}

// --------------------------------------------------------------------
// ServeDNS
// --------------------------------------------------------------------

type sahteIstemci struct {
	kayit   redisdepo.Kayit
	bulundu bool
}

func (s sahteIstemci) Ara(ctx context.Context, alanAdi string) (redisdepo.Kayit, bool) {
	return s.kayit, s.bulundu
}

// Redis alani NIL iken (Corefile'da "redis" hic yazilmamis gibi
// dusunulen dogrudan struct kurulumu) ServeDNS PANIKLEMEMELI ve DNS
// yanitini degistirmeden ILETMELI -- fail-open'in en temel garantisi.
func TestServeDNSRedisNilIkenCalismayaDevamEder(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		return dns.RcodeSuccess, w.WriteMsg(cevapMsg())
	})

	var buf bytes.Buffer
	p := CanliPanel{Next: next, Cikti: &buf} // Redis alani ZATEN nil

	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	rcode, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r)
	if err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	if rcode != dns.RcodeSuccess {
		t.Errorf("rcode = %d, beklenen RcodeSuccess", rcode)
	}
	if !strings.Contains(buf.String(), "kategori=-") {
		t.Errorf("Redis yokken sutunlar '-' olmali: %q", buf.String())
	}
}

// Redis'te kayit bulunursa log satirina kategori/platform/aksiyon
// GECMELI -- bu dilimin butun amaci.
func TestServeDNSRedisKaydiBulunursaSatiraGecer(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		return dns.RcodeSuccess, w.WriteMsg(cevapMsg())
	})

	var buf bytes.Buffer
	p := CanliPanel{
		Next:  next,
		Cikti: &buf,
		Redis: sahteIstemci{
			kayit:   redisdepo.Kayit{Kategori: "sosyal_medya", Platform: "instagram", Aksiyon: "block"},
			bulundu: true,
		},
	}

	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	cikti := buf.String()
	for _, beklenen := range []string{"kategori=sosyal_medya", "platform=instagram", "aksiyon=block"} {
		if !strings.Contains(cikti, beklenen) {
			t.Errorf("cikti %q icermeliydi: %q", cikti, beklenen)
		}
	}
}
```

- [ ] **Step 6: Testin başarısız olduğunu doğrula**

Run: `go test ./canlipanel/... -v`
Expected: derleme hatası (`satirYaz` şu an 5 parametre alıyor, `CanliPanel.Redis` alanı yok)

- [ ] **Step 7: canlipanel.go'yu güncelle**

`canlipanel/canlipanel.go` (tamamının yeni hali):

```go
package canlipanel

import (
	"context"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/coredns/coredns/plugin"
	"github.com/coredns/coredns/request"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/internal/redisdepo"
)

// CanliPanel eklentinin kendisi. Next alani zincirdeki bir sonraki halka.
//
// Redis alani NIL OLABILIR: Corefile'da "redis <adres>" alt direktifi
// yoksa dahi setup.go varsayilan adrese (127.0.0.1:6379) bagli bir
// istemci kurar -- bu alan yalnizca DOGRUDAN struct kurulumuyla
// (testlerde oldugu gibi) nil kalir. Her iki durumda da katalog
// aramasi basarisiz olursa (baglanti yok, kayit yok) sutunlar "-"
// basilir, DNS davranisi degismez (fail-open).
type CanliPanel struct {
	Next  plugin.Handler
	Cikti io.Writer // logların yazılacağı yer
	Redis redisdepo.Istemci
}

func (p CanliPanel) Name() string { return "canlipanel" }

func (p CanliPanel) cikti() io.Writer {
	if p.Cikti != nil {
		return p.Cikti
	}
	return os.Stdout // terminale
}

func (p CanliPanel) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	state := request.Request{W: w, Req: r}         //cihaz ipsi
	qname := strings.TrimSuffix(state.Name(), ".") // alan adının sonu nokta ise sil

	rec := &recorder{ResponseWriter: w}                               // cevabi yakalamak icin ResponseWriter sarmaliyoruz
	rcode, err := plugin.NextOrFailure(p.Name(), p.Next, ctx, rec, r) // ürettiği yanıt kodunu (NOERROR, NXDOMAIN...) ve hatayı alıyoruz

	var kategori, platform, aksiyon string
	if p.Redis != nil {
		if kayit, bulundu := p.Redis.Ara(ctx, qname); bulundu {
			kategori, platform, aksiyon = kayit.Kategori, kayit.Platform, kayit.Aksiyon
		}
	}

	satirYaz(p.cikti(), time.Now(), state.IP(), qname, answerIPler(rec.msg), kategori, platform, aksiyon)

	return rcode, err
}

func answerIPler(m *dns.Msg) []net.IP {
	if m == nil {
		return nil
	}

	ipler := make([]net.IP, 0, len(m.Answer))
	for _, rr := range m.Answer {
		switch v := rr.(type) {
		case *dns.A:
			ipler = append(ipler, v.A)
		case *dns.AAAA:
			ipler = append(ipler, v.AAAA)
		}
	}
	return ipler
}
```

- [ ] **Step 8: yaz.go'yu güncelle**

`canlipanel/yaz.go` (tamamının yeni hali):

```go
package canlipanel

import (
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// satirYaz, tek bir sorgunun ozetini w'ye basar: saat, cihaz (istemci
// IP'si), alan adi, cozulen adresler ve Redis katalogundan bulunan
// kategori/platform/aksiyon.
//
// kategori/platform/aksiyon bos string ise (Redis'te kayit yoksa ya da
// hic Redis'e ulasilamadiysa) "-" basilir.
func satirYaz(w io.Writer, zaman time.Time, cihaz, alan string, ipler []net.IP, kategori, platform, aksiyon string) {
	adresler := "-"
	if len(ipler) > 0 {
		parcalar := make([]string, len(ipler))
		for i, ip := range ipler {
			parcalar[i] = ip.String()
		}
		adresler = strings.Join(parcalar, ", ")
	}
	fmt.Fprintf(w, "%s  %-15s  %-40s  ips=%-30s  kategori=%-14s platform=%-14s aksiyon=%s\n",
		zaman.Format("15:04:05"), cihaz, alan, adresler,
		tireYerine(kategori), tireYerine(platform), tireYerine(aksiyon))
}

// tireYerine, bos degeri "-" ile degistirir -- terminaldeki bos sutunlar
// yerine gorunur bir isaretci.
func tireYerine(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
```

- [ ] **Step 9: Testlerin geçtiğini doğrula**

Run: `go test ./canlipanel/... -v`
Expected: PASS (tüm testler)

- [ ] **Step 10: Tüm proje testlerini ve yarış dedektörünü çalıştır**

Run:
```bash
gofmt -w .
go build ./...
go vet ./...
go mod tidy
go test -race -count=1 ./...
```
Expected: hepsi temiz (hata yok, `go mod tidy` sonrası `git status` farkı olmaz)

- [ ] **Step 11: Commit**

```bash
git add canlipanel/
git commit -m "canlipanel: Redis katalog aramasini log satirina bagla"
```

---

### Task 3: Uçtan uca gözlem (elle doğrulama)

**Files:**
- Create: `tools/gecici-sonda/main.go` (nslookup yerine güvenilir bir DNS
  sondası — bkz. Not aşağıda)

**Interfaces:**
- Consumes: Task 1 + Task 2'nin derlenmiş hali (`coredns.exe`), yerelde
  çalışan bir Redis/Memurai.
- Produces: yok (kod üretmiyor, yalnızca gözlem).

> **Neden `nslookup -port=` DEĞİL:** Bu projede daha önce doğrulandı --
> `nslookup <alan> 127.0.0.1 -port=<port>` yerel CoreDNS'e karşı **yalancı
> "No response"** hatası veriyor, sunucu aslında doğru cevap verse bile.
> Bunun yerine projenin zaten bağımlı olduğu `github.com/miekg/dns` ile
> küçük, güvenilir bir sonda kullanılıyor.

- [ ] **Step 1: Memurai'nin çalıştığını ve RedisInsight'ın bağlandığını doğrula**

Memurai servisi kurulu ve `127.0.0.1:6379`'da dinliyor olmalı (elle
kurulum, bu planın kapsamı dışında -- bkz. tasarım belgesi Bölüm 7).
RedisInsight'ta `127.0.0.1:6379` adresine yeni bir bağlantı ekleyip
bağlantının kurulduğunu doğrula (boş bir veritabanı görünmeli).

- [ ] **Step 2: 10 örnek domain'i RedisInsight ile yaz**

RedisInsight'ın dahili CLI panelinden (Workbench ya da CLI sekmesi) şu
komutları çalıştır:

```
HSET dns:rules "instagram.com"     "{\"kategori\":\"sosyal_medya\",\"platform\":\"instagram\",\"aksiyon\":\"block\"}"
HSET dns:rules "youtube.com"       "{\"kategori\":\"video\",\"platform\":\"youtube\",\"aksiyon\":\"allow\"}"
HSET dns:rules "tiktok.com"        "{\"kategori\":\"sosyal_medya\",\"platform\":\"tiktok\",\"aksiyon\":\"block\"}"
HSET dns:rules "twitter.com"       "{\"kategori\":\"sosyal_medya\",\"platform\":\"twitter\",\"aksiyon\":\"watch\"}"
HSET dns:rules "netflix.com"       "{\"kategori\":\"video\",\"platform\":\"netflix\",\"aksiyon\":\"allow\"}"
HSET dns:rules "facebook.com"      "{\"kategori\":\"sosyal_medya\",\"platform\":\"facebook\",\"aksiyon\":\"block\"}"
HSET dns:rules "steampowered.com"  "{\"kategori\":\"oyun\",\"platform\":\"steam\",\"aksiyon\":\"allow\"}"
HSET dns:rules "bet365.com"        "{\"kategori\":\"kumar\",\"platform\":\"bet365\",\"aksiyon\":\"block\"}"
HSET dns:rules "spotify.com"       "{\"kategori\":\"muzik\",\"platform\":\"spotify\",\"aksiyon\":\"allow\"}"
HSET dns:rules "reddit.com"        "{\"kategori\":\"forum\",\"platform\":\"reddit\",\"aksiyon\":\"watch\"}"
```

RedisInsight'ın "Browser" sekmesinde `dns:rules` anahtarını aç -- 10
alanın (field) hepsi JSON değerleriyle görünmeli. Bu, verinin gerçekten
yazıldığının görsel doğrulaması.

- [ ] **Step 3: Sonda aracını oluştur**

`tools/gecici-sonda/main.go`:

```go
// Komut gecici-sonda, yerel CoreDNS'e (Corefile.test, port 15353) tek bir
// A sorgusu gonderir. nslookup -port='in bu projede DOGRULANMIS yalancı
// "No response" davranisi yuzunden var -- bkz. plan Task 3 notu.
package main

import (
	"fmt"
	"os"

	"github.com/miekg/dns"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("kullanim: go run ./tools/gecici-sonda <alan-adi>")
		os.Exit(1)
	}

	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(os.Args[1]), dns.TypeA)

	c := new(dns.Client)
	r, _, err := c.Exchange(m, "127.0.0.1:15353")
	if err != nil {
		fmt.Println("hata:", err)
		os.Exit(1)
	}
	fmt.Println(r)
}
```

- [ ] **Step 4: coredns.exe'yi derle**

```bash
go build -o coredns.exe .
```

- [ ] **Step 5: CoreDNS'i test Corefile'ıyla başlat**

Ayrı bir terminalde (bu adım kalıcı çalışır, sonraki adımlar başka bir
terminalde):

```bash
./coredns.exe -conf Corefile.test
```

Expected: `canlipanel` ve `controlpanel` yüklendiğine dair log satırları,
süreç kapanmadan bekler.

- [ ] **Step 6: Kataloglanmış bir domain'i sorgula, terminali gözlemle**

Başka bir terminalde:

```bash
go run ./tools/gecici-sonda instagram.com
```

Expected: sonda bir A yanıtı basar. **CoreDNS'in çalıştığı terminalde**
şuna benzer bir satır görünmeli:

```
15:04:05  127.0.0.1        instagram.com                             ips=...  kategori=sosyal_medya  platform=instagram   aksiyon=block
```

- [ ] **Step 7: Kataloglanmamış bir domain'i sorgula, fail-open'ı gözlemle**

```bash
go run ./tools/gecici-sonda example.com
```

Expected: sonda yine normal bir yanıt basar (DNS çözümü etkilenmedi).
CoreDNS terminalinde:

```
15:04:12  127.0.0.1        example.com                               ips=...  kategori=-             platform=-            aksiyon=-
```

- [ ] **Step 8: CoreDNS sürecini durdur (Ctrl+C)**

- [ ] **Step 9: Commit**

```bash
git add tools/gecici-sonda/
git commit -m "tools/gecici-sonda: nslookup yerine guvenilir yerel DNS sondasi"
```

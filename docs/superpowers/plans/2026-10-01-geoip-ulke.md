# GeoIP Ülke Koşulları Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Kural motoruna `istemci_ulke` ve `cevap_ulke` koşullarını eklemek. Cevap ülkesi yanıta göre, tembel çözümlemeyle değerlendirilir. Kayıt ve arşivde ülke tutulur, panel için öğrenilmiş domain→ülke haritası ve "Ülke dağılımı" kartı eklenir. GeoLite2 günlük koşullu güncellenir.

**Architecture:** Git geçmişindeki `geoflag` paketi `internal/geoflag` olarak geri gelir ve süreç genelinde tek bir çözümleyici (`Varsayilan()`) sunar. Yeni `ulke` eklentisi (ServeDNS'siz) mmdb'yi yükler ve günlük HEAD/Last-Modified denetimiyle günceller. `kural.Handler`, `cevap_ulke` içeren bir kurala gelince `nonwriter` ile upstream yanıtını yakalar ve değerlendirmeyi yanıta göre sürdürür. `sorgukaydi` ülkeyi kayda yazar, `redis.KaydiYaz` aynı pipeline'da öğrenilmiş haritayı günceller, `webpanel` üç okuma ucu sunar.

**Tech Stack:** Go 1.26.6, CoreDNS 1.14.6 (`plugin/pkg/nonwriter`), `github.com/oschwald/maxminddb-golang/v2 v2.5.0` (zaten modül grafiğinde), go-redis v9 + miniredis, React 19 + react-querybuilder 8.24.1, tarayıcı `Intl.DisplayNames`.

**Spec:** `docs/superpowers/specs/2026-10-01-geoip-ulke-design.md` (§5'teki 4 inceleme notu dahil). Üst belge: `docs/superpowers/specs/2026-09-21-kural-motoru-design.md`.

## Global Constraints

- Go kaynaklarında yorum ve dizgiler ASCII (Türkçe karaktersiz). JSX/JS'te Türkçe metin serbest (mevcut desen).
- Yeni bağımlılık YOK. `maxminddb-golang/v2` doğrudan import edilince `go mod tidy` onu `// indirect`'ten çıkarır. go.mod'daki başka değişiklikler incelenmeden commit'lenmez.
- Fail-open: GeoIP yokluğu ya da bozukluğu DNS'i ASLA durdurmaz. Ülke bilinmiyorsa ülke yaprağı `=` ve `!=` için `false` (spec K4).
- Tembel çözümlemede upstream'e EN FAZLA BİR KEZ gidilir. Yakalanan yanıt istemciye yazıldıysa handler `dns.RcodeSuccess, nil` döner (spec §5 not 1).
- Ülke yaprağı bir NOT altında (kendisinde ya da atasında `not: true`) → profil YÜKLEME HATASI (spec §5 not 3).
- Kod biçimi: `QueryContext` ve `Dugum.Deger` KÜÇÜK harf (`"de"`). `redis.CanliKayit.Ulke/IstemciUlke`, Redis anahtarları ve API BÜYÜK harf (`"DE"`).
- `geoip.env` anahtarları `MAXMIND_HESAP_ID`, `MAXMIND_ANAHTAR`. Dosya Corefile'ın dizininde, `.gitignore`'da.
- Sabitler: güncelleme varsayılanı `24h` (`0` = kapalı), ilk tur setup'tan HEMEN sonra, geri çekilme 1 dk → 1 sa. Harita penceresi 7 gün, budama 10 dakikada bir ve sorgu yolunda DEĞİL. `/api/ulkeler/<KOD>` varsayılan `n=100`, üst sınır 500.
- Git'teki kaynak commit: `ca39f90` (`geoflag/*`, `querylog/geoip.go`).

## Review Focus

- **Alt eklenti yanıt YAZIP ClientWrite-dışı kod döndürür** (ör. SERVFAIL mesajı + `RcodeServerFailure`): yakalanan yazıldıktan sonra kod aynen dönülürse sunucu ikinci bir paket yazar. Beklenen: tek paket, handler `RcodeSuccess`. → Task 8 `TestTembelYazanAltEklentininHataKoduYutulur`.
- **Yerel mmdb bozuk ama HEAD "değişmedi" diyor:** güncelleme turu "güncel" deyip çıkarsa özellik sonsuza dek kapalı kalır. Beklenen: çözümleyici yüklü değilse zaman ne derse desin indir. → Task 5 `TestGuncelleTurYerelGuncelAmaYuklenmemisseIndirir`.
- **Yanıtta IPv4-eşlenmiş IPv6 AAAA** (`::ffff:81.2.69.142`): `netip.AddrFromSlice` eşlenmiş adres verir, mmdb'de bulunmaz. Beklenen: `Unmap()` sonrası GB. → Task 2 `TestMesajUlkeleriIPv4EslenmisIPv6yiCozer`.
- **`geoip.env` yok ama mmdb var:** güncelleyici kapalı, ülke özellikleri yine ÇALIŞIR (dosyadan). → Task 6 `TestSetupDosyayiYuklerKimlikYokken`.
- **Kaydedilen ülke kuralı panele küçük harfle döner** (`MarshalJSON` `Deger`'i yazar: `"de"`): panel seçicisi `"DE"` bekler. Beklenen: sunucu gidiş-dönüşte kural aynen yüklenir, panel büyük harfe çevirir. → Task 7 `TestUlkeKuraliKaydetYukleGidisDonus` + Task 14 tarayıcı adımı.

---

## Dosya yapısı

| Dosya | Sorumluluk |
|---|---|
| `internal/geoflag/{lookup.go,flag.go,testler_test.go,testdata/*}` (git'ten) | mmdb çözümleyici, MaxMind indirici, bayrak |
| `internal/geoflag/varsayilan.go` (+test) | süreç geneli çözümleyici, `Yuklu()` |
| `internal/geoflag/mesaj.go` (+test) | `MesajUlkeleri(*dns.Msg)` |
| `internal/geoflag/sondegisim.go` (+test) | HEAD ile `Last-Modified` |
| `internal/envdosya/envdosya.go` (+test) | `ANAHTAR=DEGER` sır dosyası okuyucu |
| `internal/arsiv/kimlik.go` (değişir) | `envdosya` kullanır |
| `ulke/guncelle.go`, `ulke/dosya.go` (+test) | koşullu güncelleme turu, atomik yazım, geri çekilme |
| `ulke/setup.go` (+test) | Corefile ayrıştırma, yükleme, döngü |
| `main.go` (değişir) | `ulke` kaydı |
| `internal/sorgubaglam/context.go` (değişir) | `IstemciUlke`, `CevapUlkeleri`, `CevapCozuldu` |
| `kural/dugum.go`, `kural/dogrula.go`, `kural/model.go`, `kural/kural.go` (değişir) | ülke yaprakları, NOT yasağı, tembel çözümleme |
| `kural/ulke_test.go`, `kural/tembel_test.go` (yeni) | testler |
| `redis/redisdepo.go` (değişir), `redis/ulke.go` (+test) | kayıt alanları, harita yazım/okuma/budama |
| `sorgukaydi/sorgukaydi.go`, `sorgukaydi/setup.go` (değişir) | ülkeleri doldurma, budama döngüsü |
| `webpanel/api.go` (değişir) | `/api/ulkeler`, `/api/ulkeler/<KOD>`, `/api/alan-ulke` |
| `tools/ulkekodlari/main.go` (yeni) | mmdb'den ISO kod listesi üretici |
| `ui/src/ulkeKodlari.js` (üretilir), `ui/src/ulke.js` | kod listesi, ad/bayrak yardımcıları |
| `ui/src/bilesenler/KosulDegerKutusu.jsx`, `ui/src/sekmeler/DnsKurallariSekmesi.jsx`, `ui/src/bilesenler/CanliAkisTablosu.jsx` (değişir) | ülke değer kutusu, RQB alanları, Ülke sütunu |
| `ui/src/bilesenler/UlkeDagilimi.jsx` (yeni), `ui/src/sekmeler/PanelSekmesi.jsx`, `ui/src/uclar.js`, `ui/src/style.css` (değişir) | Ülke dağılımı kartı |
| `Corefile`, `Corefile.test` (değişir) | `ulke` bloğu |

---

### Task 1: `internal/geoflag` geri gelir + `Varsayilan()` / `Yuklu()`

**Files:**
- Create (git'ten): `internal/geoflag/lookup.go`, `internal/geoflag/flag.go`, `internal/geoflag/testler_test.go`, `internal/geoflag/testdata/GeoIP2-Country-Test.mmdb`, `internal/geoflag/testdata/README.md`
- Create: `internal/geoflag/varsayilan.go`, `internal/geoflag/varsayilan_test.go`
- Modify: `.gitignore` (geoflag testdata istisnası), `go.mod`/`go.sum` (tidy)

**Interfaces:**
- Produces: `geoflag.CountryResolver` (`Lookup(netip.Addr) (string, bool)`, `Reload([]byte) error`, `Close() error`), `geoflag.Guncelleyici{HesapID, Anahtar string}` (`Indir(ctx) ([]byte, error)`), `geoflag.CountryToFlag(string) string`, YENİ: `geoflag.Varsayilan() *CountryResolver`, `(*CountryResolver).Yuklu() bool`

- [ ] **Step 1: Paketi git geçmişinden geri getir**

```bash
mkdir -p internal/geoflag/testdata
for f in lookup.go flag.go testler_test.go testdata/GeoIP2-Country-Test.mmdb testdata/README.md; do
  git show ca39f90:geoflag/$f > internal/geoflag/$f
done
# Gercek veritabani testi artik iki dizin yukarida:
sed -i 's|filepath.Join("..", "GeoLite2-Country.mmdb")|filepath.Join("..", "..", "GeoLite2-Country.mmdb")|' internal/geoflag/testler_test.go
sed -i 's|^!geoflag/testdata/\*.mmdb$|!internal/geoflag/testdata/*.mmdb|' .gitignore
git check-ignore -q internal/geoflag/testdata/GeoIP2-Country-Test.mmdb && echo "HATA: fixture hala ignore" || echo "fixture izleniyor"
```

Expected: `fixture izleniyor`.

- [ ] **Step 2: Geri gelen testleri çalıştır**

Run: `go mod tidy && git diff --stat go.mod go.sum && go test ./internal/geoflag/ -count=1 -race`
Expected: go.mod'da yalnızca `maxminddb-golang/v2` `// indirect`'ten doğrudan require'a geçer. Testler `ok`. 17 test, gerçek veritabanı testi dahil, çünkü `../../GeoLite2-Country.mmdb` var.

- [ ] **Step 3: `Varsayilan`/`Yuklu` için failing test yaz** — `internal/geoflag/varsayilan_test.go`

```go
package geoflag

import (
	"net/netip"
	"testing"
)

// Hic yuklenmemis paylasilan cozumleyici guvenle kullanilabilmeli: GeoIP
// kurulmamis olsa bile DNS yolu Lookup cagirir.
func TestVarsayilanYuklenmedenAramaBosDoner(t *testing.T) {
	cr := Varsayilan()
	cr.Close()
	if cr.Yuklu() {
		t.Fatal("Close sonrasi Yuklu false olmali")
	}
	if kod, ok := cr.Lookup(netip.MustParseAddr("81.2.69.142")); ok || kod != "" {
		t.Fatalf("yuklenmemis cozumleyici (%q, %v) dondu", kod, ok)
	}
}

// Varsayilan her cagrida AYNI cozumleyiciyi donmeli: ulke eklentisi
// Reload eder, sorgukaydi/kural baska bir yerden okur.
func TestVarsayilanReloadSonrasiHerYerdenGorulur(t *testing.T) {
	t.Cleanup(func() { Varsayilan().Close() })
	if err := Varsayilan().Reload(testVeri(t)); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if !Varsayilan().Yuklu() {
		t.Fatal("Reload sonrasi Yuklu true olmali")
	}
	kod, ok := Varsayilan().Lookup(netip.MustParseAddr("81.2.69.142"))
	if !ok || kod != "GB" {
		t.Fatalf("Lookup = (%q, %v), beklenen GB", kod, ok)
	}
}

func TestYukluNilAlicidaFalse(t *testing.T) {
	var cr *CountryResolver
	if cr.Yuklu() {
		t.Fatal("nil alici Yuklu false olmali")
	}
}
```

- [ ] **Step 4: Çalıştır, düştüğünü gör**

Run: `go test ./internal/geoflag/ -run 'Varsayilan|Yuklu' -count=1`
Expected: FAIL — `undefined: Varsayilan`, `cr.Yuklu undefined`

- [ ] **Step 5: Uygula** — `internal/geoflag/varsayilan.go`

```go
package geoflag

// varsayilan, surec genelinde TEK cozumleyici. Sifir degeri kullanilabilir:
// okuyucusu yokken Lookup ("", false) doner -- GeoIP kurulmamis olsa bile
// DNS yolu calisir. ulke eklentisi Reload ile doldurur; sorgukaydi ve kural
// yalnizca okur (spec GeoIP S2.1).
var varsayilan CountryResolver

// Varsayilan, paylasilan cozumleyiciyi doner.
func Varsayilan() *CountryResolver { return &varsayilan }

// Yuklu, cozumleyicide gecerli bir veritabani olup olmadigini soyler.
// ulke eklentisi bunu "yerel dosya guncel ama yuklenemedi" durumunu
// ayirt etmek icin kullanir. nil alici guvenli.
func (cr *CountryResolver) Yuklu() bool {
	return cr != nil && cr.reader.Load() != nil
}
```

- [ ] **Step 6: Tüm paket testleri geçsin**

Run: `go test ./internal/geoflag/ -count=1 -race -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: 20 test PASS, race uyarısı yok

- [ ] **Step 7: Commit**

```bash
git add internal/geoflag/ .gitignore go.mod go.sum
git commit -m "geoflag: git gecmisinden internal/ altina geri geldi; Varsayilan() ve Yuklu() (spec GeoIP S2.1)"
```

---

### Task 2: `geoflag.MesajUlkeleri` — yanıttan ülkeler

**Files:**
- Create: `internal/geoflag/mesaj.go`, `internal/geoflag/mesaj_test.go`

**Interfaces:**
- Consumes: `(*CountryResolver).Lookup(netip.Addr) (string, bool)`
- Produces: `func (cr *CountryResolver) MesajUlkeleri(m *dns.Msg) []string` — küçük harf, tekil, sıralı. Ülke yoksa `nil`.

- [ ] **Step 1: Failing testleri yaz** — `internal/geoflag/mesaj_test.go`

```go
package geoflag

import (
	"slices"
	"testing"

	"github.com/miekg/dns"
)

func yukluCozumleyici(t *testing.T) *CountryResolver {
	t.Helper()
	cr := &CountryResolver{}
	if err := cr.Reload(testVeri(t)); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	return cr
}

func yanit(t *testing.T, kayitlar ...string) *dns.Msg {
	t.Helper()
	m := new(dns.Msg)
	for _, s := range kayitlar {
		rr, err := dns.NewRR(s)
		if err != nil {
			t.Fatalf("NewRR(%q): %v", s, err)
		}
		m.Answer = append(m.Answer, rr)
	}
	return m
}

// CNAME zinciri + karisik A/AAAA: A/AAAA'larin ulkeleri kucuk harf, tekil,
// sirali doner; CNAME yok sayilir.
func TestMesajUlkeleriTekilSiraliKucukHarf(t *testing.T) {
	m := yanit(t,
		"www.ornek.com. 60 IN CNAME cdn.ornek.net.",
		"cdn.ornek.net. 60 IN A 89.160.20.112",
		"cdn.ornek.net. 60 IN A 81.2.69.142",
		"cdn.ornek.net. 60 IN AAAA 2a02:d900::1",
	)
	got := yukluCozumleyici(t).MesajUlkeleri(m)
	if !slices.Equal(got, []string{"gb", "se"}) {
		t.Fatalf("MesajUlkeleri = %v, beklenen [gb se]", got)
	}
}

func TestMesajUlkeleriOzelAdreslerAtlanir(t *testing.T) {
	m := yanit(t, "a.lan. 60 IN A 10.0.0.1", "a.lan. 60 IN A 127.0.0.1")
	if got := yukluCozumleyici(t).MesajUlkeleri(m); got != nil {
		t.Fatalf("ozel adreslerde nil bekleniyordu, %v", got)
	}
}

func TestMesajUlkeleriIPsizYanitNilDoner(t *testing.T) {
	cr := yukluCozumleyici(t)
	if got := cr.MesajUlkeleri(yanit(t, "ornek.com. 60 IN MX 10 posta.ornek.com.")); got != nil {
		t.Fatalf("MX yanitinda nil bekleniyordu, %v", got)
	}
	if got := cr.MesajUlkeleri(nil); got != nil {
		t.Fatalf("nil mesajda nil bekleniyordu, %v", got)
	}
}

// AAAA icinde IPv4-eslenmis adres: Unmap edilmezse mmdb'de bulunmaz.
func TestMesajUlkeleriIPv4EslenmisIPv6yiCozer(t *testing.T) {
	m := yanit(t, "x.com. 60 IN AAAA ::ffff:81.2.69.142")
	if got := yukluCozumleyici(t).MesajUlkeleri(m); !slices.Equal(got, []string{"gb"}) {
		t.Fatalf("MesajUlkeleri = %v, beklenen [gb]", got)
	}
}

func TestMesajUlkeleriYuklenmemisCozumleyicideNil(t *testing.T) {
	m := yanit(t, "x.com. 60 IN A 81.2.69.142")
	if got := (&CountryResolver{}).MesajUlkeleri(m); got != nil {
		t.Fatalf("yuklenmemis cozumleyicide nil bekleniyordu, %v", got)
	}
}
```

- [ ] **Step 2: Çalıştır, düştüğünü gör**

Run: `go test ./internal/geoflag/ -run MesajUlkeleri -count=1`
Expected: FAIL — `cr.MesajUlkeleri undefined`

- [ ] **Step 3: Uygula** — `internal/geoflag/mesaj.go`

```go
package geoflag

import (
	"net"
	"net/netip"
	"slices"
	"strings"

	"github.com/miekg/dns"
)

// MesajUlkeleri, yanitin Answer bolumundeki A/AAAA adreslerinin ulke
// kodlarini KUCUK harf, tekil ve sirali doner. Bulunamayan ya da ozel IP
// atlanir; hic ulke yoksa nil. kural (cevap_ulke) ve sorgukaydi (kayit)
// AYNI fonksiyonu kullanir (spec GeoIP S5 not 4).
func (cr *CountryResolver) MesajUlkeleri(m *dns.Msg) []string {
	if m == nil {
		return nil
	}
	var ulkeler []string
	for _, rr := range m.Answer {
		var ip net.IP
		switch v := rr.(type) {
		case *dns.A:
			ip = v.A
		case *dns.AAAA:
			ip = v.AAAA
		default:
			continue
		}
		adres, ok := netip.AddrFromSlice(ip)
		if !ok {
			continue
		}
		// Unmap: miekg/dns A kaydini 16 baytlik bicimde tutar ve AAAA
		// ::ffff:a.b.c.d olabilir; mmdb'de IPv4 olarak aranmali.
		if kod, ok := cr.Lookup(adres.Unmap()); ok {
			ulkeler = append(ulkeler, strings.ToLower(kod))
		}
	}
	if len(ulkeler) == 0 {
		return nil
	}
	slices.Sort(ulkeler)
	return slices.Compact(ulkeler)
}
```

- [ ] **Step 4: Geçtiğini gör**

Run: `go test ./internal/geoflag/ -count=1 -race`
Expected: `ok`

- [ ] **Step 5: Commit**

```bash
git add internal/geoflag/mesaj.go internal/geoflag/mesaj_test.go
git commit -m "geoflag: MesajUlkeleri -- yanittaki A/AAAA'larin ulkeleri (spec GeoIP S5 not 4)"
```

---

### Task 3: `geoflag.Guncelleyici.SonDegisim` — HEAD ile yayın zamanı

**Files:**
- Create: `internal/geoflag/sondegisim.go`, `internal/geoflag/sondegisim_test.go`
- Modify: `internal/geoflag/lookup.go` (`Indir` URL'yi yeni `indirmeURL()`'den alır)

**Interfaces:**
- Consumes: `Guncelleyici{HesapID, Anahtar, Surum, adres, istemci}` (paket içi test alanları)
- Produces: `func (g *Guncelleyici) SonDegisim(ctx context.Context) (zaman time.Time, biliniyor bool, err error)`

- [ ] **Step 1: Failing testleri yaz** — `internal/geoflag/sondegisim_test.go`

```go
package geoflag

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestSonDegisimHEADIleLastModifiedOkur(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead {
			t.Errorf("method = %s, beklenen HEAD", r.Method)
		}
		if r.URL.Path != "/GeoLite2-Country/download" || r.URL.Query().Get("suffix") != "tar.gz" {
			t.Errorf("adres = %s", r.URL.String())
		}
		if u, p, ok := r.BasicAuth(); !ok || u != "hesap" || p != "anahtar" {
			t.Errorf("Basic Auth eksik/yanlis")
		}
		w.Header().Set("Last-Modified", "Tue, 29 Sep 2026 17:01:08 GMT")
	}))
	defer srv.Close()

	g := &Guncelleyici{HesapID: "hesap", Anahtar: "anahtar", adres: srv.URL, istemci: srv.Client()}
	zaman, biliniyor, err := g.SonDegisim(context.Background())
	if err != nil || !biliniyor {
		t.Fatalf("SonDegisim: biliniyor=%v err=%v", biliniyor, err)
	}
	if beklenen := time.Date(2026, 9, 29, 17, 1, 8, 0, time.UTC); !zaman.Equal(beklenen) {
		t.Fatalf("zaman = %v, beklenen %v", zaman, beklenen)
	}
}

// Baslik yoksa hata DEGIL: zaman bilinmiyor, cagiran indirmeyi secer.
func TestSonDegisimBaslikYoksaBilinmiyorDoner(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	g := &Guncelleyici{HesapID: "h", Anahtar: "a", adres: srv.URL, istemci: srv.Client()}
	_, biliniyor, err := g.SonDegisim(context.Background())
	if err != nil || biliniyor {
		t.Fatalf("biliniyor=%v err=%v, beklenen false/nil", biliniyor, err)
	}
}

func TestSonDegisimReddedilinceHataDoner(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	g := &Guncelleyici{HesapID: "h", Anahtar: "a", adres: srv.URL, istemci: srv.Client()}
	if _, _, err := g.SonDegisim(context.Background()); err == nil {
		t.Fatal("401'de hata bekleniyordu")
	}
}

func TestSonDegisimKimlikEksikseIstekAtmaz(t *testing.T) {
	var istekler atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { istekler.Add(1) }))
	defer srv.Close()
	g := &Guncelleyici{adres: srv.URL, istemci: srv.Client()}
	if _, _, err := g.SonDegisim(context.Background()); err == nil {
		t.Fatal("kimliksiz denetimde hata bekleniyordu")
	}
	if istekler.Load() != 0 {
		t.Fatalf("kimliksiz %d istek atildi", istekler.Load())
	}
}
```

- [ ] **Step 2: Çalıştır, düştüğünü gör**

Run: `go test ./internal/geoflag/ -run SonDegisim -count=1`
Expected: FAIL — `g.SonDegisim undefined`

- [ ] **Step 3: Uygula** — `internal/geoflag/sondegisim.go`

```go
package geoflag

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// denetimZamanAsimi, HEAD denetiminin ust siniri.
const denetimZamanAsimi = 30 * time.Second

// indirmeURL, veritabaninin indirme ucu. SonDegisim (HEAD) ve Indir (GET)
// AYNI adrese gider.
func (g *Guncelleyici) indirmeURL() string {
	adres := g.adres
	if adres == "" {
		adres = indirmeAdresi
	}
	return fmt.Sprintf("%s/%s/download?suffix=tar.gz", adres, g.surum())
}

// SonDegisim, uzak veritabaninin yayin zamanini (Last-Modified) HEAD ile
// ogrenir. MaxMind'e gore "guncel mi" denetimi indirme limitine SAYILMAZ;
// gunluk denetim bu yuzden ucuz. Baslik yoksa ya da cozulemiyorsa
// biliniyor=false ve hata nil doner -- cagiran indirmeyi secer.
func (g *Guncelleyici) SonDegisim(ctx context.Context) (zaman time.Time, biliniyor bool, err error) {
	if g.HesapID == "" || g.Anahtar == "" {
		return time.Time{}, false, errors.New("maxmind hesap kimligi veya lisans anahtari yok")
	}
	ctx, iptal := context.WithTimeout(ctx, denetimZamanAsimi)
	defer iptal()

	istek, err := http.NewRequestWithContext(ctx, http.MethodHead, g.indirmeURL(), nil)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("istek olusturulamadi: %w", err)
	}
	istek.SetBasicAuth(g.HesapID, g.Anahtar)

	istemci := g.istemci
	if istemci == nil {
		istemci = http.DefaultClient
	}
	cevap, err := istemci.Do(istek)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("guncellik denetimi basarisiz: %w", err)
	}
	cevap.Body.Close()
	if cevap.StatusCode != http.StatusOK {
		return time.Time{}, false, fmt.Errorf("guncellik denetimi reddedildi: HTTP %d", cevap.StatusCode)
	}

	zaman, err = http.ParseTime(cevap.Header.Get("Last-Modified"))
	if err != nil {
		return time.Time{}, false, nil
	}
	return zaman, true, nil
}
```

`internal/geoflag/lookup.go`'da `Indir` içindeki şu satırları:

```go
	adres := g.adres
	if adres == "" {
		adres = indirmeAdresi
	}
	tam := fmt.Sprintf("%s/%s/download?suffix=tar.gz", adres, g.surum())
```

şununla değiştir:

```go
	tam := g.indirmeURL()
```

- [ ] **Step 4: Tüm paket geçsin (Indir testleri dahil)**

Run: `go test ./internal/geoflag/ -count=1 -race`
Expected: `ok`

- [ ] **Step 5: Commit**

```bash
git add internal/geoflag/
git commit -m "geoflag: SonDegisim -- HEAD ile Last-Modified, gunluk kosullu guncelleme icin (spec GeoIP K7)"
```

---

### Task 4: `internal/envdosya` — ortak sır dosyası okuyucu

**Files:**
- Create: `internal/envdosya/envdosya.go`, `internal/envdosya/envdosya_test.go`
- Modify: `internal/arsiv/kimlik.go` (`envdosya.Oku` kullanır; mevcut 4 testi DEĞİŞMEZ ve geçmeye devam eder)

**Interfaces:**
- Produces: `func Oku(yol string) (map[string]string, error)`

- [ ] **Step 1: Failing testleri yaz** — `internal/envdosya/envdosya_test.go`

```go
package envdosya

import (
	"os"
	"path/filepath"
	"testing"
)

func yaz(t *testing.T, icerik string) string {
	t.Helper()
	yol := filepath.Join(t.TempDir(), "x.env")
	if err := os.WriteFile(yol, []byte(icerik), 0o600); err != nil {
		t.Fatal(err)
	}
	return yol
}

func TestOkuIlkEsittirdenBoler(t *testing.T) {
	d, err := Oku(yaz(t, "A=1\nPAROLA=a=b#c\n"))
	if err != nil {
		t.Fatalf("Oku: %v", err)
	}
	if d["A"] != "1" || d["PAROLA"] != "a=b#c" {
		t.Fatalf("d = %v", d)
	}
}

// BOM dosya basinda, yani ILK ANAHTAR satirinin onunde olur.
func TestOkuBOMCRLFYorumVeBosSatiriTolereEder(t *testing.T) {
	d, err := Oku(yaz(t, "\ufeffA=1\r\n# yorum\r\n\r\n B = 2 \r\nesittirsiz\r\n"))
	if err != nil {
		t.Fatalf("Oku: %v", err)
	}
	if d["A"] != "1" || d["B"] != "2" || len(d) != 2 {
		t.Fatalf("d = %v", d)
	}
}

func TestOkuDosyaYoksaHataVerir(t *testing.T) {
	if _, err := Oku(filepath.Join(t.TempDir(), "yok.env")); err == nil {
		t.Fatal("olmayan dosyada hata bekleniyordu")
	}
}
```

- [ ] **Step 2: Çalıştır, düştüğünü gör**

Run: `go test ./internal/envdosya/ -count=1`
Expected: FAIL — `undefined: Oku`

- [ ] **Step 3: Uygula** — `internal/envdosya/envdosya.go`

```go
// Package envdosya, ANAHTAR=DEGER bicimli sir dosyalarini (openobserve.env,
// geoip.env) okur. Ikisi de .gitignore'da; Corefile git'te oldugu icin
// sirlar oraya yazilmaz.
package envdosya

import (
	"bufio"
	"os"
	"strings"
)

// Oku, dosyadaki ANAHTAR=DEGER satirlarini doner. Deger ILK '='den
// sonrasi (parolada '=' olabilir); anahtar ve deger bosluktan kirpilir.
// Bos satir, '#' ile baslayan satir ve '=' icermeyen satir atlanir; CRLF
// ve bastaki UTF-8 BOM tolere edilir (dosya elle duzenlenebilir).
func Oku(yol string) (map[string]string, error) {
	f, err := os.Open(yol)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	d := map[string]string{}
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
		d[strings.TrimSpace(anahtar)] = strings.TrimSpace(deger)
	}
	if err := tarayici.Err(); err != nil {
		return nil, err
	}
	return d, nil
}
```

`internal/arsiv/kimlik.go`'nun `KimlikOku` gövdesini şununla değiştir. Import'lar: `"fmt"` ve `"github.com/aydemirbrkay/coredns-lab/internal/envdosya"`. `bufio`, `os`, `strings` çıkar. Doc yorumundaki biçim açıklaması "Bicim kurallari envdosya.Oku'da." olur.

```go
func KimlikOku(yol string) (Kimlik, error) {
	d, err := envdosya.Oku(yol)
	if err != nil {
		return Kimlik{}, err
	}
	k := Kimlik{Kullanici: d["OPENOBSERVE_KULLANICI"], Parola: d["OPENOBSERVE_PAROLA"]}
	if k.Kullanici == "" || k.Parola == "" {
		return Kimlik{}, fmt.Errorf("%s: OPENOBSERVE_KULLANICI ve OPENOBSERVE_PAROLA dolu olmali", yol)
	}
	return k, nil
}
```

- [ ] **Step 4: İki paket de geçsin**

Run: `go test ./internal/envdosya/ ./internal/arsiv/ -count=1 -race`
Expected: ikisi de `ok` (arsiv'in 4 `KimlikOku` testi değişmeden geçer)

- [ ] **Step 5: Commit**

```bash
git add internal/envdosya/ internal/arsiv/kimlik.go
git commit -m "envdosya: ortak ANAHTAR=DEGER okuyucu; arsiv.KimlikOku onu kullanir"
```

---

### Task 5: `ulke` — koşullu güncelleme turu (saf mantık)

**Files:**
- Create: `ulke/dosya.go` (atomik yazım), `ulke/guncelle.go`, `ulke/guncelle_test.go`

**Interfaces:**
- Consumes: `geoflag.CountryResolver` (`Reload`, `Yuklu`, `Lookup`), `geoflag.Guncelleyici` (`SonDegisim`, `Indir`)
- Produces (paket içi): `type kaynak interface { SonDegisim(context.Context) (time.Time, bool, error); Indir(context.Context) ([]byte, error) }`, `func guncelleTur(ctx context.Context, k kaynak, cr *geoflag.CountryResolver, yol string) (guncellendi bool, err error)`, `func sonrakiAralik(ardisikHata int, aralik time.Duration) time.Duration`, `func mmdbYaz(yol string, veri []byte) error`

- [ ] **Step 1: Failing testleri yaz** — `ulke/guncelle_test.go`

```go
package ulke

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/internal/geoflag"
)

var t0 = time.Date(2026, 9, 29, 17, 1, 8, 0, time.UTC)

func fixture(t *testing.T) []byte {
	t.Helper()
	veri, err := os.ReadFile(filepath.Join("..", "internal", "geoflag", "testdata", "GeoIP2-Country-Test.mmdb"))
	if err != nil {
		t.Fatalf("fixture okunamadi: %v", err)
	}
	return veri
}

// mmdbKur, gecici dizine icerigi yazar ve dosya zamanini ayarlar.
func mmdbKur(t *testing.T, icerik []byte, zaman time.Time) string {
	t.Helper()
	yol := filepath.Join(t.TempDir(), "ulke.mmdb")
	if err := os.WriteFile(yol, icerik, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(yol, zaman, zaman); err != nil {
		t.Fatal(err)
	}
	return yol
}

func yukluCozumleyici(t *testing.T) *geoflag.CountryResolver {
	t.Helper()
	cr := &geoflag.CountryResolver{}
	if err := cr.Reload(fixture(t)); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	return cr
}

type sahteKaynak struct {
	uzak          time.Time
	biliniyor     bool
	denetimHatasi error
	veri          []byte
	indirmeHatasi error
	indirme       int
}

func (s *sahteKaynak) SonDegisim(context.Context) (time.Time, bool, error) {
	return s.uzak, s.biliniyor, s.denetimHatasi
}

func (s *sahteKaynak) Indir(context.Context) ([]byte, error) {
	s.indirme++
	return s.veri, s.indirmeHatasi
}

func TestGuncelleTurYerelGuncelseIndirmez(t *testing.T) {
	yol := mmdbKur(t, fixture(t), t0)
	k := &sahteKaynak{uzak: t0.Add(-time.Hour), biliniyor: true, veri: fixture(t)}
	guncellendi, err := guncelleTur(context.Background(), k, yukluCozumleyici(t), yol)
	if err != nil || guncellendi || k.indirme != 0 {
		t.Fatalf("guncellendi=%v err=%v indirme=%d, beklenen false/nil/0", guncellendi, err, k.indirme)
	}
}

func TestGuncelleTurUzakYeniyseIndirirYazarVeZamaniEsitler(t *testing.T) {
	yol := mmdbKur(t, []byte("eski"), t0.Add(-48*time.Hour))
	k := &sahteKaynak{uzak: t0, biliniyor: true, veri: fixture(t)}
	guncellendi, err := guncelleTur(context.Background(), k, yukluCozumleyici(t), yol)
	if err != nil || !guncellendi || k.indirme != 1 {
		t.Fatalf("guncellendi=%v err=%v indirme=%d", guncellendi, err, k.indirme)
	}
	disk, _ := os.ReadFile(yol)
	if !bytes.Equal(disk, fixture(t)) {
		t.Fatal("yeni veritabani diske yazilmadi")
	}
	bilgi, _ := os.Stat(yol)
	if !bilgi.ModTime().Equal(t0) {
		t.Fatalf("dosya zamani %v, beklenen uzak yayin zamani %v", bilgi.ModTime(), t0)
	}
}

func TestGuncelleTurDosyaYoksaIndirir(t *testing.T) {
	yol := filepath.Join(t.TempDir(), "ulke.mmdb")
	cr := &geoflag.CountryResolver{}
	k := &sahteKaynak{uzak: t0, biliniyor: true, veri: fixture(t)}
	if guncellendi, err := guncelleTur(context.Background(), k, cr, yol); err != nil || !guncellendi {
		t.Fatalf("guncellendi=%v err=%v", guncellendi, err)
	}
	if !cr.Yuklu() {
		t.Fatal("indirilen veritabani yuklenmeliydi")
	}
	if _, err := os.Stat(yol); err != nil {
		t.Fatalf("dosya yazilmadi: %v", err)
	}
}

func TestGuncelleTurZamanBilinmiyorsaIndirir(t *testing.T) {
	yol := mmdbKur(t, fixture(t), t0)
	k := &sahteKaynak{biliniyor: false, veri: fixture(t)}
	if _, err := guncelleTur(context.Background(), k, yukluCozumleyici(t), yol); err != nil || k.indirme != 1 {
		t.Fatalf("err=%v indirme=%d, beklenen nil/1", err, k.indirme)
	}
}

// Bozuk indirme calisan kurulumu BOZMAMALI: dosya ve bellekteki veritabani
// oldugu gibi kalir.
func TestGuncelleTurGecersizIcerikteEskiDosyaVeVeritabaniKorunur(t *testing.T) {
	yol := mmdbKur(t, fixture(t), t0.Add(-48*time.Hour))
	cr := yukluCozumleyici(t)
	k := &sahteKaynak{uzak: t0, biliniyor: true, veri: []byte("bozuk")}
	if guncellendi, err := guncelleTur(context.Background(), k, cr, yol); err == nil || guncellendi {
		t.Fatalf("guncellendi=%v err=%v, beklenen false ve hata", guncellendi, err)
	}
	if disk, _ := os.ReadFile(yol); !bytes.Equal(disk, fixture(t)) {
		t.Fatal("bozuk indirme diskteki dosyayi degistirdi")
	}
	if kod, ok := cr.Lookup(netip.MustParseAddr("81.2.69.142")); !ok || kod != "GB" {
		t.Fatalf("eski veritabani kaybedildi: (%q, %v)", kod, ok)
	}
}

// Review Focus: yerel dosya "guncel" gorunse de cozumleyici YUKLU DEGILSE
// (dosya bozuk) indirilmeli; aksi halde ozellik sonsuza dek kapali kalir.
func TestGuncelleTurYerelGuncelAmaYuklenmemisseIndirir(t *testing.T) {
	yol := mmdbKur(t, []byte("bozuk"), t0)
	cr := &geoflag.CountryResolver{}
	k := &sahteKaynak{uzak: t0.Add(-time.Hour), biliniyor: true, veri: fixture(t)}
	if _, err := guncelleTur(context.Background(), k, cr, yol); err != nil || k.indirme != 1 || !cr.Yuklu() {
		t.Fatalf("err=%v indirme=%d yuklu=%v", err, k.indirme, cr.Yuklu())
	}
}

func TestGuncelleTurDenetimHatasindaIndirmez(t *testing.T) {
	yol := mmdbKur(t, fixture(t), t0)
	k := &sahteKaynak{denetimHatasi: errors.New("ag yok"), veri: fixture(t)}
	if _, err := guncelleTur(context.Background(), k, yukluCozumleyici(t), yol); err == nil || k.indirme != 0 {
		t.Fatalf("err=%v indirme=%d, beklenen hata/0", err, k.indirme)
	}
}

func TestSonrakiAralik(t *testing.T) {
	aralik := 24 * time.Hour
	testler := []struct {
		hata     int
		beklenen time.Duration
	}{
		{0, aralik},
		{1, time.Minute},
		{2, 2 * time.Minute},
		{6, 32 * time.Minute},
		{7, time.Hour},
		{50, time.Hour},
	}
	for _, tc := range testler {
		if got := sonrakiAralik(tc.hata, aralik); got != tc.beklenen {
			t.Errorf("sonrakiAralik(%d) = %v, beklenen %v", tc.hata, got, tc.beklenen)
		}
	}
}
```

- [ ] **Step 2: Çalıştır, düştüğünü gör**

Run: `go test ./ulke/ -count=1`
Expected: FAIL — `undefined: guncelleTur`, `undefined: sonrakiAralik`

- [ ] **Step 3: Uygula** — `ulke/dosya.go` (git geçmişindeki `mmdbYaz`, birebir)

```go
package ulke

import (
	"fmt"
	"os"
	"path/filepath"
)

// mmdbYaz, veritabanini ATOMIK olarak diske yazar: benzersiz gecici
// dosya, kapat, yeniden adlandir. Yarim yazilmis bir dosya hedef adda hic
// gorunmez. (ca39f90 querylog/geoip.go'dan tasindi.)
func mmdbYaz(yol string, veri []byte) error {
	if err := os.MkdirAll(filepath.Dir(yol), 0o700); err != nil {
		return fmt.Errorf("ulke dizini olusturulamadi: %w", err)
	}

	// BENZERSIZ gecici ad: ust uste binen iki tur ayni gecici dosyaya
	// yazip birinin YARIM ciktisini hedefe tasiyamasin.
	f, err := os.CreateTemp(filepath.Dir(yol), filepath.Base(yol)+".*.yeni")
	if err != nil {
		return fmt.Errorf("ulke gecici dosyasi olusturulamadi: %w", err)
	}
	gecici := f.Name()

	// Basarili rename sonrasi bu Remove zararsiz (dosya artik o adda
	// degil); HER hata yolunda ~9 MB'lik yetim dosya birakmiyoruz.
	defer func() {
		_ = f.Close()
		_ = os.Remove(gecici)
	}()

	if _, err := f.Write(veri); err != nil {
		return fmt.Errorf("ulke gecici dosyasi yazilamadi: %w", err)
	}
	// Rename'den ONCE kapat: Windows acik bir dosyayi yeniden adlandirmaz.
	if err := f.Close(); err != nil {
		return fmt.Errorf("ulke gecici dosyasi kapatilamadi: %w", err)
	}
	if err := os.Rename(gecici, yol); err != nil {
		return fmt.Errorf("ulke dosyasi degistirilemedi: %w", err)
	}
	return nil
}
```

`ulke/guncelle.go`:

```go
package ulke

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/aydemirbrkay/coredns-lab/internal/geoflag"
)

const (
	ilkYenidenDeneme   = time.Minute
	azamiYenidenDeneme = time.Hour
)

// kaynak, guncelleme turunun MaxMind'den istedigi iki islem.
// *geoflag.Guncelleyici bunu karsilar; testte sahtesi kullanilir.
type kaynak interface {
	SonDegisim(ctx context.Context) (time.Time, bool, error)
	Indir(ctx context.Context) ([]byte, error)
}

var _ kaynak = (*geoflag.Guncelleyici)(nil)

// guncelleTur, spec GeoIP S2.2'deki gunluk turu yapar:
//
//  1. HEAD ile uzak yayin zamani alinir.
//  2. Cozumleyici YUKLU ve yerel dosya uzak zamandan yeni/esitse DUR.
//     Yuklu degilse (dosya yok ya da bozuk) zaman ne derse desin indirilir.
//  3. Indirilen icerik ONCE bellekte dogrulanir (Reload); gecersizse eski
//     veritabani ve dosya DOKUNULMADAN kalir.
//  4. Dosyaya atomik yazilir, zamani uzak yayin zamanina esitlenir --
//     boylece sonraki HEAD "degismedi" der.
func guncelleTur(ctx context.Context, k kaynak, cr *geoflag.CountryResolver, yol string) (guncellendi bool, err error) {
	uzak, biliniyor, err := k.SonDegisim(ctx)
	if err != nil {
		return false, err
	}
	if biliniyor && cr.Yuklu() {
		if bilgi, serr := os.Stat(yol); serr == nil && !uzak.After(bilgi.ModTime()) {
			return false, nil
		}
	}

	veri, err := k.Indir(ctx)
	if err != nil {
		return false, err
	}
	if err := cr.Reload(veri); err != nil {
		return false, fmt.Errorf("indirilen veritabani gecersiz: %w", err)
	}
	if err := mmdbYaz(yol, veri); err != nil {
		return true, fmt.Errorf("bellekte guncellendi ama diske yazilamadi (yeniden baslatmada eski surum yuklenir): %w", err)
	}
	if biliniyor {
		if err := os.Chtimes(yol, uzak, uzak); err != nil {
			return true, fmt.Errorf("dosya zamani ayarlanamadi (sonraki tur yeniden indirir): %w", err)
		}
	}
	return true, nil
}

// sonrakiAralik, bir sonraki tura kadar beklenecek sure: hata yoksa
// yapilandirilmis aralik; ardisik hatalarda 1 dk'dan baslayip ikiye
// katlanan, 1 sa'te tavanlanan geri cekilme.
func sonrakiAralik(ardisikHata int, aralik time.Duration) time.Duration {
	if ardisikHata == 0 {
		return aralik
	}
	bekleme := ilkYenidenDeneme << min(ardisikHata-1, 6)
	return min(bekleme, azamiYenidenDeneme)
}
```

- [ ] **Step 4: Geçtiğini gör**

Run: `go test ./ulke/ -count=1 -race -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: 8 test PASS

- [ ] **Step 5: Commit**

```bash
git add ulke/
git commit -m "ulke: kosullu guncelleme turu -- HEAD/Last-Modified, dogrula-sonra-yaz, geri cekilme (spec GeoIP S2.2)"
```

---

### Task 6: `ulke` eklentisi — Corefile, yükleme, döngü, kayıt

**Files:**
- Create: `ulke/setup.go`, `ulke/setup_test.go`
- Modify: `main.go` (import + `ourPlugins`)

**Interfaces:**
- Consumes: Task 5 `guncelleTur`, `sonrakiAralik`, `kaynak`. Task 4 `envdosya.Oku`. Task 1 `geoflag.Varsayilan()`.
- Produces: Corefile direktifi `ulke { dosya <yol>; guncelle <sure> }`. Paket içi: `type ayarlar struct { dosya string; guncelle time.Duration }`, `func parse(c *caddy.Controller) (ayarlar, error)`, `func guncelleyiciKur(dizin string) *geoflag.Guncelleyici`

- [ ] **Step 1: Failing testleri yaz** — `ulke/setup_test.go`

```go
package ulke

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/coredns/caddy"

	"github.com/aydemirbrkay/coredns-lab/internal/geoflag"
)

func TestParseVarsayilanlar(t *testing.T) {
	a, err := parse(caddy.NewTestController("dns", "ulke {\n dosya a.mmdb\n}"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if a.dosya != "a.mmdb" || a.guncelle != 24*time.Hour {
		t.Fatalf("ayarlar = %+v", a)
	}
}

func TestParseGuncelleSifirKapatir(t *testing.T) {
	a, err := parse(caddy.NewTestController("dns", "ulke {\n dosya a.mmdb\n guncelle 0\n}"))
	if err != nil || a.guncelle != 0 {
		t.Fatalf("ayarlar=%+v err=%v", a, err)
	}
}

func TestParseHatalar(t *testing.T) {
	for _, girdi := range []string{
		"ulke",
		"ulke fazla",
		"ulke {\n dosya\n}",
		"ulke {\n dosya a b\n}",
		"ulke {\n dosya a\n guncelle abc\n}",
		"ulke {\n dosya a\n guncelle -1h\n}",
		"ulke {\n dosya a\n bilinmeyen x\n}",
	} {
		if _, err := parse(caddy.NewTestController("dns", girdi)); err == nil {
			t.Errorf("%q icin hata bekleniyordu", girdi)
		}
	}
}

// Review Focus: geoip.env yok ama mmdb var -> guncelleyici kapali, ulke
// ozellikleri dosyadan CALISIR. Corefile adi testte "Testfile", dizini
// calisma dizini.
func TestSetupDosyayiYuklerKimlikYokken(t *testing.T) {
	veri := fixture(t) // Chdir'den ONCE: fixture yolu paket dizinine gore goreli
	dizin := t.TempDir()
	t.Chdir(dizin)
	if err := os.WriteFile(filepath.Join(dizin, "ulke.mmdb"), veri, 0o600); err != nil {
		t.Fatal(err)
	}
	geoflag.Varsayilan().Close()
	t.Cleanup(func() { geoflag.Varsayilan().Close() })

	if err := setup(caddy.NewTestController("dns", "ulke {\n dosya ulke.mmdb\n}")); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if kod, ok := geoflag.Varsayilan().Lookup(netip.MustParseAddr("81.2.69.142")); !ok || kod != "GB" {
		t.Fatalf("Lookup = (%q, %v), beklenen GB", kod, ok)
	}
}

// Dosya da kimlik de yok: CoreDNS ACILMALI, ozellik kapali kalir.
func TestSetupDosyaVeKimlikYokkenAcilisDurmaz(t *testing.T) {
	t.Chdir(t.TempDir())
	geoflag.Varsayilan().Close()
	if err := setup(caddy.NewTestController("dns", "ulke {\n dosya yok.mmdb\n}")); err != nil {
		t.Fatalf("setup hata vermemeli: %v", err)
	}
	if geoflag.Varsayilan().Yuklu() {
		t.Fatal("dosya yokken cozumleyici yuklenmemeli")
	}
}

func TestGuncelleyiciKurKimlikOkur(t *testing.T) {
	dizin := t.TempDir()
	if g := guncelleyiciKur(dizin); g != nil {
		t.Fatal("geoip.env yokken nil bekleniyordu")
	}
	env := filepath.Join(dizin, "geoip.env")
	if err := os.WriteFile(env, []byte("MAXMIND_HESAP_ID=12\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if g := guncelleyiciKur(dizin); g != nil {
		t.Fatal("anahtar eksikken nil bekleniyordu")
	}
	if err := os.WriteFile(env, []byte("MAXMIND_HESAP_ID=12\nMAXMIND_ANAHTAR=abc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	g := guncelleyiciKur(dizin)
	if g == nil || g.HesapID != "12" || g.Anahtar != "abc" {
		t.Fatalf("guncelleyici = %+v", g)
	}
}
```

- [ ] **Step 2: Çalıştır, düştüğünü gör**

Run: `go test ./ulke/ -count=1`
Expected: FAIL — `undefined: parse`, `undefined: setup`, `undefined: guncelleyiciKur`

- [ ] **Step 3: Uygula** — `ulke/setup.go`

```go
// Package ulke, GeoLite2 ulke veritabanini yukler ve gunluk gunceller.
// ServeDNS'i YOKTUR (webpanel gibi): tek isi surec genelindeki
// geoflag.Varsayilan() cozumleyicisini doldurmak. sorgukaydi ve kural onu
// okur (spec GeoIP S2.2).
package ulke

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/coredns/caddy"
	"github.com/coredns/coredns/plugin"
	clog "github.com/coredns/coredns/plugin/pkg/log"

	"github.com/aydemirbrkay/coredns-lab/internal/envdosya"
	"github.com/aydemirbrkay/coredns-lab/internal/geoflag"
)

func init() { plugin.Register("ulke", setup) }

var log = clog.NewWithPlugin("ulke")

const (
	varsayilanGuncelleme = 24 * time.Hour
	kimlikDosyasi        = "geoip.env"
)

// donguBasladi: "ulke" birden fazla sunucu blogunda yazilsa da guncelleme
// dongusu surec basina TEK kez baslar (cozumleyici zaten tekil).
var donguBasladi atomic.Bool

// ayarlar, Corefile'daki "ulke" blogu.
type ayarlar struct {
	dosya    string
	guncelle time.Duration
}

// parse, blogu okur:
//
//	ulke {
//	    dosya GeoLite2-Country.mmdb
//	    guncelle 24h
//	}
//
// "dosya" zorunlu; "guncelle" verilmezse 24h, 0 otomatik guncellemeyi kapatir.
func parse(c *caddy.Controller) (ayarlar, error) {
	a := ayarlar{guncelle: varsayilanGuncelleme}
	for c.Next() {
		if len(c.RemainingArgs()) > 0 {
			return ayarlar{}, c.ArgErr()
		}
		for c.NextBlock() {
			switch c.Val() {
			case "dosya":
				args := c.RemainingArgs()
				if len(args) != 1 {
					return ayarlar{}, c.ArgErr()
				}
				a.dosya = args[0]
			case "guncelle":
				args := c.RemainingArgs()
				if len(args) != 1 {
					return ayarlar{}, c.ArgErr()
				}
				d, err := time.ParseDuration(args[0])
				if err != nil {
					return ayarlar{}, c.Errf("ulke guncelle suresi cozulemedi %q: %v", args[0], err)
				}
				if d < 0 {
					return ayarlar{}, c.Errf("ulke guncelle suresi negatif olamaz: %q", args[0])
				}
				a.guncelle = d
			default:
				return ayarlar{}, c.Errf("bilinmeyen ulke ayari %q", c.Val())
			}
		}
	}
	if a.dosya == "" {
		return ayarlar{}, c.Err("ulke blogunda 'dosya' ayari zorunlu")
	}
	return a, nil
}

func setup(c *caddy.Controller) error {
	a, err := parse(c)
	if err != nil {
		return plugin.Error("ulke", err)
	}

	// Goreli yollar Corefile'in dizinine gore (openobserve.env ile ayni).
	dizin := filepath.Dir(c.File())
	yol := a.dosya
	if !filepath.IsAbs(yol) {
		yol = filepath.Join(dizin, yol)
	}

	cr := geoflag.Varsayilan()
	if veri, err := os.ReadFile(yol); err != nil {
		log.Warningf("ulke veritabani okunamadi (%v); indirilene kadar ulke kosullari eslesmez", err)
	} else if err := cr.Reload(veri); err != nil {
		log.Errorf("ulke veritabani bozuk (%s): %v", yol, err)
	} else {
		log.Infof("ulke veritabani yuklendi: %s", yol)
	}

	g := guncelleyiciKur(dizin)
	if g == nil || a.guncelle == 0 {
		if !cr.Yuklu() {
			log.Errorf("ulke ozelligi KAPALI: veritabani yok ve otomatik guncelleme calismiyor")
		}
		return nil
	}
	if donguBasladi.CompareAndSwap(false, true) {
		go dongu(g, cr, yol, a.guncelle)
	}
	return nil
}

// guncelleyiciKur, geoip.env'den MaxMind kimligini okur. Dosya ya da
// anahtar yoksa nil: otomatik guncelleme kapali, mevcut dosya kullanilir.
func guncelleyiciKur(dizin string) *geoflag.Guncelleyici {
	yol := filepath.Join(dizin, kimlikDosyasi)
	d, err := envdosya.Oku(yol)
	if err != nil {
		log.Warningf("maxmind kimligi okunamadi (%v); ulke veritabani OTOMATIK GUNCELLENMEYECEK", err)
		return nil
	}
	g := &geoflag.Guncelleyici{HesapID: d["MAXMIND_HESAP_ID"], Anahtar: d["MAXMIND_ANAHTAR"]}
	if g.HesapID == "" || g.Anahtar == "" {
		log.Warningf("%s: MAXMIND_HESAP_ID/MAXMIND_ANAHTAR eksik; ulke veritabani OTOMATIK GUNCELLENMEYECEK", yol)
		return nil
	}
	return g
}

// dongu, ilk turu HEMEN (yerel dosya bayat olabilir), sonra her aralikta
// bir calistirir; hatada geri cekilir (spec GeoIP S2.2 madde 5-6).
func dongu(k kaynak, cr *geoflag.CountryResolver, yol string, aralik time.Duration) {
	hata := 0
	for bekleme := time.Duration(0); ; bekleme = sonrakiAralik(hata, aralik) {
		time.Sleep(bekleme)
		if turCalistir(k, cr, yol) {
			hata = 0
		} else {
			hata++
		}
	}
}

// turCalistir, bir turu panik korumasiyla calistirir ve sonucu loglar.
// Bir arka plan isinin paniği CoreDNS surecini dusurmemeli.
func turCalistir(k kaynak, cr *geoflag.CountryResolver, yol string) (basarili bool) {
	defer func() {
		if r := recover(); r != nil {
			log.Errorf("ulke guncelleme turu panikledi: %v", r)
			basarili = false
		}
	}()
	guncellendi, err := guncelleTur(context.Background(), k, cr, yol)
	if err != nil {
		log.Warningf("ulke veritabani guncellenemedi, mevcut kullaniliyor: %v", err)
		return false
	}
	if guncellendi {
		log.Infof("ulke veritabani guncellendi: %s", yol)
	}
	return true
}
```

`main.go`'ya import ekle: `_ "github.com/aydemirbrkay/coredns-lab/ulke"`. `ourPlugins`'i şöyle değiştir, üstündeki yoruma bir satır eklenerek:

```go
//   4. ulke'nin ServeDNS'i yok; listede yalnizca Corefile direktifi olarak
//      taninsin diye var, zincirdeki yeri etkisiz.
var ourPlugins = map[string][]string{
	"cache": {"ulke", "sorgukaydi", "kural", "webpanel"},
}
```

- [ ] **Step 4: Geçtiğini gör + derleme**

Run: `gofmt -l ulke/ && go vet ./ulke/ . && go test ./ulke/ -count=1 -race -v 2>&1 | grep -E '^(--- |ok|FAIL)' && go build ./...`
Expected: 14 test PASS (Task 5'in 8'i + 6), `go build` hatasız

- [ ] **Step 5: Commit**

```bash
git add ulke/ main.go
git commit -m "ulke: eklenti -- Corefile ayari, mmdb yukleme, gunluk kosullu guncelleme dongusu (spec GeoIP S2.2)"
```

---

### Task 7: Ülke yaprakları — semantik, doğrulama, NOT yasağı

**Files:**
- Modify: `internal/sorgubaglam/context.go` (üç alan)
- Modify: `kural/dugum.go` (`Bagla`, `yapragiDegerlendir`, yeni `CevapGerektirir`, `ulkeNotKontrol`, `ulkeKoduMu`)
- Modify: `kural/dogrula.go` (`ayristirVeDogrula`'da NOT kontrolü)
- Test: `kural/ulke_test.go`

**Interfaces:**
- Consumes: `qcTam(domain, ip, kategori, platform string) *sorgubaglam.QueryContext` (`kural/dugum_test.go`), `sahteDepo` (`kural/dogrula_test.go`)
- Produces: `QueryContext.IstemciUlke string`, `QueryContext.CevapUlkeleri []string`, `QueryContext.CevapCozuldu bool`. `func (d *Dugum) CevapGerektirir() bool`

- [ ] **Step 1: Failing testleri yaz** — `kural/ulke_test.go`

```go
package kural

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func ulkeYapragi(t *testing.T, alan, op, deger string) *Dugum {
	t.Helper()
	var d Dugum
	ham := fmt.Sprintf(`{"field":%q,"operator":%q,"value":%q}`, alan, op, deger)
	if err := json.Unmarshal([]byte(ham), &d); err != nil {
		t.Fatal(err)
	}
	if err := d.Bagla(); err != nil {
		t.Fatalf("Bagla: %v", err)
	}
	return &d
}

func TestIstemciUlkeYapragi(t *testing.T) {
	testler := []struct {
		ad, op, deger, istemci string
		beklenen               bool
	}{
		{"esit eslesir", "=", "GB", "gb", true},
		{"esit eslesmez", "=", "DE", "gb", false},
		{"esit degil eslesir", "!=", "DE", "gb", true},
		{"esit degil eslesmez", "!=", "GB", "gb", false},
		{"bilinmeyende esit yanlis", "=", "GB", "", false},
		{"bilinmeyende esit degil de yanlis", "!=", "GB", "", false},
	}
	for _, tc := range testler {
		t.Run(tc.ad, func(t *testing.T) {
			q := qcTam("ornek.com", "10.0.0.1", "", "")
			q.IstemciUlke = tc.istemci
			if got := ulkeYapragi(t, "istemci_ulke", tc.op, tc.deger).Degerlendir(q); got != tc.beklenen {
				t.Fatalf("Degerlendir = %v, beklenen %v", got, tc.beklenen)
			}
		})
	}
}

// K3: herhangi bir IP X'teyse "= X"; "!= X" bilinen ulkelerin hicbiri X
// degilse. K4: bilinmeyende iki operator de yanlis.
func TestCevapUlkeYapragiHerhangiBiri(t *testing.T) {
	testler := []struct {
		ad, op, deger string
		cevap         []string
		beklenen      bool
	}{
		{"herhangi biri esit", "=", "US", []string{"de", "us"}, true},
		{"hicbiri esit degil", "=", "FR", []string{"de", "us"}, false},
		{"esit degil eslesir", "!=", "FR", []string{"de", "us"}, true},
		{"biri esitse esit degil yanlis", "!=", "US", []string{"de", "us"}, false},
		{"bilinmeyende esit yanlis", "=", "US", nil, false},
		{"bilinmeyende esit degil de yanlis", "!=", "US", nil, false},
	}
	for _, tc := range testler {
		t.Run(tc.ad, func(t *testing.T) {
			q := qcTam("ornek.com", "10.0.0.1", "", "")
			q.CevapUlkeleri = tc.cevap
			if got := ulkeYapragi(t, "cevap_ulke", tc.op, tc.deger).Degerlendir(q); got != tc.beklenen {
				t.Fatalf("Degerlendir = %v, beklenen %v", got, tc.beklenen)
			}
		})
	}
}

func TestBaglaGecersizUlkeKodunuReddeder(t *testing.T) {
	for _, deger := range []string{"DEU", "D1", ""} {
		var d Dugum
		ham := fmt.Sprintf(`{"field":"cevap_ulke","operator":"=","value":%q}`, deger)
		if err := json.Unmarshal([]byte(ham), &d); err != nil {
			t.Fatal(err)
		}
		if err := d.Bagla(); err == nil {
			t.Errorf("%q icin Bagla hata vermeliydi", deger)
		}
	}
}

func profilHam(kosul string) []byte {
	return []byte(`{"ad":"varsayilan","yonlendirmeler":[],"kurallar":[{"id":1,"ad":"k","aksiyon":"block","block_bicimi":"ZERO_IP","kosul":` + kosul + `}]}`)
}

// Spec S5 not 3: "degil(cevap_ulke = TR)" GeoIP kapaliyken HERKESI
// engellerdi -- ulke yapragi hicbir NOT altinda olamaz.
func TestAyristirUlkeYapragiNotAltindaReddedilir(t *testing.T) {
	for _, kosul := range []string{
		`{"combinator":"and","not":true,"rules":[{"field":"cevap_ulke","operator":"=","value":"TR"}]}`,
		`{"combinator":"and","not":true,"rules":[{"combinator":"or","rules":[{"field":"istemci_ulke","operator":"=","value":"TR"}]}]}`,
		`{"combinator":"and","rules":[{"field":"cevap_ulke","operator":"=","value":"TR","not":true}]}`,
	} {
		if _, err := ayristirVeDogrula(profilHam(kosul)); err == nil || !strings.Contains(err.Error(), "degil") {
			t.Errorf("NOT altindaki ulke yapragi reddedilmeliydi (err=%v): %s", err, kosul)
		}
	}
}

func TestAyristirNotOlmayanUlkeKuraliKabulEdilir(t *testing.T) {
	kosul := `{"combinator":"and","rules":[` +
		`{"field":"cevap_ulke","operator":"!=","value":"TR"},` +
		`{"combinator":"or","not":true,"rules":[{"field":"domain","operator":"=","value":"a.com"}]}]}`
	if _, err := ayristirVeDogrula(profilHam(kosul)); err != nil {
		t.Fatalf("NOT'suz ulke kurali kabul edilmeliydi: %v", err)
	}
}

func TestCevapGerektirir(t *testing.T) {
	var derin, yalnizIstemci Dugum
	json.Unmarshal([]byte(`{"combinator":"and","rules":[{"field":"domain","operator":"=","value":"a.com"},`+
		`{"combinator":"or","rules":[{"field":"cevap_ulke","operator":"=","value":"DE"}]}]}`), &derin)
	json.Unmarshal([]byte(`{"combinator":"and","rules":[{"field":"istemci_ulke","operator":"=","value":"DE"}]}`), &yalnizIstemci)
	if !derin.CevapGerektirir() {
		t.Error("derindeki cevap_ulke yapragi gorulmeliydi")
	}
	if yalnizIstemci.CevapGerektirir() {
		t.Error("istemci_ulke yaniti gerektirmez")
	}
}

// Review Focus: kaydedilen deger Redis'e kucuk harfle yazilir ("de") ve
// yeniden yuklemede ayni kural calisir.
func TestUlkeKuraliKaydetYukleGidisDonus(t *testing.T) {
	depo := &sahteDepo{}
	kosul := `{"combinator":"and","rules":[{"field":"cevap_ulke","operator":"=","value":"DE"}]}`
	if err := ProfilKaydet(context.Background(), depo, profilHam(kosul)); err != nil {
		t.Fatalf("ProfilKaydet: %v", err)
	}
	if !strings.Contains(string(depo.sonYazilan), `"field":"cevap_ulke","operator":"=","value":"de"`) {
		t.Fatalf("Redis'e beklenen bicim yazilmadi: %s", depo.sonYazilan)
	}
	Takas(nil)
	t.Cleanup(func() { Takas(nil) })
	if err := YuklePolitika(context.Background(), &sahteDepo{govde: depo.sonYazilan, varMi: true}); err != nil {
		t.Fatalf("YuklePolitika: %v", err)
	}
	q := qcTam("ornek.com", "10.0.0.1", "", "")
	q.CevapUlkeleri = []string{"de"}
	if !Aktif().Kurallar[0].Kosul.Degerlendir(q) {
		t.Fatal("yeniden yuklenen ulke kurali eslesmeliydi")
	}
}
```

- [ ] **Step 2: Çalıştır, düştüğünü gör**

Run: `go test ./kural/ -count=1`
Expected: FAIL — `q.IstemciUlke undefined`, `derin.CevapGerektirir undefined`

- [ ] **Step 3: Uygula**

`internal/sorgubaglam/context.go`: `QueryContext`'in son alanından sonra ekle.

```go
	// IstemciUlke, istemci IP'sinin ulke kodu (KUCUK harf). sorgukaydi
	// NextOrFailure'dan ONCE doldurur; LAN IP'lerinde bos (spec GeoIP S2.4).
	IstemciUlke string

	// CevapUlkeleri, yanittaki IP'lerin ulkeleri (kucuk harf, tekil,
	// sirali). YALNIZCA kural tembel cozumleme yaptiysa dolar.
	CevapUlkeleri []string

	// CevapCozuldu, kural'in tembel cozumleme YAPTIGINI soyler; sorgukaydi
	// bu durumda CevapUlkeleri'ni kayda yazar (engellenen sorguda istemciye
	// giden 0.0.0.0 degil, engeli tetikleyen GERCEK ulke kaydedilsin).
	CevapCozuldu bool
```

`kural/dugum.go` — `Bagla`'daki `switch d.Alan`'a `default`'tan ÖNCE ekle:

```go
	case "istemci_ulke", "cevap_ulke":
		if !ulkeKoduMu(d.Deger) {
			return fmt.Errorf("%s: gecersiz ulke kodu %q (iki harfli ISO kodu olmali, orn. DE)", d.Alan, d.Deger)
		}
		if d.Operator != "=" && d.Operator != "!=" {
			log.Warningf("bilinmeyen %s operatoru: %q", d.Alan, d.Operator)
		}
```

`yapragiDegerlendir`'deki `switch d.Alan`'a `case "istemci_ip":`'den SONRA ekle (import'a `"slices"`):

```go
	// K4 (spec GeoIP): ulke BILINMIYORSA iki operator de YANLIS -- "!= TR"
	// GeoIP kapaliyken ya da IP'siz yanitta herkesle eslesmesin.
	case "istemci_ulke":
		if qc.IstemciUlke == "" {
			return false
		}
		switch d.Operator {
		case "=":
			return qc.IstemciUlke == d.Deger
		case "!=":
			return qc.IstemciUlke != d.Deger
		}

	// K3: "=" yanittaki IP'lerden HERHANGI BIRI X'teyse; "!=" bilinen
	// ulkelerin HICBIRI X degilse.
	case "cevap_ulke":
		if len(qc.CevapUlkeleri) == 0 {
			return false
		}
		herhangi := slices.Contains(qc.CevapUlkeleri, d.Deger)
		switch d.Operator {
		case "=":
			return herhangi
		case "!=":
			return !herhangi
		}
```

`kural/dugum.go`'nun sonuna ekle:

```go
// ulkeKoduMu, degerin iki kucuk harfli ISO kodu olup olmadigini soyler
// (UnmarshalJSON degeri zaten kucultmus olur).
func ulkeKoduMu(s string) bool {
	return len(s) == 2 && s[0] >= 'a' && s[0] <= 'z' && s[1] >= 'a' && s[1] <= 'z'
}

// CevapGerektirir, agacta cevap_ulke yapragi olup olmadigini soyler --
// varsa kural.Handler bu kurali degerlendirmeden ONCE yaniti cozer
// (spec GeoIP S2.5).
func (d *Dugum) CevapGerektirir() bool {
	if d.YaprakMi {
		return d.Alan == "cevap_ulke"
	}
	for i := range d.Cocuklar {
		if d.Cocuklar[i].CevapGerektirir() {
			return true
		}
	}
	return false
}

// ulkeNotKontrol, hicbir ulke yapraginin bir NOT altinda (kendisinde ya da
// bir atasinda) olmadigini dogrular. Bilinmeyen ulkede yaprak false,
// dis NOT onu true yapar ve "degil(cevap_ulke = TR) -> engelle" GeoIP
// kapaliyken HERKESI engellerdi (spec GeoIP S5 not 3).
func (d *Dugum) ulkeNotKontrol(atadaNot bool) error {
	not := atadaNot || d.Not
	if d.YaprakMi {
		if not && (d.Alan == "istemci_ulke" || d.Alan == "cevap_ulke") {
			return fmt.Errorf("ulke kosullari 'degil' altinda kullanilamaz; '!=' (esit degil) operatorunu kullanin")
		}
		return nil
	}
	for i := range d.Cocuklar {
		if err := d.Cocuklar[i].ulkeNotKontrol(not); err != nil {
			return err
		}
	}
	return nil
}
```

`kural/dogrula.go` — `ayristirVeDogrula`'daki `k.Kosul.Bagla()` bloğunun HEMEN ALTINA:

```go
		if err := k.Kosul.ulkeNotKontrol(false); err != nil {
			return nil, fmt.Errorf("kural %q kosulu: %w", k.Ad, err)
		}
```

- [ ] **Step 4: Geçtiğini gör**

Run: `go vet ./kural/ ./internal/sorgubaglam/ && go test ./kural/ ./internal/sorgubaglam/ -count=1 -race`
Expected: iki paket `ok`

- [ ] **Step 5: Commit**

```bash
git add internal/sorgubaglam/context.go kural/
git commit -m "kural: istemci_ulke/cevap_ulke yapraklari, ulke kodu dogrulamasi, NOT altinda ulke yasagi (spec GeoIP S2.3)"
```

---

### Task 8: Tembel çözümleme — `kural.Handler`

**Files:**
- Modify: `kural/model.go` (`Kural.cevapGerekli`), `kural/dogrula.go` (hesapla), `kural/kural.go` (`ServeDNS`)
- Test: `kural/tembel_test.go`

**Interfaces:**
- Consumes: `(*Dugum).CevapGerektirir()` (Task 7), `geoflag.Varsayilan().MesajUlkeleri(*dns.Msg)` (Task 2), `nonwriter.New(dns.ResponseWriter) *nonwriter.Writer` (CoreDNS)
- Produces: `Kural.cevapGerekli bool` (paket içi), tembel `ServeDNS`

- [ ] **Step 1: Failing testleri yaz** — `kural/tembel_test.go`

```go
package kural

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/coredns/coredns/plugin/pkg/dnstest"
	"github.com/coredns/coredns/plugin/test"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/internal/geoflag"
	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/internal/sorgubaglam"
)

// Fixture: 81.2.69.142 -> GB, 89.160.20.112 -> SE.
func geoFixtureYukle(t *testing.T) {
	t.Helper()
	veri, err := os.ReadFile(filepath.Join("..", "internal", "geoflag", "testdata", "GeoIP2-Country-Test.mmdb"))
	if err != nil {
		t.Fatal(err)
	}
	if err := geoflag.Varsayilan().Reload(veri); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { geoflag.Varsayilan().Close() })
}

// sayanNext, zincirin asagisini (cache -> forward) taklit eder.
//
// Yakalanip yakalanmadigi DAVRANISLA olculur: yazdigi an yanit istemciye
// (istemci kaydedicisine) ulasti mi? Yazici turune bakilamaz --
// plugin.NextOrFailure her hopta yaziciyi kendi pluginWriter'iyla sarar.
type sayanNext struct {
	cagri         int
	ip            string // "" ise HICBIR SEY yazmaz
	rcode         int    // yazilan mesajin rcode'u
	donus         int
	hata          error
	istemci       *dnstest.Recorder
	dogrudanYazdi bool
}

func (s *sayanNext) Name() string { return "sayan" }

func (s *sayanNext) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	s.cagri++
	if s.ip != "" {
		m := new(dns.Msg)
		m.SetRcode(r, s.rcode)
		rr, _ := dns.NewRR(r.Question[0].Name + " 60 IN A " + s.ip)
		m.Answer = []dns.RR{rr}
		w.WriteMsg(m)
		s.dogrudanYazdi = s.istemci != nil && s.istemci.Msg != nil
	}
	return s.donus, s.hata
}

func tembelProfil(t *testing.T, kurallar string) {
	t.Helper()
	pol, err := ayristirVeDogrula([]byte(`{"ad":"varsayilan","yonlendirmeler":[],"kurallar":` + kurallar + `}`))
	if err != nil {
		t.Fatalf("profil: %v", err)
	}
	Takas(pol)
	t.Cleanup(func() { Takas(nil) })
}

type tembelSonuc struct {
	rec   *dnstest.Recorder
	rcode int
	err   error
	karar *karar.Karar
	qc    *sorgubaglam.QueryContext
}

func tembelSorgu(next *sayanNext, istemciUlke string) tembelSonuc {
	r := new(dns.Msg)
	r.SetQuestion("site.ornek.", dns.TypeA)
	qc := sorgubaglam.YeniQueryContext("site.ornek.", net.ParseIP("10.0.0.5"), "", "")
	qc.IstemciUlke = istemciUlke
	kd := &karar.Karar{}
	ctx := karar.Ekle(sorgubaglam.Ekle(context.Background(), &qc), kd)
	rec := dnstest.NewRecorder(&test.ResponseWriter{})
	next.istemci = rec
	rcode, err := Handler{Next: next}.ServeDNS(ctx, rec, r)
	return tembelSonuc{rec: rec, rcode: rcode, err: err, karar: kd, qc: &qc}
}

func ilkA(t *testing.T, m *dns.Msg) string {
	t.Helper()
	if m == nil || len(m.Answer) == 0 {
		t.Fatal("yanit yok")
	}
	a, ok := m.Answer[0].(*dns.A)
	if !ok {
		t.Fatalf("ilk kayit A degil: %v", m.Answer[0])
	}
	return a.A.String()
}

const (
	engelleGB = `{"id":1,"ad":"gb","aksiyon":"block","block_bicimi":"ZERO_IP","kosul":{"combinator":"and","rules":[{"field":"cevap_ulke","operator":"=","value":"GB"}]}}`
	engelleSE = `{"id":2,"ad":"se","aksiyon":"block","block_bicimi":"ZERO_IP","kosul":{"combinator":"and","rules":[{"field":"cevap_ulke","operator":"=","value":"SE"}]}}`
)

// Ulke kurali olmayan profilde hicbir sey degismez: yakalama yok, zincir
// bir kez ve GERCEK yaziciyla cagrilir.
func TestTembelUlkeKuraliYokkenNextYakalamasizBirKezCagrilir(t *testing.T) {
	geoFixtureYukle(t)
	tembelProfil(t, `[{"id":1,"ad":"d","aksiyon":"block","block_bicimi":"ZERO_IP","kosul":{"combinator":"and","rules":[{"field":"domain","operator":"=","value":"baska.com"}]}}]`)
	next := &sayanNext{ip: "81.2.69.142"}
	s := tembelSorgu(next, "")
	if next.cagri != 1 {
		t.Fatalf("next %d kez cagrildi", next.cagri)
	}
	if !next.dogrudanYazdi {
		t.Fatal("ulke kurali yokken yanit dogrudan istemciye gitmeli, yakalanmamali")
	}
	if ip := ilkA(t, s.rec.Msg); ip != "81.2.69.142" {
		t.Fatalf("yanit = %s", ip)
	}
}

func TestTembelCevapUlkeEslesinceEngellerYakalananiAtar(t *testing.T) {
	geoFixtureYukle(t)
	tembelProfil(t, `[`+engelleGB+`]`)
	next := &sayanNext{ip: "81.2.69.142"}
	s := tembelSorgu(next, "")
	if next.cagri != 1 {
		t.Fatalf("next %d kez cagrildi", next.cagri)
	}
	if next.dogrudanYazdi {
		t.Fatal("cevap_ulke kurali icin yanit YAKALANMALIYDI (istemciye dogrudan gitti)")
	}
	if ip := ilkA(t, s.rec.Msg); ip != "0.0.0.0" {
		t.Fatalf("engellenen yanit %s, beklenen 0.0.0.0", ip)
	}
	if s.rcode != dns.RcodeSuccess || s.karar.Aksiyon != karar.Block {
		t.Fatalf("rcode=%d karar=%q", s.rcode, s.karar.Aksiyon)
	}
	if !s.qc.CevapCozuldu || !slices.Equal(s.qc.CevapUlkeleri, []string{"gb"}) {
		t.Fatalf("qc cevap = %v/%v", s.qc.CevapCozuldu, s.qc.CevapUlkeleri)
	}
}

// Upstream'e EN FAZLA BIR KEZ: ikinci ulke kurali ayni yakalanan yanitla
// degerlendirilir.
func TestTembelIkinciUlkeKuraliAyniYanitlaDegerlendirilir(t *testing.T) {
	geoFixtureYukle(t)
	tembelProfil(t, `[`+engelleSE+`,`+engelleGB+`]`)
	next := &sayanNext{ip: "81.2.69.142"}
	s := tembelSorgu(next, "")
	if next.cagri != 1 {
		t.Fatalf("next %d kez cagrildi, beklenen 1", next.cagri)
	}
	if ip := ilkA(t, s.rec.Msg); ip != "0.0.0.0" {
		t.Fatalf("ikinci kural engellemeliydi, yanit %s", ip)
	}
}

func TestTembelEslesmeYoksaYakalananYazilir(t *testing.T) {
	geoFixtureYukle(t)
	tembelProfil(t, `[`+engelleSE+`]`)
	next := &sayanNext{ip: "81.2.69.142"}
	s := tembelSorgu(next, "")
	if ip := ilkA(t, s.rec.Msg); ip != "81.2.69.142" {
		t.Fatalf("yakalanan yanit yazilmali, %s", ip)
	}
	if s.rcode != dns.RcodeSuccess || s.err != nil {
		t.Fatalf("rcode=%d err=%v", s.rcode, s.err)
	}
}

func TestTembelIzinVerKuraliYakalananiYazar(t *testing.T) {
	geoFixtureYukle(t)
	tembelProfil(t, `[{"id":1,"ad":"izin","aksiyon":"allow","kosul":{"combinator":"and","rules":[{"field":"cevap_ulke","operator":"=","value":"GB"}]}},`+
		`{"id":2,"ad":"hepsi","aksiyon":"block","block_bicimi":"ZERO_IP","kosul":{"combinator":"and","rules":[{"field":"domain","operator":"=","value":"site.ornek"}]}}]`)
	next := &sayanNext{ip: "81.2.69.142"}
	s := tembelSorgu(next, "")
	if next.cagri != 1 {
		t.Fatalf("next %d kez cagrildi", next.cagri)
	}
	if ip := ilkA(t, s.rec.Msg); ip != "81.2.69.142" {
		t.Fatalf("izin verilen yanit %s", ip)
	}
	if s.karar.Aksiyon != karar.Allow {
		t.Fatalf("karar = %q", s.karar.Aksiyon)
	}
}

// Zincir YAZMADAN hata donerse (ust akis coktu) kod aynen doner, sunucu
// SERVFAIL'i kendisi yazar.
func TestTembelZincirYazmadanHataDonerseKodAynenDoner(t *testing.T) {
	geoFixtureYukle(t)
	tembelProfil(t, `[`+engelleGB+`]`)
	hata := errors.New("upstream yok")
	next := &sayanNext{donus: dns.RcodeServerFailure, hata: hata}
	s := tembelSorgu(next, "")
	if s.rcode != dns.RcodeServerFailure || !errors.Is(s.err, hata) {
		t.Fatalf("rcode=%d err=%v", s.rcode, s.err)
	}
	if s.rec.Msg != nil {
		t.Fatal("yazilmamis yanitta bir sey yazilmamali")
	}
}

// Review Focus / spec S5 not 1: alt eklenti yanit YAZIP ClientWrite-disi
// kod dondururse, yakalanani yazdiktan sonra o kodu donmek sunucunun
// ikinci bir paket yazmasina yol acardi. Handler RcodeSuccess donmeli.
func TestTembelYazanAltEklentininHataKoduYutulur(t *testing.T) {
	geoFixtureYukle(t)
	tembelProfil(t, `[`+engelleSE+`]`)
	next := &sayanNext{ip: "81.2.69.142", rcode: dns.RcodeServerFailure, donus: dns.RcodeServerFailure}
	s := tembelSorgu(next, "")
	if s.rcode != dns.RcodeSuccess || s.err != nil {
		t.Fatalf("rcode=%d err=%v, beklenen RcodeSuccess/nil", s.rcode, s.err)
	}
	if s.rec.Msg == nil || s.rec.Msg.Rcode != dns.RcodeServerFailure {
		t.Fatal("yakalanan SERVFAIL mesaji istemciye aynen yazilmaliydi")
	}
}

func TestTembelIstemciUlkesiCozumlemeGerektirmez(t *testing.T) {
	geoFixtureYukle(t)
	tembelProfil(t, `[{"id":1,"ad":"i","aksiyon":"block","block_bicimi":"ZERO_IP","kosul":{"combinator":"and","rules":[{"field":"istemci_ulke","operator":"=","value":"GB"}]}}]`)
	next := &sayanNext{ip: "81.2.69.142"}
	s := tembelSorgu(next, "gb")
	if next.cagri != 0 {
		t.Fatalf("istemci ulkesi icin zincir cagrilmamaliydi (%d)", next.cagri)
	}
	if ip := ilkA(t, s.rec.Msg); ip != "0.0.0.0" {
		t.Fatalf("yanit %s, beklenen 0.0.0.0", ip)
	}
}
```

- [ ] **Step 2: Çalıştır, düştüğünü gör**

Run: `go test ./kural/ -run Tembel -count=1`
Expected: FAIL — `next.yazici` hiçbir testte `*nonwriter.Writer` değil ve `next.cagri` beklenmedik. En az `TestTembelCevapUlkeEslesinceEngellerYakalananiAtar`, `TestTembelIzinVerKuraliYakalananiYazar`, `TestTembelYazanAltEklentininHataKoduYutulur` FAIL.

- [ ] **Step 3: Uygula**

`kural/model.go` — `Kural` struct'ının sonuna:

```go
	// cevapGerekli, kosul agacinda cevap_ulke yapragi olup olmadigi.
	// ayristirVeDogrula ACILISTA hesaplar; Handler bu kurala gelince
	// yaniti cozer (spec GeoIP S2.5). Disa aktarilmaz, JSON'a girmez.
	cevapGerekli bool
```

`kural/dogrula.go` — Task 7'de eklenen `ulkeNotKontrol` bloğunun altına:

```go
		k.cevapGerekli = k.Kosul.CevapGerektirir()
```

`kural/kural.go` — import'a `"github.com/coredns/coredns/plugin/pkg/nonwriter"` ve `"github.com/aydemirbrkay/coredns-lab/internal/geoflag"` ekle. `ServeDNS`'in `if pol == nil || qc == nil {...}` bloğundan SONRAKİ gövdesini şununla değiştir:

```go
	// Tembel cozumleme (spec GeoIP S2.5): cevap_ulke iceren bir kurala
	// gelinince sorgu zincirin asagisina (cache -> forward) gonderilir ama
	// yanit istemciye YAZILMAZ, yakalanir. Upstream'e EN FAZLA BIR KEZ
	// gidilir; ulke kuralina ulasmayan sorgular hic etkilenmez.
	var yakalanan *nonwriter.Writer
	var yRcode int
	var yErr error
	coz := func() {
		if yakalanan != nil {
			return
		}
		yakalanan = nonwriter.New(w)
		yRcode, yErr = plugin.NextOrFailure(h.Name(), h.Next, ctx, yakalanan, r)
		qc.CevapUlkeleri = geoflag.Varsayilan().MesajUlkeleri(yakalanan.Msg)
		qc.CevapCozuldu = true
	}
	// devam: izin ver ya da eslesme yok. Cozulduyse yakalanan YAZILIR,
	// zincir IKINCI KEZ cagrilmaz.
	devam := func() (int, error) {
		if yakalanan == nil {
			return plugin.NextOrFailure(h.Name(), h.Next, ctx, w, r)
		}
		if yakalanan.Msg != nil {
			w.WriteMsg(yakalanan.Msg)
			// YAZDIYSAK RcodeSuccess: alt eklentinin kodu ClientWrite disi
			// olsaydi sunucu ikinci bir paket yazardi (spec GeoIP S5 not 1).
			// Gercek rcode Msg.Rcode'da; sorgukaydi rec'ten okur.
			return dns.RcodeSuccess, nil
		}
		return yRcode, yErr // yazilmadi (orn. forward SERVFAIL): sunucu yazar
	}

	for i := range pol.Kurallar {
		k := &pol.Kurallar[i]
		if k.cevapGerekli {
			coz()
		}
		if !k.Kosul.Degerlendir(qc) {
			continue
		}

		// ILK ESLESEN KAZANDI. Alttaki kurallar HIC denenmeyecek (spec S6).
		if kd := karar.Oku(ctx); kd != nil {
			kd.Aksiyon = KayitAksiyonu(k.Aksiyon)
			kd.KuralID = strconv.Itoa(k.ID)
			kd.Kategori = qc.Kategori
			kd.Servis = qc.Platform
		}

		if k.Aksiyon == Allow {
			return devam()
		}

		// engelle / yonlendir: yakalanan yanit (varsa) ATILIR.
		var hedef *Yonlendirme
		if k.Aksiyon == Yonlendir {
			hedef = pol.Hedef(k.HedefID)
		}
		w.WriteMsg(EngellemeYaniti(r, k.BlockBicimi, hedef))

		// CoreDNS gelenegi: kendi yanitini yazan eklenti RcodeSuccess
		// doner. Gercek rcode'u sorgukaydi rec.Rcode'dan okuyor.
		return dns.RcodeSuccess, nil
	}

	return devam()
}
```

- [ ] **Step 4: Tüm kural testleri geçsin**

Run: `go vet ./kural/ && go test ./kural/ -count=1 -race`
Expected: `ok` (mevcut uçtan uca UDP testi dahil)

- [ ] **Step 5: Commit**

```bash
git add kural/
git commit -m "kural: tembel cozumleme -- cevap_ulke kuralinda yanit yakalanir, upstream'e en fazla bir kez (spec GeoIP S2.5)"
```

---

### Task 9: `sorgukaydi` — istemci ülkesi ve kayıtta ülke

**Files:**
- Modify: `redis/redisdepo.go` (`CanliKayit`'e iki alan)
- Modify: `sorgukaydi/sorgukaydi.go`
- Test: `sorgukaydi/sorgukaydi_test.go` (ekleme)

**Interfaces:**
- Consumes: `geoflag.Varsayilan().Lookup`, `.MesajUlkeleri` (Task 1-2). `QueryContext.IstemciUlke/CevapUlkeleri/CevapCozuldu` (Task 7).
- Produces: `redis.CanliKayit.Ulke string` (`json:"ulke"`, BÜYÜK harf, virgülle), `redis.CanliKayit.IstemciUlke string` (`json:"istemci_ulke"`)

- [ ] **Step 1: Failing testleri yaz** — `sorgukaydi/sorgukaydi_test.go` sonuna. Import'a `"os"`, `"path/filepath"`, `"github.com/aydemirbrkay/coredns-lab/internal/geoflag"` ve `"github.com/aydemirbrkay/coredns-lab/internal/sorgubaglam"` eklenir.

```go
// Fixture: 81.2.69.142 -> GB, 89.160.20.112 -> SE.
func geoFixtureYukle(t *testing.T) {
	t.Helper()
	veri, err := os.ReadFile(filepath.Join("..", "internal", "geoflag", "testdata", "GeoIP2-Country-Test.mmdb"))
	if err != nil {
		t.Fatal(err)
	}
	if err := geoflag.Varsayilan().Reload(veri); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { geoflag.Varsayilan().Close() })
}

// aNext, sorulan ada verilen A adresiyle cevap veren alt eklenti.
func aNext(ip string) test.HandlerFunc {
	return func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		m := new(dns.Msg)
		m.SetReply(r)
		rr, _ := dns.NewRR(r.Question[0].Name + " 60 IN A " + ip)
		m.Answer = []dns.RR{rr}
		w.WriteMsg(m)
		return dns.RcodeSuccess, nil
	}
}

func TestServeDNSKayitCevapUlkesiniYazar(t *testing.T) {
	geoFixtureYukle(t)
	yazici := &sahteCanliYazici{geldi: make(chan redis.CanliKayit, 1)}
	p := SorguKaydi{Next: aNext("81.2.69.142"), Cikti: &bytes.Buffer{}, CanliYazici: yazici}
	r := new(dns.Msg)
	r.SetQuestion("ornek.com.", dns.TypeA)
	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	kayit := birKayitBekle(t, yazici.geldi)
	// Varsayilan test yazicisinin istemcisi 10.240.0.1 (LAN): ulkesi yok.
	if kayit.Ulke != "GB" || kayit.IstemciUlke != "" {
		t.Fatalf("Ulke=%q IstemciUlke=%q, beklenen GB/bos", kayit.Ulke, kayit.IstemciUlke)
	}
}

// Istemci ulkesi NextOrFailure'dan ONCE baglama (kucuk harf, kural icin)
// ve kayda (BUYUK harf) girer.
func TestServeDNSIstemciUlkesiBaglamaVeKaydaGirer(t *testing.T) {
	geoFixtureYukle(t)
	var gorulen string
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		if qc := sorgubaglam.Oku(ctx); qc != nil {
			gorulen = qc.IstemciUlke
		}
		return aNext("81.2.69.142")(ctx, w, r)
	})
	yazici := &sahteCanliYazici{geldi: make(chan redis.CanliKayit, 1)}
	p := SorguKaydi{Next: next, Cikti: &bytes.Buffer{}, CanliYazici: yazici}
	r := new(dns.Msg)
	r.SetQuestion("ornek.com.", dns.TypeA)
	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{RemoteIP: "89.160.20.112"}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	if gorulen != "se" {
		t.Fatalf("baglamdaki IstemciUlke = %q, beklenen se", gorulen)
	}
	if kayit := birKayitBekle(t, yazici.geldi); kayit.IstemciUlke != "SE" {
		t.Fatalf("kayittaki IstemciUlke = %q, beklenen SE", kayit.IstemciUlke)
	}
}

// kural tembel cozumleyip engellediyse istemciye 0.0.0.0 gider; kayda
// engeli tetikleyen GERCEK ulke yazilmali.
func TestServeDNSEngellenenSorgudaGercekUlkeYazilir(t *testing.T) {
	geoFixtureYukle(t)
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		qc := sorgubaglam.Oku(ctx)
		qc.CevapUlkeleri = []string{"de"}
		qc.CevapCozuldu = true
		return aNext("0.0.0.0")(ctx, w, r)
	})
	yazici := &sahteCanliYazici{geldi: make(chan redis.CanliKayit, 1)}
	p := SorguKaydi{Next: next, Cikti: &bytes.Buffer{}, CanliYazici: yazici}
	r := new(dns.Msg)
	r.SetQuestion("ornek.com.", dns.TypeA)
	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	if kayit := birKayitBekle(t, yazici.geldi); kayit.Ulke != "DE" {
		t.Fatalf("Ulke = %q, beklenen DE", kayit.Ulke)
	}
}
```

- [ ] **Step 2: Çalıştır, düştüğünü gör**

Run: `go test ./sorgukaydi/ -count=1`
Expected: FAIL — `kayit.Ulke undefined`

- [ ] **Step 3: Uygula**

`redis/redisdepo.go` — `CanliKayit`'in `Ipler` alanından sonra:

```go
	// Ulke, cevap IP'lerinin ulke kodlari: BUYUK harf, tekil, virgulle
	// ("DE,US"); bilinmiyorsa bos (spec GeoIP S2.6).
	Ulke string `json:"ulke"`
	// IstemciUlke, istemci IP'sinin ulkesi (BUYUK harf); LAN'da bos.
	IstemciUlke string `json:"istemci_ulke"`
```

`sorgukaydi/sorgukaydi.go` — import'a `"net/netip"` ve `"github.com/aydemirbrkay/coredns-lab/internal/geoflag"`. `qc := sorgubaglam.YeniQueryContext(...)` satırının HEMEN ALTINA:

```go
	qc.IstemciUlke = istemciUlkesi(state.IP())
```

Kayıt bloğunda `kayit := redis.CanliKayit{` satırından ÖNCE:

```go
		// Engellenen sorguda istemciye 0.0.0.0 gider; kural cozumlediyse
		// engeli tetikleyen GERCEK ulke kaydedilir (spec GeoIP S2.6).
		ulkeler := qc.CevapUlkeleri
		if !qc.CevapCozuldu {
			ulkeler = geoflag.Varsayilan().MesajUlkeleri(rec.Msg)
		}
```

`CanliKayit` değişmezine iki alan (`Ipler`'den sonra):

```go
			Ulke:        strings.ToUpper(strings.Join(ulkeler, ",")),
			IstemciUlke: strings.ToUpper(qc.IstemciUlke),
```

Dosyanın sonuna:

```go
// istemciUlkesi, istemci IP'sinin ulke kodunu (KUCUK harf, kural icin)
// doner; LAN adreslerinde ve GeoIP kapaliyken bos.
func istemciUlkesi(ip string) string {
	adres, err := netip.ParseAddr(ip)
	if err != nil {
		return ""
	}
	kod, ok := geoflag.Varsayilan().Lookup(adres.Unmap())
	if !ok {
		return ""
	}
	return strings.ToLower(kod)
}
```

- [ ] **Step 4: Geçtiğini gör**

Run: `gofmt -l sorgukaydi/ redis/; go vet ./sorgukaydi/ ./redis/ && go test ./sorgukaydi/ ./redis/ -count=1 -race`
Expected: `gofmt` çıktısı boş, iki paket `ok`

- [ ] **Step 5: Commit**

```bash
git add redis/redisdepo.go sorgukaydi/
git commit -m "sorgukaydi: istemci ulkesi baglama, cevap ulkesi kayda (engellenende gercek ulke) (spec GeoIP S2.4, S2.6)"
```

---

### Task 10: Öğrenilmiş harita — Redis yazımı, okuma, budama

**Files:**
- Create: `redis/ulke.go`, `redis/ulke_test.go`
- Modify: `redis/redisdepo.go` (`KaydiYaz` pipeline'ı), `sorgukaydi/setup.go` (budama döngüsü)

**Interfaces:**
- Consumes: `CanliKayit.Ulke` (Task 9)
- Produces:
  - `const AlanUlkeAnahtari = "dns:alan_ulke"`, `const UlkelerAnahtari = "dns:ulkeler"`, `const UlkePenceresi = 7 * 24 * time.Hour`
  - `type UlkeSayisi struct { Ulke string "ulke"; AlanSayisi int64 "alan_sayisi" }`
  - `type UlkeOkuyucu interface { UlkeDagilimi(ctx) ([]UlkeSayisi, bool); UlkeAlanlari(ctx, kod string, n int) ([]string, bool); AlanUlkeleri(ctx, alan string) ([]string, bool) }`, `*Client` bunu karşılar
  - `func (c *Client) UlkeHaritasiniBuda(ctx context.Context, simdi time.Time)`, `func (c *Client) BudamaDongusu()`

- [ ] **Step 1: Failing testleri yaz** — `redis/ulke_test.go`

```go
package redis

import (
	"context"
	"slices"
	"testing"
	"time"
)

func ulkeKaydi(alan, ulke string, zaman time.Time) CanliKayit {
	return CanliKayit{Zaman: zaman, Cihaz: "10.0.0.1", Tip: "A", Alan: alan, Sonuc: "NOERROR", Karar: "allow", Ulke: ulke}
}

func TestKaydiYazUlkeliKayitHaritayaYazar(t *testing.T) {
	mr := miniredisSunucusu(t)
	c := Yeni(mr.Addr())
	simdi := time.Now().Truncate(time.Second)
	c.KaydiYaz(context.Background(), ulkeKaydi("a.com", "DE,US", simdi))

	if got := mr.HGet(AlanUlkeAnahtari, "a.com"); got != "DE,US" {
		t.Fatalf("dns:alan_ulke a.com = %q", got)
	}
	if skor, err := mr.ZScore("dns:ulke:DE", "a.com"); err != nil || skor != float64(simdi.Unix()) {
		t.Fatalf("ZSCORE = %v, %v", skor, err)
	}
	if uye, _ := mr.SIsMember(UlkelerAnahtari, "US"); !uye {
		t.Fatal("US dns:ulkeler kumesinde olmali")
	}
}

func TestKaydiYazUlkesizKayitHaritayaYazmaz(t *testing.T) {
	mr := miniredisSunucusu(t)
	Yeni(mr.Addr()).KaydiYaz(context.Background(), ulkeKaydi("a.com", "", time.Now()))
	if mr.Exists(AlanUlkeAnahtari) || mr.Exists(UlkelerAnahtari) {
		t.Fatal("ulkesiz kayit haritaya yazilmamali")
	}
}

func TestUlkeDagilimiPenceredekileriSayarAzalanSiralar(t *testing.T) {
	mr := miniredisSunucusu(t)
	c := Yeni(mr.Addr())
	ctx := context.Background()
	simdi := time.Now()
	for _, alan := range []string{"a.com", "b.com", "c.com"} {
		c.KaydiYaz(ctx, ulkeKaydi(alan, "DE", simdi))
	}
	c.KaydiYaz(ctx, ulkeKaydi("a.com", "DE,US", simdi)) // a.com tekrar: DE'de hala 3 alan
	c.KaydiYaz(ctx, ulkeKaydi("eski.com", "FR", simdi.Add(-8*24*time.Hour)))

	d, ok := c.UlkeDagilimi(ctx)
	beklenen := []UlkeSayisi{{"DE", 3}, {"US", 1}}
	if !ok || !slices.Equal(d, beklenen) {
		t.Fatalf("UlkeDagilimi = %v (%v), beklenen %v", d, ok, beklenen)
	}
}

func TestUlkeAlanlariEnYeniOnceVeSinirli(t *testing.T) {
	mr := miniredisSunucusu(t)
	c := Yeni(mr.Addr())
	ctx := context.Background()
	simdi := time.Now()
	c.KaydiYaz(ctx, ulkeKaydi("a.com", "DE", simdi.Add(-3*time.Hour)))
	c.KaydiYaz(ctx, ulkeKaydi("b.com", "DE", simdi.Add(-1*time.Hour)))
	c.KaydiYaz(ctx, ulkeKaydi("c.com", "DE", simdi.Add(-2*time.Hour)))

	got, ok := c.UlkeAlanlari(ctx, "DE", 2)
	if !ok || !slices.Equal(got, []string{"b.com", "c.com"}) {
		t.Fatalf("UlkeAlanlari = %v (%v), beklenen [b.com c.com]", got, ok)
	}
}

func TestAlanUlkeleri(t *testing.T) {
	mr := miniredisSunucusu(t)
	c := Yeni(mr.Addr())
	ctx := context.Background()
	c.KaydiYaz(ctx, ulkeKaydi("a.com", "DE,US", time.Now()))
	if got, ok := c.AlanUlkeleri(ctx, "a.com"); !ok || !slices.Equal(got, []string{"DE", "US"}) {
		t.Fatalf("AlanUlkeleri(a.com) = %v (%v)", got, ok)
	}
	if got, ok := c.AlanUlkeleri(ctx, "yok.com"); !ok || len(got) != 0 {
		t.Fatalf("AlanUlkeleri(yok.com) = %v (%v), beklenen bos/true", got, ok)
	}
}

func TestUlkeHaritasiniBudaPencereDisiniSiler(t *testing.T) {
	mr := miniredisSunucusu(t)
	c := Yeni(mr.Addr())
	ctx := context.Background()
	simdi := time.Now()
	c.KaydiYaz(ctx, ulkeKaydi("eski.com", "DE", simdi.Add(-8*24*time.Hour)))
	c.KaydiYaz(ctx, ulkeKaydi("yeni.com", "DE", simdi))

	c.UlkeHaritasiniBuda(ctx, simdi)

	uyeler, err := mr.ZMembers("dns:ulke:DE")
	if err != nil || !slices.Equal(uyeler, []string{"yeni.com"}) {
		t.Fatalf("budama sonrasi uyeler = %v (%v)", uyeler, err)
	}
}

func TestUlkeOkumalariRedisYokkenBasarisiz(t *testing.T) {
	c := Yeni("127.0.0.1:1")
	if _, ok := c.UlkeDagilimi(context.Background()); ok {
		t.Fatal("Redis yokken ok=false olmali")
	}
}
```

- [ ] **Step 2: Çalıştır, düştüğünü gör**

Run: `go test ./redis/ -run 'Ulke|KaydiYazUlke' -count=1`
Expected: FAIL — `undefined: AlanUlkeAnahtari`, `c.UlkeDagilimi undefined`

- [ ] **Step 3: Uygula** — `redis/ulke.go`

```go
package redis

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

// Ogrenilmis domain->ulke haritasi (spec GeoIP S2.7). KARAR YOLUNDA
// OKUNMAZ; yalnizca panelin "Ulke dagilimi" karti icin.
const (
	// AlanUlkeAnahtari: Hash, alan adi -> "DE,US" (son gorulen).
	AlanUlkeAnahtari = "dns:alan_ulke"
	// UlkelerAnahtari: Set, gorulmus ulke kodlari.
	UlkelerAnahtari = "dns:ulkeler"
	// ulkeAnahtarOneki + KOD: Sorted set, uye = alan adi, skor = son
	// gorulme (Unix sn).
	ulkeAnahtarOneki = "dns:ulke:"

	// UlkePenceresi, dagilimin kapsadigi sure.
	UlkePenceresi = 7 * 24 * time.Hour

	budamaAraligi     = 10 * time.Minute
	ulkeAlanlariAzami = 500
)

// UlkeSayisi, /api/ulkeler'in bir satiri.
type UlkeSayisi struct {
	Ulke       string `json:"ulke"`
	AlanSayisi int64  `json:"alan_sayisi"`
}

// UlkeOkuyucu, ogrenilmis haritayi okuyan tur (webpanel).
type UlkeOkuyucu interface {
	UlkeDagilimi(ctx context.Context) ([]UlkeSayisi, bool)
	UlkeAlanlari(ctx context.Context, kod string, n int) ([]string, bool)
	AlanUlkeleri(ctx context.Context, alan string) ([]string, bool)
}

var _ UlkeOkuyucu = (*Client)(nil)

// ulkeYazimlari, KaydiYaz'in pipeline'ina harita yazimlarini ekler: ek
// round-trip YOK. Budama burada DEGIL, arka planda (spec GeoIP S5 not 2).
func ulkeYazimlari(ctx context.Context, pipe goredis.Pipeliner, kayit CanliKayit) {
	if kayit.Ulke == "" {
		return
	}
	pipe.HSet(ctx, AlanUlkeAnahtari, kayit.Alan, kayit.Ulke)
	skor := float64(kayit.Zaman.Unix())
	for _, kod := range strings.Split(kayit.Ulke, ",") {
		pipe.ZAdd(ctx, ulkeAnahtarOneki+kod, goredis.Z{Score: skor, Member: kayit.Alan})
		pipe.SAdd(ctx, UlkelerAnahtari, kod)
	}
}

// pencereAlti, pencerenin alt siniri (Unix sn, dizgi).
func pencereAlti(simdi time.Time) string {
	return strconv.FormatInt(simdi.Add(-UlkePenceresi).Unix(), 10)
}

// UlkeDagilimi, son 7 gunde her ulkeye cozulen farkli alan adi sayisi;
// sayiya gore azalan, esitlikte koda gore.
func (c *Client) UlkeDagilimi(ctx context.Context) ([]UlkeSayisi, bool) {
	if c == nil || c.rdb == nil {
		return nil, false
	}
	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	kodlar, err := c.rdb.SMembers(ctx, UlkelerAnahtari).Result()
	if err != nil {
		return nil, false
	}
	alt := pencereAlti(time.Now())
	pipe := c.rdb.Pipeline()
	sayilar := make([]*goredis.IntCmd, len(kodlar))
	for i, kod := range kodlar {
		sayilar[i] = pipe.ZCount(ctx, ulkeAnahtarOneki+kod, alt, "+inf")
	}
	if len(kodlar) > 0 {
		if _, err := pipe.Exec(ctx); err != nil {
			return nil, false
		}
	}

	sonuc := make([]UlkeSayisi, 0, len(kodlar))
	for i, kod := range kodlar {
		if n := sayilar[i].Val(); n > 0 {
			sonuc = append(sonuc, UlkeSayisi{Ulke: kod, AlanSayisi: n})
		}
	}
	slices.SortFunc(sonuc, func(a, b UlkeSayisi) int {
		if a.AlanSayisi != b.AlanSayisi {
			return cmp.Compare(b.AlanSayisi, a.AlanSayisi)
		}
		return cmp.Compare(a.Ulke, b.Ulke)
	})
	return sonuc, true
}

// UlkeAlanlari, bir ulkeye son 7 gunde cozulen alan adlari, en yeni once;
// en fazla n (1..500).
func (c *Client) UlkeAlanlari(ctx context.Context, kod string, n int) ([]string, bool) {
	if c == nil || c.rdb == nil {
		return nil, false
	}
	n = min(max(n, 1), ulkeAlanlariAzami)
	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	alanlar, err := c.rdb.ZRevRangeByScore(ctx, ulkeAnahtarOneki+kod, &goredis.ZRangeBy{
		Min: pencereAlti(time.Now()), Max: "+inf", Offset: 0, Count: int64(n),
	}).Result()
	if err != nil {
		return nil, false
	}
	return alanlar, true
}

// AlanUlkeleri, bir alan adinin son gorulen ulkeleri; hic gorulmediyse bos.
func (c *Client) AlanUlkeleri(ctx context.Context, alan string) ([]string, bool) {
	if c == nil || c.rdb == nil {
		return nil, false
	}
	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	deger, err := c.rdb.HGet(ctx, AlanUlkeAnahtari, alan).Result()
	if err == goredis.Nil {
		return []string{}, true
	}
	if err != nil {
		return nil, false
	}
	return strings.Split(deger, ","), true
}

// UlkeHaritasiniBuda, pencere disina dusmus uyeleri siler. Sorgu yolunda
// DEGIL, BudamaDongusu'nden cagrilir. Okuma zaten pencereyle sinirli
// oldugu icin budama yalnizca bellek icindir.
func (c *Client) UlkeHaritasiniBuda(ctx context.Context, simdi time.Time) {
	if c == nil || c.rdb == nil {
		return
	}
	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	kodlar, err := c.rdb.SMembers(ctx, UlkelerAnahtari).Result()
	if err != nil || len(kodlar) == 0 {
		return
	}
	ust := "(" + pencereAlti(simdi) // pencere sinirindaki uye kalsin
	pipe := c.rdb.Pipeline()
	for _, kod := range kodlar {
		pipe.ZRemRangeByScore(ctx, ulkeAnahtarOneki+kod, "-inf", ust)
	}
	pipe.Exec(ctx)
}

// BudamaDongusu, UlkeHaritasiniBuda'yi budamaAraligi'nda bir cagirir;
// hic donmez. Surec basina BIR KEZ baslatilir (sorgukaydi setup).
func (c *Client) BudamaDongusu() {
	tik := time.NewTicker(budamaAraligi)
	defer tik.Stop()
	for simdi := range tik.C {
		c.UlkeHaritasiniBuda(context.Background(), simdi)
	}
}
```

`redis/redisdepo.go` — `KaydiYaz`'da `pipe.LTrim(...)` satırından sonra, `pipe.Exec(ctx)`'ten önce:

```go
	ulkeYazimlari(ctx, pipe, kayit)
```

`sorgukaydi/setup.go` — import'a `"sync/atomic"`. Paket düzeyinde:

```go
// budamaBasladi: ogrenilmis ulke haritasinin budamasi surec basina TEK
// arka plan isinde; her sunucu blogu ayri setup'tan gecse de.
var budamaBasladi atomic.Bool
```

`setup`'ta `canliIstemci := redis.Yeni(a.redisAdresi)` satırının altına:

```go
	// Budama sorgu yolunda DEGIL, burada (spec GeoIP S5 not 2).
	if budamaBasladi.CompareAndSwap(false, true) {
		go canliIstemci.BudamaDongusu()
	}
```

- [ ] **Step 4: Geçtiğini gör**

Run: `gofmt -l redis/ sorgukaydi/; go vet ./redis/ ./sorgukaydi/ && go test ./redis/ ./sorgukaydi/ -count=1 -race`
Expected: `gofmt` çıktısı boş, iki paket `ok`

- [ ] **Step 5: Commit**

```bash
git add redis/ sorgukaydi/setup.go
git commit -m "redis: ogrenilmis domain->ulke haritasi -- KaydiYaz pipeline'inda yazim, periyodik budama, okuma (spec GeoIP S2.7)"
```

---

### Task 11: `webpanel` — ülke uçları

**Files:**
- Modify: `webpanel/api.go` (iki handler + yardımcılar + `uclariBagla`)
- Test: `webpanel/api_test.go` (ekleme)

**Interfaces:**
- Consumes: `redis.UlkeOkuyucu`, `redis.UlkeSayisi` (Task 10)
- Produces: `GET /api/ulkeler` → `[{"ulke":"DE","alan_sayisi":3}]`. `GET /api/ulkeler/<KOD>?n=` → `["a.com",...]`. `GET /api/alan-ulke?alan=` → `{"alan":"a.com","ulkeler":["DE"]}`.

- [ ] **Step 1: Failing testleri yaz** — `webpanel/api_test.go` sonuna

```go
type sahteUlkeOkuyucu struct {
	dagilim []redis.UlkeSayisi
	alanlar []string
	ulkeler []string
	sonKod  string
	sonN    int
	sonAlan string
}

func (s *sahteUlkeOkuyucu) UlkeDagilimi(context.Context) ([]redis.UlkeSayisi, bool) {
	return s.dagilim, true
}
func (s *sahteUlkeOkuyucu) UlkeAlanlari(_ context.Context, kod string, n int) ([]string, bool) {
	s.sonKod, s.sonN = kod, n
	return s.alanlar, true
}
func (s *sahteUlkeOkuyucu) AlanUlkeleri(_ context.Context, alan string) ([]string, bool) {
	s.sonAlan = alan
	return s.ulkeler, true
}

func getIstegi(t *testing.T, h http.HandlerFunc, yol string) *httptest.ResponseRecorder {
	t.Helper()
	kaydedici := httptest.NewRecorder()
	h(kaydedici, httptest.NewRequest(http.MethodGet, yol, nil))
	return kaydedici
}

func TestHandleUlkelerDagilimDoner(t *testing.T) {
	o := &sahteUlkeOkuyucu{dagilim: []redis.UlkeSayisi{{Ulke: "DE", AlanSayisi: 3}}}
	k := getIstegi(t, handleUlkeler(o), "/api/ulkeler")
	if govde := strings.TrimSpace(k.Body.String()); govde != `[{"ulke":"DE","alan_sayisi":3}]` {
		t.Fatalf("govde = %s", govde)
	}
}

// Kod kucuk harfle gelse de Redis anahtarlari BUYUK harfli: normallestirilir.
func TestHandleUlkelerKodIcinAlanlariDoner(t *testing.T) {
	o := &sahteUlkeOkuyucu{alanlar: []string{"a.com"}}
	k := getIstegi(t, handleUlkeler(o), "/api/ulkeler/de?n=5")
	if o.sonKod != "DE" || o.sonN != 5 {
		t.Fatalf("okuyucuya kod=%q n=%d gitti", o.sonKod, o.sonN)
	}
	if govde := strings.TrimSpace(k.Body.String()); govde != `["a.com"]` {
		t.Fatalf("govde = %s", govde)
	}
}

func TestHandleUlkelerNVerilmezse100(t *testing.T) {
	o := &sahteUlkeOkuyucu{}
	getIstegi(t, handleUlkeler(o), "/api/ulkeler/DE")
	if o.sonN != 100 {
		t.Fatalf("n = %d, beklenen 100", o.sonN)
	}
}

func TestHandleUlkelerGecersizKod400(t *testing.T) {
	if k := getIstegi(t, handleUlkeler(&sahteUlkeOkuyucu{}), "/api/ulkeler/deu"); k.Code != http.StatusBadRequest {
		t.Fatalf("durum = %d, beklenen 400", k.Code)
	}
}

func TestHandleUlkelerOkuyucuNilIkenBosDizi(t *testing.T) {
	if govde := strings.TrimSpace(getIstegi(t, handleUlkeler(nil), "/api/ulkeler").Body.String()); govde != "[]" {
		t.Fatalf("govde = %s", govde)
	}
}

func TestHandleAlanUlkeNormallestirir(t *testing.T) {
	o := &sahteUlkeOkuyucu{ulkeler: []string{"DE"}}
	k := getIstegi(t, handleAlanUlke(o), "/api/alan-ulke?alan=A.COM.")
	if o.sonAlan != "a.com" {
		t.Fatalf("okuyucuya alan=%q gitti", o.sonAlan)
	}
	if govde := strings.TrimSpace(k.Body.String()); govde != `{"alan":"a.com","ulkeler":["DE"]}` {
		t.Fatalf("govde = %s", govde)
	}
}

func TestHandleAlanUlkeAlanYoksa400(t *testing.T) {
	if k := getIstegi(t, handleAlanUlke(&sahteUlkeOkuyucu{}), "/api/alan-ulke"); k.Code != http.StatusBadRequest {
		t.Fatalf("durum = %d, beklenen 400", k.Code)
	}
}
```

- [ ] **Step 2: Çalıştır, düştüğünü gör**

Run: `go test ./webpanel/ -count=1`
Expected: FAIL — `undefined: handleUlkeler`, `undefined: handleAlanUlke`

- [ ] **Step 3: Uygula** — `webpanel/api.go` (import'a `"strconv"`, `"strings"`)

```go
// ulkeAlanlariVarsayilan, /api/ulkeler/<KOD>'da n verilmezse kac alan adi
// donecegi (ust sinir redis.UlkeAlanlari'nda: 500).
const ulkeAlanlariVarsayilan = 100

// handleUlkeler, iki ucu uretir: /api/ulkeler (son 7 gunde her ulkeye
// cozulen alan adi sayisi) ve /api/ulkeler/<KOD> (o ulkenin alan adlari,
// en yeni once). Diger GET uclari gibi: backend erisilemezse 200 + [].
func handleUlkeler(okuyucu redis.UlkeOkuyucu) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		kod := strings.ToUpper(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/ulkeler"), "/"))
		if kod == "" {
			dagilim := []redis.UlkeSayisi{}
			if okuyucu != nil {
				if d, ok := okuyucu.UlkeDagilimi(r.Context()); ok {
					dagilim = d
				}
			}
			jsonYaz(w, dagilim)
			return
		}
		if !ulkeKoduMu(kod) {
			http.Error(w, "gecersiz ulke kodu", http.StatusBadRequest)
			return
		}
		n := ulkeAlanlariVarsayilan
		if s := r.URL.Query().Get("n"); s != "" {
			if v, err := strconv.Atoi(s); err == nil {
				n = v
			}
		}
		alanlar := []string{}
		if okuyucu != nil {
			if a, ok := okuyucu.UlkeAlanlari(r.Context(), kod, n); ok {
				alanlar = a
			}
		}
		jsonYaz(w, alanlar)
	}
}

// handleAlanUlke, /api/alan-ulke?alan=<ad>: bir alan adinin son gorulen
// ulkeleri. Alan adi kucuk harfe ve sondaki noktasiz bicime cevrilir
// (haritaya o bicimde yaziliyor).
func handleAlanUlke(okuyucu redis.UlkeOkuyucu) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		alan := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(r.URL.Query().Get("alan")), "."))
		if alan == "" {
			http.Error(w, "alan parametresi gerekli", http.StatusBadRequest)
			return
		}
		ulkeler := []string{}
		if okuyucu != nil {
			if u, ok := okuyucu.AlanUlkeleri(r.Context(), alan); ok {
				ulkeler = u
			}
		}
		jsonYaz(w, struct {
			Alan    string   `json:"alan"`
			Ulkeler []string `json:"ulkeler"`
		}{alan, ulkeler})
	}
}

// ulkeKoduMu: iki BUYUK harf (Redis anahtarlari buyuk harfli).
func ulkeKoduMu(s string) bool {
	return len(s) == 2 && s[0] >= 'A' && s[0] <= 'Z' && s[1] >= 'A' && s[1] <= 'Z'
}

// jsonYaz, degeri JSON olarak yazar; kodlama hatasinda "[]".
func jsonYaz(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	veri, err := json.Marshal(v)
	if err != nil {
		w.Write([]byte("[]"))
		return
	}
	w.Write(veri)
}
```

`uclariBagla`'ya `/api/kurallar` satırının altına:

```go
	mux.HandleFunc("/api/ulkeler", handleUlkeler(istemci))
	mux.HandleFunc("/api/ulkeler/", handleUlkeler(istemci))
	mux.HandleFunc("/api/alan-ulke", handleAlanUlke(istemci))
```

- [ ] **Step 4: Geçtiğini gör**

Run: `go vet ./webpanel/ && go test ./webpanel/ -count=1 -race`
Expected: `ok`

- [ ] **Step 5: Commit**

```bash
git add webpanel/api.go webpanel/api_test.go
git commit -m "webpanel: /api/ulkeler, /api/ulkeler/<KOD>, /api/alan-ulke (spec GeoIP S2.7)"
```

---

### Task 12: Panel — ülke kural alanları, değer kutusu, canlı akışta Ülke

**Files:**
- Create: `tools/ulkekodlari/main.go`, `ui/src/ulkeKodlari.js` (üretilir), `ui/src/ulke.js`
- Modify: `ui/src/bilesenler/KosulDegerKutusu.jsx`, `ui/src/sekmeler/DnsKurallariSekmesi.jsx`, `ui/src/bilesenler/CanliAkisTablosu.jsx`

**Interfaces:**
- Consumes: `redis.CanliKayit.ulke` JSON alanı (Task 9). RQB alan adları `istemci_ulke`/`cevap_ulke` (Task 7).
- Produces (JS): `ULKE_KODLARI: string[]`, `ULKELER: {kod, ad}[]`, `ulkeAdi(kod)`, `bayrak(kod)`, `ulkeMetni("DE,US")`

`ui/` altında test çalıştırıcı yok (mevcut durum). Doğrulama derleme ile ve Task 14'teki tarayıcı adımlarıyla yapılır.

- [ ] **Step 1: Kod listesi üreticisi** — `tools/ulkekodlari/main.go`

```go
// ulkekodlari, GeoLite2-Country.mmdb'de gecen tum ulke kodlarini
// ui/src/ulkeKodlari.js'e yazar. Panelin ulke listesi boylece
// veritabaninin gercekten dondurebilecegi kodlarla sinirli kalir.
//
//	go run ./tools/ulkekodlari GeoLite2-Country.mmdb ui/src/ulkeKodlari.js
package main

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/oschwald/maxminddb-golang/v2"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "kullanim: ulkekodlari <mmdb> <cikti.js>")
		os.Exit(2)
	}
	r, err := maxminddb.Open(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer r.Close()

	kume := map[string]bool{}
	for sonuc := range r.Networks() {
		var k struct {
			Country struct {
				ISOCode string `maxminddb:"iso_code"`
			} `maxminddb:"country"`
		}
		if err := sonuc.Decode(&k); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if k.Country.ISOCode != "" {
			kume[k.Country.ISOCode] = true
		}
	}
	kodlar := make([]string, 0, len(kume))
	for kod := range kume {
		kodlar = append(kodlar, kod)
	}
	slices.Sort(kodlar)

	var b strings.Builder
	b.WriteString("// URETILDI -- elle duzenleme. Kaynak: GeoLite2-Country.mmdb\n")
	b.WriteString("//   go run ./tools/ulkekodlari GeoLite2-Country.mmdb ui/src/ulkeKodlari.js\n")
	b.WriteString("export const ULKE_KODLARI = [\n")
	for _, kod := range kodlar {
		fmt.Fprintf(&b, "  '%s',\n", kod)
	}
	b.WriteString("]\n")
	if err := os.WriteFile(os.Args[2], []byte(b.String()), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("%d ulke kodu yazildi: %s\n", len(kodlar), os.Args[2])
}
```

Run: `go run ./tools/ulkekodlari GeoLite2-Country.mmdb ui/src/ulkeKodlari.js`
Expected: `2xx ulke kodu yazildi` (≈250). Dosyada `'TR'`, `'DE'`, `'US'` var.

- [ ] **Step 2: Yardımcılar** — `ui/src/ulke.js`

```js
import { ULKE_KODLARI } from './ulkeKodlari.js'

// Ulke adlari tarayicinin kendi Intl verisinden -- sunucuda ad tutulmaz
// (spec GeoIP S1). Desteklenmezse kodun kendisi gosterilir.
let adlandirici = null
try {
  adlandirici = new Intl.DisplayNames(['tr'], { type: 'region' })
} catch {
  adlandirici = null
}

export function ulkeAdi(kod) {
  if (!kod) return ''
  try {
    return adlandirici?.of(kod.toUpperCase()) || kod
  } catch {
    return kod
  }
}

// bayrak, iki harfli koddan bayrak emojisi (bolgesel gosterge harfleri).
// Windows Chrome bayrak cizmez, harf cifti gorunur -- yaninda kod da yazili.
export function bayrak(kod) {
  if (!/^[A-Za-z]{2}$/.test(kod || '')) return ''
  return String.fromCodePoint(...kod.toUpperCase().split('').map((h) => 0x1f1e6 + h.charCodeAt(0) - 65))
}

// ULKELER, acilir liste icin Turkce ada gore sirali [{ kod, ad }].
export const ULKELER = ULKE_KODLARI
  .map((kod) => ({ kod, ad: ulkeAdi(kod) }))
  .sort((a, b) => a.ad.localeCompare(b.ad, 'tr'))

// ulkeMetni, canli akistaki "DE,US" degerini "bayrak DE bayrak US" yapar;
// ikiden fazlasini "+n" ile kisaltir. Bossa "-".
export function ulkeMetni(deger) {
  if (!deger) return '-'
  const kodlar = deger.split(',')
  const ilk = kodlar.slice(0, 2).map((k) => `${bayrak(k)} ${k}`).join(' ')
  return kodlar.length > 2 ? `${ilk} +${kodlar.length - 2}` : ilk
}
```

- [ ] **Step 3: Değer kutusu** — `ui/src/bilesenler/KosulDegerKutusu.jsx`

Import'a `import { ULKELER, bayrak } from '../ulke.js'` ekle. Bileşenden önce:

```js
const CEVAP_ULKE_IPUCU =
  "Yanıt geldikten sonra değerlendirilir: IP'lerden herhangi biri bu ülkedeyse eşleşir. " +
  "Ülkesi bilinmeyen yanıtlar (IP içermeyen, yerel IP) hiçbir ülke koşuluyla eşleşmez. " +
  "'değil' grubunda kullanılamaz; bunun yerine 'eşit değil' seç."
const ISTEMCI_ULKE_IPUCU =
  'Yerel ağdaki cihazların ülkesi yoktur: bu alan yalnızca internetten gelen sorgularda eşleşir. ' +
  "'değil' grubunda kullanılamaz; bunun yerine 'eşit değil' seç."
```

`if (field === 'istemci_ip') {` satırından ÖNCE:

```jsx
  if (field === 'istemci_ulke' || field === 'cevap_ulke') {
    // Sunucu degeri kucuk harfle saklar ("de"); liste BUYUK harf kod tutar.
    return (
      <span className="kosul-deger-kutusu">
        <select
          value={String(value ?? '').toUpperCase()}
          aria-label="Değer"
          onChange={(e) => handleOnChange(e.target.value)}
        >
          <option value="">— ülke seç —</option>
          {ULKELER.map(({ kod, ad }) => (
            <option key={kod} value={kod}>{bayrak(kod)} {ad} ({kod})</option>
          ))}
        </select>
        <span className="kova" data-ne={field === 'cevap_ulke' ? CEVAP_ULKE_IPUCU : ISTEMCI_ULKE_IPUCU}>ⓘ</span>
      </span>
    )
  }
```

- [ ] **Step 4: RQB alanları** — `ui/src/sekmeler/DnsKurallariSekmesi.jsx`

`rqbAlanlar` dizisine `platform`'dan sonra:

```js
    { name: 'istemci_ulke', label: 'İstemci ülkesi', operators: ESIT_OPERATORS, defaultOperator: '=' },
    { name: 'cevap_ulke', label: 'Cevap ülkesi (sitenin barındığı yer)', operators: ESIT_OPERATORS, defaultOperator: '=' },
```

- [ ] **Step 5: Canlı akışta Ülke** — `ui/src/bilesenler/CanliAkisTablosu.jsx`

Import'a `import { ulkeMetni } from '../ulke.js'`. Dosya başı yorumundaki "Ulke / Sure sutunlari icin henuz veri yok" ifadesi "Sure sutunu icin henuz veri yok" olur. Satırdaki Ülke hücresi `<td>-</td>` (Cevap IP'den sonraki) şununla değişir:

```jsx
                  <td>{ulkeMetni(k.ulke)}</td>
```

- [ ] **Step 6: Derle**

Run: `npm --prefix ui run build 2>&1 | grep -E 'built in|rror'`
Expected: `✓ built in ...`, hata yok

- [ ] **Step 7: Commit**

```bash
git add tools/ulkekodlari/ ui/src/ webpanel/web/
git commit -m "ui: istemci/cevap ulkesi kural alanlari, ulke deger kutusu, canli akista Ulke sutunu (spec GeoIP S2.8)"
```

---

### Task 13: Panel — "Ülke dağılımı" kartı

**Files:**
- Create: `ui/src/bilesenler/UlkeDagilimi.jsx`
- Modify: `ui/src/uclar.js`, `ui/src/sekmeler/PanelSekmesi.jsx`, `ui/src/style.css`

**Interfaces:**
- Consumes: `GET /api/ulkeler`, `/api/ulkeler/<KOD>?n=100`, `/api/alan-ulke?alan=` (Task 11). `ulkeAdi`, `bayrak` (Task 12).

- [ ] **Step 1: API istemcisi** — `ui/src/uclar.js` sonuna

```js
// Ulke dagilimi kartinin uclari. Hepsi hatada BOS doner (atmaz): kart
// yardimci bir gosterge, baglanti rozetini etkilemez.
export async function ulkeDagilimiGetir() {
  try {
    const cevap = await fetch('/api/ulkeler')
    if (!cevap.ok) throw new Error(cevap.statusText)
    return (await cevap.json()) || []
  } catch {
    return []
  }
}

export async function ulkeAlanlariGetir(kod) {
  try {
    const cevap = await fetch(`/api/ulkeler/${encodeURIComponent(kod)}?n=100`)
    if (!cevap.ok) throw new Error(cevap.statusText)
    return (await cevap.json()) || []
  } catch {
    return []
  }
}

export async function alanUlkeleriGetir(alan) {
  try {
    const cevap = await fetch(`/api/alan-ulke?alan=${encodeURIComponent(alan)}`)
    if (!cevap.ok) throw new Error(cevap.statusText)
    return await cevap.json()
  } catch {
    return null
  }
}
```

- [ ] **Step 2: Kart** — `ui/src/bilesenler/UlkeDagilimi.jsx`

```jsx
import { Fragment, useEffect, useState } from 'react'

import { alanUlkeleriGetir, ulkeAlanlariGetir, ulkeDagilimiGetir } from '../uclar.js'
import { bayrak, ulkeAdi } from '../ulke.js'

// UlkeDagilimi, son 7 gunde her ulkeye cozulen alan adi sayisi (Redis'teki
// ogrenilmis harita, spec GeoIP S2.7). Karar yolunda kullanilmaz; yalnizca
// "hangi siteler nerede barinıyor" gostergesi. Kendi verisini kendisi ceker.
const TAZELEME_MS = 30000

export default function UlkeDagilimi() {
  const [dagilim, setDagilim] = useState([])
  const [acik, setAcik] = useState(null)
  const [alanlar, setAlanlar] = useState([])
  const [aranan, setAranan] = useState('')
  const [aramaSonucu, setAramaSonucu] = useState(null)

  useEffect(() => {
    let iptal = false
    const yukle = async () => {
      const d = await ulkeDagilimiGetir()
      if (!iptal) setDagilim(d)
    }
    yukle()
    const zamanlayici = setInterval(yukle, TAZELEME_MS)
    return () => {
      iptal = true
      clearInterval(zamanlayici)
    }
  }, [])

  const ulkeSec = async (kod) => {
    if (acik === kod) {
      setAcik(null)
      return
    }
    setAcik(kod)
    setAlanlar(await ulkeAlanlariGetir(kod))
  }

  const ara = async (e) => {
    e.preventDefault()
    const alan = aranan.trim()
    setAramaSonucu(alan ? await alanUlkeleriGetir(alan) : null)
  }

  return (
    <section className="panelbox">
      <div className="panelbox-head">
        <h2>Ülke dağılımı</h2>
        <form className="head-araclar ulke-arama" onSubmit={ara}>
          <input
            type="search" value={aranan} placeholder="alan adı → ülkeler"
            aria-label="Alan adının ülkelerini ara"
            onChange={(e) => setAranan(e.target.value)}
          />
          <span
            className="kova"
            data-ne="Son 7 günde her ülkeye çözülen farklı alan adı sayısı. Kural kararlarında kullanılmaz; kararlar her sorgunun kendi yanıtına göre verilir."
          >son 7 gün</span>
        </form>
      </div>

      {aramaSonucu && (
        <p className="empty-metin" id="alan-ulke-sonuc">
          {aramaSonucu.alan}:{' '}
          {aramaSonucu.ulkeler.length
            ? aramaSonucu.ulkeler.map((k) => `${bayrak(k)} ${ulkeAdi(k)}`).join(', ')
            : 'henüz görülmedi'}
        </p>
      )}

      <div className="tablewrap">
        <table className="grid">
          <thead>
            <tr>
              <th>Ülke</th>
              <th className="num">Alan adı</th>
            </tr>
          </thead>
          <tbody id="ulke-dagilim">
            {dagilim.length === 0 ? (
              <tr className="bos"><td colSpan={2}>Henüz ülke bilgisi yok.</td></tr>
            ) : (
              dagilim.map(({ ulke, alan_sayisi: alanSayisi }) => (
                <Fragment key={ulke}>
                  <tr className="tiklanir" aria-expanded={acik === ulke} onClick={() => ulkeSec(ulke)}>
                    <td>{bayrak(ulke)} {ulkeAdi(ulke)} <span className="kova">{ulke}</span></td>
                    <td className="num">{alanSayisi}</td>
                  </tr>
                  {acik === ulke && (
                    <tr>
                      <td colSpan={2}>
                        <ul className="ulke-alanlari">
                          {alanlar.map((a) => <li key={a}>{a}</li>)}
                        </ul>
                      </td>
                    </tr>
                  )}
                </Fragment>
              ))
            )}
          </tbody>
        </table>
      </div>
    </section>
  )
}
```

- [ ] **Step 3: Panel sekmesine yerleştir** — `ui/src/sekmeler/PanelSekmesi.jsx`

Import: `import UlkeDagilimi from '../bilesenler/UlkeDagilimi.jsx'`. `<CanliAkisTablosu ... />` bloğunun HEMEN ALTINA: `<UlkeDagilimi />`.

- [ ] **Step 4: Stil** — `ui/src/style.css` sonuna

```css
/* ------------------------------------------------------ ulke dagilimi */
#ulke-dagilim tr.tiklanir { cursor: pointer; }
#ulke-dagilim tr.tiklanir:hover td { background: var(--surface-2); }
.ulke-alanlari {
  list-style: none;
  margin: 0;
  padding: 4px 0;
  columns: 3 14em;
  font-family: var(--mono);
  font-size: 12px;
}
.ulke-arama input { min-width: 14em; }
```

- [ ] **Step 5: Derle**

Run: `npm --prefix ui run build 2>&1 | grep -E 'built in|rror'`
Expected: `✓ built in ...`, hata yok

- [ ] **Step 6: Commit**

```bash
git add ui/src/ webpanel/web/
git commit -m "ui: Panel'de Ulke dagilimi karti -- ulke basina alan sayisi, ulkenin alanlari, alan adi arama (spec GeoIP S2.8)"
```

---

### Task 14: Corefile + gerçek veritabanıyla uçtan uca doğrulama

**Files:**
- Modify: `Corefile`, `Corefile.test`
- Çalıştırma: session scratchpad'de Playwright sürücüsü (repoya girmez)

- [ ] **Step 1: Corefile'lara `ulke` bloğu**

`Corefile`'ın `.:53` bloğunda `bind` satırının altına:

```
    # ulke: GeoLite2 ulke veritabani -- kural motorunun istemci_ulke/
    # cevap_ulke kosullari ve kayittaki Ulke sutunu icin. MaxMind kimligi
    # yanindaki geoip.env'de; gunde bir "degisti mi" denetlenir.
    ulke {
        dosya GeoLite2-Country.mmdb
        guncelle 24h
    }
```

`Corefile.test`'te `bind 127.0.0.1` satırının altına aynı blok (yorumsuz).

- [ ] **Step 2: Canlı Redis profilini yedekle, CoreDNS'i başlat**

```bash
"/c/Program Files/Memurai/memurai-cli.exe" HGET dns:profiller varsayilan > "$SCRATCH/profil-yedek.json"
go build -o "$SCRATCH/coredns-geo.exe" . && "$SCRATCH/coredns-geo.exe" -conf Corefile.test   # arka planda
```

Expected (log):
- `[INFO] plugin/ulke: ulke veritabani yuklendi: ...GeoLite2-Country.mmdb`
- birkaç saniye içinde `[INFO] plugin/ulke: ulke veritabani guncellendi` (yerel dosya 21 Ağustos, uzak 29 Eylül).

Sonra `stat GeoLite2-Country.mmdb` dosya zamanının `2026-09-29 17:01:08 UTC` olduğunu göstermeli.

- [ ] **Step 3: Kuralları API'den yaz, NOT yasağını doğrula**

```bash
curl -s -o /dev/null -w "%{http_code}\n" -X POST -H 'Content-Type: application/json' http://127.0.0.1:8080/api/kurallar \
  --data '{"ad":"varsayilan","yonlendirmeler":[],"kurallar":[{"id":1,"ad":"ABD","aksiyon":"block","block_bicimi":"ZERO_IP","kosul":{"combinator":"and","rules":[{"field":"cevap_ulke","operator":"=","value":"US"}]}}]}'
curl -s -X POST -H 'Content-Type: application/json' http://127.0.0.1:8080/api/kurallar \
  --data '{"ad":"varsayilan","yonlendirmeler":[],"kurallar":[{"id":1,"ad":"x","aksiyon":"block","block_bicimi":"ZERO_IP","kosul":{"combinator":"and","not":true,"rules":[{"field":"cevap_ulke","operator":"=","value":"TR"}]}}]}'
```

Expected: ilki `200`. İkincisi 400 gövdesinde `ulke kosullari 'degil' altinda kullanilamaz`. İkinci istek reddedildiği için birinci profil aktif kalır.

- [ ] **Step 4: Gerçek engelleme ve kayıt**

```bash
go run ./tools/dnssonda 127.0.0.1:15353 google.com A
go run ./tools/dnssonda 127.0.0.1:15353 turkiye.gov.tr A
sleep 1
curl -s http://127.0.0.1:8080/api/sorgular | head -c 600; echo
curl -s http://127.0.0.1:8080/api/ulkeler; echo
curl -s "http://127.0.0.1:8080/api/alan-ulke?alan=google.com"; echo
```

Expected:
- `google.com` → `A 0.0.0.0`.
- `turkiye.gov.tr` → gerçek IP.
- `/api/sorgular`: google.com kaydında `"karar":"block"`, `"ulke":"US"`. turkiye.gov.tr'de `"ulke":"TR"`.
- `/api/ulkeler` US ve TR satırlarını içerir.
- `/api/alan-ulke` → `{"alan":"google.com","ulkeler":["US"]}`.

- [ ] **Step 5: Tarayıcı doğrulaması** — `$SCRATCH/pw/geo.mjs` (Playwright, `channel: 'chrome'`)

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
await sayfa.getByRole('tab', { name: 'DNS sorgu kuralları' }).click()
const satir = sayfa.locator('li.kural-satir').first()
await kontrol('kayitli US kurali agacta "US" secili gelir (kucuk harf gidis-donus)', async () => {
  await satir.locator('.kural-ac-kapa').click()
  const rule = satir.locator('.rule').first()
  if (await rule.locator('.rule-fields').inputValue() !== 'cevap_ulke') throw new Error('alan cevap_ulke degil')
  if (await rule.getByLabel('Değer').inputValue() !== 'US') throw new Error('secili deger US degil')
})
await kontrol('ulke listesi Turkce adlarla dolu, ipucu var', async () => {
  const rule = satir.locator('.rule').first()
  const n = await rule.getByLabel('Değer').locator('option').count()
  if (n < 200) throw new Error(`secenek sayisi ${n}`)
  const tr = await rule.getByLabel('Değer').locator('option[value="TR"]').textContent()
  if (!tr.includes('Türkiye')) throw new Error(`TR secenegi: ${tr}`)
  await rule.locator('.kova').waitFor()
})
await sayfa.getByRole('tab', { name: 'Panel', exact: true }).click()
await kontrol('canli akista google.com Ulke hucresi US', async () => {
  const s = sayfa.locator('#canli tr', { hasText: 'google.com' }).first()
  await s.waitFor({ timeout: 5000 })
  const hucre = (await s.locator('td').nth(8).innerText()).trim()
  if (!hucre.includes('US')) throw new Error(`ulke hucresi: ${hucre}`)
})
await kontrol('Ulke dagilimi karti US satiri ve tiklayinca google.com', async () => {
  const s = sayfa.locator('#ulke-dagilim tr.tiklanir', { hasText: 'US' }).first()
  await s.waitFor({ timeout: 5000 })
  await s.click()
  await sayfa.locator('.ulke-alanlari li', { hasText: 'google.com' }).waitFor({ timeout: 3000 })
})
await kontrol('alan adi aramasi', async () => {
  await sayfa.getByLabel('Alan adının ülkelerini ara').fill('google.com')
  await sayfa.getByLabel('Alan adının ülkelerini ara').press('Enter')
  const metin = await sayfa.locator('#alan-ulke-sonuc').innerText({ timeout: 3000 })
  if (!metin.includes('google.com')) throw new Error(metin)
})
await sayfa.screenshot({ path: 'geo-panel.png', fullPage: true })
console.log(sonuc.join('\n'))
console.log(hatalar.length ? 'SAYFA HATALARI: ' + hatalar.join(' | ') : 'sayfa hatasi yok')
await tarayici.close()
```

Run: `cd $SCRATCH/pw && node geo.mjs`
Expected: 5 PASS, "sayfa hatasi yok". Ekran görüntüsünde kart ve Ülke sütunu görünür.

- [ ] **Step 6: Profili geri yükle, CoreDNS'i kapat**

```bash
printf '%s' "$(cat "$SCRATCH/profil-yedek.json")" | "/c/Program Files/Memurai/memurai-cli.exe" -x HSET dns:profiller varsayilan
diff <("/c/Program Files/Memurai/memurai-cli.exe" HGET dns:profiller varsayilan) "$SCRATCH/profil-yedek.json" && echo "profil geri yuklendi"
```

Ardından CoreDNS sürecini durdur (PowerShell `Stop-Process`).

- [ ] **Step 7: Commit**

```bash
git add Corefile Corefile.test
git commit -m "GeoIP: Corefile'lara ulke blogu; gercek veritabaniyla uctan uca dogrulandi"
```

---

## Self-Review (bu plan yazılırken yapıldı)

**Spec kapsamı:**
- K1 → Task 7 (alanlar), 12 (panel).
- K2 → Task 8.
- K3/K4 → Task 7 semantik testleri.
- K5 → Task 10 (harita karar yolunda okunmaz; `kural` paketi `redis` harita fonksiyonlarını hiç çağırmıyor).
- K6 → Task 9 (arşiv aynı `CanliKayit`), 10, 11, 13.
- K7 → Task 3, 5, 6.
- §2.1 → Task 1. §2.2 → Task 4-6. §2.3 → Task 7. §2.4 → Task 7, 9. §2.5 → Task 2, 8. §2.6 → Task 9. §2.7 → Task 10-11. §2.8 → Task 12-13. §3 hata tablosu → Task 5, 6, 8 testleri. §4 test stratejisi → her görevin testleri + Task 14.
- §5 notları: not 1 → Task 8 `TestTembelYazanAltEklentininHataKoduYutulur`. Not 2 → Task 10 (`BudamaDongusu`, pipeline'da budama yok). Not 3 → Task 7 `TestAyristirUlkeYapragiNotAltindaReddedilir` + Task 14 Step 3. Not 4 → Task 2.

**Placeholder taraması:** "AYNEN"/"değişmez" denen yerler dosyada zaten var olan ve bu planda değişmeyen kodu işaret ediyor. Tüm yeni kod blokları tam. `$SCRATCH` oturumun scratchpad dizini.

**Tip tutarlılığı:**
- `geoflag.Varsayilan()` / `Yuklu()` / `MesajUlkeleri` / `SonDegisim`: Task 1-3 ↔ 5, 6, 8, 9 aynı imzalar.
- `envdosya.Oku(yol) (map[string]string, error)`: Task 4 ↔ 6.
- `QueryContext.IstemciUlke/CevapUlkeleri/CevapCozuldu`: Task 7 ↔ 8, 9.
- `CanliKayit.Ulke/IstemciUlke`: Task 9 ↔ 10.
- `redis.UlkeOkuyucu`, `UlkeSayisi{Ulke, AlanSayisi}`: Task 10 ↔ 11.
- JSON `ulke`/`alan_sayisi`/`ulkeler`: Task 10-11 ↔ 12-13.

**Bilinçli dışarıda bırakılanlar:**
- `dns:alan_ulke` budanmaz (spec §2.7 "bilinen ödünç").
- Terminal satırına (`satirYaz`) ülke eklenmez: panelde ve arşivde var.
- UI birim testi yok (ui/ test çalıştırıcısı yok). Davranış Task 14 tarayıcı adımında doğrulanır.

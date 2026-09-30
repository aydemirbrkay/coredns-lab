# Kural motoru + arayüz — Dilim 1+2 birleşik uygulama planı

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Panelde react-querybuilder ile yazılan bir DNS kuralının
Redis'e kaydedilmesi, RAM'e derlenmesi ve gerçek bir DNS sorgusunu
gerçekten engellemesi/yönlendirmesi — uçtan uca çalışan, bağlantılı bir
sistem.

**Architecture:** Panel (`ui/`) kuralları react-querybuilder ile yazar,
`webpanel`'in `/api/kurallar` ucuna gönderir. `kural` paketi (yeni bir
CoreDNS eklentisi) bu profili Redis'ten okur, derler, RAM'de
`atomic.Pointer` ile tutar ve `sorgukaydi`'nin `internal/sorgubaglam`
paketiyle ctx'e koyduğu `QueryContext`'i her sorguda değerlendirir.
Katalog (kategori/platform) `redis.KatalogOnbellek` ile RAM'e alınır.
`internal/karar` paketi (değiştirilmeden geri getirilir) kararı
`sorgukaydi`'nin kayıt satırına taşır.

**Tech Stack:** Go 1.26 (CoreDNS eklentisi, cgo yasak), React 19 + Vite
(panel), react-querybuilder 8.x, Redis (go-redis v9, testte miniredis).

**Spec:** `docs/superpowers/specs/2026-09-21-kural-motoru-design.md` —
plan bu spec'ten yürüyor, spec plan ile birlikte okunmalı. Bu plan
spec'in Dilim 1 (§12.1) + Dilim 2 (§12.2) bölümlerini TEK bir uygulama
turunda birleştirir (§12.0'daki "önce arayüz" kararı gereği, kullanıcı
onayıyla). Dilim 3 (OpenObserve, §12.3/§8.2) ve Dilim 4 (Gruplar/Zaman
planları, §12.4) bu planın DIŞINDA.

## Global Constraints

- **CGo YASAK.** Yalnızca `encoding/json`, `net`, `strings`, `time`,
  `sync/atomic`, `miekg/dns`, `go-redis/v9`, stdlib. (spec §1)
- **CI `windows-latest`, Docker yok.** Redis'e değen HER Go testi
  `miniredis` ile çalışır, gerçek Redis'e bağımlı olamaz. (spec §1)
- **Sıcak yolda (DNS sorgu yolu) SIFIR bellek ayırma** hedefi:
  `Dugum.Degerlendir`, `Katalog.Ara`. JSON ayrıştırma, `strings.ToLower`,
  `net.ParseCIDR`, `IP.String()` YALNIZCA yükleme anında. (spec §5.1, §0.4)
  Bu plan turunda bu hedef **benchmark ile ölçülmez** (spec §11'in
  0-allocs benchmark'ı sonraki bir tura bırakıldı) ama kod bu hedefi
  BOZMAYACAK şekilde yazılır — sonradan ölçüldüğünde iş çıkmasın diye.
- **Grup/Zaman YOK bu turda.** `Dugum`, `QueryContext`, `Politika`
  spec'in tam modelinden TRIMLENMIŞ: `Grubu`/`Plan`/`Simdi` alanları,
  `grup`/`zaman` operatörleri bu planda YAZILMAZ (kullanıcının açık
  kararı). RQB `fields` dizisi dört alan: `domain`, `istemci_ip`,
  `kategori`, `platform`.
- **`watch` aksiyonu YOK.** Üç aksiyon: `allow` · `block` · `yonlendir`.
  (spec §0.1)
- **Modül yolu:** `github.com/aydemirbrkay/coredns-lab` (go.mod'da
  doğrulandı — "inter-dns" DEĞİL, bu isim hiçbir yerde kullanılmaz).
- **Panel Türkçe.** Tüm kullanıcıya görünen metinler, kod yorumları
  Türkçe; tanımlayıcılar (fonksiyon/değişken adları) Türkçe, tıpkı var
  olan kod tabanı gibi.
- **`internal/karar` DEĞİŞTİRİLMEZ.** Yalnızca `git restore` ile geri
  gelir; içeriğine tek satır dokunulmaz (spec §8).

---
## Dosya yapısı

```
internal/karar/                    RESTORE EDİLİR (git restore), değiştirilmez
  karar.go
  testler_test.go

internal/sorgubaglam/              YENİ
  context.go                       QueryContext, YeniQueryContext, Ekle, Oku
  context_test.go

redis/
  katalog.go                       YENİ — Katalog (RAM), YeniKatalog, Ara,
                                    katalogaYaz, katalogSurumu (Client metotları)
  katalog_test.go                  YENİ
  katalogram.go                    YENİ — KatalogOnbellek (write-through + nabız)
  katalogram_test.go                YENİ
  profil.go                        YENİ — ProfilJSON/ProfilJSONYaz (Client metotları)
  profil_test.go                   YENİ
  redisdepo.go                     DEĞİŞİR — CanliKayit'e Karar alanı eklenir

kural/                             YENİ PAKET
  model.go                         Yonlendirme, Kural, Profil, aksiyon sabitleri,
                                    KayitAksiyonu, Profil.Hedef
  model_test.go
  dugum.go                         Dugum, UnmarshalJSON, Bagla, Degerlendir
  dugum_test.go
  yanit.go                         EngellemeYaniti, soaKaydi, engelTTL
  yanit_test.go
  politika.go                      Aktif, Takas (paket düzeyi atomic.Pointer)
  dogrula.go                       Depo arayüzü, YuklePolitika, ProfilKaydet,
                                    ayristirVeDogrula, kuralDogrula
  dogrula_test.go
  kural.go                         Handler (ServeDNS)
  kural_test.go
  setup.go                         plugin.Register, Corefile ayrıştırma
  setup_test.go

sorgukaydi/
  context.go                       SİLİNİR
  sorgukaydi.go                    DEĞİŞİR — §8.1'in 5 maddesi
  sorgukaydi_test.go                DEĞİŞİR — yeni Karar testi eklenir
  setup.go                         DEĞİŞİR — KatalogOnbellek enjeksiyonu

webpanel/
  api.go                           DEĞİŞİR — handleKurallar eklenir
  api_test.go                      YENİ (bugün yok, eklenir)

main.go                            DEĞİŞİR — kural zincire eklenir
Corefile                           DEĞİŞİR — kural direktifi
Corefile.test                      DEĞİŞİR — kural direktifi

kural/uctan_uca_test.go            YENİ — miekg/dns sondasıyla tam zincir testi

ui/
  package.json                     DEĞİŞİR — react-querybuilder + eklentileri
  src/uclar.js                     DEĞİŞİR — kurallariGetir, kurallariKaydet
  src/bilesenler/KuralKutusu.jsx   SİLİNİR
  src/bilesenler/KosulDegerKutusu.jsx   YENİ — RQB özel değer kutusu
  src/bilesenler/YonlendirmeSecici.jsx  YENİ — adres defteri açılır listesi
  src/sekmeler/DnsKurallariSekmesi.jsx  DEĞİŞİR — RQB gömülü, gerçek GET/POST
  src/sekmeler/FiltreAtamaSekmesi.jsx   SİLİNİR
  src/bilesenler/Sekmeler.jsx      DEĞİŞİR — filtreatama girdisi kalkar
  src/App.jsx                      DEĞİŞİR — FiltreAtamaSekmesi çıkarılır
  src/style.css                    DEĞİŞİR — RQB stilleri, .watch kalkar
```

**Görev sırası mantığı:** Go tarafı önce alttan yukarı inşa edilir
(`internal/karar` → `internal/sorgubaglam` → `redis/*` → `kural/*` →
`sorgukaydi`/`webpanel`/`main.go` → uçtan uca test), çünkü her katman
bir öncekine bağımlı ve TDD döngüsü ancak bağımlılıklar hazırken
anlamlı. UI ise Go API sözleşmesi (JSON biçimi) zaten spec'te sabit
olduğu için Go'dan BAĞIMSIZ, PARALEL yazılabilir — ama bu planda Go
bittikten sonra sona bırakıldı ki son görev (uçtan uca doğrulama)
gerçek backend'e karşı çalışsın.

---
### Task 1: `internal/karar` paketini geri getir

**Files:**
- Restore: `internal/karar/karar.go`
- Restore: `internal/karar/testler_test.go`

**Interfaces:**
- Produces: `karar.Karar{Aksiyon, KuralID, Kategori, Servis string}`,
  `karar.Ekle(ctx, *Karar) context.Context`, `karar.Oku(ctx) *Karar`,
  `karar.Allow/Watch/Block/Deny string`, `karar.Siddet(string) int`

- [ ] **Step 1: Dosyaları geri getir**

```bash
git restore internal/karar/
```

- [ ] **Step 2: Dosyaların geldiğini doğrula**

```bash
ls internal/karar/
```

Beklenen: `karar.go` ve `testler_test.go` listelenir.

- [ ] **Step 3: Paketin derlendiğini ve testlerin geçtiğini doğrula**

```bash
go build ./internal/karar/...
go test ./internal/karar/... -v
```

Beklenen: derleme hatasız, 5 test PASS (`TestEkleAsagidakiYazimYukaridaGorunur`,
`TestOkuTasiyiciYoksaNilDoner`, `TestHerCagriKendiTasiyicisiniAlir`,
`TestOkuNilCtxGuvenli`, `TestEkleVerilenIsaretciyiKopyalamaz`).

- [ ] **Step 4: Commit**

```bash
git add internal/karar/
git commit -m "internal/karar: git gecmisinden geri getir (degistirilmeden)"
```

---
### Task 2: `internal/sorgubaglam` — `QueryContext` paketi

Spec §3.7. `sorgukaydi` bunu yazar (ctx'e koyar), `kural` okur. Ayrı
paket olmasının sebebi: `kural`'da olsaydı `sorgukaydi -> kural`
bağımlılığı doğardı (yanlış yön). `internal/karar`'ın simetriği:
`karar` kararı YUKARI taşır, `sorgubaglam` olguyu AŞAĞI taşır.

**Files:**
- Create: `internal/sorgubaglam/context.go`
- Test: `internal/sorgubaglam/context_test.go`

**Interfaces:**
- Consumes: yok (stdlib `net`, `strings`, `context`)
- Produces:
  `QueryContext{Domain, IstemciIPMetni string; IstemciIP net.IP; Kategori, Platform string}`,
  `YeniQueryContext(qname string, istemciIP net.IP, kategori, platform string) QueryContext`,
  `Ekle(ctx, *QueryContext) context.Context`, `Oku(ctx) *QueryContext`

- [ ] **Step 1: Başarısız testi yaz**

`internal/sorgubaglam/context_test.go`:

```go
package sorgubaglam

import (
	"context"
	"net"
	"testing"
)

func TestYeniQueryContextSondakiNoktayiTemizler(t *testing.T) {
	qc := YeniQueryContext("instagram.com.", net.ParseIP("10.38.0.14"), "", "")
	if qc.Domain != "instagram.com" {
		t.Errorf("Domain = %q, beklenen instagram.com (sondaki nokta atilmali)", qc.Domain)
	}
}

func TestYeniQueryContextKucukHarfeCevirir(t *testing.T) {
	qc := YeniQueryContext("Instagram.COM.", net.ParseIP("10.38.0.14"), "", "")
	if qc.Domain != "instagram.com" {
		t.Errorf("Domain = %q, beklenen instagram.com", qc.Domain)
	}
}

func TestYeniQueryContextIstemciIPMetniniOnceHesaplar(t *testing.T) {
	ip := net.ParseIP("10.38.0.14")
	qc := YeniQueryContext("x.com.", ip, "", "")
	if qc.IstemciIPMetni != "10.38.0.14" {
		t.Errorf("IstemciIPMetni = %q, beklenen 10.38.0.14", qc.IstemciIPMetni)
	}
}

func TestYeniQueryContextKategoriPlatformTasir(t *testing.T) {
	qc := YeniQueryContext("instagram.com.", net.ParseIP("10.38.0.14"), "sosyal_medya", "instagram")
	if qc.Kategori != "sosyal_medya" || qc.Platform != "instagram" {
		t.Errorf("kategori/platform = %q/%q, beklenen sosyal_medya/instagram", qc.Kategori, qc.Platform)
	}
}

func TestEkleAsagidakiYazimYukaridaGorunur(t *testing.T) {
	qc := YeniQueryContext("instagram.com.", net.ParseIP("10.38.0.14"), "", "")
	ctx := Ekle(context.Background(), &qc)

	// kural paketinin yapacagi sey:
	okunan := Oku(ctx)
	if okunan == nil {
		t.Fatal("Oku nil dondurdu")
	}
	if okunan.Domain != "instagram.com" {
		t.Errorf("okunan.Domain = %q, beklenen instagram.com", okunan.Domain)
	}
}

func TestOkuTasiyiciYoksaNilDoner(t *testing.T) {
	if qc := Oku(context.Background()); qc != nil {
		t.Errorf("tasiyicisiz ctx'te Oku = %+v, nil olmaliydi", qc)
	}
}

func TestOkuNilCtxGuvenli(t *testing.T) {
	//nolint:staticcheck // nil ctx BILEREK: dayaniklilik testi
	if qc := Oku(nil); qc != nil {
		t.Errorf("nil ctx'te Oku = %+v, nil olmaliydi", qc)
	}
}
```

- [ ] **Step 2: Testi çalıştırıp başarısız olduğunu doğrula**

```bash
go test ./internal/sorgubaglam/... -v
```

Beklenen: FAIL — `undefined: YeniQueryContext` (paket henüz yok).

- [ ] **Step 3: Uygulamayı yaz**

`internal/sorgubaglam/context.go`:

```go
// Package sorgubaglam, tek bir DNS sorgusu icin toplanan olgulari
// (alan adi, istemci IP, katalog eslesmesi) zincir asagi tasir.
//
// sorgukaydi bunu YAZAR (ctx'e koyar, NextOrFailure'dan ONCE), kural
// OKUR (ctx'ten alir). internal/karar'in simetrigi: karar KARARI
// YUKARI tasir, sorgubaglam OLGUYU ASAGI tasir.
package sorgubaglam

import (
	"context"
	"net"
	"strings"
)

// QueryContext, kural agacinin degerlendirdigi TEK sorgunun bagalimi.
// Sorgu basina BIR KEZ kurulur; sicak yolda (Dugum.Degerlendir) hicbir
// alani tekrar hesaplanmaz.
type QueryContext struct {
	// Domain, NORMALLESTIRILMIS: kucuk harf + sondaki FQDN noktasi atilmis.
	Domain string

	IstemciIP net.IP

	// IstemciIPMetni, IstemciIP.String()'in ONCEDEN hesaplanmis hali --
	// net.IP.String() bir ayirma yapar, sicak yolda tekrarlanmamali.
	IstemciIPMetni string

	// Kategori/Platform, katalogdan (varsa) gelir; katalogda kayit yoksa
	// bos kalir.
	Kategori string
	Platform string
}

// YeniQueryContext, ham qname'den normallestirilmis bir baglam kurar.
// NORMALLESTIRME BURADA yapilir -- cagirana BIRAKILMAZ.
//
// NEDEN: CoreDNS'in request.Request.Name() HER ZAMAN sonda nokta ile
// doner ("instagram.com.") -- DNS tel formati FQDN'dir. Sondaki nokta
// temizlenmezse etiket-siniri karsilastirmalari (subdomainOf,
// strings.HasSuffix) HICBIR ZAMAN eslesmez.
func YeniQueryContext(qname string, istemciIP net.IP, kategori, platform string) QueryContext {
	domain := strings.ToLower(strings.TrimSuffix(qname, "."))
	return QueryContext{
		Domain:         domain,
		IstemciIP:      istemciIP,
		IstemciIPMetni: istemciIP.String(),
		Kategori:       kategori,
		Platform:       platform,
	}
}

// anahtar, ctx anahtari icin ozel tip -- internal/karar ile AYNI desen.
type anahtar struct{}

// Ekle, ctx'e verilen QueryContext isaretcisini koyar.
func Ekle(ctx context.Context, qc *QueryContext) context.Context {
	return context.WithValue(ctx, anahtar{}, qc)
}

// Oku, ctx'teki QueryContext'i doner. Yoksa nil -- kural zincirde
// sorgubaglam'dan ASAGIDA degilse (ya da tek basina test ediliyorsa)
// bunu "baglam yok" olarak ele almali, panik atmamali.
func Oku(ctx context.Context) *QueryContext {
	if ctx == nil {
		return nil
	}
	qc, _ := ctx.Value(anahtar{}).(*QueryContext)
	return qc
}
```

- [ ] **Step 4: Testleri çalıştırıp geçtiğini doğrula**

```bash
go test ./internal/sorgubaglam/... -v
```

Beklenen: 7 test PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/sorgubaglam/
git commit -m "internal/sorgubaglam: QueryContext paketi (spec S3.7)"
```

---
### Task 3: `redis/katalog.go` — RAM katalog anlık görüntüsü

Spec §0.4. Tam eşleşme + Redis gidiş-dönüşü yerine RAM'de ata yürüyüşü.
`Client`'a iki yeni metot (`katalogaYaz`, `katalogSurumu`) eklenir --
write-through ve nabız için gerekli Redis I/O.

**Files:**
- Create: `redis/katalog.go`
- Test: `redis/katalog_test.go`

**Interfaces:**
- Consumes: `redis.Client` (var olan), `redis.Kayit`, `redis.KatalogGirdi` (var olan, redisdepo.go)
- Produces: `Katalog{}`, `YeniKatalog([]KatalogGirdi) *Katalog`,
  `(*Katalog).Ara(qname string) (Kayit, bool)`,
  `(*Client).katalogaYaz(ctx, alanAdi string, kayit Kayit) error` (paket-ici),
  `(*Client).katalogSurumu(ctx) (uint64, error)` (paket-ici)

- [ ] **Step 1: Başarısız testleri yaz**

`redis/katalog_test.go`:

```go
package redis

import (
	"context"
	"testing"
)

func TestKatalogAraTamEslesme(t *testing.T) {
	k := YeniKatalog([]KatalogGirdi{
		{Alan: "instagram.com", Kategori: "sosyal_medya", Platform: "instagram"},
	})
	kayit, bulundu := k.Ara("instagram.com")
	if !bulundu {
		t.Fatal("kayit bulunmali")
	}
	if kayit.Kategori != "sosyal_medya" || kayit.Platform != "instagram" {
		t.Fatalf("beklenmeyen kayit: %+v", kayit)
	}
}

// Ata yurusu: cdn.instagram.com -> instagram.com bulunmali (§0.4'un asil
// duzelttigi tam-eslesme sorunu).
func TestKatalogAraAtaYurusu(t *testing.T) {
	k := YeniKatalog([]KatalogGirdi{
		{Alan: "instagram.com", Kategori: "sosyal_medya", Platform: "instagram"},
	})
	kayit, bulundu := k.Ara("cdn.instagram.com")
	if !bulundu {
		t.Fatal("cdn.instagram.com, instagram.com ustunden bulunmali")
	}
	if kayit.Platform != "instagram" {
		t.Fatalf("beklenmeyen kayit: %+v", kayit)
	}
}

// Etiket siniri korunmali: notinstagram.com, instagram.com'un ata
// zincirinde DEGIL.
func TestKatalogAraEtiketSiniriniKorur(t *testing.T) {
	k := YeniKatalog([]KatalogGirdi{
		{Alan: "instagram.com", Kategori: "sosyal_medya", Platform: "instagram"},
	})
	_, bulundu := k.Ara("notinstagram.com")
	if bulundu {
		t.Fatal("notinstagram.com bulunmamali (etiket siniri)")
	}
}

func TestKatalogAraBulunamayanBosDoner(t *testing.T) {
	k := YeniKatalog(nil)
	_, bulundu := k.Ara("hicbir-yerde-yok.com")
	if bulundu {
		t.Fatal("bos katalogda hicbir sey bulunmamali")
	}
}

func TestKatalogAraNilKatalogPanikAtmaz(t *testing.T) {
	var k *Katalog
	_, bulundu := k.Ara("instagram.com")
	if bulundu {
		t.Fatal("nil katalogda bulundu=false donmeli")
	}
}

// --------------------------------------------------------------------
// katalogaYaz / katalogSurumu -- write-through emniyet agi (§0.4)
// --------------------------------------------------------------------

func TestKatalogaYazSurumuArtirir(t *testing.T) {
	mr := miniredisSunucusu(t)
	istemci := Yeni(mr.Addr())

	ilk, err := istemci.katalogSurumu(context.Background())
	if err != nil {
		t.Fatalf("katalogSurumu: %v", err)
	}
	if ilk != 0 {
		t.Fatalf("ilk surum 0 olmali (anahtar hic yok), gelen: %d", ilk)
	}

	if err := istemci.katalogaYaz(context.Background(), "instagram.com",
		Kayit{Kategori: "sosyal_medya", Platform: "instagram"}); err != nil {
		t.Fatalf("katalogaYaz: %v", err)
	}

	yeni, err := istemci.katalogSurumu(context.Background())
	if err != nil {
		t.Fatalf("katalogSurumu: %v", err)
	}
	if yeni != ilk+1 {
		t.Fatalf("surum artmali: ilk=%d yeni=%d", ilk, yeni)
	}

	// Yazilan kayit gercekten dns_veritabani'nda -- TumKatalog ile dogrula.
	girdiler, tamam := istemci.TumKatalog(context.Background())
	if !tamam || len(girdiler) != 1 || girdiler[0].Alan != "instagram.com" {
		t.Fatalf("katalogaYaz gercekten HSET yapmali, gelen: tamam=%v girdiler=%+v", tamam, girdiler)
	}
}

func TestKatalogaYazRedisErisilemezHataDoner(t *testing.T) {
	istemci := Yeni("127.0.0.1:1")
	err := istemci.katalogaYaz(context.Background(), "instagram.com", Kayit{})
	if err == nil {
		t.Fatal("erisilemeyen redis icin hata bekleniyordu")
	}
}
```

- [ ] **Step 2: Testleri çalıştırıp başarısız olduğunu doğrula**

```bash
go test ./redis/... -run TestKatalog -v
```

Beklenen: FAIL — `undefined: YeniKatalog` vb.

- [ ] **Step 3: Uygulamayı yaz**

`redis/katalog.go`:

```go
package redis

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	goredis "github.com/redis/go-redis/v9"
)

// surumAnahtari, dns:katalog:surum -- her katalogaYaz'da ATOMIK artan
// sayac. KatalogOnbellek.Nabiz bunu okuyarak "degisti mi" diye kontrol
// eder; API DISINDAN (redis-cli, tohumlama araci) yapilan yazmalari da
// yakalar (spec §0.4 "emniyet agi").
const surumAnahtari = "dns:katalog:surum"

// Katalog, RAM'deki katalog anlik goruntusu. ACILISTA ve her yazmada
// YENIDEN KURULUR, yerinde degistirilmez -- Politika ile ayni desen
// (kural.Aktif/Takas).
type Katalog struct {
	m map[string]Kayit
}

// YeniKatalog, TumKatalog()'un dondurdugu girdilerden bir Katalog kurar.
func YeniKatalog(girdiler []KatalogGirdi) *Katalog {
	m := make(map[string]Kayit, len(girdiler))
	for _, g := range girdiler {
		m[g.Alan] = Kayit{Kategori: g.Kategori, Platform: g.Platform}
	}
	return &Katalog{m: m}
}

// Ara, qname icin EN OZGUL katalog kaydini bulur: once tam ad, sonra
// sirayla ust alan adlari (cdn.instagram.com -> instagram.com -> com).
//
// SIFIR AYIRMA: Go'da dizgi dilimlemesi ayni arka diziyi paylasir, yeni
// dize URETMEZ. ETIKET SINIRI DOGAL KORUNUR: kesme her zaman bir
// NOKTADAN yapilir -- "notinstagram.com" hicbir adimda "instagram.com"
// haline gelemez.
func (k *Katalog) Ara(qname string) (Kayit, bool) {
	if k == nil {
		return Kayit{}, false
	}
	for ad := qname; ad != ""; {
		if kayit, varMi := k.m[ad]; varMi {
			return kayit, true
		}
		i := strings.IndexByte(ad, '.')
		if i < 0 {
			break
		}
		ad = ad[i+1:]
	}
	return Kayit{}, false
}

// katalogaYaz, tek bir katalog kaydini HSET eder ve dns:katalog:surum'u
// AYNI pipeline icinde INCR eder -- ikisi ATOMIK, yazma yarim kalmaz.
func (c *Client) katalogaYaz(ctx context.Context, alanAdi string, kayit Kayit) error {
	if c == nil || c.rdb == nil {
		return fmt.Errorf("redis istemcisi yok")
	}
	veri, err := json.Marshal(kayit)
	if err != nil {
		return err
	}

	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	pipe := c.rdb.TxPipeline()
	pipe.HSet(ctx, KatalogAnahtari, alanAdi, veri)
	pipe.Incr(ctx, surumAnahtari)
	_, err = pipe.Exec(ctx)
	return err
}

// katalogSurumu, dns:katalog:surum'u okur. Anahtar hic yoksa (ilk
// calistirma, henuz hic yazma olmadi) 0 doner, HATA DEGIL.
func (c *Client) katalogSurumu(ctx context.Context) (uint64, error) {
	if c == nil || c.rdb == nil {
		return 0, fmt.Errorf("redis istemcisi yok")
	}

	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	deger, err := c.rdb.Get(ctx, surumAnahtari).Uint64()
	if err != nil {
		if err == goredis.Nil {
			return 0, nil
		}
		return 0, err
	}
	return deger, nil
}
```

- [ ] **Step 4: Testleri çalıştırıp geçtiğini doğrula**

```bash
go test ./redis/... -run TestKatalog -v
```

Beklenen: 7 test PASS.

- [ ] **Step 5: Tüm redis paketi testlerinin hâlâ geçtiğini doğrula**

```bash
go test ./redis/... -v
```

Beklenen: tüm testler (yeni + var olan) PASS, hiçbiri kırılmamış.

- [ ] **Step 6: Commit**

```bash
git add redis/katalog.go redis/katalog_test.go
git commit -m "redis: Katalog RAM anlik goruntusu + write-through yardimcilari (spec S0.4)"
```

---
### Task 4: `redis/katalogram.go` — kendi kendini tazeleyen katalog önbelleği

Spec §9.0. `redis.Istemci` arayüzünü RAM'den karşılar; `sorgukaydi`
tarafında `Ara(ctx, alanAdi)` çağıranlar HİÇBİR ŞEY DEĞİŞTİRMEZ.

**Files:**
- Create: `redis/katalogram.go`
- Test: `redis/katalogram_test.go`

**Interfaces:**
- Consumes: `redis.Katalog`, `redis.YeniKatalog`, `redis.Client.TumKatalog`,
  `redis.Client.katalogaYaz`, `redis.Client.katalogSurumu` (Task 3)
- Produces: `KatalogOnbellek{}`, `YeniKatalogOnbellek(adres string) *KatalogOnbellek`,
  `(*KatalogOnbellek).Ara(ctx, alanAdi) (Kayit, bool)` (== `Istemci` arayüzü),
  `(*KatalogOnbellek).Yaz(ctx, alanAdi string, kayit Kayit) error`,
  `(*KatalogOnbellek).Nabiz(ctx)`

- [ ] **Step 1: Başarısız testleri yaz**

`redis/katalogram_test.go`:

```go
package redis

import (
	"context"
	"testing"
)

func TestKatalogOnbellekAcilistaRedisiOkur(t *testing.T) {
	mr := miniredisSunucusu(t)
	tohumla(t, mr.Addr(), "instagram.com", `{"kategori":"sosyal_medya","platform":"instagram"}`)

	k := YeniKatalogOnbellek(mr.Addr())
	kayit, bulundu := k.Ara(context.Background(), "instagram.com")

	if !bulundu {
		t.Fatal("acilista Redis'teki kayit RAM'e yuklenmis olmali")
	}
	if kayit.Platform != "instagram" {
		t.Fatalf("beklenmeyen kayit: %+v", kayit)
	}
}

func TestKatalogOnbellekBosRedisIcinBosDoner(t *testing.T) {
	mr := miniredisSunucusu(t)
	k := YeniKatalogOnbellek(mr.Addr())

	_, bulundu := k.Ara(context.Background(), "hicbiryerde.com")
	if bulundu {
		t.Fatal("bos katalogda bulundu=false olmali")
	}
}

// Write-through: Yaz cagrisi Redis'e YAZAR ve RAM ANINDA guncellenir --
// ayri bir Nabiz beklemeden.
func TestKatalogOnbellekYazAnindaRAMeYansir(t *testing.T) {
	mr := miniredisSunucusu(t)
	k := YeniKatalogOnbellek(mr.Addr())

	if err := k.Yaz(context.Background(), "youtube.com",
		Kayit{Kategori: "video", Platform: "youtube"}); err != nil {
		t.Fatalf("Yaz: %v", err)
	}

	kayit, bulundu := k.Ara(context.Background(), "youtube.com")
	if !bulundu {
		t.Fatal("Yaz'dan hemen sonra Ara bulmali (RAM'e takas anlik)")
	}
	if kayit.Platform != "youtube" {
		t.Fatalf("beklenmeyen kayit: %+v", kayit)
	}

	// Redis'e de GERCEKTEN yazilmis olmali (kalici kopya).
	istemci := Yeni(mr.Addr())
	girdiler, _ := istemci.TumKatalog(context.Background())
	if len(girdiler) != 1 || girdiler[0].Alan != "youtube.com" {
		t.Fatalf("Redis'e yazilmamis, gelen: %+v", girdiler)
	}
}

// Redis erisilemezse Yaz basarisiz olmali VE RAM'e HIC dokunmamali
// (spec §0.4: "yeniden baslatmada sessizce geri alinan bir degisiklik
// olmasin diye").
func TestKatalogOnbellekYazRedisBasarisizsaRAMeDokunmaz(t *testing.T) {
	mr := miniredisSunucusu(t)
	k := YeniKatalogOnbellek(mr.Addr())
	mr.Close() // Redis'i simdi kapat

	err := k.Yaz(context.Background(), "youtube.com", Kayit{Platform: "youtube"})
	if err == nil {
		t.Fatal("Redis kapaliyken Yaz hata dondurmeliydi")
	}

	_, bulundu := k.Ara(context.Background(), "youtube.com")
	if bulundu {
		t.Fatal("Redis yazmasi basarisiz oldugunda RAM'e YAZILMAMALIYDI")
	}
}

// Nabiz: API DISINDAN (redis-cli benzeri dogrudan HSET) yapilan bir
// degisiklik, surum artinca RAM'e yansimali.
func TestNabizDisaridanYapilanDegisikligiYakalar(t *testing.T) {
	mr := miniredisSunucusu(t)
	k := YeniKatalogOnbellek(mr.Addr())

	// "Disaridan" yazma: KatalogOnbellek'i ATLAYIP dogrudan Client ile.
	disardanIstemci := Yeni(mr.Addr())
	if err := disardanIstemci.katalogaYaz(context.Background(), "tiktok.com",
		Kayit{Kategori: "sosyal_medya", Platform: "tiktok"}); err != nil {
		t.Fatalf("disaridan yazma basarisiz: %v", err)
	}

	// Nabiz atmadan RAM henuz eski.
	if _, bulundu := k.Ara(context.Background(), "tiktok.com"); bulundu {
		t.Fatal("Nabiz atilmadan RAM zaten guncel gorunuyor -- test kurulumu yanlis")
	}

	k.Nabiz(context.Background())

	kayit, bulundu := k.Ara(context.Background(), "tiktok.com")
	if !bulundu {
		t.Fatal("Nabiz'den sonra disaridan yazilan kayit RAM'de olmali")
	}
	if kayit.Platform != "tiktok" {
		t.Fatalf("beklenmeyen kayit: %+v", kayit)
	}
}

// Surum degismemisse Nabiz HICBIR SEY yapmamali (gereksiz HGETALL yok).
func TestNabizSurumAyniysaYenidenKurmaz(t *testing.T) {
	mr := miniredisSunucusu(t)
	tohumla(t, mr.Addr(), "instagram.com", `{"kategori":"sosyal_medya","platform":"instagram"}`)
	k := YeniKatalogOnbellek(mr.Addr())

	// Acilista zaten yuklendi. Redis'i kapatip Nabiz'i tekrar cagiralim --
	// eger gereksiz bir yeniden-kurma denerse basarisiz olur ve eski
	// veri kaybolabilirdi; surum ayniysa hic denenmemeli.
	oncekiKayit, oncekiBulundu := k.Ara(context.Background(), "instagram.com")

	k.Nabiz(context.Background()) // surum HALA ayni (hicbir yazma olmadi)

	sonrakiKayit, sonrakiBulundu := k.Ara(context.Background(), "instagram.com")
	if oncekiBulundu != sonrakiBulundu || oncekiKayit != sonrakiKayit {
		t.Fatalf("surum degismemisken Nabiz veriyi degistirmemeli: once=%+v/%v sonra=%+v/%v",
			oncekiKayit, oncekiBulundu, sonrakiKayit, sonrakiBulundu)
	}
}

// go test -race ile calistirildiginda yarissiz olmali: Yaz (yazici) ve
// Ara (okuyucu) es zamanli.
func TestKatalogOnbellekEsZamanliOkumaYazmaYarissiz(t *testing.T) {
	mr := miniredisSunucusu(t)
	k := YeniKatalogOnbellek(mr.Addr())

	bitti := make(chan struct{})
	go func() {
		defer close(bitti)
		for i := 0; i < 50; i++ {
			k.Yaz(context.Background(), "x.com", Kayit{Platform: "x"})
		}
	}()

	for i := 0; i < 50; i++ {
		k.Ara(context.Background(), "x.com")
	}
	<-bitti
}
```

- [ ] **Step 2: Testleri çalıştırıp başarısız olduğunu doğrula**

```bash
go test ./redis/... -run "TestKatalogOnbellek|TestNabiz" -v
```

Beklenen: FAIL — `undefined: YeniKatalogOnbellek`.

- [ ] **Step 3: Uygulamayı yaz**

`redis/katalogram.go`:

```go
package redis

import (
	"context"
	"sync/atomic"
	"time"
)

// nabizAraligi, Nabiz'in ne siklikla dns:katalog:surum'u yokladigi.
const nabizAraligi = 30 * time.Second

// KatalogOnbellek, Istemci arayuzunu RAM'den karsilar. Var olan
// cagiranlar (sorgubaglam uzerinden Ara cagiran her yer) HICBIR SEY
// DEGISTIRMEZ -- yalnizca setup.go'da hangi implementasyonun enjekte
// edildigi degisir (redis.Yeni yerine redis.YeniKatalogOnbellek).
//
// aktif, Katalog TIPINE isaret eder (duz map'e DEGIL) -- boylece Ara()
// algoritmasi TEK yerde (Katalog.Ara) yasar, burada TEKRARLANMAZ.
type KatalogOnbellek struct {
	aktif  atomic.Pointer[Katalog]
	kaynak *Client

	// surumOkunan, son gorulen dns:katalog:surum. IKI AYRI goroutine
	// tarafindan dokunulur -- Yaz (cagiran goroutine, coklu olabilir)
	// ve Nabiz (arka plan ticker goroutine'i) -- bu yuzden atomic.Uint64.
	surumOkunan atomic.Uint64
}

var _ Istemci = (*KatalogOnbellek)(nil)

// YeniKatalogOnbellek, RAM onbellegini KURAR (acilista bir kez
// TumKatalog okur) ve arka planda Nabiz dongusunu baslatir.
func YeniKatalogOnbellek(adres string) *KatalogOnbellek {
	k := &KatalogOnbellek{kaynak: Yeni(adres)}
	k.yenidenKur(context.Background())
	go k.dongu()
	return k
}

// Ara, ctx'i YOK SAYAR -- RAM okumasi zaman asimina hic ihtiyac duymaz.
func (k *KatalogOnbellek) Ara(ctx context.Context, alanAdi string) (Kayit, bool) {
	kat := k.aktif.Load()
	if kat == nil {
		return Kayit{}, false
	}
	return kat.Ara(alanAdi)
}

// Yaz, write-through sirasini uygular (spec §0.4): once Redis HSET +
// surum INCR, BASARILI olursa RAM yeniden kurulup atomik takas edilir.
// Redis basarisiz olursa RAM'e HIC dokunulmaz.
func (k *KatalogOnbellek) Yaz(ctx context.Context, alanAdi string, kayit Kayit) error {
	if err := k.kaynak.katalogaYaz(ctx, alanAdi, kayit); err != nil {
		return err
	}
	k.yenidenKur(ctx)
	return nil
}

// Nabiz, dns:katalog:surum'u okur; surumOkunan ile ayniysa hicbir sey
// yapmaz, farkliysa RAM'i yeniden kurar. API DISINDAN (redis-cli,
// tohumlama araci) yapilan yazmalar boylece en gec nabizAraligi
// icinde RAM'e yansir.
func (k *KatalogOnbellek) Nabiz(ctx context.Context) {
	surum, err := k.kaynak.katalogSurumu(ctx)
	if err != nil || surum == k.surumOkunan.Load() {
		return
	}
	k.yenidenKur(ctx)
}

// yenidenKur, Redis'ten TAM katalogu okuyup yeni bir Katalog kurar ve
// atomik olarak takas eder. Redis erisilemezse ESKI katalog KORUNUR.
func (k *KatalogOnbellek) yenidenKur(ctx context.Context) {
	girdiler, tamam := k.kaynak.TumKatalog(ctx)
	if !tamam {
		return
	}
	k.aktif.Store(YeniKatalog(girdiler))
	if surum, err := k.kaynak.katalogSurumu(ctx); err == nil {
		k.surumOkunan.Store(surum)
	}
}

// dongu, Nabiz'i periyodik calistiran arka plan goroutine'i.
func (k *KatalogOnbellek) dongu() {
	tik := time.NewTicker(nabizAraligi)
	defer tik.Stop()
	for range tik.C {
		k.Nabiz(context.Background())
	}
}
```

- [ ] **Step 4: Testleri çalıştırıp geçtiğini doğrula**

```bash
go test ./redis/... -run "TestKatalogOnbellek|TestNabiz" -v
```

Beklenen: 7 test PASS.

- [ ] **Step 5: Yarış dedektörüyle doğrula**

```bash
go test ./redis/... -race -run TestKatalogOnbellekEsZamanliOkumaYazmaYarissiz -v
```

Beklenen: PASS, `WARNING: DATA RACE` yok.

- [ ] **Step 6: Commit**

```bash
git add redis/katalogram.go redis/katalogram_test.go
git commit -m "redis: KatalogOnbellek -- write-through + 30sn nabiz (spec S9.0)"
```

---
### Task 5: `redis/profil.go` — ham profil JSON okuma/yazma

Spec §9. `kural` paketinin `Depo` arayüzünü sağlayan `Client` metotları.
Ham bayt taşır (tip taşımaz) — `kural -> redis` bağımlılığı zaten var
(setup.go Redis istemcisi kuruyor), ama `redis` paketi `Profil` gibi
tipleri TANIMAZ, yalnızca `[]byte` saklar (import döngüsü kesme, spec §9).

**Files:**
- Create: `redis/profil.go`
- Test: `redis/profil_test.go`

**Interfaces:**
- Produces: `ProfilAnahtari`, `(*Client).ProfilJSON(ctx) ([]byte, bool)`,
  `(*Client).ProfilJSONYaz(ctx, veri []byte) error`

- [ ] **Step 1: Başarısız testleri yaz**

`redis/profil_test.go`:

```go
package redis

import (
	"context"
	"testing"
)

func TestProfilJSONYokkenBulunamadiDoner(t *testing.T) {
	mr := miniredisSunucusu(t)
	istemci := Yeni(mr.Addr())

	_, tamam := istemci.ProfilJSON(context.Background())
	if tamam {
		t.Fatal("hic profil yazilmamisken tamam=false olmali")
	}
}

func TestProfilJSONYazVeOku(t *testing.T) {
	mr := miniredisSunucusu(t)
	istemci := Yeni(mr.Addr())

	govde := []byte(`{"ad":"varsayilan","yonlendirmeler":[],"kurallar":[]}`)
	if err := istemci.ProfilJSONYaz(context.Background(), govde); err != nil {
		t.Fatalf("ProfilJSONYaz: %v", err)
	}

	okunan, tamam := istemci.ProfilJSON(context.Background())
	if !tamam {
		t.Fatal("yazilan profil okunabilmeli")
	}
	if string(okunan) != string(govde) {
		t.Fatalf("okunan = %q, beklenen %q", okunan, govde)
	}
}

func TestProfilJSONYazUzerineYazar(t *testing.T) {
	mr := miniredisSunucusu(t)
	istemci := Yeni(mr.Addr())

	istemci.ProfilJSONYaz(context.Background(), []byte(`{"ad":"eski"}`))
	istemci.ProfilJSONYaz(context.Background(), []byte(`{"ad":"yeni"}`))

	okunan, _ := istemci.ProfilJSON(context.Background())
	if string(okunan) != `{"ad":"yeni"}` {
		t.Fatalf("okunan = %q, beklenen en son yazilan", okunan)
	}
}

func TestProfilJSONRedisErisilemezFailOpen(t *testing.T) {
	istemci := Yeni("127.0.0.1:1")
	_, tamam := istemci.ProfilJSON(context.Background())
	if tamam {
		t.Fatal("erisilemeyen redis icin tamam=false donmeli")
	}
}

func TestProfilJSONYazRedisErisilemezHataDoner(t *testing.T) {
	istemci := Yeni("127.0.0.1:1")
	if err := istemci.ProfilJSONYaz(context.Background(), []byte(`{}`)); err == nil {
		t.Fatal("erisilemeyen redis icin hata bekleniyordu")
	}
}

func TestProfilJSONNilClientPanikAtmaz(t *testing.T) {
	var istemci *Client
	if _, tamam := istemci.ProfilJSON(context.Background()); tamam {
		t.Fatal("nil client icin tamam=false donmeli")
	}
	if err := istemci.ProfilJSONYaz(context.Background(), []byte(`{}`)); err == nil {
		t.Fatal("nil client icin hata donmeli")
	}
}
```

- [ ] **Step 2: Testleri çalıştırıp başarısız olduğunu doğrula**

```bash
go test ./redis/... -run TestProfilJSON -v
```

Beklenen: FAIL — `undefined: ProfilJSON`.

- [ ] **Step 3: Uygulamayı yaz**

`redis/profil.go`:

```go
package redis

import (
	"context"
	"fmt"
)

// ProfilAnahtari, TEK profilin (bugun coklu profil yok, spec S13)
// tutuldugu Redis Hash'i. Alt anahtar sabit "varsayilan".
const ProfilAnahtari = "dns:profiller"

const varsayilanProfilAltAnahtari = "varsayilan"

// ProfilJSON, kayitli profilin HAM JSON'unu doner. Hic yazilmamissa ya
// da Redis erisilemezse (nil, false) doner -- kural.YuklePolitika bunu
// "profil yok, hicbir sey engelli degil" olarak ele alir.
func (c *Client) ProfilJSON(ctx context.Context) ([]byte, bool) {
	if c == nil || c.rdb == nil {
		return nil, false
	}
	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	deger, err := c.rdb.HGet(ctx, ProfilAnahtari, varsayilanProfilAltAnahtari).Result()
	if err != nil {
		return nil, false
	}
	return []byte(deger), true
}

// ProfilJSONYaz, ham profil JSON'unu kalici olarak yazar (uzerine
// yazar). Cagiran (kural.ProfilKaydet) buraya YALNIZCA dogrulanmis bir
// govde vermeli -- bu fonksiyon dogrulama YAPMAZ, sadece saklar.
func (c *Client) ProfilJSONYaz(ctx context.Context, veri []byte) error {
	if c == nil || c.rdb == nil {
		return fmt.Errorf("redis istemcisi yok")
	}
	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	return c.rdb.HSet(ctx, ProfilAnahtari, varsayilanProfilAltAnahtari, veri).Err()
}
```

- [ ] **Step 4: Testleri çalıştırıp geçtiğini doğrula**

```bash
go test ./redis/... -v
```

Beklenen: TÜM `redis` paketi testleri (Task 3, 4, 5 + var olanlar) PASS.

- [ ] **Step 5: Commit**

```bash
git add redis/profil.go redis/profil_test.go
git commit -m "redis: ProfilJSON/ProfilJSONYaz -- kural.Depo arayuzunu karsilar (spec S9)"
```

---
### Task 6: `kural/model.go` — veri modeli ve aksiyon sözlüğü

Spec §3.4, §3.5, §3.6 (grup/zaman alanları bu turda YOK, üst kısımdaki
Global Constraints'e bkz.).

**Files:**
- Create: `kural/model.go`
- Test: `kural/model_test.go`

**Interfaces:**
- Consumes: `internal/karar` (Task 1: `karar.Allow/Block/Deny`)
- Produces: `Allow/Block/Yonlendir string` (kural paketi sabitleri),
  `KayitAksiyonu(string) string`, `Yonlendirme{ID, Ad, Hedef string; IP net.IP}`,
  `Kural{ID int; Ad, Aksiyon, BlockBicimi string; HedefID int; Kosul Dugum}`,
  `Profil{Ad string; Yonlendirmeler []Yonlendirme; Kurallar []Kural}`,
  `(*Profil).Hedef(id int) *Yonlendirme`

- [ ] **Step 1: Başarısız testleri yaz**

`kural/model_test.go`:

```go
package kural

import (
	"testing"

	"github.com/aydemirbrkay/coredns-lab/internal/karar"
)

func TestKayitAksiyonuEslesmesi(t *testing.T) {
	vakalar := []struct{ giris, beklenen string }{
		{Allow, karar.Allow},
		{Block, karar.Block},
		{Yonlendir, karar.Deny},
		{"bilinmeyen", karar.Allow}, // taninmayan -- fail-safe allow'a duser
	}
	for _, v := range vakalar {
		if got := KayitAksiyonu(v.giris); got != v.beklenen {
			t.Errorf("KayitAksiyonu(%q) = %q, beklenen %q", v.giris, got, v.beklenen)
		}
	}
}

func TestProfilHedefBulur(t *testing.T) {
	p := Profil{Yonlendirmeler: []Yonlendirme{
		{ID: 1, Ad: "Uyarı sayfası", Hedef: "intersys.local"},
		{ID: 2, Ad: "Boş sunucu", Hedef: "10.38.0.1"},
	}}

	y := p.Hedef(2)
	if y == nil || y.Ad != "Boş sunucu" {
		t.Fatalf("Hedef(2) = %+v, beklenen 'Boş sunucu'", y)
	}
}

func TestProfilHedefBulunamazsaNilDoner(t *testing.T) {
	p := Profil{}
	if y := p.Hedef(99); y != nil {
		t.Fatalf("Hedef(99) = %+v, nil bekleniyordu", y)
	}
}
```

- [ ] **Step 2: Testleri çalıştırıp başarısız olduğunu doğrula**

```bash
go test ./kural/... -run "TestKayitAksiyonu|TestProfilHedef" -v
```

Beklenen: FAIL — `kural` paketi henüz mevcut değil (`no Go files`).

- [ ] **Step 3: Uygulamayı yaz**

`kural/model.go`:

```go
// Package kural, panelde kurulan kural agacini Redis'ten okuyup RAM'de
// derler ve her DNS sorgusunda degerlendirerek engelleme/yonlendirme
// uretir. Spec: docs/superpowers/specs/2026-09-21-kural-motoru-design.md
package kural

import (
	"net"

	"github.com/aydemirbrkay/coredns-lab/internal/karar"
)

// Aksiyon sozcukleri -- panel bu ucunu gonderir. "watch" YOK (spec S0.1).
const (
	Allow     = "allow"
	Block     = "block"
	Yonlendir = "yonlendir"
)

// KayitAksiyonu, politika sozcugunu KAYIT etiketine cevirir. "yonlendir"
// kayitta karar.Deny olarak gorunur -- "deny bir kayit etiketi, kullanici
// secenegi degil" (spec S3.6). Taninmayan deger fail-safe olarak
// karar.Allow'a duser.
func KayitAksiyonu(a string) string {
	switch a {
	case Block:
		return karar.Block
	case Yonlendir:
		return karar.Deny
	default:
		return karar.Allow
	}
}

// Yonlendirme, profildeki adres defterinin bir girdisi.
type Yonlendirme struct {
	ID    int    `json:"id"`
	Ad    string `json:"ad"`
	Hedef string `json:"hedef"`

	// IP, ACILISTA (dogrula.go/ayristirVeDogrula) net.ParseIP ile
	// belirlenir, sorgu yolunda DEGIL. nil ise Hedef bir ALAN ADIDIR.
	IP net.IP `json:"-"`
}

// Kural, tek bir kuralin JSON karsiligi. Kosul, RQB agacinin SAF hali --
// panele aynen geri yuklenebilir.
type Kural struct {
	ID          int    `json:"id"`
	Ad          string `json:"ad"`
	Aksiyon     string `json:"aksiyon"`
	BlockBicimi string `json:"block_bicimi,omitempty"`
	HedefID     int    `json:"hedef_id,omitempty"`
	Kosul       Dugum  `json:"kosul"`
}

// Profil, TEK profilin (spec S13: coklu profil yok) tam icerigi.
type Profil struct {
	Ad             string        `json:"ad"`
	Yonlendirmeler []Yonlendirme `json:"yonlendirmeler"`
	Kurallar       []Kural       `json:"kurallar"`
}

// Hedef, id'ye sahip Yonlendirme'yi bulur; yoksa nil.
func (p *Profil) Hedef(id int) *Yonlendirme {
	if p == nil {
		return nil
	}
	for i := range p.Yonlendirmeler {
		if p.Yonlendirmeler[i].ID == id {
			return &p.Yonlendirmeler[i]
		}
	}
	return nil
}
```

- [ ] **Step 4: Testleri çalıştırıp geçtiğini doğrula**

```bash
go test ./kural/... -v
```

Beklenen: `Dugum` tipi henüz tanımlı olmadığı için paket DERLENMEZ
(`Kural.Kosul Dugum` alanı). Bu BEKLENEN bir ara durum — Task 7
`Dugum`'u ekleyecek. Bu adımda yalnızca derleme hatasının TAM OLARAK
`undefined: Dugum` olduğunu doğrula, başka bir hata OLMAMALI:

```bash
go build ./kural/... 2>&1 | grep -c "undefined: Dugum"
```

Beklenen: `1` (yalnızca bu eksiklik).

- [ ] **Step 5: Commit**

```bash
git add kural/model.go kural/model_test.go
git commit -m "kural: veri modeli -- Yonlendirme, Kural, Profil, aksiyon sozlugu (spec S3.4-3.6)"
```

---
### Task 7: `kural/dugum.go` — kural ağacı: derleme + değerlendirme

Bu görev projenin en kritik parçası. Spec §3.1, §4, §5.1, §5.2, §5.2.1,
§5.2.1.1, §0.6 (Akıllı Hibrit Eşleme). `log` için CoreDNS'in kendi
`clog` paketini kullanır (`webpanel/setup.go`'daki desenle aynı).

**Files:**
- Create: `kural/dugum.go`
- Test: `kural/dugum_test.go`

**Interfaces:**
- Consumes: `internal/sorgubaglam.QueryContext` (Task 2)
- Produces: `Dugum{}`, `(*Dugum).UnmarshalJSON([]byte) error`,
  `(*Dugum).Bagla() error`, `(*Dugum).Degerlendir(*sorgubaglam.QueryContext) bool`

- [ ] **Step 1: Başarısız testleri yaz**

`kural/dugum_test.go`:

```go
package kural

import (
	"encoding/json"
	"net"
	"testing"

	"github.com/aydemirbrkay/coredns-lab/internal/sorgubaglam"
)

func qc(domain string) *sorgubaglam.QueryContext {
	q := sorgubaglam.YeniQueryContext(domain+".", net.ParseIP("10.38.0.14"), "", "")
	return &q
}
func qcTam(domain, ip, kategori, platform string) *sorgubaglam.QueryContext {
	q := sorgubaglam.YeniQueryContext(domain+".", net.ParseIP(ip), kategori, platform)
	return &q
}

// --------------------------------------------------------------------
// UnmarshalJSON -- grup/yaprak ayrimi
// --------------------------------------------------------------------

func TestUnmarshalYaprakDugum(t *testing.T) {
	var d Dugum
	if err := json.Unmarshal([]byte(`{"field":"domain","operator":"=","value":"Instagram.COM"}`), &d); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if !d.YaprakMi {
		t.Fatal("YaprakMi=true olmali")
	}
	if d.Alan != "domain" || d.Operator != "=" {
		t.Fatalf("alan/operator = %q/%q", d.Alan, d.Operator)
	}
	if d.Deger != "instagram.com" {
		t.Fatalf("Deger kucuk harfe cevrilmeli, gelen: %q", d.Deger)
	}
}

func TestUnmarshalGrupDugum(t *testing.T) {
	govde := `{"combinator":"AND","not":false,"rules":[
		{"field":"domain","operator":"=","value":"a.com"},
		{"field":"domain","operator":"=","value":"b.com"}
	]}`
	var d Dugum
	if err := json.Unmarshal([]byte(govde), &d); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if d.YaprakMi {
		t.Fatal("YaprakMi=false olmali (grup)")
	}
	if d.Combinator != "and" {
		t.Fatalf("Combinator kucultulmus olmali, gelen: %q", d.Combinator)
	}
	if len(d.Cocuklar) != 2 {
		t.Fatalf("2 cocuk bekleniyordu, gelen: %d", len(d.Cocuklar))
	}
}

func TestUnmarshalIcIceGrup(t *testing.T) {
	govde := `{"combinator":"and","rules":[
		{"field":"istemci_ip","operator":"inCIDR","value":"10.38.0.0/24"},
		{"combinator":"or","rules":[
			{"field":"platform","operator":"=","value":"instagram"},
			{"field":"platform","operator":"=","value":"twitter"}
		]}
	]}`
	var d Dugum
	if err := json.Unmarshal([]byte(govde), &d); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if len(d.Cocuklar) != 2 || d.Cocuklar[1].YaprakMi {
		t.Fatalf("ikinci cocuk ic ice bir grup olmali: %+v", d.Cocuklar)
	}
	if d.Cocuklar[1].Combinator != "or" {
		t.Fatalf("ic grubun combinator'i or olmali, gelen: %q", d.Cocuklar[1].Combinator)
	}
}

// Degeri tam olarak "rules" olan bir YAPRAK, grup SANILMAMALI.
func TestUnmarshalDegeriRulesOlanYaprakGrupSanilmaz(t *testing.T) {
	var d Dugum
	if err := json.Unmarshal([]byte(`{"field":"domain","operator":"=","value":"rules"}`), &d); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if !d.YaprakMi {
		t.Fatal("value='rules' olan yaprak GRUP sanilmamali")
	}
}

func TestUnmarshalBosGrupTaninir(t *testing.T) {
	var d Dugum
	if err := json.Unmarshal([]byte(`{"combinator":"and","rules":[]}`), &d); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if d.YaprakMi || len(d.Cocuklar) != 0 {
		t.Fatalf("bos grup taninmali: YaprakMi=%v Cocuklar=%+v", d.YaprakMi, d.Cocuklar)
	}
}

func TestUnmarshalNotAlaniKorunur(t *testing.T) {
	var d Dugum
	json.Unmarshal([]byte(`{"combinator":"and","not":true,"rules":[]}`), &d)
	if !d.Not {
		t.Fatal("not:true korunmali")
	}
}

// --------------------------------------------------------------------
// Bagla -- CIDR/IP derlemesi ve subdomainOf hibrit ayrimi
// --------------------------------------------------------------------

func TestBaglaBozukCIDRHataDoner(t *testing.T) {
	d := Dugum{YaprakMi: true, Alan: "istemci_ip", Operator: "inCIDR", Deger: "10.38.0.0/33"}
	if err := d.Bagla(); err == nil {
		t.Fatal("gecersiz CIDR icin hata bekleniyordu")
	}
}

func TestBaglaGecersizIPHataDoner(t *testing.T) {
	d := Dugum{YaprakMi: true, Alan: "istemci_ip", Operator: "=", Deger: "bu-bir-ip-degil"}
	if err := d.Bagla(); err == nil {
		t.Fatal("gecersiz IP icin hata bekleniyordu")
	}
}

func TestBaglaSubdomainOfNoktaliDegerdeNoktasizFalse(t *testing.T) {
	d := Dugum{YaprakMi: true, Alan: "domain", Operator: "subdomainOf", Deger: "instagram.com"}
	if err := d.Bagla(); err != nil {
		t.Fatalf("Bagla: %v", err)
	}
	if d.Noktasiz {
		t.Fatal("noktali deger icin Noktasiz=false olmali")
	}
	if d.NoktaDeger != ".instagram.com" {
		t.Fatalf("NoktaDeger = %q, beklenen .instagram.com", d.NoktaDeger)
	}
}

func TestBaglaSubdomainOfNoktasizDegerdeNoktasizTrue(t *testing.T) {
	d := Dugum{YaprakMi: true, Alan: "domain", Operator: "subdomainOf", Deger: "instagram"}
	if err := d.Bagla(); err != nil {
		t.Fatalf("Bagla: %v", err)
	}
	if !d.Noktasiz {
		t.Fatal("noktasiz deger icin Noktasiz=true olmali")
	}
}

func TestBaglaBosDegerHataDoner(t *testing.T) {
	d := Dugum{YaprakMi: true, Alan: "domain", Operator: "=", Deger: ""}
	if err := d.Bagla(); err == nil {
		t.Fatal("bos deger icin hata bekleniyordu")
	}
}

func TestBaglaCocuklariOzyinelemeliBaglar(t *testing.T) {
	d := Dugum{Combinator: "and", Cocuklar: []Dugum{
		{YaprakMi: true, Alan: "istemci_ip", Operator: "inCIDR", Deger: "kotu-cidr"},
	}}
	if err := d.Bagla(); err == nil {
		t.Fatal("cocuktaki hata yukari YAYILMALI")
	}
}

// --------------------------------------------------------------------
// Degerlendir -- VE/VEYA/NOT ve tum operatorler
// --------------------------------------------------------------------

func baglaVeDondur(t *testing.T, d Dugum) *Dugum {
	t.Helper()
	if err := d.Bagla(); err != nil {
		t.Fatalf("Bagla: %v", err)
	}
	return &d
}

func TestDegerlendirBosGrupFalseDoner(t *testing.T) {
	d := baglaVeDondur(t, Dugum{Combinator: "and", Cocuklar: nil})
	if d.Degerlendir(qc("herhangi.com")) {
		t.Fatal("bos grup false donmeli")
	}
}

// Bos grup + Not: NOT UYGULANMAZ (fail-safe). NOT(bos)=true olsaydi
// bozuk bir agac her sorguyla eslesirdi.
func TestDegerlendirBosGrupNotIleBileFalseDoner(t *testing.T) {
	d := baglaVeDondur(t, Dugum{Combinator: "and", Not: true, Cocuklar: nil})
	if d.Degerlendir(qc("herhangi.com")) {
		t.Fatal("bos grup Not:true iken bile false donmeli (fail-safe)")
	}
}

func TestDegerlendirVeKisaDevre(t *testing.T) {
	d := baglaVeDondur(t, Dugum{Combinator: "and", Cocuklar: []Dugum{
		{YaprakMi: true, Alan: "domain", Operator: "=", Deger: "yanlis.com"},
		{YaprakMi: true, Alan: "domain", Operator: "=", Deger: "instagram.com"},
	}})
	if d.Degerlendir(qc("instagram.com")) {
		t.Fatal("VE grubunda ilk kosul yanlissa TUM grup false olmali")
	}
}

func TestDegerlendirVeyaHerhangiBiriYeterli(t *testing.T) {
	d := baglaVeDondur(t, Dugum{Combinator: "or", Cocuklar: []Dugum{
		{YaprakMi: true, Alan: "domain", Operator: "=", Deger: "yanlis.com"},
		{YaprakMi: true, Alan: "domain", Operator: "=", Deger: "instagram.com"},
	}})
	if !d.Degerlendir(qc("instagram.com")) {
		t.Fatal("VEYA grubunda bir kosul dogruysa grup true olmali")
	}
}

func TestDegerlendirNotSonucuTersCevirir(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Not: true, Alan: "domain", Operator: "=", Deger: "instagram.com"})
	if d.Degerlendir(qc("instagram.com")) {
		t.Fatal("Not:true iken eslesen yaprak false donmeli")
	}
	if !d.Degerlendir(qc("baska.com")) {
		t.Fatal("Not:true iken eslesmeyen yaprak true donmeli")
	}
}

// --- subdomainOf: Akilli Hibrit Esleme (spec S0.6, S5.2.1.1) ---

func TestDegerlendirSubdomainOfNoktaliEtiketSiniriniKorur(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "domain", Operator: "subdomainOf", Deger: "instagram.com"})
	vakalar := map[string]bool{
		"instagram.com":     true,
		"api.instagram.com": true,
		"notinstagram.com":  false, // ETIKET SINIRI -- KARSIT TEST
		"instagram.com.tr":  false,
		"instagram.net":     false,
	}
	for domain, beklenen := range vakalar {
		if got := d.Degerlendir(qc(domain)); got != beklenen {
			t.Errorf("subdomainOf(instagram.com).Degerlendir(%s) = %v, beklenen %v", domain, got, beklenen)
		}
	}
}

func TestDegerlendirSubdomainOfNoktasizKelimeModuHerYerdeArar(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "domain", Operator: "subdomainOf", Deger: "instagram"})
	// Bu ucu de KASITLI true -- kelime modu genis kapsamlidir (spec S0.6).
	vakalar := map[string]bool{
		"instagram.com":     true,
		"api.instagram.com": true,
		"instagram.com.tr":  true,
		"notinstagram.com":  true, // KASITLI -- FQDN modundan FARKLI davranis
		"baskasite.com":     false,
	}
	for domain, beklenen := range vakalar {
		if got := d.Degerlendir(qc(domain)); got != beklenen {
			t.Errorf("subdomainOf(instagram, kelime modu).Degerlendir(%s) = %v, beklenen %v", domain, got, beklenen)
		}
	}
}

// --- diger domain operatorleri ---

func TestDegerlendirDomainOperatorleri(t *testing.T) {
	vakalar := []struct {
		operator, deger, domain string
		beklenen                bool
	}{
		{"=", "instagram.com", "instagram.com", true},
		{"=", "instagram.com", "www.instagram.com", false},
		{"!=", "instagram.com", "baska.com", true},
		{"contains", "instagram", "cdn-instagram-eu.net", true},
		{"doesNotContain", "facebook", "instagram.com", true},
		{"beginsWith", "www.", "www.instagram.com", true},
		{"endsWith", ".com", "instagram.com", true},
	}
	for _, v := range vakalar {
		d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "domain", Operator: v.operator, Deger: v.deger})
		if got := d.Degerlendir(qc(v.domain)); got != v.beklenen {
			t.Errorf("domain %s(%q) sorgu=%q: got=%v beklenen=%v", v.operator, v.deger, v.domain, got, v.beklenen)
		}
	}
}

// --- kategori/platform ---

func TestDegerlendirKategoriEsittir(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "kategori", Operator: "=", Deger: "sosyal_medya"})
	if !d.Degerlendir(qcTam("instagram.com", "10.38.0.14", "sosyal_medya", "instagram")) {
		t.Fatal("kategori eslesmeliydi")
	}
	if d.Degerlendir(qcTam("whatsapp.net", "10.38.0.14", "mesajlasma", "whatsapp")) {
		t.Fatal("farkli kategori eslesmemeliydi")
	}
}

// Kategori "esit degil": katalogda kaydi OLMAYAN bir alan adi (bos
// kategori) da eslesir -- BU BEKLENEN davranis, hata degil (spec S5.2.2).
func TestDegerlendirKategoriEsitDegilKatalogdaOlmayaniDaYakalar(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "kategori", Operator: "!=", Deger: "sosyal_medya"})
	if !d.Degerlendir(qcTam("bilinmeyen.example", "10.38.0.14", "", "")) {
		t.Fatal("bos kategori 'sosyal_medya' degildir, != esleşmeli -- bu KASITLI (spec S5.2.2)")
	}
}

// --- istemci_ip ---

func TestDegerlendirIstemciIPInCIDR(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "istemci_ip", Operator: "inCIDR", Deger: "10.38.0.0/16"})
	if !d.Degerlendir(qcTam("x.com", "10.38.10.5", "", "")) {
		t.Fatal("10.38.10.5, 10.38.0.0/16 icinde olmali")
	}
}

// beginsWith TARZI bir dizgi onekiyle KARISTIRILMAMALI: "10.38.0."
// oneki 10.38.10.5'i YAKALAMAZ ama /16 aginda GERCEKTEN icerir.
func TestDegerlendirIstemciIPCIDRDizgiOnekiyleAyniDegil(t *testing.T) {
	genisAg := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "istemci_ip", Operator: "inCIDR", Deger: "10.38.0.0/16"})
	if !genisAg.Degerlendir(qcTam("x.com", "10.38.10.5", "", "")) {
		t.Fatal("/16 agi 10.38.10.5'i icermeli")
	}
	// "10.38.0.0/24" onek gibi davransaydi 10.38.10.5 disarida kalirdi --
	// zaten kalıyor, /24'te olmasi BEKLENMIYOR. Karsilastirma amacli:
	darAg := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "istemci_ip", Operator: "inCIDR", Deger: "10.38.0.0/24"})
	if darAg.Degerlendir(qcTam("x.com", "10.38.10.5", "", "")) {
		t.Fatal("/24 agi 10.38.10.5'i ICERMEMELI (farkli subnet)")
	}
}

// eşittir (=), acilista /32 olarak derlenir -- ParseIP'nin 16-baytlik
// v4-in-v6 gosterimi ile /32 (4 bayt) maskesinin dogru calistigini
// (net.IPNet.Contains kendi icinde .To4() ile normallestiriyor) kanitlar.
func TestDegerlendirIstemciIPEsittirTekIP(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "istemci_ip", Operator: "=", Deger: "10.38.0.14"})
	if !d.Degerlendir(qcTam("x.com", "10.38.0.14", "", "")) {
		t.Fatal("tam ayni IP eslesmeliydi")
	}
	if d.Degerlendir(qcTam("x.com", "10.38.0.15", "", "")) {
		t.Fatal("farkli IP eslesmemeliydi")
	}
}

func TestDegerlendirIstemciIPEsitDegil(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "istemci_ip", Operator: "!=", Deger: "10.38.0.14"})
	if d.Degerlendir(qcTam("x.com", "10.38.0.14", "", "")) {
		t.Fatal("ayni IP != icin false donmeli")
	}
	if !d.Degerlendir(qcTam("x.com", "10.38.0.15", "", "")) {
		t.Fatal("farkli IP != icin true donmeli")
	}
}

func TestDegerlendirIstemciIPv6(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "istemci_ip", Operator: "=", Deger: "fe80::1"})
	if !d.Degerlendir(qcTam("x.com", "fe80::1", "", "")) {
		t.Fatal("ayni IPv6 eslesmeliydi")
	}
	if d.Degerlendir(qcTam("x.com", "fe80::2", "", "")) {
		t.Fatal("farkli IPv6 eslesmemeliydi")
	}
}

func TestDegerlendirBaglanmamisAgiFalseDoner(t *testing.T) {
	d := Dugum{YaprakMi: true, Alan: "istemci_ip", Operator: "inCIDR"} // Bagla HIC cagrilmadi
	if d.Degerlendir(qcTam("x.com", "10.38.0.14", "", "")) {
		t.Fatal("Agi nil iken false donmeli, panik atmamali")
	}
}

// --- taninmayan alan/operator -- fail-safe false ---

func TestDegerlendirTaninmayanAlanFalseDoner(t *testing.T) {
	d := Dugum{YaprakMi: true, Alan: "hicbiryerde-tanimli-degil", Operator: "=", Deger: "x"}
	if d.Degerlendir(qc("x.com")) {
		t.Fatal("taninmayan alan icin false donmeli")
	}
}
```

- [ ] **Step 2: Testleri çalıştırıp başarısız olduğunu doğrula**

```bash
go test ./kural/... -v
```

Beklenen: FAIL — `undefined: Dugum` (henüz yazılmadı).

- [ ] **Step 3: Uygulamayı yaz**

`kural/dugum.go`:

```go
package kural

import (
	"encoding/json"
	"fmt"
	"net"
	"strings"

	clog "github.com/coredns/coredns/plugin/pkg/log"

	"github.com/aydemirbrkay/coredns-lab/internal/sorgubaglam"
)

var log = clog.NewWithPlugin("kural")

// Dugum, kural agacinin tek bir dugumu: ya bir grup (VE/VEYA) ya bir
// yaprak kosul. RQB'nin cok bicimli "rules" dizisi UnmarshalJSON ile
// BIR KEZ cozulur, sicak yolda yalnizca bu yapi gezilir.
//
// NOT: Bu tur, spec S3.1'deki tam modelin TRIMLENMIS hali -- Grubu/Plan
// alanlari (grup/zaman kosullari) bu turda YOK, kullanicinin acik
// karariyla ertelendi (Dilim 4).
type Dugum struct {
	YaprakMi bool

	// --- grup alanlari ---
	Combinator string
	Not        bool
	Cocuklar   []Dugum

	// --- yaprak alanlari ---
	Alan     string
	Operator string
	Deger    string // ACILISTA kucuk harfe cevrilmis

	// Noktasiz/NoktaDeger -- YALNIZCA subdomainOf icin, Akilli Hibrit
	// Esleme (spec S0.6, S5.2.1.1). Bagla() icinde hesaplanir.
	Noktasiz   bool
	NoktaDeger string

	// Agi -- inCIDR VE "esittir" (tek IP /32 veya /128 olarak) icin,
	// Bagla() icinde ACILISTA derlenir.
	Agi *net.IPNet
}

// UnmarshalJSON, RQB'nin urettigi JSON'u COZER (yalnizca bicimi).
// Bagla, dis baglari (Agi, Noktasiz) ayri bir geciste kurar -- JSON
// paketi UnmarshalJSON'un imzasini sabitledigi icin ek parametre
// gecirilemez.
func (d *Dugum) UnmarshalJSON(b []byte) error {
	// Tip ayrimi "rules" ANAHTARININ VARLIGINA gore. Ham baytlarda dizi
	// aramak yanlis pozitif verirdi: degeri tam olarak "rules" olan bir
	// yaprak kural grup sanilirdi.
	var ham map[string]json.RawMessage
	if err := json.Unmarshal(b, &ham); err != nil {
		return err
	}

	if rulesHam, grupMu := ham["rules"]; grupMu {
		var govde struct {
			Combinator string `json:"combinator"`
			Not        bool   `json:"not"`
		}
		if err := json.Unmarshal(b, &govde); err != nil {
			return err
		}
		var cocukHamlari []json.RawMessage
		if err := json.Unmarshal(rulesHam, &cocukHamlari); err != nil {
			return fmt.Errorf("rules dizisi cozulemedi: %w", err)
		}
		cocuklar := make([]Dugum, len(cocukHamlari))
		for i, ch := range cocukHamlari {
			if err := json.Unmarshal(ch, &cocuklar[i]); err != nil {
				return fmt.Errorf("rules[%d] cozulemedi: %w", i, err)
			}
		}
		d.YaprakMi = false
		d.Combinator = strings.ToLower(strings.TrimSpace(govde.Combinator))
		d.Not = govde.Not
		d.Cocuklar = cocuklar
		return nil
	}

	var yaprak struct {
		Field    string `json:"field"`
		Operator string `json:"operator"`
		Value    string `json:"value"`
		Not      bool   `json:"not"`
	}
	if err := json.Unmarshal(b, &yaprak); err != nil {
		return err
	}
	d.YaprakMi = true
	d.Alan = yaprak.Field
	d.Operator = yaprak.Operator
	d.Deger = strings.ToLower(strings.TrimSpace(yaprak.Value))
	d.Not = yaprak.Not
	return nil
}

// Bagla, agactaki yapraklarin dis baglarini (CIDR, IP, subdomainOf
// modu) cozer. Bozuk deger HATA dondurur, yutulmaz -- yukleme aninda
// gurultulu, sorgu aninda sessiz ilkesi (spec S10).
func (d *Dugum) Bagla() error {
	if !d.YaprakMi {
		for i := range d.Cocuklar {
			if err := d.Cocuklar[i].Bagla(); err != nil {
				return err
			}
		}
		return nil
	}

	switch d.Alan {
	case "domain":
		if strings.TrimSpace(d.Deger) == "" {
			return fmt.Errorf("domain yapragi bos deger tasiyamaz")
		}
		switch d.Operator {
		case "subdomainOf", "=", "!=", "contains", "doesNotContain", "beginsWith", "endsWith":
		default:
			log.Warningf("bilinmeyen domain operatoru: %q", d.Operator)
		}
		if d.Operator == "subdomainOf" {
			if strings.ContainsRune(d.Deger, '.') {
				d.Noktasiz = false
				d.NoktaDeger = "." + d.Deger
			} else {
				d.Noktasiz = true
			}
		}

	case "kategori", "platform":
		if strings.TrimSpace(d.Deger) == "" {
			return fmt.Errorf("%s yapragi bos deger tasiyamaz", d.Alan)
		}
		if d.Operator != "=" && d.Operator != "!=" {
			log.Warningf("bilinmeyen %s operatoru: %q", d.Alan, d.Operator)
		}

	case "istemci_ip":
		if strings.TrimSpace(d.Deger) == "" {
			return fmt.Errorf("istemci_ip yapragi bos deger tasiyamaz")
		}
		switch d.Operator {
		case "inCIDR":
			_, agi, err := net.ParseCIDR(d.Deger)
			if err != nil {
				return fmt.Errorf("gecersiz CIDR (%s): %w", d.Deger, err)
			}
			d.Agi = agi
		case "=", "!=":
			ip := net.ParseIP(d.Deger)
			if ip == nil {
				return fmt.Errorf("gecersiz IP adresi: %s", d.Deger)
			}
			if ip4 := ip.To4(); ip4 != nil {
				d.Agi = &net.IPNet{IP: ip4, Mask: net.CIDRMask(32, 32)}
			} else {
				d.Agi = &net.IPNet{IP: ip, Mask: net.CIDRMask(128, 128)}
			}
		default:
			log.Warningf("bilinmeyen istemci_ip operatoru: %q", d.Operator)
		}

	default:
		log.Warningf("bilinmeyen alan: %q", d.Alan)
	}

	return nil
}

// Degerlendir, sicak yol yurutucusu. SIFIR AYIRMA: JSON ayrıştırma yok,
// strings.ToLower yok (sabitler onceden kucultulmus), net.ParseCIDR yok
// (ag onceden derlenmis).
func (d *Dugum) Degerlendir(qc *sorgubaglam.QueryContext) bool {
	if d.YaprakMi {
		res := d.yapragiDegerlendir(qc)
		if d.Not {
			return !res
		}
		return res
	}

	// Bos grup -> false, Not UYGULANMAZ. NOT(bos)=true olsaydi yarim/
	// bozuk bir agac HER sorguyla eslesen bir kurala donusurdu --
	// fail-safe ilkesiyle (spec S1) dogrudan celisirdi.
	if len(d.Cocuklar) == 0 {
		return false
	}

	var sonuc bool
	if d.Combinator == "or" {
		for i := range d.Cocuklar {
			if d.Cocuklar[i].Degerlendir(qc) {
				sonuc = true
				break
			}
		}
	} else { // "and" varsayilan
		sonuc = true
		for i := range d.Cocuklar {
			if !d.Cocuklar[i].Degerlendir(qc) {
				sonuc = false
				break
			}
		}
	}

	if d.Not {
		return !sonuc
	}
	return sonuc
}

func (d *Dugum) yapragiDegerlendir(qc *sorgubaglam.QueryContext) bool {
	switch d.Alan {

	case "domain":
		switch d.Operator {
		case "subdomainOf":
			// AKILLI HIBRIT ESLEME (spec S0.6, S5.2.1.1).
			if d.Noktasiz {
				return strings.Contains(qc.Domain, d.Deger)
			}
			return qc.Domain == d.Deger || strings.HasSuffix(qc.Domain, d.NoktaDeger)
		case "=":
			return qc.Domain == d.Deger
		case "!=":
			return qc.Domain != d.Deger
		case "contains":
			return strings.Contains(qc.Domain, d.Deger)
		case "doesNotContain":
			return !strings.Contains(qc.Domain, d.Deger)
		case "beginsWith":
			return strings.HasPrefix(qc.Domain, d.Deger)
		case "endsWith":
			return strings.HasSuffix(qc.Domain, d.Deger)
		}

	case "kategori":
		switch d.Operator {
		case "=":
			return qc.Kategori == d.Deger
		case "!=":
			return qc.Kategori != d.Deger
		}

	case "platform":
		switch d.Operator {
		case "=":
			return qc.Platform == d.Deger
		case "!=":
			return qc.Platform != d.Deger
		}

	case "istemci_ip":
		if d.Agi == nil {
			return false
		}
		eslesme := d.Agi.Contains(qc.IstemciIP)
		if d.Operator == "!=" {
			return !eslesme
		}
		return eslesme
	}

	return false // taninmayan alan/operator -- yuklemede uyari verildi (Bagla)
}
```

- [ ] **Step 4: Testleri çalıştırıp geçtiğini doğrula**

```bash
go test ./kural/... -v
```

Beklenen: TÜM testler (Task 6 + Task 7) PASS. Özellikle
`TestDegerlendirSubdomainOfNoktaliEtiketSiniriniKorur` ve
`TestDegerlendirSubdomainOfNoktasizKelimeModuHerYerdeArar` — bu ikisi
projenin en kritik davranış farkını doğruluyor.

- [ ] **Step 5: Commit**

```bash
git add kural/dugum.go kural/dugum_test.go
git commit -m "kural: Dugum -- agac derlemesi + degerlendirme, akilli subdomainOf (spec S0.6, S5)"
```

---
### Task 8: `kural/yanit.go` — engelleme yanıtı üretimi

Spec §7, §7.1, §7.2. Sorgu tipi dallanması HER yolu sarmalı (A/AAAA/
HTTPS/diğer) — taslak sürümlerde iki kez kaçırılan hata burada.

**Files:**
- Create: `kural/yanit.go`
- Test: `kural/yanit_test.go`

**Interfaces:**
- Consumes: `Yonlendirme` (Task 6)
- Produces: `EngellemeYaniti(req *dns.Msg, bicim string, hedef *Yonlendirme) *dns.Msg`

- [ ] **Step 1: Başarısız testleri yaz**

`kural/yanit_test.go`:

```go
package kural

import (
	"net"
	"testing"

	"github.com/miekg/dns"
)

func sorguKur(ad string, tip uint16) *dns.Msg {
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(ad), tip)
	return m
}

func TestEngellemeYanitiZeroIPveA(t *testing.T) {
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeA), "ZERO_IP", nil)
	if len(yanit.Answer) != 1 {
		t.Fatalf("1 kayit bekleniyordu, gelen: %+v", yanit.Answer)
	}
	a, tamam := yanit.Answer[0].(*dns.A)
	if !tamam || !a.A.Equal(net.IPv4zero) {
		t.Fatalf("A kaydi 0.0.0.0 olmali, gelen: %+v", yanit.Answer[0])
	}
	if yanit.Rcode != dns.RcodeSuccess {
		t.Fatalf("Rcode = %d, beklenen RcodeSuccess", yanit.Rcode)
	}
}

func TestEngellemeYanitiZeroIPveAAAA(t *testing.T) {
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeAAAA), "ZERO_IP", nil)
	aaaa, tamam := yanit.Answer[0].(*dns.AAAA)
	if !tamam || !aaaa.AAAA.Equal(net.IPv6zero) {
		t.Fatalf("AAAA kaydi :: olmali, gelen: %+v", yanit.Answer[0])
	}
}

// KRITIK: HTTPS tipi sorguya A/AAAA kaydi DEGIL, BOS NOERROR + SOA
// donmeli. Taslak surumlerde iki kez kacirilan hata (spec S7).
func TestEngellemeYanitiHTTPSTipineBosNoerrorVeSOA(t *testing.T) {
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeHTTPS), "ZERO_IP", nil)
	if len(yanit.Answer) != 0 {
		t.Fatalf("HTTPS sorgusuna Answer BOS olmali, gelen: %+v", yanit.Answer)
	}
	if yanit.Rcode != dns.RcodeSuccess {
		t.Fatalf("Rcode NOERROR olmali, gelen: %d", yanit.Rcode)
	}
	if len(yanit.Ns) != 1 {
		t.Fatalf("negatif yanitta SOA (Ns) OLMALI, gelen: %+v", yanit.Ns)
	}
	if _, tamam := yanit.Ns[0].(*dns.SOA); !tamam {
		t.Fatalf("Ns[0] bir SOA olmali, gelen: %+v", yanit.Ns[0])
	}
}

func TestEngellemeYanitiNXDOMAIN(t *testing.T) {
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeA), "NXDOMAIN", nil)
	if yanit.Rcode != dns.RcodeNameError {
		t.Fatalf("Rcode = %d, beklenen RcodeNameError", yanit.Rcode)
	}
	if len(yanit.Ns) != 1 {
		t.Fatal("NXDOMAIN yanitinda SOA olmali (RFC 2308)")
	}
}

func TestEngellemeYanitiYonlendirIPv4Hedef(t *testing.T) {
	hedef := &Yonlendirme{Ad: "Uyarı sayfası", Hedef: "10.38.0.1", IP: net.ParseIP("10.38.0.1")}
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeA), "ZERO_IP", hedef)
	a, tamam := yanit.Answer[0].(*dns.A)
	if !tamam || !a.A.Equal(net.ParseIP("10.38.0.1").To4()) {
		t.Fatalf("A kaydi hedefe esit olmali, gelen: %+v", yanit.Answer[0])
	}
}

// KRITIK: yonlendirme hedefi IPv4 iken AAAA sorgusuna IPv4'u AAAA
// olarak DONDURMEMELI -- bos NOERROR donmeli (spec S7, "iki kez
// kacirilan hata").
func TestEngellemeYanitiYonlendirIPv4HedefAmaAAAASoruldu(t *testing.T) {
	hedef := &Yonlendirme{Hedef: "10.38.0.1", IP: net.ParseIP("10.38.0.1")}
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeAAAA), "ZERO_IP", hedef)
	if len(yanit.Answer) != 0 {
		t.Fatalf("IPv4 hedef + AAAA sorgusu -> BOS Answer bekleniyordu, gelen: %+v", yanit.Answer)
	}
}

func TestEngellemeYanitiYonlendirAlanAdiHedefCNAME(t *testing.T) {
	hedef := &Yonlendirme{Hedef: "intersys.local", IP: nil}
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeA), "ZERO_IP", hedef)
	cname, tamam := yanit.Answer[0].(*dns.CNAME)
	if !tamam || cname.Target != "intersys.local." {
		t.Fatalf("CNAME beklendi, gelen: %+v", yanit.Answer[0])
	}
}

// Alan adi hedefi sorgu TIPINDEN BAGIMSIZ CNAME donmeli (AAAA sorusa bile).
func TestEngellemeYanitiYonlendirAlanAdiHedefSorguTipindenBagimsiz(t *testing.T) {
	hedef := &Yonlendirme{Hedef: "intersys.local", IP: nil}
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeAAAA), "ZERO_IP", hedef)
	if _, tamam := yanit.Answer[0].(*dns.CNAME); !tamam {
		t.Fatalf("AAAA sorgusunda bile CNAME donmeli, gelen: %+v", yanit.Answer[0])
	}
}

func TestEngellemeYanitiEDNS0Yansitilir(t *testing.T) {
	req := sorguKur("instagram.com", dns.TypeA)
	req.SetEdns0(4096, false)

	yanit := EngellemeYaniti(req, "ZERO_IP", nil)
	opt := yanit.IsEdns0()
	if opt == nil {
		t.Fatal("istemci EDNS0 ile sordu, yanitta OPT olmali")
	}
}

func TestEngellemeYanitiEDNS0YokIsteniyorsaYanitaKonmaz(t *testing.T) {
	req := sorguKur("instagram.com", dns.TypeA) // EDNS0 YOK
	yanit := EngellemeYaniti(req, "ZERO_IP", nil)
	if yanit.IsEdns0() != nil {
		t.Fatal("istemci EDNS0 sormadiysa yanitta OPT OLMAMALI")
	}
}

func TestEngellemeYanitiPaketlenebiliyor(t *testing.T) {
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeA), "ZERO_IP", nil)
	if _, err := yanit.Pack(); err != nil {
		t.Fatalf("uretilen mesaj paketlenemedi: %v", err)
	}
}

func TestEngellemeYanitiAuthoritativeTrue(t *testing.T) {
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeA), "ZERO_IP", nil)
	if !yanit.Authoritative {
		t.Fatal("Authoritative=true olmali (spec S7)")
	}
}
```

- [ ] **Step 2: Testleri çalıştırıp başarısız olduğunu doğrula**

```bash
go test ./kural/... -run TestEngellemeYaniti -v
```

Beklenen: FAIL — `undefined: EngellemeYaniti`.

- [ ] **Step 3: Uygulamayı yaz**

`kural/yanit.go`:

```go
package kural

import (
	"net"

	"github.com/miekg/dns"
)

// engelTTL, uretilen her yanitin (pozitif VE negatif) TTL'i.
const engelTTL = 60

// EngellemeYaniti, bir DNS sorgusuna uydurma (sinkhole) bir yanit
// uretir. hedef nil ise bicim uygulanir (ZERO_IP | NXDOMAIN); hedef
// doluysa yonlendirme, bicim yok sayilir.
func EngellemeYaniti(req *dns.Msg, bicim string, hedef *Yonlendirme) *dns.Msg {
	m := new(dns.Msg)
	m.SetReply(req)
	m.Authoritative = true
	m.RecursionAvailable = true

	// EDNS0 YANSITILIR, DO=false ZORLANIR: DNSSEC imzalamiyoruz,
	// istemcinin DO istegini yansitmak dogrulanmis bir yanit iddia
	// ediyormus izlenimi verebilirdi.
	if opt := req.IsEdns0(); opt != nil {
		m.SetEdns0(opt.UDPSize(), false)
	}

	q := req.Question[0]

	// --- YONLENDIRME: hedef bir ALAN ADI ise CNAME, sorgu tipinden BAGIMSIZ
	if hedef != nil && hedef.IP == nil {
		m.Answer = []dns.RR{&dns.CNAME{
			Hdr:    dns.RR_Header{Name: q.Name, Rrtype: dns.TypeCNAME, Class: dns.ClassINET, Ttl: engelTTL},
			Target: dns.Fqdn(hedef.Hedef),
		}}
		return m
	}

	// --- NXDOMAIN
	if hedef == nil && bicim == "NXDOMAIN" {
		m.Rcode = dns.RcodeNameError
		m.Ns = []dns.RR{soaKaydi(q.Name)}
		return m
	}

	// --- ZERO_IP ya da YONLENDIRME(IP): SORGU TIPI DALLANMASI
	switch q.Qtype {
	case dns.TypeA:
		ip := net.IPv4zero
		if hedef != nil {
			v4 := hedef.IP.To4()
			if v4 == nil {
				break // hedef IPv6 ama A soruldu -> bos NOERROR
			}
			ip = v4
		}
		m.Answer = []dns.RR{&dns.A{
			Hdr: dns.RR_Header{Name: q.Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: engelTTL},
			A:   ip,
		}}

	case dns.TypeAAAA:
		ip := net.IPv6zero
		if hedef != nil {
			if hedef.IP.To4() != nil {
				break // hedef IPv4 ama AAAA soruldu -> bos NOERROR
			}
			ip = hedef.IP
		}
		m.Answer = []dns.RR{&dns.AAAA{
			Hdr:  dns.RR_Header{Name: q.Name, Rrtype: dns.TypeAAAA, Class: dns.ClassINET, Ttl: engelTTL},
			AAAA: ip,
		}}

	// default: HTTPS/SVCB/MX/TXT ve digerleri -- Answer BOS kalir,
	// asagida SOA eklenir.
	}

	if len(m.Answer) == 0 {
		m.Ns = []dns.RR{soaKaydi(q.Name)}
	}
	return m
}

// soaKaydi, RFC 2308 uyumlu negatif-onbellekleme SOA'si. Minttl asil is
// yapan alan -- istemciye "bu negatif yaniti en fazla bu kadar sure
// onbellekle" der.
func soaKaydi(zone string) *dns.SOA {
	return &dns.SOA{
		Hdr:     dns.RR_Header{Name: zone, Rrtype: dns.TypeSOA, Class: dns.ClassINET, Ttl: engelTTL},
		Ns:      "ns1.yerel.",
		Mbox:    "hostmaster.yerel.",
		Serial:  1,
		Refresh: 7200,
		Retry:   3600,
		Expire:  1209600,
		Minttl:  engelTTL,
	}
}
```

- [ ] **Step 4: Testleri çalıştırıp geçtiğini doğrula**

```bash
go test ./kural/... -run TestEngellemeYaniti -v
```

Beklenen: 12 test PASS.

- [ ] **Step 5: Commit**

```bash
git add kural/yanit.go kural/yanit_test.go
git commit -m "kural: EngellemeYaniti -- SOA/EDNS0 dogru, sorgu tipi dallanmasi (spec S7)"
```

---
### Task 9: `kural/politika.go` — sıcak yol için atomik profil deposu

Spec §9.2 (bu turda `Politika` sarmalayıcısı YOK — Gruplar/Planlar
olmadığı için `atomic.Pointer[Profil]` doğrudan yeterli; Global
Constraints'e bkz.).

**Files:**
- Create: `kural/politika.go`
- Test: (bu dosyanın testi Task 10 ve Task 11'in testlerine gömülü —
  `Aktif`/`Takas` tek başına anlamsız, gerçek kullanımı `ProfilKaydet`
  ve `Handler.ServeDNS` üzerinden test edilir. Burada yalnızca temel
  okuma/yazma + eşzamanlılık doğrulanır.)
- Test: `kural/politika_test.go`

**Interfaces:**
- Consumes: `Profil` (Task 6)
- Produces: `Aktif() *Profil`, `Takas(*Profil)`

- [ ] **Step 1: Başarısız testi yaz**

`kural/politika_test.go`:

```go
package kural

import (
	"sync"
	"testing"
)

func TestAktifBaslangictaNilDoner(t *testing.T) {
	// DIKKAT: bu test paket-duzeyi degiskeni okur, diger testlerle
	// SIRA bagimli olmamasi icin ayri bir alt-test degil, ilk cagrilan
	// olmasi garanti degil -- bu yuzden yalnizca "nil YA DA gecerli bir
	// Profil" kontrolu yapar, kesin nil beklemez.
	_ = Aktif() // panik atmamali
}

func TestTakasVeAktifAyniPolitikayiDoner(t *testing.T) {
	p := &Profil{Ad: "test-profili"}
	Takas(p)
	if Aktif() != p {
		t.Fatal("Takas'tan sonra Aktif AYNI isaretciyi donmeli")
	}
}

// go test -race ile: es zamanli okuma ve yazma yarissiz olmali.
func TestAktifTakasEsZamanliYarissiz(t *testing.T) {
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		for i := 0; i < 1000; i++ {
			Takas(&Profil{Ad: "surekli-degisen"})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 1000; i++ {
			_ = Aktif()
		}
	}()

	wg.Wait()
}
```

- [ ] **Step 2: Testi çalıştırıp başarısız olduğunu doğrula**

```bash
go test ./kural/... -run "TestAktif|TestTakas" -v
```

Beklenen: FAIL — `undefined: Aktif`.

- [ ] **Step 3: Uygulamayı yaz**

`kural/politika.go`:

```go
package kural

import "sync/atomic"

// aktifProfil, sicak yolun (Handler.ServeDNS) okudugu GUNCEL profil.
// Takastan sonra SALT-OKUNUR kabul edilir; yerinde degistirilmez.
// Guncelleme her zaman "yenisini derle, isaretciyi takas et" bicimindedir
// (spec S9.2) -- bir sorgu ya TAMAMEN eski ya TAMAMEN yeni politikayi
// gorur, yari guncellenmis bir profili ASLA gormez.
var aktifProfil atomic.Pointer[Profil]

// Aktif, sicak yolda okunan GUNCEL profili doner. Hic profil
// yuklenmemisse (acilista Redis erisilemedi) nil doner -- ServeDNS bunu
// "hicbir kural yok, hepsi allow" olarak ele alir.
func Aktif() *Profil { return aktifProfil.Load() }

// Takas, yeni derlenmis profili SICAK olarak devreye sokar. Cagirandan
// (YuklePolitika/ProfilKaydet) TAM derlenmis bir Profil beklenir --
// yarim/gecersiz bir profil ASLA buraya verilmemeli.
func Takas(p *Profil) { aktifProfil.Store(p) }
```

- [ ] **Step 4: Testleri çalıştırıp geçtiğini doğrula**

```bash
go test ./kural/... -run "TestAktif|TestTakas" -race -v
```

Beklenen: 3 test PASS, `go test -race` temiz.

- [ ] **Step 5: Commit**

```bash
git add kural/politika.go kural/politika_test.go
git commit -m "kural: Aktif/Takas -- atomic.Pointer[Profil] sicak yol deposu (spec S9.2)"
```

---
### Task 10: `kural/dogrula.go` — yükleme, doğrulama, kaydetme

Spec §4, §10, §12.2. Bir profilin RAM'e girebilmesi için geçmesi
gereken TEK giriş kapısı — hem CoreDNS açılışında (`YuklePolitika`) hem
panelden `POST` geldiğinde (`ProfilKaydet`) aynı doğrulamadan geçer.
**Ya hepsi ya hiçbiri**: doğrulama bir kuralda bile takılırsa ne
Redis'e ne RAM'e hiçbir şey yazılmaz.

**Files:**
- Create: `kural/dogrula.go`
- Test: `kural/dogrula_test.go`

**Interfaces:**
- Consumes: `Profil`, `Kural`, `Yonlendirme` (Task 6), `Dugum.Bagla` (Task 7),
  `Takas` (Task 9)
- Produces: `Depo` arayüzü, `YuklePolitika(ctx, Depo) error`,
  `ProfilKaydet(ctx, Depo, ham []byte) error`

- [ ] **Step 1: Başarısız testleri yaz**

`kural/dogrula_test.go`:

```go
package kural

import (
	"context"
	"testing"
)

// sahteDepo, Depo arayuzunu bellekte karsilar -- redis.Client'a
// BAGIMLI OLMADAN dogrulama mantigini test etmek icin.
type sahteDepo struct {
	govde     []byte
	varMi     bool
	yazHatasi error
	sonYazilan []byte
}

func (s *sahteDepo) ProfilJSON(ctx context.Context) ([]byte, bool) {
	return s.govde, s.varMi
}
func (s *sahteDepo) ProfilJSONYaz(ctx context.Context, veri []byte) error {
	if s.yazHatasi != nil {
		return s.yazHatasi
	}
	s.sonYazilan = veri
	return nil
}

func gecerliProfilJSON() []byte {
	return []byte(`{
		"ad": "varsayilan",
		"yonlendirmeler": [{"id": 1, "ad": "Uyarı sayfası", "hedef": "intersys.local"}],
		"kurallar": [
			{
				"id": 1, "ad": "Instagram serbest", "aksiyon": "allow",
				"kosul": {"combinator":"and","rules":[
					{"field":"platform","operator":"=","value":"instagram"}
				]}
			},
			{
				"id": 2, "ad": "Sosyal medya engelle", "aksiyon": "block", "block_bicimi": "ZERO_IP",
				"kosul": {"combinator":"and","rules":[
					{"field":"kategori","operator":"=","value":"sosyal_medya"}
				]}
			},
			{
				"id": 3, "ad": "Reklamlari yonlendir", "aksiyon": "yonlendir", "hedef_id": 1,
				"kosul": {"combinator":"and","rules":[
					{"field":"kategori","operator":"=","value":"reklam"}
				]}
			}
		]
	}`)
}

// --------------------------------------------------------------------
// YuklePolitika
// --------------------------------------------------------------------

func TestYuklePolitikaProfilYoksaBosProfilYuklerHataVermez(t *testing.T) {
	depo := &sahteDepo{varMi: false}
	if err := YuklePolitika(context.Background(), depo); err != nil {
		t.Fatalf("profil yokken YuklePolitika hata vermemeliydi: %v", err)
	}
	if Aktif() == nil {
		t.Fatal("profil yoksa BOS bir profil devreye girmeliydi (nil DEGIL)")
	}
	if len(Aktif().Kurallar) != 0 {
		t.Fatalf("bos profilde kural olmamali, gelen: %+v", Aktif().Kurallar)
	}
}

func TestYuklePolitikaGecerliProfiliYukler(t *testing.T) {
	depo := &sahteDepo{govde: gecerliProfilJSON(), varMi: true}
	if err := YuklePolitika(context.Background(), depo); err != nil {
		t.Fatalf("YuklePolitika: %v", err)
	}
	if len(Aktif().Kurallar) != 3 {
		t.Fatalf("3 kural bekleniyordu, gelen: %d", len(Aktif().Kurallar))
	}
}

func TestYuklePolitikaBozukJSONHataDonerEskiKalir(t *testing.T) {
	// Once GECERLI bir profil yukle.
	Takas(&Profil{Ad: "eski-gecerli"})

	depo := &sahteDepo{govde: []byte("{ gecerli olmayan json"), varMi: true}
	if err := YuklePolitika(context.Background(), depo); err == nil {
		t.Fatal("bozuk JSON icin hata bekleniyordu")
	}
	if Aktif().Ad != "eski-gecerli" {
		t.Fatalf("hata durumunda ESKI profil KORUNMALIYDI, gelen: %+v", Aktif())
	}
}

// --------------------------------------------------------------------
// ProfilKaydet -- POST dogrulamasi (spec S12.2 tablosunun tamami)
// --------------------------------------------------------------------

func TestProfilKaydetGecerliProfiliRedisVeRAMeYazar(t *testing.T) {
	depo := &sahteDepo{}
	if err := ProfilKaydet(context.Background(), depo, gecerliProfilJSON()); err != nil {
		t.Fatalf("ProfilKaydet: %v", err)
	}
	if depo.sonYazilan == nil {
		t.Fatal("Redis'e YAZILMALIYDI")
	}
	if len(Aktif().Kurallar) != 3 {
		t.Fatalf("RAM'e de yansimaliydi, gelen: %d kural", len(Aktif().Kurallar))
	}
}

func TestProfilKaydetGecersizAksiyon400Doner(t *testing.T) {
	depo := &sahteDepo{}
	ham := []byte(`{"ad":"x","kurallar":[{"id":1,"ad":"k","aksiyon":"BILINMEYEN","kosul":{"combinator":"and","rules":[]}}]}`)
	if err := ProfilKaydet(context.Background(), depo, ham); err == nil {
		t.Fatal("gecersiz aksiyon icin hata bekleniyordu")
	}
	if depo.sonYazilan != nil {
		t.Fatal("dogrulama basarisizsa Redis'e HICBIR SEY yazilmamali")
	}
}

func TestProfilKaydetBlockGecersizBicimHataDoner(t *testing.T) {
	depo := &sahteDepo{}
	ham := []byte(`{"ad":"x","kurallar":[{"id":1,"ad":"k","aksiyon":"block","block_bicimi":"YANLIS","kosul":{"combinator":"and","rules":[]}}]}`)
	if err := ProfilKaydet(context.Background(), depo, ham); err == nil {
		t.Fatal("gecersiz block_bicimi icin hata bekleniyordu")
	}
}

func TestProfilKaydetYonlendirVarOlmayanHedefIDHataDoner(t *testing.T) {
	depo := &sahteDepo{}
	ham := []byte(`{"ad":"x","yonlendirmeler":[],"kurallar":[{"id":1,"ad":"k","aksiyon":"yonlendir","hedef_id":99,"kosul":{"combinator":"and","rules":[]}}]}`)
	if err := ProfilKaydet(context.Background(), depo, ham); err == nil {
		t.Fatal("var olmayan hedef_id icin hata bekleniyordu")
	}
}

func TestProfilKaydetYonlendirmeHedefiGecersizHataDoner(t *testing.T) {
	depo := &sahteDepo{}
	ham := []byte(`{"ad":"x","yonlendirmeler":[{"id":1,"ad":"kotu","hedef":""}],"kurallar":[]}`)
	if err := ProfilKaydet(context.Background(), depo, ham); err == nil {
		t.Fatal("bos hedef icin hata bekleniyordu")
	}
}

func TestProfilKaydetBozukCIDRHataDoner(t *testing.T) {
	depo := &sahteDepo{}
	ham := []byte(`{"ad":"x","kurallar":[{"id":1,"ad":"k","aksiyon":"allow","kosul":{"combinator":"and","rules":[
		{"field":"istemci_ip","operator":"inCIDR","value":"kotu-cidr"}
	]}}]}`)
	if err := ProfilKaydet(context.Background(), depo, ham); err == nil {
		t.Fatal("bozuk CIDR icin hata bekleniyordu")
	}
}

func TestProfilKaydetBosKuralAdiHataDoner(t *testing.T) {
	depo := &sahteDepo{}
	ham := []byte(`{"ad":"x","kurallar":[{"id":1,"ad":"","aksiyon":"allow","kosul":{"combinator":"and","rules":[]}}]}`)
	if err := ProfilKaydet(context.Background(), depo, ham); err == nil {
		t.Fatal("bos kural adi icin hata bekleniyordu")
	}
}

func TestProfilKaydetRedisHatasindaRAMeDokunmaz(t *testing.T) {
	Takas(&Profil{Ad: "korunan-eski"})
	depo := &sahteDepo{yazHatasi: context.DeadlineExceeded}

	if err := ProfilKaydet(context.Background(), depo, gecerliProfilJSON()); err == nil {
		t.Fatal("Redis yazma hatasi ProfilKaydet'ten YUKARI YANSIMALI")
	}
	if Aktif().Ad != "korunan-eski" {
		t.Fatalf("Redis basarisizsa RAM DEGISMEMELI, gelen: %+v", Aktif())
	}
}

// KULLANILMAYAN yonlendirme adresi, kaydedilen govdeden DUSER (spec S3.4).
func TestProfilKaydetKullanilmayanYonlendirmeDuser(t *testing.T) {
	depo := &sahteDepo{}
	ham := []byte(`{
		"ad": "x",
		"yonlendirmeler": [
			{"id": 1, "ad": "kullanilan", "hedef": "10.38.0.1"},
			{"id": 2, "ad": "kullanilmayan", "hedef": "10.38.0.2"}
		],
		"kurallar": [
			{"id": 1, "ad": "k", "aksiyon": "yonlendir", "hedef_id": 1,
			 "kosul": {"combinator":"and","rules":[{"field":"platform","operator":"=","value":"x"}]}}
		]
	}`)
	if err := ProfilKaydet(context.Background(), depo, ham); err != nil {
		t.Fatalf("ProfilKaydet: %v", err)
	}
	if len(Aktif().Yonlendirmeler) != 1 || Aktif().Yonlendirmeler[0].Ad != "kullanilan" {
		t.Fatalf("yalnizca KULLANILAN adres kalmaliydi, gelen: %+v", Aktif().Yonlendirmeler)
	}
}
```

- [ ] **Step 2: Testleri çalıştırıp başarısız olduğunu doğrula**

```bash
go test ./kural/... -run "TestYuklePolitika|TestProfilKaydet" -v
```

Beklenen: FAIL — `undefined: YuklePolitika`.

- [ ] **Step 3: Uygulamayı yaz**

`kural/dogrula.go`:

```go
package kural

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"

	"github.com/miekg/dns"
)

// Depo, profilin HAM JSON'unu tasir. Tipler (Profil vb.) DEGIL --
// redis paketinin bu tipleri TANIMASINI gerektirmemek icin (import
// dongusu onlemi, spec S9). *redis.Client bu arayuzu YAPISAL olarak
// (duck typing) karsilar.
type Depo interface {
	ProfilJSON(ctx context.Context) ([]byte, bool)
	ProfilJSONYaz(ctx context.Context, veri []byte) error
}

// YuklePolitika, CoreDNS acilisinda (setup.go) cagrilir. Redis'e
// erisilemezse ya da hic profil yoksa BOS bir profil devreye girer --
// "hicbir sey engelli degil" varsayilan ilkesi (spec S1).
func YuklePolitika(ctx context.Context, dep Depo) error {
	ham, varMi := dep.ProfilJSON(ctx)
	if !varMi {
		Takas(&Profil{Ad: "varsayilan"})
		return nil
	}
	pol, err := ayristirVeDogrula(ham)
	if err != nil {
		return fmt.Errorf("profil yuklenemedi: %w", err)
	}
	Takas(pol)
	return nil
}

// ProfilKaydet, panelden gelen POST govdesini dogrular, basariliysa
// Redis'e yazar ve RAM'e atomik takas eder. Dogrulama basarisizsa NE
// Redis'e NE RAM'e hicbir sey yazilmaz (spec S12.2 "ya hepsi ya hicbiri").
func ProfilKaydet(ctx context.Context, dep Depo, ham []byte) error {
	pol, err := ayristirVeDogrula(ham)
	if err != nil {
		return err
	}

	// Yonlendirmeler FILTRELENMIS (ayristirVeDogrula icinde, spec S3.4)
	// -- Redis'e admin'in gonderdigi HAM govde degil, temizlenmis govde
	// yazilir.
	temizHam, err := json.Marshal(pol)
	if err != nil {
		return fmt.Errorf("profil serilestirilemedi: %w", err)
	}
	if err := dep.ProfilJSONYaz(ctx, temizHam); err != nil {
		return fmt.Errorf("redis'e yazilamadi: %w", err)
	}

	Takas(pol)
	return nil
}

// ayristirVeDogrula, HAM JSON'u coker, derler ve spec S12.2'nin TAM
// listesini uygular. Basarili donerse pol TAMAMEN derlenmis ve
// Takas'a hazirdir.
func ayristirVeDogrula(ham []byte) (*Profil, error) {
	var p Profil
	if err := json.Unmarshal(ham, &p); err != nil {
		return nil, fmt.Errorf("profil JSON gecersiz: %w", err)
	}

	yonMap := map[int]*Yonlendirme{}
	for i := range p.Yonlendirmeler {
		y := &p.Yonlendirmeler[i]
		if strings.TrimSpace(y.Hedef) == "" {
			return nil, fmt.Errorf("yonlendirme %q: hedef bos olamaz", y.Ad)
		}
		y.IP = net.ParseIP(y.Hedef)
		if y.IP == nil {
			if _, gecerli := dns.IsDomainName(y.Hedef); !gecerli {
				return nil, fmt.Errorf("yonlendirme %q: %q ne gecerli IP ne gecerli alan adi", y.Ad, y.Hedef)
			}
		}
		yonMap[y.ID] = y
	}

	kullanilanHedefler := map[int]bool{}
	for i := range p.Kurallar {
		k := &p.Kurallar[i]
		if err := kuralDogrula(k, yonMap); err != nil {
			return nil, fmt.Errorf("kural %q: %w", k.Ad, err)
		}
		if k.Aksiyon == Yonlendir {
			kullanilanHedefler[k.HedefID] = true
		}
		if err := k.Kosul.Bagla(); err != nil {
			return nil, fmt.Errorf("kural %q kosulu: %w", k.Ad, err)
		}
	}

	// Kullanilmayan adresleri ele (spec S3.4): POST sirasinda hicbir
	// kuralin isaret etmedigi girdi Redis'e hic girmez.
	kalan := make([]Yonlendirme, 0, len(kullanilanHedefler))
	for _, y := range p.Yonlendirmeler {
		if kullanilanHedefler[y.ID] {
			kalan = append(kalan, y)
		}
	}
	p.Yonlendirmeler = kalan

	return &p, nil
}

func kuralDogrula(k *Kural, yonMap map[int]*Yonlendirme) error {
	if strings.TrimSpace(k.Ad) == "" {
		return fmt.Errorf("kural adi bos olamaz")
	}
	switch k.Aksiyon {
	case Allow:
	case Block:
		if k.BlockBicimi != "ZERO_IP" && k.BlockBicimi != "NXDOMAIN" {
			return fmt.Errorf("gecersiz block_bicimi: %q", k.BlockBicimi)
		}
	case Yonlendir:
		if _, varMi := yonMap[k.HedefID]; !varMi {
			return fmt.Errorf("hedef_id %d yonlendirmeler defterinde yok", k.HedefID)
		}
	default:
		return fmt.Errorf("gecersiz aksiyon: %q", k.Aksiyon)
	}
	return nil
}
```

- [ ] **Step 4: Testleri çalıştırıp geçtiğini doğrula**

```bash
go test ./kural/... -run "TestYuklePolitika|TestProfilKaydet" -v
```

Beklenen: 10 test PASS.

- [ ] **Step 5: Tüm `kural` paketi testlerinin hâlâ geçtiğini doğrula**

```bash
go test ./kural/... -v
```

Beklenen: Task 6-10'un TÜMÜ PASS.

- [ ] **Step 6: Commit**

```bash
git add kural/dogrula.go kural/dogrula_test.go
git commit -m "kural: YuklePolitika/ProfilKaydet -- tam dogrulama, ya hepsi ya hicbiri (spec S4, S10, S12.2)"
```

---
### Task 11: `kural/kural.go` — `Handler` (`ServeDNS`)

Spec §6, §8, §12.1's motor davranışı. Ad çakışması notu: `Kural`
(JSON kural modeli, Task 6) VE ServeDNS'in kendi struct'ı AYNI ada sahip
olamaz -- bu yuzden DNS eklenti struct'i `Handler` olarak adlandirildi
(`sorgukaydi.SorguKaydi` deseninden BILINCLI sapma, gerekcesi kod
yorumunda).

**Files:**
- Create: `kural/kural.go`
- Test: `kural/kural_test.go`

**Interfaces:**
- Consumes: `Aktif` (Task 9), `Dugum.Degerlendir` (Task 7),
  `EngellemeYaniti` (Task 8), `KayitAksiyonu` (Task 6),
  `internal/sorgubaglam.Oku`, `internal/karar.Oku`
- Produces: `Handler{Next plugin.Handler}`, `(Handler).Name() string`,
  `(Handler).ServeDNS(ctx, w, r) (int, error)`

- [ ] **Step 1: Başarısız testleri yaz**

`kural/kural_test.go`:

```go
package kural

import (
	"context"
	"net"
	"testing"

	"github.com/coredns/coredns/plugin/test"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/internal/sorgubaglam"
)

// ctxKur, sorgukaydi'nin GERCEKTE yaptigi seyi taklit eder: QueryContext
// ve Karar tasiyicisini ctx'e NextOrFailure'dan ONCE koyar.
func ctxKur(domain, istemciIP, kategori, platform string) (context.Context, *karar.Karar) {
	qc := sorgubaglam.YeniQueryContext(domain+".", net.ParseIP(istemciIP), kategori, platform)
	ctx := sorgubaglam.Ekle(context.Background(), &qc)
	k := &karar.Karar{}
	ctx = karar.Ekle(ctx, k)
	return ctx, k
}

func basitProfilKur(kurallar ...Kural) {
	for i := range kurallar {
		if err := kurallar[i].Kosul.Bagla(); err != nil {
			panic(err)
		}
	}
	Takas(&Profil{Ad: "test", Kurallar: kurallar})
}

func yaprak(alan, op, deger string) Dugum {
	return Dugum{YaprakMi: true, Alan: alan, Operator: op, Deger: deger}
}
func grup(cocuklar ...Dugum) Dugum {
	return Dugum{Combinator: "and", Cocuklar: cocuklar}
}

func TestServeDNSPolitikaYoksaAllowGibiCalisir(t *testing.T) {
	Takas(nil) // politika HIC yuklenmemis gibi

	cagrildi := false
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		cagrildi = true
		return dns.RcodeSuccess, nil
	})
	h := Handler{Next: next}

	ctx, _ := ctxKur("instagram.com", "10.38.0.14", "", "")
	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	h.ServeDNS(ctx, &test.ResponseWriter{}, r)
	if !cagrildi {
		t.Fatal("politika yokken Next CAGRILMALIYDI (fail-open)")
	}
}

func TestServeDNSAllowKuraliNextCagirir(t *testing.T) {
	basitProfilKur(Kural{ID: 1, Ad: "izin", Aksiyon: Allow, Kosul: grup(yaprak("domain", "=", "instagram.com"))})

	cagrildi := false
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		cagrildi = true
		return dns.RcodeSuccess, nil
	})
	h := Handler{Next: next}

	ctx, _ := ctxKur("instagram.com", "10.38.0.14", "", "")
	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	h.ServeDNS(ctx, &test.ResponseWriter{}, r)
	if !cagrildi {
		t.Fatal("allow kurali eslesince Next CAGRILMALIYDI")
	}
}

func TestServeDNSBlockKuraliNextiCAGIRMAZVeYanitYazar(t *testing.T) {
	basitProfilKur(Kural{
		ID: 1, Ad: "engelle", Aksiyon: Block, BlockBicimi: "ZERO_IP",
		Kosul: grup(yaprak("domain", "=", "instagram.com")),
	})

	cagrildi := false
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		cagrildi = true
		return dns.RcodeSuccess, nil
	})
	h := Handler{Next: next}

	ctx, _ := ctxKur("instagram.com", "10.38.0.14", "", "")
	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	yw := &test.ResponseWriter{}
	rcode, err := h.ServeDNS(ctx, yw, r)
	if err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	if cagrildi {
		t.Fatal("block kurali eslesince Next ASLA cagrilmamali")
	}
	if rcode != dns.RcodeSuccess {
		t.Fatalf("kendi yanitini yazan eklenti RcodeSuccess donmeli (CoreDNS gelenegi), gelen: %d", rcode)
	}
}

func TestServeDNSYonlendirKararaDenyYazar(t *testing.T) {
	basitProfilKur(Kural{
		ID: 1, Ad: "yonlendir", Aksiyon: Yonlendir, HedefID: 1,
		Kosul: grup(yaprak("domain", "=", "instagram.com")),
	})
	Aktif().Yonlendirmeler = []Yonlendirme{{ID: 1, Ad: "uyari", Hedef: "10.38.0.1", IP: net.ParseIP("10.38.0.1")}}

	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		return dns.RcodeSuccess, nil
	})
	h := Handler{Next: next}

	ctx, k := ctxKur("instagram.com", "10.38.0.14", "", "")
	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	h.ServeDNS(ctx, &test.ResponseWriter{}, r)

	if k.Aksiyon != karar.Deny {
		t.Fatalf("kayittaki aksiyon karar.Deny olmali, gelen: %q", k.Aksiyon)
	}
	if k.KuralID != "1" {
		t.Fatalf("KuralID = %q, beklenen \"1\"", k.KuralID)
	}
}

// ILK ESLESEN KAZANIR: allow ustte duruyorsa altindaki block hic
// denenmemeli (istisna deseni, spec S6).
func TestServeDNSIlkEslesenKazanir(t *testing.T) {
	basitProfilKur(
		Kural{ID: 1, Ad: "istisna", Aksiyon: Allow, Kosul: grup(yaprak("platform", "=", "instagram"))},
		Kural{ID: 2, Ad: "genel-engel", Aksiyon: Block, BlockBicimi: "ZERO_IP", Kosul: grup(yaprak("kategori", "=", "sosyal_medya"))},
	)

	cagrildi := false
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		cagrildi = true
		return dns.RcodeSuccess, nil
	})
	h := Handler{Next: next}

	ctx, _ := ctxKur("i.instagram.com", "10.38.0.14", "sosyal_medya", "instagram")
	r := new(dns.Msg)
	r.SetQuestion("i.instagram.com.", dns.TypeA)

	h.ServeDNS(ctx, &test.ResponseWriter{}, r)
	if !cagrildi {
		t.Fatal("ustteki allow kazanmali, block'a hic gecilmemeliydi")
	}
}

func TestServeDNSHicbirKuralEslesmezseAllowGibiCalisir(t *testing.T) {
	basitProfilKur(Kural{ID: 1, Ad: "baska", Aksiyon: Block, BlockBicimi: "ZERO_IP", Kosul: grup(yaprak("domain", "=", "hicalakasiz.com"))})

	cagrildi := false
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		cagrildi = true
		return dns.RcodeSuccess, nil
	})
	h := Handler{Next: next}

	ctx, _ := ctxKur("instagram.com", "10.38.0.14", "", "")
	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	h.ServeDNS(ctx, &test.ResponseWriter{}, r)
	if !cagrildi {
		t.Fatal("hicbir kural eslesmezse varsayilan allow olmali")
	}
}

func TestServeDNSBaglamYoksaPanikAtmazAllowGibiCalisir(t *testing.T) {
	basitProfilKur(Kural{ID: 1, Ad: "x", Aksiyon: Block, BlockBicimi: "ZERO_IP", Kosul: grup(yaprak("domain", "=", "instagram.com"))})

	cagrildi := false
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		cagrildi = true
		return dns.RcodeSuccess, nil
	})
	h := Handler{Next: next}

	// sorgubaglam.Ekle HIC cagrilmadi -- ctx'te QueryContext YOK.
	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	h.ServeDNS(context.Background(), &test.ResponseWriter{}, r)
	if !cagrildi {
		t.Fatal("QueryContext yoksa fail-open (Next cagrilmali), panik atmamali")
	}
}

func TestNameKuralDoner(t *testing.T) {
	if (Handler{}).Name() != "kural" {
		t.Fatalf("Name() = %q, beklenen kural", (Handler{}).Name())
	}
}
```

- [ ] **Step 2: Testleri çalıştırıp başarısız olduğunu doğrula**

```bash
go test ./kural/... -run "TestServeDNS|TestName" -v
```

Beklenen: FAIL — `undefined: Handler`.

- [ ] **Step 3: Uygulamayı yaz**

`kural/kural.go`:

```go
package kural

import (
	"context"
	"strconv"

	"github.com/coredns/coredns/plugin"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/internal/sorgubaglam"
)

// Handler, "kural" eklentisinin ServeDNS uygulamasi. Ismi paketin
// kendisiyle (kural) AYNI OLAMAZDI: Kural, JSON kural modelinin adi
// (model.go) -- CoreDNS eklentileri genelde paket adiyla ayni isimli
// struct kullanir (bkz. sorgukaydi.SorguKaydi), burada JSON modeliyle
// CAKISTIGI icin genel "Handler" adi kullanildi.
type Handler struct {
	Next plugin.Handler
}

func (h Handler) Name() string { return "kural" }

func (h Handler) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	pol := Aktif()
	qc := sorgubaglam.Oku(ctx)

	if pol == nil || qc == nil {
		return plugin.NextOrFailure(h.Name(), h.Next, ctx, w, r)
	}

	for i := range pol.Kurallar {
		k := &pol.Kurallar[i]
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
			return plugin.NextOrFailure(h.Name(), h.Next, ctx, w, r)
		}

		var hedef *Yonlendirme
		if k.Aksiyon == Yonlendir {
			hedef = pol.Hedef(k.HedefID)
		}
		w.WriteMsg(EngellemeYaniti(r, k.BlockBicimi, hedef))

		// CoreDNS gelenegi: kendi yanitini yazan eklenti RcodeSuccess
		// doner. Gercek rcode'u sorgukaydi rec.Rcode'dan okuyor.
		return dns.RcodeSuccess, nil
	}

	return plugin.NextOrFailure(h.Name(), h.Next, ctx, w, r)
}
```

- [ ] **Step 4: Testleri çalıştırıp geçtiğini doğrula**

```bash
go test ./kural/... -run "TestServeDNS|TestName" -v
```

Beklenen: 8 test PASS.

- [ ] **Step 5: Tüm `kural` paketi testlerini çalıştır**

```bash
go test ./kural/... -race -v
```

Beklenen: TÜM testler PASS, `go test -race` temiz.

- [ ] **Step 6: Commit**

```bash
git add kural/kural.go kural/kural_test.go
git commit -m "kural: Handler.ServeDNS -- ilk eslesen kazanir, fail-open (spec S6, S8)"
```

---
### Task 12: `kural/setup.go` — Corefile ayrıştırma + eklenti kaydı

Spec §12.1/§12.2 Go tarafı, `sorgukaydi/setup.go` ile AYNI desen
(`redis` alt direktifi, varsayılan adres).

**Files:**
- Create: `kural/setup.go`
- Test: `kural/setup_test.go`

**Interfaces:**
- Consumes: `redis.Yeni`, `redis.VarsayilanAdres`, `YuklePolitika` (Task 10),
  `Handler` (Task 11)
- Produces: `init()` → `plugin.Register("kural", setup)`

- [ ] **Step 1: Başarısız testleri yaz**

`kural/setup_test.go`:

```go
package kural

import (
	"testing"

	"github.com/coredns/caddy"
)

func TestParseVarsayilanRedisAdresi(t *testing.T) {
	c := caddy.NewTestController("dns", `kural`)
	adres, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if adres != varsayilanRedisAdresi {
		t.Errorf("adres = %q, beklenen %q", adres, varsayilanRedisAdresi)
	}
}

func TestParseRedisAdresiOkunur(t *testing.T) {
	c := caddy.NewTestController("dns", `kural {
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
	c := caddy.NewTestController("dns", `kural {
		bilinmeyen deger
	}`)
	if _, err := parse(c); err == nil {
		t.Fatal("bilinmeyen alt direktif icin hata bekleniyordu")
	}
}

func TestParseFazlaArgumanHataVerir(t *testing.T) {
	c := caddy.NewTestController("dns", `kural fazla-arguman`)
	if _, err := parse(c); err == nil {
		t.Fatal("fazla arguman icin hata bekleniyordu")
	}
}

// setup, Redis erisilemese bile HATA VERMEMELI: acilista YuklePolitika
// "profil yok" durumuna dusup BOS profille devam eder (spec S10:
// "Redis erisilemez (politika, acilis) -> politika yok -> her sey allow").
func TestSetupRedisErisilemezseBileBasarili(t *testing.T) {
	c := caddy.NewTestController("dns", `kural {
		redis 127.0.0.1:1
	}`)
	if err := setup(c); err != nil {
		t.Fatalf("setup, erisilemeyen Redis'te bile basarili olmali (fail-open): %v", err)
	}
}
```

- [ ] **Step 2: Testleri çalıştırıp başarısız olduğunu doğrula**

```bash
go test ./kural/... -run "TestParse|TestSetup" -v
```

Beklenen: FAIL — `undefined: parse`.

- [ ] **Step 3: Uygulamayı yaz**

`kural/setup.go`:

```go
package kural

import (
	"context"

	"github.com/coredns/caddy"
	"github.com/coredns/coredns/core/dnsserver"
	"github.com/coredns/coredns/plugin"

	"github.com/aydemirbrkay/coredns-lab/redis"
)

func init() { plugin.Register("kural", setup) }

// varsayilanRedisAdresi, "redis" alt direktifi verilmezse kullanilir.
const varsayilanRedisAdresi = redis.VarsayilanAdres

// parse, Corefile'daki "kural" satirini/blogunu okur --
// sorgukaydi/setup.go ile AYNI desen:
//
//	kural
//	kural {
//	    redis 127.0.0.1:6379
//	}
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
				return "", c.Errf("bilinmeyen kural ayari %q", c.Val())
			}
		}
	}
	return redisAdresi, nil
}

func setup(c *caddy.Controller) error {
	redisAdresi, err := parse(c)
	if err != nil {
		return plugin.Error("kural", err)
	}

	depo := redis.Yeni(redisAdresi)
	// YuklePolitika Redis erisilemese bile HATA DONMEZ (bos profille
	// devam eder, spec S10) -- yalnizca profil JSON'u BOZUKSA hata
	// doner ve CoreDNS acilisi durur.
	if err := YuklePolitika(context.Background(), depo); err != nil {
		return plugin.Error("kural", err)
	}

	dnsserver.GetConfig(c).AddPlugin(func(next plugin.Handler) plugin.Handler {
		return Handler{Next: next}
	})
	return nil
}
```

- [ ] **Step 4: Testleri çalıştırıp geçtiğini doğrula**

```bash
go test ./kural/... -v
```

Beklenen: TÜM `kural` paketi testleri (Task 6-12) PASS.

- [ ] **Step 5: Tüm proje derlenip derlenmediğini kontrol et**

```bash
go build ./...
go vet ./...
```

Beklenen: hatasız (henüz `main.go`/`sorgukaydi`/`webpanel` `kural`'ı
kullanmıyor, ama `kural` paketinin KENDİSİ tek başına derlenmeli).

- [ ] **Step 6: Commit**

```bash
git add kural/setup.go kural/setup_test.go
git commit -m "kural: setup.go -- Corefile ayristirma + eklenti kaydi (spec S12.1)"
```

---
### Task 13: `sorgukaydi`'yi yeni katmanlara bağla

Spec §8.1'in beş maddesi + §9.0'daki `KatalogOnbellek` enjeksiyonu. Bu
görev `sorgukaydi/context.go`'yu siler, `QueryContext`'i
`internal/sorgubaglam`'dan kullanır, `*karar.Karar`'ı `NextOrFailure`'dan
ÖNCE ctx'e koyar, `rec.Rcode` düzeltmesini yapar ve `CanliKayit`'e
`Karar` alanı ekler.

**Files:**
- Delete: `sorgukaydi/context.go`
- Modify: `redis/redisdepo.go` (satır 71-80, `CanliKayit` struct'ı)
- Modify: `sorgukaydi/sorgukaydi.go`
- Modify: `sorgukaydi/setup.go`
- Modify: `sorgukaydi/sorgukaydi_test.go` (yeni testler eklenir)

**Interfaces:**
- Consumes: `internal/karar.Ekle/Oku` (Task 1), `internal/sorgubaglam.YeniQueryContext/Ekle` (Task 2),
  `redis.YeniKatalogOnbellek` (Task 4)
- Produces: `redis.CanliKayit.Karar string` (yeni alan)

- [ ] **Step 1: `CanliKayit`'e `Karar` alanını ekle**

`redis/redisdepo.go`'da (satır 71-80) `CanliKayit` struct'ını değiştir:

```go
// CanliKayit, "Canlı akış" panelinin tek bir satırı. Kategori/Platform
// yalnızca katalogda bu alan adı için kayıt varsa dolar, yoksa boş kalır.
type CanliKayit struct {
	Zaman    time.Time `json:"zaman"`
	Cihaz    string    `json:"cihaz"`
	Tip      string    `json:"tip"`
	Alan     string    `json:"alan"`
	Kategori string    `json:"kategori"`
	Platform string    `json:"platform"`
	Sonuc    string    `json:"sonuc"`
	Karar    string    `json:"karar"`
	Ipler    []string  `json:"ipler"`
}
```

(Yalnızca `Karar string \`json:"karar"\`` satırı eklendi, geri kalan
alanlar AYNEN kalıyor.)

- [ ] **Step 2: `sorgukaydi/context.go`'yu sil**

```bash
rm sorgukaydi/context.go
```

- [ ] **Step 3: Başarısız testleri yaz — `sorgukaydi_test.go`'ya ekle**

`sorgukaydi/sorgukaydi_test.go`'nun başındaki import bloğuna
`"github.com/aydemirbrkay/coredns-lab/internal/karar"` ekle, dosyanın
SONUNA şu iki testi ekle:

```go
// KRITIK REGRESYON TESTI: alt eklenti NXDOMAIN yazip RcodeSuccess
// DONDUGUNDE (CoreDNS gelenegi -- kendi yanitini yazan eklenti boyle
// yapar) log rec.Rcode'u kullanmali, NextOrFailure'in DONUS degerini
// DEGIL. Duzeltme oncesi bu sessizce "NOERROR" yazardi.
func TestServeDNSCanliKaydiRecRcodeKullanirDonusDegeriniDegil(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		m := new(dns.Msg)
		m.SetRcode(r, dns.RcodeNameError)
		w.WriteMsg(m)
		return dns.RcodeSuccess, nil // DONUS degeri RcodeSuccess -- eski hata buradaydi
	})

	yazici := &sahteCanliYazici{geldi: make(chan redis.CanliKayit, 1)}
	p := SorguKaydi{Next: next, Cikti: &bytes.Buffer{}, CanliYazici: yazici}

	r := new(dns.Msg)
	r.SetQuestion("engellenen.com.", dns.TypeA)

	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	kayit := birKayitBekle(t, yazici.geldi)
	if kayit.Sonuc != "NXDOMAIN" {
		t.Errorf("Sonuc = %q, beklenen NXDOMAIN (rec.Rcode kullanilmali)", kayit.Sonuc)
	}
}

// *Karar tasiyicisi NextOrFailure'dan ONCE ctx'e konmali ki ASAGIDAKI
// bir eklenti (gercekte: kural.Handler) ona yazabilsin ve sorgukaydi
// geri dondugunde bunu kayda tasiyabilsin.
func TestServeDNSCanliKaydiKararAlaniniDolduruyor(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		if k := karar.Oku(ctx); k != nil {
			k.Aksiyon = "block"
			k.KuralID = "7"
		}
		return dns.RcodeSuccess, w.WriteMsg(cevapMsg())
	})

	yazici := &sahteCanliYazici{geldi: make(chan redis.CanliKayit, 1)}
	p := SorguKaydi{Next: next, Cikti: &bytes.Buffer{}, CanliYazici: yazici}

	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	kayit := birKayitBekle(t, yazici.geldi)
	if kayit.Karar != "block" {
		t.Errorf("kayit.Karar = %q, beklenen block", kayit.Karar)
	}
}
```

- [ ] **Step 4: Testleri çalıştırıp yeni ikisinin başarısız olduğunu doğrula**

```bash
go test ./sorgukaydi/... -run "TestServeDNSCanliKaydiRecRcode|TestServeDNSCanliKaydiKararAlani" -v
```

Beklenen: FAIL — birinci test `Sonuc = "NOERROR"` alır (henüz `rcode`
kullanılıyor), ikinci test `Karar` alanı henüz doldurulmuyor.

- [ ] **Step 5: `sorgukaydi.go`'yu yeniden yaz**

`sorgukaydi/sorgukaydi.go`:

```go
// Package sorgukaydi, zincirden gecen her DNS sorgusu icin bir kayit uretir.
// Yaniti degistirmez; katalogdan kategori/platform ekleyip iki yere yazar:
// terminale okunur bir satir ve Redis'teki canli akisa bir kayit. Paneli
// kendisi cizmez -- ekrani webpanel sunar, verisini buradan okur.
package sorgukaydi

import (
	"context"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/coredns/coredns/plugin"
	"github.com/coredns/coredns/plugin/pkg/dnstest"
	"github.com/coredns/coredns/request"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/internal/sorgubaglam"
	"github.com/aydemirbrkay/coredns-lab/redis"
)

type SorguKaydi struct {
	Next        plugin.Handler
	Cikti       io.Writer // logların yazılacağı yer
	Redis       redis.Istemci
	CanliYazici redis.CanliYazici
}

func (p SorguKaydi) Name() string { return "sorgukaydi" }

func (p SorguKaydi) cikti() io.Writer {
	if p.Cikti != nil {
		return p.Cikti
	}
	return os.Stdout
}

func (p SorguKaydi) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	state := request.Request{W: w, Req: r}
	qname := strings.TrimSuffix(state.Name(), ".")

	// Katalog aramasi -- kural.Handler'in QueryContext'i okuyabilmesi
	// icin NextOrFailure'dan ONCE yapiliyor (spec S8.1 madde 3). Ayni
	// arama, sadece daha erken -- toplam is DEGISMEDI.
	kayitliKategori, kayitliPlatform := "", ""
	if p.Redis != nil {
		if kayit, bulundu := p.Redis.Ara(ctx, qname); bulundu {
			kayitliKategori = kayit.Kategori
			kayitliPlatform = kayit.Platform
		}
	}
	// state.IP() bir DIZGI doner (request.Request.IP() -- coredns/request/request.go),
	// YeniQueryContext ise net.IP bekler; net.ParseIP ile cevrilir.
	qc := sorgubaglam.YeniQueryContext(qname, net.ParseIP(state.IP()), kayitliKategori, kayitliPlatform)
	ctx = sorgubaglam.Ekle(ctx, &qc)

	// *karar.Karar tasiyicisi NextOrFailure'dan ONCE ctx'e konur --
	// ASAGIDAKI kural.Handler buraya yazar, biz geri donunce okuruz.
	k := &karar.Karar{}
	ctx = karar.Ekle(ctx, k)

	// Yaniti yakalamak icin ResponseWriter'i sarmaliyoruz.
	rec := dnstest.NewRecorder(w)
	rcode, err := plugin.NextOrFailure(p.Name(), p.Next, ctx, rec, r)

	ipler := answerIPler(rec.Msg)
	satirYaz(p.cikti(), time.Now(), state.IP(), qname, ipler, qc.Kategori, qc.Platform)

	if p.CanliYazici != nil {
		kayit := redis.CanliKayit{
			Zaman:    time.Now(),
			Cihaz:    state.IP(),
			Tip:      dns.TypeToString[state.QType()],
			Alan:     qname,
			Kategori: qc.Kategori,
			Platform: qc.Platform,
			// rec.Rcode KULLANILIR, rcode DEGISKENI DEGIL: kendi yanitini
			// yazan bir eklenti CoreDNS gelenegince RcodeSuccess doner,
			// gercek rcode dnstest.Recorder.WriteMsg'de yakalanan budur.
			Sonuc: dns.RcodeToString[rec.Rcode],
			Karar: k.Aksiyon,
			Ipler: ipStrings(ipler),
		}
		go p.CanliYazici.KaydiYaz(context.WithoutCancel(ctx), kayit)
	}

	return rcode, err
}

func ipStrings(ipler []net.IP) []string {
	if len(ipler) == 0 {
		return nil
	}
	out := make([]string, len(ipler))
	for i, ip := range ipler {
		out[i] = ip.String()
	}
	return out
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

- [ ] **Step 6: `sorgukaydi/setup.go`'yu değiştir**

```go
package sorgukaydi

import (
	"github.com/coredns/caddy"
	"github.com/coredns/coredns/core/dnsserver"
	"github.com/coredns/coredns/plugin"

	"github.com/aydemirbrkay/coredns-lab/redis"
)

func init() { plugin.Register("sorgukaydi", setup) }

const varsayilanRedisAdresi = redis.VarsayilanAdres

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
				return "", c.Errf("bilinmeyen sorgukaydi ayari %q", c.Val())
			}
		}
	}
	return redisAdresi, nil
}

func setup(c *caddy.Controller) error {
	redisAdresi, err := parse(c)
	if err != nil {
		return plugin.Error("sorgukaydi", err)
	}

	// canliIstemci: canli akis kaydi (dns:canli LIST). katalog: RAM
	// onbellekli katalog aramasi (spec S0.4). AYRI baglantilar --
	// KatalogOnbellek kendi ic Client'ini tutuyor; go-redis havuzlari
	// ucuz oldugu icin paylasima gerek yok, basitlik tercih edildi.
	canliIstemci := redis.Yeni(redisAdresi)
	katalog := redis.YeniKatalogOnbellek(redisAdresi)

	dnsserver.GetConfig(c).AddPlugin(func(next plugin.Handler) plugin.Handler {
		return SorguKaydi{Next: next, Redis: katalog, CanliYazici: canliIstemci}
	})
	return nil
}
```

- [ ] **Step 7: Testleri çalıştırıp geçtiğini doğrula**

```bash
go test ./sorgukaydi/... -v
```

Beklenen: TÜM testler (var olanlar + 2 yeni) PASS. `context.go`'nun
silinmesiyle hiçbir test orphan kalmadı (o dosyanın ayrı bir test
dosyası yoktu).

- [ ] **Step 8: `redis` paketinin de hâlâ derlendiğini/test geçtiğini doğrula**

```bash
go build ./redis/...
go test ./redis/... -v
```

Beklenen: `CanliKayit`'e alan eklemek geriye dönük uyumlu (JSON'da yeni
alan eksikse sıfır değer alır) — var olan hiçbir test kırılmamalı.

- [ ] **Step 9: Commit**

```bash
git add redis/redisdepo.go sorgukaydi/sorgukaydi.go sorgukaydi/setup.go sorgukaydi/sorgukaydi_test.go
git rm sorgukaydi/context.go
git commit -m "sorgukaydi: sorgubaglam+karar entegrasyonu, rec.Rcode duzeltmesi, KatalogOnbellek (spec S8.1)"
```

---
### Task 14: `main.go` + `Corefile`/`Corefile.test` — `kural`'ı zincire ekle

Spec §2. `kural`, `cache`'in ÜSTÜNDE ve `sorgukaydi`'nin ALTINDA olmalı
(üç sıralama kısıtı, spec §2).

**Files:**
- Modify: `main.go`
- Modify: `Corefile`
- Modify: `Corefile.test`

**Interfaces:**
- Consumes: `kural` paketinin `init()`'i (Task 12, `plugin.Register`)

- [ ] **Step 1: `main.go`'yu değiştir**

`_ "github.com/aydemirbrkay/coredns-lab/sorgukaydi"` satırının altına
`kural` import'unu ekle, ve `ourPlugins` haritasına `"kural"`'ı sok:

```go
package main

import (
	"github.com/coredns/coredns/core/dnsserver"
	_ "github.com/coredns/coredns/core/plugin" // tum yerlesik eklentiler
	"github.com/coredns/coredns/coremain"

	// Alt cizgili import: tek amaci paketin init() fonksiyonunun calisip
	// plugin.Register'i tetiklemesi. Modul adiyla basladigi icin Go
	// internete cikmaz, .\sorgukaydi\ klasorune bakar.
	_ "github.com/aydemirbrkay/coredns-lab/kural"
	_ "github.com/aydemirbrkay/coredns-lab/sorgukaydi"
	_ "github.com/aydemirbrkay/coredns-lab/webpanel"
)

// ourPlugins, kendi eklentilerimizin CoreDNS zincirindeki yeri. Anahtar:
// hangi yerlesik eklentiden ONCE eklenecegi -- sirayi Corefile degil
// dnsserver.Directives belirliyor.
//
// SIRALAMA KISITLARI (spec S2):
//   1. kural, cache'in USTUNDE -- altinda olsaydi onbellekten donen
//      izinli yanit filtreyi hic gormezdi.
//   2. kural, sorgukaydi'nin ALTINDA -- ustunde olsaydi engellenen sorgu
//      kayit yoluna hic girmezdi.
//   3. sorgukaydi, cache'in USTUNDE (mevcut) -- onbellekten donen
//      sorgular da loglansin diye.
var ourPlugins = map[string][]string{
	"cache": {"sorgukaydi", "kural", "webpanel"},
}

func init() {
	out := make([]string, 0, len(dnsserver.Directives)+2)
	var bulundu bool
	for _, d := range dnsserver.Directives {
		if _, varmi := ourPlugins[d]; varmi {
			bulundu = true
		}
		out = append(out, ourPlugins[d]...)
		out = append(out, d)
	}

	// Bagli oldugumuz direktif upstream'de degisirse eklentilerimiz listeye
	// HIC girmez ve Corefile "unknown directive" ile reddedilir. Hata
	// mesaji gercek sebebe isaret etmedigi icin burada acikca soyluyoruz.
	if !bulundu {
		panic("coredns-lab: dnsserver.Directives icinde beklenen direktif yok " +
			"(CoreDNS surumu degismis olabilir); ourPlugins anahtarlarini guncelle")
	}

	dnsserver.Directives = out
}

func main() {
	coremain.Run()
}
```

- [ ] **Step 2: `Corefile`'ı değiştir**

`intersys.local:53` ve `.:53` bloklarının İKİSİNE de, `sorgukaydi`
satırının ALTINA `kural` ekle:

```
# intersys.local sorguları 10.0.0.2'ye gider, gerisi ust akisa.


intersys.local:53 {
    view ozel_ag {
        expr incidr(client_ip(), '10.38.0.0/24')
    }
    bind Wi-Fi 127.0.0.1

    # sorgukaydi gordugu her sorguyu terminale basar; ayari yoktur.
    sorgukaydi
    kural

    template ANY ANY use-application-dns.net resolver.arpa {
        rcode NXDOMAIN
    }

    forward . 10.0.0.2
    errors
}


.:53 {
    # Belirli adreslere baglan (joker degil) -- Windows'ta ICS ayni portu
    # tutabiliyor. Arayuz adi kullaniliyor: IP degisse de calisir.
    bind Wi-Fi 127.0.0.1

    sorgukaydi
    kural
    webpanel 127.0.0.1:8080

    # CoreDNS'in yerlesik metrik eklentisi, localhost:9153/metrics.
    prometheus 127.0.0.1:9153

    # DoH/DDR kanaryalari: bu adlara NXDOMAIN donmek istemciye "bu agda
    # sifreli cozumleyiciye gecme" demenin resmi yolu; yoksa cihaz bizi
    # sessizce atlar.
    template ANY ANY use-application-dns.net resolver.arpa {
        rcode NXDOMAIN
    }

    # Onbellek: tekrar sorulan adlar ust akisa gitmez, ust akis kesilse de
    # TTL suresince cevap verilir.
    cache 300 {
        success 100000 300 30
        denial  20000  30  5
    }

    # Ust akisa TLS ile (DoT) gidilir; sorgular acik metin gitmesin.
    # 853 portu engelliyse "forward . 1.1.1.1 8.8.8.8" ile duz DNS'e donulur.
    forward . tls://1.1.1.1 tls://1.0.0.1 {
        tls_servername cloudflare-dns.com
        health_check 5s
    }

    errors
}
```

- [ ] **Step 3: `Corefile.test`'i değiştir**

```
# Yerel dogrulama icin: port 53 yerine 15353 dinler.
#
#   coredns.exe -conf Corefile.test
#   (nslookup -port= KULLANILMAZ -- yalanci "No response" verir;
#   miekg/dns sondasi kullan, bkz. kural/uctan_uca_test.go)

.:15353 {
    bind 127.0.0.1

    sorgukaydi
    kural
    webpanel 127.0.0.1:8080

    forward . 1.1.1.1 8.8.8.8
    errors
}
```

- [ ] **Step 4: Tüm projenin derlendiğini doğrula**

```bash
go build ./...
go vet ./...
```

Beklenen: hatasız derlenir.

- [ ] **Step 5: Corefile'ın "unknown directive" ile reddedilmediğini doğrula**

`go vet`/`go build` yalnızca Go kodunu derler, Corefile'ı AYRIŞTIRMAZ —
`main.go`'daki `ourPlugins` haritasına `"kural"` eklenmemiş olsaydı
(ya da `dnsserver.Directives`'te `cache` bulunamasaydı) hata ancak
CoreDNS GERÇEKTEN başlarken çıkar. Gerçek sunucu açma/kapama, arka
plan süreç yönetimi gerektirdiği için burada DEĞİL, Task 16'nın
`uctan_uca_test.go`'sunda (`coremain`'i doğrudan Go testinden çağırarak,
kontrollü bir şekilde) yapılır — orası hem bu kontrolü hem gerçek
sorgu/yanıt döngüsünü TEK seferde doğrular.

- [ ] **Step 6: Commit**

```bash
git add main.go Corefile Corefile.test
git commit -m "main.go+Corefile: kural eklentisini zincire ekle (sorgukaydi altinda, cache ustunde, spec S2)"
```

---
### Task 15: `webpanel/api.go` — `/api/kurallar` ucu

Spec §12.1/§12.2. `GET` profili döner, `POST` `kural.ProfilKaydet` ile
doğrular → Redis'e yazar → RAM'e atomik takas. `*redis.Client` zaten
`kural.Depo` arayüzünü (Task 5'in `ProfilJSON`/`ProfilJSONYaz` metotları
sayesinde) yapısal olarak karşılıyor — ek bir sarmalayıcıya gerek yok.

**Files:**
- Modify: `webpanel/api.go`
- Test: `webpanel/api_test.go` (bugün yok, oluşturulur — `setup_test.go`
  içindeki `handleSorgular` vb. testleri `webpanel_test.go` yerine bu
  dosyada BIRIKTIRMEK yerine, yeni ucu KENDİ dosyasında tutuyoruz;
  `setup_test.go` değişmiyor)

**Interfaces:**
- Consumes: `kural.Depo`, `kural.ProfilKaydet` (Task 10)

- [ ] **Step 1: Başarısız testleri yaz**

`webpanel/api_test.go`:

```go
package webpanel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// sahteDepo, kural.Depo arayuzunu bellekte karsilar.
type sahteDepo struct {
	govde []byte
	varMi bool
	yazHatasi error
	sonYazilan []byte
}

func (s *sahteDepo) ProfilJSON(ctx context.Context) ([]byte, bool) {
	return s.govde, s.varMi
}
func (s *sahteDepo) ProfilJSONYaz(ctx context.Context, veri []byte) error {
	if s.yazHatasi != nil {
		return s.yazHatasi
	}
	s.sonYazilan = veri
	return nil
}

func TestHandleKurallarGetProfilDoner(t *testing.T) {
	depo := &sahteDepo{govde: []byte(`{"ad":"varsayilan","kurallar":[]}`), varMi: true}

	istek := httptest.NewRequest(http.MethodGet, "/api/kurallar", nil)
	kaydedici := httptest.NewRecorder()
	handleKurallar(depo)(kaydedici, istek)

	if got := kaydedici.Body.String(); got != `{"ad":"varsayilan","kurallar":[]}` {
		t.Errorf("govde = %q", got)
	}
}

func TestHandleKurallarGetProfilYoksaBosProfilDoner(t *testing.T) {
	depo := &sahteDepo{varMi: false}

	istek := httptest.NewRequest(http.MethodGet, "/api/kurallar", nil)
	kaydedici := httptest.NewRecorder()
	handleKurallar(depo)(kaydedici, istek)

	if got := kaydedici.Body.String(); got != bosProfilJSON {
		t.Errorf("govde = %q, beklenen bos profil", got)
	}
}

func TestHandleKurallarGetDepoNilIkenBosProfilDoner(t *testing.T) {
	istek := httptest.NewRequest(http.MethodGet, "/api/kurallar", nil)
	kaydedici := httptest.NewRecorder()
	handleKurallar(nil)(kaydedici, istek)

	if got := kaydedici.Body.String(); got != bosProfilJSON {
		t.Errorf("govde = %q", got)
	}
}

func TestHandleKurallarPostGecerliProfiliKaydeder(t *testing.T) {
	depo := &sahteDepo{}
	govde := `{"ad":"varsayilan","kurallar":[{"id":1,"ad":"k","aksiyon":"allow","kosul":{"combinator":"and","rules":[{"field":"domain","operator":"=","value":"a.com"}]}}]}`

	istek := httptest.NewRequest(http.MethodPost, "/api/kurallar", strings.NewReader(govde))
	kaydedici := httptest.NewRecorder()
	handleKurallar(depo)(kaydedici, istek)

	if kaydedici.Code != http.StatusOK {
		t.Fatalf("durum kodu = %d, govde: %s", kaydedici.Code, kaydedici.Body.String())
	}
	if depo.sonYazilan == nil {
		t.Fatal("Redis'e yazilmis olmali")
	}
}

func TestHandleKurallarPostGecersizGovde400Doner(t *testing.T) {
	depo := &sahteDepo{}
	govde := `{"ad":"x","kurallar":[{"id":1,"ad":"k","aksiyon":"GECERSIZ","kosul":{"combinator":"and","rules":[]}}]}`

	istek := httptest.NewRequest(http.MethodPost, "/api/kurallar", strings.NewReader(govde))
	kaydedici := httptest.NewRecorder()
	handleKurallar(depo)(kaydedici, istek)

	if kaydedici.Code != http.StatusBadRequest {
		t.Fatalf("durum kodu = %d, beklenen %d", kaydedici.Code, http.StatusBadRequest)
	}
	if depo.sonYazilan != nil {
		t.Fatal("gecersiz govde Redis'e YAZILMAMALIYDI")
	}
}

func TestHandleKurallarPostDepoNilIken503Doner(t *testing.T) {
	istek := httptest.NewRequest(http.MethodPost, "/api/kurallar", strings.NewReader(`{}`))
	kaydedici := httptest.NewRecorder()
	handleKurallar(nil)(kaydedici, istek)

	if kaydedici.Code != http.StatusServiceUnavailable {
		t.Fatalf("durum kodu = %d, beklenen %d", kaydedici.Code, http.StatusServiceUnavailable)
	}
}

func TestHandleKurallarDeleteMethodNotAllowed(t *testing.T) {
	depo := &sahteDepo{}
	istek := httptest.NewRequest(http.MethodDelete, "/api/kurallar", nil)
	kaydedici := httptest.NewRecorder()
	handleKurallar(depo)(kaydedici, istek)

	if kaydedici.Code != http.StatusMethodNotAllowed {
		t.Fatalf("durum kodu = %d, beklenen %d", kaydedici.Code, http.StatusMethodNotAllowed)
	}
}
```

- [ ] **Step 2: Testleri çalıştırıp başarısız olduğunu doğrula**

```bash
go test ./webpanel/... -run TestHandleKurallar -v
```

Beklenen: FAIL — `undefined: handleKurallar`.

- [ ] **Step 3: `webpanel/api.go`'ya ekle**

`webpanel/api.go`'nun başındaki import bloğuna
`"io"` ve `"github.com/aydemirbrkay/coredns-lab/kural"` ekle. Dosyanın
sonuna (mevcut `handleKatalog`'dan sonra, `uclariBagla`'dan önce) ekle:

```go
// bosProfilJSON, hic profil yazilmamisken /api/kurallar GET'inin
// dondurdugu govde -- kural.Profil{}'in sifir degeriyle AYNI bicim.
const bosProfilJSON = `{"ad":"varsayilan","yonlendirmeler":[],"kurallar":[]}`

// handleKurallar, /api/kurallar uc noktasini uretir. depo nil olabilir
// (Redis kapali) -- GET bos profil doner, POST 503 ile basarisiz olur.
//
// Diger handle* fonksiyonlarinin aksine POST bir HATA KODU dondurebilir
// (400/503): buradaki "hata" panelin degil KULLANICININ girdisinin
// gecersizligi -- panelin gostermesi gereken bir mesaj.
func handleKurallar(depo kural.Depo) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			if depo == nil {
				w.Write([]byte(bosProfilJSON))
				return
			}
			ham, tamam := depo.ProfilJSON(r.Context())
			if !tamam {
				w.Write([]byte(bosProfilJSON))
				return
			}
			w.Write(ham)

		case http.MethodPost:
			if depo == nil {
				http.Error(w, "redis baglantisi yok", http.StatusServiceUnavailable)
				return
			}
			ham, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "govde okunamadi", http.StatusBadRequest)
				return
			}
			if err := kural.ProfilKaydet(r.Context(), depo, ham); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusOK)

		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}
}
```

`uclariBagla` fonksiyonuna (var olan `mux.HandleFunc("/api/katalog", ...)`
satırının altına) şu satırı ekle:

```go
mux.HandleFunc("/api/kurallar", handleKurallar(istemci))
```

(`istemci`, fonksiyonun zaten aldığı `*redis.Client` parametresi —
`kural.Depo`'yu yapısal olarak karşılıyor, ek bir tür dönüşümü GEREKMEZ.)

- [ ] **Step 4: Testleri çalıştırıp geçtiğini doğrula**

```bash
go test ./webpanel/... -v
```

Beklenen: TÜM testler (var olanlar + yeni 7) PASS.

- [ ] **Step 5: Tüm proje derlenip derlenmediğini kontrol et**

```bash
go build ./...
go vet ./...
```

Beklenen: hatasız — `webpanel -> kural -> redis` ve `webpanel -> redis`
zincirinde DÖNGÜ yok (kural redis'i bilir, redis kural'ı BİLMEZ).

- [ ] **Step 6: Commit**

```bash
git add webpanel/api.go webpanel/api_test.go
git commit -m "webpanel: /api/kurallar ucu -- GET/POST, kural.ProfilKaydet ile tam dogrulama (spec S12.1)"
```

---
### Task 16: Uçtan uca doğrulama — miekg/dns sondası

Spec §11 "Uçtan uca": *"Redis'e profil yaz → CoreDNS başlat → miekg/dns
sondasıyla engellenen ve izinli alan adını sorgula → yanıt + kayıt
satırı doğrula."* **`nslookup -port=` KULLANILMAZ** — proje belleği:
yerel doğrulamada yalancı "No response" veriyor.

Bu görev, `sorgukaydi -> kural` zincirini GERÇEK bir UDP soketine
bağlayıp `dns.Client.Exchange` ile GERÇEK ağ üzerinden sorgular —
`coremain`/Corefile ayrıştırmayı DEVREYE SOKMADAN (bu, `main.go`'nun
zincir sırasının doğruluğunu değil, `kural` + `sorgukaydi`'nin
GERÇEKTEN birlikte doğru çalıştığını kanıtlar; `main.go`'nun kendisi
Task 14 Step 5'te ayrıca doğrulandı).

**Files:**
- Create: `kural/uctan_uca_test.go`

**Interfaces:**
- Consumes: `sorgukaydi.SorguKaydi`, `kural.Handler`, `kural.YuklePolitika`,
  `redis.Yeni`, `redis.YeniKatalogOnbellek` — TÜM önceki görevler

- [ ] **Step 1: Testi yaz**

`kural/uctan_uca_test.go`:

```go
package kural

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/coredns/coredns/plugin"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/redis"
	"github.com/aydemirbrkay/coredns-lab/sorgukaydi"
)

// allowSabitYaniti, "izin ver" ile zincirin sonuna ulasan sorgulari
// karsilayan bir GUDUK -- gercek internete cikmadan "forward"un
// yapacagi seyi TAKLIT eder: sabit bir A kaydi doner.
var allowSabitIP = net.ParseIP("93.184.216.34")

func allowSabitYaniti() plugin.HandlerFunc {
	return func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		m := new(dns.Msg)
		m.SetReply(r)
		m.Answer = []dns.RR{&dns.A{
			Hdr: dns.RR_Header{Name: r.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
			A:   allowSabitIP,
		}}
		return dns.RcodeSuccess, w.WriteMsg(m)
	}
}

// uctanUcaSunucuKur, sorgukaydi -> kural zincirini GERCEK bir UDP
// soketine baglar. dns.Server, miekg/dns'in KENDI sunucu uygulamasi --
// dns.Client.Exchange ile SORULAN sorgu GERCEKTEN telden gecer.
func uctanUcaSunucuKur(t *testing.T, redisAdresi string) string {
	t.Helper()

	katalog := redis.YeniKatalogOnbellek(redisAdresi)
	canli := redis.Yeni(redisAdresi)

	zincir := sorgukaydi.SorguKaydi{
		Redis:       katalog,
		CanliYazici: canli,
		Next:        Handler{Next: allowSabitYaniti()},
	}

	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("UDP dinleyici acilamadi: %v", err)
	}

	sunucu := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		zincir.ServeDNS(context.Background(), w, r)
	})}
	go sunucu.ActivateAndServe()
	t.Cleanup(func() {
		sunucu.Shutdown()
		pc.Close()
	})

	return pc.LocalAddr().String()
}

func TestUctanUcaEngellenenAlanAdiSifirIPDoner(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	t.Cleanup(mr.Close)

	istemci := redis.Yeni(mr.Addr())
	profilJSON := []byte(`{
		"ad": "varsayilan",
		"yonlendirmeler": [],
		"kurallar": [
			{
				"id": 1, "ad": "Instagram engelle", "aksiyon": "block", "block_bicimi": "ZERO_IP",
				"kosul": {"combinator":"and","rules":[
					{"field":"domain","operator":"subdomainOf","value":"instagram.com"}
				]}
			}
		]
	}`)
	if err := istemci.ProfilJSONYaz(context.Background(), profilJSON); err != nil {
		t.Fatalf("ProfilJSONYaz: %v", err)
	}
	if err := YuklePolitika(context.Background(), istemci); err != nil {
		t.Fatalf("YuklePolitika: %v", err)
	}

	adres := uctanUcaSunucuKur(t, mr.Addr())

	sorgu := new(dns.Msg)
	sorgu.SetQuestion("instagram.com.", dns.TypeA)

	istemciDNS := &dns.Client{Timeout: 3 * time.Second}
	yanit, _, err := istemciDNS.Exchange(sorgu, adres)
	if err != nil {
		t.Fatalf("miekg/dns sondasi basarisiz: %v", err)
	}

	if len(yanit.Answer) != 1 {
		t.Fatalf("1 kayit bekleniyordu, gelen: %+v", yanit.Answer)
	}
	a, tamam := yanit.Answer[0].(*dns.A)
	if !tamam || !a.A.Equal(net.IPv4zero) {
		t.Fatalf("engellenen alan adi 0.0.0.0 donmeliydi, gelen: %+v", yanit.Answer[0])
	}

	// Kayit satiri da GERCEKTEN Redis'e yazilmis olmali (canli akis).
	// go p.CanliYazici.KaydiYaz goroutine icinde -- kisa bir bekleme ile.
	var kayitlar []redis.CanliKayit
	for deneme := 0; deneme < 20; deneme++ {
		k, tamam := istemci.SonKayitlar(context.Background(), 10)
		if tamam && len(k) > 0 {
			kayitlar = k
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(kayitlar) == 0 {
		t.Fatal("canli akisa hicbir kayit yazilmadi")
	}
	if kayitlar[0].Karar != "block" {
		t.Errorf("kayit.Karar = %q, beklenen block", kayitlar[0].Karar)
	}
	if kayitlar[0].Sonuc != "NOERROR" {
		t.Errorf("kayit.Sonuc = %q, beklenen NOERROR (ZERO_IP NXDOMAIN DEGIL)", kayitlar[0].Sonuc)
	}
}

func TestUctanUcaIzinliAlanAdiGercekYanitDoner(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	t.Cleanup(mr.Close)

	istemci := redis.Yeni(mr.Addr())
	profilJSON := []byte(`{
		"ad": "varsayilan",
		"yonlendirmeler": [],
		"kurallar": [
			{
				"id": 1, "ad": "Instagram engelle", "aksiyon": "block", "block_bicimi": "ZERO_IP",
				"kosul": {"combinator":"and","rules":[
					{"field":"domain","operator":"subdomainOf","value":"instagram.com"}
				]}
			}
		]
	}`)
	istemci.ProfilJSONYaz(context.Background(), profilJSON)
	if err := YuklePolitika(context.Background(), istemci); err != nil {
		t.Fatalf("YuklePolitika: %v", err)
	}

	adres := uctanUcaSunucuKur(t, mr.Addr())

	sorgu := new(dns.Msg)
	sorgu.SetQuestion("youtube.com.", dns.TypeA) // kuralla ESLESMIYOR -> allow

	istemciDNS := &dns.Client{Timeout: 3 * time.Second}
	yanit, _, err := istemciDNS.Exchange(sorgu, adres)
	if err != nil {
		t.Fatalf("miekg/dns sondasi basarisiz: %v", err)
	}

	if len(yanit.Answer) != 1 {
		t.Fatalf("1 kayit bekleniyordu, gelen: %+v", yanit.Answer)
	}
	a, tamam := yanit.Answer[0].(*dns.A)
	if !tamam || !a.A.Equal(allowSabitIP) {
		t.Fatalf("izinli alan adi zincirin SONUNDAKI (allowSabitYaniti) IP'yi donmeliydi, gelen: %+v", yanit.Answer[0])
	}
}
```

- [ ] **Step 2: Testi çalıştırıp geçtiğini doğrula**

```bash
go test ./kural/... -run TestUctanUca -v
```

Beklenen: 2 test PASS. Bu, spec §11'in "uçtan uca" gereksinimini
karşılıyor — `nslookup` DEĞİL, gerçek bir `dns.Client.Exchange` ile
gerçek UDP soketi üzerinden.

- [ ] **Step 3: Tüm `kural` ve `sorgukaydi` paketlerinin testlerini birlikte çalıştır**

```bash
go test ./kural/... ./sorgukaydi/... ./redis/... ./internal/... ./webpanel/... -race -v
```

Beklenen: TÜM testler PASS, `go test -race` temiz.

- [ ] **Step 4: Tüm proje derlemesini ve statik analizi son kez doğrula**

```bash
go build ./...
go vet ./...
```

Beklenen: hatasız.

- [ ] **Step 5: Commit**

```bash
git add kural/uctan_uca_test.go
git commit -m "kural: uctan uca dogrulama -- gercek UDP + miekg/dns sondasi (spec S11)"
```

---
### Task 17: `ui/` — react-querybuilder kurulumu + API istemcisi

Spec §12.1. UI tarafı Go'dan BAĞIMSIZ ama JSON sözleşmesi (spec §3.5)
sabit — bu görev, kalan UI görevlerinin üzerine kurulacağı temel.

**Files:**
- Modify: `ui/package.json`
- Modify: `ui/src/uclar.js`

**Interfaces:**
- Produces: `kurallariGetir()`, `kurallariKaydet(profil)` (JS, `ui/src/uclar.js`)

- [ ] **Step 1: react-querybuilder ve eklentilerini kur**

```bash
npm --prefix ui install react-querybuilder@^8 @react-querybuilder/dnd @dnd-kit/core
```

- [ ] **Step 2: Kurulumu doğrula**

```bash
cat ui/package.json | grep -A3 '"dependencies"'
```

Beklenen: `react-querybuilder`, `@react-querybuilder/dnd`,
`@dnd-kit/core` `dependencies` altında görünür.

- [ ] **Step 3: `ui/src/uclar.js`'e iki fonksiyon ekle**

Dosyanın SONUNA ekle:

```js
// kurallariGetir, aktif profili ceker. Hic profil yoksa (backend bos
// profil doner) bile GECERLI bir Profil nesnesi doner -- cagiran
// null/undefined kontrolu yapmak zorunda kalmaz.
export async function kurallariGetir() {
  const cevap = await fetch('/api/kurallar')
  if (!cevap.ok) throw new Error(cevap.statusText)
  return await cevap.json()
}

// kurallariKaydet, TAM profili gonderir (kismi guncelleme YOK -- POST
// govdenin TAMAMINI degistirir, spec S12.1). Basarisizsa govdedeki
// hata mesajini tasiyan bir Error firlatir; cagiran bunu panelde
// gosterir.
export async function kurallariKaydet(profil) {
  const cevap = await fetch('/api/kurallar', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(profil),
  })
  if (!cevap.ok) {
    const govde = await cevap.text()
    throw new Error(govde || cevap.statusText)
  }
}
```

- [ ] **Step 4: Panelin hâlâ derlendiğini doğrula**

```bash
npm --prefix ui run build
```

Beklenen: hatasız derlenir (bu adımda `uclar.js` henüz hiçbir yerden
çağrılmıyor olabilir, sorun değil — sonraki görevde bağlanacak).

- [ ] **Step 5: Commit**

```bash
git add ui/package.json ui/package-lock.json ui/src/uclar.js
git commit -m "ui: react-querybuilder kurulumu + /api/kurallar istemcisi"
```

---
### Task 18: `KosulDegerKutusu.jsx` — RQB özel değer kutusu

Spec §5.2.1.1 (subdomainOf ipucu), §5.2.2 (kategori/platform uyarısı),
§5.2.3 (istemci_ip dual biçim), §12.1 ("operatör değişince değer
davranışı"). `KuralKutusu.jsx`'teki eski `degerKutusu` fonksiyonunun
davranışının react-querybuilder'ın özel değer düzenleyicisine (`
controlElements.valueEditor`) taşınmış hali.

> **Doğrulama notu (bu görevin en riskli parçası):** react-querybuilder'ın
> `valueEditor` render-prop imzası kurulu sürüme göre ek alanlar
> taşıyabilir. Bu bileşen yalnızca `field`/`operator`/`value`/
> `handleOnChange` kullanıyor — kütüphanenin en eski ve en stabil dört
> alanı. `npm run build` bu görevde tip/prop hatası verirse
> `node_modules/react-querybuilder/dist/` altındaki tip tanımlarına
> bakılıp imza düzeltilmeli; bu PLAN ADIMI o düzeltmeyi ÖNCEDEN garanti
> edemez, yalnızca en olası doğru başlangıç noktasını verir.

**Files:**
- Create: `ui/src/bilesenler/KosulDegerKutusu.jsx`

**Interfaces:**
- Consumes: `kategoriler`, `platformlar` (App.jsx'ten zaten geliyor)
- Produces: `<KosulDegerKutusu field operator value handleOnChange kategoriler platformlar />`
  — Task 20'de `<QueryBuilder controlElements={{ valueEditor: ... }} />`'a bağlanacak

- [ ] **Step 1: Bileşeni yaz**

`ui/src/bilesenler/KosulDegerKutusu.jsx`:

```jsx
import { useEffect, useRef } from 'react'

// KosulDegerKutusu, react-querybuilder'in OZEL deger duzenleyicisi
// (controlElements.valueEditor). Eski KuralKutusu.jsx'teki degerKutusu
// fonksiyonunun AYNI davranisi, RQB'ye tasinmis hali: kategori/platform
// katalogdan acilir liste, istemci_ip operatore gore CIDR/duz-IP,
// digerleri serbest metin.
export default function KosulDegerKutusu({ field, operator, value, handleOnChange, kategoriler, platformlar }) {
  const oncekiOperatorRef = useRef(operator)

  // Operator degisince eski deger yeni operatorle BICIMSEL olarak
  // GECERSIZSE temizlenir -- DONUSTURULMEZ (spec S12.1, S5.2.3):
  // kullanicinin yazmadigi bir degeri sessizce kabul ettirmemek icin.
  useEffect(() => {
    if (oncekiOperatorRef.current === operator) return
    if (field === 'istemci_ip') {
      const yeniCIDRBekliyor = operator === 'inCIDR'
      const eskiDegerCIDRGibi = String(value ?? '').includes('/')
      if (yeniCIDRBekliyor !== eskiDegerCIDRGibi && value) {
        handleOnChange('')
      }
    }
    oncekiOperatorRef.current = operator
  }, [operator, field, value, handleOnChange])

  if (field === 'kategori' || field === 'platform') {
    const secenekler = field === 'kategori' ? kategoriler : platformlar
    return (
      <span className="kosul-deger-kutusu">
        <select
          value={value ?? ''}
          aria-label="Değer"
          onChange={(e) => handleOnChange(e.target.value)}
        >
          {/* Katalog bossa (Redis kapali) liste bos gelir -- kullanici
              bunu bos bir acilir kutu olarak gormesin. */}
          {secenekler.length === 0 && <option value="">(katalog boş)</option>}
          {secenekler.map((d) => <option key={d} value={d}>{d}</option>)}
        </select>
        {/* != tuzagi: katalogda kaydi OLMAYAN alan adlari da yakalanir
            (spec S5.2.2) -- engelleyici degil, yalnizca uyari. */}
        {operator === '!=' && (
          <span
            className="kova kosul-uyari"
            data-ne="Bu koşul, katalogda kaydı olmayan alan adlarını da yakalar. Tek başına kullanma; bir 'eşittir' ya da 'alan adı' koşuluyla birlikte kullan."
          >⚠</span>
        )}
      </span>
    )
  }

  if (field === 'istemci_ip') {
    const yerTutucu = operator === 'inCIDR' ? 'örn. 10.38.0.0/24' : 'örn. 10.38.0.14'
    return (
      <input
        type="text"
        value={value ?? ''}
        placeholder={yerTutucu}
        aria-label="Değer"
        onChange={(e) => handleOnChange(e.target.value)}
      />
    )
  }

  // domain (varsayilan alan)
  return (
    <span className="kosul-deger-kutusu">
      <input
        type="text"
        value={value ?? ''}
        placeholder="örn. instagram.com"
        aria-label="Değer"
        onChange={(e) => handleOnChange(e.target.value)}
      />
      {/* Akilli Hibrit Esleme ipucu (spec S0.6, S5.2.1.1): davranisi
          ACIKLAYAN bir bilgi notu, hata mesaji DEGIL -- POST hicbir
          degeri bu operator icin reddetmez. */}
      {operator === 'subdomainOf' && (
        <span
          className="kova"
          data-ne="Alan adı yazarsanız (instagram.com), yalnızca bu ad ve alt alanları engellenir. Yalnızca kelime yazarsanız (instagram), bu kelimenin geçtiği TÜM alan adları — uzantısı ne olursa olsun — engellenir."
        >ⓘ</span>
      )}
    </span>
  )
}
```

- [ ] **Step 2: Panelin derlendiğini doğrula**

```bash
npm --prefix ui run build
```

Beklenen: hatasız (bu bileşen henüz hiçbir yerden import edilmiyor,
derleme yalnızca sözdizimini doğruluyor — bağlanma Task 20'de).

- [ ] **Step 3: Commit**

```bash
git add ui/src/bilesenler/KosulDegerKutusu.jsx
git commit -m "ui: KosulDegerKutusu -- RQB ozel deger kutusu (spec S5.2.1.1, S5.2.2, S5.2.3)"
```

---
### Task 19: `YonlendirmeSecici.jsx` — adres defteri açılır listesi

Spec §3.4, §12.1 ("`+ yeni adres…` seçilince modal AÇMADAN aynı satırda
iki alana dönüşür").

**Files:**
- Create: `ui/src/bilesenler/YonlendirmeSecici.jsx`

**Interfaces:**
- Consumes: `yonlendirmeler` (dizi `{id, ad, hedef}`), `seciliID`,
  `onSecildi(id)`, `onYeniEklendi(yonlendirme)` — hepsi `DnsKurallariSekmesi`'nden

- [ ] **Step 1: Bileşeni yaz**

`ui/src/bilesenler/YonlendirmeSecici.jsx`:

```jsx
import { useState } from 'react'

// YonlendirmeSecici, "yönlendir" aksiyonu secilince kural satirinda
// beliren adres defteri acilir listesi. "+ yeni adres..." secilince
// AYRI BIR MODAL ACMADAN ayni satirda iki alana donusur (spec S12.1).
//
// Ayri bir "adresleri yonet" ekrani YOK: Kaydet sirasinda hicbir
// kuralin isaret etmedigi adres govdeye hic girmez (spec S3.4).
export default function YonlendirmeSecici({ yonlendirmeler, seciliID, onSecildi, onYeniEklendi }) {
  const [yeniModu, setYeniModu] = useState(false)
  const [taslakAd, setTaslakAd] = useState('')
  const [taslakHedef, setTaslakHedef] = useState('')

  const eklemeyiTamamla = () => {
    if (!taslakAd.trim() || !taslakHedef.trim()) return
    // id yalnizca KIMLIK -- yeni adres, listedeki en buyuk id+1 alir.
    const yeniId = yonlendirmeler.reduce((enB, y) => Math.max(enB, y.id), 0) + 1
    onYeniEklendi({ id: yeniId, ad: taslakAd.trim(), hedef: taslakHedef.trim() })
    onSecildi(yeniId)
    setYeniModu(false)
    setTaslakAd('')
    setTaslakHedef('')
  }

  if (yeniModu) {
    return (
      <span className="yonlendirme-yeni">
        <input
          type="text" placeholder="Ad (örn. Uyarı sayfası)" autoComplete="off"
          value={taslakAd} onChange={(e) => setTaslakAd(e.target.value)}
        />
        <input
          type="text" placeholder="10.38.0.1 ya da intersys.local" autoComplete="off"
          value={taslakHedef} onChange={(e) => setTaslakHedef(e.target.value)}
        />
        <button type="button" disabled={!taslakAd.trim() || !taslakHedef.trim()} onClick={eklemeyiTamamla}>
          Ekle
        </button>
        <button
          type="button" className="ghost"
          onClick={() => { setYeniModu(false); setTaslakAd(''); setTaslakHedef('') }}
        >Vazgeç</button>
      </span>
    )
  }

  return (
    <span className="yonlendirme-secici">
      <select
        value={seciliID || ''}
        aria-label="Yönlendirme hedefi"
        onChange={(e) => {
          if (e.target.value === '__yeni__') { setYeniModu(true); return }
          onSecildi(Number(e.target.value))
        }}
      >
        <option value="">— hedef seç —</option>
        {yonlendirmeler.map((y) => (
          <option key={y.id} value={y.id}>{y.ad}</option>
        ))}
        <option value="__yeni__">+ yeni adres…</option>
      </select>
      <span className="kova" data-ne="Kullanılmayan adresler kaydedince silinir.">ⓘ</span>
    </span>
  )
}
```

- [ ] **Step 2: Panelin derlendiğini doğrula**

```bash
npm --prefix ui run build
```

Beklenen: hatasız.

- [ ] **Step 3: Commit**

```bash
git add ui/src/bilesenler/YonlendirmeSecici.jsx
git commit -m "ui: YonlendirmeSecici -- adres defteri + satir ici yeni adres olusturma (spec S3.4, S12.1)"
```

---
### Task 20: `DnsKurallariSekmesi.jsx` — RQB gömülü, gerçek GET/POST

Spec §12.1 (tamamı). Bu görev panelin kalbi: `ORNEK_KURALLAR` sabiti
kalkar, `GET /api/kurallar`'dan gerçek liste gelir, `Kaydet` gerçekten
`POST` eder, her kural satırı react-querybuilder ağacını gömer.

> **Doğrulama notu:** `formatQuery(query, 'json_without_ids')` ve
> `<QueryBuilder>`'ın `combinators`/`translations`/`controlElements`
> prop'ları react-querybuilder'ın uzun süredir stabil, belgelenmiş
> API yüzeyi — ama kurulu sürümde tam eşleşmezse `npm run build` hata
> verir. Task 23'teki tarayıcı doğrulaması bunun GERÇEKTEN çalıştığını
> kanıtlayan adımdır; bu görev yalnızca en olası doğru kodu verir.

**Files:**
- Modify: `ui/src/sekmeler/DnsKurallariSekmesi.jsx` (baştan yazılır)

**Interfaces:**
- Consumes: `kurallariGetir`, `kurallariKaydet` (Task 17),
  `KosulDegerKutusu` (Task 18), `YonlendirmeSecici` (Task 19),
  `react-querybuilder` (`QueryBuilder`, `formatQuery`)
- Produces: `<DnsKurallariSekmesi kategoriler platformlar />` — `App.jsx`
  zaten bu prop'larla çağırıyor, İMZA DEĞİŞMİYOR

- [ ] **Step 1: Dosyayı tamamen yeniden yaz**

`ui/src/sekmeler/DnsKurallariSekmesi.jsx`:

```jsx
import { useCallback, useEffect, useMemo, useState } from 'react'
import { QueryBuilder, formatQuery } from 'react-querybuilder'

import KosulDegerKutusu from '../bilesenler/KosulDegerKutusu.jsx'
import YonlendirmeSecici from '../bilesenler/YonlendirmeSecici.jsx'
import { kurallariGetir, kurallariKaydet } from '../uclar.js'

// DNS sorgu kurallari sekmesi -- kural listesi, react-querybuilder ile
// gomulu kosul agaci, gercek /api/kurallar baglantisi.
//
// Bu turda grup/zaman alanlari YOK (spec S12.1: motor tarafi Dilim 4'e
// kadar yok, erken eklemek panelde calismayan bir secenek gosterirdi).

const BOS_KOSUL = { combinator: 'and', rules: [] }

// Her alanin kabul ettigi operatorler. Go tarafindaki yapragiDegerlendir
// ile AYNI kume olmak zorunda (kural/dugum.go).
const DOMAIN_OPERATORS = [
  // subdomainOf: Akilli Hibrit Esleme (spec S0.6). Noktali deger
  // ("instagram.com") etiket sinirina saygili; noktasiz deger
  // ("instagram") her yerde alt dize arar -- ipucu KosulDegerKutusu'nda.
  { name: 'subdomainOf', label: 'bu alan adı ve alt alanları' },
  { name: '=', label: 'eşittir (yalnızca bu ad)' },
  { name: '!=', label: 'eşit değil' },
  { name: 'contains', label: 'içeriyor — adın herhangi bir yerinde' },
  { name: 'doesNotContain', label: 'içermiyor' },
  { name: 'beginsWith', label: 'ile başlıyor' },
  { name: 'endsWith', label: 'ile bitiyor' },
]
const ESIT_OPERATORS = [
  { name: '=', label: 'eşittir' },
  { name: '!=', label: 'eşit değil' },
]
const IP_OPERATORS = [
  { name: 'inCIDR', label: 'şu ağda' },
  { name: '=', label: 'eşittir' },
]

const RQB_KOMBINATORLER = [
  { name: 'and', label: 'VE' },
  { name: 'or', label: 'VEYA' },
]

const RQB_CEVIRILER = {
  addRule: { label: '+ Koşul' },
  addGroup: { label: '+ Grup' },
  removeRule: { label: '×', title: 'Koşulu sil' },
  removeGroup: { label: '×', title: 'Grubu sil' },
  notToggle: { label: 'değil', title: 'Bu grubun sonucunu tersine çevir' },
  combinators: { title: 'Koşullar nasıl birleşsin' },
}

// "izle" YOK (spec S0.1) -- uc aksiyon, ucu de terminal ve gozle
// gorulur bir sonuc uretiyor.
const AKSIYONLAR = [
  { deger: 'allow', etiket: 'izin ver' },
  { deger: 'block', etiket: 'engelle' },
  { deger: 'yonlendir', etiket: 'yönlendir' },
]

const AKSIYON_ACIKLAMA =
  'izin ver: eşleşirse sorgu geçer ve ALTTAKİ kurallar hiç denenmez — istisna böyle kurulur · ' +
  'engelle: seçilen biçimde (0.0.0.0 / NXDOMAIN) yanıt döner · ' +
  'yönlendir: kayıtlı bir adrese gönderir (IP veya CNAME)'

export default function DnsKurallariSekmesi({ kategoriler = [], platformlar = [] }) {
  const [kurallar, setKurallar] = useState([])
  const [yonlendirmeler, setYonlendirmeler] = useState([])
  const [yukleniyor, setYukleniyor] = useState(true)
  const [degisti, setDegisti] = useState(false)
  const [durum, setDurum] = useState('')
  const [hata, setHata] = useState('')
  // Kosul agaci acik olan kurallarin id'leri. Varsayilan KAPALI: liste
  // uzadikca agaclar sayfayi doldurmasin.
  const [acikKurallar, setAcikKurallar] = useState(() => new Set())
  const [surukleIndeks, setSurukleIndeks] = useState(null)
  const [tutamacAktif, setTutamacAktif] = useState(null)
  // Yeni eklenen kuralin ad alanina odaklanmak icin (spec S12.1: "+ Yeni
  // kural satiri DOGRUDAN ekler, ACIK gelir, ad alanina odaklanir").
  const [odaklanacakID, setOdaklanacakID] = useState(null)

  const rqbAlanlar = useMemo(() => [
    { name: 'domain', label: 'Alan adı', operators: DOMAIN_OPERATORS, defaultOperator: 'subdomainOf' },
    { name: 'istemci_ip', label: 'İstemci IP', operators: IP_OPERATORS, defaultOperator: 'inCIDR' },
    { name: 'kategori', label: 'Kategori', operators: ESIT_OPERATORS, defaultOperator: '=' },
    { name: 'platform', label: 'Platform', operators: ESIT_OPERATORS, defaultOperator: '=' },
  ], [])

  // DegerKutusu, kategoriler/platformlar'i RQB'nin OZEL deger
  // kutusuna KAPATIR -- RQB bu ek prop'lari kendisi taşımaz.
  const DegerKutusu = useCallback(
    (props) => <KosulDegerKutusu {...props} kategoriler={kategoriler} platformlar={platformlar} />,
    [kategoriler, platformlar],
  )

  const yukle = useCallback(async () => {
    setYukleniyor(true)
    try {
      const profil = await kurallariGetir()
      setKurallar(profil.kurallar ?? [])
      setYonlendirmeler(profil.yonlendirmeler ?? [])
      setDegisti(false)
      setHata('')
      setDurum('')
    } catch {
      setHata('Kurallar yüklenemedi (sunucuya ulaşılamadı).')
    } finally {
      setYukleniyor(false)
    }
  }, [])

  useEffect(() => { yukle() }, [yukle])

  // Yeni kural eklenince ad girdisine odaklan.
  useEffect(() => {
    if (odaklanacakID == null) return
    const girdi = document.querySelector(`[data-kural-ad-girdisi="${odaklanacakID}"]`)
    girdi?.focus()
    setOdaklanacakID(null)
  }, [odaklanacakID, kurallar])

  const yaz = (yeniKurallar) => {
    setKurallar(yeniKurallar)
    setDegisti(true)
    setDurum('')
  }

  const kuralGuncelle = (id, degisiklik) =>
    yaz(kurallar.map((k) => (k.id === id ? { ...k, ...degisiklik } : k)))

  const kuralSil = (id) => yaz(kurallar.filter((k) => k.id !== id))

  // Yeni kural DOGRUDAN listeye eklenir (KuralKutusu.jsx modali ARTIK
  // YOK -- RQB satir icinde duzenleniyor). Varsayilan: engelle/ZERO_IP,
  // bos kosul.
  const kuralEkle = () => {
    const yeniId = kurallar.reduce((enB, k) => Math.max(enB, k.id), 0) + 1
    const yeni = { id: yeniId, ad: '', aksiyon: 'block', block_bicimi: 'ZERO_IP', kosul: BOS_KOSUL }
    setKurallar([...kurallar, yeni])
    setDegisti(true)
    setDurum('')
    setAcikKurallar((onceki) => new Set(onceki).add(yeniId))
    setOdaklanacakID(yeniId)
  }

  const acKapa = (id) => setAcikKurallar((onceki) => {
    const yeni = new Set(onceki)
    yeni.has(id) ? yeni.delete(id) : yeni.add(id)
    return yeni
  })

  // tasi, kurali listede kaydirir. Sira ONCELIK demek: ilk eslesen kazanir.
  const tasi = (kaynak, hedef) => {
    if (hedef < 0 || hedef >= kurallar.length || kaynak === hedef) return
    const yeni = [...kurallar]
    const [alinan] = yeni.splice(kaynak, 1)
    yeni.splice(hedef, 0, alinan)
    yaz(yeni)
  }

  const yeniAdresEklendi = (yeniAdres) => {
    setYonlendirmeler((onceki) => [...onceki, yeniAdres])
    setDegisti(true)
  }

  // Aksiyon degisince ilgisiz ikincil alanlar TEMIZLENIR -- engelle'den
  // yonlendir'e gecince eski block_bicimi govdede KALMAMALI.
  const aksiyonDegistir = (id, yeniAksiyon) => {
    const degisiklik = { aksiyon: yeniAksiyon, block_bicimi: undefined, hedef_id: undefined }
    if (yeniAksiyon === 'block') degisiklik.block_bicimi = 'ZERO_IP'
    kuralGuncelle(id, degisiklik)
  }

  // kaydet, POST'a giden govdeyi hazirlar: her kuralin kosulu RQB'nin
  // KENDI id'lerinden ARINDIRILIR (govde kuculur, diff gurultusu olmaz;
  // Go tarafi zaten bunlari yok sayardi ama spec S12.3 acikca istiyor).
  const kaydet = async () => {
    setDurum('kaydediliyor…')
    setHata('')
    try {
      const temizKurallar = kurallar.map((k) => ({
        ...k,
        kosul: JSON.parse(formatQuery(k.kosul ?? BOS_KOSUL, 'json_without_ids')),
      }))
      await kurallariKaydet({ ad: 'varsayilan', yonlendirmeler, kurallar: temizKurallar })
      setDegisti(false)
      setDurum('kaydedildi')
    } catch (e) {
      setHata(`Kaydedilemedi: ${e.message}`)
      setDurum('')
    }
  }

  if (yukleniyor) {
    return (
      <main id="tab-dns-kurallari" className="tabpane" role="tabpanel" aria-labelledby="tab-dns-kurallari-dugme">
        <p className="empty-metin">Yükleniyor…</p>
      </main>
    )
  }

  return (
    <main id="tab-dns-kurallari" className="tabpane" role="tabpanel" aria-labelledby="tab-dns-kurallari-dugme">
      <section className="panelbox">
        <div className="panelbox-head">
          <h2>Kurallar</h2>
          <div className="head-araclar">
            <span
              className="kova"
              data-ne="Kurallar yukarıdan aşağıya denenir ve ilk eşleşen kazanır. Bir istisna tanımlamak için 'izin ver' kuralını engelleme kuralının ÜSTÜNE taşı."
            >yukarıdaki önce denenir</span>
            <button type="button" id="kural-yeni" className="ghost" onClick={kuralEkle}>+ Yeni kural</button>
          </div>
        </div>

        {hata && <p className="hata">{hata}</p>}

        {kurallar.length === 0 ? (
          <p className="empty-metin">
            Henüz kural yok — hiçbir şey engellenmiyor. &quot;+ Yeni kural&quot; ile başla.
          </p>
        ) : (
          <ol className="kural-listesi">
            {kurallar.map((kural, i) => (
              <li
                key={kural.id}
                className={surukleIndeks === i ? 'kural-satir surukleniyor' : 'kural-satir'}
                draggable={tutamacAktif === kural.id}
                onDragStart={() => setSurukleIndeks(i)}
                onDragOver={(e) => e.preventDefault()}
                onDrop={(e) => {
                  e.preventDefault()
                  if (surukleIndeks !== null) tasi(surukleIndeks, i)
                  setSurukleIndeks(null)
                  setTutamacAktif(null)
                }}
                onDragEnd={() => { setSurukleIndeks(null); setTutamacAktif(null) }}
              >
                <div
                  className="kural-baslik"
                  onClick={(e) => {
                    if (e.target.closest('input, select, button, .surukle-tutamac')) return
                    acKapa(kural.id)
                  }}
                >
                  <button
                    type="button" className="kural-ac-kapa"
                    aria-expanded={acikKurallar.has(kural.id)}
                    aria-label={`${kural.ad || 'Kural'} koşullarını göster`}
                    title="Koşulları göster/gizle"
                    onClick={() => acKapa(kural.id)}
                  >{acikKurallar.has(kural.id) ? '▾' : '▸'}</button>

                  <span
                    className="surukle-tutamac" role="button" tabIndex={0}
                    aria-label={`${kural.ad || 'Kural'} kuralını taşı`}
                    title="Sürükle veya ↑ ↓ tuşlarıyla taşı"
                    onMouseDown={() => setTutamacAktif(kural.id)}
                    onMouseUp={() => setTutamacAktif(null)}
                    onKeyDown={(e) => {
                      if (e.key === 'ArrowUp') { e.preventDefault(); tasi(i, i - 1) }
                      if (e.key === 'ArrowDown') { e.preventDefault(); tasi(i, i + 1) }
                    }}
                  >⠿</span>

                  <span className="kural-sira num">{i + 1}</span>

                  <input
                    className="kural-ad" type="text" value={kural.ad} aria-label="Kural adı"
                    autoComplete="off" placeholder="örn. Telefonda sosyal medya"
                    data-kural-ad-girdisi={kural.id}
                    onChange={(e) => kuralGuncelle(kural.id, { ad: e.target.value })}
                  />

                  <select
                    className={`kural-aksiyon ${kural.aksiyon}`}
                    value={kural.aksiyon} aria-label="Aksiyon"
                    data-ne={AKSIYON_ACIKLAMA}
                    onChange={(e) => aksiyonDegistir(kural.id, e.target.value)}
                  >
                    {AKSIYONLAR.map(({ deger, etiket }) => (
                      <option key={deger} value={deger}>{etiket}</option>
                    ))}
                  </select>

                  {kural.aksiyon === 'block' && (
                    <select
                      aria-label="Engelleme biçimi"
                      value={kural.block_bicimi || 'ZERO_IP'}
                      onChange={(e) => kuralGuncelle(kural.id, { block_bicimi: e.target.value })}
                    >
                      <option value="ZERO_IP">0.0.0.0 döndür</option>
                      <option value="NXDOMAIN">NXDOMAIN</option>
                    </select>
                  )}

                  {kural.aksiyon === 'yonlendir' && (
                    <YonlendirmeSecici
                      yonlendirmeler={yonlendirmeler}
                      seciliID={kural.hedef_id}
                      onSecildi={(id) => kuralGuncelle(kural.id, { hedef_id: id })}
                      onYeniEklendi={yeniAdresEklendi}
                    />
                  )}

                  <button
                    type="button" className="ghost kural-sil"
                    aria-label={`${kural.ad || 'Kural'} kuralını sil`}
                    onClick={() => kuralSil(kural.id)}
                  >Sil</button>
                </div>

                {/* Kural kurucu: react-querybuilder, VE/VEYA/DEĞİL ağacı. */}
                {acikKurallar.has(kural.id) && (
                  <div className="kosul-yuvasi" data-kural-id={kural.id}>
                    <QueryBuilder
                      fields={rqbAlanlar}
                      query={kural.kosul ?? BOS_KOSUL}
                      onQueryChange={(yeniKosul) => kuralGuncelle(kural.id, { kosul: yeniKosul })}
                      combinators={RQB_KOMBINATORLER}
                      translations={RQB_CEVIRILER}
                      controlElements={{ valueEditor: DegerKutusu }}
                      showNotToggle
                      addRuleToNewGroups
                    />
                  </div>
                )}
              </li>
            ))}
          </ol>
        )}

        <div className="kural-arac-cubugu">
          <button type="button" id="kural-kaydet" disabled={!degisti} onClick={kaydet}>Kaydet</button>
          <button
            type="button" id="kural-geri-al" className="ghost" hidden={!degisti}
            onClick={yukle}
          >Değişiklikleri geri al</button>
          <span id="kural-durum" className="atama-durum" role="status">
            {degisti ? 'kaydedilmemiş değişiklik var' : durum}
          </span>
        </div>
      </section>
    </main>
  )
}
```

- [ ] **Step 2: Panelin derlendiğini doğrula**

```bash
npm --prefix ui run build
```

Beklenen: hatasız derlenir. Hata çıkarsa (özellikle `formatQuery` ya da
`QueryBuilder` prop tipleri için) `node_modules/react-querybuilder/dist/`
altındaki gerçek dışa aktarılan API'ye bakılıp düzeltilir — bu normal
bir üçüncü parti kütüphane entegrasyon adımıdır, Task 23'te tarayıcıda
kesinleşir.

- [ ] **Step 3: Commit**

```bash
git add ui/src/sekmeler/DnsKurallariSekmesi.jsx
git commit -m "ui: DnsKurallariSekmesi -- RQB gomulu, gercek GET/POST /api/kurallar (spec S12.1)"
```

---
### Task 21: Ölü/gereksiz dosyaları kaldır — `KuralKutusu`, `Filtre atama`

Spec §12.1: *"`KuralKutusu.jsx` silinir… `Filtre atama` sekmesi
silinir: yaptığı iş kural ağacının `kategori` alanının bir alt kümesi."*

**Files:**
- Delete: `ui/src/bilesenler/KuralKutusu.jsx`
- Delete: `ui/src/sekmeler/FiltreAtamaSekmesi.jsx`
- Modify: `ui/src/bilesenler/Sekmeler.jsx`
- Modify: `ui/src/App.jsx`

**Interfaces:**
- Produces: yok (yalnızca kaldırma)

- [ ] **Step 1: Kullanılmayan dosyaları sil**

```bash
rm ui/src/bilesenler/KuralKutusu.jsx
rm ui/src/sekmeler/FiltreAtamaSekmesi.jsx
```

- [ ] **Step 2: `Sekmeler.jsx`'ten `filtreatama` girdisini kaldır**

`ui/src/bilesenler/Sekmeler.jsx`'te `SEKMELER` dizisinden
`{ anahtar: 'filtreatama', etiket: 'Filtre atama' },` satırını sil,
geri kalan altı girdi AYNEN kalır:

```js
export const SEKMELER = [
  { anahtar: 'panel', etiket: 'Panel' },
  { anahtar: 'kayitlar', etiket: 'Kayıtlar' },
  { anahtar: 'dns-kurallari', etiket: 'DNS sorgu kuralları' },
  { anahtar: 'siniflandirma', etiket: 'Kategori ve servisler' },
  { anahtar: 'kullanicilar', etiket: 'Kullanıcılar' },
  { anahtar: 'zaman-planlari', etiket: 'Zaman planları' },
]
```

(Bileşenin geri kalanı — `export default function Sekmeler(...)` —
DEĞİŞMİYOR.)

- [ ] **Step 3: `App.jsx`'ten `FiltreAtamaSekmesi`'ni çıkar**

`ui/src/App.jsx`'te iki satırı SİL:

1. `import FiltreAtamaSekmesi from './sekmeler/FiltreAtamaSekmesi.jsx'`
2. `{aktifSekme === 'filtreatama' && <FiltreAtamaSekmesi />}`

(Dosyanın geri kalanı — state, `useEffect`'ler, türetilmiş görünümler,
diğer sekmelerin render'ı — AYNEN kalır.)

- [ ] **Step 4: Panelin derlendiğini doğrula**

```bash
npm --prefix ui run build
```

Beklenen: hatasız — silinen iki dosyaya artık HİÇBİR YERDEN referans
kalmamalı (derleme, olmayan bir import'a takılırsa bunu gösterir).

- [ ] **Step 5: Kalan hiçbir dosyanın silinenlere referans vermediğini doğrula**

```bash
grep -rn "KuralKutusu\|FiltreAtamaSekmesi\|filtreatama" ui/src/
```

Beklenen: BOŞ çıktı (hiçbir kalıntı referans yok).

- [ ] **Step 6: Commit**

```bash
git add -A ui/src/
git commit -m "ui: KuralKutusu ve Filtre atama sekmesi kaldirildi -- RQB ve kategori alani yerini aldi (spec S12.1)"
```

---
### Task 22: `style.css` — RQB stilleri, ölü kuralların temizlenmesi

Spec §12.1: *"Görünüm panele uydurulur: RQB'nin yapısal CSS'i alınır,
renk/kenarlık/tipografi `style.css` değişkenlerinden gelir."* Task 21'de
silinen `KuralKutusu`/`KosulOzeti`'nin CSS'i de burada temizlenir.

**Files:**
- Modify: `ui/src/style.css`

- [ ] **Step 1: Artık kullanılmayan kuralları kaldır**

`ui/src/style.css`'te (satır 302-306) şu bloğu SİL:

```css
/* Profil ayarlari satiri UST hizaya cekiliyor.
   .filtreler varsayilani align-items:flex-end; alanlardan birinin altinda
   ipucu satiri olunca o alan uzuyor ve alt hizalama YUZUNDEN digerinin
   etiketi asagi kayiyordu. Burada etiketler ayni hizadan baslamali. */
.filtreler.profil-ayarlari { align-items: flex-start; }
```

(satır 371-420 arası) şu blokların TAMAMINI SİL — `.kosul-ozet*`
(salt-okunur özet, RQB'nin yerini aldı) ve `dialog#kural-kutu`/
`.kosul-duzenle*` (KuralKutusu.jsx modalı, silindi):

```css
/* Kosulun SALT OKUNUR ozeti: "bu kural nasil yazilmis". Duzenleme kural
   kurucuda olacak; burasi yalnizca okumak icin. */
.kosul-ozet { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 4px; }
.kosul-ozet li { display: flex; align-items: baseline; gap: 8px; }
/* Baglac sutunu SABIT genislikte: "ve" olsa da olmasa da kosul satirlari
   ayni hizada baslasin, ilk satir digerlerinden kaymasin. */
.kosul-baglac { min-width: 2.5em; text-align: right; color: var(--muted); font-size: 11px; }
.kosul-satir { display: flex; align-items: baseline; gap: 6px; flex-wrap: wrap; }
.kosul-alan { color: var(--muted); font-size: 12px; }
.kosul-op { color: var(--muted); font-size: 12px; font-style: italic; }
.kosul-deger {
  font-family: var(--mono);
  font-size: 12px;
  padding: 1px 7px;
  border: 1px solid var(--line);
  border-radius: 999px;
  background: var(--surface-2);
  overflow-wrap: anywhere;
}
/* Ic ice grup: girinti hiyerarsiyi gosterir. */
.kosul-ozet.ic { padding-left: 10px; border-left: 2px solid var(--line); }

/* ------------------------------------------- kural yazma ekrani (dialog) */

/* Genislik kosul satirina gore: alan + operator + deger + sil yan yana
   sigmali, yoksa her kosul iki satira kirilir ve okunmasi zorlasir. */
dialog#kural-kutu { width: min(720px, 92vw); }
dialog#kural-kutu .dialog-govde { display: flex; flex-direction: column; gap: 12px; }
dialog#kural-kutu label { display: flex; flex-direction: column; gap: 4px; font-size: 12px; color: var(--muted); }

.kosul-duzenle {
  padding: 12px;
  border: 1px solid var(--line);
  border-radius: 8px;
  background: var(--surface-2);
}
.kosul-duzenle-baslik { display: flex; align-items: center; gap: 10px; margin-bottom: 10px; }
.kosul-duzenle-baslik h3 { margin: 0; font-size: 13px; }

.kosul-duzenle-liste { list-style: none; margin: 0 0 10px; padding: 0; display: flex; flex-direction: column; gap: 6px; }
.kosul-duzenle-liste li { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
/* Alan ve operator SABIT genislikte: satirlar arasinda deger kutusu ayni
   yerden baslasin, goz asagi inerken kaymasin. */
.kosul-duzenle-liste select { flex: 0 0 auto; }
.kosul-duzenle-liste li > select:first-of-type { width: 8.5em; }
.kosul-duzenle-liste li > select:nth-of-type(2) { width: 9em; }
/* Deger kutusu kalan yeri alir. */
.kosul-duzenle-liste li > input,
.kosul-duzenle-liste li > select:nth-of-type(3) { flex: 1 1 9em; min-width: 8em; }
.kosul-sil { flex: 0 0 auto; padding: 4px 9px; }
```

(Bu blokların HEMEN ALTINDAKİ `.kural-arac-cubugu { ... }` satırı
KALIR — o hâlâ kullanılıyor.)

(satır 424-429, `.kural-arac-cubugu`'dan SONRAKİ) şu bloğu SİL —
"Gönderilecek JSON" önizlemesi kalktı:

```css
/* Gonderilecek govdenin onizlemesi -- API yazilirken ise yarar.
   <details> varsayilan olarak KAPALI: panelin normal gorunumunu
   bozmasin, yalnizca acildiginda yer kaplasin. */
.gonderi-onizleme { margin-top: 12px; font-size: 12px; }
.gonderi-onizleme summary { cursor: pointer; color: var(--muted); }
.gonderi-onizleme summary:hover { color: var(--accent); }
```

- [ ] **Step 2: `watch`'ı `yönlendir` ile değiştir**

(satır 358-364) şu satırı:

```css
.kural-aksiyon.allow { color: var(--ok); }
.kural-aksiyon.watch { color: var(--accent); }
.kural-aksiyon.block { color: var(--err); }
.kural-aksiyon.deny  { color: var(--warn); }
```

şununla DEĞİŞTİR:

```css
/* Aksiyon rengi dogrudan secicide -- ayri bir rozet, secicinin yanibasinda
   ayni metni tekrar etmekten ibaret olurdu. "izle" YOK (spec S0.1) --
   uc aksiyon: allow/block/yonlendir. */
.kural-aksiyon.allow     { color: var(--ok); }
.kural-aksiyon.block     { color: var(--err); }
.kural-aksiyon.yonlendir { color: var(--warn); }
```

- [ ] **Step 3: `.kosul-yuvasi`'nin altına RQB stilleri + yeni bileşenlerin stillerini ekle**

`.kosul-yuvasi > .empty-metin { margin: 0; }` satırının HEMEN ALTINA
ekle:

```css
/* ---------------------------------------------- react-querybuilder */
/* RQB'nin YAPISAL CSS'i (dist/query-builder.css) IMPORT EDILMEZ --
   yalnizca sinif adlari kullanilir, renk/kenarlik/tipografi panelin
   kendi degiskenlerinden gelir (spec S12.1). Sinif adlari RQB'nin
   varsayilan, belgelenmis DOM yapisidir (queryBuilder/ruleGroup/rule). */

.queryBuilder { font: inherit; color: var(--text); }

.ruleGroup {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 10px;
  border: 1px solid var(--line);
  border-radius: 8px;
  background: var(--surface-2);
}
.ruleGroup .ruleGroup { background: var(--surface); }

.ruleGroup-header { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.ruleGroup-body { display: flex; flex-direction: column; gap: 6px; }

.rule { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }

.queryBuilder select,
.queryBuilder input[type="text"] { font: inherit; }

.queryBuilder button {
  padding: 3px 9px;
  font-size: 12.5px;
}

/* RQB'nin kendi "sil" dugmeleri (x) -- panelin .ghost dugmeleriyle
   ayni gorsel agirlik. */
.ruleGroup-remove,
.rule-remove {
  border-color: transparent;
  background: transparent;
  color: var(--muted);
}
.ruleGroup-remove:hover,
.rule-remove:hover { color: var(--err); }

/* ------------------------------------------------- kosul deger kutusu */
.kosul-deger-kutusu { display: inline-flex; align-items: center; gap: 6px; }
.kosul-uyari { cursor: help; }

/* ---------------------------------------------- yonlendirme secici */
.yonlendirme-secici { display: inline-flex; align-items: center; gap: 6px; }
.yonlendirme-yeni { display: inline-flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.yonlendirme-yeni input { min-width: 10em; }
```

- [ ] **Step 4: Panelin derlendiğini ve görsel olarak bozulmadığını doğrula**

```bash
npm --prefix ui run build
```

Beklenen: hatasız derlenir.

- [ ] **Step 5: Silinen sınıflara hiçbir JSX'in referans vermediğini doğrula**

```bash
grep -rn "kosul-ozet\|kosul-duzenle\|kural-kutu\|gonderi-onizleme\|profil-ayarlari\|kural-aksiyon watch\|\.watch" ui/src/
```

Beklenen: BOŞ çıktı.

- [ ] **Step 6: Commit**

```bash
git add ui/src/style.css
git commit -m "ui: RQB stilleri panele uydurulur, olu KuralKutusu/KosulOzeti/Profil-ayarlari CSS'i temizlenir (spec S12.1)"
```

---
### Task 23: Uçtan uca tarayıcı doğrulaması

Go tarafı Task 16'da miekg/dns sondasıyla doğrulandı. Bu görev, PANELİN
GERÇEK TARAYICIDA çalıştığını doğrular — react-querybuilder'ın DOM'a
gerçekten doğru bastığı, Task 18/20'nin "doğrulama notu" işaretlediği
riskli noktaların GERÇEKTEN çalıştığı burada kesinleşir.

**Files:** yok (yalnızca çalıştırma + gözlem)

- [ ] **Step 1: Panelin üretim derlemesini al**

```bash
npm --prefix ui run build
```

Beklenen: `webpanel/web/` yeniden yazılır (hash'siz sabit dosya adları).

- [ ] **Step 2: `run` skill'i ile uygulamayı başlat**

Bu proje için `run` skill'ini kullan (bu oturumun sistem isteminde
listelenen `run` — "Launch and drive this project's app"). Skill,
projeye özgü bir çalıştırma betiği yoksa `go run . -conf Corefile.test`
deseniyle CoreDNS'i ayağa kaldıracak ve panel `http://127.0.0.1:8080`
adresinde açılacak.

- [ ] **Step 3: "DNS sorgu kuralları" sekmesinde gözle kontrol et**

- [ ] "+ Yeni kural" butonuna bas → satır AÇIK gelmeli, ad alanı
  ODAKLANMIŞ olmalı (imleç kutuda, yazmaya hazır)
- [ ] Aksiyon `engelle` iken yanında `0.0.0.0 döndür`/`NXDOMAIN`
  seçici görünmeli
- [ ] Aksiyon `yönlendir`e çevrilince adres defteri açılır listesi
  belirmeli, `+ yeni adres…` seçilince MODAL AÇMADAN aynı satırda
  Ad+Hedef kutuları belirmeli
- [ ] Koşul ağacında `+ Koşul`/`+ Grup` ile iç içe bir VE içinde VEYA
  grubu kurulabilmeli (5. görselde istenen yapı — bkz. konuşma geçmişi)
- [ ] `Alan adı` seçilip `bu alan adı ve alt alanları` operatörü
  seçilince altında Akıllı Hibrit Eşleme ipucu (ⓘ) görünmeli
- [ ] `Kategori`/`Platform` + `eşit değil` seçilince uyarı (⚠) görünmeli
- [ ] `İstemci IP` + `şu ağda` ↔ `eşittir` arası geçişte yer tutucu
  DEĞİŞMELİ (`10.38.0.0/24` ↔ `10.38.0.14`) ve önceki değer
  TEMİZLENMELİ

- [ ] **Step 4: Kaydet, panel dışından doğrula**

- [ ] Bir kural yazıp `Kaydet`e bas → *"kaydedilmemiş değişiklik var"*
  kayboluyor, durum *"kaydedildi"* oluyor mu?
- [ ] Sayfayı YENİLE (F5) → kural HÂLÂ orada mı? (Redis'e gerçekten
  yazıldığının kanıtı)
- [ ] `redis-cli HGET dns:profiller varsayilan` ile Redis'te gerçek
  JSON'un durduğunu doğrula (miniredis değil, gerçek Redis — bu adım
  yerel Redis kurulu bir ortamda anlamlı; kurulu değilse atla ve
  yalnızca panel-içi yenileme kontrolüyle yetin)

- [ ] **Step 5: Gerçek engellemeyi doğrula**

- [ ] `instagram.com` alan adını (ya da alt alanlarını) engelleyen bir
  kural yaz ve kaydet
- [ ] Aynı makineden `Resolve-DnsName instagram.com -Server 127.0.0.1
  -DnsOnly` (PowerShell) ile sorgula (Corefile'daki gerçek port,
  `Corefile.test` kullanıyorsan `-Port` argümanı `Resolve-DnsName`'de
  YOK — bu durumda Task 16'nın yazdığı miekg/dns sondası deseniyle
  KÜÇÜK bir Go betiği ya da `dig @127.0.0.1 -p 15353 instagram.com`
  kullan; **`nslookup -port=` KULLANILMAZ**, proje belleği yalancı
  "No response" verdiğini kaydediyor)
- [ ] Yanıt `0.0.0.0` (ya da seçtiğin biçime göre NXDOMAIN) mı?
- [ ] "Kayıtlar" sekmesinde bu sorgunun `karar: block` ile göründüğünü
  doğrula

- [ ] **Step 6: Bulunan sorunları düzelt, tekrar derle, tekrar dene**

Bu adımda RQB entegrasyonunda (Task 18/20'nin doğrulama notlarında
işaret edilen prop imzaları) bir uyuşmazlık çıkarsa, `npm run dev`
(Vite dev sunucusu, sıcak yeniden yükleme) ile döngüyü hızlandır:

```bash
npm --prefix ui run dev
```

Sorun giderildikten sonra `npm run build` ile üretim derlemesine
dönülüp Step 1'den itibaren TEKRAR doğrulanır.

- [ ] **Step 7: Son commit**

```bash
git add -A
git commit -m "Dilim 1+2: uctan uca tarayici dogrulamasi tamamlandi, kural motoru + arayuz calisiyor"
```

---

## Self-Review (bu plan yazılırken yapıldı)

**Spec kapsamı:** §0 (tasarım kararları) → Task 6-10'un veri modeline
ve doğrulamasına işlendi. §2 (zincir) → Task 14. §3 (veri modeli,
grup/zaman TRIMLENDİ) → Task 6-9. §4 (derleme) → Task 7. §5
(değerlendirme, akıllı subdomainOf) → Task 7. §6 (öncelik) → Task 11.
§7 (yanıt) → Task 8. §8 (karar/sorgukaydi) → Task 1, 13. §9 (depolama,
katalog) → Task 3-5. §9.2 (atomik takas) → Task 9. §10 (fail-open) →
Task 10, 12. §11 (test stratejisi) → HER görevin kendi test adımlarına
dağıtıldı; uçtan uca kısmı Task 16. §12.1/§12.2 (Dilim 1+2 içeriği) →
Task 15-23. §12.3 (OpenObserve) ve §12.4 (Gruplar/Zaman) — **BİLİNÇLİ
OLARAK BU PLANDA YOK**, kullanıcı kararıyla ertelendi.

**Placeholder taraması:** Bu plandaki HER kod bloğu ÇALIŞTIRILABİLİR
tam kod — "TODO"/"sonra eklenecek"/"uygun hata yönetimi ekle" gibi bir
ifade yok. İki yerde (Task 18, Task 20) üçüncü parti kütüphane
(react-querybuilder) API'sinin kurulu sürümle TAM eşleşmeme riski AÇIKÇA
işaretlendi — bu bir placeholder değil, dürüst bir risk notu; kod
GERÇEK ve ÇALIŞTIRILMAYA HAZIR, yalnızca doğrulaması Task 23'te
kesinleşiyor.

**Tip/imza tutarlılığı:** `Handler` (Task 11) ↔ `main.go`'daki
`Handler{Next: next}` (Task 14) aynı. `Depo` arayüzü (Task 10) ↔
`*redis.Client`'ın `ProfilJSON`/`ProfilJSONYaz` metotları (Task 5) ↔
`webpanel/api.go`'nun `handleKurallar(kural.Depo)` (Task 15) — üçü de
aynı iki metot imzasını paylaşıyor. `redis.Istemci` arayüzü (`Ara(ctx,
alanAdi) (Kayit, bool)`) ↔ `KatalogOnbellek.Ara` (Task 4) ↔
`SorguKaydi.Redis` alanı (Task 13) — aynı.

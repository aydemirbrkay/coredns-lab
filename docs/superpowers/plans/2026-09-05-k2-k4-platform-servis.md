# K2 + K4 + Platformlar Servis Kuralı Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `docs/denetim-2026-09-02.md`'deki hâlâ açık üç bulguyu kapatmak: K2 (tahliyede düşürülen dosya sayısı hiçbir sayaçta/panelde yok), K4 (alt eklentide panik olursa kayıt hiç yazılmıyor) ve "Platformlar" ekranındaki `hedef_tipi=servis` kuralının ölü kod olması (seçici zaten var, backend zaten destekliyor, yalnızca UI'ya bağlı değil).

**Architecture:** K2 ve K4 aynı köprü desenini izler: `internal/state`'te var olan `SinkSayaclariFn`/`SaklamaAyarla` deseniyle BİREBİR aynı şekilde (`querylog` bir atomic sayaç tutar, küçük bir kopru fonksiyonuyla `state`'e açar, `controlpanel` oradan okur) yeni birer sayaç eklenir — iki paket birbirini import etmez. Platformlar görevi ise YENİ kod yazmaz: `katPolitikaSecici('servis', ...)` zaten var ve `.kat-politika` değişiklik dinleyicisi zaten `data-tip` alanına göre jenerik çalışıyor (`controlpanel/web/app.js:2274-2276`) — yalnızca "Platformlar" tablosunun satır şablonuna eksik hücre eklenir.

**Tech Stack:** Go (CoreDNS eklentileri, `sync/atomic`), vanilla JS (`controlpanel/web/app.js`), mevcut proje test yardımcıları (`querylog/servedns_test.go`'daki `sorgulaVeYakala`/`testSinkOlayiOku`, `controlpanel/saglik_test.go`'daki `istek` yardımcısı).

**Spec:** `docs/denetim-2026-09-02.md` bölüm 1 (K2, K4) ve bölüm 3 madde 6 (Platformlar).

## Global Constraints

- Worktree KULLANILMIYOR — doğrudan `main` branch üzerinde, bu oturumun tüm önceki işiyle aynı konvansiyon.
- Her görev sonrası `go build ./... && go vet ./... && go test ./... -count=1` TAMAMEN yeşil olmalı.
- Her görev ayrı bir commit — commit mesajında imza satırı (Co-Authored-By vb.) KESİNLİKLE YOK (kullanıcı memory kuralı).
- ÖLÜ KOD YASAK: her yeni/değiştirilen fonksiyonun doğruluğunu kanıtlayan gerçek bir test olmalı — placeholder/yorum-only test yok.
- Yeni sayaçlar mevcut `SinkSayaclari`/`Saklama` köprü deseninin BİREBİR aynısını izler (bkz. `internal/state/state.go:70-92`, `176-188`).

---

## Task 1: K2 — Tahliyede düşürülen dosya sayısını sayaca işle ve panelde göster

**Files:**
- Modify: `internal/state/state.go` (yeni köprü: `TahliyeSayaclariFn`/`TahliyeSayaclariAyarla`/`TahliyeSayaclari`)
- Create: `internal/state/tahliye_test.go`
- Modify: `querylog/setup.go` (yeni atomic sayaç + `tahliyeTur`'a bağlama + `setup()`'ta köprüyü kurma)
- Modify: `querylog/setup_test.go` (yeni pure-fonksiyon testleri)
- Modify: `controlpanel/api.go` (`handleHealth`'in `kayit` govdesine `tahliye_dusen` ekle)
- Modify: `controlpanel/saglik_test.go` (yeni test)
- Modify: `controlpanel/web/app.js` (`yukleSistem`'e yeni satır + kayıp toplamına dahil et)

**Interfaces:**
- Produces: `state.TahliyeSayaclariAyarla(f state.TahliyeSayaclariFn)`, `state.TahliyeSayaclari() uint64` — Task 1 dışındaki hiçbir görev bunu tüketmez, ama desen Task 2'nin `PanikSayaclari*` köprüsü için REFERANS olarak kullanılır.

- [ ] **Step 1: `internal/state/tahliye_test.go` — başarısız testi yaz**

```go
package state

import "testing"

// TahliyeSayaclari, kuyruk tahliyesinde 3 basarisiz denemeden sonra
// KALICI OLARAK dusurulen (silinen) dosyalarin BIRIKIMLI toplamini donen
// kopru fonksiyonu -- SinkSayaclari ile ayni gerekce: controlpanel
// querylog'u import etmiyor (ve etmemeli), bkz. denetim K2.
func TestTahliyeSayaclariAyarlanmadanSifirDoner(t *testing.T) {
	t.Cleanup(func() { TahliyeSayaclariAyarla(func() uint64 { return 0 }) })
	if got := TahliyeSayaclari(); got != 0 {
		t.Errorf("TahliyeSayaclari() = %d, ayarlanmadan 0 olmaliydi", got)
	}
}

func TestTahliyeSayaclariAyarlananiDoner(t *testing.T) {
	t.Cleanup(func() { TahliyeSayaclariAyarla(func() uint64 { return 0 }) })
	TahliyeSayaclariAyarla(func() uint64 { return 7 })

	if got := TahliyeSayaclari(); got != 7 {
		t.Errorf("TahliyeSayaclari() = %d, 7 olmaliydi", got)
	}
}
```

- [ ] **Step 2: Testi çalıştır, derleme hatasıyla başarısız olduğunu doğrula**

Run: `go test ./internal/state/... -run TestTahliyeSayaclari -v`
Expected: FAIL — `undefined: TahliyeSayaclariAyarla` / `undefined: TahliyeSayaclari`

- [ ] **Step 3: `internal/state/state.go`'a köprüyü ekle**

`SinkSayaclari` fonksiyonunun bittiği yerden (satır 92, `OpenObserveBaglaTekSefer`'den önce) hemen sonra ekle:

```go
// -------------------------------------------------- kuyruk tahliyesi sayaci

// TahliyeSayaclariFn, kuyruk tahliyesinde 3 basarisiz denemeden sonra
// KALICI OLARAK dusurulen (silinen) dosyalarin BIRIKIMLI toplamini donen
// fonksiyon. SinkSayaclariFn ile ayni kopru gerekcesi.
type TahliyeSayaclariFn func() uint64

var tahliyeSayaclari atomic.Pointer[TahliyeSayaclariFn]

// TahliyeSayaclariAyarla, querylog tarafindan setup sirasinda cagrilir.
func TahliyeSayaclariAyarla(f TahliyeSayaclariFn) { tahliyeSayaclari.Store(&f) }

// TahliyeSayaclari, hic ayarlanmadiysa sifir doner.
func TahliyeSayaclari() uint64 {
	if f := tahliyeSayaclari.Load(); f != nil {
		return (*f)()
	}
	return 0
}
```

- [ ] **Step 4: Testi tekrar çalıştır, geçtiğini doğrula**

Run: `go test ./internal/state/... -run TestTahliyeSayaclari -v`
Expected: PASS

- [ ] **Step 5: `querylog/setup_test.go`'a pure-fonksiyon testlerini yaz**

Dosyanın sonuna ekle:

```go
// tahliyeDusenSayaciEkle, tahliyeTur'un okudugu "dusurulen" sayisini
// birikimli sayaca ekler -- gercek bir store/ag hatasi olusturmadan TEK
// BASINA sinanabilsin diye ayri bir fonksiyon (bkz. denetim K2).
func TestTahliyeDusenSayaciEkleBirikir(t *testing.T) {
	eski := tahliyeDusenToplam.Load()
	t.Cleanup(func() { tahliyeDusenToplam.Store(eski) })

	tahliyeDusenSayaciEkle(2)
	tahliyeDusenSayaciEkle(3)

	if got := tahliyeDusenSayisi(); got != eski+5 {
		t.Errorf("tahliyeDusenSayisi() = %d, %d olmaliydi", got, eski+5)
	}
}

func TestTahliyeDusenSayaciEkleSifiriYoksaymaz(t *testing.T) {
	eski := tahliyeDusenToplam.Load()
	t.Cleanup(func() { tahliyeDusenToplam.Store(eski) })

	tahliyeDusenSayaciEkle(0)

	if got := tahliyeDusenSayisi(); got != eski {
		t.Errorf("tahliyeDusenSayisi() = %d, degismemeliydi (baslangic %d)", got, eski)
	}
}
```

- [ ] **Step 6: Testi çalıştır, derleme hatasıyla başarısız olduğunu doğrula**

Run: `go test ./querylog/... -run TestTahliyeDusenSayaci -v`
Expected: FAIL — `undefined: tahliyeDusenToplam` / `undefined: tahliyeDusenSayaciEkle` / `undefined: tahliyeDusenSayisi`

- [ ] **Step 7: `querylog/setup.go`'da atomic sayacı ve bağlantıyı ekle**

İmport bloğuna `"sync/atomic"` ekle (mevcut `"path/filepath"`/`"strconv"`/`"time"` ile aynı grup).

`tahliyeAzamiAralik` sabit bloğundan hemen sonra, `tahliyeDongusu` fonksiyonundan ÖNCE ekle:

```go
// tahliyeDusenToplam, kuyruk tahliyesinde 3 basarisiz denemeden sonra
// KALICI OLARAK dusurulen (silinen) dosyalarin BIRIKIMLI toplami --
// Denetim K2: bu deger daha once yalnizca log.Errorf ile goruluyordu,
// hicbir sayacta/ucta yoktu -- sistemin en buyuk GERCEK kayip yolu,
// kaybi gostermek icin var olan /api/health'te gorunmuyordu.
var tahliyeDusenToplam atomic.Uint64

// tahliyeDusenSayaciEkle, tahliyeTur'un okudugu dusurulen sayisini
// birikimli sayaca ekler. Ayri bir fonksiyon: tahliyeTur gercek
// veritabani/aga bagli (guvenliCalistir icinde calisir), bu ekleme
// mantigi TEK BASINA (sahte bir store kurmadan) sinanabilsin diye.
func tahliyeDusenSayaciEkle(dusurulen int) {
	if dusurulen > 0 {
		tahliyeDusenToplam.Add(uint64(dusurulen))
	}
}

// tahliyeDusenSayisi, controlpanel'in /api/health ucunun okudugu kopru
// fonksiyonu (bkz. setup()'taki state.TahliyeSayaclariAyarla cagrisi).
func tahliyeDusenSayisi() uint64 { return tahliyeDusenToplam.Load() }
```

`tahliyeTur()` içinde `if d > 0 { ... }` bloğunu güncelle:

```go
		if d > 0 {
			tahliyeDusenSayaciEkle(d)
			// Gurultulu logluyoruz: bu GERCEK veri kaybi -- 3 kez
			// belirsiz hataya ugramis bir dosya dusuruldu.
			log.Errorf("kuyruk tahliyesi: %d dosya 3 basarisiz denemeden sonra DUSURULDU (veri kaybi)", d)
		}
```

`setup()` içinde `state.SinkSayaclariAyarla(sink.Stats)` satırından hemen sonra ekle:

```go
	// K2: kuyruk tahliyesinde dusurulen dosya sayisi da panele acilsin --
	// SinkSayaclariAyarla ile ayni kopru gerekcesi.
	state.TahliyeSayaclariAyarla(tahliyeDusenSayisi)
```

- [ ] **Step 8: Testleri tekrar çalıştır, geçtiğini doğrula**

Run: `go test ./querylog/... -run TestTahliyeDusenSayaci -v`
Expected: PASS

- [ ] **Step 9: `controlpanel/saglik_test.go`'a HTTP-seviye testi yaz**

`TestHealthKuyrukDurumuVeSaklamaDoner` fonksiyonundan hemen önce ekle:

```go
// K2 (denetim 2026-09-02): kuyruk tahliyesinde 3 basarisiz denemeden
// sonra KALICI OLARAK dusurulen dosya sayisi ne /api/health'te ne
// panelde gorunuyordu -- sistemin en buyuk kayip yolu, kaybi gostermek
// icin var olan yerde gorunmuyordu.
func TestHealthTahliyeDusenAlaniDoner(t *testing.T) {
	t.Cleanup(func() { state.TahliyeSayaclariAyarla(func() uint64 { return 0 }) })
	state.TahliyeSayaclariAyarla(func() uint64 { return 3 })

	rec := istek(t, handleHealth, "/api/health")
	var govde map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	kayit, ok := govde["kayit"].(map[string]any)
	if !ok {
		t.Fatalf("govdede kayit alani yok: %v", govde)
	}
	if kayit["tahliye_dusen"] != float64(3) {
		t.Errorf("kayit.tahliye_dusen = %v, 3 olmaliydi", kayit["tahliye_dusen"])
	}
}
```

- [ ] **Step 10: Testi çalıştır, derleme/mantık hatasıyla başarısız olduğunu doğrula**

Run: `go test ./controlpanel/... -run TestHealthTahliyeDusenAlaniDoner -v`
Expected: FAIL — `govde["kayit"]` içinde `tahliye_dusen` alanı yok (nil karşılaştırma hatası)

- [ ] **Step 11: `controlpanel/api.go`'da `handleHealth`'i güncelle**

`"kuyruklanan": kuyruklanan, // openobserve'e ulasilamadi, diskte bekliyor -- kayip degil` satırından hemen sonra ekle:

```go
			// K2: kuyruk tahliyesinde 3 basarisiz denemeden sonra kalici
			// silinen dosya sayisi -- GERCEK kayip, once yalnizca logdaydi.
			"tahliye_dusen": state.TahliyeSayaclari(),
```

- [ ] **Step 12: Testi tekrar çalıştır, geçtiğini doğrula**

Run: `go test ./controlpanel/... -run TestHealthTahliyeDusenAlaniDoner -v`
Expected: PASS

- [ ] **Step 13: `controlpanel/web/app.js`'te `yukleSistem`'i güncelle**

`satirlar` dizisindeki `["Kuyruklanan", ...]` satırından hemen sonra ekle:

```js
    ["Tahliyede düşen", sayi(k.tahliye_dusen),
                    "OpenObserve'e gönderilemeyip 3 başarısız denemeden sonra KALICI OLARAK silinen dosya — GERÇEK kayıp"],
```

`kayip` hesaplama satırını güncelle:

```js
  const kayip = Number(k.dusen ?? 0) + Number(k.basarisiz ?? 0) + Number(q.budanan_dosya ?? 0) +
    Number(k.tahliye_dusen ?? 0);
```

Uyarı metnine de ekle (`uyari.textContent` satırı):

```js
    uyari.textContent = 'Kayıt kaybı var: ' +
      `${sayi(k.dusen)} düşen, ${sayi(k.basarisiz)} başarısız, ${sayi(q.budanan_dosya)} budanan, ` +
      `${sayi(k.tahliye_dusen)} tahliyede düşen dosya. ` +
      "Düşen sayısı artıyorsa Corefile'da querylog buffer değerini artır.";
```

- [ ] **Step 14: Tüm test paketini çalıştır**

Run: `go build ./... && go vet ./... && go test ./... -count=1`
Expected: PASS (tüm paketler)

- [ ] **Step 15: Commit**

```bash
git add internal/state/state.go internal/state/tahliye_test.go querylog/setup.go querylog/setup_test.go controlpanel/api.go controlpanel/saglik_test.go controlpanel/web/app.js
git commit -m "querylog: tahliyede kalici dusurulen dosya sayisini sayaca isle ve panelde goster (K2)"
```

---

## Task 2: K4 — Panik olursa kaydın hiç yazılmaması sorununu çöz

**Files:**
- Modify: `querylog/querylog.go` (panik sayacı + `ServeDNS`'e defer/recover)
- Modify: `querylog/servedns_test.go` (panik senaryosu testi)
- Modify: `querylog/setup_test.go` (pure sayaç testleri)
- Modify: `internal/state/state.go` (yeni köprü: `PanikSayaclariFn`/`PanikSayaclariAyarla`/`PanikSayaclari`)
- Create: `internal/state/panik_test.go`
- Modify: `querylog/setup.go` (`setup()`'ta köprüyü kurma)
- Modify: `controlpanel/api.go` (`handleHealth`'e `panik` ekle)
- Modify: `controlpanel/saglik_test.go` (yeni test)
- Modify: `controlpanel/web/app.js` (`yukleSistem`'e yeni satır + kayıp toplamına dahil et)

**Interfaces:**
- Consumes: Task 1'deki `internal/state` köprü deseni (aynı şekil, farklı isim).
- Produces: `querylog.panikSayaciEkle()`, `querylog.panikSayisi() uint64`, `querylog.panikKarari` (sabit `"panik"`) — Task 3 bunları KULLANMAZ, bağımsızdır.

- [ ] **Step 1: `internal/state/panik_test.go` — başarısız testi yaz**

```go
package state

import "testing"

// PanikSayaclari, alt eklentide (dnsfilter, cache, forward...) olusup
// ServeDNS'e kadar yukselen panik sayisinin BIRIKIMLI toplamini donen
// kopru fonksiyonu -- SinkSayaclari ile ayni gerekce, bkz. denetim K4.
func TestPanikSayaclariAyarlanmadanSifirDoner(t *testing.T) {
	t.Cleanup(func() { PanikSayaclariAyarla(func() uint64 { return 0 }) })
	if got := PanikSayaclari(); got != 0 {
		t.Errorf("PanikSayaclari() = %d, ayarlanmadan 0 olmaliydi", got)
	}
}

func TestPanikSayaclariAyarlananiDoner(t *testing.T) {
	t.Cleanup(func() { PanikSayaclariAyarla(func() uint64 { return 0 }) })
	PanikSayaclariAyarla(func() uint64 { return 4 })

	if got := PanikSayaclari(); got != 4 {
		t.Errorf("PanikSayaclari() = %d, 4 olmaliydi", got)
	}
}
```

- [ ] **Step 2: Çalıştır, derleme hatasıyla FAIL olduğunu doğrula**

Run: `go test ./internal/state/... -run TestPanikSayaclari -v`
Expected: FAIL — `undefined: PanikSayaclariAyarla` / `undefined: PanikSayaclari`

- [ ] **Step 3: `internal/state/state.go`'a köprüyü ekle**

Task 1'de eklenen `TahliyeSayaclari` bölümünden hemen sonra ekle:

```go
// ------------------------------------------------------------ panik sayaci

// PanikSayaclariFn, ServeDNS zincirinde alt bir eklentide olusup buraya
// kadar yukselen panik sayisinin BIRIKIMLI toplamini donen fonksiyon.
type PanikSayaclariFn func() uint64

var panikSayaclari atomic.Pointer[PanikSayaclariFn]

// PanikSayaclariAyarla, querylog tarafindan setup sirasinda cagrilir.
func PanikSayaclariAyarla(f PanikSayaclariFn) { panikSayaclari.Store(&f) }

// PanikSayaclari, hic ayarlanmadiysa sifir doner.
func PanikSayaclari() uint64 {
	if f := panikSayaclari.Load(); f != nil {
		return (*f)()
	}
	return 0
}
```

- [ ] **Step 4: Çalıştır, PASS olduğunu doğrula**

Run: `go test ./internal/state/... -run TestPanikSayaclari -v`
Expected: PASS

- [ ] **Step 5: `querylog/servedns_test.go`'a panik senaryosu testini yaz**

`cevapVeren` struct tanımından hemen sonra ekle:

```go
// panikliNext, alt zincirde (dnsfilter, cache, forward gibi bir eklentide)
// olusabilecek beklenmedik bir cokmeyi taklit eder.
type panikliNext struct{}

func (panikliNext) Name() string { return "panikliNext" }

func (panikliNext) ServeDNS(context.Context, dns.ResponseWriter, *dns.Msg) (int, error) {
	panic("beklenmedik cokme (test)")
}
```

Dosyanın sonuna ekle:

```go
// K4 (denetim 2026-09-02): alt halkada panik olursa CoreDNS'in kendi
// ust-seviye kurtarmasi (core/dnsserver/server.go, Server.ServeDNS)
// SERVFAIL donuyordu ama q.Sink.Push'a hic sira gelmiyordu -- sorgu
// hicbir kayitta/sayacta gorunmeden kayboluyordu. Bu test ServeDNS'in
// (1) kaydi panik ONCESINDE Sink'e ittigini, (2) panik sayacini
// artirdigini, (3) panigi OLDUGU GIBI YENIDEN FIRLATTIGINI (CoreDNS'in
// SERVFAIL davranisi bozulmadi) kanitlar.
func TestServeDNSPanikYakalanirKaydedilirVeYenidenFirlatilir(t *testing.T) {
	eski := panikSayisi()

	q := QueryLog{Next: panikliNext{}}
	sink := NewSink(nil, nil, nil, 8, 4, time.Second)
	q.Sink = sink

	r := new(dns.Msg)
	r.SetQuestion("panik.example.", dns.TypeA)

	yakalanan := func() (p any) {
		defer func() { p = recover() }()
		_, _ = q.ServeDNS(context.Background(), &test.ResponseWriter{}, r)
		return nil
	}()

	if yakalanan == nil {
		t.Fatal("ServeDNS panigi yutmus olmamali -- CoreDNS'in SERVFAIL kurtarmasi buna dayaniyor")
	}

	e := testSinkOlayiOku(t, sink)
	if e.QName != "panik.example" {
		t.Errorf("qname = %q, panik.example olmaliydi", e.QName)
	}
	if e.Decision != panikKarari {
		t.Errorf("decision = %q, %q olmaliydi", e.Decision, panikKarari)
	}

	if got := panikSayisi(); got != eski+1 {
		t.Errorf("panikSayisi() = %d, %d olmaliydi", got, eski+1)
	}
}
```

- [ ] **Step 6: Çalıştır, derleme hatasıyla FAIL olduğunu doğrula**

Run: `go test ./querylog/... -run TestServeDNSPanikYakalanirKaydedilirVeYenidenFirlatilir -v`
Expected: FAIL — `undefined: panikSayisi` / `undefined: panikKarari` (henüz `querylog.go`'da yok)

- [ ] **Step 7: `querylog/querylog.go`'yu güncelle**

İmport bloğuna `"sync/atomic"` ekle.

`const varsayilanKarar = karar.Allow` satırından hemen sonra ekle:

```go
// panikToplam, ServeDNS zincirinin ALT halkalarinda (dnsfilter, cache,
// forward...) meydana gelip buraya kadar YAKALANMAMIS panik sayisinin
// BIRIKIMLI toplami.
//
// Denetim K4: CoreDNS'in kendi ust-seviye kurtarmasi (coredns/core/
// dnsserver/server.go, Server.ServeDNS) boyle bir panigi yakalayip
// SERVFAIL donuyor -- DNS calismaya devam ediyor (dogrulandi, o dosyada
// recover() var). Ama o kurtarma BURADAN (querylog) SONRA, zincirin EN
// TEPESINDE calisiyor: panik yukselirken bu fonksiyonun geri kalani
// (q.Sink.Push dahil) hic calismiyor -- sorgu hicbir sayacta/kayitta
// gorunmeden kayboluyor. ServeDNS'teki defer+recover kaydi YAZAR, bu
// sayaci ARTIRIR, SONRA panigi OLDUGU GIBI YENIDEN FIRLATIR -- CoreDNS'in
// SERVFAIL davranisi DEGISMEZ, yalnizca "bu sorguya ne oldu" gorunur olur.
var panikToplam atomic.Uint64

// panikSayaciEkle, panikToplam'in artirilmasini izole eder -- gercek bir
// panik/recover mekanizmasi kurmadan TEK BASINA sinanabilsin diye.
func panikSayaciEkle() { panikToplam.Add(1) }

// panikSayisi, controlpanel'in /api/health ucunun okudugu kopru
// fonksiyonu (bkz. setup.go'daki state.PanikSayaclariAyarla cagrisi).
func panikSayisi() uint64 { return panikToplam.Load() }

// panikKarari, panik yuzunden kaydi yazilan bir sorgunun "decision"
// alanina yazilan ozel deger. internal/karar.Aksiyon degerlerinden
// (allow/watch/block/deny) BILEREK AYRI: bu bir POLITIKA karari degil,
// ISLETIMSEL bir isaret -- "bu sorgunun sonucu BILINMIYOR, alt zincirde
// panik oldu".
const panikKarari = "panik"
```

`ServeDNS` fonksiyonunu şu şekilde güncelle (tam yeni gövde):

```go
func (q QueryLog) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	start := time.Now()
	st := request.Request{W: w, Req: r}
	qname := strings.TrimSuffix(st.Name(), ".")

	// Gercek yaziciyi kendi sarmalayicimizin icine koyuyoruz. forward cevabi
	// yazmaya calistiginda once bizim WriteMsg'imize ugrayacak.
	rec := recorderPool.Get().(*recorder)
	rec.reset(w)
	defer recorderPool.Put(rec)

	// Politika karari tasiyicisi: dnsfilter ZINCIRDE ASAGIDA calisiyor ama
	// karari BURASI kayda yaziyor. Go context'i asagi aktigi icin ctx'e bir
	// ISARETCI koyuyoruz; dnsfilter onun icine yaziyor, biz geri
	// dondugumuzde okuyoruz (bkz. internal/karar).
	ctx = karar.Ekle(ctx, &rec.k)

	// K4: bkz. panikToplam yorumu. Next PANIKLERSE asagidaki satirlar hic
	// calismaz; bu defer panik ONCESINDE kaydi yazip sayaci artirir, SONRA
	// panigi yeniden firlatir.
	defer func() {
		p := recover()
		if p == nil {
			return
		}
		panikSayaciEkle()
		log.Errorf("panik yakalandi, kayit %q olarak isaretlendi (qname=%s): %v", panikKarari, qname, p)
		if q.Sink != nil {
			q.Sink.Push(storage.Event{
				TS:        start,
				ClientIP:  st.IP(),
				QName:     qname,
				QType:     st.Type(),
				Rcode:     "SERVFAIL",
				Decision:  panikKarari,
				LatencyMS: float64(time.Since(start).Microseconds()) / 1000,
			})
		}
		panic(p)
	}()

	// Zincirin bir alt halkasini cagir, sarmalayiciyi asagi gonder.
	rcode, err := plugin.NextOrFailure(q.Name(), q.Next, ctx, rec, r)

	// Buraya geldigimizde cevap yazilmis ve rec.msg dolmus durumda.
	latency := float64(time.Since(start).Microseconds()) / 1000

	var addrs []netip.Addr
	if rec.msg != nil {
		for _, rr := range rec.msg.Answer {
			switch v := rr.(type) {
			case *dns.A:
				if a, ok := netip.AddrFromSlice(v.A.To4()); ok {
					addrs = append(addrs, a)
				}
			case *dns.AAAA:
				if a, ok := netip.AddrFromSlice(v.AAAA.To16()); ok {
					addrs = append(addrs, a)
				}
			}
		}
	}

	if rec.msg != nil {
		rcode = rec.msg.Rcode
	} else if rec.hamYazildi {
		log.Warningf("cevap ham yazildi, kayit eksik olabilir: %s", st.Name())
	}

	rcodeStr := dns.RcodeToString[rcode]

	if q.Console && q.konsolSiniri.izinVer() {
		log.Infof("%-15s %-6s %-38s -> %v  [%s %.1fms]",
			st.IP(), st.Type(), qname, addrs, rcodeStr, latency)
	}

	if q.Sink != nil {
		var answerStrs []string
		if len(addrs) > 0 {
			answerStrs = make([]string, len(addrs))
			for i, a := range addrs {
				answerStrs[i] = a.String()
			}
		}

		q.Sink.Push(storage.Event{
			TS:        start,
			ClientIP:  st.IP(),
			QName:     qname,
			QType:     st.Type(),
			Rcode:     rcodeStr,
			Answers:   answerStrs,
			Decision:  kararliDeger(rec.k.Aksiyon),
			RuleID:    rec.k.KuralID,
			Category:  rec.k.Kategori,
			Service:   rec.k.Servis,
			Profile:   rec.k.Profil,
			LatencyMS: latency,
		})
	}

	return rcode, err
}
```

(Değişen tek şey: `qname` artık en başta hesaplanıyor, aynı isimle aşağıda TEKRAR hesaplanmıyor, ve panik-recover defer'ı eklendi. `recorder`, `reset`, `WriteMsg`, `Write`, `kararliDeger` fonksiyonları AYNEN kalıyor, dosyanın geri kalanına dokunulmuyor.)

- [ ] **Step 8: Çalıştır, PASS olduğunu doğrula**

Run: `go test ./querylog/... -run TestServeDNSPanikYakalanirKaydedilirVeYenidenFirlatilir -v`
Expected: PASS

- [ ] **Step 9: Aynı dosyadaki MEVCUT testlerin bozulmadığını doğrula**

Run: `go test ./querylog/... -v`
Expected: PASS (özellikle `TestServeDNS*` ailesinin tamamı, `qname` taşınmasının hiçbir davranışı değiştirmediğini kanıtlar)

- [ ] **Step 10: `querylog/setup.go`'da köprüyü kur**

`state.TahliyeSayaclariAyarla(tahliyeDusenSayisi)` satırından hemen sonra (Task 1'de eklenmişti) ekle:

```go
	// K4: alt eklentide panik olup buraya kadar yukselen sorgu sayisi da
	// panele acilsin -- ayni kopru gerekcesi.
	state.PanikSayaclariAyarla(panikSayisi)
```

- [ ] **Step 11: `controlpanel/saglik_test.go`'a HTTP-seviye testi ekle**

`TestHealthTahliyeDusenAlaniDoner`'dan hemen sonra ekle:

```go
// K4 (denetim 2026-09-02): alt eklentide panik olursa CoreDNS SERVFAIL
// donuyordu ama kayit hicbir sayacta gorunmuyordu.
func TestHealthPanikAlaniDoner(t *testing.T) {
	t.Cleanup(func() { state.PanikSayaclariAyarla(func() uint64 { return 0 }) })
	state.PanikSayaclariAyarla(func() uint64 { return 2 })

	rec := istek(t, handleHealth, "/api/health")
	var govde map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	kayit, ok := govde["kayit"].(map[string]any)
	if !ok {
		t.Fatalf("govdede kayit alani yok: %v", govde)
	}
	if kayit["panik"] != float64(2) {
		t.Errorf("kayit.panik = %v, 2 olmaliydi", kayit["panik"])
	}
}
```

- [ ] **Step 12: Çalıştır, FAIL olduğunu doğrula**

Run: `go test ./controlpanel/... -run TestHealthPanikAlaniDoner -v`
Expected: FAIL — `kayit["panik"]` alanı yok

- [ ] **Step 13: `controlpanel/api.go`'da `handleHealth`'i güncelle**

Task 1'de eklenen `"tahliye_dusen": state.TahliyeSayaclari(),` satırından hemen sonra ekle:

```go
			// K4: alt eklentide panik olup buraya kadar yukselen sorgu
			// sayisi -- GERCEK kayip, once hicbir sayacta yoktu.
			"panik": state.PanikSayaclari(),
```

- [ ] **Step 14: Çalıştır, PASS olduğunu doğrula**

Run: `go test ./controlpanel/... -run TestHealthPanikAlaniDoner -v`
Expected: PASS

- [ ] **Step 15: `controlpanel/web/app.js`'te `yukleSistem`'i güncelle**

Task 1'de eklenen `["Tahliyede düşen", ...]` satırından hemen sonra ekle:

```js
    ["Panik",       sayi(k.panik),
                    "alt eklentide beklenmedik bir çökme oldu, DNS SERVFAIL döndü ama kayıt daha önce hiç görünmüyordu — GERÇEK kayıp"],
```

`kayip` hesaplama satırını güncelle:

```js
  const kayip = Number(k.dusen ?? 0) + Number(k.basarisiz ?? 0) + Number(q.budanan_dosya ?? 0) +
    Number(k.tahliye_dusen ?? 0) + Number(k.panik ?? 0);
```

Uyarı metnine de ekle:

```js
    uyari.textContent = 'Kayıt kaybı var: ' +
      `${sayi(k.dusen)} düşen, ${sayi(k.basarisiz)} başarısız, ${sayi(q.budanan_dosya)} budanan, ` +
      `${sayi(k.tahliye_dusen)} tahliyede düşen, ${sayi(k.panik)} panik. ` +
      "Düşen sayısı artıyorsa Corefile'da querylog buffer değerini artır.";
```

- [ ] **Step 16: Tüm test paketini çalıştır**

Run: `go build ./... && go vet ./... && go test ./... -count=1`
Expected: PASS (tüm paketler)

- [ ] **Step 17: Commit**

```bash
git add querylog/querylog.go querylog/servedns_test.go internal/state/state.go internal/state/panik_test.go querylog/setup.go controlpanel/api.go controlpanel/saglik_test.go controlpanel/web/app.js
git commit -m "querylog: alt eklentide panik olunca da kaydi yaz ve sayaca isle (K4)"
```

---

## Task 3: Platformlar ekranında servis kuralı seçicisini bağla (ölü kod kapatma)

**Files:**
- Modify: `controlpanel/web/index.html` (`#kat-servisler` tablosuna "Aksiyon" kolonu)
- Modify: `controlpanel/web/app.js` (satır şablonuna `katPolitikaSecici('servis', ...)` ekle)
- Modify: `controlpanel/kural_test.go` (backend sözleşmesini kanıtlayan yeni test)

**Interfaces:**
- Consumes: `katPolitikaSecici(tip, hedef)` (`app.js:248-260`, zaten var, jenerik), `katPolitikaUygula(tip, hedef, aksiyon)` (`app.js:262-271`, zaten var, jenerik), `.kat-politika` değişiklik dinleyicisi (`app.js:2274-2276`, zaten `data-tip`'e göre jenerik).
- Produces: Yok — bu görev başka hiçbir görevin ürettiği yeni bir arayüz eklemez, var olan jenerik arayüzü YENİ bir yerde (Platformlar tablosu) KULLANIR.

**Neden bu kadar küçük:** Denetim raporunun "ölü kod" dediği şey `katPolitikaSecici`'nin KENDİSİ değil — fonksiyon zaten `tip` parametresiyle jenerik, `'kategori'` için zaten çalışıyor (`app.js:373`). Backend da zaten `hedef_tipi='servis'` kurallarını kabul ediyor ve uyguluyor (`storage/politika.go:43`, `dnsfilter/setup.go` + `dnsfilter/filter.go`'daki `ServisKurallari` haritası, `storage/katalogv2fly_test.go:26` ve `storage/preset_test.go`'da defalarca test edilmiş). Eksik olan TEK şey: "Platformlar" tablosunun satır şablonu `katPolitikaSecici('servis', s.id)`'i hiç ÇAĞIRMIYOR. Bu görev tam olarak o eksik çağrıyı ekler.

- [ ] **Step 1: `controlpanel/kural_test.go`'a backend sözleşme testini yaz**

Dosyanın sonuna ekle (dosyanın üstünde zaten `istek`/`yolla` benzeri yardımcılar var; yoksa `controlpanel/kural_test.go`'nun mevcut testlerinden BİRİNİN tam HTTP çağrı desenini birebir kopyala):

```go
// Platformlar ekranindaki servis-kurali secicisi (bkz. app.js
// katPolitikaSecici('servis', ...)) POST /api/kurallar'a hedef_tipi=servis
// gonderir. Bu test o TAM sozlesmeyi kanitlar: kayit olusuyor VE
// GET /api/kurallar'da hedef_tipi=servis olarak geri geliyor -- denetim
// bulgusu "backend destekliyor ama arayuzden hic olusturulamiyordu"
// (Platformlar, madde 6) artik gecersiz, cunku arayuz de ayni bu istegi
// gonderiyor.
func TestKuralEkleServisHedefTipiKaydedilirVeListelenir(t *testing.T) {
	govde := map[string]any{
		"hedef_tipi": "servis",
		"hedef":      "spotify",
		"aksiyon":    "block",
	}
	rec := yoneticiIstek(t, handleKuralEkle, "POST", "/api/kurallar", govde)
	if rec.Code != http.StatusOK {
		t.Fatalf("beklenen 200, gelen %d: %s", rec.Code, rec.Body)
	}

	listeRec := yoneticiIstek(t, handleKurallar, "GET", "/api/kurallar", nil)
	var kurallar []storage.Kural
	if err := json.Unmarshal(listeRec.Body.Bytes(), &kurallar); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}

	bulundu := false
	for _, k := range kurallar {
		if k.HedefTipi == "servis" && k.Hedef == "spotify" && k.Aksiyon == "block" {
			bulundu = true
		}
	}
	if !bulundu {
		t.Errorf("hedef_tipi=servis kurali listede bulunamadi: %+v", kurallar)
	}
}
```

**ÖNEMLİ — bu adımdan önce gerçek yardımcı adını doğrula:** `controlpanel/kural_test.go`'yu (ya da aynı paketteki `mux_test.go`/`atama_test.go`'yu) oku, yönetici yetkili bir `POST`/`GET` isteği kuran gerçek yardımcı fonksiyonun adını (`yoneticiIstek` yer tutucudur, gerçek adı `istek`, `yoneticiIstegiYap` vb. olabilir) ve imzasını bul, yukarıdaki test gövdesini o gerçek imzaya göre uyarla. Projede kural yazma uçları hep `YoneticiGerekir` ile sarılı olduğu için (bkz. `controlpanel/kural.go:16-22` paket yorumu) sıradan `istek()` yardımcısı muhtemelen yeterli KİMLİKSİZ bağlamda 403 döner — `saglik_test.go`'daki `TestHealthDsnYalnizcaYoneticiye` yorumu "istek() Koru'yu atladigi icin context'te kullanici YOK" diyor, yani başka bir yönetici-bağlamlı yardımcı olmalı; `controlpanel/*_test.go` içinde `auth.KullaniciCtx` set eden bir test yardımcısı ara.

- [ ] **Step 2: Testi çalıştır, mevcut durumda PASS ya da FAIL olduğunu gözlemle**

Run: `go test ./controlpanel/... -run TestKuralEkleServisHedefTipiKaydedilirVeListelenir -v`

Beklenen: muhtemelen PASS (backend zaten çalışıyor — bu test YENİ davranış eklemiyor, VAR OLAN davranışı kilitliyor). FAIL olursa (örn. yardımcı fonksiyon yanlış), Step 1'deki yardımcı çağrısını düzelt.

- [ ] **Step 3: `controlpanel/web/index.html`'i güncelle**

`<h2>Platformlar</h2>` bölümündeki tabloyu (satır ~389-398) güncelle:

```html
    <div class="tablewrap">
      <table class="grid">
        <thead>
          <tr>
            <th>Platform</th>
            <th>Aksiyon</th>
          </tr>
        </thead>
        <tbody id="kat-servisler"></tbody>
      </table>
    </div>
```

(Tek değişiklik: `<th>Aksiyon</th>` eklendi.)

- [ ] **Step 4: `controlpanel/web/app.js`'te satır şablonunu güncelle**

`yukleKategoriler` içindeki şu bloğu:

```js
  $('kat-servisler').innerHTML = servisler.length
    ? servisler.map((s) => `<tr>
        <td>${esc(s.ad)}</td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="1">Bu kategoride platform yok.</td></tr>';
```

şuna değiştir:

```js
  $('kat-servisler').innerHTML = servisler.length
    ? servisler.map((s) => `<tr>
        <td>${esc(s.ad)}</td>
        <td>${katPolitikaSecici('servis', s.id)}</td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="2">Bu kategoride platform yok.</td></tr>';
```

(`katPolitikaSecici` zaten `katKuralDizini`'nden `servis:<id>` anahtarıyla mevcut kuralı okuyup `<select>` içinde `selected` işaretliyor — bkz. `app.js:248-260`; `kuralDizininiTazele()` bu tabloyu çizmeden HEMEN ÖNCE, aynı `yukleKategoriler` içinde zaten çağrılıyor, satır sırası değişmiyor.)

- [ ] **Step 5: Tüm test paketini çalıştır**

Run: `go build ./... && go vet ./... && go test ./... -count=1`
Expected: PASS (tüm paketler — JS değişikliği Go test suite'ini etkilemez, bu adım yalnızca Task 1/2'nin bozulmadığını doğrular)

- [ ] **Step 6: Manuel doğrulama notu**

Bu görev bir JS/HTML arayüz değişikliği; projede JS test koşucusu yok. `go test` bunu KANITLAYAMAZ — yalnızca backend sözleşmesini (Step 1'in testi) kanıtlar. Panel çalışır durumdayken (`coredns-lab.exe` + Corefile ile) tarayıcıda "Kategori ve servisler" sekmesi → Platformlar tablosunda her satırda artık bir "kural yok / engelle / yönlendir" seçici görünmeli ve seçim `POST /api/kurallar` isteği atmalı — bunu ÇALIŞTIRMAK ve TARAYICIDA GÖRMEK kullanıcının kendi ortamında yapması gereken bir adım (bkz. proje kuralı: sistem/servis çalıştırma komutları kullanıcı tarafından yürütülür).

- [ ] **Step 7: Commit**

```bash
git add controlpanel/web/index.html controlpanel/web/app.js controlpanel/kural_test.go
git commit -m "panel: Platformlar tablosuna servis-kurali secicisini bagla (olu kod kapatildi)"
```

---

## Final Verification

- [ ] `go build ./... && go vet ./... && go test ./... -count=1` üç görev sonunda da yeşil.
- [ ] `docs/denetim-2026-09-02.md`'de K2/K4/madde-6 için "AÇIK" durumu artık geçersiz (belge güncellenmiyor, yalnızca kod durumu değişti — belge tarihi sabit bir denetim kaydı olarak kalıyor).
- [ ] Kullanıcıya: panelde Platformlar sekmesini tarayıcıda gözle doğrulaması hatırlatılır (Step 6, Task 3).

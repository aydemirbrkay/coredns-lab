# OpenObserve Geçişi — Uygulama Planı

> **Ajan olarak çalışanlar için:** GEREKLİ ALT BECERİ: bu planı görev görev
> uygulamak için `superpowers:subagent-driven-development` (önerilen) ya da
> `superpowers:executing-plans` kullan. Adımlar takip için onay kutusu
> (`- [ ]`) biçiminde.

**Hedef:** DNS sorgu kayıtları ve denetim kayıtlarını SQLite yerine
OpenObserve'de tutmak; hesaplar, oturumlar ve cihaz adları SQLite'ta kalır.

**Mimari:** `storage.Store` bir **cephe** olur — adı ve metot kümesi
değişmez, içeride log çağrılarını OpenObserve'e, durum çağrılarını SQLite'a
dağıtır. Böylece `controlpanel` (19 test) ve `auth` (36 test) hiç değişmez.
OpenObserve kapalıyken kayıtlar disk kuyruğuna yazılır ve servis dönünce
gönderilir.

**Teknoloji:** Go 1.26, `net/http` (ek bağımlılık yok), `modernc.org/sqlite`,
OpenObserve v0.92.2 (Docker).

**Spec:** [`docs/superpowers/specs/2026-08-20-openobserve-gecisi-design.md`](../specs/2026-08-20-openobserve-gecisi-design.md)

---

## Global Kısıtlar

Her görevin gereksinimleri bu bölümü örtük olarak içerir.

- **Go sürümü:** `go.mod`'daki 1.26.6. Yeni bağımlılık **eklenmeyecek** —
  HTTP istemcisi standart kütüphaneyle yazılacak.
- **OpenObserve sürümü:** `openobserve/openobserve:v0.92.2` (sabit). `latest`
  kullanılmayacak.
- **Zaman birimi:** OpenObserve'e giden/gelen her zaman damgası
  **mikrosaniye** tamsayı.
- **Sorgu zaman aralığı zorunlu:** `start_time`/`end_time` verilmeyen sorgu
  tüm veriyi tarar. Üretilen her SQL sorgusunda aralık olacak.
- **Silme saat hizalı:** `data_by_time_range` sınırları
  `time.Truncate(time.Hour)` ile **aşağı** yuvarlanacak. Hizasız değer 400 alır.
- **İngest yanıtı kontrol edilecek:** HTTP 200 yeterli değil; gövdedeki
  `status[].failed > 0` hata sayılacak.
- **`is_partial` kontrol edilecek:** `true` dönen arama yanıtı hata sayılacak.
- **Yorum dili:** Türkçe, ASCII (Türkçe karakter kullanılmıyor — mevcut kod
  böyle). Yorumlar *neden*i anlatır, *ne*yi değil.
- **Commit mesajlarına imza satırı EKLENMEYECEK.**
- **Her görev sonunda:** `gofmt -l .` boş, `go vet ./...` temiz,
  `go test ./... -count=1` yeşil.

---

## Görev 1: OpenObserve istemcisi — ingest

**Dosyalar:**
- Oluştur: `storage/openobserve.go`
- Test: `storage/openobserve_test.go`

**Arayüzler:**
- Tüketir: yok (ilk görev)
- Üretir:
  - `type ObserveIstemci struct { ... }`
  - `func YeniObserveIstemci(adres, org, kullanici, parola string) *ObserveIstemci`
  - `func (o *ObserveIstemci) Ingest(stream string, kayitlar []map[string]any) error`

- [ ] **Adım 1: Başarısız testi yaz**

`storage/openobserve_test.go`:

```go
package storage

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Adim 0 olcumu: ingest yaniti stream basina successful/failed sayisi
// veriyor. HTTP 200 tek basina yeterli DEGIL -- failed>0 sessiz veri
// kaybi demek.
func TestIngestGovdeyiDogruGonderir(t *testing.T) {
	var (
		yol    string
		yetki  string
		govde  []map[string]any
		ctype  string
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
```

- [ ] **Adım 2: Testin başarısız olduğunu doğrula**

Çalıştır: `go test ./storage -run TestIngest -count=1`
Beklenen: FAIL — `undefined: YeniObserveIstemci`

- [ ] **Adım 3: Asgari uygulamayı yaz**

`storage/openobserve.go`:

```go
// OpenObserve istemcisi: ingest, arama ve zaman araligi silme.
//
// Neden standart kutuphane: proje "yeni bagimlilik eklemeden" ilkesini
// koruyor ve ihtiyacimiz olan sey duz JSON uzerinden birkac HTTP cagrisi.
package storage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Zaman asimlari. Ingest bilerek UZUN tutuluyor: WriteBatch DNS yolunda
// DEGIL, ayri bir goroutine'de kosuyor (querylog/sink.go), yani ingest
// gecikmesi DNS gecikmesine dokunmuyor.
//
// Asil sebep kopya kayit: zaman asimi "yazilmadi" demek degil, "cevabi
// gormedim" demek. Kayit sunucuya ulasmis olabilir; kuyruktan yeniden
// gondermek kopya uretir ve panelin sayimlarini sisirir. Uzun zaman asimi
// bu belirsiz durumu nadirlestiriyor.
const (
	ingestZamanAsimi = 15 * time.Second
	sorguZamanAsimi  = 10 * time.Second
	silmeZamanAsimi  = 30 * time.Second
)

type ObserveIstemci struct {
	adres     string // sondaki / olmadan
	org       string
	kullanici string
	parola    string
	istemci   *http.Client
}

func YeniObserveIstemci(adres, org, kullanici, parola string) *ObserveIstemci {
	return &ObserveIstemci{
		adres:     strings.TrimRight(adres, "/"),
		org:       org,
		kullanici: kullanici,
		parola:    parola,
		istemci:   &http.Client{},
	}
}

// ingestYaniti, POST _json ucunun govdesi.
//
// Adim 0 olcumu:
//
//	{"code":200,"status":[{"name":"dns_queries","successful":3,"failed":0}]}
type ingestYaniti struct {
	Code   int `json:"code"`
	Status []struct {
		Name       string `json:"name"`
		Successful int    `json:"successful"`
		Failed     int    `json:"failed"`
	} `json:"status"`
	Message string `json:"message"`
}

// Ingest, kayitlari bir stream'e yazar.
//
// HTTP 200 tek basina YETERLI DEGIL: yanit govdesindeki failed alani sifir
// olmayabilir ve bu sessiz veri kaybi demektir. Bu yuzden govde de
// kontrol ediliyor.
func (o *ObserveIstemci) Ingest(stream string, kayitlar []map[string]any) error {
	if len(kayitlar) == 0 {
		return nil
	}

	govde, err := json.Marshal(kayitlar)
	if err != nil {
		return fmt.Errorf("kayitlar kodlanamadi: %w", err)
	}

	url := fmt.Sprintf("%s/api/%s/%s/_json", o.adres, o.org, stream)
	yanit, err := o.istek(http.MethodPost, url, govde, ingestZamanAsimi)
	if err != nil {
		return err
	}

	var y ingestYaniti
	if err := json.Unmarshal(yanit, &y); err != nil {
		return fmt.Errorf("ingest yaniti cozumlenemedi: %w", err)
	}

	var basarisiz int
	for _, s := range y.Status {
		basarisiz += s.Failed
	}
	if basarisiz > 0 {
		return fmt.Errorf("%d/%d kayit reddedildi", basarisiz, len(kayitlar))
	}
	return nil
}

// istek, ortak HTTP calistirma yolu.
func (o *ObserveIstemci) istek(yontem, url string, govde []byte, zamanAsimi time.Duration) ([]byte, error) {
	r, err := http.NewRequest(yontem, url, bytes.NewReader(govde))
	if err != nil {
		return nil, fmt.Errorf("istek olusturulamadi: %w", err)
	}
	r.SetBasicAuth(o.kullanici, o.parola)
	if govde != nil {
		r.Header.Set("Content-Type", "application/json")
	}

	istemci := *o.istemci
	istemci.Timeout = zamanAsimi

	yanit, err := istemci.Do(r)
	if err != nil {
		return nil, fmt.Errorf("openobserve'e ulasilamadi: %w", err)
	}
	defer yanit.Body.Close()

	b := new(bytes.Buffer)
	if _, err := b.ReadFrom(yanit.Body); err != nil {
		return nil, fmt.Errorf("yanit okunamadi: %w", err)
	}

	if yanit.StatusCode < 200 || yanit.StatusCode >= 300 {
		return nil, fmt.Errorf("openobserve %d: %s", yanit.StatusCode,
			strings.TrimSpace(b.String()))
	}
	return b.Bytes(), nil
}
```

- [ ] **Adım 4: Testin geçtiğini doğrula**

Çalıştır: `go test ./storage -run TestIngest -count=1 -v`
Beklenen: 4 test PASS

- [ ] **Adım 5: Commit**

```bash
gofmt -w storage/ && go vet ./storage
git add storage/openobserve.go storage/openobserve_test.go
git commit -m "storage: OpenObserve ingest istemcisi

Ingest yaniti stream basina successful/failed sayisi veriyor (adim 0
olcumu). HTTP 200 tek basina yeterli degil: failed>0 sessiz veri kaybi
demek, bu yuzden govde de kontrol ediliyor.

Ingest zaman asimi bilerek uzun (15 sn): WriteBatch DNS yolunda degil,
ayri goroutine'de kosuyor. Asil sebep kopya kayit -- zaman asimi
'yazilmadi' degil 'cevabi gormedim' demek."
```

---

## Görev 2: OpenObserve istemcisi — arama

**Dosyalar:**
- Değiştir: `storage/openobserve.go`
- Test: `storage/openobserve_test.go`

**Arayüzler:**
- Tüketir: `ObserveIstemci`, `o.istek` (Görev 1)
- Üretir:
  - `type AramaSonucu struct { Hits []map[string]any; Total int; IsPartial bool }`
  - `func (o *ObserveIstemci) Ara(sql string, baslangic, bitis time.Time, limit, offset int) (*AramaSonucu, error)`

- [ ] **Adım 1: Başarısız testi yaz**

`storage/openobserve_test.go` sonuna ekle:

```go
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
```

- [ ] **Adım 2: Testin başarısız olduğunu doğrula**

Çalıştır: `go test ./storage -run TestAra -count=1`
Beklenen: FAIL — `o.Ara undefined`

- [ ] **Adım 3: Asgari uygulamayı yaz**

`storage/openobserve.go` sonuna ekle:

```go
// AramaSonucu, _search ucunun bize gereken alanlari.
type AramaSonucu struct {
	Hits      []map[string]any `json:"hits"`
	Total     int              `json:"total"`
	IsPartial bool             `json:"is_partial"`
}

// Ara, SQL sorgusunu calistirir.
//
// Zaman araligi ZORUNLU: verilmezse OpenObserve tum veriyi tarar.
// Mikrosaniye cinsinden gonderiliyor.
func (o *ObserveIstemci) Ara(sql string, baslangic, bitis time.Time, limit, offset int) (*AramaSonucu, error) {
	istek := map[string]any{
		"query": map[string]any{
			"sql":        sql,
			"start_time": baslangic.UnixMicro(),
			"end_time":   bitis.UnixMicro(),
			"from":       offset,
			"size":       limit,
		},
	}
	govde, err := json.Marshal(istek)
	if err != nil {
		return nil, fmt.Errorf("sorgu kodlanamadi: %w", err)
	}

	url := fmt.Sprintf("%s/api/%s/_search", o.adres, o.org)
	yanit, err := o.istek(http.MethodPost, url, govde, sorguZamanAsimi)
	if err != nil {
		return nil, err
	}

	var s AramaSonucu
	if err := json.Unmarshal(yanit, &s); err != nil {
		return nil, fmt.Errorf("arama yaniti cozumlenemedi: %w", err)
	}

	// is_partial: OpenObserve kismi sonuc donebiliyor (adim 0 olcumu).
	// Sayima veya listelemeye dayanan hicbir karar eksik veriyle
	// alinmamali -- sessizce yanlis rakam gostermektense hata veriyoruz.
	if s.IsPartial {
		return nil, fmt.Errorf("openobserve kismi sonuc dondu, sorgu guvenilir degil")
	}
	return &s, nil
}
```

- [ ] **Adım 4: Testin geçtiğini doğrula**

Çalıştır: `go test ./storage -run "TestAra|TestIngest" -count=1 -v`
Beklenen: 7 test PASS

- [ ] **Adım 5: Commit**

```bash
gofmt -w storage/ && go vet ./storage
git add storage/openobserve.go storage/openobserve_test.go
git commit -m "storage: OpenObserve arama istemcisi

Zaman araligi zorunlu ve mikrosaniye cinsinden gonderiliyor; verilmezse
OpenObserve tum veriyi tarar.

is_partial kontrolu: adim 0 olcumunde yanitta bu alanin oldugu goruldu.
Sorgu kismi sonuc donebiliyor ve sayima dayanan bir karar buna
guvenirse panel sessizce yanlis rakam gosterir. Kismi yanit hata sayiliyor."
```

---

## Görev 3: OpenObserve istemcisi — zaman aralığı silme

**Dosyalar:**
- Değiştir: `storage/openobserve.go`
- Test: `storage/openobserve_test.go`

**Arayüzler:**
- Tüketir: `ObserveIstemci`, `o.istek`
- Üretir:
  - `func (o *ObserveIstemci) AraligiSil(stream string, baslangic, bitis time.Time) (string, error)`
  - `func SaatBasinaYuvarla(t time.Time) time.Time`

- [ ] **Adım 1: Başarısız testi yaz**

```go
// Adim 0 olcumu (BELGELENMEMIS): data_by_time_range yalnizca saat basina
// hizali aralik kabul ediyor. Hizasiz deger:
//   {"code":400,"message":"Error# Start time must be with zero minute and second"}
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
```

`fmt` importunu test dosyasına ekle.

- [ ] **Adım 2: Testin başarısız olduğunu doğrula**

Çalıştır: `go test ./storage -run "TestAraligiSil|TestSaatBasina" -count=1`
Beklenen: FAIL — `undefined: SaatBasinaYuvarla`

- [ ] **Adım 3: Asgari uygulamayı yaz**

```go
// SaatBasinaYuvarla, zamani saat basina ASAGI yuvarlar.
//
// data_by_time_range yalnizca dakika ve saniyesi sifir olan sinir kabul
// ediyor (adim 0'da hata mesajindan ogrenildi, belgede yok):
//
//	"Error# Start time must be with zero minute and second"
//
// Yuvarlama ASAGI olmali: yukari yuvarlamak, saklama penceresi ICINDEKI
// veriyi silmek demek olurdu.
func SaatBasinaYuvarla(t time.Time) time.Time {
	return t.Truncate(time.Hour)
}

// AraligiSil, verilen zaman araligindaki kayitlari silmek icin bir is
// baslatir ve is numarasini doner.
//
// Silme ERTELENMIS: is kuyruga alinir, dosyalar en erken 1 saat sonra
// gider (ZO_COMPACT_DELETE_FILES_DELAY_HOURS 1'den kucuk olamaz). Bu
// yuzden cagiran isin bitmesini BEKLEMIYOR -- bekleyecek bir sey yok.
func (o *ObserveIstemci) AraligiSil(stream string, baslangic, bitis time.Time) (string, error) {
	bas := SaatBasinaYuvarla(baslangic)
	bit := SaatBasinaYuvarla(bitis)
	if !bas.Before(bit) {
		return "", nil // yuvarlandiktan sonra silinecek tam saat kalmadi
	}

	url := fmt.Sprintf("%s/api/%s/streams/%s/data_by_time_range?start=%d&end=%d",
		o.adres, o.org, stream, bas.UnixMicro(), bit.UnixMicro())

	yanit, err := o.istek(http.MethodDelete, url, nil, silmeZamanAsimi)
	if err != nil {
		return "", err
	}

	var y struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(yanit, &y); err != nil {
		return "", fmt.Errorf("silme yaniti cozumlenemedi: %w", err)
	}
	return y.ID, nil
}
```

- [ ] **Adım 4: Testin geçtiğini doğrula**

Çalıştır: `go test ./storage -count=1`
Beklenen: tüm storage testleri PASS

- [ ] **Adım 5: Commit**

```bash
gofmt -w storage/ && go vet ./storage
git add storage/openobserve.go storage/openobserve_test.go
git commit -m "storage: zaman araligi silme istemcisi

data_by_time_range yalnizca saat basina hizali sinir kabul ediyor; bu
belgede YOK, adim 0'da hata mesajindan ogrenildi. Sinirlar asagi
yuvarlaniyor -- yukari yuvarlamak saklama penceresi icindeki veriyi
silmek olurdu.

Cagiran isin bitmesini beklemiyor: silme ertelenmis ve dosyalar en erken
1 saat sonra gidiyor (ZO_COMPACT_DELETE_FILES_DELAY_HOURS alt siniri)."
```

---

## Görev 4: SQL üretimi

**Dosyalar:**
- Oluştur: `storage/sorgu.go`
- Test: `storage/sorgu_test.go`

**Arayüzler:**
- Tüketir: `QueryFilter`, `StatsFilter`, `DeviceFilter` (mevcut, `store.go`)
- Üretir:
  - `func kayitSorgusu(f QueryFilter) string`
  - `func cihazSorgusu(f DeviceFilter) string`
  - `func kovaSorgusu(f StatsFilter, kova string) string`
  - `func sqlMetin(v string) string`

- [ ] **Adım 1: Başarısız testi yaz**

`storage/sorgu_test.go`:

```go
package storage

import (
	"strings"
	"testing"
	"time"
)

// SQL enjeksiyonu: OpenObserve'e parametreli sorgu gonderemiyoruz (API
// yalnizca duz SQL metni aliyor), bu yuzden kacis ELDE yapiliyor ve
// testi zorunlu.
func TestSqlMetinTekTirnagiKacislar(t *testing.T) {
	for girdi, bekle := range map[string]string{
		"normal":      "'normal'",
		"o'reilly":    "'o''reilly'",
		"a''b":        "'a''''b'",
		"; DROP --":   "'; DROP --'",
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
```

- [ ] **Adım 2: Testin başarısız olduğunu doğrula**

Çalıştır: `go test ./storage -run "TestSqlMetin|TestKayitSorgusu|TestKovaSorgusu" -count=1`
Beklenen: FAIL — `undefined: sqlMetin`, `QueryFilter has no field GizliIPs`

- [ ] **Adım 3: Asgari uygulamayı yaz**

Önce `storage/store.go` içindeki üç filtreye alan ekle:

```go
	// GizliIPs, gizleme listesindeki adresler. Okuma sorgularindan
	// TAMAMEN dislanir. Bkz. gizleme.go.
	GizliIPs []string
```

Sonra `storage/sorgu.go`:

```go
// OpenObserve SQL uretimi.
//
// Neden elle kacis: _search ucu parametreli sorgu KABUL ETMIYOR, yalnizca
// duz SQL metni aliyor. Bu yuzden her kullanici girdisi sqlMetin'den
// gecmek ZORUNDA -- atlanan tek yer enjeksiyon acigidir.
package storage

import (
	"fmt"
	"strings"
	"time"
)

// sqlMetin, degeri tek tirnakli SQL sabitine cevirir ve icindeki tek
// tirnaklari ikiler.
func sqlMetin(v string) string {
	return "'" + strings.ReplaceAll(v, "'", "''") + "'"
}

// sqlListe, adres listesini (a,b,c) bicimine cevirir.
func sqlListe(v []string) string {
	parcalar := make([]string, 0, len(v))
	for _, s := range v {
		parcalar = append(parcalar, sqlMetin(s))
	}
	return "(" + strings.Join(parcalar, ",") + ")"
}

// kosullar, ortak WHERE parcalarini uretir.
func kosullar(clientIP, decision, qnameLike string, only, gizli []string) []string {
	var w []string
	if clientIP != "" {
		w = append(w, "client_ip = "+sqlMetin(clientIP))
	}
	if decision != "" {
		w = append(w, "decision = "+sqlMetin(decision))
	}
	if qnameLike != "" {
		w = append(w, "qname LIKE "+sqlMetin("%"+qnameLike+"%"))
	}
	// Kapsam ve gizleme SUNUCU tarafinda ekleniyor; istemciden gelen
	// parametre bunlari deldiremez.
	if len(only) > 0 {
		w = append(w, "client_ip IN "+sqlListe(only))
	}
	if len(gizli) > 0 {
		w = append(w, "client_ip NOT IN "+sqlListe(gizli))
	}
	return w
}

func whereEkle(q string, w []string) string {
	if len(w) == 0 {
		return q
	}
	return q + " WHERE " + strings.Join(w, " AND ")
}

// kayitSorgusu, kayit listesi sorgusunu uretir.
func kayitSorgusu(f QueryFilter) string {
	q := `SELECT _timestamp, client_ip, qname, base_domain, qtype, rcode, ` +
		`answers, decision, rule_id, latency_ms FROM "dns_queries"`
	q = whereEkle(q, kosullar(f.ClientIP, f.Decision, f.QNameLike, f.OnlyIPs, f.GizliIPs))
	return q + " ORDER BY _timestamp DESC"
}

// cihazSorgusu, cihaz basina sayim ve son gorulme.
//
// Isim BURADA YOK: device_names SQLite'ta duruyor ve birlestirme Go'da
// yapiliyor. Sebep degismedi -- isim kaydin degil cihazin ozelligi.
func cihazSorgusu(f DeviceFilter) string {
	q := `SELECT client_ip, count(*) AS adet, max(_timestamp) AS son ` +
		`FROM "dns_queries"`
	var w []string
	if len(f.OnlyIPs) > 0 {
		w = append(w, "client_ip IN "+sqlListe(f.OnlyIPs))
	}
	if len(f.GizliIPs) > 0 {
		w = append(w, "client_ip NOT IN "+sqlListe(f.GizliIPs))
	}
	if len(f.ExcludeIPs) > 0 {
		w = append(w, "client_ip NOT IN "+sqlListe(f.ExcludeIPs))
	}
	q = whereEkle(q, w)
	return q + " GROUP BY client_ip ORDER BY adet DESC"
}

// kovaSorgusu, zaman ekseni icin histogram sorgusu.
//
// Kova etiketi METIN donuyor ("2026-08-20T08:15:00", saat dilimi yok) --
// adim 0 olcumu. Cagiran UTC kabul edip yerele cevirecek.
func kovaSorgusu(f StatsFilter, kova string) string {
	q := fmt.Sprintf(
		`SELECT histogram(_timestamp, '%s') AS kova, count(*) AS adet FROM "dns_queries"`,
		kova)
	var w []string
	if f.ClientIP != "" {
		w = append(w, "client_ip = "+sqlMetin(f.ClientIP))
	}
	if len(f.OnlyIPs) > 0 {
		w = append(w, "client_ip IN "+sqlListe(f.OnlyIPs))
	}
	if len(f.GizliIPs) > 0 {
		w = append(w, "client_ip NOT IN "+sqlListe(f.GizliIPs))
	}
	if len(f.ExcludeIPs) > 0 {
		w = append(w, "client_ip NOT IN "+sqlListe(f.ExcludeIPs))
	}
	q = whereEkle(q, w)
	return q + " GROUP BY kova ORDER BY kova"
}

// kovaZamani, histogram etiketini zamana cevirir.
func kovaZamani(etiket string) (time.Time, error) {
	return time.ParseInLocation("2006-01-02T15:04:05", etiket, time.UTC)
}
```

- [ ] **Adım 4: Testin geçtiğini doğrula**

Çalıştır: `go test ./storage -count=1`
Beklenen: PASS

- [ ] **Adım 5: Commit**

```bash
gofmt -w storage/ && go vet ./storage
git add storage/sorgu.go storage/sorgu_test.go storage/store.go
git commit -m "storage: OpenObserve SQL uretimi

_search ucu parametreli sorgu KABUL ETMIYOR, yalnizca duz SQL metni
aliyor. Bu yuzden kacis elde yapiliyor ve sqlMetin'in testi zorunlu --
atlanan tek yer enjeksiyon acigi olurdu.

Kapsam (Y8) ve gizleme filtreleri sunucu tarafinda ekleniyor; istemciden
gelen parametre bunlari deldiremiyor.

histogram() kova etiketi metin donuyor (adim 0 olcumu), kovaZamani onu
UTC kabul edip cozuyor."
```

---

## Görev 5: Disk kuyruğu

**Dosyalar:**
- Oluştur: `storage/kuyruk.go`
- Test: `storage/kuyruk_test.go`

**Arayüzler:**
- Tüketir: yok
- Üretir:
  - `type Kuyruk struct { ... }`
  - `func YeniKuyruk(dizin string, ustSinirBayt int64) (*Kuyruk, error)`
  - `func (k *Kuyruk) Yaz(stream string, kayitlar []map[string]any, belirsizDeneme int) error`
  - `func (k *Kuyruk) Dosyalar() ([]KuyrukDosyasi, error)`
  - `type KuyrukDosyasi struct { Yol, Stream string; BelirsizDeneme int }`
  - `func (k *Kuyruk) Sil(yol string) error`

- [ ] **Adım 1: Başarısız testi yaz**

`storage/kuyruk_test.go`:

```go
package storage

import (
	"path/filepath"
	"testing"
)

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
func TestKuyrukUstSinirEnEskiyiAtar(t *testing.T) {
	dizin := t.TempDir()
	k, _ := YeniKuyruk(dizin, 400) // cok kucuk sinir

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
	var toplam int64
	for _, f := range d {
		bilgi, err := dosyaBoyutu(filepath.Join(f.Yol))
		if err != nil {
			t.Fatal(err)
		}
		toplam += bilgi
	}
	if toplam > 400 {
		t.Errorf("kuyruk %d bayt, ust sinir 400", toplam)
	}
	if len(d) == 0 {
		t.Error("hepsi silinmis, en yenisi kalmaliydi")
	}
}
```

- [ ] **Adım 2: Testin başarısız olduğunu doğrula**

Çalıştır: `go test ./storage -run TestKuyruk -count=1`
Beklenen: FAIL — `undefined: YeniKuyruk`

- [ ] **Adım 3: Asgari uygulamayı yaz**

`storage/kuyruk.go`:

```go
// Disk kuyrugu: OpenObserve'e gonderilemeyen kayitlari diskte tutar.
//
// Neden gerekli: OpenObserve ayri bir surec ve zinciri derin (kapsayici ->
// Docker Desktop -> WSL2). "Kapali" durumu istisna degil, siradan. Kuyruk
// olmadan o suredeki tum kayitlar kaybolurdu.
//
// Bu, BUGUNKUNDEN daha iyi: su an SQLite yazmasi basarisiz olursa kayit
// gercekten kayboluyor.
package storage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Kuyruk struct {
	dizin     string
	ustSinir  int64
	mu        sync.Mutex
}

type KuyrukDosyasi struct {
	Yol            string
	Stream         string
	BelirsizDeneme int
}

func YeniKuyruk(dizin string, ustSinirBayt int64) (*Kuyruk, error) {
	if err := os.MkdirAll(dizin, 0o700); err != nil {
		return nil, fmt.Errorf("kuyruk dizini olusturulamadi: %w", err)
	}
	return &Kuyruk{dizin: dizin, ustSinir: ustSinirBayt}, nil
}

// Yaz, bir batch'i kuyruga alir.
//
// Dosya adi: <stream>-<zaman>-<deneme>.jsonl
// Deneme sayaci ADDA tutuluyor ki cokme sonrasi da korunsun.
func (k *Kuyruk) Yaz(stream string, kayitlar []map[string]any, belirsizDeneme int) error {
	if len(kayitlar) == 0 {
		return nil
	}

	var b strings.Builder
	for _, kayit := range kayitlar {
		satir, err := json.Marshal(kayit)
		if err != nil {
			continue // tek bozuk kayit tum batch'i goturmesin
		}
		b.Write(satir)
		b.WriteByte('\n')
	}

	ad := fmt.Sprintf("%s-%d-%d.jsonl", stream, time.Now().UnixNano(), belirsizDeneme)
	yol := filepath.Join(k.dizin, ad)

	k.mu.Lock()
	defer k.mu.Unlock()

	if err := os.WriteFile(yol, []byte(b.String()), 0o600); err != nil {
		return fmt.Errorf("kuyruga yazilamadi: %w", err)
	}
	return k.buda()
}

// buda, kuyruk ust siniri asildiysa en ESKI dosyalari atar.
//
// Disk dolmasi yuzunden DNS'in etkilenmesi kabul edilemez; en yeni
// kayitlari tutup gurultulu sekilde uyariyoruz.
func (k *Kuyruk) buda() error {
	dosyalar, err := k.dosyalarKilitsiz()
	if err != nil {
		return err
	}

	var toplam int64
	boyutlar := make(map[string]int64, len(dosyalar))
	for _, d := range dosyalar {
		n, err := dosyaBoyutu(d.Yol)
		if err != nil {
			continue
		}
		boyutlar[d.Yol] = n
		toplam += n
	}

	// dosyalarKilitsiz eskiden yeniye siralı doner.
	for i := 0; i < len(dosyalar)-1 && toplam > k.ustSinir; i++ {
		if err := os.Remove(dosyalar[i].Yol); err == nil {
			toplam -= boyutlar[dosyalar[i].Yol]
		}
	}
	return nil
}

func dosyaBoyutu(yol string) (int64, error) {
	bilgi, err := os.Stat(yol)
	if err != nil {
		return 0, err
	}
	return bilgi.Size(), nil
}

// Dosyalar, kuyruktaki dosyalari eskiden yeniye doner.
func (k *Kuyruk) Dosyalar() ([]KuyrukDosyasi, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.dosyalarKilitsiz()
}

func (k *Kuyruk) dosyalarKilitsiz() ([]KuyrukDosyasi, error) {
	girisler, err := os.ReadDir(k.dizin)
	if err != nil {
		return nil, fmt.Errorf("kuyruk okunamadi: %w", err)
	}

	var out []KuyrukDosyasi
	for _, g := range girisler {
		if g.IsDir() || !strings.HasSuffix(g.Name(), ".jsonl") {
			continue
		}
		stream, deneme, ok := adiCoz(g.Name())
		if !ok {
			continue
		}
		out = append(out, KuyrukDosyasi{
			Yol:            filepath.Join(k.dizin, g.Name()),
			Stream:         stream,
			BelirsizDeneme: deneme,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Yol < out[j].Yol })
	return out, nil
}

// adiCoz, "<stream>-<zaman>-<deneme>.jsonl" adini parcalar.
func adiCoz(ad string) (stream string, deneme int, ok bool) {
	govde := strings.TrimSuffix(ad, ".jsonl")
	son := strings.LastIndexByte(govde, '-')
	if son < 0 {
		return "", 0, false
	}
	d, err := strconv.Atoi(govde[son+1:])
	if err != nil {
		return "", 0, false
	}
	govde = govde[:son]
	son = strings.LastIndexByte(govde, '-')
	if son < 0 {
		return "", 0, false
	}
	return govde[:son], d, true
}

func (k *Kuyruk) Sil(yol string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := os.Remove(yol); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("kuyruk dosyasi silinemedi: %w", err)
	}
	return nil
}

// KuyruktanOku, bir kuyruk dosyasindaki kayitlari doner.
func KuyruktanOku(yol string) ([]map[string]any, error) {
	ham, err := os.ReadFile(yol)
	if err != nil {
		return nil, fmt.Errorf("kuyruk dosyasi okunamadi: %w", err)
	}
	var out []map[string]any
	for _, satir := range strings.Split(string(ham), "\n") {
		if strings.TrimSpace(satir) == "" {
			continue
		}
		var kayit map[string]any
		if err := json.Unmarshal([]byte(satir), &kayit); err != nil {
			continue
		}
		out = append(out, kayit)
	}
	return out, nil
}
```

- [ ] **Adım 4: Testin geçtiğini doğrula**

Çalıştır: `go test ./storage -run TestKuyruk -count=1 -v`
Beklenen: 4 test PASS

- [ ] **Adım 5: Commit**

```bash
gofmt -w storage/ && go vet ./storage
git add storage/kuyruk.go storage/kuyruk_test.go
git commit -m "storage: disk kuyrugu

OpenObserve ayri bir surec ve zinciri derin (kapsayici -> Docker Desktop
-> WSL2), yani 'kapali' durumu istisna degil siradan. Kuyruk olmadan o
suredeki tum kayitlar kaybolurdu.

Bu bugunkunden DAHA IYI: su an SQLite yazmasi basarisiz olursa kayit
gercekten kayboluyor.

Belirsiz deneme sayaci dosya adinda tutuluyor ki cokme sonrasi da
korunsun. Ust sinir asildiginda en eski dosyalar atiliyor: disk dolmasi
yuzunden DNS'in etkilenmesi kabul edilemez."
```

---

## Görev 6: `storage.Store` cepheye dönüşür

**Dosyalar:**
- Değiştir: `storage/store.go`
- Değiştir: `storage/schema.sql` (dns_queries ve referans tabloları çıkar)
- Oluştur: `storage/referans.go` (referans metinleri Go sabitine taşınır)
- Değiştir: `storage/store_test.go`

**Arayüzler:**
- Tüketir: Görev 1-5'in tamamı
- Üretir: `storage.Store` metotları **aynı imzalarla** — çağıranlar değişmez:
  - `WriteBatch(events []Event) (int, error)`
  - `Query(f QueryFilter) ([]Event, error)`
  - `Stats(f StatsFilter) (Stats, error)`
  - `Devices(f DeviceFilter) ([]Device, error)`
  - `EskiKayitlariSil(sakla time.Duration) (int64, error)`
  - `Reference() (Reference, error)`
  - `SetDeviceName(clientIP, name string) error` — **değişmiyor**, SQLite

Bu görev büyük; **her alt adım kendi testiyle** ilerleyecek.

- [ ] **Adım 1: `Event` ↔ OpenObserve dönüşüm testini yaz**

```go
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
```

- [ ] **Adım 2: Testin başarısız olduğunu doğrula**

Çalıştır: `go test ./storage -run TestEventOlarak -count=1`
Beklenen: FAIL — `undefined: eventKayda`

- [ ] **Adım 3: Dönüşüm fonksiyonlarını yaz**

`storage/store.go` içine:

```go
// eventKayda, Event'i OpenObserve kaydina cevirir.
//
// client_name YAZILMIYOR: isim kaydin degil CIHAZIN ozelligi. Her satira
// yazilsaydi bir cihazi yeniden adlandirmak gecmisteki tum satirlari
// yeniden yazmayi gerektirirdi. Ayri tutulunca isim degisince gecmis
// kendiliginden guncelleniyor; birlestirme okuma aninda yapiliyor.
func eventKayda(e Event) map[string]any {
	return map[string]any{
		"_timestamp":  e.TS.UnixMicro(),
		"client_ip":   e.ClientIP,
		"qname":       e.QName,
		"base_domain": e.BaseDomain,
		"qtype":       e.QType,
		"rcode":       e.Rcode,
		"answers":     strings.Join(e.Answers, ","),
		"decision":    e.Decision,
		"rule_id":     e.RuleID,
		"latency_ms":  e.LatencyMS,
		"profile":     e.Profile,
		"service":     e.Service,
	}
}

func kayitEvent(m map[string]any) Event {
	e := Event{
		ClientIP:   metin(m["client_ip"]),
		QName:      metin(m["qname"]),
		BaseDomain: metin(m["base_domain"]),
		QType:      metin(m["qtype"]),
		Rcode:      metin(m["rcode"]),
		Decision:   metin(m["decision"]),
		RuleID:     metin(m["rule_id"]),
		Profile:    metin(m["profile"]),
		Service:    metin(m["service"]),
		LatencyMS:  sayi(m["latency_ms"]),
	}
	if us := int64(sayi(m["_timestamp"])); us != 0 {
		e.TS = time.UnixMicro(us)
	}
	if a := metin(m["answers"]); a != "" {
		e.Answers = strings.Split(a, ",")
	}
	return e
}

// metin ve sayi, JSON'dan gelen any degerleri guvenle cevirir.
func metin(v any) string {
	s, _ := v.(string)
	return s
}

func sayi(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	case int:
		return float64(n)
	}
	return 0
}
```

- [ ] **Adım 4: Testin geçtiğini doğrula**

Çalıştır: `go test ./storage -run TestEventOlarak -count=1`
Beklenen: PASS

- [ ] **Adım 5: `WriteBatch`'i OpenObserve'e çevir — testi yaz**

```go
// WriteBatch basarisiz olursa kayitlar KUYRUGA yazilmali, kaybolmamali.
func TestWriteBatchServisKapaliykenKuyrugaYazar(t *testing.T) {
	dizin := t.TempDir()
	// Ulasilamayan adres: baglanti reddi (kesin hata).
	o := YeniObserveIstemci("http://127.0.0.1:1", "default", "u", "p")
	kuyruk, _ := YeniKuyruk(filepath.Join(dizin, "spool"), 1<<20)
	s := &Store{o2: o, kuyruk: kuyruk, stream: "dns_queries"}

	yazilan, err := s.WriteBatch([]Event{
		{TS: time.Now(), ClientIP: "10.0.0.1", QName: "a.com"},
	})
	if err == nil {
		t.Error("servis kapaliyken hata bekleniyordu")
	}
	if yazilan != 0 {
		t.Errorf("yazilan = %d", yazilan)
	}

	d, _ := kuyruk.Dosyalar()
	if len(d) != 1 {
		t.Fatalf("kayit kuyruga yazilmadi: %d dosya", len(d))
	}
}
```

- [ ] **Adım 6: Testin başarısız olduğunu doğrula, sonra `WriteBatch`'i yaz**

```go
// WriteBatch, kayitlari OpenObserve'e yazar.
//
// Basarisizlikta kayitlar KUYRUGA aliniyor: OpenObserve kapali olabilir ve
// o suredeki kayitlarin kaybolmasi kabul edilemez.
func (s *Store) WriteBatch(events []Event) (int, error) {
	if len(events) == 0 {
		return 0, nil
	}

	kayitlar := make([]map[string]any, 0, len(events))
	for _, e := range events {
		kayitlar = append(kayitlar, eventKayda(e))
	}

	if err := s.o2.Ingest(s.stream, kayitlar); err != nil {
		if s.kuyruk != nil {
			if kerr := s.kuyruk.Yaz(s.stream, kayitlar, 0); kerr != nil {
				return 0, fmt.Errorf("gonderilemedi (%v) ve kuyruga da yazilamadi: %w", err, kerr)
			}
		}
		return 0, fmt.Errorf("kuyruga alindi: %w", err)
	}
	return len(events), nil
}
```

- [ ] **Adım 7: `Query`, `Stats`, `Devices`, `EskiKayitlariSil`'i çevir**

Her biri için: önce mevcut SQLite testini sahte OpenObserve sunucusuna
taşı, sonra uygulamayı yaz. `Devices` melez — sayımlar OpenObserve'den,
isimler SQLite'tan, birleştirme Go'da.

- [ ] **Adım 8: `schema.sql`'den `dns_queries` ve referans tablolarını çıkar**

`gizlenen_cihazlar` tablosunu ekle (bkz. Görev 8). Referans metinlerini
`storage/referans.go` içinde Go sabitine taşı — statik veri için
veritabanı gerekmiyor.

- [ ] **Adım 9: Tüm testleri çalıştır**

Çalıştır: `go test ./... -count=1`
Beklenen: tümü PASS. `controlpanel` ve `auth` testleri **değişmeden** geçmeli.

- [ ] **Adım 10: Commit**

```bash
gofmt -w . && go vet ./...
git add storage/
git commit -m "storage: Store cepheye donustu, dns_queries OpenObserve'de

Store adini ve metot kumesini koruyor; iceride loglar OpenObserve'e,
durum SQLite'a gidiyor. controlpanel ve auth testleri degismeden geciyor.

client_name log'a yazilmiyor: isim kaydin degil cihazin ozelligi. Her
satira yazilsaydi yeniden adlandirma gecmisteki tum satirlari yeniden
yazmayi gerektirirdi. Birlestirme okuma aninda, Go'da.

WriteBatch basarisizlikta kayitlari kuyruga aliyor."
```

---

## Görev 7: Tahliye döngüsü

**Dosyalar:**
- Değiştir: `storage/kuyruk.go`
- Test: `storage/kuyruk_test.go`

**Arayüzler:**
- Tüketir: `Kuyruk`, `ObserveIstemci`
- Üretir: `func (s *Store) TahliyeDongusu(dur <-chan struct{})`

- [ ] **Adım 1: Testi yaz**

```go
// Kesin hata (baglanti reddi) sinirsiz yeniden denenir; BELIRSIZ hata
// (zaman asimi) sayaci artirir ve 3'te dusurulur.
func TestTahliyeBelirsizDenemede3teDusurur(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 2) // zaten 2 deneme

	// Her istek zaman asimina ugrayan sunucu.
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	o.istemci.Timeout = 10 * time.Millisecond
	s := &Store{o2: o, kuyruk: k, stream: "dns_queries"}

	s.tahliyeTuru()

	d, _ := k.Dosyalar()
	if len(d) != 0 {
		t.Errorf("3. belirsiz denemede dosya dusurulmeliydi, kalan: %+v", d)
	}
}

func TestTahliyeBasariliOlunkaDosyayiSiler(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0)

	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"code":200,"status":[{"name":"dns_queries","successful":1,"failed":0}]}`)
	}))
	defer sunucu.Close()

	s := &Store{o2: YeniObserveIstemci(sunucu.URL, "default", "u", "p"), kuyruk: k, stream: "dns_queries"}
	s.tahliyeTuru()

	d, _ := k.Dosyalar()
	if len(d) != 0 {
		t.Errorf("basarili gonderimden sonra dosya kalmis: %+v", d)
	}
}
```

- [ ] **Adım 2: RED doğrula, sonra uygula**

```go
// belirsizUstSinir, zaman asimina ugrayan bir batch'in kac kez yeniden
// denenecegi.
//
// Zaman asimi "yazilmadi" demek DEGIL, "cevabi gormedim" demek. Kayit
// ulasmis olabilir; yeniden gondermek kopya uretir. Uc kez zaman asimina
// ugramis bir batch buyuk olasilikla zaten uc kez yazilmistir --
// dorduncuyu eklemek veriyi kurtarmaz, yalnizca bozar.
const belirsizUstSinir = 3

// belirsizMi, hatanin "teslim edildi mi" sorusunu belirsiz birakip
// birakmadigini soyler.
func belirsizMi(err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}
```

Tahliye turu: her dosya için gönder; başarılıysa sil; hata belirsizse
sayacı artırıp yeniden yaz (3'te düşür); kesin hataysa dosyayı olduğu
gibi bırak.

- [ ] **Adım 3: Testleri çalıştır ve commit et**

---

## Görev 8: Gizleme listesi

**Dosyalar:**
- Oluştur: `storage/gizleme.go`
- Değiştir: `storage/schema.sql`
- Değiştir: `controlpanel/api.go` (silme ucu)
- Test: `storage/gizleme_test.go`, `controlpanel/mux_test.go`

**Arayüzler:**
- Üretir:
  - `func (s *Store) CihaziGizle(clientIP string) error`
  - `func (s *Store) GizlemeyiKaldir(clientIP string) error`
  - `func (s *Store) GizlenenCihazlar() ([]string, error)`

- [ ] **Adım 1: Testi yaz**

```go
func TestGizlenenCihazTumOkumaYollarindanSuzulur(t *testing.T) { /* ... */ }
func TestGizlemeyiKaldir(t *testing.T) { /* ... */ }
```

- [ ] **Adım 2: RED, uygula, GREEN, commit**

`CihazGecmisiniSil` yerine `CihaziGizle` çağrılacak; uç adı ve HTTP
sözleşmesi **değişmiyor** (`DELETE /api/devices/{ip}/queries`), yalnızca
davranışı değişiyor. Yanıt gövdesi dürüst olacak:

```json
{"client_ip":"10.0.0.5","gizlendi":true,
 "aciklama":"Panelde artik gorunmuyor. Diskten silinme en gec saklama suresi sonunda tamamlanir."}
```

Panel **"silindi" demeyecek** — karşılanamayan bir KVKK vaadi olurdu.

---

## Görev 9: Yapılandırma, kurulum betiği ve belgeler

**Dosyalar:**
- Değiştir: `querylog/setup.go` (openobserve bloğu)
- Değiştir: `Corefile`
- Oluştur: `tools/openobserve-baslat.ps1`
- Oluştur: `docs/openobserve.md`
- Değiştir: `docs/gizlilik-notu.md`, `docs/projeyi-anlamak.md`, `README.md`
- Değiştir: `.gitignore` (`openobserve.env`, `spool/`)

- [ ] **Adım 1: Yapılandırma ayrıştırma testini yaz**
- [ ] **Adım 2: RED doğrula, uygula**
- [ ] **Adım 3: Kimlik bilgisi okuma (env → dosya) testini yaz ve uygula**
- [ ] **Adım 4: Kurulum betiğini yaz ve çalıştırarak doğrula**
- [ ] **Adım 5: Belgeleri güncelle**

`docs/gizlilik-notu.md`'de saklama süresi **168h (7 gün)** olacak ve silme
ifadesi düzeltilecek: *"anında görünmez olur, en geç 7 gün içinde diskten
silinir"*.

`docs/projeyi-anlamak.md`'deki "tek süreç, dış bağımlılık yok" ilkesi
güncellenecek — sessizce geçilmeyecek.

- [ ] **Adım 6: Commit**

---

## Görev 10: Uçtan uca doğrulama

**Dosyalar:** yok (doğrulama görevi)

- [ ] **Adım 1: Temiz başlangıç**

```bash
docker rm -f o2-probe
.\tools\openobserve-baslat.ps1
go build -o coredns.exe .
```

- [ ] **Adım 2: Gerçek Corefile ile çalıştır ve doğrula**

Kontrol listesi:
- DNS çözümleme (loopback ve Wi-Fi adresi)
- Panel giriş, kayıtlar, istatistik, canlı akış
- `/api/health` OpenObserve durumunu gösteriyor
- Sorgu OpenObserve'de görünüyor

- [ ] **Adım 3: Kuyruk davranışını doğrula**

```bash
docker stop openobserve
# sorgular at, spool/ dizininde dosya olustugunu gor, DNS'in calistigini dogrula
docker start openobserve
# kuyrugun bosaldigini ve kayitlarin OpenObserve'de gorundugunu dogrula
```

- [ ] **Adım 4: `tools/dogrula.ps1` çalıştır**

Beklenen: gofmt temiz, vet temiz, `go test -race` yeşil.

- [ ] **Adım 5: Sonuçları raporla ve commit et**

---

## Öz-inceleme notları

**Spec kapsaması:** Spec'in 1-13 arası tüm bölümleri bir göreve karşılık
geliyor. Bölüm 4b (adım 0 ölçümleri) uygulama gerektirmiyor; ölçümleri
Görev 1-4'ün testlerine gömülü.

**Kaldırılan iş:** Spec'in önceki sürümündeki "arka planda yeniden yazma"
görevi bu planda **yok** — adım 0 ölçümünden sonra tasarımdan çıkarıldı.

**Tip tutarlılığı:** `ObserveIstemci`, `AramaSonucu`, `Kuyruk`,
`KuyrukDosyasi` tipleri Görev 1-5'te tanımlanıp Görev 6-8'de aynı adlarla
kullanılıyor. `QueryFilter.GizliIPs` alanı Görev 4'te ekleniyor, Görev 8'de
dolduruluyor.

**Bilinen boşluk:** Görev 6 adım 7 ve Görev 7-9'un bazı adımları tam kod
yerine yön veriyor. Bunlar Görev 1-5'in ürettiği arayüzler netleştikten
sonra, o görevleri uygulayan kişi tarafından aynı desende yazılacak —
her biri kendi testiyle.

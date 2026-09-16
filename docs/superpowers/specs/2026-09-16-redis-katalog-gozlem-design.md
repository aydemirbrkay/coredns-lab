# Redis alan adı kataloğu — gözlem dilimi

**Tarih:** 16 Eylül 2026
**Durum:** taslak (v2 — kapsam küçültüldü)
**Kapsam:** ~10 örnek domain'i Redis'e elle yazıp, `canlipanel`'in her DNS
sorgusunda bu kayıtları JSON olarak okuyup terminale kategori/platform/
aksiyon bilgisiyle basmasını sağlamak. Amaç: eşleşme mekanizmasının uçtan
uca **gözlemlenmesi**. Kalıcı loglama (OpenObserve), gerçek engelleme,
büyük ölçekli katalog — hepsi bu dilimin DIŞINDA, aşağıda not edildi.

> **v1'den fark:** v1 (OpenObserve yeniden bağlantısı dahil, pipe-delimited
> değer, `kaynak` alanlı) çok daha büyük bir ilk dilimdi. Kullanıcı kararı:
> önce küçük ve gözlemlenebilir bir uçtan uca akış kurulsun, geri kalanı
> (OpenObserve, kaynak alanı, kural/aksiyon ayrımı, üç kademeli eşleşme)
> sonraki artımlara bırakılsın.

---

## 1. Sabit kısıtlar (değişmedi)

- **CGo yasak** (`.github/workflows/ci.yml`). `encoding/json` (stdlib) ve
  `go-redis/v9` (saf Go) bu şartı bozmuyor.
- **CI `windows-latest`'te**, Docker servis konteynerleri yok — Redis'e
  karşı testler gerçek sunucu gerektirmeyen `miniredis` ile yazılacak.

---

## 2. Veri modeli

```
dns:rules   (Redis Hash)
   alan adı (düz metin) → JSON string
```

Değer biçimi:

```json
{"kategori": "sosyal_medya", "platform": "instagram", "aksiyon": "block"}
```

Örnek doldurma (elle, `redis-cli` ile):

```
HSET dns:rules "instagram.com" "{\"kategori\":\"sosyal_medya\",\"platform\":\"instagram\",\"aksiyon\":\"block\"}"
HSET dns:rules "youtube.com"   "{\"kategori\":\"video\",\"platform\":\"youtube\",\"aksiyon\":\"allow\"}"
```

**`kaynak` alanı bu dilimde YOK** — USOM/HaGeZi/AdGuard gibi birden fazla
kaynağın çakışma çözümü gerektiği an eklenecek (Bölüm 6).

**`aksiyon` bu dilimde değerin İÇİNDE — bilinçli, yalnızca bu ölçekte.**
Önceki tur bu projede kategori bazlı bir engellemenin (ör. "sosyal
medyayı engelle") 500 bin–1 milyon domain satırını aynı anda etkilemesi
gerektiğini, bu yüzden aksiyonun katalogdan ayrı, küçük bir
`kurallar:kategori`/`kurallar:platform` tablosunda tutulması gerektiğini
tespit etmişti. **Bu tespit hâlâ geçerli** — yalnızca 10 domain'lik bir
gözlem için ertelendi, iptal edilmedi. Gerçek ölçekli kural motoru
kurulurken (sonraki bir alt proje) aksiyon buradan çıkarılıp ayrı tabloya
taşınacak; Bölüm 6'da bu açıkça not edildi ki unutulmasın.

**Neden JSON (pipe-delimited değil):** Elle `redis-cli` ile yazarken
alan sırası önemsiz, yazım hatasına daha dayanıklı, Go tarafında
`encoding/json` (stdlib, ekstra bağımlılık yok) ile tek satırda çözülüyor.
Redis'in kendisi JSON'u anlamıyor/işlemiyor — yalnızca bir string olarak
saklıyor; ayrıştırmayı bizim Go kodumuz yapıyor. Elle girilen JSON ile
kodun kendi yazdığı JSON arasında fark yok, ikisi de aynı yoldan okunur.

---

## 3. Sorgu akışı

```
girdi: "instagram.com"

HGET dns:rules "instagram.com"
  → nil ise: bulunamadı, Kayit sıfır değer
  → dolu ise: json.Unmarshal → Kayit{Kategori, Platform, Aksiyon}
```

**Tam eşleşme.** `instagram.com` kayıtlıyken `cdn.instagram.com` sorgusu
eşleşmez — bu dilimin bilinçli sınırı. Alt alan adı kapsaması ve marka
kelimesi genişlemesi (eski LMDB tasarımındaki `alt_alan_adlari` /
`benzeri` kademeleri) Bölüm 6'da gelecek işi olarak not edildi.

**Yerel L1 cache YOK bu dilimde.** 10 domain'lik gözlem hacminde performans
kaygısı yok; gerçek trafik hacmine geçilince eklenecek (Bölüm 6).

**Fail-open.** Redis'e ulaşılamazsa `Ara` bulunamadı döner, DNS yanıtı
etkilenmez, terminale yalnızca kategori/platform/aksiyon sütunları boş
basılır.

---

## 4. Paket yerleşimi

```
internal/redisdepo/
    istemci.go   go-redis/v9, TCP 127.0.0.1:6379 (Memurai, Bölüm 7)
    ara.go       Ara(ctx, alanAdi) (Kayit, bool) -- tek HGET + json.Unmarshal
    ara_test.go  miniredis ile

canlipanel/
    canlipanel.go   ServeDNS içinde redisdepo.Ara çağrısı
    setup.go        Corefile: "redis <adres>" alt direktifi
    yaz.go          terminal satırına kategori/platform/aksiyon sütunları
```

`Kayit` struct'ı JSON alan adlarıyla birebir etiketli:

```go
type Kayit struct {
    Kategori string `json:"kategori"`
    Platform string `json:"platform"`
    Aksiyon  string `json:"aksiyon"`
}
```

---

## 5. Corefile

```
canlipanel {
    redis 127.0.0.1:6379
}
```

Verilmezse varsayılan `127.0.0.1:6379`. Blok hiç yazılmazsa Redis'e hiç
bağlanılmaz, bugünkü davranış (yalnızca terminale basma, kategori/
platform/aksiyon sütunları boş) devam eder.

---

## 6. Kapsam dışı — sonraya not edilenler

- **`kaynak` alanı** — birden fazla liste (USOM/HaGeZi/AdGuard) aynı
  domain'i işaretlediğinde çakışma çözümü gerekince eklenecek.
- **Aksiyonun ayrı tabloya taşınması** — `kurallar:kategori` /
  `kurallar:platform` (Hash, ~15/~172 kayıt). Gerçek kural motoru/panel
  entegrasyonu kurulurken **zorunlu**: aksiyon değerin içinde kaldığı
  sürece kategori bazlı toplu engelleme, o kategorideki HER domain
  satırının yeniden yazılmasını gerektirir (500 bin – 1 milyon satır).
  Bu, 10 domain'lik gözlemde görünmeyen ama gerçek ölçekte kritik bir
  sınır — unutulmasın diye burada.
- **Üç kademeli eşleşme** (`tam` / `alt_alan_adlari` / `benzeri`) — şu an
  yalnızca `tam` var.
- **OpenObserve yeniden bağlantısı** — eski kod (`querylog/openobserve.go`,
  `sink.go`, kimlik okuma, worker pool, disk kuyruğu) hâlâ git geçmişinde
  duruyor ve SQLite'a bağımlı değildi; ayrı bir artımda aynen taşınacak.
  Bu dilim yalnızca terminale basıyor, kalıcı log YOK.
- **Yerel L1 cache + pub/sub geçersizleştirme** — gerçek trafik hacminde
  gerekecek.
- **Panelden yazma / ingestion** — şu an `dns:rules` yalnızca elle
  dolduruluyor.
- **USOM/HaGeZi/AdGuard besleme hattı** — kullanıcı isteği: kullanıcı
  hiçbir şeyi elle yüklemeyecek, kaynaklar günlük API ile otomatik
  çekilip Redis'e yazılacak. Bunun için besleme kodunun CoreDNS process'i
  İÇİNDE çalışması şart değil — Redis paylaşılan durum olduğundan, ayrı/
  zamanlanmış küçük bir araç günde bir API'den çekip Redis'e yazsa da
  CoreDNS bir sonraki sorguda değişikliği otomatik görür. Format detayları
  (USOM düz liste, HaGeZi çoklu flavor, AdGuard Adblock sözdizimi) ve
  önceliklendirme ayrı bir tasarım turunda ele alınacak.

---

## 7. Kurulum — Redis

Redis, DNS'in senkron yolunda sorgulanacağı için Memurai (native Windows
servisi, `127.0.0.1:6379`) ile kurulacak — Docker Desktop'ın Windows'ta
port yönlendirmesi (WSL2 çevirisi) native sürece göre ekstra gecikme/jitter
ekliyor. Elle kurulum, otomatik betik bu dilimde yok.

---

## 8. Test stratejisi

`internal/redisdepo`: `github.com/alicebob/miniredis/v2` (saf Go, cgo yok)
ile `Ara`'nın JSON çözme + bulunamadı davranışı test edilir. `canlipanel`
tarafında fail-open yolu (Redis yokken DNS yanıtının etkilenmediği)
doğrulanır. `go test -race` şartı korunuyor.

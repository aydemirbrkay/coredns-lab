# Tasarım: Sorgu ve denetim loglarını OpenObserve'e taşıma

**Tarih:** 2026-08-20
**Durum:** onaylandı, uygulama planı bekliyor
**Etkilenen paketler:** `storage`, `querylog`, `controlpanel`, `auth`, `internal/state`

---

## 1. Amaç ve kapsam

DNS sorgu kayıtları ve denetim kayıtları SQLite yerine **OpenObserve**'de tutulacak.
Hesaplar, oturumlar ve cihaz adları SQLite'ta kalacak.

Ayrım "hangi tablo" değil, **"log mu, durum mu"**:

| Veri | Nitelik | Yeni yer |
|---|---|---|
| DNS sorguları | Olay: değişmez, zaman damgalı, sürekli birikir | OpenObserve → `dns_queries` stream |
| Denetim kaydı | Olay: aynı nitelik | OpenObserve → `audit` stream |
| Hesaplar, oturumlar | Durum: değişir, silinir, benzersiz olmalı | SQLite (`auth.db`) |
| Cihaz adları | Durum: değişir | SQLite (`querylog.db`) |
| Gizlenen cihazlar | Durum: yeni tablo | SQLite (`querylog.db`) |

Log depoları `UPDATE`, benzersizlik kısıtı ve transaction sunmaz; oturum yönetimi
bunlar olmadan çalışmaz. Bu yüzden durum verisi taşınmıyor.

**Mevcut veriler silinebilir.** Göç betiği yazılmayacak.

## 2. Kaybedilmeyecekler

Bu göç, hakem denetiminde kapatılan hiçbir yeteneği geri almayacak. Her biri
nasıl korunduğuyla birlikte:

| Yetenek | Korunma yolu |
|---|---|
| Kayıt hatası DNS'i düşürmez (K4) | Aynen korunuyor; OpenObserve kapalıyken de DNS çalışır |
| Kuyruk taşması sessiz değil (sayaçlar) | `Sink` hiç değişmiyor |
| Saklama süresi temizliği (K8) | `EskiKayitlariSil` → OpenObserve `data_by_time_range` silme API'si (aşağıya bak) |
| Per-cihaz geçmiş silme (K8, KVKK) | Gizleme listesi (anında görünmezlik) + kısa saklama (en geç 7 gün gerçek silme). Bkz. bölüm 9 — adım 0 ölçümü tasarımı değiştirdi |
| Denetim kaydının kurcalanamazlığı (O3) | Yerel yalnızca-ekleme dosya **kalıyor**, üstüne OpenObserve kopyası ekleniyor |
| İzleyici okuma kapsamı (Y8) | Üretilen SQL'e `client_ip IN (...)` olarak ekleniyor |
| Panel arızası DNS'i düşürmez | Aynen korunuyor |

**Veri kaybı açısından bugünden daha iyi:** şu an SQLite yazması başarısız olursa
kayıt gerçekten kaybolur. Yeni tasarımda kuyruk dosyası sayesinde kaybolmaz.

### Biçimi değişen tek ilke

`docs/projeyi-anlamak.md`'deki **"tek süreç, dış bağımlılık yok"** ilkesi artık
literal olarak doğru değil. Ama o ilkenin *amacı* — "bir parça çökünce sistem
veri kaybetmesin ve DNS durmasın" — korunuyor. Belge bunu yansıtacak şekilde
güncellenecek; sessizce geçilmeyecek.

Bağımlılık zinciri dürüstçe şu (bkz. bölüm 11, OSS Windows binary'si yok):

```
CoreDNS kayıt tutabilsin diye → OpenObserve kapsayıcısı çalışmalı
                              → Docker Desktop çalışmalı
                              → WSL2 çalışmalı
```

Bu zincir, "OpenObserve kapalı" senaryosunu **istisna olmaktan çıkarıp
sıradanlaştırıyor**: kullanıcı Docker Desktop'ı açmayı unutabilir, güncelleme
sonrası yeniden başlamayabilir. Tasarımın kuyruk mekanizması bunu zaten
karşılıyor — ama bu, kuyruğun "iyi olurdu" değil **zorunlu** olduğu anlamına
geliyor. DNS çözümlemesi bu zincirden hiç etkilenmiyor.

## 3. Mimari

```
                      ┌──────────────────────────┐
   DNS sorgusu ──►    │ querylog.Sink            │
                      │ (kuyruk, batch, bloklamaz)│
                      └────────────┬─────────────┘
                                   │ WriteBatch
                      ┌────────────▼─────────────┐
                      │ storage.Store  (CEPHE)   │
                      ├──────────────┬───────────┤
        loglar ◄──────┤ o2istemci    │ db        ├──────► durum
                      └──────┬───────┴─────┬─────┘
                             │             │
              ┌──────────────▼──┐   ┌──────▼──────────┐
              │ OpenObserve     │   │ SQLite          │
              │ :5080           │   │ querylog.db     │
              │  dns_queries    │   │  device_names   │
              │  audit          │   │  gizlenen_cihaz │
              └─────────────────┘   └─────────────────┘
```

`storage.Store` **adını ve metot kümesini koruyor** (cephe deseni). Çağıranlar
(`querylog`, `controlpanel`) hiç değişmiyor. Melez metotlar (`Devices`)
birleştirmeyi Go'da yapıyor.

Testlere etkisi net olsun: `controlpanel` (19) ve `auth` (36) testleri
**değişmiyor** — cephe sayesinde çağrı yerleri aynı. `storage` testlerinden
`dns_queries`'e dokunanlar sahte OpenObserve sunucusuna taşınacak; `device_names`
testleri olduğu gibi kalacak.

Yeni dosyalar:

| Dosya | Sorumluluk |
|---|---|
| `storage/openobserve.go` | HTTP istemcisi: ingest, arama, zaman aralığı silme |
| `storage/kuyruk.go` | Disk kuyruğu: yazma, tahliye, silme |
| `storage/sorgu.go` | `QueryFilter`/`StatsFilter` → OpenObserve SQL üretimi |
| `storage/gizleme.go` | Gizleme listesi (okuma sorgularına süzgeç) |

## 4. OpenObserve arayüzü

Kurulum: Docker (bkz. bölüm 11 — OSS Windows binary'si yayınlanmıyor).
Sürüm sabitlenmiş: `openobserve/openobserve:v0.92.2`.

| İşlem | Uç |
|---|---|
| Yazma | `POST /api/{org}/{stream}/_json`, Basic auth, JSON dizisi |
| Okuma | `POST /api/{org}/_search`, gövdede SQL + `start_time`/`end_time` (**mikrosaniye, zorunlu**) |
| Zaman aralığı silme | `DELETE /api/{org}/streams/{stream}/data_by_time_range?start=&end=` — **saat başına hizalı olmalı** |
| İş durumu | `GET /api/{org}/streams/{stream}/data_by_time_range/status/{id}` |

Zaman aralığı verilmezse tüm veri taranır — üretilen her sorguda **zorunlu**.

Stream'ler ilk yazmada kendiliğinden oluşur; ayrıca kurulum gerekmez.

## 4b. Adım 0 ölçümleri (gerçek servise karşı doğrulandı)

`openobserve/openobserve:v0.92.2` kapsayıcısı çalıştırılıp API elle yoklandı.
Aşağıdakiler **varsayım değil, ölçüm**.

### İngest

```
POST /api/default/dns_queries/_json
→ {"code":200,"status":[{"name":"dns_queries","successful":3,"failed":0}]}
```

Yanıt **stream başına başarılı/başarısız sayısı** veriyor. Yani HTTP 200
tek başına yeterli değil: `failed > 0` olabilir ve bu sessiz veri kaybı
demektir. İstemci bu alanları kontrol edecek.

### Arama

`_timestamp` mikrosaniye tamsayı olarak **aynen geri dönüyor**; `latency_ms`
float olarak korunuyor. Yanıtın üst seviyesinde şu alanlar var:

```
hits, total, took, from, size, scan_size, scan_records,
is_partial, trace_id, cached_ratio, result_cache_ratio, ...
```

**`is_partial` kritik.** Sorgu kısmi sonuç dönebiliyor. Yıkıcı ya da sayıma
dayalı hiçbir karar `is_partial=true` olan bir yanıta dayandırılmayacak.

### Tamponlama YOK

Yazılan kayıt **anında** sorgulanabiliyor (ingest'ten hemen sonraki sorgu
3/3 kaydı gördü). Tasarımın ilk sürümünde "yazılan veri sorgulanabilir olana
kadar tamponda bekliyor" yazıyordu — **bu yanlıştı.**

Bu, oturum verisinin SQLite'ta kalma gerekçesini zayıflatmıyor: asıl sebepler
`UPDATE`, benzersizlik kısıtı ve transaction eksikliği; onlar hâlâ geçerli.

### Panel sorguları

`histogram()`, `count(*)`, `count(distinct ...)`, `GROUP BY`, `max()` —
hepsi çalışıyor. Ama:

```sql
SELECT histogram(_timestamp, '5m') AS kova, count(*) AS n ...
→ {"kova": "2026-08-20T08:15:00", "n": 3}
```

**Kova etiketi mikrosaniye değil, saat dilimi taşımayan METİN.** Zaman ekseni
bunu ayrıştıracak (UTC kabul edilip yerele çevrilecek).

### Silme: iki sert kısıt

**(1) Saat hizalaması zorunlu — belgelenmemiş.**

```
start=<dakika/saniye sifir degil>
→ {"code":400,"message":"Error# Start time must be with zero minute and second"}
```

**(2) Silme ertelenmiş ve alt sınırı 1 SAAT.**

Ölçüm: iş oluşturuldu, **4.5 dakika boyunca `Pending`** kaldı ve veri bu süre
boyunca **tamamen sorgulanabilir** durumdaydı. Sebep belgede:
`ZO_COMPACT_DELETE_FILES_DELAY_HOURS` **1 saatten küçük olamaz.**
`ZO_COMPACT_INTERVAL` düşürülse bile bu taban değişmiyor.

Durum yanıtı:

```json
{"id":"3IAj...","status":"Pending","metadata":[{
  "key":"default/logs/dns_queries/2026-08-20T07:00:00Z,2026-08-20T09:00:00Z",
  "created_at":1787214090..., "ended_at":0, "status":"Pending"}]}
```

**Bu ölçüm tasarımı değiştirdi** — bkz. bölüm 9.

## 5. Veri modeli

### `dns_queries` stream

Bugünkü `storage.Event` ile birebir; `_timestamp` mikrosaniye tamsayı.

```
_timestamp, client_ip, qname, base_domain, qtype, rcode,
answers, decision, rule_id, latency_ms, profile, service
```

**`client_name` log'a YAZILMIYOR** — bilinçli, mevcut gerekçe geçerli: isim
kaydın değil cihazın özelliği. Her satıra yazılsaydı bir cihazı yeniden
adlandırmak geçmişteki tüm satırları yeniden yazmayı gerektirirdi. Ayrı tutulunca
isim değişince geçmiş kendiliğinden güncellenir. Birleştirme okuma anında,
Go'da yapılır.

### `audit` stream

```
_timestamp, kullanici, eylem, detay, ip
```

### SQLite'ta kalan/yeni tablolar

`device_names` aynen kalır. Yeni:

```sql
CREATE TABLE IF NOT EXISTS gizlenen_cihazlar (
    client_ip TEXT PRIMARY KEY,
    gizlendi  DATETIME NOT NULL
);
```

`dns_queries` tablosu ve referans tabloları `storage/schema.sql`'den düşer.
Referans metinleri (qtype/rcode açıklamaları) Go'da sabit tabloya taşınır —
veritabanı gerektirmeyen statik veri.

## 6. Veri akışı

### Yazma

`Sink` **hiç değişmiyor**: kuyruk, batch, `select/default` ile bloklamama,
`written`/`dropped`/`failed` sayaçları aynen kalıyor. Değişen tek şey
`WriteBatch`'in içi.

```
WriteBatch(events)
  ├─ başarılı  → yazılan sayısını dön
  └─ başarısız → batch'i kuyruk dosyasına yaz, hatayı dön
                 (arka plan tahliye döngüsü sonra gönderir)
```

### Okuma

```
panel → Store.Query/Stats/Devices
      → SQL üret (kapsam + gizleme filtreleri dahil)
      → POST _search
      → JSON → []Event
```

`Stats` bugün kova matematiğini elle yapıyor; OpenObserve'ün
`histogram(_timestamp, '5m')` fonksiyonu bunu devralıyor — **daha az kod.**

`Devices` melez: sayım ve son görülme OpenObserve'den, isimler SQLite'tan,
birleştirme Go'da.

### Sunucu tarafı filtreler

Her okuma sorgusuna iki filtre **sunucuda** ekleniyor, istemciden gelen
parametreye bakılmaksızın:

- **Kapsam (Y8):** `client_ip IN (...)` — kullanıcının görebileceği cihazlar
- **Gizleme:** `client_ip NOT IN (...)` — silinmesi istenmiş cihazlar

## 7. Kuyruk dosyası

İki ayrı dosya, iki ayrı amaç. Karıştırılmamalı:

| Dosya | Amaç | Ömrü |
|---|---|---|
| `spool/<stream>-<zaman>-<deneme>.jsonl` | OpenObserve kapalıyken veri kaybetmemek | Başarıyla gönderilince **silinir** |
| `auth.db.denetim.log` | Denetim izinin kurcalanamaz kopyası (O3) | **Asla silinmez** |

Dosya adındaki `<deneme>`, **belirsiz** sonuçlanan (zaman aşımı) deneme
sayısıdır; her belirsiz denemede dosya yeni adla yazılır. 3'e ulaşınca dosya
düşürülür (bkz. bölüm 8). Sayacın dosya adında olması, çökme sonrası da
korunmasını sağlıyor — ayrı bir durum kaydı gerekmiyor.

Tahliye döngüsü: üstel geri çekilmeyle (30 sn → 10 dk) kuyruk dizinine bakar,
en eski dosyadan başlayarak gönderir, başarılı olanı siler. Panik koruması
altında çalışır
(`guvenliCalistir`).

**Üst sınır:** kuyruk dizini 200 MB'ı aşarsa en eski dosyalar silinir ve
uyarı basılır — disk dolduğu için DNS'in etkilenmesi kabul edilemez.

## 7b. Saklama süresi: tek kaynak Corefile

OpenObserve'ün kendi stream saklama ayarı **kullanılmayacak.** Sebep: iki ayrı
yerde iki saklama süresi olursa hangisinin geçerli olduğu belirsizleşir ve
`docs/gizlilik-notu.md`'de kullanıcıya söylediğimiz süre yanlış olabilir.

Bunun yerine bugünkü mekanizma korunuyor: `Corefile`'daki `sakla` değeri tek
kaynak, günde bir kez çalışan temizlik işi `data_by_time_range` ile o süreden
eski veriyi siliyor. `sakla 0` temizliği kapatır.

**Varsayılan 168h (7 gün).** Silme talebinin gerçek tamamlanma süresi artık
saklama süresine eşit olduğu için (bkz. bölüm 9) bu değer 30 günden düşürüldü.

**Saat hizalaması zorunlu** (adım 0 ölçümü): silinecek sınır `time.Truncate(time.Hour)`
ile aşağı yuvarlanacak, yoksa API 400 döner. Yuvarlama **aşağı** olmalı —
yukarı yuvarlamak saklama penceresi içindeki veriyi silerdi.

**Silme ertelenmiş:** iş kuyruğa alınır, dosyalar en erken 1 saat sonra
gider. Temizlik işi bunu beklemez, sadece işi başlatıp loglar; bir sonraki
tur zaten aynı aralığı yeniden hedefler.

## 8. Hata yönetimi

**Tek kural: gönderemiyorsan kuyruğa yaz.** Başarısızlığın sebebi (servis
kapalı, kimlik bilgisi yok, ağ hatası, zaman aşımı) davranışı değiştirmez.
Sebep başına farklı davranış, en çok ihtiyaç duyulan anda en şaşırtıcı sonucu
verir.

| Durum | Davranış |
|---|---|
| OpenObserve kapalı, DNS sorgusu | **DNS çalışır**, kayıt kuyruğa yazılır, servis dönünce gönderilir |
| **Kimlik bilgisi yok/yanlış** | **Aynı**: kuyruğa yazılır. Yapılandırma düzeltilince kuyruk tahliye edilir |
| OpenObserve kapalı, denetim olayı | Yerel kalıcı dosyaya yazılır **ve** kuyruğa alınır |
| OpenObserve kapalı, panel okuma | **503 + açık mesaj.** Sessizce boş grafik gösterilmez |
| OpenObserve kapalı, açılış | CoreDNS normal başlar; bağlantı denenir, başarısızsa loglanır |
| **Docker Desktop çalışmıyor** | OpenObserve'e ulaşılamaz — yukarıdaki satırlarla **aynı** davranış |
| Kuyruk dizini dolu | En eski atılır, uyarı basılır |

Kimlik bilgisi eksikliği bilinçli olarak "kayıt tutma" anlamına **gelmiyor**:
biri `.env` dosyasını yanlışlıkla silerse ya da servis yapılandırmasız
başlarsa, o süredeki kayıtlar geri kazanılamadan kaybolurdu. Kuyruğun üst
sınırı olduğu için kalıcı yanlış yapılandırmada da sınırsız büyüme yok.

### Zaman aşımları ve kopya kayıt riski

| İşlem | Zaman aşımı |
|---|---|
| Ingest | 15 sn |
| Sorgu | 10 sn |
| Silme işi (poll dahil) | 120 sn |

Ingest zaman aşımı **DNS gecikmesini etkilemiyor**: `ServeDNS` yalnızca
bloklamayan `Sink.Push`'u çağırıyor, `WriteBatch` ayrı goroutine'de koşuyor.
Yavaş ingest'in tek etkisi kuyruğun (8192) dolmaya başlaması — ev yükünde
saatlerce, 600 sorgu/sn yük testinde bile ~13 saniyelik tampon.

Bu yüzden zaman aşımı bilerek **uzun** tutuluyor, ve sebebi şu:

**Zaman aşımı "yazılmadı" demek değil, "cevabı görmedim" demek.** Kayıt
sunucuya ulaşmış olabilir. Kuyruğa alıp yeniden göndermek o durumda **kopya
kayıt** üretir ve panelin gösterdiği sayımları şişirir. OpenObserve'ün
ingest'inde idempotency anahtarı yok, yani sunucu tarafında tekilleştirme
mümkün değil.

Kabul edilen ödünleşim: **kayıp yerine kopya.** Bir izleme sisteminde eksik
kayıt, fazladan kayıttan daha zararlı. Zaman aşımını uzun tutmak belirsiz
durumu nadirleştiriyor. Bu ödünleşim `docs/openobserve.md`'de kullanıcıya da
yazılacak.

### Kopyanın katmerlenmesini önleme

Tek seferlik kopya kabul edilebilir, **sınırsız katmerlenme değil.**
OpenObserve çökmeden sürekli yavaş çalışırsa (her seferinde 15 sn'yi aşarsa)
aynı batch her tahliye turunda yeniden gönderilir ve her turda sunucuya
ulaşmış olabilir — kopya sayısı 2'yi geçebilir.

Bu yüzden hata sınıfları ayrılıyor:

| Hata | Teslim edildi mi | Davranış |
|---|---|---|
| Bağlantı reddi, DNS hatası, kimlik hatası, 4xx/5xx yanıt | **Kesinlikle hayır** | Sınırsız yeniden dene — kopya riski yok |
| Zaman aşımı, akış ortasında kopan bağlantı | **Belirsiz** | Belirsiz deneme sayacı artar |

Belirsiz denemesi **3'ü** bulan batch düşürülür, gürültülü şekilde loglanır ve
`belirsiz_dusen` sayacına yazılır (sağlık ucundan görünür). Gerekçe: üç kez
zaman aşımına uğramış bir batch büyük olasılıkla zaten üç kez yazılmıştır;
dördüncüyü eklemek veriyi kurtarmaz, yalnızca bozar.

Tahliye döngüsü ayrıca **üstel geri çekilme** uygular (30 sn → 60 → 120,
en fazla 10 dk): sürekli yavaş bir sunucuyu 30 saniyede bir zorlamak durumu
kötüleştirir.

## 9. Silme talebi: gizleme + kısa saklama süresi

> **Bu bölüm adım 0 ölçümünden sonra değişti.** Önceki tasarım "gizleme +
> arka planda gün gün yeniden yazma" ile *gerçek ve hızlı* silme vaat
> ediyordu. Ölçüm o vaadi geçersiz kıldı: silmenin **1 saatlik donanımsal
> alt sınırı** var (`ZO_COMPACT_DELETE_FILES_DELAY_HOURS` < 1 saat olamaz).
> 30 günlük geçmiş için bu ~30 saatlik bir arka plan işi demekti — yani
> seçim "dakikalar vs 30 gün" değil, "30 saat vs saklama süresi" idi.
> Yeniden yazma makinesi bu nedenle **tamamen kaldırıldı.**

### Akış

`DELETE /api/devices/{ip}/queries` çağrıldığında:

1. `gizlenen_cihazlar`'a satır yazılır
2. Denetim kaydı yazılır
3. Yanıt döner

Hepsi bu. Arka plan işi yok, yeniden yazma yok, silme job'ı yok.

### Kullanıcı için ne değişir

**Anında:** cihaz panelin hiçbir yerinde görünmez — kayıtlar, istatistik,
cihaz listesi, canlı akış, dışa aktarma. Filtre sunucu tarafında, tıpkı Y8
kapsamı gibi; istemciden gelen parametre bunu deldiremez.

**Saklama süresi dolunca:** veri diskten gerçekten gider.

### Saklama süresi 30 gün değil 7 gün

Gerçek silmenin üst sınırı artık saklama süresine eşit olduğu için varsayılan
**720h → 168h (7 gün)** olarak düşürülüyor.

Gerekçe: bir ev DNS panelinde 7 günlük geçmiş "hangi cihaz neye bağlanıyor"
sorusunu fazlasıyla cevaplıyor; buna karşılık bir silme talebinin en geç 7
günde tamamlanması, 30 günde tamamlanmasından belirgin biçimde daha
savunulabilir. KVKK md.4 zaten "gerekli olan süre kadar" diyor.

`Corefile`'dan değiştirilebilir; `docs/gizlilik-notu.md` bu süreyi ve
"anında görünmez, en geç 7 günde diskten silinir" ifadesini yazacak.

### Dürüstçe: bu tam silme değil

Talep anında veri **görünmez** olur ama diskte durur. Bunu belgede açıkça
yazıyoruz; "silindi" demiyoruz.

Alternatifi (yeniden yazma) *ortalama* 15 saat, *en kötü* 30 saat sürecek,
veri kaybı riski taşıyan, spool dosyası ve job durumu yöneten bir
makineydi — 7 gün ile arasındaki fark, taşıdığı riski karşılamıyor.

### `gizlenen_cihazlar` tablosu

```sql
CREATE TABLE IF NOT EXISTS gizlenen_cihazlar (
    client_ip TEXT PRIMARY KEY,
    gizlendi  DATETIME NOT NULL
);
```

Önceki tasarımdaki `silindi` sütunu **kaldırıldı** — yeniden yazma işi
olmadığı için dolduracak bir şey yok.

Kayıt kalıcıdır. Aynı IP'yi sonradan alan bir cihazın eski talepten
etkilenmemesi için yönetici gizlemeyi panelden kaldırabilir; bu da denetim
kaydına düşer.

## 10. Yapılandırma

`Corefile` git'te tutulduğu için **sır içermez**:

```
querylog {
    dsn     querylog.db          # cihaz adlari + gizleme listesi
    buffer  8192
    batch   256
    flush   500ms
    console on
    sakla   168h

    openobserve {
        adres   http://127.0.0.1:5080
        org     default
        stream  dns_queries
        denetim_stream audit
        kuyruk  spool
    }
}
```

Kimlik bilgileri iki katmanlı okunur:

1. `OPENOBSERVE_KULLANICI` / `OPENOBSERVE_PAROLA` ortam değişkenleri
2. Yoksa **`Corefile` ile aynı dizindeki** `openobserve.env` dosyası
   (`.gitignore`'da; `KEY=VALUE` biçimi)

İkinci katman **M9 için gerekli**: Windows servisleri *kullanıcı* ortam
değişkenlerini devralmaz.

Dosyayı **kurulum betiği oluşturur** (`tools/openobserve-baslat.ps1`) ve
**izinlerini aynı adımda sıkıştırır** — ayrı bir sertleştirme adımı gerekmez.

**Neden makine seviyesi ortam değişkeni değil.** `setx /M` ile yazılan sistem
değişkenleri servisler tarafından görülür ve kurulumu tek adıma indirir; ilk
bakışta çekici. Ama `HKLM\SYSTEM\CurrentControlSet\Control\Session Manager\Environment`
anahtarı **standart kullanıcılar tarafından okunabilir.** Parolayı oraya
koymak, K6'da "makinedeki her yerel hesap veritabanını okuyabiliyor" diye
kapattığımız açığın parola versiyonunu açardı — az önce sıkıştırdığımızı geri
gevşetmek olurdu. ACL'i daraltılmış dosya, aynı erişilebilirliği daha dar bir
okuyucu kümesiyle sağlıyor.

Kimlik bilgisi hiç bulunamazsa: hata loglanır, **DNS çalışmaya devam eder**,
kayıtlar **kuyruğa yazılır** (bkz. bölüm 8) ve yapılandırma düzeltilince
gönderilir.

## 11. Kurulum

### OpenObserve OSS'in Windows binary'si YOK — Docker zorunlu

Bu doğrulandı, varsayılmadı:

- GitHub sürümleri **v0.91.1 – v0.92.2 arası 12 sürümde 0 varlık** (hiç binary
  yayınlanmıyor, sadece Windows değil)
- `downloads.openobserve.ai`: belgede yayınlanan **Enterprise** Windows adresi
  dahil hepsi **403** döndü
- Resmi belgeler "binary'leri indir" diyor ama OSS Windows için adres vermiyor

Tasarımın önceki sürümünde "Windows binary, tek dosya, Docker gerekmiyor"
yazıyordu; **bu iddia doğrulanmamıştı ve yanlıştı.** Uygulama sırasının adım
0 ile başlaması tam da bunu erken yakaladı.

### Seçilen yol: Docker Desktop (WSL2 arka ucu)

Makine durumu ölçüldü: `HypervisorPresent = True` ve `vEthernet (Default
Switch)` adaptörü mevcut, yani **gereken sanallaştırma zaten açık**. RAM
15.8 GB.

VMware alternatifi değerlendirildi ve **elendi**: Docker Desktop VMware'i arka
uç olarak desteklemiyor (yalnızca WSL2 ve Hyper-V). VMware yolu ayrı bir Linux
VM, içinde ayrı bir Docker kurulumu ve host↔VM ağ yönlendirmesi demek olurdu —
zincir kısalmaz, uzardı. Ayrıca Hyper-V zaten açık olduğu için VMware
uyumluluk kipinde, performans kaybıyla çalışırdı.

**İmaj (doğrulandı, Docker Hub'da mevcut):** `openobserve/openobserve:v0.92.2`
— 576 bin çekilme, GitHub sürümüyle aynı gün yayınlanmış. Sürüm **sabitlenmiş**;
`latest` kullanılmıyor, çünkü kullandığımız API uçları sürüme bağlı.

Enterprise imajı (`o2cr.ai/...-enterprise`) kullanılmıyor: lisansı bir bitirme
projesi için uygun değil ve ihtiyacımız olan uçların hepsi OSS'de var.

### Kurulum bileşenleri

- **Docker Desktop kurulumu kullanıcıya ait** (yönetici yetkisi ve yeniden
  başlatma gerektirir); `docs/openobserve.md`'de adım adım yazılacak
- `tools/openobserve-baslat.ps1`:
  - Docker çalışıyor mu diye kontrol eder, çalışmıyorsa **açık bir mesajla**
    çıkar (sessizce başarısız olmaz)
  - kapsayıcıyı sabitlenmiş sürümle başlatır, veri birimini bağlar, 5080'i açar
  - `openobserve.env` yoksa **oluşturur** (rastgele parola üretir) ve
    **izinlerini aynı adımda sıkıştırır** — ayrı sertleştirme adımı yok
  - dosya `Corefile` ile aynı dizine yazılır; aynı parola hem kapsayıcıya
    (`ZO_ROOT_USER_PASSWORD`) hem CoreDNS'e verilir
- `docs/openobserve.md`: Docker Desktop kurulumu, ilk çalıştırma, stream'lere
  bakma, sorun giderme, ve kopya kayıt ödünleşiminin açıklaması

## 12. Test stratejisi

**Birim (gerçek servis gerektirmez):** `httptest.Server` ile sahte OpenObserve.

- Gönderilen ingest gövdesi doğru mu (alanlar, `_timestamp` mikrosaniye)
- **İngest yanıtındaki `failed > 0` hata olarak ele alınıyor mu** (HTTP 200
  tek başına yeterli değil — adım 0 bulgusu)
- Üretilen SQL doğru mu (zaman aralığı, kapsam, gizleme, histogram)
- **`is_partial: true` gelen yanıt hata olarak dönüyor mu** (adım 0 bulgusu)
- **`histogram()` kova etiketi metinden doğru ayrıştırılıyor mu** (UTC kabul
  edilip yerele çevriliyor mu)
- **Saklama silmesinde sınır saat başına aşağı yuvarlanıyor mu** (hizasız
  değer API'den 400 alır — adım 0 bulgusu)
- Servis kapalıyken batch kuyruğa yazılıyor mu
- Tahliye döngüsü kuyruğu gönderip siliyor mu
- Kuyruk üst sınırı çalışıyor mu
- **Belirsiz hata (zaman aşımı) 3'te düşürülüyor, kesin hata sınırsız
  yeniden deneniyor mu**
- Gizlenen cihaz tüm okuma yollarından süzülüyor mu (kayıtlar, istatistik,
  cihaz listesi, canlı akış)
- Panel okuma hatasında 503 dönüyor mu

**Uçtan uca (gerçek OpenObserve):** kurulum betiği çalıştırılır, CoreDNS gerçek
`Corefile` ile başlatılır, sorgu atılır, panelde göründüğü doğrulanır, servis
durdurulup kuyruğa düştüğü ve geri dönünce gönderildiği doğrulanır.

**Korunan testler:** SQLite tarafı (auth, device_names) mevcut testlerle aynen
korunur. Cephe deseni sayesinde `controlpanel` testleri değişmez.

## 13. Uygulama sırası

**0. Gerçek OpenObserve'ü ayağa kaldır ve API'yi yokla.**

- **0a — kullanıcı:** Docker Desktop kurulur (yönetici yetkisi + yeniden
  başlatma gerektirir, bu yüzden otomatikleştirilemez)
- **0b:** `openobserve/openobserve:v0.92.2` kapsayıcısı başlatılır
- **0c:** ingest, `_search`, `histogram()`, `data_by_time_range` ve
  `status/{id}` uçlarına elle istek atılıp **gerçek yanıt biçimleri
  kaydedilir**

Bu adım en başta olmak zorunda. Belgenin "açık kalan riskler" kısmı zaten
`histogram()` çıktı biçiminin doğrulanması gerektiğini söylüyor; gerçek servise
ilk kez son adımda dokunulursa, 1-6 arası tüm sahte sunucu testleri
doğrulanmamış varsayımlar üzerine kurulmuş olur ve yanlışsa altı adım birden
geri gelir. Sahte sunucu **gerçek davranışa göre kalibre edilecek.**

1. `storage/openobserve.go` — istemci + sahte sunucu testleri
2. `storage/sorgu.go` — SQL üretimi + testleri
3. `storage/kuyruk.go` — disk kuyruğu + testleri
4. `storage.Store` cepheye dönüşür; `dns_queries` SQLite'tan düşer
5. `auth.Denetle` → OpenObserve + kalıcı dosya
6. `storage/gizleme.go` — gizleme listesi (okuma süzgeci); arka plan işi YOK
7. Yapılandırma, kurulum betiği (tam sürüm), belgeler
8. Uçtan uca doğrulama

Her adım kendi testleriyle ve ayrı commit'le.

Bağımlılıklar: 1-3 birbirinden bağımsız ve sahte sunucuyla test edilebilir;
4 onlara bağlı. 5 yalnızca 1-3'e bağlı (4'e değil), istenirse paralel
yapılabilir. 6 hem 4'e (OpenObserve tek doğruluk kaynağı olmalı) hem 5'e
(denetim yeni yoldan yazılmalı) bağlı.

---

## Açık kalan riskler

- **Kopya kayıt (kabul edilmiş ödünleşim).** Zaman aşımına uğrayan bir ingest
  aslında sunucuya ulaşmış olabilir; kuyruktan yeniden gönderim kopya üretir ve
  sayımları şişirir. Uzun zaman aşımı bunu nadirleştiriyor, belirsiz deneme
  sınırı katmerlenmesini engelliyor, ama sıfırlamıyor. Karar bilinçli: **kayıp
  yerine kopya.** İlk gerçek yük testinde kopya oranı ölçülmeli.
- **OpenObserve sürüm uyumu**: kullanılan API uçları sürüme bağlı ve bir
  kısmı **belgelenmemiş** (saat hizalaması hata mesajından öğrenildi). Sürüm
  `v0.92.2` olarak sabitlendi; yükseltmeden önce adım 0 yoklaması tekrarlanmalı.
- **Silme gecikmesi kullanıcıya doğru anlatılmalı.** Panel "silindi" demeyecek;
  "görünürlükten kaldırıldı, en geç <saklama süresi> içinde diskten silinecek"
  diyecek. Yanlış ifade, karşılanamayan bir KVKK vaadi olur.
- **`is_partial`** yok sayılırsa sayımlar sessizce yanlış olur. Her sorgu
  sarmalayıcısı bunu kontrol edip hata döndürecek; testi yazılacak.
### Adım 0'da kapanan riskler

> - `histogram()` çıktı biçimi — **ölçüldü**: kova etiketi metin
>   (`"2026-08-20T08:15:00"`), mikrosaniye değil. Sahte sunucu buna göre
>   kalibre edilecek (bkz. bölüm 4b).
> - `data_by_time_range` **idempotentliği** — yeniden yazma işi tamamen
>   kaldırıldığı için kurtarma akışı diye bir şey kalmadı; bu risk konusuz.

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
| Per-cihaz geçmiş silme (K8, KVKK) | Gizleme listesi (anında) + arka planda yeniden yazma (gerçek) |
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
| `storage/gizleme.go` | Gizleme listesi ve arka plan yeniden yazma işi |

## 4. OpenObserve arayüzü

Sürüm: Windows binary, tek dosya, yerel disk depolama. Docker gerekmiyor.

| İşlem | Uç |
|---|---|
| Yazma | `POST /api/{org}/{stream}/_json`, Basic auth, JSON dizisi |
| Okuma | `POST /api/{org}/_search`, gövdede SQL + `start_time`/`end_time` (**mikrosaniye, zorunlu**) |
| Zaman aralığı silme | `DELETE /api/{org}/streams/{stream}/data_by_time_range?start=&end=` |
| İş durumu | `GET /api/{org}/streams/{stream}/data_by_time_range/status/{id}` |

Zaman aralığı verilmezse tüm veri taranır — üretilen her sorguda **zorunlu**.

Stream'ler ilk yazmada kendiliğinden oluşur; ayrıca kurulum gerekmez.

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
    gizlendi  DATETIME NOT NULL,
    -- Arka plan yeniden yazma isi tamamlandiginda dolar. NULL ise
    -- veri hala diskte ama panelde gorunmuyor.
    silindi   DATETIME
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
| `spool/<stream>-<zaman>.jsonl` | OpenObserve kapalıyken veri kaybetmemek | Başarıyla gönderilince **silinir** |
| `auth.db.denetim.log` | Denetim izinin kurcalanamaz kopyası (O3) | **Asla silinmez** |

Tahliye döngüsü: 30 saniyede bir kuyruk dizinine bakar, en eski dosyadan
başlayarak gönderir, başarılı olanı siler. Panik koruması altında çalışır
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

## 8. Hata yönetimi

| Durum | Davranış |
|---|---|
| OpenObserve kapalı, DNS sorgusu | **DNS çalışır**, kayıt kuyruğa yazılır, servis dönünce gönderilir |
| OpenObserve kapalı, denetim olayı | Yerel kalıcı dosyaya yazılır **ve** kuyruğa alınır |
| OpenObserve kapalı, panel okuma | **503 + açık mesaj.** Sessizce boş grafik gösterilmez |
| OpenObserve kapalı, açılış | CoreDNS normal başlar; bağlantı denenir, başarısızsa loglanır |
| Kuyruk dizini dolu | En eski atılır, uyarı basılır |
| Yeniden yazma işi yarıda kalır | Gün gün ilerlediği için yalnızca o gün etkilenir; iş yeniden başlatılabilir |

Zaman aşımları: ingest **2 sn tek deneme** (DNS yolunu yavaşlatmamak için),
sorgu **10 sn**, silme işleri **60 sn**.

## 9. Gerçek silme: gizleme + yeniden yazma

`DELETE /api/devices/{ip}/queries` çağrıldığında:

1. `gizlenen_cihazlar`'a satır yazılır → **panel o cihazı anında hiçbir yerde
   göstermez** (kayıtlar, istatistik, cihaz listesi, canlı akış)
2. Denetim kaydı yazılır
3. Arka plan işi kuyruğa alınır ve **gün gün** ilerler:
   - O günün kayıtlarını oku, silinecek cihazı **hariç tutarak**
   - Kalanları **diske** yaz (`spool/yenidenyazma-<gün>.jsonl`) — belleğe değil:
     iş yarıda kalırsa veri kaybolmasın
   - `data_by_time_range` ile o günü sil
   - Diskteki dosyadan geri yaz
   - Geri yazma doğrulandıktan **sonra** geçici dosyayı sil
   - Tüm günler bitince `gizlenen_cihazlar.silindi` doldurulur

Sıra önemli: **önce oku ve diske al, sonra sil, sonra geri yaz.** Silme adımı,
geçici dosya diske yazılıp `fsync` edilmeden çalıştırılmaz.

Açılışta `spool/yenidenyazma-*.jsonl` dosyası bulunursa, önceki iş yarıda
kalmış demektir: dosya geri yazılır ve sonra silinir. Bu, çökme sonrası
kurtarma yolu.

Gizleme kaydı iş bittikten sonra da **kalır**: aynı IP'yi tekrar alan yeni bir
cihazın eski silme talebinden etkilenmemesi için gizleme yalnızca `silindi`
dolana kadar filtre uygular, sonrasında kayıt arşiv amaçlı durur.

## 10. Yapılandırma

`Corefile` git'te tutulduğu için **sır içermez**:

```
querylog {
    dsn     querylog.db          # cihaz adlari + gizleme listesi
    buffer  8192
    batch   256
    flush   500ms
    console on
    sakla   720h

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
2. Yoksa `openobserve.env` dosyası (`.gitignore`'da)

İkinci katman **M9 için gerekli**: Windows servisleri kullanıcı ortam
değişkenlerini devralmaz. Dosya, `tools/izinleri-sikistir.ps1` kapsamına
alınacak.

Kimlik bilgisi hiç bulunamazsa: hata loglanır, **DNS çalışmaya devam eder**,
kayıt tutulmaz.

## 11. Kurulum

- OpenObserve Windows binary'si indirilir, `.gitignore`'a eklenir (büyük dosya)
- `tools/openobserve-baslat.ps1`: veri dizinini, portu ve kimlik bilgilerini
  ayarlayıp servisi başlatır
- `docs/openobserve.md`: kurulum, ilk çalıştırma, stream'lere bakma, sorun giderme

## 12. Test stratejisi

**Birim (gerçek servis gerektirmez):** `httptest.Server` ile sahte OpenObserve.

- Gönderilen ingest gövdesi doğru mu (alanlar, `_timestamp` mikrosaniye)
- Üretilen SQL doğru mu (zaman aralığı, kapsam, gizleme, histogram)
- Servis kapalıyken batch kuyruğa yazılıyor mu
- Tahliye döngüsü kuyruğu gönderip siliyor mu
- Kuyruk üst sınırı çalışıyor mu
- Panel okuma hatasında 503 dönüyor mu

**Uçtan uca (gerçek OpenObserve):** kurulum betiği çalıştırılır, CoreDNS gerçek
`Corefile` ile başlatılır, sorgu atılır, panelde göründüğü doğrulanır, servis
durdurulup kuyruğa düştüğü ve geri dönünce gönderildiği doğrulanır.

**Korunan testler:** SQLite tarafı (auth, device_names) mevcut testlerle aynen
korunur. Cephe deseni sayesinde `controlpanel` testleri değişmez.

## 13. Uygulama sırası

1. `storage/openobserve.go` — istemci + sahte sunucu testleri
2. `storage/sorgu.go` — SQL üretimi + testleri
3. `storage/kuyruk.go` — disk kuyruğu + testleri
4. `storage.Store` cepheye dönüşür; `dns_queries` SQLite'tan düşer
5. `auth.Denetle` → OpenObserve + kalıcı dosya
6. `storage/gizleme.go` — gizleme listesi + yeniden yazma işi
7. Yapılandırma, kurulum betiği, belgeler
8. Uçtan uca doğrulama

Her adım kendi testleriyle ve ayrı commit'le.

---

## Açık kalan riskler

- **`histogram()` çıktı biçimi** ilk uygulamada doğrulanmalı; kova etiketlerinin
  panelin beklediği biçimle eşleşmesi gerekiyor.
- **Yeniden yazma işinin maliyeti** ev ölçeğinde ölçülmedi. 30 günlük veri ~1.5M
  kayıt; gün gün ilerlediği için tek seferde ~50k kayıt işlenecek. Kabul
  edilebilir görünüyor ama ilk gerçek çalıştırmada ölçülmeli.
- **OpenObserve sürüm uyumu**: kullanılan API uçları sürüme bağlı. Kurulum
  betiği sürümü sabitleyecek.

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
durumu nadirleştiriyor; bağlantı reddi gibi kesin hatalarda zaten kopya riski
yok. Bu ödünleşim `docs/openobserve.md`'de kullanıcıya da yazılacak.

## 9. Gerçek silme: gizleme + yeniden yazma

`DELETE /api/devices/{ip}/queries` çağrıldığında:

1. `gizlenen_cihazlar`'a satır yazılır → **panel o cihazı anında hiçbir yerde
   göstermez** (kayıtlar, istatistik, cihaz listesi, canlı akış)
2. Denetim kaydı yazılır
3. Arka plan işi kuyruğa alınır

### Yalnızca kapanmış günler işlenir

İş **bugünü işlemez.** Sebebi bir yarış: bugünün kayıtlarını okuyup diske
alırken DNS trafiği aynı güne yazmaya devam eder; sonra o gün **tamamen**
silinip yalnızca anlık görüntü geri yazılırsa, arada gelen bütün sorgular
kalıcı olarak kaybolur — hem de silinmesi istenmeyen cihazlarınki.

Bu yüzden iş yalnızca **UTC gece yarısından önce kapanmış** günleri işler.
Talebin geldiği gün, ertesi gün kapandığında işlenir. Dolayısıyla iş tek
seferlik değil, **günlük tekrar eden** bir iş; `gizlenen_cihazlar.silindi`
ancak talep gününün kendisi de işlendikten sonra dolar.

Bu arada kullanıcı için veri zaten görünmez — gizleme listesi ilk adımda
yazılıyor.

### Gün başına akış

Her kapanmış gün için:

1. O günün kayıtlarını oku, silinecek cihazı **hariç tutarak**
2. Kalanları **diske** yaz (`spool/yenidenyazma-<gün>.jsonl`) ve `fsync` et —
   belleğe değil: iş yarıda kalırsa veri kaybolmasın
3. `data_by_time_range` ile o günü sil
4. **Silme işinin bittiğini `status/{id}` ile doğrula** (aşağıya bak)
5. Diskteki dosyadan geri yaz
6. Geri yazma doğrulandıktan **sonra** geçici dosyayı sil

### Silme işi asenkron — beklenmek zorunda

`data_by_time_range` anında tamamlanmıyor, bir **job** başlatıp id dönüyor.
Job bitmeden 5. adıma geçilirse **silinmekte olan aralık, yeni yazdığımız
kayıtları da götürebilir** — yani silme talebi, silinmemesi gereken veriyi
siler.

Bu yüzden 4. adım zorunlu: `GET .../data_by_time_range/status/{id}` `Completed`
dönene kadar poll edilir (2 sn aralık, 120 sn üst sınır). Zaman aşımına
uğrarsa o gün işlenmemiş sayılır, geçici dosya **silinmez** ve bir sonraki
turda yeniden denenir.

### Çökme kurtarma: her zaman "önce sil, sonra geri yaz"

Açılışta `spool/yenidenyazma-<gün>.jsonl` bulunması işin yarıda kaldığını
gösterir — ama **hangi adımda kaldığını göstermez.** İki farklı durum var ve
ayırt edilemezler:

- Çökme **silmeden önce** olduysa: orijinal veri hâlâ OpenObserve'de. Doğrudan
  geri yazmak o günün verisini **ikinci kez** yazar (kopya).
- Çökme **sildikten sonra** olduysa: veri gerçekten gitti, geri yazmak doğru.

Çözüm, durumu bilmeye çalışmak değil, **akışı idempotent yapmak**: kurtarma
her zaman gün aralığını **yeniden siler** (zaten silinmişse etkisiz), job'ın
bitmesini bekler, sonra dosyadan geri yazar. Bu, yarım kalmış bir geri
yazmadan sonra bile doğru sonuç verir — çünkü silme, yarım yazılmış veriyi de
temizler.

Dosya adındaki `<gün>` hangi aralığın silineceğini belirler; ayrı bir durum
kaydı tutmak gerekmiyor.

### Gizleme kaydının ömrü

Gizleme kaydı iş bittikten sonra da **kalır**, ama `silindi` dolduktan sonra
artık filtre uygulamaz. Sebep: aynı IP'yi sonradan alan başka bir cihaz, eski
bir silme talebi yüzünden görünmez kalmamalı.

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

- OpenObserve Windows binary'si indirilir, sürümü sabitlenir, `.gitignore`'a
  eklenir (büyük dosya)
- `tools/openobserve-baslat.ps1`:
  - veri dizinini ve portu ayarlar, servisi başlatır
  - `openobserve.env` yoksa **oluşturur** (rastgele parola üretir) ve
    **izinlerini aynı adımda sıkıştırır** — ayrı sertleştirme adımı yok
  - dosya `Corefile` ile aynı dizine yazılır
- `docs/openobserve.md`: kurulum, ilk çalıştırma, stream'lere bakma, sorun
  giderme, ve kopya kayıt ödünleşiminin açıklaması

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

**0. Gerçek OpenObserve'ü ayağa kaldır ve API'yi yokla.** Binary indirilir,
çalıştırılır; ingest, `_search`, `histogram()` ve `data_by_time_range`
uçlarına elle istek atılıp **gerçek yanıt biçimleri kaydedilir.**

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
6. `storage/gizleme.go` — gizleme listesi + yeniden yazma işi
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
  sayımları şişirir. Uzun zaman aşımı bunu nadirleştiriyor ama sıfırlamıyor.
  Karar bilinçli: **kayıp yerine kopya.** İlk gerçek yük testinde kopya oranı
  ölçülmeli.
- **Yeniden yazma işinin maliyeti** ev ölçeğinde ölçülmedi. 30 günlük veri ~1.5M
  kayıt; gün gün ilerlediği için tek seferde ~50k kayıt işlenecek. Kabul
  edilebilir görünüyor ama ilk gerçek çalıştırmada ölçülmeli.
- **OpenObserve sürüm uyumu**: kullanılan API uçları sürüme bağlı. Kurulum
  betiği sürümü sabitleyecek.
- **`data_by_time_range` idempotentliği** adım 0'da doğrulanmalı. Kurtarma
  akışı "zaten silinmiş aralığı yeniden silmek etkisizdir" varsayımına
  dayanıyor; bu varsayım tutmazsa kurtarma tasarımı gözden geçirilmeli.

> `histogram()` çıktı biçimi riski **kapandı**: uygulama sırası artık gerçek
> OpenObserve'ü yoklamakla başlıyor (adım 0), sahte sunucu ona göre kalibre
> edilecek.

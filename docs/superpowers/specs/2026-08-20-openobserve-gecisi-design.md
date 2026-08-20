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
3. Aralıkta kayıt olup olmadığını **say**; sıfırsa 4-5'i atla
4. `data_by_time_range` ile o günü sil
5. **Silme işinin bittiğini `status/{id}` ile doğrula** (aşağıya bak)
6. Diskteki dosyadan geri yaz
7. Geri yazma doğrulandıktan **sonra** geçici dosyayı sil

3. adım normal akışta her zaman "dolu" döner; asıl işlevi kurtarma
akışında ortaya çıkıyor (aşağıya bak). Aynı adımları kullanmak, kurtarmanın
ayrı bir kod yolu olmamasını sağlıyor.

### Silme işi asenkron — beklenmek zorunda

`data_by_time_range` anında tamamlanmıyor, bir **job** başlatıp id dönüyor.
Job bitmeden 5. adıma geçilirse **silinmekte olan aralık, yeni yazdığımız
kayıtları da götürebilir** — yani silme talebi, silinmemesi gereken veriyi
siler.

Bu yüzden 4. adım zorunlu: `GET .../data_by_time_range/status/{id}` `Completed`
dönene kadar poll edilir (2 sn aralık, 120 sn üst sınır). Zaman aşımına
uğrarsa o gün işlenmemiş sayılır, geçici dosya **silinmez** ve bir sonraki
turda yeniden denenir.

### Çökme kurtarma: "say, gerekiyorsa sil, geri yaz"

Açılışta `spool/yenidenyazma-<gün>.jsonl` bulunması işin yarıda kaldığını
gösterir — ama **hangi adımda kaldığını göstermez.** Üç farklı çökme anı var:

| Çökme anı | Aralığın durumu |
|---|---|
| A · Silmeden önce | Orijinal veri duruyor |
| B · Sildikten sonra, geri yazmadan önce | Aralık tamamen boş |
| C · Geri yazma yarıdayken | Kısmen yazılmış veri |

Çözüm durumu tahmin etmek değil, **tek bir soruyla üçünü de kapsamak**:
kurtarma önce *"bu aralıkta hiç kayıt var mı"* diye sayar.

- **Sayı > 0** (A veya C) → aralığı sil, job'ın bitmesini bekle, dosyadan geri
  yaz. C durumunda kısmi yazılmış veri de silindiği için kopya oluşmaz.
- **Sayı = 0** (B) → silme zaten tamamlanmış; doğrudan geri yaz.

Kritik ayrıntı: soru **"silinen cihazın kaydı var mı"** değil, **"hiç kayıt var
mı"** olmalı. Birincisi C durumunu kaçırır — kısmi geri yazmada silinen cihaz
zaten hariç tutulmuş olduğu için sorgu boş döner, silme atlanır ve geri yazma
kısmi veriyi **kopyalar**.

**Bu akış `data_by_time_range`'in idempotent olmasına ihtiyaç duymuyor.**
Silme yalnızca aralık gerçekten doluyken çağrılıyor, yani "zaten boş aralığı
silme" durumu hiç oluşmuyor. Maliyeti gün başına bir sayım sorgusu.

Yalnızca kapanmış günler işlendiği için sayım ile silme arasında yarış yok —
o güne yeni kayıt gelmiyor.

Dosya adındaki `<gün>` hangi aralığın işleneceğini belirler; ayrı bir durum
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

**0. Gerçek OpenObserve'ü ayağa kaldır ve API'yi yokla.**

- **0a — kullanıcı:** Docker Desktop kurulur (yönetici yetkisi + yeniden
  başlatma gerektirir, bu yüzden otomatikleştirilemez)
- **0b:** `openobserve/openobserve:v0.92.2` kapsayıcısı başlatılır
- **0c:** ingest, `_search`, `histogram()`, `data_by_time_range` ve
  `status/{id}` uçlarına elle istek atılıp **gerçek yanıt biçimleri
  kaydedilir**; ayrıca `data_by_time_range`'in idempotentliği ölçülür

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
  sayımları şişirir. Uzun zaman aşımı bunu nadirleştiriyor, belirsiz deneme
  sınırı katmerlenmesini engelliyor, ama sıfırlamıyor. Karar bilinçli: **kayıp
  yerine kopya.** İlk gerçek yük testinde kopya oranı ölçülmeli.
- **Yeniden yazma işinin maliyeti** ev ölçeğinde ölçülmedi. 30 günlük veri ~1.5M
  kayıt; gün gün ilerlediği için tek seferde ~50k kayıt işlenecek. Kabul
  edilebilir görünüyor ama ilk gerçek çalıştırmada ölçülmeli.
- **OpenObserve sürüm uyumu**: kullanılan API uçları sürüme bağlı. Kurulum
  betiği sürümü sabitleyecek.
> İki risk **kapandı**:
>
> - `histogram()` çıktı biçimi — uygulama sırası artık gerçek OpenObserve'ü
>   yoklamakla başlıyor (adım 0), sahte sunucu ona göre kalibre edilecek.
> - `data_by_time_range` **idempotentliği** — kurtarma akışı artık buna
>   dayanmıyor. Silme yalnızca aralık gerçekten doluyken çağrılıyor, yani
>   "zaten boş aralığı silme" durumu hiç oluşmuyor (bkz. bölüm 9). Adım 0'da
>   yine de ölçülecek: idempotent çıkarsa sayım adımı ileride sadeleştirilebilir,
>   ama tasarım buna bağlı değil.

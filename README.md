# coredns-lab

DNS tabanlı ağ izleme / filtreleme platformu. `proje-kilavuzu.md` dosyasındaki
adımları izler.

**Bu klasörde tamamlanan fazlar: M0, M1, M2, M3, M3.5.**
Faz 0 (ortam hazırlığı) senin yapacağın kısım — aşağıda test yolu var.

| Faz | Durum | Ne yapar |
|---|---|---|
| M0 — İskelet | ✅ | CoreDNS sarmalayıcı, `forward` ile çalışan DNS sunucusu |
| M1 — querylog | ✅ | Kendi eklentin zincirde, her sorgu konsola |
| M2 — Depolama | ✅ | SQLite'a bloklamayan toplu yazma, paylaşılan durum + olay yayını |
| M3 — Kontrol paneli | ✅ | `http://127.0.0.1:8080` — kartlar, zaman grafiği, canlı akış (SSE), filtreli kayıtlar |
| M3.5 — Kimlik doğrulama | ✅ | Argon2id, oturum çerezi, iki rol, CSRF koruması, denetim kaydı |
| M4 — Kural motoru | ⬜ | sıradaki |

---

## Hızlı başlangıç

Sorgu kayıtları artık OpenObserve'de tutuluyor (bkz.
[docs/openobserve.md](docs/openobserve.md)) — CoreDNS'i çalıştırmadan önce
onu ayağa kaldır:

```powershell
.\tools\openobserve-baslat.ps1
```

Bu betik Docker Desktop'ın çalıştığını kontrol eder, OpenObserve
kapsayıcısını (sabitlenmiş sürüm) başlatır ve gereken kimlik dosyasını
(`openobserve.env`) oluşturur. Docker Desktop hiç kurulu değilse
[docs/openobserve.md](docs/openobserve.md)'deki kurulum adımlarını izle.
**DNS çözümlemesi bu adım atlansa bile çalışır** — OpenObserve kapalıyken
yalnızca kayıt tutma ertelenir (kayıtlar diskte kuyruğa yazılıp servis
dönünce gönderilir), DNS sorguları etkilenmez.

```
go build -o coredns.exe .
coredns.exe -conf Corefile
```

Güvenlik duvarı uyarısı çıkarsa **"Özel ağlar"** kutusunu işaretle.

Sunucu `0.0.0.0:53` dinler; sorgu kayıtları OpenObserve'e (`dns_queries`
stream), cihaz adları ve gizleme listesi ise `data/querylog.db` dosyasına
yazılır. Çalışma-zamanı verisi (`data/`), kaynak kodu ve ikili dosyalarla
karışmasın diye ayrı tutulur.

### Faz 0'ı bitirmeden test etmek

Port 53 doluysa veya güvenlik duvarı kuralları henüz yoksa:

```
coredns.exe -conf Corefile.test
```

Bu, `127.0.0.1:15353` dinler ve `test.db` dosyasına yazar — gerçek ölçümleri
kirletmez.

Sorgu at:

```
go run ./tools/dnsprobe -server 127.0.0.1:15353 instagram.com
```

Veritabanını kontrol et:

```
go run ./tools/dbcheck -db test.db
```

> **Not:** Windows'un `nslookup -port=15353 ...` biçimi bu makinede yanıt
> vermedi (standart port dışı sorgularda güvenilir değil). Port 53'te normal
> `nslookup instagram.com 127.0.0.1` sorunsuz çalışır; standart dışı portlar
> için `tools/dnsprobe` kullan.

---

## Faz 0'dan sonra doğrulama sırası

1. **Port 53:** `netstat -ano -p UDP | findstr /C:":53 "` → ideal olarak boş.
   Windows'ta ICS (`SharedAccess`) servisi `0.0.0.0:53`'ü tutuyorsa servisi
   durdurmak **gerekmiyor**: `bind` ile joker yerine PC'nin kendi adresine
   bağlan, belirli adrese bağlı soket jokerden öncelikli olduğu için paketler
   bize düşer. (`findstr` boşluğu ayrı arama terimi sayar, `/C:` şart.)
2. `coredns.exe -conf Corefile` çalıştır → `.:53 on <PC-IP>` satırını gör
3. Yeni terminalde: `nslookup instagram.com 127.0.0.1` → IP dönmeli
4. CoreDNS penceresinde `[INFO] plugin/querylog: ...` satırı akmalı
5. Telefondan bir site aç → satırlar telefonun IP'siyle akmalı (M1 bitti kriteri)
6. `go run ./tools/dbcheck` → telefondan gelen kayıtlar görünmeli (M2 bitti
   kriteri; OpenObserve kapsayıcısının çalışıyor olması gerekir, bkz.
   [docs/openobserve.md](docs/openobserve.md))

Sorgu kayıtları artık OpenObserve'de tutulduğu için `data/querylog.db`'yi DB
Browser for SQLite ile açmak onları göstermez (o dosya artık yalnızca cihaz
adlarını ve gizleme listesini tutuyor). Kayıtlara bakmak için ya
`go run ./tools/dbcheck` kullan ya da OpenObserve'in kendi web arayüzü
(bkz. [docs/openobserve.md, bölüm 5](docs/openobserve.md)).

---

## Corefile ayarları

```
.:53 {
    bind Wi-Fi 127.0.0.1   # arayuz adi; joker degil, ICS ile cakismayi onler

    querylog {
        dsn     data/querylog.db   # veritabanı dosyası
        buffer  8192          # bloklamayan kuyruk kapasitesi
        batch   256           # kaç kayıtta bir toplu yazılsın
        flush   500ms         # batch dolmasa da bu sürede yazılsın
        console on            # konsola satır basılsın mı (off ile sustur)
    }

    forward . 1.1.1.1 8.8.8.8
    errors
}
```

Kısa biçim de geçerli: `querylog` (tüm varsayılanlar) veya `querylog kayit.db`.

`cache` bilerek eklenmedi — önbellekten karşılanan sorgular loga düşmez, bu
aşamada her sorgunun görünmesi gerekiyor.

---

## Mimari — hangi dosya ne yapıyor

```
main.go                     Eklenti sırasına querylog'u ekler (cache'ten önce), coremain.Run()
Corefile                    Port 53, üretim yapılandırması
Corefile.test               Port 15353, yerel doğrulama

querylog/querylog.go        ServeDNS + recorder deseni (cevabı yakalar)
querylog/setup.go           Corefile ayrıştırma, sink'i başlatır/durdurur
querylog/sink.go            Bloklamayan kuyruk + arka planda toplu yazıcı

storage/schema.sql          Tablo tanımları (binary'ye gömülü)
storage/store.go            SQLite katmanı: Open / WriteBatch / Query / Stats / Devices

internal/state/state.go     Tek örnekli paylaşılan durum (sync.Once)
internal/state/bus.go       EventBus — M3'teki SSE canlı akışı bunu kullanacak
```

### Kritik tasarım kararları

**`ServeDNS` içinde asla `db.Exec` yok.** Kayıt tamponlu bir kanala bırakılır
(`Push`, `select`+`default` ile asla bloklamaz), arka plandaki goroutine 256
kayıtta veya 500 ms'de bir toplu yazar. Kuyruk dolarsa kayıt düşürülür ve
sayaç artar — birkaç kayıt kaybetmek DNS'i yavaşlatmaktan iyidir.

**Zaman damgaları UTC yazılır.** SQLite'ta `datetime('now')` da UTC döndürür;
M8'deki SNI korelasyon sorgusunun doğru çalışması buna bağlı. Okuma tarafında
yerel saate çevrilir.

**`PRAGMA journal_mode=WAL`.** Yazma okumaları bloklamaz; M3'te panel canlı
akış yaparken veritabanı kilitlenmez.

**`decision` sütunu şimdiden `allow` yazılıyor.** M4'te `dnsfilter` bunu
`block` ile ezecek. Şema baştan geniş kuruldu (`profile`, `service`,
`base_domain`, `rule_id`), sonradan migration yazmak gerekmeyecek.

**Kapanış:** Ctrl+C ile durdurulduğunda kuyrukta kalanlar diske dökülür.
Süreç zorla öldürülürse (Task Manager / `Stop-Process -Force`) son `flush`
aralığı kadar kayıt kaybolabilir — veritabanı bozulmaz, WAL kurtarır.

---

## Testler

```
go test ./...
```

51 test, beş pakette. Kapsanan davranışlar:

**Depolama ve ölçüm** (`storage`, `querylog`, `internal/state` — 17 test)

- Şema oluşuyor, WAL etkinleşiyor
- Yazılan kayıt aynı şekilde geri okunuyor (zaman dilimi dahil)
- `Query` filtreleri ve sıralama
- `Stats` / `Devices` sayımları
- **`Push` kuyruk doluyken bloklamıyor** (DNS yolunun kilitlenmemesi)
- **`EventBus.Publish` yavaş abone yüzünden bloklamıyor**
- Kapanışta kalan kayıtlar diske dökülüyor

**Panel uçları** (`controlpanel` — 13 test)

- Filtreler, sayfalama, cihaz adı atama, SSE akışı, hazır olmayan veritabanı

**Kimlik doğrulama** (`auth` — 21 test)

- Argon2id doğrulaması, aynı parolanın farklı hash üretmesi (tuz)
- Parola ve kullanıcı adı politikaları
- Kullanıcı yaşam döngüsü, son yöneticinin silinememesi
- Oturum yaşam döngüsü, süresi dolmuş oturumun reddi, kullanıcı silinince
  oturumlarının da silinmesi
- CSRF başlığı olmadan yazma reddi, rol kontrolü, denetim kaydı, kaba kuvvet
  kısıtı
- **Parola değiştirme:** yanlış mevcut parola reddi, politika uygulanması,
  diğer oturumların kapanıp değişikliği yapan oturumun korunması

---

## Ekstra araçlar (kılavuzda yok, hata ayıklama için)

| Araç | Ne işe yarar |
|---|---|
| `go run ./tools/dnsprobe -server 127.0.0.1:53 <alan-adi>` | Port belirterek sorgu atar; `-n`/`-c` ile yük testi ve gecikme özeti |
| `go run ./tools/dbcheck -db data/querylog.db` | Veritabanını komut satırından okur (DB Browser alternatifi) |
| `go run ./tools/dbcheck -checkpoint` | WAL'ı ana dosyaya işler — harici görüntüleyicilerle bakmadan önce çalıştır (bkz. [docs/veritabanina-bakmak.md](docs/veritabanina-bakmak.md)) |

Ölçülen (127.0.0.1:15353, 8 eşzamanlı, 300 sorgu):
`602 sorgu/sn, ortanca 12.7 ms, p95 15.3 ms, 0 kayıt düşürüldü` —
gecikme tamamen üst sunucuya (1.1.1.1) gitme süresi, yazma katmanı eklemiyor.

---

## Kontrol paneli

Sunucu çalışırken **http://127.0.0.1:8080** adresini aç.

Panel kimlik doğrulaması ister (M3.5), ama varsayılan olarak yine de yalnızca
bu makineden erişilebilir. Adresi `Corefile`'daki `controlpanel` satırından
değiştirebilirsin — **ama önce TLS gerekir:** panel düz HTTP konuşuyor, ağa
açarsan parolalar ağ üzerinde açık gider.

- **Panel sekmesi:** dört metrik kartı, zaman içinde sorgu grafiği (pencereye
  göre 5dk/15dk/1s/6s dilimler), en çok sorulan alan adları, canlı akış (SSE),
  cihaz listesi
- **Kayıtlar sekmesi:** cihaz (IP veya ad), alan adı araması, karar ve serbest
  tarih aralığı filtreleri, sayfalama
- Cihazlara ad verilebilir; tablodaki cihaz hücresine tıklamak o cihaza süzer
- `Tip` ve `Sonuç` sütunlarındaki `?` işaretleri açıklamayı gösterir; metinler
  `schema.sql`'deki referans tablolarından gelir

Ayrıntı: [docs/m2-m3.md](docs/m2-m3.md)

## Giriş ve kullanıcılar

Panel ilk açıldığında bir **kurulum ekranı** çıkar: oluşturduğun ilk hesap
yönetici olur. Sonrasında serbest kayıt kapanır, yeni kullanıcıları panelin
**Kullanıcılar** sekmesinden yönetici ekler.

| Rol | Yapabildikleri |
|---|---|
| `yonetici` | Her şey: panel, kayıtlar, cihaza ad verme, kullanıcı yönetimi, denetim kaydı |
| `izleyici` | Yalnızca görüntüleme; hiçbir yazma işlemi yapamaz |

Parolalar **Argon2id** ile saklanır (64 MB bellek, 3 geçiş, rastgele tuz).
Kimlik bilgileri `data/auth.db` dosyasında, ölçüm veritabanından ayrı durur.

Parolanı değiştirmek için başlık çubuğundaki **Parola** düğmesini kullan; her
rol kendi parolasını değiştirebilir. Mevcut parola sorulur ve değişiklikten
sonra **diğer cihazlardaki oturumların kapanır** — işlemi yaptığın oturum açık
kalır.

Yönetici başkasının parolasını değiştiremez; bu bilinçli bir sınır. Böyle bir
yetki, yöneticinin bir hesabı devralıp o kişinin adıyla işlem yapmasına izin
verirdi ve denetim kaydı yanlış kişiyi gösterirdi.

Parolanı tamamen unutursan `data/auth.db` dosyasını sil — panel yeniden kurulum
ekranıyla açılır. Ölçüm verisi etkilenmez, ama tüm hesaplar ve denetim kaydı
gider.

Ayrıntı: [docs/m3-m35.md](docs/m3-m35.md)

## Ağ katmanında zorlama

DNS filtresi yalnızca **kendisine sorulan** sorguları görebilir. Bir cihaz bu
sunucuyu tamamen atlayıp başka bir DNS sunucusuna (şifreli ya da düz) giderse,
o cihazın trafiği görünürlüğün dışında kalır — panel `sifreli_dns`
kategorisiyle bu denemeleri **gösterir** ("Şifreli DNS denemesi" kartı), ama
DNS kuralları tek başına bunu **engelleyemez**. Gerçek zorlama, ağ
topolojisine göre üç seviyede mümkün:

1. **Linux tabanlı bir router (tam zorlama).** Router'ın kendisi bir güvenlik
   duvarı kuralıyla, LAN'dan çıkan TÜM 53/853 (DoT) ve bilinen DoH uç
   noktalarına giden 443 trafiğini bu sunucuya yönlendirir/keser. Cihazlar
   hangi DNS ayarını seçerse seçsin atlayamaz. En güvenilir ama en çok kurulum
   gerektiren seçenek.
2. **Tüketici router'ı (kısmi zorlama).** Çoğu ev router'ı yalnızca "LAN'a
   dağıtılan DNS sunucusu" ayarını değiştirebilir, güvenlik duvarı kuralı
   yazamaz — bilinçli bir cihaz (elle "Özel DNS" girilerek) yine de atlayabilir.
   Router'ın **DHCP DNS** ayarını bu makinenin IP'sine çevirmek çoğu cihazı
   (varsayılan ayarlarını değiştirmeyenleri) kapsar, hepsini değil.
3. **Windows ICS (bu makine router gibi davranırsa).** Diğer cihazlar zaten bu
   makineden IP alıyorsa (İnternet Bağlantısı Paylaşımı), dağıtılan DNS zaten
   bu sunucu olur — ek bir yapılandırma gerekmez, ama ICS'in kendisi ayrı bir
   kurulum konusu, bu depoda ele alınmıyor.

**Uyarı — Cloudflare'ı (ya da başka bir CDN'i) toptan engelleme:**
`cloudflare-dns.com` gibi DoH uç noktaları, Cloudflare'ın **paylaşılan CDN IP
aralığında** barınır — aynı aralıkta alakasız binlerce site de var. IP
aralığını engellemek DoH'u değil, o aralıktaki her şeyi kırar. `sifreli_dns`
kategorisi bu yüzden **isim tabanlı** (yalnızca bilinen DoH/DoT uç nokta
adları), IP aralığı değil — bkz. `storage/kategoriler.json`.

## Windows servisi olarak çalıştırma (M9)

Bugüne kadarki tek başlatma yöntemi elle (`coredns-lab.exe -conf Corefile`)
çalıştırmaktı — bilgisayar yeniden başlarsa ya da işlem çökerse filtreleme
sessizce durur, kendiliğinden geri gelmez.

```powershell
# YÖNETİCİ olarak açılmış bir PowerShell'de, önce NSSM kurulu olmalı
# (winget install NSSM.NSSM ya da https://nssm.cc/download):
.\tools\windows-servis-kur.ps1
```

Bu betik `coredns-lab.exe`'yi NSSM üzerinden bir Windows servisi olarak
kaydeder: Windows açılışta otomatik başlar, çökerse birkaç saniye içinde
yeniden başlatılır, `console on` çıktısı `data\servis-loglari\` altına
döner (10 MB'ı aşınca eskisi `.old`'a taşınır). Elle çalışan bir süreç
varsa betik onu **kendisi durdurmaz** — port/arayüz çakışmasını önlemek
için önce durdurmanı isteyip son adımı sana bırakır. Kaldırmak için
`.\tools\windows-servis-kur.ps1 -Kaldir`.

## Sıradaki: M4 — kural motoru

`dnsfilter` eklentisi, `decision` ve `rule_id` sütunları dolmaya başlayacak.
Altyapı hazır: şema geniş kuruldu, `Stats` engelleme sayımlarını zaten yapıyor,
panel renkli karar etiketlerini zaten çiziyor.

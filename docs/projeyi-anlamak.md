# Projeyi Anlamak — Ne Yaptık, Neden Öyle Yaptık

Bu belge kodun **ne yaptığını** değil, **neden öyle olduğunu** anlatır. Her
adımda hangi kararı neye dayanarak verdiğimiz, hangi alternatifi neden
elediğimiz yazılı. Projeyi savunurken veya aylar sonra geri döndüğünde
buradan hatırlarsın.

Kaynak plan: Masaüstündeki `proje-kilavuzu.md`. Bu belge o planın *uygulanmış*
hâlidir — plandan saptığımız yerler ve sapma gerekçeleri de burada.

---

## 1. Proje ne yapıyor

Kendi bilgisayarını ağın DNS sunucusuna dönüştürüyorsun. Ağdaki cihazlar
(telefon, tablet, başka PC'ler) isim çözümlemek için sana soruyor; sen hem
cevabı veriyorsun hem de **kim, ne zaman, hangi isme gitmek istedi, hangi IP
döndü** bilgisini kaydediyorsun.

Bugün geldiği nokta: izleme çalışıyor. Yol haritasının devamında kural motoru
(engelleme), cihaz profilleri, zamanlama, şifreli DNS baypaslarını engelleme
ve DNS kayıtlarını gerçek TLS bağlantılarıyla doğrulama var.

### Ne yapamaz — baştan bilinmesi gerekenler

- **DNS sorgusu ≠ ziyaret.** Bir ismin çözülmesi o sayfanın açıldığını
  kanıtlamaz. Sekme önizlemesi, bağlantı öncesi hazırlık, arka plan yenilemesi
  de sorgu üretir.
- **Şifreli DNS baypas eder.** Cihaz DoH/DoT kullanırsa veya iCloud Özel
  Aktarma açıksa sorgular sana hiç gelmez. Ölçümde bunun kanıtını gördük
  (bölüm 7).
- **İçeriği göremez.** DNS sadece hangi ismin sorulduğunu söyler; o siteden ne
  indirildiğini değil.
- **Cihaz kimliği IP'ye dayanır.** DHCP ile IP değişirse aynı cihaz farklı
  görünür.

---

## 2. Neden CoreDNS, neden kütüphane olarak

Sıfırdan DNS sunucusu yazmak, protokolün kendisiyle uğraşmak demek: mesaj
ayrıştırma, yeniden deneme, EDNS, kesme (truncation), üst sunucu yönetimi.
Bunların hiçbiri projenin araştırma konusu değil. CoreDNS bu işi zaten
yapıyor ve **eklenti mimarisi** sunuyor.

Ama CoreDNS'i hazır bir program olarak *kullanmıyoruz* — **kütüphane olarak
gömüyoruz**. [main.go](../main.go) sadece iki şey yapar: kendi eklentimizi
kaydettirir ve `coremain.Run()` çağırır. Çıkan `coredns.exe`, içinde bizim
kodumuz olan bir CoreDNS'tir.

### Eklenti zinciri kavramı

CoreDNS'te bir sorgu, eklentilerden oluşan bir **zincirden** geçer. Her
eklenti ya cevabı kendisi üretir ya da bir sonrakine devreder:

```
sorgu --> querylog --> cache --> ... --> forward --> ust sunucu
              |                              |
              +---- cevap geri donerken -----+
```

**Kritik nokta:** Corefile'daki satır sırası bu zinciri belirlemez. Gerçek
sıra CoreDNS'in içindeki sabit `dnsserver.Directives` listesindedir; Corefile
yalnızca hangilerinin *etkin* olacağını söyler. Kendi eklentimiz o listede
olmadığı için [main.go:34-43](../main.go#L34-L43) içindeki `init()` ile elle
ekliyoruz.

**querylog neden `cache`'ten önce:** `cache` bir cevabı önbellekten
döndürdüğünde isteği aşağı hiç göndermez. `querylog` sonra gelseydi
önbellekten karşılanan sorguları hiç görmezdik. Bu sıralama sayesinde ileride
`cache` eklesek bile kayıt kaybı olmaz.

Normalde bu sırayı değiştirmek için CoreDNS'i fork'layıp `plugin.cfg`
düzenlemek ve `make` ile derlemek gerekir. Windows'ta `make` olmadığı için
`init()` yöntemi seçildi.

---

## 3. Kronoloji — hangi adımda ne yapıldı

### M0 — İskelet

**Amaç:** Çalışan bir DNS sunucusu, henüz kendi mantığı olmadan.

Yapılanlar: modül oluşturuldu (`github.com/aydemirbrkay/coredns-lab` — bu yol
GitHub deposunun adresiyle aynı olmak zorunda, yoksa `go get` çalışmaz),
CoreDNS bağımlılığı eklendi, `main.go` ve `Corefile` yazıldı.

`Corefile`'da `forward . 1.1.1.1 8.8.8.8` var: gelen sorguları üst
sunuculara iletiyoruz. `errors` eklentisi hataları basıyor. `log` **bilerek
yok** — kendi `querylog`'umuz zaten satır basacak, ikisi birden olsa her sorgu
iki kez görünürdü.

### M1 — querylog eklentisi

**Amaç:** Her sorguyu konsola basmak.

Buradaki asıl teknik problem şu: **eklenti cevabı göremez.** `ServeDNS`
çağrıldığında elinde sadece *soru* vardır; cevabı aşağıdaki eklenti (`forward`)
üretir ve doğrudan istemciye yazar.

Çözüm **recorder deseni**: gerçek `ResponseWriter`'ı kendi sarmalayıcımızın
içine koyup zincire onu gönderiyoruz
([querylog.go:97-105](../querylog/querylog.go#L97-L105)). `forward` cevabı
yazmaya çalıştığında önce bizim `WriteMsg`'imize uğruyor; biz bir kopyasını
saklayıp gerçek yazıcıya devrediyoruz. Gömülü alan (`dns.ResponseWriter`)
sayesinde diğer tüm metotlar otomatik devralınıyor, sadece `WriteMsg`
değiştiriliyor.

İkinci incelik: bazı eklentiler cevabı yazıp yine de `RcodeSuccess` döndürür.
Gerçek sonuç mesajın kendisindedir, o yüzden
[querylog.go:64-66](../querylog/querylog.go#L64-L66) `rcode`'u yakalanan
mesajdan okur.

### M2 — Durum ve depolama katmanı

**Amaç:** Kayıtları kalıcı hâle getirmek.

Üç ayrı tasarım kararı bu fazda verildi:

**a) Neden ayrı `internal/state` paketi.** Veritabanı bağlantısı ve olay
yayını birden fazla eklenti tarafından kullanılacak (`querylog` yazar,
ileride `controlpanel` okur). `sync.Once` ile tek örnek kuruluyor; hangi
eklenti önce yüklenirse yüklensin tek bağlantı açılıyor.

**b) Neden `Sink` — altın kural: `ServeDNS` içinde asla `db.Exec` yok.**
DNS gecikmeye çok duyarlı; bir SQLite yazması onlarca milisaniye sürebilir.
Kayıt tamponlu bir kanala bırakılıyor, arka plandaki goroutine 256 kayıtta
veya 500 ms'de bir toplu yazıyor. `Push` içinde `select` + `default` var
([sink.go:62-67](../querylog/sink.go#L62-L67)): kuyruk doluysa kayıt düşer ama
**asla bloklamaz**. Birkaç kayıt kaybetmek, DNS'i yavaşlatmaktan iyidir.

Toplu yazmanın sebebi: SQLite her transaction sonunda diske `fsync` eder. 256
kaydı tek transaction'da yazmak, 256 ayrı transaction'dan kat kat hızlıdır.

**c) Neden WAL modu.** `PRAGMA journal_mode=WAL` ile yazma işlemi okumaları
bloklamaz. İleride panel canlı akış yaparken veritabanı kilitlenmesin diye.

**d) Neden zaman damgaları UTC.** SQLite'ın `datetime('now')` fonksiyonu da
UTC döner. M8'de DNS kayıtlarıyla SNI kayıtlarını zamana göre eşleştireceğiz;
iki taraf aynı zaman ekseninde olmalı. Gösterim tarafında yerel saate
çevriliyor ([store.go:384-391](../storage/store.go#L384-L391)).

**e) Neden şema baştan geniş.** `decision`, `rule_id`, `profile`, `service`,
`base_domain`, `client_name` sütunları şimdi boş; M4-M5'te dolacak. Şimdi
eklendikleri için sonradan veritabanı göçü (migration) yazmak gerekmeyecek.

### Faz 0 — Ortam hazırlığı

Kılavuz bunu en başa koyar ve haklıdır: **ortam hazır değilken kod yazarsan,
ortam hatasını kod hatası sanıp saatlerce yanlış yerde ararsın.** Bizde tam
olarak bu risk gerçekleşecekti.

Yapılanlar ve gerekçeleri:

**Güvenlik duvarı kuralları (UDP/TCP 53, TCP 8080, Private profil).**
Kritik incelik: **loopback trafiği güvenlik duvarına hiç uğramaz.**
`127.0.0.1` üzerinden yapılan testler kural olmadan da çalışır. Telefondan
gelen paket ise ağ kartından girer ve Windows Defender onu **sessizce düşürür**
— hata mesajı yok, log'da satır yok. "Kodum çalışmıyor" sanılacak klasik nokta
budur.

İkinci incelik: uygulama çalışırken çıkan "izin ver" penceresi kuralı **exe
yoluna** bağlar. `go run` her seferinde geçici bir klasöre derlediği için o
kural bir sonraki çalıştırmada işe yaramaz. Bu yüzden porta bağlı kalıcı
kurallar elle eklendi.

**Uyku kapatıldı.** PC uyursa telefonun DNS'i gider, yani telefonun interneti
kesilir. Ölçüm ortasında bu yaşanırsa sorun telefonda aranır.

**Port 53 — kılavuzdan saptığımız yer.** Kılavuz "portu tutan servisi durdur"
der. Bizde portu Windows ICS (`SharedAccess`) tutuyordu, ama o servis Hyper-V
"Default Switch" NAT'ını da besliyor ve makinede WSL2 kurulu. Sistem servisini
kalıcı devre dışı bırakmak yerine **daha iyi bir çözüm bulundu:**

Joker adres (`0.0.0.0`) yerine belirli adrese bağlanmak. Windows'ta belirli
adrese bağlı soket, joker sokete göre önceliklidir; paket kesin bize düşer.
Deneyle doğrulandı: ICS çalışırken bile sorgu bizim sunucumuza geldi. Sonradan
`bind Wi-Fi` biçimine çevrildi — arayüz adı verilince CoreDNS adresleri kendisi
buluyor, DHCP ile IP değişse de çalışıyor ve yapılandırmada makineye özel
adres durmuyor.

**Modem adımları uygulanamadı.** Kılavuz ev modemi varsayıyor (DHCP
rezervasyonu, IPv6 kapatma, DoT engelleme). Ölçüm kurumsal bir Wi-Fi ağında
yapıldı, modem paneline erişim yok. Sonuçları: PC'nin IP'si DHCP'ye bağımlı
kaldı (tek günlük ölçüm için kabul edilebilir), IPv6 zaten dağıtılmıyordu
(kontrol edildi), DoT engelleme M7'ye bırakıldı.

**Telefon tarafı — iPhone'da statik IP gerekmedi.** Android statik IP
zorunlu kılar; iOS ise IP'yi DHCP'de bırakıp yalnızca DNS'i elle ezmeye izin
verir. Kurumsal ağda elle IP vermek çakışma riski taşıdığı için bu daha
güvenli oldu.

### Faz 0 sonrası — bugün eklenenler

| Değişiklik | Gerekçe |
|---|---|
| `bind Wi-Fi 127.0.0.1` | ICS çakışması + yapılandırmada makineye özel adres durmasın |
| `dbcheck -checkpoint` | WAL'ı ana dosyaya işler; ham okuyan görüntüleyiciler aksi hâlde eksik veri gösteriyor |
| `ref_qtype` / `ref_rcode` / `v_sorgular` | Kısaltmaların açıklaması veritabanının içinde dursun; aynı metinler M3 panelini de besleyecek |
| Gizlilik temizliği | Depo GitHub'a gönderildi; iç adresler ve yerel yollar çıkarıldı |
| `docs/` | Bu belgeler |

---

## 4. Bir sorgunun yolculuğu

```
1. Telefon "www.ornek.com A?" diye UDP 53'e sorar
2. Windows guvenlik duvari: kural var mi? (yoksa paket sessizce duser)
3. CoreDNS soketi alir -- Wi-Fi arayuzunun adresine bagli soket
4. Zincir baslar: querylog.ServeDNS
     - start = time.Now()
     - gercek ResponseWriter'i recorder'a sarar
     - plugin.NextOrFailure ile zinciri asagi cagirir
5. forward sorguyu ust sunucuya (1.1.1.1 / 8.8.8.8) yollar
6. Cevap doner, forward recorder.WriteMsg cagirir
     - recorder mesajin kopyasini saklar
     - gercek yaziciya devreder -> cevap telefona gider
7. Kontrol querylog'a doner:
     - latency hesaplanir
     - recorder.msg icinden A/AAAA kayitlari cikarilir
     - konsola satir basilir (console on ise)
     - Sink.Push ile olay kuyruga birakilir  <-- BLOKLAMAZ
8. Arka plan goroutine:
     - EventBus'a yayinlar (M3'teki canli akis icin)
     - 256 kayit veya 500 ms -> tek transaction'da SQLite'a yazar
```

Dikkat: **7. adımda telefon cevabını çoktan almıştır.** Kayıt işi DNS
yolunun dışındadır.

---

## 5. Dosya dosya

| Dosya | Görevi |
|---|---|
| [main.go](../main.go) | Eklenti sırasına `querylog`'u ekler (cache'ten önce), `coremain.Run()` |
| [Corefile](../Corefile) | Üretim yapılandırması: port 53, bind, querylog ayarları, forward |
| [Corefile.test](../Corefile.test) | Port 15353, ayrı veritabanı — gerçek ölçümü kirletmeden test |
| [querylog/querylog.go](../querylog/querylog.go) | `ServeDNS` + recorder deseni |
| [querylog/setup.go](../querylog/setup.go) | Corefile ayrıştırma, sink'i başlatır/durdurur |
| [querylog/sink.go](../querylog/sink.go) | Bloklamayan kuyruk + arka planda toplu yazıcı |
| [storage/schema.sql](../storage/schema.sql) | Tablolar, referans tabloları, `v_sorgular` görünümü |
| [storage/store.go](../storage/store.go) | SQLite katmanı: `Open` / `WriteBatch` / `Query` / `Stats` / `Devices` |
| [internal/state/state.go](../internal/state/state.go) | Tek örnekli paylaşılan durum (`sync.Once`) |
| [internal/state/bus.go](../internal/state/bus.go) | `EventBus` — M3'teki canlı akış bunu kullanacak |
| [tools/dnsprobe](../tools/dnsprobe) | Port belirterek sorgu atar, yük testi ve gecikme ölçümü |
| [tools/dbcheck](../tools/dbcheck) | Veritabanını komut satırından okur, `-checkpoint` |

---

## 6. Kritik tasarım kararları — tek bakışta

| Karar | Neden |
|---|---|
| `ServeDNS` içinde asla `db.Exec` | DNS gecikmeye duyarlı; yazma onlarca ms sürebilir |
| `Push` asla bloklamaz, gerekirse kayıt düşürür | Birkaç kayıt kaybetmek DNS'i yavaşlatmaktan iyi |
| Toplu yazma (256 / 500 ms) | SQLite her transaction'da `fsync` eder |
| `querylog` zincirde `cache`'ten önce | Önbellekten karşılanan sorgular da kaydedilsin |
| Zaman damgaları UTC | M8'deki SNI korelasyonu aynı zaman eksenini gerektiriyor |
| Şema baştan geniş | Sonradan migration yazmamak için |
| `bind` jokerle değil arayüz adıyla | ICS çakışması + taşınabilirlik + gizlilik |
| Açıklamalar veritabanında (`ref_*`) | Tek kaynak: hem ham tablo hem panel aynı metni kullansın |
| Kapanışta veritabanı **kapatılmıyor** | CoreDNS yeniden yüklendiğinde aynı bağlantı kullanılacak |

---

## 7. Ölçümden öğrendiklerimiz

İlk gerçek ölçüm: bir iPhone, kurumsal Wi-Fi, birkaç saatlik normal kullanım.
**784 kayıt, 0 düşürülen, 0 hatalı.**

**a) Trafiğin çok küçük kısmı bilinçli gezinme.** Kullanıcının bilerek
gittiği siteler (bir e-ticaret sitesi, birkaç alışveriş sayfası) toplamın
küçük bir dilimi. Geri kalanı uygulamaların arka plan trafiği (Instagram,
WhatsApp, Snapchat, YouTube), telemetri (`app-measurement.com`,
`stats.g.doubleclick.net`, `connect.facebook.net`, `clarity.ms`) ve işletim
sistemi altyapısı (`captive.apple.com`, `ocsp2.apple.com`). **DNS tabanlı
filtrelemenin asıl hedefi bu telemetri katmanı** — projenin "neden gerekli"
gerekçesi buradan çıkıyor.

**b) Her isim iki kez sorulur.** Apple cihazlar her isim için `A` ve `HTTPS`
(tip 65) sorgularını birlikte gönderir. Ham sorgu sayısı, çözülen gerçek isim
sayısının yaklaşık iki katıdır. İstatistik verirken bu ayrım belirtilmeli.

**c) Baypas yolları veride görünür hâlde.** İki alan adı bunun kanıtı:
- `mask.icloud.com` — iCloud Özel Aktarma giriş noktası. Etkinken Safari
  trafiği Apple'ın rölesinden geçer ve kayıtlarımızda görünmez.
- `_dns.resolver.arpa` — iOS'un DDR sorgusu (RFC 9462): "yerel çözümleyicinin
  şifreli bir sürümü var mı?" Cevap verseydik telefon DoH/DoT'a terfi eder ve
  düz DNS kaydımız biterdi. `NXDOMAIN` döndüğümüz için düz DNS'te kaldı.

Bu ikisi, "DNS tabanlı kontrol neden tek başına yetmez" sorusunun somut
cevabıdır ve raporun sınırlılıklar bölümünün gövdesidir.

**d) Ölçüm ortamı tip-65 sorgularını kısıtlıyor.** 784 sorgunun %28'i 1
saniyeden uzun sürdü ve hepsi `HTTPS` tipiydi. Deneyle doğrulandı: aynı
sorguları PC'den doğrudan attığımızda `A` sorguları 12 ms'de dönerken,
tekrarlanan `HTTPS` sorguları hem `1.1.1.1`'de hem `8.8.8.8`'de zaman aşımına
uğradı. Yani sebep tek bir üst sunucu değil, ağın kendisi. **Kod kaynaklı
değil** — ama gecikme istatistikleri sunarken sorgu tipine göre ayrıştırmak
gerekiyor.

**e) IP kaydetmenin yan faydası.** Facebook ve Google içeriklerinin döndüğü
adresler Türk Telekom aralığındaydı; yani içerik yurt dışından değil, ISP
içine yerleştirilmiş önbellek sunucularından geliyor.

---

## 8. Anlaman gereken kavramlar

**Eklenti zinciri / Directives.** Bölüm 2. Corefile sırası ≠ zincir sırası.

**qtype / rcode.** `qtype` ne sorulduğu, `rcode` ne cevap geldiği. Ayrıntı:
[sorgu-tipleri-ve-sonuc-kodlari.md](sorgu-tipleri-ve-sonuc-kodlari.md).

**NODATA.** `NOERROR` + boş cevap = "isim var ama o tipte kayıt yok". Ayrı bir
sonuç kodu değildir. `NXDOMAIN` ise ismin kendisinin olmaması — tamamen farklı.

**SVCB / HTTPS (tip 64 / 65).** Bağlantı öncesi yetenek sorgusu: HTTP/3
desteği, ECH yapılandırması, IP ipuçları. `A`/`AAAA` kaydı taşımaz, bu yüzden
log'da cevap listesi boş görünür — **hata değil**.

**WAL.** Yeni kayıtlar önce `-wal` dosyasına yazılır, ana dosyaya sonra
işlenir. Ayrıntı: [veritabanina-bakmak.md](veritabanina-bakmak.md).

**DDR (RFC 9462).** İstemcinin, yerel çözümleyicinin şifreli sürümünü keşfetme
mekanizması. Bizim için bir baypas riski.

**iCloud Özel Aktarma.** Apple'ın DNS + trafiği kendi rölesinden geçiren
özelliği. Etkinken ölçüm delinir.

---

## 9. Sırada ne var

| Faz | Konu | Hazır olan altyapı |
|---|---|---|
| **M3** | Kontrol paneli (salt okunur) | `state.Store()` sorguları, `state.Bus()` canlı akışı, `Store.Query()` filtreleri, `ref_*` tabloları |
| M4 | Kural motoru — `decision` ve `rule_id` dolacak | Şema hazır, `Stats()` zaten sayıyor |
| M5 | Servis grupları ve cihaz profilleri | `profile`, `service`, `client_name` sütunları hazır |
| M6 | Zamanlama | — |
| M7 | Bypass engelleme (DoH/DoT sağlayıcıları) | Ölçümde baypas yolları tespit edildi |
| M8 | SNI doğrulama | `sni_events` tablosu hazır, UTC zaman ekseni hazır |
| M9 | Servis kurulumu ve veri saklama | — |
| M10 | Tarayıcı karşılaştırma deneyi | Ölçüm sırasında `cache` kapatılmalı |
| M11 | SNI proxy yönlendirme (bonus) | — |

M3'ün gereksinimleri `proje-kilavuzu.md` içinde güncellendi: okunabilir sütun
başlıkları, yatay kaydırma, yerel saat, `?` ipuçları (`/api/reference` ucundan)
ve boş cevabın hata olmadığını belli eden gösterim.

---

## 10. Çalıştırma ve doğrulama

```
go build -o coredns.exe .
coredns.exe -conf Corefile
```

Açılışta `.:53 on <arayuz-adresi>` satırlarını görmelisin. Test:

```
go run ./tools/dnsprobe -server 127.0.0.1:53 example.com
go run ./tools/dbcheck -limit 20
go run ./tools/dbcheck -checkpoint      # harici goruntuleyiciyle bakmadan once
go test ./...
```

Ölçümü kirletmeden denemek için `Corefile.test` (port 15353, ayrı veritabanı).

Ortam hazırlığında bir sorun çıkarsa sırayla kontrol et: güvenlik duvarı
kuralı var mı → port 53'ü kim tutuyor → telefonun DNS ayarı doğru mu → Özel
Aktarma kapalı mı → telefon PC'ye ulaşabiliyor mu.

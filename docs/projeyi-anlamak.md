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

## 1b. Mimari ilke güncellemesi: "tek süreç, dış bağımlılık yok" artık literal doğru değil

Bu belgenin M0-M3 anlattığı dönemde proje **tek bir `.exe`** olarak
çalışıyordu: CoreDNS gömülüydü, veritabanı (`querylog.db`, `auth.db`) aynı
makinede düz SQLite dosyasıydı, ağ üzerinden konuştuğu tek şey üst akış DNS
sunucularıydı (`forward`). Ayrı bir servis kurmaya, ayrı bir süreci ayakta
tutmaya gerek yoktu — "tek süreç, dış bağımlılık yok" bu dönemde **gerçekten
doğruydu**.

DNS sorgu ve denetim kayıtlarının OpenObserve'e taşınmasıyla (bkz.
[docs/openobserve.md](openobserve.md) ve tasarım belgesi
[`docs/superpowers/specs/2026-08-20-openobserve-gecisi-design.md`](superpowers/specs/2026-08-20-openobserve-gecisi-design.md))
bu artık **literal olarak doğru değil.** Bağımlılık zinciri şimdi dürüstçe
şu:

```
CoreDNS kayit tutabilsin diye -> OpenObserve kapsayicisi calismali
                               -> Docker Desktop calismali
                               -> WSL2 calismali
```

OpenObserve OSS'in Windows için yayınlanmış bir binary'si yok (doğrulandı,
bkz. tasarım belgesi bölüm 11) — bu yüzden Docker Desktop zorunlu bir
bileşen oldu, "iyi olsa güzel olur"u değil.

**Ama ilkenin *amacı* değişmedi.** "Tek süreç, dış bağımlılık yok"un asıl
kazandırdığı şey hiçbir zaman "başka hiçbir yazılım çalıştırma" değildi;
gerçek kazanım şuydu: **bir parça çökünce sistem veri kaybetmesin ve DNS
durmasın.** Göç bu garantiyi biçim değiştirerek koruyor:

- OpenObserve kapalıyken (Docker Desktop açılmamış, WSL2 henüz ayağa
  kalkmamış, kapsayıcı durmuş) DNS çözümlemesi **hiç etkilenmez** — bu
  zincire hiç girmez, `forward` doğrudan çalışmaya devam eder.
- O sıradaki kayıtlar kaybolmaz: `storage/kuyruk.go`'daki disk kuyruğu
  (spool) onları biriktirir, servis dönünce arka planda gönderir. Bu
  aslında **bugünden daha güvenli**: eski tasarımda SQLite yazması
  başarısız olursa kayıt gerçekten kayboluyordu; kuyruk sayesinde artık
  kaybolmuyor.
- Denetim kaydının kurcalanamazlığı da korunuyor: yerel yalnızca-ekleme
  dosya (`auth.db.denetim.log`) **kalkmadı**, OpenObserve'e giden kopya
  buna eklendi.

Yani doğru okuma şu: **ilke aynı, gerçekleştirme yolu değişti.** Eskiden
"dış bağımlılık yok" biçiminde sağlanan dayanıklılık, şimdi "dış
bağımlılık var ama o bağımlılık kapalıyken de sistem çalışmaya devam
ediyor ve veri kaybetmiyor" biçiminde sağlanıyor. Bu bilerek yapılmış bir
ödünleşim, sessizce geçilmiş bir gerileme değil.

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

### Neden bu sırayla — inşa stratejisi

Sıra keyfi değil. Her adım, bir sonrakinin hata ihtimallerini eleyecek şekilde
seçildi. Projeyi anlatırken en çok sorulacak "neden buradan başladın"
sorusunun cevabı bu bölümdür.

**a) Neden kod değil, önce ortam (Faz 0).**

Ortam hataları **kod hatası gibi görünür**. Somut örnek bizde yaşandı:
güvenlik duvarı kuralı yokken telefondan gelen DNS paketi Windows tarafından
*sessizce* düşürülür — hata mesajı yok, log'da satır yok. Üstelik loopback
trafiği güvenlik duvarına uğramadığı için `127.0.0.1` üzerinden yaptığın
testlerin hepsi geçer. Yani kod doğruyken bile "kodum çalışmıyor" tablosu
oluşur.

Maliyet asimetrisi kararı belirledi: ortam hazırlığı bir saat, yanlış katmanda
hata aramak saatler. Ayrıca ortam bir kez kurulur, kod defalarca değişir.

**b) Neden en küçük çalışan sistemden başlandı (M0).**

M0'da kendi mantığımızdan **hiçbir şey yok** — sadece CoreDNS'i gömüp
`forward` ile çalışan bir sunucu. İşe yaramaz gibi görünür ama uçtan uca
çalışır: gerçek bir sorgu girer, gerçek bir cevap çıkar.

Faydası şu: bundan sonraki her adımda "acaba temel mi bozuk" ihtimali elenmiş
olur. Eğer doğrudan `querylog` yazmakla başlasaydık ve satır çıkmasaydı, hata
CoreDNS'i gömme biçiminde mi, eklenti kaydında mı, eklenti sırasında mı,
ağda mı — ayırt edemezdik. Önce **iskelet yürüsün**, sonra üzerine et
koyulsun.

**c) Neden ikinci adım kalıcılık değil, konsola yazmak (M1).**

M1'de veritabanı yok, sadece `log.Infof` var. Görünürlük kalıcılıktan önce
gelir: eklentinin zincire doğru yerde girip girmediğini ve cevabı yakalayıp
yakalayamadığını **çıplak gözle** doğrulayabilmek gerekiyordu.

Kalıcılık aynı anda eklenseydi, satır çıkmadığında sebep üçe bölünürdü:
eklenti çağrılmıyor mu, cevap yakalanamıyor mu, yazma mı başarısız? Bu yüzden
projenin en zor teknik problemi olan **recorder deseni** (bkz. bölüm 3, M1)
en sade ortamda, tek değişkenle çözüldü.

**d) Neden depolamada önce şema tasarlandı (M2).**

`decision`, `rule_id`, `profile`, `service`, `base_domain`, `client_name`
sütunları M2'de eklendi ama M4-M5'e kadar boş kalacak. "Gerektiğinde
eklerim" denebilirdi; denmedi.

Sebep: SQLite'ta sütun eklemek kolaydır ama **var olan satırları geriye dönük
dolduramazsın**. Ölçüm verisi biriktikçe şema değişikliği ya veri kaybı ya da
tutarsız geçmiş demek. Araştırma projesinde geçmiş veri değerlidir — bugün
topladığın kayıt, M4'te kural motorunu kurarken referans olacak.

**e) Neden performans sonradan değil, baştan mimaride.**

Normalde "önce çalışsın, sonra hızlandırırız" doğru bir yaklaşımdır. Burada
işlemez. `Sink` kuyruğu M2'nin ilk tasarımıdır, sonradan eklenen bir
optimizasyon değil.

Sebep: DNS yolunda bloklama, **ölçümün kendisini bozar**. Yazma işlemi
`ServeDNS` içinde olsaydı, kaydettiğin `latency_ms` değeri kendi yazma
sürenle kirlenirdi — yani ölçüm aracının kendisi ölçümü değiştirirdi. Bu
projede performans bir hız meselesi değil, **doğruluk** meselesidir.

Aynı mantık `EventBus.Publish` için de geçerli: donmuş bir tarayıcı sekmesi
DNS yolunu yavaşlatamasın diye o da bloklamıyor.

**f) Neden `internal/state` henüz tek kullanıcı varken yazıldı.**

Şu an paylaşılan duruma yalnızca `querylog` erişiyor; tek eklenti için
singleton fazladan karmaşıklık gibi durur. Ama M3 (panel) ve M4 (filtre) aynı
veritabanına ve aynı kural setine erişecek. Her biri kendi bağlantısını
açarsa panelden yapılan bir kural değişikliği filtre eklentisine ulaşmaz.

Şimdi yapmak bedava; sonra yapmak, üç eklentinin kurulum sırasını yeniden
düşünmek ve mevcut kodu değiştirmek demek. Karar kuralı: **ileride kesin
gerekecek ve sonradan eklenmesi pahalı olan yapıyı şimdi kur; sadece
"gerekebilir" olanı kurma.**

**g) Neden araçlar (`dnsprobe`, `dbcheck`) erken yazıldı.**

Bu ikisi kılavuzda yok, projeye sonradan eklendi — ama erken eklendi.

Sebep: doğrulama aracın yoksa "çalışıyor mu" sorusuna cevap veremezsin.
Windows'un `nslookup`'ı standart dışı portta güvenilir çalışmadı; DB Browser
kurulu değildi. İkisi de 130 satırın altında ve o günden beri her fazda
tekrar tekrar kullanıldı — port çakışmasını teşhis etmek, üst sunucuların
tip-65 davranışını ölçmek, telefon kaydının diske düştüğünü kanıtlamak hep
bunlarla yapıldı.

**Test edilebilirlik bir özellik değil, ön koşuldur.**

**h) Neden testler M2'de yazıldı, M1'de değil.**

M1'in çıktısı konsol satırıdır — gözle doğrulanır, test yazmak katma değer
üretmez. M2'nin çıktısı ise disk üzerindeki veri ve **eşzamanlılık
davranışıdır**; ikisi de gözle doğrulanamaz.

"Kuyruk doluyken `Push` bloklamıyor" iddiası ancak testle kanıtlanabilir ve
bu iddia projenin temel garantisidir. Testler burada doğrulamadan çok
**sözleşme belgesi** işlevi görüyor.

**i) Katman sırası: aşağıdan yukarı, gözlem müdahaleden önce.**

```
M0-M1   DNS yolu        -> sorgu gecip cevap donuyor mu
M2      kalicilik       -> gecen sorgu kayit altina aliniyor mu
M3      gorunurluk      -> kayitlari insan okuyabiliyor mu
M4+     karar/mudahale  -> davranisi degistirmeye simdi hakkimiz var
```

Her katman bir altına dayanır ve alttaki kanıtlanmadan üsttekine geçilmez.

Filtrelemenin (M4) en sona bırakılmasının ayrı bir gerekçesi var: **neyi
engelleyeceğini bilmek için önce ne olduğunu ölçmen gerekir.** Nitekim ilk
gerçek ölçüm, trafiğin büyük kısmının kullanıcının bilinçli gezinmesi değil
telemetri ve arka plan olduğunu gösterdi (bkz. bölüm 7). Kural setini bu
veriye bakarak kurmak, tahminle kurmaktan farklı bir şey.

Panelin (M3) filtreden (M4) önce gelmesi de aynı ilkenin devamı: panel salt
okunur, filtre ise sistemin davranışını değiştirir. Bir kural yazıp
beklenmedik bir şey olduğunda, paneli olmayan bir sistemde ne olduğunu
anlayamazsın.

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

## 5. Dosya dosya — ve hangi satıra bakmalısın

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

### Kodu okuma sırası

Dosyaları rastgele açma. Aşağıdaki sıra, bir sorgunun izlediği yolu takip
eder; her turun sonunda o katmanı anlamış olursun.

**Tur 1 — Program nasıl ayağa kalkıyor**

| Satır | Ne göreceksin |
|---|---|
| [main.go:14](../main.go#L14) | Alt çizgili import. Tek amacı paketin `init()`'ini tetiklemek |
| [main.go:30-32](../main.go#L30-L32) | `ourPlugins` haritası: hangi yerleşik eklentiden **önce** ekleneceğiz |
| [main.go:34-43](../main.go#L34-L43) | `init()` — `dnsserver.Directives` listesini yeniden kuruyor. Zincir sırasının belirlendiği yer |
| [main.go:45-47](../main.go#L45-L47) | `coremain.Run()` — buradan sonrası CoreDNS'in kendi kodu |
| [Corefile:10](../Corefile#L10) | `bind Wi-Fi 127.0.0.1` ve üstündeki gerekçe yorumu |
| [Corefile:12-18](../Corefile#L12-L18) | `querylog` bloğu — ayarların Corefile karşılığı |
| [querylog/setup.go:16](../querylog/setup.go#L16) | `plugin.Register` — eklentinin CoreDNS'e tanıtıldığı tek satır |

**Tur 2 — Bir sorgu nasıl işleniyor (en önemli tur)**

| Satır | Ne göreceksin |
|---|---|
| [querylog.go:36-45](../querylog/querylog.go#L36-L45) | `ServeDNS` başlangıcı: sayaç, `recorder` sarmalama, `NextOrFailure` ile zinciri aşağı çağırma |
| [querylog.go:97-105](../querylog/querylog.go#L97-L105) | **Recorder deseni.** Gömülü `dns.ResponseWriter` sayesinde tüm metotlar devralınıyor, yalnızca `WriteMsg` ezilip cevabın kopyası saklanıyor |
| [querylog.go:48](../querylog/querylog.go#L48) | Gecikme hesabı — zincir döndükten sonra |
| [querylog.go:50-60](../querylog/querylog.go#L50-L60) | Cevaptan IP çıkarma. **Yalnızca `A` ve `AAAA`** okunuyor; `HTTPS` satırlarının neden boş göründüğünün cevabı burada |
| [querylog.go:64-66](../querylog/querylog.go#L64-L66) | Gerçek `rcode` mesajdan okunuyor — bazı eklentiler cevabı yazıp yine de "başarılı" döndürür |
| [querylog.go:76-89](../querylog/querylog.go#L76-L89) | `Sink.Push` — DNS yolunda `db.Exec` **yok**, sadece kuyruğa bırakma |

**Tur 3 — Kayıt DNS'i neden yavaşlatmıyor**

| Satır | Ne göreceksin |
|---|---|
| [sink.go:18-34](../querylog/sink.go#L18-L34) | `Sink` yapısı ve tanılama sayaçları (`dropped`, `written`, `failed`) |
| [sink.go:57-67](../querylog/sink.go#L57-L67) | **Projenin altın kuralı.** `select` + `default`: kuyruk doluysa kayıt düşer, ama asla bloklanmaz |
| [sink.go:83-101](../querylog/sink.go#L83-L101) | Arka plan döngüsü: batch dolunca veya ticker atınca yaz |
| [sink.go:107-127](../querylog/sink.go#L107-L127) | Kapanışta kuyruğu boşaltma (`drain`) — Ctrl+C'de kayıt kaybolmamasının sebebi |
| [sink.go:133-148](../querylog/sink.go#L133-L148) | `writeBatch` — hata olsa bile tampon sıfırlanıyor, birikip taşmıyor |

**Tur 4 — Veri nereye yazılıyor**

| Satır | Ne göreceksin |
|---|---|
| [schema.sql:5-20](../storage/schema.sql#L5-L20) | Ana tablo. Boş duran sütunlar (`decision`, `rule_id`, `profile`…) sonraki fazlar için |
| [schema.sql:22-25](../storage/schema.sql#L22-L25) | İndeksler — hangi sorguların hızlı olacağını söyler |
| [store.go:91-121](../storage/store.go#L91-L121) | `Open`: havuz ayarları, WAL açma, şemayı uygulama |
| [store.go:124-133](../storage/store.go#L124-L133) | `withPragmas` — PRAGMA bağlantı bazlıdır, o yüzden DSN'e gömülüyor |
| [store.go:155-194](../storage/store.go#L155-L194) | `WriteBatch` — tek transaction, `defer tx.Rollback()` deseni |
| [store.go:24-28](../storage/store.go#L24-L28) | UTC saklama kararının gerekçesi |
| [store.go:384-391](../storage/store.go#L384-L391) | `parseTS` — okurken yerel saate çevirme |
| [store.go:393-400](../storage/store.go#L393-L400) | `nullable` — boş string yerine SQL NULL yazma tercihi |

**Tur 5 — Okuma tarafı (M3 panelinin temeli)**

| Satır | Ne göreceksin |
|---|---|
| [store.go:49-59](../storage/store.go#L49-L59) | `QueryFilter` — panelin filtre çubuğu birebir bunu dolduracak |
| [store.go:198-260](../storage/store.go#L198-L260) | `Query` — WHERE cümlesinin parça parça kurulması, parametre bağlama |
| [store.go:302-351](../storage/store.go#L302-L351) | `Stats` — metrik kartlarını besleyecek sayımlar |
| [store.go:270-299](../storage/store.go#L270-L299) | `Devices` — cihaz listesi |
| [schema.sql:40-66](../storage/schema.sql#L40-L66) | `ref_qtype` / `ref_rcode` — `?` ipuçlarının metin kaynağı |
| [schema.sql:72-97](../storage/schema.sql#L72-L97) | `v_sorgular` görünümü — okunabilir başlıklar, yerel saat, "cevap neden boş" mantığı |

**Tur 6 — Paylaşılan durum ve canlı akış**

| Satır | Ne göreceksin |
|---|---|
| [state.go:1-7](../internal/state/state.go#L1-L7) | Paketin neden var olduğu, paket yorumunda yazılı |
| [state.go:25-34](../internal/state/state.go#L25-L34) | `sync.Once` — kaç eklenti çağırırsa çağırsın tek bağlantı |
| [bus.go:14-27](../internal/state/bus.go#L14-L27) | `EventBus` yapısı. Kütüphane kullanılmadı, 90 satırlık kendi çözümümüz |
| [bus.go:56-67](../internal/state/bus.go#L56-L67) | `Publish` — yine `select` + `default`. Donmuş bir tarayıcı sekmesi DNS'i yavaşlatamaz |
| [bus.go:31-52](../internal/state/bus.go#L31-L52) | `Subscribe` / `Unsubscribe` — kanal sızıntısını önleyen sözleşme |

**Tur 7 — Corefile nasıl ayrıştırılıyor**

| Satır | Ne göreceksin |
|---|---|
| [setup.go:38-71](../querylog/setup.go#L38-L71) | `setup`: `OnStartup` / `OnShutdown` kancaları ve `AddPlugin` ile zincire girme |
| [setup.go:84-165](../querylog/setup.go#L84-L165) | `parse` — her Corefile ayarının okunduğu yer |
| [setup.go:94-105](../querylog/setup.go#L94-L105) | `RemainingArgs` neden çıplak `NextArg` yerine kullanılıyor (tuzak yorumda anlatılmış) |
| [setup.go:59-64](../querylog/setup.go#L59-L64) | Kapanışta veritabanının **bilerek kapatılmaması** |

**Tur 8 — Testler: davranışın kanıtı**

| Dosya | Ne kanıtlıyor |
|---|---|
| [querylog/sink_test.go](../querylog/sink_test.go) | `Push` kuyruk doluyken bloklamıyor; kapanışta kalanlar diske dökülüyor |
| [storage/store_test.go](../storage/store_test.go) | Şema kuruluyor, WAL etkin, yazılan kayıt aynen geri okunuyor (zaman dilimi dahil), filtreler ve sayımlar doğru |

Testler sadece doğrulama değil, **belgelendirme**: bir fonksiyonun ne
garanti ettiğini en net testinden okursun.

### En kritik üç yer

Sadece üç şeye bakacak vaktin varsa:

1. **[querylog.go:97-105](../querylog/querylog.go#L97-L105)** — recorder deseni.
   Eklentinin cevabı nasıl gördüğü. Projenin en öğretici teknik parçası.
2. **[sink.go:57-67](../querylog/sink.go#L57-L67)** — bloklamayan `Push`.
   "DNS'i yavaşlatma" ilkesinin kodda karşılığı.
3. **[main.go:34-43](../main.go#L34-L43)** — `Directives` düzenlemesi.
   Eklentinin zincirde neden `cache`'ten önce durduğu.

---

## 6. Kritik tasarım kararları — tek bakışta

| Karar | Neden | Kodda nerede |
|---|---|---|
| `ServeDNS` içinde asla `db.Exec` | DNS gecikmeye duyarlı; yazma onlarca ms sürebilir | [querylog.go:76-89](../querylog/querylog.go#L76-L89) |
| `Push` asla bloklamaz, gerekirse kayıt düşürür | Birkaç kayıt kaybetmek DNS'i yavaşlatmaktan iyi | [sink.go:57-67](../querylog/sink.go#L57-L67) |
| Toplu yazma (256 / 500 ms) | SQLite her transaction'da `fsync` eder | [sink.go:83-101](../querylog/sink.go#L83-L101), [store.go:155-194](../storage/store.go#L155-L194) |
| `querylog` zincirde `cache`'ten önce | Önbellekten karşılanan sorgular da kaydedilsin | [main.go:30-43](../main.go#L30-L43) |
| Zaman damgaları UTC | M8'deki SNI korelasyonu aynı zaman eksenini gerektiriyor | [store.go:24-28](../storage/store.go#L24-L28), [store.go:384-391](../storage/store.go#L384-L391) |
| Şema baştan geniş | Sonradan migration yazmamak için | [schema.sql:1-20](../storage/schema.sql#L1-L20) |
| WAL modu | Yazma okumayı bloklamasın; panel canlı akarken kilitlenme olmasın | [store.go:107-113](../storage/store.go#L107-L113) |
| Cevabı görmek için sarmalayıcı | Eklentinin elinde sadece soru var; cevabı `forward` yazıyor | [querylog.go:97-105](../querylog/querylog.go#L97-L105) |
| `bind` jokerle değil arayüz adıyla | ICS çakışması + taşınabilirlik + gizlilik | [Corefile:2-10](../Corefile#L2-L10) |
| Açıklamalar veritabanında (`ref_*`) | Tek kaynak: hem ham tablo hem panel aynı metni kullansın | [schema.sql:27-97](../storage/schema.sql#L27-L97) |
| Tek örnekli paylaşılan durum | Panelden yapılan değişiklik filtre eklentisine ulaşsın | [state.go:25-34](../internal/state/state.go#L25-L34) |
| Yayın hattı da bloklamaz | Donmuş bir tarayıcı sekmesi DNS yolunu yavaşlatmasın | [bus.go:56-67](../internal/state/bus.go#L56-L67) |
| Kapanışta veritabanı **kapatılmıyor** | CoreDNS yeniden yüklendiğinde aynı bağlantı kullanılacak | [setup.go:59-64](../querylog/setup.go#L59-L64) |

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

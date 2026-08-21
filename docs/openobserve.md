# OpenObserve Kurulumu ve Kullanımı

Bu belge, DNS sorgu kayıtlarının tutulduğu OpenObserve kapsayıcısını
**kurmayı, ilk kez çalıştırmayı, kayıtlara bakmayı, sorun gidermeyi** ve
sistemin **kopya kayıt üretebilme ödünleşimini** anlatır. (Denetim kayıtları
henüz OpenObserve'e taşınmadı, bkz. bölüm 4.)

Neden ayrı bir servis gerektiği ve tasarım kararlarının gerekçesi:
[docs/projeyi-anlamak.md](projeyi-anlamak.md) (bölüm 1b, "tek süreç" ilkesinin
güncellemesi) ve tasarım belgesi
[`docs/superpowers/specs/2026-08-20-openobserve-gecisi-design.md`](superpowers/specs/2026-08-20-openobserve-gecisi-design.md).

---

## 1. Neden Docker gerekiyor

OpenObserve'un açık kaynak (OSS) sürümünün **Windows için yayınlanmış bir
binary'si yok** — bu proje sırasında doğrulandı (GitHub sürümlerinde
v0.91.1-v0.92.2 arası 12 sürümde hiç Windows varlığı yok; belgede yayınlanan
adresler 403 döndü). Bu yüzden OpenObserve **Docker kapsayıcısı olarak**
çalıştırılıyor.

Kullanılan imaj **sabitlenmiş bir sürüme** bağlı:
`openobserve/openobserve:v0.92.2`. **`latest` kullanılmıyor** — kayıt yazma,
arama ve saklama süresi silme uçlarının davranışı sürüme bağlı ve bir kısmı
belgelenmemiş (bkz. bölüm 5).

## 2. Docker Desktop kurulumu

1. [docker.com/products/docker-desktop](https://www.docker.com/products/docker-desktop/)
   adresinden Docker Desktop for Windows'u indir.
2. Kurulum sırasında **"Use WSL 2 instead of Hyper-V"** seçeneğinin işaretli
   olduğundan emin ol (varsayılan zaten budur). Bu proje WSL2 arka ucuyla
   test edildi.
3. Kurulum **yönetici yetkisi** ve genelde **bir yeniden başlatma** ister.
4. Windows'ta sanallaştırmanın açık olması gerekir (çoğu modern makinede
   varsayılan olarak açıktır). Kurulum sırasında bir uyarı görürsen BIOS/UEFI
   içinde "Intel VT-x" / "AMD-V" ayarını aç.
5. Yeniden başlattıktan sonra Docker Desktop'ı çalıştır ve sistem tepsisindeki
   balina simgesinin **"Docker Desktop is running"** demesini bekle
   (10-30 saniye sürebilir).
6. Doğrulama (bir PowerShell'de):

   ```powershell
   docker info
   ```

   Hata almadan bir sunucu sürümü basıyorsa hazırsın. Bu projede
   `29.7.2` sürümüyle doğrulandı.

Docker Desktop kurulumu **kullanıcıya ait bir adım** — yönetici yetkisi ve
yeniden başlatma gerektirdiği için otomatikleştirilmedi.

## 3. İlk çalıştırma

Docker Desktop çalışırken, repo kökünden:

```powershell
.\tools\openobserve-baslat.ps1
```

Bu betik:

- Docker'ın çalıştığını kontrol eder — çalışmıyorsa ne yapman gerektiğini
  söyleyen bir mesajla çıkar (Docker Desktop'ı aç, hazır olmasını bekle,
  tekrar dene).
- **İlk çalıştırmada:** `Corefile` ile aynı dizine `openobserve.env`
  dosyası yazar. Bu dosya rastgele üretilmiş güçlü bir parola içerir ve
  izinleri **aynı adımda** bu makinedeki hesabın, `SYSTEM`'in ve
  `Administrators`'ın dışında kimsenin okuyamayacağı şekilde daraltılır.
  Bu dosya **asla commit edilmemeli** (`.gitignore`'da).
- Kapsayıcıyı sabitlenmiş imajla (`openobserve/openobserve:v0.92.2`),
  verisi kalıcı bir Docker biriminde (`openobserve-data`) tutulacak şekilde
  başlatır ve `5080` portunu açar. Aynı parola hem kapsayıcıya
  (`ZO_ROOT_USER_PASSWORD`) hem CoreDNS'in okuyacağı `openobserve.env`
  dosyasına yazılır.
- OpenObserve'in `http://127.0.0.1:5080` üzerinde cevap vermeye
  başlamasını bekler.

**Betik yeniden çalıştırılabilir.** `openobserve.env` zaten varsa parola
**yeniden üretilmez** — dosyadan olduğu gibi okunup kullanılır (aksi halde
kapsayıcıdaki parolayla uyuşmaz ve sistem sessizce kimlik doğrulama hatası
almaya başlar). Kapsayıcı zaten çalışıyorsa ikinci kez başlatmaya
çalışılmaz.

Kapsayıcıyı durdurmak/başlatmak için (betik olmadan da):

```powershell
docker stop openobserve
docker start openobserve
```

### Kalan risk: parola `docker inspect` ile görünür

`openobserve.env` dosyasının izinleri `docker-users` grubu dışındaki
hesaplardan gizlenir (bkz. yukarıdaki adım), ama **aynı parola kapsayıcının
kendi yapılandırmasına da gömülür** (`docker run -e
ZO_ROOT_USER_PASSWORD=...`). Docker'da bunun **gerçek bir teknik çözümü
yok**: Docker'a erişimi olan (yalnızca `docker-users` grubu üyeliği yeterli,
`Administrators` olmak gerekmez) **herhangi bir yerel hesap**

```powershell
docker inspect openobserve
```

çalıştırarak kapsayıcının ortam değişkenlerini, dolayısıyla parolayı düz
metin olarak okuyabilir. `--env-file` kullanmak bunu **çözmez** — `docker
inspect` sonuçtaki ortam değişkenini yine gösterir, dosyanın kendisini değil
konteyner yapılandırmasını okur.

Bu, `openobserve.env` dosyasını `icacls` ile sahip/`SYSTEM`/`Administrators`
üçlüsüne daraltmakla **tutarsızdır**: dosya kilitleniyor ama aynı sır
kapsayıcı yapılandırmasında daha geniş bir gruba açık kalıyor. Bilinen
hafifletme: bu makinedeki **`docker-users` grubu üyeliğini dar tut** —
Docker'a erişimi olan her hesap zaten parolayı `docker inspect` ile
okuyabildiği için, gerçek sınır dosya izni değil bu grubun üyeliğidir.

## 4. CoreDNS'in OpenObserve'i bulması

`Corefile`'daki `querylog` bloğuna isteğe bağlı bir `openobserve` alt
bloğu eklenebilir; hiç eklenmezse aşağıdaki varsayılanlar kullanılır (betiğin
varsayılan `-Port 5080` değeriyle birebir uyumlu):

```
querylog {
    dsn     querylog.db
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

`denetim_stream` ayarı (Görev 9c) panelin ürettiği denetim kayıtlarının
(giriş, cihaz adı değişikliği, "beni sil" vb.) gönderileceği OpenObserve
stream'inin adı. Denetim kaydı artık **üç** yerde tutuluyor: `auth.db`
(SQLite `audit` tablosu), `auth.db.denetim.log` (yerel yalnızca-ekleme
dosya) ve bu stream — bkz. [docs/gizlilik-notu.md](gizlilik-notu.md)
bölüm 6. İlk iki hedef **değişmedi**, OpenObserve kopyası **eklendi**;
panelin `/api/audit` ucu hâlâ SQLite'tan okuyor. Bu stream, saklama
süresi temizliğinden (7 günlük varsayılan) **muaf** — denetim kaydı
kurcalanma kanıtı, `dns_queries` gibi otomatik silinmiyor.

Kimlik bilgisi CoreDNS tarafında iki katmanlı okunur: önce
`OPENOBSERVE_KULLANICI`/`OPENOBSERVE_PAROLA` ortam değişkenleri, yoksa
`Corefile` ile **aynı dizindeki** `openobserve.env` dosyası — yani
`tools/openobserve-baslat.ps1`'in yazdığı dosyanın **tam olarak orada**
durması gerekiyor. Windows servisi olarak kurulumda ikinci katman
**zorunlu**: servisler kullanıcı ortam değişkenlerini devralmaz.

## 5. Kayıtlara (stream'lere) bakmak

1. Tarayıcıda `http://127.0.0.1:5080` adresine git.
2. `openobserve.env` dosyasındaki `OPENOBSERVE_KULLANICI` (e-posta) ve
   `OPENOBSERVE_PAROLA` ile giriş yap.
3. Sol menüden **Logs** (kayıt/log) bölümüne gir, organizasyon olarak
   `default` seçili olmalı.
4. Stream açılır listesinden `dns_queries` (DNS sorgu kayıtları) seç —
   şu an OpenObserve'de bulunan tek stream bu. (Denetim kayıtları henüz
   OpenObserve'e gönderilmiyor, bkz. bölüm 4.) Menü adları sürüm
   güncellemeleriyle değişebilir; aradığın şey "hangi stream'e
   bakacağını seçtiğin" ekran.
5. Zaman aralığını seç ve sorguyu çalıştır. SQL sorgusu da yazabilirsin,
   örnek:

   ```sql
   SELECT * FROM "dns_queries" WHERE client_ip = '192.168.1.50' ORDER BY _timestamp DESC
   ```

Stream'ler **önceden oluşturulmaz** — ilk kayıt yazıldığında kendiliğinden
ortaya çıkar. CoreDNS hiç sorgu almadıysa veya OpenObserve'e hiç kayıt
gönderemediyse (bkz. bölüm 6) stream boş/yok görünür; bu bir hata değildir.

Aynı veriye komut satırından bakmak için: `go run ./tools/dbcheck` (bkz.
[dbcheck kaynak yorumu](../tools/dbcheck/main.go)).

## 6. Sorun giderme

| Belirti | Olası sebep | Ne yapılır |
|---|---|---|
| `.\tools\openobserve-baslat.ps1` "Docker çalışmıyor" diyor | Docker Desktop açık değil ya da henüz hazır değil | Docker Desktop'ı aç, balina simgesinin "running" demesini bekle, betiği tekrar çalıştır |
| Betik "OpenObserve 30 saniyede yanıt vermedi" diyor | Kapsayıcı açılırken bir hata aldı | `docker logs openobserve` ile kapsayıcı loglarına bak |
| Panelde kayıt/istatistik/cihaz listesi hata veriyor | Kapsayıcı durmuş ya da kimlik bilgisi yanlış | `docker ps` ile kapsayıcının çalıştığını doğrula; `openobserve.env`'deki bilgilerin kapsayıcıyı başlatırken kullanılanla **aynı** olduğundan emin ol (betik yeniden çalıştırılırsa parola değişmez, ama dosya elle düzenlendiyse uyuşmayabilir) |
| `go run ./tools/dbcheck` "OpenObserve'e baglanilamadi" diyor | Aynı sebepler | Mesajın kendisi `tools/openobserve-baslat.ps1 calistirildi mi?` diye soruyor — önce onu dene |
| DNS çalışıyor ama panelde hiç yeni kayıt yok | OpenObserve o sırada kapalıydı, kayıtlar kuyrukta bekliyor | `spool/` dizinine bak — dosya varsa kayıtlar orada güvende, OpenObserve dönünce otomatik gönderilir (bkz. bölüm 7) |
| Saklama temizliği çalıştı ama veri hâlâ sorgulanabiliyor | Beklenen davranış | OpenObserve'de silme **ertelenmiş**: iş en erken 1 saat sonra işleniyor, o süre boyunca veri hâlâ görünür kalabilir (bkz. bölüm 5, tasarım belgesi bölüm 4b) |
| `docker run` "imaj bulunamadı" ile başarısız oluyor | İmaj hiç çekilmemiş | `docker pull openobserve/openobserve:v0.92.2` ile elle çek, betiği tekrar çalıştır |

## 7. Kopya kayıt ödünleşimi — bilinçli bir karar

CoreDNS, OpenObserve'e kayıt gönderirken (`ingest`) makul ölçüde **uzun bir
zaman aşımı** (15 saniye) kullanır. Bu bilinçli bir tercih ve sebebi şudur:

**Zaman aşımı "kayıt yazılmadı" demek değildir — "cevabı görmedim"
demektir.** İstek OpenObserve'e ulaşmış, kayıt gerçekten yazılmış ama cevap
bize dönene kadar bağlantı kesilmiş olabilir. Bu durumda ne yapılacağı iki
seçenekten biri:

1. **Kaydı kuyruğa alıp yeniden gönder.** Eğer istek aslında başarılıysa bu
   **kopya kayıt** üretir — aynı sorgu OpenObserve'de iki (ya da üç) kez
   görünür ve panelin gösterdiği sayımlar gerçek trafikten biraz yüksek
   çıkar.
2. **Kaydı at, bir daha deneme.** Eğer istek aslında başarısızsa bu kaydı
   **kalıcı olarak kaybeder.**

Bu projede **(1) seçildi: kayıp yerine kopya.** Gerekçe: bir izleme/denetim
sisteminde eksik bir kayıt, fazladan bir kayıttan daha zararlıdır — "bu
cihaz o siteye hiç gitmemiş" yanlış sonucuna varmak, "bu cihaz o siteye iki
kez gitmiş görünüyor ama muhtemelen bir kez gitti" belirsizliğinden daha
kötü bir hatadır. OpenObserve'ün ingest ucunda bir idempotency (aynı isteği
iki kez göndersen de sunucunun tekilleştirmesini sağlayan) anahtarı da yok,
yani sunucu tarafında bu kopyayı otomatik ayıklamak mümkün değil.

**Bu ödünleşim sınırsız değil.** Aynı kayıt turdan tura tekrar tekrar zaman
aşımına uğrarsa (OpenObserve sürekli yavaşsa) kopya sayısı da artabilir. Bunu
önlemek için: bir kayıt **belirsiz** bir hatayla (zaman aşımı, bağlantı
akış ortasında kesilmesi) en fazla **3 kez** yeniden denenir; 3. denemeden
sonra "muhtemelen zaten üç kez yazılmış" kabul edilip dosya düşürülür ve bu
durum **gürültülü şekilde loglanır** (`kuyruk tahliyesi: N dosya 3
basarisiz denemeden sonra DUSURULDU (veri kaybi)`). Buna karşılık **kesin**
bir hata (bağlantı reddi, kimlik hatası, 4xx/5xx yanıt — yani isteğin
sunucuya hiç ulaşmadığı ya da sunucunun açıkça reddettiği durumlar)
**sınırsız** yeniden denenir; bu durumda kopya riski zaten yok.

Kısacası: nadir ve sınırlı kopya kayıt riskini, çok daha kötü olan sessiz
veri kaybı riskine tercih ettik. İlk gerçek yük testinde kopya oranının
ölçülmesi tasarım belgesinde açık bir risk olarak not edildi.

## 8. Verinin kalıcılığı

Kapsayıcı verisi `openobserve-data` adlı bir Docker named volume'de tutulur
(`tools/openobserve-baslat.ps1`'in `-VeriBirimi` parametresi). Kapsayıcı
silinip yeniden oluşturulsa bile (`docker rm openobserve` + betiği tekrar
çalıştırmak) veri bu birimde kalır. Veriyi **tamamen** silmek istersen:

```powershell
docker rm -f openobserve
docker volume rm openobserve-data
```

Bunu yapmadan önce `docs/gizlilik-notu.md`'deki saklama süresi ve silme
talebi bölümlerini oku — büyük olasılıkla ihtiyacın olan şey bu değil,
panelden tek bir cihazın geçmişini kaldırmaktır.

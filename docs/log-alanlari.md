# DNS Kayıt Alanları — Hangi Alan Neyi Söylüyor

Bu belge, `querylog` eklentisinin ürettiği her alanın ne anlama geldiğini ve
gerçek ölçümde ne gözlendiğini açıklar. Projeyi anlatırken referans olarak
kullanılmak üzere yazıldı.

---

## 1. Konsol satırının anatomisi

```
[INFO] plugin/querylog: 10.38.0.14      HTTPS  www.itopya.com   -> [172.67.69.251 104.26.1.107]  [NOERROR 13.1ms]
  (1)        (2)            (3)          (4)         (5)                   (6)                      (7)   (8)
```

| # | Alan | Ne anlatır |
|---|---|---|
| 1 | `[INFO]` | CoreDNS log seviyesi. Hata satırları `[ERROR]` ile gelir. |
| 2 | `plugin/querylog` | Satırı hangi eklentinin bastığı. Kendi eklentimiz. |
| 3 | **İstemci IP** | Sorguyu **hangi cihazın** sorduğu. Ağdaki cihazları burdan ayırıyoruz: `10.38.0.14` telefon, `10.38.0.13` PC'nin kendisi. |
| 4 | **Sorgu tipi** | Ne tür kayıt istendiği: `A`, `AAAA`, `HTTPS`… (bkz. bölüm 3) |
| 5 | **Alan adı (qname)** | **Hangi isme gidilmek istendiği.** Projenin asıl gözlemi bu. |
| 6 | **Cevaplar** | Dönen IP adresleri. Yalnızca `A` ve `AAAA` kayıtlarından çıkarılır — diğer tiplerde `[]` görünür. |
| 7 | **Sonuç kodu (rcode)** | Sorgunun sonucu: `NOERROR`, `SERVFAIL`, `NXDOMAIN`… (bkz. bölüm 4) |
| 8 | **Gecikme** | Sorgunun zincirde geçirdiği toplam süre (bkz. bölüm 5) |

Bu satırı üreten kod: [querylog/querylog.go:71-74](../querylog/querylog.go#L71-L74).
Aynı veriler `Sink`'e de gönderilir ve SQLite'a yazılır — konsol sadece canlı
izleme içindir, **analiz her zaman veritabanından yapılmalıdır** (konsol akıp
gider, veritabanı akmaz).

---

## 2. Veritabanı sütunları — `dns_queries`

| Sütun | Ne tutar | Şu an |
|---|---|---|
| `id` | Otomatik artan satır numarası | dolu |
| `ts` | Sorgunun geldiği an. **UTC** yazılır; okurken yerel saate çevrilir | dolu |
| `client_ip` | Sorguyu soran cihazın IP'si | dolu |
| `client_name` | Cihazın okunabilir adı ("Berkay'ın iPhone'u") | **boş** — sonraki faz |
| `profile` | Cihazın bağlı olduğu kural profili ("çocuk", "misafir") | **boş** — M5 |
| `qname` | Sorulan alan adı, sondaki nokta atılmış hâlde | dolu |
| `base_domain` | Kayıtlanabilir üst alan adı (`i.ytimg.com` → `ytimg.com`) | **boş** — kural eşleştirme fazında |
| `service` | Alan adının eşlendiği servis etiketi ("YouTube", "Instagram") | **boş** — M5 |
| `qtype` | Sorgu tipi (`A`, `AAAA`, `HTTPS`…) | dolu |
| `rcode` | Sonuç kodu | dolu |
| `answers` | Dönen IP'ler, virgülle ayrılmış | A/AAAA'da dolu |
| `decision` | Sorguya verilen karar: `allow` / `block` | şimdilik hep `allow` — M4'te `dnsfilter` dolduracak |
| `rule_id` | Kararı veren kuralın kimliği | **boş** — M4 |
| `latency_ms` | Gecikme, milisaniye | dolu |

Şema baştan geniş kuruldu: boş sütunlar sonraki fazlarda dolacak, böylece
veritabanı göçü (migration) yazmak gerekmiyor. Kaynak:
[storage/schema.sql](../storage/schema.sql).

**Sunumda söylenecek tasarım kararı:** zaman damgaları UTC saklanır. Sebebi,
SQLite'ın `datetime('now')` fonksiyonunun da UTC dönmesi — ileride DNS kayıtları
ile SNI kayıtlarını zamana göre eşleştirirken iki taraf aynı zaman ekseninde
olmalı. Gösterim tarafında yerel saate çevrilir
([storage/store.go:384](../storage/store.go#L384)).

---

## 3. Sorgu tipleri (`qtype`)

| Tip | Anlamı | Ölçümde gözlendi mi |
|---|---|---|
| `A` | Alan adının **IPv4** adresi. Klasik "bu site hangi sunucuda" sorusu. | Evet, en yaygın |
| `AAAA` | Alan adının **IPv6** adresi. Ağda IPv6 dağıtılmadığı için cevaplar boş dönüyor (`NOERROR` + kayıt yok = NODATA). | Evet, `aws.duplex.snapchat.com` |
| `HTTPS` | **Tip 65**, SVCB ailesinden. Tarayıcı/işletim sistemi bağlantı kurmadan önce sorar: sunucu HTTP/3 destekliyor mu, ECH (şifreli SNI) yapılandırması var mı, IP ipuçları neler. Apple cihazlar her isim için `A` ile birlikte bunu da sorar — bu yüzden log'da her alan adı **iki kez** görünür. | Evet, çok yoğun |

**Neden `HTTPS` satırlarında cevap `[]` görünüyor:** kod yalnızca `A` ve `AAAA`
kayıt tiplerinden IP çıkarıyor ([querylog/querylog.go:53-58](../querylog/querylog.go#L53-L58)).
HTTPS kaydının içindeki `ipv4hint` alanı okunmuyor. Yani `[]`, "cevap gelmedi"
demek **değil**; "bizim çıkardığımız türde cevap yok" demek. Sunumda bu ayrımı
belirtmek gerekir.

---

## 4. Sonuç kodları (`rcode`)

| Kod | Anlamı |
|---|---|
| `NOERROR` | Sorgu başarılı. Cevap listesi boş olabilir (NODATA — isim var ama o tipte kayıt yok). |
| `NXDOMAIN` | Böyle bir alan adı yok. |
| `SERVFAIL` | Çözümleme başarısız — bizim ölçümde üst sunucudan cevap gelmediği (zaman aşımı) için oluştu. |
| `REFUSED` | Sunucu sorguyu cevaplamayı reddetti. İleride engelleme kararı bu kodla verilebilir. |

---

## 5. `latency_ms` tam olarak neyi ölçüyor

Sayaç, sorgu `querylog` eklentisine girdiği anda başlar ve zincirin altındaki
tüm eklentiler işini bitirip cevap yazıldıktan sonra durur
([querylog/querylog.go:37](../querylog/querylog.go#L37) ve
[:48](../querylog/querylog.go#L48)). Yani şunları **içerir**:

- `forward` eklentisinin üst sunucuya (1.1.1.1 / 8.8.8.8) gidiş-dönüş süresi
- zaman aşımı olduğunda yapılan tekrar denemeler

Şunları **içermez**: paketin telefondan PC'ye gelme süresi, cevabın telefona
dönme süresi.

Pratikte okunuşu: **12-20 ms** = üst sunucuya normal gidiş-dönüş.
**~2000 ms** = ilk deneme cevapsız kalmış, zaman aşımından sonra tekrar
denenmiş. **~6000 ms + SERVFAIL** = tüm denemeler cevapsız kalmış.

---

## 6. Gerçek veriden okunanlar

Ölçümde telefondan gelen alan adları beş gruba ayrılıyor. Bu sınıflandırma
projenin "neden gerekli" kısmını anlatmak için doğrudan kullanılabilir.

**1. Kullanıcının bilerek gittiği yerler**
`www.itopya.com`, `www.bigjoy.com.tr`, `amazon.com.tr` — yani asıl gezinme.
Toplam sorguların çok küçük bir kısmı.

**2. Uygulamaların arka plan trafiği**
`graph.facebook.com`, `instagram.c10r.instagram.com`, `chat.cdn.whatsapp.net`,
`aws.api.snapchat.com`, `youtubei.googleapis.com`, `api.twitter.com`.
Kullanıcı hiçbir şey yapmasa da bu isimler sorulur — telefon sürekli konuşur.

**3. Telemetri ve izleme**
`app-measurement.com`, `app-analytics-services.com`, `stats.g.doubleclick.net`,
`www.googletagmanager.com`, `connect.facebook.net`, `z.clarity.ms`,
`rt.udmserve.net`. Bunlar DNS tabanlı filtrelemenin asıl hedefi: kullanıcı bir
alışveriş sitesine girdiğinde arka planda beş ayrı izleme servisine bağlanılıyor.

**4. İşletim sistemi altyapısı**
`captive.apple.com` ve `connectivitycheck.gstatic.com` (ağ girişi/portal
tespiti), `ocsp2.apple.com` (sertifika iptal kontrolü),
`gspe79-ssl.ls.apple.com` ve `configuration.ls.apple.com` (Apple konum
servisleri), `iphone-ld.apple.com`.

**5. Baypas göstergeleri — projenin en kritik gözlemi**

| Alan adı | Ne anlama geliyor |
|---|---|
| `mask.icloud.com` | **iCloud Özel Aktarma (Private Relay)** giriş noktası. Cihaz bu ismi çözüyorsa Özel Aktarma etkin demektir; etkinken Safari trafiği Apple'ın rölesinden geçer ve DNS kayıtlarımızda görünmez. Ölçümde **en çok sorulan isim** buydu. |
| `_dns.resolver.arpa` | **DDR — Designated Resolver keşfi** (RFC 9462). iOS, yerel DNS sunucusuna "şifreli bir sürümün var mı" diye sorar. Cevap verirsek telefon DoH/DoT'a terfi eder ve düz DNS kayıtlarımız biter. Biz cevap vermediğimiz için düz DNS'te kalıyor. |

Bu ikisi, "DNS tabanlı kontrol neden tek başına yeterli değil" sorusunun
cevabıdır ve raporun sınırlılıklar bölümüne doğrudan girer.

**Altyapı ipucu olarak IP'ler:** `instagram.fasr1-1.fna.fbcdn.net` →
`195.175.101.33` ve `rr3---sn-u0g3uxax3-5ngl.googlevideo.com` →
`212.156.186.78`. Bu adresler Türk Telekom aralığında; yani Facebook ve Google
içerikleri yurt dışından değil, ISP içine yerleştirilmiş önbellek
sunucularından geliyor. Dönen IP'yi kaydetmenin yan faydası budur.

---

## 7. Sunumda mutlaka belirtilmesi gereken sınırlar

- **DNS sorgusu ≠ ziyaret.** Bir isim çözülmüş olması o sayfanın açıldığını
  kanıtlamaz: sekme önizlemesi, bağlantı öncesi hazırlık veya arka plan
  yenilemesi de sorgu üretir.
- **Bir sayfa onlarca sorgu üretir.** Tek bir ürün sayfası için 20+ farklı alan
  adı sorulabilir; sayım yaparken "sorgu sayısı" ile "ziyaret sayısı" farklıdır.
- **Her isim iki kez sorulur** (`A` + `HTTPS`), bu yüzden ham sorgu sayısı
  gerçek isim sayısının yaklaşık iki katıdır.
- **Şifreli DNS baypas edebilir.** Private Relay, DoH destekli tarayıcılar ve
  DDR terfisi kayıt dışı kalma yollarıdır.
- **Cihaz kimliği IP'ye dayanır.** DHCP ile IP değişirse aynı cihaz farklı
  görünür; `client_name` sütunu bu yüzden şemada hazır bekliyor.

---

## 8. Ölçüm ortamına özgü bulgu: tip-65 kısıtlaması

Bu kurumsal ağdan dışarıdaki çözümleyicilere giden `HTTPS` (tip 65) sorguları
kısıtlanıyor. Ölçülen:

| Üst sunucu | `A` tipi | `HTTPS` tipi |
|---|---|---|
| `1.1.1.1` | 18/18 başarılı, ortanca 12 ms | 18 sorgunun 14'ü **cevapsız** |
| `8.8.8.8` | 18/18 başarılı, ortanca 12 ms | 18 sorgunun 13'ü **cevapsız** |
| `10.38.0.1` (ağ geçidi) | tamamı cevapsız — DNS sunucusu değil | — |

Yani sorun tek bir üst sunucuda değil; ağ, tip-65 sorgularını (özellikle aynı
isim için tekrarlananları) dışarı çıkarırken düşürüyor. Log'daki `2012ms`,
`4013ms` ve `SERVFAIL 6003ms` değerlerinin kaynağı budur — `A` sorguları aynı
anda 12 ms'de dönüyor.

Bu, ölçüm ortamının bir özelliğidir, projenin hatası değildir; ama gecikme
istatistikleri sunulurken sorgu tipine göre ayrıştırılması gerekir.

# Sorgu Tipleri ve Sonuç Kodları

Kayıtlarda iki ayrı sınıflandırma var ve sık karıştırılıyor:

- **`qtype` — ne soruldu.** İstemcinin hangi tür kaydı istediği.
- **`rcode` — ne cevap geldi.** Sunucunun sorguyu nasıl sonuçlandırdığı.

Bir sorgu satırında ikisi birden bulunur. `HTTPS` bir sorgu tipidir, sonuç
kodu değildir; `NXDOMAIN` bir sonuç kodudur, sorgu tipi değildir.

---

## 1. Sorgu tipleri (`qtype`)

DNS standardında ~90 kayıt tipi tanımlı, ama gerçek trafikte bir avuç tanesi
görülür. Aşağıdaki tablo pratikte karşılaşılanları listeler; **Ölçümde**
sütunu bu projenin telefon ölçümünde görülüp görülmediğini gösterir.

| Tip | No | Ne sorar | Ölçümde |
|---|---|---|---|
| `A` | 1 | Alan adının **IPv4** adresi | ✅ 235 |
| `NS` | 2 | Alan adının yetkili isim sunucuları | — |
| `CNAME` | 5 | Takma ad → gerçek ad yönlendirmesi | — (cevapların içinde geçer) |
| `SOA` | 6 | Bölgenin yetki kaydı | — |
| `PTR` | 12 | **Ters çözümleme**: IP → isim | ✅ 6 |
| `MX` | 15 | Alan adının posta sunucuları | — |
| `TXT` | 16 | Serbest metin (SPF, doğrulama kayıtları) | — |
| `AAAA` | 28 | Alan adının **IPv6** adresi | ✅ 5 |
| `SRV` | 33 | Servis konumu (host + port) | — |
| `DNSKEY` / `RRSIG` / `DS` | 48 / 46 / 43 | DNSSEC imza zinciri | — |
| `SVCB` | 64 | Genel servis bağlama kaydı | ✅ 5 |
| `HTTPS` | 65 | **SVCB'nin HTTP'ye özel hâli.** Bağlantı öncesi: HTTP/3 desteği, ECH yapılandırması, IP ipuçları | ✅ 294 |
| `CAA` | 257 | Hangi sertifika otoritesi bu alan için sertifika verebilir | — |
| `ANY` | 255 | "Elindeki her şeyi ver" — çoğu sunucu artık reddeder | — |

**Bu ölçümde 5 farklı sorgu tipi kaydedildi:** `A`, `AAAA`, `HTTPS`, `PTR`,
`SVCB`.

### `SVCB` ve `HTTPS` farkı

İkisi aynı kayıt biçimini kullanır. `HTTPS` (65), `SVCB`'nin (64) HTTP/HTTPS
protokolüne ayrılmış özel hâlidir ve tarayıcılar bunu kullanır. Ölçümdeki
`SVCB` satırlarının hepsi `_dns.resolver.arpa` sorguları — yani iOS'un
"yerel çözümleyicinin şifreli bir sürümü var mı" keşfi (DDR, RFC 9462).

### Apple cihazlarda çift sorgu

iOS her isim için `A` ve `HTTPS` sorgularını birlikte gönderir. Bu yüzden ham
sorgu sayısı, gerçekte çözümlenen isim sayısının yaklaşık iki katıdır.
İstatistik verirken bu ayrım belirtilmelidir.

---

## 2. Sonuç kodları (`rcode`)

DNS başlığındaki sonuç kodu 4 bitliktir (`0-15`). EDNS0 ve TSIG genişletmeleri
kodu 12 bite çıkarır, böylece `16-23` aralığı da kullanılabilir hâle gelir.

**Toplam 20 kod atanmış:** `0-11` arası 12 kod, `12-15` boş, `16-23` arası
8 kod.

### Temel kodlar (DNS başlığı)

| Kod | No | Anlamı |
|---|---|---|
| `NOERROR` | 0 | Başarılı. **Cevap listesi boş olabilir** — bkz. NODATA |
| `FORMERR` | 1 | Sorgu biçimi bozuk, sunucu ayrıştıramadı |
| `SERVFAIL` | 2 | Çözümleme başarısız. Bu ölçümde sebebi üst sunucu zaman aşımı |
| `NXDOMAIN` | 3 | Böyle bir alan adı yok |
| `NOTIMP` | 4 | Sunucu bu sorgu türünü desteklemiyor |
| `REFUSED` | 5 | Sunucu cevaplamayı reddetti. **İleride engelleme kararı bu kodla verilebilir** |
| `YXDOMAIN` | 6 | Var olmaması gereken isim var (dinamik güncelleme) |
| `YXRRSET` | 7 | Var olmaması gereken kayıt kümesi var |
| `NXRRSET` | 8 | Olması gereken kayıt kümesi yok |
| `NOTAUTH` | 9 | Sunucu bu bölge için yetkili değil |
| `NOTZONE` | 10 | İsim, belirtilen bölgenin dışında |
| `DSOTYPENI` | 11 | DSO mesaj türü desteklenmiyor |

### Genişletilmiş kodlar (EDNS0 / TSIG)

| Kod | No | Anlamı |
|---|---|---|
| `BADVERS` / `BADSIG` | 16 | EDNS sürümü desteklenmiyor / TSIG imzası hatalı |
| `BADKEY` | 17 | Anahtar tanınmıyor |
| `BADTIME` | 18 | İmza zamanı penceresi dışında |
| `BADMODE` | 19 | TKEY kipi geçersiz |
| `BADNAME` | 20 | Çift anahtar adı |
| `BADALG` | 21 | Algoritma desteklenmiyor |
| `BADTRUNC` | 22 | Kötü kırpılmış (truncated) MAC |
| `BADCOOKIE` | 23 | DNS çerezi geçersiz |

**Bu ölçümde 3 farklı sonuç kodu kaydedildi:** `NOERROR`, `SERVFAIL`,
`NXDOMAIN`.

### NODATA — en çok yanlış anlaşılan durum

`NOERROR` + boş cevap listesi, "hata yok ama bu tipte kayıt yok" demektir.
Buna NODATA denir ve ayrı bir sonuç kodu **değildir**.

Ölçümdeki örnek: `aws.duplex.snapchat.com` `AAAA` sorgusu `NOERROR` döndü ama
IP listesi boş. Sebep, ismin IPv6 kaydının olmaması. `NXDOMAIN` olsaydı ismin
kendisi yok demek olurdu — tamamen farklı bir durum.

---

## 3. Ölçülen dağılım

Telefon testinden gelen 545 kaydın tip × sonuç dağılımı:

| Tip | Sonuç | Toplam | IP döndü | Boş |
|---|---|---|---|---|
| `HTTPS` | `NOERROR` | 258 | 0 | 258 |
| `A` | `NOERROR` | 235 | 234 | 1 |
| `HTTPS` | `SERVFAIL` | 36 | 0 | 36 |
| `PTR` | `NXDOMAIN` | 6 | 0 | 6 |
| `AAAA` | `NOERROR` | 5 | 0 | 5 |
| `SVCB` | `NXDOMAIN` | 5 | 0 | 5 |

Boş kalan satırların dört ayrı sebebi var ve **hiçbiri kod hatası değil**:

1. **`HTTPS` / `NOERROR` (258)** — cevap geldi ama içinde `A`/`AAAA` kaydı yok.
   Kod yalnızca bu iki tipten IP çıkarıyor
   ([querylog/querylog.go:53-58](../querylog/querylog.go#L53-L58)); tip-65
   kaydının içindeki `ipv4hint` alanı okunmuyor. Aranan IP, aynı ismin
   hemen yanındaki `A` satırında bulunur.
2. **`AAAA` / `NOERROR` (5)** — NODATA. Ağda IPv6 dağıtılmıyor.
3. **`PTR` ve `SVCB` / `NXDOMAIN` (11)** — isim gerçekten yok. `SVCB`
   satırlarında bu **istenen** sonuçtur: şifreli çözümleyici sunmadığımız için
   telefon düz DNS'te kalıyor ve kayıt tutabiliyoruz.
4. **`HTTPS` / `SERVFAIL` (36)** — tek gerçek kayıp. Üst sunucudan hiç cevap
   gelmedi; ölçüm ağının tip-65 sorgularını kısıtlamasından kaynaklanıyor
   (bkz. [log-alanlari.md](log-alanlari.md), bölüm 8).

IPv4 adresi soran sorgularda kayıp oranı: **235'te 1** — o da Facebook'un
bilerek `A` kaydı olmayan bir yoklama ismi.

---

## 4. Nereden bakılır

**Kod içinde** — `github.com/miekg/dns` paketindeki haritalar:

```go
dns.TypeToString   // 1 -> "A", 65 -> "HTTPS"
dns.RcodeToString  // 0 -> "NOERROR", 3 -> "NXDOMAIN"
dns.StringToType   // ters yon
```

Proje bunları [querylog/querylog.go:69](../querylog/querylog.go#L69) ve
[tools/dnsprobe/main.go:35](../tools/dnsprobe/main.go#L35) içinde kullanıyor.

**Kendi verinde** — SQL:

```sql
SELECT qtype, COUNT(*) FROM dns_queries GROUP BY qtype ORDER BY 2 DESC;
SELECT rcode, COUNT(*) FROM dns_queries GROUP BY rcode ORDER BY 2 DESC;

-- Tip x sonuc capraz tablosu
SELECT qtype, rcode, COUNT(*) FROM dns_queries
GROUP BY qtype, rcode ORDER BY 3 DESC;
```

**Resmî kaynak** — IANA "Domain Name System (DNS) Parameters" kaydı; sorgu
tipleri "Resource Record (RR) TYPEs", sonuç kodları "DNS RCODEs" tablosunda.

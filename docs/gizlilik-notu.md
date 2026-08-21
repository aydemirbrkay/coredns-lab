# Gizlilik Notu

Bu sistem **ağdaki cihazların DNS sorgularını kaydeder.** DNS sorgusu,
"hangi cihaz hangi alan adına bağlanmak istedi" bilgisidir — yani pratikte
**gezinti geçmişidir.**

Bu belge, kaydı yapan kişinin değil, **kaydı yapılan kişilerin** okuması için
yazılmıştır.

---

## 1. Ne kaydediliyor

Her DNS sorgusu için:

| Alan | Örnek | Ne anlama geliyor |
|---|---|---|
| Zaman | `2026-08-19 21:04:33` | Sorgunun anı |
| Cihaz adresi | `192.168.1.42` | Hangi cihazdan geldiği |
| Cihaz adı | `telefon` | Yönetici elle atadıysa |
| Alan adı | `instagram.com` | **Bağlanılmak istenen site** |
| Sorgu tipi | `A`, `AAAA`, `HTTPS` | Teknik ayrıntı |
| Sonuç kodu | `NOERROR`, `NXDOMAIN` | Cevabın durumu |
| Dönen adresler | `1.2.3.4` | Alan adının çözüldüğü IP'ler |
| Gecikme | `12.7 ms` | Cevabın süresi |

Alanların tam listesi: [log-alanlari.md](log-alanlari.md).

**Kaydedilmeyenler:** sayfa içerikleri, mesajlar, parolalar, çerezler, HTTPS
trafiğinin içi. Sistem yalnızca *hangi adrese gidildiğini* görür, *orada ne
yapıldığını* görmez.

Ama bu ayrım kulağa geldiği kadar koruyucu değildir: alan adı listesi tek
başına sağlık, inanç, siyasi görüş ve cinsel yönelim gibi **özel nitelikli**
bilgileri açığa çıkarabilir.

## 2. Kimler kaydediliyor

**Şu anda: bu DNS sunucusunu kullanan herkes.** Kimin sorgu atabileceğine dair
bir kısıt yok — ağa bağlanıp DNS'i bu makineye yönlendiren her cihaz kaydedilir.
Buna misafirler ve aynı ağdaki tanımadığın kişiler dahildir.

> **Açık uç.** Denetimde bu bir bulgu olarak işaretlendi (K7) ve bilinçli
> olarak şimdilik açık bırakıldı. Bir kısıt istenirse CoreDNS'in `acl`
> eklentisi Corefile'a eklenir.

Ev/paylaşımlı bir ağda bu, **rızası alınmamış kişilerin de kaydedildiği**
anlamına gelir. KVKK açısından:

- Yetişkinler için **açık rıza** gerekir.
- Çocuklar için **veli onayı** ile birlikte, ölçülü olmak koşuluyla.
- Misafirler bilgilendirilmelidir.

## 3. Ne kadar süre tutuluyor

**Varsayılan: 7 gün (168 saat).** Bu süreyi aşan kayıtlar günde bir kez
otomatik silinir.

Süre `Corefile` içinden değiştirilebilir:

```
querylog {
    sakla 168h     # 7 gun (varsayilan)
    sakla 720h     # 30 gun
    sakla 0        # temizligi kapat — onerilmez
}
```

KVKK md.4, kişisel verinin "işlendikleri amaç için gerekli olan süre kadar"
tutulmasını ister. Süresiz DNS geçmişi bu ölçüyü aşar.

Süre daha önce 30 gündü; kayıtlar OpenObserve'e taşındıktan sonra 7 güne
düşürüldü. Sebep bölüm 5'te anlatılıyor: bir silme talebinin gerçek
tamamlanma süresi artık saklama süresine eşit, bu yüzden kısa saklama aynı
zamanda kısa silme demek.

## 4. Kim görebiliyor

| Rol | Görebildikleri |
|---|---|
| `yonetici` | Her şey: tüm cihazların geçmişi, kullanıcı yönetimi, denetim kaydı, silme |
| `izleyici` | Tüm cihazların geçmişini **görüntüler**, hiçbir şeyi değiştiremez |

Panel parola ister ve varsayılan olarak yalnızca sunucunun kendisinden
erişilebilir (`127.0.0.1`).

> **Dikkat:** `izleyici` rolü de **herkesin** geçmişini görür. Ev içinde ikinci
> bir hesap açmak, o kişiye diğer herkesin gezinti geçmişini açmak demektir.

## 5. Silme talebi

**Dürüstçe baştan söylemek gerekiyor: bu "anında silme" değil.** Bir kişi
kendi cihazının geçmişinin kaldırılmasını isterse, yönetici panelden
**Cihazlar** listesindeki silme işlemini kullanır. Bu işlem:

- O cihaz adresini **gizleme listesine** ekler,
- Cihazın **adını korur** (geçmiş gizlendi, cihaz tanımı değil),
- **Denetim kaydına düşer** — geçmişi kaldıran bir yetkinin izi kalmalı.

Uçtan uca: `DELETE /api/devices/{ip}/queries` (yönetici yetkisi ister).

### Ne oluyor, ne olmuyor

**Anında olan:** cihaz panelin **hiçbir yerinde** görünmez olur — kayıt
listesi, istatistikler, cihaz listesi, canlı akış, dışa aktarma. Bu filtre
sunucu tarafında uygulanır; panele giden hiçbir istek bunu delemez.

**Anında OLMAYAN:** veri diskte durmaya devam eder. Kayıtlar artık
OpenObserve'de tutuluyor (bkz. bölüm 6) ve OpenObserve'de bir zaman aralığı
silme işi en erken **1 saat sonra** işleniyor — anlık bir `DELETE` değil.
Bu yüzden panelde ya da bu belgede **"silindi" ifadesi kullanılmıyor.**
Doğru ifade şu:

> **Anında görünmez olur, en geç saklama süresi (varsayılan 7 gün) içinde
> diskten silinir.**

"Silindi" demek, karşılanamayacağını bildiğimiz bir KVKK vaadi vermek
olurdu — teknik gerçeklik "görünürlükten kaldırıldı ve saklama süresi
dolunca gerçekten silinecek"tir, "şu an diskte yok" değil.

### Gizlemeyi geri almak

Gizleme **kalıcı değil**: yönetici panelden gizli cihazlar listesini
(`GET /api/devices/hidden`) görüp bir cihazı yeniden görünür yapabilir
(`DELETE /api/devices/{ip}/hidden`). Bu da denetim kaydına düşer. Bunun
sebebi: aynı IP adresini sonradan farklı bir cihaz alabilir (DHCP);
yönetici o adresi eski gizleme talebinden bağımsız olarak yeniden
kullanabilmeli.

Tüm veriyi birden kaldırmak için `querylog.db` dosyasını silmek **yeterli
değil** — o dosya artık yalnızca cihaz adlarını ve gizleme listesini
tutuyor. Sorgu geçmişi OpenObserve'de; oradaki veriyi tamamen silmek için
saklama süresinin dolmasını beklemek ya da OpenObserve'ün kendi veri
dizinini (Docker named volume) silmek gerekir. Hesaplar ayrı dosyada
(`auth.db`) durduğu için hiçbirinden etkilenmez.

## 6. Veri nerede duruyor

| Yer | İçerik |
|---|---|
| OpenObserve (Docker named volume, `openobserve-data`) | Sorgu geçmişi (`dns_queries` stream), denetim kaydının kopyası (`audit` stream) |
| `querylog.db` | Yalnızca cihaz adları ve gizleme listesi — sorgu geçmişi **artık burada değil** |
| `auth.db` | Hesaplar (Argon2id hash'li parolalar), oturumlar, **denetim kaydı** |
| `auth.db.denetim.log` | Denetim kaydının yerel, yalnızca-ekleme kopyası — kurcalanamazlık için |

Denetim kaydı artık **üç** yerde tutuluyor: `auth.db` (SQLite `audit`
tablosu), `auth.db.denetim.log` (yerel yalnızca-ekleme dosya) ve
OpenObserve'in `audit` stream'i. İlk iki hedef panelin okuma yolu
(`/api/audit`, yönetici rolü) hâlâ kullanıyor; OpenObserve kopyası şimdilik
yalnızca üçüncü bir kanıt — bkz. [docs/openobserve.md](openobserve.md)
bölüm 4. OpenObserve gönderimi başarısız olursa (servis kapalı) kayıt
diske kuyruklanır ve servis geri gelince gönderilir; SQLite/dosya
kopyaları bu durumdan etkilenmez, denetim asla sessizce kaybolmaz.

**Saklama süresi denetim kaydını kapsamaz.** `dns_queries` stream'i 7
günde bir otomatik temizlenirken (bkz. bölüm 3), `audit` stream'i bu
temizlikten **muaf** — denetim kaydı kurcalanma kanıtı olduğu için süresiz
tutulur (SQLite ve yerel dosya kopyaları zaten hiç silinmiyordu, bu
sadece üçüncü kopyanın da aynı kurala uymasını sağlıyor).

Sorgu geçmişi neden ayrı bir servise (OpenObserve) taşındı: ayrıntı ve
ödünleşimler [docs/openobserve.md](openobserve.md)'de. Hesap bilgileri
**bilerek ayrı** kalmaya devam ediyor: ölçüm verisi analiz için dışarı
taşınabilir, paylaşılabilir, silinebilir — kimlik bilgileri onunla birlikte
gitmemeli.

### Bilinen sınırlar

**Dosyalar/veri şifresiz.** `auth.db` düz bir SQLite dosyasıdır; OpenObserve
verisi de kendi Docker biriminde şifrelenmeden durur. Diske fiziksel erişimi
olan biri ya da o hesapla çalışan bir zararlı yazılım doğrudan okuyabilir.
Disk şifrelemesi (BitLocker) ayrıca yapılmalıdır.

**Dosya izinleri.** Varsayılan konumda dosyalar izinlerini bulundukları
klasörden miras alır ve makinedeki her yerel hesaba açık olabilir. Daraltmak
için:

```powershell
# Yönetici olarak açılmış bir PowerShell'de
.\tools\izinleri-sikistir.ps1
```

**Konsol kaydı.** `Corefile` içinde `console on` ise her sorgu ayrıca konsola
basılır. Bu, veritabanından **bağımsız ikinci bir kopyadır** ve hiçbir erişim
denetiminden geçmez. Servis olarak kurulduğunda `console off` yapılmalıdır.

**Üst akış.** Sorgular `forward` ile bir üst DNS sunucusuna iletilir. Şifreli
taşıma (DoT) kullanılıyorsa sorgular yol üzerindeki üçüncü kişilere görünmez;
düz 53/UDP kullanılıyorsa görünür. Güncel ayar için `Corefile`'a bak.

## 7. Sistem kapanırsa

Bu makine kapanır, uykuya geçer veya CoreDNS çalışmazsa, DNS'i buraya
yönlendirilmiş cihazlar **internete erişemez.** Sistem aynı zamanda ağın tek
arıza noktasıdır.

---

Denetim bulgularının tamamı ve gerekçeleri: [m3-m35.md](m3-m35.md).

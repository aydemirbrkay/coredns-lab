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

**Varsayılan: 30 gün.** Bu süreyi aşan kayıtlar günde bir kez otomatik
silinir.

Süre `Corefile` içinden değiştirilebilir:

```
querylog {
    sakla 720h     # 30 gün (varsayılan)
    sakla 168h     # 7 gün
    sakla 0        # temizliği kapat — önerilmez
}
```

KVKK md.4, kişisel verinin "işlendikleri amaç için gerekli olan süre kadar"
tutulmasını ister. Süresiz DNS geçmişi bu ölçüyü aşar.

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

Bir kişi kendi cihazının geçmişinin silinmesini isterse, yönetici panelden
**Cihazlar** listesindeki silme işlemini kullanır. Bu işlem:

- O cihaz adresine ait **tüm sorgu geçmişini** siler,
- Cihazın **adını korur** (geçmiş silindi, cihaz tanımı değil),
- **Denetim kaydına düşer** — geçmişi yok eden bir yetkinin izi kalmalı.

Uçtan uca: `DELETE /api/devices/{ip}/queries` (yönetici yetkisi ister).

Tüm veriyi birden silmek için `querylog.db` dosyasını silmek yeterlidir;
hesaplar ayrı dosyada (`auth.db`) durduğu için etkilenmez.

## 6. Veri nerede duruyor

| Dosya | İçerik |
|---|---|
| `querylog.db` | Sorgu geçmişi |
| `auth.db` | Hesaplar (Argon2id hash'li parolalar), oturumlar, denetim kaydı |

İkisi **bilerek ayrı**: ölçüm verisi analiz için dışarı taşınabilir,
paylaşılabilir, silinebilir — kimlik bilgileri onunla birlikte gitmemeli.

### Bilinen sınırlar

**Dosyalar şifresiz.** Düz SQLite dosyalarıdır. Diske fiziksel erişimi olan
biri ya da o hesapla çalışan bir zararlı yazılım doğrudan okuyabilir.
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

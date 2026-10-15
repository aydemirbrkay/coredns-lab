# coredns-lab

CoreDNS'i kütüphane gibi kullanan, ev ağı için DNS tabanlı içerik
filtreleme ve gözlemleme platformu. Tek bir Go ikilisi (`coredns-lab.exe`)
olarak çalışır; kurallar React tabanlı bir web panelinden yönetilir,
politika ve canlı sorgu akışı Redis'te tutulur.

> Kişisel/ev ağı projesi olarak geliştirilmiştir. Panelde kimlik
> doğrulama **yoktur** — `127.0.0.1`'e bağlı çalıştırılması ve dışarıya
> açılmaması beklenir (ayrıntı: [Güvenlik](#güvenlik) bölümü).

## Özellikler

- **Kural motoru** (`kural/`) — alan adı, kategori/platform (katalog
  eşleşmesi), istemci IP'si/ağı, istemci ülkesi, yanıtın barındığı ülke
  (GeoIP), cihaz grubu ve zaman planı koşullarının `VE`/`VEYA`/`DEĞİL`
  ile birleştirildiği bir koşul ağacı. Aksiyonlar: `izin ver`,
  `engelle` (`0.0.0.0` ya da `NXDOMAIN`), `yönlendir` (IP veya CNAME).
  Sıcak yolda sıfır bellek ayırma hedeflenir; politika değişince
  atomik olarak takas edilir, DNS hiç durmaz.
- **GeoIP ülke eşleştirme** (`ulke/`, `internal/geoflag/`) —
  MaxMind'ın GeoLite2-Country veritabanını günlük günceller; A/AAAA
  ve HTTPS/SVCB kayıtlarının IP ipuçlarından ülke çıkarır.
- **Kontrol paneli** (`webpanel/`, `ui/`) — React + Vite ile yazılmış,
  `go:embed` ile ikiliye gömülen tek sayfalık panel: kural ağacını
  düzenleme, cihaz grupları, zaman planları, kategori/platform
  kataloğu, canlı sorgu akışı ve ülke dağılımı. Güvenlik başlıkları
  (CSP, X-Frame-Options, ...) ve DNS rebinding'e karşı `Host`
  denetimi içerir.
- **Depolama** (`redis/`) — politika (profil/gruplar/zaman planları),
  alan adı kataloğu ve canlı sorgu akışı Redis'te; Redis erişilemezse
  motor **fail-open** çalışır (hiçbir şey engellenmez), panel ise
  bunu 503 ile ayrı bir "kayıt yok" durumundan ayırt eder.
- **Uzun vadeli arşiv** (`internal/arsiv/`) — DNS kayıtları, canlı
  Redis listesine paralel olarak OpenObserve'a da (bloklamayan, toplu
  gönderimli) yazılır; arşiv kapalıyken de DNS hiç etkilenmez.
- **Windows betikleri** (`tools/`) — NSSM ile servis kurulumu, dosya
  izinlerini SYSTEM/Administrators/geçerli kullanıcıyla sınırlama,
  güvenlik duvarı yardımcıları, `miekg/dns` tabanlı DNS sondası ve
  Redis'teki profilin salt-okunur doğrulanması.

## Mimari

CoreDNS'in eklenti zincirine (`main.go`) şu sırayla eklenir:

```
ulke -> sorgukaydi -> kural -> webpanel -> cache -> forward
```

- `ulke`'nin `ServeDNS`'i yok; yalnızca süreç ömrü boyunca paylaşılan
  bir GeoIP çözümleyiciyi doldurur.
- `sorgukaydi`, karar `kural`'dan gelmeden önce bağlam kurar
  (`internal/sorgubaglam`) ve kuraldan sonra kararı okuyup
  (`internal/karar`) kaydı Redis'e + (varsa) OpenObserve'a yazar.
- `kural`, `cache`'in **üstünde**: ürettiği engelleme/yönlendirme
  yanıtları CoreDNS'in önbelleğine hiç girmez, bir kural değişikliği
  anında etkili olur.
- `webpanel`'in `ServeDNS`'i yok; `setup` sırasında ayrı bir HTTP
  sunucusu açar, tüm verisini Redis'ten okur/yazar.

| Paket | Sorumluluk |
|---|---|
| `kural/` | Koşul ağacı, politika derleme, atomik takas, DNS yanıtı üretimi |
| `redis/` | Politika/katalog/canlı akış/öğrenilmiş ülke haritası depolama |
| `ulke/` | GeoLite2-Country indirme + günlük güncelleme |
| `sorgukaydi/` | Sorgu bağlamı kurulumu, kayıt üretimi, Redis + arşive yazma |
| `webpanel/` | Panelin HTTP API'si ve statik dosya sunumu |
| `internal/geoflag/` | GeoIP çözümleme + yanıttan ülke çıkarma (geri gelen, `kural`/`sorgukaydi` paylaşır) |
| `internal/karar/` | Kararı eklenti zincirinde yukarı taşıma |
| `internal/sorgubaglam/` | Sorgu bağlamını (alan adı, istemci IP, katalog eşleşmesi) aşağı taşıma |
| `internal/arsiv/` | OpenObserve'a bloklamayan toplu yazıcı |
| `internal/envdosya/` | `ANAHTAR=DEĞER` sır dosyası okuyucu (`openobserve.env`, `geoip.env`) |
| `ui/` | Panelin React/Vite kaynağı (çıktısı `webpanel/web/`'e gömülür) |
| `tools/` | Windows servis kurulumu, izin sıkılaştırma, güvenlik duvarı, DNS sondası |

## Kurulum

Gereksinimler: Go (bkz. `go.mod`), bir Redis uyumlu sunucu (geliştirme
ortamında [Memurai](https://www.memurai.com/) kullanılmıştır), panel
kaynağını derlemek için Node.js + npm.

```bash
go build -o coredns-lab.exe .
```

Panel kaynağı (`ui/`) değiştirildiyse önce onu derleyip ikiliye
gömülmesini sağlamak gerekir:

```bash
npm --prefix ui install
npm --prefix ui run build     # ../webpanel/web'e yazar
go build -o coredns-lab.exe .
```

### Çalıştırma

```bash
./coredns-lab.exe -conf Corefile
```

Yerel doğrulama için `Corefile.test` (53 yerine 15353 portunu dinler)
kullanılabilir. **`nslookup -port=` güvenilmez** — yalancı "No
response" verir; `tools/dnssonda` (miekg/dns tabanlı) kullanın:

```bash
go run ./tools/dnssonda 127.0.0.1:15353 ornek.com A
```

Windows'ta sürekli çalışan bir servis olarak kaydetmek için (yönetici
olarak):

```powershell
.\tools\windows-servis-kur.ps1
```

## Yapılandırma (Corefile)

```
.:53 {
    ulke {
        dosya GeoLite2-Country.mmdb
        guncelle 24h
    }

    sorgukaydi {
        openobserve http://127.0.0.1:5080 dns_sorgulari
    }
    kural
    webpanel 127.0.0.1:8080

    forward . tls://1.1.1.1 tls://1.0.0.1
    cache 300
    errors
}
```

| Direktif | Alt ayarlar | Açıklama |
|---|---|---|
| `ulke ADRES` | `dosya <yol>`, `guncelle <süre>` (en az 1 saat, `0` = kapalı) | GeoLite2-Country veritabanı yolu ve güncelleme aralığı. MaxMind kimliği Corefile'da değil, yanındaki `geoip.env`'de. |
| `sorgukaydi` | `redis <adres>`, `openobserve <url> <akım>` | Canlı kayıt + (varsa) OpenObserve arşivi. OpenObserve kimliği `openobserve.env`'de. |
| `kural` | `redis <adres>` | Politika motoru. Alt ayar verilmezse `redis.VarsayilanAdres` kullanılır. |
| `webpanel ADRES` | `redis <adres>`, `host <ad...>` | Kontrol paneli. `redis` verilmezse `kural` ile aynı varsayılanı kullanır — ayrı bir Redis'e yapılandırılmışsa panel onu izler. `host`, DNS rebinding savunması için kabul edilen `Host` başlığı değerlerini (IP literalleri ve `localhost` zaten kabul edilir) listeler. |

Sır dosyaları (`openobserve.env`, `geoip.env`) basit
`ANAHTAR=DEĞER` biçiminde, Corefile'ın yanında durur ve
`.gitignore`'dadır — asla commit edilmemelidir.

## Güvenlik

- Panelde kimlik doğrulama yok; `127.0.0.1`'e bağlı tutulmalı.
  `0.0.0.0`/`::`'ye bağlanırsa günlükte uyarı basılır.
- DNS rebinding'e karşı `Host` başlığı denetlenir (IP literali,
  `localhost` veya yapılandırılmış ad dışındakiler `421` alır).
- Sır dosyaları ve `coredns-lab.exe`, `tools/izin-ortak.ps1` ile
  SYSTEM + Administrators + çalıştıran kullanıcıyla sınırlanabilir;
  `tools/windows-servis-kur.ps1` servis kurulumundan önce bunu
  denetler.
- DNSSEC imzalanmaz (sinkhole'ların ortak sınırı) — `DO` isteyen bir
  istemci uydurulan yanıt için imza bulamaz ve `SERVFAIL` alır.

## Geliştirme

```bash
go build ./...
go vet ./...
go test -race -count=1 ./...
```

Panel geliştirme döngüsü için `ui/README.md`'ye bakın (Vite dev
sunucusu, `/api`'yi çalışan Go sürecine proxy'ler). Panelin istemci
tarafı davranışları Playwright ile test edilir (gerçek bir CoreDNS/
Redis'e ihtiyaç duymadan, `/api/*` sahteleyerek):

```bash
npm --prefix ui run test:e2e
```

## Belgeler

Tasarım kararları ve gerekçeleri `docs/superpowers/specs/` altında
(kural motoru, GeoIP) yaşar; uygulama planları `docs/superpowers/plans/`
altında.

## Betikler (`tools/`)

| Betik | İşlev |
|---|---|
| `windows-servis-kur.ps1` | `coredns-lab.exe`'yi NSSM ile Windows servisi olarak kaydeder/kaldırır; kurulumdan önce dosya izinlerini denetler |
| `izin-ortak.ps1` | Diğer betiklerin paylaştığı izin sıkılaştırma/denetim yardımcıları |
| `openobserve-baslat.ps1` | OpenObserve Docker kapsayıcısını ayağa kaldırır, kimlik dosyasını hazırlar |
| `dnssonda` (Go) | `nslookup` yerine `miekg/dns` ile tek bir DNS sorgusu atıp yanıtı yazar |
| `redis-profil-dogrula` (Go) | Redis'teki profil/gruplar/zaman planlarının birlikte derlenip derlenemeyeceğini salt-okunur denetler |
| `firewall-*.ps1` | DoT/yönlendirme için güvenlik duvarı kurallarını yönetir |
| `udp-arabellek-ayarla.ps1` | Windows UDP alım arabelleğini büyütür |
| `dogrula.ps1` | Genel ortam/derleme doğrulaması |

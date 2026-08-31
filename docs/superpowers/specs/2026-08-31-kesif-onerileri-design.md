# Keşif önerileri: katalog boşluklarını otomatik tamamlama

## 1. Sorun tanımı

Kullanıcı bir servisi ("instagram", "facebook" gibi) "benzeri" eşlemeyle
engellediğinde, `dnsfilter/setup.go`'daki "bilinen marka kısayolu" o
servisin `kategori_domain` tablosundaki alan adı listesini trie'ye ekliyor
(bkz. proje-ozeti.md, dilim 3.6). Bu liste AdGuard HostlistsRegistry
kataloğundan ya da gömülü `kategoriler.json`'dan geliyor ve **elle
güncellenmediği sürece statik**.

Gerçek trafikte (bu tasarımın çıkış noktası olan canlı hata ayıklama
oturumunda doğrulandı — `instagram.fasr1-1.fna.fbcdn.net`,
`scontent.cdninstagram.com` örnekleri) bir servisin kullandığı CDN/altyapı
alan adları zamanla değişebiliyor veya kataloğun kapsamadığı yeni uçlar
ortaya çıkabiliyor. Bu durumda o servis "engelli" görünse de bazı alt
sorgular kataloğa girmediği için sızabiliyor.

Bu özellik, kullanıcının zaten ürettiği DNS sorgu geçmişini (OpenObserve)
analiz ederek bu boşlukları **otomatik tespit edip öneri olarak sunar**;
hiçbir öneri **admin onayı olmadan** kurala dönüşmez.

## 2. Kapsam DIŞI (bilerek)

- **İçerik türü ayrımı** (reels'i engelle, gönderiyi geçir gibi): DNS
  katmanında bu bilgi mevcut değil (URL yolu TLS içinde şifreli), hiçbir
  domain kataloğu bunu çözemez. Bu tasarım bunu hedeflemiyor.
- **İstemci tarafı önbellek/prefetch nedeniyle süren erişim**: DNS
  engellemesi yalnızca YENİ bir isim çözümlemesi anına müdahale edebilir;
  önceden inmiş/önbelleğe alınmış içerik ya da açık bir bağlantı üzerinden
  gelen veri bu tasarımın kapsamı dışında, çözümü yok.
- **Rastgele/istek-bazlı değişen (UUID önekli) alan adlarının genellenmesi**
  (ör. `<uuid>-netseer-ipaddr-assoc.xz.fbcdn.net`): v1'de ele alınmıyor.
  Bu domainler zaten tekrar-eşiğini (bkz. 4.3) geçemeyecekleri için hiç
  önerilmeyecekler — YANLIŞ öneri üretmiyor, sadece bu dar sınıfı
  keşfetmiyor. İleride ayrı bir sonek-genelleme adımıyla eklenebilir.

## 3. Mimari genel bakış

```
OpenObserve (dns_queries)          storage/kesif.go              controlpanel
        |                                |                            |
        | ham/toplu sorgu                |                            |
        +------------------------------->|                            |
        |                          Aho-Corasick +                     |
        |                          zaman-pencere analizi               |
        |                                |                            |
        |                          kesif_onerileri (upsert)            |
        |                                |                            |
        |                                +--- listele/onayla/reddet -->|
        |                                |                            |
        |                          kategori_domain (onay sonrası)      |
        |                                |                            |
        |                          state.KurallariYenile()             |
        |                                |                            |
        |                          dnsfilter trie yeniden kurulur      |
```

Hiçbir parça `dnsfilter.ServeDNS` yolunda çalışmıyor — "DNS yolunda DB
sorgusu/ağ çağrısı/kilit yok" altın kuralı korunuyor (bkz. filter.go
paket yorumu). Bu, tamamen `storage`/`controlpanel` katmanında yaşayan,
var olan `onizleme.go` (patlama yarıçapı) deseninin bir uzantısı.

## 4. Veri modeli ve akışlar

### 4.1 Yeni tablo: `kesif_onerileri`

```sql
CREATE TABLE IF NOT EXISTS kesif_onerileri (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    domain        TEXT NOT NULL,
    servis_id     TEXT NOT NULL,
    kategori      TEXT NOT NULL,
    yontem        TEXT NOT NULL CHECK(yontem IN ('isim_eslesmesi','zamansal_korelasyon')),
    paylasimli_cdn INTEGER NOT NULL DEFAULT 0,  -- bkz. 4.5
    gorulme       INTEGER NOT NULL DEFAULT 0,
    ilk_gorulen   DATETIME NOT NULL,
    son_gorulme   DATETIME NOT NULL,
    durum         TEXT NOT NULL DEFAULT 'bekliyor'
                  CHECK(durum IN ('bekliyor','onaylandi','reddedildi'))
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_kesif_domain_servis
    ON kesif_onerileri(domain, servis_id);
CREATE INDEX IF NOT EXISTS idx_kesif_durum ON kesif_onerileri(durum);
```

**`UNIQUE(domain, servis_id)`, tek başına `domain` DEĞİL**: paylaşımlı bir
CDN ucu (`scontent.xx.fbcdn.net` gibi) hem Instagram hem Facebook
oturumlarında bağımsız olarak korelasyona girebilir — bu durumda İKİ ayrı
öneri satırı (aynı domain, farklı servis_id) meşru, tek `domain` üzerinde
UNIQUE bunu engellerdi.

`son_gorulme`, taramanın bu adayı EN SON gördüğü an (ilk sürümde
`son_tarandi` idi, anlamı netleştirmek için yeniden adlandırıldı) — 4.6'daki
temizlik görevi bunu kullanıyor.

Yeni tablo olduğu için göç (migration) gerekmiyor — `CREATE TABLE IF NOT
EXISTS` her açılışta çalışıyor (bkz. store.go:327 yorumu, mevcut tablo
ALTER'ının aksine).

Ayrıca tek satırlık bir checkpoint (son taranan zaman) gerekiyor —
mevcut ayarlar deseniyle aynı şekilde (küçük bir `kesif_durumu` tablosu ya
da `ayarlar` anahtar-değer deseni; uygulama sırasında mevcut kod
tabanındaki karşılığı kullanılacak).

### 4.2 Geçiş A — isim eşleşmesi (mevcut, onaylı tasarım)

1. `servisler` tablosundan tüm (id, kategori) çiftleri okunur.
2. Bunlardan **tek** bir `domainmatch.Otomat` kurulur (3 karakterden kısa
   ID'ler hariç — aşırı genel token gürültüsü).
3. OpenObserve'den **tek** toplu sorgu: checkpoint'ten şimdiye kadar,
   `DISTINCT qname + count`, gizli cihazlar hariç, üst sınırlı (aday
   havuzu taşarsa `onizleme.go`'daki `AdayHavuzuTasti` deseniyle
   işaretlenir).
4. Her qname'in PSL kimlik etiketi çıkarılıp otomatta aranır. **Eşleşme
   yalnızca token etiketin BAŞINDA ya da `-`/`.` ile ayrılmış bir sınırda
   başlıyorsa kabul edilir** (ör. "meta" token'ı "digital-meta.com"da
   kabul, "metadata.com"da RET) — mevcut üretim kodundaki (`onizleme.go`
   `patlamaEslesiyorMu`) sınırsız `strings.Contains` davranışından
   BİLEREK farklı ve daha sıkı; keşif yeni, denetimsiz veri ürettiği için
   ek bir süzgeç burada gerekli, üretim yolunda (zaten kullanıcı onayından
   geçmiş kurallarda) DEĞİŞİKLİK YOK.
5. Eşleşme var VE `kategori_domain`'de yoksa → aday.
6. `kesif_onerileri`'ne upsert (`yontem='isim_eslesmesi'`) — SADECE
   `durum='bekliyor'` olan satırlar güncellenir.
7. Checkpoint "şimdi"ye ilerletilir.

Tetikleme: panelden manuel buton + (opsiyonel) sık aralıklı otomatik arka
plan çalıştırma (ör. saatlik) — DNS yoluna dokunmadığı için otomatikleşmesi
güvenli, `querylog/geoip.go`'daki periyodik güncelleme deseniyle aynı.

### 4.3 Geçiş B — zamansal korelasyon (yeni)

Amaç: isminde markadan hiçbir iz taşımayan ama davranışsal olarak bir
servisle birlikte hareket eden **sabit isimli** (rastgele önekli
OLMAYAN) domainleri yakalamak.

1. Checkpoint'ten şimdiye kadar ham olaylar (`ts, client_ip, qname`)
   OpenObserve'den çekilir (üst sınırlı, gizli cihazlar hariç).
2. Go tarafında **`(client_ip, ts)` ile sıralanır** — bu adım zorunlu:
   farklı cihazların sorguları asla aynı pencerede karıştırılmamalı,
   çünkü korelasyonun anlamı "aynı cihazdan kısa sürede gelen sorgular
   aynı uygulama oturumuna ait olabilir" varsayımına dayanıyor.
3. Her cihazın KENDİ zaman çizelgesinde: bilinen bir servis domaini
   görüldüğü her an, o anın ±N saniyelik penceresindeki (N
   yapılandırılabilir, öneri: 3sn) sınıflandırılmamış diğer domainler
   aday olarak işaretlenir.
4. Bir aday, **farklı en az K oturumda** (K yapılandırılabilir, öneri:
   5) aynı servisle birlikte görülmüşse VE literal domain adı zaman
   içinde SABİT kalıyorsa (değişmiyor) → adaylığa devam.
   - Rastgele/UUID önekli domainler bu eşiği hiçbir zaman geçemez (her
     görünüşte farklı bir literal string oldukları için tekrar sayıları
     hep 1'de kalır) — bilerek, bkz. bölüm 2.
5. **Özgüllük süzgeci (arka plan gürültüsü eleme)**: K eşiğini geçen her
   adayın, AYNI ham veri seti içinde S servisi DIŞINDAKİ/S'siz
   pencerelerde ne sıklıkta göründüğü de sayılır. Bir domain
   (`gateway.icloud.com`, `time.windows.com` gibi işletim sistemi/OS
   telemetrisi) S ile birlikte olduğu KADAR (ya da daha sık) S'siz
   pencerelerde de görünüyorsa, bu domain S'ye ÖZGÜ değil, genel arka
   plan gürültüsüdür — aday havuzundan düşürülür. Bu hesap, zaten
   çekilmiş ham veri üzerinde yapılıyor, EK bir OpenObserve sorgusu
   gerektirmiyor.
6. Kalan adaylar `kesif_onerileri`'ne eklenir (`yontem='zamansal_korelasyon'`).

Tetikleme: **yalnızca** gece belirlenen bir saatte (Corefile'da
yapılandırılabilir, `querylog`'daki `guncelle 168h` deseniyle aynı
mantık). Sebep: bu geçiş HAM olay hacmiyle ölçekleniyor (distinct domain
sayısıyla değil) — Geçiş A'dan onlarca kat daha fazla veri çekiyor. Gece
çalıştırmak DNS gecikmesini etkilemiyor (zaten arka planda) ama makine
kaynak çakışmasını önlüyor ve bir günün tam, tutarlı bir penceresini
analiz etmeyi sağlıyor.

### 4.5 Paylaşımlı CDN / apex domain koruması

Bir aday (Geçiş A ya da B'den fark etmeksizin) bilinen çok-kiracılı
(multi-tenant) bir CDN sağlayıcısının kök alanı altındaysa
(`cloudfront.net`, `fastly.net`, `edgesuite.net`, `akamaized.net`,
`cloudflare.net` gibi küçük, elle tutulan bir liste — büyümesi
beklenmiyor, ayrı bir katalog indirme mekanizması gerekmiyor),
`kesif_onerileri.paylasimli_cdn = 1` işaretlenir. Bu SADECE bir
işaretleme — aday listeden düşürülmüyor (leaf/spesifik bir alt alan adı
hâlâ o servise özel olabilir), ama panelde görsel bir uyarı tetikliyor
(bkz. 5.1). Bu işaretin varlığı, 4.6'daki "üst alan adı olarak ekle"
seçeneğinin GÜVENLİ kullanımı için önkoşul.

### 4.6 Onay / red akışı

- `KesifOnerileri()` — `durum='bekliyor'` satırları listeler (panel için).
- `KesifOnayla(id, kullanici, kapsamModu)` — `kapsamModu` iki değer
  alır: `"fqdn"` (sadece önerilen tam alan adı) ya da `"ust_alan_adi"`
  (PSL ile çıkarılan kayıtlı alan, ör. `newcdn.net`, TÜM alt alan
  adlarını kapsayacak şekilde eklenir — "köstebek vurmaca" senaryosunu
  önler, bkz. bölüm 7). `paylasimli_cdn=1` işaretli bir öneride
  `"ust_alan_adi"` seçilmesi panelde EK bir onay adımı gerektirir (yanlış
  tıklamayla yüzlerce ilgisiz siteyi engelleme riskine karşı). Her iki
  modda da `storage.KategoriYaz` ile `kategori_domain`'e `KaynakElle`
  olarak yazılır, satır `onaylandi` işaretlenir.
- `KesifTopluOnayla(idler []int64, kullanici, kapsamModu)` — birden
  fazla öneriyi TEK seferde onaylar, `state.KurallariYenile()` bir kez
  çağrılır (her onayda ayrı ayrı çağrılırsa admin 15 öneriyi art arda
  onayladığında trie 15 kez sıfırdan kurulur — gereksiz CPU/bellek
  maliyeti, DNS gecikmesine yansımaz ama israf). Tekil `KesifOnayla` bu
  fonksiyonu tek elemanlı bir dilimle çağıran ince bir sarmalayıcı olur.
- `KesifReddet(id)` — `reddedildi` işaretler, bir daha hiç önerilmez.
- **`elle` kaynaklı MEVCUT sınıflandırmalar asla otomatik ezilmez** —
  bu, `storage/kategori.go`'nun zaten var olan `kaynakOncelikleri`
  ilkesinin (gomulu < katalog < elle) doğrudan bir sonucu, yeni bir
  istisna değil.
- **Temizlik (pruning)**: Geçiş B'nin gece taramasının sonunda, 30
  günden uzun süredir `son_gorulme`si güncellenmemiş `bekliyor`
  durumundaki satırlar silinir — incelenmemiş, artık tekrarlanmayan
  adayların tabloyu şişirmesini önler.

## 5. Panel arayüzü

### 5.1 Yerleşim

"Kategori ve servisler" sekmesi (`tab-siniflandirma`) içine, "Özelleştirilmiş
kategori filtreleri" ile "Sınıflandırma" arasına yeni bir bölüm:

```
┌─ Keşif önerileri ─────────────────────── [Toplu onayla] [Şimdi tara] ─┐
│ N bekliyor                                                            │
├──┬────────────────┬──────────┬─────────────────┬────────┬────────────┤
│☐ │ Alan adı       │ Servis   │ Yöntem           │ Görülme│            │
├──┼────────────────┼──────────┼──────────────────┼────────┼────────────┤
│☐ │ igcdn2.net     │ Instagram│ isim eşleşmesi   │ 340    │[Onayla][Reddet]│
│☐ │ edge-x9.io     │ Facebook │ zamansal korelasyon (6 oturum) │ 22 │[Onayla][Reddet]│
│☐ │ ⚠ d1.cloudfront.net │ Netflix │ isim eşleşmesi │ 12 │[Onayla][Reddet]│
└──┴────────────────┴──────────┴──────────────────┴────────┴────────────┘
```

- "Şimdi tara" butonu Geçiş A'yı manuel tetikler (Geçiş B zaten gece
  otomatik çalışıyor).
- "Yöntem" sütunu iki türü görsel olarak ayırır (isim eşleşmesi daha
  kesin bir sinyal, zamansal korelasyon daha az kesin — farklı rozet
  rengi).
- **⚠ rozeti**: `paylasimli_cdn=1` işaretli öneriler alan adının yanında
  bir uyarı simgesiyle gösterilir ("Paylaşımlı CDN/kök alan adı —
  dikkatli onaylayın"). Bu satırlarda Onayla tıklanınca "sadece bu alan
  adı" / "tüm alt alan adları" seçimi sorulur, ikincisi seçilirse ek bir
  onay istenir (bölüm 4.6).
- Checkbox + "Toplu onayla": seçili birden fazla öneriyi
  `KesifTopluOnayla` ile TEK trie yeniden kurma maliyetiyle onaylar.
- Reddedilenler listeden kaybolur, tekrar gösterilmez (v1'de ayrı bir
  "geçmiş" görünümü yok — YAGNI, ihtiyaç çıkarsa eklenir).
- Sekme başlığına opsiyonel bekleyen-sayısı rozeti (`Kategori ve servisler ⁽ᴺ⁾`).

### 5.2 Yan iyileştirmeler (aynı ekranda, keşif özelliğinin önkoşulu)

- **Platformlar tablosu**: "Kategori" sütunu kaldırılır — tablo zaten
  üstteki dropdown'la filtrelenmiş durumda, her satırda aynı değeri
  tekrarlamak gereksiz.
- **Sınıflandırma tablosu**: `storage.KategoriGirdileri()` limit/offset
  alacak şekilde genişletilir; frontend ilk sayfayı (ör. 100 satır)
  çeker, tablo sonuna konan bir sentinel elemanı `IntersectionObserver`
  ile izleyip kullanıcı kaydırdıkça sonraki sayfaları ekler. Şu an
  2.220 satırın tamamı tek seferde render ediliyor — keşif özelliği bu
  sayıyı sürekli büyüteceği için bu değişiklik önkoşul, keşiften sonraya
  bırakılmamalı.

## 6. Performans analizi

| Soru | Cevap | Kanıt |
|---|---|---|
| DNS sorgu gecikmesine etkisi | Sıfır | Tüm mekanizma `ServeDNS` dışında; `dnsfilter`'ın "sıfır DB/ağ/kilit" kuralına hiç dokunmuyor |
| Trie arama süresine etkisi (yeni domain eklendikçe) | Sıfır (ölçülmüş) | `domainmatch.Trie.Bul()` maliyeti sorgunun etiket sayısına bağlı, kayıt sayısından bağımsız — 1M kayıtta ~104ns, ~65MB |
| Geçiş A'nın OpenObserve maliyeti | Düşük | Tek toplu `DISTINCT qname+count` sorgusu, checkpoint'li (tekrar tarama yok) |
| Geçiş B'nin OpenObserve maliyeti | Orta-yüksek | Ham olay hacmiyle ölçekleniyor (distinct domain değil) — bu yüzden gece, seyrek (günde 1) çalıştırılıyor |
| Aho-Corasick bellek maliyeti | Kontrollü | Yalnızca `servisler` tablosundaki ID'ler (yüzler mertebesinde) token olarak ekleniyor, USOM gibi milyonlarca kayıt buraya asla girmiyor (mevcut tasarım ilkesi korunuyor) |

## 7. Riskler ve sınırlar

- **Kısa/genel servis ID'leri** (ör. "kick") yanlış pozitif üretebilir
  ("kickstarter.com" gibi) — etiket-sınırı kontrolü (4.2, adım 4) bunu
  AZALTIR ama sıfırlamaz, manuel onay son güvenlik ağı.
- **Zamansal korelasyon arka plan gürültüsü**: OS/telemetri domainleri
  (iCloud, Windows Update) her serviste eşit sıklıkta göründüğü için
  K-oturum eşiğini kolayca geçebilirdi — 4.3 adım 5'teki özgüllük
  süzgeci bunu ele alıyor; yine de MÜKEMMEL değil (bkz. test planı).
- **Paylaşımlı CDN kökleri** (`cloudfront.net` vb.) altında bir leaf
  domain önerilebilir — 4.5'teki işaretleme + panel uyarısı + üst-alan-adı
  onayında ek onay adımı (4.6) ile azaltılıyor; küçük, elle tutulan CDN
  listesi eksiksiz olmayabilir (yeni bir sağlayıcı eklenene kadar
  işaretlenmez).
- **`elle` kayıtlar asla otomatik ezilmiyor** (bölüm 4.6).
- **UUID/rastgele önekli domainler v1'de keşfedilmiyor** (bölüm 2) —
  gelecekte ayrı bir sonek-genelleme adımıyla eklenebilir.
- **İçerik türü ayrımı ve istemci önbelleği/prefetch kaynaklı erişim bu
  tasarımın çözemeyeceği, DNS katmanının temel sınırları** (bölüm 2).

## 8. Test planı

- `storage/kesif_test.go`: sahte OpenObserve sunucusu (`onizleme_test.go`/
  `katalog_test.go`'daki mock deseniyle), Geçiş A ve Geçiş B için ayrı
  senaryolar; `elle` kaydın asla ezilmediğinin testi; checkpoint'in
  doğru ilerlediğinin testi; aday havuzu taşma bayrağının testi;
  **etiket-sınırı testi** ("meta" token'ı "metadata.com"da RET,
  "digital-meta.com"da KABUL); **özgüllük süzgeci testi** (bir servisle
  eşit sıklıkta HER YERDE görülen sahte bir "telemetri" domaininin aday
  havuzundan düşürüldüğü); **paylaşımlı CDN işaretleme testi**;
  **`UNIQUE(domain, servis_id)` testi** (aynı domain iki farklı servis
  için ayrı satır olarak eklenebiliyor mu); **toplu onay testi**
  (`state.KurallariYenile()`'in N onayda TEK sefer çağrıldığının
  doğrulanması); **TTL temizlik testi**.
- `controlpanel/kesif_test.go`: uçtan uca HTTP testleri (tara/listele/
  onayla/toplu-onayla/reddet), yetkilendirme kontrolü (`YoneticiGerekir`).
- Panel: Playwright ile "Keşif önerileri" bölümünün render/onayla/reddet/
  toplu-onayla akışı, paylaşımlı CDN uyarısının ek onay adımını
  tetiklediği, Sınıflandırma tablosunun sonsuz kaydırma davranışı.

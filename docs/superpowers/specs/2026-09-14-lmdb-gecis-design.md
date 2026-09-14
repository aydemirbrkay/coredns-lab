# SQLite'tan LMDB'ye geçiş — tasarım

**Tarih:** 14 Eylül 2026
**Durum:** taslak (v3)
**Kapsam:** SQLite'ın projeden tamamen kaldırılması; kalıcı verinin
LMDB'ye taşınması; DNS sıcak yolunun yeniden kurgulanması.

> **Ölçüm notu:** v2'de LMDB motorunun sentetik verilerle alınmış
> ölçüm tabloları vardı. Çıkarıldı — onlar motorun kendi rakamlarıydı,
> bu projenin gerçek DNS trafiğinin değil. Gerçek sayılar sistem
> çalıştıktan sonra, projenin kendi `bellek_test.go` /
> `olcum_bench_test.go` testleriyle alınacak (bkz. Bölüm 14, Faz 0).

---

## 1. Amaç

Saniyede 100.000+ DNS sorgusuna **hızlı yanıt vermek ve ilgili aksiyonu
uygulamak**.

Bir sorgunun yanıtlanması iki soruyu sırayla cevaplamak demek:

1. **Bu alan adı nedir?** — `cdn.instagram.com` hangi platforma, hangi
   kategoriye ait? Buna *sınıflandırma* diyoruz.
2. **Bu alan adına ne yapılmalı?** — bu cihaz, bu saatte, bu kurallar
   altında izin mi verilecek, engellenecek mi, yalnızca kayda mı
   geçirilecek? Buna *karar* diyoruz.

Bu iki sorunun **verisi tamamen farklı** ve tasarımın tamamı bu ayrım
üzerine kuruluyor:

| | Sınıflandırma | Kurallar |
|---|---|---|
| Kayıt sayısı | milyonlar | yüzler |
| Kim üretiyor | dış kaynaklar (AdGuard, HaGeZi, USOM…) | kullanıcı, panelden |
| Ne sıklıkla değişiyor | günde bir | dakikada birkaç |
| Değişiklik nasıl gelmeli | toplu, arka planda | **anında** |

---

## 2. LMDB bu projeye ne katıyor

### 2.1 Veriyi Go'nun belleğinden çıkarıyor

Bugün sınıflandırma RAM'de bir ağaçta (`domainmatch.Trie`) duruyor.
Go'da RAM'de tutulan her nesne çöp toplayıcının (GC) tarama yükümlülüğü
altındadır. Milyonlarca düğümlü bir ağaç, GC'nin her turda dolaşması
gereken devasa bir nesne grafiği demek.

LMDB veriyi **bellek eşlemeli bir dosyada** (mmap) tutuyor. Bu dosya
Go'nun yığınında (heap) değil, işletim sisteminin sayfa önbelleğinde.
Sonucu üç maddede:

- **GC bu veriyi hiç görmez.** Tarama maliyeti yok, duraklama yok.
- **İşletim sistemi baskı altında sayfaları geri alabilir.** Bellek
  darsa çekirdek kullanılmayan sayfaları atar, sorulduğunda diskten geri
  okur. Go yığınında böyle bir esneklik yok — orada tutulan şey tutulur.
- **Açılışta ağaç kurulmaz.** Bugün başlangıçta milyonlarca kayıt
  okunup ağaç inşa ediliyor. LMDB'de dosya zaten kurulu; açılış
  `mmap` çağrısından ibaret.

### 2.2 Okuma sırasında kopya çıkarmıyor

LMDB'den bir değer okunduğunda dönen şey, eşlenmiş dosyanın içine
**doğrudan bakan** bir bayt dilimi. Kopyalama yok, yeni nesne ayrılmıyor.
Sorgu başına çöp üretmemek, yüksek hızda çalışan bir DNS yolunda
GC baskısını sıfırlıyor.

Bu, değer düzenini de belirliyor: değerler **sabit boyutlu ve küçük**
tasarlanıyor (Bölüm 4.4), böylece okuma "şu ofsetteki iki baytı sayı
olarak yorumla"dan ibaret kalıyor.

### 2.3 Okuyanları yazanlardan ayırıyor

LMDB çok sürümlü (MVCC) çalışıyor: bir yazma işlemi sürerken okuyucular
**eski, tutarlı** görüntüyü okumaya devam eder. Katalog güncellenirken
DNS sorguları beklemez, kilide takılmaz, yarım yazılmış veri görmez.

### 2.4 Sıralamayı bedava veriyor

LMDB bir B+ağacı: anahtarlar her zaman bayt sırasında duruyor. Bu iki
şeyi ücretsiz getiriyor:

- **Sonek eşleştirme.** Alan adını ters yazdığımızda (Bölüm 4.3)
  "en uzun sonek kazanır" araması, ağaçta bir önek yürüyüşüne dönüşüyor.
- **Panel sayfalaması.** "Alfabetik sırada 200. kayıttan itibaren 50
  tane" sorusu, imleci o noktaya konumlandırıp 50 adım atmak demek.

### 2.5 Neyi katmıyor — dürüst sınır

LMDB bir anahtar–değer deposu. SQL'in bedava verdiği şeyler (benzersizlik
kısıtı, yabancı anahtar, `GROUP BY`) **elle yazılacak**. Bölüm 5 bunun
tam listesini veriyor. Bu, geçişin gerçek maliyeti.

---

## 3. Bugünkü yapı, engel ve yeni tasarım

### 3.1 Bugün

`dnsfilter/filter.go:194` **tek bir** işaretçi tutuyor:

```go
durum atomic.Pointer[FiltreDurumu]
```

Ve o tek yapının içinde, tamamen farklı hızlarda değişen iki şey yan
yana duruyor (`filter.go:223-227`):

```go
Kurallar         map[string]*domainmatch.Trie[storage.Kural]  // yüzlerce
Siniflandirmalar *domainmatch.Trie[Siniflandirma]             // milyonlarca
```

**Engel:** aynı işaretçide oldukları için ayrı ayrı güncellenemiyorlar.
Kullanıcı panelden tek bir kural yazdığında `setup.go:250 kurallariYukle`
çalışıyor ve **sınıflandırmanın tamamını** veritabanından yeniden okuyup
ağacı sıfırdan kuruyor. Milyonlarca kayıtta bu saniyeler sürer — yani
"kural anında etki etsin" mümkün değil.

Bugünkü kod bunu bilerek yapıyor (`setup.go:247`): birlikte takas,
"yeni kategori kuralı + eski sınıflandırma" tutarsızlığını önlüyor.
Gerekçe geçerli, bedeli ağır.

### 3.2 Yeni tasarım: RAM ve veritabanı birlikte, ama bağımsız

Çözüm, iki veriyi **ayırmak** ama **aynı yazma anında** güncellemek.

```
                    ┌─────────────────────────────────────┐
   panelden         │  TEK YAZMA İŞLEMİ (atomik)          │
   kural gelir ───▶ │  1. LMDB'ye yaz   (kalıcı gerçek)   │
                    │  2. RAM'i yeniden kur (karar yapısı)│
                    │  3. işaretçiyi takas et             │
                    └─────────────────────────────────────┘
                                    │
                                    ▼
                    bir sonraki DNS sorgusu yeni kuralı görür
```

Kural yazma yolu (yüzlerce kayıt, milisaniyeler):

```
panel → LMDB "kural" DBI'ına yaz          ← kalıcılık
      → KuralDurumu'nu yeniden kur         ← karar yapısı, RAM
      → f.kural.Store(yeni)                ← atomik takas
```

Sınıflandırma yazma yolu (milyonlarca kayıt, günde bir):

```
katalog indirilir → LMDB "s" DBI'ına toplu yaz
                  → f.anlik.Store(yeni)     ← ayrı işaretçi
```

**İki bağımsız atomik işaretçi.** Kural değişikliği sınıflandırmaya
dokunmuyor; katalog güncellemesi kurallara dokunmuyor. İkisi de kendi
hızında ilerliyor.

```go
type DNSFilter struct {
    kural atomic.Pointer[KuralDurumu]   // RAM'de, panelden anında güncellenir
    anlik atomic.Pointer[Anlik]         // LMDB tutamacı, günlük takas edilir
}
```

**Kalıcılık ile hız aynı anda:** kural hem LMDB'ye yazılıyor (yeniden
başlatmada kaybolmaz) hem RAM'de karar yapısına giriyor (sorgu anında
hızlı). İkisi tek bir işlem içinde olduğu için "veritabanında var ama
RAM'de yok" durumu oluşamıyor.

---

## 4. LMDB'de veriyi nasıl tutacağız

### 4.1 Terim: DBI

LMDB'de bir **env** (dizin) içinde birden çok **adlandırılmış
veritabanı** bulunur; kodda adı `DBI`. SQLite'taki "tablo"nun karşılığı,
ama şeması yok: yalnızca `anahtar → değer`, ikisi de ham bayt. Ne sütun
var, ne tip. Baytların anlamını tamamen kod belirliyor.

### 4.2 Asıl soru: değerin içinde aksiyon da olmalı mı?

Doğal fikir şu: anahtar alan adı, değer de **kararın kendisi** olsun —
`instagram.com → {aksiyon: engelle, kategori: sosyal_medya}`. Tek arama,
karar hazır.

**Bu tasarımı seçmiyoruz.** Sebebi iki somut senaryo:

**Senaryo A — bir kural milyonlarca satırı ilgilendiriyor.**
Kullanıcı "tüm sosyal medyayı engelle" diyor. Aksiyon değerin içinde
olsaydı, sosyal medya kategorisindeki **her alan adının** satırını
yeniden yazmak gerekirdi — yüz binlerce yazma, tek bir tıklama için.
Kullanıcı kararını geri aldığında hepsi tekrar.

**Senaryo B — aynı alan adı, farklı cihazlar, farklı karar.**
Kurallar kapsamlı: bir kural global, bir başkası yalnız misafir
grubunda, bir üçüncüsü tek bir cihazda geçerli olabilir. Aksiyon
değerin içinde olsaydı, anahtar `alan adı` değil `alan adı + kapsam`
olmak zorundaydı. 5 milyon alan adı × 20 cihaz = 100 milyon satır,
ve her kural düzenlemesi bunun büyük bir dilimini yeniden yazar.

Bu yüzden veriyi **ne olduğu** ile **ne yapılacağı** diye ayırıyoruz:

```
LMDB (milyonlar, yavaş değişir)      RAM (yüzler, hızlı değişir)
┌────────────────────────────┐       ┌──────────────────────────┐
│ alan adı → NE OLDUĞU       │       │ kurallar → NE YAPILACAĞI │
│   kategori, platform       │   +   │   aksiyon, kapsam,       │
│   kaynak                   │       │   eşleme türü, zaman     │
└────────────────────────────┘       └──────────────────────────┘
             └──────────── sorgu anında birleşir ─────────┘
```

"Tüm sosyal medyayı engelle" bu tasarımda **tek bir kural satırı**:
`{hedef_tipi: kategori, hedef: sosyal_medya, aksiyon: block}`. Hiçbir
alan adı satırına dokunulmuyor. Kuralın kapsamı değişse de aynı — tek
satır.

### 4.3 Anahtar: alan adı, ters yazılmış

```
cdn.instagram.com   →   com · instagram · cdn
```

Etiketler ters sırada, aralarına `0x00` baytı konuyor.

**Neden ters:** DNS eşleştirmesi **sonek** eşleştirmesidir —
`instagram.com` kuralı `cdn.instagram.com`'u da kapsar. Ters yazınca
sonek, **önek** haline geliyor; sıralı bir ağaçta önek araması doğal
bir işlem.

**Neden `0x00` ayıracı:** `0x00` olabilecek en küçük bayt. Bu sayede
`com·instagram` sıralamada **her zaman** `com·instagram·…` dizisinden
önce gelir, yani bir alan adı ile onun alt alan adları ağaçta bitişik
durur ve araya başka bir şey giremez.

Nokta kullansaydık bu bozulurdu: `instagram` ile `instagram.` arasına
`instagram2` girer, alt alan adları dağılırdı. Ayrıca `0x00` bir DNS
etiketinde asla geçemez — çakışma imkânsız.

Bunun somut faydası: `notinstagram.com`, `instagram.com` kuralıyla
**yanlışlıkla eşleşemez**. Etiket sınırı anahtar biçiminin kendisinde
korunuyor, ayrıca kontrol gerekmiyor.

### 4.4 Değer: sınıflandırma, 8 bayt

`s` DBI'ında değer sabit 8 bayt:

| ofset | boyut | alan | ne işe yarıyor |
|---|---|---|---|
| 0–1 | 2 | `kategoriID` | kategori kuralları bununla eşleşir |
| 2–3 | 2 | `servisID` | platform (servis) kuralları bununla eşleşir |
| 4 | 1 | `kaynak` | hangi listeden geldi (çakışma çözümü + panel) |
| 5 | 1 | `bayraklar` | joker mi, kullanıcı kilitli mi |
| 6–7 | 2 | rezerv | ileride güven skoru |

**Neden isim değil sayı:** kategori sayısı 15, platform sayısı ~172.
Her satıra `"sosyal_medya"` yazmak, aynı kelimeyi milyonlarca kez
saklamak demek — hem disk hem okuma sırasında nesne ayırma. Sayı ile
değer sabit 8 bayt kalıyor ve okuma "iki baytı sayı olarak yorumla"dan
ibaret.

Sayıdan isme çeviri RAM'de duran iki küçük listeyle yapılıyor
(15 + 172 girdi, birkaç kilobayt). Yani `"sosyal_medya"` dizesinden
bellekte **tek bir kopya** var.

**`kategoriID` ne zaman geçerli:** yalnızca `servisID == 0` iken.
Platform varsa kategori **platformdan** türüyor (Bölüm 10.2): kategori
platformun özelliği, alan adının değil. Böylece bir platformu başka
kategoriye taşımak, o platformun bütün alan adlarını değil **tek bir
satırı** güncellemek oluyor.

### 4.5 Tehdit listesi: ayrı DBI, 6 bayt

USOM gibi listeler `t` DBI'ında ayrı duruyor. Değeri: `liste` (hangi
besleme), `bayraklar`, `eklendi` (Unix gün).

**Neden ayrı:** anlamı farklı (kategori/platform yok, saf "engelli"),
ölçeği farklı (milyonlar), takvimi farklı. Aynı DBI'da olsalardı her
tehdit güncellemesi sınıflandırma sayfalarını da yeniden yazardı.

### 4.6 Ters indeks: platform → alan adları

`sd` DBI'ında anahtar `servisID + ters_alan_adı`, değer boş.

Neden gerektiğini Bölüm 9 senaryo ile anlatıyor; kısaca: "Instagram'ın
tüm benzerlerini engelle" kuralı yazıldığında, o platforma ait alan
adlarını bulmak için milyonlarca kaydı dolaşmak yerine, bu indekste
`servisID` önekiyle kısa bir yürüyüş yapılıyor.

### 4.7 Nerede duruyor

```
data/filtre.lmdb/     DNS kararı için gereken her şey
data/auth.lmdb/       kullanıcı, oturum, denetim
```

**Neden iki ayrı env:** LMDB'de bir env'e aynı anda tek yazar
girebiliyor. Oturum yazmaları (her girişte) kural yazmalarıyla sıraya
girmesin diye ayrıldılar. Ayrıca auth verisi DNS yolunda hiç okunmuyor.

**Windows uyarısı:** LMDB açılışta bir üst sınır (harita boyutu) ister
ve Windows'ta bu alan **anında gerçek disk** olarak ayrılıyor — dosya
seyrek (sparse) değil. Yani sınır cömert değil ölçülü seçilmeli ve
yapılandırılabilir olmalı.

---

## 5. Trie'ye ne olacak

Kısa cevap: **trie kalkmıyor, işi daralıyor.**

Bugün `domainmatch.Trie` iki ayrı işi birden yapıyor:

| Kullanım | Kayıt sayısı | Sonrası |
|---|---|---|
| Sınıflandırma (`Siniflandirmalar`) | milyonlar | **LMDB'ye taşınıyor** |
| Kullanıcı kuralları (`Kurallar`) | yüzler | **RAM'de kalıyor** |
| "Bilinen marka" alan adları (`BenzeriBilinenDomainleri`) | yüzler | **RAM'de kalıyor** |

`domainmatch` paketi **silinmiyor**. Kurallar için hâlâ gereken şey o:
yüzlerce kayıtlık bir ağaçta arama, bellekte neredeyse bedava ve diske
inmekten hızlı. Milyonlarca kaydı diske indirmenin sebebi bellekti —
yüzlerce kayıtta böyle bir sorun yok, taşımak saf kayıp olurdu.

Aho-Corasick otomatı (`domainmatch.Otomat`) da yerinde kalıyor.
Onun yaptığı iş — bir markanın adını alan adının **içinde** aramak
(`x-instagram-cdn`) — sıralı bir ağaçla yapılamaz; B+ağacı yalnızca
baştan veya sondan eşleştirir, ortadan değil.

Ayrıca trie, LMDB uygulamasının **doğruluk referansı** olarak kalıyor:
aynı veriyle iki yapı kurulup aynı sorgulara aynı cevabı verdikleri
test altında karşılaştırılacak (Bölüm 15).

---

## 6. RAM ile LMDB arasındaki iş bölümü

```
┌─ RAM (KuralDurumu) ─────────────────────────────────────┐
│  Kurallar[kapsam]                  trie   "ne yapılacak"│
│  BenzeriOtomatlari[kapsam]         otomat                │
│  BenzeriBilinenDomainleri[kapsam]  trie                  │
│  ServisKurallari[kapsam][servisID]  map                  │
│  KategoriKurallari[kapsam][katID]   map                  │
│  CihazGruplari, ZamanPlanlari       map                  │
└──────────────────────────────────────────────────────────┘
                          ▲
                          │ sorgu anında birleşir
                          ▼
┌─ LMDB (Anlik) ──────────────────────────────────────────┐
│  "s"   alan adı → kategori + platform    "ne olduğu"     │
│  "t"   alan adı → tehdit kaydı                           │
│  "sd"  platform → alan adları (ters indeks)              │
│  kategoriAdlari[], servisAdlari[]  ← RAM'de küçük sözlük │
└──────────────────────────────────────────────────────────┘
```

**Karar vericilerle ilişki.** DNS zincirinde kararı `dnsfilter`
veriyor, kaydı `querylog` yazıyor. İkisi arasındaki köprü
`internal/karar.Karar` yapısı ve **bu yapı değişmiyor**:

```go
type Karar struct {
    Aksiyon  string   // ← RAM'deki kurallardan
    KuralID  string   // ← RAM'deki kurallardan
    Kategori string   // ← LMDB'den (sayı, RAM sözlüğüyle isme çevrilmiş)
    Servis   string   // ← LMDB'den
}
```

`querylog` bunu okuyup `Event`'e kopyalıyor, oradan OpenObserve'e
gidiyor. Yani LMDB'ye geçiş `querylog`'u, OpenObserve şemasını ve
paneli **hiç etkilemiyor** — yalnızca `Kategori`/`Servis` alanlarının
nereden geldiği değişiyor.

---

## 7. Gelen bir DNS sorgusunun işlenişi

**Durum:** misafir grubundaki telefon (192.168.1.42)
`a.cdn.instagram.com` için A kaydı soruyor. Kullanıcı daha önce
"Instagram'ın tüm benzerlerini engelle" kuralını yazmış.

### Adım 0 — durum okunur

```go
k  := f.kural.Load()   // RAM'deki kural yapısı
an := f.anlik.Load()   // LMDB tutamacı
qname := domainmatch.Normalize("a.cdn.instagram.com")
```

İki atomik okuma. Kilit yok — yazan taraf yeni bir yapı kurup
işaretçiyi değiştiriyor, okuyan taraf o an hangi işaretçi varsa onu
kullanıyor.

### Adım 1 — ön eleme

Sorguların çoğu hiçbir listede yoktur (normal internet trafiği).
Bunları veritabanına hiç inmeden elemek için bellekte küçük bir
özet yapı tutuluyor: "bu alan adı kesinlikle listede yok" diyebiliyorsa
karar burada bitiyor.

Yanlış "belki var" demesi zararsız — yalnızca gereksiz bir arama.
Yanlış "yok" demesi ise yapısal olarak imkânsız, yani hiçbir engelli
alan adı bu elemeden kaçamaz.

### Adım 2 — sınıflandırma (LMDB)

Ön eleme "belki" derse LMDB'ye iniliyor. Arama **en uzun sonekten en
kısaya**, ilk bulunanı alarak:

```
com·instagram·cdn·a   → yok
com·instagram·cdn     → BULUNDU  {kategoriID: 3, servisID: 12}
```

`cdn.instagram.com` kayıtlı olduğu için daha genel olan
`instagram.com`'a hiç bakılmıyor — en özgül kayıt kazanıyor.

Sayılar RAM sözlüğüyle isme çevriliyor: `3 → "sosyal_medya"`,
`12 → "instagram"`. Bu bir dizi indekslemesi; yeni nesne ayrılmıyor.

### Adım 3 — tehdit kontrolü

Tehdit listesi açıksa `t` DBI'ında aynı sonek yürüyüşü yapılıyor.
Kapalıysa bu adım hiç çalışmıyor.

### Adım 4 — karar (RAM)

Artık elimizde alan adının **ne olduğu** var. Şimdi **ne yapılacağı**
soruluyor. Kurallara kapsam sırasıyla bakılıyor — en özgül kapsam
kazanır:

```
1. cihaz:192.168.1.42     (bu cihaza özel kural var mı)
2. grup:misafir           (bu gruba özel kural var mı)
3. global                 (herkese geçerli kural var mı)
```

Her kapsamda beş yola bakılıyor:

| | Ne arıyor | Nerede |
|---|---|---|
| a | Bu alan adına yazılmış kural (`tam` / `alt_alan_adlari`) | `Kurallar[kapsam]` trie |
| b | Bilinen markanın alan adları (`tüm benzerleri`) | `BenzeriBilinenDomainleri[kapsam]` trie |
| c | Marka adı alan adının içinde geçiyor mu (`benzeri`) | `BenzeriOtomatlari[kapsam]` otomat |
| d | Bu **platforma** yazılmış kural | `ServisKurallari[kapsam][12]` |
| e | Bu **kategoriye** yazılmış kural | `KategoriKurallari[kapsam][3]` |

Senaryomuzda (b) tutuyor: kullanıcı "instagram benzeri → engelle"
yazmış, `cdn.instagram.com` da Instagram platformunun bilinen alan
adlarından biri.

### Adım 5 — zaman kontrolü

Kuralın bir zaman planı varsa (`ZamanPlaniID`), şu an o planın kapsadığı
bir aralıkta mıyız diye bakılıyor. Değilse kural uygulanmıyor.

### Adım 6 — kararın taşınması ve uygulanması

```go
karar.Karar{
    Aksiyon:  "block",
    KuralID:  "71",
    Kategori: "sosyal_medya",   // Adım 2'den
    Servis:   "instagram",      // Adım 2'den
}
```

Aksiyona göre yanıt:

| Aksiyon | Ne oluyor |
|---|---|
| `allow` | Sorgu yukarıya iletilir, normal yanıt döner |
| `watch` | Engelleme yok; kayıtta etiketlenir |
| `block` | NXDOMAIN — istemciye "böyle bir site yok" görünür |
| `deny` | Yapılandırılmış uyarı adresine yönlendirilir |

Karar `context` üzerinden `querylog`'a taşınıyor, o da `Event`'i
OpenObserve'e yazıyor.

### Özet — hangi soru nerede cevaplanıyor

```
"Bu alan adı ne?"        → LMDB      (milyonlarca kayıt, günlük değişir)
"Buna ne yapılmalı?"     → RAM       (yüzlerce kural, anında değişir)
"Şimdi geçerli mi?"      → RAM       (zaman planları)
"Kim sordu?"             → RAM       (cihaz grupları)
```

---

## 8. SQLite'ın kaldırılması — neyin yerine ne geliyor

Bugün SQLite iki dosyada 19 tablo tutuyor (ölçüldü):

```
data/querylog.db   16 tablo   kategori_domain 296, servisler 172, kategoriler 15, kalanı 0
data/auth.db        3 tablo   users 1, sessions 1, audit 2
```

### 5.1 SQL'in bedava verdiği ve elle yazılacak olan şeyler

Dürüst liste — bunlar geçişin gerçek işi:

| SQL özelliği | Bugün nerede | LMDB karşılığı | Zorluk |
|---|---|---|---|
| `PRIMARY KEY` | tüm tablolar | DBI anahtarının kendisi | Bedava |
| `ORDER BY domain` + `LIMIT/OFFSET` | panel sayfalama | İmleç `SET_RANGE` + N adım — **SQL'den hızlı** (OFFSET taraması yok) | Bedava |
| `COUNT(*)` | panel göstergeleri | `txn.Stat(dbi).Entries` | Bedava |
| `UNIQUE INDEX idx_kural_hedef` | `politika_kurallari` | **İkincil DBI** `kural_ix`: `hedefTipi‖hedef‖kapsamTipi‖kapsam → kuralID`. Ekleme önce buraya bakar | Orta |
| `CHECK(aksiyon IN (...))` | 6 tabloda | Go doğrulaması — **zaten var** (`politika.go:dogrula`) | Bedava |
| `AUTOINCREMENT` | 4 tabloda | `meta` DBI'da sayaç; yazma txn'i içinde artırılır (tek yazar olduğu için yarış yok) | Kolay |
| `REFERENCES` (FK) | preset, zaman planı | Uygulama düzeyinde kontrol — silmeden önce bağlı kayıt taraması | Orta |
| `INSERT OR IGNORE` | tohumlama | `Get` + yoksa `Put` (aynı txn içinde) | Kolay |
| `GROUP BY kategori` | kategori dağılımı | `kategori_ix` DBI: `kategoriID‖ters_domain → ∅`, sayım imleçle | Orta |
| Çok tablolu transaction | tohumlama, preset materyalizasyon | **LMDB'de daha güçlü** — bir `Update` txn'i TÜM DBI'ları kapsar | Bedava |

**LMDB'nin SQLite'a üstün olduğu iki yer:** sıralı gezinme (sayfalama
OFFSET taraması gerektirmiyor) ve `COUNT` (sabit zamanlı).

### 5.2 İki ayrı env

```
data/filtre.lmdb/     DNS kararı için gereken her şey  (harita: 2 GB)
data/auth.lmdb/       kullanıcı, oturum, denetim       (harita: 64 MB)
```

**Neden ayrı:** LMDB env başına **tek yazar**. Oturum yazmaları
(her girişte, her yenilemede) kural yazmalarıyla sıraya girerdi. Ayrı
env'ler bağımsız yazar demek. Ayrıca auth verisi DNS yolunda hiç
okunmuyor — aynı mmap'te olmasının faydası yok.

---

---

## 9. Tam DBI listesi

### 9.1 Yönetim DBI'ları (DNS yolunda okunmaz, açılışta/panelde)

| DBI | Anahtar | Değer | Yerini aldığı tablo |
|---|---|---|---|
| `kural` | kuralID u64 (big-endian) | kural kaydı | `politika_kurallari` |
| `kural_ix` | hedefTipi‖hedef‖kapsamTipi‖kapsam | kuralID | `idx_kural_hedef` (UNIQUE) |
| `kategori` | kategoriID u16 | `{anahtar, ad}` | `kategoriler` |
| `servis` | servisID u16 | `{id, ad, kategoriID, kaynak}` | `servisler` |
| `sd` | servisID u16 (BE) ‖ ters_domain | ∅ | *(yeni — bkz. 9)* |
| `kategori_ix` | kategoriID u16 (BE) ‖ ters_domain | ∅ | `idx_kategori_domain_kategori` |
| `cihaz` | clientIP | ad | `device_names` |
| `grup` | clientIP | grup | `cihaz_gruplari` |
| `gizli` | clientIP | zaman | `gizlenen_cihazlar` |
| `preset` | presetID u32 | kayıt | `kategori_presetleri` |
| `preset_g` | presetID‖servisID | aksiyon | `kategori_preset_girdileri` |
| `atama` | kapsamTipi‖kapsam‖kategori | presetID | `preset_atamalari` |
| `zplan` | planID u32 | kayıt | `zaman_planlari` |
| `zaralik` | planID‖sıra | kayıt | `zaman_plani_araliklari` |
| `zuye` | birleşikID‖üyeID | ∅ | `zaman_plani_uyeleri` |
| `mezar` | `d:`ters_domain \| `k:`kategori | zaman | *(yeni — bkz. 10)* |
| `kaynak_meta` | indirme adresi | `{etag, son_degisim, son_kontrol, satir}` | `katalog_meta` |
| `meta` | metin anahtar | sayaçlar, sürüm | *(yeni)* |

`sni_events` tablosu **taşınmıyor** — bugün 0 satır ve M8'de yazılacak
sniffer henüz yok. O zaman geldiğinde kendi DBI'ı olarak eklenir.

### 9.2 `kaynak` baytı: kimlik, öncelik değil

Saklanan değer kaynağın **kimliği**; önceliği bir haritadan türetilir.
İkisi aynı şey **değil** — çünkü iki kaynak aynı önceliği paylaşıyor:

| bayt | sabit | öncelik |
|---|---|---|
| 0 | `KaynakGomulu` | 0 |
| 1 | `KaynakKatalogHaGeZi` | 2 |
| 2 | `KaynakKatalogTurkAdfilter` | 2 |
| 3 | `KaynakKatalogV2fly` | 3 |
| 4 | `KaynakKatalogAdGuard` | 4 |
| 5 | `KaynakElle` | 5 |

Önceliği bayta gömseydik HaGeZi ile Turk-Adfilter ayırt edilemezdi ve
panelde "bu sınıflandırma nereden geldi" sorusu cevapsız kalırdı.

**meta-rules-dat kaldırıldı.** Kullanıcı kararı: ayrı bir katalog
kaynağı olarak gerekli değil. Kaynak listesi beşten dörde iniyor
(gömülü, AdGuard, v2fly, HaGeZi, Turk-Adfilter). Mevcut
`KaynakKatalogMetaRules` değeri yalnızca eski satırların okunabilirliği
için tanımlı kalır, yeni yazımda kullanılmaz.

---

## 10. Üç engelleme modu ve ölçeklenmesi

`storage/politika.go` üç eşleme türü tanımlıyor. Hiçbiri diske
inmiyor — hepsi RAM'de, çünkü kullanıcı kuralları yüzlerce satır.



### 10.5 `sd` DBI — ne işe yarıyor, senaryo ile

### 9.1 Hangi problemi çözüyor

`benzeri` eşlemesinin iki katmanı var (`storage/katalog.go:724`,
`dnsfilter/setup.go:333`):

1. **Alt dize araması:** "instagram" token'ı `x-instagram-cdn` gibi
   *içinde* geçen adları yakalar (Aho-Corasick).
2. **Bilinen marka genişlemesi:** token bir servis kimliğiyle **birebir**
   eşleşiyorsa, o servisin **bilinen tüm alan adları** da eşleşir —
   `cdninstagram.com`, `instagram.fbom1-1.fna.fbcdn.net` gibi, içinde
   "instagram" geçmeyenler dahil.

İkincisi olmasa `fbcdn.net` üzerinden Instagram trafiği kaçardı — alt
dize araması onu yakalayamaz.

### 9.2 Bugün nasıl kuruluyor ve neden çalışmaz

`setup.go:295-305` her yüklemede `servisAlanAdlari` haritasını **tüm
girdileri dolaşarak** kuruyor:

```go
for _, g := range girdiler {          // 5M kez
    if g.ServisID == "" { continue }
    servisAlanAdlari[g.ServisID] = append(servisAlanAdlari[g.ServisID], g.Domain)
}
```

Kullanıcı bir `benzeri` kuralı yazdığında bu dolaşma tekrarlanıyor.
5M girdide bu saniyeler sürer — **anlık kural etkisi imkânsız**.

### 9.3 `sd` ile nasıl oluyor

```
DBI "sd":  servisID(2 bayt BE) ‖ ters_domain  →  ∅
```

Big-endian: aynı servisin kayıtları bayt sıralamasında **bitişik** kalsın
diye. Yani `servisID=12` öneki ile bir imleç taraması, o servisin
**yalnızca** kendi alan adlarını verir.

**Senaryo — kullanıcı "instagram benzeri → engelle" yazıyor:**

```
1. Panel POST /api/kural  { hedef:"instagram", esleme:"benzeri", aksiyon:"block" }

2. LMDB yazma txn'i (TEK transaction -- ya hepsi ya hicbiri):
     kural_ix'te çakışma var mı?  → yok
     meta.sonraki_kural_id → 71, artır
     kural[71] = {hedef:"instagram", esleme:"benzeri", ...}
     kural_ix["domain\0instagram\0global\0"] = 71

3. state.KurallariYenile() → kuralDurumunuYukle()

4. "instagram" bir servis kimliği mi?
     an.servisAnahtari["instagram"] → 12     (RAM, 172 girdilik harita)
     EVET

5. sd DBI'da imleç:
     Seek([0x00 0x0C])                       // servisID=12 öneki
     while anahtar[0:2] == [0x00 0x0C]:
         ters_domain := anahtar[2:]
         BenzeriBilinenDomainleri["global"].Ekle(duzDomain, kural)
         Next()
     → instagram'ın ~200 alan adı, MİKROSANİYELER

6. BenzeriOtomatlari["global"].Ekle("instagram", kural)   // alt dize için

7. f.kural.Store(yeniKuralDurumu)            // atomik takas
   → bir sonraki DNS sorgusu yeni kuralı görür
```

**5M dolaşma yok. `f.anlik`'a hiç dokunulmadı.**

### 9.4 10.000 `benzeri` kuralı olursa — ölçeklenme

Kullanıcı sorusu: 10.000 "tüm benzerleri" kuralı konursa ne olur?

İki bileşen ayrı ayrı ölçeklenir:

| Bileşen | 10.000 kuralda | Sınır |
|---|---|---|
| **Aho-Corasick otomatı** (alt dize) | `otomat.go` ölçümü: 1.000 token ~1,2 MB, arama 191 ns ve **token sayısından bağımsız** | Rahat — 10.000 token ~12 MB |
| **Bilinen marka trie'si** | 10.000 kuralın kaçı bir servis kimliğiyle eşleşiyor? En fazla 172 (servis sayısı kadar) | **Yapısal üst sınır var** |

**Kritik nokta:** bilinen marka genişlemesi yalnızca token bir **servis
kimliğiyle birebir eşleştiğinde** devreye giriyor. Servis sayısı 172.
Yani 10.000 kural yazılsa bile genişleyen kural sayısı ≤ 172 ve trie'ye
giren alan adı sayısı ≤ tüm servislerin alan adları toplamı (~binler).

**Dikkat edilecek nokta kurulum süresi.** Kural durumu her
değişiklikte yeniden kuruluyor ve bu iş kural sayısıyla doğrusal
büyüyor: panelden tek bir kural eklendiğinde 10.000 kuralın tamamı
yeniden trie'ye ve otomata giriyor. Arama tarafında sorun yok
(otomat token sayısından bağımsız), yazım tarafında var.

**İleriye dönük optimizasyon (kapsam dışı, gerekirse):** artımlı
güncelleme — yeni kuralı var olan trie'nin **kopyasına** ekleyip takas
etmek yerine, kapsam bazında yalnızca değişen kapsamın yapısını yeniden
kurmak. Kullanıcının kuralları genelde tek kapsamda yoğunlaştığı için
kazanç sınırlı görünüyor. Bu yüzden **şimdi
yapılmıyor**, ama `KuralDurumu` kapsam bazlı haritalar tuttuğu için
yapıya engel yok.

---

## 11. Kategori yönetimi — tohumlama ve kullanıcı düzenlemeleri

**Kullanıcı tespiti:** *"Gömülü listenin her açılışta yeniden eklenmesi
yanlış; zaten binary'ye gömülü. Kullanıcı değişiklikleri kalıcı
olmuyor, bu büyük sorun."*

**Tespit doğru.** `storage/kategori.go:668 KategorileriTohumla()` her
açılışta çalışıyor ve `KategoriSil` yorumu bunu açıkça kabul ediyor:
*"Gomulu liste bir sonraki acilista yeniden tohumlanacagi icin... kalici
bir silme istiyorsa kullanici bunun yerine 'elle' bir duzeltme koymali."*

### 11.1 Tohumlama BİR KEZ

```
açılışta:
  gomuluSurum := gömülü listenin sürümü (binary'ye gömülü sabit)
  meta.tohum_surumu okunur
  if meta.tohum_surumu == gomuluSurum:
      HİÇBİR ŞEY YAPMA          ← normal açılış
  else:
      tohumla(yalnızca EKSİK olanları, mezar taşlarını atlayarak)
      meta.tohum_surumu = gomuluSurum
```

Gömülü liste yalnızca **binary güncellenince** değişebilir. Sürüm
karşılaştırması bunu tam olarak yakalıyor. Normal açılışta tohumlama
kodu hiç çalışmıyor — hem sorun çözülüyor hem açılış hızlanıyor.

### 11.2 Veri modeli değişikliği: kategori artık servisten türüyor

**Kullanıcı sorusu:** *"Domain olarak tutmak konusunda emin değilim;
sonuçta platform olarak kategorilerde tutuyoruz, buna bağlı çok domain
var."*

Bu soru tasarımın en önemli düzeltmesine götürdü.

**Bugünkü model (denormalize):** her domain satırı hem `kategori` hem
`servis_id` taşıyor. Yani `instagram.com`, `cdninstagram.com`,
`instagram.fbcdn.net`... hepsinde `kategori="sosyal_medya"` **ayrı ayrı
yazılı**. Sonuç: Instagram'ı "sosyal_medya"dan başka bir kategoriye
taşımak, **o servise ait tüm domain satırlarını yeniden yazmayı**
gerektiriyor.

**Yeni model (normalize):** kategori **servisin** özelliği, domain'in
değil.

```
DBI "servis":  servisID → { id:"instagram", ad:"Instagram", kategoriID:3, kaynak }
DBI "s":       ters_domain → [kategoriID][servisID][kaynak][bayrak]
                              ↑ YALNIZCA servisID==0 iken anlamlı
```

Okuma kuralı:

```
if servisID != 0:
    kategori = an.servisKategori[servisID]    ← RAM, 172 girdi, YETKİLİ kaynak
else:
    kategori = an.kategoriAdlari[kategoriID]  ← servissiz domain'ler için
```

**Kazanç:**

| İşlem | Bugün | Sonra |
|---|---|---|
| Platformu başka kategoriye taşı | O(domain sayısı) — binlerce yazma | **O(1) — tek yazma** (`servis` DBI) |
| Kategoriyi yeniden adlandır | `kategoriler` tablosunda 1 satır | **O(1)** (`kategori` DBI) |
| Kategori dağılımını hesapla | `GROUP BY` | `kategori_ix` imleç sayımı |

`servisID==0` durumu korunuyor çünkü bugün `servis_id` boş olabilen
satırlar var (HaGeZi'nin `sifreli_dns`/`cihaz_telemetri` girdileri gibi —
bunlar bir platforma değil doğrudan bir kategoriye ait).

### 11.3 Kullanıcı düzenlemelerinin tamamı — hepsi kalıcı

| İşlem | Nasıl | Kalıcılık |
|---|---|---|
| **Kategori adını değiştir** | `kategori[3] = {anahtar:"sosyal_medya", ad:"Sosyal Ağlar"}` | Tohumlama artık çalışmıyor (10.1) |
| **Yeni kategori oluştur** | `meta.sonraki_kategori_id`, `kategori` DBI'a ekle | Kalıcı |
| **Platformu başka kategoriye taşı** | `servis[12].kategoriID = 7` — tek yazma | Kalıcı |
| **Kategoriye yeni platform ekle** | `servis` DBI'a ekle + alan adları `s` ve `sd`'ye | Kalıcı |
| **Platformu sil** | `mezar["s:instagram"]`; `sd` önekiyle domainleri `s`'den sil | Katalog geri getiremez |
| **Tek domain'i sil** | `mezar["d:"+ters_domain]`; `s`'den sil | **Katalog ve gömülü liste geri getiremez** |
| **Kategoriyi kalıcı sil** | `mezar["k:"+anahtar]`; bağlı servisler kategorisiz kalır (panel uyarır) | Kalıcı |

**`mezar` DBI kuralı:** katalog içe aktarımı ve gömülü tohumlama, mezar
taşındaki hiçbir anahtarı yazmaz. Yalnızca **kullanıcının kendi elle
işlemi** mezar taşını kaldırır.

Bu, bugünkü `kategori_kalici_silinmis` tablosunun genelleştirilmiş hali:
kategori + servis + domain, üçü de aynı mekanizmayla korunuyor.

---

## 12. Katalog kaynakları — çakışma, tekrar, bellek

### 12.1 Kaynaklar (meta-rules çıkarıldı)

| Kaynak | Ne getirir | Ölçek |
|---|---|---|
| Gömülü `kategoriler.json` | curated servis + kategori | yüzler |
| AdGuard HostlistsRegistry | servis kataloğu | binler |
| v2fly domain-list-community | kullanımdaki servisleri zenginleştirme | binler |
| HaGeZi (dar liste) | şifreli DNS, cihaz telemetrisi | on binler |
| Turk-Adfilter | TR reklam/izleyici | on binler |
| USOM *(yeni)* | tehdit — ayrı DBI | milyonlar |

### 12.2 Aynı domain birden çok kaynakta olursa

**Çözülmüş durum, mekanizma korunuyor:** öncelik haritası (6.4). Yazma
anında düşük öncelikli kaynak yükseğin üzerine yazamaz. Projeksiyon
kurucusu tüm kaynakları **tek bir yazma transaction'ında** işlediği için
sıra bağımlılığı da ortadan kalkıyor: her domain için en yüksek öncelikli
kayıt seçilip **bir kez** yazılıyor.

### 12.3 Alt alan adı çakışması — çakışma değil, özellik

`instagram.com` AdGuard'dan, `cdn.instagram.com` v2fly'dan gelirse
**ikisi de saklanır**. Çakışma yok: sorgu anında "en uzun sonek kazanır"
kuralı daha özgül olanı seçer. Bu, `domainmatch`'in zaten var olan
semantiği.

### 12.4 Bellek — asıl soru

**Kullanıcı endişesi:** kaynaklar + USOM + kullanıcı kuralları birikince
RAM şişer mi?

**Hayır — geçişin bütün amacı bu.** RAM'de kalan şeyler ve üst sınırları:

| Yapı | RAM maliyeti | Veri büyüyünce ne olur |
|---|---|---|
| Sınıflandırma (`s`) | **yok** | mmap'te; işletim sistemi baskı altında geri alabilir |
| Tehdit (`t`) | **yok** | aynı |
| Ters indeksler (`sd`, `kategori_ix`) | **yok** | aynı |
| Ön eleme özeti | kayıt başına birkaç bit | kayıt sayısıyla doğrusal, katsayısı çok küçük |
| Kategori/servis sözlükleri | birkaç KB | sabit (15 + 172 girdi) |
| Kullanıcı kuralları (trie + otomat) | kural sayısıyla orantılı | kullanıcı kaç kural yazarsa |
| Okuma transaction havuzu | ihmal edilebilir | çekirdek sayısıyla sabit |

**Yapısal sonuç:** katalog ve tehdit listeleri ne kadar büyürse büyüsün
RAM'e giren tek şey ön eleme özeti. Milyonlarca kayıt eklemek RAM'i
kayıt sayısı kadar değil, kayıt başına birkaç bit kadar büyütür.
Gerçek rakamlar sistem çalıştıktan sonra ölçülecek (Bölüm 15, Faz 0).

### 12.5 Kaynak arayüzü akışa çevriliyor

Bugün `Indir` tüm listeyi `[]KategoriGirdisi` olarak döndürüyor — USOM
ölçeğinde bu, LMDB'yle kurtardığımız belleği içe aktarım sırasında geri
harcar.

```go
type KatalogKaynagi interface {
    Indir(ctx context.Context, kos *KosulluGet, force bool,
          yaz func(KategoriGirdisi) error) error
}
```

Kaynak her satırı okudukça `yaz` çağırır; `yaz` doğrudan LMDB yazma
transaction'ına gider. Bellek tepe noktası satır sayısından bağımsız
hale gelir. Kaynak, hedefin ne olduğunu bilmez — bu, geçiş sırasında
eski ve yeni hedefe paralel yazıp karşılaştırmayı da mümkün kılar.

**Korunan tasarım kararları:** kaynak başına bağımsız yapı, adres başına
ETag/`If-None-Match` önbelleği, iki düzeyli hata izolasyonu (kaynaklar
arası ve dosya bazında), GPL verisinin depoya gömülmemesi.

---

## 13. Güncelleme takvimi

### 13.1 USOM: günlük (kullanıcı kararı)

v1 saatlik öneriyordu. Kullanıcı kararı **günlük**. Tüm kaynaklar aynı
gece penceresinde yenileniyor — ayrı zamanlayıcı gerekmiyor, tasarım
sadeleşiyor.

### 13.2 Kaçırılan çalıştırma — kullanıcının önerisi değerlendirildi

**Öneri:** güncellenme tarihlerini kontrol et, 04:00-06:00 arasında
istek at, güncellendiyse bayrakla durdur.

**Değerlendirme: sağlam, iki eklemeyle.**

| Öneri bileşeni | Değerlendirme |
|---|---|
| Güncelleme tarihi kontrolü | **Doğru.** `kaynak_meta.son_kontrol` bu veriyi zaten tutuyor, yeni alan gerekmiyor |
| 04:00-06:00 penceresi | **Doğru ve gerekli.** Sabit 04:00 yerine pencere içinde **rastgele** bir an seçilmeli — aynı kaynağa (GitHub raw) binlerce kurulum aynı saniyede vurmasın |
| Güncellendiyse bayrak | **ETag zaten bunu yapıyor** (`If-None-Match` → 304 → yazma yok). Ayrı bayrak gereksiz tekrar olur |

**Eklenmesi gerekenler:**

1. **Açılışta telafi:** `son_kontrol` 24 saatten eskiyse **hemen**
   çalıştır. Makine gece kapalıysa bugünkü tasarımda yenileme
   haftalarca kaçabiliyor.
2. **Üstel geri çekilme:** ağ hatasında hemen tekrar deneme; 15 dk,
   30 dk, 1 sa... En fazla 3 deneme, sonra ertesi güne bırak.

**Nihai mekanizma:**

```
her açılışta ve her gün 04:00-06:00 arası rastgele bir anda:
  her kaynak için:
    if şimdi - kaynak_meta[adres].son_kontrol < 24sa:  atla
    ConditionalGet(adres, etag)          ← 304 ise yazma yok
    if 304:  son_kontrol = şimdi; devam
    if 200:  akışla LMDB'ye yaz
    if hata: geri çekilme kuyruğuna al (en fazla 3 deneme)
  hepsi bittiğinde: yeni anlık görüntüyü takas et
```

---

## 14. OpenObserve tarafı — 100k QPS analizi

Kullanıcının paylaştığı analiz değerlendirildi. **Yapısı sağlam.**
Dayandığı sabitleri koddan doğruladım:

| İddia | Kod | Durum |
|---|---|---|
| Kanal kapasitesi 262.144 | `sink.go:99` `buffer*sinkIscilSayisi`, `setup.go:47` buffer=32768, `sink.go:46` işçi=8 → 32768×8 | **Doğru** |
| `ingestZamanAsimi` 15 sn | `openobserve.go:31` | **Doğru** |
| `sorguZamanAsimi` 10 sn | `openobserve.go:32` | **Doğru** |
| `is_partial` hata döndürüyor | `openobserve.go:186` alan mevcut | **Doğru** |
| Kuyruk üst sınırı 200 MB | Sabit adıyla bulunamadı | **Doğrulanamadı** — argümanın yapısı yine de geçerli |

**Not:** v1'de "buffer 8192" yazmıştım — o README'deki *örnek*, kod
varsayılanı 32768. Paylaşılan analiz bu noktada v1'den doğru.

### 14.1 Sonuç: bu plana dahil DEĞİL, ama sırada

Analizin ana tespiti doğru: **100k QPS'te darboğaz sınıflandırma araması
değil log yolu.** Bu plan sınıflandırma tarafını çözüyor (10× pay).
Log tarafı ayrı bir tasarım gerektiriyor çünkü:

- Çözümü **mimari** (OpenObserve cluster, nesne depolama, 5-7 TB) —
  kod değişikliğiyle kapanmıyor
- Bu plandaki hiçbir karara bağımlı değil, paralel ilerleyebilir

**Ama üç şey 10k QPS civarında bile gerekiyor** ve hangi hedef seçilirse
seçilsin yapılacaklar listesinde:

1. **Ingest gövdesini gzip'le** — ölçülen 10,8×, en yüksek getirili tek
   değişiklik
2. **`map[string]any` yerine etiketli struct** — serileştirmede 3-5×
3. **Saatlik rollup akışı** — panel sorgularının 30 günlük pencerede
   zaman aşımına düşmesini önleyen tek yol

Üçü de bu planın kapsamı dışında, ayrı bir spec'e.

### 14.2 Bu plandan etkilenen tek nokta

`Event.Category` ve `Event.Service` alanları bugün sınıflandırma
trie'sinden doluyor (`querylog.go:209-210`). Yeni tasarımda LMDB'den
gelecekler — **alan adları ve anlamları değişmiyor**, yalnızca kaynak
değişiyor. OpenObserve şeması ve panel etkilenmiyor.

Ayrıca ölçülen bir gerçek: canlı veritabanında **296 sınıflandırma
kaydı** var ve hiç katalog indirilmemiş. Yani bugün `category`/`service`
alanları sorguların büyük çoğunluğunda **boş**. Bu bir kod hatası değil,
katalog kapsamı sorunu — katalog indirmeleri çalıştırılınca kendiliğinden
düzelir.

---

## 15. Geçiş fazları

Her faz kendi başına doğrulanabilir ve geri alınabilir.

| Faz | İş | Çıktı |
|---|---|---|
| **0** | Projenin kendi `bellek_test.go` / `olcum_bench_test.go` testlerini 100Bin/1M/5M koş, kaydet | "Önce" sütunu |
| **1** | CI'ı cgo'lu derlemeye çevir; `lmdb-go` bağımlılığı ekle; env açma/kapama, harita boyutu, txn havuzu (`internal/lmdbdepo`) | LMDB altyapısı, test kapsamlı |
| **2** | `Siniflandirici` arayüzü; bugünkü trie arkasına alınır | Davranış değişmez, testler geçer — **dikiş açılır** |
| **3** | `storage` paketinin LMDB karşılığı: DBI düzeni (6.3), `kural_ix`, sayaçlar, mezar taşları | SQLite ile **paralel** çalışır, henüz devrede değil |
| **4** | Çift yazma + karşılaştırma: her panel işlemi hem SQLite'a hem LMDB'ye; sonuçlar test altında karşılaştırılır | **Denklik kanıtı** |
| **5** | LMDB sınıflandırıcı + bloom + txn havuzu devreye; Corefile direktifiyle seçilebilir, varsayılan hâlâ trie | Yan yana ölçüm |
| **6** | A/B kuşağı ayrımı (7.2): `FiltreDurumu` ikiye bölünür, `sd` indeksi devreye | **Kullanıcı kuralları anlık** |
| **7** | Varsayılan LMDB; SQLite okuma yolu kapanır | Ölçüm tekrarı, Faz 0 ile karşılaştırma |
| **8** | `modernc.org/sqlite` bağımlılığı ve `schema.sql` **silinir**; auth LMDB'ye taşınır; göç aracı (mevcut `.db` → `.lmdb`) | **SQLite projeden çıkar** |
| **9** | Tohumlama bir kez (10.1); normalize kategori modeli (10.2); mezar taşları (10.3) | Kullanıcı düzenlemeleri kalıcı |
| **10** | USOM `t` DBI'ı, opt-in bayrağı, öncelik kuralı | Tehdit listesi |
| **11** | Kaynak arayüzü akışa (11.5); güncelleme takvimi (12.2) | İçe aktarım belleği sabitlenir |

**Göç aracı (Faz 8) zorunlu:** kullanıcının mevcut `data/querylog.db` ve
`data/auth.db` dosyalarındaki veri kaybolmamalı. Tek yönlü, bir kez
çalışan bir dönüştürücü; başarılı olunca `.db` dosyaları `.db.yedek`
olarak bırakılır.

---

## 16. Test stratejisi

| Ne | Nasıl |
|---|---|
| **Denklik (en kritik)** | Faz 4'te çift yazma: aynı panel işlemi SQLite ve LMDB'ye; her okuma iki kaynaktan alınıp karşılaştırılır |
| **Sınıflandırma denkliği** | Trie ve LMDB implementasyonları geniş sorgu kümesinde **aynı kararı** vermeli. Kenar durumlar: sondaki nokta, büyük harf, IDNA, boş etiket, tek etiket, 127 etiket |
| **En uzun sonek** | `instagram.com` ve `cdn.instagram.com` birlikte kayıtlıyken `a.cdn.instagram.com` → **cdn** kaydı |
| **Etiket sınırı** | `notinstagram.com`, `instagram.com` kuralıyla eşleşmemeli |
| **Bloom yanlış negatif YOK** | Tüm kayıtlı domainler için `BelkiVar` **her zaman** true dönmeli — bu bir güvenlik değişmezi |
| **Anlık kural** | Kural yazıldıktan sonraki ilk sorgu yeni kararı almalı; `anlik.surum` değişmemiş olmalı |
| **`sd` genişlemesi** | "instagram benzeri" kuralı, `fbcdn.net` üzerindeki Instagram alan adlarını da yakalamalı |
| **Txn havuzu sızıntısı** | Uzun yük testi sonunda `env.ReaderList()` boş olmalı; "readers full" hiç görülmemeli |
| **Takas güvenliği** | Yük altında anlık görüntü takası; panik yok, kayıp sorgu yok, eski env sızmıyor |
| **Yarım yenileme** | Projeksiyon ortasında iptal → eski env bozulmamış |
| **Harita boyutu dolması** | `MDB_MAP_FULL` hatası ele alınmalı — servis çökmemeli, uyarı + mevcut anlık görüntüyle devam |
| **Göç aracı** | Gerçek `querylog.db` ile: satır sayıları ve içerik birebir |
| **Ölçek** | 100Bin/1M/5M bellek + gecikme; `bellek_test.go` deseni korunur |
| **Eşzamanlılık** | `-race` ile eşzamanlı okuma + takas + kural yazma |

---

## 17. Riskler

| # | Risk | Etki | Azaltma |
|---|---|---|---|
| R1 | **cgo**: temiz bir Windows'ta gcc yoksa derleme kırılır | Dağıtım | CI'da gcc kurulum adımı; README'de araç zinciri şartı; hazır binary yayınla |
| R2 | **Harita boyutu dolarsa** (`MDB_MAP_FULL`) yazma durur | Katalog güncellenemez | Boyut izleme + %80'de uyarı; yeniden başlatmayla büyütme; 2 GB varsayılan geniş |
| R3 | **Windows'ta harita boyutu anında gerçek disk olarak ayrılıyor** (dosya seyrek değil — doğrulandı) | Disk | Ölçülü varsayılan (2 GB), yapılandırılabilir, kurulumda alan kontrolü |
| R4 | Txn havuzu sızıntısı → "readers full" | Servis kesintisi | `sync.Pool` **yasak** (2.4); sabit kanal; yük testinde `ReaderList` kontrolü |
| R5 | Eski env erken kapatılırsa uçuştaki sorgu panikler | Çökme | Referans sayımı + grace süresi; `-race` altında yük testi |
| R6 | Tek yazar: projeksiyon kurulurken panel yazması bekler | Panel gecikmesi | Projeksiyon **ayrı env dosyasına** kurulur, sonra takas — panel yazmaları ayrı env'de |
| R7 | A/B ayrımı geçici tutarsızlık penceresi açar | Geçici eksik engelleme | Pencere ms mertebesinde ve güvenli yönde ("hiçbir alan adı baştan engelli değil"); test edilecek varsayım |
| R8 | SQL'in bedava verdiği kısıtlar (UNIQUE, FK) elle yazılıyor | Veri tutarsızlığı | Faz 4 çift yazma karşılaştırması; 6.780 satırlık mevcut test paketi korunuyor |
| R9 | 100k QPS'te log yolu darboğaz | Kayıt kaybı | Bölüm 13 — ayrı spec |

---

## 18. Açık sorular (kullanıcı kararı bekliyor)

1. **USOM kaynak adresi ve formatı** — hangi uç nokta, hangi biçim?
   Artımlı (delta) besleme var mı?
2. **Tehdit listesi varsayılanı** — opt-in mi (bu planın önerisi,
   projenin "baştan engelli değil" ilkesiyle tutarlı) yoksa açık mı?
3. **`resolved_ips`** — ne için kullanılacak? "Panelde göstermek" ise
   OpenObserve yeterli; "karar anında IP'ye bakmak" ise ayrı DBI
   tasarıma eklenir. Teknik olarak mümkün: yazma DNS yolunda değil,
   mevcut kuyruktan toplu olarak yapılır.
4. **100k QPS gerçek hedef mi, tavan mı?** Ev/küçük ofis dağıtımında
   gerçekçi yük 100-1000 QPS. Cevap, Bölüm 13'ün (log yolu) aciliyetini
   belirliyor.
5. **Auth LMDB'ye mi taşınsın, yoksa dosya tabanlı mı?** 1 kullanıcı,
   1 oturum için ayrı bir env fazla gelebilir; şifrelenmiş tek bir JSON
   da yeterli olabilir.

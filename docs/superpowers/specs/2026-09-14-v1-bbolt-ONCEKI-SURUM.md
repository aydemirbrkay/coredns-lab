# Sınıflandırma katmanının bbolt'a taşınması — tasarım

**Tarih:** 14 Eylül 2026
**Durum:** taslak, kullanıcı incelemesi bekliyor
**Kapsam:** DNS sıcak yolundaki sınıflandırma aramasının RAM trie'sinden
mmap'li bir B+tree'ye taşınması; kullanıcı kurallarının anlık etkisi;
tehdit listesi (USOM) altyapısı; katalog güncelleme takvimi.

---

## 1. Amaç ve kısıt

**Hedef:** saniyede 100.000+ DNS sorgusuna, gelen alan adına göre karar
verebilen bir depolama katmanı.

**Bugünkü engel:** sınıflandırma (`domain → kategori + servis`) RAM'de bir
trie'de tutuluyor ve her kural değişikliğinde baştan kuruluyor. Ölçüldü
(bkz. Bölüm 2): 1M kayıtta **876 MB** kalıcı Go heap. 5M kayıtta ~4,4 GB.
Ayrıca tek bir kullanıcı kuralı değişikliği bu 5M kaydın tamamının
yeniden okunmasını ve yeniden ağaca kurulmasını tetikliyor
(`dnsfilter/setup.go:kurallariYukle`).

**Motor:** `go.etcd.io/bbolt` (saf Go, mmap'li B+tree, MVCC, sıfır
kopyalama okuma).

**Neden LMDB değil:** LMDB bir C kütüphanesi, tüm Go binding'leri cgo
gerektiriyor. Proje cgo'suz derlemeyi CI'da zorunlu tutuyor
(`.github/workflows/ci.yml`: *"yanlislikla cgo gerektiren bir bagimlilik
eklenirse... temiz bir Windows'ta bozulur"*) ve `modernc.org/sqlite`
tercihinin gerekçesi de bu (`storage/store.go:24`). bbolt, LMDB'nin
tasarımından türemiş saf Go karşılığı; ölçümler (Bölüm 2) hedefin 8
katını karşıladığını gösteriyor, dolayısıyla cgo bedelini ödemek için
gerekçe yok.

---

## 2. Ölçüm temeli

Ölçümler bu makinede (12 çekirdek, Windows), projenin **gerçek**
`domainmatch.Trie`'si ve bbolt v1.5.0 ile, 1.000.000 sentetik domain
üzerinde yapıldı. Domain üreteci `dnsfilter/bellek_test.go:GirdiUret` ile
aynı şekilde (değişken TLD, 0-3 alt alan adı derinliği).

### 2.1 Bellek (Go heap, her senaryo ayrı süreçte)

| Yapı | Go heap | bayt/kayıt | Disk |
|---|---|---|---|
| `Trie[Siniflandirma]` (bugünkü) | 876,05 MB | 918,6 | — |
| `map[string][8]byte` | 98,77 MB | 103,6 | — |
| **bbolt** | **0,00 MB** | **0** | 64,0 MB |

Trie'de kayıt başına 3,71 düğüm oluştu. `domainmatch/otomat.go:14`
yorumundaki "1M kayıt için trie ~65MB" rakamı bu ölçümle çelişiyor;
fark domain şeklinden geliyor (ortak önek oranı). Gerçek katalog
verisinde sayı ikisinin arasında olacak — ama bbolt tarafı veriden
bağımsız olarak 0.

### 2.2 Arama gecikmesi (tek iş parçacığı)

| | İSABET | ISKA |
|---|---|---|
| trie (RAM) | 223 ns | 82 ns |
| bbolt, tek transaction | 1,02 µs | 2,08 µs |
| bbolt, sorgu başına `View()` | 1,46 µs | 2,26 µs |
| bbolt, soğuk (ilk 20 sorgu) | 26 µs | — |
| bbolt, tek `Get` | 0,432 µs | — |

### 2.3 Eşzamanlı verim (12 çekirdek, %20 isabet / %80 ıska)

| Desen | Verim | 100k QPS hedefinin katı |
|---|---|---|
| bbolt, sorgu başına `View()` | **842.064 sorgu/sn** | **8,4×** |
| bbolt, goroutine başına uzun tx | 1.335.194 sorgu/sn | 13,4× |
| trie (RAM, kilitsiz) | 12.508.490 sorgu/sn | 125× |

**Karar:** sorgu başına `View()` seçiliyor. En basit ve en güvenli desen,
hedefin 8 katını veriyor. Uzun ömürlü transaction havuzu, bloom filter ve
RAM önbelleği **kapsam dışı** — ölçüm gerektirmediğini gösteriyor.

### 2.4 Yazma

| İşlem | Süre | Verim |
|---|---|---|
| Sorgu başına `Update` (fsync) | 967,4 µs | 1.034 yazma/sn |
| Sorgu başına `Update` (NoSync) | 41,8 µs | 23.902 yazma/sn |
| 500'lük partiler halinde | 1,0 µs | 1.006.492 yazma/sn |
| Toplu yükleme (1M, tek tx) | 1,94 sn | 516.450 kayıt/sn |
| Açılış (mmap, trie kurma yok) | 6,4 ms | — |

**Sonuç:** DNS yolunda senkron yazma imkânsız (967 µs, sınıflandırma
okumasının 2.240 katı). Bu zaten projenin mevcut değişmezi
(`querylog/querylog.go:200`: *"DNS yolunda db.Exec ÇAĞIRILMAZ"*).
Toplu yazma bedava.

---

## 3. Merkezi fikir: değişim hızına göre üç kuşak

Bugün her şey tek bir `kurallariYukle` çağrısında birlikte kuruluyor ve
birlikte takas ediliyor. Bu, 100k QPS ve 5M kayıt ölçeğinde iki şeyi aynı
anda imkânsız kılıyor: düşük bellek **ve** anlık kural etkisi.

Plan, veriyi **değişim sıklığına** göre üç kuşağa ayırıyor:

| Kuşak | İçerik | Değişim | Nerede | Yenileme |
|---|---|---|---|---|
| **A — Kurallar** | politika kuralları, presetler, zaman planları, cihaz grupları | saniyeler (panel) | RAM (trie + otomat) + SQLite | **anında**, yalnız A |
| **B — Sınıflandırma** | domain → kategori + servis | günlük | **bbolt** | gece, dosya takası |
| **C — Tehdit** | USOM + engel listeleri (saf "engelli") | saatlik | **bbolt, ayrı kova** | kendi takvimi |

Üç kuşak **bağımsız** yenilenir ve **bağımsız** takas edilir. A'nın
yenilenmesi B ve C'ye dokunmaz — bugünkü davranışın aksine.

**Tutarlılık notu:** `setup.go:247` bugün kuralların ve sınıflandırmaların
BİRLİKTE takas edilmesini gerekçelendiriyor (*"ayri ayri yapilsaydi bir
sorgu yeni kategori kuralini eski siniflandirmayla eslestirip gecici
olarak yanlis karar verebilirdi"*). Bu gerekçe geçerli ama **yönü
tersine çevrilebilir**: kural bir kategoriyi hedefliyorsa ve o kategori
henüz sınıflandırmada yoksa sonuç "kural uygulanmadı" olur — yani
**engelleme eksik kalır, fazla engelleme olmaz**. Projenin açık
varsayılanı zaten bu yönde (*"hiçbir alan adı baştan engelli değil"*).
Geçici tutarsızlık penceresi milisaniyeler mertebesinde ve güvenli
yönde; bunun karşılığında kural değişikliği 5M satır beklemiyor.

---
## 4. Bilgi nereden geliyor — kaynak envanteri

| # | Kaynak | Bugünkü kod | Ne üretir | Ölçek | Kuşak | Hedef |
|---|---|---|---|---|---|---|
| 1 | **Gömülü liste** (`kategoriler.json`, binary'ye gömülü) | `storage/kategori.go:KategorileriTohumla` | servis + domain → kategori | yüzler | B | bbolt `s` |
| 2 | **AdGuard HostlistsRegistry** | `storage/katalog.go:VarsayilanKatalogAdresi` | servis kataloğu | binler | B | bbolt `s` |
| 3 | **v2fly domain-list-community** | `katalog.go:VarsayilanV2flyTabani` | kullanımdaki servisleri zenginleştirme | binler | B | bbolt `s` |
| 4 | **HaGeZi** (dar liste: doh, native.*) | `katalog.go:VarsayilanHaGeZiTabani` | şifreli DNS + cihaz telemetrisi | on binler | B | bbolt `s` |
| 5 | **meta-rules-dat (MetaCubeX)** | `katalog.go:VarsayilanMetaRulesTabani` | geosite sınıflandırma | yüz binler | B | bbolt `s` |
| 6 | **Turk-Adfilter** | `katalog.go:VarsayilanTurkAdfilterAdresi` | TR reklam/izleyici | on binler | B | bbolt `s` |
| 7 | **USOM** *(bugün YOK — bu planla geliyor)* | — | saf engel listesi | milyonlar | C | bbolt `t` |
| 8 | **Kullanıcı kuralları** (panel) | `storage/politika.go` | hedef + aksiyon + eşleme | yüzler | A | SQLite → RAM |
| 9 | **Kullanıcı sınıflandırma düzeltmeleri** (panel) | `kategori.go` `KaynakElle` | domain → kategori (öncelik 5) | yüzler | B | SQLite → bbolt |
| 10 | **Presetler / zaman planları / cihaz grupları** | `preset.go`, `zamanplani.go`, `cihazgrup.go` | kural türevi | onlar | A | SQLite → RAM |

**Gerçeğin kaynağı (source of truth) SQLite kalıyor.** bbolt, 1-7 ve
9'dan **türetilen**, her an silinip yeniden kurulabilen bir okuma
projeksiyonu. Bozulma senaryosunda kurtarma = dosyayı sil, yeniden kur.
Göç riski yok, geri dönüş her zaman mümkün.

---

## 5. bbolt düzeni — hangi nitelikler, hangi formatta

### 5.1 Dosya

```
data/siniflandirma.bolt          salt okunur açılır (ReadOnly: true)
```

### 5.2 Kovalar

```
kova "s"        SINIFLANDIRMA          ters_domain → 8 bayt (sabit)
kova "t"        TEHDIT (USOM vb.)      ters_domain → 6 bayt (sabit)
kova "sd"       SERVIS→DOMAIN ters indeks   servisID(2)+ters_domain → ∅
kova "kat"      KATEGORI SOZLUGU       u16 → "sosyal_medya"
kova "srv"      SERVIS SOZLUGU         u16 → "instagram"
kova "meta"     ANLIK GORUNTU BILGISI  anahtar → değer
```

### 5.3 Anahtar formatı (tüm domain kovalarında ortak)

```
cdn.instagram.com   →   "com\x00instagram\x00cdn"
```

Etiketler **ters**, ayırıcı **`0x00`**.

**Neden ters:** "en uzun sonek kazanır" araması, B+tree'de **önek**
aramasına dönüşür.

**Neden `0x00`, nokta değil:** `0x00` olası en küçük bayt. Bu sayede
`com\x00instagram` bayt sıralamasında **her zaman**
`com\x00instagram\x00...`'dan önce gelir; etiket sınırı sıralamada
korunur. Nokta ile bu garanti yok (`instagram2` araya girer).
Ayrıca `0x00` bir DNS etiketinde asla geçemez — çakışma imkânsız.

`domainmatch`'in "etiket sınırı korunur, `notinstagram.com` yanlış
eşleşmez" garantisi (`domainmatch/trie.go:9`) böylece anahtar formatının
kendisine gömülmüş olur.

### 5.4 `s` kovası — sınıflandırma değeri (8 bayt, sabit)

| ofset | boyut | alan | tip | neden burada |
|---|---|---|---|---|
| 0 | 2 | `kategoriID` | u16 | kategori kuralları bununla eşleşir |
| 2 | 2 | `servisID` | u16 | servis kuralları bununla eşleşir |
| 4 | 1 | `kaynak` | u8 | kaynak KİMLİĞİ (öncelik değil) — bkz. 5.4.1 |
| 5 | 1 | `bayraklar` | u8 | bit0 joker, bit1 tekrar kullanım için ayrılmış |
| 6 | 2 | `rezerv` | — | gelecek (güven skoru, kaynak alt-listesi) |

#### 5.4.1 `kaynak` baytı: kimlik, öncelik değil

Saklanan değer kaynağın **kimliği**; önceliği `storage/kategori.go:
kaynakOncelikleri` haritasından türetilir. İkisi aynı şey DEĞİL — çünkü
`katalog_hagezi` ve `katalog_turkadfilter` **aynı önceliği paylaşıyor**
(ikisi de 2). Önceliği bayta gömseydik bu iki kaynak ayırt edilemezdi ve
panelde "bu sınıflandırma nereden geldi" sorusu cevapsız kalırdı.

| bayt | sabit | öncelik |
|---|---|---|
| 0 | `KaynakGomulu` | 0 |
| 1 | `KaynakKatalogMetaRules` | 1 |
| 2 | `KaynakKatalogHaGeZi` | 2 |
| 3 | `KaynakKatalogTurkAdfilter` | 2 |
| 4 | `KaynakKatalogV2fly` | 3 |
| 5 | `KaynakKatalogAdGuard` | 4 |
| 6 | `KaynakElle` | 5 |
| 255 | `KaynakKatalog` (eski/geçiş değeri) | — yeniden yazılmaz |

Öncelik sırasının gerekçesi kodda ayrıntılı belgelenmiş
(`kategori.go:57-70`): v2fly zenginleştirme amaçlı olduğu için AdGuard'ın
altında, meta-rules deneysel olduğu için en altta, elle her zaman en
üstte.

**Neden string değil ID:** kategori (15) ve servis (172) düşük
kardinaliteli. String saklamak 5M kayıtta ~150 MB fazladan disk **ve her
okumada allocation** demek. ID ile değer sabit 8 bayt; `Get` doğrudan
mmap'e bakan bir slice döndürür — **sıfır kopyalama, sıfır allocation**.
Sıfır kopyalamanın somut anlamı budur.

**Neden `eklendi` ve `kaynak_adresi` taşınmıyor:** DNS yolunda hiç
okunmuyorlar. Panel gösterimi için gerekiyorlarsa SQLite'ta duruyorlar
(gerçeğin kaynağı orası).

**Neden `kaynak` sıcak yolda duruyor (DNS için gerekmese de):** yazma
önceliği kuralı (`kategori.go:30` — *"Dusuk oncelikli bir kaynak
yuksegin uzerine YAZAMAZ"*) bir satırı ezerken mevcut kaynağı bilmeyi
gerektiriyor. Aynı `Get` ile zaten geliyor, ayrı okuma gerekmiyor.

### 5.5 `t` kovası — tehdit listesi (6 bayt, sabit)

| ofset | boyut | alan | neden |
|---|---|---|---|
| 0 | 1 | `liste` u8 | `usom=1, ...` — panelde "hangi liste engelledi" |
| 1 | 1 | `bayraklar` u8 | bit0 joker |
| 2 | 4 | `eklendi` u32 | Unix gün — listeden düşenleri temizlemek için |

**Neden `s`'den ayrı kova:** (a) farklı anlam — burada kategori/servis
yok, saf "engelli"; (b) farklı ölçek — USOM milyonlarca satır; (c) farklı
takvim — tehdit beslemesi saatlik, katalog günlük; (d) aynı kovada
olsalardı her tehdit güncellemesi sınıflandırma sayfalarını da yeniden
yazardı (sayfa çalkalanması, dosya şişmesi).

### 5.6 `sd` kovası — servis → domain ters indeksi

```
anahtar: servisID(2 bayt, big-endian) ‖ ters_domain
değer:   ∅ (0 bayt)
```

**Neden var — bu kova planın kilit taşı.** Bugün `setup.go:295`
"bilinen marka genişlemesi" için `servisAlanAdlari` haritasını **5M
girdinin tamamını dolaşarak** kuruyor. Kullanıcı bir `benzeri` kuralı
yazdığında bu dolaşma tekrarlanıyor — yani anlık kural etkisi imkânsız
hale geliyor.

Bu ters indeksle: `benzeri` token'ı bir servis kimliğiyle eşleştiğinde,
o servisin domainleri `servisID` önekiyle **tek bir cursor taraması**
ile (yüzlerce kayıt, mikrosaniyeler) alınır. 5M dolaşma ortadan kalkar.

Big-endian: `servisID` öneki bayt sıralamasında bitişik kalsın diye.

### 5.7 `meta` kovası

| anahtar | tip | ne için |
|---|---|---|
| `surum` | u64 | anlık görüntü sürümü; panel "hangi katalog yüklü" |
| `kurulum` | u64 | Unix zaman — bu dosya ne zaman kuruldu |
| `kayit_s` / `kayit_t` | u64 | kova başına satır sayısı (panel göstergesi) |
| `kaynak_<ad>` | JSON | kaynak başına: ETag, son kontrol, satır sayısı |

---
## 6. RAM'de ne kalıyor

bbolt yalnızca **B ve C kuşağını** devralıyor. A kuşağının tamamı RAM'de
kalıyor — çünkü yüzlerce satır ve trie'de aramak 82-223 ns, bbolt'ta
1-2 µs; diske indirmek saf kayıp olurdu.

```go
// A kuşağı — panelden değişir, ANINDA yeniden kurulur (~1 ms)
type KuralDurumu struct {
    Kurallar                 map[string]*domainmatch.Trie[storage.Kural]
    BenzeriOtomatlari        map[string]*domainmatch.Otomat[storage.Kural]
    BenzeriBilinenDomainleri map[string]*domainmatch.Trie[storage.Kural]
    ServisKurallari          map[string]map[string]storage.Kural
    KategoriKurallari        map[string]map[string]storage.Kural
    CihazGruplari            map[string]string
    ZamanPlanlari            map[int64]storage.ZamanPlani
}

// B/C kuşağı — katalog yenilenince takas edilir
type Anlik struct {
    db             *bolt.DB
    kategoriAdlari []string   // kategoriID -> "sosyal_medya"  (15 girdi)
    servisAdlari   []string   // servisID   -> "instagram"     (172 girdi)
    surum          uint64
}

type DNSFilter struct {
    kural atomic.Pointer[KuralDurumu]   // A — sık takas
    anlik atomic.Pointer[Anlik]         // B/C — seyrek takas
}
```

**İki bağımsız atomik işaretçi.** Bugünkü tek `atomic.Pointer[FiltreDurumu]`
ikiye bölünüyor. Kilit yok; okuma yolu bugünkü gibi kilitsiz kalıyor.

Sözlükler (`kategoriAdlari`, `servisAdlari`) açılışta `kat`/`srv`
kovalarından okunuyor — birkaç KB. Bunlar sayesinde sıcak yolda ID→string
çevrimi **paylaşılan** string'lerle yapılıyor: 15 adet `"sosyal_medya"`
string'i var, 5 milyon adet değil. (Bugün `KategoriGirdileri`'nin her
`Scan` çağrısı yeni string ayırıyor — 1M satırda 1M ayrı kopya.)

---

## 7. Sıcak yol — okuma

```
qname = "a.cdn.instagram.com", client = 192.168.1.42
│
│ domainmatch.Normalize(qname)                    <- mevcut, değişmiyor
│ k  := f.kural.Load()                            <- atomik, kilitsiz
│ an := f.anlik.Load()                            <- atomik, kilitsiz
│
├─ an.db.View(tx):                                 ~1,19 us toplam
│    (1) TEHDIT        "t" kovasında en uzundan kısaya Get
│    (2) SINIFLANDIRMA "s" kovasında en uzundan kısaya Get
│          isabet -> [kategoriID=3][servisID=12][kaynak=1]
│          an.kategoriAdlari[3] -> "sosyal_medya"   <- allocation YOK
│          an.servisAdlari[12]  -> "instagram"
│
├─ KURAL ÇÖZÜMÜ [tamamen RAM, ~0,2 us]
│    kapsam sırası: cihaz:192.168.1.42 -> grup:misafir -> global
│    (3) k.Kurallar[kapsam].Bul(qname)                  <- tam + alt_alan_adlari
│    (4) k.BenzeriOtomatlari[kapsam].Bul(kimlikEtiketi) <- benzeri
│    (5) k.BenzeriBilinenDomainleri[kapsam].Bul(qname)  <- "tüm benzerleri"
│    (6) k.ServisKurallari[kapsam]["instagram"]         <- (2)'den
│    (7) k.KategoriKurallari[kapsam]["sosyal_medya"]    <- (2)'den
│
└─ karar.Karar{Aksiyon, KuralID, Kategori, Servis}   <- struct DEĞİŞMİYOR
```

**"En uzun sonek kazanır" uygulaması:** en uzun adaydan en kısaya doğru
`Get`, **ilk isabet kazanır**. `cdn.instagram.com` kayıtlıysa
`instagram.com`'a hiç bakılmaz. Tipik bir alan adında 3-5 `Get`.

### 7.1 Tehdit ve kullanıcı kuralı önceliği — açık politika kararı

Projenin açık varsayılanı: *"hiçbir alan adı baştan engelli değil;
engelleme YALNIZCA kullanıcı kararıdır"* (`internal/karar/karar.go:42`).
USOM bu varsayılanı değiştiriyor, dolayısıyla:

1. **Tehdit listesi opt-in olmalı** — kullanıcı panelden açana kadar `t`
   kovası sorgulanmaz (bir bayrak, sıcak yolda tek `bool` kontrolü).
2. **Kullanıcının açık `allow` kuralı tehdidi ezer.** Sıra: önce (3)-(5)
   (kullanıcının domain kuralı) çözülür; sonuç `allow` ise tehdit
   atlanır. Aksi halde kullanıcı bir yanlış pozitifi asla açamazdı.
3. Tehdit isabeti `Decision="block"`, `RuleID="usom"` üretir — panelde
   "hangi liste engelledi" görünür.

---

## 8. Üç engelleme modu — bu yapıda nasıl işleniyor

`storage/politika.go:57` üç eşleme tanımlıyor. Hiçbiri diske inmiyor:

| Mod | Nerede | Nasıl | Ölçek |
|---|---|---|---|
| `tam` | RAM trie + `ad == k.Hedef` (`filter.go:562`) | yalnız birebir ad | yüzler |
| `alt_alan_adlari` | RAM trie | sonek yürüyüşü, etiket sınırı korunur | yüzler |
| `benzeri` | RAM Aho-Corasick | marka kelimesi **alt dize** araması | onlar |
| `benzeri` + bilinen marka | RAM ikinci trie (`BenzeriBilinenDomainleri`) | token bir servis kimliğiyle birebir eşleşirse o servisin TÜM alan adları | yüzler |

**"Tüm benzerleri" modunun anlık çalışması — kritik nokta.** Dördüncü
satır ("bilinen marka genişlemesi") bugün 5M girdiyi dolaşarak kuruluyor
(`setup.go:295-305`). Yeni tasarımda:

```
kullanıcı "instagram benzeri -> engelle" yazdı
  │
  ├─ SQLite'a kural yazılır (politika_kurallari)          ~1 ms
  ├─ token "instagram" bir servisID mi? -> srv sözlüğünde ara (RAM, 172 girdi)
  ├─ evet, servisID=12
  ├─ bbolt "sd" kovasında [0x00 0x0C] önekiyle cursor taraması
  │     -> o servisin ~200 alan adı, mikrosaniyeler
  ├─ BenzeriBilinenDomainleri[kapsam] trie'si kurulur     ~0,1 ms
  └─ atomik takas -> kural ANINDA etkili
```

5M dolaşma yok. Sınıflandırma anlık görüntüsüne hiç dokunulmuyor.

**Neden alt dize araması B+tree ile yapılamaz:** `benzeri` modu
"instagram" token'ını `x-instagram-cdn` içinde **ortada** arıyor. B+tree
yalnızca önek/sonek araması yapar. Aho-Corasick bu yüzden RAM'de kalıyor
— ve zaten `otomat.go:16` gereği küçük tutuluyor (1M token'da ~828 MB,
bu yüzden milyonlarca kayıt oraya asla konmaz).

---

## 9. Yazma yolları — üçü ayrı, hiçbiri DNS yolunda

### 9.1 A kuşağı — kullanıcı kuralı (ANINDA)

```
panel -> SQLite INSERT/UPDATE           ~1 ms
      -> state.KurallariYenile()
      -> kuralDurumunuYukle()           YALNIZ A: yüzlerce satır, ~1 ms
      -> f.kural.Store(yeni)            atomik takas
```

**Bugünkü davranıştan fark:** `kurallariYukle` artık sınıflandırmaya
dokunmuyor. `f.anlik` işaretçisi olduğu gibi kalıyor. Panelin 13 çağrı
noktası (`controlpanel/kural.go`, `kategori.go`, `cihazgrup.go`)
değişmiyor — yalnızca çağrılan fonksiyonun içi daralıyor.

`setup.go:200` debounce kuyruğu (`kuyrukBaslat`/`tetikle`) aynen kalıyor:
art arda gelen panel değişiklikleri hâlâ birleştiriliyor, ama artık
birleştirilen iş 5M satır değil yüzlerce satır.

### 9.2 B kuşağı — katalog yenileme (dosya takası)

```
katalogYenile(ctx, store, force)        mevcut fonksiyon, kaynaklar değişmiyor
  -> kaynaklar indirilir (ETag/304 kontrollü)
  -> SQLite'a yazılır                   gerçeğin kaynağı
  -> projeksiyonKur():
       data/siniflandirma.bolt.yeni     YENİ dosyaya sıralı yaz
       FillPercent = 1.0                ardışık yükleme
       1M kayıt ~ 1,94 sn               ölçüldü
       fsync
       atomik rename -> siniflandirma.bolt
       yeni *bolt.DB aç (6,4 ms)
       f.anlik.Store(yeniAnlik)         atomik takas
       eski DB'yi grace süresi sonra kapat (uçuştaki View'lar bitsin)
```

**Neden yerinde `Update` değil, dosya takası:** 5M anahtarın tek
transaction'da yeniden yazılması, bbolt'un copy-on-write davranışı gereği
her sayfayı kopyalar — dosya geçici olarak ikiye katlanır ve devasa bir
serbest sayfa listesi bırakır. Yeni dosya + rename hem daha hızlı hem de
dosyayı sıkı tutar.

**Yarım kalan yenileme güvenliği:** `.yeni` dosyası `rename`'e kadar
görünmez. Süreç ortasında çökerse eski dosya bozulmadan kalır.
`kurallariYukle`'nin bugünkü ilkesiyle aynı (`setup.go:243`: *"Hata
durumunda MEVCUT kume dokunulmadan kalir"*).

**Eski DB'yi kapatma:** `f.anlik` takas edildikten sonra uçuştaki
`View()` çağrıları hâlâ eski `*bolt.DB`'yi kullanıyor olabilir. Referans
sayımı ya da sabit bir gecikme (örn. 30 sn) ile kapatılır. Kapatılmazsa
mmap sızar; erken kapatılırsa uçuştaki sorgu panikler.

### 9.3 C kuşağı — tehdit listesi

Aynı desen, ama **kendi dosyası ve kendi takvimi**: `data/tehdit.bolt`,
saatlik. Katalog yenilemesi tehdidi beklemez, tehdit yenilemesi kataloğu
beklemez.

### 9.4 Yazma hızı — "saniyede gelen isteklere yetişecek miyiz?"

**Evet, çünkü DNS yolunda hiç yazma yok.** Yazma sıklıkları:

| Yol | Sıklık | Maliyet |
|---|---|---|
| Kullanıcı kuralı | dakikada birkaç (insan hızı) | ~2 ms |
| Katalog | günde 1 | 1,94 sn / 1M kayıt |
| Tehdit | saatte 1 | aynı |
| **DNS sorgusu** | **100.000/sn** | **0 yazma** |

100k QPS'te veritabanına yazılan hiçbir şey yok. Loglar ayrı bir yoldan
(Bölüm 11) gidiyor.

---
## 10. Gömülü kategoriler ile kullanıcı düzenlemelerinin çakışması

**Soru:** gömülü (binary'ye gömülü) kategori listesi, kullanıcının silmesi
ya da bir platformu başka kategoriye taşıması durumunda sorun yaratıyor mu?

**Cevap: kısmen çözülmüş, bir açık var.**

`KategorileriTohumla()` **her açılışta** gömülü listeyi yeniden yazıyor
(`storage/kategori.go:668`). Üç senaryo:

| Senaryo | Bugün ne oluyor | Durum |
|---|---|---|
| Platformu başka kategoriye taşıma | `elle` (öncelik 5) yazılır, `gomulu` (0) bunu ezemez | **Çalışıyor** |
| Kategoriyi kalıcı silme | `kategori_kalici_silinmis` tablosu; tohumlama o kategoriyi atlar (`kategoriAdlariniTohumla`) | **Çalışıyor** |
| **Tek bir domain'i silme** | `KategoriSil` satırı siler, ama **bir sonraki açılışta gömülü liste onu geri yazar** | **AÇIK** |

Üçüncüsü kodda bilinen ve belgelenmiş bir davranış
(`storage/kategori.go:240`): *"Gomulu liste bir sonraki acilista yeniden
tohumlanacagi icin... kalici bir silme istiyorsa kullanici bunun yerine
'elle' bir duzeltme koymali -- panel bu ayrimi aciklar."*

Kullanıcı açısından bu şöyle görünüyor: *"instagram.com'u sosyal medya
listesinden sildim, CoreDNS'i yeniden başlattım, geri geldi."*

### 10.1 Çözüm: domain düzeyinde mezar taşı (tombstone)

`kategori_kalici_silinmis` tablosunun domain karşılığı:

```sql
CREATE TABLE IF NOT EXISTS domain_kalici_silinmis (
    domain  TEXT PRIMARY KEY,
    silindi DATETIME NOT NULL,
    silen   TEXT NOT NULL DEFAULT ''
);
```

Kural, kategori mezar taşıyla birebir aynı: `KategoriYaz`, kaynağı
`elle` **olmayan** hiçbir satırı bu kümedeki bir domain için yazmaz.
Kullanıcı sonradan aynı domain'e elle bir sınıflandırma verirse mezar
taşı kaldırılır.

Bu, bbolt projeksiyonu kurulurken de uygulanır — mezar taşındaki
domainler `s` kovasına hiç yazılmaz.

**Not:** bu açık bugünkü SQLite mimarisinde de var; bbolt'a geçişle
gelmiyor. Ama projeksiyon kurma adımı bunu düzeltmek için doğal yer
olduğundan bu plana dahil ediliyor.

---

## 11. Katalog kaynak mimarisi — mevcut konumlar yeterli mi?

**Büyük ölçüde evet.** Bugünkü yapı (`storage/katalog.go`) şunları doğru
yapıyor ve korunmalı:

- **Kaynak başına bağımsız yapı** (`HaGeZiKaynagi`, `V2flyKaynagi`, ...)
  ortak bir `Indir(ctx, store, force)` imzasıyla
- **Koşullu indirme** (`ConditionalGet`, ETag/Last-Modified, `katalog_meta`
  tablosunda **adres başına** — HaGeZi'nin 5 ayrı dosyası kendi ETag'ini
  taşıyor)
- **İki düzeyli hata izolasyonu**: kaynaklar arası ve kaynak içinde dosya
  başına. Birinin ağ hatası diğerlerini durdurmuyor.
- **Lisans duruşu**: GPL-3.0 veri depoya gömülmüyor, çalışma anında
  çekiliyor (`katalog.go` paket yorumu)

Değişmesi gereken **iki** şey var:

### 11.1 Kaynaklar RAM'e tam liste materyalize ediyor

`Indir` bugün `[]KategoriGirdisi` döndürüyor — tüm liste RAM'de. USOM
milyonlarca satırda bu, bbolt'la kurtardığımız belleği içe aktarma
sırasında geri harcar.

**Çözüm:** kaynak arayüzü akışa (streaming) çevrilir:

```go
type KatalogKaynagi interface {
    Indir(ctx context.Context, store *Store, force bool, yaz func(KategoriGirdisi) error) error
}
```

Kaynak her satırı okudukça `yaz` çağırır; `yaz` doğrudan bbolt
builder'ına ya da SQLite'a gider. Çağıran hangisi olduğunu bilmez.
Bellek tepe noktası satır sayısından bağımsız hale gelir.

### 11.2 Hedef soyutlaması

Bugün kaynaklar `store.KategoriYaz()` çağırıyor — SQLite'a bağlılar.
Yukarıdaki `yaz` geri çağrısı bu bağı koparıyor; aynı kaynak kodu hem
SQLite'a hem bbolt builder'ına yazabilir hale geliyor. Bu, geçiş
sırasında iki hedefe **paralel** yazıp sonuçları karşılaştırmayı da
mümkün kılıyor (bkz. Bölüm 14, Faz 3).

---

## 12. Güncelleme takvimi — bugünkü 04:00 ideal mi?

**Bugün:** `controlpanel/setup.go:156` tek bir zamanlayıcı, **her gece
yerel saat 04:00**, tüm kaynaklar için `katalogYenile(ctx, store, false)`,
ardından `state.KurallariYenile()`.

Üç sorun var:

### 12.1 Kaçırılan çalıştırma telafisi yok

Makine 04:00'te kapalıysa o gün yenileme olmaz; bir sonraki geceye kadar
beklenir. Geliştirme makinesinde bu haftalarca sürebilir.

**Çözüm:** açılışta `katalog_meta.son_kontrol` kontrol edilir; kaynağın
kendi aralığından eskiyse **hemen** çalıştırılır. Tablo bu veriyi zaten
tutuyor, yeni şema gerekmiyor.

### 12.2 Tüm kaynaklar aynı takvimi paylaşıyor

Doğal sıklıkları farklı:

| Kaynak | Doğal değişim | Önerilen aralık |
|---|---|---|
| AdGuard HostlistsRegistry | haftalar | 24 sa (mevcut yeterli) |
| v2fly domain-list-community | günler | 24 sa (mevcut yeterli) |
| HaGeZi | günlük | 24 sa (mevcut yeterli) |
| meta-rules-dat | günler | 24 sa (mevcut yeterli) |
| Turk-Adfilter | günler | 24 sa (mevcut yeterli) |
| **USOM** | **saatlik** | **1 sa, ayrı zamanlayıcı** |

**Yani B kuşağı için 04:00 ideal ve değişmesi gerekmiyor.** Değişmesi
gereken tek şey C kuşağının (tehdit) kendi zamanlayıcısına sahip olması.
Tehdit listesi güvenlikle ilgili: bir zararlı alan adının 24 saat
engellenmemesi kabul edilemez, oysa bir sosyal medya sınıflandırmasının
24 saat gecikmesi önemsiz.

### 12.3 Yenileme tüm sınıflandırmayı yeniden kuruyor

`katalogYenile` sonunda `state.KurallariYenile()` çağırıyor — bu bugün
her şeyi yeniden kuruyor. Bölüm 9.2'deki dosya takası bunun yerini alıyor:
`f.anlik` takas edilir, `f.kural`a dokunulmaz.

### 12.4 Sıklık artınca ne olur (USOM saatlik)

Saatte bir 5M kayıtlık dosya yeniden yazılırsa: 1M için 1,94 sn ölçüldü,
5M için ~10 sn + disk I/O. Saatte bir 10 saniye kabul edilebilir (DNS
yolu bu sırada eski dosyayı okumaya devam ediyor, kesinti yok).

Ama **ETag/304 sayesinde çoğu çalıştırma hiç yazmayacak**: kaynak
değişmediyse indirme de yazma da yok. Gerçek maliyet, listenin fiilen
değiştiği günlerde ortaya çıkar.

**İyileştirme (gerekirse, kapsam dışı):** USOM'un sağladığı artımlı
(delta) besleme varsa yerinde `Update` ile yalnızca değişen satırlar
yazılır — 1 µs/kayıt ölçüldü, binlerce satırlık bir delta milisaniyeler
sürer. Tam yeniden yazma yalnızca haftalık bir doğrulama olarak kalır.

---

## 13. Kalıcı saklama — OpenObserve tarafı ve 100k QPS

Sınıflandırma araması çözüldü (8× pay). Ama **100k QPS = saniyede 100.000
log olayı** demek ve bu ayrı bir problem.

**Bugünkü yapı:** `querylog` her sorgu için bir `storage.Event` üretip
`Sink.Push()` ile bloklamayan bir kuyruğa koyuyor; kuyruk doluysa
**kayıt düşürülüyor** (`querylog/querylog.go:200`). Varsayılanlar:
`buffer 8192, batch 256, flush 500ms`.

**100k QPS'te:** tampon **82 milisaniyede** doluyor. OpenObserve bu hızda
alamazsa kayıtların büyük çoğunluğu düşer. Kabaca hacim: 100k olay/sn ×
~200 bayt = **20 MB/sn = 1,7 TB/gün** ham veri.

Bu, "tamponu büyüt" ile çözülecek bir şey değil. Üç seçenek var:

| Yaklaşım | Ne yapar | Ne kaybeder |
|---|---|---|
| **Örnekleme (sampling)** | `allow` kararlarının 1/N'i loglanır; `block`/`deny`/`watch` **%100** | Kesin sorgu sayıları (çarpanla tahmin edilir) |
| **Toplama (aggregation)** | (cihaz, domain, karar) üçlüsü dakikalık sayaçlarda toplanır, dakikada bir yazılır | Tek tek sorgu zaman damgaları |
| Olduğu gibi bırak | — | 100k QPS'te kayıtların çoğu sessizce düşer |

**Öneri: ikisi birden.** Güvenlikle ilgili olaylar (`block`, `deny`,
`watch`, tehdit isabeti) **tam** loglanır — bunlar seyrek ve değerli.
`allow` kararları toplanır: dakikalık (cihaz, domain) sayaçları. Panelin
bugün gösterdiği her şey (kategori dağılımı, zaman grafiği, cihaz kırılımı)
toplanmış veriden üretilebiliyor; kayıp yalnızca "şu saniyede tam olarak
hangi sorgu geldi" ayrıntısında.

**Bu bölüm bu planın kapsamı DIŞINDA** — ayrı bir tasarım gerektiriyor.
Buraya yazılmasının sebebi: 100k QPS hedefi konulduğunda darboğazın
sınıflandırma araması değil **log yolu** olacağını kayda geçirmek.
Sınıflandırma katmanı bu planla çözülüyor; log yolu bir sonraki iş.

---

## 14. Geçiş stratejisi — fazlar

Her faz kendi başına doğrulanabilir ve geri alınabilir.

### Faz 0 — Ölçüm temeli
Projenin kendi `dnsfilter/bellek_test.go` ve `olcum_bench_test.go`
testleri 100Bin / 1M / 5M ölçeklerinde koşulur, sonuçlar kaydedilir.
Bu, "önce" sütunu. Bu plandaki rakamlar ayrı bir modülde ölçüldü;
projenin kendi üretecindeki sayılar bunlardan farklı olabilir
(bkz. Bölüm 2.1 notu). **Hiçbir kod değişmez.**

### Faz 1 — Arayüz ve mevcut trie'nin arkasına alınması
```go
type Siniflandirici interface {
    Bul(qname string) (Siniflandirma, bool)
    Kapat() error
}
```
`FiltreDurumu.Siniflandirmalar` bu arayüzün arkasına alınır; tek
implementasyon bugünkü trie. **Davranış değişmez, tüm testler geçer.**
Bu faz dikişi açar.

### Faz 2 — bbolt implementasyonu + projeksiyon kurucu
`storage/projeksiyon.go`: SQLite'tan okuyup `.bolt` dosyası üretir.
`dnsfilter/bboltsiniflandirici.go`: arayüzün ikinci implementasyonu.
**Henüz devrede değil** — yalnız testlerden çağrılır.

### Faz 3 — Yan yana doğrulama (asıl kanıt)
Her iki implementasyon aynı veriyle kurulur; rastgele üretilmiş ve
gerçek katalogdan alınmış geniş bir sorgu kümesinde **aynı kararı**
verdikleri doğrulanır. "Tam uyumlu geçiş" iddiasının kanıtı bu testtir.
Ayrıca Corefile direktifiyle (`siniflandirici trie|bbolt`) canlıda
seçilebilir hale gelir; varsayılan hâlâ `trie`.

### Faz 4 — A/B kuşağı ayrımı
`FiltreDurumu` ikiye bölünür (Bölüm 6). `kurallariYukle` yalnız A'yı
kurar. Katalog yenileme `f.anlik`'ı takas eder. **Kullanıcı kuralları
bu fazdan sonra anlık.** `sd` ters indeksi bu fazda devreye girer.

### Faz 5 — Varsayılan bbolt, trie test yolunda kalır
Ölçüm tekrarlanır ve Faz 0 ile karşılaştırılır. Varsayılan `bbolt`
olur. Trie implementasyonu **silinmez** — küçük ölçekte hızlı ve
testlerde referans olarak değerli.

### Faz 6 — Tehdit listesi (USOM) ve saatlik zamanlayıcı
`t` kovası, opt-in bayrağı, öncelik kuralı (Bölüm 7.1), ayrı zamanlayıcı.

### Faz 7 — Domain mezar taşı (Bölüm 10.1)
Gömülü listenin sildiği domain'i geri yazmasını engeller.

**`resolved_ips` bu plana dahil değil.** Ölçüldü ve mümkün (ayrı kova,
kuyruktan toplu yazma, 1 µs/yazma) ama ne için kullanılacağı henüz
belirlenmedi; OpenObserve zaten zaman damgalı olarak tutuyor. Ayrı bir
karar olarak bekliyor.

---

## 15. Test stratejisi

| Ne | Nasıl |
|---|---|
| **Denklik** | Faz 3'teki yan yana testi: iki implementasyon, geniş sorgu kümesi, aynı karar. Kenar durumlar: sondaki nokta, büyük harf, IDNA, boş etiket, tek etiketli ad, 127 etiketli ad |
| **En uzun sonek** | `instagram.com` ve `cdn.instagram.com` birlikte kayıtlıyken `a.cdn.instagram.com` **cdn** kaydını almalı |
| **Etiket sınırı** | `notinstagram.com`, `instagram.com` kuralıyla eşleşmemeli (`domainmatch` garantisinin anahtar formatında korunduğunun kanıtı) |
| **Anlık kural** | Kural yazıldıktan sonraki ilk sorgu yeni kararı almalı; `f.anlik` sürümü değişmemiş olmalı |
| **Takas güvenliği** | Yük altında (eşzamanlı sorgular akarken) katalog takası; panik yok, kayıp sorgu yok, eski DB sızmıyor |
| **Yarım yenileme** | Projeksiyon kurma ortasında iptal → eski dosya bozulmamış, servis çalışmaya devam ediyor |
| **Ölçek** | 100Bin / 1M / 5M'de bellek + gecikme; `bellek_test.go` deseni korunur |
| **Eşzamanlılık** | `-race` ile eşzamanlı okuma + takas |

---

## 16. Riskler ve açık sorular

| # | Risk | Etki | Azaltma |
|---|---|---|---|
| R1 | Eski `*bolt.DB` erken kapatılırsa uçuştaki sorgu panikler | Çökme | Referans sayımı; grace süresi; `-race` altında yük testi |
| R2 | Soğuk sayfa erişimi (26 µs ölçüldü) açılıştan sonraki ilk sorguları yavaşlatır | Geçici gecikme | Açılışta ısındırma taraması (1M için 35 ms ölçüldü) |
| R3 | 5M'de dosya boyutu ~320 MB; disk alanı ve rename anındaki 2× tepe | Disk | Kurulumda alan kontrolü; eski dosyayı rename sonrası hemen sil |
| R4 | bbolt tek yazar: projeksiyon kurulurken panelden sınıflandırma düzeltmesi gelirse | Yazma çakışması | Düzeltmeler SQLite'a gider (gerçeğin kaynağı), projeksiyona bir sonraki kurulumda yansır; acil ise tek satırlık `Update` |
| R5 | Faz 4'te A/B ayrımı, kural-sınıflandırma tutarlılık penceresi açıyor | Geçici eksik engelleme | Bölüm 3'teki gerekçe: pencere ms mertebesinde ve güvenli yönde |
| R6 | 100k QPS'te log yolu darboğaz | Kayıt kaybı | Bölüm 13 — ayrı iş olarak planlanacak |

**Açık sorular (kullanıcı kararı bekliyor):**

1. **USOM kaynak adresi ve formatı** — hangi uç nokta, hangi biçim, ne
   sıklıkla değişiyor? Delta besleme var mı?
2. **Tehdit listesi varsayılanı** — opt-in mi (bu planın önerisi,
   projenin "baştan engelli değil" ilkesiyle tutarlı) yoksa açık mı gelsin?
3. **`resolved_ips`** — ne için kullanılacak? Cevap "panelde göstermek"
   ise OpenObserve yeterli; "karar anında IP'ye bakmak" ise ayrı kova
   tasarıma eklenir.
4. **100k QPS gerçek hedef mi, tavan mı?** Ev/küçük ofis dağıtımında
   gerçekçi yük 100-1000 QPS; 100k, ISP ölçeği. Cevap, Bölüm 13'ün
   (log yolu) aciliyetini belirliyor.

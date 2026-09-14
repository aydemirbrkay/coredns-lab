# SQLite'tan LMDB'ye tam geçiş — tasarım

**Tarih:** 14 Eylül 2026
**Durum:** taslak (v2 — LMDB ölçümleriyle yeniden yazıldı)
**Kapsam:** SQLite'ın projeden **tamamen** kaldırılması; tüm kalıcı
verinin LMDB'ye taşınması; DNS sıcak yolunun 100.000+ QPS'e hazırlanması.

> **v1'den farkı:** v1 bbolt öneriyordu ve SQLite'ı yerinde bırakıyordu.
> Kullanıcı kararı LMDB ve SQLite'ın tamamen kaldırılması yönünde oldu.
> Bu sürümdeki tüm rakamlar **LMDB 0.9.35** ile bu makinede yeniden
> ölçüldü — bbolt rakamları artık geçerli değil.

---

## 1. Amaç ve kısıt

**Hedef:** saniyede 100.000+ DNS sorgusuna, gelen alan adına göre karar
verebilen tek bir gömülü veritabanı.

**Bugünkü engel:** sınıflandırma RAM'de bir trie'de (1M kayıtta 876 MB
ölçüldü, 5M'de ~4,4 GB) ve tek bir kullanıcı kuralı değişikliği bu
ağacın tamamını yeniden kurduruyor (`dnsfilter/setup.go:kurallariYukle`).

**Motor: LMDB** (`github.com/PowerDNS/lmdb-go` v1.9.4, LMDB 0.9.35).

### 1.1 cgo bedeli — kabul edildi, sonuçları

LMDB bir C kütüphanesi. Bu geçiş şunları getiriyor:

| Etki | Ne yapılacak |
|---|---|
| `.github/workflows/ci.yml`'deki **"cgo'suz derleme"** adımı geçersizleşir | Adım kaldırılır; yerine `CGO_ENABLED=1` ile derleme + gcc kurulum adımı |
| Her derleme makinesinde C araç zinciri gerekir | Windows: MinGW-w64 ya da Strawberry Perl'ün gcc'si. Bu makinede var (`/c/Strawberry/c/bin/gcc`) — doğrulandı, LMDB derlendi ve çalıştı |
| Çapraz derleme zorlaşır | Hedef platform başına araç zinciri |
| `modernc.org/sqlite`'ın var olma gerekçesi ortadan kalkar | Zaten kaldırılıyor |

**"Plugin olarak eklenmesi" ne demek:** LMDB bir **CoreDNS plugin'i
değil**, sıradan bir Go kütüphane bağımlılığı. CoreDNS'in plugin
kaydına (`plugin.Register`) girmiyor. `dnsfilter` plugin'i onu normal
bir `import` ile kullanıyor; Corefile'da ayrı bir direktif gerekmiyor.
Yani "plugin olarak eklemek" gerekmiyor — zaten daha basit.

**Doğrulandı:** bu makinede LMDB derlendi, açıldı, yazıldı, okundu.
Ölçüm takımı `scratchpad/lmdbolcum/` altında.

---

## 2. Ölçüm temeli (LMDB, 1.000.000 kayıt, 12 çekirdek)

Domain üreteci `dnsfilter/bellek_test.go:GirdiUret` ile aynı şekilde.

### 2.1 Depolama ve yazma

| Ölçüm | Sonuç |
|---|---|
| Toplu yükleme (tek txn, `lmdb.Append`) | **499 ms — 2.003.943 kayıt/sn** |
| **Gerçek disk kullanımı** | **57,1 MB (59,8 bayt/kayıt)** |
| Açılış (mmap) | 12,4 ms |
| Isındırma (tam tarama) | 126 ms |
| **Go heap artışı** | **0,00 MB** |

Karşılaştırma — bugünkü RAM trie'si aynı veri için **876 MB Go heap**
(ölçüldü, v1 Bölüm 2.1). LMDB'de bu sıfır: veri mmap'te, GC görmüyor,
işletim sistemi bellek baskısı altında geri alabiliyor.

### 2.2 Arama gecikmesi (tek iş parçacığı)

| Desen | İSABET | ISKA |
|---|---|---|
| Tek uzun txn | **625 ns** | 2.221 ns |
| `Reset`/`Renew` | 1.307 ns | 2.208 ns |
| Sorgu başına `env.View()` | 1.789 ns | 2.955 ns |

### 2.3 Eşzamanlı verim — **tasarımı belirleyen ölçüm**

Gerçekçi CoreDNS deseni: **her sorgu ayrı goroutine'de**, %20 isabet /
%80 ıska karışımı, GOMAXPROCS=12.

| Desen | Verim | 100k hedefinin katı |
|---|---|---|
| `env.View()` (sorgu başına yeni txn) | **128.825 sorgu/sn** | **1,3×** ⚠ |
| **Sabit kanal txn havuzu (`Reset`/`Renew`)** | **743.655 sorgu/sn** | **7,4×** |
| **Havuz + bloom ön eleme** | **1.001.408 sorgu/sn** | **10,0×** |

**Bu, v1'deki kararı tersine çeviriyor.** bbolt'ta "sorgu başına
`View()`" deseni 842.064 sorgu/sn veriyordu ve bu yüzden v1 "en basit
deseni seç" diyordu. **LMDB'de aynı desen 128.825 sorgu/sn** — hedefin
ancak 1,3 katı, yani hiçbir emniyet payı yok.

**Sebep:** LMDB her okuma transaction'ı için paylaşılan okuyucu
tablosundan (reader lock table) bir yuva alıyor; bu alım kilitli ve
çekirdekler arasında çekişiyor. bbolt'ta bu maliyet yok.

**Karar: okuma transaction havuzu ZORUNLU.** LMDB'de opsiyonel bir
optimizasyon değil, çalışır bir sistemin şartı.

### 2.4 `sync.Pool` neden yanlış — ölçüm sırasında bulundu

İlk havuz denemesi `sync.Pool` ileydi. Çıktı şu uyarıyla doldu:

```
lmdb: aborting unreachable transaction 0x29025940f680
```

`sync.Pool` öğelerini GC sırasında **sessizce atıyor**. Atılan bir
`lmdb.Txn` `Abort` edilmemiş olur; okuyucu yuvası tutulu kalır.
`MaxReaders` sınırlıdır (varsayılan 126) — yeterince sızıntı
**"readers full"** hatasına ve servis kesintisine götürür.

**Doğru yapı: sabit boyutlu kanal havuzu.** Transaction'lar bir kez
açılır, sürecin ömrü boyunca yaşar, GC'ye hiç takılmaz. Havuz boyutu
`GOMAXPROCS × 4` ölçüldü ve yeterli.

### 2.5 Windows kısıtı: harita boyutu = anında gerçek disk

LMDB açılışta `SetMapSize` ile bir üst sınır ister. Windows'ta bu
**hemen gerçek disk tüketiyor**:

```
8 GB haritalı env oluşturuldu, içine 1000 kayıt yazıldı (52 KB veri)
  mantıksal dosya boyutu : 8192,0 MB
  LMDB kullanılan sayfa  : 13 x 4096 B = 0,051 MB
  fsutil sparse queryflag: "This file is NOT set as sparse"
  BOŞ DİSK ALANI FARKI   : 8,000 GB   <-- ölçüldü
```

Yani `SetMapSize(8GB)` 8 GB diski **anında** yiyor, 52 KB veri için.
bbolt'ta bu sorun yok (dosya organik büyür).

**Sonuç:** harita boyutu cömert değil, **ölçülü** seçilmeli ve
yapılandırılabilir olmalı. Hesap:

| Veri | Tahmin | Bayt/kayıt (ölçüldü) | Alan |
|---|---|---|---|
| Sınıflandırma | 5M | 59,8 | ~300 MB |
| Tehdit (USOM) | 10M | ~45 | ~450 MB |
| Ters indeks `sd` | 5M | ~45 | ~225 MB |
| Kurallar + yönetim | binler | — | <10 MB |
| Büyüme payı (×2) | | | ~1 GB |
| **Önerilen harita boyutu** | | | **2 GB** |

Harita büyütmek env'i kapatıp yeniden açmayı gerektiriyor — yeniden
başlatma ile yapılabilir, ama planlanması gerekir.

---

## 3. Iska problemi — sebebi ve çözümü

**Sorun (kullanıcı tespiti):** %80 ıska oranı kabul edilemez görünüyor.

### 3.1 %80 nereden geldi

Dürüst cevap: **%80 benim kıyaslama varsayımımdı**, ölçülmüş bir sistem
özelliği değil. Gerçek oran katalog kapsamına bağlı.

**Bugünkü gerçek durum daha kötü:** canlı `data/querylog.db`'de
**296 sınıflandırma kaydı** var (ölçüldü) ve hiç katalog indirilmemiş
(`katalog_meta` tablosu boş). Gerçek trafik binlerce farklı alan adına
gidiyor. Yani bugün ıska oranı **%80 değil, ~%99+**.

### 3.2 Iska yapısaldır, hata değildir

Katalog ne kadar büyürse büyüsün ıska baskın kalacak. Sebep: katalog
yalnızca **sınıflandırmak istediğin** alan adlarını içerir. Bir ev ağı
günde binlerce farklı alan adı sorar; bunların çoğu hiçbir kategoriye
ait değildir ve olmamalıdır da.

Yani hedef ıskayı **yok etmek** değil, **ucuzlatmak**.

### 3.3 Çözüm: bloom filtresi — ölçüldü

Bloom filtresi "kesinlikle yok" diyebiliyorsa LMDB'ye **hiç girilmez**:
transaction açılmaz, B+tree'ye inilmez, sayfa dokunulmaz.

| Hedef yanlış-pozitif | Filtre boyutu | Ölçülen yanlış-poz | ISKA bloom'suz | ISKA bloom'lu | Hızlanma |
|---|---|---|---|---|---|
| %1,0 | 1,14 MB (9,6 bit/kayıt, k=7) | %2,99 | 2.728 ns | **499 ns** | **5,5×** |
| %0,1 | 1,71 MB (14,4 bit/kayıt, k=10) | %0,315 | 3.004 ns | **489 ns** | **6,1×** |

%0,1 hedefinde sorguların **%99,7'si LMDB'ye hiç inmiyor.**

Karışık yükte toplam etki (Bölüm 2.3): **743.655 → 1.001.408 sorgu/sn
(+%35)**.

**Yanlış pozitif zararsız:** yalnızca gereksiz bir LMDB araması demek,
yanlış *karar* değil. **Yanlış negatif matematiksel olarak imkânsız** —
yani hiçbir engelli alan adı bloom yüzünden kaçamaz. Bu, güvenlik
açısından kritik özellik.

**Maliyet:** 5M kayıt için 8,5 MB RAM (%0,1 hedefiyle). Kurma süresi
1M için 341 ms — anlık görüntü takasında bir kez.

**Karar: bloom filtresi kapsama ALINIYOR.** v1'de "gerek yok" denmişti;
LMDB ölçümleri bunu değiştirdi.

---
## 4. Terim: "kova" nedir?

v1'de "kova" dedim, LMDB'de karşılığı **adlandırılmış veritabanı**
(named database, kodda `DBI`).

Analoji: SQLite'ta bir **dosya** içinde birden çok **tablo** olur.
LMDB'de bir **env** (dizin) içinde birden çok **DBI** olur. Fark:

| SQLite tablosu | LMDB DBI |
|---|---|
| Sütunları var, şeması var | **Yok** — yalnızca `anahtar → değer`, ikisi de ham bayt |
| Birden çok indeks tanımlanabilir | Tek sıralama: anahtarın bayt sırası |
| `SELECT ... WHERE` | Yalnızca `Get(anahtar)` ve imleçle (cursor) sıralı gezinme |
| Şema değişikliği `ALTER TABLE` | Yok — bayt düzenini kod belirler |

Bundan sonra bu belgede **DBI** diyorum.

---

## 5. SQLite'ın kaldırılması — neyin yerine ne geliyor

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

## 6. `data/filtre.lmdb` — tam DBI düzeni

### 6.1 Sıcak yol DBI'ları (DNS sorgusunda okunur)

| DBI | Anahtar | Değer | Ölçek |
|---|---|---|---|
| **`s`** | ters_domain | 8 bayt (aşağıda) | milyonlar |
| **`t`** | ters_domain | 6 bayt | milyonlar |

`s` değeri — **sabit 8 bayt**:

| ofset | boyut | alan | not |
|---|---|---|---|
| 0 | 2 | `kategoriID` u16 | kategori kuralları bununla eşleşir |
| 2 | 2 | `servisID` u16 | servis kuralları bununla eşleşir |
| 4 | 1 | `kaynak` u8 | kaynak **kimliği** (öncelik değil — bkz. 6.4) |
| 5 | 1 | `bayraklar` u8 | bit0 joker, bit1 kullanıcı-kilitli (katalog ezemez) |
| 6 | 2 | `rezerv` | |

`t` değeri — **sabit 6 bayt**: `liste` u8, `bayraklar` u8, `eklendi` u32
(Unix gün).

**Neden string değil ID:** kategori (15) ve servis (172) düşük
kardinaliteli. String saklamak 5M kayıtta ~150 MB fazladan disk **ve her
okumada allocation** demek. ID ile değer sabit 8 bayt ve `txn.Get`
`RawRead` modunda doğrudan mmap'e bakan bir slice döndürür — **sıfır
kopyalama, sıfır allocation**.

### 6.2 Anahtar formatı

```
cdn.instagram.com   →   "com\x00instagram\x00cdn"
```

Etiketler **ters**, ayırıcı **`0x00`**.

- **Ters:** "en uzun sonek kazanır" araması, B+tree'de **önek** aramasına
  dönüşür.
- **`0x00`:** olası en küçük bayt. `com\x00instagram` bayt sıralamasında
  **her zaman** `com\x00instagram\x00...`'dan önce gelir; etiket sınırı
  sıralamada korunur. Nokta ile bu garanti yok (`instagram2` araya
  girer). Ayrıca `0x00` bir DNS etiketinde asla geçemez.

Böylece `domainmatch/trie.go:9`'daki "`notinstagram.com` yanlış eşleşmez"
garantisi anahtar formatının kendisine gömülmüş olur.

### 6.3 Yönetim DBI'ları (DNS yolunda okunmaz, açılışta/panelde)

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

### 6.4 `kaynak` baytı: kimlik, öncelik değil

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

### 6.5 `meta` DBI kalıyor mu?

Kullanıcı "gerek olmaz galiba" dedi. **Gerekli, ama v1'dekinden dar.**
Üç şey için:

| Anahtar | Neden vazgeçilmez |
|---|---|
| `sonraki_kural_id`, `sonraki_preset_id`, `sonraki_plan_id` | `AUTOINCREMENT` kalktı; sayaç bir yerde durmak zorunda |
| `tohum_surumu` | Gömülü listenin **bir kez** tohumlanması bu değere bakıyor (bkz. 10). Olmazsa her açılışta yeniden tohumlama sorunu geri gelir |
| `anlik_surum` | Bloom filtresinin ve RAM sözlüklerinin hangi anlık görüntüye ait olduğunu bilmesi için |

Sayımlar (`kayit_s` vb.) **çıkarıldı** — `txn.Stat(dbi).Entries` zaten
sabit zamanda veriyor, ayrıca saklamak gereksiz tekrar olurdu.

---
## 7. RAM'de ne kalıyor — ayrıntılı

### 7.1 Bugün ne var ve neden sorun

`dnsfilter/filter.go:194` **tek bir** işaretçi tutuyor:

```go
durum atomic.Pointer[FiltreDurumu]
```

O tek struct'ın içinde (`filter.go:223-227`) iki tamamen farklı hızda
değişen şey yan yana duruyor:

```go
Kurallar         map[string]*domainmatch.Trie[storage.Kural]  // yüzlerce satır
Siniflandirmalar *domainmatch.Trie[Siniflandirma]             // 5M satır, 876 MB
```

Aynı işaretçide oldukları için **tek bir kural değişikliği ikisini
birden yeniden kurmak zorunda**. `setup.go:250 kurallariYukle` panel her
dokunduğunda 5M satırı okuyup trie'yi baştan kuruyor.

Bugünkü kod bunu gerekçelendiriyor (`setup.go:247`): birlikte takas,
"yeni kategori kuralı + eski sınıflandırma" tutarsızlığını önlüyor.
Gerekçe geçerli, ama **bedeli anlık kural etkisinin imkânsız olması**.

### 7.2 Ne geliyor

```go
// A kuşağı — panelden değişir, ANINDA yeniden kurulur (~1 ms)
type KuralDurumu struct {
    Kurallar                 map[string]*domainmatch.Trie[storage.Kural]
    BenzeriOtomatlari        map[string]*domainmatch.Otomat[storage.Kural]
    BenzeriBilinenDomainleri map[string]*domainmatch.Trie[storage.Kural]
    ServisKurallari          map[string]map[uint16]storage.Kural  // ID ile
    KategoriKurallari        map[string]map[uint16]storage.Kural  // ID ile
    CihazGruplari            map[string]string
    ZamanPlanlari            map[uint32]storage.ZamanPlani
}

// B/C kuşağı — katalog/tehdit yenilenince takas edilir
type Anlik struct {
    env     *lmdb.Env
    sDBI    lmdb.DBI      // sınıflandırma
    tDBI    lmdb.DBI      // tehdit
    havuz   *TxnHavuzu    // sabit kanal, GOMAXPROCS*4 transaction
    bloomS  *Bloom        // sınıflandırma için (1,7 MB @ 1M)
    bloomT  *Bloom        // tehdit için
    kategoriAdlari []string  // kategoriID → "sosyal_medya"  (15 girdi)
    servisAdlari   []string  // servisID   → "instagram"     (172 girdi)
    servisAnahtari map[string]uint16 // "instagram" → 12  (benzeri için)
    surum   uint64
}

type DNSFilter struct {
    kural atomic.Pointer[KuralDurumu]   // A — sık takas (saniyeler)
    anlik atomic.Pointer[Anlik]         // B/C — seyrek takas (günlük)
}
```

**İki bağımsız atomik işaretçi.** Kilit yok; okuma yolu bugünkü gibi
kilitsiz, yalnızca `Load()` iki kez çağrılıyor.

### 7.3 Sözlükler neden var — en ince nokta

LMDB'de değer 8 sabit bayt: `kategoriID` u16, `servisID` u16. Ama kural
eşleştirmesi bugün **string** ile yapılıyor:

```go
k.ServisKurallari[kapsam]["instagram"]
k.KategoriKurallari[kapsam]["sosyal_medya"]
```

Yani ID↔string çevirisi bir yerde olmak zorunda. İki yön var:

| Yön | Nerede | Maliyet |
|---|---|---|
| `ID → string` (log/panel için) | `kategoriAdlari[3]` dilim indeksi | Var olan string'in header'ı — **yeni allocation yok** |
| `string → ID` (kural yazarken) | `servisAnahtari["instagram"]` | Kural yazma anında, sorgu başına değil |

**Asıl kazanç:** `ServisKurallari` / `KategoriKurallari` haritalarının
anahtarı **string'den `uint16`'ya** dönüyor. Sorgu başına string
karşılaştırması ve hash'i yerine tamsayı karşılaştırması.

**Bugün ne oluyor:** `storage/kategori.go:222` her satır için
`satirlar.Scan(&g.Domain, &g.Kategori, &g.ServisID, ...)` çağırıyor —
`database/sql` her `*string` için **taze bir string ayırıyor**. Sonra
`setup.go:285` onu trie'ye gömüyor. Sonuç: gerçekte 15 farklı kategori
adı varken heap'te 1M (5M'de 5M) ayrı kopya duruyor. Kabaca 32 bayt/satır
→ 1M'de ~32 MB, 5M'de ~160 MB, yalnızca aynı 15 kelimenin tekrarı için.

### 7.4 Bize ne katıyor — tablo

| | Bugün | Sonra |
|---|---|---|
| Sınıflandırma Go heap'i | 876 MB (1M) / ~4,4 GB (5M) | **0** — mmap'te, GC görmüyor |
| Bir kural değişikliğinin maliyeti | 5M satır okuma + trie kurma (saniyeler) | **~1 ms**, yalnız A kuşağı |
| `benzeri` bilinen marka genişlemesi | `setup.go:299-305` 5M girdiyi dolaşıyor | `sd` DBI'da tek imleç taraması, **mikrosaniyeler** |
| Kategori adı string'leri | satır başına yeni kopya | 15 + 172 paylaşılan |
| Açılış | trie kurma (saniyeler) | **12,4 ms** mmap + bloom kurma |
| Iska maliyeti | 82 ns (trie) | **489 ns** (bloom) / 2.208 ns (bloom'suz) |
| Eşzamanlı verim | 12,5M sorgu/sn | **1,0M sorgu/sn** (hedefin 10×'ı) |

**Dürüst olmak gerekirse:** ham arama hızında **kaybediyoruz** (trie
12,5M, LMDB+bloom 1,0M sorgu/sn). Kazandığımız şey bellek (876 MB → 0)
ve anlık kural etkisi. 100k QPS hedefi için 1,0M yeterli — 10 kat pay
var.

### 7.5 Bedeli — dokunulacak yerler

| Ne | Kaç yer |
|---|---|
| `.Siniflandirmalar` alanına erişim | 8 dosyada 15 yer (3'ü üretim: `cname.go`, `filter.go`, `setup.go`) |
| `suankiDurum()` / `durum.Load()` | 22 çağrı noktası — hangisinin iki işaretçiye de ihtiyacı olduğu tek tek karara bağlanacak |
| `filter.go:285 OlcumuHesapla` | `d.Siniflandirmalar.Sayi()` / `DugumSayisi()` kalkıyor → `txn.Stat(dbi).Entries` |
| `storage` paketinin tamamı | 13.279 satır (test hariç) SQL'den LMDB'ye |
| `storage/testler_test.go` | 6.780 satır — davranış testleri korunur, kurulum kodu değişir |

---

## 8. Sıcak yol — senaryo ile adım adım

**Senaryo:** Misafir grubundaki telefon (192.168.1.42)
`a.cdn.instagram.com` için A kaydı soruyor. Kullanıcı daha önce
"Instagram'ın tüm benzerlerini engelle" kuralı yazmış.

```
ADIM 0 — durum okunur (kilitsiz, ~5 ns)
  k  := f.kural.Load()      // A kuşağı
  an := f.anlik.Load()      // B/C kuşağı
  qname := domainmatch.Normalize("a.cdn.instagram.com")

ADIM 1 — BLOOM ön eleme (~60 ns, LMDB'ye dokunmadan)
  aday sonekler, en uzundan kısaya:
    "com\0instagram\0cdn\0a"   → bloom: yok
    "com\0instagram\0cdn"      → bloom: BELKİ VAR
  en az biri "belki" dedi → LMDB'ye iniliyor
  (hepsi "yok" deseydi: karar burada biterdi, 489 ns)

ADIM 2 — LMDB araması (~625 ns, havuzdan txn)
  an.havuz.Kullan(func(txn) {
      "com\0instagram\0cdn\0a"  → NotFound
      "com\0instagram\0cdn"     → BULUNDU: [kategoriID=3][servisID=12][kaynak=4]
  })
  değer mmap'e bakan 8 baytlık slice — kopya yok

ADIM 3 — ID → ad (dilim indeksi, 0 allocation)
  kategori := an.kategoriAdlari[3]   // "sosyal_medya"
  servis   := an.servisAdlari[12]    // "instagram"

ADIM 4 — TEHDİT kontrolü (opt-in; kapalıysa atlanır)
  bloomT "yok" diyorsa hiç bakılmaz

ADIM 5 — KURAL ÇÖZÜMÜ (tamamen RAM, ~200 ns)
  kapsam sırası: "cihaz:192.168.1.42" → "grup:misafir" → "global"
  her kapsam için sırayla:
    (a) k.Kurallar[kapsam].Bul(qname)
          → tam / alt_alan_adlari kuralları
    (b) k.BenzeriBilinenDomainleri[kapsam].Bul(qname)
          → BULUNDU: instagram'ın bilinen alan adları arasında
          → Kural{Aksiyon:"block", KuralID:"71", Esleme:"benzeri"}
    (c) k.BenzeriOtomatlari[kapsam].Bul(KimlikEtiketi(qname))
          → alt dize araması (b) tutmasaydı devreye girerdi
    (d) k.ServisKurallari[kapsam][12]        ← ADIM 3'ten servisID
    (e) k.KategoriKurallari[kapsam][3]       ← ADIM 3'ten kategoriID
  ilk eşleşen kapsam kazanır (cihaz > grup > global)

ADIM 6 — zaman planı kontrolü
  kural.ZamanPlaniID varsa k.ZamanPlanlari[id] şimdiyi kapsıyor mu

ADIM 7 — karar yukarı taşınır
  karar.Karar{Aksiyon:"block", KuralID:"71",
              Kategori:"sosyal_medya", Servis:"instagram"}
  → context üzerinden querylog'a (internal/karar)

ADIM 8 — yanıt + log
  block → NXDOMAIN, Answers=[]
  Event{... category, service, decision, rule_id ...} → OpenObserve
```

**Toplam sıcak yol: ~900 ns.** İsabet durumunda. Iskada bloom erken
çıkışıyla ~500 ns.

---

## 9. `sd` DBI — ne işe yarıyor, senaryo ile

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

2. LMDB yazma txn'i (tek transaction, ~1 ms):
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

**Ama kurulum süresi kural sayısıyla doğrusal.** 10.000 kural × (trie
ekleme + otomat ekleme) ≈ 10-50 ms. Panelden tek kural eklendiğinde bu
her seferinde tekrarlanır.

**İleriye dönük optimizasyon (kapsam dışı, gerekirse):** artımlı
güncelleme — yeni kuralı var olan trie'nin **kopyasına** ekleyip takas
etmek yerine, kapsam bazında yalnızca değişen kapsamın yapısını yeniden
kurmak. Kullanıcının kuralları genelde tek kapsamda yoğunlaştığı için
kazanç sınırlı; 10-50 ms zaten kabul edilebilir. Bu yüzden **şimdi
yapılmıyor**, ama `KuralDurumu` kapsam bazlı haritalar tuttuğu için
yapıya engel yok.

---
## 10. Kategori yönetimi — tohumlama ve kullanıcı düzenlemeleri

**Kullanıcı tespiti:** *"Gömülü listenin her açılışta yeniden eklenmesi
yanlış; zaten binary'ye gömülü. Kullanıcı değişiklikleri kalıcı
olmuyor, bu büyük sorun."*

**Tespit doğru.** `storage/kategori.go:668 KategorileriTohumla()` her
açılışta çalışıyor ve `KategoriSil` yorumu bunu açıkça kabul ediyor:
*"Gomulu liste bir sonraki acilista yeniden tohumlanacagi icin... kalici
bir silme istiyorsa kullanici bunun yerine 'elle' bir duzeltme koymali."*

### 10.1 Tohumlama BİR KEZ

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

### 10.2 Veri modeli değişikliği: kategori artık servisten türüyor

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

### 10.3 Kullanıcı düzenlemelerinin tamamı — hepsi kalıcı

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

## 11. Katalog kaynakları — çakışma, tekrar, bellek

### 11.1 Kaynaklar (meta-rules çıkarıldı)

| Kaynak | Ne getirir | Ölçek |
|---|---|---|
| Gömülü `kategoriler.json` | curated servis + kategori | yüzler |
| AdGuard HostlistsRegistry | servis kataloğu | binler |
| v2fly domain-list-community | kullanımdaki servisleri zenginleştirme | binler |
| HaGeZi (dar liste) | şifreli DNS, cihaz telemetrisi | on binler |
| Turk-Adfilter | TR reklam/izleyici | on binler |
| USOM *(yeni)* | tehdit — ayrı DBI | milyonlar |

### 11.2 Aynı domain birden çok kaynakta olursa

**Çözülmüş durum, mekanizma korunuyor:** öncelik haritası (6.4). Yazma
anında düşük öncelikli kaynak yükseğin üzerine yazamaz. Projeksiyon
kurucusu tüm kaynakları **tek bir yazma transaction'ında** işlediği için
sıra bağımlılığı da ortadan kalkıyor: her domain için en yüksek öncelikli
kayıt seçilip **bir kez** yazılıyor.

### 11.3 Alt alan adı çakışması — çakışma değil, özellik

`instagram.com` AdGuard'dan, `cdn.instagram.com` v2fly'dan gelirse
**ikisi de saklanır**. Çakışma yok: sorgu anında "en uzun sonek kazanır"
kuralı daha özgül olanı seçer. Bu, `domainmatch`'in zaten var olan
semantiği.

### 11.4 Bellek — asıl soru

**Kullanıcı endişesi:** kaynaklar + USOM + kullanıcı kuralları birikince
RAM şişer mi?

**Hayır — geçişin bütün amacı bu.** RAM'de kalan şeyler ve üst sınırları:

| Yapı | 5M sınıflandırma + 10M tehdit | Not |
|---|---|---|
| Sınıflandırma (`s`) | **0** | mmap, GC görmüyor, OS geri alabilir |
| Tehdit (`t`) | **0** | aynı |
| Ters indeks (`sd`, `kategori_ix`) | **0** | aynı |
| Bloom `s` (%0,1) | ~8,5 MB | 14,4 bit/kayıt (ölçüldü) |
| Bloom `t` (%0,1) | ~17 MB | |
| Kategori/servis sözlükleri | <10 KB | 15 + 172 girdi |
| Kullanıcı kuralları (trie + otomat) | ~12 MB @ 10.000 kural | `otomat.go` ölçümü |
| Txn havuzu | <1 MB | GOMAXPROCS×4 |
| **TOPLAM RAM** | **~40 MB** | bugün 1M kayıtta bile 876 MB |

**Veri 10 kat büyüse RAM yalnızca bloom filtrelerinin boyutu kadar
artar** (bit/kayıt sabit). Doğrusal ama katsayısı 1,8 bayt/kayıt.

### 11.5 Kaynak arayüzü akışa çevriliyor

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

## 12. Güncelleme takvimi

### 12.1 USOM: günlük (kullanıcı kararı)

v1 saatlik öneriyordu. Kullanıcı kararı **günlük**. Tüm kaynaklar aynı
gece penceresinde yenileniyor — ayrı zamanlayıcı gerekmiyor, tasarım
sadeleşiyor.

### 12.2 Kaçırılan çalıştırma — kullanıcının önerisi değerlendirildi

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

## 13. OpenObserve tarafı — 100k QPS analizi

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

### 13.1 Sonuç: bu plana dahil DEĞİL, ama sırada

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

### 13.2 Bu plandan etkilenen tek nokta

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

## 14. Geçiş fazları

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

## 15. Test stratejisi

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

## 16. Riskler

| # | Risk | Etki | Azaltma |
|---|---|---|---|
| R1 | **cgo**: temiz bir Windows'ta gcc yoksa derleme kırılır | Dağıtım | CI'da gcc kurulum adımı; README'de araç zinciri şartı; hazır binary yayınla |
| R2 | **Harita boyutu dolarsa** (`MDB_MAP_FULL`) yazma durur | Katalog güncellenemez | Boyut izleme + %80'de uyarı; yeniden başlatmayla büyütme; 2 GB varsayılan geniş |
| R3 | **Windows'ta harita boyutu = anında disk** (ölçüldü: 8 GB) | Disk | Ölçülü varsayılan (2 GB), yapılandırılabilir, kurulumda alan kontrolü |
| R4 | Txn havuzu sızıntısı → "readers full" | Servis kesintisi | `sync.Pool` **yasak** (2.4); sabit kanal; yük testinde `ReaderList` kontrolü |
| R5 | Eski env erken kapatılırsa uçuştaki sorgu panikler | Çökme | Referans sayımı + grace süresi; `-race` altında yük testi |
| R6 | Tek yazar: projeksiyon kurulurken panel yazması bekler | Panel gecikmesi | Projeksiyon **ayrı env dosyasına** kurulur, sonra takas — panel yazmaları ayrı env'de |
| R7 | A/B ayrımı geçici tutarsızlık penceresi açar | Geçici eksik engelleme | Pencere ms mertebesinde ve güvenli yönde ("hiçbir alan adı baştan engelli değil"); test edilecek varsayım |
| R8 | SQL'in bedava verdiği kısıtlar (UNIQUE, FK) elle yazılıyor | Veri tutarsızlığı | Faz 4 çift yazma karşılaştırması; 6.780 satırlık mevcut test paketi korunuyor |
| R9 | 100k QPS'te log yolu darboğaz | Kayıt kaybı | Bölüm 13 — ayrı spec |

---

## 17. Açık sorular (kullanıcı kararı bekliyor)

1. **USOM kaynak adresi ve formatı** — hangi uç nokta, hangi biçim?
   Artımlı (delta) besleme var mı?
2. **Tehdit listesi varsayılanı** — opt-in mi (bu planın önerisi,
   projenin "baştan engelli değil" ilkesiyle tutarlı) yoksa açık mı?
3. **`resolved_ips`** — ne için kullanılacak? "Panelde göstermek" ise
   OpenObserve yeterli; "karar anında IP'ye bakmak" ise ayrı DBI
   tasarıma eklenir. (Ölçüldü: kuyruktan toplu yazma 1 µs/kayıt,
   mümkün.)
4. **100k QPS gerçek hedef mi, tavan mı?** Ev/küçük ofis dağıtımında
   gerçekçi yük 100-1000 QPS. Cevap, Bölüm 13'ün (log yolu) aciliyetini
   belirliyor.
5. **Auth LMDB'ye mi taşınsın, yoksa dosya tabanlı mı?** 1 kullanıcı,
   1 oturum için ayrı bir env fazla gelebilir; şifrelenmiş tek bir JSON
   da yeterli olabilir.

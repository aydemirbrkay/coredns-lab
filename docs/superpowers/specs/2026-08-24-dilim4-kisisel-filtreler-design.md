# Tasarım: Cihaz/grup bazlı kişiselleştirilmiş kategori filtreleri (Dilim 4)

**Tarih:** 2026-08-24
**Durum:** onaylandı, uygulama planı bekliyor
**Etkilenen paketler:** `storage`, `dnsfilter`, `controlpanel`

---

## 1. Amaç ve kapsam

Bugün `politika_kurallari.kapsam_tipi` yalnızca `global` değeriyle çalışıyor;
`cihaz` ve `grup` değerleri şemada zaten var ama `dnsfilter/setup.go` bunları
yükleme anında atlayıp logluyor ("Cihaz/grup kapsamı Dilim 4'te devreye
girecek"). Bu dilimin işi tam olarak bu: yöneticinin belirli cihaz gruplarına
(misafir/admin/calisan) veya tek bir cihaza, kategori bazında özelleştirilmiş
filtre profilleri atayabilmesi.

Ayrıca panel tarafında üç bağımsız kullanılabilirlik sorunu çözülüyor:
Kurallar+Kategoriler sekmelerinin tek sayfada birleşmesi ve "DNS sorgu
kuralı" adıyla yeniden çerçevelenmesi, Kullanıcılar sekmesine cihaz->grup
ataması eklenmesi, ve yeni bir "Filtre atama" sekmesi.

**Dahil:**
- Cihaz grupları (misafir/admin/calisan — sabit 3 tür, Kullanıcılar
  sekmesinden yönetiliyor)
- Adlandırılmış, yeniden kullanılabilir kategori presetleri (taban
  kategori + platform bazlı istisnalar + kalan platformlar için
  varsayılan aksiyon)
- Preset atama (cihaz veya grup + kategori -> preset), "varsayılan"
  seçimi = atama yok, global kurala düş
- dnsfilter'da cihaz > grup > global eşleşme önceliği
- Birleşik "DNS sorgu kuralları" sayfası (Kurallar+Kategoriler birleşimi)

**Kapsam dışı (bilerek):**
- Ham DNS sorgu kuralı ("dns sorgu kuralı" bölümü) bu dilimde GLOBAL-ONLY
  kalıyor — cihaz/grup hedefleme yalnız preset mekanizması üzerinden
  geliyor. Tekil domaini tek kişiye özel engelleme ayrı istek.
- Grup türlerini yönetici-tanımlı/genişletilebilir yapmak (şimdilik 3
  sabit tür, kullanıcının açık talebi).
- Cihaz kimliğinin IP'ye dayalı kırılganlığı (DHCP değişimi) — bilinen,
  önceden dokümante edilmiş sınır, bu dilimin konusu değil.

## 2. Veri modeli — 4 yeni tablo, mevcut hiçbir tabloya dokunmadan

`storage` paketinde göç mekanizması yok (bkz. schema.sql başındaki not),
o yüzden `politika_kurallari` DAHİL hiçbir mevcut tablo değişmiyor;
`kapsam_tipi IN ('global','cihaz','grup')` CHECK'i zaten genişti. Yeni kod
ASCII-only kuralına uyuyor (bkz. `LC_ALL=C grep` doğrulaması, önceki
dilimin rapor deseni) — değer sabitleri `calisan` yazılır, Türkçe karakter
yalnız UI metninde (`web/*.html`, `web/*.js`).

```sql
-- Kullanicilar sekmesi: cihaz -> grup. device_names ile BIREBIR ayni kalip.
CREATE TABLE IF NOT EXISTS cihaz_gruplari (
    client_ip TEXT PRIMARY KEY,
    grup      TEXT NOT NULL CHECK(grup IN ('misafir','admin','calisan')),
    updated   DATETIME NOT NULL
);

-- DNS sorgu kurallari sayfasi: adlandirilmis preset. "varsayilan_aksiyon"
-- preset icinde ayrica belirtilmeyen platformlara uygulanir; "watch"
-- (izle) fiilen "engelleme yok, yalniz logla" ile ayni sey oldugu icin
-- varsayilan deger o. olusturan/olusturuldu YOK: provenance zaten
-- denetim kaydinda (denetle()), tabloda ikinci bir kopya tutulmuyor.
CREATE TABLE IF NOT EXISTS kategori_presetleri (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    isim               TEXT NOT NULL,
    taban_kategori     TEXT NOT NULL,
    varsayilan_aksiyon TEXT NOT NULL DEFAULT 'watch'
                       CHECK(varsayilan_aksiyon IN ('allow','watch','block','deny'))
);

-- Preset icindeki platform bazli istisnalar ("AliExpress: engelle").
CREATE TABLE IF NOT EXISTS kategori_preset_girdileri (
    preset_id INTEGER NOT NULL REFERENCES kategori_presetleri(id),
    servis_id TEXT NOT NULL,
    aksiyon   TEXT NOT NULL CHECK(aksiyon IN ('allow','watch','block','deny')),
    PRIMARY KEY (preset_id, servis_id)
);

-- Filtre atama sekmesi: bu kapsam + bu kategori icin hangi preset aktif.
CREATE TABLE IF NOT EXISTS preset_atamalari (
    kapsam_tipi TEXT NOT NULL CHECK(kapsam_tipi IN ('cihaz','grup')),
    kapsam      TEXT NOT NULL,
    kategori    TEXT NOT NULL,
    preset_id   INTEGER NOT NULL REFERENCES kategori_presetleri(id),
    atandi      DATETIME NOT NULL,
    PRIMARY KEY (kapsam_tipi, kapsam, kategori)
);
```

Dosya yerleşimi (mevcut `kategori.go`/`politika.go` ayrımını izleyerek):
`storage/cihazgrup.go`, `storage/preset.go` (preset + girdi + atama — üç
tablo sıkı bağlı, tek dosya başlangıç için yeterli).

## 3. Materyalizasyon akışı

`politika_kurallari` dnsfilter'in zaten bildiği TEK gerçek kaynak olarak
kalıyor; preset sistemi ona YAZAN bir katman, ayrı bir okuma yolu değil.
Kategori seviyesi bir satır + yalnızca girdisi olan platformlar için servis
seviyesi satırlar yazılıyor — `dnsfilter`'ın servis > kategori önceliği
(bkz. bölüm 4) listelenmeyen platformları zaten kategori satırının
`varsayilan_aksiyon`'una düşürüyor, her platform için ayrı satır gerekmiyor.

**Atama yapıldığında** (`PUT /api/filtre-atama`, preset_id verilerek):
1. `preset_atamalari`'na upsert.
2. Bu (kapsam_tipi, kapsam, kategori) için DAHA ÖNCE materyalize edilmiş
   `politika_kurallari` satırları silinir (`kapsam_tipi=X, kapsam=Y` VE
   (`hedef_tipi='kategori', hedef=taban_kategori` OR `hedef_tipi='servis',
   hedef IN <bu kategorinin TÜM platformları>`)).
3. Yeniden yazılır: bir `kategori` satırı (`aksiyon=varsayilan_aksiyon`) +
   preset girdisi olan her platform için bir `servis` satırı.
4. `state.KurallariYenile()`.

**Atama kaldırıldığında** (`preset_id=null`, yani "varsayılan"): adım 2
çalışır, `preset_atamalari` satırı silinir, yeniden yazma olmaz — dnsfilter
otomatik global kurala düşer. "Varsayılan" = atama yok, global kurala
düşülür; global'de de kural yoksa net etki "izle" ile aynı (engelleme yok,
yalnız logla) — panelde bu yüzden "varsayılan (izleniyor)" diye
etiketleniyor.

**Preset düzenlendiğinde**: o preset'i kullanan TÜM `preset_atamalari`
satırları için adım 2-3 tekrarlanır (tüm atananlara yayılır — "aynı
preset'i birden fazla gruba ata, birini değiştirince hepsi güncellensin"
gereksinimi buradan geliyor).

**Preset silinmek istendiğinde**: `preset_atamalari`'nda hâlâ referans
varsa reddedilir ("N atamada kullanılıyor, önce onları kaldır") —
projenin genel eğilimi sessiz cascade yerine açık hata (bkz.
`ErrKuralYok`/`ErrKategoriYok` deseni).

## 4. dnsfilter eşleşme değişikliği

En riskli parça burası — DNS sıcak yolu. `FiltreDurumu` bugün düz/global
haritalar tutuyor (`Kurallar`, `ServisKurallari`, `KategoriKurallari`).
Bunlar kapsam-anahtarlı hale geliyor (`"global"`, `"cihaz:1.2.3.4"`,
`"grup:calisan"`) artı yeni bir `CihazGruplari map[string]string` (IP ->
grup, `cihaz_gruplari`'ndan rule-reload anında dolduruluyor, tıpkı
`Siniflandirmalar`'ın doldurulması gibi). `cozumle` bugün yalnızca
`(qname, sinif)` alıyor — istemci IP'sine hiç erişimi yok; imza
`(qname, sinif, clientIP)` olacak, `ServeDNS` `request.Request.IP()`'yi
geçirecek.

Eşleşme sırası bir sorgu için: **cihaza özel kural varsa o kazanır ->
yoksa cihazın grubuna ait kural varsa o kazanır (cihazın grubu yoksa bu
adım atlanır) -> yoksa global kural**. Her katmanın KENDİ içinde bugünkü
özgüllük sırası değişmiyor (domain > servis > kategori, en uzun sonek
kazanır).

Bu adım `hakem-backend` incelemesinden geçmeden birleştirilmeyecek —
öncelik sırasının bütün kombinasyonları (cihaz kuralı var/yok x grup
üyeliği var/yok x grup kuralı var/yok) tablo-güdümlü test istiyor.

## 5. Arayüz yüzeyleri ve API

**Kullanıcılar sekmesi — "Cihaz grupları" bölümü** (Gizli cihazlar'ın
yanında): `GET /api/devices` yanıtına `grup` alanı eklenir (ikinci uç
gerekmez). Tablo: `☐ | IP | Ad | Grup (dropdown, anında uygulanır)`.
Checkbox + "Seçilenleri ata: [grup ▾] [Uygula]" toplu işlem için sırayla
tek tek PUT gönderir (ayrı toplu uç yok). `PUT /api/cihaz-gruplari/{ip}`
`{grup}` (boş = kaydı sil) — `SetDeviceName` ile aynı desen, `denetle()`'ye
düşer.

**Birleşik "DNS sorgu kuralları" sayfası** (Kurallar+Kategoriler yerine):
- DNS sorgu kuralı: bugünkü "Politika kuralları" formu, yalnız
  etiket/başlık değişiyor ("Alan adı" -> "DNS adı"), global-only kalıyor.
- Kategori dağılımı / Platformlar: bugünküyle aynı (global kategori/servis
  kuralları, presetlerin varsayılan tabanını burada kuruyorsun).
- Yeni "Özelleştirilmiş kategori filtreleri": preset listesi + "New"
  `<dialog>` (mevcut "Parola değiştir" diyaloğuyla aynı kalıp): isim ->
  taban kategori -> o kategorinin platformları tablo halinde
  (`GET /api/kategoriler?kategori=X` zaten dönüyor) -> platform başına
  aksiyon dropdown + üstte "kalan platformlar için varsayılan". Platform
  satırında "+" o platformun alan adlarını genişletip gösterir (ekstra
  veri gerekmez, zaten `girdiler` içinde var). Altta "Vazgeç"/"Kaydet" —
  Kaydet `POST /api/kategori-presetleri`'i tetikler.
  - `GET /api/kategori-presetleri` (liste + kullanım sayısı)
  - `POST /api/kategori-presetleri` (isim, taban_kategori,
    varsayilan_aksiyon, girdiler[])
  - `PUT /api/kategori-presetleri/{id}` (düzenle -> tüm atamalarda
    yeniden materyalize)
  - `DELETE /api/kategori-presetleri/{id}` (kullanımda ise reddedilir)

**Yeni sekme — "Filtre atama"**: "New" düğmesiyle önce hedef seçilir
(Grup: misafir/admin/calisan veya Cihaz: listeden), sonra aynı ekranda
hangi kategoriye hangi filtrenin atanacağı ayarlanır — "New" ayrı bir
nesne yaratmıyor, kime ve hangi kategorilere hangi preset'in atanacağını
kurmaya başlatan giriş noktası. Hedef seçilince tüm kategoriler dikey
liste, her satırda o kategoriye ait presetleri listeleyen dropdown, en
başta "varsayılan". Seçim değişince anında uygulanır (panelin geri
kalanıyla aynı "seç, hemen etkili olur" alışkanlığı) — ayrı "kaydet"
adımı yok.
- `GET /api/filtre-atama?kapsam_tipi=&kapsam=` (tüm kategoriler + o
  kategorinin mevcut ataması (preset_id ya da null) + seçilebilir preset
  listesi)
- `PUT /api/filtre-atama` `{kapsam_tipi, kapsam, kategori, preset_id|null}`

## 6. Ortak alt yapı, test ve gözden geçirme

Tüm yeni uçlar mevcut deseni aynen izliyor: `readyStore()`,
`http.MaxBytesReader` ile gövde sınırı, her yazma `denetle()`'ye düşer,
her değişiklik `state.KurallariYenile()` çağırır. Doğrulama tümüyle depo
katmanında (`kuraliDogrula` deseninin preset/atama için karşılığı), panel
katmanında ikinci kopya tutulmuyor.

Mevcut paket deseni: `storage/cihazgrup_test.go`, `storage/preset_test.go`,
`controlpanel/*_test.go` tablo-güdümlü Go testleri. `dnsfilter` tarafında
öncelik matrisi (cihaz/grup/global kombinasyonları) ayrı test dosyasında.
Her alt-dilim sonunda `hakem-backend` (storage/dnsfilter) ve `hakem-panel`
(controlpanel/web) incelemesi — projenin Dilim 0-3'te izlediği kalıp.

## 7. Açık konular

- Cihaz>grup>global sırasının `oncelik` sütunuyla mı yoksa dispatch
  sırasıyla mı kodlanacağı implementasyon planı aşamasında netleşecek
  (bu tasarım dispatch sırasını öneriyor, `oncelik` sütununa dokunmuyor).
- Preset silme kilidinin tam HTTP kodu implementasyonda netleşecek,
  mevcut `writeErr` yardımcısına uyacak şekilde.

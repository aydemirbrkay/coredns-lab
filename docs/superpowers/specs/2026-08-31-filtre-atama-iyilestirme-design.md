# Filtre atama ekranı iyileştirmeleri

## 1. Sorun tanımı

"Filtre atama" sekmesi ([index.html:397-438](../../../controlpanel/web/index.html#L397-L438))
bir cihaz/gruba, kategori bazında isimlendirilmiş bir preset atamayı sağlıyor.
İnceleme sırasında üç gerçek boşluk bulundu:

1. Preset atama zaten anında kaydediyor (`PUT /api/filtre-atama`,
   [app.js:459-466](../../../controlpanel/web/app.js#L459-L466)) ama **hiçbir
   görsel onay yok** — kullanıcı "kaydedildi mi" emin olamıyor.
2. Yeni bir isimli preset oluşturmak için **"Kategori ve servisler"
   sekmesine geçmek** gerekiyor — "Filtre atama" ekranında doğrudan bir
   yol yok.
3. Preset'ler oluşturulup silinebiliyor (`preset-listesi`,
   [app.js:376-384](../../../controlpanel/web/app.js#L376-L384)) ama
   **düzenlenemiyor** — backend'de `handlePresetGuncelle`
   ([preset.go:94-131](../../../controlpanel/preset.go#L94-L131)) zaten var
   ve çalışıyor, ama frontend'de hiçbir yerden çağrılmıyor.

## 2. Kapsam DIŞI (bilerek)

- **Dinamik/kullanıcı tanımlı gruplar**: gruplar şu an sabit üç değerli
  bir küme (`misafir`, `admin`, `calisan`), hem Go tarafında
  (`gecerliGruplar`, [cihazgrup.go:14-16](../../../storage/cihazgrup.go#L14-L16))
  hem veritabanı seviyesinde (`CHECK(grup IN (...))`,
  [schema.sql:133](../../../storage/schema.sql#L133)) sabitlenmiş. Bunu
  gerçekten dinamik yapmak (yeni tablo + CRUD + şema göçü) ayrı, daha
  büyük bir özellik — bu tasarımın kapsamında değil.
- **Hedef türü (Grup/Cihaz) geçiş mantığı**: zaten doğru çalışıyor
  ([app.js:1273-1278](../../../controlpanel/web/app.js#L1273-L1278)) — bu
  tasarım burada değişiklik yapmıyor.
- **Preset silme akışı**: "Kategori ve servisler" sekmesinde kalıyor,
  değişmiyor. İki farklı yerde silme butonu olması "hangisi asıl"
  karışıklığı yaratırdı.

## 3. Tasarım

### 3.1 Kaydedildi görsel onayı

`atamaUygula` ([app.js:459-466](../../../controlpanel/web/app.js#L459-L466))
PUT başarılı dönünce, ilgili kategori satırının dropdown'ının yanına kısa
süreli (≈2 sn, kendiliğinden kaybolan) bir "✓ kaydedildi" işareti eklenir.
PUT başarısız olursa mevcut `hata()` mekanizması devrede kalır VE dropdown
seçimi son başarılı değere geri alınır — kullanıcı "kaydedildi sandığı ama
kaydedilmemiş" bir durumda kalmasın.

### 3.2 Bağımsız "Yeni filtre oluştur" kısayolu

"Filtre atama" sekmesinin üst kısmına, hedef seçili olsun olmasın HER ZAMAN
görünen bir buton eklenir:

```
┌ Filtre atama ──────────────────────────────────── [+ Yeni filtre oluştur] ─┐
│ Hedef türü   Grup      Cihaz                                                │
│ [Cihaz  ▾]  [misafir▾] [berkay telefon ▾]  [New]                            │
├────────────────────────────────────────────────────────────────────────────┤
│ Kayıtlı filtreler:  berkay filtre · gece modu · sıkı mod                    │
│                     (her biri tıklanabilir → düzenleme diyaloğu, bkz. 3.3)  │
├────────────────────────────────────────────────────────────────────────────┤
│ Kategori           Filtre                                                  │
│ Sosyal medya       [varsayılan (izleniyor)          ▾]                     │
│ Video / yayın      [varsayılan (izleniyor)          ▾]                     │
│ ...                                                                        │
└──────────────────────────────────────────────────────────────────────────────┘
```

Bu buton, "Kategori ve servisler" sekmesindeki **mevcut preset oluşturma
diyaloğunun** (İsim + Kategori seçimi + Varsayılan aksiyon + platform
override tablosu, `presetGovde` yapısı) birebir aynısını açar — yeni bir
bileşen yazılmıyor, var olanın ikinci bir giriş noktası ekleniyor. İsim
alanı BOŞ başlar, hiçbir örnek/öneri metin gösterilmiyor. Kaydedilince
sadece preset oluşur; **hiçbir otomatik atama yapılmaz** — atama, her
zamanki gibi kullanıcının ilgili kategori dropdown'ından kendi seçimiyle
olur. Bu, önceki (reddedilen) tasarımdaki "seçili hedefe otomatik ata"
bağımlılığının kasıtlı olarak kaldırılmış hali — kısayol tamamen
bağımsız, "Kategori ve servisler" sekmesine gitmenin yerini alan ikinci
bir yol, başka hiçbir akışı etkilemiyor.

### 3.3 Kayıtlı filtreler listesi + düzenleme

"Filtre atama" ekranına, tüm presetlerin isimlerini kompakt şekilde
(tıklanabilir metin/chip) gösteren bir satır eklenir — tam tabloyu
(Kullanım sütunu, Sil butonu) TEKRARLAMAZ, sadece "hangileri var"
sorusuna cevap verir.

Bir preset adına tıklamak, 3.2'deki AYNI diyaloğu **önceden dolu**
(mevcut İsim, Taban kategori, Varsayılan aksiyon, platform override'ları)
şekilde açar. Kaydet butonu bu modda `POST` yerine
`PUT /api/kategori-presetleri/{id}` çağırır (zaten var olan
`handlePresetGuncelle` — yeni bir backend uç noktası GEREKMİYOR, sadece
frontend'den ilk kez bağlanıyor). Düzenleme sonrası `state.KurallariYenile()`
zaten `handlePresetGuncelle` içinde çağrılıyor, değişiklik hemen etkili
olur.

**Aynı düzenleme diyaloğu "Kategori ve servisler" sekmesindeki
`preset-listesi` satırlarına da eklenir** (isme tıklanınca) — tek bir
dialog bileşeni, iki yerden erişilebilir; kod tekrarı yok.

## 4. Değişmeyen kısımlar

- Preset veri modeli, `PresetAtama`, backend uçları — hiçbiri değişmiyor.
- Grup sistemi — sabit 3 değer korunuyor.
- Hedef türü (Grup/Cihaz) geçiş mantığı — zaten doğru.
- "Şu an düzenlenen: ..." bilgi satırı **kaldırılıyor** — kullanıcı hangi
  hedefi düzenlediğini üstteki Hedef türü/Grup/Cihaz seçimlerinden zaten
  görüyor, ayrı bir bilgilendirme gereksiz. Bu satırın tetiklediği
  işlevsellik (Kategori filtreleri tablosunun görünür hale gelmesi)
  aynen kalıyor, sadece metin kayboluyor.

## 5. Test planı

- `controlpanel/preset_test.go` (mevcut dosyaya ek): `handlePresetGuncelle`
  frontend'den PUT ile çağrıldığında (yetkilendirme, geçersiz id, geçerli
  güncelleme) senaryoları — backend zaten test edilmiş olabilir, frontend
  entegrasyonu için ek uçtan uca test.
- Panel: Playwright ile — (a) preset ataması sonrası "✓ kaydedildi"
  işaretinin göründüğü ve kaybolduğu, (b) "+ Yeni filtre oluştur"
  butonunun hedef seçili olmadan da çalıştığı ve hiçbir otomatik atama
  yapmadığı, (c) kayıtlı filtreler listesindeki bir isme tıklamanın
  önceden dolu bir düzenleme diyaloğu açtığı ve kaydın `PUT` ile
  güncellendiği, (d) aynı düzenleme akışının "Kategori ve servisler"
  sekmesinden de çalıştığı.

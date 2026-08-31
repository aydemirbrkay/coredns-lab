# Filtre Atama İyileştirme Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** "Filtre atama" panel ekranına kayıt geri bildirimi, bağımsız bir
preset oluşturma kısayolu ve var olan presetleri düzenleme yeteneği
eklemek.

**Architecture:** Bu tamamen frontend (vanilla JS/HTML, framework yok)
bir değişiklik — backend'de `PUT /api/kategori-presetleri/{id}`
(`handlePresetGuncelle`) zaten yazılmış ve route'a bağlanmış
([setup.go:435](../../../controlpanel/setup.go#L435)), sadece frontend'den
hiç çağrılmıyor. Var olan `preset-kutu` diyaloğu (create) hem yeni
kısayoldan hem düzenleme akışından **tekrar kullanılıyor** — ikinci bir
dialog yazılmıyor.

**Tech Stack:** Vanilla JS (`controlpanel/web/app.js`), HTML
(`controlpanel/web/index.html`), proje CSS'i (`controlpanel/web/style.css`).
Backend değişikliği yok.

**Spec:** [docs/superpowers/specs/2026-08-31-filtre-atama-iyilestirme-design.md](../specs/2026-08-31-filtre-atama-iyilestirme-design.md)

## Global Constraints

- Kod tabanı Go kaynaklarını ASCII tutuyor ama panel arayüz metinleri
  (HTML/JS string literal'ları) düzgün Türkçe karakter içerebilir — bu
  proje kuralı zaten `controlpanel/web/*` dosyalarında uygulanmış durumda,
  değiştirme.
- Yeni bir backend endpoint YOK — sadece var olan `PUT
  /api/kategori-presetleri/{id}`'yi frontend'den çağır.
- Panelde otomatik JS test koşucusu yok; doğrulama var olan projede
  yapıldığı gibi (`docs/superpowers/specs/2026-08-24-*` referanslarına
  bak) Playwright ile manuel/betikli tarayıcı gezintisiyle yapılıyor —
  yeni bir test çerçevesi kurma.
- Her adımdan sonra `go build ./...` çalıştırıp projenin derlendiğini
  doğrula (controlpanel Go kodu HTML/JS'i `embed` ile gömüyor olabilir —
  değişiklik derleme hatası yaratmamalı).

---

## Dosya yapısı

- **Değiştir:** `controlpanel/web/index.html` — "Şu an düzenlenen" satırını
  kaldır, "Filtre atama" panelbox'ına "+ Yeni filtre oluştur" butonu ve
  "Kayıtlı filtreler" listesi için konteyner ekle, preset dialog başlığını
  dinamik yapacak bir `id` ver.
- **Değiştir:** `controlpanel/web/app.js` — `atamaUygula` kaydedildi
  geri bildirimi, `atamaHedefiUygula`'dan kaldırılan satır referansları,
  yeni "Kayıtlı filtreler" render fonksiyonu, preset dialog'a düzenleme
  modu (create/edit ortak kod), yeni buton event listener'ları.
- **Değiştir (opsiyonel, gerekirse):** `controlpanel/web/style.css` — "✓
  kaydedildi" rozeti ve preset chip listesi için birkaç kısa kural.

---

### Task 1: "Şu an düzenlenen" bilgi satırını kaldır

**Files:**
- Modify: `controlpanel/web/index.html:423`
- Modify: `controlpanel/web/app.js:427-434` (`atamaHedefiUygula`)

**Interfaces:**
- Consumes: yok
- Produces: `atamaHedefiUygula(kapsamTipi, kapsam)` artık
  `atama-secili-hedef` elemanına dokunmuyor; `atama-kategoriler-bolum`'u
  görünür yapma davranışı AYNEN korunuyor (sonraki task'lar buna
  güveniyor).

- [ ] **Step 1: HTML'den satırı kaldır**

`controlpanel/web/index.html:423` satırını sil:
```html
<p class="aciklama-metni" id="atama-secili-hedef" hidden></p>
```

- [ ] **Step 2: app.js'teki referansları kaldır**

`controlpanel/web/app.js` içinde `atamaHedefiUygula` fonksiyonunu bul
([app.js:427-434](../../../controlpanel/web/app.js#L427-L434)) ve şu
haline getir:

```javascript
async function atamaHedefiUygula(kapsamTipi, kapsam) {
  atamaHedef = { kapsam_tipi: kapsamTipi, kapsam };
  $('atama-kategoriler-bolum').hidden = false;
  await atamaKategorileriCiz();
}
```

(`atama-secili-hedef`'e `.hidden`/`.textContent` atayan iki satır
silindi, geri kalan davranış AYNI.)

- [ ] **Step 3: Derlemeyi doğrula**

Run: `go build ./...`
Expected: hatasız derlenir (bu değişiklik sadece statik dosyalarda,
Go derlemesini etkilememeli — ama embed edilen dosyalar bozuksa panel
başlangıçta hata verir, o yüzden yine de çalıştır).

- [ ] **Step 4: Tarayıcıda manuel doğrula**

Panели aç, "Filtre atama" sekmesine git, bir cihaz/grup seç ("New").
"Kategori filtreleri" tablosunun hâlâ göründüğünü, ama üstünde "Şu an
düzenlenen: ..." metninin ARTIK OLMADIĞINI doğrula.

- [ ] **Step 5: Commit**

```bash
git add controlpanel/web/index.html controlpanel/web/app.js
git commit -m "panel: filtre atamada gereksiz 'şu an düzenlenen' bilgi satırını kaldır"
```

---

### Task 2: Preset atamasına "kaydedildi" görsel onayı ekle

**Files:**
- Modify: `controlpanel/web/app.js:436-466` (`atamaKategorileriCiz`,
  `atamaUygula`, ve dropdown change listener)
- Modify: `controlpanel/web/style.css`

**Interfaces:**
- Consumes: `atamaUygula(kategori, presetId)` (Task ile değişmeyen imza)
- Produces: `atamaUygula` artık `Promise<boolean>` döner (true = başarılı
  kaydedildi, false = başarısız/geri alındı) — dropdown change listener
  bunu kullanarak dropdown değerini geri alıp almayacağına karar veriyor.

- [ ] **Step 1: `atamaKategorileriCiz`'deki satır şablonuna bir onay
  elemanı ekle**

`controlpanel/web/app.js:452-455` içindeki satır şablonunu güncelle:

```javascript
    return `<tr>
      <td>${esc(katAd(k))}</td>
      <td>
        <select class="politika atama-preset" data-kategori="${esc(k)}">${secenekler}</select>
        <span class="atama-onay" data-kategori="${esc(k)}" hidden>✓ kaydedildi</span>
      </td>
    </tr>`;
```

- [ ] **Step 2: `atamaUygula`'yı başarı/başarısızlığı bildirecek şekilde
  güncelle**

`controlpanel/web/app.js:459-466` içindeki fonksiyonu değiştir:

```javascript
async function atamaUygula(kategori, presetId) {
  try {
    await yolla('PUT', '/api/filtre-atama', {
      kapsam_tipi: atamaHedef.kapsam_tipi,
      kapsam: atamaHedef.kapsam,
      kategori,
      preset_id: presetId === '' ? null : Number(presetId),
    });
    return true;
  } catch (err) {
    hata(err.message);
    return false;
  }
}
```

- [ ] **Step 3: Change listener'ı başarısızlıkta geri alacak, başarıda
  onay gösterecek şekilde güncelle**

`controlpanel/web/app.js:1200-1202` civarındaki listener'ı bul (`sec.
classList.contains('atama-preset')` bloğu) ve şu şekilde değiştir:

```javascript
    } else if (sec.classList.contains('atama-preset')) {
      const kategori = sec.dataset.kategori;
      const oncekiDeger = sec.dataset.oncekiDeger || '';
      atamaUygula(kategori, sec.value).then((basarili) => {
        if (basarili) {
          sec.dataset.oncekiDeger = sec.value;
          const onay = document.querySelector(`.atama-onay[data-kategori="${CSS.escape(kategori)}"]`);
          if (onay) {
            onay.hidden = false;
            setTimeout(() => { onay.hidden = true; }, 2000);
          }
        } else {
          sec.value = oncekiDeger;
        }
      });
    }
```

`atamaKategorileriCiz`'deki `<select>` şablonuna da başlangıç değerini
`data-onceki-deger` olarak eklemek gerekiyor — Step 1'deki şablonu
şuna güncelle (select satırı):

```javascript
        <select class="politika atama-preset" data-kategori="${esc(k)}" data-onceki-deger="${esc(mevcut)}">${secenekler}</select>
```

(Not: `dataset.oncekiDeger` HTML'deki `data-onceki-deger`'e karşılık
gelir — JS'in kendi camelCase dönüşümü.)

- [ ] **Step 4: CSS ekle**

`controlpanel/web/style.css` sonuna ekle:

```css
.atama-onay {
  color: #16a34a;
  font-size: 0.85em;
  margin-left: 8px;
}
```

- [ ] **Step 5: Derlemeyi doğrula**

Run: `go build ./...`
Expected: hatasız.

- [ ] **Step 6: Tarayıcıda manuel doğrula**

Bir kategori satırındaki dropdown'ı değiştir → "✓ kaydedildi" görünüp
~2 saniye sonra kaybolduğunu doğrula. Ağ sekmesinden PUT isteğini
kes/başarısız yap (DevTools'ta) ve dropdown'ın SEÇTİĞİN DEĞİL, önceki
değere geri döndüğünü doğrula.

- [ ] **Step 7: Commit**

```bash
git add controlpanel/web/app.js controlpanel/web/style.css
git commit -m "panel: filtre atamasina kaydedildi onayi ve basarisizlikta geri alma ekle"
```

---

### Task 3: Preset dialog'a düzenleme modu ekle (backend zaten hazır)

**Files:**
- Modify: `controlpanel/web/index.html:582-585` (preset dialog başlığı)
- Modify: `controlpanel/web/app.js:1212-1258` (preset oluşturucu blok)

**Interfaces:**
- Consumes: `PUT /api/kategori-presetleri/{id}` (mevcut backend uç
  noktası, `handlePresetGuncelle`, gövde: `{isim, taban_kategori,
  varsayilan_aksiyon, girdiler}` — `preset.go:57-62`'deki `presetGovde`
  ile birebir aynı).
- Produces: `presetDialogAc(preset)` — `preset` `null` ise "oluştur"
  modu, bir `presetYaniti` nesnesi ise "düzenle" modu (önceden dolu
  alanlar). Sonraki task'lar (4 ve 5) bu fonksiyonu çağırarak dialog'u
  açacak.

Bu, projenin "önce köke in" ilkesiyle uyumlu: mevcut `preset-ac` click
handler'ı YENİDEN YAZILMIYOR, ondan tek bir paylaşılan fonksiyon
(`presetDialogAc`) çıkarılıyor.

- [ ] **Step 1: Dialog başlığını dinamik yapacak bir `id` ekle**

`controlpanel/web/index.html:585` satırını değiştir:
```html
      <h2 id="preset-baslik">Yeni kategori filtresi</h2>
```

- [ ] **Step 2: `presetDialogAc` paylaşılan fonksiyonunu yaz**

`controlpanel/web/app.js` içinde `$('preset-ac').addEventListener(...)`
bloğundan HEMEN ÖNCE (yaklaşık [app.js:1212](../../../controlpanel/web/app.js#L1212)) şu fonksiyonu ekle:

```javascript
let presetDuzenlenenId = null; // null = olustur modu, sayi = duzenle modu

async function presetDialogAc(preset) {
  $('preset-form').reset();
  $('preset-hata').hidden = true;
  presetDuzenlenenId = preset ? preset.id : null;
  $('preset-baslik').textContent = preset ? 'Filtreyi düzenle' : 'Yeni kategori filtresi';

  preskatSecenekleriDoldur();

  presetPlatformSecim = new Map();
  if (preset) {
    $('preset-isim').value = preset.isim;
    $('preset-kategori').value = preset.taban_kategori;
    for (const g of (preset.girdiler || [])) {
      presetPlatformSecim.set(g.servis_id, g.aksiyon);
    }
  }

  await presetPlatformlariCiz().catch((e) => hata(e.message));
  $('preset-kutu').showModal();
}
```

- [ ] **Step 3: `preset-ac` click handler'ını `presetDialogAc(null)`
  çağıracak şekilde sadeleştir**

`controlpanel/web/app.js:1213-1220` bloğunu şu şekilde değiştir:

```javascript
  $('preset-ac').addEventListener('click', () => {
    presetDialogAc(null).catch((e) => hata(e.message));
  });
```

- [ ] **Step 4: Submit handler'ı create/update ayrımı yapacak şekilde
  güncelle**

`controlpanel/web/app.js:1230-1258` içindeki submit handler'ı değiştir:

```javascript
  $('preset-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const presetHata = (mesaj) => {
      $('preset-hata').textContent = mesaj || '';
      $('preset-hata').hidden = !mesaj;
    };
    const dugme = $('preset-kaydet');
    dugme.disabled = true;
    try {
      const girdiler = [...presetPlatformSecim.entries()]
        .map(([servis_id, aksiyon]) => ({ servis_id, aksiyon }));
      const govde = {
        isim: $('preset-isim').value.trim(),
        taban_kategori: $('preset-kategori').value,
        varsayilan_aksiyon: 'watch',
        girdiler,
      };
      if (presetDuzenlenenId === null) {
        await yolla('POST', '/api/kategori-presetleri', govde);
      } else {
        await yolla('PUT', `/api/kategori-presetleri/${presetDuzenlenenId}`, govde);
      }
      $('preset-kutu').close();
      hata(null);
      await yuklePresetler();
    } catch (err) {
      presetHata(err.message);
    } finally {
      dugme.disabled = false;
    }
  });
```

- [ ] **Step 5: Derlemeyi doğrula**

Run: `go build ./...`
Expected: hatasız.

- [ ] **Step 6: Tarayıcıda manuel doğrula (oluşturma akışı bozulmadı)**

"Kategori ve servisler" sekmesinde "New" ile yeni bir preset oluştur —
eskisi gibi çalıştığını doğrula (bu task henüz düzenlemeyi hiçbir
yerden TETİKLEMİYOR, sadece altyapıyı hazırlıyor — bir sonraki task
bunu bağlayacak).

- [ ] **Step 7: Commit**

```bash
git add controlpanel/web/index.html controlpanel/web/app.js
git commit -m "panel: preset dialogunu olustur/duzenle ortak akisina cikar"
```

---

### Task 4: "Kategori ve servisler" sekmesindeki preset listesine
düzenleme tıklaması ekle

**Files:**
- Modify: `controlpanel/web/app.js:376-384` (`yuklePresetler`)

**Interfaces:**
- Consumes: `presetDialogAc(preset)` (Task 3)
- Produces: `preset-listesi` satırlarındaki isim artık tıklanabilir bir
  buton/link, `data-id` taşıyor.

- [ ] **Step 1: Satır şablonunu güncelle**

`controlpanel/web/app.js:376-384` içindeki `yuklePresetler` fonksiyonunu
değiştir:

```javascript
async function yuklePresetler() {
  presetDizini = await getir('/api/kategori-presetleri');

  $('preset-listesi').innerHTML = presetDizini.length
    ? presetDizini.map((p) => `<tr>
        <td><button type="button" class="linkgibi preset-duzenle" data-id="${esc(p.id)}">${esc(p.isim)}</button></td>
        <td>${esc(katAd(p.taban_kategori))}</td>
        <td class="num">${sayi(p.kullanim)}</td>
        <td><button class="ghost preset-sil" data-id="${esc(p.id)}">Sil</button></td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="4">Henüz özelleştirilmiş filtre yok.</td></tr>';
}
```

- [ ] **Step 2: Tıklama olayını bağla**

`controlpanel/web/app.js` içinde `.preset-sil` click listener'ının
HEMEN YANINA (yaklaşık [app.js:1260-1270](../../../controlpanel/web/app.js#L1260-L1270)) yeni bir listener ekle:

```javascript
  document.addEventListener('click', (e) => {
    const dugme = e.target.closest('.preset-duzenle');
    if (!dugme) return;
    const preset = presetDizini.find((p) => String(p.id) === dugme.dataset.id);
    if (!preset) return;
    presetDialogAc(preset).catch((err) => hata(err.message));
  });
```

- [ ] **Step 3: `.linkgibi` CSS kuralı ekle (yoksa)**

`controlpanel/web/style.css` içinde `.linkgibi` sınıfı zaten var mı diye
kontrol et (`grep -n "linkgibi" controlpanel/web/style.css`). Yoksa
ekle:

```css
.linkgibi {
  background: none; border: none; padding: 0;
  color: inherit; text-decoration: underline; cursor: pointer; font: inherit;
}
```

- [ ] **Step 4: Derlemeyi doğrula**

Run: `go build ./...`
Expected: hatasız.

- [ ] **Step 5: Tarayıcıda manuel doğrula**

"Kategori ve servisler" sekmesinde var olan bir preset ismine tıkla →
dialog başlığının "Filtreyi düzenle" olduğunu, İsim/Taban
kategori/platform seçimlerinin ÖNCEDEN DOLU geldiğini doğrula. Bir
değeri değiştirip kaydet → `PUT` isteğinin gittiğini (DevTools Network)
ve listenin güncellendiğini doğrula.

- [ ] **Step 6: Commit**

```bash
git add controlpanel/web/app.js controlpanel/web/style.css
git commit -m "panel: kategori preseti listesine tikla-duzenle ekle"
```

---

### Task 5: "Filtre atama" ekranına bağımsız "+ Yeni filtre oluştur" ve
"Kayıtlı filtreler" listesi ekle

**Files:**
- Modify: `controlpanel/web/index.html:400-403` (Filtre atama panelbox
  başlığı)
- Modify: `controlpanel/web/app.js` (yeni render fonksiyonu + listener,
  sekme açılışına bağlama)

**Interfaces:**
- Consumes: `presetDialogAc(null)` (Task 3), `presetDizini` (modül
  değişkeni, `yuklePresetler` tarafından dolduruluyor)
- Produces: yok (bu, zincirin son halkası — sonraki bir task bu
  fonksiyonlara bağlı değil)

- [ ] **Step 1: HTML'e buton ve liste konteyneri ekle**

`controlpanel/web/index.html:400-403` içindeki panelbox başlığını
değiştir:

```html
  <section class="panelbox">
    <div class="panelbox-head">
      <h2>Filtre atama</h2>
      <button type="button" id="atama-yeni-preset" class="ghost">+ Yeni filtre oluştur</button>
    </div>
    <p id="atama-kayitli-filtreler" class="aciklama-metni"></p>
```

(Bu `<p>` etiketi, mevcut `<form id="atama-hedef-form">`'dan HEMEN
ÖNCE, panelbox-head'in hemen ardına ekleniyor.)

- [ ] **Step 2: "Kayıtlı filtreler" render fonksiyonunu yaz**

`controlpanel/web/app.js` içine, `atamaKategorileriCiz`'in hemen
ALTINA ekle:

```javascript
async function atamaKayitliFiltreleriCiz() {
  if (!presetDizini.length) presetDizini = await getir('/api/kategori-presetleri');
  const el = $('atama-kayitli-filtreler');
  if (!presetDizini.length) {
    el.textContent = 'Henüz kayıtlı filtre yok.';
    return;
  }
  el.innerHTML = 'Kayıtlı filtreler: ' + presetDizini
    .map((p) => `<button type="button" class="linkgibi atama-preset-duzenle" data-id="${esc(p.id)}">${esc(p.isim)}</button>`)
    .join(' · ');
}
```

- [ ] **Step 3: Buton ve tıklama olaylarını bağla**

`controlpanel/web/app.js` içindeki `filtre atama` bölümüne (yaklaşık
[app.js:1272-1286](../../../controlpanel/web/app.js#L1272-L1286)
civarına, mevcut listener'ların yanına) ekle:

```javascript
  $('atama-yeni-preset').addEventListener('click', () => {
    presetDialogAc(null).catch((err) => hata(err.message));
  });

  document.addEventListener('click', (e) => {
    const dugme = e.target.closest('.atama-preset-duzenle');
    if (!dugme) return;
    const preset = presetDizini.find((p) => String(p.id) === dugme.dataset.id);
    if (!preset) return;
    presetDialogAc(preset).catch((err) => hata(err.message));
  });
```

- [ ] **Step 4: "Filtre atama" sekmesi açılınca listeyi yükle**

`controlpanel/web/app.js:1109` civarındaki sekme açılış mantığını bul
(`dugme.dataset.tab === 'filtreatama'` bloğu) ve içine
`atamaKayitliFiltreleriCiz()` çağrısı ekle:

```javascript
      } else if (dugme.dataset.tab === 'filtreatama') {
        atamaKayitliFiltreleriCiz().catch((e) => hata(e.message));
      }
```

(Mevcut blok içinde başka satırlar varsa, bu çağrıyı EKLE, üzerine
yazma — mevcut davranışı koru.)

- [ ] **Step 5: Preset kaydedilince (oluştur/düzenle/sil) bu listeyi de
  tazele**

`yuklePresetler()` fonksiyonunun sonuna ekle (Task 4'te değiştirdiğin
fonksiyon):

```javascript
async function yuklePresetler() {
  presetDizini = await getir('/api/kategori-presetleri');

  $('preset-listesi').innerHTML = presetDizini.length
    ? presetDizini.map((p) => `<tr>
        <td><button type="button" class="linkgibi preset-duzenle" data-id="${esc(p.id)}">${esc(p.isim)}</button></td>
        <td>${esc(katAd(p.taban_kategori))}</td>
        <td class="num">${sayi(p.kullanim)}</td>
        <td><button class="ghost preset-sil" data-id="${esc(p.id)}">Sil</button></td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="4">Henüz özelleştirilmiş filtre yok.</td></tr>';

  if (!$('tab-filtreatama').hidden) {
    await atamaKayitliFiltreleriCiz();
  }
}
```

- [ ] **Step 6: Derlemeyi doğrula**

Run: `go build ./...`
Expected: hatasız.

- [ ] **Step 7: Tarayıcıda uçtan uca doğrula**

1. "Filtre atama" sekmesine git — hiçbir hedef seçmeden "+ Yeni filtre
   oluştur"a tıkla → dialog açılıyor mu, kaydedince HİÇBİR otomatik
   atama olmadan sadece preset listesine eklendiğini doğrula.
2. "Kayıtlı filtreler" satırındaki bir isme tıkla → düzenleme dialogu
   açılıyor mu doğrula.
3. Bir preset'i "Kategori ve servisler" sekmesinden sil → "Filtre
   atama" sekmesine dönünce "Kayıtlı filtreler" listesinin güncel
   olduğunu doğrula.

- [ ] **Step 8: Commit**

```bash
git add controlpanel/web/index.html controlpanel/web/app.js
git commit -m "panel: filtre atama ekranina bagimsiz preset olusturma ve kayitli filtreler listesi ekle"
```

---

## Self-Review Notu (plan yazarı için, uygulayan için değil)

- **Spec kapsaması:** 3.1 (kaydedildi onayı) → Task 2. 3.2 (bağımsız
  buton) → Task 5. 3.3 (kayıtlı filtreler + düzenleme) → Task 3, 4, 5.
  "Şu an düzenlenen" kaldırma → Task 1. Hepsi kapsandı.
- **Tip/isim tutarlılığı:** `presetDialogAc`, `presetDuzenlenenId`,
  `atamaKayitliFiltreleriCiz` isimleri Task 3/4/5 boyunca aynı
  kullanıldı.
- **Yer değiştirmeler bağımlı:** Task 3 önce gelmeli (Task 4 ve 5
  `presetDialogAc`'a bağımlı) — sıra plana yansıtıldı.

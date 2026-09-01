// coredns-lab kontrol paneli.
// Cerceve yok, derleme adimi yok, harici baglanti yok -- panel cevrimdisi de
// acilir. Grafikler de dahil her sey burada uretiliyor.

'use strict';

const CANLI_SINIR = 200;   // canli akista tutulacak en fazla satir
const YENILE_MS   = 15000; // kartlarin, grafiklerin ve cihaz listesinin tazelenme araligi

// Durum degistiren her istek bu basligi tasir. Baska bir siteden gonderilen
// form bu basligi ekleyemez (tarayici once CORS on kontrolu ister ve sunucu
// buna izin vermez) -- CSRF savunmasinin panel tarafi.
const CSRF_BASLIK = 'X-Panel-Istek';

let referans = { qtype: {}, rcode: {} }; // "?" ipuclarinin metinleri
let sayfa = 0;                            // kayitlar sekmesindeki ofset sayaci
let cihazDizini = [];                     // {ip, name} -- isimden IP cozmek icin
let ben = null;                           // giris yapmis kullanici
let kuralDizini = new Map();              // alan adi -> aksiyon (TAM eslesme)

// Sınıflandırma tablosu (kat-girdiler) sonsuz kaydirma durumu: kategori
// basina binlerce satir birikebiliyor (katalog + kesif onaylari), tumunu
// tek seferde cizmek yerine sayfa sayfa cekiyoruz.
const KAT_GIRDILER_SAYFA = 100;
let katGirdilerYol = '/api/kategoriler';  // son yukleKategoriler suzgeci (limit/offset'siz)
let katGirdilerOffset = 0;                // su ana kadar cekilen satir sayisi
let katGirdilerToplam = 0;                // suzgece uyan TOPLAM satir sayisi
let katGirdilerYukleniyor = false;
// katGirdilerNesil: her yukleKategoriler cagrisinda (filtre degisimi, yeni
// kayit, katalog indirme...) artan bir sayac. kategorilerDahaFazlaGirdiYukle
// baslarken bunu YAKALAR; fetch surerken kullanici filtreyi degistirip
// yukleKategoriler tabloyu SIFIRLARSA, sayac ilerlemis olur ve eski (baska
// bir kategoriye ait) yanit geldiginde nesil uyusmazligindan ATILIR --
// aksi halde yanlis kategorinin satirlari yanlis tabloya eklenir ve
// offset/toplam durumu bozulurdu.
let katGirdilerNesil = 0;

// --------------------------------------------------------------- yardimcilar

const $ = (id) => document.getElementById(id);

function esc(s) {
  return String(s ?? '').replace(/[&<>"']/g, (c) => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
  }[c]));
}

// Zamani yerel bicimde gosterir. Veritabaninda UTC saklanir (M8 korelasyonu
// buna bagli), cevirme burada -- gosterim aninda -- yapilir.
function saat(ts, tamTarih) {
  const d = new Date(ts);
  if (isNaN(d)) return '–';
  return tamTarih ? d.toLocaleString('tr-TR') : d.toLocaleTimeString('tr-TR');
}

function hata(mesaj) {
  const el = $('hata');
  if (!mesaj) { el.hidden = true; return; }
  el.textContent = mesaj;
  el.hidden = false;
}

async function getir(yol) {
  const cevap = await fetch(yol);
  // Oturum suresi dolduysa panelde kalmanin anlami yok; giris ekranina don.
  if (cevap.status === 401) {
    window.location.href = '/giris.html';
    throw new Error('oturum sona erdi');
  }
  if (!cevap.ok) {
    let detay = cevap.statusText;
    try { detay = (await cevap.json()).error || detay; } catch (_) {}
    throw new Error(`${yol}: ${detay}`);
  }
  return cevap.json();
}

// Durum degistiren istekler: CSRF basligi eklenir, 401'de giris ekranina donulur.
async function yolla(yontem, yol, govde) {
  const secenekler = {
    method: yontem,
    headers: { [CSRF_BASLIK]: '1' },
  };
  if (govde !== undefined) {
    secenekler.headers['Content-Type'] = 'application/json';
    secenekler.body = JSON.stringify(govde);
  }

  const cevap = await fetch(yol, secenekler);
  if (cevap.status === 401) {
    window.location.href = '/giris.html';
    throw new Error('oturum sona erdi');
  }
  if (!cevap.ok) {
    let detay = cevap.statusText;
    try { detay = (await cevap.json()).error || detay; } catch (_) {}
    throw new Error(detay);
  }
  return cevap.json().catch(() => ({}));
}

const yoneticiMi = () => ben && ben.rol === 'yonetici';

// Iki sekmenin zaman penceresi AYRIDIR: Panel kendi grafiginin yanindaki
// seciciyi, Kayitlar kendi filtre cubugundakini kullanir. Boylece bir sekmede
// yapilan degisiklik digerinin gorunumunu bozmaz.
const pencere = () => $('range').value;        // Panel sekmesi
const kayitPencere = () => $('f-range').value; // Kayitlar sekmesi
const secilenCihaz = () => $('cihaz').value;

// Panel sorgularinin ortak parametreleri: pencere + cihaz suzgeci.
function ortakParam() {
  const p = new URLSearchParams({ range: pencere() });
  if (secilenCihaz()) p.set('client', secilenCihaz());
  return p;
}

// Tablodaki cihaz hucresinde ne yazacagi: isim verilmisse isim, yoksa IP.
// "Bu IP kimindi?" sorusu boylece satirda cozulmus oluyor; IP ipucunda duruyor.
function cihazGoster(ip) {
  const k = cihazDizini.find((d) => d.ip === ip);
  return k && k.name ? k.name : ip;
}

// Bayrak ipucu metni. Kodun kendisini de yaziyor cunku bazi bayraklar
// birbirine cok benziyor; ayrica olcumun NEYI gosterdigini soyluyor:
// sirketin merkezini degil, cevap veren uc noktayi (github.com -> DE gibi).
function ulkeAciklamasi(kod) {
  return `${kod} — cevaptaki ilk IP adresinin kayıtlı olduğu ülke. `
       + `Sitenin sahibini değil, cevabı veren sunucunun bulunduğu yeri gösterir `
       + `(ör. github.com bir Almanya uç noktasından cevaplanabilir).`;
}

// "?" isareti: kisaltmanin ne demek oldugunu gosterir. Metin sunucudan gelir,
// buraya gomulmez -- kaynak storage/referans.go'daki Go sabitleri (qtype/
// rcode aciklamalari; eski ref_qtype/ref_rcode tablolari Gorev 6a'da
// kaldirildi, veri artik veritabani gerektirmeyen statik bir sabit).
function ne(metin) {
  if (!metin) return '';
  return `<span class="ne" data-ne="${esc(metin)}" role="button" tabindex="0"
    aria-label="Açıklama">?</span>`;
}

// ------------------------------------------------------------------ kategori

const KATEGORI_ADLARI = {
  sosyal_medya: 'Sosyal medya',
  video_yayin: 'Video / yayın',
  oyun: 'Oyun',
  e_ticaret: 'E-ticaret',
  egitim: 'Eğitim',
  haber: 'Haber',
  finans: 'Finans',
};

const katAd = (k) => KATEGORI_ADLARI[k] || k;

let servisDizini = new Map();   // servis id -> {ad, kategori}
let katKuralDizini = new Map(); // "kategori:sosyal_medya" -> aksiyon

// Satirdaki kategori hucresi: PLATFORM varsa onu, yoksa kategoriyi yazar.
// Platform daha bilgilendirici ("Instagram" vs "sosyal_medya") ve kategori
// kirilimina inmenin dogal baslangici.
function kategoriHucresi(r) {
  if (!r.category) return '';
  const kayit = servisDizini.get(r.service);
  const servis = r.service ? (kayit ? kayit.ad : r.service) : '';
  const metin = servis || katAd(r.category);
  const ipucu = servis
    ? `${servis} — ${katAd(r.category)} kategorisinde`
    : `${katAd(r.category)} kategorisi`;
  return `<span class="katrozet" data-ne="${esc(ipucu)}">${esc(metin)}</span>`;
}

// Kategori ve servis kurallari tek dizinde: cizim sirasinda "bu hedefin
// kurali var mi" sorusu tek arama olsun.
function katKuralAnahtari(tip, hedef) { return `${tip}:${hedef}`; }

// Kural dizinlerini tazeler. Yonetici degilse istek bile atilmaz: uc 403
// donerdi ve panelde gereksiz hata gorunurdu.
async function kuralDizininiTazele() {
  if (!yoneticiMi()) return;
  const kurallar = await getir('/api/kurallar');
  kuralDizini = new Map(
    kurallar.filter((k) => k.hedef_tipi === 'domain').map((k) => [k.hedef, k.aksiyon])
  );
  katKuralDizini = new Map(
    kurallar
      .filter((k) => k.hedef_tipi === 'kategori' || k.hedef_tipi === 'servis')
      .map((k) => [katKuralAnahtari(k.hedef_tipi, k.hedef), k.aksiyon])
  );
}

// Kategori/servis satirlari icin aksiyon secici.
function katPolitikaSecici(tip, hedef) {
  const mevcut = katKuralDizini.get(katKuralAnahtari(tip, hedef)) || '';
  const secenekler = [
    ['', 'kural yok'],
    ['block', 'engelle'],
    ['deny', 'yönlendir'],
  ].map(([deger, etiket]) =>
    `<option value="${esc(deger)}"${deger === mevcut ? ' selected' : ''}>${esc(etiket)}</option>`
  ).join('');

  return `<select class="politika kat-politika" data-tip="${esc(tip)}" data-hedef="${esc(hedef)}"
                  aria-label="${esc(hedef)} için politika">${secenekler}</select>`;
}

async function katPolitikaUygula(tip, hedef, aksiyon) {
  if (aksiyon === '') {
    const kurallar = await getir('/api/kurallar');
    const k = kurallar.find((x) => x.hedef === hedef && x.hedef_tipi === tip);
    if (k) await yolla('DELETE', `/api/kurallar/${k.id}`);
  } else {
    await yolla('POST', '/api/kurallar', { hedef, aksiyon, hedef_tipi: tip });
  }
  await yukleKategoriler();
}

// katGirdiSatiri, tek bir siniflandirma satirinin HTML'ini uretir --
// hem ilk sayfada hem sonsuz kaydirmayla eklenen sayfalarda kullanilir.
function katGirdiSatiri(g) {
  const kayit = servisDizini.get(g.servis_id);
  const platform = kayit ? kayit.ad : (g.servis_id || '–');
  const sinif = g.kaynak === 'elle' ? 'allow' : 'pasif';
  return `<tr>
    <td class="qname">${esc(g.domain)}</td>
    <td>${esc(katAd(g.kategori))}</td>
    <td>${esc(platform)}</td>
    <td><span class="etiket ${sinif}">${esc(g.kaynak)}</span></td>
    <td><button class="ghost kat-sil" data-domain="${esc(g.domain)}">Kaldır</button></td>
  </tr>`;
}

async function yukleKategoriler() {
  // Yeni nesil: bu cagri tabloyu SIFIRLIYOR, ayni anda ucan eski bir
  // "daha fazla yukle" fetch'i artik gecersiz (bkz. katGirdilerNesil yorumu).
  katGirdilerNesil++;
  const secili = $('kat-secim').value;
  katGirdilerYol = secili
    ? `/api/kategoriler?kategori=${encodeURIComponent(secili)}`
    : '/api/kategoriler';
  const ayrac = katGirdilerYol.includes('?') ? '&' : '?';
  const veri = await getir(`${katGirdilerYol}${ayrac}limit=${KAT_GIRDILER_SAYFA}&offset=0`);
  await kuralDizininiTazele();

  servisDizini = new Map((veri.servisler || []).map((s) => [s.id, s]));
  const sayimlar = veri.kategoriler || {};
  const kategoriler = Object.keys(sayimlar).sort();

  $('kat-toplam').textContent =
    `${sayi(veri.toplam)} alan adı sınıflandırılmış` +
    (veri.katalog_hazir ? ' · katalog yüklü' : ' · yalnızca gömülü liste');

  $('kat-dagilim').innerHTML = kategoriler.length
    ? kategoriler.map((k) => `<tr>
        <td>${esc(katAd(k))}</td>
        <td class="num">${sayi(sayimlar[k])}</td>
        <td>${katPolitikaSecici('kategori', k)}</td>
        <td>
          <button type="button" class="ghost kat-goruntule" data-kategori="${esc(k)}">Görüntüle</button>
          <button type="button" class="ghost kat-yeni" data-kategori="${esc(k)}">New</button>
        </td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="4">Sınıflandırma yok.</td></tr>';

  const secenekler = kategoriler
    .map((k) => `<option value="${esc(k)}">${esc(katAd(k))}</option>`).join('');
  if ($('kat-secim').innerHTML !== secenekler) {
    $('kat-secim').innerHTML = secenekler;
    if (secili && kategoriler.indexOf(secili) >= 0) $('kat-secim').value = secili;
  }
  const aktif = $('kat-secim').value;
  const servisler = (veri.servisler || []).filter((s) => !aktif || s.kategori === aktif);
  $('kat-servisler').innerHTML = servisler.length
    ? servisler.map((s) => `<tr>
        <td>${esc(s.ad)}</td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="1">Bu kategoride platform yok.</td></tr>';

  // Girdiler YALNIZCA secili kategori icin geliyor: katalog indirildiginde
  // ya da kesif onerileri onaylandikca binlerce satir olabilir. Ilk sayfayi
  // (KAT_GIRDILER_SAYFA satir) ciziyoruz, gerisi asagi kaydirinca
  // kategorilerDahaFazlaGirdiYukle ile EKLENIYOR (bkz. asagidaki
  // IntersectionObserver kurulumu).
  const girdiler = veri.girdiler || [];
  $('kat-girdiler').innerHTML = girdiler.length
    ? girdiler.map(katGirdiSatiri).join('')
    : '<tr class="bos"><td colspan="5">Bu kategoride alan adı yok.</td></tr>';
  katGirdilerOffset = girdiler.length;
  katGirdilerToplam = veri.girdiler_toplam || 0;
}

// kategorilerDahaFazlaGirdiYukle, sonsuz kaydirma sentinel'i gorunur
// oldugunda bir sonraki sayfayi cekip mevcut satirlarin ALTINA ekler --
// yukleKategoriler'in aksine tabloyu SIFIRLAMAZ.
async function kategorilerDahaFazlaGirdiYukle() {
  if (katGirdilerYukleniyor || katGirdilerOffset >= katGirdilerToplam) return;
  katGirdilerYukleniyor = true;
  const nesil = katGirdilerNesil;   // bu istegin ait oldugu tablo/filtre
  const yol = katGirdilerYol;       // ayni sekilde: istek anindaki filtre
  const offset = katGirdilerOffset;
  try {
    const ayrac = yol.includes('?') ? '&' : '?';
    const veri = await getir(`${yol}${ayrac}limit=${KAT_GIRDILER_SAYFA}&offset=${offset}`);
    // Fetch surerken kullanici filtreyi degistirdiyse (yukleKategoriler
    // tabloyu sifirlayip nesli ilerletti) bu yanit ARTIK BASKA BIR
    // KATEGORIYE ait: eklersek yanlis satirlar goruntulenir VE
    // offset/toplam durumu o an ekranda olan filtreyle UYUMSUZ hale gelir
    // (bir sonraki sayfa yanlis yerden istenir, gercek satirlar atlanir).
    if (nesil !== katGirdilerNesil) return;
    const girdiler = veri.girdiler || [];
    if (girdiler.length) {
      $('kat-girdiler').insertAdjacentHTML('beforeend', girdiler.map(katGirdiSatiri).join(''));
    }
    katGirdilerOffset += girdiler.length;
    katGirdilerToplam = veri.girdiler_toplam || 0;
  } finally {
    katGirdilerYukleniyor = false;
  }
}

// Kategori goruntule diyalogu: SALT OKUNUR, yalniz o kategorinin
// platformlarini listeler -- ekleme burada yapilmiyor (bkz. kategoriYeniAc).
function kategoriGoruntuleAc(kategori) {
  $('kategori-goruntule-baslik').textContent = katAd(kategori);
  const platformlar = [...servisDizini.values()].filter((s) => s.kategori === kategori);
  $('kategori-goruntule-platformlar').innerHTML = platformlar.length
    ? platformlar.map((s) => `<tr><td>${esc(s.ad)}</td><td>${esc(katAd(s.kategori))}</td></tr>`).join('')
    : '<tr class="bos"><td colspan="2">Bu kategoride platform yok.</td></tr>';
  $('kategori-goruntule-kutu').showModal();
}

// Kategori yeni-ekle diyalogu: var olan bir kategoriye ("New", satirdaki
// dugme) ya da hic var olmayan yeni bir kategoriye (baslikaki "New",
// kategori=null) domain/platform eklemek icin. Var olan kategoriden
// acilinca kategori adi ONCEDEN DOLU gelir VE KILITLENIR (readOnly):
// kullanici hangi kategoriye ekledigini yanlislikla degistirip baska bir
// kategoriye yazmamali. Bastaki genel "New"den (kategori=null) acilinca
// alan bos ve DUZENLENEBILIR kalir -- o zaman henuz hic kategori secilmis
// degildir.
function kategoriYeniAc(kategori) {
  $('kategori-yeni-form').reset();
  $('kategori-yeni-hata').hidden = true;
  $('kategori-yeni-basari').hidden = true;
  $('kategori-yeni-baslik').textContent = kategori ? katAd(kategori) + ' — yeni kayıt' : 'Yeni kategori';
  $('kategori-yeni-kategori').value = kategori || '';
  $('kategori-yeni-kategori').readOnly = Boolean(kategori);
  $('kategori-yeni-kutu').showModal();
}

// Alan adindan basit bir platform kimligi (servis_id) turetir: TLD'nin
// hemen solundaki etiket alinir ("ornekmarket.com" -> "ornekmarket",
// "mail.google.com" -> "google"). Tam bir public-suffix listesi burada
// GEREKSIZ -- bu, kullaniciya hic sorulmayan KIBAR bir varsayilan;
// yanlis turetilse bile (nadir cok etiketli uzantilarda, orn.
// "ornek.com.tr" -> "com") tek sonucu ayni kategoride ayri bir "platform"
// satiri gorunmesidir, engelleme davranisini ETKILEMEZ.
function alanAdindanPlatformTuret(domain) {
  const etiketler = domain.toLowerCase().split('.').filter(Boolean);
  if (etiketler.length < 2) return etiketler[0] || '';
  return etiketler[etiketler.length - 2];
}

// ------------------------------------------------------------------ politika

let kuralListesiOnbellek = []; // en son cekilen kurallar -- surukle-birak sirasi hesabi icin

async function yukleKurallar() {
  const kurallar = await getir('/api/kurallar');
  kuralListesiOnbellek = kurallar;
  await kuralDizininiTazele();

  const etiket = { watch: 'izle', block: 'engelle', deny: 'yönlendir', allow: 'izin ver' };
  const sinif = { watch: 'bypass', block: 'block', deny: 'block', allow: 'allow' };
  const eslemeMetni = { tam: 'eşittir', alt_alan_adlari: 'benzeri', benzeri: 'tüm benzerleri' };

  $('kural-listesi').innerHTML = kurallar.length
    ? kurallar.map((k) => `<tr draggable="true" class="kural-satir" data-id="${esc(k.id)}">
        <td class="surukle-tutamac" title="Sürükleyerek sırala">⠿</td>
        <td class="qname">${esc(k.hedef)}</td>
        <td>${esc(eslemeMetni[k.esleme] || k.esleme)}</td>
        <td><span class="etiket ${sinif[k.aksiyon] || 'pasif'}">${esc(etiket[k.aksiyon] || k.aksiyon)}</span></td>
        <td>${esc(k.olusturan || '–')}</td>
        <td>${esc(saat(k.olusturuldu, true))}</td>
        <td><button class="ghost kural-sil" data-id="${esc(k.id)}">Sil</button></td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="7">Kural yok — hiçbir şey engellenmiyor.</td></tr>';

  // DNS adi kutusunun onerileri: kullanici yazarken zaten kural olan
  // hedefler altta gorunsun ("fac" -> "facebook.com" gibi) -- aradigi
  // ZATEN varsa boylece gorup tekrar ayni seyi eklemeye kalkismaz.
  $('k-hedef-oneriler').innerHTML = kurallar
    .map((k) => `<option value="${esc(k.hedef)}"></option>`).join('');
}

// Surukle-birak sonrasi yeni gorsel sirayi politika_kurallari.oncelik'e
// yazar. Tam listeyi yeniden POST etmek yerine yalnizca ONCELIGI
// DEGISEN satirlari gonderiyoruz -- surukleme genelde tabloyu ikiye
// bolup az sayida satirin sirasini degistirir.
async function kuralSirasiniKaydet() {
  const satirlar = [...document.querySelectorAll('#kural-listesi tr.kural-satir')];
  const guncellenecek = [];
  satirlar.forEach((tr, i) => {
    const k = kuralListesiOnbellek.find((x) => String(x.id) === tr.dataset.id);
    if (k && k.oncelik !== i) guncellenecek.push({ ...k, oncelik: i });
  });
  if (!guncellenecek.length) return;

  try {
    for (const k of guncellenecek) {
      await yolla('POST', '/api/kurallar', {
        hedef_tipi: k.hedef_tipi, hedef: k.hedef, aksiyon: k.aksiyon,
        kapsam_tipi: k.kapsam_tipi, kapsam: k.kapsam, esleme: k.esleme,
        oncelik: k.oncelik,
      });
    }
    hata(null);
    await yukleKurallar();
  } catch (err) {
    hata(err.message);
    await yukleKurallar(); // basarisizlikta gercek durumu yeniden goster
  }
}

// ------------------------------------------------------------------- preset

let presetDizini = [];               // en son cekilen preset listesi
let presetPlatformSecim = new Map(); // servis_id -> aksiyon (diyalogda duzenlenen taslak)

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
    if (atamaHedef) await atamaKategorileriCiz();
  }
}

function preskatSecenekleriDoldur() {
  const kategoriler = Object.keys(KATEGORI_ADLARI);
  $('preset-kategori').innerHTML = kategoriler
    .map((k) => `<option value="${esc(k)}">${esc(katAd(k))}</option>`).join('');
}

async function presetPlatformlariCiz() {
  const kategori = $('preset-kategori').value;
  const veri = await getir(`/api/kategoriler?kategori=${encodeURIComponent(kategori)}`);
  const servisler = (veri.servisler || []).filter((s) => s.kategori === kategori);

  $('preset-platformlar').innerHTML = servisler.length
    ? servisler.map((s) => `<tr>
        <td>${esc(s.ad)}</td>
        <td>${presetAksiyonSecici(s.id)}</td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="2">Bu kategoride platform yok.</td></tr>';
}

function presetAksiyonSecici(servisId) {
  const mevcut = presetPlatformSecim.get(servisId) || '';
  const secenekler = [
    ['', 'varsayılan — izleniyor'],
    ['block', 'engelle'],
    ['deny', 'yönlendir'],
  ].map(([deger, etiket]) =>
    `<option value="${esc(deger)}"${deger === mevcut ? ' selected' : ''}>${esc(etiket)}</option>`
  ).join('');
  return `<select class="preset-aksiyon" data-servis="${esc(servisId)}">${secenekler}</select>`;
}

// ------------------------------------------------------------------ kesif

// En son cekilen oneri listesi: toplu onaylama, secili id'lerin
// paylasimli_cdn bayragini kontrol etmek icin buna bakar (tek tek onaylama
// gibi ayni uyariyi gostermesi icin -- bkz. kesif-toplu-onayla olay
// dinleyicisi asagida).
let kesifOnerileriDizini = [];

async function kesifOnerileriCiz() {
  const oneriler = await getir('/api/kesif/oneriler');
  kesifOnerileriDizini = oneriler;
  $('kesif-toplam').textContent = oneriler.length ? `${oneriler.length} bekliyor` : '';

  $('kesif-listesi').innerHTML = oneriler.length
    ? oneriler.map((o) => {
        const kayit = servisDizini.get(o.servis_id);
        const servisAdi = kayit ? kayit.ad : (o.servis_id || '–');
        return `<tr>
        <td><input type="checkbox" class="kesif-sec" data-id="${esc(o.id)}"></td>
        <td>${o.paylasimli_cdn ? '⚠ ' : ''}${esc(o.domain)}</td>
        <td>${esc(servisAdi)}</td>
        <td>${esc(o.yontem === 'zamansal_korelasyon' ? 'zamansal korelasyon' : 'isim eşleşmesi')}</td>
        <td class="num">${sayi(o.gorulme)}</td>
        <td>
          <button class="ghost kesif-onayla" data-id="${esc(o.id)}" data-cdn="${o.paylasimli_cdn ? '1' : '0'}">Onayla</button>
          <button class="ghost kesif-reddet" data-id="${esc(o.id)}">Reddet</button>
        </td>
      </tr>`;
      }).join('')
    : '<tr class="bos"><td colspan="6">Bekleyen öneri yok.</td></tr>';
}

// Tek satir ve toplu onaylama AYNI uyariyi gostermeli -- paylasimli_cdn
// bayragi opsiyonel bir suslemedeki degil, kasitli bir guvenlik kapisi
// (bkz. kesifOnayla ve kesif-toplu-onayla olay dinleyicisi).
const KESIF_CDN_UYARISI = 'Bu alan adı paylaşımlı bir CDN/kök alan adı altında. Onaylamaya devam edilsin mi?';

async function kesifOnayla(id, cdnMi) {
  if (cdnMi && !confirm(KESIF_CDN_UYARISI)) {
    return;
  }
  await yolla('POST', `/api/kesif/${id}/onayla`, { kapsam_modu: 'fqdn' });
  await kesifOnerileriCiz();
  await yukleKategoriler();
}

async function kesifReddet(id) {
  await yolla('POST', `/api/kesif/${id}/reddet`, {});
  await kesifOnerileriCiz();
  await yukleKategoriler();
}

// --------------------------------------------------------------- filtre atama

let atamaHedef = null; // {kapsam_tipi, kapsam} -- "New" secildikten sonra dolar

async function atamaCihazSecenekleriniDoldur() {
  const cihazlar = await getir(`/api/devices?range=${encodeURIComponent(pencere())}`);
  $('atama-cihaz').innerHTML = cihazlar
    .map((d) => `<option value="${esc(d.client_ip)}">${esc(cihazGoster(d.client_ip))}</option>`).join('');
}

async function atamaHedefiUygula(kapsamTipi, kapsam) {
  atamaHedef = { kapsam_tipi: kapsamTipi, kapsam };
  $('atama-kategoriler-bolum').hidden = false;
  await atamaKategorileriCiz();
}

async function atamaKategorileriCiz() {
  if (!atamaHedef) return;
  const p = new URLSearchParams({ kapsam_tipi: atamaHedef.kapsam_tipi, kapsam: atamaHedef.kapsam });
  const atamalar = await getir('/api/filtre-atama?' + p.toString());
  const atamaMap = new Map(atamalar.map((a) => [a.kategori, a.preset_id]));

  if (!presetDizini.length) presetDizini = await getir('/api/kategori-presetleri');

  const kategoriler = Object.keys(KATEGORI_ADLARI);
  $('atama-listesi').innerHTML = kategoriler.map((k) => {
    const buKategorininPresetleri = presetDizini.filter((p) => p.taban_kategori === k);
    const mevcut = atamaMap.get(k) || '';
    const secenekler = ['<option value="">varsayılan (izleniyor)</option>']
      .concat(buKategorininPresetleri.map((p) =>
        `<option value="${esc(p.id)}"${String(p.id) === String(mevcut) ? ' selected' : ''}>${esc(p.isim)}</option>`))
      .join('');
    return `<tr>
      <td>${esc(katAd(k))}</td>
      <td>
        <select class="politika atama-preset" data-kategori="${esc(k)}" data-onceki-deger="${esc(mevcut)}">${secenekler}</select>
        <span class="atama-onay" data-kategori="${esc(k)}" hidden>✓ kaydedildi</span>
      </td>
    </tr>`;
  }).join('');
}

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

// ------------------------------------------------------------------ cihazgrup

async function yukleCihazGruplari() {
  const cihazlar = await getir(`/api/devices?range=${encodeURIComponent(pencere())}`);

  $('cihazgrup-listesi').innerHTML = cihazlar.length
    ? cihazlar.map((d) => `<tr>
        <td><input type="checkbox" class="cihazgrup-sec" data-ip="${esc(d.client_ip)}"></td>
        <td>${esc(d.client_ip)}</td>
        <td>${esc(d.client_name || '–')}</td>
        <td>${cihazGrupSecici(d.client_ip, d.grup || '')}</td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="4">Bu pencerede cihaz yok.</td></tr>';
}

function cihazGrupSecici(ip, mevcut) {
  const secenekler = [
    ['', '—'],
    ['misafir', 'misafir'],
    ['admin', 'admin'],
    ['calisan', 'çalışan'],
  ].map(([deger, etiket]) =>
    `<option value="${esc(deger)}"${deger === mevcut ? ' selected' : ''}>${esc(etiket)}</option>`
  ).join('');
  return `<select class="politika cihazgrup" data-ip="${esc(ip)}"
                  aria-label="${esc(ip)} için grup">${secenekler}</select>`;
}

async function cihazGrubunuUygula(ip, grup) {
  await yolla('PUT', '/api/cihaz-gruplari/' + encodeURIComponent(ip), { grup });
  await yukleCihazGruplari();
}

// --------------------------------------------------------------- satir uret

function satirHTML(r, yeniMi) {
  const ips = (r.answers && r.answers.length)
    ? esc(r.answers.join(', '))
    : `<span class="bosluk" data-ne="${esc(r.empty_reason || 'Cevap yok')}">—</span>`;

  // Ulke hucresi: bayrak SUNUCUDAN geliyor (geoflag.CountryToFlag), burada
  // yeniden uretilmiyor -- formul tek yerde kalsin. Ulke bilinmiyorsa hucre
  // BOS kalir; her satira sembol koymak cozulmus ulkelerle bilinmeyenleri
  // gorsel olarak esitlerdi.
  const ulke = r.country_code
    ? `<span class="bayrak" data-ne="${esc(ulkeAciklamasi(r.country_code))}">${esc(r.country_flag)}</span>`
    : '';

  const karar = r.decision || 'allow';
  // Karar rozeti: bu tek hucre "ne oldu"yu net soylemeli. Politika
  // degistirme burada YAPILMIYOR -- kural eklemek/kaldirmak "DNS sorgu
  // kurallari" ve "Filtre atama" sekmelerinin isi, canli akis yalniz
  // gozlem icin (bkz. yukleKurallar'daki ayni sinif/etiket eslemesi).
  const sinif = { watch: 'bypass', block: 'block', deny: 'block', allow: 'allow' }[karar] || 'pasif';
  const etiketMetni = { allow: 'izin', watch: 'izle', block: 'engellendi', deny: 'yönlendirildi' }[karar] || karar;

  return `<tr class="${yeniMi ? 'yeni' : ''}">
    <td>${esc(saat(r.ts))}</td>
    <td><button class="ip-sec" data-ip="${esc(r.client_ip)}"
                title="${esc(r.client_ip)} — bu cihaza süz">${esc(cihazGoster(r.client_ip))}</button></td>
    <td>${esc(r.qtype)}${ne(referans.qtype[r.qtype])}</td>
    <td class="qname">${esc(r.qname)}</td>
    <td class="kategori">${kategoriHucresi(r)}</td>
    <td>${esc(r.rcode)}${ne(referans.rcode[r.rcode])}</td>
    <td>${ips}</td>
    <td class="ulke">${ulke}</td>
    <td class="num">${(r.latency_ms ?? 0).toFixed(1)} ms</td>
    <td><span class="etiket ${sinif}">${esc(etiketMetni)}</span></td>
  </tr>`;
}

// ------------------------------------------------------------ zaman grafigi

const iki = (n) => String(n).padStart(2, '0');

// Dilim genisligini okunabilir hale getirir: "1h0m0s" yerine "saatlik".
function dilimAdi(bucket) {
  return {
    '5m0s': '5 dakikalık dilimler',
    '15m0s': '15 dakikalık dilimler',
    '1h0m0s': 'saatlik dilimler',
    '6h0m0s': '6 saatlik dilimler',
  }[bucket] || '';
}

// Eksen etiketi 24 saatlik bicimde: 09:00 ile 21:00 karismasin.
function eksenEtiketi(tarih, kovaMs) {
  const d = new Date(tarih);
  if (kovaMs <= 900000) return `${iki(d.getHours())}:${iki(d.getMinutes())}`;
  if (kovaMs <= 3600000) return `${iki(d.getHours())}:00`;
  return `${iki(d.getDate())}.${iki(d.getMonth() + 1)} ${iki(d.getHours())}:00`;
}

// Etiketler cubuk sirasina gore degil SAAT KADRANINA gore secilir: saatlik
// dilimde 00:00, 03:00, 06:00... Boylece pencere kaydiginda etiketler yerinden
// oynamaz ve hangi saate baktigin belirsiz kalmaz. Etiketsiz cubuklarin
// altinda bosluk kalir, aralik gozle takip edilebilir.
function etiketlenirMi(tarih, kovaMs) {
  const d = new Date(tarih);
  if (kovaMs <= 300000) return d.getMinutes() % 15 === 0;  // 5 dk  -> ceyrek saatte bir
  if (kovaMs <= 900000) return d.getMinutes() === 0;       // 15 dk -> saat basi
  if (kovaMs <= 3600000) return d.getHours() % 3 === 0;    // 1 saat -> 3 saatte bir
  return d.getHours() % 12 === 0;                          // 6 saat -> gunde iki kez
}

function chizZaman(kovalar) {
  const el = $('chart');

  if (!kovalar || kovalar.length === 0) {
    el.innerHTML = '<svg height="70" width="100%" role="img" aria-label="Veri yok">' +
      '<text class="empty" x="10" y="40">Bu pencerede kayıt yok.</text></svg>';
    return;
  }

  const kovaMs = kovalar.length > 1
    ? new Date(kovalar[1].start) - new Date(kovalar[0].start)
    : 3600000;

  const H = 190, padUst = 12, padAlt = 34, padSol = 48, padSag = 12;
  const barGenis = 34;
  const W = Math.max(padSol + padSag + kovalar.length * barGenis, 360);
  const cizimY = H - padUst - padAlt;
  const enCok = Math.max(...kovalar.map((b) => b.count), 1);

  let svg = `<svg viewBox="0 0 ${W} ${H}" width="${W}" height="${H}" role="img" aria-label="Zaman içinde sorgu dağılımı">`;

  // Uc referans cizgisi yeterli; daha fazlasi izgara kalabaligi yapar.
  for (let i = 0; i <= 2; i++) {
    const deger = Math.round((enCok / 2) * i);
    const y = padUst + cizimY - (cizimY * i) / 2;
    svg += `<text class="axis" x="${padSol - 8}" y="${y + 3}" text-anchor="end">${deger}</text>`;
    svg += `<line x1="${padSol}" y1="${y}" x2="${W - padSag}" y2="${y}" stroke="currentColor" stroke-opacity="0.12"/>`;
  }

  kovalar.forEach((b, i) => {
    const yuk = b.count > 0 ? Math.max((b.count / enCok) * cizimY, 2) : 0;
    const x = padSol + i * barGenis + 4;
    const y = padUst + cizimY - yuk;

    // Bos kova da cizilir: zeminde ince bir iz birakir ki zaman ekseni
    // kesintisiz gorunsun. "Gece 3'te trafik yok" bilgisi de bir bulgudur.
    if (b.count > 0) {
      svg += `<rect class="bar" x="${x}" y="${y}" width="${barGenis - 8}" height="${yuk}" rx="2">`;
      svg += `<title>${esc(saat(b.start, true))} — ${b.count} sorgu</title></rect>`;
    } else {
      svg += `<rect class="bar-bos" x="${x}" y="${padUst + cizimY - 2}" width="${barGenis - 8}" height="2" rx="1">`;
      svg += `<title>${esc(saat(b.start, true))} — sorgu yok</title></rect>`;
    }

    if (etiketlenirMi(b.start, kovaMs)) {
      const mx = x + (barGenis - 8) / 2;
      // Etiketin ustune kisa bir kadran cizgisi: hangi cubuga ait oldugu belli olsun.
      svg += `<line class="tik" x1="${mx}" y1="${padUst + cizimY}" x2="${mx}" y2="${padUst + cizimY + 5}"/>`;
      svg += `<text class="axis" x="${mx}" y="${H - 14}" text-anchor="middle">${esc(eksenEtiketi(b.start, kovaMs))}</text>`;
    }
  });

  svg += '</svg>';
  el.innerHTML = svg;
}

// -------------------------------------------------------- en cok alan adlari

function chizTopDomains(liste) {
  const el = $('topdomains');

  if (!liste || liste.length === 0) {
    el.innerHTML = '<p class="empty-metin">Bu pencerede kayıt yok.</p>';
    return;
  }

  const enCok = Math.max(...liste.map((d) => d.count), 1);
  el.innerHTML = liste.map((d) => `
    <div class="td-satir">
      <span class="td-ad" title="${esc(d.domain)}">${esc(d.domain)}</span>
      <span class="td-cubuk"><span class="td-dolgu"></span></span>
      <span class="td-sayi">${d.count}</span>
    </div>`).join('');

  // Genislik satir ici style="" ile DEGIL, DOM uzerinden veriliyor: CSP
  // style-src 'self' satir ici stil oznitelilerini bloklar ve cubuklar
  // gorunmez olurdu. CSSOM ataması CSP kapsaminda degil.
  el.querySelectorAll('.td-dolgu').forEach((cubuk, i) => {
    cubuk.style.width = (liste[i].count / enCok) * 100 + '%';
  });
}

// ------------------------------------------------------------------- veri

async function yukleOzet() {
  const st = await getir('/api/stats?' + ortakParam().toString());

  $('m-total').textContent   = st.total ?? 0;
  $('m-blocked').textContent = st.blocked ?? 0;
  $('m-bypass').textContent  = st.bypass ?? 0;
  $('m-active').textContent  = st.active ?? 0;
  $('m-range').textContent   = $('range').selectedOptions[0].textContent.toLowerCase();
  $('m-devices-note').textContent =
    `son 5 dakikada sorgu atan · ${st.devices ?? 0} cihaz görüldü`;
  $('kova-bilgi').textContent = dilimAdi(st.bucket);

  chizZaman(st.buckets);
  chizTopDomains(st.top_domains);
}

// ------------------------------------------------------------ sistem durumu

// Bayti okunabilir hale getirir. Kuyruk boyutu bayt cinsinden gelir ama
// "209715200" kimseye bir sey anlatmaz.
function bayt(n) {
  if (!n) return '0 B';
  const birim = ['B', 'KB', 'MB', 'GB'];
  let i = 0;
  while (n >= 1024 && i < birim.length - 1) { n /= 1024; i++; }
  // sayi() ile ayni yerelde kalsin: aksi halde ayni hucrede "1.234 dosya"
  // (TR binlik ayraci) ile "1.5 KB" (nokta ondalik) yan yana gorunurdu.
  return n.toLocaleString('tr-TR', { maximumFractionDigits: i === 0 ? 0 : 1 }) + ' ' + birim[i];
}

const sayi = (n) => Number(n ?? 0).toLocaleString('tr-TR');

// Sistem durumu: kayit boru hattinin sagligi.
//
// Neden ayri bir bolum: kayit kaybinin IKI kaynagi var ve ikisi de daha
// once yalnizca log satirlarindan gorulebiliyordu.
//   1) Sink tamponu (buffer) dolarsa Push kaydi duserir  -> "dusen"
//   2) Disk kuyrugu ust siniri asarsa en eski dosyalar SILINIR -> "budanan"
// Ikisi de GERCEK kayip. "kuyruklanan" ise kayip DEGIL: OpenObserve'e
// ulasilamadi, kayitlar diskte bekliyor ve servis donunce gonderilecek --
// kuyrugun var olma sebebi tam olarak bu. Ayrimi bozmamak onemli, aksi
// halde kuyruk isini yaptigi anda panel yaniltici sekilde kirmizi olurdu.
async function yukleSistem() {
  const h = await getir('/api/health');
  const k = h.kayit || {};
  const q = h.kuyruk || {};

  const saatler = h.saklama_saat ?? 0;
  const saklama = saatler === 0
    ? 'süresiz (temizlik kapalı)'
    : (saatler % 24 === 0 ? `${saatler / 24} gün` : `${saatler} saat`);

  // Kuyruk OKUNAMADIYSA sunucu sayı yerine {hata: "..."} döndürür. Sıfır
  // göstermek burada yanıltıcı olurdu: tam bir başarısızlık "her şey
  // yolunda" gibi görünürdü — bu bölümün var olma sebebine aykırı.
  const kuyrukHatasi = q.hata || null;
  const kuyrukDeger = kuyrukHatasi
    ? 'okunamadı'
    : `${sayi(q.dosya)} dosya · ${bayt(q.bayt)}`;
  const budananDeger = kuyrukHatasi
    ? 'okunamadı'
    : `${sayi(q.budanan_dosya)} dosya · ${bayt(q.budanan_bayt)}`;
  // Üst sınır SUNUCUDAN geliyor; burada sabit kodlanırsa değer
  // değiştiğinde panel sessizce yanlış sayı gösterirdi.
  const sinir = q.ust_sinir ? bayt(q.ust_sinir) : 'üst sınır';

  const satirlar = [
    ["Yazılan",     sayi(k.yazilan),     "OpenObserve'e başarıyla gönderilen kayıt"],
    ["Düşen",       sayi(k.dusen),       "tampon dolu olduğu için atılan kayıt — GERÇEK kayıp"],
    ["Kuyruklanan", sayi(k.kuyruklanan), "OpenObserve'e ulaşılamadı, diskte bekliyor — kayıp değil"],
    ["Başarısız",   sayi(k.basarisiz),   "ne gönderilebildi ne kuyruğa yazılabildi — GERÇEK kayıp"],
    ["Kuyruk",      kuyrukDeger, "gönderilmeyi bekleyen disk kuyruğu"],
    ["Budanan",     budananDeger,
                    `kuyruk üst sınırı (${sinir}) aşıldığı için silinen en eski dosyalar — GERÇEK kayıp`],
    ["Saklama",     saklama,             "kayıtlar bu süre sonunda OpenObserve'den silinir"],
    ['Veritabanı',  h.veritabani_hazir ? 'hazır' : 'kapalı', 'durum verisinin tutulduğu SQLite'],
  ];

  $('sistem').innerHTML = satirlar.map(([ad, deger, aciklama]) => `
    <div class="sistem-oge">
      <span class="sistem-ad">${esc(ad)} ${ne(aciklama)}</span>
      <span class="sistem-deger">${esc(deger)}</span>
    </div>`).join('');

  // Kayip varsa sessiz gecme. Kuyruklanan burada BILEREK sayilmiyor:
  // o kayip degil, ertelenmis gonderim -- kuyrugun var olma sebebi.
  const kayip = Number(k.dusen ?? 0) + Number(k.basarisiz ?? 0) + Number(q.budanan_dosya ?? 0);
  const uyari = $('sistem-uyari');

  if (kuyrukHatasi) {
    uyari.hidden = false;
    uyari.textContent = 'Kuyruk durumu okunamadı: ' + kuyrukHatasi +
      ' — kuyrukta bekleyen veya budanan kayıt olup olmadığı BİLİNMİYOR.';
  } else if (kayip > 0) {
    uyari.hidden = false;
    uyari.textContent = 'Kayıt kaybı var: ' +
      `${sayi(k.dusen)} düşen, ${sayi(k.basarisiz)} başarısız, ${sayi(q.budanan_dosya)} budanan dosya. ` +
      "Düşen sayısı artıyorsa Corefile'da querylog buffer değerini artır.";
  } else {
    uyari.hidden = true;
  }
}

// Cihaz etiketini uretir: isim verilmisse "Salon TV (192.168.1.50)".
function cihazEtiketi(d) {
  return d.client_name ? `${d.client_name} (${d.client_ip})` : d.client_ip;
}

// Kayitlar sekmesindeki cihaz kutusu serbest metin kabul eder: IP de yazilabilir,
// cihaza verilen isim de. Girilen metni sorguya gidecek IP'ye cevirir.
function cihazCoz(metin) {
  const t = (metin || '').trim();
  if (!t) return '';

  // Listeden secildiyse "Salon TV (192.168.1.50)" gelir; IP'yi ayikla.
  const parantez = t.match(/\(([^)]+)\)\s*$/);
  if (parantez) return parantez[1].trim();

  // Dogrudan adres yazildiysa oldugu gibi kullan.
  if (/^[0-9a-fA-F.:]+$/.test(t)) return t;

  // Isim yazildiysa cihaz dizininde ara (buyuk/kucuk harf ve kismi eslesme).
  const kucuk = t.toLocaleLowerCase('tr');
  const bulunan = cihazDizini.find(
    (d) => d.name && d.name.toLocaleLowerCase('tr').includes(kucuk));
  return bulunan ? bulunan.ip : t;
}

// Bir cihaza odaklan: kayitlar sekmesine gec ve suzgeci o cihaza ayarla.
// Canli akista veya kayitlarda bir IP'ye tiklaninca cagrilir.
function cihazaOdaklan(ip) {
  const kayit = cihazDizini.find((d) => d.ip === ip);
  $('f-client').value = kayit
    ? (kayit.name ? `${kayit.name} (${kayit.ip})` : kayit.ip)
    : ip;

  document.querySelector('.tab[data-tab="kayitlar"]').click();
  sayfa = 0;
  yukleKayitlar().catch((e) => hata(e.message));
}

async function yukleCihazlar() {
  // Cihaz listesi HER ZAMAN cihaz suzgecinden bagimsiz cekilir: bir cihaz
  // secili olsa bile listenin tamami gorunmeli, yoksa secimi degistiremezsin.
  // Sunucunun kendi adresleri sunucu tarafinda zaten dislaniyor.
  const cihazlar = await getir(`/api/devices?range=${encodeURIComponent(pencere())}`);

  // Kullanici isim yazarken tabloyu yeniden cizmek yazdigini siler.
  const yaziyor = document.activeElement && document.activeElement.classList.contains('ad-giris');
  if (!yaziyor) {
    $('cihazlar').innerHTML = cihazlar.length
      ? cihazlar.map((d) => `<tr>
          <td>${d.active
            ? '<span class="etiket allow">aktif</span>'
            : '<span class="etiket pasif">pasif</span>'}</td>
          <td>${esc(d.client_ip)}</td>
          <td><input class="ad-giris" data-ip="${esc(d.client_ip)}"
                     value="${esc(d.client_name || '')}"
                     placeholder="${yoneticiMi() ? 'isim ver…' : '–'}"
                     maxlength="64" ${yoneticiMi() ? '' : 'readonly'}></td>
          <td class="num">${d.queries}</td>
          <td>${esc(saat(d.last_seen, true))}</td>
        </tr>`).join('')
      : '<tr class="bos"><td colspan="5">Bu pencerede cihaz yok.</td></tr>';
  }

  // Isimden IP cozebilmek ve tablolarda isim gosterebilmek icin dizin.
  cihazDizini = cihazlar.map((d) => ({ ip: d.client_ip, name: d.client_name || '' }));

  // Ust bardaki secici: panelin kartlarini ve grafigini suzer.
  const sec = $('cihaz');
  const secili = sec.value;
  sec.innerHTML = '<option value="">tüm cihazlar</option>' +
    cihazlar.map((d) =>
      `<option value="${esc(d.client_ip)}">${esc(cihazEtiketi(d))}${d.active ? ' ●' : ''}</option>`).join('');
  sec.value = secili;

  // Kayitlar sekmesindeki serbest metin kutusunun onerileri.
  $('cihaz-listesi').innerHTML = cihazlar
    .map((d) => `<option value="${esc(cihazEtiketi(d))}"></option>`).join('');
}

// Cihaz adini kaydeder. Bos ad ismi kaldirir. Yonetici yetkisi ister.
async function isimKaydet(ip, ad) {
  try {
    await yolla('PUT', '/api/devices/' + encodeURIComponent(ip), { name: ad });
  } catch (e) {
    throw new Error('İsim kaydedilemedi: ' + e.message);
  }
}

async function yukleKayitlar() {
  const limit = parseInt($('f-limit').value, 10);
  const cihazIP = cihazCoz($('f-client').value);

  const p = new URLSearchParams();
  if (cihazIP)               p.set('client', cihazIP);
  if ($('f-q').value.trim()) p.set('q', $('f-q').value.trim());
  if ($('f-decision').value) p.set('decision', $('f-decision').value);
  if ($('f-country').value.trim()) p.set('country', $('f-country').value.trim().toUpperCase());

  p.set('range', kayitPencere());
  p.set('limit', limit);
  p.set('offset', sayfa * limit);

  const sonuc = await getir('/api/queries?' + p.toString());

  $('kayitlar').innerHTML = sonuc.rows.length
    ? sonuc.rows.map((r) => satirHTML(r, false)).join('')
    : '<tr class="bos"><td colspan="10">Bu filtreyle kayıt bulunamadı.</td></tr>';

  const ilk = sonuc.rows.length ? sonuc.offset + 1 : 0;
  $('p-durum').textContent = `${ilk}–${sonuc.offset + sonuc.rows.length}`;
  $('p-onceki').disabled = sayfa === 0;
  $('p-sonraki').disabled = !sonuc.more;
}

// ------------------------------------------------------ kullanici yonetimi

async function yukleKullanicilar() {
  const liste = await getir('/api/users');

  $('kullanici-listesi').innerHTML = liste.map((u) => {
    const kapsam = (u.gorebilecegi_cihazlar || []).join(', ');
    return `<tr>
      <td>${esc(u.kullanici_adi)}${u.id === ben.id ? ' <span class="etiket allow">sen</span>' : ''}
        ${u.parola_degistirmeli ? ' <span class="etiket block">parola değiştirmeli</span>' : ''}</td>
      <td><span class="etiket ${u.rol === 'yonetici' ? 'bypass' : 'pasif'}">${esc(u.rol)}</span></td>
      <td><input class="ad-giris kapsam-giris" data-id="${u.id}" value="${esc(kapsam)}"
           placeholder="tüm cihazlar" title="Virgülle ayrılmış IP listesi. Boş bırakılırsa tüm cihazları görür."></td>
      <td>${esc(saat(u.olusturuldu, true))}</td>
      <td>${u.son_giris ? esc(saat(u.son_giris, true)) : '<span class="bosluk">hiç girmedi</span>'}</td>
      <td>${u.id === ben.id
        ? ''
        : `<button class="ghost kullanici-sil" data-id="${u.id}" data-ad="${esc(u.kullanici_adi)}">Sil</button>`}</td>
    </tr>`;
  }).join('');
}

// Gizlenen cihazlari listeler. Yalnizca yonetici bu sekmeyi acabildigi
// icin uc de yalnizca yoneticiye acik (sunucu 403 doner); bu fonksiyon
// zaten yonetici olmayan bir kullanicinin gormedigi bir sekmeden cagrilir.
async function yukleGizliCihazlar() {
  const cevap = await getir('/api/devices/hidden');
  const liste = cevap.cihazlar || [];

  $('gizli-listesi').innerHTML = liste.length
    ? liste.map((ip) => `<tr>
        <td>${esc(ip)}</td>
        <td><button class="ghost cihaz-goster" data-ip="${esc(ip)}">Yeniden göster</button></td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="2">Gizli cihaz yok.</td></tr>';
}

// Bir cihazin gizlemesini kaldirir. Yonetici yetkisi ister.
async function gizlemeyiKaldir(ip) {
  try {
    await yolla('DELETE', '/api/devices/' + encodeURIComponent(ip) + '/hidden');
  } catch (e) {
    throw new Error('Gizleme kaldırılamadı: ' + e.message);
  }
}

async function yukleDenetim() {
  const kayitlar = await getir('/api/audit?limit=200');

  $('denetim-listesi').innerHTML = kayitlar.length
    ? kayitlar.map((k) => `<tr>
        <td>${esc(saat(k.ts, true))}</td>
        <td>${esc(k.kullanici || '–')}</td>
        <td>${esc(k.eylem)}</td>
        <td>${esc(k.detay || '')}</td>
        <td>${esc(k.ip || '')}</td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="5">Kayıt yok.</td></tr>';
}

// -------------------------------------------------------------- canli akis

function canliBaslat() {
  const durum = $('conn');
  const kaynak = new EventSource('/api/stream');

  kaynak.onopen = () => {
    durum.dataset.state = 'acik';
    durum.textContent = 'canlı';
  };

  // EventSource kopan baglantiyi kendiliginden yeniden kurar; burada sadece
  // kullaniciya durumu bildiriyoruz.
  kaynak.onerror = () => {
    durum.dataset.state = 'kopuk';
    durum.textContent = 'bağlantı koptu, yeniden deneniyor…';
  };

  kaynak.onmessage = (olay) => {
    let r;
    try { r = JSON.parse(olay.data); } catch (_) { return; }

    // Akis tum cihazlari yayinlar; suzgec istemci tarafinda uygulanir ki
    // cihaz degistirince yeniden baglanmak gerekmesin.
    if (secilenCihaz() && r.client_ip !== secilenCihaz()) return;

    const govde = $('canli');
    const bos = govde.querySelector('.bos');
    if (bos) bos.remove();

    govde.insertAdjacentHTML('afterbegin', satirHTML(r, true));
    while (govde.rows.length > CANLI_SINIR) govde.deleteRow(-1);
  };
}

// ---------------------------------------------------------------- ipuclari

function ipucuKur() {
  const kutu = $('ipucu');

  const goster = (hedef) => {
    kutu.textContent = hedef.dataset.ne;
    kutu.hidden = false;

    const k = hedef.getBoundingClientRect();
    kutu.style.left = Math.min(k.left, window.innerWidth - kutu.offsetWidth - 12) + 'px';
    kutu.style.top = (k.bottom + 6 + kutu.offsetHeight > window.innerHeight)
      ? (k.top - kutu.offsetHeight - 6) + 'px'
      : (k.bottom + 6) + 'px';
  };
  const gizle = () => { kutu.hidden = true; };

  document.addEventListener('mouseover', (e) => {
    const hedef = e.target.closest('[data-ne]');
    if (hedef) goster(hedef);
  });

  document.addEventListener('mouseout', (e) => {
    if (e.target.closest('[data-ne]')) gizle();
  });

  // Dokunmatik ekranda mouseover hic tetiklenmez: "?" isaretleri tiklanir
  // ama hicbir sey olmazdi, yani panelin "bu kisaltma ne demek" ogretici
  // degeri mobilde tamamen kayboluyordu. Tiklama ve klavye odagi da acsin.
  document.addEventListener('click', (e) => {
    const hedef = e.target.closest('[data-ne]');
    if (hedef) {
      e.preventDefault();
      kutu.hidden ? goster(hedef) : gizle();
    } else {
      gizle();
    }
  });

  document.addEventListener('focusin', (e) => {
    const hedef = e.target.closest('[data-ne]');
    if (hedef) goster(hedef);
  });
  document.addEventListener('focusout', (e) => {
    if (e.target.closest('[data-ne]')) gizle();
  });
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') gizle();
  });
}

// ------------------------------------------------------------------- kurulum

// -------------------------------------------------------------- onizleme

// onizlemeIstekSirasi, YARIS DURUMUNU onler: kullanici hizli yazarken
// birden fazla istek ES ZAMANLI ucabilir, GEC baslayan bir istek ERKEN
// biterse (ag gecikmesi degisken) eski sonuc yeniyi EZER. Her istek
// kendi sira numarasini tasir; yalniz EN SON baslayan istek ekrani
// guncelleyebilir.
let onizlemeIstekSirasi = 0;
let onizlemeZamanlayici = null;

// onizlemeGuncelle, "bu kural neleri kapatacak" kutusunu #k-hedef/
// #k-esleme degerlerine gore doldurur. SESSIZCE HATA YUTAR -- onizleme
// ikincil bir yardim, sunucu yavas/erisilemez oldugunda forma engel
// olmamali (kullanici yine de "Kural ekle"ye basabilmeli).
async function onizlemeGuncelle() {
  const kutu = $('k-onizleme');
  const hedef = $('k-hedef').value.trim();
  const esleme = $('k-esleme').value;

  if (!hedef) {
    kutu.hidden = true;
    return;
  }

  const buIstek = ++onizlemeIstekSirasi;
  let sonuc;
  try {
    sonuc = await getir(`/api/kurallar/onizleme?hedef=${encodeURIComponent(hedef)}&esleme=${encodeURIComponent(esleme)}`);
  } catch (_) {
    return;
  }
  if (buIstek !== onizlemeIstekSirasi) return; // daha yeni bir istek zaten basladi

  if (!sonuc.eslesenler || !sonuc.eslesenler.length) {
    kutu.hidden = true;
    return;
  }

  const enAz = sonuc.aday_havuzu_tasti ? 'en az ' : '';
  const satirlar = sonuc.eslesenler.map((e) =>
    `<li><span class="qname">${esc(e.domain)}</span><span class="num">${sayi(e.count)} sorgu</span></li>`
  ).join('');
  kutu.innerHTML =
    `<p>Son 7 günde <strong>${enAz}${sayi(sonuc.farkli_alan_adi)}</strong> farklı alan adıyla ` +
    `(<strong>${enAz}${sayi(sonuc.toplam_sorgu)}</strong> sorgu) eşleşirdi:</p>` +
    `<ul>${satirlar}</ul>`;
  kutu.hidden = false;
}

// Her tus vurusunda istek atmak yerine 300ms "debounce": kullanici
// yazmayi bir an durdurunca calisir. Sunucuyu gereksiz yere yormamak
// ve yaris durumunu azaltmak icin.
function onizlemeGecikmeliGuncelle() {
  clearTimeout(onizlemeZamanlayici);
  onizlemeZamanlayici = setTimeout(onizlemeGuncelle, 300);
}

// "benzeri" secilince kutucuk placeholder'i degisir -- kullanici
// hicbir zaman uzanti yazmamali (bkz. proje tasarimi: "benzeri" bir
// ALAN ADI degil bir MARKA KELIMESI bekler).
function kHedefPlaceholderGuncelle() {
  $('k-hedef').placeholder = $('k-esleme').value === 'benzeri'
    ? 'örn. instagram (uzantısız)'
    : 'örn. instagram.com';
}

function sekmeKur() {
  document.querySelectorAll('.tab').forEach((dugme) => {
    dugme.addEventListener('click', () => {
      document.querySelectorAll('.tab').forEach((d) => d.classList.remove('is-active'));
      dugme.classList.add('is-active');
      $('tab-panel').hidden          = dugme.dataset.tab !== 'panel';
      $('tab-kayitlar').hidden       = dugme.dataset.tab !== 'kayitlar';
      $('tab-dns-kurallari').hidden  = dugme.dataset.tab !== 'dns-kurallari';
      $('tab-siniflandirma').hidden  = dugme.dataset.tab !== 'siniflandirma';
      $('tab-filtreatama').hidden    = dugme.dataset.tab !== 'filtreatama';
      $('tab-kullanicilar').hidden   = dugme.dataset.tab !== 'kullanicilar';

      if (dugme.dataset.tab === 'kayitlar') {
        yukleKayitlar().catch((e) => hata(e.message));
      } else if (dugme.dataset.tab === 'dns-kurallari') {
        // Kategori/servis verisi (yukleKategoriler) burada GEREKMIYOR --
        // Grup 3.8'den beri ayri "siniflandirma" sekmesinde. kuralDizininiTazele
        // (kuralOnbellek icin) yukleKurallar icinde zaten cagriliyor.
        yukleKurallar().catch((e) => hata(e.message));
      } else if (dugme.dataset.tab === 'siniflandirma') {
        Promise.all([yukleKategoriler(), yuklePresetler(), kesifOnerileriCiz()]).catch((e) => hata(e.message));
      } else if (dugme.dataset.tab === 'filtreatama') {
        atamaCihazSecenekleriniDoldur().catch((e) => hata(e.message));
        if (!presetDizini.length) {
          getir('/api/kategori-presetleri').then((p) => { presetDizini = p; }).catch((e) => hata(e.message));
        }
        atamaKayitliFiltreleriCiz().catch((e) => hata(e.message));
      } else if (dugme.dataset.tab === 'kullanicilar') {
        Promise.all([yukleKullanicilar(), yukleGizliCihazlar(), yukleDenetim(), yukleCihazGruplari()])
          .catch((e) => hata(e.message));
      }
    });
  });
}

function olaylariBagla() {
  $('range').addEventListener('change', () => { sayfa = 0; tazele(); });

  // Kural formu.
  $('kural-form').addEventListener('submit', (e) => {
    e.preventDefault();
    const hedef = $('k-hedef').value.trim();
    if (!hedef) return;
    yolla('POST', '/api/kurallar', { hedef, aksiyon: $('k-aksiyon').value, esleme: $('k-esleme').value })
      .then(() => {
        $('k-hedef').value = '';
        $('k-onizleme').hidden = true;
        return yukleKurallar();
      })
      .catch((err) => hata(err.message));
  });

  // "Bu kural neleri kapatacak" onizlemesi: yazarken (gecikmeli) ve
  // esleme modu degisince (aninda) guncellenir.
  $('k-hedef').addEventListener('input', onizlemeGecikmeliGuncelle);
  $('k-esleme').addEventListener('change', () => {
    kHedefPlaceholderGuncelle();
    onizlemeGuncelle();
  });

  // DNS sorgu kurali listesinde surukle-birak siralama. Native HTML5 D&D:
  // surukleneni gorsel olarak tasiyoruz, birakinca kuralSirasiniKaydet
  // yeni sirayi kaydediyor. Tablo yenilendiginde satirlar SIFIRDAN
  // ciziliyor (bkz. yukleKurallar), o yuzden dogrudan baglanan
  // dragstart/dragover dinleyicileri degil DELEGASYON kullaniyoruz.
  let suruklenenId = null;
  $('kural-listesi').addEventListener('dragstart', (e) => {
    const tr = e.target.closest('.kural-satir');
    if (!tr) return;
    suruklenenId = tr.dataset.id;
    tr.classList.add('surukleniyor');
  });
  $('kural-listesi').addEventListener('dragend', (e) => {
    const tr = e.target.closest('.kural-satir');
    if (tr) tr.classList.remove('surukleniyor');
  });
  $('kural-listesi').addEventListener('dragover', (e) => {
    e.preventDefault();
    const uzerindeki = e.target.closest('.kural-satir');
    if (!uzerindeki || uzerindeki.dataset.id === suruklenenId) return;
    const suruklenen = $('kural-listesi').querySelector(`.kural-satir[data-id="${suruklenenId}"]`);
    if (!suruklenen) return;
    const kutu = uzerindeki.getBoundingClientRect();
    const oncesineKoy = e.clientY < kutu.top + kutu.height / 2;
    uzerindeki.parentNode.insertBefore(suruklenen, oncesineKoy ? uzerindeki : uzerindeki.nextSibling);
  });
  $('kural-listesi').addEventListener('drop', (e) => {
    e.preventDefault();
    kuralSirasiniKaydet().catch((err) => hata(err.message));
  });

  // Kural silme ve satir ici politika dropdown'i: DELEGASYON, cunku iki
  // tablo da surekli yeniden ciziliyor (canli akis her olayda, kayitlar
  // her filtrede) ve dogrudan baglanan dinleyiciler kaybolurdu.
  document.addEventListener('click', (e) => {
    const dugme = e.target.closest('.kural-sil');
    if (!dugme) return;
    yolla('DELETE', `/api/kurallar/${dugme.dataset.id}`)
      .then(yukleKurallar)
      .catch((err) => hata(err.message));
  });

  document.addEventListener('change', (e) => {
    const sec = e.target.closest('.politika');
    if (!sec) return;
    // Kategori/servis/cihazgrup/atama-preset seciciler ile satir ici alan
    // adi secicisi ayni sinifi paylasiyor; hangisi oldugunu data
    // ozniteligi ya da ek sinif soyluyor.
    if (sec.classList.contains('kat-politika')) {
      katPolitikaUygula(sec.dataset.tip, sec.dataset.hedef, sec.value)
        .catch((err) => hata(err.message));
    } else if (sec.classList.contains('cihazgrup')) {
      cihazGrubunuUygula(sec.dataset.ip, sec.value).catch((err) => hata(err.message));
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
  });

  document.addEventListener('change', (e) => {
    const sec = e.target.closest('.preset-aksiyon');
    if (!sec) return;
    if (sec.value === '') presetPlatformSecim.delete(sec.dataset.servis);
    else presetPlatformSecim.set(sec.dataset.servis, sec.value);
  });

  // ---------------------------------------------------- preset olusturucu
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

  $('preset-ac').addEventListener('click', () => {
    presetDialogAc(null).catch((e) => hata(e.message));
  });

  $('preset-vazgec').addEventListener('click', () => $('preset-kutu').close());
  $('preset-kapat').addEventListener('click', () => $('preset-kutu').close());

  $('preset-kategori').addEventListener('change', () => {
    presetPlatformSecim = new Map();
    presetPlatformlariCiz().catch((e) => hata(e.message));
  });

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
        // Listelenmeyen platformlar icin varsayilan hep "watch": zaten
        // izleniyor, ayrica secilebilir bir secenek olmasina gerek yok
        // (bkz. dialog-govde'deki aciklama metni).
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

  document.addEventListener('click', async (e) => {
    const dugme = e.target.closest('.preset-sil');
    if (!dugme) return;
    try {
      await yolla('DELETE', `/api/kategori-presetleri/${dugme.dataset.id}`);
      hata(null);
      await yuklePresetler();
    } catch (err) {
      hata(err.message);
    }
  });

  document.addEventListener('click', (e) => {
    const dugme = e.target.closest('.preset-duzenle');
    if (!dugme) return;
    const preset = presetDizini.find((p) => String(p.id) === dugme.dataset.id);
    if (!preset) return;
    presetDialogAc(preset).catch((err) => hata(err.message));
  });

  // -------------------------------------------------------- filtre atama
  $('atama-tip').addEventListener('change', () => {
    const cihazMi = $('atama-tip').value === 'cihaz';
    $('atama-grup-alani').hidden = cihazMi;
    $('atama-cihaz-alani').hidden = !cihazMi;
    if (cihazMi) atamaCihazSecenekleriniDoldur().catch((e) => hata(e.message));
  });

  $('atama-hedef-form').addEventListener('submit', (e) => {
    e.preventDefault();
    const kapsamTipi = $('atama-tip').value;
    const kapsam = kapsamTipi === 'grup' ? $('atama-grup').value : $('atama-cihaz').value;
    if (!kapsam) return;
    atamaHedefiUygula(kapsamTipi, kapsam).catch((err) => hata(err.message));
  });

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

  // ---------------------------------------------------------------- kesif
  $('kesif-tara').addEventListener('click', async () => {
    const dugme = $('kesif-tara');
    dugme.disabled = true;
    try {
      await yolla('POST', '/api/kesif/tara', {});
      hata(null);
      await kesifOnerileriCiz();
    } catch (err) {
      hata(err.message);
    } finally {
      dugme.disabled = false;
    }
  });

  document.addEventListener('click', (e) => {
    const onayla = e.target.closest('.kesif-onayla');
    if (onayla) {
      kesifOnayla(onayla.dataset.id, onayla.dataset.cdn === '1').catch((err) => hata(err.message));
      return;
    }
    const reddet = e.target.closest('.kesif-reddet');
    if (reddet) {
      kesifReddet(reddet.dataset.id).catch((err) => hata(err.message));
    }
  });

  document.addEventListener('change', (e) => {
    if (!e.target.classList.contains('kesif-sec')) return;
    const secili = document.querySelectorAll('.kesif-sec:checked').length;
    $('kesif-toplu-onayla').disabled = secili === 0;
  });

  $('kesif-toplu-onayla').addEventListener('click', async () => {
    const idler = [...document.querySelectorAll('.kesif-sec:checked')].map((el) => Number(el.dataset.id));
    if (idler.length === 0) return;
    // Secililerden herhangi biri paylasimli_cdn isaretliyse, tek satirdaki
    // Onayla ile AYNI uyariyi goster -- toplu onaylama bu kapiyi atlayamaz.
    const cdnliVar = kesifOnerileriDizini.some((o) => idler.includes(o.id) && o.paylasimli_cdn);
    if (cdnliVar && !confirm(KESIF_CDN_UYARISI)) {
      return;
    }
    const dugme = $('kesif-toplu-onayla');
    dugme.disabled = true;
    try {
      await yolla('POST', '/api/kesif/toplu-onayla', { idler, kapsam_modu: 'fqdn' });
      hata(null);
      await kesifOnerileriCiz();
      await yukleKategoriler();
    } catch (err) {
      hata(err.message);
      // Basarisizlikta checkbox'lar hala isaretli -- dugme etkin kalsin ki
      // kullanici tekrar denesin. kesifOnerileriCiz basariyla calisirsa
      // tabloyu zaten sifirlar (butun kutular isaretsiz doner).
      dugme.disabled = document.querySelectorAll('.kesif-sec:checked').length === 0;
    }
  });

  // ------------------------------------------------------------ cihazgrup
  $('cihazgrup-uygula').addEventListener('click', async () => {
    const grup = $('cihazgrup-toplu').value;
    if (!grup) return;
    const secililer = [...document.querySelectorAll('.cihazgrup-sec:checked')]
      .map((el) => el.dataset.ip);
    if (secililer.length === 0) return;
    const dugme = $('cihazgrup-uygula');
    dugme.disabled = true;
    try {
      for (const ip of secililer) {
        await yolla('PUT', '/api/cihaz-gruplari/' + encodeURIComponent(ip), { grup });
      }
      await yukleCihazGruplari();
      hata(null);
    } catch (err) {
      hata(err.message);
    } finally {
      dugme.disabled = false;
    }
  });

  // Kategori ekrani.
  $('kat-secim').addEventListener('change', () => {
    yukleKategoriler().catch((e) => hata(e.message));
  });

  // Sınıflandırma tablosunun ALTINDAKI sentinel gorunur olunca bir sonraki
  // sayfayi cek: tablewrap'in disinda, statik bir eleman oldugu icin
  // yukleKategoriler'in tbody'yi sifirlamasi bu gozlemi bozmuyor.
  new IntersectionObserver((girisler) => {
    if (girisler.some((g) => g.isIntersecting)) {
      kategorilerDahaFazlaGirdiYukle().catch((e) => hata(e.message));
    }
  }).observe($('kat-girdiler-sentinel'));

  document.addEventListener('click', (e) => {
    const goruntule = e.target.closest('.kat-goruntule');
    if (goruntule) { kategoriGoruntuleAc(goruntule.dataset.kategori); return; }
    const yeni = e.target.closest('.kat-yeni');
    if (yeni) kategoriYeniAc(yeni.dataset.kategori);
  });

  $('kategori-yeni-ac').addEventListener('click', () => kategoriYeniAc(null));
  $('kategori-goruntule-kapat').addEventListener('click', () => $('kategori-goruntule-kutu').close());
  $('kategori-goruntule-vazgec').addEventListener('click', () => $('kategori-goruntule-kutu').close());
  $('kategori-yeni-kapat').addEventListener('click', () => $('kategori-yeni-kutu').close());
  $('kategori-yeni-vazgec').addEventListener('click', () => $('kategori-yeni-kutu').close());

  $('kategori-yeni-form').addEventListener('submit', (e) => {
    e.preventDefault();
    const kategoriYeniHata = (mesaj) => {
      $('kategori-yeni-hata').textContent = mesaj || '';
      $('kategori-yeni-hata').hidden = !mesaj;
    };
    const kategori = $('kategori-yeni-kategori').value.trim();
    const domain = $('kategori-yeni-domain').value.trim();
    if (!kategori || !domain) return;

    $('kategori-yeni-basari').hidden = true;
    kategoriYeniHata(null);

    yolla('POST', '/api/kategoriler', { domain, kategori, servis_id: alanAdindanPlatformTuret(domain) })
      .then(() => yukleKategoriler())
      .then(() => {
        $('kategori-yeni-domain').value = '';
        $('kategori-yeni-basari').hidden = false;
      })
      .catch((err) => kategoriYeniHata(err.message));
  });

  $('kat-katalog').addEventListener('click', () => {
    const dugme = $('kat-katalog');
    const eskiMetin = dugme.textContent;
    dugme.disabled = true;
    dugme.textContent = 'İndiriliyor…';
    yolla('POST', '/api/katalog/indir')
      .then((sonuc) => {
        hata(null);
        dugme.textContent = `${sayi(sonuc.servis)} servis · ${sayi(sonuc.alan_adi)} alan adı yüklendi`;
        return yukleKategoriler();
      })
      .catch((err) => { hata('Katalog indirilemedi: ' + err.message); dugme.textContent = eskiMetin; })
      .finally(() => { dugme.disabled = false; });
  });

  document.addEventListener('click', (e) => {
    const dugme = e.target.closest('.kat-sil');
    if (!dugme) return;
    yolla('DELETE', `/api/kategoriler/${encodeURIComponent(dugme.dataset.domain)}`)
      .then(yukleKategoriler)
      .catch((err) => hata(err.message));
  });

  // Ust bardaki cihaz secimi, kayitlar sekmesindeki filtreyi de takip etsin;
  // iki yerde ayri secim yapmak kafa karistirir.
  $('cihaz').addEventListener('change', () => {
    const secim = $('cihaz').selectedOptions[0];
    $('f-client').value = secilenCihaz() ? secim.textContent.replace(/\s*●$/, '') : '';
    sayfa = 0;
    $('canli').innerHTML = '<tr class="bos"><td colspan="10">Cihaz değişti, yeni sorgular buraya düşecek.</td></tr>';
    tazele();
  });

  $('f-uygula').addEventListener('click', () => { sayfa = 0; yukleKayitlar().catch((e) => hata(e.message)); });
  $('f-q').addEventListener('keydown', (e) => { if (e.key === 'Enter') $('f-uygula').click(); });
  $('f-country').addEventListener('keydown', (e) => { if (e.key === 'Enter') $('f-uygula').click(); });
  $('f-client').addEventListener('keydown', (e) => { if (e.key === 'Enter') $('f-uygula').click(); });
  // Listeden secim yapildiginda beklemeden uygula.
  $('f-client').addEventListener('change', () => { sayfa = 0; yukleKayitlar().catch((e) => hata(e.message)); });

  // Herhangi bir tablodaki cihaz hucresine tiklayinca o cihaza suz.
  document.addEventListener('click', (e) => {
    const dugme = e.target.closest('.ip-sec');
    if (dugme) cihazaOdaklan(dugme.dataset.ip);
  });
  $('f-limit').addEventListener('change', () => { sayfa = 0; yukleKayitlar().catch((e) => hata(e.message)); });
  $('f-range').addEventListener('change', () => { sayfa = 0; yukleKayitlar().catch((e) => hata(e.message)); });

  // "En cok sorulan alan adlari" listesini elle tazele. Otomatik yenileme
  // 15 saniyede bir zaten calisiyor; bu dugme beklemeden gormek icin.
  $('td-yenile').addEventListener('click', async (e) => {
    const dugme = e.currentTarget;
    dugme.disabled = true;
    dugme.textContent = 'Yenileniyor…';
    try {
      await yukleOzet();
      hata(null);
    } catch (err) {
      hata(err.message);
    } finally {
      dugme.disabled = false;
      dugme.textContent = 'Yenile';
    }
  });

  $('cikis').addEventListener('click', async () => {
    try {
      await yolla('POST', '/api/auth/cikis');
    } catch (_) { /* zaten cikmis olabilir */ }
    window.location.href = '/giris.html';
  });

  // ---------------------------------------------------- parola degistirme
  // Basliktaki dugmeden aciliyor, Kullanicilar sekmesinden degil: o sekme
  // yalnizca yoneticiye acik, oysa izleyici de kendi parolasini degistirmeli.
  const parolaHata = (mesaj) => {
    const el = $('parola-hata');
    el.textContent = mesaj || '';
    el.hidden = !mesaj;
  };

  $('parola-ac').addEventListener('click', () => {
    $('parola-form').reset();
    parolaHata(null);
    $('parola-kutu').showModal();
  });

  $('parola-vazgec').addEventListener('click', () => $('parola-kutu').close());

  $('parola-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    // Tekrar alani yalnizca tarayicida kontrol ediliyor; sunucuya gonderilmiyor.
    // Amaci yazim hatasiyla kilitlenmeyi onlemek, bir guvenlik kurali degil.
    if ($('p-yeni').value !== $('p-yeni2').value) {
      parolaHata('yeni parolalar birbirini tutmuyor');
      return;
    }
    const dugme = $('parola-kaydet');
    dugme.disabled = true;
    try {
      await yolla('POST', '/api/auth/parola', {
        parola: $('p-eski').value,
        yeni_parola: $('p-yeni').value,
      });
      $('parola-kutu').close();
      hata(null);

      // Zorunlu degisiklikte panel henuz yuklenmedi: yenileyip normal
      // acilisa gec.
      if (ben.parola_degistirmeli) {
        window.location.reload();
        return;
      }
      // Denetim kaydi yoneticide aciksa yeni satir hemen gorunsun.
      if (ben && ben.rol === 'yonetici') yukleDenetim().catch(() => {});
    } catch (err) {
      parolaHata(err.message);
    } finally {
      dugme.disabled = false;
    }
  });

  $('kullanici-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    try {
      await yolla('POST', '/api/users', {
        kullanici_adi: $('k-ad').value.trim(),
        parola: $('k-parola').value,
        rol: $('k-rol').value,
      });
      $('k-ad').value = '';
      $('k-parola').value = '';
      hata(null);
      await Promise.all([yukleKullanicilar(), yukleDenetim()]);
    } catch (err) {
      hata(err.message);
    }
  });

  $('kullanici-listesi').addEventListener('click', async (e) => {
    const dugme = e.target.closest('.kullanici-sil');
    if (!dugme) return;
    if (!confirm(`"${dugme.dataset.ad}" hesabı silinsin mi? Açık oturumları da kapanır.`)) return;
    try {
      await yolla('DELETE', '/api/users/' + dugme.dataset.id);
      hata(null);
      await Promise.all([yukleKullanicilar(), yukleDenetim()]);
    } catch (err) {
      hata(err.message);
    }
  });

  // Kapsam alani: Enter'a basinca veya alandan cikinca kaydedilir.
  // Bos birakmak kisiti kaldirir (tum cihazlar).
  $('kullanici-listesi').addEventListener('keydown', (e) => {
    if (e.target.classList.contains('kapsam-giris') && e.key === 'Enter') e.target.blur();
  });
  $('kullanici-listesi').addEventListener('focusout', async (e) => {
    const alan = e.target;
    if (!alan.classList.contains('kapsam-giris')) return;
    if (alan.value === alan.defaultValue) return;
    const cihazlar = alan.value.split(',').map((v) => v.trim()).filter(Boolean);
    try {
      await yolla('PUT', '/api/users/' + alan.dataset.id + '/kapsam', { cihazlar });
      alan.defaultValue = alan.value;
      hata(null);
      await yukleDenetim();
    } catch (err) {
      hata(err.message);
      alan.value = alan.defaultValue;
    }
  });

  $('denetim-yenile').addEventListener('click', () => {
    yukleDenetim().catch((e) => hata(e.message));
  });

  $('gizli-yenile').addEventListener('click', () => {
    yukleGizliCihazlar().catch((e) => hata(e.message));
  });

  $('gizli-listesi').addEventListener('click', async (e) => {
    const dugme = e.target.closest('.cihaz-goster');
    if (!dugme) return;
    dugme.disabled = true;
    try {
      await gizlemeyiKaldir(dugme.dataset.ip);
      hata(null);
      await Promise.all([yukleGizliCihazlar(), yukleCihazlar(), yukleDenetim()]);
    } catch (err) {
      hata(err.message);
      dugme.disabled = false;
    }
  });

  // Aktif cihaz kartina tiklayinca alttaki cihaz listesine kaydir.
  const kartaBas = () => {
    $('cihazlar-bolum').scrollIntoView({ behavior: 'smooth', block: 'start' });
    $('cihazlar-bolum').classList.add('vurgu');
    setTimeout(() => $('cihazlar-bolum').classList.remove('vurgu'), 1200);
  };
  $('kart-aktif').addEventListener('click', kartaBas);
  $('kart-aktif').addEventListener('keydown', (e) => {
    if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); kartaBas(); }
  });

  $('f-sifirla').addEventListener('click', () => {
    $('f-client').value = '';
    $('f-q').value = '';
    $('f-decision').value = '';
    $('f-country').value = '';
    $('f-range').value = '24h';
    sayfa = 0;
    yukleKayitlar().catch((e) => hata(e.message));
  });

  $('p-onceki').addEventListener('click', () => {
    if (sayfa > 0) { sayfa--; yukleKayitlar().catch((e) => hata(e.message)); }
  });
  $('p-sonraki').addEventListener('click', () => {
    sayfa++; yukleKayitlar().catch((e) => hata(e.message));
  });

  $('temizle').addEventListener('click', () => {
    $('canli').innerHTML = '<tr class="bos"><td colspan="10">Temizlendi. Yeni sorgular buraya düşecek.</td></tr>';
  });

  // Cihaz adi: Enter'a basinca veya alandan cikinca kaydedilir.
  $('cihazlar').addEventListener('keydown', (e) => {
    if (e.target.classList.contains('ad-giris') && e.key === 'Enter') e.target.blur();
  });
  $('cihazlar').addEventListener('focusout', async (e) => {
    const alan = e.target;
    if (!alan.classList.contains('ad-giris')) return;
    if (alan.value === alan.defaultValue) return; // degismediyse istek atma
    try {
      await isimKaydet(alan.dataset.ip, alan.value);
      alan.defaultValue = alan.value;
      hata(null);
      await yukleCihazlar(); // seciciler yeni ismi gostersin
    } catch (err) {
      hata(err.message);
      alan.value = alan.defaultValue;
    }
  });
}

async function tazele() {
  try {
    await Promise.all([yukleOzet(), yukleCihazlar(), yukleSistem(), kuralDizininiTazele()]);
    if (!$('tab-kayitlar').hidden) await yukleKayitlar();
    hata(null);
  } catch (e) {
    hata(e.message);
  }
}

async function basla() {
  // Once kim oldugumuzu ogren. Oturum yoksa getir() zaten giris ekranina
  // yonlendirir; panel hic cizilmez.
  try {
    ben = await getir('/api/auth/ben');
  } catch (_) {
    return;
  }

  $('kim').textContent = `${ben.kullanici_adi} · ${ben.rol}`;
  if (yoneticiMi()) {
    $('tab-dns-kurallari-dugme').hidden = false;
    $('tab-siniflandirma-dugme').hidden = false;
    $('tab-filtreatama-dugme').hidden = false;
    $('tab-kullanicilar-dugme').hidden = false;
  }

  sekmeKur();
  olaylariBagla();
  ipucuKur();

  // Parolayi YONETICI belirlediyse, kullanici degistirene kadar panelin
  // geri kalani kapali (sunucu 403 donuyor). Kutuyu hemen aciyoruz ki
  // kullanici ne yapmasi gerektigini anlasin.
  if (ben.parola_degistirmeli) {
    hata('Parolanı yönetici belirledi. Devam etmek için kendi parolanı belirle.');
    $('parola-vazgec').hidden = true;
    $('parola-form').reset();
    $('parola-kutu').showModal();
    return; // veri yukleme baslatilmiyor; degisiklikten sonra sayfa yenilenecek
  }

  // Aciklamalar bir kez cekilip onbellege alinir; her satir icin istek yok.
  try {
    referans = await getir('/api/reference');
  } catch (e) {
    hata('Açıklamalar yüklenemedi: ' + e.message);
  }

  await tazele();
  canliBaslat();
  setInterval(tazele, YENILE_MS);
}

basla();

// Panel duman testi: controlpanel/web/app.js'i sahte bir DOM icinde
// yukleyip cizim fonksiyonlarini gercekten CALISTIRIR.
//
// NEDEN VAR: "node --check" yalnizca SOZDIZIMINI dogrular. Tanimsiz bir
// degiskene basvurmak (orn. hic tanimlanmamis bir yardimci) ya da olmayan
// bir element id'si kullanmak sozdizimi acisindan gecerlidir ve check'ten
// gecer -- ama tarayicida panelin TAMAMINI oldurur. Bu tam olarak iki kez
// yasandi: app.js parse edilemedigi icin panel giris sonrasi olu bir
// iskelet olarak aciliyordu ve hicbir Go testi bunu goremiyordu (dosya
// go:embed ile ham bayt olarak gomuluyor).
//
// Kapsam: (1) app.js hatasiz yuklenmeli, (2) $('...') ile aranan her id
// index.html'de GERCEKTEN bulunmali, (3) cizim fonksiyonlari ornek
// verilerle calistirildiginda hata atmamali.

'use strict';

const fs = require('fs');
const path = require('path');
const vm = require('vm');

const kok = path.join(__dirname, '..', 'controlpanel', 'web');
const appJS = fs.readFileSync(path.join(kok, 'app.js'), 'utf8');
const indexHTML = fs.readFileSync(path.join(kok, 'index.html'), 'utf8');

let hataSayisi = 0;
const basarisiz = (mesaj) => { console.error('HATA: ' + mesaj); hataSayisi++; };

// ---------------------------------------------------------- 1) id capraz kontrol

const htmlIdleri = new Set(
  [...indexHTML.matchAll(/\bid="([^"]+)"/g)].map((m) => m[1])
);
const kullanilanIdler = new Set(
  [...appJS.matchAll(/\$\('([^']+)'\)/g)].map((m) => m[1])
);

for (const id of [...kullanilanIdler].sort()) {
  if (!htmlIdleri.has(id)) {
    basarisiz(`app.js '${id}' id'sini ariyor ama index.html'de yok`);
  }
}

// ------------------------------------------------------------- 2) sahte DOM

function sahteElement(id) {
  const el = {
    id,
    textContent: '',
    innerHTML: '',
    value: '',
    defaultValue: '',
    hidden: false,
    disabled: false,
    checked: false,
    style: {},
    dataset: {},
    classList: { add() {}, remove() {}, toggle() {}, contains: () => false },
    selectedOptions: [{ textContent: 'Son 24 saat' }],
    addEventListener() {},
    removeEventListener() {},
    appendChild() {},
    insertAdjacentHTML() {},
    setAttribute() {},
    removeAttribute() {},
    getAttribute: () => null,
    focus() {},
    blur() {},
    click() {},
    reset() {},
    showModal() {},
    close() {},
    remove() {},
    querySelector: () => sahteElement('ic'),
    querySelectorAll: () => [],
    getBoundingClientRect: () => ({ left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 }),
    closest: () => null,
    get lastElementChild() { return null; },
    get children() { return []; },
    get rows() { return []; },
  };
  return el;
}

const elemanlar = new Map();
const elemanAl = (id) => {
  if (!elemanlar.has(id)) elemanlar.set(id, sahteElement(id));
  return elemanlar.get(id);
};

const sahteDocument = {
  getElementById: elemanAl,
  querySelector: () => sahteElement('q'),
  querySelectorAll: () => [],
  createElement: (etiket) => sahteElement(etiket),
  addEventListener() {},
  body: sahteElement('body'),
  documentElement: sahteElement('html'),
};

// fetch REDDEDIYOR: app.js sonunda basla() cagriliyor ve ilk isi
// getir('/api/auth/ben'). Reddedince basla() kendi try/catch'inde erken
// donuyor, boylece fonksiyonlari BIZ kontrollu sekilde cagirabiliyoruz.
const baglam = {
  document: sahteDocument,
  window: { location: { href: '' }, innerWidth: 1280, innerHeight: 800 },
  fetch: () => Promise.reject(new Error('duman testi: ag yok')),
  EventSource: function () { return { close() {}, addEventListener() {} }; },
  setInterval: () => 0,
  clearInterval: () => {},
  setTimeout: (f) => { if (typeof f === 'function') f(); return 0; },
  clearTimeout: () => {},
  console,
  URLSearchParams,
  Date,
  Math,
  JSON,
  Number,
  String,
  Object,
  Array,
  Promise,
  isNaN,
  parseInt,
  parseFloat,
};
baglam.globalThis = baglam;
vm.createContext(baglam);

try {
  new vm.Script(appJS, { filename: 'app.js' }).runInContext(baglam);
} catch (e) {
  basarisiz('app.js yuklenemedi: ' + e.message);
  process.exit(1);
}

// ------------------------------------------------- 3) cizim fonksiyonlarini kosturt

// app.js'te bazi yardimcilar "const f = () => ..." bicimindeyken bazilari
// "function f()" bicimde. Ilk grup SCRIPT KAPSAMINDA kalir ve global nesneye
// (baglam) dusmez; ikisine de ayni sekilde erismek icin ifadeyi ayni realm
// icinde degerlendiriyoruz.
const al = (ad) => vm.runInContext(
  `typeof ${ad} === 'function' ? ${ad} : undefined`, baglam);

const ornekSatir = {
  ts: '2026-08-23T01:02:03Z',
  client_ip: '192.168.1.50',
  qname: 'github.com',
  qtype: 'A',
  rcode: 'NOERROR',
  answers: ['140.82.121.3'],
  country_code: 'DE',
  country_flag: '\u{1F1E9}\u{1F1EA}',
  decision: 'allow',
  latency_ms: 12.5,
};

const durumlar = [
  ['saglikli', { veritabani_hazir: true, saklama_saat: 168,
    kayit: { yazilan: 12480, dusen: 0, basarisiz: 0, kuyruklanan: 40 },
    kuyruk: { dosya: 4, bayt: 5400, budanan_dosya: 0, budanan_bayt: 0, ust_sinir: 209715200 } }],
  ['kayipli', { veritabani_hazir: true, saklama_saat: 168,
    kayit: { yazilan: 10, dusen: 5, basarisiz: 2, kuyruklanan: 0 },
    kuyruk: { dosya: 1, bayt: 100, budanan_dosya: 3, budanan_bayt: 999, ust_sinir: 209715200 } }],
  ['kuyruk okunamadi', { veritabani_hazir: true, saklama_saat: 0,
    kayit: { yazilan: 1, dusen: 0, basarisiz: 0, kuyruklanan: 0 },
    kuyruk: { hata: 'spool dizini okunamadi' } }],
  ['bos govde', {}],
];

function kosturt(ad, fn) {
  try {
    fn();
  } catch (e) {
    basarisiz(`${ad}: ${e.message}`);
  }
}

// Kolon sayisi index.html'den TURETILIYOR, sabit kodlanmiyor: ucuncu bir
// kopya, kolon eklendiginde sessizce eskiyen bir sayi demek olurdu.
// Canli akis ve Kayitlar tablolarinin ikisi de ayni satir ureticisini
// (satirHTML) kullaniyor, dolayisiyla kolon sayilari da esit olmali.
const basliklar = [...indexHTML.matchAll(/<thead>([\s\S]*?)<\/thead>/g)]
  .map((m) => (m[1].match(/<th/g) || []).length);
const satirTablolari = basliklar.filter((n) => n >= 8); // canli + kayitlar

kosturt('satirHTML kolon sayisi', () => {
  const html = al('satirHTML')(ornekSatir, true);
  const td = (html.match(/<td/g) || []).length;

  if (satirTablolari.length < 2) {
    basarisiz(`index.html'de satirHTML kullanan 2 tablo bulunamadi (bulunan: ${basliklar})`);
    return;
  }
  for (const th of satirTablolari) {
    if (th !== td) {
      basarisiz(`satirHTML ${td} <td> uretiyor ama bir tablo basligi ${th} kolon`);
    }
  }
  if (!html.includes('bayrak')) {
    basarisiz('satirHTML ulke hucresini uretmedi');
  }
});

kosturt('satirHTML (ulkesiz)', () => {
  al('satirHTML')({ ...ornekSatir, country_code: '', country_flag: '', answers: [] }, false);
});

for (const [ad, govde] of durumlar) {
  kosturt(`yukleSistem (${ad})`, () => {
    baglam.fetch = () => Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve(govde) });
    const p = al('yukleSistem')();
    if (p && typeof p.catch === 'function') p.catch((e) => basarisiz(`yukleSistem (${ad}): ${e.message}`));
  });
}

kosturt('bayt/sayi', () => {
  for (const n of [0, 1, 1023, 1024, 5400, 209715200, undefined, null]) {
    al('bayt')(n);
    al('sayi')(n);
  }
});

kosturt('ulkeAciklamasi', () => al('ulkeAciklamasi')('DE'));
kosturt('chizZaman', () => al('chizZaman')([{ bucket: '2026-08-23T01:00:00', count: 5 }]));
kosturt('chizTopDomains', () => al('chizTopDomains')([{ domain: 'github.com', count: 5 }]));
kosturt('cihazEtiketi', () => al('cihazEtiketi')({ client_ip: '10.0.0.1', client_name: 'Telefon' }));

kosturt('kategoriHucresi', () => {
  al('kategoriHucresi')({ category: 'sosyal_medya', service: 'instagram' });
  al('kategoriHucresi')({ category: 'haber', service: '' });
  al('kategoriHucresi')({});
});

kosturt('katPolitikaSecici', () => {
  al('katPolitikaSecici')('kategori', 'sosyal_medya');
  al('katPolitikaSecici')('servis', 'instagram');
});

for (const [ad, veri] of [
  ['dolu', {
    toplam: 250, katalog_hazir: true,
    kategoriler: { sosyal_medya: 30, video_yayin: 20 },
    kaynaklar: { gomulu: 200, katalog: 50 },
    servisler: [{ id: 'instagram', ad: 'Instagram', kategori: 'sosyal_medya', kaynak: 'gomulu' }],
    girdiler: [{ domain: 'instagram.com', kategori: 'sosyal_medya', servis_id: 'instagram', kaynak: 'gomulu' }],
  }],
  ['bos', { toplam: 0, katalog_hazir: false, kategoriler: {}, kaynaklar: {}, servisler: [], girdiler: [] }],
  ['eksik alanlar', {}],
]) {
  kosturt(`yukleKategoriler (${ad})`, () => {
    baglam.fetch = () => Promise.resolve({
      ok: true, status: 200,
      json: () => Promise.resolve(ad === 'kural' ? [] : veri),
    });
    const p = al('yukleKategoriler')();
    if (p && typeof p.catch === 'function') {
      p.catch((e) => basarisiz(`yukleKategoriler (${ad}): ${e.message}`));
    }
  });
}

kosturt('politikaHucresi', () => {
  al('politikaHucresi')('instagram.com');
  al('politikaHucresi')('');
});

for (const [ad, kurallar] of [
  ['dolu', [{ id: 1, hedef: 'instagram.com', hedef_tipi: 'domain', aksiyon: 'block',
              olusturan: 'berkay', olusturuldu: '2026-08-23T01:00:00Z' },
            { id: 2, hedef: 'x.com', hedef_tipi: 'domain', aksiyon: 'watch',
              olusturan: '', olusturuldu: '2026-08-23T01:00:00Z' }]],
  ['bos', []],
]) {
  kosturt(`yukleKurallar (${ad})`, () => {
    baglam.fetch = () => Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve(kurallar) });
    const p = al('yukleKurallar')();
    if (p && typeof p.catch === 'function') p.catch((e) => basarisiz(`yukleKurallar (${ad}): ${e.message}`));
  });
}

// Mikro gorevlerin (yukleSistem promise'leri) bitmesini bekle.
setImmediate(() => {
  if (hataSayisi > 0) {
    console.error(`\npanel duman testi BASARISIZ: ${hataSayisi} sorun`);
    process.exit(1);
  }
  console.log('panel duman testi gecti: ' + kullanilanIdler.size +
    ' id dogrulandi, cizim fonksiyonlari hatasiz calisti');
});

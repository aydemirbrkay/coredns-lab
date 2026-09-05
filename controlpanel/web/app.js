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
  seyahat: 'Seyahat / Konaklama',
  uretkenlik: 'Üretkenlik / Bulut',
  sifreli_dns: 'Şifreli DNS',
  ai_araclari: 'Yapay zeka araçları',
  kumar_bahis: 'Kumar / Bahis',
  cihaz_telemetri: 'Cihaz telemetrisi',
  kamu_hizmetleri: 'Kamu hizmetleri',
};

const katAd = (k) => KATEGORI_ADLARI[k] || k;

// KAYNAK_ETIKETLERI: kategori_domain.kaynak sutunundaki ham degeri
// (katalog_adguard, katalog_v2fly...) kullaniciya gosterilecek kisa
// etikete cevirir -- ham "katalog_adguard" string'i asla panelde
// gorunmez. 'katalog' (onekli olmayan, eski/gecis donemi deger) da
// dahil -- bkz. storage/kategori.go "goc stratejisi" yorumu.
const KAYNAK_ETIKETLERI = {
  gomulu: 'Sistem',
  elle: 'Elle',
  katalog: 'Katalog',
  katalog_adguard: 'AdGuard',
  katalog_v2fly: 'v2fly',
  katalog_hagezi: 'HaGeZi',
  katalog_metarules: 'MetaRules',
};
const kaynakEtiket = (k) => KAYNAK_ETIKETLERI[k] || k;

// DNS_KURALLARI_KATEGORI, "Kategori ve servisler" tablosuna eklenen
// SANAL (gercek bir kategori DEGIL) satirin anahtari -- "DNS sorgu
// kurallari" ekranindan eklenen, kategoriye BAGLI OLMAYAN tekil domain
// kurallarini (hedef_tipi=domain) buradan da gorunur/erisilir kilmak
// icin (bkz. yukleKategoriler, dnsKurallariGoruntuleAc).
const DNS_KURALLARI_KATEGORI = '__dns_kurallari__';

let servisDizini = new Map();   // servis id -> {ad, kategori}
let katKuralDizini = new Map(); // "kategori:sosyal_medya" -> aksiyon
let kategoriKanonikListesi = []; // [{id, ad}] -- yukleKategoriler dolduruyor

// kategoriNormallestir, iki kategori adinin/ID'sinin AYNI seyi ifade
// edip etmedigini karsilastirmak icin kullanilan normal form: kucuk
// harf + bosluk/tire/alt cizgi farklari yok sayilir ("E-ticaret",
// "e ticaret", "e_ticaret" hepsi ayni normal forma indirgenir).
function kategoriNormallestir(s) {
  return (s || '').toLowerCase().trim().replace(/[\s_-]+/g, '');
}

// kategoriIdCoz, girilen (okunabilir ya da ham) bir metni VAR OLAN bir
// kategori ID'sine cozer -- eslesme varsa kanonik ID'yi doner, yoksa
// yazilan metni (trim'lenmis) OLDUGU GIBI doner: bu, kullanicinin
// GENUINE olarak yeni bir kategori yazdigi anlamina gelir.
function kategoriIdCoz(girilenMetin) {
  const girilen = (girilenMetin || '').trim();
  if (!girilen) return '';
  const normal = kategoriNormallestir(girilen);
  const eslesen = kategoriKanonikListesi.find((k) =>
    kategoriNormallestir(k.id) === normal || kategoriNormallestir(k.ad) === normal);
  return eslesen ? eslesen.id : girilen;
}

// Satirdaki kategori hucresi. Sutunun basligi "Kategori" oldugu icin
// hucrede HER ZAMAN kategori adi yazar ("Sosyal medya"). Eskiden platform
// adi ("Facebook") yaziliyordu -- daha ozgul bir bilgi ama basligin
// soyledigi sey DEGIL; platform artik ipucunda gosteriliyor.
function kategoriHucresi(r) {
  if (!r.category) return '';
  const kayit = servisDizini.get(r.service);
  const servis = r.service ? (kayit ? kayit.ad : r.service) : '';
  const metin = katAd(r.category);
  const ipucu = servis
    ? `${metin} kategorisi — ${servis} platformu`
    : `${metin} kategorisi`;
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

// KATEGORI_YENI_DEGER, "kategoriHucresiSelect"teki acilir listede
// "+ Yeni kategori..." secenegini temsil eden ozel deger -- gercek bir
// kategori adiyla CAKISMAYACAK sekilde secildi.
const KATEGORI_YENI_DEGER = '__yeni_kategori__';

// kategoriHucresiSelect, kategori hucresini DUZENLENEBILIR bir acilir
// liste (select) olarak uretir. YALNIZCA iki yerde kullanilir --
// kullanicinin KENDI olusturdugu (tamamen "elle" kaynakli, built-in
// platformu olmayan) kategorilerin Goruntule listesinde ve "DNS
// Kurallari" sanal kategorisinde (bkz. kategoriGoruntuleAc,
// dnsKurallariGoruntuleAc). Genel Siniflandirma tablosu (katGirdiSatiri,
// built-in/katalog kaynakli satirlari da icerir) BILEREK duzenlenebilir
// YAPILMADI -- kullanicinin net istegi bu ikisiyle sinirli.
//
// NEDEN SELECT, INPUT/DATALIST DEGIL: kullanicinin acikca istedigi sey
// -- "var olan kategoriler ile eslesmemesi" sorunu, serbest metin +
// datalist ile (tarayicilar buyuk/kucuk harf ve bosluk/tire/alt-cizgi
// farkini guvenilir sekilde yok saymadigi icin) tekrar tekrar cikiyordu.
// Select SADECE kanonik bir ID secilebilmesini GARANTI eder -- yeni bir
// kategori icin ayri, acik bir "+ Yeni kategori..." secenegi var.
//
// Degistirmek /api/kategoriler'e YENI bir "elle" yazim demek, ve "elle"
// zaten en yuksek oncelikli kaynak (bkz. storage/kategori.go paket
// yorumu) -- yani bu, var olan "duzeltme" mekanizmasinin ta kendisi.
function kategoriHucresiSelect(domain, mevcutKategori) {
  const varMi = kategoriKanonikListesi.some((k) => k.id === mevcutKategori);
  const secenekler = kategoriKanonikListesi.map((k) =>
    `<option value="${esc(k.id)}"${k.id === mevcutKategori ? ' selected' : ''}>${esc(k.ad)}</option>`
  ).join('');
  // Mevcut deger kanonik listede yoksa (orn. kullanicinin daha once elle
  // yazdigi baska bir ozel kategori) onu da AYRICA bir secenek olarak
  // ekliyoruz -- aksi halde select sessizce baska bir kategoriye
  // "gecmis" gibi gorunurdu.
  const ozelSecenek = mevcutKategori && !varMi
    ? `<option value="${esc(mevcutKategori)}" selected>${esc(mevcutKategori)}</option>` : '';
  const bosSecenek = mevcutKategori ? '' : '<option value="" selected disabled>sınıflandırılmamış</option>';
  return `<select class="kategori-duzenle-secim" data-domain="${esc(domain)}"
            aria-label="${esc(domain)} için kategori">
      ${bosSecenek}${ozelSecenek}${secenekler}
      <option value="${KATEGORI_YENI_DEGER}">+ Yeni kategori…</option>
    </select>`;
}

// katGirdiSatiri, tek bir siniflandirma satirinin HTML'ini uretir --
// hem ilk sayfada hem sonsuz kaydirmayla eklenen sayfalarda kullanilir.
// (Kategori hucresi BILEREK salt-okunur -- bkz. kategoriHucresiSelect yorumu.)
function katGirdiSatiri(g) {
  const kayit = servisDizini.get(g.servis_id);
  const platform = kayit ? kayit.ad : (g.servis_id || '–');
  const sinif = g.kaynak === 'elle' ? 'allow' : 'pasif';
  return `<tr>
    <td class="qname">${esc(g.domain)}</td>
    <td>${esc(katAd(g.kategori))}</td>
    <td>${esc(platform)}</td>
    <td><span class="etiket ${sinif}">${esc(kaynakEtiket(g.kaynak))}</span></td>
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

  // "DNS Kurallari" sanal satiri: gercek bir kategori degil, "DNS sorgu
  // kurallari" ekranindan eklenmis (hedef_tipi=domain) kurallarin sayisini
  // gosterir -- bu kurallar bugune kadar bu tabloda HIC gorunmuyordu,
  // kategoriyle iliskileri (varsa) yalniz kategori-secim ekraninda
  // dolayli anlasilabiliyordu. kuralDizini yukaridaki kuralDizininiTazele
  // cagrisiyla zaten dolu.
  const dnsKuralSayisi = kuralDizini.size;
  const dnsKuralSatiri = `<tr>
        <td>DNS Kuralları</td>
        <td class="num">${sayi(dnsKuralSayisi)}</td>
        <td></td>
        <td>
          <button type="button" class="ghost kat-goruntule" data-kategori="${DNS_KURALLARI_KATEGORI}">Görüntüle</button>
          <button type="button" class="ghost kat-yeni" data-kategori="${DNS_KURALLARI_KATEGORI}">New</button>
        </td>
      </tr>`;

  $('kat-dagilim').innerHTML = dnsKuralSatiri + (kategoriler.length
    ? kategoriler.map((k) => `<tr>
        <td>${esc(katAd(k))}</td>
        <td class="num">${sayi(sayimlar[k])}</td>
        <td>${katPolitikaSecici('kategori', k)}</td>
        <td>
          <button type="button" class="ghost kat-goruntule" data-kategori="${esc(k)}">Görüntüle</button>
          <button type="button" class="ghost kat-yeni" data-kategori="${esc(k)}">New</button>
          <button type="button" class="ghost kat-sil-kategori" data-kategori="${esc(k)}">Sil</button>
        </td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="4">Sınıflandırma yok.</td></tr>');

  const secenekler = kategoriler
    .map((k) => `<option value="${esc(k)}">${esc(katAd(k))}</option>`).join('');
  if ($('kat-secim').innerHTML !== secenekler) {
    $('kat-secim').innerHTML = secenekler;
    if (secili && kategoriler.indexOf(secili) >= 0) $('kat-secim').value = secili;
  }

  // VAR OLAN kategorilerin kanonik listesi -- kategori otomatik-tamamlama
  // (kategoriOnerileriGoster) VE ID cozumleme (kategoriIdCoz) bunu okur.
  // {id, ad} ikilisi: id kanonik anahtar (orn. "sosyal_medya"), ad
  // okunabilir gorunum ("Sosyal medya"). "Kategori dagilimi" tablosunda
  // GORUNEN kategorilerle BIREBIR ayni kume -- yeni sanal bir liste degil.
  kategoriKanonikListesi = kategoriler.map((k) => ({ id: k, ad: katAd(k) }));
  const aktif = $('kat-secim').value;
  const servisler = (veri.servisler || []).filter((s) => !aktif || s.kategori === aktif);
  $('kat-servisler').innerHTML = servisler.length
    ? servisler.map((s) => `<tr>
        <td>${esc(s.ad)}</td>
        <td>${katPolitikaSecici('servis', s.id)}</td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="2">Bu kategoride platform yok.</td></tr>';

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

// Kategori goruntule diyalogu. Iki farkli davranisi var:
//
//  - BUILT-IN kategori (en az bir servisDizini platformu varsa, yani
//    gomulu/katalog kaynakli en az bir servis bu kategoriye kayitli):
//    SALT OKUNUR platform listesi -- eskisi gibi.
//  - KULLANICININ KENDI OLUSTURDUGU kategori (hic built-in platformu
//    yoksa -- servisDizini'nde hic karsiligi yok): bu durumda "platform"
//    diye bir sey GOSTERILECEK bir sey degil (servisDizini bos donerdi,
//    kullaniciya yanlislikla "bu kategoride hicbir sey yok" derdi, oysa
//    kategori_domain'de gercek girdiler olabilir) -- DUZENLENEBILIR
//    domain listesi gosteriyoruz, boylece silmeden once (ya da yalnizca
//    yanlis siniflandirmayi duzeltmek icin) domain'leri baska bir
//    kategoriye TASIYABILIR (bkz. kategoriHucresiSelect, KategoriElleSil).
async function kategoriGoruntuleAc(kategori) {
  $('kategori-goruntule-baslik').textContent = katAd(kategori);
  const platformlar = [...servisDizini.values()].filter((s) => s.kategori === kategori);

  if (platformlar.length) {
    $('kategori-goruntule-platformlar').innerHTML =
      platformlar.map((s) => `<tr><td>${esc(s.ad)}</td><td>${esc(katAd(s.kategori))}</td></tr>`).join('');
    $('kategori-goruntule-kutu').showModal();
    return;
  }

  $('kategori-goruntule-platformlar').innerHTML = '<tr class="bos"><td colspan="2">Yükleniyor…</td></tr>';
  $('kategori-goruntule-kutu').showModal();
  let veri;
  try {
    veri = await getir(`/api/kategoriler?kategori=${encodeURIComponent(kategori)}&limit=500`);
  } catch (err) {
    $('kategori-goruntule-platformlar').innerHTML =
      `<tr class="bos"><td colspan="2">${esc(err.message)}</td></tr>`;
    return;
  }
  const girdiler = veri.girdiler || [];
  $('kategori-goruntule-platformlar').innerHTML = girdiler.length
    ? girdiler.map((g) => `<tr><td class="qname">${esc(g.domain)}</td><td>${kategoriHucresiSelect(g.domain, g.kategori)}</td></tr>`).join('')
    : '<tr class="bos"><td colspan="2">Bu kategoride alan adı yok.</td></tr>';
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

// "DNS Kurallari" sanal kategorisi icin goruntule diyalogu: kategoriye
// bagli OLMAYAN (hedef_tipi=domain) tum kurallari listeler, her biri icin
// bilinen bir servis/kategoriyle mi eslesiyor yoksa henuz siniflandirilmamis
// mi oldugunu (varsa dusuk guvenli bir oneriyle) gosterir -- ayni oneri
// mekanizmasi (storage.KategoriOner) kural formundaki canli oneriyi de
// besliyor (bkz. kKategoriOneriGuncelle).
async function dnsKurallariGoruntuleAc() {
  $('kategori-goruntule-baslik').textContent = 'DNS Kuralları';
  const domainler = [...kuralDizini.keys()];
  if (!domainler.length) {
    $('kategori-goruntule-platformlar').innerHTML =
      '<tr class="bos"><td colspan="2">Henüz DNS sorgu kuralı yok.</td></tr>';
    $('kategori-goruntule-kutu').showModal();
    return;
  }

  $('kategori-goruntule-platformlar').innerHTML = '<tr class="bos"><td colspan="2">Yükleniyor…</td></tr>';
  $('kategori-goruntule-kutu').showModal();

  const oneriler = await Promise.all(domainler.map((d) =>
    getir(`/api/kategori-oneri?domain=${encodeURIComponent(d)}`).catch(() => ({ ok: false }))
  ));

  // Kategori hucresi burada BILEREK duzenlenebilir (kategoriHucresiSelect) --
  // kullanicinin acikca istedigi iki yerden biri: oneri yanlissa (ya da
  // "sinifiandirilmamis" ise) kullanici burada dogrudan duzeltip
  // kaydedebilir, ayri bir ekrana gitmesi gerekmez.
  $('kategori-goruntule-platformlar').innerHTML = domainler.map((d, i) => {
    const o = oneriler[i] || {};
    const ipucu = o.ok && o.guven === 'marka'
      ? '<span class="etiket allow">bilinen servis</span>'
      : o.ok && o.guven === 'anahtar_kelime'
        ? '<span class="etiket pasif">öneri, düşük güven</span>'
        : '<span class="etiket pasif">sınıflandırılmamış</span>';
    return `<tr><td class="qname">${esc(d)}</td>
      <td>${kategoriHucresiSelect(d, o.ok ? o.kategori : '')} ${ipucu}</td></tr>`;
  }).join('');
}

// "DNS Kurallari" satirindaki "New": ayri bir diyalog acmaz -- kural
// eklemenin zaten kendi ekrani var (DNS sorgu kurallari), oraya yonlendirir.
function dnsKurallariYeniGit() {
  document.querySelector('.tab[data-tab="dns-kurallari"]').click();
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
        <td class="surukle-tutamac" title="Sürükleyerek önceliği değiştir — üstteki kural önce uygulanır">⠿</td>
        <td class="qname">${kuralHedefHucresi(k)}</td>
        <td>${esc(eslemeMetni[k.esleme] || k.esleme)}</td>
        <td><span class="etiket ${sinif[k.aksiyon] || 'pasif'}">${esc(etiket[k.aksiyon] || k.aksiyon)}</span></td>
        <td>${esc(k.olusturan || '–')}</td>
        <td>${esc(saat(k.olusturuldu, true))}</td>
        <td><button class="ghost kural-sil" data-id="${esc(k.id)}">Sil</button></td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="7">Kural yok — hiçbir şey engellenmiyor.</td></tr>';

  // Tablo SIFIRDAN cizildigi icin duzenlenen satirin isareti de gitti;
  // duzenleme suruyorsa geri koy.
  if (kuralDuzenlenenId !== null) {
    document.querySelectorAll('#kural-listesi tr.kural-satir').forEach((tr) => {
      tr.classList.toggle('duzenlenen', tr.dataset.id === String(kuralDuzenlenenId));
    });
  }

  // Oneri kaynagi: yalnizca ALAN ADI kurallari. Kategori/servis
  // kimlikleri ("sosyal_medya") bu kutuya yazilacak seyler degil.
  kHedefOnerileri = kurallar
    .filter((k) => (k.hedef_tipi || 'domain') === 'domain')
    .map((k) => k.hedef);
}

// Kural satirindaki hedef hucresi. Yalnizca ALAN ADI kurallari tiklanip
// duzenlenebiliyor: bu form bir alan adi formu (esleme secenekleri de
// oyle). Kategori/servis kurallari "Kategori ve servisler" sekmesindeki
// kendi acilir menusunden yonetiliyor -- buradan duzenlenebilseydi
// hedef_tipi sessizce "domain"e donusurdu.
function kuralHedefHucresi(k) {
  if ((k.hedef_tipi || 'domain') !== 'domain') return esc(k.hedef);
  return `<button type="button" class="linkgibi kural-duzenle"
      data-id="${esc(k.id)}" title="Düzenlemek için tıkla">${esc(k.hedef)}</button>`;
}

// ------------------------------------------------------- DNS adi onerileri

// Oneriler ancak bu kadar karakter yazildiktan SONRA aciliyor. Eskiden
// burada bir <datalist> vardi: kutuya tiklamak ya da ok tusuna basmak
// kullanicinin daha once yazdigi TUM hedefleri birden dokuyordu. Istenen
// davranis, yazilan metne uyanlarin belirmesi.
const KHEDEF_ONERI_ESIGI = 2;
const KHEDEF_ONERI_AZAMI = 8; // liste kutuyu asip sayfayi kaplamasin

let kHedefOnerileri = [];  // yukleKurallar dolduruyor
let kHedefSeciliSira = -1; // klavyeyle gezilen satir (-1 = secim yok)

function kHedefOnerileriKapat() {
  const kutu = $('k-hedef-oneriler');
  kutu.hidden = true;
  kutu.innerHTML = '';
  kHedefSeciliSira = -1;
  $('k-hedef').setAttribute('aria-expanded', 'false');
}

// Esleme "icinde geciyor mu", bastan degil: "gram" yazan biri
// "instagram.com"u da gormeli. Yazilanla BIREBIR ayni olan hedef
// listelenmiyor -- kullaniciya kendi yazdigini oneriyor olurduk.
function kHedefOnerileriGoster() {
  const yazilan = $('k-hedef').value.trim().toLowerCase();
  if (yazilan.length < KHEDEF_ONERI_ESIGI) { kHedefOnerileriKapat(); return; }

  const uyanlar = kHedefOnerileri
    .filter((h) => h.includes(yazilan) && h !== yazilan)
    .slice(0, KHEDEF_ONERI_AZAMI);
  if (!uyanlar.length) { kHedefOnerileriKapat(); return; }

  const kutu = $('k-hedef-oneriler');
  kutu.innerHTML = uyanlar.map((h, i) =>
    `<li role="option" id="k-hedef-oneri-${i}" class="oneri-satir"
         data-hedef="${esc(h)}" aria-selected="false">${esc(h)}</li>`).join('');
  kutu.hidden = false;
  kHedefSeciliSira = -1;
  $('k-hedef').setAttribute('aria-expanded', 'true');
}

// Klavye gezinmesi. Liste DONGUSEL degil: son satirin altinda kalinca
// listeden CIKIP kullanicinin yazdigi metne donuluyor (-1), boylece
// yanlislikla bir oneriye kilitlenip kendi yazdigini kaybetmiyor.
function kHedefSecimiTasi(adim) {
  const satirlar = [...$('k-hedef-oneriler').querySelectorAll('.oneri-satir')];
  if (!satirlar.length) return;
  satirlar.forEach((el) => { el.classList.remove('secili'); el.setAttribute('aria-selected', 'false'); });

  kHedefSeciliSira += adim;
  if (kHedefSeciliSira < -1) kHedefSeciliSira = satirlar.length - 1;
  if (kHedefSeciliSira >= satirlar.length) kHedefSeciliSira = -1;

  const secili = satirlar[kHedefSeciliSira];
  if (!secili) {
    $('k-hedef').removeAttribute('aria-activedescendant');
    return;
  }
  secili.classList.add('secili');
  secili.setAttribute('aria-selected', 'true');
  secili.scrollIntoView({ block: 'nearest' });
  $('k-hedef').setAttribute('aria-activedescendant', secili.id);
}

function kHedefOneriyiSec(hedef) {
  $('k-hedef').value = hedef;
  kHedefOnerileriKapat();
  onizlemeGuncelle().catch((e) => hata(e.message));
}

// -------------------------------------------------------- kural duzenleme

// null = ekleme modu, sayi = o id'li kural duzenleniyor.
let kuralDuzenlenenId = null;

// Var olan bir kurali forma tasir. Kullanici bir engeli "yonlendir"e
// cevirmek ya da eslemesini degistirmek icin kurali silip yeniden
// yazmak zorunda kalmasin diye: silme+ekleme, kuralin sirasini ve
// gecmisini de kaybettiriyordu.
function kuralDuzenlemeyeAl(kural) {
  kuralDuzenlenenId = kural.id;
  $('k-hedef').value = kural.hedef;
  $('k-esleme').value = kural.esleme || 'alt_alan_adlari';
  $('k-aksiyon').value = kural.aksiyon;
  $('kural-kaydet').textContent = 'Kuralı güncelle';
  $('kural-vazgec').hidden = false;
  $('kural-form').classList.add('duzenleniyor');

  document.querySelectorAll('#kural-listesi tr.kural-satir').forEach((tr) => {
    tr.classList.toggle('duzenlenen', tr.dataset.id === String(kural.id));
  });

  kHedefOnerileriKapat();
  kHedefPlaceholderGuncelle();
  // Kural (storage.Kural) kategori TASIMAZ (bkz. Kategori alani yorumu,
  // controlpanel/web/index.html) -- duzenlemede geri yuklenecek bir
  // kategori degeri yok, alan bos baslar.
  $('k-kategori').value = '';
  $('k-kategori-ipucu').textContent = '';
  kKategoriSonOtoDeger = '';
  kategoriOnerileriKapat();
  onizlemeGuncelle().catch((e) => hata(e.message));
  $('k-hedef').focus();
}

function kuralDuzenlemeyiBitir() {
  kuralDuzenlenenId = null;
  $('kural-form').reset();
  $('kural-kaydet').textContent = 'Kural ekle';
  $('kural-vazgec').hidden = true;
  $('kural-form').classList.remove('duzenleniyor');
  $('k-onizleme').hidden = true;
  kHedefOnerileriKapat();
  kHedefPlaceholderGuncelle();
  $('k-kategori-ipucu').textContent = '';
  kKategoriSonOtoDeger = '';
  kategoriOnerileriKapat();
  document.querySelectorAll('#kural-listesi tr.duzenlenen')
    .forEach((tr) => tr.classList.remove('duzenlenen'));
}

// oncelikleriKaydet, verilen kurallarin YENI oncelik degerlerini yazar --
// kuralSirasiniKaydet (surukle-birak) VE kurallariAlfabetikSirala ("A-Z
// sırala" düğmesi) ORTAK kullanir. Tam listeyi yeniden POST etmek yerine
// yalnizca ONCELIGI DEGISEN kurallari gonderiyoruz.
async function oncelikleriKaydet(guncellenecek) {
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

// Surukle-birak sonrasi yeni gorsel sirayi politika_kurallari.oncelik'e
// yazar -- surukleme genelde tabloyu ikiye bolup az sayida satirin
// sirasini degistirir.
async function kuralSirasiniKaydet() {
  const satirlar = [...document.querySelectorAll('#kural-listesi tr.kural-satir')];
  const guncellenecek = [];
  satirlar.forEach((tr, i) => {
    const k = kuralListesiOnbellek.find((x) => String(x.id) === tr.dataset.id);
    if (k && k.oncelik !== i) guncellenecek.push({ ...k, oncelik: i });
  });
  await oncelikleriKaydet(guncellenecek);
}

// "A-Z sırala" düğmesi: TEK SEFERLIK bir eylem (dosya yöneticisindeki
// sütun başlığı sıralaması gibi) -- listeyi o an alfabetik diziyor ve
// bu sırayı oncelik'e yaziyor, ama SONRASINDA kullanıcı yine ELLE
// sürükleyip düzeni bozabilir (bu BEKLENEN davranış). Yalnızca düğmeye
// TEKRAR basılırsa liste yeniden A-Z'ye döner.
async function kurallariAlfabetikSirala() {
  const siraliListe = [...kuralListesiOnbellek].sort((a, b) => a.hedef.localeCompare(b.hedef, 'tr'));
  const guncellenecek = [];
  siraliListe.forEach((k, i) => {
    if (k.oncelik !== i) guncellenecek.push({ ...k, oncelik: i });
  });
  await oncelikleriKaydet(guncellenecek);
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
    if (atamaHedef) await atamaKategorileriCiz(true);
  }
}

// tumKategorileriGetir, PANELDEKI HER EKRANIN kategori listesi icin
// kullanmasi gereken TEK kaynak. "Bir ekran gunceli yansitiyor, digeri
// unutulmus" sinifi hatanin YAPISAL olarak tekrarlanmamasi icin var --
// yeni bir ekran/diyalog kategori listesi gosterecekse Object.keys
// (KATEGORI_ADLARI) ya da kategoriKanonikListesi'ne DOGRUDAN DOKUNMAK
// YERINE bu fonksiyonu cagirmali. (Bu ikisine dogrudan erisen HICBIR
// yer kalmamali -- kalirsa, o ekran yeni bir kategori/platform
// eklendiginde YINE gormez.)
//
// IKI kaynagin BIRLESIMI:
//   - KATEGORI_ADLARI: SABIT, bilinen kategoriler -- veritabani henuz
//     hic sorulmamissa (asagidaki kendi-kendini-dolduran adim
//     calismadan/basarisiz olursa) ekran TAMAMEN bos kalmasin diye.
//   - kategoriKanonikListesi: CANLI veritabanindaki TUM kategoriler --
//     kullanicinin panelden yazdigi (KATEGORI_ADLARI'nda OLMAYAN) ozel
//     bir kategori de (ya da gomulu listeye eklenen yeni bir kategori/
//     platform) burada GORUNSUN diye.
//
// KENDI KENDINI DOLDURUR: kategoriKanonikListesi bos olabilir (kullanici
// henuz "Kategori ve servisler" sekmesini hic acmadiysa, o listeyi
// normalde yukleKategoriler dolduruyor) -- boyle bir durumda cagiran
// tarafin "once yukleKategoriler'i cagirmayi unutma" gibi bir
// sorumlulugu OLMASIN diye burada KENDISI bir kere /api/kategoriler
// cekip dolduruyor. Boylece hangi sekme once acilirsa acilsin sonuc
// AYNI.
async function tumKategorileriGetir() {
  if (!kategoriKanonikListesi.length) {
    try {
      const veri = await getir('/api/kategoriler');
      kategoriKanonikListesi = Object.keys(veri.kategoriler || {}).map((k) => ({ id: k, ad: katAd(k) }));
    } catch (_) {
      // sessizce yut: asagidaki birlesim yine de KATEGORI_ADLARI'nin
      // sabit kumesini doner, ekran TAMAMEN bos kalmaz -- yalnizca
      // henuz DB'de olmayan/ozel kategoriler bu turda eksik kalabilir.
    }
  }
  const kumeleme = new Map(Object.keys(KATEGORI_ADLARI).map((k) => [k, katAd(k)]));
  for (const k of kategoriKanonikListesi) kumeleme.set(k.id, k.ad);
  return [...kumeleme.entries()]
    .map(([id, ad]) => ({ id, ad }))
    .sort((a, b) => a.ad.localeCompare(b.ad, 'tr'));
}

// preskatSecenekleriDoldur, preset olusturma diyalogunun "Taban kategori"
// secenek listesini doldurur -- bkz. tumKategorileriGetir.
async function preskatSecenekleriDoldur() {
  const kategoriler = await tumKategorileriGetir();
  $('preset-kategori').innerHTML = kategoriler
    .map(({ id, ad }) => `<option value="${esc(id)}">${esc(ad)}</option>`).join('');
}

// ------------------------------------------------------------------ zaman planlari

let zamanPlaniDizini = [];

// zamanPlaniDizininiGarantiEt: atamaKategorileriCiz/presetPlatformlariCiz
// zamanPlaniSecenekleri'ni cagirmadan ONCE zamanPlaniDizini'nin dolu
// olmasi gerekiyor -- presetDizini'nin "if (!presetDizini.length) ..."
// kendi-kendini-dolduran deseniyle AYNI ilke.
async function zamanPlaniDizininiGarantiEt() {
  if (!zamanPlaniDizini.length) zamanPlaniDizini = await getir('/api/zaman-planlari');
}

async function zamanPlanlariniYukle() {
  zamanPlaniDizini = await getir('/api/zaman-planlari');
  $('zp-liste').innerHTML = zamanPlaniDizini.length
    ? zamanPlaniDizini.map(zamanPlaniSatiri).join('')
    : '<tr class="bos"><td colspan="4">Henüz zaman planı yok.</td></tr>';
}

function zamanPlaniIcerikOzeti(p) {
  if (p.tur === 'tekil') {
    return (p.araliklar || [])
      .map((a) => `${a.gunler.join(',')} ${a.baslangic}-${a.bitis}`)
      .join(' · ');
  }
  const isimler = (p.uyeler || [])
    .map((id) => zamanPlaniDizini.find((x) => x.id === id)?.isim || `#${id}`);
  return isimler.join(' + ');
}

function zamanPlaniSatiri(p) {
  return `<tr>
    <td>${esc(p.isim)}</td>
    <td>${p.tur === 'tekil' ? 'Tekil' : 'Birleşik'}</td>
    <td>${esc(zamanPlaniIcerikOzeti(p))}</td>
    <td><button type="button" class="ghost zp-sil" data-id="${esc(p.id)}">Sil</button></td>
  </tr>`;
}

// zamanPlaniSecenekleri: Filtre atama satirlari VE preset servis
// girdileri icin ORTAK <option> listesi -- bos = "her zaman aktif".
function zamanPlaniSecenekleri(secili) {
  const seciliStr = secili == null ? '' : String(secili);
  const bos = `<option value=""${seciliStr === '' ? ' selected' : ''}>her zaman aktif</option>`;
  const digerleri = zamanPlaniDizini.map((p) =>
    `<option value="${esc(p.id)}"${String(p.id) === seciliStr ? ' selected' : ''}>${esc(p.isim)}</option>`
  ).join('');
  return bos + digerleri;
}

async function presetPlatformlariCiz() {
  const kategori = $('preset-kategori').value;
  const veri = await getir(`/api/kategoriler?kategori=${encodeURIComponent(kategori)}`);
  const servisler = (veri.servisler || []).filter((s) => s.kategori === kategori);
  await zamanPlaniDizininiGarantiEt();

  $('preset-platformlar').innerHTML = servisler.length
    ? servisler.map((s) => `<tr>
        <td>${esc(s.ad)}</td>
        <td>${presetAksiyonSecici(s.id)}</td>
        <td>📆 ${presetZamanPlaniSecici(s.id)}</td>
      </tr>`).join('')
    : '<tr class="bos"><td colspan="3">Bu kategoride platform yok.</td></tr>';
}

// presetTelemetriUyarisiGuncelle: taban kategori cihaz_telemetri iken VE
// en az bir platform icin engelle/yönlendir seçilmişse uyarı gösterir --
// bu kategorideki listeler (HaGeZi native.*) hem saf telemetri hem
// bildirim/senkronizasyon gibi kritik uçları içerebilir (bkz. plan
// madde 9), varsayılan davranış (izleniyor) hâlâ hiçbir şeyi engellemez,
// yalnızca kullanıcı elle engelle/yönlendir seçerse gösterilir.
function presetTelemetriUyarisiGuncelle() {
  const kategori = $('preset-kategori').value;
  const engelliVar = [...presetPlatformSecim.values()].some((a) => a === 'block' || a === 'deny');
  $('preset-telemetri-uyari').hidden = !(kategori === 'cihaz_telemetri' && engelliVar);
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

let presetZamanSecim = new Map(); // servis_id -> zaman_plani_id (string)

function presetZamanPlaniSecici(servisId) {
  const mevcut = presetZamanSecim.get(servisId) || '';
  return `<select class="preset-zaman-plani" data-servis="${esc(servisId)}">${zamanPlaniSecenekleri(mevcut)}</select>`;
}

// ------------------------------------------------------------------ kesif

// En son cekilen oneri listesi: toplu onaylama, secili id'lerin
// paylasimli_cdn bayragini kontrol etmek icin buna bakar (tek tek onaylama
// gibi ayni uyariyi gostermesi icin -- bkz. kesif-toplu-onayla olay
// dinleyicisi asagida).
let kesifOnerileriDizini = [];

// Tarama sonucunu bolumun basligina yazar. Kalici bir kutu eklemiyoruz:
// mesaj zaten orada duran sayac rozetinin yerini aliyor ve bir sonraki
// cizimde kendiliginden sayaca donuyor.
function kesifDurumYaz(mesaj) {
  const el = $('kesif-toplam');
  if (el) el.textContent = mesaj;
}

async function kesifOnerileriCiz() {
  const oneriler = await getir('/api/kesif/oneriler');
  kesifOnerileriDizini = oneriler;
  $('kesif-toplam').textContent = oneriler.length ? `${oneriler.length} bekliyor` : '';

  // Liste sifirdan ciziliyor, yani tum secim kutulari temizleniyor --
  // "Toplu onayla" da pasife DONMELI. Donmezse bayat etkin kaliyordu:
  // kullanici basiyor, secili id kalmadigi icin islev sessizce geri
  // donuyor ve dugme bozuk sanilıyordu.
  $('kesif-toplu-onayla').disabled = true;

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
  $('atama-hedef-ozeti').textContent = kapsamTipi === 'grup'
    ? `grup: ${kapsam}`
    : `cihaz: ${cihazGoster(kapsam)}`;
  await atamaKategorileriCiz();
}

// Kaydedilmemis secimler: kategori -> preset_id (metin, '' = varsayilan).
// Secimler artik ANINDA kaydedilmiyor -- kullanici birkac kategoriyi
// ayarlayip tek "Kaydet"le bitiriyor, boylece yarim birakilmis bir
// duzenleme cihazlara uygulanmis olmuyor.
let atamaBekleyen = new Map();

function atamaDurumYaz(mesaj, sinif) {
  const el = $('atama-durum');
  el.textContent = mesaj || '';
  el.className = 'atama-durum' + (sinif ? ' ' + sinif : '');
}

function atamaDugmeleriTazele() {
  const varMi = atamaBekleyen.size > 0;
  $('atama-kaydet').disabled = !varMi;
  $('atama-geri-al').hidden = !varMi;
  if (varMi) {
    atamaDurumYaz(`${atamaBekleyen.size} kategoride kaydedilmemiş değişiklik var.`, 'bekliyor');
  } else {
    atamaDurumYaz('');
  }
}

// Bekleyen secimleri sirayla yazar. Hata olursa DURUYOR: kalan
// kategoriler bekleyende kaliyor, boylece "Kaydet"e tekrar basmak
// yarim kalan yerden devam ediyor.
async function atamaBekleyenleriKaydet() {
  const kalan = new Map(atamaBekleyen);
  for (const [kategori, deger] of atamaBekleyen) {
    const oldu = await atamaUygula(kategori, deger);
    if (!oldu) break;
    kalan.delete(kategori);
  }
  const basarisiz = kalan.size > 0;
  atamaBekleyen = kalan;

  if (basarisiz) {
    atamaDugmeleriTazele();
    return false;
  }
  // Sunucudan yeniden ciz: kaydedilenin GERCEKTEN kaydedilmis hali
  // gorunsun (bir baskasi ayni hedefi degistirdiyse de farkedilir).
  await atamaKategorileriCiz();
  atamaDurumYaz('Kaydedildi.', 'tamam');
  return true;
}

// bekleyenleriKoru: tablo, hedef degismeden yeniden ciziliyorsa (orn.
// yeni bir preset olusturuldu, secenekler degisti) kullanicinin
// KAYDEDILMEMIS secimleri korunur -- yoksa sessizce silinirlerdi.
// Kaydetme, "geri al" ve hedef degisimi bunu ISTEMEZ: orada tablonun
// sunucudaki gercek hali gosterilmeli.
async function atamaKategorileriCiz(bekleyenleriKoru) {
  if (!atamaHedef) return;
  const korunan = bekleyenleriKoru ? new Map(atamaBekleyen) : new Map();
  const p = new URLSearchParams({ kapsam_tipi: atamaHedef.kapsam_tipi, kapsam: atamaHedef.kapsam });
  const atamalar = await getir('/api/filtre-atama?' + p.toString());
  const atamaMap = new Map(atamalar.map((a) => [a.kategori, a.preset_id]));
  const zamanMap = new Map(atamalar.map((a) => [a.kategori, a.zaman_plani_id || '']));

  if (!presetDizini.length) presetDizini = await getir('/api/kategori-presetleri');
  await zamanPlaniDizininiGarantiEt();

  // bkz. tumKategorileriGetir: PANELDEKI HER kategori listesi bu TEK
  // kaynaktan gelmeli -- aksi halde ozel bir kategoriye ASLA cihaz/grup
  // bazli bir filtre atanamazdi.
  const kategoriler = await tumKategorileriGetir();
  $('atama-listesi').innerHTML = kategoriler.map(({ id: k, ad }) => {
    const buKategorininPresetleri = presetDizini.filter((p) => p.taban_kategori === k);
    const mevcut = atamaMap.get(k) || '';
    const zamanMevcut = zamanMap.get(k) || '';
    const secenekler = ['<option value="">varsayılan (izleniyor)</option>']
      .concat(buKategorininPresetleri.map((p) =>
        `<option value="${esc(p.id)}"${String(p.id) === String(mevcut) ? ' selected' : ''}>${esc(p.isim)}</option>`))
      .join('');
    return `<tr>
      <td>${esc(ad)}</td>
      <td>
        <select class="politika atama-preset" data-kategori="${esc(k)}"
                data-kayitli-deger="${esc(mevcut)}">${secenekler}</select>
      </td>
      <td>
        📆 <select class="politika atama-zaman-plani" data-kategori="${esc(k)}"
                data-kayitli-deger="${esc(zamanMevcut)}">${zamanPlaniSecenekleri(zamanMevcut)}</select>
      </td>
    </tr>`;
  }).join('');

  // Bekleyen secimleri tabloya geri uygula. Arada silinmis bir preseti
  // gosteren secim DUSURULUYOR: <select> onu zaten kabul etmezdi.
  atamaBekleyen = new Map();
  for (const [kategori, deger] of korunan) {
    const presetSec = document.querySelector(
      `.atama-preset[data-kategori="${CSS.escape(kategori)}"]`);
    const zamanSec = document.querySelector(
      `.atama-zaman-plani[data-kategori="${CSS.escape(kategori)}"]`);
    if (!presetSec || !zamanSec) continue;
    presetSec.value = deger.presetId;
    zamanSec.value = deger.zamanPlaniId;
    atamaSatirBekleyeniGuncelle(kategori);
  }
  atamaDugmeleriTazele();
}

// atamaSatirBekleyeniGuncelle: bir kategori satirinin preset VE zaman
// plani secicilerinin GUNCEL degerlerini okuyup, kayitli degerlerden
// FARKLIYSA atamaBekleyen'e yazar, ikisi de kayitliyle ayniysa
// bekleyenden CIKARIR -- PUT /api/filtre-atama TEK istekte ikisini
// BIRDEN tasidigi icin (preset_id + zaman_plani_id), degisen HANGISI
// olursa olsun satirin TUM guncel durumu birlikte gonderilmeli.
function atamaSatirBekleyeniGuncelle(kategori) {
  const presetSec = document.querySelector(`.atama-preset[data-kategori="${CSS.escape(kategori)}"]`);
  const zamanSec = document.querySelector(`.atama-zaman-plani[data-kategori="${CSS.escape(kategori)}"]`);
  if (!presetSec || !zamanSec) return;
  const presetId = presetSec.value;
  const zamanPlaniId = zamanSec.value;
  const presetKayitli = presetSec.dataset.kayitliDeger || '';
  const zamanKayitli = zamanSec.dataset.kayitliDeger || '';
  if (presetId === presetKayitli && zamanPlaniId === zamanKayitli) {
    atamaBekleyen.delete(kategori);
  } else {
    atamaBekleyen.set(kategori, { presetId, zamanPlaniId });
  }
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

async function atamaUygula(kategori, deger) {
  try {
    await yolla('PUT', '/api/filtre-atama', {
      kapsam_tipi: atamaHedef.kapsam_tipi,
      kapsam: atamaHedef.kapsam,
      kategori,
      preset_id: deger.presetId === '' ? null : Number(deger.presetId),
      zaman_plani_id: deger.zamanPlaniId === '' ? null : Number(deger.zamanPlaniId),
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
// Neden ayri bir bolum: kayit kaybinin farkli kaynaklari var ve hepsi daha
// once yalnizca log satirlarindan gorulebiliyordu.
//
// "kuyruklanan" KAYIP DEGIL: OpenObserve'e ulasilamayinca kayit diske
// yaziliyor, servis donunce gonderiliyor. "dusen" (Sink tamponu dolu) ve
// "basarisiz" (kuyruga yazma da basarisiz oldu) GERCEK kayiptir. "budanan"
// (kuyruk asagida) da GERCEK kayiptir -- ust sinir asilinca en eski
// dosyalar silinir.
async function yukleSistem() {
  const h = await getir('/api/health');
  const k = h.kayit || {};
  const q = h.kuyruk || {};
  const y = h.canli_akis || {};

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
    ["Yazılan",     sayi(k.yazilan),     "OpenObserve'e başarıyla yazılan DNS sorgu kaydı"],
    ["Düşen",       sayi(k.dusen),       "tampon dolu olduğu için hiç yazılamayan kayıt — GERÇEK kayıp"],
    ["Başarısız",   sayi(k.basarisiz),   "kuyruğa dahi yazılamadı (disk dolu gibi) — GERÇEK kayıp"],
    ["Kuyruklanan", sayi(k.kuyruklanan), "OpenObserve'e ulaşılamadığı için diske kuyruklanan kayıt — KAYIP DEĞİL, servis dönünce gönderilir"],
    ["Tahliyede düşen", sayi(k.tahliye_dusen),
                    "OpenObserve'e gönderilemeyip 3 başarısız denemeden sonra KALICI OLARAK silinen dosya — GERÇEK kayıp"],
    ["Panik",       sayi(k.panik),
                    "alt eklentide beklenmedik bir çökme oldu, DNS SERVFAIL döndü ama kayıt daha önce hiç görünmüyordu — GERÇEK kayıp"],
    ["Kuyruk",      kuyrukDeger, "OpenObserve'e gönderilmeyi bekleyen disk kuyruğunun güncel boyutu"],
    ["Budanan",     budananDeger,
                    `kuyruk üst sınırı (${sinir}) aşıldığı için silinen en eski dosyalar — GERÇEK kayıp`],
    ["Canlı akış",  `${sayi(y.acik_baglanti)} açık bağlantı`, "panelin şu an açık olan canlı sorgu akışı (SSE) bağlantı sayısı"],
    ["Canlı akışta düşen", sayi((h.yayin || {}).dusen),
                    "canlı akış çok yavaş tüketildiği için atlanan olay — geçmiş kayıtları ETKİLEMEZ, yalnızca anlık görünümde bir boşluk bırakır"],
    ["Saklama",     saklama,             "kayıtlar bu süre sonunda silinir"],
    ['Veritabanı',  h.veritabani_hazir ? 'hazır' : 'kapalı', 'cihaz adları ve gizleme listesi gibi durum verisinin tutulduğu yerel SQLite'],
  ];

  $('sistem').innerHTML = satirlar.map(([ad, deger, aciklama]) => `
    <div class="sistem-oge">
      <span class="sistem-ad">${esc(ad)} ${ne(aciklama)}</span>
      <span class="sistem-deger">${esc(deger)}</span>
    </div>`).join('');

  // Kayip varsa sessiz gecme. "Kuyruklanan" BILEREK sayilmiyor: kayip
  // degil, ertelenmis bir durum -- veri diskte guvende.
  const kayip = Number(k.dusen ?? 0) + Number(k.basarisiz ?? 0) + Number(q.budanan_dosya ?? 0) +
    Number(k.tahliye_dusen ?? 0) + Number(k.panik ?? 0);
  const uyari = $('sistem-uyari');

  if (kuyrukHatasi) {
    uyari.hidden = false;
    uyari.textContent = 'Kuyruk durumu okunamadı: ' + kuyrukHatasi +
      ' — kuyrukta bekleyen veya budanan kayıt olup olmadığı BİLİNMİYOR.';
  } else if (kayip > 0) {
    uyari.hidden = false;
    uyari.textContent = 'Kayıt kaybı var: ' +
      `${sayi(k.dusen)} düşen, ${sayi(k.basarisiz)} başarısız, ${sayi(q.budanan_dosya)} budanan, ` +
      `${sayi(k.tahliye_dusen)} tahliyede düşen, ${sayi(k.panik)} panik. ` +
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
          <td>${yoneticiMi()
            ? `<button type="button" class="ghost cihaz-gecmis-gizle" data-ip="${esc(d.client_ip)}">Geçmişi gizle</button>`
            : ''}</td>
        </tr>`).join('')
      : '<tr class="bos"><td colspan="6">Bu pencerede cihaz yok.</td></tr>';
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

// Bir cihazin gecmisini GORUNURLUKTEN KALDIRIR (fiziksel silme degil --
// bkz. index.html'deki "Gizli cihazlar" bolumu aciklamasi ve
// docs/gizlilik-notu.md bolum 5). Yonetici yetkisi ister. Uc daha once
// yaziliyordu (DELETE /api/devices/{ip}/queries, test edilmisti) ama
// arayuzde bu islemi tetikleyen HICBIR dugme yoktu -- panelin kendi
// metni ("Gizli cihazlar" bolumu, "Yeniden goster" butonu) bu ozelligi
// vaat ediyordu, arayuzden ERISILEMIYORDU.
async function cihazGecmisiniGizle(ip) {
  try {
    await yolla('DELETE', '/api/devices/' + encodeURIComponent(ip) + '/queries');
  } catch (e) {
    throw new Error('Geçmiş gizlenemedi: ' + e.message);
  }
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

// akisGeriCekilmeBaslangic/Azami: EventSource, HTTP durum kodu 200 disinda
// (401/503 gibi) baglantiyi KENDILIGINDEN yeniden KURMAZ -- spec bu durumda
// readyState'i CLOSED'a sabitler ("fail the connection"). Onceden bu ayrim
// yapilmiyordu: panel her hata anında "yeniden deneniyor…" yaziyordu ama
// CLOSED durumunda HICBIR SEY yeniden denenmiyordu -- kullanici akisin
// sonsuza kadar sessiz kaldigini fark edemezdi (bkz. panel denetimi).
const akisGeriCekilmeBaslangic = 2000;
const akisGeriCekilmeAzami = 30000;

// akisNedenBasarisiz, CLOSED bir EventSource'un GERCEK sebebini ogrenmek
// icin TEK SEFERLIK bir yoklama yapar -- onerror olayi HTTP durumunu/govdeyi
// gormez, yalniz "hata oldu" bilgisini tasir. 401'de dogrudan giris ekranina
// doner (getir/yolla'daki ayni davranis). Sunucu aslinda hazirsa (200)
// govdeyi TUKETMEDEN iptal eder -- bu yoklama gercek akis icin kullanilmaz,
// asil baglanti yeni bir EventSource ile acilir.
async function akisNedenBasarisiz() {
  try {
    const cevap = await fetch('/api/stream');
    if (cevap.status === 401) {
      window.location.href = '/giris.html';
      return null;
    }
    if (cevap.ok) {
      if (cevap.body) cevap.body.cancel();
      return null;
    }
    const govde = await cevap.json().catch(() => ({}));
    return govde.error || cevap.statusText;
  } catch (e) {
    return e.message;
  }
}

function canliBaslat() {
  const durum = $('conn');
  let kaynak = null;
  let geriCekilme = akisGeriCekilmeBaslangic;
  let yenidenDenemeZamanlayici = null;
  // ilkBaglantiOldu: bagla() ilk kez mi yoksa bir KOPUKLUK sonrasi mi
  // cagriliyor. EventBus kalici bir gunluk degil (bkz. api.go handleStream
  // id: yorumu) -- kopukluk sirasindaki olaylar GERI OYNATILAMAZ. Onceden
  // panel bunu hic soylemiyordu: "canlı" etiketi geri gelince kullanici
  // hicbir sey kacirmadigini sanirdi.
  let ilkBaglantiOldu = false;

  const bagla = () => {
    kaynak = new EventSource('/api/stream');

    kaynak.onopen = () => {
      geriCekilme = akisGeriCekilmeBaslangic; // basarili baglanti: sayaci sifirla
      durum.dataset.state = 'acik';
      durum.textContent = 'canlı';

      if (ilkBaglantiOldu) {
        const govde = $('canli');
        const bos = govde.querySelector('.bos');
        if (bos) bos.remove();
        govde.insertAdjacentHTML('afterbegin',
          '<tr class="bos"><td colspan="11">— bağlantı koptu, bu aralıktaki sorgular burada görünmez ' +
          '(kayıtlar kaybolmadı, Kayıtlar sekmesinden bakabilirsin) —</td></tr>');
      }
      ilkBaglantiOldu = true;
    };

    kaynak.onerror = () => {
      if (kaynak.readyState === EventSource.CONNECTING) {
        // Tarayici KENDI yeniden baglanacak -- mesaj dogru.
        durum.dataset.state = 'kopuk';
        durum.textContent = 'bağlantı koptu, yeniden deneniyor…';
        return;
      }

      // CLOSED: tarayici BIR DAHA denemeyecek. Gercek sebebi ogrenip
      // GOSTER, sonra kendimiz (ustel geri cekilmeyle) yeniden baglan.
      kaynak.close();
      durum.dataset.state = 'kopuk';
      durum.textContent = 'bağlantı kesildi, sebep aranıyor…';
      akisNedenBasarisiz().then((sebep) => {
        if (sebep) durum.textContent = `canlı akış durdu: ${sebep} — yeniden denenecek`;
        clearTimeout(yenidenDenemeZamanlayici);
        yenidenDenemeZamanlayici = setTimeout(bagla, geriCekilme);
        geriCekilme = Math.min(geriCekilme * 2, akisGeriCekilmeAzami);
      });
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
  };

  bagla();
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

// kKategoriOneriIstekSirasi: onizlemeIstekSirasi ile AYNI yaris-durumu
// korumasi, ayri bir sayac (iki oneri birbirinden bagimsiz ucuyor).
let kKategoriOneriIstekSirasi = 0;
let kKategoriOneriZamanlayici = null;
// kKategoriSonOtoDeger: en son OTOMATIK doldurdugumuz kategori degeri.
// Kullanici alani ELLE degistirdiyse (mevcut deger bundan farkliysa) bir
// sonraki oneri UZERINE YAZILMAZ -- yalniz ipucu metni guncellenir.
let kKategoriSonOtoDeger = '';

function kKategoriOneriGecikmeliGuncelle() {
  clearTimeout(kKategoriOneriZamanlayici);
  kKategoriOneriZamanlayici = setTimeout(kKategoriOneriGuncelle, 300);
}

// kKategoriOneriGuncelle, #k-hedef'e yazilan domain icin kategori onerisi
// getirir (bkz. storage.KategoriOner, /api/kategori-oneri). SESSIZCE HATA
// YUTAR -- oneri ikincil bir yardim, kullanici oneriyi hicbir zaman
// SESSIZCE dayatilmis gormez (alan her zaman elle duzenlenebilir).
async function kKategoriOneriGuncelle() {
  const ipucu = $('k-kategori-ipucu');
  const hedef = $('k-hedef').value.trim();
  if (!hedef) { ipucu.textContent = ''; return; }

  const buIstek = ++kKategoriOneriIstekSirasi;
  let sonuc;
  try {
    sonuc = await getir(`/api/kategori-oneri?domain=${encodeURIComponent(hedef)}`);
  } catch (_) {
    return;
  }
  if (buIstek !== kKategoriOneriIstekSirasi) return; // daha yeni bir istek zaten basladi

  if (!sonuc.ok) {
    ipucu.textContent = '';
    return;
  }

  const guvenMetni = sonuc.guven === 'marka' ? 'bilinen servis' : 'anahtar kelime, düşük güven';
  ipucu.textContent = `öneri: ${katAd(sonuc.kategori)} (${guvenMetni})`;

  // Kutuya OKUNABILIR ad yaziliyor (raw ID DEGIL, orn. "e_ticaret" degil
  // "E-ticaret") -- kaydederken kategoriIdCoz() bunu tekrar kanonik
  // ID'ye cozer (bkz. kural-form submit isleyicisi).
  const okunabilir = katAd(sonuc.kategori);
  const mevcut = $('k-kategori').value.trim();
  if (mevcut === '' || mevcut === kKategoriSonOtoDeger) {
    $('k-kategori').value = okunabilir;
    kKategoriSonOtoDeger = okunabilir;
  }
}

// ---------------------------------------------------- kategori onerileri
//
// k-hedef-oneriler ile AYNI ozel oneri kutusu deseni (bkz. yukarisi,
// kHedefOnerileriGoster). Native <datalist> KULLANILMIYOR: tarayicilar
// buyuk/kucuk harf ve bosluk/tire/alt-cizgi farkini datalist filtrelemesinde
// guvenilir sekilde yok saymiyor -- "e" yazinca "E-ticaret" her zaman
// cikmayabiliyordu. Bu kutu VAR OLAN kategorileri (kategoriKanonikListesi,
// yukleKategoriler dolduruyor) kategoriNormallestir ile karsilastirir.

const KKATEGORI_ONERI_AZAMI = 8;
let kKategoriSeciliSira = -1;

function kategoriOnerileriKapat() {
  const kutu = $('k-kategori-oneriler');
  kutu.hidden = true;
  kutu.innerHTML = '';
  kKategoriSeciliSira = -1;
  $('k-kategori').setAttribute('aria-expanded', 'false');
}

function kategoriOnerileriGoster() {
  const yazilan = $('k-kategori').value.trim();
  if (!yazilan) { kategoriOnerileriKapat(); return; }
  const normal = kategoriNormallestir(yazilan);

  const uyanlar = kategoriKanonikListesi
    .filter((k) => kategoriNormallestir(k.id).includes(normal) || kategoriNormallestir(k.ad).includes(normal))
    .filter((k) => kategoriNormallestir(k.ad) !== normal) // yazdigiyla BIREBIR ayniysa oneri gereksiz
    .slice(0, KKATEGORI_ONERI_AZAMI);
  if (!uyanlar.length) { kategoriOnerileriKapat(); return; }

  const kutu = $('k-kategori-oneriler');
  kutu.innerHTML = uyanlar.map((k, i) =>
    `<li role="option" id="k-kategori-oneri-${i}" class="oneri-satir"
         data-ad="${esc(k.ad)}" aria-selected="false">${esc(k.ad)}</li>`).join('');
  kutu.hidden = false;
  kKategoriSeciliSira = -1;
  $('k-kategori').setAttribute('aria-expanded', 'true');
}

function kategoriSecimiTasi(adim) {
  const satirlar = [...$('k-kategori-oneriler').querySelectorAll('.oneri-satir')];
  if (!satirlar.length) return;
  satirlar.forEach((el) => { el.classList.remove('secili'); el.setAttribute('aria-selected', 'false'); });

  kKategoriSeciliSira += adim;
  if (kKategoriSeciliSira < -1) kKategoriSeciliSira = satirlar.length - 1;
  if (kKategoriSeciliSira >= satirlar.length) kKategoriSeciliSira = -1;

  const secili = satirlar[kKategoriSeciliSira];
  if (!secili) {
    $('k-kategori').removeAttribute('aria-activedescendant');
    return;
  }
  secili.classList.add('secili');
  secili.setAttribute('aria-selected', 'true');
  secili.scrollIntoView({ block: 'nearest' });
  $('k-kategori').setAttribute('aria-activedescendant', secili.id);
}

function kategoriOneriyiSec(ad) {
  $('k-kategori').value = ad;
  kKategoriSonOtoDeger = ad;
  kategoriOnerileriKapat();
}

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
      document.querySelectorAll('.tab').forEach((d) => {
        d.classList.remove('is-active');
        d.setAttribute('aria-selected', 'false');
      });
      dugme.classList.add('is-active');
      dugme.setAttribute('aria-selected', 'true');
      $('tab-panel').hidden          = dugme.dataset.tab !== 'panel';
      $('tab-kayitlar').hidden       = dugme.dataset.tab !== 'kayitlar';
      $('tab-dns-kurallari').hidden  = dugme.dataset.tab !== 'dns-kurallari';
      $('tab-siniflandirma').hidden  = dugme.dataset.tab !== 'siniflandirma';
      $('tab-filtreatama').hidden    = dugme.dataset.tab !== 'filtreatama';
      $('tab-kullanicilar').hidden   = dugme.dataset.tab !== 'kullanicilar';
      $('tab-zaman-planlari').hidden = dugme.dataset.tab !== 'zaman-planlari';

      if (dugme.dataset.tab === 'kayitlar') {
        yukleKayitlar().catch((e) => hata(e.message));
      } else if (dugme.dataset.tab === 'dns-kurallari') {
        // Kategori/servis verisi (yukleKategoriler) burada GEREKMIYOR --
        // Grup 3.8'den beri ayri "siniflandirma" sekmesinde. kuralDizininiTazele
        // (kuralOnbellek icin) yukleKurallar icinde zaten cagriliyor.
        yukleKurallar().catch((e) => hata(e.message));
      } else if (dugme.dataset.tab === 'siniflandirma') {
        // yukleKategoriler ONCE (sirayla): servisDizini'ni dolduruyor,
        // kesifOnerileriCiz onu OKUYOR (satir ~640) -- paralel
        // baslatilirsa ilk cizimde servis adi yerine ham kimlik (orn.
        // "Instagram" yerine "instagram") gorunup ikinci cizimde duzeliyordu.
        yukleKategoriler()
          .then(() => Promise.all([yuklePresetler(), kesifOnerileriCiz()]))
          .catch((e) => hata(e.message));
      } else if (dugme.dataset.tab === 'filtreatama') {
        atamaCihazSecenekleriniDoldur().catch((e) => hata(e.message));
        if (!presetDizini.length) {
          getir('/api/kategori-presetleri').then((p) => { presetDizini = p; }).catch((e) => hata(e.message));
        }
        atamaKayitliFiltreleriCiz().catch((e) => hata(e.message));
      } else if (dugme.dataset.tab === 'kullanicilar') {
        Promise.all([yukleKullanicilar(), yukleGizliCihazlar(), yukleDenetim(), yukleCihazGruplari()])
          .catch((e) => hata(e.message));
      } else if (dugme.dataset.tab === 'zaman-planlari') {
        zamanPlanlariniYukle().catch((e) => hata(e.message));
      }
    });
  });
}

function olaylariBagla() {
  $('range').addEventListener('change', () => { sayfa = 0; tazele(); });

  // Kural formu. Iki modu var: yeni kural (POST) ve var olani duzenleme
  // (PUT /api/kurallar/{id}). Duzenlemede PUT sart -- POST'un ustune
  // yazmasi HEDEF ADINA bakiyor, yani adi degistirilen bir kural eski
  // adiyla oldugu yerde kalirdi.
  $('kural-form').addEventListener('submit', (e) => {
    e.preventDefault();
    const hedef = $('k-hedef').value.trim();
    if (!hedef) return;

    const govde = { hedef, aksiyon: $('k-aksiyon').value, esleme: $('k-esleme').value };

    // Duzenlemede kuralin KIMLIGI formda yok: hedef tipi ve kapsam
    // gonderilmezse sunucu varsayilana (domain/global) duserdi, yani bir
    // cihaza/gruba ozel kural sessizce HERKESI kapsayan bir kurala
    // donusurdu.
    const onceki = kuralDuzenlenenId === null ? null
      : kuralListesiOnbellek.find((k) => String(k.id) === String(kuralDuzenlenenId));
    if (onceki) {
      govde.hedef_tipi = onceki.hedef_tipi;
      govde.kapsam_tipi = onceki.kapsam_tipi;
      govde.kapsam = onceki.kapsam;
    }

    const istek = kuralDuzenlenenId === null
      ? yolla('POST', '/api/kurallar', govde)
      : yolla('PUT', `/api/kurallar/${kuralDuzenlenenId}`, govde);

    // Kategori alani doluysa AYRI bir yazim daha yapiyoruz: kural
    // (storage.Kural) kategori TASIMAZ, siniflandirma (kategori_domain)
    // TAMAMEN AYRI bir sistemdir (bkz. index.html Kategori alani yorumu).
    // Kullanici bu alani elle doldurmus/duzeltmisse -- oneri gelsin ya da
    // gelmesin -- "yeni bir kategori girdisi olusmus gibi" davraniyoruz
    // (mevcut handleKategoriYaz zaten "elle" kaynakli, en yuksek oncelikli
    // atamayi destekliyor). Bu yazim BASARISIZ olsa bile kural yazimi
    // ETKILENMEZ -- ikincil bir zenginlestirme, ana islemi bloklamamali.
    //
    // kategoriIdCoz: kutuda OKUNABILIR bir ad durabilir (orn.
    // "E-ticaret", "e ticaret" -- oneriden ya da elle yazilmis). Var olan
    // bir kategoriyle (buyuk/kucuk harf, bosluk/tire/alt-cizgi farki YOK
    // SAYILARAK) eslesiyorsa KANONIK ID'ye cozulur -- aksi halde ayni
    // kategori icin iki farkli satir ("e_ticaret" VE "E-ticaret")
    // olusurdu.
    const kategori = kategoriIdCoz($('k-kategori').value);

    istek
      .then(() => {
        if (kategori) {
          return yolla('POST', '/api/kategoriler', { domain: hedef, kategori }).catch(() => {});
        }
      })
      .then(() => {
        kuralDuzenlemeyiBitir();
        hata(null);
        return yukleKurallar();
      })
      .catch((err) => hata(err.message));
  });

  $('kural-vazgec').addEventListener('click', () => kuralDuzenlemeyiBitir());
  $('kural-az-sirala').addEventListener('click', () => {
    kurallariAlfabetikSirala().catch((err) => hata(err.message));
  });

  // Kural adina tiklayinca form o kuralin degerleriyle dolar.
  document.addEventListener('click', (e) => {
    const dugme = e.target.closest('.kural-duzenle');
    if (!dugme) return;
    const kural = kuralListesiOnbellek.find((k) => String(k.id) === dugme.dataset.id);
    if (kural) kuralDuzenlemeyeAl(kural);
  });

  // "Bu kural neleri kapatacak" onizlemesi: yazarken (gecikmeli) ve
  // esleme modu degisince (aninda) guncellenir.
  $('k-hedef').addEventListener('input', () => {
    onizlemeGecikmeliGuncelle();
    kHedefOnerileriGoster();
    kKategoriOneriGecikmeliGuncelle();
  });

  // Oneri listesi klavyeyle de kullanilabilmeli: Enter'in formu
  // gondermesi, secili bir oneri varken ISTENMEYEN bir kayit olurdu.
  $('k-hedef').addEventListener('keydown', (e) => {
    const acik = !$('k-hedef-oneriler').hidden;
    if (e.key === 'ArrowDown') {
      if (!acik) { kHedefOnerileriGoster(); return; }
      e.preventDefault(); kHedefSecimiTasi(1);
    } else if (e.key === 'ArrowUp') {
      if (!acik) return;
      e.preventDefault(); kHedefSecimiTasi(-1);
    } else if (e.key === 'Enter' && acik && kHedefSeciliSira >= 0) {
      e.preventDefault();
      const secili = $('k-hedef-oneriler').querySelector('.oneri-satir.secili');
      if (secili) kHedefOneriyiSec(secili.dataset.hedef);
    } else if (e.key === 'Escape' && acik) {
      e.preventDefault(); kHedefOnerileriKapat();
    }
  });

  // mousedown (click DEGIL): blur click'ten ONCE tetikleniyor, listeyi
  // kapatiyor ve tiklama bosluga dusuyordu.
  $('k-hedef-oneriler').addEventListener('mousedown', (e) => {
    const satir = e.target.closest('.oneri-satir');
    if (!satir) return;
    e.preventDefault();
    kHedefOneriyiSec(satir.dataset.hedef);
  });

  $('k-hedef').addEventListener('blur', () => kHedefOnerileriKapat());

  // #k-kategori icin AYNI ozel oneri-kutusu deseni, VAR OLAN kategoriler
  // arasindan (kategoriKanonikListesi) filtreliyor -- #k-hedef'e yazilan
  // DOMAIN'e gore API'den gelen tek-oneri (kKategoriOneriGuncelle) ile
  // KARISTIRILMASIN: o ayrı, tamamlayici bir mekanizma (bkz. yorumlari).
  $('k-kategori').addEventListener('input', () => kategoriOnerileriGoster());

  $('k-kategori').addEventListener('keydown', (e) => {
    const acik = !$('k-kategori-oneriler').hidden;
    if (e.key === 'ArrowDown') {
      if (!acik) { kategoriOnerileriGoster(); return; }
      e.preventDefault(); kategoriSecimiTasi(1);
    } else if (e.key === 'ArrowUp') {
      if (!acik) return;
      e.preventDefault(); kategoriSecimiTasi(-1);
    } else if (e.key === 'Enter' && acik && kKategoriSeciliSira >= 0) {
      e.preventDefault();
      const secili = $('k-kategori-oneriler').querySelector('.oneri-satir.secili');
      if (secili) kategoriOneriyiSec(secili.dataset.ad);
    } else if (e.key === 'Escape' && acik) {
      e.preventDefault(); kategoriOnerileriKapat();
    }
  });

  $('k-kategori-oneriler').addEventListener('mousedown', (e) => {
    const satir = e.target.closest('.oneri-satir');
    if (!satir) return;
    e.preventDefault();
    kategoriOneriyiSec(satir.dataset.ad);
  });

  $('k-kategori').addEventListener('blur', () => kategoriOnerileriKapat());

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
    const kural = kuralListesiOnbellek.find((k) => String(k.id) === dugme.dataset.id);
    const ad = kural ? `"${kural.hedef}" (${kural.aksiyon})` : 'bu kural';
    if (!confirm(`${ad} silinsin mi? Bu kuralın uyguladığı engel/izin kalkar.`)) return;
    yolla('DELETE', `/api/kurallar/${dugme.dataset.id}`)
      .then(() => {
        // Duzenlenen kural silindiyse form artik OLMAYAN bir id'yi
        // gosteriyor: kaydetmeye calisilsa 404 alirdi.
        if (String(kuralDuzenlenenId) === dugme.dataset.id) kuralDuzenlemeyiBitir();
        return yukleKurallar();
      })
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
    } else if (sec.classList.contains('atama-preset') || sec.classList.contains('atama-zaman-plani')) {
      // Yazma YOK: secim yalnizca bekleyene giriyor, "Kaydet" gonderiyor.
      // Satirin TUM guncel durumu (preset + zaman plani) birlikte
      // degerlendiriliyor -- bkz. atamaSatirBekleyeniGuncelle yorumu.
      atamaSatirBekleyeniGuncelle(sec.dataset.kategori);
      atamaDugmeleriTazele();
    }
  });

  document.addEventListener('change', (e) => {
    const sec = e.target.closest('.preset-aksiyon');
    if (!sec) return;
    if (sec.value === '') presetPlatformSecim.delete(sec.dataset.servis);
    else presetPlatformSecim.set(sec.dataset.servis, sec.value);
    presetTelemetriUyarisiGuncelle();
  });

  document.addEventListener('change', (e) => {
    const sec = e.target.closest('.preset-zaman-plani');
    if (!sec) return;
    if (sec.value === '') presetZamanSecim.delete(sec.dataset.servis);
    else presetZamanSecim.set(sec.dataset.servis, sec.value);
  });

  // ---------------------------------------------------- preset olusturucu
  let presetDuzenlenenId = null; // null = olustur modu, sayi = duzenle modu

  async function presetDialogAc(preset) {
    $('preset-form').reset();
    $('preset-hata').hidden = true;
    presetDuzenlenenId = preset ? preset.id : null;
    $('preset-baslik').textContent = preset ? 'Filtreyi düzenle' : 'Yeni kategori filtresi';

    await preskatSecenekleriDoldur();

    presetPlatformSecim = new Map();
    presetZamanSecim = new Map();
    if (preset) {
      $('preset-isim').value = preset.isim;
      $('preset-kategori').value = preset.taban_kategori;
      for (const g of (preset.girdiler || [])) {
        presetPlatformSecim.set(g.servis_id, g.aksiyon);
        if (g.zaman_plani_id) presetZamanSecim.set(g.servis_id, String(g.zaman_plani_id));
      }
    }

    await presetPlatformlariCiz().catch((e) => hata(e.message));
    presetTelemetriUyarisiGuncelle();
    $('preset-kutu').showModal();
  }

  $('zp-yeni-tekil').addEventListener('click', () => {
    $('zp-tekil-form').reset();
    $('zp-tekil-hata').hidden = true;
    $('zp-tekil-kutu').showModal();
  });
  $('zp-tekil-vazgec').addEventListener('click', () => $('zp-tekil-kutu').close());
  $('zp-tekil-kapat').addEventListener('click', () => $('zp-tekil-kutu').close());

  $('zp-tekil-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const gunler = [...document.querySelectorAll('.zp-gun:checked')].map((c) => c.value);
    try {
      await yolla('POST', '/api/zaman-planlari', {
        isim: $('zp-tekil-isim').value.trim(),
        tur: 'tekil',
        araliklar: [{ gunler, baslangic: $('zp-tekil-baslangic').value, bitis: $('zp-tekil-bitis').value }],
      });
      hata(null);
      await zamanPlanlariniYukle();
      $('zp-tekil-kutu').close();
    } catch (err) {
      $('zp-tekil-hata').textContent = err.message;
      $('zp-tekil-hata').hidden = false;
    }
  });

  $('zp-yeni-birlesik').addEventListener('click', async () => {
    $('zp-birlesik-form').reset();
    $('zp-birlesik-hata').hidden = true;
    await zamanPlaniDizininiGarantiEt();
    $('zp-birlesik-uyeler').innerHTML = zamanPlaniDizini
      .filter((p) => p.tur === 'tekil')
      .map((p) => `<option value="${esc(p.id)}">${esc(p.isim)}</option>`)
      .join('');
    $('zp-birlesik-kutu').showModal();
  });
  $('zp-birlesik-vazgec').addEventListener('click', () => $('zp-birlesik-kutu').close());
  $('zp-birlesik-kapat').addEventListener('click', () => $('zp-birlesik-kutu').close());

  $('zp-birlesik-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const uyeler = [...$('zp-birlesik-uyeler').selectedOptions].map((o) => Number(o.value));
    try {
      await yolla('POST', '/api/zaman-planlari', {
        isim: $('zp-birlesik-isim').value.trim(), tur: 'birlesik', uyeler,
      });
      hata(null);
      await zamanPlanlariniYukle();
      $('zp-birlesik-kutu').close();
    } catch (err) {
      $('zp-birlesik-hata').textContent = err.message;
      $('zp-birlesik-hata').hidden = false;
    }
  });

  document.addEventListener('click', async (e) => {
    const dugme = e.target.closest('.zp-sil');
    if (!dugme) return;
    if (!confirm('Bu zaman planı silinsin mi?')) return;
    try {
      await yolla('DELETE', `/api/zaman-planlari/${dugme.dataset.id}`);
      hata(null);
      await zamanPlanlariniYukle();
    } catch (err) {
      hata(err.message);
    }
  });

  $('preset-ac').addEventListener('click', () => {
    presetDialogAc(null).catch((e) => hata(e.message));
  });

  $('preset-vazgec').addEventListener('click', () => $('preset-kutu').close());
  $('preset-kapat').addEventListener('click', () => $('preset-kutu').close());

  $('preset-kategori').addEventListener('change', () => {
    presetPlatformSecim = new Map();
    presetPlatformlariCiz().catch((e) => hata(e.message));
    presetTelemetriUyarisiGuncelle();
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
        .map(([servis_id, aksiyon]) => ({
          servis_id, aksiyon,
          zaman_plani_id: presetZamanSecim.has(servis_id) ? Number(presetZamanSecim.get(servis_id)) : null,
        }));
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
    const preset = presetDizini.find((p) => String(p.id) === dugme.dataset.id);
    const ad = preset ? `"${preset.isim}"` : 'bu filtre';
    if (!confirm(`${ad} silinsin mi? Bu filtreyi kullanan cihaz/gruplar etkilenir.`)) return;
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

  $('atama-kaydet').addEventListener('click', async () => {
    if (!atamaHedef || !atamaBekleyen.size) return;
    const dugme = $('atama-kaydet');
    dugme.disabled = true;
    atamaDurumYaz('Kaydediliyor…');
    try {
      // hata(null) YALNIZCA basarida: atamaUygula basarisizlikta hatayi
      // kendi yaziyor, burada kosulsuz temizlenseydi kullanici hicbir
      // sey gormeden "kaydedilmedi" durumunda kalirdi.
      if (await atamaBekleyenleriKaydet()) hata(null);
    } catch (err) {
      hata(err.message);
      atamaDugmeleriTazele();
    }
  });

  // Geri al: sunucudaki hali yeniden cizilerek bekleyenler atiliyor.
  $('atama-geri-al').addEventListener('click', () => {
    atamaKategorileriCiz().catch((err) => hata(err.message));
  });

  $('atama-yeni-preset').addEventListener('click', () => {
    // "Filtre adı" (atama-filtre-adi) doluysa yeni preset diyalogunun
    // isim alanini ONCEDEN doldurur -- presetDialogAc(null) formu
    // reset() ile bosalttiktan SONRA bu deger yaziliyor, aksi halde
    // reset() onu silerdi.
    const onIsim = $('atama-filtre-adi').value.trim();
    presetDialogAc(null)
      .then(() => { if (onIsim) $('preset-isim').value = onIsim; })
      .catch((err) => hata(err.message));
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
    const eskiMetin = dugme.textContent;
    dugme.disabled = true;
    dugme.textContent = 'Taranıyor…';
    try {
      // Ucun donduklerini GOSTERIYORUZ. Onceden yok sayiliyordu: tarama
      // 0 aday bulunca ekranda hicbir sey degismiyor, kullanici dugme
      // calismiyor saniyordu.
      const sonuc = await yolla('POST', '/api/kesif/tara', {});
      hata(null);
      await kesifOnerileriCiz();

      const yeni = (sonuc && sonuc.yeni) || 0;
      let mesaj = yeni > 0
        ? `Tarama bitti: ${sayi(yeni)} yeni aday bulundu.`
        : 'Tarama bitti: yeni aday çıkmadı.';
      if (sonuc && sonuc.havuz_tasti) {
        mesaj += ' Aday havuzu doldu — bazı adaylar bu taramada atlanmış olabilir, tekrar tarayın.';
      }
      kesifDurumYaz(mesaj);
    } catch (err) {
      hata(err.message);
    } finally {
      dugme.disabled = false;
      dugme.textContent = eskiMetin;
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
  // sayfayi cek. Sentinel tablonun disinda, statik bir eleman oldugu icin
  // yukleKategoriler'in tbody'yi sifirlamasi bu gozlemi bozmuyor.
  //
  // root = kaydirilabilir kutunun KENDISI (varsayilan viewport DEGIL):
  // tablo artik sayfayla birlikte degil kendi icinde kaydigi icin
  // viewport'a gore sentinel ya hep gorunur ya hic gorunmez olurdu.
  new IntersectionObserver((girisler) => {
    if (girisler.some((g) => g.isIntersecting)) {
      kategorilerDahaFazlaGirdiYukle().catch((e) => hata(e.message));
    }
  }, { root: $('kat-girdiler-kutu') }).observe($('kat-girdiler-sentinel'));

  document.addEventListener('click', (e) => {
    const goruntule = e.target.closest('.kat-goruntule');
    if (goruntule) {
      if (goruntule.dataset.kategori === DNS_KURALLARI_KATEGORI) dnsKurallariGoruntuleAc().catch((err) => hata(err.message));
      else kategoriGoruntuleAc(goruntule.dataset.kategori).catch((err) => hata(err.message));
      return;
    }
    const yeni = e.target.closest('.kat-yeni');
    if (yeni) {
      if (yeni.dataset.kategori === DNS_KURALLARI_KATEGORI) dnsKurallariYeniGit();
      else kategoriYeniAc(yeni.dataset.kategori);
      return;
    }
    const silKategori = e.target.closest('.kat-sil-kategori');
    if (silKategori) {
      const kategori = silKategori.dataset.kategori;
      // Yalniz "elle" kaynakli girdiler silinir (bkz. storage.KategoriElleSil):
      // built-in (gomulu/katalog) platform ve siniflandirmalar HICBIR ZAMAN
      // bu dugmeyle kaybolmaz -- uyari metni bunu acikca soyluyor ki
      // kullanici "hicbir sey silinmedi" surprizi yasamasin.
      if (!confirm(
        `"${katAd(kategori)}" kategorisine SENİN eklediğin sınıflandırmalar silinecek. ` +
        'Yerleşik (katalog/gömülü) platformlar etkilenmeyecek. Emin misin?'
      )) return;
      yolla('DELETE', `/api/kategori-toplu/${encodeURIComponent(kategori)}`)
        .then(() => {
          hata(null);
          return yukleKategoriler();
        })
        .catch((err) => hata(err.message));
    }
  });

  // Duzenlenebilir kategori hucreleri (kategoriHucresiSelect): secim
  // degisince kaydedilir. Delegasyon: her iki modal da (kullanicinin
  // elle kategorisi, DNS Kurallari) ayni ".kategori-duzenle-secim"
  // sinifini kullaniyor.
  document.addEventListener('change', (e) => {
    const secim = e.target.closest('.kategori-duzenle-secim');
    if (!secim) return;
    const domain = secim.dataset.domain;

    if (secim.value === KATEGORI_YENI_DEGER) {
      // "+ Yeni kategori...": var olanlar arasinda uymayan, kullanicinin
      // gercekten YENI bir kategori istedigi durum -- basit bir prompt
      // yeterli (bu, panelin geri kalaninda zaten "elle" kategori
      // yazmanin -- "New" diyalogunun -- ayni seviyede bir islem).
      const yeniAd = prompt(`"${domain}" için yeni kategori adı:`);
      if (!yeniAd || !yeniAd.trim()) {
        secim.value = ''; // vazgecildi: onceki degere DONMEK YERINE bos birak,
        return;            // kullanici ne oldugunu gorsun (select zaten "sinifiandirilmamis" secenegine sahip degilse yeniden ciziliyor)
      }
      kategoriKaydet(domain, yeniAd.trim(), secim);
      return;
    }

    kategoriKaydet(domain, secim.value, secim);
  });

  // kategoriKaydet, tek bir domain'in kategorisini /api/kategoriler'e
  // yazar -- duzenlenebilir kategori hucrelerinin (select VE #k-kategori
  // formu DISINDA, modal ici duzenleme) ortak kaydetme yolu.
  function kategoriKaydet(domain, kategori, secimEl) {
    if (secimEl) secimEl.disabled = true;
    yolla('POST', '/api/kategoriler', { domain, kategori })
      .then(() => yukleKategoriler())
      .catch((err) => hata(err.message))
      .finally(() => { if (secimEl) secimEl.disabled = false; });
  }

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
    // AdGuard indirmesi birkaç saniye ama ardından v2fly zenginleştirmesi
    // (bilinen HER servis için ayrı deneme, bkz. controlpanel/kategori.go)
    // bir dakikaya kadar sürebilir -- kullanıcı bunu "asıldı" sanmasın.
    dugme.textContent = 'İndiriliyor… (v2fly zenginleştirmesi 1 dakikaya kadar sürebilir)';
    yolla('POST', '/api/katalog/indir')
      .then((sonuc) => {
        hata(null);
        dugme.textContent =
          `${sayi(sonuc.servis)} servis · ${sayi(sonuc.alan_adi)} alan adı (AdGuard) · ` +
          `${sayi(sonuc.v2fly_alan_adi)} alan adı (v2fly) · ` +
          `${sayi(sonuc.hagezi_alan_adi)} alan adı (HaGeZi) yüklendi`;
        return yukleKategoriler();
      })
      .catch((err) => { hata('Katalog indirilemedi: ' + err.message); dugme.textContent = eskiMetin; })
      .finally(() => { dugme.disabled = false; });
  });

  $('kat-metarules').addEventListener('click', () => {
    const dugme = $('kat-metarules');
    const eskiMetin = dugme.textContent;
    dugme.disabled = true;
    dugme.textContent = 'İndiriliyor…';
    yolla('POST', '/api/katalog/metarules-indir')
      .then((sonuc) => {
        hata(null);
        dugme.textContent = `${sayi(sonuc.alan_adi)} alan adı (meta-rules-dat) yüklendi`;
        if (sonuc.uyari) hata('meta-rules-dat kısmen tamamlandı: ' + sonuc.uyari);
        return yukleKategoriler();
      })
      .catch((err) => { hata('meta-rules-dat indirilemedi: ' + err.message); dugme.textContent = eskiMetin; })
      .finally(() => { dugme.disabled = false; });
  });

  document.addEventListener('click', (e) => {
    const dugme = e.target.closest('.kat-sil');
    if (!dugme) return;
    if (!confirm(`"${dugme.dataset.domain}" sınıflandırması silinsin mi?`)) return;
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
  // Karar secicisi de kardeslerivle AYNI davranmali: onceden dinleyicisi
  // yoktu, "engel" secilince tablo degismiyor ve kullanici filtreyi bozuk
  // saniyordu.
  $('f-decision').addEventListener('change', () => { sayfa = 0; yukleKayitlar().catch((e) => hata(e.message)); });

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

  // Cihazlar tablosundaki "Geçmişi gizle": geri alınabilir (gizleme
  // listesinden çıkarılabilir, bkz. "Gizli cihazlar" bölümü) ama
  // ANINDA tüm panelden o cihazı kaldırdığı için onay istiyoruz --
  // yanlışlıkla tıklanan bir buton kullanıcıyı "cihazım kayboldu"
  // sanısına düşürmemeli.
  $('cihazlar').addEventListener('click', async (e) => {
    const dugme = e.target.closest('.cihaz-gecmis-gizle');
    if (!dugme) return;
    const ip = dugme.dataset.ip;
    if (!confirm(`${ip} adresinin geçmişini gizlemek istediğine emin misin?\n\n` +
        'Bu cihaz kayıtlarda, istatistiklerde ve canlı akışta anında görünmez olur. ' +
        'Gizleme "Kullanıcılar" sekmesindeki "Gizli cihazlar" listesinden geri alınabilir.')) {
      return;
    }
    dugme.disabled = true;
    try {
      await cihazGecmisiniGizle(ip);
      hata(null);
      await Promise.all([yukleCihazlar(), yukleGizliCihazlar()]);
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
  } catch (e) {
    // 'oturum sona erdi' = getir() zaten yonlendirdi, gosterecek bir sey
    // yok. BASKA bir hata (ag kopuklugu, sunucu 500/503 -- orn. CoreDNS
    // yeniden baslarken) ONCEDEN de burada SESSIZCE yutuluyordu: kullanici
    // bos bir iskelet gorurdu, hicbir mesaj yok, hicbir yeniden deneme yok.
    if (e.message !== 'oturum sona erdi') {
      hata('Panel yüklenemedi: ' + e.message + ' — sayfayı yenileyin.');
    }
    return;
  }

  $('kim').textContent = `${ben.kullanici_adi} · ${ben.rol}`;
  if (yoneticiMi()) {
    $('tab-dns-kurallari-dugme').hidden = false;
    $('tab-siniflandirma-dugme').hidden = false;
    $('tab-filtreatama-dugme').hidden = false;
    $('tab-kullanicilar-dugme').hidden = false;
    $('tab-zaman-planlari-dugme').hidden = false;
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

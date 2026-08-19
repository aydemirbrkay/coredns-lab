// Giris / ilk kurulum ekrani.
//
// Sunucuya "kullanici var mi" diye soruyoruz: yoksa ilk kurulum formu
// (olusturulan hesap yonetici olur), varsa normal giris formu.

'use strict';

const $ = (id) => document.getElementById(id);

// Durum degistiren her istek bu basligi tasir. Baska bir siteden gonderilen
// form veya istek bu basligi ekleyemez -- CSRF savunmasinin panel tarafi.
const CSRF_BASLIK = 'X-Panel-Istek';

let kurulumModu = false;

function hata(mesaj) {
  const el = $('hata');
  if (!mesaj) { el.hidden = true; return; }
  el.textContent = mesaj;
  el.hidden = false;
}

async function gonder(yol, govde) {
  const cevap = await fetch(yol, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', [CSRF_BASLIK]: '1' },
    body: JSON.stringify(govde),
  });
  const veri = await cevap.json().catch(() => ({}));
  if (!cevap.ok) throw new Error(veri.error || cevap.statusText);
  return veri;
}

async function durumuOku() {
  try {
    const d = await fetch('/api/auth/durum').then((c) => c.json());
    kurulumModu = !!d.kurulum_gerekli;
  } catch (e) {
    hata('Sunucuya ulaşılamadı: ' + e.message);
    return;
  }

  if (kurulumModu) {
    $('baslik').textContent = 'İlk kurulum';
    $('aciklama').textContent =
      'Henüz hesap yok. Oluşturacağın ilk hesap yönetici olur; ' +
      'sonrasında yeni kullanıcıları panelden sen eklersin.';
    $('gonder').textContent = 'Yöneticiyi oluştur';
    $('tekrar-alan').hidden = false;
    $('politika').hidden = false;
    $('parola').autocomplete = 'new-password';
  } else {
    $('aciklama').textContent = 'Panele erişmek için giriş yap.';
  }
}

$('form').addEventListener('submit', async (e) => {
  e.preventDefault();
  hata(null);

  const ad = $('ad').value.trim();
  const parola = $('parola').value;

  if (kurulumModu && parola !== $('tekrar').value) {
    hata('Parolalar birbirini tutmuyor.');
    return;
  }

  const dugme = $('gonder');
  const eskiMetin = dugme.textContent;
  dugme.disabled = true;
  dugme.textContent = 'Gönderiliyor…';

  try {
    await gonder(kurulumModu ? '/api/auth/kayit' : '/api/auth/giris',
      { kullanici_adi: ad, parola });
    window.location.href = '/';
  } catch (err) {
    hata(err.message);
    dugme.disabled = false;
    dugme.textContent = eskiMetin;
  }
});

durumuOku();

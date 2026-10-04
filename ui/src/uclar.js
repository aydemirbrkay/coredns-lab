// Panelin konustugu uc noktalar. Uclarin tamami webpanel/setup.go'da
// tanimli; buradaki uc fonksiyon app.js'teki uc fetch cagrisinin birebir
// karsiligi.

// RedisErisilemezHata, kural/grup/plan OKUMA uclarinin 503 dondurdugunu
// (Redis'e erisilemedi, webpanel/api.go: redisHatasiYaz) tasiyan ayri
// bir hata sinifi. Cagiran taraf bunu "kayit yok" (200 + bos liste)
// durumundan AYIRT edebilsin diye: ikisi AYNI "hata" olarak islenirse,
// Redis GECICI cokmusken acilan bir duzenleme ekrani kullaniciya BOS
// GORUNUR ve Kaydet, GERCEKTE VAR OLAN kayitlarin UZERINE bos bir liste
// yazabilirdi (bulgu Ö2'nin arayuz tarafi).
export class RedisErisilemezHata extends Error {}

// sorgulariGetir, canli akis kayitlarini ceker. Basarisizlikta ATAR --
// cagiran taraf baglanti rozetini "kopuk" yapmak icin bunu yakaliyor.
// signal: App.jsx'in Temizle sirasinda SURMEKTE olan bir yoklama istegini
// iptal edebilmesi icin -- aksi halde o ESKI (temizlik ONCESI) yanit
// GECIKIP temizlenmis listenin UZERINE yazabilirdi.
export async function sorgulariGetir(signal) {
  const cevap = await fetch('/api/sorgular', { signal })
  if (!cevap.ok) throw new Error(cevap.statusText)
  return (await cevap.json()) || []
}

// akisiTemizle, canli akis listesini siler. Go tarafi Redis'e ulasamasa
// da HTTP 200 + {"tamam":false} donuyor, bu yuzden donus degerine bakmak
// sart -- yalnizca cevap.ok'a guvenmek yetmez.
export async function akisiTemizle() {
  const cevap = await fetch('/api/sorgular/temizle', { method: 'POST' })
  const govde = await cevap.json()
  return Boolean(govde.tamam)
}

// katalogGetir, katalogun tamamini ceker. app.js'teki gibi hatada bos
// dizi doner (atmaz): katalog yoklanmiyor, hata rozete yansimiyor.
export async function katalogGetir() {
  try {
    const cevap = await fetch('/api/katalog')
    if (!cevap.ok) throw new Error(cevap.statusText)
    return (await cevap.json()) || []
  } catch {
    return []
  }
}

// kurallariGetir, aktif profili ceker. Hic profil yoksa (backend bos
// profil doner) bile GECERLI bir Profil nesnesi doner -- cagiran
// null/undefined kontrolu yapmak zorunda kalmaz.
export async function kurallariGetir() {
  const cevap = await fetch('/api/kurallar')
  if (cevap.status === 503) throw new RedisErisilemezHata('redis erisilemedi')
  if (!cevap.ok) throw new Error(cevap.statusText)
  return await cevap.json()
}

// kurallariKaydet, TAM profili gonderir (kismi guncelleme YOK -- POST
// govdenin TAMAMINI degistirir, spec S12.1). Basarisizsa govdedeki
// hata mesajini tasiyan bir Error firlatir; cagiran bunu panelde
// gosterir.
export async function kurallariKaydet(profil) {
  const cevap = await fetch('/api/kurallar', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(profil),
  })
  if (!cevap.ok) {
    const govde = await cevap.text()
    throw new Error(govde || cevap.statusText)
  }
}

// Ulke dagilimi kartinin uclari. Hepsi hatada BOS doner (atmaz): kart
// yardimci bir gosterge, baglanti rozetini etkilemez.
export async function ulkeDagilimiGetir() {
  try {
    const cevap = await fetch('/api/ulkeler')
    if (!cevap.ok) throw new Error(cevap.statusText)
    return (await cevap.json()) || []
  } catch {
    return []
  }
}

export async function ulkeAlanlariGetir(kod) {
  try {
    const cevap = await fetch(`/api/ulkeler/${encodeURIComponent(kod)}?n=100`)
    if (!cevap.ok) throw new Error(cevap.statusText)
    return (await cevap.json()) || []
  } catch {
    return []
  }
}

export async function alanUlkeleriGetir(alan) {
  try {
    const cevap = await fetch(`/api/alan-ulke?alan=${encodeURIComponent(alan)}`)
    if (!cevap.ok) throw new Error(cevap.statusText)
    return await cevap.json()
  } catch {
    return null
  }
}

// Gruplar ve zaman planlari: /api/kurallar ile ayni sozlesme. GET hatada
// ATAR (sekme hata gosterir); POST basarisizsa govdedeki mesajla atar
// (orn. "kural ... kosulu: grup "3" bulunamadi").
async function listeGetir(yol) {
  const cevap = await fetch(yol)
  if (cevap.status === 503) throw new RedisErisilemezHata('redis erisilemedi')
  if (!cevap.ok) throw new Error(cevap.statusText)
  return (await cevap.json()) || []
}

async function listeKaydet(yol, liste) {
  const cevap = await fetch(yol, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(liste),
  })
  if (!cevap.ok) {
    const govde = await cevap.text()
    throw new Error(govde || cevap.statusText)
  }
}

export const gruplariGetir = () => listeGetir('/api/gruplar')
export const gruplariKaydet = (liste) => listeKaydet('/api/gruplar', liste)
export const planlariGetir = () => listeGetir('/api/zamanplanlari')
export const planlariKaydet = (liste) => listeKaydet('/api/zamanplanlari', liste)

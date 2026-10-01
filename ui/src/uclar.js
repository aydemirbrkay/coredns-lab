// Panelin konustugu uc noktalar. Uclarin tamami webpanel/setup.go'da
// tanimli; buradaki uc fonksiyon app.js'teki uc fetch cagrisinin birebir
// karsiligi.

// sorgulariGetir, canli akis kayitlarini ceker. Basarisizlikta ATAR --
// cagiran taraf baglanti rozetini "kopuk" yapmak icin bunu yakaliyor.
export async function sorgulariGetir() {
  const cevap = await fetch('/api/sorgular')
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

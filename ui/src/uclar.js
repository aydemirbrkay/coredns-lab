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

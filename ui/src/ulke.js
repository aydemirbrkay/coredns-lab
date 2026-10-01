import { ULKE_KODLARI } from './ulkeKodlari.js'

// Ulke adlari tarayicinin kendi Intl verisinden -- sunucuda ad tutulmaz
// (spec GeoIP S1). Desteklenmezse kodun kendisi gosterilir.
let adlandirici = null
try {
  adlandirici = new Intl.DisplayNames(['tr'], { type: 'region' })
} catch {
  adlandirici = null
}

export function ulkeAdi(kod) {
  if (!kod) return ''
  try {
    return adlandirici?.of(kod.toUpperCase()) || kod
  } catch {
    return kod
  }
}

// bayrak, iki harfli koddan bayrak emojisi (bolgesel gosterge harfleri).
// Windows Chrome bayrak cizmez, harf cifti gorunur -- yaninda kod da yazili.
export function bayrak(kod) {
  if (!/^[A-Za-z]{2}$/.test(kod || '')) return ''
  return String.fromCodePoint(...kod.toUpperCase().split('').map((h) => 0x1f1e6 + h.charCodeAt(0) - 65))
}

// ULKELER, acilir liste icin Turkce ada gore sirali [{ kod, ad }].
export const ULKELER = ULKE_KODLARI
  .map((kod) => ({ kod, ad: ulkeAdi(kod) }))
  .sort((a, b) => a.ad.localeCompare(b.ad, 'tr'))

// ulkeMetni, canli akistaki "DE,US" degerini "bayrak DE bayrak US" yapar;
// ikiden fazlasini "+n" ile kisaltir. Bossa "-".
export function ulkeMetni(deger) {
  if (!deger) return '-'
  const kodlar = deger.split(',')
  const ilk = kodlar.slice(0, 2).map((k) => `${bayrak(k)} ${k}`).join(' ')
  return kodlar.length > 2 ? `${ilk} +${kodlar.length - 2}` : ilk
}

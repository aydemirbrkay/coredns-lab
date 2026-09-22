// Bicimlendirme yardimcilari -- hepsi app.js'ten birebir tasindi.
// Metinler Turkce ve kullanici tarafindan goruluyor; degistirme.

// AKTIF_ESIGI_MS, bir cihazin "aktif" sayilmasi icin son sorgusunun ne
// kadar yakin olmasi gerektigi -- HTML'deki metinle ayni esik.
export const AKTIF_ESIGI_MS = 5 * 60 * 1000

// kapsananSureMetni, en eski kaydin yasini -- yani arabellegin gercekten
// kapsadigi sureyi -- yazar. Liste sinirli oldugu icin sabit bir "son 24
// saat" etiketi dogru olmazdi.
export function kapsananSureMetni(kayitlar) {
  if (kayitlar.length === 0) return 'henüz kayıt yok'

  const zamanlar = kayitlar.map((k) => new Date(k.zaman).getTime())
  const enEski = Math.min(...zamanlar)
  const dk = Math.round((Date.now() - enEski) / 60000)

  if (dk < 1) return 'son 1 dk'
  if (dk < 60) return 'son ' + dk + ' dk'
  const saat = Math.round(dk / 60)
  if (saat < 24) return 'son ' + saat + ' sa'
  return 'son ' + Math.round(saat / 24) + ' gün'
}

export function gorelSure(zamanMs) {
  const farkSn = Math.round((Date.now() - zamanMs) / 1000)
  if (farkSn < 5) return 'az önce'
  if (farkSn < 60) return farkSn + ' sn önce'
  const dk = Math.round(farkSn / 60)
  if (dk < 60) return dk + ' dk önce'
  const saat = Math.round(dk / 60)
  return saat + ' sa önce'
}

// saatMetni, canli akis satirindaki zaman sutunu. Locale argumani ONEMLI:
// dusurursen tarayici diline gore bicim degisir.
export function saatMetni(zaman) {
  return new Date(zaman).toLocaleTimeString('tr-TR')
}

// ipMetni, cevap IP listesini tek hucreye sigdirir; bos ise "-".
export function ipMetni(ipler) {
  return ipler && ipler.length ? ipler.join(', ') : '-'
}

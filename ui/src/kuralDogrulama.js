// kuralDogrulama.js, DNS sorgu kurallari sekmesinin ISTEMCI TARAFI
// dogrulamasi (spec S12.1). Sunucu (kural/dugum.go, kural/dogrula.go)
// AYNI kurallari yine kendi tarafinda uygular ve ASIL KAYNAKTIR -- burasi
// yalnizca kullaniciya YAZARKEN geri bildirim verip Kaydet'i kilitler;
// buradan GECEN bir deger sunucuda YINE reddedilebilir (orn. "grup
// bulunamadi" -- ID'nin KENDISI sunucu tarafinda dogrulanir).
//
// IP/CIDR dogrulamasi KABACA: amac TAMAMEN bozuk bir girdiyi (bosluk,
// harf karisimi) erkenden yakalamak, net.ParseIP/ParseCIDR'in TAM
// davranisini kopyalamak degil.

const IPV4_OKTET = '(25[0-5]|2[0-4]\\d|1\\d\\d|[1-9]?\\d)'
const IPV4_RE = new RegExp(`^${IPV4_OKTET}(\\.${IPV4_OKTET}){3}$`)

function ipv4GecerliMi(s) {
  return IPV4_RE.test(s)
}

function ipv6GecerliMi(s) {
  return s.includes(':') && /^[0-9a-fA-F:]+$/.test(s) && s.split(':').length <= 8
}

function ipGecerliMi(s) {
  return ipv4GecerliMi(s) || ipv6GecerliMi(s)
}

function cidrGecerliMi(s) {
  const parcalar = s.split('/')
  if (parcalar.length !== 2) return false
  const [adres, uzunlukStr] = parcalar
  if (!ipGecerliMi(adres)) return false
  if (!/^\d+$/.test(uzunlukStr)) return false
  const uzunluk = Number(uzunlukStr)
  const azami = adres.includes(':') ? 128 : 32
  return uzunluk >= 0 && uzunluk <= azami
}

// yapragiHatasi, bir RQB kosul YAPRAGININ ({field, operator, value})
// gecersizlik nedenini doner; gecerliyse null.
function yapragiHatasi(d) {
  const deger = String(d.value ?? '').trim()
  switch (d.field) {
    case 'domain':
      if (!deger) return 'alan adı boş olamaz'
      if (['subdomainOf', '=', '!='].includes(d.operator) && (deger.startsWith('*') || deger.startsWith('.'))) {
        return `alan adı "${deger[0]}" ile başlayamaz — alt alan adları için "bu alan adı ve alt alanları" seçeneğini kullan`
      }
      return null
    case 'kategori':
      return deger ? null : 'bir kategori seç'
    case 'platform':
      return deger ? null : 'bir platform seç'
    case 'istemci_ip':
      if (!deger) return 'IP veya ağ adresi boş olamaz'
      if (d.operator === 'inCIDR') return cidrGecerliMi(deger) ? null : `geçersiz CIDR: ${deger}`
      return ipGecerliMi(deger) ? null : `geçersiz IP adresi: ${deger}`
    case 'istemci_ulke':
      return deger ? null : 'bir ülke seç'
    case 'cevap_ulke':
      return deger ? null : 'bir ülke seç'
    case 'grup':
      return deger ? null : 'bir grup seç'
    case 'zaman':
      return deger ? null : 'bir zaman planı seç'
    default:
      return null
  }
}

// kosulHatasi, bir RQB kosul AGACININ (dugum: {combinator, rules} ya da
// yaprak: {field, operator, value}) ilk gecersizlik nedenini doner.
// kok=true iken BOS bir grup GECERLI sayilir (sunucudaki ayni kural,
// kural/dugum.go:297-306) -- "hicbir sorguyla eslesmez" demek, HATA
// degil; bu durum ayri bir UYARI olarak gosterilir (bkz. kosulBosMu).
export function kosulHatasi(dugum, kok = true) {
  if (!dugum) return null
  if (Array.isArray(dugum.rules)) {
    if (dugum.rules.length === 0) {
      return kok ? null : 'boş alt grup (koşul ekleyin ya da grubu silin)'
    }
    for (const alt of dugum.rules) {
      const hata = kosulHatasi(alt, false)
      if (hata) return hata
    }
    return null
  }
  return yapragiHatasi(dugum)
}

// kosulBosMu, kok kosul agacinin HIC kosul icermedigini (dolayisiyla
// kuralin hicbir sorguyla eslesmeyecegini) soyler.
export function kosulBosMu(dugum) {
  return !dugum || !Array.isArray(dugum.rules) || dugum.rules.length === 0
}

// kuralHatasi, bir kuralin (ad, aksiyon/hedef_id, kosul agaci) ilk
// gecersizlik nedenini doner; gecerliyse null.
export function kuralHatasi(kural, yonlendirmeler = []) {
  if (!String(kural.ad ?? '').trim()) return 'kural adı boş olamaz'
  if (kural.aksiyon === 'yonlendir') {
    const hedefVarMi = yonlendirmeler.some((y) => y.id === kural.hedef_id)
    if (!hedefVarMi) return 'yönlendirme hedefi seçilmeli'
  }
  return kosulHatasi(kural.kosul, true)
}

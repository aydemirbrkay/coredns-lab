import { useEffect, useRef } from 'react'

import { ULKELER, bayrak } from '../ulke.js'

// Ulke alanlarinin ipuclari (spec GeoIP S2.8): NOT tuzagini da anlatir --
// sunucu "degil" altindaki ulke kosulunu zaten reddediyor (S5 not 3).
const CEVAP_ULKE_IPUCU =
  "Yanıt geldikten sonra değerlendirilir: IP'lerden herhangi biri bu ülkedeyse eşleşir. " +
  "Ülkesi bilinmeyen yanıtlar (IP içermeyen, yerel IP) hiçbir ülke koşuluyla eşleşmez. " +
  "'değil' grubunda kullanılamaz; bunun yerine 'eşit değil' seç."
const ISTEMCI_ULKE_IPUCU =
  'Yerel ağdaki cihazların ülkesi yoktur: bu alan yalnızca internetten gelen sorgularda eşleşir. ' +
  "'değil' grubunda kullanılamaz; bunun yerine 'eşit değil' seç."

// KosulDegerKutusu, react-querybuilder'in OZEL deger duzenleyicisi
// (controlElements.valueEditor). Eski KuralKutusu.jsx'teki degerKutusu
// fonksiyonunun AYNI davranisi, RQB'ye tasinmis hali: kategori/platform
// katalogdan acilir liste, istemci_ip operatore gore CIDR/duz-IP,
// istemci_ulke/cevap_ulke ulke listesi (ipucuyla), grup/zaman ID'li acilir
// liste, digerleri serbest metin.
export default function KosulDegerKutusu({ field, operator, value, handleOnChange, kategoriler, platformlar, gruplar = [], planlar = [] }) {
  const oncekiOperatorRef = useRef(operator)

  // Operator degisince eski deger yeni operatorle BICIMSEL olarak
  // GECERSIZSE temizlenir -- DONUSTURULMEZ (spec S12.1, S5.2.3):
  // kullanicinin yazmadigi bir degeri sessizce kabul ettirmemek icin.
  useEffect(() => {
    if (oncekiOperatorRef.current === operator) return
    if (field === 'istemci_ip') {
      const yeniCIDRBekliyor = operator === 'inCIDR'
      const eskiDegerCIDRGibi = String(value ?? '').includes('/')
      if (yeniCIDRBekliyor !== eskiDegerCIDRGibi && value) {
        handleOnChange('')
      }
    }
    oncekiOperatorRef.current = operator
  }, [operator, field, value, handleOnChange])

  if (field === 'kategori' || field === 'platform') {
    const secenekler = field === 'kategori' ? kategoriler : platformlar
    return (
      <span className="kosul-deger-kutusu">
        <select
          value={value ?? ''}
          aria-label="Değer"
          onChange={(e) => handleOnChange(e.target.value)}
        >
          {/* DAIMA tam olarak bir "bos deger" secenegi: value=""
              secenek LISTESINDE yoksa tarayici secili GORUNTUYU
              ilk GERCEK secenege dusuruyordu, ama value STATE'te
              hala "" kaliyordu -- kullanici "sosyal_medya" secili
              SANIYOR, kaydedince kosul BOS deger tasiyordu (bulgu Ö5).
              disabled: kullanici bunu GERI secemez, yalnizca
              baslangic/sifirlanmis durumu temsil eder. */}
          <option value="" disabled>{secenekler.length === 0 ? '(katalog boş)' : 'seçin…'}</option>
          {secenekler.map((d) => <option key={d} value={d}>{d}</option>)}
        </select>
        {/* != tuzagi: katalogda kaydi OLMAYAN alan adlari da yakalanir
            (spec S5.2.2) -- engelleyici degil, yalnizca uyari. */}
        {operator === '!=' && (
          <span
            className="kova kosul-uyari"
            data-ne="Bu koşul, katalogda kaydı olmayan alan adlarını da yakalar. Tek başına kullanma; bir 'eşittir' ya da 'alan adı' koşuluyla birlikte kullan."
          >⚠</span>
        )}
      </span>
    )
  }

  if (field === 'grup' || field === 'zaman') {
    // Deger ID'dir; secenek etiketi grubun/planin adi. Liste bossa uyari:
    // once ilgili sekmeden olusturulmali.
    const secenekler = field === 'grup' ? gruplar : planlar
    return (
      <span className="kosul-deger-kutusu">
        <select value={String(value ?? '')} aria-label="Değer" onChange={(e) => handleOnChange(e.target.value)}>
          <option value="">{field === 'grup' ? '— grup seç —' : '— plan seç —'}</option>
          {secenekler.map((s) => <option key={s.id} value={String(s.id)}>{s.ad}</option>)}
        </select>
        {secenekler.length === 0 && (
          <span
            className="kova kosul-uyari"
            data-ne={field === 'grup'
              ? 'Henüz grup yok: önce Gruplar sekmesinden oluştur.'
              : 'Henüz zaman planı yok: önce Zaman planları sekmesinden oluştur.'}
          >⚠</span>
        )}
      </span>
    )
  }

  if (field === 'istemci_ulke' || field === 'cevap_ulke') {
    // Sunucu degeri kucuk harfle saklar ("de"); liste BUYUK harf kod tutar.
    return (
      <span className="kosul-deger-kutusu">
        <select
          value={String(value ?? '').toUpperCase()}
          aria-label="Değer"
          onChange={(e) => handleOnChange(e.target.value)}
        >
          <option value="">— ülke seç —</option>
          {ULKELER.map(({ kod, ad }) => (
            <option key={kod} value={kod}>{bayrak(kod)} {ad} ({kod})</option>
          ))}
        </select>
        <span className="kova" data-ne={field === 'cevap_ulke' ? CEVAP_ULKE_IPUCU : ISTEMCI_ULKE_IPUCU}>ⓘ</span>
      </span>
    )
  }

  if (field === 'istemci_ip') {
    const yerTutucu = operator === 'inCIDR' ? 'örn. 10.38.0.0/24' : 'örn. 10.38.0.14'
    return (
      <input
        type="text"
        value={value ?? ''}
        placeholder={yerTutucu}
        aria-label="Değer"
        onChange={(e) => handleOnChange(e.target.value)}
      />
    )
  }

  // domain (varsayilan alan)
  return (
    <span className="kosul-deger-kutusu">
      <input
        type="text"
        value={value ?? ''}
        placeholder="örn. instagram.com"
        aria-label="Değer"
        onChange={(e) => handleOnChange(e.target.value)}
      />
      {/* Akilli Hibrit Esleme ipucu (spec S0.6, S5.2.1.1): davranisi
          ACIKLAYAN bir bilgi notu, hata mesaji DEGIL -- POST hicbir
          degeri bu operator icin reddetmez. */}
      {operator === 'subdomainOf' && (
        <span
          className="kova"
          data-ne="Alan adı yazarsanız (instagram.com), yalnızca bu ad ve alt alanları engellenir. Yalnızca kelime yazarsanız (instagram), bu kelimenin geçtiği TÜM alan adları — uzantısı ne olursa olsun — engellenir."
        >ⓘ</span>
      )}
    </span>
  )
}

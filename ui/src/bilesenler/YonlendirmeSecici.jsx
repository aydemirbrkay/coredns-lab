import { useState } from 'react'

// YonlendirmeSecici, "yönlendir" aksiyonu secilince kural satirinda
// beliren adres defteri acilir listesi. "+ yeni adres..." secilince
// AYRI BIR MODAL ACMADAN ayni satirda iki alana donusur (spec S12.1).
//
// Ayri bir "adresleri yonet" ekrani YOK: Kaydet sirasinda hicbir
// kuralin isaret etmedigi adres govdeye hic girmez (spec S3.4).
export default function YonlendirmeSecici({ yonlendirmeler, seciliID, onSecildi, onYeniEklendi }) {
  const [yeniModu, setYeniModu] = useState(false)
  const [taslakAd, setTaslakAd] = useState('')
  const [taslakHedef, setTaslakHedef] = useState('')

  const eklemeyiTamamla = () => {
    if (!taslakAd.trim() || !taslakHedef.trim()) return
    // id atamasi PARENT'a (DnsKurallariSekmesi) ait: orada listedeki en
    // buyuk id DEGIL, bu OTURUMDA GORULEN en buyuk id tutuluyor -- silinen
    // bir adresin id'si yeniden kullanilmasin (bulgu Ö3). onYeniEklendi
    // atadigi id'yi SENKRON doner.
    const yeniId = onYeniEklendi({ ad: taslakAd.trim(), hedef: taslakHedef.trim() })
    onSecildi(yeniId)
    setYeniModu(false)
    setTaslakAd('')
    setTaslakHedef('')
  }

  if (yeniModu) {
    return (
      <span className="yonlendirme-yeni">
        <input
          type="text" placeholder="Ad (örn. Uyarı sayfası)" autoComplete="off"
          aria-label="Yeni yönlendirme adı"
          value={taslakAd} onChange={(e) => setTaslakAd(e.target.value)}
        />
        <input
          type="text" placeholder="10.38.0.1 ya da intersys.local" autoComplete="off"
          aria-label="Yeni yönlendirme hedefi"
          value={taslakHedef} onChange={(e) => setTaslakHedef(e.target.value)}
        />
        <button type="button" disabled={!taslakAd.trim() || !taslakHedef.trim()} onClick={eklemeyiTamamla}>
          Ekle
        </button>
        <button
          type="button" className="ghost"
          onClick={() => { setYeniModu(false); setTaslakAd(''); setTaslakHedef('') }}
        >Vazgeç</button>
      </span>
    )
  }

  return (
    <span className="yonlendirme-secici">
      <select
        value={seciliID || ''}
        aria-label="Yönlendirme hedefi"
        onChange={(e) => {
          if (e.target.value === '__yeni__') { setYeniModu(true); return }
          onSecildi(Number(e.target.value))
        }}
      >
        <option value="">— hedef seç —</option>
        {yonlendirmeler.map((y) => (
          <option key={y.id} value={y.id}>{y.ad}</option>
        ))}
        <option value="__yeni__">+ yeni adres…</option>
      </select>
      <span className="kova" data-ne="Kullanılmayan adresler kaydedince silinir.">ⓘ</span>
    </span>
  )
}

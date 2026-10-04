import { Fragment, useEffect, useRef, useState } from 'react'

import { alanUlkeleriGetir, ulkeAlanlariGetir, ulkeDagilimiGetir } from '../uclar.js'
import { bayrak, ulkeAdi } from '../ulke.js'

// UlkeDagilimi, son 7 gunde her ulkeye cozulen alan adi sayisi (Redis'teki
// ogrenilmis harita, spec GeoIP S2.7). Karar yolunda kullanilmaz; yalnizca
// "hangi siteler nerede barinıyor" gostergesi. Kendi verisini kendisi ceker.
const TAZELEME_MS = 30000

export default function UlkeDagilimi() {
  const [dagilim, setDagilim] = useState([])
  const [acik, setAcik] = useState(null)
  const [alanlar, setAlanlar] = useState([])
  const [aranan, setAranan] = useState('')
  const [aramaSonucu, setAramaSonucu] = useState(null)
  // sonIstekRef, ulkeSec'in HANGI isteginin EN SON gonderildigini tutar.
  // Bir ulkeye tiklayip yanit gelmeden BASKA bir ulkeye tiklamak (ya da
  // ayni ulkeyi kapatip hizlica baskasini acmak) ESKI isteği yarista
  // birakir -- yanit GECIKMIS olabilir ve acikta artik BASKA bir ulke
  // varken ESKI ulkenin alanlarini yazabilirdi.
  const sonIstekRef = useRef(0)

  useEffect(() => {
    let iptal = false
    const yukle = async () => {
      const d = await ulkeDagilimiGetir()
      if (!iptal) setDagilim(d)
    }
    yukle()
    const zamanlayici = setInterval(yukle, TAZELEME_MS)
    return () => {
      iptal = true
      clearInterval(zamanlayici)
    }
  }, [])

  const ulkeSec = async (kod) => {
    if (acik === kod) {
      setAcik(null)
      return
    }
    setAcik(kod)
    const buIstek = ++sonIstekRef.current
    const a = await ulkeAlanlariGetir(kod)
    if (sonIstekRef.current !== buIstek) return // daha yeni bir istek var, bu yanit ESKI
    setAlanlar(a)
  }

  const ara = async (e) => {
    e.preventDefault()
    const alan = aranan.trim()
    setAramaSonucu(alan ? await alanUlkeleriGetir(alan) : null)
  }

  return (
    <section className="panelbox">
      <div className="panelbox-head">
        <h2>Ülke dağılımı</h2>
        <form className="head-araclar ulke-arama" onSubmit={ara}>
          <input
            type="search" value={aranan} placeholder="alan adı → ülkeler"
            aria-label="Alan adının ülkelerini ara"
            onChange={(e) => setAranan(e.target.value)}
          />
          <span
            className="kova"
            data-ne="Son 7 günde her ülkeye çözülen farklı alan adı sayısı. Kural kararlarında kullanılmaz; kararlar her sorgunun kendi yanıtına göre verilir."
          >son 7 gün</span>
        </form>
      </div>

      {aramaSonucu && (
        <p className="empty-metin" id="alan-ulke-sonuc">
          {aramaSonucu.alan}:{' '}
          {aramaSonucu.ulkeler.length
            ? aramaSonucu.ulkeler.map((k) => `${bayrak(k)} ${ulkeAdi(k)}`).join(', ')
            : 'henüz görülmedi'}
        </p>
      )}

      <div className="tablewrap">
        <table className="grid">
          <thead>
            <tr>
              <th>Ülke</th>
              <th className="num">Alan adı</th>
            </tr>
          </thead>
          <tbody id="ulke-dagilim">
            {dagilim.length === 0 ? (
              <tr className="bos"><td colSpan={2}>Henüz ülke bilgisi yok.</td></tr>
            ) : (
              dagilim.map(({ ulke, alan_sayisi: alanSayisi }) => (
                <Fragment key={ulke}>
                  <tr>
                    <td>
                      {/* tr onClick yerine GERCEK bir buton: klavyeyle
                          (Tab + Enter/Boşluk) erisilebilir, tr kendisi
                          odaklanabilir/etkinlestirilebilir degil. */}
                      <button
                        type="button" className="ulke-satir-ac"
                        aria-expanded={acik === ulke}
                        onClick={() => ulkeSec(ulke)}
                      >{bayrak(ulke)} {ulkeAdi(ulke)} <span className="kova">{ulke}</span></button>
                    </td>
                    <td className="num">{alanSayisi}</td>
                  </tr>
                  {acik === ulke && (
                    <tr>
                      <td colSpan={2}>
                        <ul className="ulke-alanlari">
                          {alanlar.map((a) => <li key={a}>{a}</li>)}
                        </ul>
                      </td>
                    </tr>
                  )}
                </Fragment>
              ))
            )}
          </tbody>
        </table>
      </div>
    </section>
  )
}

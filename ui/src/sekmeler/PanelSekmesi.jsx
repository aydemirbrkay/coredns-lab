import { useRef } from 'react'

import CanliAkisTablosu from '../bilesenler/CanliAkisTablosu.jsx'
import CihazlarTablosu from '../bilesenler/CihazlarTablosu.jsx'
import OzetKartlari from '../bilesenler/OzetKartlari.jsx'
import UlkeDagilimi from '../bilesenler/UlkeDagilimi.jsx'

export default function PanelSekmesi({
  gorunenKayitlar,
  toplam,
  sureMetni,
  aktifCihazSayisi,
  cihazOzetleri,
  seciliCihaz,
  onTemizle,
  gizli = false,
}) {
  const cihazlarRef = useRef(null)

  // cihazlaraGit, Cihazlar bolumune kaydirir ve kisaca vurgular.
  //
  // IMPERATIF kalmak ZORUNDA: 'vurgu' sinifini kaldirip hemen geri eklemek
  // CSS animasyonunu yeniden tetiklemiyor, cunku tarayici iki degisikligi
  // tek frame'de birlestiriyor. Aradaki offsetWidth okumasi bilerek
  // yapilan bir reflow -- React state ile bu zincir kurulamaz.
  const cihazlaraGit = () => {
    const bolum = cihazlarRef.current
    if (!bolum) return
    bolum.scrollIntoView({ behavior: 'smooth', block: 'start' })
    bolum.classList.remove('vurgu')
    void bolum.offsetWidth // reflow: animasyonu yeniden tetikler
    bolum.classList.add('vurgu')
  }

  return (
    <main id="tab-panel" className="tabpane" role="tabpanel" aria-labelledby="tab-panel-dugme" hidden={gizli}>

      <OzetKartlari
        toplam={toplam}
        sureMetni={sureMetni}
        aktifCihazSayisi={aktifCihazSayisi}
        onAktifTiklandi={cihazlaraGit}
      />

      {/* OLU BOLUM: zaman serisi grafigi icin veri kaynagi yok. */}
      <section className="panelbox">
        <div className="panelbox-head">
          <h2>Zaman içinde sorgu</h2>
          <div className="head-araclar">
            <span className="kova" id="kova-bilgi"></span>
            <label className="range">
              Pencere
              <select id="range" defaultValue="24h">
                <option value="1h">Son 1 saat</option>
                <option value="6h">Son 6 saat</option>
                <option value="24h">Son 24 saat</option>
                <option value="168h">Son 7 gün</option>
              </select>
            </label>
          </div>
        </div>
        <div id="chart" className="chart"></div>
      </section>

      {/* OLU BOLUM: siralama icin toplu sorgu ucu yok. */}
      <section className="panelbox">
        <div className="panelbox-head">
          <h2>En çok sorulan alan adları</h2>
          <button id="td-yenile" className="ghost">Yenile</button>
        </div>
        <div id="topdomains" className="topdomains"></div>
      </section>

      <CanliAkisTablosu
        kayitlar={gorunenKayitlar}
        seciliCihaz={seciliCihaz}
        onTemizle={onTemizle}
      />

      <UlkeDagilimi />

      <CihazlarTablosu ref={cihazlarRef} cihazlar={cihazOzetleri} />

      {/* OLU BOLUM: kayit boru hatti telemetrisi su an uretilmiyor. */}
      <section className="panelbox" id="sistem-bolum">
        <div className="panelbox-head">
          <h2>Sistem durumu</h2>
          <span className="kova" data-ne="Kayıtların DNS'ten OpenObserve'e giden yolunun sağlığı. Düşen veya başarısız sayısı sıfırdan büyükse kayıt kaybı var demektir; kuyruklanan kayıp DEĞİL (OpenObserve dönünce gönderilir).">kayıt boru hattı sağlığı</span>
        </div>
        <div id="sistem-uyari" className="sistem-uyari" role="alert" hidden></div>
        <div id="sistem" className="sistem-grid"></div>
      </section>

    </main>
  )
}

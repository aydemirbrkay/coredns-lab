// OLU SEKME: bugun de bos, arkasinda endpoint yok. Markup index.html'den
// birebir tasindi ki React'e geciste panelin gorunumu hic degismesin.
// Sekmenin actigi iki diyalog (zp-tekil-kutu, zp-birlesik-kutu) da olu;
// onlar OluDiyaloglar.jsx icinde.
export default function ZamanPlanlariSekmesi() {
  return (
    <main id="tab-zaman-planlari" className="tabpane" role="tabpanel" aria-labelledby="tab-zaman-planlari-dugme">
      <div className="panelbox">
        <div className="panelbox-head">
          <h2>Zaman planları</h2>
          <button type="button" id="zp-yeni-tekil" className="ghost">+ Yeni tekil plan</button>
          <button type="button" id="zp-yeni-birlesik" className="ghost">+ Yeni birleşik plan</button>
        </div>
        <div className="tablewrap">
          <table className="grid">
            <thead><tr><th>İsim</th><th>Tür</th><th>İçerik</th><th></th></tr></thead>
            <tbody id="zp-liste"></tbody>
          </table>
        </div>
      </div>
    </main>
  )
}

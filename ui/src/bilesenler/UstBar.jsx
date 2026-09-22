// UstBar, sayfanin ust seridi: marka, cihaz secici, baglanti rozeti ve
// (backend'i olmayan) kullanici dugmeleri.
//
// Cihaz secicisi CONTROLLED. app.js'teki "kume degismediyse DOM'a dokunma"
// guard'i (app.js:152-153) burada YOK ve olmamali: o guard'in amaci her
// saniye innerHTML yeniden yazilinca secimin ve odagin bozulmasini
// engellemekti. Controlled <select> bunu bedavaya veriyor.
export default function UstBar({ cihazlar, seciliCihaz, onCihazDegisti, baglantiDurumu }) {
  const rozetMetni = {
    baglaniyor: 'bağlanıyor…',
    acik: 'canlı',
    kopuk: 'bağlantı yok',
  }[baglantiDurumu]

  return (
    <header className="topbar">
      <div className="brand">
        <span className="dot"></span>
        <h1>coredns-lab</h1>
      </div>
      <div className="topbar-right">
        <label className="range">
          Cihaz
          <select
            id="cihaz"
            value={seciliCihaz}
            onChange={(e) => onCihazDegisti(e.target.value)}
          >
            <option value="">tüm cihazlar</option>
            {cihazlar.map((cihaz) => (
              <option key={cihaz} value={cihaz}>{cihaz}</option>
            ))}
          </select>
        </label>
        <span id="conn" className="conn" data-state={baglantiDurumu}>{rozetMetni}</span>
        {/* Auth katmani yok: bu uc eleman eski panelde de oluydu. */}
        <span className="kullanici">
          <span id="kim">–</span>
          <button id="parola-ac" className="ghost">Parola</button>
          <button id="cikis" className="ghost">Çıkış</button>
        </span>
      </div>
    </header>
  )
}

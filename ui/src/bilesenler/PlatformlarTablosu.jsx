// PlatformlarTablosu, secili kategorideki platformlar.
//
// Iki farkli "bos" durumu var ve BIRBIRINDEN FARKLI goruntuleniyor --
// app.js'te de oyleydi:
//
//   katalog tamamen bos  -> secici ve govde TAMAMEN bos (app.js:378-379)
//   katalog dolu ama secili kategoride platform yok -> "Platform yok."
//     satiri (app.js:447)
export default function PlatformlarTablosu({
  kategoriler,
  seciliKategori,
  onKategoriDegisti,
  platformlar,
  katalogBos,
}) {
  return (
    <section className="panelbox">
      <div className="panelbox-head">
        <h2>Platformlar</h2>
        <label className="range">
          Kategori
          <select
            id="kat-secim"
            value={seciliKategori}
            onChange={(e) => onKategoriDegisti(e.target.value)}
          >
            {kategoriler.map((kategori) => (
              <option key={kategori} value={kategori}>{kategori}</option>
            ))}
          </select>
        </label>
      </div>
      <div className="tablewrap">
        <table className="grid">
          <thead>
            <tr>
              <th>Platform</th>
              <th>Aksiyon</th>
            </tr>
          </thead>
          <tbody id="kat-servisler">
            {katalogBos ? null : platformlar.length === 0 ? (
              <tr className="bos"><td colSpan={2}>Platform yok.</td></tr>
            ) : (
              platformlar.map((platform) => (
                <tr key={platform}>
                  <td>{platform}</td>
                  <td>-</td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>
    </section>
  )
}

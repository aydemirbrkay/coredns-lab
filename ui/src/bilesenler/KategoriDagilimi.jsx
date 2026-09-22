// KategoriDagilimi, katalogdaki kayitlarin kategoriye gore dagilimi.
// Kural motoru henuz olmadigi icin "Kural" sutunu "-" (app.js:370).
//
// dagilim: [{ kategori, alanSayisi }] -- alan adi sayisina gore AZALAN
// sirali gelir (siralama App'te yapiliyor, bkz. useMemo).
export default function KategoriDagilimi({ dagilim, toplamMetni, onGoruntule }) {
  return (
    <section className="panelbox">
      <div className="panelbox-head">
        <h2>Kategori dağılımı</h2>
        <div className="head-araclar">
          <span className="kova" id="kat-toplam">{toplamMetni}</span>
          {/* Olu dugme: kategori olusturma diyalogunun backend'i yok. */}
          <button id="kategori-yeni-ac" className="ghost">New</button>
        </div>
      </div>
      <div className="tablewrap">
        <table className="grid">
          <thead>
            <tr>
              <th>Kategori</th>
              <th className="num">Alan adı</th>
              <th>Kural</th>
              <th></th>
            </tr>
          </thead>
          <tbody id="kat-dagilim">
            {dagilim.length === 0 ? (
              <tr className="bos"><td colSpan={4}>Katalogda kayıt yok.</td></tr>
            ) : (
              dagilim.map(({ kategori, alanSayisi }) => (
                <tr key={kategori}>
                  <td>{kategori}</td>
                  <td className="num">{alanSayisi}</td>
                  <td>-</td>
                  <td>
                    <button
                      type="button"
                      className="ghost"
                      onClick={() => onGoruntule(kategori)}
                    >Görüntüle</button>
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>
    </section>
  )
}

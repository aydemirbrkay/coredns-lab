import { ipMetni, saatMetni } from '../bicim.js'

// CanliAkisTablosu, zincirden gecen sorgularin 11 sutunluk tablosu.
// Ulke / Sure / Karar sutunlari icin henuz veri yok; uydurma deger yerine
// "-" basiliyor (app.js:203-205).
//
// key olarak index KULLANILIYOR ve bu dogru: kayitlarin stabil bir id'si
// yok ve liste her tick'te bastan geliyor -- kayan bir log penceresi.
export default function CanliAkisTablosu({ kayitlar, seciliCihaz, onTemizle }) {
  return (
    <section className="panelbox">
      <div className="panelbox-head">
        <h2>Canlı akış</h2>
        <button id="temizle" className="ghost" onClick={onTemizle}>Temizle</button>
      </div>
      <div className="tablewrap uzun">
        <table className="grid">
          <thead>
            <tr>
              <th>Zaman</th>
              <th>Cihaz</th>
              <th>Tip</th>
              <th>Alan adı</th>
              <th>Kategori</th>
              <th>Platform</th>
              <th>Sonuç</th>
              <th>Cevap IP</th>
              <th>Ülke</th>
              <th className="num">Süre</th>
              <th>Karar</th>
            </tr>
          </thead>
          <tbody id="canli">
            {kayitlar.length === 0 ? (
              <tr className="bos">
                <td colSpan={11}>
                  {seciliCihaz
                    ? 'Seçili cihazdan sorgu yok.'
                    : 'Sorgu bekleniyor… Telefondan veya bu bilgisayardan bir site aç.'}
                </td>
              </tr>
            ) : (
              kayitlar.map((k, i) => (
                <tr key={i}>
                  <td>{saatMetni(k.zaman)}</td>
                  <td>{k.cihaz}</td>
                  <td>{k.tip}</td>
                  <td>{k.alan}</td>
                  <td>{k.kategori}</td>
                  <td>{k.platform}</td>
                  <td>{k.sonuc}</td>
                  <td>{ipMetni(k.ipler)}</td>
                  <td>-</td>
                  <td className="num">-</td>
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

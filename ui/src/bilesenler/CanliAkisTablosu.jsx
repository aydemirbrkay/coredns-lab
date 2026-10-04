import { ipMetni, saatMetni } from '../bicim.js'
import { ulkeMetni } from '../ulke.js'

// KARAR_ETIKET, sorgukaydi'nin canli kayda yazdigi kararin (internal/karar
// sabitleri) panel karsiligi. Kural motoru "yonlendir"i "deny" olarak
// kaydeder (kural.KayitAksiyonu). Renkler style.css'teki .etiket.<karar>.
const KARAR_ETIKET = { allow: 'izin', block: 'engel', deny: 'yönlendi' }

// CanliAkisTablosu, zincirden gecen sorgularin 12 sutunluk tablosu.
// Sure sutunu icin henuz veri yok; uydurma deger yerine "-"
// basiliyor (app.js:203-205). Karar kural motorundan geliyor.
//
// Kural sutunu: redis.CanliKayit.KuralID (kural/kural.go'daki eslesen
// kuralin ID'si, strconv.Itoa ile dizgiye cevrilmis) -- HICBIR kural
// eslesmediyse (varsayilan izin) bos gelir, "-" basilir. Sadece ID
// gosterilir, AD degil: canli akis kuralin ADINI tasimiyor ve bunu
// cozmek icin bu bilesene TUM profili tasimak (Gorev 9'un kapsaminin
// disinda bir mimari degisiklik) gerekirdi.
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
              <th>Kural</th>
            </tr>
          </thead>
          <tbody id="canli">
            {kayitlar.length === 0 ? (
              <tr className="bos">
                <td colSpan={12}>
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
                  <td>{ulkeMetni(k.ulke)}</td>
                  <td className="num">-</td>
                  <td>
                    {KARAR_ETIKET[k.karar]
                      ? <span className={`etiket ${k.karar}`}>{KARAR_ETIKET[k.karar]}</span>
                      : '-'}
                  </td>
                  <td>{k.kural_id ? `#${k.kural_id}` : '-'}</td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>
    </section>
  )
}

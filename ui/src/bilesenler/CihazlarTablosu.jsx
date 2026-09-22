import { forwardRef } from 'react'

import { gorelSure } from '../bicim.js'

// CihazlarTablosu, "Cihazlar" bolumu. Satirlar canli akistan turetiliyor;
// cihaz isimlerini tutan bir depo olmadigi icin "Ad" sutunu "-".
//
// ref, "Aktif cihaz" kartindan buraya kaydirip vurgulamak icin disaridan
// veriliyor (bkz. PanelSekmesi).
const CihazlarTablosu = forwardRef(function CihazlarTablosu({ cihazlar }, ref) {
  return (
    <section className="panelbox" id="cihazlar-bolum" ref={ref}>
      <div className="panelbox-head">
        <h2>Cihazlar</h2>
        <span className="kova">sunucunun kendi sorguları listede yok</span>
      </div>
      <p className="kova">Bir cihaz şifreli DNS (DoH/DoT, "Özel DNS") kullanıyorsa sorguları bu panele hiç ulaşmaz ve
        burada görünmez — cihaz listede yok ya da az sorgulu görünmesi, o cihazın internete girmediği anlamına gelmez.</p>
      <div className="tablewrap">
        <table className="grid">
          <thead>
            <tr><th>Durum</th><th>İstemci IP</th><th>Ad</th><th className="num">Sorgu</th><th>Son görülme</th><th></th></tr>
          </thead>
          <tbody id="cihazlar">
            {cihazlar.length === 0 ? (
              <tr className="bos"><td colSpan={6}>Henüz cihaz görülmedi.</td></tr>
            ) : (
              cihazlar.map(({ cihaz, sayi, sonZaman, aktif }) => (
                <tr key={cihaz}>
                  <td>
                    <span className="durum" data-state={aktif ? 'aktif' : 'bosta'}>
                      {aktif ? '● aktif' : '○ boşta'}
                    </span>
                  </td>
                  <td>{cihaz}</td>
                  <td>-</td>
                  <td className="num">{sayi}</td>
                  <td>{gorelSure(sonZaman)}</td>
                  <td></td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>
    </section>
  )
})

export default CihazlarTablosu

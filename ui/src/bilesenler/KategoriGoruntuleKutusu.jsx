import { useEffect, useRef } from 'react'

// KategoriGoruntuleKutusu, bir kategorinin platformlarini listeleyen
// diyalog ("Görüntüle" dugmesi acar).
//
// kategori: null -> kapali, string -> acik
export default function KategoriGoruntuleKutusu({ kategori, platformlar, onKapandi }) {
  const kutuRef = useRef(null)

  useEffect(() => {
    if (kategori !== null) kutuRef.current?.showModal()
  }, [kategori])

  return (
    <dialog id="kategori-goruntule-kutu" ref={kutuRef} onClose={onKapandi}>
      <div className="dialog-baslik">
        {/* Baslik kategori adiyla degisiyor; kapaliyken eski panelin
            statik metni "Kategori" idi. */}
        <h2 id="kategori-goruntule-baslik">{kategori ?? 'Kategori'}</h2>
        <button
          type="button"
          className="dialog-kapat"
          id="kategori-goruntule-kapat"
          aria-label="Kapat"
          onClick={() => kutuRef.current?.close()}
        >×</button>
      </div>
      <div className="tablewrap">
        <table className="grid">
          <thead><tr><th>Platform</th><th>Kategori</th></tr></thead>
          <tbody id="kategori-goruntule-platformlar">
            {/* Diyalog hic acilmadiysa govde TAMAMEN bos kalir -- eski
                panelde de oyleydi: tbody yalnizca "Görüntüle"ye basilinca
                doluyordu. Gorunur bir etkisi yok (kapali <dialog>
                display:none) ama DOM'u birebir tutuyor. */}
            {kategori === null ? null : platformlar.length === 0 ? (
              <tr className="bos"><td colSpan={2}>Platform yok.</td></tr>
            ) : (
              platformlar.map((platform) => (
                <tr key={platform}>
                  <td>{platform}</td>
                  <td>{kategori}</td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>
      <div className="dialog-dugmeler">
        <button
          type="button"
          id="kategori-goruntule-vazgec"
          className="ghost"
          onClick={() => kutuRef.current?.close()}
        >Kapat</button>
      </div>
    </dialog>
  )
}

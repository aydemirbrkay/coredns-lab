import { useEffect, useRef } from 'react'

// OnayKutusu, native confirm() yerine kullanilan onay diyalogu; geri
// donusu zor islemler (ornegin canli akisi temizlemek) bunu kullanir.
//
// onay: null  -> kapali
// onay: { mesaj, onOnayla } -> acik
//
// Kapanis yollari ve sonuclari, app.js:85-109 ile ayni:
//   "Onayla"  -> close('onay') -> onOnayla() CALISIR
//   "Vazgeç"  -> close()       -> eylem yok
//   "×"       -> close()       -> eylem yok
//   ESC       -> close()       -> eylem yok
export default function OnayKutusu({ onay, onKapandi }) {
  const kutuRef = useRef(null)

  // En guncel onay'i close handler'inda gorebilmek icin ref'te tutuyoruz:
  // 'close' olayi dinleyicisi bir kez baglaniyor, prop degisimini gormez.
  const onayRef = useRef(onay)
  onayRef.current = onay

  useEffect(() => {
    const kutu = kutuRef.current
    if (!kutu || !onay) return

    // returnValue'yu acikca sifirliyoruz. Guncel tarayicilarda showModal()
    // zaten sifirliyor, ama eski surumlerde onceki kapanistan kalan 'onay'
    // degeri ESC'te yanlislikla eylemi tetikleyebilirdi -- bu tek satir
    // davranisi tarayici surumunden bagimsiz hale getiriyor.
    kutu.returnValue = ''
    kutu.showModal()
  }, [onay])

  const kapaninca = () => {
    const mevcut = onayRef.current
    if (kutuRef.current?.returnValue === 'onay' && mevcut) {
      mevcut.onOnayla()
    }
    onKapandi()
  }

  return (
    <dialog id="onay-kutu" ref={kutuRef} onClose={kapaninca}>
      <div className="dialog-baslik">
        <h2 id="onay-baslik">Emin misin?</h2>
        <button
          type="button"
          className="dialog-kapat"
          id="onay-kapat"
          aria-label="Kapat"
          onClick={() => kutuRef.current?.close()}
        >×</button>
      </div>
      <p id="onay-mesaj">{onay?.mesaj}</p>
      <div className="dialog-dugmeler">
        <button
          type="button"
          id="onay-vazgec"
          className="ghost"
          onClick={() => kutuRef.current?.close()}
        >Vazgeç</button>
        <button
          type="button"
          id="onay-onayla"
          className="tehlike"
          onClick={() => kutuRef.current?.close('onay')}
        >Onayla</button>
      </div>
    </dialog>
  )
}

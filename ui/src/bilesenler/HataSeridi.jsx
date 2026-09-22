// HataSeridi, sayfa ustundeki hata seridi. app.js'teki hataGoster() bir
// kez gosterdikten sonra seridi BIR DAHA GIZLEMIYOR -- bu davranis
// bilincli olarak korunuyor: kullanicinin kacirmamasi gereken bir uyari.
export default function HataSeridi({ mesaj }) {
  return (
    <div id="hata" className="hata" role="alert" hidden={!mesaj}>
      {mesaj}
    </div>
  )
}

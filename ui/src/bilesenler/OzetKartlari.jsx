// OzetKartlari, panelin ust ozet kartlari.
//
// Dort karttan ikisi gercek veriyle besleniyor (Sorgu, Aktif cihaz).
// "Engellenen" ve "Şifreli DNS denemesi" ise BILEREK "–" basiyor: ikisi de
// karar/kategori uretimine dayaniyor, kural motoru henuz yok. kayitlar'dan
// turetmeye calisma -- uydurma sayi gercek olandan kotudur.
export default function OzetKartlari({ toplam, sureMetni, aktifCihazSayisi, onAktifTiklandi }) {
  return (
    <section className="cards" aria-label="Özet metrikler">
      <article className="card">
        <span className="card-label">Sorgu</span>
        <span className="card-value" id="m-total">{toplam}</span>
        <span className="card-note" id="m-range">{sureMetni}</span>
      </article>
      <article className="card">
        <span className="card-label">Engellenen</span>
        <span className="card-value" id="m-blocked">–</span>
        <span className="card-note">karar = block</span>
      </article>
      {/* Sifreli DNS karti: kategori = sifreli_dns olan sorgulari sayar. */}
      <article className="card">
        <span className="card-label">Şifreli DNS denemesi</span>
        <span className="card-value" id="m-bypass">–</span>
        <span className="card-note" data-ne="Cihazın bu ağı atlayıp Cloudflare/Google/Quad9/OpenDNS/AdGuard/NextDNS gibi bir şifreli DNS sağlayıcısına ya da iCloud Özel Aktarma'ya gitmeye çalıştığı sorgular. Kural yazılmasa bile sayılır — burada gördüğün, henüz engellemediğin ama izleyebildiğin bir şey.">kategori = sifreli_dns</span>
      </article>
      <article
        className="card tiklanir"
        id="kart-aktif"
        role="button"
        tabIndex={0}
        title="Cihaz listesine git"
        onClick={onAktifTiklandi}
        onKeyDown={(e) => {
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault()
            onAktifTiklandi()
          }
        }}
      >
        <span className="card-label">Aktif cihaz</span>
        <span className="card-value" id="m-active">{aktifCihazSayisi}</span>
        <span className="card-note" id="m-devices-note">son 5 dakikada sorgu atan</span>
      </article>
    </section>
  )
}

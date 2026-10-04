import KategoriDagilimi from '../bilesenler/KategoriDagilimi.jsx'
import PlatformlarTablosu from '../bilesenler/PlatformlarTablosu.jsx'

export default function SiniflandirmaSekmesi({
  dagilim,
  toplamMetni,
  kategoriler,
  seciliKategori,
  onKategoriDegisti,
  platformlar,
  katalogBos,
  onGoruntule,
  gizli = false,
}) {
  return (
    <main id="tab-siniflandirma" className="tabpane" role="tabpanel" aria-labelledby="tab-siniflandirma-dugme" hidden={gizli}>

      <KategoriDagilimi
        dagilim={dagilim}
        toplamMetni={toplamMetni}
        onGoruntule={onGoruntule}
      />

      <PlatformlarTablosu
        kategoriler={kategoriler}
        seciliKategori={seciliKategori}
        onKategoriDegisti={onKategoriDegisti}
        platformlar={platformlar}
        katalogBos={katalogBos}
      />

      {/* OLU BOLUM: ozellestirilmis filtre (preset) deposu yok. */}
      <section className="panelbox">
        <div className="panelbox-head">
          <h2>Özelleştirilmiş kategori filtreleri</h2>
          <button id="preset-ac" className="ghost">New</button>
        </div>
        <div className="tablewrap">
          <table className="grid">
            <thead>
              <tr><th>İsim</th><th>Taban kategori</th><th className="num">Kullanım</th><th></th></tr>
            </thead>
            <tbody id="preset-listesi"></tbody>
          </table>
        </div>
      </section>

      {/* KALDIRILDI: "Sınıflandırma" bolumu (servis katalogu / meta-rules-dat
          indirme). Arkasinda hicbir uc yok ve yakin planda da yok -- bos
          tablo ve calismayan iki dugmeden ibaretti. Gerektiginde git
          gecmisinden geri alinabilir. */}

    </main>
  )
}

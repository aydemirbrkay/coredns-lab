// SEKMELER, gezinti seridindeki yedi sekmenin tanimi. id/aria-controls
// degerleri eski index.html'dekiyle birebir ayni -- DOM karsilastirmali
// dogrulama bunlara dayaniyor, degistirme.
export const SEKMELER = [
  { anahtar: 'panel', etiket: 'Panel' },
  { anahtar: 'kayitlar', etiket: 'Kayıtlar' },
  { anahtar: 'dns-kurallari', etiket: 'DNS sorgu kuralları' },
  { anahtar: 'siniflandirma', etiket: 'Kategori ve servisler' },
  { anahtar: 'filtreatama', etiket: 'Filtre atama' },
  { anahtar: 'kullanicilar', etiket: 'Kullanıcılar' },
  { anahtar: 'zaman-planlari', etiket: 'Zaman planları' },
]

export default function Sekmeler({ aktif, onSec }) {
  return (
    <nav className="tabs" role="tablist">
      {SEKMELER.map(({ anahtar, etiket }) => (
        <button
          key={anahtar}
          className={anahtar === aktif ? 'tab is-active' : 'tab'}
          data-tab={anahtar}
          role="tab"
          id={`tab-${anahtar}-dugme`}
          aria-selected={anahtar === aktif}
          aria-controls={`tab-${anahtar}`}
          onClick={() => onSec(anahtar)}
        >
          {etiket}
        </button>
      ))}
    </nav>
  )
}

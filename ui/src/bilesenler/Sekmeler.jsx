// SEKMELER, gezinti seridindeki yedi sekmenin tanimi. id/aria-controls
// degerleri eski index.html'dekiyle birebir ayni -- DOM karsilastirmali
// dogrulama bunlara dayaniyor, degistirme.
export const SEKMELER = [
  { anahtar: 'panel', etiket: 'Panel' },
  { anahtar: 'kayitlar', etiket: 'Kayıtlar' },
  { anahtar: 'dns-kurallari', etiket: 'DNS sorgu kuralları' },
  { anahtar: 'siniflandirma', etiket: 'Kategori ve servisler' },
  { anahtar: 'gruplar', etiket: 'Gruplar' },
  { anahtar: 'zaman-planlari', etiket: 'Zaman planları' },
  { anahtar: 'kullanicilar', etiket: 'Kullanıcılar' },
]

// git, ok tuslariyla BASKA bir sekmeye gecer: hem secimi (onSec) hem
// klavye odagini tasir -- standart ARIA "tablist" deseni (otomatik
// etkinlestirme): odak tasindigi sekme HEMEN etkin sekme olur.
function git(yeniIndeks, onSec) {
  const i = ((yeniIndeks % SEKMELER.length) + SEKMELER.length) % SEKMELER.length
  const anahtar = SEKMELER[i].anahtar
  onSec(anahtar)
  document.getElementById(`tab-${anahtar}-dugme`)?.focus()
}

export default function Sekmeler({ aktif, onSec }) {
  const index = SEKMELER.findIndex((s) => s.anahtar === aktif)

  const tusVurusu = (e) => {
    switch (e.key) {
      case 'ArrowRight': e.preventDefault(); git(index + 1, onSec); break
      case 'ArrowLeft': e.preventDefault(); git(index - 1, onSec); break
      case 'Home': e.preventDefault(); git(0, onSec); break
      case 'End': e.preventDefault(); git(SEKMELER.length - 1, onSec); break
      default: break
    }
  }

  return (
    <nav className="tabs" role="tablist" onKeyDown={tusVurusu}>
      {SEKMELER.map(({ anahtar, etiket }) => (
        <button
          key={anahtar}
          className={anahtar === aktif ? 'tab is-active' : 'tab'}
          data-tab={anahtar}
          role="tab"
          id={`tab-${anahtar}-dugme`}
          aria-selected={anahtar === aktif}
          aria-controls={`tab-${anahtar}`}
          // Gezinme tuslari (roving tabindex): Tab tuşu tablist'e TEK
          // durakta girer/cikar, ok tuslari sekmeler ARASINDA gezer.
          tabIndex={anahtar === aktif ? 0 : -1}
          onClick={() => onSec(anahtar)}
        >
          {etiket}
        </button>
      ))}
    </nav>
  )
}

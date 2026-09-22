import { useEffect } from 'react'

// useIpucu, app.js'teki ipucuKur()'u birebir tasir. Yeniden YAZILMADI,
// tasindi -- iki sebeple:
//
//  1) Desen document-seviyesi delegation + closest('[data-ne]'). Ipuclari
//     <dialog> icinde de var; per-element handler'a cevirmek click'teki
//     preventDefault'u ve dokunmatik fallback'i degistirirdi.
//
//  2) KRITIK SIRALAMA: goster() once kutu.hidden = false yapiyor, sonra
//     AYNI senkron tick'te offsetWidth/offsetHeight okuyor. Bu olcum
//     gorunur olmayan bir elemanda 0 doner. hidden'i React state'ine
//     baglarsak yazim batch'lenir, olcum eski degerle yapilir ve ipucu
//     yanlis yere konumlanir. Bu yuzden hidden ve style.left/top ref
//     uzerinden IMPERATIF set ediliyor; React bu dugumu hic render
//     etmiyor, dolayisiyla cakisma da olmuyor.
export function useIpucu(kutuRef) {
  useEffect(() => {
    const kutu = kutuRef.current
    if (!kutu) return

    const goster = (hedef) => {
      kutu.textContent = hedef.dataset.ne
      kutu.hidden = false

      const k = hedef.getBoundingClientRect()
      kutu.style.left = Math.min(k.left, window.innerWidth - kutu.offsetWidth - 12) + 'px'
      kutu.style.top = (k.bottom + 6 + kutu.offsetHeight > window.innerHeight)
        ? (k.top - kutu.offsetHeight - 6) + 'px'
        : (k.bottom + 6) + 'px'
    }
    const gizle = () => { kutu.hidden = true }

    const uzerine = (e) => {
      const hedef = e.target.closest('[data-ne]')
      if (hedef) goster(hedef)
    }
    const disina = (e) => {
      if (e.target.closest('[data-ne]')) gizle()
    }
    // Dokunmatik ekranda mouseover tetiklenmez: tiklama ve klavye odagi da acsin.
    const tikla = (e) => {
      const hedef = e.target.closest('[data-ne]')
      if (hedef) {
        e.preventDefault()
        kutu.hidden ? goster(hedef) : gizle()
      } else {
        gizle()
      }
    }
    const odaklan = (e) => {
      const hedef = e.target.closest('[data-ne]')
      if (hedef) goster(hedef)
    }
    const odakBirak = (e) => {
      if (e.target.closest('[data-ne]')) gizle()
    }
    const tusla = (e) => {
      if (e.key === 'Escape') gizle()
    }

    document.addEventListener('mouseover', uzerine)
    document.addEventListener('mouseout', disina)
    document.addEventListener('click', tikla)
    document.addEventListener('focusin', odaklan)
    document.addEventListener('focusout', odakBirak)
    document.addEventListener('keydown', tusla)

    return () => {
      document.removeEventListener('mouseover', uzerine)
      document.removeEventListener('mouseout', disina)
      document.removeEventListener('click', tikla)
      document.removeEventListener('focusin', odaklan)
      document.removeEventListener('focusout', odakBirak)
      document.removeEventListener('keydown', tusla)
    }
  }, [kutuRef])
}

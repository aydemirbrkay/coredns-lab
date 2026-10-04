import { useCallback, useEffect, useId, useRef, useState } from 'react'

import RedisErisilemezMesaji from '../bilesenler/RedisErisilemezMesaji.jsx'
import { RedisErisilemezHata, planlariGetir, planlariKaydet } from '../uclar.js'

// GUNLER, panel kisaltmasi -> ad. Go tarafi (kural/zaman.go) ayni
// kisaltmalari bekler.
const GUNLER = [
  ['pzt', 'Pazartesi'], ['sal', 'Salı'], ['car', 'Çarşamba'], ['per', 'Perşembe'],
  ['cum', 'Cuma'], ['cmt', 'Cumartesi'], ['paz', 'Pazar'],
]
const GUN_KISA = Object.fromEntries(GUNLER.map(([k, ad]) => [k, ad.slice(0, 3)]))

function icerikMetni(plan, planlar) {
  if (plan.tur === 'birlesik') {
    return (plan.uye_idler || []).map((id) => planlar.find((p) => p.id === id)?.ad ?? `#${id}`).join(' + ')
  }
  const gece = plan.baslangic > plan.bitis ? ' (ertesi gün)' : ''
  return `${(plan.gunler || []).map((g) => GUN_KISA[g]).join(', ')} · ${plan.baslangic}–${plan.bitis}${gece}`
}

// gunsuzMu: tekil bir plan hic gun secilmeden kaydedilmis olabilir (Task
// 2'nin karari: sunucu bunu REDDETMEZ, ama bu plan HER ZAMAN false
// degerlendirilir -- kural/zaman.go). Boyle bir plani KULLANAN kural
// sessizce hicbir zaman etkin olmaz; kullanici bunu goremeden fark
// edemezdi.
function gunsuzMu(plan) {
  return plan.tur === 'tekil' && (plan.gunler || []).length === 0
}

// PlanKutusu, tekil ya da birlesik plan diyalogu -- eski olu markup'taki
// zp-tekil-kutu / zp-birlesik-kutu (spec S12.4). showModal ile acilir;
// kaydetme sonucu hata metni donerse diyalog acik kalir ve gosterir.
function PlanKutusu({ plan, tekilPlanlar, onKaydet, onKapat }) {
  const ref = useRef(null)
  const baslikID = useId()
  const tekil = plan.tur === 'tekil'
  const [ad, setAd] = useState(plan.ad || '')
  const [gunler, setGunler] = useState(() => new Set(plan.gunler || []))
  const [baslangic, setBaslangic] = useState(plan.baslangic || '')
  const [bitis, setBitis] = useState(plan.bitis || '')
  const [uyeler, setUyeler] = useState(() => new Set(plan.uye_idler || []))
  const [hata, setHata] = useState('')

  useEffect(() => { ref.current?.showModal() }, [])

  const degistir = (setter, deger) => setter((onceki) => {
    const yeni = new Set(onceki)
    if (yeni.has(deger)) yeni.delete(deger)
    else yeni.add(deger)
    return yeni
  })

  const gonder = async (e) => {
    e.preventDefault()
    const yeni = tekil
      ? { id: plan.id, ad: ad.trim(), tur: 'tekil', gunler: GUNLER.map(([g]) => g).filter((g) => gunler.has(g)), baslangic, bitis }
      : { id: plan.id, ad: ad.trim(), tur: 'birlesik', uye_idler: tekilPlanlar.map((p) => p.id).filter((id) => uyeler.has(id)) }
    const sonuc = await onKaydet(yeni)
    if (sonuc) setHata(sonuc)
  }

  const onek = tekil ? 'zp-tekil' : 'zp-birlesik'
  const baslik = plan.ad ? 'Planı düzenle' : tekil ? 'Yeni tekil plan' : 'Yeni birleşik plan'
  return (
    <dialog ref={ref} id={`${onek}-kutu`} className="zp-kutu" aria-labelledby={baslikID} onClose={onKapat}>
      <form onSubmit={gonder}>
        <div className="dialog-baslik">
          <h2 id={baslikID}>{baslik}</h2>
          <button type="button" className="dialog-kapat" aria-label="Kapat" onClick={() => ref.current?.close()}>×</button>
        </div>
        <div className="dialog-govde">
          <label>Plan ismi
            <input
              id={`${onek}-isim`} type="text" required maxLength={64} value={ad}
              placeholder={tekil ? 'örn. Ders saatleri' : 'örn. Ders saatleri (tümü)'}
              onChange={(e) => setAd(e.target.value)}
            />
          </label>
          {tekil ? (
            <>
              <fieldset>
                <legend>Günler</legend>
                {GUNLER.map(([g, gunAdi]) => (
                  <label key={g}>
                    <input type="checkbox" className="zp-gun" value={g} checked={gunler.has(g)} onChange={() => degistir(setGunler, g)} /> {gunAdi}
                  </label>
                ))}
              </fieldset>
              <label>Başlangıç saati
                <input id="zp-tekil-baslangic" type="time" required value={baslangic} onChange={(e) => setBaslangic(e.target.value)} />
              </label>
              <label>Bitiş saati
                <input id="zp-tekil-bitis" type="time" required value={bitis} onChange={(e) => setBitis(e.target.value)} />
              </label>
              <p className="kova">Bitiş başlangıçtan önceyse aralık gece yarısını aşar (örn. 22:00–06:00); günler başlangıç gününe göre seçilir.</p>
            </>
          ) : (
            <fieldset>
              <legend>Üye planlar (yalnızca tekil)</legend>
              {tekilPlanlar.length === 0 ? (
                <p className="empty-metin">Önce bir tekil plan oluştur.</p>
              ) : (
                tekilPlanlar.map((p) => (
                  <label key={p.id}>
                    <input type="checkbox" checked={uyeler.has(p.id)} onChange={() => degistir(setUyeler, p.id)} /> {p.ad}
                  </label>
                ))
              )}
            </fieldset>
          )}
        </div>
        {hata && <div className="hata">{hata}</div>}
        <div className="dialog-dugmeler">
          <button type="button" className="ghost" onClick={() => ref.current?.close()}>Vazgeç</button>
          <button type="submit" id={`${onek}-kaydet`}>Kaydet</button>
        </div>
      </form>
    </dialog>
  )
}

// ZamanPlanlariSekmesi, planlari listeler; ekleme/duzenleme diyalogla,
// silme satirdan. Her degisiklik TUM listeyi hemen kaydeder -- bir kuralin
// kullandigi plan silinirse sunucu 400 doner ve mesaj gosterilir.
export default function ZamanPlanlariSekmesi({ gizli = false }) {
  const [planlar, setPlanlar] = useState([])
  const [yukleniyor, setYukleniyor] = useState(true)
  // redisErisilemez: GET /api/zamanplanlari 503 dondurdu. "kayit yok"
  // (200 + bos liste) ile KARISTIRILMAZ -- bu sekme her degisiklikte
  // HEMEN kaydettigi icin ("+ Yeni plan" -> kaydetListe TUM listeyi
  // gonderir), yuklenemeyen GERCEK planlar varken yeni bir plan eklemek
  // onlarin uzerine YAZARDI (bulgu Ö2'nin arayuz tarafi).
  const [redisErisilemez, setRedisErisilemez] = useState(false)
  const [hata, setHata] = useState('')
  const [duzenlenen, setDuzenlenen] = useState(null)
  // sayacRef: "bu oturumda GORULEN en buyuk id". Silme bunu DUSURMEZ --
  // aksi halde silinen bir id hemen ardindan eklenen YENI bir plana
  // yeniden verilirdi (bulgu Ö3).
  const sayacRef = useRef(0)

  const yukle = useCallback(async () => {
    setYukleniyor(true)
    setRedisErisilemez(false)
    try {
      const liste = await planlariGetir()
      setPlanlar(liste)
      sayacRef.current = liste.reduce((enB, p) => Math.max(enB, p.id), 0)
      setHata('')
    } catch (e) {
      if (e instanceof RedisErisilemezHata) {
        setRedisErisilemez(true)
      } else {
        setHata('Zaman planları yüklenemedi (sunucuya ulaşılamadı).')
      }
    } finally {
      setYukleniyor(false)
    }
  }, [])

  useEffect(() => { yukle() }, [yukle])

  // NOT: bu sekme her degisiklikte HEMEN kaydeder (asagidaki kaydetListe
  // cagrilari) -- kural/grup sekmelerindeki ERTELENMIS "Kaydet" dugmesi
  // YOK, dolayisiyla App.jsx'in beforeunload kapsamina (kaydedilmemis
  // degisiklik uyarisi) girecek bir "taslak" durumu da yok.

  // kaydetListe, TUM listeyi gonderir; hata metnini doner (null = basarili).
  const kaydetListe = async (liste) => {
    try {
      await planlariKaydet(liste)
      setPlanlar(liste)
      setHata('')
      return null
    } catch (e) {
      return e.message
    }
  }

  const yeniId = () => ++sayacRef.current

  const planKaydet = async (plan) => {
    const varMi = planlar.some((p) => p.id === plan.id)
    const sonuc = await kaydetListe(varMi ? planlar.map((p) => (p.id === plan.id ? plan : p)) : [...planlar, plan])
    if (!sonuc) setDuzenlenen(null)
    return sonuc
  }

  // Plan silme GERI ALINAMAZ ve ANINDA kaydedilir (bu sekmenin her
  // degisikligi hemen gonderdigi gibi) -- yanlis tiklamaya karsi onay
  // istenir (bulgu 3b).
  const sil = async (id, ad) => {
    if (!window.confirm(`"${ad || 'Bu plan'}" silinsin mi?`)) return
    const sonuc = await kaydetListe(planlar.filter((p) => p.id !== id))
    if (sonuc) setHata(`Silinemedi: ${sonuc}`)
  }

  if (yukleniyor) {
    return (
      <main id="tab-zaman-planlari" className="tabpane" role="tabpanel" aria-labelledby="tab-zaman-planlari-dugme" hidden={gizli}>
        <p className="empty-metin">Yükleniyor…</p>
      </main>
    )
  }

  if (redisErisilemez) {
    return (
      <main id="tab-zaman-planlari" className="tabpane" role="tabpanel" aria-labelledby="tab-zaman-planlari-dugme" hidden={gizli}>
        <div className="panelbox">
          <RedisErisilemezMesaji onYenidenDene={yukle} />
        </div>
      </main>
    )
  }

  return (
    <main id="tab-zaman-planlari" className="tabpane" role="tabpanel" aria-labelledby="tab-zaman-planlari-dugme" hidden={gizli}>
      <div className="panelbox">
        <div className="panelbox-head">
          <h2>Zaman planları</h2>
          <div className="head-araclar">
            <button type="button" id="zp-yeni-tekil" className="ghost" onClick={() => setDuzenlenen({ id: yeniId(), tur: 'tekil' })}>+ Yeni tekil plan</button>
            <button type="button" id="zp-yeni-birlesik" className="ghost" onClick={() => setDuzenlenen({ id: yeniId(), tur: 'birlesik' })}>+ Yeni birleşik plan</button>
          </div>
        </div>
        {hata && <p className="hata">{hata}</p>}
        <div className="tablewrap">
          <table className="grid">
            <thead><tr><th>İsim</th><th>Tür</th><th>İçerik</th><th></th></tr></thead>
            <tbody id="zp-liste">
              {planlar.length === 0 ? (
                <tr className="bos"><td colSpan={4}>Henüz zaman planı yok.</td></tr>
              ) : (
                planlar.map((p) => (
                  <tr key={p.id} data-plan-id={p.id}>
                    <td>{p.ad}</td>
                    <td>{p.tur === 'birlesik' ? 'birleşik' : 'tekil'}</td>
                    <td>
                      {icerikMetni(p, planlar)}
                      {/* Gunsuz tekil plan sunucuda KABUL edilir ama HER
                          ZAMAN false degerlendirilir (kural/zaman.go) --
                          kullanici bunu goremeden fark edemezdi. */}
                      {gunsuzMu(p) && (
                        <span className="kural-satir-uyari"> ⚠ hiçbir zaman etkin değil (gün seçilmedi)</span>
                      )}
                    </td>
                    <td className="num">
                      <button type="button" className="ghost" onClick={() => setDuzenlenen(p)}>Düzenle</button>{' '}
                      <button type="button" className="ghost" aria-label={`${p.ad} planını sil`} onClick={() => sil(p.id, p.ad)}>Sil</button>
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </div>
      {duzenlenen && (
        <PlanKutusu
          key={duzenlenen.id}
          plan={duzenlenen}
          tekilPlanlar={planlar.filter((p) => p.tur === 'tekil' && p.id !== duzenlenen.id)}
          onKaydet={planKaydet}
          onKapat={() => setDuzenlenen(null)}
        />
      )}
    </main>
  )
}

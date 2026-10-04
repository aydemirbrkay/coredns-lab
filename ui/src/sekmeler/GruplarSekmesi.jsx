import { useCallback, useEffect, useRef, useState } from 'react'

import RedisErisilemezMesaji from '../bilesenler/RedisErisilemezMesaji.jsx'
import { RedisErisilemezHata, gruplariGetir, gruplariKaydet } from '../uclar.js'

// GruplarSekmesi, cihaz gruplarini (ad + uye IP/CIDR listesi) duzenler.
// Kural agacindaki "grup" kosulu bu gruplara ID ile bakar (spec S3.2,
// S12.4). Kaydet TUM listeyi gonderir; bir kuralin kullandigi grup
// silinirse sunucu 400 doner ve mesaj burada gosterilir.
function uyeleriAyir(metin) {
  return metin.split(/[\s,]+/).filter(Boolean)
}

export default function GruplarSekmesi({ gizli = false, onTaslakDegisti }) {
  const [gruplar, setGruplar] = useState([])
  const [yukleniyor, setYukleniyor] = useState(true)
  // redisErisilemez: GET /api/gruplar 503 dondurdu. "kayit yok" (200 +
  // bos liste) ile KARISTIRILMAZ -- duzenleme ekrani HIC GOSTERILMEZ,
  // yoksa Kaydet GERCEK gruplarin uzerine bos bir liste yazabilirdi
  // (bulgu Ö2'nin arayuz tarafi).
  const [redisErisilemez, setRedisErisilemez] = useState(false)
  const [degisti, setDegisti] = useState(false)
  const [durum, setDurum] = useState('')
  const [hata, setHata] = useState('')
  // sayacRef: "bu oturumda GORULEN en buyuk id". Silme bunu DUSURMEZ --
  // aksi halde silinen bir id hemen ardindan eklenen YENI bir gruba
  // yeniden verilirdi (bulgu Ö3).
  const sayacRef = useRef(0)

  const yukle = useCallback(async () => {
    setYukleniyor(true)
    setRedisErisilemez(false)
    try {
      const liste = await gruplariGetir()
      const gruplar = liste.map((g) => ({ ...g, uyeMetni: (g.uyeler || []).join('\n') }))
      setGruplar(gruplar)
      sayacRef.current = gruplar.reduce((enB, g) => Math.max(enB, g.id), 0)
      setDegisti(false)
      setHata('')
      setDurum('')
    } catch (e) {
      if (e instanceof RedisErisilemezHata) {
        setRedisErisilemez(true)
      } else {
        setHata('Gruplar yüklenemedi (sunucuya ulaşılamadı).')
      }
    } finally {
      setYukleniyor(false)
    }
  }, [])

  useEffect(() => { yukle() }, [yukle])

  // App.jsx'e bu sekmede KAYDEDILMEMIS degisiklik olup olmadigini bildirir
  // -- sekmeler artik hep monte (Ö4 duzeltmesi), App'in beforeunload
  // uyarisi tum sekmelerin durumunu BURADAN ogrenir.
  useEffect(() => { onTaslakDegisti?.(degisti) }, [degisti, onTaslakDegisti])

  const degistir = (yeni) => {
    setGruplar(yeni)
    setDegisti(true)
    setDurum('')
  }
  const guncelle = (id, degisiklik) => degistir(gruplar.map((g) => (g.id === id ? { ...g, ...degisiklik } : g)))
  const ekle = () => {
    const id = ++sayacRef.current
    degistir([...gruplar, { id, ad: '', uyeler: [], uyeMetni: '' }])
  }
  const sil = (id) => degistir(gruplar.filter((g) => g.id !== id))

  const kaydet = async () => {
    setHata('')
    setDurum('kaydediliyor…')
    try {
      await gruplariKaydet(gruplar.map(({ id, ad, uyeMetni }) => ({ id, ad: ad.trim(), uyeler: uyeleriAyir(uyeMetni) })))
      setDegisti(false)
      setDurum('kaydedildi')
    } catch (e) {
      setHata(`Kaydedilemedi: ${e.message}`)
      setDurum('')
    }
  }

  if (yukleniyor) {
    return (
      <main id="tab-gruplar" className="tabpane" role="tabpanel" aria-labelledby="tab-gruplar-dugme" hidden={gizli}>
        <p className="empty-metin">Yükleniyor…</p>
      </main>
    )
  }

  if (redisErisilemez) {
    return (
      <main id="tab-gruplar" className="tabpane" role="tabpanel" aria-labelledby="tab-gruplar-dugme" hidden={gizli}>
        <section className="panelbox">
          <RedisErisilemezMesaji onYenidenDene={yukle} />
        </section>
      </main>
    )
  }

  return (
    <main id="tab-gruplar" className="tabpane" role="tabpanel" aria-labelledby="tab-gruplar-dugme" hidden={gizli}>
      <section className="panelbox">
        <div className="panelbox-head">
          <h2>Cihaz grupları</h2>
          <div className="head-araclar">
            <span
              className="kova"
              data-ne="Kural yazarken 'İstemci grubu' koşuluyla seçilir. Üye tek IP (10.38.0.14) ya da ağ (10.38.1.0/24) olabilir; her satıra bir tane."
            >IP / CIDR</span>
            <button type="button" id="grup-yeni" className="ghost" onClick={ekle}>+ Yeni grup</button>
          </div>
        </div>

        {hata && <p className="hata">{hata}</p>}

        {gruplar.length === 0 ? (
          <p className="empty-metin">Henüz grup yok. &quot;+ Yeni grup&quot; ile başla.</p>
        ) : (
          <div className="tablewrap">
            <table className="grid grup-tablo">
              <thead><tr><th>Ad</th><th>Üyeler (her satıra bir IP ya da ağ)</th><th></th></tr></thead>
              <tbody id="grup-listesi">
                {gruplar.map((g) => (
                  <tr key={g.id} data-grup-id={g.id}>
                    <td>
                      <input
                        type="text" value={g.ad} aria-label="Grup adı" placeholder="örn. misafir"
                        onChange={(e) => guncelle(g.id, { ad: e.target.value })}
                      />
                    </td>
                    <td>
                      <textarea
                        className="grup-uyeleri" value={g.uyeMetni} aria-label="Grup üyeleri"
                        placeholder={'10.38.0.14\n10.38.1.0/24'}
                        onChange={(e) => guncelle(g.id, { uyeMetni: e.target.value })}
                      />
                    </td>
                    <td className="num">
                      <button type="button" className="ghost" aria-label={`${g.ad || 'Grup'} grubunu sil`} onClick={() => sil(g.id)}>Sil</button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}

        <div className="kural-arac-cubugu">
          <button type="button" id="grup-kaydet" disabled={!degisti} onClick={kaydet}>Kaydet</button>
          <button type="button" className="ghost" hidden={!degisti} onClick={yukle}>Değişiklikleri geri al</button>
          <span id="grup-durum" className="atama-durum" role="status">
            {degisti ? 'kaydedilmemiş değişiklik var' : durum}
          </span>
        </div>
      </section>
    </main>
  )
}

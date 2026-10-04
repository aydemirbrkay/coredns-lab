import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { QueryBuilder, prepareRuleGroup } from 'react-querybuilder'
import { formatQuery } from 'react-querybuilder/formatQuery'

import KosulDegerKutusu from '../bilesenler/KosulDegerKutusu.jsx'
import RedisErisilemezMesaji from '../bilesenler/RedisErisilemezMesaji.jsx'
import YonlendirmeSecici from '../bilesenler/YonlendirmeSecici.jsx'
import { kosulBosMu, kuralHatasi } from '../kuralDogrulama.js'
import { RedisErisilemezHata, gruplariGetir, kurallariGetir, kurallariKaydet, planlariGetir } from '../uclar.js'

// DNS sorgu kurallari sekmesi -- kural listesi, react-querybuilder ile
// gomulu kosul agaci, gercek /api/kurallar baglantisi.
//
// grup/zaman alanlarinin degerleri Gruplar ve Zaman planlari sekmelerinden
// gelir (ID ile); listeler kurallarla birlikte yuklenir (spec S12.4).

const BOS_KOSUL = { combinator: 'and', rules: [] }

// Her alanin kabul ettigi operatorler. Go tarafindaki yapragiDegerlendir
// ile AYNI kume olmak zorunda (kural/dugum.go).
const DOMAIN_OPERATORS = [
  // subdomainOf: Akilli Hibrit Esleme (spec S0.6). Noktali deger
  // ("instagram.com") etiket sinirina saygili; noktasiz deger
  // ("instagram") her yerde alt dize arar -- ipucu KosulDegerKutusu'nda.
  { name: 'subdomainOf', label: 'bu alan adı ve alt alanları' },
  { name: '=', label: 'eşittir (yalnızca bu ad)' },
  { name: '!=', label: 'eşit değil' },
  { name: 'contains', label: 'içeriyor — adın herhangi bir yerinde' },
  { name: 'doesNotContain', label: 'içermiyor' },
  { name: 'beginsWith', label: 'ile başlıyor' },
  { name: 'endsWith', label: 'ile bitiyor' },
]
const ESIT_OPERATORS = [
  { name: '=', label: 'eşittir' },
  { name: '!=', label: 'eşit değil' },
]
const IP_OPERATORS = [
  { name: 'inCIDR', label: 'şu ağda' },
  { name: '=', label: 'eşittir' },
  { name: '!=', label: 'eşit değil' },
]
const GRUP_OPERATORS = [
  { name: '=', label: 'üyesi' },
  { name: '!=', label: 'üyesi değil' },
]
const ZAMAN_OPERATORS = [
  { name: 'icinde', label: 'içinde' },
  { name: 'disinda', label: 'dışında' },
]

const RQB_KOMBINATORLER = [
  { name: 'and', label: 'VE' },
  { name: 'or', label: 'VEYA' },
]

const RQB_CEVIRILER = {
  addRule: { label: '+ Koşul' },
  addGroup: { label: '+ Grup' },
  removeRule: { label: '×', title: 'Koşulu sil' },
  removeGroup: { label: '×', title: 'Grubu sil' },
  notToggle: { label: 'değil', title: 'Bu grubun sonucunu tersine çevir' },
  combinators: { title: 'Koşullar nasıl birleşsin' },
}

// "izle" YOK (spec S0.1) -- uc aksiyon, ucu de terminal ve gozle
// gorulur bir sonuc uretiyor.
const AKSIYONLAR = [
  { deger: 'allow', etiket: 'izin ver' },
  { deger: 'block', etiket: 'engelle' },
  { deger: 'yonlendir', etiket: 'yönlendir' },
]

const AKSIYON_ACIKLAMA =
  'izin ver: eşleşirse sorgu geçer ve ALTTAKİ kurallar hiç denenmez — istisna böyle kurulur · ' +
  'engelle: seçilen biçimde (0.0.0.0 / NXDOMAIN) yanıt döner · ' +
  'yönlendir: kayıtlı bir adrese gönderir (IP veya CNAME)'

export default function DnsKurallariSekmesi({ kategoriler = [], platformlar = [], gizli = false, onTaslakDegisti }) {
  const [kurallar, setKurallar] = useState([])
  const [yonlendirmeler, setYonlendirmeler] = useState([])
  const [gruplar, setGruplar] = useState([])
  const [planlar, setPlanlar] = useState([])
  const [yukleniyor, setYukleniyor] = useState(true)
  // redisErisilemez: GET /api/kurallar 503 dondurdu (Redis'e erisilemedi).
  // "kayit yok" (200 + bos profil) ile KARISTIRILMAZ -- bu durumda
  // duzenleme ekrani HIC GOSTERILMEZ, yoksa Kaydet GERCEK kayitlarin
  // uzerine bos bir profil yazabilirdi (bulgu Ö2'nin arayuz tarafi).
  const [redisErisilemez, setRedisErisilemez] = useState(false)
  const [degisti, setDegisti] = useState(false)
  const [kaydediliyor, setKaydediliyor] = useState(false)
  const [durum, setDurum] = useState('')
  const [hata, setHata] = useState('')
  // surumRef, HER duzenlemede bir artan sayac. kaydet() istegi
  // GONDERMEDEN ONCEKI degeri saklar; yanit gelince deger DEGISMISSE
  // (istek SURERKEN baska bir duzenleme yapilmis) "kaydedildi" DENMEZ --
  // o duzenleme HENUZ sunucuya gitmedi (bulgu Ö6).
  const surumRef = useRef(0)
  // kuralSayaciRef/yonSayaciRef: "bu oturumda GORULEN en buyuk id".
  // Silme bunu DUSURMEZ -- aksi halde silinen bir id hemen ardindan
  // eklenen YENI bir ogeye yeniden verilirdi (bulgu Ö3). Yuklemede
  // sunucudan gelen en buyuk id'ye, her eklemede +1'e ayarlanir.
  const kuralSayaciRef = useRef(0)
  const yonSayaciRef = useRef(0)
  // Kosul agaci acik olan kurallarin id'leri. Varsayilan KAPALI: liste
  // uzadikca agaclar sayfayi doldurmasin.
  const [acikKurallar, setAcikKurallar] = useState(() => new Set())
  const [surukleIndeks, setSurukleIndeks] = useState(null)
  const [tutamacAktif, setTutamacAktif] = useState(null)
  // Yeni eklenen kuralin ad alanina odaklanmak icin (spec S12.1: "+ Yeni
  // kural satiri DOGRUDAN ekler, ACIK gelir, ad alanina odaklanir").
  const [odaklanacakID, setOdaklanacakID] = useState(null)

  const rqbAlanlar = useMemo(() => [
    { name: 'domain', label: 'Alan adı', operators: DOMAIN_OPERATORS, defaultOperator: 'subdomainOf' },
    { name: 'istemci_ip', label: 'İstemci IP', operators: IP_OPERATORS, defaultOperator: 'inCIDR' },
    { name: 'kategori', label: 'Kategori', operators: ESIT_OPERATORS, defaultOperator: '=' },
    { name: 'platform', label: 'Platform', operators: ESIT_OPERATORS, defaultOperator: '=' },
    { name: 'istemci_ulke', label: 'İstemci ülkesi', operators: ESIT_OPERATORS, defaultOperator: '=' },
    { name: 'cevap_ulke', label: 'Cevap ülkesi (sitenin barındığı yer)', operators: ESIT_OPERATORS, defaultOperator: '=' },
    { name: 'grup', label: 'İstemci grubu', operators: GRUP_OPERATORS, defaultOperator: '=' },
    { name: 'zaman', label: 'Zaman', operators: ZAMAN_OPERATORS, defaultOperator: 'icinde' },
  ], [])

  // DegerKutusu, kategoriler/platformlar'i RQB'nin OZEL deger
  // kutusuna KAPATIR -- RQB bu ek prop'lari kendisi taşımaz.
  const DegerKutusu = useCallback(
    (props) => (
      <KosulDegerKutusu
        {...props} kategoriler={kategoriler} platformlar={platformlar} gruplar={gruplar} planlar={planlar}
      />
    ),
    [kategoriler, platformlar, gruplar, planlar],
  )

  // gruplarPlanlariYenile, deger kutusundaki grup/zaman acilir listelerini
  // tazeler. yuklenemezse bos liste -- kural listesi yine gorunur.
  // Ayrica sekme HER AKTIF OLDUGUNDA cagirilir (asagidaki useEffect):
  // sekmeler artik hep monte (Gorev 9), bu yuzden "Gruplar" sekmesinde
  // olusturulan yeni bir grup, DNS kurallari sekmesine DONENE kadar bu
  // acilir listede GORUNMEZDI (final inceleme bulgusu).
  const gruplarPlanlariYenile = useCallback(async () => {
    const [g, z] = await Promise.all([gruplariGetir().catch(() => []), planlariGetir().catch(() => [])])
    setGruplar(g)
    setPlanlar(z)
  }, [])

  const yukle = useCallback(async () => {
    setYukleniyor(true)
    setRedisErisilemez(false)
    try {
      const profil = await kurallariGetir()
      // Eski panelin yazdigi "engelle" kurallarinda block_bicimi YOK;
      // secici bunu "0.0.0.0 döndür" gosteriyor ama govdeye bos gidiyor
      // ve sunucu 400 donuyordu -- kullanici HICBIR degisikligi
      // kaydedemiyordu. Gosterilen deger duruma yazilir; sunucudaki
      // profil gecersiz oldugu (motor onu yuklemedi) icin "kaydedilmemis
      // degisiklik" olarak isaretlenir.
      let eskiBicimVar = false
      const kurallar = (profil.kurallar ?? []).map((k) => {
        // Sunucu id_siz govde saklar (spec S12.3): her kosul agaci BIR
        // KEZ prepareRuleGroup ile id'lenir, ONDAN SONRA state'te
        // DEGISMEDEN kalir. Aksi halde (enableMountQueryChange={false}
        // oldugu icin RQB'nin kendi iclerinde urettigi id'ler state'e
        // HIC YAZILMAZ) her render'da YENIDEN turetilir, bu da RQB'nin
        // satirlarini anahtar olarak kullandigi id degisince YENIDEN
        // MONTE etmesine -- yani her tus vurusunda ODAGIN KAYBOLMASINA
        // yol aciyordu (bulgu K1).
        const kosul = prepareRuleGroup(k.kosul ?? BOS_KOSUL)
        if (k.aksiyon !== 'block' || k.block_bicimi) return { ...k, kosul }
        eskiBicimVar = true
        return { ...k, kosul, block_bicimi: 'ZERO_IP' }
      })
      setKurallar(kurallar)
      kuralSayaciRef.current = kurallar.reduce((enB, k) => Math.max(enB, k.id), 0)
      const yon = profil.yonlendirmeler ?? []
      setYonlendirmeler(yon)
      yonSayaciRef.current = yon.reduce((enB, y) => Math.max(enB, y.id), 0)
      await gruplarPlanlariYenile()
      setDegisti(eskiBicimVar)
      setHata('')
      setDurum('')
    } catch (e) {
      if (e instanceof RedisErisilemezHata) {
        setRedisErisilemez(true)
      } else {
        setHata('Kurallar yüklenemedi (sunucuya ulaşılamadı).')
      }
    } finally {
      setYukleniyor(false)
    }
  }, [])

  useEffect(() => { yukle() }, [yukle])

  // Sekme AKTIF HALE GELDIGINDE (gizli: true -> false) grup/plan
  // acilir listelerini tazele -- bkz. gruplarPlanlariYenile yorumu.
  useEffect(() => {
    if (gizli) return
    gruplarPlanlariYenile()
  }, [gizli, gruplarPlanlariYenile])

  // App.jsx'e bu sekmede KAYDEDILMEMIS degisiklik olup olmadigini
  // bildirir -- sekmeler artik hep monte (Ö4 duzeltmesi), App'in
  // beforeunload uyarisi tum sekmelerin durumunu BURADAN ogrenir.
  useEffect(() => { onTaslakDegisti?.(degisti) }, [degisti, onTaslakDegisti])

  // Yeni kural eklenince ad girdisine odaklan.
  useEffect(() => {
    if (odaklanacakID == null) return
    const girdi = document.querySelector(`[data-kural-ad-girdisi="${odaklanacakID}"]`)
    girdi?.focus()
    setOdaklanacakID(null)
  }, [odaklanacakID, kurallar])

  // degisiklikIsaretle, HER duzenlemede surumRef'i artirir -- kaydet()'in
  // "istek surerken baska bir duzenleme oldu mu" kontrolu bu sayaca
  // dayanir (bulgu Ö6).
  const degisiklikIsaretle = () => {
    surumRef.current += 1
    setDegisti(true)
    setDurum('')
  }

  const yaz = (yeniKurallar) => {
    setKurallar(yeniKurallar)
    degisiklikIsaretle()
  }

  const kuralGuncelle = (id, degisiklik) =>
    yaz(kurallar.map((k) => (k.id === id ? { ...k, ...degisiklik } : k)))

  // Kural silme GERI ALINAMAZ (Kaydet'e kadar RAM'de, ama kullanici
  // genelde hemen kaydeder) -- yanlis tiklamaya karsi onay istenir
  // (bulgu Ö10'un hafifletmesi).
  const kuralSil = (id) => {
    const kural = kurallar.find((k) => k.id === id)
    if (!window.confirm(`"${kural?.ad || 'Bu kural'}" silinsin mi?`)) return
    yaz(kurallar.filter((k) => k.id !== id))
  }

  // Yeni kural DOGRUDAN listeye eklenir (KuralKutusu.jsx modali ARTIK
  // YOK -- RQB satir icinde duzenleniyor). Varsayilan: engelle/ZERO_IP,
  // bos kosul. prepareRuleGroup HER kural icin AYRI cagrilir (BOS_KOSUL'un
  // KENDISI degil, her seferinde TAZE id'li bir KOPYASI) -- aksi halde
  // ayni anda acik birden fazla YENI kural AYNI id'leri paylasir, RQB'nin
  // satir anahtarlari CAKISIRDI.
  const kuralEkle = () => {
    const yeniId = ++kuralSayaciRef.current
    const yeni = { id: yeniId, ad: '', aksiyon: 'block', block_bicimi: 'ZERO_IP', kosul: prepareRuleGroup(BOS_KOSUL) }
    setKurallar([...kurallar, yeni])
    degisiklikIsaretle()
    setAcikKurallar((onceki) => new Set(onceki).add(yeniId))
    setOdaklanacakID(yeniId)
  }

  const acKapa = (id) => setAcikKurallar((onceki) => {
    const yeni = new Set(onceki)
    yeni.has(id) ? yeni.delete(id) : yeni.add(id)
    return yeni
  })

  // tasi, kurali listede kaydirir. Sira ONCELIK demek: ilk eslesen kazanir.
  const tasi = (kaynak, hedef) => {
    if (hedef < 0 || hedef >= kurallar.length || kaynak === hedef) return
    const yeni = [...kurallar]
    const [alinan] = yeni.splice(kaynak, 1)
    yeni.splice(hedef, 0, alinan)
    yaz(yeni)
  }

  // yeniAdresEklendi, YonlendirmeSecici'nin TASLAK adres (ad+hedef,
  // id'siz) bilgisini alir, id'yi KENDISI atar (bulgu Ö3) ve yeni id'yi
  // GERI DONER -- cagiran taraf (YonlendirmeSecici) bunu hemen onSecildi
  // ile secip ayni satirda kullanabilsin diye SENKRON bir deger gerekir.
  const yeniAdresEklendi = (taslak) => {
    const yeniId = ++yonSayaciRef.current
    setYonlendirmeler((onceki) => [...onceki, { id: yeniId, ...taslak }])
    degisiklikIsaretle()
    return yeniId
  }

  // Aksiyon degisince ilgisiz ikincil alanlar TEMIZLENIR -- engelle'den
  // yonlendir'e gecince eski block_bicimi govdede KALMAMALI.
  const aksiyonDegistir = (id, yeniAksiyon) => {
    const degisiklik = { aksiyon: yeniAksiyon, block_bicimi: undefined, hedef_id: undefined }
    if (yeniAksiyon === 'block') degisiklik.block_bicimi = 'ZERO_IP'
    kuralGuncelle(id, degisiklik)
  }

  // kaydet, POST'a giden govdeyi hazirlar: her kuralin kosulu RQB'nin
  // KENDI id'lerinden ARINDIRILIR (govde kuculur, diff gurultusu olmaz;
  // Go tarafi zaten bunlari yok sayardi ama spec S12.3 acikca istiyor).
  //
  // Istek SURERKEN (a) ikinci bir Kaydet tiklamasi erken cikisla
  // KESIN onlenir (cagiran taraftaki disabled zaten bunu yapar, bu
  // ikinci bir guvenlik) ve (b) BASKA bir duzenleme surumRef ile
  // yakalanir -- yanit gelince surum DEGISMISSE o duzenleme HENUZ
  // gonderilmedi, "kaydedildi" DEMEK YANLIS OLUR (bulgu Ö6).
  const kaydet = async () => {
    if (kaydediliyor) return
    const gonderilenSurum = surumRef.current
    setKaydediliyor(true)
    setDurum('kaydediliyor…')
    setHata('')
    try {
      const temizKurallar = kurallar.map((k) => ({
        ...k,
        kosul: JSON.parse(formatQuery(k.kosul ?? BOS_KOSUL, 'json_without_ids')),
      }))
      await kurallariKaydet({ ad: 'varsayilan', yonlendirmeler, kurallar: temizKurallar })
      if (surumRef.current === gonderilenSurum) {
        setDegisti(false)
        setDurum('kaydedildi')
      } else {
        setDurum('')
      }
    } catch (e) {
      setHata(`Kaydedilemedi: ${e.message}`)
      setDurum('')
    } finally {
      setKaydediliyor(false)
    }
  }

  // kuralHatalari, her kuralin ISTEMCI TARAFI gecersizlik nedeni (spec
  // S12.1) -- yoksa null. Sunucu AYNI kurallari yine uygular; burasi
  // yalnizca Kaydet'i erken kilitleyip satir ici aciklama gosterir.
  const kuralHatalari = useMemo(
    () => new Map(kurallar.map((k) => [k.id, kuralHatasi(k, yonlendirmeler)])),
    [kurallar, yonlendirmeler],
  )
  const herhangiBirKuralGecersiz = useMemo(
    () => Array.from(kuralHatalari.values()).some((hata) => hata !== null),
    [kuralHatalari],
  )

  if (yukleniyor) {
    return (
      <main id="tab-dns-kurallari" className="tabpane" role="tabpanel" aria-labelledby="tab-dns-kurallari-dugme" hidden={gizli}>
        <p className="empty-metin">Yükleniyor…</p>
      </main>
    )
  }

  if (redisErisilemez) {
    return (
      <main id="tab-dns-kurallari" className="tabpane" role="tabpanel" aria-labelledby="tab-dns-kurallari-dugme" hidden={gizli}>
        <section className="panelbox">
          <RedisErisilemezMesaji onYenidenDene={yukle} />
        </section>
      </main>
    )
  }

  return (
    <main id="tab-dns-kurallari" className="tabpane" role="tabpanel" aria-labelledby="tab-dns-kurallari-dugme" hidden={gizli}>
      <section className="panelbox">
        <div className="panelbox-head">
          <h2>Kurallar</h2>
          <div className="head-araclar">
            <span
              className="kova"
              data-ne="Kurallar yukarıdan aşağıya denenir ve ilk eşleşen kazanır. Bir istisna tanımlamak için 'izin ver' kuralını engelleme kuralının ÜSTÜNE taşı."
            >yukarıdaki önce denenir</span>
            <button type="button" id="kural-yeni" className="ghost" onClick={kuralEkle}>+ Yeni kural</button>
          </div>
        </div>

        {hata && <p className="hata">{hata}</p>}

        {kurallar.length === 0 ? (
          <p className="empty-metin">
            Henüz kural yok — hiçbir şey engellenmiyor. &quot;+ Yeni kural&quot; ile başla.
          </p>
        ) : (
          <ol className="kural-listesi">
            {kurallar.map((kural, i) => (
              <li
                key={kural.id}
                className={surukleIndeks === i ? 'kural-satir surukleniyor' : 'kural-satir'}
                draggable={tutamacAktif === kural.id}
                onDragStart={() => setSurukleIndeks(i)}
                onDragOver={(e) => e.preventDefault()}
                onDrop={(e) => {
                  e.preventDefault()
                  if (surukleIndeks !== null) tasi(surukleIndeks, i)
                  setSurukleIndeks(null)
                  setTutamacAktif(null)
                }}
                onDragEnd={() => { setSurukleIndeks(null); setTutamacAktif(null) }}
              >
                <div
                  className="kural-baslik"
                  onClick={(e) => {
                    if (e.target.closest('input, select, button, .surukle-tutamac')) return
                    acKapa(kural.id)
                  }}
                >
                  <button
                    type="button" className="kural-ac-kapa"
                    aria-expanded={acikKurallar.has(kural.id)}
                    aria-label={`${kural.ad || 'Kural'} koşullarını göster`}
                    title="Koşulları göster/gizle"
                    onClick={() => acKapa(kural.id)}
                  >{acikKurallar.has(kural.id) ? '▾' : '▸'}</button>

                  <span
                    className="surukle-tutamac" role="button" tabIndex={0}
                    aria-label={`${kural.ad || 'Kural'} kuralını taşı`}
                    title="Sürükle veya ↑ ↓ tuşlarıyla taşı"
                    onMouseDown={() => setTutamacAktif(kural.id)}
                    onMouseUp={() => setTutamacAktif(null)}
                    onKeyDown={(e) => {
                      if (e.key === 'ArrowUp') { e.preventDefault(); tasi(i, i - 1) }
                      if (e.key === 'ArrowDown') { e.preventDefault(); tasi(i, i + 1) }
                    }}
                  >⠿</span>

                  <span className="kural-sira num">{i + 1}</span>

                  <input
                    className="kural-ad" type="text" value={kural.ad} aria-label="Kural adı"
                    autoComplete="off" placeholder="örn. Telefonda sosyal medya"
                    data-kural-ad-girdisi={kural.id}
                    onChange={(e) => kuralGuncelle(kural.id, { ad: e.target.value })}
                  />

                  <select
                    className={`kural-aksiyon ${kural.aksiyon}`}
                    value={kural.aksiyon} aria-label="Aksiyon"
                    data-ne={AKSIYON_ACIKLAMA}
                    onChange={(e) => aksiyonDegistir(kural.id, e.target.value)}
                  >
                    {AKSIYONLAR.map(({ deger, etiket }) => (
                      <option key={deger} value={deger}>{etiket}</option>
                    ))}
                  </select>

                  {kural.aksiyon === 'block' && (
                    <select
                      aria-label="Engelleme biçimi"
                      value={kural.block_bicimi || 'ZERO_IP'}
                      onChange={(e) => kuralGuncelle(kural.id, { block_bicimi: e.target.value })}
                    >
                      <option value="ZERO_IP">0.0.0.0 döndür</option>
                      <option value="NXDOMAIN">NXDOMAIN</option>
                    </select>
                  )}

                  {kural.aksiyon === 'yonlendir' && (
                    <YonlendirmeSecici
                      yonlendirmeler={yonlendirmeler}
                      seciliID={kural.hedef_id}
                      onSecildi={(id) => kuralGuncelle(kural.id, { hedef_id: id })}
                      onYeniEklendi={yeniAdresEklendi}
                    />
                  )}

                  <button
                    type="button" className="ghost kural-sil"
                    aria-label={`${kural.ad || 'Kural'} kuralını sil`}
                    onClick={() => kuralSil(kural.id)}
                  >Sil</button>
                </div>

                {/* Istemci tarafi dogrulama (spec S12.1): HATA Kaydet'i
                    kilitler, kosulsuz kural UYARISI kilitlemez -- "bos
                    kok kosul" sunucuda da gecerli, sadece hicbir sorguyla
                    eslesmez (kural/dugum.go). */}
                {kuralHatalari.get(kural.id) && (
                  <p className="kural-satir-hata">⚠ {kuralHatalari.get(kural.id)}</p>
                )}
                {!kuralHatalari.get(kural.id) && kosulBosMu(kural.kosul) && (
                  <p className="kural-satir-uyari">
                    ⚠ Bu kurala henüz koşul eklenmedi — hiçbir sorguyla eşleşmeyecek.
                  </p>
                )}

                {/* Kural kurucu: react-querybuilder, VE/VEYA/DEĞİL ağacı. */}
                {acikKurallar.has(kural.id) && (
                  <div className="kosul-yuvasi" data-kural-id={kural.id}>
                    <QueryBuilder
                      fields={rqbAlanlar}
                      query={kural.kosul ?? BOS_KOSUL}
                      onQueryChange={(yeniKosul) => kuralGuncelle(kural.id, { kosul: yeniKosul })}
                      combinators={RQB_KOMBINATORLER}
                      translations={RQB_CEVIRILER}
                      controlElements={{ valueEditor: DegerKutusu }}
                      showNotToggle
                      addRuleToNewGroups
                      // RQB varsayilan olarak AGAC ILK CIZILDIGINDE de
                      // onQueryChange cagirir (kendi id'lerini ekleyip) --
                      // o zaman yalnizca bir kurali acmak "kaydedilmemis
                      // degisiklik var" gosterirdi.
                      enableMountQueryChange={false}
                    />
                  </div>
                )}
              </li>
            ))}
          </ol>
        )}

        <div className="kural-arac-cubugu">
          <button
            type="button" id="kural-kaydet"
            disabled={!degisti || kaydediliyor || herhangiBirKuralGecersiz}
            onClick={kaydet}
          >Kaydet</button>
          <button
            type="button" id="kural-geri-al" className="ghost" hidden={!degisti}
            onClick={yukle}
          >Değişiklikleri geri al</button>
          <span id="kural-durum" className="atama-durum" role="status">
            {degisti ? 'kaydedilmemiş değişiklik var' : durum}
          </span>
        </div>
      </section>
    </main>
  )
}

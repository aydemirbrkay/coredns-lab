import { useCallback, useEffect, useMemo, useRef, useState } from 'react'

import HataSeridi from './bilesenler/HataSeridi.jsx'
import Ipucu from './bilesenler/Ipucu.jsx'
import KategoriGoruntuleKutusu from './bilesenler/KategoriGoruntuleKutusu.jsx'
import OluDiyaloglar from './bilesenler/OluDiyaloglar.jsx'
import OnayKutusu from './bilesenler/OnayKutusu.jsx'
import Sekmeler from './bilesenler/Sekmeler.jsx'
import UstBar from './bilesenler/UstBar.jsx'

import DnsKurallariSekmesi from './sekmeler/DnsKurallariSekmesi.jsx'
import GruplarSekmesi from './sekmeler/GruplarSekmesi.jsx'
import KayitlarSekmesi from './sekmeler/KayitlarSekmesi.jsx'
import KullanicilarSekmesi from './sekmeler/KullanicilarSekmesi.jsx'
import PanelSekmesi from './sekmeler/PanelSekmesi.jsx'
import SiniflandirmaSekmesi from './sekmeler/SiniflandirmaSekmesi.jsx'
import ZamanPlanlariSekmesi from './sekmeler/ZamanPlanlariSekmesi.jsx'

import { AKTIF_ESIGI_MS, kapsananSureMetni } from './bicim.js'
import { akisiTemizle, katalogGetir, sorgulariGetir } from './uclar.js'

// POLL_ARALIGI_MS, canli akisin yoklama araligi -- app.js:492 ile ayni.
// Katalog YOKLANMIYOR: yalnizca acilista ve "Kategori ve servisler"
// sekmesine her girilince cekiliyor.
const POLL_ARALIGI_MS = 1000

// KATEGORISIZ, kategori alani bos gelen katalog kayitlarinin toplandigi
// etiket (app.js:385).
const KATEGORISIZ = '(kategorisiz)'

export default function App() {
  // State'in TAMAMI burada. Sekmeler artik HEP monte (yalnizca etkin
  // olmayanlar "hidden" olur, bkz. asagidaki render) -- ama canli akis
  // yine burada kalir: tek kaynak dort ayri gorunumu besliyor (tablo,
  // metrikler, cihazlar, ust bardaki secici), ucu sekmenin icinde, biri
  // disinda. Sekme bilesenlerinin KENDI ic durumu (orn. DnsKurallariSekmesi'nin
  // duzenleme taslagi) artik sekme degisince KAYBOLMUYOR (bulgu Ö4):
  // hep monte oldugu icin React o durumu asla atmiyor.
  const [aktifSekme, setAktifSekme] = useState('panel')
  const [kayitlar, setKayitlar] = useState([])
  const [baglantiDurumu, setBaglantiDurumu] = useState('baglaniyor')
  const [seciliCihaz, setSeciliCihaz] = useState('')
  const [hata, setHata] = useState(null)
  const [katalogGirdileri, setKatalogGirdileri] = useState([])
  const [seciliKategori, setSeciliKategori] = useState('')
  const [onay, setOnay] = useState(null)
  const [goruntulenenKategori, setGoruntulenenKategori] = useState(null)
  // dnsTaslakVar/gruplarTaslakVar: DnsKurallariSekmesi/GruplarSekmesi'nin
  // KENDI "kaydedilmemis degisiklik var mi" durumunu buraya bildirir
  // (onTaslakDegisti prop'u) -- sekmeler hep monte oldugu icin App bunu
  // ARTIK TEK sekme aktifken degil, HER ZAMAN bilir; beforeunload uyarisi
  // bu ikisinden HERHANGI biri true oldugunda devreye girer.
  const [dnsTaslakVar, setDnsTaslakVar] = useState(false)
  const [gruplarTaslakVar, setGruplarTaslakVar] = useState(false)

  useEffect(() => {
    if (!dnsTaslakVar && !gruplarTaslakVar) return
    const uyar = (e) => { e.preventDefault(); e.returnValue = '' }
    window.addEventListener('beforeunload', uyar)
    return () => window.removeEventListener('beforeunload', uyar)
  }, [dnsTaslakVar, gruplarTaslakVar])

  // ------------------------------------------------------------ canli akis

  // istekSuruyorRef: bir yoklama YANITI gelmeden YENISI baslamaz --
  // aksi halde yavas bir ag altinda istekler UST USTE binerdi. abortRef:
  // Temizle, SURMEKTE olan bir istegi iptal eder -- aksi halde o ESKI
  // (temizlik ONCESI) yanit gecikip temizlenmis listenin UZERINE
  // yazabilirdi.
  const istekSuruyorRef = useRef(false)
  const abortRef = useRef(null)

  const guncelle = useCallback(async () => {
    if (istekSuruyorRef.current) return
    istekSuruyorRef.current = true
    const denetci = new AbortController()
    abortRef.current = denetci
    try {
      setKayitlar(await sorgulariGetir(denetci.signal))
      setBaglantiDurumu('acik')
    } catch (e) {
      if (e.name !== 'AbortError') setBaglantiDurumu('kopuk')
    } finally {
      istekSuruyorRef.current = false
    }
  }, [])

  useEffect(() => {
    guncelle()
    const zamanlayici = setInterval(guncelle, POLL_ARALIGI_MS)
    return () => clearInterval(zamanlayici)
  }, [guncelle])

  // Cihaz secimi degisince ANINDA yeniden cek (app.js:170-173). Sunucu
  // zaten hepsini donuyor -- amac filtrenin bir saniye gecikmemesi.
  const cihazDegisti = (deger) => {
    setSeciliCihaz(deger)
    guncelle()
  }

  // ------------------------------------------------------------- katalog

  const katalogYukle = useCallback(async () => {
    setKatalogGirdileri(await katalogGetir())
  }, [])

  // Acilista bir kez (app.js:491).
  useEffect(() => { katalogYukle() }, [katalogYukle])

  // Sekmeye her GIRISTE tekrar (app.js:28). Baslangic sekmesi 'panel'
  // oldugu icin bu effect acilista tetiklenmiyor, cift istek olmuyor.
  useEffect(() => {
    if (aktifSekme === 'siniflandirma') katalogYukle()
  }, [aktifSekme, katalogYukle])

  // ------------------------------------------------- turetilmis gorunumler

  // Ust bardaki cihaz secicisinin secenekleri. Secili cihaz akistan dusmus
  // olsa bile listede KALIR (app.js:150) -- yoksa secim altindan kayardi.
  const cihazlar = useMemo(() => {
    const gorulen = new Set(kayitlar.map((k) => k.cihaz).filter(Boolean))
    if (seciliCihaz) gorulen.add(seciliCihaz)
    return Array.from(gorulen).sort()
  }, [kayitlar, seciliCihaz])

  const gorunenKayitlar = useMemo(
    () => (seciliCihaz ? kayitlar.filter((k) => k.cihaz === seciliCihaz) : kayitlar),
    [kayitlar, seciliCihaz],
  )

  const aktifCihazSayisi = useMemo(() => {
    const simdi = Date.now()
    return new Set(
      kayitlar
        .filter((k) => simdi - new Date(k.zaman).getTime() <= AKTIF_ESIGI_MS)
        .map((k) => k.cihaz)
        .filter(Boolean),
    ).size
  }, [kayitlar])

  // cihazOzetleri, "Cihazlar" tablosunun satirlari: son gorulmeye gore
  // AZALAN sirali (en son konusan en ustte).
  const cihazOzetleri = useMemo(() => {
    const simdi = Date.now()
    const toplam = new Map() // cihaz -> { sayi, sonZaman }

    for (const k of kayitlar) {
      if (!k.cihaz) continue
      const zamanMs = new Date(k.zaman).getTime()
      const mevcut = toplam.get(k.cihaz)
      if (!mevcut) {
        toplam.set(k.cihaz, { sayi: 1, sonZaman: zamanMs })
      } else {
        mevcut.sayi += 1
        if (zamanMs > mevcut.sonZaman) mevcut.sonZaman = zamanMs
      }
    }

    return Array.from(toplam.entries())
      .sort((a, b) => b[1].sonZaman - a[1].sonZaman)
      .map(([cihaz, veri]) => ({
        cihaz,
        sayi: veri.sayi,
        sonZaman: veri.sonZaman,
        aktif: simdi - veri.sonZaman <= AKTIF_ESIGI_MS,
      }))
  }, [kayitlar])

  // ------------------------------------------------- kategori dagilimi

  // dagilim, katalogu kategoriye gore gruplar; alan adi sayisina gore
  // AZALAN sirali (app.js:392).
  const dagilim = useMemo(() => {
    const kategoriler = new Map() // kategori -> Set(alan adi)
    for (const g of katalogGirdileri) {
      const kategori = g.kategori || KATEGORISIZ
      if (!kategoriler.has(kategori)) kategoriler.set(kategori, new Set())
      kategoriler.get(kategori).add(g.alan)
    }
    return Array.from(kategoriler.entries())
      .sort((a, b) => b[1].size - a[1].size)
      .map(([kategori, alanlar]) => ({ kategori, alanSayisi: alanlar.size }))
  }, [katalogGirdileri])

  const kategoriAdlari = useMemo(() => dagilim.map((d) => d.kategori), [dagilim])

  // DnsKurallariSekmesi'ne giden, KATEGORISIZ'in filtrelendigi liste
  // AYRICA memoize edilir. MEMOIZE EDILMEZSE (final inceleme bulgusu,
  // K1'in GERI GELMIS hali): App her 1 saniyelik yoklamada (guncelle)
  // yeniden render olur, .filter() HER render'da YENI bir dizi uretir,
  // bu da DegerKutusu'nun useCallback'ini (kategoriler bagimli) YENI bir
  // fonksiyon REFERANSINA dusurur, RQB da controlElements.valueEditor
  // REFERANSI degisince deger duzenleyicisini SOKUP YENIDEN TAKAR --
  // yazarken odak/deger bir saniyede bir kaybolur.
  const dnsKurallariKategorileri = useMemo(
    () => kategoriAdlari.filter((k) => k !== KATEGORISIZ),
    [kategoriAdlari],
  )

  // tumPlatformlar, katalogdaki butun platformlar (kategoriden bagimsiz).
  // Kural kurma ekranindaki "Platform" acilir listesini besliyor: serbest
  // metin olsaydi yanlis yazilan deger sessizce hic eslesmezdi.
  const tumPlatformlar = useMemo(
    () => [...new Set(katalogGirdileri.map((g) => g.platform).filter(Boolean))].sort(),
    [katalogGirdileri],
  )

  const katalogBos = katalogGirdileri.length === 0

  const toplamMetni = katalogBos
    ? 'katalog boş'
    : `${katalogGirdileri.length} alan adı, ${dagilim.length} kategori`

  // etkinKategori, secicide GERCEKTEN secili olan kategori.
  //
  // app.js:420-428'in karsiligi ve kolay kacirilan bir davranis: katalog
  // yenilendiginde onceki secim hala listedeyse KORUNUR, listeden dustuyse
  // ilk kategoriye duser (eski panelde <select> yeniden doldurulunca
  // tarayicinin yaptigi da buydu). Ayri bir state + effect yerine
  // turetilmis deger: boylece senkronizasyon sorunu hic dogmuyor.
  const etkinKategori = kategoriAdlari.includes(seciliKategori)
    ? seciliKategori
    : (kategoriAdlari[0] ?? '')

  const platformlariBul = useCallback(
    (kategori) => Array.from(new Set(
      katalogGirdileri
        .filter((g) => (g.kategori || KATEGORISIZ) === kategori)
        .map((g) => g.platform)
        .filter(Boolean),
    )).sort(),
    [katalogGirdileri],
  )

  const platformlar = useMemo(
    () => platformlariBul(etkinKategori),
    [platformlariBul, etkinKategori],
  )

  const goruntulenenPlatformlar = useMemo(
    () => (goruntulenenKategori === null ? [] : platformlariBul(goruntulenenKategori)),
    [platformlariBul, goruntulenenKategori],
  )

  // ------------------------------------------------------------- temizle

  // Canli akisi silmek geri alinamaz: once onay alinir.
  const temizleIste = () => {
    setOnay({
      mesaj: 'Canlı akışı temizlemek istediğine emin misin? Bu işlem geri alınamaz.',
      onOnayla: async () => {
        abortRef.current?.abort()
        try {
          if (!(await akisiTemizle())) {
            setHata('Canlı akış temizlenemedi (Redis’e ulaşılamadı).')
            return
          }
        } catch {
          setHata('Canlı akış temizlenemedi.')
          return
        }
        guncelle()
      },
    })
  }

  return (
    <>
      <UstBar
        cihazlar={cihazlar}
        seciliCihaz={seciliCihaz}
        onCihazDegisti={cihazDegisti}
        baglantiDurumu={baglantiDurumu}
      />

      <OluDiyaloglar />

      <Sekmeler aktif={aktifSekme} onSec={setAktifSekme} />

      <HataSeridi mesaj={hata} />

      {/* Sekmeler artik HEP monte (bulgu Ö4): conditional render yerine
          her biri daima render edilir, yalnizca etkin OLMAYANLAR "gizli"
          prop'uyla <main hidden> olur. Boylece (a) sekme degisince ic
          durum (taslak, acik akordeon) KAYBOLMAZ ve (b) Sekmeler.jsx'teki
          aria-controls HER ZAMAN VAR OLAN bir panele isaret eder --
          eskiden etkin olmayan bir sekmenin paneli DOM'da hic yoktu. */}
      <PanelSekmesi
        gizli={aktifSekme !== 'panel'}
        gorunenKayitlar={gorunenKayitlar}
        toplam={kayitlar.length}
        sureMetni={kapsananSureMetni(kayitlar)}
        aktifCihazSayisi={aktifCihazSayisi}
        cihazOzetleri={cihazOzetleri}
        seciliCihaz={seciliCihaz}
        onTemizle={temizleIste}
      />
      <KayitlarSekmesi gizli={aktifSekme !== 'kayitlar'} />
      <DnsKurallariSekmesi
        gizli={aktifSekme !== 'dns-kurallari'}
        onTaslakDegisti={setDnsTaslakVar}
        // KATEGORISIZ (kategori alani BOS olan kayitlarin toplandigi
        // sentetik etiket) burada FILTRELENIR: "Kategori ve servisler"
        // dagiliminda GECERLI bir grup olsa da, bir kosul DEGERI olarak
        // sunulamaz -- katalogdaki gercek kayitlarin kategori alani
        // "(kategorisiz)" DIZGISINI hic tasimaz (bos dize tasir), bu
        // yuzden bu deger secilince kural SESSIZCE hicbir seyle
        // eslesmezdi (bulgu 3b). Bu dizi MEMOIZE EDILMIS olmali (yukarida
        // tanimli dnsKurallariKategorileri) -- yoksa K1 geri gelir.
        kategoriler={dnsKurallariKategorileri}
        platformlar={tumPlatformlar}
      />
      <SiniflandirmaSekmesi
        gizli={aktifSekme !== 'siniflandirma'}
        dagilim={dagilim}
        toplamMetni={toplamMetni}
        kategoriler={kategoriAdlari}
        seciliKategori={etkinKategori}
        onKategoriDegisti={setSeciliKategori}
        platformlar={platformlar}
        katalogBos={katalogBos}
        onGoruntule={setGoruntulenenKategori}
      />
      <GruplarSekmesi gizli={aktifSekme !== 'gruplar'} onTaslakDegisti={setGruplarTaslakVar} />
      <KullanicilarSekmesi gizli={aktifSekme !== 'kullanicilar'} />
      <ZamanPlanlariSekmesi gizli={aktifSekme !== 'zaman-planlari'} />

      <KategoriGoruntuleKutusu
        kategori={goruntulenenKategori}
        platformlar={goruntulenenPlatformlar}
        onKapandi={() => setGoruntulenenKategori(null)}
      />

      <OnayKutusu onay={onay} onKapandi={() => setOnay(null)} />

      <Ipucu />
    </>
  )
}

import { useState } from 'react'

import KuralKutusu from '../bilesenler/KuralKutusu.jsx'

// DNS sorgu kurallari sekmesi.
//
// KAPSAM: yalnizca ARAYUZ etkilesimi -- kural ekleme/silme/siralama,
// ad ve aksiyon duzenleme, kosulun okunabilir ozeti.
//
// BU DOSYADA OLMAYAN (bilerek):
//   - fetch / API cagrisi        -> /api/kurallar baglanacak
//   - react-querybuilder         -> .kosul-yuvasi icine gelecek
//   - karar verme mantigi        -> Go tarafinda
//
// Kural bicimi tasarim belgesiyle ayni
// (docs/superpowers/specs/2026-09-21-kural-motoru-design.md 3.2):
//   { id, ad, aksiyon, kosul }   -- kosul SAF react-querybuilder agaci

const BOS_KOSUL = { combinator: 'and', rules: [] }

// Baslangic verisi: API baglanana kadar yapiyi gorunur kilan ornek.
// Gercek liste GET /api/kurallar'dan gelecek.
const ORNEK_KURALLAR = [
  {
    id: 1,
    ad: 'Instagram serbest',
    aksiyon: 'allow',
    kosul: {
      combinator: 'and',
      rules: [
        { field: 'istemci_ip', operator: 'inCIDR', value: '10.38.0.0/24' },
        { field: 'platform', operator: '=', value: 'instagram' },
      ],
    },
  },
  {
    id: 2,
    ad: 'Telefonda sosyal medya',
    aksiyon: 'block',
    kosul: {
      combinator: 'and',
      rules: [
        { field: 'istemci_ip', operator: 'inCIDR', value: '10.38.0.0/24' },
        { field: 'kategori', operator: '=', value: 'sosyal_medya' },
      ],
    },
  },
]

// "yönlendir" aksiyon DEGIL: nasil engellenecegi profildeki "Engelleme
// biçimi" alaninda. Kural NE, profil NASIL (bkz. KuralKutusu.jsx).
const AKSIYONLAR = [
  { deger: 'allow', etiket: 'izin ver' },
  { deger: 'watch', etiket: 'izle' },
  { deger: 'block', etiket: 'engelle' },
]

const AKSIYON_ACIKLAMA =
  'izin ver: eşleşirse sorgu geçer ve ALTTAKİ kurallar hiç denenmez — istisna böyle kurulur · ' +
  'izle: engellemez, yalnızca kayda etiket düşer · ' +
  'engelle: profildeki "Engelleme biçimi" uygulanır (0.0.0.0 / NXDOMAIN / yönlendirme)'

// Panelde gosterilen adlar. Anahtarlar Go'daki queryContext alanlariyla
// BIREBIR ayni olmak zorunda -- sozlesme bu dort dizgi.
const ALAN_ADI = {
  domain: 'Alan adı',
  istemci_ip: 'İstemci IP',
  kategori: 'Kategori',
  platform: 'Platform',
}

const OPERATOR_ADI = {
  '=': 'eşittir',
  '!=': 'eşit değil',
  contains: 'içeriyor',
  doesNotContain: 'içermiyor',
  beginsWith: 'ile başlıyor',
  endsWith: 'ile bitiyor',
  inCIDR: 'şu ağda',
  subdomainOf: 'bu alan adı ve alt alanları',
}

// KosulOzeti, kural agacini SALT OKUNUR ve okunabilir bicimde gosterir:
// "bu kural nasil yazilmis" sorusunun cevabi. Duzenleme kural kurucuda
// yapilacak; burasi yalnizca ozet.
function KosulOzeti({ dugum, icTe = false }) {
  const cocuklar = dugum?.rules ?? []

  if (cocuklar.length === 0) {
    // Bos grup Go tarafinda false doner -- kural HIC eslesmez (spec 10).
    return <p className="empty-metin">Koşul yok — bu kural hiçbir sorguya uymaz.</p>
  }

  const baglac = dugum.combinator === 'or' ? 'veya' : 've'

  return (
    <ul className={icTe ? 'kosul-ozet ic' : 'kosul-ozet'}>
      {cocuklar.map((k, i) => (
        <li key={i}>
          {/* Baglac yalnizca ilk satirdan sonra: "A ve B ve C" */}
          <span className="kosul-baglac">{i === 0 ? '' : baglac}</span>
          {k.rules ? (
            <KosulOzeti dugum={k} icTe />
          ) : (
            <span className="kosul-satir">
              <span className="kosul-alan">{ALAN_ADI[k.field] ?? k.field}</span>
              <span className="kosul-op">{OPERATOR_ADI[k.operator] ?? k.operator}</span>
              <span className="kosul-deger">{String(k.value ?? '')}</span>
            </span>
          )}
        </li>
      ))}
    </ul>
  )
}

export default function DnsKurallariSekmesi({ kategoriler = [], platformlar = [] }) {
  const [kurallar, setKurallar] = useState(ORNEK_KURALLAR)
  const [blockBicimi, setBlockBicimi] = useState('ZERO_IP')
  // Yonlendirme hedefi: IP ADRESI ya da ALAN ADI olabilir.
  //   10.38.0.1      -> A/AAAA kaydi doner
  //   intersys.local -> CNAME kaydi doner
  // Corefile'daki "x.x.x.x/24 -> intersys.local" yonlendirmesinin
  // kural tarafindaki karsiligi bu.
  const [yonlendirmeHedefi, setYonlendirmeHedefi] = useState('')
  // Kosul ozeti acik olan kurallarin id'leri. Varsayilan KAPALI:
  // liste uzadikca ozetler sayfayi doldurmasin.
  const [acikKurallar, setAcikKurallar] = useState(() => new Set())
  const [degisti, setDegisti] = useState(false)
  // Suruklenen satirin indeksi; null ise surukleme yok.
  const [surukleIndeks, setSurukleIndeks] = useState(null)
  // <li draggable> yalnizca tutamac basiliyken acilir, yoksa satirdaki
  // metin kutularinda metin secilemez.
  const [tutamacAktif, setTutamacAktif] = useState(null)
  // Kural yazma ekraninda duzenlenen kural; null ise ekran kapali.
  const [duzenlenen, setDuzenlenen] = useState(null)
  const [durum, setDurum] = useState('')

  // kaydet, SU AN yalnizca arayuz tarafini tamamliyor: taslagi
  // kesinlestirir ve gonderilecek govdeyi gosterir. Gercek gonderim
  // (POST /api/kurallar) bagladiginda buraya girecek -- govde asagidaki
  // gonderilecekJSON ile birebir ayni olacak.
  const kaydet = () => {
    setDegisti(false)
    setDurum('kaydedildi (yerel — /api/kurallar henüz bağlı değil)')
  }

  // gonderilecekJSON, POST govdesinin tam hali. Tasarim belgesindeki
  // Profil bicimiyle ayni (spec 3.2); kurallarin SIRASI onceliktir.
  const gonderilecekJSON = JSON.stringify({
    ad: 'varsayilan',
    varsayilan_aksiyon: 'allow',
    block_bicimi: blockBicimi,
    yonlendirme_hedefi: yonlendirmeHedefi || null,
    kurallar,
  }, null, 2)

  const yaz = (yeni) => {
    setKurallar(yeni)
    setDegisti(true)
    setDurum('')
  }

  // Yeni kural DOGRUDAN listeye eklenmiyor: once yazma ekrani aciliyor.
  // Bos bir satir eklemek, kullaniciyi adi ve kosulu olmayan yarim bir
  // kuralla bas basa birakirdi.
  const kuralEkle = () => {
    // id yalnizca KIMLIK; sira dizideki konumdur (spec 3.2).
    const yeniId = kurallar.reduce((enB, k) => Math.max(enB, k.id), 0) + 1
    setDuzenlenen({ id: yeniId, ad: '', aksiyon: 'block', kosul: BOS_KOSUL, yeniMi: true })
  }

  // ekrandanKaydet, yazma ekranindan donen kurali listeye isler:
  // yeni ise SONA ekler (en dusuk oncelik), degilse yerinde gunceller.
  const ekrandanKaydet = (gelen) => {
    const { yeniMi, ...temiz } = gelen
    yaz(yeniMi
      ? [...kurallar, temiz]
      : kurallar.map((k) => (k.id === temiz.id ? temiz : k)))
  }

  const acKapa = (id) => setAcikKurallar((onceki) => {
    const yeni = new Set(onceki)
    yeni.has(id) ? yeni.delete(id) : yeni.add(id)
    return yeni
  })

  const kuralSil = (id) => yaz(kurallar.filter((k) => k.id !== id))

  const kuralGuncelle = (id, degisiklik) =>
    yaz(kurallar.map((k) => (k.id === id ? { ...k, ...degisiklik } : k)))

  // tasi, kurali listede kaydirir. Sira ONCELIK demek: ilk eslesen kazanir.
  const tasi = (kaynak, hedef) => {
    if (hedef < 0 || hedef >= kurallar.length || kaynak === hedef) return
    const yeni = [...kurallar]
    const [alinan] = yeni.splice(kaynak, 1)
    yeni.splice(hedef, 0, alinan)
    yaz(yeni)
  }

  return (
    <main id="tab-dns-kurallari" className="tabpane" role="tabpanel" aria-labelledby="tab-dns-kurallari-dugme">

      {/* ---------------------------------------------- profil ayarlari */}
      <section className="panelbox">
        <div className="panelbox-head">
          <h2>Profil ayarları</h2>
          <span className="kova" data-ne="Kural yoksa hiçbir şey engellenmez. Engelleme yalnızca aşağıya eklediğin kurallarla olur.">varsayılan: her şey izinli</span>
        </div>

        {/* profil-ayarlari: .filtreler'in flex-end hizasi burada yanlis
            calisiyordu -- ikinci alanin altindaki ipucu satiri onu
            uzatinca ilk alan asagi kayiyordu. Ust hizaya cekiliyor. */}
        <div className="filtreler profil-ayarlari">
          <label>Engelleme biçimi
            <select id="p-block-bicimi" value={blockBicimi}
                    onChange={(e) => { setBlockBicimi(e.target.value); setDegisti(true); setDurum('') }}>
              <option value="ZERO_IP">0.0.0.0 döndür — bağlantı anında kesilir</option>
              <option value="NXDOMAIN">NXDOMAIN — alan adı hiç yokmuş gibi</option>
              <option value="YONLENDIR">yönlendir — başka bir adrese gönder</option>
            </select>
          </label>

          {/* Hedef yalnizca YONLENDIR secilince anlamli; digerlerinde
              ekrani mesgul etmesin. */}
          {blockBicimi === 'YONLENDIR' && (
            <label>Yönlendirme hedefi
              <input id="p-yonlendirme-hedefi" type="text"
                     placeholder="10.38.0.1 ya da intersys.local"
                     autoComplete="off" value={yonlendirmeHedefi}
                     onChange={(e) => { setYonlendirmeHedefi(e.target.value); setDegisti(true); setDurum('') }} />
              <span className="kova" data-ne="IP adresi yazarsan A/AAAA kaydı döner; alan adı yazarsan CNAME döner. Boş bırakılırsa yönlendirme yapılamaz ve alan adı yokmuş gibi davranılır (NXDOMAIN).">IP adresi veya alan adı</span>
            </label>
          )}
        </div>
      </section>

      {/* ------------------------------------------------------ kurallar */}
      <section className="panelbox">
        <div className="panelbox-head">
          <h2>Kurallar</h2>
          <div className="head-araclar">
            <span className="kova" data-ne="Kurallar yukarıdan aşağıya denenir ve ilk eşleşen kazanır. Bir istisna tanımlamak için &quot;izin ver&quot; kuralını engelleme kuralının ÜSTÜNE taşı.">yukarıdaki önce denenir</span>
            <button type="button" id="kural-yeni" className="ghost" onClick={kuralEkle}>+ Yeni kural</button>
          </div>
        </div>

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
                onDragEnd={() => {
                  setSurukleIndeks(null)
                  setTutamacAktif(null)
                }}
              >
                <div
                  className="kural-baslik"
                  onClick={(e) => {
                    // Kontrollerin kendi isi var: onlara tiklamak
                    // ozeti acip kapamasin.
                    if (e.target.closest('input, select, button, .surukle-tutamac')) return
                    acKapa(kural.id)
                  }}
                >
                  <button
                    type="button"
                    className="kural-ac-kapa"
                    aria-expanded={acikKurallar.has(kural.id)}
                    aria-label={`${kural.ad} koşullarını göster`}
                    title="Koşulları göster/gizle"
                    onClick={() => acKapa(kural.id)}
                  >{acikKurallar.has(kural.id) ? '▾' : '▸'}</button>
                  {/* Tutamac: fare ile surukle, klavye ile yukari/asagi ok. */}
                  <span
                    className="surukle-tutamac"
                    role="button"
                    tabIndex={0}
                    aria-label={`${kural.ad} kuralını taşı`}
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
                    className="kural-ad"
                    type="text"
                    value={kural.ad}
                    aria-label="Kural adı"
                    autoComplete="off"
                    onChange={(e) => kuralGuncelle(kural.id, { ad: e.target.value })}
                  />

                  {/* Rozet YOK: secicinin kendisi hem gosterge hem kontrol.
                      Renk sinifi secilen aksiyonla degisiyor. */}
                  <select
                    className={`kural-aksiyon ${kural.aksiyon}`}
                    value={kural.aksiyon}
                    aria-label="Aksiyon"
                    data-ne={AKSIYON_ACIKLAMA}
                    onChange={(e) => kuralGuncelle(kural.id, { aksiyon: e.target.value })}
                  >
                    {AKSIYONLAR.map(({ deger, etiket }) => (
                      <option key={deger} value={deger}>{etiket}</option>
                    ))}
                  </select>

                  <button
                    type="button"
                    className="ghost"
                    aria-label={`${kural.ad} kuralını düzenle`}
                    onClick={() => setDuzenlenen({ ...kural })}
                  >Düzenle</button>

                  <button
                    type="button"
                    className="ghost kural-sil"
                    aria-label={`${kural.ad} kuralını sil`}
                    onClick={() => kuralSil(kural.id)}
                  >Sil</button>
                </div>

                {/* Kural kurucu BURAYA gelecek; su an kosulun salt-okunur
                    ozeti gosteriliyor. */}
                {acikKurallar.has(kural.id) && (
                  <div className="kosul-yuvasi" data-kural-id={kural.id}>
                    <KosulOzeti dugum={kural.kosul} />
                  </div>
                )}
              </li>
            ))}
          </ol>
        )}

        <div className="kural-arac-cubugu">
          <button type="button" id="kural-kaydet" disabled={!degisti} onClick={kaydet}>Kaydet</button>
          <button
            type="button" id="kural-geri-al" className="ghost" hidden={!degisti}
            onClick={() => {
              setKurallar(ORNEK_KURALLAR); setBlockBicimi('ZERO_IP')
              setYonlendirmeHedefi(''); setDegisti(false); setDurum('')
            }}
          >Değişiklikleri geri al</button>
          <span id="kural-durum" className="atama-durum" role="status">
            {degisti ? 'kaydedilmemiş değişiklik var' : durum}
          </span>
        </div>

        {/* Gonderilecek govde: API'yi yazarken POST'un tam olarak ne
            tasiyacagini gormek icin. Bagladiginda bu bolum kaldirilabilir. */}
        <details className="gonderi-onizleme">
          <summary>Gönderilecek JSON</summary>
          <pre>{gonderilecekJSON}</pre>
        </details>
      </section>

      <KuralKutusu
        kural={duzenlenen}
        kategoriler={kategoriler}
        platformlar={platformlar}
        onKaydet={ekrandanKaydet}
        onKapandi={() => setDuzenlenen(null)}
      />

    </main>
  )
}

import { useEffect, useRef, useState } from 'react'

// KuralKutusu, tek bir kuralin yazildigi/duzenlendigi ekran.
//
// "+ Yeni kural" ve "Düzenle" bunu acar. Kural listesi satir icinde
// duzenlenmiyor: bir kural ad + aksiyon + KOSUL AGACI demek, satira
// sigmaz ve yanlislikla degistirilmeye acik olurdu.
//
// KOSUL BOLUMU GECICI: elle yazilmis duz bir kosul listesi. Tasarim
// belgesine gore (Dilim 2) buranin yerini react-querybuilder alacak;
// urettigi JSON bicimi ZATEN AYNI ({combinator, rules}), bu yuzden
// degisim yalnizca bu bolumu etkiler, veri modeline dokunmaz.
//
// kural: null -> kapali · nesne -> acik (yeni ya da duzenlenen)

const ALANLAR = [
  { deger: 'domain', etiket: 'Alan adı' },
  { deger: 'kategori', etiket: 'Kategori' },
  { deger: 'platform', etiket: 'Platform' },
  { deger: 'istemci_ip', etiket: 'İstemci IP' },
]

// Her alanin kabul ettigi operatorler. Go tarafindaki yapragiDegerlendir
// ile ayni kume olmak zorunda.
const OPERATORLER = {
  domain: [
    // subdomainOf: alan adinin KENDISI ve TUM alt alan adlari.
    //   instagram.com  -> instagram.com, www.instagram.com, i.instagram.com  OK
    //                  -> notinstagram.com                                   HAYIR
    // Etiket sinirina saygi duyar; "contains instagram" ise notinstagram.com'u
    // da yakalar. Alt alan adlarini engellemenin DOGRU yolu budur.
    { deger: 'subdomainOf', etiket: 'bu alan adı ve alt alanları' },
    { deger: '=', etiket: 'eşittir (yalnızca bu ad)' },
    { deger: '!=', etiket: 'eşit değil' },
    { deger: 'contains', etiket: 'içeriyor' },
    { deger: 'doesNotContain', etiket: 'içermiyor' },
    { deger: 'beginsWith', etiket: 'ile başlıyor' },
    { deger: 'endsWith', etiket: 'ile bitiyor' },
  ],
  kategori: [
    { deger: '=', etiket: 'eşittir' },
    { deger: '!=', etiket: 'eşit değil' },
  ],
  platform: [
    { deger: '=', etiket: 'eşittir' },
    { deger: '!=', etiket: 'eşit değil' },
  ],
  istemci_ip: [
    { deger: 'inCIDR', etiket: 'şu ağda' },
    { deger: '=', etiket: 'eşittir' },
  ],
}

// "yönlendir" ARTIK BIR AKSIYON DEGIL: nasil engellenecegi profildeki
// "Engelleme biçimi" alaninda (ZERO_IP / NXDOMAIN / YONLENDIR).
// Kural NE yapilacagini soyler, profil NASIL yapilacagini -- ayni seyi
// iki yerden ifade etmemek icin aksiyon listesinden cikarildi.
const AKSIYONLAR = [
  { deger: 'allow', etiket: 'izin ver' },
  { deger: 'watch', etiket: 'izle' },
  { deger: 'block', etiket: 'engelle' },
]

const YER_TUTUCU = {
  domain: 'örn. instagram.com',   // subdomainOf ile alt alanlar da kapsanir
  istemci_ip: 'örn. 10.38.0.0/24',
}

export default function KuralKutusu({ kural, kategoriler, platformlar, onKaydet, onKapandi }) {
  const kutuRef = useRef(null)
  const [taslak, setTaslak] = useState(kural)

  // Kutu her acildiginda taslagi bastan kur: onceki duzenlemenin artigi
  // yeni kurala sizmasin.
  useEffect(() => {
    if (!kural) return
    setTaslak(kural)
    kutuRef.current?.showModal()
  }, [kural])

  if (!taslak) {
    // Kapaliyken de <dialog> DOM'da kalir (display:none), boylece
    // showModal() cagrilabilir.
    return <dialog id="kural-kutu" ref={kutuRef} onClose={onKapandi} />
  }

  const kosullar = taslak.kosul?.rules ?? []

  const kosulYaz = (yeniKosullar) =>
    setTaslak({ ...taslak, kosul: { combinator: 'and', rules: yeniKosullar } })

  const kosulGuncelle = (i, degisiklik) =>
    kosulYaz(kosullar.map((k, j) => (j === i ? { ...k, ...degisiklik } : k)))

  // Alan degisince operator ve deger SIFIRLANIR: eski operator yeni alanda
  // gecerli olmayabilir (orn. domain'de "contains" -> istemci_ip'te yok).
  const alanDegistir = (i, alan) =>
    kosulGuncelle(i, { field: alan, operator: OPERATORLER[alan][0].deger, value: '' })

  const kosulEkle = () =>
    kosulYaz([...kosullar, { field: 'kategori', operator: '=', value: kategoriler[0] ?? '' }])

  const kosulSil = (i) => kosulYaz(kosullar.filter((_, j) => j !== i))

  // Deger kutusu alana gore degisir: katalogdan gelen alanlar acilir liste,
  // digerleri serbest metin.
  const degerKutusu = (kosul, i) => {
    const secenekler =
      kosul.field === 'kategori' ? kategoriler :
      kosul.field === 'platform' ? platformlar : null

    if (!secenekler) {
      return (
        <input
          type="text"
          value={kosul.value ?? ''}
          placeholder={YER_TUTUCU[kosul.field] ?? ''}
          aria-label="Değer"
          onChange={(e) => kosulGuncelle(i, { value: e.target.value })}
        />
      )
    }

    return (
      <select
        value={kosul.value ?? ''}
        aria-label="Değer"
        onChange={(e) => kosulGuncelle(i, { value: e.target.value })}
      >
        {/* Katalog bossa (Redis kapali) liste bos gelir -- kullanici
            bunu bos bir acilir kutu olarak gormesin. */}
        {secenekler.length === 0 && <option value="">(katalog boş)</option>}
        {secenekler.map((d) => <option key={d} value={d}>{d}</option>)}
      </select>
    )
  }

  const gecerli = taslak.ad.trim() !== '' && kosullar.length > 0 &&
    kosullar.every((k) => String(k.value ?? '').trim() !== '')

  return (
    <dialog id="kural-kutu" ref={kutuRef} onClose={onKapandi}>
      <div className="dialog-baslik">
        <h2>{kural?.yeniMi ? 'Yeni kural' : 'Kuralı düzenle'}</h2>
        <button type="button" className="dialog-kapat" aria-label="Kapat"
                onClick={() => kutuRef.current?.close()}>×</button>
      </div>

      <div className="dialog-govde">
        <label>Kural adı
          <input
            type="text" value={taslak.ad} maxLength={64} autoComplete="off"
            placeholder="örn. Telefonda sosyal medya"
            onChange={(e) => setTaslak({ ...taslak, ad: e.target.value })}
          />
        </label>

        <label>Aksiyon
          <select
            className={`kural-aksiyon ${taslak.aksiyon}`}
            value={taslak.aksiyon}
            data-ne="izin ver: eşleşirse sorgu geçer ve ALTTAKİ kurallar hiç denenmez — istisna böyle kurulur · izle: engellemez, yalnızca kayda etiket düşer · engelle: profildeki &quot;Engelleme biçimi&quot; uygulanır (0.0.0.0 / NXDOMAIN / yönlendirme)"
            onChange={(e) => setTaslak({ ...taslak, aksiyon: e.target.value })}
          >
            {AKSIYONLAR.map(({ deger, etiket }) => (
              <option key={deger} value={deger}>{etiket}</option>
            ))}
          </select>
        </label>

        <div className="kosul-duzenle">
          <div className="kosul-duzenle-baslik">
            <h3>Koşullar</h3>
            <span className="kova" data-ne="Koşulların TAMAMI birlikte sağlanmalı. Biri bile tutmazsa kural uygulanmaz.">hepsi birden sağlanmalı</span>
          </div>

          {kosullar.length === 0 ? (
            <p className="empty-metin">
              Koşul yok — bu haliyle kural hiçbir sorguya uymaz.
            </p>
          ) : (
            <ul className="kosul-duzenle-liste">
              {kosullar.map((kosul, i) => (
                <li key={i}>
                  <span className="kosul-baglac">{i === 0 ? '' : 've'}</span>

                  <select
                    value={kosul.field} aria-label="Alan"
                    onChange={(e) => alanDegistir(i, e.target.value)}
                  >
                    {ALANLAR.map(({ deger, etiket }) => (
                      <option key={deger} value={deger}>{etiket}</option>
                    ))}
                  </select>

                  <select
                    value={kosul.operator} aria-label="Operatör"
                    onChange={(e) => kosulGuncelle(i, { operator: e.target.value })}
                  >
                    {(OPERATORLER[kosul.field] ?? []).map(({ deger, etiket }) => (
                      <option key={deger} value={deger}>{etiket}</option>
                    ))}
                  </select>

                  {degerKutusu(kosul, i)}

                  <button type="button" className="ghost kosul-sil"
                          aria-label="Koşulu sil" onClick={() => kosulSil(i)}>×</button>
                </li>
              ))}
            </ul>
          )}

          <button type="button" className="ghost" onClick={kosulEkle}>+ Koşul ekle</button>
        </div>
      </div>

      <div className="dialog-dugmeler">
        <button type="button" className="ghost"
                onClick={() => kutuRef.current?.close()}>Vazgeç</button>
        <button
          type="button" disabled={!gecerli}
          title={gecerli ? '' : 'Ad ve en az bir dolu koşul gerekli'}
          onClick={() => { onKaydet(taslak); kutuRef.current?.close() }}
        >Tamam</button>
      </div>
    </dialog>
  )
}

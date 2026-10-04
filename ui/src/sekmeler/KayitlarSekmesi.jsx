// OLU SEKME: bugun de bos, arkasinda endpoint yok. Markup index.html'den
// birebir tasindi ki React'e geciste panelin gorunumu hic degismesin.
export default function KayitlarSekmesi({ gizli = false }) {
  return (
    <main id="tab-kayitlar" className="tabpane" role="tabpanel" aria-labelledby="tab-kayitlar-dugme" hidden={gizli}>

      <section className="filtreler">
        <label>Cihaz
          <input id="f-client" type="search" list="cihaz-listesi"
                 placeholder="IP veya isim…" autoComplete="off" />
          <datalist id="cihaz-listesi"></datalist>
        </label>
        <label>Alan adı
          <input id="f-q" type="search" placeholder="örn. instagram" autoComplete="off" />
        </label>
        <label>Ülke
          <input id="f-country" type="search" placeholder="örn. TR" maxLength={2}
                 size={4} autoComplete="off" />
        </label>
        <label>Karar
          <select id="f-decision" defaultValue="">
            <option value="">hepsi</option>
            <option value="allow">izin</option>
            <option value="block">engel</option>
          </select>
        </label>
        <label>Pencere
          <select id="f-range" defaultValue="24h">
            <option value="1h">Son 1 saat</option>
            <option value="6h">Son 6 saat</option>
            <option value="24h">Son 24 saat</option>
            <option value="168h">Son 7 gün</option>
            <option value="720h">Son 30 gün</option>
          </select>
        </label>
        <label>Sayfa boyutu
          <select id="f-limit" defaultValue="100">
            <option>50</option>
            <option>100</option>
            <option>250</option>
          </select>
        </label>
        <button id="f-uygula">Uygula</button>
        <button id="f-sifirla" className="ghost">Sıfırla</button>
      </section>

      <div className="tablewrap uzun">
        <table className="grid">
          <thead>
            <tr>
              <th>Zaman</th>
              <th>Cihaz</th>
              <th>Tip</th>
              <th>Alan adı</th>
              <th>Kategori</th>
              <th>Platform</th>
              <th>Sonuç</th>
              <th>Cevap IP</th>
              <th>Ülke</th>
              <th className="num">Süre</th>
              <th>Karar</th>
            </tr>
          </thead>
          <tbody id="kayitlar"></tbody>
        </table>
      </div>

      <div className="sayfalama">
        <button id="p-onceki" disabled>← Önceki</button>
        <span id="p-durum">–</span>
        <button id="p-sonraki" disabled>Sonraki →</button>
      </div>

    </main>
  )
}

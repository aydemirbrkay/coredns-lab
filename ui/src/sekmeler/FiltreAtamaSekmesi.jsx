// OLU SEKME: bugun de bos, arkasinda endpoint yok. Markup index.html'den
// birebir tasindi ki React'e geciste panelin gorunumu hic degismesin.
// onSubmit yalnizca sayfa yeniden yuklenmesini durduruyor.
export default function FiltreAtamaSekmesi() {
  return (
    <main id="tab-filtreatama" className="tabpane" role="tabpanel" aria-labelledby="tab-filtreatama-dugme">

      <section className="panelbox">
        <div className="panelbox-head">
          <h2>Filtre atama</h2>
          <button type="button" id="atama-yeni-preset" className="ghost">+ Yeni filtre oluştur</button>
        </div>
        <p id="atama-kayitli-filtreler" className="aciklama-metni"></p>
        <form id="atama-hedef-form" className="filtreler" autoComplete="off" onSubmit={(e) => e.preventDefault()}>
          {/* Buraya yazilan isim, "+ Yeni filtre olustur" diyalogundaki isim
              alanini onceden doldurur; olusturma o diyalogda devam eder. */}
          <label>Filtre adı
            <input id="atama-filtre-adi" type="text" maxLength={64}
                   placeholder="örn. misafir-sosyal-medya" />
          </label>
          <label>Hedef türü
            <select id="atama-tip" defaultValue="grup">
              <option value="grup">Grup</option>
              <option value="cihaz">Cihaz</option>
            </select>
          </label>
          <label id="atama-grup-alani">Grup
            <select id="atama-grup" defaultValue="misafir">
              <option value="misafir">misafir</option>
              <option value="admin">admin</option>
              <option value="calisan">çalışan</option>
            </select>
          </label>
          <label id="atama-cihaz-alani" hidden>Cihaz
            <select id="atama-cihaz" defaultValue=""></select>
          </label>
          {/* Bu dugme asagidaki "Kategori filtreleri" bolumunu acar. */}
          <button type="submit">Filtreleri getir</button>
        </form>
      </section>

      <section className="panelbox" id="atama-kategoriler-bolum" hidden>
        <div className="panelbox-head">
          <h2>Kategori filtreleri</h2>
          <span className="kova" id="atama-hedef-ozeti"></span>
        </div>
        <div className="tablewrap">
          <table className="grid">
            <thead><tr><th>Kategori</th><th>Filtre</th></tr></thead>
            <tbody id="atama-listesi"></tbody>
          </table>
        </div>
        {/* Secimler tek seferde kaydedilir; dugme yalnizca kaydedilmemis
            degisiklik varken etkin. */}
        <div className="atama-arac-cubugu">
          <button type="button" id="atama-kaydet" disabled>Kaydet</button>
          <button type="button" id="atama-geri-al" className="ghost" hidden>Değişiklikleri geri al</button>
          <span id="atama-durum" className="atama-durum" role="status"></span>
        </div>
      </section>

    </main>
  )
}

// OLU SEKME: bugun de bos, arkasinda endpoint yok (auth katmani hic yok).
// Markup index.html'den birebir tasindi ki React'e geciste panelin
// gorunumu hic degismesin. onSubmit yalnizca sayfa yeniden yuklenmesini
// durduruyor.
export default function KullanicilarSekmesi() {
  return (
    <main id="tab-kullanicilar" className="tabpane" role="tabpanel" aria-labelledby="tab-kullanicilar-dugme">

      <section className="panelbox">
        <h2>Yeni kullanıcı</h2>
        <form id="kullanici-form" className="filtreler" onSubmit={(e) => e.preventDefault()}>
          <label>Kullanıcı adı
            <input id="k-ad" type="text" required maxLength={32} autoComplete="off" />
          </label>
          <label>Parola
            <input id="k-parola" type="password" required maxLength={256} autoComplete="new-password" />
          </label>
          <label>Rol
            <select id="k-rol" defaultValue="izleyici">
              <option value="izleyici">izleyici — yalnızca görüntüler</option>
              <option value="yonetici">yönetici — her şeyi yapar</option>
            </select>
          </label>
          <button type="submit">Ekle</button>
        </form>
        <p className="empty-metin">
          Parola en az 12 karakter olmalı, yalnızca harf veya yalnızca rakam olamaz.
        </p>
      </section>

      <section className="panelbox">
        <h2>Kullanıcılar</h2>
        <div className="tablewrap">
          <table className="grid">
            <thead>
              <tr><th>Kullanıcı adı</th><th>Rol</th><th>Görebileceği cihazlar</th><th>Oluşturuldu</th><th>Son giriş</th><th></th></tr>
            </thead>
            <tbody id="kullanici-listesi"></tbody>
          </table>
        </div>
      </section>

      <section className="panelbox">
        <div className="panelbox-head">
          <h2>Cihaz grupları</h2>
          <span className="kova" data-ne="Bir gruba kural koymak, o gruptaki tüm cihazları kapsar. Tek bir cihazı ayırmak istersen Filtre atama sekmesinden ona ayrı kural koy — daha özgül olan kazanır.">misafir / admin / çalışan</span>
        </div>
        <div className="tablewrap">
          <table className="grid">
            <thead>
              <tr><th></th><th>İstemci IP</th><th>Ad</th><th>Grup</th></tr>
            </thead>
            <tbody id="cihazgrup-listesi"></tbody>
          </table>
        </div>
        <div className="filtreler">
          <label>Seçilenleri ata
            <select id="cihazgrup-toplu" defaultValue="">
              <option value="">— grup seç —</option>
              <option value="misafir">misafir</option>
              <option value="admin">admin</option>
              <option value="calisan">çalışan</option>
            </select>
          </label>
          <button id="cihazgrup-uygula" className="ghost">Uygula</button>
        </div>
      </section>

      <section className="panelbox">
        <div className="panelbox-head">
          <h2>Gizli cihazlar</h2>
          <button id="gizli-yenile" className="ghost">Yenile</button>
        </div>
        <p className="empty-metin">
          "Geçmişi gizle" ile görünürlükten kaldırılan cihazlar. Yeniden göster,
          saklama süresi içinde kalan kayıtları geri getirir; süresi dolup
          diskten silinmiş olanlar geri gelmez.
        </p>
        <div className="tablewrap">
          <table className="grid">
            <thead>
              <tr><th>İstemci IP</th><th></th></tr>
            </thead>
            <tbody id="gizli-listesi"></tbody>
          </table>
        </div>
      </section>

      <section className="panelbox">
        <div className="panelbox-head">
          <h2>Denetim kaydı</h2>
          <button id="denetim-yenile" className="ghost">Yenile</button>
        </div>
        <div className="tablewrap uzun">
          <table className="grid">
            <thead>
              <tr><th>Zaman</th><th>Kullanıcı</th><th>Eylem</th><th>Detay</th><th>IP</th></tr>
            </thead>
            <tbody id="denetim-listesi"></tbody>
          </table>
        </div>
      </section>

    </main>
  )
}

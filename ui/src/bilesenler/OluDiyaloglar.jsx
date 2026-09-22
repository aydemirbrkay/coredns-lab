// OLU DIYALOGLAR: bes <dialog>, hicbirinin backend'i yok ve hicbiri
// acilmiyor -- eski panelde de durum ayniydi. Markup index.html'den
// birebir tasindi ki React'e geciste DOM degismesin.
//
// Hepsi tek dosyada: ayri ayri dosyalara boluneydi bes dosya da olu kod
// olurdu. <dialog> "open" olmadan display:none oldugu icin gorsel etkisi
// sifir.
export default function OluDiyaloglar() {
  return (
    <>
      {/* --------------------------------------------------- PAROLA DEGISTIRME */}
      {/* Basliktan aciliyor: Kullanicilar sekmesi yalnizca yoneticide, oysa
          izleyici de kendi parolasini degistirebilmeli. */}
      <dialog id="parola-kutu">
        <form id="parola-form">
          <h2>Parola değiştir</h2>
          <label>Mevcut parola
            <input id="p-eski" type="password" required maxLength={256} autoComplete="current-password" />
          </label>
          <label>Yeni parola
            <input id="p-yeni" type="password" required maxLength={256} autoComplete="new-password" />
          </label>
          <label>Yeni parola (tekrar)
            <input id="p-yeni2" type="password" required maxLength={256} autoComplete="new-password" />
          </label>
          <p className="empty-metin">
            En az 12 karakter; yalnızca harf veya yalnızca rakam olamaz. Değişiklikten
            sonra diğer cihazlardaki oturumların kapanır, bu cihazdaki açık kalır.
          </p>
          <div id="parola-hata" className="hata" hidden></div>
          <div className="dialog-dugmeler">
            <button type="button" id="parola-vazgec" className="ghost">Vazgeç</button>
            <button type="submit" id="parola-kaydet">Değiştir</button>
          </div>
        </form>
      </dialog>

      <dialog id="zp-tekil-kutu">
        <form id="zp-tekil-form">
          <div className="dialog-baslik">
            <h2>Yeni tekil plan</h2>
            <button type="button" className="dialog-kapat" id="zp-tekil-kapat" aria-label="Kapat">×</button>
          </div>
          <div className="dialog-govde">
            <label>Plan ismi
              <input id="zp-tekil-isim" type="text" required maxLength={64} placeholder="örn. Ders saatleri" />
            </label>
            <fieldset>
              <legend>Günler</legend>
              <label><input type="checkbox" className="zp-gun" value="pzt" /> Pazartesi</label>
              <label><input type="checkbox" className="zp-gun" value="sal" /> Salı</label>
              <label><input type="checkbox" className="zp-gun" value="car" /> Çarşamba</label>
              <label><input type="checkbox" className="zp-gun" value="per" /> Perşembe</label>
              <label><input type="checkbox" className="zp-gun" value="cum" /> Cuma</label>
              <label><input type="checkbox" className="zp-gun" value="cmt" /> Cumartesi</label>
              <label><input type="checkbox" className="zp-gun" value="paz" /> Pazar</label>
            </fieldset>
            <label>Başlangıç saati
              <input id="zp-tekil-baslangic" type="time" required />
            </label>
            <label>Bitiş saati
              <input id="zp-tekil-bitis" type="time" required />
            </label>
          </div>
          <div id="zp-tekil-hata" className="hata" hidden></div>
          <div className="dialog-dugmeler">
            <button type="button" id="zp-tekil-vazgec" className="ghost">Vazgeç</button>
            <button type="submit" id="zp-tekil-kaydet">Kaydet</button>
          </div>
        </form>
      </dialog>

      <dialog id="zp-birlesik-kutu">
        <form id="zp-birlesik-form">
          <div className="dialog-baslik">
            <h2>Yeni birleşik plan</h2>
            <button type="button" className="dialog-kapat" id="zp-birlesik-kapat" aria-label="Kapat">×</button>
          </div>
          <div className="dialog-govde">
            <label>Plan ismi
              <input id="zp-birlesik-isim" type="text" required maxLength={64} placeholder="örn. Ders saatleri (tümü)" />
            </label>
            <label>Üye planlar (tekil)
              <select id="zp-birlesik-uyeler" multiple size={6} required defaultValue={[]}></select>
            </label>
          </div>
          <div id="zp-birlesik-hata" className="hata" hidden></div>
          <div className="dialog-dugmeler">
            <button type="button" id="zp-birlesik-vazgec" className="ghost">Vazgeç</button>
            <button type="submit" id="zp-birlesik-kaydet">Kaydet</button>
          </div>
        </form>
      </dialog>

      <dialog id="kategori-yeni-kutu">
        <div className="dialog-baslik">
          <h2 id="kategori-yeni-baslik">Yeni kategori</h2>
          <button type="button" className="dialog-kapat" id="kategori-yeni-kapat" aria-label="Kapat">×</button>
        </div>
        <form id="kategori-yeni-form">
          <label>Kategori adı
            <input id="kategori-yeni-kategori" type="text" required maxLength={32}
                   placeholder="örn. e_ticaret ya da yeni bir isim" />
          </label>
          <label id="kategori-yeni-ad-etiket">Görünen ad
            <input id="kategori-yeni-ad" type="text" maxLength={60}
                   placeholder="örn. Sağlık — panelde bu şekilde görünür" />
          </label>
          <label>Alan adı
            <input id="kategori-yeni-domain" type="text" required placeholder="örn. ornek.com" />
          </label>
          {/* Platform icin ayri kutu yok: alan adindan otomatik turetiliyor. */}
          <div id="kategori-yeni-hata" className="hata" hidden></div>
          <div id="kategori-yeni-basari" className="basari" hidden>Kayıt gerçekleştirildi.</div>
          <div className="dialog-dugmeler">
            <button type="button" id="kategori-yeni-vazgec" className="ghost">Vazgeç</button>
            <button type="submit">Kaydet</button>
          </div>
        </form>
      </dialog>

      <dialog id="preset-kutu">
        <form id="preset-form">
          <div className="dialog-baslik">
            <h2 id="preset-baslik">Yeni kategori filtresi</h2>
            <button type="button" className="dialog-kapat" id="preset-kapat" aria-label="Kapat">×</button>
          </div>
          <div className="dialog-govde">
            <label>Filtre ismi
              <input id="preset-isim" type="text" required maxLength={64} placeholder="örn. Sınırlı E-ticaret" />
            </label>
            <label>Taban kategori
              <select id="preset-kategori" required defaultValue=""></select>
            </label>

            <div className="tablewrap">
              <table className="grid">
                <thead><tr><th>Platform</th><th>Aksiyon</th></tr></thead>
                <tbody id="preset-platformlar"></tbody>
              </table>
            </div>
            <div id="preset-telemetri-uyari" className="sistem-uyari" hidden>
              Bu platformu engellemek cihaz bildirimlerinin, sistem
              güncellemelerinin veya saat senkronizasyonunun durmasına yol açabilir.
            </div>
          </div>

          <div id="preset-hata" className="hata" hidden></div>
          <div className="dialog-dugmeler">
            <button type="button" id="preset-vazgec" className="ghost">Vazgeç</button>
            <button type="submit" id="preset-kaydet">Kaydet</button>
          </div>
        </form>
      </dialog>
    </>
  )
}

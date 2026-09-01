package controlpanel

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/aydemirbrkay/coredns-lab/auth"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// kategorilerVarsayilanSayfa, ?limit= verilmediginde panele donulen sayfa
// boyutu: kategori basina binlerce girdi birikebiliyor (katalog + kesif
// onaylari), tumunu tek seferde cizmek DOM'u kilitler.
const kategorilerVarsayilanSayfa = 100

// Kategori/servis siniflandirmasinin panel uclari.
//
// Hepsi YONETICI gerektiriyor: siniflandirma degisikligi kategori
// kurallarinin kimi kapsadigini degistirir, yani dolayli olarak
// engellemeyi degistirir.

// handleKategoriler, siniflandirmayi ve servis listesini doner.
//
// Girdi sayisi binlerce olabilir (katalog indirildiyse ~1500, kesif
// onerileri onaylandikca da buyuyor). Tamamini gondermek yerine OZET +
// istege bagli filtre veriyoruz: panel once kategori dagilimini gosteriyor,
// kullanici bir kategoriye tiklayinca yalnizca onun girdileri isteniyor --
// o girdiler de kendi icinde `limit`/`offset` ile SAYFALANIYOR (panel
// sonsuz kaydirmayla sayfa sayfa cekiyor, bkz. controlpanel/web/app.js).
//
// "toplam" alani DEGISMEDI: hala TUM siniflandirilmis alan adi sayisi
// (ust bilgi cubugunda gosteriliyor). Suzgeçlenmis/sayfalanmis kumenin
// toplami ayri bir alanda, "girdiler_toplam", donuyor -- ikisini
// karistirmak ust bilgi cubugunu yanlis gosterirdi.
func handleKategoriler(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	girdiler, toplam, err := store.KategoriGirdileri(0, 0)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	servisler, err := store.Servisler()
	if err != nil {
		writeStoreErr(w, err)
		return
	}

	// Kategori suzgeci: bos ise yalnizca ozet doner, girdiler bos kalir.
	suzgec := strings.TrimSpace(r.URL.Query().Get("kategori"))

	sayimlar := map[string]int{}
	kaynakSayimlari := map[string]int{}
	eslesen := []storage.KategoriGirdisi{}
	for _, g := range girdiler {
		sayimlar[g.Kategori]++
		kaynakSayimlari[g.Kaynak]++
		if suzgec != "" && g.Kategori == suzgec {
			eslesen = append(eslesen, g)
		}
	}

	limit := kategorilerVarsayilanSayfa
	if v, hata := strconv.Atoi(r.URL.Query().Get("limit")); hata == nil && v > 0 {
		limit = v
	}
	offset := 0
	if v, hata := strconv.Atoi(r.URL.Query().Get("offset")); hata == nil && v > 0 {
		offset = v
	}
	girdilerToplam := len(eslesen)
	baslangic := offset
	if baslangic > girdilerToplam {
		baslangic = girdilerToplam
	}
	// "limit" client'tan geliyor ve asiri buyuk olabilir (ornegin
	// math.MaxInt64) -- once girdilerToplam'a KIRPILMADAN "baslangic + limit"
	// toplamini almak int TASMASINA (ve dolayisiyla negatif bir "bitis"
	// degeriyle slice panige) yol acabilirdi. Bunun yerine kalan satir
	// sayisiyla sinirliyoruz, boylece toplam asla girdilerToplam'i gecmiyor.
	kalan := girdilerToplam - baslangic
	if limit > kalan {
		limit = kalan
	}
	bitis := baslangic + limit
	sayfa := eslesen[baslangic:bitis]

	if servisler == nil {
		servisler = []storage.Servis{}
	}
	writeJSON(w, map[string]any{
		"kategoriler":     sayimlar,
		"kaynaklar":       kaynakSayimlari,
		"toplam":          toplam,
		"servisler":       servisler,
		"girdiler":        sayfa,
		"girdiler_toplam": girdilerToplam,
		"katalog_hazir":   kaynakSayimlari[storage.KaynakKatalog] > 0,
	})
}

// handleKategoriYaz, bir alan adina ELLE siniflandirma atar.
//
// "elle" en yuksek oncelikli kaynak: katalog yeniden indirildiginde bu
// duzeltme korunur (bkz. storage/kategori.go).
func handleKategoriYaz(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	var govde struct {
		Domain   string `json:"domain"`
		Kategori string `json:"kategori"`
		ServisID string `json:"servis_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}
	if strings.TrimSpace(govde.Domain) == "" || strings.TrimSpace(govde.Kategori) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("alan adi ve kategori zorunlu"))
		return
	}

	if err := store.KategoriYaz([]storage.KategoriGirdisi{{
		Domain:   govde.Domain,
		Kategori: govde.Kategori,
		ServisID: govde.ServisID,
	}}, storage.KaynakElle); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "kategori_yaz",
		fmt.Sprintf("%s -> %s", govde.Domain, govde.Kategori), istemciIP(r))

	// Siniflandirma degisti: dnsfilter trie'yi yeniden kursun. Bu satir
	// olmadan kategori kurallari eski siniflandirmayla eslesmeye devam
	// ederdi.
	state.KurallariYenile()

	writeJSON(w, map[string]any{"ok": true})
}

// handleKategoriSil, bir alan adinin siniflandirmasini kaldirir.
func handleKategoriSil(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	domain := r.PathValue("domain")
	if err := store.KategoriSil(domain); err != nil {
		if errors.Is(err, storage.ErrKategoriYok) {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "kategori_sil", domain, istemciIP(r))
	state.KurallariYenile()

	writeJSON(w, map[string]any{"ok": true})
}

// katalogKaynagi, testlerin sahte bir sunucuya yonlendirebilmesi icin
// degisken. Uretimde sifir degeri (varsayilan AdGuard adresi) kullanilir.
var katalogKaynagi = &storage.KatalogKaynagi{}

// handleKatalogIndir, servis katalogunu indirip ice aktarir.
//
// SENKRON calisiyor (arka plana atilmiyor): kullanici dugmeye basip
// sonucu gormeli. Indirme birkac saniye surer; panel bu sure boyunca
// "indiriliyor" gosteriyor.
//
// Bos ya da bozuk katalog MEVCUT siniflandirmayi bozmaz: KatalogIceAktar
// bos girdiyi reddediyor ve "elle" duzeltmeler zaten daha yuksek
// oncelikte (bkz. storage/katalog.go).
func handleKatalogIndir(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	servisler, girdiler, err := katalogKaynagi.Indir(r.Context())
	if err != nil {
		// Ag hatasi: 502. Sunucumuzun degil, dis kaynagin sorunu --
		// kullaniciya "tekrar dene" demek anlamli.
		writeErr(w, http.StatusBadGateway, err)
		return
	}

	n, err := store.KatalogIceAktar(servisler, girdiler)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "katalog_indir",
		fmt.Sprintf("%d servis, %d alan adi", len(servisler), n), istemciIP(r))

	state.KurallariYenile()

	writeJSON(w, map[string]any{
		"ok":       true,
		"servis":   len(servisler),
		"alan_adi": n,
	})
}

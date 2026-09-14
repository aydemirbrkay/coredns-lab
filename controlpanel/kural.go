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

// --------------------------------------------------------------------
// kural.go
// --------------------------------------------------------------------

// Politika kurallarinin panel uclari.
//
// Hepsi YONETICI gerektiriyor (bkz. buildMux): kural yazmak agdaki herkesi
// etkileyen bir eylem, izleyici rolunun isi degil.
//
// Her yazma DENETIM KAYDINA gecer -- kimin neyi engelledigi sorusunun
// cevabi olmali.

// itoa, kural id'sini metne cevirir (testler de kullaniyor).
func itoa(id int64) string { return strconv.FormatInt(id, 10) }

// handleKurallar, tum kurallari listeler.
func handleKurallar(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	kurallar, err := store.Kurallar()
	if err != nil {
		writeStoreErr(w, err)
		return
	}

	// Kapsam SUNUCU TARAFINDA uygulaniyor -- yalnizca CIHAZA ozel kurallar
	// (kapsam_tipi="cihaz") suzuluyor; global/kategori/servis/grup kurallari
	// tek bir cihazi isaret etmedigi icin kapsam disi kalmiyor. Onceden
	// kapsami daraltilmis bir yonetici, gormemesi gereken cihazlarin IP'lerini
	// ve o cihazlara uygulanan kurallari (dolayisiyla ne izlendiklerini)
	// tam listede gorebiliyordu.
	kapsam := kullaniciKapsami(r)
	suzulmus := kurallar[:0:0]
	for _, k := range kurallar {
		if k.KapsamTipi == "cihaz" && !kapsamdaMi(kapsam, k.Kapsam) {
			continue
		}
		suzulmus = append(suzulmus, k)
	}
	kurallar = suzulmus

	if kurallar == nil {
		// JSON'da null DEGIL [] donuyoruz: panel .map cagiriyor ve
		// null'da patlardi.
		kurallar = []storage.Kural{}
	}
	writeJSON(w, kurallar)
}

// handleKuralEkle, kural yazar ya da var olani gunceller.
func handleKuralEkle(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	var govde struct {
		HedefTipi  string `json:"hedef_tipi"`
		Hedef      string `json:"hedef"`
		Aksiyon    string `json:"aksiyon"`
		KapsamTipi string `json:"kapsam_tipi"`
		Kapsam     string `json:"kapsam"`
		Esleme     string `json:"esleme"`
		Oncelik    int    `json:"oncelik"`
	}
	// Govde kucuk; sinir koyup okuyoruz ki bozuk bir istek bellek
	// sismesine yol acmasin (handleSetDeviceName ile ayni desen).
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())

	// Dogrulamanin TAMAMI depo katmaninda (storage.kuraliDogrula):
	// normallestirme, aksiyon/tip denetimi, bos ve cok uzun hedef. Burada
	// ikinci bir kopya tutmuyoruz -- ikisi ayrisirsa panelden gecen bir
	// deger dogrudan cagride reddedilir ya da tersi olurdu.
	//
	// Donen hata ISTEMCI hatasi sayiliyor (400): bu uca yalnizca panel
	// formu ve elle yazilan istekler geliyor, hepsi de girdi hatasi.
	if _, err := store.KuralEkle(storage.Kural{
		HedefTipi:  govde.HedefTipi,
		Hedef:      govde.Hedef,
		Aksiyon:    govde.Aksiyon,
		KapsamTipi: govde.KapsamTipi,
		Kapsam:     govde.Kapsam,
		Esleme:     govde.Esleme,
		Oncelik:    govde.Oncelik,
		Olusturan:  u.Ad,
	}); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	denetle(u.Ad, "kural_ekle",
		fmt.Sprintf("%s -> %s", govde.Hedef, govde.Aksiyon), istemciIP(r))

	// dnsfilter'i UYANDIR. Bu satir olmadan kural veritabaninda durur ama
	// DNS yolunda hicbir sey degismez: kullanici "engelle" der, panel
	// "tamam" der ve site acilmaya devam ederdi.
	state.KurallariYenile()

	writeJSON(w, map[string]any{"ok": true})
}

// handleKuralOnizleme, bir kural KAYDEDILMEDEN ONCE onun tahmini
// etkisini gosterir ("bu kural neleri kapatacak", bkz. proje raporu
// Grup 3.9). SALT OKUNUR -- yazma yapmiyor, denetim kaydina GECMIYOR
// (bir onizleme bir eylem degil, kullanicinin daha kural bile
// olusturmadan yaptigi bir sorgu).
//
// hedef/esleme URL SORGU PARAMETRESI (govde degil): panel kullanicinin
// HER TUS VURUSUNDA cagirabilmesi icin GET, boylece tarayici istekleri
// iptal edip yeniden baslatabiliyor (fetch AbortController) ve istek
// gorunur/loglanabilir kaliyor.
func handleKuralOnizleme(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	hedef := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("hedef")))
	esleme := r.URL.Query().Get("esleme")

	sonuc, err := store.OlasiEslesmeler(hedef, esleme)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, sonuc)
}

// handleKuralGuncelle, VAR OLAN bir kurali id'siyle gunceller.
//
// Neden ayri bir uc: POST /api/kurallar ustune yazarken HEDEF ADINA
// bakiyor, dolayisiyla bir kuralin adini degistiremiyor -- yeni bir
// kural aciyor. Panelde "kurala tikla, duzenle" akisinin calismasi
// (yalnizca eslemeyi ya da engel/yonlendir secimini degistirmek dahil)
// icin satirin KIMLIGI uzerinden guncelleme gerekiyordu.
func handleKuralGuncelle(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("gecersiz kural id: %q", r.PathValue("id")))
		return
	}

	var govde struct {
		HedefTipi  string `json:"hedef_tipi"`
		Hedef      string `json:"hedef"`
		Aksiyon    string `json:"aksiyon"`
		KapsamTipi string `json:"kapsam_tipi"`
		Kapsam     string `json:"kapsam"`
		Esleme     string `json:"esleme"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())

	// Olusturan GUNCELLENIYOR: bir kurali kim en son degistirdiyse
	// panelde o gorunmeli -- "bu engeli kim koydu" sorusunun cevabi
	// artik "kim yazdi" degil "kim birakti" olmali. Kuralin ilk halini
	// kim yazdi sorusunun cevabi denetim kaydinda duruyor.
	if err := store.KuralGuncelle(id, storage.Kural{
		HedefTipi:  govde.HedefTipi,
		Hedef:      govde.Hedef,
		Aksiyon:    govde.Aksiyon,
		KapsamTipi: govde.KapsamTipi,
		Kapsam:     govde.Kapsam,
		Esleme:     govde.Esleme,
		Olusturan:  u.Ad,
	}); err != nil {
		if errors.Is(err, storage.ErrKuralYok) {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		if errors.Is(err, storage.ErrKuralCakismasi) {
			writeErr(w, http.StatusConflict, err)
			return
		}
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	denetle(u.Ad, "kural_guncelle",
		fmt.Sprintf("id=%d -> %s -> %s", id, govde.Hedef, govde.Aksiyon), istemciIP(r))

	// KuralEkle/KuralSil ile ayni sebep: bu satir olmadan degisiklik
	// veritabaninda durur, DNS yolunda hicbir sey degismezdi.
	state.KurallariYenile()

	writeJSON(w, map[string]any{"ok": true})
}

// handleKuralSil, kurali kaldirir.
func handleKuralSil(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("gecersiz kural id: %q", r.PathValue("id")))
		return
	}

	// SILMEDEN ONCE okunuyor: aksi halde silinen kuralin ICERIGI (hangi
	// alan adi, hangi aksiyon) hicbir yerde kalmaz -- ne panelde ne
	// denetim izinde. Okuma basarisiz olsa BILE silme islemi engellenmez
	// (denetim detayi eksik kalir, id ile geri dusulur) -- bir kuralin
	// SILINEBILMESI, gecmisinin tam kaydedilebilmesinden daha oncelikli.
	detay := itoa(id)
	if eski, kerr := store.Kural(id); kerr == nil {
		detay = fmt.Sprintf("id=%d %s -> %s", id, eski.Hedef, eski.Aksiyon)
	}

	if err := store.KuralSil(id); err != nil {
		// Olmayan kural 404: panel "silindi" deyip kural durmaya devam
		// etmemeli.
		if errors.Is(err, storage.ErrKuralYok) {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		writeStoreErr(w, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "kural_sil", detay, istemciIP(r))

	state.KurallariYenile()

	writeJSON(w, map[string]any{"ok": true})
}

// --------------------------------------------------------------------
// zamanplani.go
// --------------------------------------------------------------------

// Zaman planlari uclari: M6 zamanlama CRUD'u. Atama/preset girdisine
// BAGLAMA (zaman_plani_id) ayri uclarda DEGIL, mevcut filtre-atama ve
// kategori-presetleri govdelerinin genisletilmis halinde (bkz.
// controlpanel/kategori.go, preset/atama bolumleri).

// handleZamanPlanlari, tum zaman planlarini doner.
func handleZamanPlanlari(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	planlar, err := store.ZamanPlanlari()
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if planlar == nil {
		planlar = []storage.ZamanPlani{}
	}
	writeJSON(w, planlar)
}

type zamanPlaniGovde struct {
	Isim      string                 `json:"isim"`
	Tur       string                 `json:"tur"`
	Araliklar []storage.ZamanAraligi `json:"araliklar"`
	Uyeler    []int64                `json:"uyeler"`
}

// handleZamanPlaniOlustur, yeni bir plan (tekil ya da birlesik) yazar.
func handleZamanPlaniOlustur(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	var govde zamanPlaniGovde
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}

	id, err := store.ZamanPlaniOlustur(storage.ZamanPlani{
		Isim: govde.Isim, Tur: govde.Tur, Araliklar: govde.Araliklar, Uyeler: govde.Uyeler,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "zaman_plani_olustur", fmt.Sprintf("%s (%s)", govde.Isim, govde.Tur), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true, "id": id})
}

// handleZamanPlaniGuncelle, var olan bir plani gunceller.
func handleZamanPlaniGuncelle(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("gecersiz plan id: %q", r.PathValue("id")))
		return
	}

	var govde zamanPlaniGovde
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}

	if err := store.ZamanPlaniGuncelle(id, storage.ZamanPlani{
		Isim: govde.Isim, Tur: govde.Tur, Araliklar: govde.Araliklar, Uyeler: govde.Uyeler,
	}); err != nil {
		if errors.Is(err, storage.ErrZamanPlaniYok) {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "zaman_plani_guncelle", fmt.Sprintf("id=%d %s", id, govde.Isim), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true})
}

// handleZamanPlaniSil, kullanimda olmayan bir plani siler.
func handleZamanPlaniSil(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("gecersiz plan id: %q", r.PathValue("id")))
		return
	}

	if err := store.ZamanPlaniSil(id); err != nil {
		if errors.Is(err, storage.ErrZamanPlaniYok) {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		if errors.Is(err, storage.ErrZamanPlaniKullanimda) {
			writeErr(w, http.StatusConflict, err)
			return
		}
		writeStoreErr(w, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "zaman_plani_sil", strconv.FormatInt(id, 10), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true})
}

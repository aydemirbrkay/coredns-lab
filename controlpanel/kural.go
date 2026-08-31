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
	denetle(u.Ad, "kural_sil", itoa(id), istemciIP(r))

	state.KurallariYenile()

	writeJSON(w, map[string]any{"ok": true})
}

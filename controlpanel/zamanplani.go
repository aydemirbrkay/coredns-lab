// Zaman planlari uclari: M6 zamanlama CRUD'u. Atama/preset girdisine
// BAGLAMA (zaman_plani_id) ayri uclarda DEGIL, mevcut filtre-atama ve
// kategori-presetleri govdelerinin genisletilmis halinde (bkz.
// controlpanel/atama.go, controlpanel/preset.go).
package controlpanel

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/aydemirbrkay/coredns-lab/auth"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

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

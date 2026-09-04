// Filtre atama uclari: bir preset'in bir cihaza/gruba baglanmasi/
// kaldirilmasi. Preset TANIMI preset.go'da.
package controlpanel

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/aydemirbrkay/coredns-lab/auth"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// handleFiltreAtama, bir kapsamin (cihaz/grup) guncel atamalarini doner.
func handleFiltreAtama(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	kapsamTipi := r.URL.Query().Get("kapsam_tipi")
	kapsamDegeri := r.URL.Query().Get("kapsam")

	atamalar, err := store.PresetAtamalari(kapsamTipi, kapsamDegeri)
	if err != nil {
		writeStoreErr(w, err)
		return
	}

	// Kapsam SUNUCU TARAFINDA uygulaniyor -- handleKurallar ile AYNI ilke
	// (bkz. o yorum): yalnizca CIHAZA ozel atamalar suzuluyor, grup
	// atamalari kapsam disi kalmiyor.
	kullaniciKapsam := kullaniciKapsami(r)
	suzulmus := atamalar[:0:0]
	for _, a := range atamalar {
		if a.KapsamTipi == "cihaz" && !kapsamdaMi(kullaniciKapsam, a.Kapsam) {
			continue
		}
		suzulmus = append(suzulmus, a)
	}
	atamalar = suzulmus

	if atamalar == nil {
		atamalar = []storage.PresetAtama{}
	}
	writeJSON(w, atamalar)
}

// handleFiltreAtamaYaz, bir presetin atanmasini ya da kaldirilmasini
// (preset_id null) isler.
func handleFiltreAtamaYaz(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	var govde struct {
		KapsamTipi   string `json:"kapsam_tipi"`
		Kapsam       string `json:"kapsam"`
		Kategori     string `json:"kategori"`
		PresetID     *int64 `json:"preset_id"`
		ZamanPlaniID *int64 `json:"zaman_plani_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())

	if govde.PresetID == nil {
		if err := store.AtamaKaldir(govde.KapsamTipi, govde.Kapsam, govde.Kategori); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		denetle(u.Ad, "filtre_atama_kaldir",
			fmt.Sprintf("%s:%s / %s", govde.KapsamTipi, govde.Kapsam, govde.Kategori), istemciIP(r))
	} else {
		if err := store.AtamaYap(storage.PresetAtama{
			KapsamTipi: govde.KapsamTipi, Kapsam: govde.Kapsam,
			Kategori: govde.Kategori, PresetID: *govde.PresetID,
			ZamanPlaniID: govde.ZamanPlaniID,
		}, u.Ad); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		denetle(u.Ad, "filtre_atama",
			fmt.Sprintf("%s:%s / %s -> preset %d", govde.KapsamTipi, govde.Kapsam, govde.Kategori, *govde.PresetID),
			istemciIP(r))
	}

	state.KurallariYenile()
	writeJSON(w, map[string]any{"ok": true})
}

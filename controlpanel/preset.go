// Kategori preseti uclari: adlandirilmis, yeniden kullanilabilir filtre
// profillerinin CRUD'u. Atama (bir preset'i bir cihaza/gruba baglama)
// atama.go'da.
package controlpanel

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/aydemirbrkay/coredns-lab/auth"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// presetYaniti, Preset'e panelin listede gosterdigi "kullanim sayisi"
// sutununu ekleyen sarma tipi. storage.Preset'e eklenmiyor: bu tumuyle
// sunum katmanina ait, hesaplanmis bir alan, veritabaninda karsiligi yok.
type presetYaniti struct {
	storage.Preset
	Kullanim int `json:"kullanim"`
}

// handlePresetler, tum presetleri kullanim sayilariyla birlikte listeler.
func handlePresetler(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	presetler, err := store.Presetler()
	if err != nil {
		writeStoreErr(w, err)
		return
	}

	atamalar, err := store.PresetAtamalari("", "")
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	sayilar := map[int64]int{}
	for _, a := range atamalar {
		sayilar[a.PresetID]++
	}

	out := make([]presetYaniti, 0, len(presetler))
	for _, p := range presetler {
		out = append(out, presetYaniti{Preset: p, Kullanim: sayilar[p.ID]})
	}
	writeJSON(w, out)
}

type presetGovde struct {
	Isim              string                `json:"isim"`
	TabanKategori     string                `json:"taban_kategori"`
	VarsayilanAksiyon string                `json:"varsayilan_aksiyon"`
	Girdiler          []storage.PresetGirdi `json:"girdiler"`
}

// handlePresetOlustur, yeni bir preset yazar.
func handlePresetOlustur(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	var govde presetGovde
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}

	id, err := store.PresetOlustur(storage.Preset{
		Isim: govde.Isim, TabanKategori: govde.TabanKategori,
		VarsayilanAksiyon: govde.VarsayilanAksiyon, Girdiler: govde.Girdiler,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "preset_olustur",
		fmt.Sprintf("%s (%s)", govde.Isim, govde.TabanKategori), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true, "id": id})
}

// handlePresetGuncelle, var olan bir preseti gunceller.
func handlePresetGuncelle(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("gecersiz preset id: %q", r.PathValue("id")))
		return
	}

	var govde presetGovde
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	if err := store.PresetGuncelle(id, storage.Preset{
		Isim: govde.Isim, TabanKategori: govde.TabanKategori,
		VarsayilanAksiyon: govde.VarsayilanAksiyon, Girdiler: govde.Girdiler,
	}, u.Ad); err != nil {
		if errors.Is(err, storage.ErrPresetYok) {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	denetle(u.Ad, "preset_guncelle", fmt.Sprintf("id=%d %s", id, govde.Isim), istemciIP(r))
	state.KurallariYenile()

	writeJSON(w, map[string]any{"ok": true})
}

// handlePresetSil, kullanimda olmayan bir preseti siler.
func handlePresetSil(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("gecersiz preset id: %q", r.PathValue("id")))
		return
	}

	if err := store.PresetSil(id); err != nil {
		if errors.Is(err, storage.ErrPresetYok) {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		if errors.Is(err, storage.ErrPresetKullanimda) {
			writeErr(w, http.StatusConflict, err)
			return
		}
		writeStoreErr(w, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "preset_sil", strconv.FormatInt(id, 10), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true})
}

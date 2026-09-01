// Kesif onerileri uclari: tarama tetikleme, listeleme, onaylama, toplu
// onaylama, reddetme. Is mantigi storage/kesif.go'da; burasi SADECE
// HTTP govde cozme/yazma ve yetkilendirme.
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

// handleKesifOnerileri, bekleyen tum kesif onerilerini doner.
func handleKesifOnerileri(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	oneriler, err := store.KesifOnerileri()
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if oneriler == nil {
		oneriler = []storage.KesifOnerisi{}
	}
	writeJSON(w, oneriler)
}

// handleKesifTara, Gecis A'yi (isim eslesmesi) manuel tetikler.
func handleKesifTara(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	yeni, havuzTasti, err := store.KesifTaraIsimEslesmesi()
	if err != nil {
		writeStoreErr(w, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "kesif_tara", fmt.Sprintf("yeni=%d", yeni), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true, "yeni": yeni, "havuz_tasti": havuzTasti})
}

type kesifOnayGovde struct {
	KapsamModu string `json:"kapsam_modu"`
}

// handleKesifOnayla, TEK bir oneriyi onaylar.
func handleKesifOnayla(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("gecersiz oneri id: %q", r.PathValue("id")))
		return
	}
	var govde kesifOnayGovde
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}
	if govde.KapsamModu == "" {
		govde.KapsamModu = "fqdn"
	}

	u, _ := auth.KullaniciCtx(r.Context())
	if err := store.KesifOnayla(id, u.Ad, govde.KapsamModu); err != nil {
		if errors.Is(err, storage.ErrKesifOnerisiYok) {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	state.KurallariYenile()
	denetle(u.Ad, "kesif_onayla", strconv.FormatInt(id, 10), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true})
}

type kesifTopluOnayGovde struct {
	Idler      []int64 `json:"idler"`
	KapsamModu string  `json:"kapsam_modu"`
}

// handleKesifTopluOnayla, birden fazla oneriyi TEK trie yeniden kurma
// maliyetiyle onaylar.
func handleKesifTopluOnayla(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	var govde kesifTopluOnayGovde
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}
	if govde.KapsamModu == "" {
		govde.KapsamModu = "fqdn"
	}
	if len(govde.Idler) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("idler bos olamaz"))
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	if err := store.KesifTopluOnayla(govde.Idler, u.Ad, govde.KapsamModu); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	state.KurallariYenile()
	denetle(u.Ad, "kesif_toplu_onayla", fmt.Sprintf("%d oneri", len(govde.Idler)), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true})
}

// handleKesifReddet, bir oneriyi reddeder.
func handleKesifReddet(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("gecersiz oneri id: %q", r.PathValue("id")))
		return
	}

	if err := store.KesifReddet(id); err != nil {
		if errors.Is(err, storage.ErrKesifOnerisiYok) {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		writeStoreErr(w, err)
		return
	}
	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "kesif_reddet", strconv.FormatInt(id, 10), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true})
}

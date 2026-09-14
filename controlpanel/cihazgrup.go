// Cihaz grubu ucu: Kullanicilar sekmesinden cihazlari misafir/admin/calisan
// gruplarina atamak icin.
package controlpanel

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"

	"github.com/aydemirbrkay/coredns-lab/auth"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
)

// handleCihazGrupYaz, bir cihazi bir gruba atar. Bos grup, atamayi kaldirir.
func handleCihazGrupYaz(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	ip := r.PathValue("ip")
	// Adres AYRISTIRILIYOR: handleSetDeviceName (api.go) ile AYNI gerekce
	// -- dogrulanmazsa cihaz_gruplari tablosuna sinirsiz sahte satir
	// yazilabilir (kanit tabanli denetimde bulundu, panelin kardes ucu
	// zaten bu kontrolu tasiyordu, bu uc atlanmisti).
	if _, err := netip.ParseAddr(ip); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("gecersiz istemci adresi %q", ip))
		return
	}

	// Kapsam SUNUCU TARAFINDA uygulaniyor -- handleKurallar ile AYNI ilke
	// (bkz. o yorum): kapsami daraltilmis bir yonetici, gormemesi gereken
	// bir cihazi bir gruba atayamamali (goremedigi bir cihazi degistirmek,
	// kapsamin amacini kismen bosa cikarirdi).
	if !kapsamdaMi(kullaniciKapsami(r), ip) {
		writeErr(w, http.StatusForbidden, fmt.Errorf("bu cihaz gorebileceğin kapsamin disinda: %q", ip))
		return
	}

	var govde struct {
		Grup string `json:"grup"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}

	if err := store.CihazGrubuYaz(ip, govde.Grup); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	detay := ip + " -> (kaldirildi)"
	if govde.Grup != "" {
		detay = ip + " -> " + govde.Grup
	}
	denetle(u.Ad, "cihaz_grubu", detay, istemciIP(r))

	// Grup atamasi bir kapsam degisikligi: dnsfilter'in cihaz/grup
	// kapsamli kurallari onceden var olsa bile bu cihaz artik farkli bir
	// grup uyeligiyle esleseceginden kural kumesi yeniden yuklenmeli.
	state.KurallariYenile()

	writeJSON(w, map[string]any{"ok": true})
}

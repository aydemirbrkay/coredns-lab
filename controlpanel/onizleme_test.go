package controlpanel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

func onizlemeIstegi(t *testing.T, hedef, esleme string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet,
		"/api/kurallar/onizleme?hedef="+hedef+"&esleme="+esleme, nil)
	handleKuralOnizleme(rec, r)
	return rec
}

// handleKuralOnizleme SALT OKUNUR calismali: gecmis sorgulardan eslesen
// alan adlarini gosterir, hicbir kural YAZMAZ.
func TestKuralOnizlemeEslesenleriGosterir(t *testing.T) {
	store := state.Store()
	if store == nil {
		t.Skip("store hazir degil")
	}
	simdi := time.Now().Add(-time.Minute)
	if _, err := store.WriteBatch([]storage.Event{
		{TS: simdi, ClientIP: "10.0.0.1", QName: "twitch.tv", QType: "A", Rcode: "NOERROR", Decision: "allow"},
		{TS: simdi, ClientIP: "10.0.0.1", QName: "www.twitch.tv", QType: "A", Rcode: "NOERROR", Decision: "allow"},
		{TS: simdi, ClientIP: "10.0.0.1", QName: "nottwitch.tv", QType: "A", Rcode: "NOERROR", Decision: "allow"},
	}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	// Kural sayisi ONCEDEN not ediliyor -- store PAKETTEKI TUM testler
	// arasinda PAYLASILIYOR (bkz. TestMain), bu yuzden "bos olmali"
	// varsayilamaz; yalniz "DEGISMEMELI" kanitlanabilir.
	oncekiKurallar, _ := store.Kurallar()

	rec := onizlemeIstegi(t, "twitch.tv", "alt_alan_adlari")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d dondu: %s", rec.Code, rec.Body)
	}

	var sonuc storage.OlasiEslesmelerSonucu
	if err := json.Unmarshal(rec.Body.Bytes(), &sonuc); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	if len(sonuc.Eslesenler) != 2 {
		t.Errorf("%d eslesen var, 2 olmaliydi (twitch.tv + www.twitch.tv): %+v", len(sonuc.Eslesenler), sonuc.Eslesenler)
	}
	for _, e := range sonuc.Eslesenler {
		if e.Domain == "nottwitch.tv" {
			t.Error("nottwitch.tv yanlislikla eslesti")
		}
	}

	// Kural YAZILMADI: onizleme sonrasi kural SAYISI DEGISMEMELI.
	sonrakiKurallar, _ := store.Kurallar()
	if len(sonrakiKurallar) != len(oncekiKurallar) {
		t.Errorf("onizleme kural yazmis: once=%d sonra=%d", len(oncekiKurallar), len(sonrakiKurallar))
	}
}

// Bos hedef 200 donmeli (bos sonucla), 400/500 DEGIL -- panel kullanici
// daha yazmaya BASLAMADAN bu ucu cagirabilir.
func TestKuralOnizlemeBosHedef200Doner(t *testing.T) {
	if state.Store() == nil {
		t.Skip("store hazir degil")
	}
	rec := onizlemeIstegi(t, "", "tam")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d dondu: %s", rec.Code, rec.Body)
	}
	var sonuc storage.OlasiEslesmelerSonucu
	if err := json.Unmarshal(rec.Body.Bytes(), &sonuc); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	if len(sonuc.Eslesenler) != 0 {
		t.Errorf("bos hedef icin eslesen donmemeliydi: %+v", sonuc.Eslesenler)
	}
}

// Buyuk/kucuk harf ve bosluk normallestirilmeli -- kullanici "  Twitch.tv "
// yazarken paneldeki onizleme de "twitch.tv" gibi davranmali.
func TestKuralOnizlemeHedefiNormallestirir(t *testing.T) {
	store := state.Store()
	if store == nil {
		t.Skip("store hazir degil")
	}
	simdi := time.Now().Add(-time.Minute)
	if _, err := store.WriteBatch([]storage.Event{
		{TS: simdi, ClientIP: "10.0.0.2", QName: "twitch.tv", QType: "A", Rcode: "NOERROR", Decision: "allow"},
	}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	rec := onizlemeIstegi(t, "%20TWITCH.TV%20", "tam")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d dondu: %s", rec.Code, rec.Body)
	}
	var sonuc storage.OlasiEslesmelerSonucu
	_ = json.Unmarshal(rec.Body.Bytes(), &sonuc)
	if len(sonuc.Eslesenler) != 1 || sonuc.Eslesenler[0].Domain != "twitch.tv" {
		t.Errorf("eslesenler = %+v, [twitch.tv] olmaliydi", sonuc.Eslesenler)
	}
}

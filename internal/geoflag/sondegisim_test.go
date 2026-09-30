package geoflag

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestSonDegisimHEADIleLastModifiedOkur(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead {
			t.Errorf("method = %s, beklenen HEAD", r.Method)
		}
		if r.URL.Path != "/GeoLite2-Country/download" || r.URL.Query().Get("suffix") != "tar.gz" {
			t.Errorf("adres = %s", r.URL.String())
		}
		if u, p, ok := r.BasicAuth(); !ok || u != "hesap" || p != "anahtar" {
			t.Errorf("Basic Auth eksik/yanlis")
		}
		w.Header().Set("Last-Modified", "Tue, 29 Sep 2026 17:01:08 GMT")
	}))
	defer srv.Close()

	g := &Guncelleyici{HesapID: "hesap", Anahtar: "anahtar", adres: srv.URL, istemci: srv.Client()}
	zaman, biliniyor, err := g.SonDegisim(context.Background())
	if err != nil || !biliniyor {
		t.Fatalf("SonDegisim: biliniyor=%v err=%v", biliniyor, err)
	}
	if beklenen := time.Date(2026, 9, 29, 17, 1, 8, 0, time.UTC); !zaman.Equal(beklenen) {
		t.Fatalf("zaman = %v, beklenen %v", zaman, beklenen)
	}
}

// Baslik yoksa hata DEGIL: zaman bilinmiyor, cagiran indirmeyi secer.
func TestSonDegisimBaslikYoksaBilinmiyorDoner(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	g := &Guncelleyici{HesapID: "h", Anahtar: "a", adres: srv.URL, istemci: srv.Client()}
	_, biliniyor, err := g.SonDegisim(context.Background())
	if err != nil || biliniyor {
		t.Fatalf("biliniyor=%v err=%v, beklenen false/nil", biliniyor, err)
	}
}

func TestSonDegisimReddedilinceHataDoner(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	g := &Guncelleyici{HesapID: "h", Anahtar: "a", adres: srv.URL, istemci: srv.Client()}
	if _, _, err := g.SonDegisim(context.Background()); err == nil {
		t.Fatal("401'de hata bekleniyordu")
	}
}

func TestSonDegisimKimlikEksikseIstekAtmaz(t *testing.T) {
	var istekler atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { istekler.Add(1) }))
	defer srv.Close()
	g := &Guncelleyici{adres: srv.URL, istemci: srv.Client()}
	if _, _, err := g.SonDegisim(context.Background()); err == nil {
		t.Fatal("kimliksiz denetimde hata bekleniyordu")
	}
	if istekler.Load() != 0 {
		t.Fatalf("kimliksiz %d istek atildi", istekler.Load())
	}
}

package kural

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func ulkeYapragi(t *testing.T, alan, op, deger string) *Dugum {
	t.Helper()
	var d Dugum
	ham := fmt.Sprintf(`{"field":%q,"operator":%q,"value":%q}`, alan, op, deger)
	if err := json.Unmarshal([]byte(ham), &d); err != nil {
		t.Fatal(err)
	}
	if err := d.Bagla(); err != nil {
		t.Fatalf("Bagla: %v", err)
	}
	return &d
}

func TestIstemciUlkeYapragi(t *testing.T) {
	testler := []struct {
		ad, op, deger, istemci string
		beklenen               bool
	}{
		{"esit eslesir", "=", "GB", "gb", true},
		{"esit eslesmez", "=", "DE", "gb", false},
		{"esit degil eslesir", "!=", "DE", "gb", true},
		{"esit degil eslesmez", "!=", "GB", "gb", false},
		{"bilinmeyende esit yanlis", "=", "GB", "", false},
		{"bilinmeyende esit degil de yanlis", "!=", "GB", "", false},
	}
	for _, tc := range testler {
		t.Run(tc.ad, func(t *testing.T) {
			q := qcTam("ornek.com", "10.0.0.1", "", "")
			q.IstemciUlke = tc.istemci
			if got := ulkeYapragi(t, "istemci_ulke", tc.op, tc.deger).Degerlendir(q); got != tc.beklenen {
				t.Fatalf("Degerlendir = %v, beklenen %v", got, tc.beklenen)
			}
		})
	}
}

// K3: herhangi bir IP X'teyse "= X"; "!= X" bilinen ulkelerin hicbiri X
// degilse. K4: bilinmeyende iki operator de yanlis.
func TestCevapUlkeYapragiHerhangiBiri(t *testing.T) {
	testler := []struct {
		ad, op, deger string
		cevap         []string
		beklenen      bool
	}{
		{"herhangi biri esit", "=", "US", []string{"de", "us"}, true},
		{"hicbiri esit degil", "=", "FR", []string{"de", "us"}, false},
		{"esit degil eslesir", "!=", "FR", []string{"de", "us"}, true},
		{"biri esitse esit degil yanlis", "!=", "US", []string{"de", "us"}, false},
		{"bilinmeyende esit yanlis", "=", "US", nil, false},
		{"bilinmeyende esit degil de yanlis", "!=", "US", nil, false},
	}
	for _, tc := range testler {
		t.Run(tc.ad, func(t *testing.T) {
			q := qcTam("ornek.com", "10.0.0.1", "", "")
			q.CevapUlkeleri = tc.cevap
			if got := ulkeYapragi(t, "cevap_ulke", tc.op, tc.deger).Degerlendir(q); got != tc.beklenen {
				t.Fatalf("Degerlendir = %v, beklenen %v", got, tc.beklenen)
			}
		})
	}
}

func TestBaglaGecersizUlkeKodunuReddeder(t *testing.T) {
	for _, deger := range []string{"DEU", "D1", ""} {
		var d Dugum
		ham := fmt.Sprintf(`{"field":"cevap_ulke","operator":"=","value":%q}`, deger)
		if err := json.Unmarshal([]byte(ham), &d); err != nil {
			t.Fatal(err)
		}
		if err := d.Bagla(); err == nil {
			t.Errorf("%q icin Bagla hata vermeliydi", deger)
		}
	}
}

func profilHam(kosul string) []byte {
	return []byte(`{"ad":"varsayilan","yonlendirmeler":[],"kurallar":[{"id":1,"ad":"k","aksiyon":"block","block_bicimi":"ZERO_IP","kosul":` + kosul + `}]}`)
}

// Spec S5 not 3: "degil(cevap_ulke = TR)" GeoIP kapaliyken HERKESI
// engellerdi -- ulke yapragi hicbir NOT altinda olamaz.
func TestAyristirUlkeYapragiNotAltindaReddedilir(t *testing.T) {
	for _, kosul := range []string{
		`{"combinator":"and","not":true,"rules":[{"field":"cevap_ulke","operator":"=","value":"TR"}]}`,
		`{"combinator":"and","not":true,"rules":[{"combinator":"or","rules":[{"field":"istemci_ulke","operator":"=","value":"TR"}]}]}`,
		`{"combinator":"and","rules":[{"field":"cevap_ulke","operator":"=","value":"TR","not":true}]}`,
	} {
		if _, err := ayristirVeDogrula(profilHam(kosul)); err == nil || !strings.Contains(err.Error(), "degil") {
			t.Errorf("NOT altindaki ulke yapragi reddedilmeliydi (err=%v): %s", err, kosul)
		}
	}
}

func TestAyristirNotOlmayanUlkeKuraliKabulEdilir(t *testing.T) {
	kosul := `{"combinator":"and","rules":[` +
		`{"field":"cevap_ulke","operator":"!=","value":"TR"},` +
		`{"combinator":"or","not":true,"rules":[{"field":"domain","operator":"=","value":"a.com"}]}]}`
	if _, err := ayristirVeDogrula(profilHam(kosul)); err != nil {
		t.Fatalf("NOT'suz ulke kurali kabul edilmeliydi: %v", err)
	}
}

func TestCevapGerektirir(t *testing.T) {
	var derin, yalnizIstemci Dugum
	json.Unmarshal([]byte(`{"combinator":"and","rules":[{"field":"domain","operator":"=","value":"a.com"},`+
		`{"combinator":"or","rules":[{"field":"cevap_ulke","operator":"=","value":"DE"}]}]}`), &derin)
	json.Unmarshal([]byte(`{"combinator":"and","rules":[{"field":"istemci_ulke","operator":"=","value":"DE"}]}`), &yalnizIstemci)
	if !derin.CevapGerektirir() {
		t.Error("derindeki cevap_ulke yapragi gorulmeliydi")
	}
	if yalnizIstemci.CevapGerektirir() {
		t.Error("istemci_ulke yaniti gerektirmez")
	}
}

// Review Focus: kaydedilen deger Redis'e kucuk harfle yazilir ("de") ve
// yeniden yuklemede ayni kural calisir.
func TestUlkeKuraliKaydetYukleGidisDonus(t *testing.T) {
	depo := &sahteDepo{}
	kosul := `{"combinator":"and","rules":[{"field":"cevap_ulke","operator":"=","value":"DE"}]}`
	if err := ProfilKaydet(context.Background(), depo, profilHam(kosul)); err != nil {
		t.Fatalf("ProfilKaydet: %v", err)
	}
	if !strings.Contains(string(depo.sonYazilan), `"field":"cevap_ulke","operator":"=","value":"de"`) {
		t.Fatalf("Redis'e beklenen bicim yazilmadi: %s", depo.sonYazilan)
	}
	Takas(nil)
	t.Cleanup(func() { Takas(nil) })
	if err := YuklePolitika(context.Background(), &sahteDepo{govde: depo.sonYazilan, varMi: true}); err != nil {
		t.Fatalf("YuklePolitika: %v", err)
	}
	q := qcTam("ornek.com", "10.0.0.1", "", "")
	q.CevapUlkeleri = []string{"de"}
	if !Aktif().Kurallar[0].Kosul.Degerlendir(q) {
		t.Fatal("yeniden yuklenen ulke kurali eslesmeliydi")
	}
}

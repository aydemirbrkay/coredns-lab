package kural

import (
	"net"
	"slices"
	"testing"
)

func TestGrupTekIPVeCIDRUyesi(t *testing.T) {
	liste := []Grup{{ID: 1, Ad: " misafir ", Uyeler: []string{"10.38.0.14", " 10.38.1.0/24 ", "", "2001:db8::1"}}}
	gruplar, err := gruplariDerle(liste)
	if err != nil {
		t.Fatalf("gruplariDerle: %v", err)
	}
	g := gruplar[1]
	if g.Ad != "misafir" || !slices.Equal(g.Uyeler, []string{"10.38.0.14", "10.38.1.0/24", "2001:db8::1"}) {
		t.Fatalf("normallestirme: ad=%q uyeler=%v", g.Ad, g.Uyeler)
	}
	testler := []struct {
		ip       string
		beklenen bool
	}{
		{"10.38.0.14", true},
		{"10.38.1.77", true},
		{"10.38.0.15", false},
		{"2001:db8::1", true},
		{"2001:db8::2", false},
	}
	for _, tc := range testler {
		if got := g.Icerir(net.ParseIP(tc.ip)); got != tc.beklenen {
			t.Errorf("Icerir(%s) = %v, beklenen %v", tc.ip, got, tc.beklenen)
		}
	}
	if g.Icerir(nil) {
		t.Error("nil IP icerilmemeli")
	}
}

// Uyesiz grup REDDEDILIR: aksi halde "grup != bos-grup" TUM istemcilerle
// eslesen, belgelenmemis bir tuzak oluyordu (bulgu 1a-8).
func TestUyesizGrupReddedilir(t *testing.T) {
	testler := map[string][]Grup{
		"uyeler hic verilmemis":         {{ID: 1, Ad: "bos"}},
		"uyeler hepsi bosluk/bos satir": {{ID: 1, Ad: "bos", Uyeler: []string{"", "   "}}},
	}
	for ad, liste := range testler {
		if _, err := gruplariDerle(liste); err == nil {
			t.Errorf("%s: uyesiz grup icin hata bekleniyordu", ad)
		}
	}
}

// Grup.Icerir, aglar hic derlenmemisse (sifir deger) PANIK ATMADAN
// false doner -- uyesiz grup artik olusturulamadigi icin bu durum
// yalnizca dogrudan struct kurulan (derlemeden gecmemis) bir Grup'ta
// ortaya cikar.
func TestIcerirDerlenmemisGrupdaFalseDoner(t *testing.T) {
	var g Grup
	if g.Icerir(net.ParseIP("10.0.0.1")) {
		t.Fatal("aglari olmayan grup hicbir IP'yi icermemeli")
	}
}

func TestGruplariDerleHatalar(t *testing.T) {
	testler := map[string][]Grup{
		"id sifir":   {{ID: 0, Ad: "a"}},
		"ad bos":     {{ID: 1, Ad: "  "}},
		"tekrar id":  {{ID: 1, Ad: "a"}, {ID: 1, Ad: "b"}},
		"bozuk ip":   {{ID: 1, Ad: "a", Uyeler: []string{"kotu-ip"}}},
		"bozuk cidr": {{ID: 1, Ad: "a", Uyeler: []string{"10.0.0.0/33"}}},
	}
	for ad, liste := range testler {
		if _, err := gruplariDerle(liste); err == nil {
			t.Errorf("%s: hata bekleniyordu", ad)
		}
	}
}

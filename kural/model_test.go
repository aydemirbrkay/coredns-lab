package kural

import (
	"testing"

	"github.com/aydemirbrkay/coredns-lab/internal/karar"
)

func TestKayitAksiyonuEslesmesi(t *testing.T) {
	vakalar := []struct{ giris, beklenen string }{
		{Allow, karar.Allow},
		{Block, karar.Block},
		{Yonlendir, karar.Deny},
		{"bilinmeyen", karar.Allow}, // taninmayan -- fail-safe allow'a duser
	}
	for _, v := range vakalar {
		if got := KayitAksiyonu(v.giris); got != v.beklenen {
			t.Errorf("KayitAksiyonu(%q) = %q, beklenen %q", v.giris, got, v.beklenen)
		}
	}
}

func TestProfilHedefBulur(t *testing.T) {
	p := Profil{Yonlendirmeler: []Yonlendirme{
		{ID: 1, Ad: "Uyarı sayfası", Hedef: "intersys.local"},
		{ID: 2, Ad: "Boş sunucu", Hedef: "10.38.0.1"},
	}}

	y := p.Hedef(2)
	if y == nil || y.Ad != "Boş sunucu" {
		t.Fatalf("Hedef(2) = %+v, beklenen 'Boş sunucu'", y)
	}
}

func TestProfilHedefBulunamazsaNilDoner(t *testing.T) {
	p := Profil{}
	if y := p.Hedef(99); y != nil {
		t.Fatalf("Hedef(99) = %+v, nil bekleniyordu", y)
	}
}

package geoflag

import (
	"net/netip"
	"testing"
)

// Hic yuklenmemis paylasilan cozumleyici guvenle kullanilabilmeli: GeoIP
// kurulmamis olsa bile DNS yolu Lookup cagirir.
func TestVarsayilanYuklenmedenAramaBosDoner(t *testing.T) {
	cr := Varsayilan()
	cr.Close()
	if cr.Yuklu() {
		t.Fatal("Close sonrasi Yuklu false olmali")
	}
	if kod, ok := cr.Lookup(netip.MustParseAddr("81.2.69.142")); ok || kod != "" {
		t.Fatalf("yuklenmemis cozumleyici (%q, %v) dondu", kod, ok)
	}
}

// Varsayilan her cagrida AYNI cozumleyiciyi donmeli: ulke eklentisi
// Reload eder, sorgukaydi/kural baska bir yerden okur.
func TestVarsayilanReloadSonrasiHerYerdenGorulur(t *testing.T) {
	t.Cleanup(func() { Varsayilan().Close() })
	if err := Varsayilan().Reload(testVeri(t)); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if !Varsayilan().Yuklu() {
		t.Fatal("Reload sonrasi Yuklu true olmali")
	}
	kod, ok := Varsayilan().Lookup(netip.MustParseAddr("81.2.69.142"))
	if !ok || kod != "GB" {
		t.Fatalf("Lookup = (%q, %v), beklenen GB", kod, ok)
	}
}

func TestYukluNilAlicidaFalse(t *testing.T) {
	var cr *CountryResolver
	if cr.Yuklu() {
		t.Fatal("nil alici Yuklu false olmali")
	}
}

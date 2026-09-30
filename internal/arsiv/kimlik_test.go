package arsiv

import (
	"os"
	"path/filepath"
	"testing"
)

func envYaz(t *testing.T, icerik string) string {
	t.Helper()
	yol := filepath.Join(t.TempDir(), "openobserve.env")
	if err := os.WriteFile(yol, []byte(icerik), 0o600); err != nil {
		t.Fatal(err)
	}
	return yol
}

func TestKimlikOkuIkiAnahtariOkur(t *testing.T) {
	yol := envYaz(t, "OPENOBSERVE_KULLANICI=admin@ev.local\nOPENOBSERVE_PAROLA=a=b#c\n")
	k, err := KimlikOku(yol)
	if err != nil {
		t.Fatalf("KimlikOku: %v", err)
	}
	if k.Kullanici != "admin@ev.local" {
		t.Errorf("Kullanici = %q", k.Kullanici)
	}
	// Deger ILK '=' isaretinden sonrasi -- parolada '=' ve '#' olabilir.
	if k.Parola != "a=b#c" {
		t.Errorf("Parola = %q, beklenen a=b#c", k.Parola)
	}
}

// Elle duzenlenen dosyada CRLF, BOM, bos satir ve yorum olabilir.
func TestKimlikOkuCRLFBOMYorumVeBosSatiriTolereEder(t *testing.T) {
	// BOM dosya basinda, yani ILK ANAHTAR satirinin onunde olur.
	yol := envYaz(t, "\ufeffOPENOBSERVE_KULLANICI=u\r\n# yorum\r\n\r\nOPENOBSERVE_PAROLA=p\r\n")
	k, err := KimlikOku(yol)
	if err != nil {
		t.Fatalf("KimlikOku: %v", err)
	}
	if k.Kullanici != "u" || k.Parola != "p" {
		t.Errorf("kimlik = %+v", k)
	}
}

func TestKimlikOkuEksikAnahtarHataVerir(t *testing.T) {
	yol := envYaz(t, "OPENOBSERVE_KULLANICI=u\n")
	if _, err := KimlikOku(yol); err == nil {
		t.Fatal("OPENOBSERVE_PAROLA eksikken hata bekleniyordu")
	}
}

func TestKimlikOkuDosyaYoksaHataVerir(t *testing.T) {
	if _, err := KimlikOku(filepath.Join(t.TempDir(), "yok.env")); err == nil {
		t.Fatal("olmayan dosya icin hata bekleniyordu")
	}
}

package envdosya

import (
	"os"
	"path/filepath"
	"testing"
)

func yaz(t *testing.T, icerik string) string {
	t.Helper()
	yol := filepath.Join(t.TempDir(), "x.env")
	if err := os.WriteFile(yol, []byte(icerik), 0o600); err != nil {
		t.Fatal(err)
	}
	return yol
}

func TestOkuIlkEsittirdenBoler(t *testing.T) {
	d, err := Oku(yaz(t, "A=1\nPAROLA=a=b#c\n"))
	if err != nil {
		t.Fatalf("Oku: %v", err)
	}
	if d["A"] != "1" || d["PAROLA"] != "a=b#c" {
		t.Fatalf("d = %v", d)
	}
}

// BOM dosya basinda, yani ILK ANAHTAR satirinin onunde olur.
func TestOkuBOMCRLFYorumVeBosSatiriTolereEder(t *testing.T) {
	d, err := Oku(yaz(t, "\ufeffA=1\r\n# yorum\r\n\r\n B = 2 \r\nesittirsiz\r\n"))
	if err != nil {
		t.Fatalf("Oku: %v", err)
	}
	if d["A"] != "1" || d["B"] != "2" || len(d) != 2 {
		t.Fatalf("d = %v", d)
	}
}

func TestOkuDosyaYoksaHataVerir(t *testing.T) {
	if _, err := Oku(filepath.Join(t.TempDir(), "yok.env")); err == nil {
		t.Fatal("olmayan dosyada hata bekleniyordu")
	}
}

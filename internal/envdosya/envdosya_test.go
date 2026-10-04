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

// envdosya.Oku, tools/openobserve-baslat.ps1'in EnvDosyasiOku'suyla
// BIREBIR AYNI iki davranisi uygulamali -- aksi halde AYNI dosya betige
// ve Go cagiranina FARKLI deger verip arşiv her partide 401 aliyordu
// (bulgu 2b-4).
func TestEnvdosyaPs1IleAyni(t *testing.T) {
	testler := []struct {
		ad, icerik, anahtar, beklenenDeger string
	}{
		{"cift tirnak soyulur", `OPENOBSERVE_PAROLA="Ab3!xyz"`, "OPENOBSERVE_PAROLA", "Ab3!xyz"},
		{"tek tirnak soyulur", `OPENOBSERVE_PAROLA='Ab3!xyz'`, "OPENOBSERVE_PAROLA", "Ab3!xyz"},
		{"karisik tirnak SOYULMAZ", `OPENOBSERVE_PAROLA="Ab3!xyz'`, "OPENOBSERVE_PAROLA", `"Ab3!xyz'`},
		{"tirnaksiz deger degismez", `OPENOBSERVE_PAROLA=Ab3!xyz`, "OPENOBSERVE_PAROLA", "Ab3!xyz"},
		{"kucuk harfli anahtar BUYUK harfle okunur", `openobserve_parola=x`, "OPENOBSERVE_PAROLA", "x"},
		{"karisik harfli anahtar BUYUK harfle okunur", `Openobserve_Parola=x`, "OPENOBSERVE_PAROLA", "x"},
	}
	for _, tc := range testler {
		t.Run(tc.ad, func(t *testing.T) {
			d, err := Oku(yaz(t, tc.icerik))
			if err != nil {
				t.Fatalf("Oku: %v", err)
			}
			if got := d[tc.anahtar]; got != tc.beklenenDeger {
				t.Fatalf("d[%q] = %q, beklenen %q (d=%v)", tc.anahtar, got, tc.beklenenDeger, d)
			}
		})
	}
}

func TestOkuDosyaYoksaHataVerir(t *testing.T) {
	if _, err := Oku(filepath.Join(t.TempDir(), "yok.env")); err == nil {
		t.Fatal("olmayan dosyada hata bekleniyordu")
	}
}

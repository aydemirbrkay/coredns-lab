package arsiv

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

// Kimlik, OpenObserve Basic Auth bilgisi. Corefile'a GIRMEZ (git'te
// takip ediliyor); .gitignore'daki openobserve.env'den okunur (spec S8.2).
type Kimlik struct {
	Kullanici string
	Parola    string
}

// KimlikOku, openobserve.env'i (ANAHTAR=DEGER satirlari) okur. Deger
// ILK '='den sonrasi -- parolada '=' olabilir. Bos satir ve '#' ile
// baslayan satir atlanir; CRLF ve bastaki UTF-8 BOM tolere edilir (dosya
// elle duzenlenebilir). Iki anahtar da dolu olmali.
func KimlikOku(yol string) (Kimlik, error) {
	f, err := os.Open(yol)
	if err != nil {
		return Kimlik{}, err
	}
	defer f.Close()

	var k Kimlik
	tarayici := bufio.NewScanner(f)
	for tarayici.Scan() {
		satir := strings.TrimSpace(strings.TrimPrefix(tarayici.Text(), "\ufeff"))
		if satir == "" || strings.HasPrefix(satir, "#") {
			continue
		}
		anahtar, deger, varMi := strings.Cut(satir, "=")
		if !varMi {
			continue
		}
		switch strings.TrimSpace(anahtar) {
		case "OPENOBSERVE_KULLANICI":
			k.Kullanici = deger
		case "OPENOBSERVE_PAROLA":
			k.Parola = deger
		}
	}
	if err := tarayici.Err(); err != nil {
		return Kimlik{}, err
	}
	if k.Kullanici == "" || k.Parola == "" {
		return Kimlik{}, fmt.Errorf("%s: OPENOBSERVE_KULLANICI ve OPENOBSERVE_PAROLA dolu olmali", yol)
	}
	return k, nil
}

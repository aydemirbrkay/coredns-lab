package arsiv

import (
	"fmt"

	"github.com/aydemirbrkay/coredns-lab/internal/envdosya"
)

// Kimlik, OpenObserve Basic Auth bilgisi. Corefile'a GIRMEZ (git'te
// takip ediliyor); .gitignore'daki openobserve.env'den okunur (spec S8.2).
type Kimlik struct {
	Kullanici string
	Parola    string
}

// KimlikOku, openobserve.env'den iki anahtari okur; ikisi de dolu olmali.
// Bicim kurallari envdosya.Oku'da.
func KimlikOku(yol string) (Kimlik, error) {
	d, err := envdosya.Oku(yol)
	if err != nil {
		return Kimlik{}, err
	}
	k := Kimlik{Kullanici: d["OPENOBSERVE_KULLANICI"], Parola: d["OPENOBSERVE_PAROLA"]}
	if k.Kullanici == "" || k.Parola == "" {
		return Kimlik{}, fmt.Errorf("%s: OPENOBSERVE_KULLANICI ve OPENOBSERVE_PAROLA dolu olmali", yol)
	}
	return k, nil
}

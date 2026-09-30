// Package envdosya, ANAHTAR=DEGER bicimli sir dosyalarini (openobserve.env,
// geoip.env) okur. Ikisi de .gitignore'da; Corefile git'te oldugu icin
// sirlar oraya yazilmaz.
package envdosya

import (
	"bufio"
	"os"
	"strings"
)

// Oku, dosyadaki ANAHTAR=DEGER satirlarini doner. Deger ILK '='den
// sonrasi (parolada '=' olabilir); anahtar ve deger bosluktan kirpilir.
// Bos satir, '#' ile baslayan satir ve '=' icermeyen satir atlanir; CRLF
// ve bastaki UTF-8 BOM tolere edilir (dosya elle duzenlenebilir).
func Oku(yol string) (map[string]string, error) {
	f, err := os.Open(yol)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	d := map[string]string{}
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
		d[strings.TrimSpace(anahtar)] = strings.TrimSpace(deger)
	}
	if err := tarayici.Err(); err != nil {
		return nil, err
	}
	return d, nil
}

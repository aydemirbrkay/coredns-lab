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
//
// tools/openobserve-baslat.ps1'in EnvDosyasiOku'su ile BIREBIR AYNI iki
// davranisi UYGULAR -- aksi halde AYNI dosya PowerShell beti\u011fine ve bu
// paketin cagiranina (ulke, sorgukaydi) FARKLI degerler verip ar\u015fiv
// 401 almaya basl\u0131yordu (bulgu 2b-4):
//   - Degerin BASI VE SONU eslesen tirnaklaysa ("..." ya da '...')
//     soyulur.
//   - Anahtar BUYUK harfe cevrilir: PowerShell'in switch ifadesi dize
//     karsilastirmasinda VARSAYILAN olarak harf duyarsizdir, bu yuzden
//     ps1 kucuk harfli bir anahtari da (orn. "openobserve_parola")
//     taniyordu; Go'nun map anahtari ayni toleransi BUYUK harfe
//     normallestirerek saglar.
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
		anahtar = strings.ToUpper(strings.TrimSpace(anahtar))
		deger = tirnakSoy(strings.TrimSpace(deger))
		d[anahtar] = deger
	}
	if err := tarayici.Err(); err != nil {
		return nil, err
	}
	return d, nil
}

// tirnakSoy, degerin BASI VE SONU eslesen tirnaklaysa (ikisi de " ya da
// ikisi de ') onlari kaldirir -- ps1'in EnvDosyasiOku'suyla AYNI kural.
// Karisik tirnak ("...') ya da tek karakterlik deger dokunulmadan kalir.
func tirnakSoy(deger string) string {
	if len(deger) < 2 {
		return deger
	}
	ilk, son := deger[0], deger[len(deger)-1]
	if (ilk == '"' && son == '"') || (ilk == '\'' && son == '\'') {
		return deger[1 : len(deger)-1]
	}
	return deger
}

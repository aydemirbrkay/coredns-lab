// ulkekodlari, GeoLite2-Country.mmdb'de gecen tum ulke kodlarini
// ui/src/ulkeKodlari.js'e yazar. Panelin ulke listesi boylece
// veritabaninin gercekten dondurebilecegi kodlarla sinirli kalir.
//
//	go run ./tools/ulkekodlari GeoLite2-Country.mmdb ui/src/ulkeKodlari.js
package main

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/oschwald/maxminddb-golang/v2"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "kullanim: ulkekodlari <mmdb> <cikti.js>")
		os.Exit(2)
	}
	r, err := maxminddb.Open(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer r.Close()

	kume := map[string]bool{}
	for sonuc := range r.Networks() {
		var k struct {
			Country struct {
				ISOCode string `maxminddb:"iso_code"`
			} `maxminddb:"country"`
		}
		if err := sonuc.Decode(&k); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if k.Country.ISOCode != "" {
			kume[k.Country.ISOCode] = true
		}
	}
	kodlar := make([]string, 0, len(kume))
	for kod := range kume {
		kodlar = append(kodlar, kod)
	}
	slices.Sort(kodlar)

	var b strings.Builder
	b.WriteString("// URETILDI -- elle duzenleme. Kaynak: GeoLite2-Country.mmdb\n")
	b.WriteString("//   go run ./tools/ulkekodlari GeoLite2-Country.mmdb ui/src/ulkeKodlari.js\n")
	b.WriteString("export const ULKE_KODLARI = [\n")
	for _, kod := range kodlar {
		fmt.Fprintf(&b, "  '%s',\n", kod)
	}
	b.WriteString("]\n")
	if err := os.WriteFile(os.Args[2], []byte(b.String()), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("%d ulke kodu yazildi: %s\n", len(kodlar), os.Args[2])
}

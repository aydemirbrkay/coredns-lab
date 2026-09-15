// alanara, LMDB katalogunda bir alan adini sorgular: kategorisi,
// platformu ve daha once gorulmus IP adresleri.
//
//	go run ./tools/alanara -tohum                    # gomulu listeyi LMDB'ye yaz
//	go run ./tools/alanara instagram.com             # sorgula
//	go run ./tools/alanara -ip-topla instagram.com   # DNS'e sor, adresleri kaydet
//
// SQLite'a hicbir bagi yok; yalnizca internal/katalogdepo kullaniyor.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/aydemirbrkay/coredns-lab/internal/katalogdepo"
)

func main() {
	db := flag.String("db", "data/katalog.lmdb", "LMDB dizini")
	tohum := flag.Bool("tohum", false, "gomulu listeyi yaz ve cik")
	ipTopla := flag.Bool("ip-topla", false, "alan adlarini DNS'e sorup adresleri kaydet")
	sunucu := flag.String("server", "8.8.8.8:53", "-ip-topla icin DNS sunucusu (adres:port)")
	zamanAsimi := flag.Duration("zamanasimi", 3*time.Second, "-ip-topla icin sorgu zaman asimi")
	flag.Parse()

	if err := calistir(*db, *tohum, *ipTopla, *sunucu, *zamanAsimi, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "hata:", err)
		os.Exit(1)
	}
}

func calistir(db string, tohum, ipTopla bool, sunucu string, zamanAsimi time.Duration, adlar []string) error {
	if !tohum && len(adlar) == 0 {
		flag.Usage()
		return fmt.Errorf("alan adi verilmedi")
	}

	depo, err := katalogdepo.Ac(db, 0)
	if err != nil {
		return err
	}
	defer depo.Kapat()

	if tohum {
		yazilan, err := depo.Tohumla()
		if err != nil {
			return err
		}
		fmt.Printf("tohumlandi: %d alan adi -> %s\n", yazilan, depo.Yol())
		if len(adlar) == 0 {
			return nil
		}
	}

	kodlayici := json.NewEncoder(os.Stdout)
	kodlayici.SetIndent("", "  ")

	for _, ad := range adlar {
		if ipTopla {
			ipler, err := cozumle(sunucu, ad, zamanAsimi)
			if err != nil {
				return err
			}
			if err := depo.IPKaydet(ad, ipler); err != nil {
				return err
			}
		}

		sonuc, bulundu, err := depo.Ara(ad)
		if err != nil {
			return err
		}
		if !bulundu {
			// Kayit yok: bos bir sonuc basiliyor, cikti bicimi
			// bozulmasin diye. Cikis kodu 0 -- "bilmiyorum" hata degil.
			fmt.Fprintf(os.Stderr, "kayit yok: %s\n", ad)
		}
		if err := kodlayici.Encode(sonuc); err != nil {
			return err
		}
	}
	return nil
}

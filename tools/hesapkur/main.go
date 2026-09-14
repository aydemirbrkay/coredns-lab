// Gecici arac: e2e dogrulamasi sirasinda sifirlanan yonetici hesabini
// geri kurar ve zorunlu parola degisimi bayragini dusurur.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/aydemirbrkay/coredns-lab/auth"
)

func main() {
	dsn := flag.String("db", "auth.db", "hesap veritabani")
	ad := flag.String("ad", "", "kullanici adi")
	bayrak := flag.Bool("bayragi-dusur", false, "zorunlu parola degisimini kaldir")
	flag.Parse()

	s, err := auth.Open(*dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, "acilamadi:", err)
		os.Exit(1)
	}
	defer s.Close()

	if *bayrak {
		if err := s.ParolaDegistirmeBayraginiDusur(*ad); err != nil {
			fmt.Fprintln(os.Stderr, "bayrak dusurulemedi:", err)
			os.Exit(1)
		}
		fmt.Println("zorunlu parola degisimi kaldirildi:", *ad)
		return
	}

	parola := os.Getenv("YENI_PAROLA")
	if *ad == "" || parola == "" {
		fmt.Fprintln(os.Stderr, "kullanim: -ad <ad> ve YENI_PAROLA gerekli")
		os.Exit(2)
	}
	u, err := s.KullaniciEkle(*ad, parola, "yonetici")
	if err != nil {
		fmt.Fprintln(os.Stderr, "eklenemedi:", err)
		os.Exit(1)
	}
	fmt.Printf("olusturuldu: id=%d\n", u.ID)
}

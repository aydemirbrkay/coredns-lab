package main

import (
	"database/sql"
	"fmt"
	"os"

	"github.com/aydemirbrkay/coredns-lab/auth"
	_ "modernc.org/sqlite"
)

func main() {
	db, err := sql.Open("sqlite", "file:auth.db?mode=ro")
	if err != nil {
		fmt.Println("acilamadi:", err)
		os.Exit(1)
	}
	defer db.Close()
	var hash string
	if err := db.QueryRow(`SELECT parola_hash FROM users WHERE kullanici_adi='berkay'`).Scan(&hash); err != nil {
		fmt.Println("okunamadi:", err)
		os.Exit(1)
	}
	fmt.Println("hash bulundu, uzunluk:", len(hash))
	fmt.Println("dogrulama sonucu:", auth.ParolaDogrula(hash, os.Getenv("P")))
}

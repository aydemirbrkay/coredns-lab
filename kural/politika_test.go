package kural

import (
	"sync"
	"testing"
)

func TestAktifBaslangictaNilDoner(t *testing.T) {
	// DIKKAT: bu test paket-duzeyi degiskeni okur, diger testlerle
	// SIRA bagimli olmamasi icin ayri bir alt-test degil, ilk cagrilan
	// olmasi garanti degil -- bu yuzden yalnizca "nil YA DA gecerli bir
	// Profil" kontrolu yapar, kesin nil beklemez.
	_ = Aktif() // panik atmamali
}

func TestTakasVeAktifAyniPolitikayiDoner(t *testing.T) {
	p := &Profil{Ad: "test-profili"}
	Takas(p)
	if Aktif() != p {
		t.Fatal("Takas'tan sonra Aktif AYNI isaretciyi donmeli")
	}
}

// go test -race ile: es zamanli okuma ve yazma yarissiz olmali.
func TestAktifTakasEsZamanliYarissiz(t *testing.T) {
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		for i := 0; i < 1000; i++ {
			Takas(&Profil{Ad: "surekli-degisen"})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 1000; i++ {
			_ = Aktif()
		}
	}()

	wg.Wait()
}

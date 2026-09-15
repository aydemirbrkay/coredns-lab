package katalogdepo

import (
	"encoding/json"
	"fmt"

	"github.com/PowerDNS/lmdb-go/lmdb"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
	"github.com/aydemirbrkay/coredns-lab/internal/lmdbdepo"
)

// Ara, bir alan adinin katalog kaydini ve gorulmus IP adreslerini
// doner. bulundu=false, alan adinin ne katalogda ne de IP kaydinda
// gectigini soyler -- bu bir HATA DEGIL.
//
// Hepsi TEK okuma transaction'inda yapiliyor: dort arama da ayni
// anlik goruntuyu goruyor, yani platform baska kategoriye tasinirken
// gelen bir sorgu yarisi eski yarisi yeni bir cevap uretemez.
func (d *Depo) Ara(ham string) (Sonuc, bool, error) {
	ad := domainmatch.Normalize(ham)
	if ad == "" {
		return Sonuc{}, false, nil
	}

	// IPler BOS DILIM olarak basliyor: nil bir dilim JSON'da "null"
	// olarak cikar ve ciktiyi tuketen tarafi gereksiz yere "alan yok
	// mu, bos mu" ayrimina zorlardi.
	sonuc := Sonuc{Alan: ad, IPler: []string{}}
	katalogdaVar := false

	err := d.env.Oku(func(txn *lmdb.Txn) error {
		sinif, varMi, err := d.siniflandirmaBul(txn, ad)
		if err != nil {
			return err
		}
		katalogdaVar = varMi

		if varMi {
			kategoriID := sinif.KategoriID
			// PLATFORM YETKILI KAYNAK: platform varsa kategori ONDAN
			// okunuyor, alan adi kaydindaki kategori alanina BAKILMIYOR
			// (tasarim belgesi 11.2). Platformsuz alan adlari icin
			// (platformID==0) kayittaki kategori gecerli.
			if sinif.ServisID != 0 {
				p, varMi, err := d.platformBul(txn, sinif.ServisID)
				if err != nil {
					return err
				}
				if varMi {
					sonuc.Platform = p.Ad
					kategoriID = p.KategoriID
				}
			}
			if kategoriID != 0 {
				k, varMi, err := d.kategoriBul(txn, kategoriID)
				if err != nil {
					return err
				}
				if varMi {
					sonuc.Kategori = k.Anahtar
				}
			}
		}

		// IP'ler TAM alan adiyla aranir, katalogda eslesen sonekle
		// degil: "cdn.instagram.com" kendi adreslerine cozuluyor,
		// "instagram.com"unkilere degil.
		ipler, err := d.ipleriBul(txn, ad)
		if err != nil {
			return err
		}
		if len(ipler) > 0 {
			sonuc.IPler = ipler
		}
		return nil
	})
	if err != nil {
		return Sonuc{}, false, fmt.Errorf("katalogdepo: arama basarisiz (%s): %w", ad, err)
	}

	return sonuc, katalogdaVar || len(sonuc.IPler) > 0, nil
}

// siniflandirmaBul, EN UZUN SONEK KAZANIR kuralini uygular: en ozgul
// kayit once denenir, ilk isabette durulur. Etiket siniri anahtar
// bicimine gomulu oldugu icin ("com\x00instagram") ayrica kontrol
// gerekmiyor -- "notinstagram.com" hicbir zaman "instagram.com" ile
// eslesemez.
func (d *Depo) siniflandirmaBul(txn *lmdb.Txn, ad string) (lmdbdepo.Siniflandirma, bool, error) {
	var (
		sinif   lmdbdepo.Siniflandirma
		bulundu bool
		hata    error
	)
	lmdbdepo.SonekAdaylari(ad, nil, func(anahtar []byte) bool {
		ham, err := txn.Get(d.alan, anahtar)
		if lmdb.IsNotFound(err) {
			return false // daha genel bir soneke devam et
		}
		if err != nil {
			hata = err
			return true
		}
		sinif, hata = lmdbdepo.SiniflandirmaCoz(ham)
		bulundu = hata == nil
		return true
	})
	return sinif, bulundu, hata
}

func (d *Depo) platformBul(txn *lmdb.Txn, kimlik uint16) (platformKaydi, bool, error) {
	var p platformKaydi
	ham, err := txn.Get(d.platform, u16Anahtar(kimlik))
	if lmdb.IsNotFound(err) {
		return p, false, nil
	}
	if err != nil {
		return p, false, err
	}
	// json.Unmarshal transaction ICINDE cagriliyor: ham dilim mmap'e
	// bakiyor ve yalnizca burada gecerli. Cozulen metinler kendi
	// kopyalarini tasidigi icin disari guvenle cikabiliyor.
	if err := json.Unmarshal(ham, &p); err != nil {
		return p, false, fmt.Errorf("platform %d cozulemedi: %w", kimlik, err)
	}
	return p, true, nil
}

func (d *Depo) kategoriBul(txn *lmdb.Txn, kimlik uint16) (kategoriKaydi, bool, error) {
	var k kategoriKaydi
	ham, err := txn.Get(d.kategori, u16Anahtar(kimlik))
	if lmdb.IsNotFound(err) {
		return k, false, nil
	}
	if err != nil {
		return k, false, err
	}
	if err := json.Unmarshal(ham, &k); err != nil {
		return k, false, fmt.Errorf("kategori %d cozulemedi: %w", kimlik, err)
	}
	return k, true, nil
}

func (d *Depo) ipleriBul(txn *lmdb.Txn, ad string) ([]string, error) {
	anahtar, err := lmdbdepo.TersAnahtar(ad, nil)
	if err != nil {
		return nil, err
	}
	ham, err := txn.Get(d.alanIP, anahtar)
	if lmdb.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return ipleriCoz(ham)
}

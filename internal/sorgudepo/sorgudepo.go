// Package sorgudepo, gelen DNS sorgularini LMDB'de tutan EN BASIT
// katmandir: hangi cihazdan (istemci IP'si) hangi alan adi soruldu ve
// hangi adreslere cozuldu.
//
// KATEGORI/PLATFORM YOK, KARAR YOK: bu paket yalnizca "en son ne
// oldu"yu kaydediyor ve okuyor. Siniflandirma (bkz. eski
// internal/katalogdepo) BILEREK cikarildi -- basit tasarim, sonra
// eklenecek.
package sorgudepo

import (
	"encoding/json"
	"fmt"
	"net"
	"time"

	"github.com/PowerDNS/lmdb-go/lmdb"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
	"github.com/aydemirbrkay/coredns-lab/internal/lmdbdepo"
)

// VarsayilanHaritaBoyutu, sorgu env'i icin ust sinir.
//
// Windows'ta harita boyutu ANINDA gercek disk tuketiyor (bkz.
// lmdbdepo/env.go), bu yuzden kucuk tutuluyor -- bu paket yalnizca
// ALAN ADI BASINA EN SON kaydi tutuyor (tam gecmis degil), boyle bir
// katalog icin 128 MB comert bir ust sinir.
const VarsayilanHaritaBoyutu = 128 << 20

// Sorgu, "sorgu" DBI'daki tek bir kayit.
type Sorgu struct {
	Cihaz string
	Alan  string
	IPler []string
	Zaman time.Time
}

// Depo, sorgu env'i ve DBI tanitici­sini tutar.
type Depo struct {
	env   *lmdbdepo.Env
	sorgu lmdb.DBI
}

// Ac, verilen dizinde sorgu env'ini acar. haritaBoyutu 0 ise
// VarsayilanHaritaBoyutu kullanilir.
func Ac(yol string, haritaBoyutu int64) (*Depo, error) {
	if haritaBoyutu <= 0 {
		haritaBoyutu = VarsayilanHaritaBoyutu
	}
	env, err := lmdbdepo.Ac(yol, haritaBoyutu, false)
	if err != nil {
		return nil, err
	}
	dbi, err := env.DBIAc("sorgu")
	if err != nil {
		env.Kapat()
		return nil, fmt.Errorf("sorgudepo: %w", err)
	}
	return &Depo{env: env, sorgu: dbi}, nil
}

// Kapat, okuma havuzunu ve env'i kapatir.
func (d *Depo) Kapat() error { return d.env.Kapat() }

// sorguDegeri, DBI degerinin JSON bicimi. Sicak yol performansi
// gerekmiyor (yazma sayisi = sorgu sayisi, okuma yalniz panel/CLI
// ileride eklenirse) -- JSON okunabilirligi burada sabit bayt
// duzeninden daha degerli.
type sorguDegeri struct {
	Cihaz string    `json:"cihaz"`
	IPler []string  `json:"ipler"`
	Zaman time.Time `json:"zaman"`
}

// Kaydet, bir alan adinin EN SON sorgusunu yazar. Ayni alan adina
// ONCEKI kayit EZILIR -- bu bir gecmis defteri degil, "su anda ne
// oluyor" bilgisi.
func (d *Depo) Kaydet(cihaz, ham string, ipler []net.IP, zaman time.Time) error {
	alan := domainmatch.Normalize(ham)
	if alan == "" {
		return nil
	}
	anahtar, err := lmdbdepo.TersAnahtar(alan, nil)
	if err != nil {
		return fmt.Errorf("sorgudepo: %q: %w", ham, err)
	}

	metinIPler := make([]string, len(ipler))
	for i, ip := range ipler {
		metinIPler[i] = ip.String()
	}
	deger, err := json.Marshal(sorguDegeri{Cihaz: cihaz, IPler: metinIPler, Zaman: zaman})
	if err != nil {
		return fmt.Errorf("sorgudepo: kodlanamadi: %w", err)
	}

	err = d.env.Yaz(func(txn *lmdb.Txn) error {
		return txn.Put(d.sorgu, anahtar, deger, 0)
	})
	if err != nil {
		return fmt.Errorf("sorgudepo: kaydedilemedi (%s): %w", alan, err)
	}
	return nil
}

// Getir, bir alan adinin en son kaydini okur. bulundu=false, o alan
// adi icin hic kayit yok demek -- hata degil.
func (d *Depo) Getir(ham string) (Sorgu, bool, error) {
	alan := domainmatch.Normalize(ham)
	if alan == "" {
		return Sorgu{}, false, nil
	}
	anahtar, err := lmdbdepo.TersAnahtar(alan, nil)
	if err != nil {
		return Sorgu{}, false, fmt.Errorf("sorgudepo: %q: %w", ham, err)
	}

	var sonuc Sorgu
	bulundu := false
	err = d.env.Oku(func(txn *lmdb.Txn) error {
		ham, err := txn.Get(d.sorgu, anahtar)
		if lmdb.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		var deger sorguDegeri
		if err := json.Unmarshal(ham, &deger); err != nil {
			return fmt.Errorf("kayit cozulemedi (%s): %w", alan, err)
		}
		sonuc = Sorgu{Cihaz: deger.Cihaz, Alan: alan, IPler: deger.IPler, Zaman: deger.Zaman}
		bulundu = true
		return nil
	})
	if err != nil {
		return Sorgu{}, false, fmt.Errorf("sorgudepo: okunamadi (%s): %w", alan, err)
	}
	return sonuc, bulundu, nil
}

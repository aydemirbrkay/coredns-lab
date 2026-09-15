// Package katalogdepo, "bu alan adi ne?" sorusunu cevaplayan LMDB
// katmanidir: bir alan adini kategorisine, platformuna ve daha once
// gorulmus IP adreslerine baglar.
//
// lmdbdepo'nun USTUNDE durur: anahtar/deger duzeni ve transaction
// yonetimi orada, ANLAM burada. Bu paket SQLite'a hicbir bicimde
// bagli degil ve olmayacak.
//
// KULLANICI KURALLARI BURADA DEGIL. Bu paket yalnizca kataloga bakar;
// "buna ne yapilmali" sorusu (engelle/izin ver) ayri bir katmanin isi
// -- bkz. docs/superpowers/specs/2026-09-14-lmdb-gecis-design.md, 1.
package katalogdepo

import (
	"fmt"

	"github.com/PowerDNS/lmdb-go/lmdb"

	"github.com/aydemirbrkay/coredns-lab/internal/lmdbdepo"
)

// VarsayilanHaritaBoyutu, katalog env'i icin ust sinir.
//
// filtre env'inden (2 GB) kucuk: burada tehdit listesi ve yonetim
// DBI'lari yok, yalnizca katalog + gorulmus IP'ler var. Windows'ta
// harita boyutu ANINDA gercek disk tukettigi icin comert tutmanin
// dogrudan bedeli var (bkz. lmdbdepo/env.go).
const VarsayilanHaritaBoyutu = 512 << 20 // 512 MB

// Sonuc, tek bir alan adi sorgusunun cevabi. JSON etiketleri CLI
// ciktisinin sozlesmesi.
type Sonuc struct {
	Alan     string   `json:"domain"`
	Kategori string   `json:"category"`
	IPler    []string `json:"resolved_ips"`
	Platform string   `json:"platform"`
}

// Depo, katalog env'i ve DBI taniticilarini tutar.
type Depo struct {
	env *lmdbdepo.Env

	alan     lmdb.DBI // ters alan adi -> 8 bayt siniflandirma
	alanIP   lmdb.DBI // ters alan adi -> n * 17 bayt adres
	platform lmdb.DBI // platformID u16 (BE) -> platformKaydi (JSON)
	kategori lmdb.DBI // kategoriID u16 (BE) -> kategoriKaydi (JSON)
}

// dbiAdlari, acilista acilacak DBI'lar. Adlar tasarim belgesi 9.1'deki
// adlandirmayi izliyor; "alan_ip" belgede YOK, bu pakette eklendi.
var dbiAdlari = []string{"alan", "alan_ip", "platform", "kategori"}

// Ac, verilen dizinde katalog env'ini acar ve DBI'lari hazirlar.
// haritaBoyutu 0 ise VarsayilanHaritaBoyutu kullanilir.
func Ac(yol string, haritaBoyutu int64) (*Depo, error) {
	if haritaBoyutu <= 0 {
		haritaBoyutu = VarsayilanHaritaBoyutu
	}
	env, err := lmdbdepo.Ac(yol, haritaBoyutu, false)
	if err != nil {
		return nil, err
	}

	d := &Depo{env: env}
	hedefler := []*lmdb.DBI{&d.alan, &d.alanIP, &d.platform, &d.kategori}
	for i, ad := range dbiAdlari {
		dbi, err := env.DBIAc(ad)
		if err != nil {
			env.Kapat()
			return nil, fmt.Errorf("katalogdepo: %w", err)
		}
		*hedefler[i] = dbi
	}
	return d, nil
}

// Kapat, okuma havuzunu ve env'i kapatir.
func (d *Depo) Kapat() error { return d.env.Kapat() }

// Yol, env dizinini doner.
func (d *Depo) Yol() string { return d.env.Yol() }

// u16Anahtar, kategori ve platform kimliklerinin DBI anahtarini uretir.
//
// BIG-ENDIAN: kimlikler bayt siralamasinda SAYISAL sirayla dursun
// diye. Little-endian olsaydi 1 ile 256 ayni ilk bayti paylasir,
// imlecle sirali gezinme anlamsiz bir sira verirdi.
func u16Anahtar(kimlik uint16) []byte {
	return []byte{byte(kimlik >> 8), byte(kimlik)}
}

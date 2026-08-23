package storage

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

// gomuluKategoriler, curated siniflandirma listesi.
//
// AYRI DOSYADA (go:embed): icerik veri, kod degil -- elle bakimi yapilan
// bir liste Go kaynagina gomulseydi her guncelleme derlemeyi degistirirdi
// ve servis adlari (Turkce karakterli) ASCII kuralini bozardi. Panelin
// controlpanel/web icin verdigi kararla ayni.
//
//go:embed kategoriler.json
var gomuluKategoriler []byte

// gomuluServis, kategoriler.json'daki tek bir girdi.
type gomuluServis struct {
	ID       string   `json:"id"`
	Ad       string   `json:"ad"`
	Kategori string   `json:"kategori"`
	Alanlar  []string `json:"alanlar"`
}

type gomuluListe struct {
	Surum     int            `json:"surum"`
	Servisler []gomuluServis `json:"servisler"`
}

// KategorileriTohumla, gomulu listeyi veritabanina yazar.
//
// Her acilista calisiyor ve IDEMPOTENT: "gomulu" en dusuk oncelikli
// kaynak oldugu icin katalogdan gelen ya da kullanicinin elle koydugu
// hicbir satiri ezemez (bkz. KategoriYaz). Yani tekrar tekrar cagrilmasi
// zararsiz, atlanan bir alan adi varsa da tamamlanir.
//
// Neden acilista, neden "yalnizca ilk kurulumda" degil: liste yeni
// surumlerde genisliyor. Bir bayrakla "kuruldu" isaretlenseydi, guncelleme
// sonrasi eklenen servisler hic yazilmazdi.
func (s *Store) KategorileriTohumla() (int, error) {
	if s == nil || s.db == nil {
		return 0, ErrVeritabaniYok
	}

	liste, err := gomuluListeyiCoz()
	if err != nil {
		return 0, err
	}

	servisler := make([]Servis, 0, len(liste.Servisler))
	var girdiler []KategoriGirdisi
	for _, sv := range liste.Servisler {
		servisler = append(servisler, Servis{ID: sv.ID, Ad: sv.Ad, Kategori: sv.Kategori})
		for _, alan := range sv.Alanlar {
			girdiler = append(girdiler, KategoriGirdisi{
				Domain:   alan,
				Kategori: sv.Kategori,
				ServisID: sv.ID,
			})
		}
	}

	if err := s.ServisYaz(servisler, KaynakGomulu); err != nil {
		return 0, fmt.Errorf("gomulu servisler yazilamadi: %w", err)
	}
	if err := s.KategoriYaz(girdiler, KaynakGomulu); err != nil {
		return 0, fmt.Errorf("gomulu kategoriler yazilamadi: %w", err)
	}
	return len(girdiler), nil
}

// GomuluKategoriler, gomulu listedeki kategori adlarini doner (panelin
// kategori seciciyi doldurmasi icin).
func GomuluKategoriler() []string {
	liste, err := gomuluListeyiCoz()
	if err != nil {
		return nil
	}
	gorulen := map[string]bool{}
	var out []string
	for _, sv := range liste.Servisler {
		if sv.Kategori != "" && !gorulen[sv.Kategori] {
			gorulen[sv.Kategori] = true
			out = append(out, sv.Kategori)
		}
	}
	return out
}

func gomuluListeyiCoz() (gomuluListe, error) {
	var liste gomuluListe
	if err := json.Unmarshal(gomuluKategoriler, &liste); err != nil {
		return liste, fmt.Errorf("gomulu kategori listesi cozulemedi: %w", err)
	}
	return liste, nil
}

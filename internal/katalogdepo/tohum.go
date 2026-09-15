package katalogdepo

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/PowerDNS/lmdb-go/lmdb"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
	"github.com/aydemirbrkay/coredns-lab/internal/lmdbdepo"
)

// gomuluKatalog, curated platform listesi. Binary'ye gomuludur:
// katalog hic indirilmese de sistem offline calisir.
//
//go:embed kategoriler.json
var gomuluKatalog []byte

// gomuluGovde, kategoriler.json'un okunan kismi. "_aciklama" alani
// bilerek cozulmuyor.
type gomuluGovde struct {
	Surum     uint32 `json:"surum"`
	Servisler []struct {
		ID       string   `json:"id"`
		Ad       string   `json:"ad"`
		Kategori string   `json:"kategori"`
		Alanlar  []string `json:"alanlar"`
	} `json:"servisler"`
}

// platformKaydi, "platform" DBI degeri.
//
// Uc alan da gerekli (tasarim belgesi 11.3): kimlik depolamada,
// anahtar kullanici kurallarinin hedefinde, ad panelde gorunuyor.
type platformKaydi struct {
	Anahtar    string `json:"anahtar"`
	Ad         string `json:"ad"`
	KategoriID uint16 `json:"kategori_id"`
}

// kategoriKaydi, "kategori" DBI degeri.
type kategoriKaydi struct {
	Anahtar string `json:"anahtar"`
	Ad      string `json:"ad"`
}

// Tohumla, gomulu listeyi LMDB'ye yazar ve yazilan alan adi sayisini
// doner.
//
// KATEGORI ALAN ADINDA DEGIL PLATFORMDA (tasarim belgesi 11.2):
// "alan" kaydina kategori YAZILMIYOR, yalnizca platformID yaziliyor.
// Boylece bir platformu baska kategoriye tasimak tek yazma (O(1)),
// alan adlarini yeniden yazmak (O(n)) degil.
//
// Idempotent: ayni anahtarlar yeniden yazilir, tekrar cagrilmasi
// zararsizdir. Kullanici duzenlemelerinin korunmasi (mezar taslari,
// tohum_surumu kontrolu) bu adimin kapsaminda DEGIL -- bkz. belge 11.1.
func (d *Depo) Tohumla() (int, error) {
	var govde gomuluGovde
	if err := json.Unmarshal(gomuluKatalog, &govde); err != nil {
		return 0, fmt.Errorf("katalogdepo: gomulu liste cozulemedi: %w", err)
	}

	// Kategori kimlikleri SIRALI anahtardan turetiliyor: ayni liste her
	// zaman ayni kimlikleri uretsin diye. Dosyadaki gorulme sirasina
	// bagli olsaydi listeye tek bir satir eklemek tum kimlikleri
	// kaydirir ve diskteki eski kayitlar yanlis kategoriyi gosterirdi.
	anahtarlar := make([]string, 0, 16)
	gorulen := map[string]bool{}
	for _, s := range govde.Servisler {
		if s.Kategori == "" || gorulen[s.Kategori] {
			continue
		}
		gorulen[s.Kategori] = true
		anahtarlar = append(anahtarlar, s.Kategori)
	}
	sort.Strings(anahtarlar)

	// Kimlikler 1'den basliyor: 0 "yok" anlamina ayrilmis.
	kategoriKimlikleri := make(map[string]uint16, len(anahtarlar))
	for i, a := range anahtarlar {
		kategoriKimlikleri[a] = uint16(i + 1)
	}

	yazilan := 0
	err := d.env.Yaz(func(txn *lmdb.Txn) error {
		for a, kimlik := range kategoriKimlikleri {
			deger, err := json.Marshal(kategoriKaydi{Anahtar: a, Ad: a})
			if err != nil {
				return err
			}
			if err := txn.Put(d.kategori, u16Anahtar(kimlik), deger, 0); err != nil {
				return err
			}
		}

		var tampon []byte
		for i, s := range govde.Servisler {
			if s.ID == "" {
				continue
			}
			platformID := uint16(i + 1)
			deger, err := json.Marshal(platformKaydi{
				Anahtar:    s.ID,
				Ad:         s.Ad,
				KategoriID: kategoriKimlikleri[s.Kategori],
			})
			if err != nil {
				return err
			}
			if err := txn.Put(d.platform, u16Anahtar(platformID), deger, 0); err != nil {
				return err
			}

			sinif := lmdbdepo.Siniflandirma{
				ServisID: platformID,
				Kaynak:   lmdbdepo.KaynakGomulu,
			}
			for _, ham := range s.Alanlar {
				ad := domainmatch.Normalize(ham)
				if ad == "" {
					continue
				}
				tampon, err = lmdbdepo.TersAnahtar(ad, tampon)
				if err != nil {
					return fmt.Errorf("%q: %w", ham, err)
				}
				if err := txn.Put(d.alan, tampon, sinif.Kodla(nil), 0); err != nil {
					return err
				}
				yazilan++
			}
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("katalogdepo: tohumlama basarisiz: %w", err)
	}
	return yazilan, nil
}

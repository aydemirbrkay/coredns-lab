// Kategori presetleri: adlandirilmis, yeniden kullanilabilir filtre
// profilleri. Bir preset bir TABAN KATEGORIYE baglidir; icinde platform
// bazli istisnalar (kategori_preset_girdileri) ve kalan platformlar icin
// bir varsayilan aksiyon tasir.
//
// Bu paket dosyasi yalniz preset TANIMINI yonetir (CRUD). Preset'in bir
// cihaza/gruba ATANMASI ve politika_kurallari'na MATERYALIZE edilmesi
// atama.go'da (bkz. AtamaYap/AtamaKaldir).
package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Preset, adlandirilmis bir kategori filtre profili.
type Preset struct {
	ID                int64         `json:"id"`
	Isim              string        `json:"isim"`
	TabanKategori     string        `json:"taban_kategori"`
	VarsayilanAksiyon string        `json:"varsayilan_aksiyon"`
	Girdiler          []PresetGirdi `json:"girdiler"`
}

// PresetGirdi, preset icindeki tek bir platform istisnasi.
type PresetGirdi struct {
	ServisID string `json:"servis_id"`
	Aksiyon  string `json:"aksiyon"`
}

// ErrPresetYok, var olmayan bir preset id'siyle islem yapilmaya
// calisildiginda doner.
var ErrPresetYok = errors.New("preset bulunamadi")

// ErrPresetKullanimda, kullanimdaki (preset_atamalari'nda referansi olan)
// bir preset silinmeye calisildiginda doner.
var ErrPresetKullanimda = errors.New("preset en az bir atamada kullaniliyor")

// presetiDogrula, varsayilanlari uygular ve girdiyi denetler. kuraliDogrula
// (politika.go) ile ayni desen: hata mesaji ANLASILIR olsun diye CHECK
// kisitindan once burada dogrulaniyor.
func presetiDogrula(p Preset) (Preset, error) {
	p.Isim = strings.TrimSpace(p.Isim)
	if p.Isim == "" {
		return p, errors.New("preset ismi bos olamaz")
	}
	p.TabanKategori = strings.TrimSpace(p.TabanKategori)
	if p.TabanKategori == "" {
		return p, errors.New("taban kategori bos olamaz")
	}
	if p.VarsayilanAksiyon == "" {
		p.VarsayilanAksiyon = "watch"
	}
	if !gecerliAksiyonlar[p.VarsayilanAksiyon] {
		return p, fmt.Errorf("gecersiz varsayilan aksiyon: %q", p.VarsayilanAksiyon)
	}
	for i, g := range p.Girdiler {
		p.Girdiler[i].ServisID = strings.TrimSpace(g.ServisID)
		if p.Girdiler[i].ServisID == "" {
			return p, fmt.Errorf("girdi %d: servis id bos olamaz", i)
		}
		if !gecerliAksiyonlar[g.Aksiyon] {
			return p, fmt.Errorf("girdi %d: gecersiz aksiyon %q", i, g.Aksiyon)
		}
	}
	return p, nil
}

// Presetler, tum presetleri girdileriyle birlikte doner.
func (s *Store) Presetler() ([]Preset, error) {
	if s == nil || s.db == nil {
		return nil, ErrVeritabaniYok
	}

	satirlar, err := s.db.Query(`
		SELECT id, isim, taban_kategori, varsayilan_aksiyon
		FROM kategori_presetleri ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("presetler okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []Preset
	for satirlar.Next() {
		var p Preset
		if err := satirlar.Scan(&p.ID, &p.Isim, &p.TabanKategori, &p.VarsayilanAksiyon); err != nil {
			return nil, fmt.Errorf("preset cozulemedi: %w", err)
		}
		out = append(out, p)
	}
	if err := satirlar.Err(); err != nil {
		return nil, err
	}

	for i := range out {
		girdiler, err := s.presetGirdileri(out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Girdiler = girdiler
	}
	return out, nil
}

func (s *Store) presetGirdileri(presetID int64) ([]PresetGirdi, error) {
	satirlar, err := s.db.Query(
		"SELECT servis_id, aksiyon FROM kategori_preset_girdileri WHERE preset_id = ?", presetID)
	if err != nil {
		return nil, fmt.Errorf("preset girdileri okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []PresetGirdi
	for satirlar.Next() {
		var g PresetGirdi
		if err := satirlar.Scan(&g.ServisID, &g.Aksiyon); err != nil {
			return nil, fmt.Errorf("preset girdisi cozulemedi: %w", err)
		}
		out = append(out, g)
	}
	return out, satirlar.Err()
}

// PresetOlustur, yeni bir preset yazar (preset + girdileri tek islemde).
func (s *Store) PresetOlustur(p Preset) (int64, error) {
	if s == nil || s.db == nil {
		return 0, ErrVeritabaniYok
	}
	p, err := presetiDogrula(p)
	if err != nil {
		return 0, err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("islem baslatilamadi: %w", err)
	}
	defer tx.Rollback()

	sonuc, err := tx.Exec(`
		INSERT INTO kategori_presetleri (isim, taban_kategori, varsayilan_aksiyon)
		VALUES (?,?,?)`, p.Isim, p.TabanKategori, p.VarsayilanAksiyon)
	if err != nil {
		return 0, fmt.Errorf("preset yazilamadi: %w", err)
	}
	id, err := sonuc.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("preset id alinamadi: %w", err)
	}

	if err := girdileriYaz(tx, id, p.Girdiler); err != nil {
		return 0, err
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("islem tamamlanamadi: %w", err)
	}
	return id, nil
}

func girdileriYaz(tx *sql.Tx, presetID int64, girdiler []PresetGirdi) error {
	for _, g := range girdiler {
		if _, err := tx.Exec(`
			INSERT INTO kategori_preset_girdileri (preset_id, servis_id, aksiyon)
			VALUES (?,?,?)`, presetID, g.ServisID, g.Aksiyon); err != nil {
			return fmt.Errorf("preset girdisi yazilamadi: %w", err)
		}
	}
	return nil
}

// PresetGuncelle, var olan bir preseti gunceller: alanlari VE girdi
// listesini tumuyle degistirir (eski girdiler silinip yenileri yazilir --
// tekil girdi PATCH'i yok, panelin "New" diyalogu her seferinde tam
// listeyi gonderiyor). olusturan, cagiran controlpanel katmanindan gelen
// islemi yapan yonetici adi -- materyalizasyonda politika_kurallari.olusturan
// icin kullanilacak (Task 4).
func (s *Store) PresetGuncelle(id int64, p Preset, olusturan string) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}
	p, err := presetiDogrula(p)
	if err != nil {
		return err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("islem baslatilamadi: %w", err)
	}
	defer tx.Rollback()

	sonuc, err := tx.Exec(`
		UPDATE kategori_presetleri
		SET isim = ?, taban_kategori = ?, varsayilan_aksiyon = ?
		WHERE id = ?`, p.Isim, p.TabanKategori, p.VarsayilanAksiyon, id)
	if err != nil {
		return fmt.Errorf("preset guncellenemedi: %w", err)
	}
	n, err := sonuc.RowsAffected()
	if err != nil {
		return fmt.Errorf("preset guncellenemedi: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: id=%d", ErrPresetYok, id)
	}

	if _, err := tx.Exec("DELETE FROM kategori_preset_girdileri WHERE preset_id = ?", id); err != nil {
		return fmt.Errorf("eski preset girdileri silinemedi: %w", err)
	}
	if err := girdileriYaz(tx, id, p.Girdiler); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("islem tamamlanamadi: %w", err)
	}
	return nil
}

// PresetSil, kullanimda OLMAYAN bir preseti siler. Kullanimdaysa
// ErrPresetKullanimda doner -- projenin genel egilimi sessiz cascade
// yerine acik hata (bkz. ErrKuralYok/ErrKategoriYok deseni).
func (s *Store) PresetSil(id int64) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("islem baslatilamadi: %w", err)
	}
	defer tx.Rollback()

	var kullanim int
	if err := tx.QueryRow(
		"SELECT COUNT(*) FROM preset_atamalari WHERE preset_id = ?", id,
	).Scan(&kullanim); err != nil {
		return fmt.Errorf("kullanim sayisi okunamadi: %w", err)
	}
	if kullanim > 0 {
		return fmt.Errorf("%w: %d atama", ErrPresetKullanimda, kullanim)
	}

	if _, err := tx.Exec("DELETE FROM kategori_preset_girdileri WHERE preset_id = ?", id); err != nil {
		return fmt.Errorf("preset girdileri silinemedi: %w", err)
	}
	sonuc, err := tx.Exec("DELETE FROM kategori_presetleri WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("preset silinemedi: %w", err)
	}
	n, err := sonuc.RowsAffected()
	if err != nil {
		return fmt.Errorf("preset silinemedi: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: id=%d", ErrPresetYok, id)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("islem tamamlanamadi: %w", err)
	}
	return nil
}

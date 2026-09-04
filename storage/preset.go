// Kategori presetleri: adlandirilmis, yeniden kullanilabilir filtre
// profilleri. Bir preset bir TABAN KATEGORIYE baglidir; icinde platform
// bazli istisnalar (kategori_preset_girdileri) ve kalan platformlar icin
// bir varsayilan aksiyon tasir.
//
// Preset TANIMI (CRUD) ile Preset'in bir cihaza/gruba ATANMASI ve
// politika_kurallari'na MATERYALIZE edilmesi (bkz. AtamaYap/AtamaKaldir,
// dosyanin sonunda) ayni dosyada: ikisi de kategori_presetleri semasi
// uzerinde calisiyor ve PresetGuncelle atamalari yeniden materyalize
// etmek zorunda oldugu icin (bkz. asagida) aralarinda gizli baglilik var.
package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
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
	ServisID     string `json:"servis_id"`
	Aksiyon      string `json:"aksiyon"`
	ZamanPlaniID *int64 `json:"zaman_plani_id,omitempty"`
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
		"SELECT servis_id, aksiyon, zaman_plani_id FROM kategori_preset_girdileri WHERE preset_id = ?", presetID)
	if err != nil {
		return nil, fmt.Errorf("preset girdileri okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []PresetGirdi
	for satirlar.Next() {
		var g PresetGirdi
		if err := satirlar.Scan(&g.ServisID, &g.Aksiyon, &g.ZamanPlaniID); err != nil {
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
			INSERT INTO kategori_preset_girdileri (preset_id, servis_id, aksiyon, zaman_plani_id)
			VALUES (?,?,?,?)`, presetID, g.ServisID, g.Aksiyon, g.ZamanPlaniID); err != nil {
			return fmt.Errorf("preset girdisi yazilamadi: %w", err)
		}
	}
	return nil
}

// presetAtamalariTx, PresetGuncelle'nin kendi tx'i icinden bu preset'i
// kullanan atamalari okuyabilmesi icin (PresetAtamalari yeni bir baglanti
// acmiyor, ayni tx uzerinden calisiyor).
func presetAtamalariTx(tx *sql.Tx, presetID int64) ([]PresetAtama, error) {
	satirlar, err := tx.Query(
		"SELECT kapsam_tipi, kapsam, kategori, zaman_plani_id FROM preset_atamalari WHERE preset_id = ?", presetID)
	if err != nil {
		return nil, fmt.Errorf("atamalar okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []PresetAtama
	for satirlar.Next() {
		var a PresetAtama
		a.PresetID = presetID
		if err := satirlar.Scan(&a.KapsamTipi, &a.Kapsam, &a.Kategori, &a.ZamanPlaniID); err != nil {
			return nil, fmt.Errorf("atama cozulemedi: %w", err)
		}
		out = append(out, a)
	}
	return out, satirlar.Err()
}

// presetTx, AtamaYap'in bir preseti (girdileriyle) KENDI tx'i icinden
// okuyabilmesi icin.
//
// Neden s.Presetler() DEGIL: bu okumanin sonucu hem "preset var mi /
// taban kategorisi uyuyor mu" dogrulamasinda hem de materyalizasyonda
// YAZILACAK icerik olarak kullaniliyor. Ayni transaction disinda
// okunsaydi (s.Presetler() gibi, tx.Begin()'den ONCE, hicbir kilit
// altinda degilken), araya giren esdegerli bir PresetGuncelle/PresetSil
// commit'i sessizce ESKI (stale) preset icerigini materyalize
// ettirebilirdi. Ayni tx uzerinden okumak, SQLite WAL'in anlik goruntu
// (snapshot) izolasyonuna bagliyor: aradaki cakisan bir commit varsa
// bizim tx.Commit() cagrimiz HATA doner (bkz. presetAtamalariTx'teki
// ayni gerekce) -- sessiz bayatlik yerine acik hata.
func presetTx(tx *sql.Tx, id int64) (*Preset, error) {
	var p Preset
	err := tx.QueryRow(`
		SELECT id, isim, taban_kategori, varsayilan_aksiyon
		FROM kategori_presetleri WHERE id = ?`, id,
	).Scan(&p.ID, &p.Isim, &p.TabanKategori, &p.VarsayilanAksiyon)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("preset okunamadi: %w", err)
	}

	satirlar, err := tx.Query(
		"SELECT servis_id, aksiyon, zaman_plani_id FROM kategori_preset_girdileri WHERE preset_id = ?", id)
	if err != nil {
		return nil, fmt.Errorf("preset girdileri okunamadi: %w", err)
	}
	defer satirlar.Close()
	for satirlar.Next() {
		var g PresetGirdi
		if err := satirlar.Scan(&g.ServisID, &g.Aksiyon, &g.ZamanPlaniID); err != nil {
			return nil, fmt.Errorf("preset girdisi cozulemedi: %w", err)
		}
		p.Girdiler = append(p.Girdiler, g)
	}
	if err := satirlar.Err(); err != nil {
		return nil, err
	}
	return &p, nil
}

// PresetGuncelle, var olan bir preseti gunceller: alanlari VE girdi
// listesini tumuyle degistirir (eski girdiler silinip yenileri yazilir --
// tekil girdi PATCH'i yok, panelin "New" diyalogu her seferinde tam
// listeyi gonderiyor). olusturan, cagiran controlpanel katmanindan gelen
// islemi yapan yonetici adi -- materyalizasyonda politika_kurallari.olusturan
// icin kullanilacak (Task 4).
//
// Bu preseti kullanan TUM atamalar (preset_atamalari) burada yeniden
// materyalize edilir: preset degistiyse, ondan tureyen politika_kurallari
// satirlari da guncel olmali -- aksi halde panel "guncellendi" derdi ama
// dnsfilter eski kurallari uygulamaya devam ederdi.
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

	// Taban kategori degisiyorsa VE preset en az bir atamada kullaniliyorsa
	// reddet: PresetGuncelle atamalari sadece YENI kategoriye gore yeniden
	// materyalize ediyor (bkz. asagidaki dongu), eski kategorinin
	// politika_kurallari satirlari ORTADA KALIRDI ve preset_atamalari.kategori
	// hic guncellenmedigi icin presetin gercek kategorisinden sapardi.
	// PresetSil'deki ayni desen (ErrPresetKullanimda): sessiz tutarsizlik
	// yerine acik hata.
	var mevcutTabanKategori string
	err = tx.QueryRow(
		"SELECT taban_kategori FROM kategori_presetleri WHERE id = ?", id,
	).Scan(&mevcutTabanKategori)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: id=%d", ErrPresetYok, id)
	}
	if err != nil {
		return fmt.Errorf("preset okunamadi: %w", err)
	}
	if mevcutTabanKategori != p.TabanKategori {
		var kullanim int
		if err := tx.QueryRow(
			"SELECT COUNT(*) FROM preset_atamalari WHERE preset_id = ?", id,
		).Scan(&kullanim); err != nil {
			return fmt.Errorf("kullanim sayisi okunamadi: %w", err)
		}
		if kullanim > 0 {
			return errors.New("preset atamada kullanilirken taban kategorisi degistirilemez: once atamalari kaldirin")
		}
	}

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

	atamalar, err := presetAtamalariTx(tx, id)
	if err != nil {
		return err
	}
	guncelPreset := p
	guncelPreset.ID = id
	for _, a := range atamalar {
		if err := s.materyalizeEt(tx, a.KapsamTipi, a.Kapsam, guncelPreset, a.ZamanPlaniID, olusturan); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("islem tamamlanamadi: %w", err)
	}
	kuralSurumu.Add(1)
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

// PresetAtama, bir kapsamin (cihaz/grup) bir kategori icin hangi
// preset'i kullandigini belirtir.
type PresetAtama struct {
	KapsamTipi   string `json:"kapsam_tipi"`
	Kapsam       string `json:"kapsam"`
	Kategori     string `json:"kategori"`
	PresetID     int64  `json:"preset_id"`
	ZamanPlaniID *int64 `json:"zaman_plani_id,omitempty"`
}

var gecerliAtamaKapsamTipleri = map[string]bool{"cihaz": true, "grup": true}

// PresetAtamalari, bir kapsamin (bos ise HEPSININ) guncel atamalarini
// doner.
func (s *Store) PresetAtamalari(kapsamTipi, kapsam string) ([]PresetAtama, error) {
	if s == nil || s.db == nil {
		return nil, ErrVeritabaniYok
	}

	q := "SELECT kapsam_tipi, kapsam, kategori, preset_id, zaman_plani_id FROM preset_atamalari"
	var args []any
	if kapsamTipi != "" || kapsam != "" {
		q += " WHERE kapsam_tipi = ? AND kapsam = ?"
		args = []any{kapsamTipi, kapsam}
	}

	satirlar, err := s.db.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("atamalar okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []PresetAtama
	for satirlar.Next() {
		var a PresetAtama
		if err := satirlar.Scan(&a.KapsamTipi, &a.Kapsam, &a.Kategori, &a.PresetID, &a.ZamanPlaniID); err != nil {
			return nil, fmt.Errorf("atama cozulemedi: %w", err)
		}
		out = append(out, a)
	}
	return out, satirlar.Err()
}

// AtamaYap, bir presetin bir kapsama atanmasini kaydeder ve
// politika_kurallari uzerinde MATERYALIZE eder (dnsfilter'in okudugu tek
// kaynak budur -- bkz. paket basi yorum).
func (s *Store) AtamaYap(a PresetAtama, olusturan string) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}
	if !gecerliAtamaKapsamTipleri[a.KapsamTipi] {
		return fmt.Errorf("gecersiz kapsam tipi: %q (cihaz ya da grup olmali)", a.KapsamTipi)
	}
	if strings.TrimSpace(a.Kapsam) == "" {
		return errors.New("kapsam bos olamaz")
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("islem baslatilamadi: %w", err)
	}
	defer tx.Rollback()

	// Preset'i s.Presetler() ile DEGIL, ayni tx uzerinden okuyoruz --
	// bkz. presetTx'teki gerekce (dosyanin ustunde, PresetGuncelle'den
	// once): bu okumanin sonucu asagida materyalize edilecek icerigin
	// ta kendisi, tx disinda okunsaydi araya giren bir PresetGuncelle
	// sessizce eski veri yazdirabilirdi.
	p, err := presetTx(tx, a.PresetID)
	if err != nil {
		return err
	}
	if p == nil {
		return fmt.Errorf("%w: id=%d", ErrPresetYok, a.PresetID)
	}
	if a.Kategori != p.TabanKategori {
		return fmt.Errorf("kategori (%q) preset'in taban kategorisiyle (%q) uyusmuyor",
			a.Kategori, p.TabanKategori)
	}

	if _, err := tx.Exec(`
		INSERT INTO preset_atamalari (kapsam_tipi, kapsam, kategori, preset_id, atandi, zaman_plani_id)
		VALUES (?,?,?,?,?,?)
		ON CONFLICT(kapsam_tipi, kapsam, kategori) DO UPDATE SET
			preset_id = excluded.preset_id, atandi = excluded.atandi, zaman_plani_id = excluded.zaman_plani_id`,
		a.KapsamTipi, a.Kapsam, a.Kategori, a.PresetID, time.Now(), a.ZamanPlaniID); err != nil {
		return fmt.Errorf("atama yazilamadi: %w", err)
	}

	if err := s.materyalizeEt(tx, a.KapsamTipi, a.Kapsam, *p, a.ZamanPlaniID, olusturan); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("islem tamamlanamadi: %w", err)
	}
	kuralSurumu.Add(1)
	return nil
}

// AtamaKaldir, bir atamayi kaldirir ("varsayilan"a don): atama satiri VE
// materyalize edilmis politika_kurallari satirlari silinir, dnsfilter
// otomatik global kurala duser.
func (s *Store) AtamaKaldir(kapsamTipi, kapsam, kategori string) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("islem baslatilamadi: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`
		DELETE FROM preset_atamalari WHERE kapsam_tipi = ? AND kapsam = ? AND kategori = ?`,
		kapsamTipi, kapsam, kategori); err != nil {
		return fmt.Errorf("atama silinemedi: %w", err)
	}
	if err := s.temizleMateryalizasyon(tx, kapsamTipi, kapsam, kategori); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("islem tamamlanamadi: %w", err)
	}
	kuralSurumu.Add(1)
	return nil
}

// materyalizeEt, bir preset'i belirli bir (kapsam_tipi, kapsam) hedefine
// politika_kurallari uzerinde YENIDEN YAZAR: once temizler (bkz.
// temizleMateryalizasyon), sonra guncel preset'ten yazar.
//
// zamanPlaniID: ATAMANIN kendi zaman plani (kategori satirina kopyalanir,
// preset TANIMININ degil -- ayni preset farkli kapsamlara farkli
// zamanlamayla atanabilmeli, bkz.
// docs/superpowers/specs/2026-09-04-zaman-planlari-design.md,
// "Materyalizasyon"). Her girdinin KENDI ZamanPlaniID'si (preset TANIMININ
// parcasi) servis satirina kopyalanir.
//
// Neden servis satiri yalniz GIRDISI OLAN platformlar icin: dnsfilter
// servis > kategori oncelikli calisiyor, yani kategori satiri zaten
// "listelenmeyen tum platformlar" icin varsayilan_aksiyon'u kapsiyor.
func (s *Store) materyalizeEt(tx *sql.Tx, kapsamTipi, kapsam string, p Preset, zamanPlaniID *int64, olusturan string) error {
	if err := s.temizleMateryalizasyonTx(tx, kapsamTipi, kapsam, p.TabanKategori); err != nil {
		return err
	}

	now := time.Now()
	if _, err := tx.Exec(`
		INSERT INTO politika_kurallari
			(hedef_tipi, hedef, aksiyon, kapsam_tipi, kapsam, olusturuldu, olusturan, zaman_plani_id)
		VALUES ('kategori', ?, ?, ?, ?, ?, ?, ?)`,
		p.TabanKategori, p.VarsayilanAksiyon, kapsamTipi, kapsam, now, olusturan, zamanPlaniID); err != nil {
		return fmt.Errorf("kategori kurali yazilamadi: %w", err)
	}
	for _, g := range p.Girdiler {
		if _, err := tx.Exec(`
			INSERT INTO politika_kurallari
				(hedef_tipi, hedef, aksiyon, kapsam_tipi, kapsam, olusturuldu, olusturan, zaman_plani_id)
			VALUES ('servis', ?, ?, ?, ?, ?, ?, ?)`,
			g.ServisID, g.Aksiyon, kapsamTipi, kapsam, now, olusturan, g.ZamanPlaniID); err != nil {
			return fmt.Errorf("servis kurali yazilamadi: %w", err)
		}
	}
	return nil
}

// temizleMateryalizasyon, disaridan (tx'siz) cagrilan kucuk sarmalayici --
// AtamaKaldir'in kendi tx'i icinde kullanir.
func (s *Store) temizleMateryalizasyon(tx *sql.Tx, kapsamTipi, kapsam, kategori string) error {
	return s.temizleMateryalizasyonTx(tx, kapsamTipi, kapsam, kategori)
}

// temizleMateryalizasyonTx, bir (kapsam_tipi, kapsam, kategori) icin daha
// once materyalize edilmis TUM politika_kurallari satirlarini siler:
// kategori satiri + o kategorideki TUM platformlarin servis satirlari
// (yalniz preset'in GUNCEL girdileri degil -- onceki bir duzenlemede
// kaldirilmis bir istisnanin izi kalmasin diye).
func (s *Store) temizleMateryalizasyonTx(tx *sql.Tx, kapsamTipi, kapsam, kategori string) error {
	if _, err := tx.Exec(`
		DELETE FROM politika_kurallari
		WHERE kapsam_tipi = ? AND kapsam = ? AND hedef_tipi = 'kategori' AND hedef = ?`,
		kapsamTipi, kapsam, kategori); err != nil {
		return fmt.Errorf("eski kategori kurali silinemedi: %w", err)
	}

	servisler, err := s.Servisler()
	if err != nil {
		return fmt.Errorf("servisler okunamadi: %w", err)
	}
	for _, sv := range servisler {
		if sv.Kategori != kategori {
			continue
		}
		if _, err := tx.Exec(`
			DELETE FROM politika_kurallari
			WHERE kapsam_tipi = ? AND kapsam = ? AND hedef_tipi = 'servis' AND hedef = ?`,
			kapsamTipi, kapsam, sv.ID); err != nil {
			return fmt.Errorf("eski servis kurali silinemedi: %w", err)
		}
	}
	return nil
}

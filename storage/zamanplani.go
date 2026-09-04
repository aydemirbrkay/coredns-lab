// M6 zamanlama: adlandirilmis, yeniden kullanilabilir zaman planlari.
// Referans: FortiGate'in "Recurring Schedule" + "Schedule Group" modeli,
// Turkiye gunleri/saat dilimine uyarlanmis (bkz.
// docs/superpowers/specs/2026-09-04-zaman-planlari-design.md).
package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	TurTekil    = "tekil"
	TurBirlesik = "birlesik"
)

// ZamanPlani, adlandirilmis bir zaman plani.
//
// Araliklar: yalniz tur=tekil icin DOLU -- CRUD'dan (ZamanPlanlari)
// donerken KENDI aralik satirlarini tasir; DNS karar motoruna yuklenirken
// (ZamanPlanlariHaritasi) tur=birlesik planlar icin de bu alan uyelerin
// araliklarinin BIRLESIMIYLE doldurulur (bkz. AktifMi yorumu).
//
// Uyeler: yalniz tur=birlesik icin ve yalniz CRUD (ZamanPlanlari)
// donerken DOLU -- panelin "bu birlesik plan sunlardan olusuyor"
// gosterimi icin. ZamanPlanlariHaritasi bu alani doldurmaz (AktifMi ona
// bakmiyor).
type ZamanPlani struct {
	ID        int64          `json:"id"`
	Isim      string         `json:"isim"`
	Tur       string         `json:"tur"`
	Araliklar []ZamanAraligi `json:"araliklar,omitempty"`
	Uyeler    []int64        `json:"uyeler,omitempty"`
}

// ZamanAraligi, bir tekil planin coklu gun secimi + tek saat araligi.
type ZamanAraligi struct {
	Gunler    []string `json:"gunler"`
	Baslangic string   `json:"baslangic"`
	Bitis     string   `json:"bitis"`
}

var (
	ErrZamanPlaniYok        = errors.New("zaman plani bulunamadi")
	ErrZamanPlaniKullanimda = errors.New("zaman plani en az bir yerde kullaniliyor")
)

// gunKisaltmalari, time.Weekday sirasiyla (Pazar=0) Turkce kisaltmalar.
var gunKisaltmalari = [7]string{"paz", "pzt", "sal", "car", "per", "cum", "cmt"}

func gunKisaltmasi(g time.Weekday) string { return gunKisaltmalari[g] }

func gunlerdeVarMi(gunler []string, aranan string) bool {
	for _, g := range gunler {
		if g == aranan {
			return true
		}
	}
	return false
}

// dakikayaCevir, "HH:MM" bicimini gun-ici dakikaya (0-1439) cevirir.
func dakikayaCevir(hhmm string) (int, error) {
	parcalar := strings.Split(hhmm, ":")
	if len(parcalar) != 2 {
		return 0, fmt.Errorf("gecersiz saat bicimi: %q", hhmm)
	}
	saat, err1 := strconv.Atoi(parcalar[0])
	dakika, err2 := strconv.Atoi(parcalar[1])
	if err1 != nil || err2 != nil || saat < 0 || saat > 23 || dakika < 0 || dakika > 59 {
		return 0, fmt.Errorf("gecersiz saat bicimi: %q", hhmm)
	}
	return saat*60 + dakika, nil
}

// aktifMi, verilen zaman (Europe/Istanbul'a cevrilmis) icin bu tek
// araligin aktif olup olmadigini soyler.
//
// GECE YARISINI SARAN ARALIKLAR (baslangic > bitis, orn. 22:00-06:00):
// gun listesi araligin BASLADIGI gune gore kontrol edilir. Bu yuzden iki
// ayri kontrol var: (1) BUGUN gun listesindeyse VE simdi baslangictan
// sonraysa (aksam kismi), (2) DUN gun listesindeyse VE simdi bitisten
// onceyse (sabaha sarkan kisim) -- boylece "Cuma 22:00-06:00" kullanicisi
// gun listesine ayrica "Cumartesi" eklemek ZORUNDA KALMAZ.
func (a ZamanAraligi) aktifMi(simdi time.Time) bool {
	bDk, err1 := dakikayaCevir(a.Baslangic)
	eDk, err2 := dakikayaCevir(a.Bitis)
	if err1 != nil || err2 != nil {
		return false
	}
	simdiDk := simdi.Hour()*60 + simdi.Minute()
	sariyor := bDk > eDk

	bugun := gunKisaltmasi(simdi.Weekday())
	if gunlerdeVarMi(a.Gunler, bugun) {
		if !sariyor {
			if simdiDk >= bDk && simdiDk < eDk {
				return true
			}
		} else if simdiDk >= bDk {
			return true
		}
	}
	if sariyor {
		dun := gunKisaltmasi(simdi.Add(-24 * time.Hour).Weekday())
		if gunlerdeVarMi(a.Gunler, dun) && simdiDk < eDk {
			return true
		}
	}
	return false
}

// AktifMi, plan icindeki araliklardan HERHANGI BIRI aktifse true doner.
//
// tur=tekil VE tur=birlesik icin AYNI mantik: birlesik planlar
// ZamanPlanlariHaritasi tarafindan yuklenirken Araliklar alanlari
// uyelerinin BIRLESIMIYLE (OR semantigi, FortiGate'teki schedule group
// birlesimiyle ayni) onceden doldurulur -- burada ayrica tur kontrolu ya
// da uye cozumlemesi GEREKMEZ.
func (p ZamanPlani) AktifMi(simdi time.Time) bool {
	for _, a := range p.Araliklar {
		if a.aktifMi(simdi) {
			return true
		}
	}
	return false
}

// bakimPenceresiBaslangicDk / bakimPenceresiBitisDk: kesifZamanlayiciBaslat
// (03:00) ve katalogZamanlayiciBaslat (04:00) icin guvenli tampon --
// docs/superpowers/specs/2026-09-04-zaman-planlari-design.md, "Bakim
// penceresi dogrulamasi".
const (
	bakimPenceresiBaslangicDk = 3 * 60
	bakimPenceresiBitisDk     = 5 * 60
)

// araliklarCakisiyorMu, iki (muhtemelen gece yarisini saran) dakika
// araligi [b1,e1) ve [b2,e2) kesisiyor mu soyler. b2<e2 varsayilir
// (bakim penceresi hic sarmiyor).
func araliklarCakisiyorMu(b1, e1, b2, e2 int) bool {
	if b1 < e1 {
		return b1 < e2 && e1 > b2
	}
	return b1 < e2 || e1 > b2
}

// araligiDogrula, bir ZamanAraligi'nin gun/saat alanlarini ve bakim
// penceresiyle cakismadigini kontrol eder.
func araligiDogrula(a ZamanAraligi) error {
	if len(a.Gunler) == 0 {
		return errors.New("en az bir gun secilmeli")
	}
	gecerliGun := map[string]bool{}
	for _, g := range gunKisaltmalari {
		gecerliGun[g] = true
	}
	for _, g := range a.Gunler {
		if !gecerliGun[g] {
			return fmt.Errorf("gecersiz gun: %q", g)
		}
	}
	bDk, err := dakikayaCevir(a.Baslangic)
	if err != nil {
		return fmt.Errorf("baslangic: %w", err)
	}
	eDk, err := dakikayaCevir(a.Bitis)
	if err != nil {
		return fmt.Errorf("bitis: %w", err)
	}
	if bDk == eDk {
		return errors.New("baslangic ve bitis ayni olamaz")
	}
	if araliklarCakisiyorMu(bDk, eDk, bakimPenceresiBaslangicDk, bakimPenceresiBitisDk) {
		return errors.New("bakim penceresiyle (03:00-05:00) cakisan bir zaman plani olusturulamaz")
	}
	return nil
}

// ZamanPlaniOlustur, yeni bir plan yazar (tekil: araliklarla, birlesik:
// uyelerle).
func (s *Store) ZamanPlaniOlustur(p ZamanPlani) (int64, error) {
	if s == nil || s.db == nil {
		return 0, ErrVeritabaniYok
	}
	if err := planiDogrula(s, p); err != nil {
		return 0, err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("islem baslatilamadi: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	sonuc, err := tx.Exec(`INSERT INTO zaman_planlari (isim, tur) VALUES (?,?)`, p.Isim, p.Tur)
	if err != nil {
		return 0, fmt.Errorf("plan yazilamadi: %w", err)
	}
	id, err := sonuc.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("plan id alinamadi: %w", err)
	}

	if err := planIcerigiYazTx(tx, id, p); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("islem tamamlanamadi: %w", err)
	}
	return id, nil
}

// planiDogrula, tur'a gore araliklari/uyeleri dogrular; birlesik
// uyelerinin GERCEKTEN tur=tekil oldugunu kontrol eder (ic ice birlesik
// yasagi).
func planiDogrula(s *Store, p ZamanPlani) error {
	if strings.TrimSpace(p.Isim) == "" {
		return errors.New("plan ismi bos olamaz")
	}
	switch p.Tur {
	case TurTekil:
		if len(p.Araliklar) == 0 {
			return errors.New("tekil plan en az bir aralik icermeli")
		}
		for _, a := range p.Araliklar {
			if err := araligiDogrula(a); err != nil {
				return err
			}
		}
	case TurBirlesik:
		if len(p.Uyeler) == 0 {
			return errors.New("birlesik plan en az bir uye icermeli")
		}
		for _, uyeID := range p.Uyeler {
			var uyeTur string
			err := s.db.QueryRow(`SELECT tur FROM zaman_planlari WHERE id = ?`, uyeID).Scan(&uyeTur)
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: uye id=%d", ErrZamanPlaniYok, uyeID)
			}
			if err != nil {
				return fmt.Errorf("uye plani okunamadi: %w", err)
			}
			if uyeTur != TurTekil {
				return fmt.Errorf("birlesik planin uyesi tekil olmali (id=%d, tur=%q)", uyeID, uyeTur)
			}
		}
	default:
		return fmt.Errorf("gecersiz tur: %q", p.Tur)
	}
	return nil
}

func planIcerigiYazTx(tx *sql.Tx, planID int64, p ZamanPlani) error {
	if p.Tur == TurTekil {
		for _, a := range p.Araliklar {
			if _, err := tx.Exec(
				`INSERT INTO zaman_plani_araliklari (plan_id, gunler, baslangic, bitis) VALUES (?,?,?,?)`,
				planID, strings.Join(a.Gunler, ","), a.Baslangic, a.Bitis); err != nil {
				return fmt.Errorf("aralik yazilamadi: %w", err)
			}
		}
		return nil
	}
	for _, uyeID := range p.Uyeler {
		if _, err := tx.Exec(
			`INSERT INTO zaman_plani_uyeleri (birlesik_id, uye_id) VALUES (?,?)`,
			planID, uyeID); err != nil {
			return fmt.Errorf("uye yazilamadi: %w", err)
		}
	}
	return nil
}

// ZamanPlaniGuncelle, var olan bir planin alanlarini VE icerigini
// (araliklar/uyeler) tumuyle degistirir -- PresetGuncelle ile ayni
// desen: eski icerik silinip yenisi yazilir.
func (s *Store) ZamanPlaniGuncelle(id int64, p ZamanPlani) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}
	if err := planiDogrula(s, p); err != nil {
		return err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("islem baslatilamadi: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	sonuc, err := tx.Exec(`UPDATE zaman_planlari SET isim = ?, tur = ? WHERE id = ?`, p.Isim, p.Tur, id)
	if err != nil {
		return fmt.Errorf("plan guncellenemedi: %w", err)
	}
	n, err := sonuc.RowsAffected()
	if err != nil {
		return fmt.Errorf("plan guncellenemedi: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: id=%d", ErrZamanPlaniYok, id)
	}

	if _, err := tx.Exec(`DELETE FROM zaman_plani_araliklari WHERE plan_id = ?`, id); err != nil {
		return fmt.Errorf("eski araliklar silinemedi: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM zaman_plani_uyeleri WHERE birlesik_id = ?`, id); err != nil {
		return fmt.Errorf("eski uyeler silinemedi: %w", err)
	}
	if err := planIcerigiYazTx(tx, id, p); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("islem tamamlanamadi: %w", err)
	}
	return nil
}

// ZamanPlaniSil, kullanimda OLMAYAN bir plani siler -- ErrPresetKullanimda
// ile ayni desen (bkz. storage/preset.go PresetSil). "Kullanimda" UC
// yerde kontrol edilir: baska bir birlesik planin uyesi, ya da
// politika_kurallari/preset_atamalari/kategori_preset_girdileri'nde
// referansi olan bir satir.
func (s *Store) ZamanPlaniSil(id int64) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("islem baslatilamadi: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	kullanim := 0
	for _, sorgu := range []string{
		`SELECT COUNT(*) FROM zaman_plani_uyeleri WHERE uye_id = ?`,
		`SELECT COUNT(*) FROM politika_kurallari WHERE zaman_plani_id = ?`,
		`SELECT COUNT(*) FROM preset_atamalari WHERE zaman_plani_id = ?`,
		`SELECT COUNT(*) FROM kategori_preset_girdileri WHERE zaman_plani_id = ?`,
	} {
		var sayi int
		if err := tx.QueryRow(sorgu, id).Scan(&sayi); err != nil {
			return fmt.Errorf("kullanim sayisi okunamadi: %w", err)
		}
		kullanim += sayi
	}
	if kullanim > 0 {
		return fmt.Errorf("%w: %d yerde", ErrZamanPlaniKullanimda, kullanim)
	}

	if _, err := tx.Exec(`DELETE FROM zaman_plani_araliklari WHERE plan_id = ?`, id); err != nil {
		return fmt.Errorf("araliklar silinemedi: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM zaman_plani_uyeleri WHERE birlesik_id = ?`, id); err != nil {
		return fmt.Errorf("uyeler silinemedi: %w", err)
	}
	sonuc, err := tx.Exec(`DELETE FROM zaman_planlari WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("plan silinemedi: %w", err)
	}
	n, err := sonuc.RowsAffected()
	if err != nil {
		return fmt.Errorf("plan silinemedi: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: id=%d", ErrZamanPlaniYok, id)
	}

	return tx.Commit()
}

// ZamanPlanlari, TUM planlari (tekil: kendi araliklariyla, birlesik: uye
// id listesiyle) doner -- panelin "Zaman planlari" ekrani icin.
func (s *Store) ZamanPlanlari() ([]ZamanPlani, error) {
	if s == nil || s.db == nil {
		return nil, ErrVeritabaniYok
	}
	satirlar, err := s.db.Query(`SELECT id, isim, tur FROM zaman_planlari ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("planlar okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []ZamanPlani
	for satirlar.Next() {
		var p ZamanPlani
		if err := satirlar.Scan(&p.ID, &p.Isim, &p.Tur); err != nil {
			return nil, fmt.Errorf("plan cozulemedi: %w", err)
		}
		out = append(out, p)
	}
	if err := satirlar.Err(); err != nil {
		return nil, err
	}

	for i := range out {
		if out[i].Tur == TurTekil {
			araliklar, err := s.planAraliklariOku(out[i].ID)
			if err != nil {
				return nil, err
			}
			out[i].Araliklar = araliklar
		} else {
			uyeler, err := s.planUyeleriOku(out[i].ID)
			if err != nil {
				return nil, err
			}
			out[i].Uyeler = uyeler
		}
	}
	return out, nil
}

func (s *Store) planAraliklariOku(planID int64) ([]ZamanAraligi, error) {
	satirlar, err := s.db.Query(
		`SELECT gunler, baslangic, bitis FROM zaman_plani_araliklari WHERE plan_id = ?`, planID)
	if err != nil {
		return nil, fmt.Errorf("araliklar okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []ZamanAraligi
	for satirlar.Next() {
		var gunlerCSV string
		var a ZamanAraligi
		if err := satirlar.Scan(&gunlerCSV, &a.Baslangic, &a.Bitis); err != nil {
			return nil, fmt.Errorf("aralik cozulemedi: %w", err)
		}
		a.Gunler = strings.Split(gunlerCSV, ",")
		out = append(out, a)
	}
	return out, satirlar.Err()
}

func (s *Store) planUyeleriOku(birlesikID int64) ([]int64, error) {
	satirlar, err := s.db.Query(
		`SELECT uye_id FROM zaman_plani_uyeleri WHERE birlesik_id = ?`, birlesikID)
	if err != nil {
		return nil, fmt.Errorf("uyeler okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []int64
	for satirlar.Next() {
		var uyeID int64
		if err := satirlar.Scan(&uyeID); err != nil {
			return nil, fmt.Errorf("uye cozulemedi: %w", err)
		}
		out = append(out, uyeID)
	}
	return out, satirlar.Err()
}

// ZamanPlanlariHaritasi, DNS karar motoruna (dnsfilter) yuklenecek
// haritayi doner -- tur=birlesik planlarin Araliklar alani UYELERININ
// BIRLESIMIYLE ONCEDEN DOLDURULUR (bkz. ZamanPlani.AktifMi yorumu), boylece
// sicak yolda tek-argumanli AktifMi(simdi) tur ayrimi yapmadan calisir.
func (s *Store) ZamanPlanlariHaritasi() (map[int64]ZamanPlani, error) {
	planlar, err := s.ZamanPlanlari()
	if err != nil {
		return nil, err
	}
	harita := make(map[int64]ZamanPlani, len(planlar))
	for _, p := range planlar {
		harita[p.ID] = p
	}
	for id, p := range harita {
		if p.Tur != TurBirlesik {
			continue
		}
		var flattened []ZamanAraligi
		for _, uyeID := range p.Uyeler {
			if uye, ok := harita[uyeID]; ok {
				flattened = append(flattened, uye.Araliklar...)
			}
		}
		p.Araliklar = flattened
		harita[id] = p
	}
	return harita, nil
}

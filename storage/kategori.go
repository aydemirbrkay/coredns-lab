// Kategori ve servis siniflandirmasi: alan adi -> kategori + platform.
//
// Bu DURUM verisi (SQLite), log degil. Uc kaynaktan besleniyor ve
// aralarinda net bir ONCELIK var:
//
//	gomulu  (0) -- binary'ye gomulu curated liste, offline calisir
//	katalog (1) -- panelden indirilen servis katalogu
//	elle    (2) -- kullanicinin panelden yaptigi duzeltme
//
// Dusuk oncelikli bir kaynak yuksegin uzerine YAZAMAZ: katalog yeniden
// indirildiginde kullanicinin duzeltmeleri korunur, aksi halde her
// senkrondan sonra ayni duzeltmeyi tekrar yapmak gerekirdi.
package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"sync/atomic"
	"time"
)

// Kaynak degerleri ve oncelikleri.
const (
	KaynakGomulu  = "gomulu"
	KaynakKatalog = "katalog"
	KaynakElle    = "elle"
)

// kaynakOncelikleri, hangi kaynagin hangisini ezebilecegini belirler.
var kaynakOncelikleri = map[string]int{
	KaynakGomulu:  0,
	KaynakKatalog: 1,
	KaynakElle:    2,
}

// KategoriGirdisi, tek bir alan adinin siniflandirmasi.
type KategoriGirdisi struct {
	Domain   string    `json:"domain"`
	Kategori string    `json:"kategori"`
	ServisID string    `json:"servis_id"`
	Kaynak   string    `json:"kaynak"`
	Eklendi  time.Time `json:"eklendi"`
}

// Servis, bir platform (instagram, youtube...). Kategori kirilimina
// inildiginde gosterilen birim.
type Servis struct {
	ID       string `json:"id"`
	Ad       string `json:"ad"`
	Kategori string `json:"kategori"`
	Kaynak   string `json:"kaynak"`
}

// kategoriSurumu, siniflandirma kumesinin surec ici surum sayaci.
// dnsfilter bunu izleyip trie'yi yeniden kuruyor (kuralSurumu ile ayni
// desen ve ayni gerekce: her sorguda veritabanina gitmek kabul edilemez).
var kategoriSurumu atomic.Uint64

// KategoriSurumu, mevcut surumu doner.
func (s *Store) KategoriSurumu() uint64 { return kategoriSurumu.Load() }

// ErrKategoriYok, silinmek istenen siniflandirma bulunamadiginda doner.
var ErrKategoriYok = errors.New("kategori girdisi bulunamadi")

// KategoriYaz, bir kaynaktan gelen siniflandirmalari toplu yazar.
//
// ONCELIK: yalnizca kendi onceliginden DUSUK ya da ESIT bir satirin
// uzerine yazar. Esitlik dahil, cunku ayni kaynak kendi kaydini
// guncelleyebilmeli (katalog yeniden indirildiginde bir servisin
// kategorisi degismis olabilir).
//
// Gecersiz girdiler (bos alan adi, bos kategori) SESSIZCE atlanir: bir
// listede tek bozuk satir yuzunden butun senkronu reddetmek, sistemi
// tamamen siniflandirmasiz birakirdi. Bos alan adi ozellikle tehlikeli --
// domainmatch'te kok dugumu isaretleyip HER sorguyu eslestirirdi.
func (s *Store) KategoriYaz(girdiler []KategoriGirdisi, kaynak string) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}
	oncelik, ok := kaynakOncelikleri[kaynak]
	if !ok {
		return fmt.Errorf("gecersiz kaynak: %q", kaynak)
	}
	if len(girdiler) == 0 {
		return nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("kategori yazimi baslatilamadi: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // Commit basariliysa etkisiz

	ifade, err := tx.Prepare(`
		INSERT INTO kategori_domain (domain, kategori, servis_id, kaynak, oncelik, eklendi)
		VALUES (?,?,?,?,?,?)
		ON CONFLICT(domain) DO UPDATE SET
			kategori  = excluded.kategori,
			servis_id = excluded.servis_id,
			kaynak    = excluded.kaynak,
			oncelik   = excluded.oncelik,
			eklendi   = excluded.eklendi
		WHERE excluded.oncelik >= kategori_domain.oncelik`)
	if err != nil {
		return fmt.Errorf("kategori ifadesi hazirlanamadi: %w", err)
	}
	defer ifade.Close()

	simdi := time.Now()
	var yazilan int
	for _, g := range girdiler {
		d, err := hedefiNormallestir(g.Domain, "domain")
		if err != nil || d == "" || g.Kategori == "" {
			// Gecersiz bir alan adi (bozuk katalog satiri, saf IP,
			// public suffix...) sessizce ATLANIR: bir kaynagin tek
			// bozuk satiri tum katalog ice aktarimini durdurmamali.
			continue
		}
		if _, err := ifade.Exec(d, g.Kategori, g.ServisID, kaynak, oncelik, simdi); err != nil {
			return fmt.Errorf("kategori yazilamadi (%s): %w", d, err)
		}
		yazilan++
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("kategori yazimi tamamlanamadi: %w", err)
	}
	if yazilan > 0 {
		kategoriSurumu.Add(1)
	}
	return nil
}

// KategoriGirdileri, siniflandirmalari (ve toplam satir sayisini) doner.
//
// limit <= 0 ise sinirsiz: tum girdiler donulur (eski davranis, panel
// disindaki cagiranlar -- tohumlama, kesif tarayicilari, dnsfilter -- icin
// geriye uyumluluk).
func (s *Store) KategoriGirdileri(limit, offset int) (girdiler []KategoriGirdisi, toplam int, err error) {
	if s == nil || s.db == nil {
		return nil, 0, ErrVeritabaniYok
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM kategori_domain`).Scan(&toplam); err != nil {
		return nil, 0, fmt.Errorf("kategori girdi sayisi okunamadi: %w", err)
	}

	q := `SELECT domain, kategori, servis_id, kaynak, eklendi FROM kategori_domain ORDER BY domain`
	var satirlar *sql.Rows
	if limit > 0 {
		q += ` LIMIT ? OFFSET ?`
		satirlar, err = s.db.Query(q, limit, offset)
	} else {
		satirlar, err = s.db.Query(q)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("kategoriler okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []KategoriGirdisi
	for satirlar.Next() {
		var g KategoriGirdisi
		if err := satirlar.Scan(&g.Domain, &g.Kategori, &g.ServisID, &g.Kaynak, &g.Eklendi); err != nil {
			return nil, 0, fmt.Errorf("kategori cozulemedi: %w", err)
		}
		out = append(out, g)
	}
	return out, toplam, satirlar.Err()
}

// KategoriSil, bir alan adinin siniflandirmasini kaldirir.
//
// Kaynak GOZETILMEZ: kullanici katalogdan ya da gomulu listeden gelen bir
// siniflandirmayi da kaldirabilmeli. Gomulu liste bir sonraki acilista
// yeniden tohumlanacagi icin (bkz. KategorileriTohumla) kalici bir silme
// istiyorsa kullanici bunun yerine "elle" bir duzeltme koymali -- panel
// bu ayrimi aciklar.
func (s *Store) KategoriSil(domain string) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}
	d, err := hedefiNormallestir(domain, "domain")
	if err != nil {
		return err
	}
	if d == "" {
		return errors.New("alan adi bos olamaz")
	}

	sonuc, err := s.db.Exec(`DELETE FROM kategori_domain WHERE domain = ?`, d)
	if err != nil {
		return fmt.Errorf("kategori silinemedi: %w", err)
	}
	n, err := sonuc.RowsAffected()
	if err != nil {
		return fmt.Errorf("kategori silinemedi: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: %s", ErrKategoriYok, d)
	}

	kategoriSurumu.Add(1)
	return nil
}

// KategoriGecersizleriTemizle, kategori_domain tablosunda artik GECERSIZ
// sayilan satirlari siler. Tek seferlik bir goc: Grup 0/1 duzeltmelerinden
// (hedefiNormallestir'e IDN/etiket/IP dogrulamasi, kuralindanAlanAdi'na
// istisna/kozmetik kural filtresi eklenmesi) ONCE yazilmis bozuk AdGuard
// kurallari ("@@||ornek.com", "ornek.com##.reklam", "~ornek.com", saf IP...)
// veritabaninda kalici olarak durur -- katalog yeniden indirildiginde
// UZERINE YAZILMAZ (ON CONFLICT yalnizca hala uretilen alan adlarini
// gunceller, yetim satirlari SILMEZ).
//
// IDEMPOTENT: bir satirin gecerliligi bugunku hedefiNormallestir ile
// yeniden kontrol edilir; gecerli satirlara (farkli normallestirilmis
// olsa bile -- ornegin eski bir IDN kaydi) DOKUNULMAZ, yalnizca hata
// donenler silinir.
func (s *Store) KategoriGecersizleriTemizle() (int, error) {
	if s == nil || s.db == nil {
		return 0, ErrVeritabaniYok
	}

	satirlar, err := s.db.Query(`SELECT domain FROM kategori_domain`)
	if err != nil {
		return 0, fmt.Errorf("kategori domain listesi okunamadi: %w", err)
	}
	var gecersizler []string
	for satirlar.Next() {
		var d string
		if err := satirlar.Scan(&d); err != nil {
			satirlar.Close()
			return 0, fmt.Errorf("kategori domain cozulemedi: %w", err)
		}
		if depoAlanAdiGecersizMi(d) {
			gecersizler = append(gecersizler, d)
		}
	}
	if err := satirlar.Err(); err != nil {
		satirlar.Close()
		return 0, err
	}
	satirlar.Close()

	if len(gecersizler) == 0 {
		return 0, nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("temizlik baslatilamadi: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // Commit basariliysa etkisiz

	ifade, err := tx.Prepare(`DELETE FROM kategori_domain WHERE domain = ?`)
	if err != nil {
		return 0, fmt.Errorf("silme ifadesi hazirlanamadi: %w", err)
	}
	defer ifade.Close()

	var silinen int
	for _, d := range gecersizler {
		if _, err := ifade.Exec(d); err != nil {
			return 0, fmt.Errorf("gecersiz kayit silinemedi (%s): %w", d, err)
		}
		silinen++
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("temizlik tamamlanamadi: %w", err)
	}
	kategoriSurumu.Add(1)
	return silinen, nil
}

// ServisYaz, servis (platform) tanimlarini toplu yazar. Oncelik kurali
// kategori girdileriyle ayni.
func (s *Store) ServisYaz(servisler []Servis, kaynak string) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}
	oncelik, ok := kaynakOncelikleri[kaynak]
	if !ok {
		return fmt.Errorf("gecersiz kaynak: %q", kaynak)
	}
	if len(servisler) == 0 {
		return nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("servis yazimi baslatilamadi: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	ifade, err := tx.Prepare(`
		INSERT INTO servisler (id, ad, kategori, kaynak, oncelik)
		VALUES (?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			ad       = excluded.ad,
			kategori = excluded.kategori,
			kaynak   = excluded.kaynak,
			oncelik  = excluded.oncelik
		WHERE excluded.oncelik >= servisler.oncelik`)
	if err != nil {
		return fmt.Errorf("servis ifadesi hazirlanamadi: %w", err)
	}
	defer ifade.Close()

	for _, sv := range servisler {
		if sv.ID == "" || sv.Kategori == "" {
			continue
		}
		ad := sv.Ad
		if ad == "" {
			ad = sv.ID
		}
		if _, err := ifade.Exec(sv.ID, ad, sv.Kategori, kaynak, oncelik); err != nil {
			return fmt.Errorf("servis yazilamadi (%s): %w", sv.ID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("servis yazimi tamamlanamadi: %w", err)
	}
	kategoriSurumu.Add(1)
	return nil
}

// Servisler, tum platform tanimlarini doner.
func (s *Store) Servisler() ([]Servis, error) {
	if s == nil || s.db == nil {
		return nil, ErrVeritabaniYok
	}

	satirlar, err := s.db.Query(`SELECT id, ad, kategori, kaynak FROM servisler ORDER BY ad`)
	if err != nil {
		return nil, fmt.Errorf("servisler okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []Servis
	for satirlar.Next() {
		var sv Servis
		if err := satirlar.Scan(&sv.ID, &sv.Ad, &sv.Kategori, &sv.Kaynak); err != nil {
			return nil, fmt.Errorf("servis cozulemedi: %w", err)
		}
		out = append(out, sv)
	}
	return out, satirlar.Err()
}

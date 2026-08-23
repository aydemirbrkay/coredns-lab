// Politika kurallari: panelden yazilan, dnsfilter'in okudugu "firewall"
// kurallari.
//
// Bu DURUM verisi (SQLite), log degil -- projenin "log mu, durum mu"
// ayrimi geregi. Kurallar okunur, guncellenir, silinir; zaman serisi
// degildir.
package storage

import (
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
)

// AzamiHedefUzunlugu, bir kural hedefinin ust siniri.
//
// RFC 1035'e gore tam nitelikli bir alan adi en fazla 253 bayttir.
// Sinirsiz metin hem veritabanini sisirir hem panel tablosunu bozar;
// ayrica boyle bir girdi zaten gecerli bir alan adi olamaz.
const AzamiHedefUzunlugu = 253

// Gecerli aksiyonlar. Sema CHECK kisiti da ayni kumeyi zorluyor; buradaki
// dogrulama hatanin ANLASILIR olmasi icin (SQLite CHECK ihlali "constraint
// failed" der, hangi alan oldugunu soylemez).
//
// "allow" bir ISTISNA aksiyonu: kategori genelinde engel varken tekil bir
// alan adina izin vermek icin (Dilim 3). Kural YOKLUGU zaten allow demek.
var gecerliAksiyonlar = map[string]bool{
	"allow": true, "watch": true, "block": true, "deny": true,
}

var gecerliHedefTipleri = map[string]bool{
	"domain": true, "kategori": true, "servis": true,
}

var gecerliKapsamTipleri = map[string]bool{
	"global": true, "cihaz": true, "grup": true,
}

// Kural, tek bir politika satiri.
type Kural struct {
	ID         int64  `json:"id"`
	HedefTipi  string `json:"hedef_tipi"`  // bos ise "domain"
	Hedef      string `json:"hedef"`       // alan adi / kategori / servis id
	Aksiyon    string `json:"aksiyon"`     // watch | block | deny | allow
	KapsamTipi string `json:"kapsam_tipi"` // bos ise "global"
	Kapsam     string `json:"kapsam"`      // cihaz IP'si ya da grup adi
	Oncelik    int    `json:"oncelik"`

	Olusturuldu time.Time `json:"olusturuldu"`
	Olusturan   string    `json:"olusturan"`
}

// kuralSurumu, kural kumesinin surec ici surum sayaci.
//
// Neden global degil de paket duzeyinde atomik: dnsfilter, kurallarin
// degisip degismedigini UCUZ bir sekilde anlayabilmeli. Her sorguda
// veritabanina gitmek DNS yolunda kabul edilemez; surum karsilastirmasi
// tek bir atomik okuma.
var kuralSurumu atomic.Uint64

// KuralSurumu, mevcut surumu doner. Her ekleme/silme bunu artirir.
func (s *Store) KuralSurumu() uint64 { return kuralSurumu.Load() }

// Kurallar, tum kurallari doner (en yeni once).
func (s *Store) Kurallar() ([]Kural, error) {
	if s == nil || s.db == nil {
		return nil, ErrVeritabaniYok
	}

	satirlar, err := s.db.Query(`
		SELECT id, hedef_tipi, hedef, aksiyon, kapsam_tipi, kapsam,
		       oncelik, olusturuldu, olusturan
		FROM politika_kurallari
		ORDER BY id DESC`)
	if err != nil {
		return nil, fmt.Errorf("kurallar okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []Kural
	for satirlar.Next() {
		var k Kural
		if err := satirlar.Scan(&k.ID, &k.HedefTipi, &k.Hedef, &k.Aksiyon,
			&k.KapsamTipi, &k.Kapsam, &k.Oncelik, &k.Olusturuldu, &k.Olusturan); err != nil {
			return nil, fmt.Errorf("kural cozulemedi: %w", err)
		}
		out = append(out, k)
	}
	return out, satirlar.Err()
}

// KuralEkle, kurali yazar; ayni hedef+kapsam zaten varsa GUNCELLER.
//
// Ustune yazma bilincli: aksi halde panelde ayni alan adi iki satir
// olarak gorunur ve hangisinin gecerli oldugu kayit sirasina kalirdi.
func (s *Store) KuralEkle(k Kural) (int64, error) {
	if s == nil || s.db == nil {
		return 0, ErrVeritabaniYok
	}

	k, err := kuraliDogrula(k)
	if err != nil {
		return 0, err
	}

	// ON CONFLICT, semadaki idx_kural_hedef benzersiz indeksine dayaniyor.
	sonuc, err := s.db.Exec(`
		INSERT INTO politika_kurallari
			(hedef_tipi, hedef, aksiyon, kapsam_tipi, kapsam, oncelik, olusturuldu, olusturan)
		VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(hedef_tipi, hedef, kapsam_tipi, kapsam) DO UPDATE SET
			aksiyon     = excluded.aksiyon,
			oncelik     = excluded.oncelik,
			olusturuldu = excluded.olusturuldu,
			olusturan   = excluded.olusturan`,
		k.HedefTipi, k.Hedef, k.Aksiyon, k.KapsamTipi, k.Kapsam,
		k.Oncelik, k.Olusturuldu, k.Olusturan)
	if err != nil {
		return 0, fmt.Errorf("kural yazilamadi: %w", err)
	}

	kuralSurumu.Add(1)

	id, err := sonuc.LastInsertId()
	if err != nil {
		// Guncelleme yolunda LastInsertId anlamli olmayabilir; kural
		// yazildi, id'yi bulamamak cagriyi basarisiz saymaz.
		return 0, nil
	}
	return id, nil
}

// KuralSil, kurali siler. Kural yoksa HATA doner: panel "silindi" deyip
// kural durmaya devam etmemeli.
func (s *Store) KuralSil(id int64) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}

	sonuc, err := s.db.Exec(`DELETE FROM politika_kurallari WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("kural silinemedi: %w", err)
	}
	n, err := sonuc.RowsAffected()
	if err != nil {
		return fmt.Errorf("kural silinemedi: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: id=%d", ErrKuralYok, id)
	}

	kuralSurumu.Add(1)
	return nil
}

// ErrKuralYok, silinmek istenen kural bulunamadiginda doner.
var ErrKuralYok = errors.New("kural bulunamadi")

// ErrVeritabaniYok, Store acilmadan cagrildiginda doner.
var ErrVeritabaniYok = errors.New("veritabani acik degil")

// kuraliDogrula, varsayilanlari uygular ve girdiyi denetler.
//
// Hedef NORMALLESTIRILIYOR (kucuk harf, bosluk ve sondaki nokta atilir):
// kullanici "  INSTAGRAM.com. " yazdiginda bu, "instagram.com" ile AYNI
// kural olmali. Aksi halde ayni site icin birden fazla satir olusur,
// biri silindiginde digeri sessizce kalirdi.
func kuraliDogrula(k Kural) (Kural, error) {
	if k.HedefTipi == "" {
		k.HedefTipi = "domain"
	}
	if k.KapsamTipi == "" {
		k.KapsamTipi = "global"
	}
	if k.Olusturuldu.IsZero() {
		k.Olusturuldu = time.Now()
	}

	if !gecerliHedefTipleri[k.HedefTipi] {
		return k, fmt.Errorf("gecersiz hedef tipi: %q", k.HedefTipi)
	}
	if !gecerliKapsamTipleri[k.KapsamTipi] {
		return k, fmt.Errorf("gecersiz kapsam tipi: %q", k.KapsamTipi)
	}
	if !gecerliAksiyonlar[k.Aksiyon] {
		return k, fmt.Errorf("gecersiz aksiyon: %q (watch, block, deny ya da allow)", k.Aksiyon)
	}

	k.Hedef = hedefiNormallestir(k.Hedef, k.HedefTipi)
	if k.Hedef == "" {
		// Bos hedef domainmatch'te KOK dugumu isaretler ve HER sorguyu
		// eslestirirdi -- tek satirlik bir hata tum internetin
		// engellenmesi demek olurdu.
		return k, errors.New("kural hedefi bos olamaz")
	}
	if len(k.Hedef) > AzamiHedefUzunlugu {
		return k, fmt.Errorf("kural hedefi cok uzun (%d bayt, ust sinir %d)",
			len(k.Hedef), AzamiHedefUzunlugu)
	}
	return k, nil
}

// hedefiNormallestir, alan adini kanonik hale getirir. Kategori/servis
// hedefleri alan adi degildir; onlarda yalnizca bosluk ve buyuk harf
// duzeltilir.
func hedefiNormallestir(hedef, tip string) string {
	h := strings.ToLower(strings.TrimSpace(hedef))
	if tip != "domain" {
		return h
	}
	h = strings.TrimSuffix(h, ".")
	// Yalnizca noktalardan olusan girdi ("...") bos sayilir.
	if strings.Trim(h, ".") == "" {
		return ""
	}
	return h
}

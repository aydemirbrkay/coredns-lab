// Kesif onerileri: kullanicinin zaten uretttigi DNS sorgu gecmisinden
// bilinen servislerin katalogdaki eksik alan adlarini bulup admin
// onayina sunan katman. dnsfilter.ServeDNS yoluna hic dokunmuyor --
// tamamen bu paketin (storage) ve controlpanel'in isi.
//
// bkz. docs/superpowers/specs/2026-08-31-kesif-onerileri-design.md
package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// KesifOnerisi, bekleyen/islenmis bir kesif adayi.
type KesifOnerisi struct {
	ID            int64     `json:"id"`
	Domain        string    `json:"domain"`
	ServisID      string    `json:"servis_id"`
	Kategori      string    `json:"kategori"`
	Yontem        string    `json:"yontem"`
	PaylasimliCDN bool      `json:"paylasimli_cdn"`
	Gorulme       int       `json:"gorulme"`
	IlkGorulen    time.Time `json:"ilk_gorulen"`
	SonGorulme    time.Time `json:"son_gorulme"`
	Durum         string    `json:"durum"`
}

// ErrKesifOnerisiYok, var olmayan bir oneri id'sine islemekte
// kullanildiginda doner.
var ErrKesifOnerisiYok = errors.New("kesif onerisi bulunamadi")

// KesifOnerileri, "bekliyor" durumundaki tum onerileri en yeni gorulenden
// eskiye dogru doner (panel listesi icin).
func (s *Store) KesifOnerileri() ([]KesifOnerisi, error) {
	if s == nil || s.db == nil {
		return nil, ErrVeritabaniYok
	}
	rows, err := s.db.Query(`
		SELECT id, domain, servis_id, kategori, yontem, paylasimli_cdn,
		       gorulme, ilk_gorulen, son_gorulme, durum
		FROM kesif_onerileri WHERE durum = 'bekliyor' ORDER BY son_gorulme DESC`)
	if err != nil {
		return nil, fmt.Errorf("kesif onerileri okunamadi: %w", err)
	}
	defer rows.Close()

	var out []KesifOnerisi
	for rows.Next() {
		var k KesifOnerisi
		var cdn int
		var ilk, son string
		if err := rows.Scan(&k.ID, &k.Domain, &k.ServisID, &k.Kategori, &k.Yontem,
			&cdn, &k.Gorulme, &ilk, &son, &k.Durum); err != nil {
			return nil, fmt.Errorf("kesif onerisi cozulemedi: %w", err)
		}
		k.PaylasimliCDN = cdn != 0
		k.IlkGorulen, _ = time.Parse(tsLayout, ilk)
		k.SonGorulme, _ = time.Parse(tsLayout, son)
		out = append(out, k)
	}
	return out, rows.Err()
}

// kesifOneriGetir, tek bir oneriyi id'yle okur (KesifOnayla/Reddet
// icin -- domain/servis/kategori bilgisi kategori_domain yazimi icin
// gerekiyor).
func kesifOneriGetir(tx *sql.Tx, id int64) (KesifOnerisi, error) {
	var k KesifOnerisi
	err := tx.QueryRow(
		`SELECT id, domain, servis_id, kategori, durum FROM kesif_onerileri WHERE id = ?`, id,
	).Scan(&k.ID, &k.Domain, &k.ServisID, &k.Kategori, &k.Durum)
	if errors.Is(err, sql.ErrNoRows) {
		return KesifOnerisi{}, ErrKesifOnerisiYok
	}
	if err != nil {
		return KesifOnerisi{}, fmt.Errorf("kesif onerisi okunamadi: %w", err)
	}
	return k, nil
}

// KesifOnayla, TEK bir oneriyi onaylar: kategori_domain'e KaynakElle
// olarak yazar, oneriyi "onaylandi" isaretler.
//
// TRIE'YI YENIDEN KURDURMAZ: bu fonksiyon saf bir veri islemi katmani
// (storage), reload tetiklemesi CAGIRANIN (controlpanel/kesif.go, Task 6)
// sorumlulugunda -- internal/state zaten storage'i import ettigi icin
// storage'in internal/state'i geri import etmesi bir derleme dongusu
// olurdu. storage.KategoriYaz de ayni sebeple state.KurallariYenile()
// cagirmiyor, caniranlari (controlpanel/kategori.go) cagiriyor -- ayni
// desen.
//
// kapsamModu su an SADECE "fqdn" destekliyor -- "ust_alan_adi" (apex
// genisletme, paylasimli CDN korumasiyla birlikte) ayri bir gelecek
// adimda eklenecek (spec bolum 4.6, "kapsam DISI" degil ama bu ilk
// surumde YOK).
func (s *Store) KesifOnayla(id int64, kullanici, kapsamModu string) error {
	return s.kesifTopluOnaylaIc([]int64{id}, kullanici, kapsamModu)
}

// KesifTopluOnayla, BIRDEN FAZLA oneriyi TEK bir KategoriYaz cagrisiyla
// onaylar -- panelde bir admin N oneriyi art arda onayladiginda N ayri
// yazma islemi yerine tek toplu yazim yapmak icin (bkz. spec bolum 4.6/7).
// Trie reload'u yine CAGIRANIN sorumlulugunda (bkz. KesifOnayla yorumu).
func (s *Store) KesifTopluOnayla(idler []int64, kullanici, kapsamModu string) error {
	return s.kesifTopluOnaylaIc(idler, kullanici, kapsamModu)
}

func (s *Store) kesifTopluOnaylaIc(idler []int64, kullanici, kapsamModu string) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}
	if kapsamModu != "fqdn" {
		return fmt.Errorf("desteklenmeyen kapsam modu: %q", kapsamModu)
	}

	// ADIM 1: OKU + KARAR VER (yazma yok). Salt-okunur bir tx icinde --
	// birden fazla SELECT'in tutarli bir anlik goruntude kalmasi icin,
	// ama bu asamada hicbir UPDATE/INSERT yapilmiyor.
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("kesif onayi baslatilamadi: %w", err)
	}
	var girdiler []KategoriGirdisi
	var islenecekIdler []int64
	for _, id := range idler {
		k, err := kesifOneriGetir(tx, id)
		if err != nil {
			tx.Rollback() //nolint:errcheck
			return err
		}
		if k.Durum != "bekliyor" {
			continue // zaten islenmis, sessizce atla (idempotent)
		}

		// MIMARI DUZELTME (Task 2'nin ikinci uygulama denemesinde
		// bulundu): KategoriYaz'in ON CONFLICT kosulu
		// ("oncelik >= kategori_domain.oncelik", kategori.go:103) AYNI
		// oncelikteki (elle) bir kaydin UZERINE YAZILMASINA izin verir
		// -- bu, bir adminin KENDI onceki elle duzeltmesini
		// guncelleyebilmesi icin BILINCLI boyle (KategoriYaz'in genel
		// sozlesmesi, degistirilmiyor). Ama kesif onayi BASKA bir elle
		// kaydi (adminin ayrica ve bilerek yaptigi bir duzeltme) sessizce
		// ezerse spec bolum 4.6'nin "elle kaynakli MEVCUT
		// siniflandirmalar asla otomatik ezilmez" garantisi bozulur. Bu
		// yuzden BURADA, KategoriYaz'a girmeden ONCE, domain'in MEVCUT
		// kaynagi kontrol ediliyor: zaten 'elle' ise bu domain icin
		// YAZILMIYOR (oneri yine de "onaylandi" isaretleniyor -- adminin
		// onay karari gecerli, sadece veri zaten daha guclu bir kaynaktan
		// geliyor).
		var mevcutKaynak string
		err = tx.QueryRow(`SELECT kaynak FROM kategori_domain WHERE domain = ?`, k.Domain).Scan(&mevcutKaynak)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			tx.Rollback() //nolint:errcheck
			return fmt.Errorf("mevcut siniflandirma kontrol edilemedi: %w", err)
		}
		if mevcutKaynak != KaynakElle {
			girdiler = append(girdiler, KategoriGirdisi{
				Domain: k.Domain, Kategori: k.Kategori, ServisID: k.ServisID,
			})
		}
		islenecekIdler = append(islenecekIdler, id)
	}
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		return fmt.Errorf("kesif onayi okuma islemi kapatilamadi: %w", err)
	}

	// ADIM 2: SINIFLANDIRMAYI YAZ. Bu BASARISIZ olursa HICBIR oneri
	// 'onaylandi' isaretlenmedigi icin hepsi 'bekliyor' kalir -- admin
	// tekrar onaylamayi denedigi zaman islem sessizce atlanmiyor,
	// oldugu gibi yeniden denenir (bkz. asagidaki MIMARI DUZELTME notu).
	//
	// MIMARI DUZELTME (final inceleme, Important #1): onceki tasarimda
	// oneri durumu ONCE 'onaylandi' isaretlenip SONRA KategoriYaz ayri
	// bir islemde cagriliyordu -- KategoriYaz basarisiz olursa oneri
	// KALICI OLARAK 'onaylandi' isaretli ama siniflandirma HIC
	// yazilmamis kalirdi, VE bir sonraki deneme "zaten islenmis"
	// diyerek sessizce atlardi (veri kaybi, sessiz ve KURTARILAMAZ).
	// Sirayi degistirerek (once yaz, SONRA isaretle) bu risk ortadan
	// kalkiyor: yazma basarisiz olursa hicbir sey isaretlenmedigi icin
	// guvenli sekilde yeniden denenebilir.
	if len(girdiler) > 0 {
		if err := s.KategoriYaz(girdiler, KaynakElle); err != nil {
			return fmt.Errorf("kategori_domain yazilamadi: %w", err)
		}
	}

	// ADIM 3: ONERILERI ISARETLE. Bu noktada siniflandirma zaten
	// basariyla yazildi (ya da hic yazilacak bir sey yoktu) -- SADECE
	// simdi 'onaylandi' isaretleniyor. Bu adim basarisiz olsa bile
	// (cok dusuk ihtimal, ayni DB) en kotu durum zararsiz: oneri hala
	// 'bekliyor' gorunur, bir sonraki onay denemesi AYNI (zaten dogru)
	// veriyi tekrar yazar -- veri kaybi degil, zararsiz tekrar.
	if len(islenecekIdler) > 0 {
		tx2, err := s.db.Begin()
		if err != nil {
			return fmt.Errorf("kesif onayi isaretleme baslatilamadi: %w", err)
		}
		defer tx2.Rollback() //nolint:errcheck // Commit basariliysa etkisiz
		for _, id := range islenecekIdler {
			if _, err := tx2.Exec(`UPDATE kesif_onerileri SET durum = 'onaylandi' WHERE id = ?`, id); err != nil {
				return fmt.Errorf("oneri guncellenemedi: %w", err)
			}
		}
		if err := tx2.Commit(); err != nil {
			return fmt.Errorf("kesif onayi kaydedilemedi: %w", err)
		}
	}
	return nil
}

// KesifReddet, bir oneriyi "reddedildi" isaretler -- bir daha hic
// onerilmez (Gecis A/B upsert'i SADECE 'bekliyor' satirlari gunceller).
func (s *Store) KesifReddet(id int64) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}
	res, err := s.db.Exec(`UPDATE kesif_onerileri SET durum = 'reddedildi' WHERE id = ? AND durum = 'bekliyor'`, id)
	if err != nil {
		return fmt.Errorf("kesif onerisi reddedilemedi: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrKesifOnerisiYok
	}
	return nil
}

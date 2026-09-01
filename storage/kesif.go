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
	"sort"
	"strings"
	"time"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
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

// kesifMinTokenUzunlugu, otomata eklenecek servis ID'lerinin asgari
// uzunlugu -- 3 karakterden kisa ID'ler ("x" gibi) asiri genel token
// gurultusu uretir (bkz. dnsfilter/setup.go'daki ayni gerekce,
// "bilinen marka kisayolu" yorumu).
const kesifMinTokenUzunlugu = 3

var kesifPsl = domainmatch.YeniPSL()

// kesifCheckpointOku, Gecis A/B'nin en son taradigi zamani doner. Hic
// taranmamissa (satir yok) SIFIR time.Time doner -- cagiran bunu "cok
// eski, siniri yok" olarak yorumlamali DEGIL, ilk calistirmada
// "simdiden baslasin" ilkesi geregi cagiran "simdi"yi kullanir (bkz.
// asagidaki KesifTaraIsimEslesmesi).
// NOT (Task 3 kendi-inceleme duzeltmesi): sql.NullString + time.Parse(tsLayout, ...)
// YERINE dogrudan sql.NullTime kullaniliyor. Brief'in ilk hali NullString
// kullaniyordu ama DATETIME sutun affinitisine sahip bir sutunu
// modernc.org/sqlite otomatik time.Time'a cozup donduruyor; hedef *string
// (NullString icindeki) olunca database/sql'in convertAssign'i bunu
// RFC3339Nano ile YENIDEN bicimlendiriyor ("2026-08-31T16:35:52.819Z"),
// tsLayout ("2006-01-02 15:04:05.000") ile PARSE EDILEMEZ hale geliyor --
// checkpoint yazildiktan hemen sonra okunmaya calisilinca hata veriyordu
// (kategori.go:151'deki g.Eklendi time.Time alanina DOGRUDAN Scan eden
// AYNI projedeki kurulu desenle tutarli hale getirildi).
func (s *Store) kesifCheckpointOku(sutun string) (time.Time, error) {
	var deger sql.NullTime
	err := s.db.QueryRow(`SELECT ` + sutun + ` FROM kesif_durum WHERE id = 1`).Scan(&deger)
	if errors.Is(err, sql.ErrNoRows) || !deger.Valid {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("kesif checkpoint okunamadi: %w", err)
	}
	return deger.Time, nil
}

func (s *Store) kesifCheckpointYaz(sutun string, an time.Time) error {
	_, err := s.db.Exec(
		`INSERT INTO kesif_durum (id, `+sutun+`) VALUES (1, ?)
		 ON CONFLICT(id) DO UPDATE SET `+sutun+` = excluded.`+sutun,
		an.UTC().Format(tsLayout))
	return err
}

// kesifTokenEtiketSiniriKabul, bir token'in kimlik etiketi icinde SADECE
// basta ya da '-'/'.' ile ayrilmis bir sinirdan sonra baslamasi VE
// hemen ARDINDAN da (varsa) '-' ile ayrilmis ya da etiketin sonu olmasi
// gerektigini kontrol eder. Uretim yolundaki (onizleme.go
// patlamaEslesiyorMu) SINIRSIZ strings.Contains'ten BILEREK farkli --
// kesif DENETIMSIZ yeni veri urettigi icin ek bir suzgec burada gerekli
// (bkz. spec 4.2, adim 4). Uretim yolunda DEGISIKLIK YOK.
//
// NOT (Task 3 kendi-inceleme duzeltmesi): SADECE bas sinirini kontrol
// etmek YETERSIZ -- "meta" token'i "metadata" etiketinin TAM BASINDA
// (idx==0) baslar ama hemen ardindan "data" gelir, bir ayirac veya
// etiket sonu DEGIL. Bu, gorevin kendi tasarim hedefinin ("meta"
// yanlislikla "metadata.com" icinde eslesmemeli) tam olarak onlemeye
// calistigi durum -- SADECE bas kontrolu bunu ONLEMEZ, bu yuzden
// eslesmenin HEMEN SONRASI da (etiketin sonu ya da '-') dogrulaniyor.
func kesifTokenEtiketSiniriKabul(etiket, token string) bool {
	idx := strings.Index(etiket, token)
	if idx < 0 {
		return false
	}
	if idx > 0 {
		onceki := etiket[idx-1]
		if onceki != '-' && onceki != '.' {
			return false
		}
	}
	sonrakiIdx := idx + len(token)
	if sonrakiIdx < len(etiket) && etiket[sonrakiIdx] != '-' {
		return false
	}
	return true
}

// KesifTaraIsimEslesmesi (Gecis A): servisler tablosundaki TUM ID'lerden
// tek bir Aho-Corasick otomati kurar, checkpoint'ten simdiye kadarki
// YENI sorgulanmis domainleri OpenObserve'den tek bir toplu sorguyla
// ceker, kimlik etiketi eslesen ama kategori_domain'de olmayanlari aday
// olarak isaretler. yeniAday, bu cagride EKLENEN (guncellenen degil)
// satir sayisidir. havuzTasti, OpenObserve'den cekilen aday qname
// sayisi kesifAdayUstSinir'i DOLDURDUYSA true -- boyle bir durumda bu
// taramada bazi adaylarin ATLANMIS olabilecegi anlamina gelir (bkz.
// onizleme.go'daki AdayHavuzuTasti ile ayni gerekce).
func (s *Store) KesifTaraIsimEslesmesi() (yeniAday int, havuzTasti bool, err error) {
	if s == nil || s.db == nil {
		return 0, false, ErrVeritabaniYok
	}
	b := s.bag()
	if b.o2 == nil {
		return 0, false, ErrObserveYok
	}
	if !s.kesifTaramaKilit.TryLock() {
		return 0, false, errors.New("kesif taramasi zaten calisiyor")
	}
	defer s.kesifTaramaKilit.Unlock()

	servisler, err := s.Servisler()
	if err != nil {
		return 0, false, fmt.Errorf("servisler okunamadi: %w", err)
	}
	kategoriBySID := map[string]string{}
	otomat := domainmatch.YeniOtomat[string]()
	for _, sv := range servisler {
		kategoriBySID[sv.ID] = sv.Kategori
		if len(sv.ID) < kesifMinTokenUzunlugu {
			continue
		}
		otomat.Ekle(sv.ID, sv.ID)
	}
	otomat.Kur()

	bilinen := map[string]bool{}
	girdiler, _, err := s.KategoriGirdileri(0, 0)
	if err != nil {
		return 0, false, fmt.Errorf("kategori girdileri okunamadi: %w", err)
	}
	for _, g := range girdiler {
		bilinen[g.Domain] = true
	}

	gizli, err := s.GizlenenCihazlar()
	if err != nil {
		return 0, false, fmt.Errorf("gizleme listesi okunamadi: %w", err)
	}

	baslangic, err := s.kesifCheckpointOku("son_tarama_a")
	if err != nil {
		return 0, false, err
	}
	simdi := time.Now()
	if baslangic.IsZero() {
		baslangic = simdi.Add(-time.Minute) // ilk calistirma: "simdiden baslasin"
	}

	sonuc, err := b.o2.Ara(kesifDistinctQnameSorgusu(gizli), baslangic, simdi, kesifAdayUstSinir, 0)
	if err != nil {
		return 0, false, fmt.Errorf("kesif aday sorgusu: %w", err)
	}
	havuzTasti = len(sonuc.Hits) >= kesifAdayUstSinir

	simdiStr := simdi.UTC().Format(tsLayout)
	for _, h := range sonuc.Hits {
		qname := strings.TrimSuffix(strings.ToLower(metin(h["qname"])), ".")
		if qname == "" || bilinen[qname] {
			continue
		}
		etiket := kesifPsl.KimlikEtiketi(qname)
		if etiket == "" {
			continue
		}
		degerIfc, bulunduMu := otomat.Bul(etiket)
		if !bulunduMu {
			continue
		}
		servisID := degerIfc
		if !kesifTokenEtiketSiniriKabul(etiket, servisID) {
			continue
		}

		gorulme := int(sayi(h["adet"]))
		eklendiMi, err := s.kesifAdayUpsert(qname, servisID, kategoriBySID[servisID], "isim_eslesmesi", gorulme, simdiStr)
		if err != nil {
			return yeniAday, havuzTasti, err
		}
		if eklendiMi {
			yeniAday++
		}
	}

	if err := s.kesifPaylasimliCDNGuncelle(); err != nil {
		return yeniAday, havuzTasti, fmt.Errorf("paylasimli cdn guncellemesi: %w", err)
	}

	if err := s.kesifCheckpointYaz("son_tarama_a", simdi); err != nil {
		return yeniAday, havuzTasti, fmt.Errorf("checkpoint yazilamadi: %w", err)
	}
	return yeniAday, havuzTasti, nil
}

// kesifAdayUstSinir, OpenObserve'den cekilen aday qname sayisinin ust
// siniri -- onizleme.go'daki patlamaYaricapiAdaySinir ile ayni gerekce
// (asiri genis bir sonuc paneli/belllegi yormasin).
const kesifAdayUstSinir = 5000

func kesifDistinctQnameSorgusu(gizli []string) string {
	q := `SELECT qname, count(*) AS adet FROM "dns_queries"`
	q = whereEkle(q, kosullar("", "", "", nil, gizli, nil))
	return q + " GROUP BY qname ORDER BY adet DESC"
}

// kesifAdayUpsert, bir adayi kesif_onerileri'ne ekler ya da (SADECE
// 'bekliyor' durumundaysa) gorulme/son_gorulme'sini gunceller. Onaylanmis
// ya da reddedilmis bir onerinin uzerine ASLA yazilmaz -- reddedilen bir
// yanlis pozitif (bkz. spec riskler) bir sonraki taramada sessizce geri
// gelmemeli.
func (s *Store) kesifAdayUpsert(domain, servisID, kategori, yontem string, gorulme int, simdiStr string) (eklendiMi bool, err error) {
	res, err := s.db.Exec(`
		UPDATE kesif_onerileri SET gorulme = ?, son_gorulme = ?
		WHERE domain = ? AND servis_id = ? AND durum = 'bekliyor'`,
		gorulme, simdiStr, domain, servisID)
	if err != nil {
		return false, fmt.Errorf("kesif adayi guncellenemedi: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return false, nil
	}

	// Satir yok VEYA onaylanmis/reddedilmis (guncelleme 0 satir etkiledi)
	// -- ikisini ayirt etmek icin var olup olmadigina bak.
	var mevcut int
	err = s.db.QueryRow(`SELECT COUNT(*) FROM kesif_onerileri WHERE domain = ? AND servis_id = ?`, domain, servisID).Scan(&mevcut)
	if err != nil {
		return false, fmt.Errorf("kesif adayi kontrol edilemedi: %w", err)
	}
	if mevcut > 0 {
		return false, nil // onaylanmis/reddedilmis, dokunma
	}

	if _, err := s.db.Exec(`
		INSERT INTO kesif_onerileri (domain, servis_id, kategori, yontem, gorulme, ilk_gorulen, son_gorulme)
		VALUES (?,?,?,?,?,?,?)`,
		domain, servisID, kategori, yontem, gorulme, simdiStr, simdiStr); err != nil {
		return false, fmt.Errorf("kesif adayi eklenemedi: %w", err)
	}
	return true, nil
}

const (
	// kesifPencere, bir servis domaininin gorulme aninin +-'i icindeki
	// hangi diger sorgularin "ayni oturumda" sayilacagini belirler.
	kesifPencere = 3 * time.Second

	// kesifOturumBosluk, iki servis-anchor arasinin FARKLI bir oturum
	// sayilmasi icin gereken asgari bosluk -- ayni uygulama oturumu
	// icinde ayni servis domaini saniyeler icinde defalarca sorulabilir,
	// bunlarin hepsini AYRI oturum saymak K esigini yapaylikla sisirirdi.
	kesifOturumBosluk = 60 * time.Second

	// kesifMinOturum, bir adayin onerilebilmesi icin gereken asgari
	// farkli oturum sayisi (bkz. spec 4.3, K).
	kesifMinOturum = 5

	// kesifOzgulOraniEsigi, bir adayin "S'ye ozgu" sayilmasi icin S ile
	// birlikte gorulme sayisinin TOPLAM (S'li + S'siz) gorulme sayisina
	// orani en az bu olmali. Altinda kalirsa (S olsun olmasin HER YERDE
	// esit sikilikta goruluyor) genel arka plan gurultusu sayilir ve
	// elenir (bkz. spec 4.3 adim 5).
	kesifOzgulOraniEsigi = 0.5
)

type kesifHamOlay struct {
	ts       time.Time
	clientIP string
	qname    string
}

func kesifHamOlaySorgusu(gizli []string) string {
	q := `SELECT _timestamp, client_ip, qname FROM "dns_queries"`
	q = whereEkle(q, kosullar("", "", "", nil, gizli, nil))
	return q + " ORDER BY client_ip, _timestamp"
}

// kesifAdayIstatistik, tek bir (domain, servis_id) cifti icin TUM
// CIHAZLARIN TOPLAMI olan oturum/gorulme sayaclari -- K esigi ve
// ozgulluk orani cihazlar ARASI birlesik kanitla hesaplaniyor.
// sonOturumAnkoru BURADA YOK (final inceleme, Critical bulgu): oturum
// sayimi SADECE bir cihazin KENDI zaman cizelgesinde anlamli, asagidaki
// sonOturumAnkorlari haritasina tasindi.
type kesifAdayIstatistik struct {
	servisID       string
	kategori       string
	oturumSayisi   int
	sVarkenGorulme int // S'nin +-pencere araliginda gorulme sayisi (TUM cihazlar)
	toplamGorulme  int // bu domainin HAM VERIDE, S olsun olmasin, TOPLAM gorulme sayisi
}

// KesifTaraZamanselKorelasyon (Gecis B): checkpoint'ten simdiye kadarki
// HAM olaylari (distinct degil, her sorgu) client_ip+zaman sirasiyla
// ceker, her cihazin KENDI zaman cizelgesinde bilinen servis
// domainlerinin +-kesifPencere araligindaki siniflandirilmamis
// domainleri aday isaretler, K farkli oturum + ozgullux esigini gecen
// adaylari onerir. SADECE gece calistirilmasi tasarlanan agir bir
// islem (bkz. spec 4.3) -- HAM olay hacmiyle olcekleniyor.
//
// havuzTasti, OpenObserve'den cekilen ham olay sayisi kesifAdayUstSinir'i
// DOLDURDUYSA true -- bkz. KesifTaraIsimEslesmesi yorumu, ayni gerekce.
func (s *Store) KesifTaraZamanselKorelasyon() (yeniAday int, havuzTasti bool, err error) {
	if s == nil || s.db == nil {
		return 0, false, ErrVeritabaniYok
	}
	b := s.bag()
	if b.o2 == nil {
		return 0, false, ErrObserveYok
	}
	if !s.kesifTaramaKilit.TryLock() {
		return 0, false, errors.New("kesif taramasi zaten calisiyor")
	}
	defer s.kesifTaramaKilit.Unlock()

	bilinenServis := map[string]string{} // domain -> servis_id
	kategoriBySID := map[string]string{}
	girdiler, _, err := s.KategoriGirdileri(0, 0)
	if err != nil {
		return 0, false, fmt.Errorf("kategori girdileri okunamadi: %w", err)
	}
	for _, g := range girdiler {
		if g.ServisID != "" {
			bilinenServis[g.Domain] = g.ServisID
		}
	}
	servisler, err := s.Servisler()
	if err != nil {
		return 0, false, fmt.Errorf("servisler okunamadi: %w", err)
	}
	for _, sv := range servisler {
		kategoriBySID[sv.ID] = sv.Kategori
	}

	gizli, err := s.GizlenenCihazlar()
	if err != nil {
		return 0, false, fmt.Errorf("gizleme listesi okunamadi: %w", err)
	}

	baslangic, err := s.kesifCheckpointOku("son_tarama_b")
	if err != nil {
		return 0, false, err
	}
	simdi := time.Now()
	if baslangic.IsZero() {
		baslangic = simdi.Add(-time.Minute)
	}

	sonuc, err := b.o2.Ara(kesifHamOlaySorgusu(gizli), baslangic, simdi, kesifAdayUstSinir, 0)
	if err != nil {
		return 0, false, fmt.Errorf("kesif ham olay sorgusu: %w", err)
	}
	havuzTasti = len(sonuc.Hits) >= kesifAdayUstSinir

	var olaylar []kesifHamOlay
	for _, h := range sonuc.Hits {
		qname := strings.TrimSuffix(strings.ToLower(metin(h["qname"])), ".")
		if qname == "" {
			continue
		}
		olaylar = append(olaylar, kesifHamOlay{
			ts:       zamanDamgasiCoz(h["_timestamp"]),
			clientIP: metin(h["client_ip"]),
			qname:    qname,
		})
	}
	sort.Slice(olaylar, func(i, j int) bool {
		if olaylar[i].clientIP != olaylar[j].clientIP {
			return olaylar[i].clientIP < olaylar[j].clientIP
		}
		return olaylar[i].ts.Before(olaylar[j].ts)
	})

	// istatistikler[domain][servisID] -- ayni domain birden fazla
	// servisle korelasyona girebilir (bkz. spec 4.1, UNIQUE(domain,servis_id)),
	// TUM CIHAZLARIN TOPLAMI (K esigi ve ozgulluk orani cihazlar arasi
	// birlesik kanitla hesaplaniyor).
	istatistikler := map[string]map[string]*kesifAdayIstatistik{}

	// sonOturumAnkorlari, HER CIHAZIN KENDI "son oturum ankoru"
	// bilgisini AYRI tutuyor -- anahtar clientIP, deger ise
	// "domain\x00servisID" -> son ankor zamani.
	//
	// MIMARI DUZELTME (final inceleme, Critical bulgu): bu harita
	// OLMADAN (sonOturumAnkoru dogrudan kesifAdayIstatistik icinde,
	// TEK bir paylasilan alan olarak tutulsaydi), farkli cihazlarin
	// olaylari client_ip alfabetik sirasinda ISLENIRKEN bir onceki
	// cihazin son ankoru bir SONRAKI cihazin ilk ankoruyla
	// karsilastirilirdi -- iki alakasiz cihazin etkinligi yanlislikla
	// "ayni oturum" sayilabilir ya da rastgele sekilde sayilamazdi.
	// Oturum sayimi SADECE bir cihazin KENDI zaman cizelgesinde
	// anlamli (bkz. spec 4.3 adim 2) -- bu yuzden bu sayim AYRI, cihaz
	// bazli bir harita ile yapiliyor, sadece NIHAI toplam
	// (oturumSayisi/sVarkenGorulme) cihazlar arasi birlesiyor.
	sonOturumAnkorlari := map[string]map[string]time.Time{}

	adayEkle := func(clientIP, domain, servisID, kategori string, an time.Time) {
		if istatistikler[domain] == nil {
			istatistikler[domain] = map[string]*kesifAdayIstatistik{}
		}
		ist := istatistikler[domain][servisID]
		if ist == nil {
			ist = &kesifAdayIstatistik{servisID: servisID, kategori: kategori}
			istatistikler[domain][servisID] = ist
		}
		ist.sVarkenGorulme++

		if sonOturumAnkorlari[clientIP] == nil {
			sonOturumAnkorlari[clientIP] = map[string]time.Time{}
		}
		anahtar := domain + "\x00" + servisID
		son, varMi := sonOturumAnkorlari[clientIP][anahtar]
		if !varMi || an.Sub(son) > kesifOturumBosluk {
			ist.oturumSayisi++
		}
		sonOturumAnkorlari[clientIP][anahtar] = an
	}
	toplamGorulme := map[string]int{} // domain -> HER baglamda toplam gorulme

	// client_ip bazli pencereleme: ayni cihazin kendi zaman cizelgesi
	// ICINDE ilerliyoruz, farkli cihazlar ASLA karismiyor (bkz. spec 4.3
	// adim 2 -- bu, korelasyonun anlamli olmasi icin ZORUNLU).
	baslar := 0
	for i := 1; i <= len(olaylar); i++ {
		if i < len(olaylar) && olaylar[i].clientIP == olaylar[baslar].clientIP {
			continue
		}
		grup := olaylar[baslar:i]
		clientIP := grup[0].clientIP
		for _, o := range grup {
			toplamGorulme[o.qname]++
		}
		for j, anchor := range grup {
			servisID, biliniyor := bilinenServis[anchor.qname]
			if !biliniyor {
				continue
			}
			for k := j - 1; k >= 0 && anchor.ts.Sub(grup[k].ts) <= kesifPencere; k-- {
				aday := grup[k]
				if _, biliniyorMu := bilinenServis[aday.qname]; biliniyorMu {
					continue
				}
				adayEkle(clientIP, aday.qname, servisID, kategoriBySID[servisID], anchor.ts)
			}
			for k := j + 1; k < len(grup) && grup[k].ts.Sub(anchor.ts) <= kesifPencere; k++ {
				aday := grup[k]
				if _, biliniyorMu := bilinenServis[aday.qname]; biliniyorMu {
					continue
				}
				adayEkle(clientIP, aday.qname, servisID, kategoriBySID[servisID], anchor.ts)
			}
		}
		baslar = i
	}

	simdiStr := simdi.UTC().Format(tsLayout)
	for domain, servisMap := range istatistikler {
		for servisID, ist := range servisMap {
			if ist.oturumSayisi < kesifMinOturum {
				continue
			}
			ist.toplamGorulme = toplamGorulme[domain]
			if ist.toplamGorulme == 0 {
				continue
			}
			ozgulOran := float64(ist.sVarkenGorulme) / float64(ist.toplamGorulme)
			// NOT (Task 4 kendi-inceleme duzeltmesi): brief'in orijinal
			// kosulu "< kesifOzgulOraniEsigi" idi (SIKI kucuktur). Spec
			// (4.3 adim 5) acikca "S ile birlikte OLDUGU KADAR (ya da
			// daha sik) S'siz de goruluyorsa ele" diyor -- yani S'siz
			// sayi >= S'li sayiya esit veya fazlaysa da elenmeli. Esigi
			// TAM ustunde (S'li == S'siz, oran == 0.5) tutan bir domain
			// suzgecten "<" ile GECERDI (0.5 < 0.5 yanlis), oysa bu TAM
			// OLARAK spec'in tarif ettigi arka plan gurultusu durumu --
			// TestKesifZamanselKorelasyonArkaPlanGurultusunuEler bunu
			// kanitliyor (facebook VE netflix oturumlarinda ESIT
			// sikilikta gorulen telemetri.example.com, oran tam 0.5).
			// Bu yuzden "<=" kullaniliyor: aday KESINLIKLE S'siz
			// gorulmeden DAHA SIK gorulmeli (oran > 0.5).
			if ozgulOran <= kesifOzgulOraniEsigi {
				continue // genel arka plan gurultusu (bkz. spec 4.3 adim 5)
			}
			eklendiMi, err := s.kesifAdayUpsert(domain, servisID, ist.kategori, "zamansal_korelasyon", ist.sVarkenGorulme, simdiStr)
			if err != nil {
				return yeniAday, havuzTasti, err
			}
			if eklendiMi {
				yeniAday++
			}
		}
	}

	if err := s.kesifPaylasimliCDNGuncelle(); err != nil {
		return yeniAday, havuzTasti, fmt.Errorf("paylasimli cdn guncellemesi: %w", err)
	}

	if err := s.kesifCheckpointYaz("son_tarama_b", simdi); err != nil {
		return yeniAday, havuzTasti, fmt.Errorf("checkpoint yazilamadi: %w", err)
	}
	return yeniAday, havuzTasti, nil
}

// zamanDamgasiCoz, OpenObserve'nin "_timestamp" alanini (mikrosaniye
// epoch, float64 olarak JSON'dan geliyor) time.Time'a cevirir.
func zamanDamgasiCoz(v any) time.Time {
	mikro := int64(sayi(v))
	return time.UnixMicro(mikro).UTC()
}

// kesifPaylasimliCDNKokleri, bilinen cok-kiracili (multi-tenant) CDN
// saglayicilarinin kok alanlari -- kucuk, elle tutulan bir liste (bkz.
// spec 4.5). Buyumesi beklenmiyor, ayri bir katalog indirme mekanizmasi
// GEREKMIYOR.
var kesifPaylasimliCDNKokleri = []string{
	"cloudfront.net", "fastly.net", "edgesuite.net", "akamaized.net", "cloudflare.net",
}

func kesifPaylasimliCDNMi(domain string) bool {
	for _, kok := range kesifPaylasimliCDNKokleri {
		if domain == kok || strings.HasSuffix(domain, "."+kok) {
			return true
		}
	}
	return false
}

// kesifPaylasimliCDNGuncelle, TUM bekleyen onerileri tarayip paylasimli
// CDN kok listesiyle eslesenleri isaretler. Gecis A/B'nin her ikisi de
// bunu son adim olarak cagirir -- ayri bir OpenObserve sorgusu
// GEREKTIRMIYOR, sadece kesif_onerileri uzerinde yerel bir guncelleme.
func (s *Store) kesifPaylasimliCDNGuncelle() error {
	oneriler, err := s.KesifOnerileri()
	if err != nil {
		return err
	}
	for _, o := range oneriler {
		if !kesifPaylasimliCDNMi(o.Domain) {
			continue
		}
		if _, err := s.db.Exec(`UPDATE kesif_onerileri SET paylasimli_cdn = 1 WHERE id = ?`, o.ID); err != nil {
			return fmt.Errorf("paylasimli cdn isaretlenemedi: %w", err)
		}
	}
	return nil
}

// KesifEskiOnerileriTemizle, esikGun'den uzun suredir son_gorulme'si
// guncellenmemis "bekliyor" durumundaki onerileri siler -- incelenmemis,
// artik tekrarlanmayan adaylarin tabloyu sissirmesini onler (bkz. spec
// 4.6 "Temizlik").
func (s *Store) KesifEskiOnerileriTemizle(esikGun int) (silinen int, err error) {
	if s == nil || s.db == nil {
		return 0, ErrVeritabaniYok
	}
	sinir := time.Now().Add(-time.Duration(esikGun) * 24 * time.Hour).UTC().Format(tsLayout)
	res, err := s.db.Exec(`DELETE FROM kesif_onerileri WHERE durum = 'bekliyor' AND son_gorulme < ?`, sinir)
	if err != nil {
		return 0, fmt.Errorf("eski oneriler silinemedi: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

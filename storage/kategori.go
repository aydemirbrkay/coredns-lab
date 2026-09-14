package storage

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
)

// --------------------------------------------------------------------
// kategori.go
// --------------------------------------------------------------------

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
//
// Bunun ayrik bir istisnasi var: kullanici bir kategoriyi TAMAMEN (KAYNAK
// GOZETMEKSIZIN) kaldirmak isteyebilir -- bkz. KategoriKaliciSil ve
// kategori_kalici_silinmis tablosu (schema.sql).

// Kaynak degerleri ve oncelikleri.
//
// KaynakKatalog (eski, tek "katalog" degeri) ARTIK YENI SATIR YAZMAK ICIN
// KULLANILMIYOR -- AdGuard/v2fly/HaGeZi/meta-rules-dat artik kendi
// kaynak-bazli degerlerini yaziyor (bkz. asagidaki kaynakKisitiniGenislet
// yorumu, "goc stratejisi"). KaynakKatalog SADECE eski (goc-oncesi)
// satirlarin CHECK kisitinda GECERLI kalmasi icin tanimli duruyor --
// silinirse eski satirlar okunabilir kalir ama o kaynaktan YENIDEN
// yazilamaz (kaynakOncelikleri'nde karsiligi yok).
const (
	KaynakGomulu              = "gomulu"
	KaynakKatalog             = "katalog" // eski/gecis donemi degeri, YENI YAZIMDA KULLANILMAZ
	KaynakKatalogAdGuard      = "katalog_adguard"
	KaynakKatalogV2fly        = "katalog_v2fly"
	KaynakKatalogHaGeZi       = "katalog_hagezi"
	KaynakKatalogMetaRules    = "katalog_metarules"
	KaynakKatalogTurkAdfilter = "katalog_turkadfilter"
	KaynakElle                = "elle"
)

// kaynakOncelikleri, hangi kaynagin hangisini ezebilecegini belirler.
//
// katalog_adguard v2fly'in UZERINDE: v2fly zaten ENRICHMENT amacli
// (V2flyZenginlestir, var olan siniflandirmaya alt alan adi ekliyor),
// AdGuard'in servis eslestirmeleri daha spesifik/curated. katalog_hagezi
// ikisinin altinda (dar/odakli listeler); katalog_turkadfilter AYNI
// katmanda (hagezi ile ESIT, 2) -- ikisi de dar/odakli, tek bir kaynagin
// otoritesi digerinden yuksek sayilacak bir gerekce yok (TR'ye ozgu
// reklam/izleyici listesi HaGeZi'nin kapsaminin DISINDA, cakisma riski
// dusuk; nadiren cakisirlarsa nightly'de son yazan kazanir, ikisi de
// curated oldugu icin bu zararsiz). katalog_metarules en altta
// (deneysel, elle-tetikli). KaynakKatalog (eski deger) bu haritada
// BILEREK YOK -- yeniden yazilmiyor, yalniz eski satirlar CHECK
// kisitinda gecerli kaliyor (bkz. yukaridaki sabit yorumu).
var kaynakOncelikleri = map[string]int{
	KaynakGomulu:              0,
	KaynakKatalogMetaRules:    1,
	KaynakKatalogHaGeZi:       2,
	KaynakKatalogTurkAdfilter: 2,
	KaynakKatalogV2fly:        3,
	KaynakKatalogAdGuard:      4,
	KaynakElle:                5,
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

	// "elle" bu kontrolden MUAF: kalici silme yalnizca OTOMATIK yeniden
	// doldurmayi (tohumlama, katalog indirme) engeller -- kullanici
	// isterse ayni kategori adina kendi eliyle yeniden siniflandirma
	// ekleyebilmeli (bkz. KategoriKaliciSil yorumu).
	var kaliciSilinmis map[string]bool
	if kaynak != KaynakElle {
		var err error
		kaliciSilinmis, err = s.kategoriKaliciSilinmisSeti()
		if err != nil {
			return fmt.Errorf("kalici silinmis kategoriler okunamadi: %w", err)
		}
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
		if kaliciSilinmis[g.Kategori] {
			// Kullanici bu kategoriyi kalici silmis -- otomatik kaynaktan
			// sessizce ATLA (bkz. KategoriKaliciSil).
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
// disindaki cagiranlar -- tohumlama, dnsfilter -- icin geriye uyumluluk).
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

// kategoriKaliciSilinmisSeti, kategori_kalici_silinmis tablosundaki tum
// kategori adlarini bir kume olarak doner -- kucuk bir tablo, KategoriYaz/
// ServisYaz her cagrida tek sorguyla tamamini yukleyip bellekte kontrol
// eder.
func (s *Store) kategoriKaliciSilinmisSeti() (map[string]bool, error) {
	satirlar, err := s.db.Query(`SELECT kategori FROM kategori_kalici_silinmis`)
	if err != nil {
		return nil, fmt.Errorf("kalici silinmis kategoriler okunamadi: %w", err)
	}
	defer satirlar.Close()

	set := map[string]bool{}
	for satirlar.Next() {
		var k string
		if err := satirlar.Scan(&k); err != nil {
			return nil, fmt.Errorf("kalici silinmis kategori cozulemedi: %w", err)
		}
		set[k] = true
	}
	return set, satirlar.Err()
}

// KategoriKaliciSil, bir kategoriyi KAYNAK GOZETMEKSIZIN (gomulu/katalog/
// elle farketmez) topluca ve KALICI olarak siler -- panelde "kategoriyi
// sil" butonu bunu ifade ediyor (bkz. controlpanel/kategori.go). Kullanici
// gomulu/katalog kaynakli bir kategoriyi hic istemiyorsa (ihtiyaci yoksa)
// bu yol onu tamamen kaldirir.
//
// NEDEN "KALICI" AYRICA ISARETLENIYOR: KategorileriTohumla HER ACILISTA
// gomulu listeyi yeniden yazar, katalog indirme de kendi listesini tekrar
// yazabilir -- yalnizca kategori_domain/servisler satirlarini silmek
// YETMEZ, bir sonraki tohumlama/indirmede kategori SESSIZCE GERI GELIR.
// Bu yuzden kategori adi ayrica kategori_kalici_silinmis tablosuna
// ISARETLENIR; KategoriYaz ve ServisYaz bu tabloyu kontrol edip ISARETLI
// bir kategoriye ELLE DISI (gomulu/katalog) hicbir satir YAZMAZ. "elle"
// YINE DE ISTISNA (bkz. KategoriYaz): kullanici ISTERSE ayni kategori
// adina kendi eliyle yeniden bir siniflandirma ekleyebilir -- kalici silme
// yalnizca OTOMATIK yeniden doldurmayi engeller, kullanicinin KENDI
// sonraki kararini degil.
//
// KategoriSil'in aksine (tek alan adi, kaynak gozetilmez) burada TUM
// kategori (alan adlari VE ona bagli servis/platform tanimlari) birden
// kaldirilir.
func (s *Store) KategoriKaliciSil(kategori string) (silinenDomain int, err error) {
	if s == nil || s.db == nil {
		return 0, ErrVeritabaniYok
	}
	kategori = strings.TrimSpace(kategori)
	if kategori == "" {
		return 0, errors.New("kategori bos olamaz")
	}

	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("kategori silinemedi: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // Commit basariliysa etkisiz

	if _, err := tx.Exec(
		`INSERT INTO kategori_kalici_silinmis (kategori, silindi) VALUES (?, ?)
		 ON CONFLICT(kategori) DO NOTHING`,
		kategori, time.Now()); err != nil {
		return 0, fmt.Errorf("kategori kalici isaretlenemedi: %w", err)
	}

	sonuc, err := tx.Exec(`DELETE FROM kategori_domain WHERE kategori = ?`, kategori)
	if err != nil {
		return 0, fmt.Errorf("kategori silinemedi: %w", err)
	}
	n, err := sonuc.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("kategori silinemedi: %w", err)
	}

	if _, err := tx.Exec(`DELETE FROM servisler WHERE kategori = ?`, kategori); err != nil {
		return 0, fmt.Errorf("kategoriye bagli servisler silinemedi: %w", err)
	}

	if _, err := tx.Exec(`DELETE FROM kategoriler WHERE anahtar = ?`, kategori); err != nil {
		return 0, fmt.Errorf("kategori adi silinemedi: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("kategori silme islemi tamamlanamadi: %w", err)
	}
	kategoriSurumu.Add(1)
	return int(n), nil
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

	// KategoriYaz'daki ayni "elle" istisnasi (bkz. o fonksiyonun yorumu) --
	// bugun ServisYaz hicbir cagirandan KaynakElle almiyor ama sozlesme
	// tutarli kalsin diye kontrol ayni sekilde yazildi.
	var kaliciSilinmis map[string]bool
	if kaynak != KaynakElle {
		var err error
		kaliciSilinmis, err = s.kategoriKaliciSilinmisSeti()
		if err != nil {
			return fmt.Errorf("kalici silinmis kategoriler okunamadi: %w", err)
		}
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
		if kaliciSilinmis[sv.Kategori] {
			// Kullanici bu kategoriyi kalici silmis -- otomatik kaynaktan
			// servis tanimi da sessizce ATLA (bkz. KategoriKaliciSil).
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

// --------------------------------------------------------------------
// kategorioneri.go
// --------------------------------------------------------------------

// Domain'den kategori onerisi: "DNS sorgu kurallari" ekraninda kullanici
// bir domain yazarken (ya da zaten kural olarak eklenmis bir domain icin),
// o domain hangi kategoriye ait olabilir sorusuna SENKRON, tek-domain'lik
// bir cevap uretir.
//
// PSL kimlik etiketi + Aho-Corasick marka otomati yapi taslarini kullanir,
// TEK bir domain icin dogrudan CAGRILABILIR.

// kategoriOneriPsl, dosya duzeyinde TEK PSL ornegi -- ayni gerekce
// onizleme.go ile: statik/gomulu veri, her cagrida yeniden ayristirmaya
// gerek yok.
var kategoriOneriPsl = domainmatch.YeniPSL()

// kategoriAnahtarKelimeleri, bilinen bir MARKA'ya (Servisler tablosu)
// karsilik GELMEYEN domainler icin ikinci katman, DUSUK GUVENLI oneri
// kaynagi. Anahtar kelimeler PSL kimlik etiketinde (ya da "benzeri" tarzi
// ciplak markada) ALT DIZE olarak aranir -- bu yuzden yanlis pozitif
// riski marka eslesmesinden YUKSEK (orn. "workshop.com" -> "shop" -> yanlislikla
// E-ticaret). SADECE marka eslesmesi BULUNAMAZSA denenir; cagiran taraf
// (controlpanel) bu katmani "dusuk guven" olarak ISARETLEMELI. Liste
// bilerek KUCUK ve genisletilebilir tutuldu -- yanlis pozitif
// gozlemlendikce ayiklamak/eklemek buradan yapilir, kod degisikligi
// gerektirmez.
var kategoriAnahtarKelimeleri = map[string][]string{
	"e_ticaret":   {"shop", "store", "market", "alisveris", "satis", "bazaar"},
	"video_yayin": {"tube", "video", "stream", "watch", "movie", "film", "dizi"},
	"oyun":        {"game", "oyun", "gaming"},
	"finans":      {"bank", "pay", "finans", "wallet", "kredi"},
	"haber":       {"news", "haber", "gazete"},
	"egitim":      {"okul", "school", "edu", "akademi", "kurs"},
	"seyahat":     {"tur", "tatil", "otel", "hotel", "travel", "booking", "ucak", "bilet"},
	"uretkenlik":  {"cloud", "office", "docs", "work", "team", "drive"},
}

// KategoriOnerGuvenMarka / KategoriOnerGuvenAnahtarKelime, KategoriOner'in
// donebilecegi guven duzeyleri -- panel bunlara gore farkli sunuyor
// (bkz. controlpanel/kategori.go).
const (
	KategoriOnerGuvenMarka         = "marka"
	KategoriOnerGuvenAnahtarKelime = "anahtar_kelime"
)

// KategoriOner, bir domain icin kategori/servis onerisi uretir. Iki
// katmanli: once bilinen bir SERVIS markasiyla (Servisler tablosu, yuksek
// guven) eslesmeye calisir, bulamazsa jenerik kategori kelimeleriyle
// (dusuk guven) dener. Ikisi de bulamazsa ok=false -- kullanici elle
// girecek demektir; bu bir HATA degil, katalogda karsiligi olmayan
// (orn. yerel/nis bir site) her domain icin beklenen sonuc.
func (s *Store) KategoriOner(domain string) (kategori, servisID, guven string, ok bool) {
	if s == nil || s.db == nil {
		return "", "", "", false
	}
	arananMetin := kategoriOneriArananMetin(domain)
	if arananMetin == "" {
		return "", "", "", false
	}

	if servisler, err := s.Servisler(); err == nil {
		kategoriBySID := make(map[string]string, len(servisler))
		otomat := domainmatch.YeniOtomat[string]()
		for _, sv := range servisler {
			kategoriBySID[sv.ID] = sv.Kategori
			if len(sv.ID) < domainmatch.AsgariMarkaTokenUzunlugu {
				continue
			}
			otomat.Ekle(sv.ID, sv.ID)
		}
		otomat.Kur()
		if sid, bulundu := otomat.Bul(arananMetin); bulundu {
			return kategoriBySID[sid], sid, KategoriOnerGuvenMarka, true
		}
	}

	anahtarKelimeOtomati := domainmatch.YeniOtomat[string]()
	for kategori, kelimeler := range kategoriAnahtarKelimeleri {
		for _, kelime := range kelimeler {
			anahtarKelimeOtomati.Ekle(kelime, kategori)
		}
	}
	anahtarKelimeOtomati.Kur()
	if kat, bulundu := anahtarKelimeOtomati.Bul(arananMetin); bulundu {
		return kat, "", KategoriOnerGuvenAnahtarKelime, true
	}

	return "", "", "", false
}

// kategoriOneriArananMetin, oneri icin aranacak metni hazirlar. Nokta
// iceren gercek bir alan adiysa PSL kimlik etiketi cikarilir (dnsfilter'in
// "benzeri" eslemesiyle AYNI mantik: "cdn.instagram.com" -> "instagram");
// ciplak bir marka kelimesiyse ("benzeri" eslemede kullanicinin uzantisiz
// yazdigi sey, orn. "instagram") oldugu gibi kucuk harfe cevrilip
// kullanilir -- KimlikEtiketi noktasiz bir girdide anlamli bir sonuc
// uretmez (public suffix sinirina gore calisir).
func kategoriOneriArananMetin(domain string) string {
	ad := strings.ToLower(strings.TrimSpace(domain))
	ad = strings.TrimSuffix(ad, ".")
	if ad == "" {
		return ""
	}
	if !strings.Contains(ad, ".") {
		return ad
	}
	return kategoriOneriPsl.KimlikEtiketi(ad)
}

// --------------------------------------------------------------------
// tohum.go
// --------------------------------------------------------------------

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
	if err := s.kategoriAdlariniTohumla(); err != nil {
		return 0, fmt.Errorf("gomulu kategori adlari tohumlanamadi: %w", err)
	}
	return len(girdiler), nil
}

// gomuluKategoriAdlari, gomulu (built-in) kategorilerin OKUNABILIR
// Turkce adlari -- eskiden controlpanel/web/app.js'teki KATEGORI_ADLARI
// sabitinde YALNIZCA istemci tarafinda duruyordu (bkz. kategoriler
// tablosu yorumu, schema.sql). Kategoriler() bu haritayi tohumlanmis
// veriyle birlikte dondurur; kullanicinin SONRADAN olusturdugu
// kategoriler KategoriAdiYaz ile ayni tabloya eklenir.
var gomuluKategoriAdlari = map[string]string{
	"sosyal_medya":    "Sosyal medya",
	"video_yayin":     "Video / yayın",
	"oyun":            "Oyun",
	"e_ticaret":       "E-ticaret",
	"egitim":          "Eğitim",
	"haber":           "Haber",
	"finans":          "Finans",
	"seyahat":         "Seyahat / Konaklama",
	"uretkenlik":      "Üretkenlik / Bulut",
	"sifreli_dns":     "Şifreli DNS",
	"ai_araclari":     "Yapay zeka araçları",
	"kumar_bahis":     "Kumar / Bahis",
	"cihaz_telemetri": "Cihaz telemetrisi",
	"kamu_hizmetleri": "Kamu hizmetleri",
	"reklam_takip":    "Reklam / İzleyici",
}

// kategoriAdlariniTohumla, gomulu kategori adlarini kategoriler tablosuna
// yazar. INSERT OR IGNORE ile: satir zaten varsa (kullanici SONRADAN
// KategoriAdiYaz ile kendi adini vermisse) dokunulmaz.
//
// KALICI SILINMIS kategoriler ATLANIR (bkz. KategoriKaliciSil): aksi
// halde kullanici bir kategoriyi kalici silip KategoriAdiSil onun adini
// kaldirsa bile, bir sonraki acilista bu fonksiyon adini SESSIZCE geri
// yazardi -- veri (domain/servis) gitmis olsa da ad panelde "hayalet"
// gibi kalirdi.
func (s *Store) kategoriAdlariniTohumla() error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}
	kaliciSilinmis, err := s.kategoriKaliciSilinmisSeti()
	if err != nil {
		return fmt.Errorf("kalici silinmis kategoriler okunamadi: %w", err)
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("kategori adi tohumlama baslatilamadi: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // Commit basariliysa etkisiz

	ifade, err := tx.Prepare(`INSERT OR IGNORE INTO kategoriler (anahtar, ad) VALUES (?, ?)`)
	if err != nil {
		return fmt.Errorf("kategori adi ifadesi hazirlanamadi: %w", err)
	}
	defer ifade.Close()

	for anahtar, ad := range gomuluKategoriAdlari {
		if kaliciSilinmis[anahtar] {
			continue
		}
		if _, err := ifade.Exec(anahtar, ad); err != nil {
			return fmt.Errorf("kategori adi tohumlanamadi (%s): %w", anahtar, err)
		}
	}
	return tx.Commit()
}

// KategoriAdiYaz, bir kategori anahtarina okunabilir bir ad atar (var
// olan adin UZERINE yazar) -- panelde yeni kategori olusturma akisi
// bunu cagirir.
func (s *Store) KategoriAdiYaz(anahtar, ad string) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}
	anahtar = strings.TrimSpace(anahtar)
	ad = strings.TrimSpace(ad)
	if anahtar == "" {
		return errors.New("kategori anahtari bos olamaz")
	}
	if ad == "" {
		ad = anahtar // bos ad verilirse ham anahtar goruntulenir, hata degil
	}
	_, err := s.db.Exec(`
		INSERT INTO kategoriler (anahtar, ad) VALUES (?, ?)
		ON CONFLICT(anahtar) DO UPDATE SET ad = excluded.ad`, anahtar, ad)
	if err != nil {
		return fmt.Errorf("kategori adi yazilamadi: %w", err)
	}
	return nil
}

// KategoriAdiSil, bir kategorinin adini kategoriler tablosundan
// kaldirir -- KategoriKaliciSil (tum kategori silinirken) bunu da cagirir
// ki ad sozlugu artik var olmayan bir kategori icin kalinti birakmasin.
func (s *Store) KategoriAdiSil(anahtar string) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}
	if _, err := s.db.Exec(`DELETE FROM kategoriler WHERE anahtar = ?`, anahtar); err != nil {
		return fmt.Errorf("kategori adi silinemedi: %w", err)
	}
	return nil
}

// Kategoriler, TUM bilinen kategori anahtar->ad eslemesini doner (gomulu
// + kullanicinin olusturduklari). Panel bunu acilista bir kez cekip
// onbellege alir (bkz. controlpanel/web/app.js katAd).
func (s *Store) Kategoriler() (map[string]string, error) {
	if s == nil || s.db == nil {
		return nil, ErrVeritabaniYok
	}
	rows, err := s.db.Query(`SELECT anahtar, ad FROM kategoriler`)
	if err != nil {
		return nil, fmt.Errorf("kategori adlari okunamadi: %w", err)
	}
	defer rows.Close()

	out := map[string]string{}
	for rows.Next() {
		var anahtar, ad string
		if err := rows.Scan(&anahtar, &ad); err != nil {
			return nil, fmt.Errorf("kategori adi cozulemedi: %w", err)
		}
		out[anahtar] = ad
	}
	return out, rows.Err()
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

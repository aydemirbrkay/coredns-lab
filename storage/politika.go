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
	"net"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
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

// gecerliEslemeler: "tam" yalnizca hedefle BIREBIR ayni sorguyu eslestirir,
// "alt_alan_adlari" (varsayilan) alt alan adlarini da kapsar, "benzeri"
// ise hedefi bir ALAN ADI degil bir MARKA KELIMESI olarak ele alir (bkz.
// markaTokenNormallestir) -- adinda o kelime GECEN her sorguyu (hangi
// uzantida olursa olsun) ve o markanin bilinen servis alan adlarini
// kapsar. Yalnizca hedef_tipi="domain" icin anlamli -- kategori/servis
// kimlikleri hiyerarsik degil, orada zaten tam eslesme uygulanir.
var gecerliEslemeler = map[string]bool{
	"tam": true, "alt_alan_adlari": true, "benzeri": true,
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

	// Esleme, yalnizca hedef_tipi="domain" icin: "tam" (yalniz bu isim) ya
	// da "alt_alan_adlari" (varsayilan -- alt alan adlari da kapsanir).
	// Bir kullanici "twitch.tv"yi engelleyip www./m.gibi alt alan adlari
	// uzerinden kacisi kapatmak isterse "alt_alan_adlari" secer; yalnizca
	// tam o ismi hedeflemek isterse "tam" secer.
	Esleme string `json:"esleme"`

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
		       oncelik, olusturuldu, olusturan, esleme
		FROM politika_kurallari
		ORDER BY oncelik ASC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("kurallar okunamadi: %w", err)
	}
	defer satirlar.Close()

	var out []Kural
	for satirlar.Next() {
		var k Kural
		if err := satirlar.Scan(&k.ID, &k.HedefTipi, &k.Hedef, &k.Aksiyon,
			&k.KapsamTipi, &k.Kapsam, &k.Oncelik, &k.Olusturuldu, &k.Olusturan, &k.Esleme); err != nil {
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
			(hedef_tipi, hedef, aksiyon, kapsam_tipi, kapsam, oncelik, olusturuldu, olusturan, esleme)
		VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT(hedef_tipi, hedef, kapsam_tipi, kapsam) DO UPDATE SET
			aksiyon     = excluded.aksiyon,
			oncelik     = excluded.oncelik,
			olusturuldu = excluded.olusturuldu,
			olusturan   = excluded.olusturan,
			esleme      = excluded.esleme`,
		k.HedefTipi, k.Hedef, k.Aksiyon, k.KapsamTipi, k.Kapsam,
		k.Oncelik, k.Olusturuldu, k.Olusturan, k.Esleme)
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
	if k.Esleme == "" {
		k.Esleme = "alt_alan_adlari"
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
	if !gecerliEslemeler[k.Esleme] {
		return k, fmt.Errorf("gecersiz esleme: %q (tam, alt_alan_adlari ya da benzeri)", k.Esleme)
	}
	if k.HedefTipi != "domain" {
		// Kategori/servis kimlikleri hiyerarsik degil -- esleme secimi
		// yalniz domain icin anlamli, digerlerinde sessizce varsayilana
		// sabitleniyor ki panelde kafa karistiran bir secenek gorunmesin.
		k.Esleme = "alt_alan_adlari"
	}

	// "benzeri" modu AYRI bir yoldan gecer: hedef bir ALAN ADI degil bir
	// MARKA KELIMESI ("instagram"). URL ayiklama/IDN/etiket-uzunlugu/
	// public-suffix denetimlerinin hicbiri bir kelime icin anlamli degil
	// -- tek etiketli bir kelime hedefiNormallestir'den gecseydi
	// genelSonekMi tarafindan "ust duzey uzanti" sanilip YANLISLIKLA
	// reddedilirdi (bkz. TestKuralEkleTekEtiketliHedefiReddeder).
	var hedef string
	var err error
	if k.HedefTipi == "domain" && k.Esleme == "benzeri" {
		hedef, err = markaTokenNormallestir(k.Hedef)
	} else {
		hedef, err = hedefiNormallestir(k.Hedef, k.HedefTipi)
	}
	if err != nil {
		return k, err
	}
	k.Hedef = hedef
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

	// Public suffix koruması SADECE burada, politika kurallarında: bir
	// BLOCK/DENY kuralı doğrudan bir aksiyona bağlı ve hedefin tamamı bir
	// üst düzey uzantıysa (com, net, com.tr...) o uzantıyı taşıyan HER
	// alan adını anında kapatır. Sınıflandırma (KategoriYaz) BİLEREK bu
	// denetimden geçmiyor -- "edu.tr -> eğitim" gibi toplu etiketleme
	// meşru bir kullanım (bkz. kategoriler.json "edu_tr" servisi);
	// gerçek engelleme ancak kullanıcı ayrıca kategori kuralı eklerse
	// oluşur, sınıflandırma tek başına davranışı değiştirmez. "benzeri"
	// modu da BURAYA GİRMEZ -- hedef zaten bir alan adı değil, marka
	// kelimesi ("instagram"), public suffix kavramı ona uygulanamaz.
	if k.HedefTipi == "domain" && k.Esleme != "benzeri" && genelSonekMi(k.Hedef) {
		return k, fmt.Errorf(
			"%q bir alan adi degil, bir internet ust duzey uzantisi -- boyle bir kural TUM .%s alanini kapatirdi",
			k.Hedef, k.Hedef)
	}
	return k, nil
}

// gorunmezKarakterler, panele yapistirilan metinlerde gorunusce bosluk
// olmayan ama DNS eslesmesini sessizce bozan Unicode karakterler. Ikisi
// de "instagram.com" ile gorunuste ayni ama ASLA eslesmeyen bir hedef
// uretirdi -- kullanicinin fark edemeyecegi bir hata sinifi.
var gorunmezKarakterler = map[rune]bool{
	'\u200b': true, // sifir genislikli bosluk (ZWSP)
	'\u200c': true, // sifir genislikli birlestirmeyen (ZWNJ)
	'\u200d': true, // sifir genislikli birlestiren (ZWJ)
	'\ufeff': true, // BOM / sifir genislikli kirilmaz bosluk
	'\u00a0': true, // kirilmaz bosluk (NBSP)
}

// hostCikar, girdiyi bir URL gibi ele alip yalnizca ana bilgisayar adini
// doner. Kullanici panele adres cubugundan kopyaladigi bir bagi
// yapistirabilir ("https://kullanici:sifre@www.ornek.com:443/giris?x=1#f");
// net/url standart kutuphanesi sema, kullanici bilgisi, port ve
// yol/sorgu/parcayi TEK cagriyla ayikliyor.
//
// Girdi zaten sema icermiyorsa ("ornek.com") gecici olarak "http://"
// on ekiyle ayristiriliyor -- aksi halde net/url bunu bir sema'siz
// goreli yol sanip Host alanini BOS birakirdi.
func hostCikar(ham string) string {
	aday := ham
	if !strings.Contains(aday, "://") {
		aday = "http://" + aday
	}
	u, err := url.Parse(aday)
	if err != nil || u.Host == "" {
		return ham // ayristirilamadi, oldugu gibi devam (asagidaki denetimler yakalar)
	}
	return u.Hostname()
}

// etiketleriGecerliMi, her etiketin RFC 1035 uzunluk sinirlari (1-63
// bayt) icinde oldugunu dogrular. Bu tek kontrol AYNI ANDA uc seyi
// yakalar: bos etiket ("a..b.com"), bastaki/sondaki nokta (".ornek.com")
// ve asiri uzun etiket -- ucu de ayni sebepten gecersiz: boyle bir
// etiket hicbir gercek DNS sorgusunda olusamaz.
func etiketleriGecerliMi(h string) bool {
	for _, etiket := range strings.Split(h, ".") {
		if len(etiket) < 1 || len(etiket) > 63 {
			return false
		}
	}
	return true
}

// markaTokenGecerliMi, bir marka kelimesinin karakter kumesini ve
// uzunlugunu dogrular. DNS etiketiyle AYNI kume (a-z 0-9 -): "benzeri"
// modunda bu kelime sonunda bir Aho-Corasick otomatinda arandigi icin
// (bkz. Grup 3.4) gercek bir DNS etiketinde olusamayacak karakterlerin
// (bosluk, alt cizgi, "@"...) burada bulunmasi hicbir sorguyla
// eslesmeyecegi anlamina gelir -- erken reddetmek daha net.
//
// ASGARI UZUNLUK BILEREK YOK: "x", "vk", "ok" gibi kisa ama GERCEK
// markalar var. Kisa/genis kapsamli bir token'in riskini backend'de
// sert bir sinirla degil, panelin kaydetmeden once gosterdigi "bu kural
// neleri kapatacak" onizlemesiyle (bkz. Grup 3.9) kullaniciya birakiyoruz.
func markaTokenGecerliMi(h string) bool {
	if len(h) < 1 || len(h) > 63 {
		return false
	}
	for _, r := range h {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// markaTokenNormallestir, "benzeri" modunun hedefini kanonik hale
// getirir. hedefiNormallestir'den KASITLI OLARAK AYRI: o fonksiyon bir
// ALAN ADI varsayar (URL ayiklama, IDN, public suffix...), oysa burada
// hedef noktasiz tek bir KELIME olmali -- ikisini karistirmak "instagram"
// gibi gecerli bir markayi "ust duzey uzanti" saniyip reddederdi.
func markaTokenNormallestir(ham string) (string, error) {
	h := strings.TrimSpace(ham)
	h = strings.Map(func(r rune) rune {
		if gorunmezKarakterler[r] {
			return -1
		}
		return r
	}, h)
	h = strings.ToLower(h)
	if h == "" {
		return "", nil // ust katman "hedef bos olamaz" hatasini verecek
	}
	if strings.Contains(h, ".") {
		return "", fmt.Errorf(
			"%q bir marka kelimesi degil (nokta iceriyor) -- 'benzeri' modu yalnizca tek kelime bekler; "+
				"bir alan adi engellemek istiyorsaniz 'tumu' ya da 'esittir' modunu kullanin", ham)
	}
	if !markaTokenGecerliMi(h) {
		return "", fmt.Errorf("gecersiz marka kelimesi %q: yalnizca harf, rakam ve tire icerebilir", ham)
	}
	return h, nil
}

// genelSonekMi, hedefin TAMAMININ bir public suffix (internet ust duzey
// uzantisi ya da "com.tr", "co.uk" gibi kayitlanamaz bir alt uzanti)
// olup olmadigini soyler. Boyle bir hedef domainmatch trie'sinde TEK
// BASINA bir dugum olusturur ve o uzantiyi tasiyan HER alan adini
// kapatir -- "com" kurali windowsupdate.com dahil tum .com'u keser.
//
// "twitch.qgl" gibi COK etiketli ama bilinmeyen bir uzanti buradan
// GECER: suffix "qgl" (fallback: bilinmeyen TLD'de son etiket), hedefin
// TAMAMI degil -- gelecekteki/ozel uzantilar bu yuzden reddedilmiyor.
func genelSonekMi(h string) bool {
	suffix, _ := publicsuffix.PublicSuffix(h)
	return suffix == h
}

// hedefiNormallestir, alan adini kanonik hale getirir. Kategori/servis
// hedefleri alan adi degildir; onlarda yalnizca bosluk ve buyuk harf
// duzeltilir.
//
// Domain hedefinde sirasiyla: gorunmez karakterler silinir, URL
// yapistirilmissa (sema/kullanici-bilgisi/port/yol) ayiklanir, sondaki
// FQDN noktasi atilir, IDN varsa punycode'a cevrilir (bu adim gecersiz
// karakterleri, bastaki/sondaki tireyi ve bozuk punycode'u da REDDEDER),
// son olarak etiket yapisi ve saf IP olup olmadigi denetlenir.
//
// Public suffix korumasi (genelSonekMi) BURADA YOK -- kuraliDogrula'da,
// yalnizca politika kurallari icin uygulaniyor (bkz. o fonksiyondaki
// yorum). Bu fonksiyon KategoriYaz tarafindan da paylasildigi icin
// "edu.tr -> egitim" gibi mesru toplu siniflandirmalari reddetmemeli.
func hedefiNormallestir(hedef, tip string) (string, error) {
	h := strings.TrimSpace(hedef)
	h = strings.Map(func(r rune) rune {
		if gorunmezKarakterler[r] {
			return -1
		}
		return r
	}, h)

	if tip != "domain" {
		return strings.ToLower(h), nil
	}

	h = hostCikar(h)
	h = strings.ToLower(h)
	h = strings.TrimSuffix(h, ".")
	// Yalnizca noktalardan olusan girdi ("...") bos sayilir.
	if strings.Trim(h, ".") == "" {
		return "", nil
	}

	ascii, err := idna.Lookup.ToASCII(h)
	if err != nil {
		return "", fmt.Errorf("gecersiz alan adi %q: %w", hedef, err)
	}
	h = ascii

	if !etiketleriGecerliMi(h) {
		return "", fmt.Errorf("gecersiz alan adi %q: bos ya da asiri uzun etiket", hedef)
	}
	if ip := net.ParseIP(h); ip != nil {
		return "", fmt.Errorf("gecersiz hedef %q: bir IP adresi, alan adi degil", hedef)
	}
	// Public suffix korumasi BURADA DEGIL -- bkz. kuraliDogrula. Bu
	// fonksiyon hem politika kurallari hem siniflandirma tarafindan
	// paylasiliyor ve siniflandirmada "edu.tr -> egitim" gibi tum bir
	// uzantiyi TOPLU etiketlemek mesru (kuraliDogrula'daki yorum).
	return h, nil
}

// depoAlanAdiGecersizMi, veritabaninda ZATEN duran bir "domain" degerinin
// ARTIK gecersiz sayilip sayilmadigini soyler (bkz. KategoriGecersizleriTemizle).
//
// hedefiNormallestir'in TAM sonucuna (hata donup donmedigine) GUVENMEK
// YETMEZ: o fonksiyonun hostCikar adimi YENI kullanici girdisi icin
// BILEREK hosgorulu -- panele yapistirilan bir URL'nin sema/kullanici-
// bilgisi/port/yol-sorgu-parca kismini SESSIZCE ATIP geriye TEK BASINA
// gecerli bir alan adi birakabilir (ornegin "ornek.com##.reklam" bir
// kozmetik AdGuard kurali artigidir ama hostCikar bunu "#" FRAGMENT
// sanip atar, geriye "ornek.com" kalir ve hedefiNormallestir HATA
// VERMEZ). TABLODA ZATEN duran bir deger boyle bir kirpilmaya "ihtiyac
// duyuyorsa", hic gecerli bir alan adi olarak yazilmamis demektir --
// dogru veri boyle kirpilmadan da hostCikar'dan degismeden gecer.
//
// Bu yuzden ayni onisleme (gorunmez karakter silme, kucuk harfe cevirme,
// sondaki nokta) elle tekrarlanip hostCikar'in bir sey DEGISTIRIP
// DEGISTIRMEDIGI ayrica kontrol ediliyor.
func depoAlanAdiGecersizMi(d string) bool {
	if _, err := hedefiNormallestir(d, "domain"); err != nil {
		return true
	}

	h := strings.TrimSpace(d)
	h = strings.Map(func(r rune) rune {
		if gorunmezKarakterler[r] {
			return -1
		}
		return r
	}, h)
	h = strings.ToLower(h)
	h = strings.TrimSuffix(h, ".")

	return hostCikar(h) != h
}

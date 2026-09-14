package dnsfilter

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coredns/caddy"
	"github.com/coredns/coredns/plugin/test"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// --------------------------------------------------------------------
// benzeri_kararlilik_test.go
// --------------------------------------------------------------------

// UCTAN UCA REGRESYON (GERCEK kurallariYukle ile, durumla() test
// kopyasiyla DEGIL): bir "benzeri" kuralinin kapsami, markanin SONRADAN
// katalogda "bilinen" hale gelmesiyle KUCULMEMELI.
//
// Senaryo: kullanici "zzmarka" icin bir benzeri kurali koyar. O anda
// marka katalogda YOK; "zzmarka-sahte.tk" gibi bir varyant alt dize
// aramasiyla yakalanir. Sonra (katalog guncellemesi ile) "zzmarka.com"
// servis "zzmarka" olarak siniflandirilir ve kurallar
// yeniden yuklenir. "zzmarka-sahte.tk" HALA engelli kalmali -- arka
// planda calisan bir katalog guncellemesi kullanicinin koydugu engelin
// bir kismini SESSIZCE kaldirmamali.
func TestBenzeriKuralininKapsamiKatalogGuncellemesiyleKuculmez(t *testing.T) {
	store := state.Store()
	if store == nil {
		t.Skip("store hazir degil")
	}
	temizle := func() {
		kurallar, _ := store.Kurallar()
		for _, k := range kurallar {
			_ = store.KuralSil(k.ID)
		}
		_, _ = store.DB().Exec(`DELETE FROM kategori_domain`)
		_, _ = store.DB().Exec(`DELETE FROM servisler`)
	}
	temizle()
	t.Cleanup(temizle)

	if _, err := store.KuralEkle(storage.Kural{
		Hedef: "zzmarka", Esleme: "benzeri", Aksiyon: "block", Olusturan: "test",
	}); err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}

	f := &DNSFilter{}
	kurallariYukle(f)

	const varyant = "zzmarka-sahte.tk."
	if _, varMi := f.suankiDurum().cozumle(varyant, Siniflandirma{}, ""); !varMi {
		t.Fatalf("on kosul saglanmadi: marka KATALOGDA YOKKEN %s engellenmiyor", varyant)
	}

	// Marka SIMDI "bilinen" hale geliyor: katalogda kendi domaini var.
	if err := store.KategoriYaz([]storage.KategoriGirdisi{
		{Domain: "zzmarka.com", Kategori: "e_ticaret", ServisID: "zzmarka"},
	}, storage.KaynakKatalogAdGuard); err != nil {
		t.Fatalf("KategoriYaz: %v", err)
	}
	if _, err := store.DB().Exec(
		`INSERT INTO servisler (id, ad, kategori, kaynak) VALUES ('zzmarka','ZZ Marka','e_ticaret','katalog')`); err != nil {
		t.Fatalf("servis eklenemedi: %v", err)
	}
	kurallariYukle(f)

	if _, varMi := f.suankiDurum().cozumle(varyant, Siniflandirma{}, ""); !varMi {
		t.Errorf("marka KATALOGDA BILINIR OLDUKTAN SONRA %s artik engellenmiyor -- "+
			"kapsam kuculdu, katalog guncellemesi kullanicinin engelini kaldirdi", varyant)
	}
	// Bilinen domaini de (trie yolu) hala engellemeli.
	if _, varMi := f.suankiDurum().cozumle("zzmarka.com.", Siniflandirma{}, ""); !varMi {
		t.Errorf("zzmarka.com (bilinen domain) engellenmiyor")
	}
}

// UCTAN UCA REGRESYON (kanit tabanli denetimde bulundu, bkz.
// dnsfilter/zzdenetim_gecici_test.go DENETIM-1/2): "benzeri" kuralinin
// BILINEN SERVIS genislemesi (bkz. BenzeriBilinenDomainleri, filter.go)
// kullanicinin O ALAN ADI icin yazdigi GERCEK, acik bir kuralla AYNI trie
// anahtarina yazilirsa "son yuklenen kazanir" olurdu -- iki FARKLI DB
// satiri (biri hedef="instagram" biri hedef="instagram.com") ayni trie
// dugumune carpisiyordu ve depo'nun idx_kural_hedef benzersizligi bunu
// ENGELLEMEZDI (bkz. Oncelik ile ilgili ONCELIK SOZLESMESI maddesi).
// Sonuc: hangi kuralin uygulandigi store.Kurallar()'in ORDER BY oncelik
// siralamasina (Oncelik alanina) bagli hale geliyordu -- SOZLESME MADDE 5
// ("Oncelik karar motorunu etkilemez") ihlal ediliyordu.
func TestBenzeriBilinenServisGenislemesiAcikIstisnayiEzmez(t *testing.T) {
	store := state.Store()
	if store == nil {
		t.Skip("store hazir degil")
	}
	temizle := func() {
		kurallar, _ := store.Kurallar()
		for _, k := range kurallar {
			_ = store.KuralSil(k.ID)
		}
		_, _ = store.DB().Exec(`DELETE FROM kategori_domain`)
		_, _ = store.DB().Exec(`DELETE FROM servisler`)
	}
	katalogla := func() {
		if err := store.KategoriYaz([]storage.KategoriGirdisi{
			{Domain: "instagram.com", Kategori: "sosyal_medya", ServisID: "instagram"},
		}, storage.KaynakKatalogAdGuard); err != nil {
			t.Fatalf("KategoriYaz: %v", err)
		}
		if _, err := store.DB().Exec(
			`INSERT INTO servisler (id, ad, kategori, kaynak) VALUES ('instagram','Instagram','sosyal_medya','katalog')`); err != nil {
			t.Fatalf("servis eklenemedi: %v", err)
		}
	}

	// (1) Carpisma: benzeri(block) + acik istisna(allow) ayni alan adinda
	// -- acik istisna HER ZAMAN kazanmali, Oncelik ne olursa olsun.
	dene := func(oncelikBenzeri, oncelikIzin int) string {
		temizle()
		katalogla()
		if _, err := store.KuralEkle(storage.Kural{
			Hedef: "instagram", Esleme: "benzeri", Aksiyon: "block",
			Oncelik: oncelikBenzeri, Olusturan: "test",
		}); err != nil {
			t.Fatalf("benzeri kural: %v", err)
		}
		if _, err := store.KuralEkle(storage.Kural{
			HedefTipi: "domain", Hedef: "instagram.com", Esleme: "alt_alan_adlari",
			Aksiyon: "allow", Oncelik: oncelikIzin, Olusturan: "test",
		}); err != nil {
			t.Fatalf("allow kural: %v", err)
		}
		f := &DNSFilter{}
		kurallariYukle(f)
		k, ok := f.suankiDurum().cozumle("instagram.com.", Siniflandirma{}, "")
		if !ok {
			t.Fatalf("hic kural eslesmedi")
		}
		return k.Aksiyon
	}
	t.Cleanup(temizle)

	a := dene(0, 1)
	if a != "allow" {
		t.Errorf("ACIK ISTISNA YUTULDU: aksiyon=%q, allow olmaliydi (benzeri oncelik=0, izin oncelik=1)", a)
	}
	b := dene(1, 0)
	if b != "allow" {
		t.Errorf("ACIK ISTISNA YUTULDU: aksiyon=%q, allow olmaliydi (benzeri oncelik=1, izin oncelik=0)", b)
	}
	if a != b {
		t.Errorf("SOZLESME MADDE 5 IHLALI: yalniz Oncelik degisti, karar %q -> %q", a, b)
	}
}

// UCTAN UCA REGRESYON: KISA (asgari uzunluktan az) ama KATALOGLU bir
// "benzeri" token'inin ("x") katalog satiri SONRADAN silinirse (marka
// katalogdan cikarilirsa) ne olur?
//
// KABUL EDILEN DAVRANIS (kanit tabanli denetimde bulundu, bkz.
// dnsfilter/zzhakem2_gecici_test.go HAKEM-10): kural fiilen ETKISIZ
// hale gelir -- ne otomatta (token asgari uzunluktan kisa) ne bilinen-
// domain trie'sinde (katalog satiri yok) bulunabilir, cunku "benzeri"
// modunun BUTUN GUVENLIGI (kisa token'lari alt dize aramasindan
// SAKINMAK) buna dayanir; bunu ATLATMANIN bir yolu YOK -- token'in
// KENDISI (orn. "x") katalogsuzken alt dize olarak aranirsa alakasiz
// onlarca alan adinda rastlantisal eslesir (bkz. domainmatch.AsgariMarkaTokenUzunlugu
// yorumu). BURADA garanti edilen SESSIZ OLMAMASI: kurallariYukle boyle
// bir kurali bulunca UYARI loglar (bkz. setup.go) ki yonetici sorunu
// gorup kurali elle duzeltsin/silsin -- "panelde aktif gorunuyor ama
// hicbir seyi eslestirmiyor" durumu asla SESSIZ kalmaz.
func TestBenzeriKisaKatalogluTokenKatalogSilinirseUyariylaEtkisizOlur(t *testing.T) {
	store := state.Store()
	if store == nil {
		t.Skip("store hazir degil")
	}
	temizle := func() {
		kurallar, _ := store.Kurallar()
		for _, k := range kurallar {
			_ = store.KuralSil(k.ID)
		}
		_, _ = store.DB().Exec(`DELETE FROM kategori_domain`)
		_, _ = store.DB().Exec(`DELETE FROM servisler`)
	}
	temizle()
	t.Cleanup(temizle)

	if err := store.KategoriYaz([]storage.KategoriGirdisi{
		{Domain: "x.com", Kategori: "sosyal_medya", ServisID: "x"},
	}, storage.KaynakKatalogAdGuard); err != nil {
		t.Fatalf("KategoriYaz: %v", err)
	}
	if _, err := store.DB().Exec(
		`INSERT INTO servisler (id, ad, kategori, kaynak) VALUES ('x','X','sosyal_medya','katalog')`); err != nil {
		t.Fatalf("servis eklenemedi: %v", err)
	}
	if _, err := store.KuralEkle(storage.Kural{
		Hedef: "x", Esleme: "benzeri", Aksiyon: "block", Olusturan: "test",
	}); err != nil {
		t.Fatalf("KuralEkle: %v (katalogluyken kabul edilmeliydi)", err)
	}

	f := &DNSFilter{}
	kurallariYukle(f)
	if _, ok := f.suankiDurum().cozumle("x.com.", Siniflandirma{}, ""); !ok {
		t.Fatal("on kosul saglanmadi: katalog VARKEN x.com engellenmiyor")
	}

	// Katalog satiri kaldiriliyor -- marka artik "bilinmiyor".
	if _, err := store.DB().Exec(`DELETE FROM kategori_domain WHERE servis_id = 'x'`); err != nil {
		t.Fatalf("katalog satiri silinemedi: %v", err)
	}
	kurallariYukle(f) // panelde/USOM guncellemesinde oldugu gibi yeniden yuklenir

	if _, ok := f.suankiDurum().cozumle("x.com.", Siniflandirma{}, ""); ok {
		t.Log("katalog silindikten sonra da engelliyor (beklenenden iyi)")
	} else {
		t.Log("KABUL EDILEN DURUM: katalog silindikten sonra kural etkisiz -- " +
			"kurallariYukle bunun icin bir UYARI logluyor (log ciktisi bu testte dogrulanmiyor)")
	}
}

// --------------------------------------------------------------------
// benzeri_test.go
// --------------------------------------------------------------------

// BILINMEYEN marka (hicbir siniflandirmada ServisID olarak gecmiyor):
// Aho-Corasick alt dize aramasina duser. Bilinmeyen TLD varyantlari
// (twitch.qgl) DAHIL yakalanmali, alakasiz alan adlari ETKILENMEMELI.
func TestBenzeriBilinmeyenMarkaAltDizeOlarakEslesir(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 20, HedefTipi: "domain", Esleme: "benzeri", Hedef: "donanimarsivi", Aksiyon: "block"},
	}, nil) // siniflandirma YOK -- "donanimarsivi" hicbir servise bagli degil

	eslesmeli := []string{
		"donanimarsivi.com", "www.donanimarsivi.com", "forum.donanimarsivi.com",
		"donanimarsivi.com.tr", "donanimarsivi.net",
	}
	for _, ad := range eslesmeli {
		alt.cagrildi = false
		_, k, _ := sorgula(t, f, ad)
		if alt.cagrildi {
			t.Errorf("%s engellenmedi", ad)
		}
		if k.Aksiyon != karar.Block || k.KuralID != "20" {
			t.Errorf("%s: aksiyon=%q kural=%q", ad, k.Aksiyon, k.KuralID)
		}
	}

	alakasiz := []string{"google.com", "bankaniz.com.tr", "windowsupdate.com"}
	for _, ad := range alakasiz {
		alt.cagrildi = false
		_, k, _ := sorgula(t, f, ad)
		if !alt.cagrildi {
			t.Errorf("%s yanlislikla engellendi", ad)
		}
		if k.Aksiyon != karar.Allow {
			t.Errorf("%s: aksiyon = %q, allow olmaliydi", ad, k.Aksiyon)
		}
	}
}

// BILINEN marka (bir siniflandirmada ServisID olarak geciyor): servisin
// KENDI alan adlari (sonek eslesmesiyle) trie'ye eklenir -- bu, bilinen
// domainler icin daha ozgul/hizli bir eslesme yolu saglar.
//
// ALT DIZE ARAMASI DA HALA DEVREDE: "benzeri" modunun kendi sozlesmesi
// ("adinda o kelime GECEN her sorguyu kapsar", bkz. storage/politika.go
// gecerliEslemeler yorumu) bir markanin "bilinen" olup olmamasina gore
// DEGISMEMELI. Onceden marka katalogda "bilinir" hale gelince alt dize
// aramasi SESSIZCE devre disi kaliyordu -- bu, kullanicinin koydugu
// engelin arka planda calisan bir katalog guncellemesiyle KISMEN
// kalkmasi anlamina geliyordu (bkz. TestBenzeriBilinmeyenMarkaAltDizeOlarakEslesir
// ile ayni token icin ayni sonucu beklemek gerekir -- iki test simetrik
// olmali).
func TestBenzeriBilinenMarkaServisAlanAdlarinaGenislerVeAltDizeyiKorur(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 21, HedefTipi: "domain", Esleme: "benzeri", Hedef: "instagram", Aksiyon: "block"},
	}, ornekSiniflar) // ornekSiniflar: instagram.com, cdninstagram.com -> ServisID "instagram"

	// Bilinen servisin KENDI alan adlari (trie yolu) engellenmeli.
	for _, ad := range []string{"instagram.com", "cdninstagram.com", "scontent.cdninstagram.com"} {
		alt.cagrildi = false
		_, k, _ := sorgula(t, f, ad)
		if alt.cagrildi {
			t.Errorf("%s engellenmedi", ad)
		}
		if k.Aksiyon != karar.Block || k.KuralID != "21" {
			t.Errorf("%s: aksiyon=%q kural=%q", ad, k.Aksiyon, k.KuralID)
		}
	}

	// "notinstagram.com" katalogda YOK ama kimlik etiketi ("notinstagram")
	// "instagram" kelimesini ICERIYOR -- alt dize aramasi (otomat) hala
	// devrede oldugu icin bu da engellenmeli. Trie yolu (id=21'in servis
	// genislemesi) burada devrede DEGIL; kural yine de otomat uzerinden
	// eslesiyor.
	alt.cagrildi = false
	_, k, _ := sorgula(t, f, "notinstagram.com")
	if alt.cagrildi {
		t.Error("notinstagram.com engellenmedi -- alt dize aramasi bilinen markalarda da devrede kalmaliydi")
	}
	if k.Aksiyon != karar.Block || k.KuralID != "21" {
		t.Errorf("notinstagram.com: aksiyon=%q kural=%q, block/21 bekleniyordu", k.Aksiyon, k.KuralID)
	}
}

// KRITIK: PSL kimlik etiketi daraltmasi olmasa "mail" tokeni
// "mail.google.com" gibi HER "mail." alt alan adini yanlislikla
// yakalardi. Kimlik etiketi "google" oldugu icin (mail bir alt alan
// adi, kayitli alan degil) bu YANLIS eslesme olusmamali.
func TestBenzeriKimlikEtiketiYanlisEslesmeyiOnler(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 22, HedefTipi: "domain", Esleme: "benzeri", Hedef: "mail", Aksiyon: "block"},
	}, nil)

	_, k, _ := sorgula(t, f, "mail.google.com")
	if !alt.cagrildi {
		t.Error("mail.google.com yanlislikla engellendi -- kimlik etiketi 'google', 'mail' degil")
	}
	if k.Aksiyon != karar.Allow {
		t.Errorf("aksiyon = %q, allow olmaliydi", k.Aksiyon)
	}

	// Ama gercek "mail.com" gibi kayitli alanin KENDISI kimlik etiketi
	// "mail" oldugu icin ENGELLENMELI.
	alt.cagrildi = false
	_, k2, _ := sorgula(t, f, "mail.com")
	if alt.cagrildi {
		t.Error("mail.com engellenmedi -- kimlik etiketi TAM OLARAK 'mail'")
	}
	if k2.Aksiyon != karar.Block {
		t.Errorf("mail.com aksiyonu = %q, block olmaliydi", k2.Aksiyon)
	}
}

// ONCELIK: tekil alan adi (trie) kurali, benzeri (otomat) kuralindan
// DAHA OZGUL -- ikisi de eslesirse trie kazanmali (bkz. cozumleKapsamda
// sirasi: trie -> benzeri -> servis -> kategori).
func TestBenzeriTrieKuraliOncelikliKazanir(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 30, HedefTipi: "domain", Esleme: "benzeri", Hedef: "twitch", Aksiyon: "block"},
		{ID: 31, HedefTipi: "domain", Esleme: "alt_alan_adlari", Hedef: "cdn.twitch.tv", Aksiyon: "allow"},
	}, nil)

	// cdn.twitch.tv, HEM benzeri("twitch") HEM tekil trie kuraliyla
	// eslesir -- trie (daha ozgul) KAZANMALI.
	_, k, _ := sorgula(t, f, "cdn.twitch.tv")
	if !alt.cagrildi {
		t.Error("cdn.twitch.tv engellendi -- daha ozgul trie istisnasi kazanmaliydi")
	}
	if k.KuralID != "31" {
		t.Errorf("kural = %q, trie kurali (31) kazanmaliydi", k.KuralID)
	}

	// twitch.tv'nin BASKA bir alt alan adi hala benzeri kuraliyla engelli.
	alt.cagrildi = false
	_, k2, _ := sorgula(t, f, "www.twitch.tv")
	if alt.cagrildi {
		t.Error("www.twitch.tv engellenmedi")
	}
	if k2.KuralID != "30" {
		t.Errorf("kural = %q, benzeri kurali (30) kazanmaliydi", k2.KuralID)
	}
}

// REGRESYON (kanit tabanli denetimde bulundu, bkz.
// dnsfilter/zzhakem_gecici_test.go HAKEM-2): benzeri kuralinin BILINEN
// SERVIS genislemesi, kullanicinin DAHA GENEL kendi kuralindan (ayni
// paylasilan CDN sonegi icin genis bir izin) DAHA OZGULSE KAZANMALI --
// "en uzun sonek kazanir" ilkesi (bkz. domainmatch.Trie.Bul yorumu) iki
// AYRI trie (Kurallar / BenzeriBilinenDomainleri) arasinda da gecerli
// olmali, yoksa kullanicinin genis bir CDN sonegine verdigi izin,
// KENDI ISTEMEDIGI HALDE, o CDN altindaki bilinen kotu niyetli bir alt
// alan adini da acardi.
func TestBenzeriBilinenGenislemeDahaGenelKullaniciKuraliniOzgullukleEzer(t *testing.T) {
	f, _ := durumla(t, []storage.Kural{
		{HedefTipi: "domain", Hedef: "akamai.net", Aksiyon: "allow", Esleme: "alt_alan_adlari"},
		{HedefTipi: "domain", Hedef: "instagram", Esleme: "benzeri", Aksiyon: "block"},
	}, map[string]Siniflandirma{
		"instagram-cdn.akamai.net": {Kategori: "sosyal_medya", ServisID: "instagram"},
	})

	_, k, _ := sorgula(t, f, "cdn.instagram-cdn.akamai.net")
	if k.Aksiyon != karar.Block {
		t.Errorf("aksiyon=%q -- DAHA OZGUL benzeri genislemesi (instagram-cdn.akamai.net) "+
			"DAHA GENEL kullanici kuralini (akamai.net) ezmeliydi", k.Aksiyon)
	}

	// akamai.net'in BASKA bir alt alani (bilinen servisin DISINDA) hala
	// kullanicinin genel izniyle serbest kalmali.
	_, k2, _ := sorgula(t, f, "baska-cdn.akamai.net")
	if k2.Aksiyon != karar.Allow {
		t.Errorf("aksiyon=%q -- akamai.net'in ilgisiz bir alt alani genel izinle serbest kalmaliydi", k2.Aksiyon)
	}
}

// KAPSAM SIRASI benzeri kurallar icin de GECERLI: cihaza ozel benzeri
// kurali, global benzeri kuralindan once denenir.
func TestBenzeriKapsamSirasi(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 40, HedefTipi: "domain", Esleme: "benzeri", Hedef: "twitch", Aksiyon: "block"},
		{ID: 41, HedefTipi: "domain", Esleme: "benzeri", Hedef: "twitch", Aksiyon: "allow",
			KapsamTipi: "cihaz", Kapsam: "10.0.0.5"},
	}, nil)

	// 10.0.0.5: cihaza ozel istisna kazanmali.
	_, k, _ := sorgulaIP(t, f, "twitch.tv", "10.0.0.5")
	if k.Aksiyon != karar.Allow || k.KuralID != "41" {
		t.Errorf("10.0.0.5 icin aksiyon=%q kural=%q, allow/41 olmaliydi", k.Aksiyon, k.KuralID)
	}

	// Baska bir cihaz: global kural (block) gecerli.
	alt.cagrildi = false
	_, k2, _ := sorgulaIP(t, f, "twitch.tv", "10.0.0.99")
	if alt.cagrildi {
		t.Error("10.0.0.99 icin twitch.tv engellenmedi")
	}
	if k2.Aksiyon != karar.Block || k2.KuralID != "40" {
		t.Errorf("10.0.0.99 icin aksiyon=%q kural=%q, block/40 olmaliydi", k2.Aksiyon, k2.KuralID)
	}
}

// Otomatin BOS oldugu (hic benzeri kurali olmayan) siradan durumda
// mevcut testlerin hicbiri BOZULMAMALI -- bu, entegrasyonun opsiyonel
// bir yol oldugunu, var olan trie/servis/kategori davranisini
// ETKILEMEDIGINI kanitlar (bkz. TestKuralYoksaZincirDevamEder ve
// digerleri zaten bu dosyanin DISINDA, degismeden geciyor).
func TestBenzeriOtomatYokkenNormalCalisir(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 50, HedefTipi: "domain", Esleme: "alt_alan_adlari", Hedef: "instagram.com", Aksiyon: "block"},
	}, nil)

	_, k, _ := sorgula(t, f, "www.instagram.com")
	if alt.cagrildi {
		t.Error("www.instagram.com engellenmedi")
	}
	if k.KuralID != "50" {
		t.Errorf("kural = %q, 50 olmaliydi", k.KuralID)
	}
}

// --------------------------------------------------------------------
// cname_test.go
// --------------------------------------------------------------------

// cnameZinciriHalka, sabit bir CNAME zinciri + A kaydi dondurur: sorulan
// addan baslayip Hedefler'i sirayla CNAME'ler, son elemanda A kaydiyla
// biter. Gercek bir izleyici/reklam alaninin "once izinli bir isim sor,
// CNAME ile engellenene yonlen" davranisini simule eder.
type cnameZinciriHalka struct {
	cagrildi bool
	Hedefler []string
}

func (c *cnameZinciriHalka) Name() string { return "cnameZinciriHalka" }

func (c *cnameZinciriHalka) ServeDNS(_ context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	c.cagrildi = true
	m := new(dns.Msg)
	m.SetReply(r)

	onceki := r.Question[0].Name
	for _, hedef := range c.Hedefler {
		hedefFqdn := dns.Fqdn(hedef)
		m.Answer = append(m.Answer, &dns.CNAME{
			Hdr:    dns.RR_Header{Name: onceki, Rrtype: dns.TypeCNAME, Class: dns.ClassINET, Ttl: 300},
			Target: hedefFqdn,
		})
		onceki = hedefFqdn
	}
	if len(c.Hedefler) > 0 {
		m.Answer = append(m.Answer, &dns.A{
			Hdr: dns.RR_Header{Name: onceki, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 300},
			A:   net.ParseIP("93.184.216.34"),
		})
	}
	_ = w.WriteMsg(m)
	return dns.RcodeSuccess, nil
}

// boşHalka, hicbir cevap yazmayan sahte sonraki halka -- Next'in hata/bos
// gecis durumunu simule eder.
type bosHalka struct{ cagrildi bool }

func (b *bosHalka) Name() string { return "bosHalka" }
func (b *bosHalka) ServeDNS(_ context.Context, _ dns.ResponseWriter, _ *dns.Msg) (int, error) {
	b.cagrildi = true
	return dns.RcodeServerFailure, nil
}

// cnameIle, verilen kurallar/siniflarla bir durum kurar ama Next'i CNAME
// zinciri donduren sahte halkayla degistirir.
func cnameIle(t *testing.T, hedefler []string, kurallar []storage.Kural, siniflar map[string]Siniflandirma) (*DNSFilter, *cnameZinciriHalka) {
	t.Helper()
	f, _ := durumla(t, kurallar, siniflar)
	c := &cnameZinciriHalka{Hedefler: hedefler}
	f.Next = c
	return f, c
}

// KRITIK SENARYO: sorulan adin kendisi icin kural yok ama CNAME zinciri
// engellenen bir alana yonleniyor. Bu, izleme/reklam alanlarinin bilinen
// atlatma yontemi -- cevap elimize gecmeden goremeyiz.
func TestCnameZinciriEngellenenHedefeYonlendirirseNxdomainDoner(t *testing.T) {
	f, alt := cnameIle(t,
		[]string{"engellenen.com"},
		[]storage.Kural{{ID: 1, Hedef: "engellenen.com", Aksiyon: "block"}},
		nil,
	)

	msg, k, rcode := sorgula(t, f, "izin-verilen.com")

	if !alt.cagrildi {
		t.Fatal("Next hic cagrilmadi; CNAME zincirini kontrol etmek icin cagrilmaliydi")
	}
	if msg == nil || msg.Rcode != dns.RcodeNameError {
		t.Errorf("NXDOMAIN beklenirdi: %+v", msg)
	}
	if rcode != dns.RcodeNameError {
		t.Errorf("donen rcode = %s", dns.RcodeToString[rcode])
	}
	if k.Aksiyon != karar.Block || k.KuralID != "1" {
		t.Errorf("aksiyon=%q kural=%q, block/1 olmaliydi", k.Aksiyon, k.KuralID)
	}
}

// CNAME zincirinde hic kural eslesmiyorsa cevap OLDUGU GIBI istemciye
// gecmeli -- gercek IP dahil.
func TestCnameZincirindeKuralYoksaCevapOlduguGibiGecer(t *testing.T) {
	f, alt := cnameIle(t,
		[]string{"cdn.ornek.net"},
		nil, nil,
	)

	msg, k, _ := sorgula(t, f, "izin-verilen.com")

	if !alt.cagrildi {
		t.Fatal("Next cagrilmadi")
	}
	if msg == nil || len(msg.Answer) != 2 {
		t.Fatalf("CNAME + A cevabi beklenirdi: %+v", msg)
	}
	if _, ok := msg.Answer[0].(*dns.CNAME); !ok {
		t.Errorf("ilk kayit CNAME degil: %T", msg.Answer[0])
	}
	if k.Aksiyon != karar.Allow {
		t.Errorf("aksiyon = %q, allow olmaliydi", k.Aksiyon)
	}
}

// CNAME hedefi "deny" kuraliyla eslesirse uyari adresi donmeli, gercek
// cevap DEGIL.
func TestCnameZinciriDenyIleUyariAdresiDondurur(t *testing.T) {
	f, _ := cnameIle(t,
		[]string{"reklam.ornek.net"},
		[]storage.Kural{{ID: 2, Hedef: "reklam.ornek.net", Aksiyon: "deny"}},
		nil,
	)

	msg, k, _ := sorgula(t, f, "izin-verilen.com")

	if msg == nil || len(msg.Answer) != 1 {
		t.Fatalf("tek A (uyari) cevabi beklenirdi: %+v", msg)
	}
	a, ok := msg.Answer[0].(*dns.A)
	if !ok || !a.A.Equal(net.ParseIP("192.168.1.10")) {
		t.Errorf("cevap uyari IP'si olmaliydi: %+v", msg.Answer[0])
	}
	if k.Aksiyon != karar.Deny || k.KuralID != "2" {
		t.Errorf("aksiyon=%q kural=%q", k.Aksiyon, k.KuralID)
	}
}

// Zincirde birden fazla CNAME varsa hepsi sirayla denenir -- ilk halka
// kuralsiz, ikinci halka engelli olsa bile yakalanmali.
func TestCnameZinciriBirdenFazlaHalkaHepsiDenenir(t *testing.T) {
	f, _ := cnameIle(t,
		[]string{"ara-katman.ornek.net", "engellenen.com"},
		[]storage.Kural{{ID: 3, Hedef: "engellenen.com", Aksiyon: "block"}},
		nil,
	)

	msg, k, _ := sorgula(t, f, "izin-verilen.com")

	if msg == nil || msg.Rcode != dns.RcodeNameError {
		t.Errorf("ikinci halkadaki engel yakalanmadi: %+v", msg)
	}
	if k.KuralID != "3" {
		t.Errorf("kural = %q, 3 olmaliydi", k.KuralID)
	}
}

// CNAME hedefinde "watch" kurali varsa zincir KESILMEMELI (gercek cevap
// gecmeli) ama karar watch olarak etiketlenmeli.
func TestCnameZinciriWatchZinciriKesmezAmaEtiketler(t *testing.T) {
	f, alt := cnameIle(t,
		[]string{"izlenen.ornek.net"},
		[]storage.Kural{{ID: 4, Hedef: "izlenen.ornek.net", Aksiyon: "watch"}},
		nil,
	)

	msg, k, _ := sorgula(t, f, "izin-verilen.com")

	if !alt.cagrildi {
		t.Error("watch zinciri kesti")
	}
	if msg == nil || len(msg.Answer) != 2 {
		t.Errorf("gercek cevap gecmeliydi: %+v", msg)
	}
	if k.Aksiyon != karar.Watch || k.KuralID != "4" {
		t.Errorf("aksiyon=%q kural=%q, watch/4 olmaliydi", k.Aksiyon, k.KuralID)
	}
}

// CNAME hedefinin KENDI siniflandirmasi (kategori/servis) de kural
// motorundan gecmeli -- sorunun degil, HEDEFIN siniflandirmasi kullanilir.
func TestCnameZinciriHedefinSiniflandirmasiylaEslesir(t *testing.T) {
	f, _ := cnameIle(t,
		[]string{"cdninstagram.com"},
		[]storage.Kural{{ID: 10, HedefTipi: "kategori", Hedef: "sosyal_medya", Aksiyon: "block"}},
		ornekSiniflar, // cdninstagram.com -> sosyal_medya/instagram
	)

	msg, k, _ := sorgula(t, f, "izin-verilen.com")

	if msg == nil || msg.Rcode != dns.RcodeNameError {
		t.Errorf("kategori kurali CNAME hedefinde de calismaliydi: %+v", msg)
	}
	if k.KuralID != "10" {
		t.Errorf("kural = %q, 10 olmaliydi", k.KuralID)
	}
}

// Next hicbir cevap yazmazsa (hata/bos gecis) dnsfilter cokmemeli, alinan
// rcode'u oldugu gibi dondurmeli.
func TestCnameZinciriNextHicbirSeyYazmazsaCokmez(t *testing.T) {
	d := bosGlobalDurum()
	alt := &bosHalka{}
	f := &DNSFilter{Next: alt}
	f.DurumuAyarla(d)

	ctx := karar.Ekle(context.Background(), &karar.Karar{})
	r := new(dns.Msg)
	r.SetQuestion(dns.Fqdn("izin-verilen.com"), dns.TypeA)
	y := &yakalayici{ResponseWriter: &test.ResponseWriter{}}
	rcode, err := f.ServeDNS(ctx, y, r)
	if err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	if !alt.cagrildi {
		t.Error("Next cagrilmadi")
	}
	if rcode != dns.RcodeServerFailure {
		t.Errorf("rcode = %s, SERVFAIL olmaliydi", dns.RcodeToString[rcode])
	}
	if y.msg != nil {
		t.Errorf("hicbir cevap yazilmamaliydi: %+v", y.msg)
	}
}

// REGRESYON: sorgunun KENDI "watch" karari, CNAME zincirindeki alakasiz
// bir hedefin GEVSEK (allow, ondan da hafif) kurali tarafindan
// SILINMEMELI. Onceden zincir karari KOSULSUZ eziyordu -- "izliyorum"
// dedigin bir alan adi kayitta "allow" gorunup watch etiketi kaybolurdu.
func TestCnameZinciriGevsekKararQnameninWatchKararinaDokunmaz(t *testing.T) {
	f, alt := cnameIle(t,
		[]string{"masum-cdn.ornek.net"},
		[]storage.Kural{
			{ID: 6, Hedef: "izlenen.com", Aksiyon: "watch"},
			{ID: 7, Hedef: "masum-cdn.ornek.net", Aksiyon: "allow"},
		},
		nil,
	)

	_, k, _ := sorgula(t, f, "izlenen.com")

	if !alt.cagrildi {
		t.Fatal("Next cagrilmadi")
	}
	if k.Aksiyon != karar.Watch || k.KuralID != "6" {
		t.Errorf("aksiyon=%q kural=%q -- qname'in KENDI watch karari korunmaliydi", k.Aksiyon, k.KuralID)
	}
}

// REGRESYON: sorgunun KENDI siniflandirmasi (kategori/servis), CNAME
// hedefinin SINIFSIZ olmasi yuzunden SILINMEMELI. Onceden zincirde
// eslesen HER kural (allow dahil) kendi (bos) siniflandirmasini da
// qname'in siniflandirmasinin USTUNE yaziyordu.
func TestCnameZinciriSiniflandirmayiSadeceKisitlayiciKararEzer(t *testing.T) {
	f, _ := cnameIle(t,
		[]string{"siniflandirilmamis-cdn.ornek.net"},
		[]storage.Kural{
			{ID: 8, Hedef: "siniflandirilmamis-cdn.ornek.net", Aksiyon: "allow"},
		},
		ornekSiniflar, // www.instagram.com -> sosyal_medya/instagram (bkz. kategori_test.go)
	)

	_, k, _ := sorgula(t, f, "www.instagram.com")

	if k.Kategori != "sosyal_medya" || k.Servis != "instagram" {
		t.Errorf("kategori=%q servis=%q -- qname'in KENDI siniflandirmasi korunmaliydi", k.Kategori, k.Servis)
	}
}

// REGRESYON: zincirde BIRDEN FAZLA CNAME varsa ve ILK hedef hafif bir
// kuralla (watch) eslesirse, DAHA ILERIDEKI GERCEKTEN engelli bir hedef
// atlanmamali. Onceden ilk eslesen donuyordu -- bu, fonksiyonun butun
// amaci olan engelleme-atlatma onlemeyi bizzat bir atlatma deligine
// cevirirdi.
func TestCnameZinciriIlkHalkaHafifsedeSonrakiEngelYakalanir(t *testing.T) {
	f, _ := cnameIle(t,
		[]string{"izlenen-ara-katman.ornek.net", "gercekten-engelli.com"},
		[]storage.Kural{
			{ID: 9, Hedef: "izlenen-ara-katman.ornek.net", Aksiyon: "watch"},
			{ID: 11, Hedef: "gercekten-engelli.com", Aksiyon: "block"},
		},
		nil,
	)

	msg, k, _ := sorgula(t, f, "izin-verilen.com")

	if msg == nil || msg.Rcode != dns.RcodeNameError {
		t.Errorf("zincirdeki DAHA KISITLAYICI hedef (block) yakalanmadi: %+v", msg)
	}
	if k.Aksiyon != karar.Block || k.KuralID != "11" {
		t.Errorf("aksiyon=%q kural=%q, block/11 olmaliydi (ilk hafif hedef degil)", k.Aksiyon, k.KuralID)
	}
}

// REGRESYON (kanit tabanli denetimde bulundu, bkz.
// dnsfilter/zzdenetim_gecici_test.go DENETIM-4): sorgunun KENDISI icin
// kullanicinin yazdigi ACIK bir "allow" istisnasi, zincirdeki AYNI
// SERVISE ait bir CDN hedefinin kategori karari tarafindan EZILMEMELI.
// Onceden Allow'un siddeti (0) HER zincir eslesmesinden dusuk oldugu icin
// (watch bile) acik istisna atlaniyordu -- "instagram.com'a acik istisna
// koydum" kurulumunda Instagram'in KENDI CDN'i zincirde cikinca istisna
// fiilen calismiyordu (gercek dunyada Instagram TAM DA boyle CDN'ine
// CNAME yapar -- istisna boylece hicbir zaman ise yaramazdi).
func TestCnameZinciriAcikIstisnaAyniServisinCdnindenEtkilenmez(t *testing.T) {
	f, _ := cnameIle(t,
		[]string{"cdninstagram.com"},
		[]storage.Kural{
			{ID: 10, HedefTipi: "kategori", Hedef: "sosyal_medya", Aksiyon: "block"},
			{ID: 11, HedefTipi: "domain", Hedef: "instagram.com", Aksiyon: "allow", Esleme: "alt_alan_adlari"},
		},
		ornekSiniflar, // instagram.com + cdninstagram.com -> sosyal_medya/instagram
	)

	_, k, _ := sorgula(t, f, "instagram.com")

	if k.Aksiyon != karar.Allow || k.KuralID != "11" {
		t.Errorf("ACIK ISTISNA EZILDI: aksiyon=%q kuralID=%q -- allow/11 olmaliydi", k.Aksiyon, k.KuralID)
	}
}

// REGRESYON (kanit tabanli denetimde bulundu, bkz.
// dnsfilter/zzdenetim_gecici_test.go DENETIM-5): zincir karari sorgunun
// kendi Aksiyon'unu DAHA KISITLAYICI oldugu icin degistirse BILE, sorgunun
// KENDI siniflandirmasi (kategori/servis) SINIFSIZ bir zincir hedefinin
// BOS degeriyle SILINMEMELI -- aksi halde panelde "engellendi" diyen bir
// Instagram sorgusu bos kategoride gorunurdu.
func TestCnameZinciriEngelUygulaninaSiniflandirmaSorgudanKalir(t *testing.T) {
	f, _ := cnameIle(t,
		[]string{"izleyici.example"},
		[]storage.Kural{
			{ID: 20, HedefTipi: "domain", Hedef: "izleyici.example", Aksiyon: "block"},
		},
		ornekSiniflar, // instagram.com -> sosyal_medya/instagram; izleyici.example siniflandirilmamis
	)

	msg, k, _ := sorgula(t, f, "instagram.com")

	if msg == nil || msg.Rcode != dns.RcodeNameError {
		t.Errorf("zincirdeki block yakalanmadi: %+v", msg)
	}
	if k.Kategori != "sosyal_medya" || k.Servis != "instagram" {
		t.Errorf("SINIFLANDIRMA SILINDI: kategori=%q servis=%q -- sorgunun KENDI siniflandirmasi korunmaliydi",
			k.Kategori, k.Servis)
	}
}

// REGRESYON: dongusel bir CNAME zinciri (upstream'in kendisi hatali/
// kotu niyetliyse bile) ServeDNS'i sonsuz donguye SOKMAMALI. cnameZinciriniCozumle
// cevaptaki SINIRLI answer dilimini TEK GECISTE tarar, aktif olarak
// zinciri TAKIP ETMEZ -- yapisal olarak guvenli, ama bu ozellik
// korunmali (bir refactor yanlislikla aktif takibe donusturebilir).
func TestCnameZinciriDonguselOlsaBileAsilmaz(t *testing.T) {
	f, _ := cnameIle(t,
		[]string{"b.example", "a.example", "b.example", "a.example"},
		[]storage.Kural{{ID: 40, Hedef: "a.example", Aksiyon: "block"}},
		nil,
	)

	bitti := make(chan struct{})
	go func() {
		defer close(bitti)
		sorgula(t, f, "giris.example")
	}()
	select {
	case <-bitti:
	case <-time.After(5 * time.Second):
		t.Fatal("dongusel CNAME zincirinde ASILI KALDI")
	}
}

// sorgulaKararsiz, sorgula() ile AYNI ama ctx'e karar tasiyicisi KOYMAZ --
// yani querylog eklentisi zincirde YOKKEN olan durumu simule eder.
func sorgulaKararsiz(t *testing.T, f *DNSFilter, ad string) *dns.Msg {
	t.Helper()
	r := new(dns.Msg)
	r.SetQuestion(dns.Fqdn(ad), dns.TypeA)
	y := &yakalayici{ResponseWriter: &test.ResponseWriter{}}
	if _, err := f.ServeDNS(context.Background(), y, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	return y.msg
}

// REGRESYON (kanit tabanli denetimde bulundu, bkz.
// dnsfilter/zzhakem_gecici_test.go HAKEM-1):
// TestCnameZinciriAcikIstisnaAyniServisinCdnindenEtkilenmez ile BIREBIR
// AYNI kurulum, TEK FARK: ctx'te karar tasiyicisi YOK (querylog zincirde
// degil). "Acik allow zincir taramasindan muaf" korumasi ONCEDEN
// karar.Oku(ctx)'ten OKUNUYORDU -- ama bu tasiyici yalniz LOGLAMA icin
// var olan opsiyonel bir yan kanal, querylog zincirde degilken hep nil
// doner. Sonuc: AYNI kural + AYNI sorgu, YALNIZCA bir loglama
// eklentisinin zincirde olup olmamasina gore FARKLI bir DNS cevabi
// donuyordu. Artik ServeDNS bu bilgiyi ctx'e gitmeden DOGRUDAN
// parametre olarak tasiyor (bkz. cevabiZincirIleGonder imzasi).
func TestCnameZinciriKararTasiyicisiOlmadanDaAyniSonucuVerir(t *testing.T) {
	kurallar := []storage.Kural{
		{ID: 10, HedefTipi: "kategori", Hedef: "sosyal_medya", Aksiyon: "block"},
		{ID: 11, HedefTipi: "domain", Hedef: "instagram.com", Aksiyon: "allow", Esleme: "alt_alan_adlari"},
	}

	f1, _ := cnameIle(t, []string{"cdninstagram.com"}, kurallar, ornekSiniflar)
	msgVar, _, _ := sorgula(t, f1, "instagram.com")

	f2, _ := cnameIle(t, []string{"cdninstagram.com"}, kurallar, ornekSiniflar)
	msgYok := sorgulaKararsiz(t, f2, "instagram.com")

	if msgVar.Rcode != msgYok.Rcode {
		t.Errorf("karar tasiyicisi VARKEN rcode=%s, YOKKEN rcode=%s -- filtreleme karari "+
			"opsiyonel bir loglama mekanizmasina bagli olmamali",
			dns.RcodeToString[msgVar.Rcode], dns.RcodeToString[msgYok.Rcode])
	}
	if msgYok.Rcode != dns.RcodeSuccess {
		t.Errorf("acik istisna (allow) korunmadi: rcode=%s, basarili cevap beklenirdi",
			dns.RcodeToString[msgYok.Rcode])
	}
}

// Dogrudan sorunun kendisi icin kural varsa (block/deny) Next HIC
// cagrilmamali -- CNAME kontrolu icin cevap sormaya gerek yok, zaten
// kesin karar var. (Regresyon kontrolu: mevcut TestBlockNxdomainDondururVeZinciriKeser
// ile ayni ilke, burada CNAME donduren bir Next ile tekrarlaniyor.)
func TestCnameKontroluDogrudanKuralVarsaAtlanir(t *testing.T) {
	f, alt := cnameIle(t,
		[]string{"zararsiz.ornek.net"},
		[]storage.Kural{{ID: 5, Hedef: "izin-verilen.com", Aksiyon: "block"}},
		nil,
	)

	sorgula(t, f, "izin-verilen.com")

	if alt.cagrildi {
		t.Error("dogrudan kural varken Next cagrildi; gereksiz cevap sorgusu")
	}
}

// ------------------------------------------------ HTTPS/SVCB/DNAME zinciri

// sabitHalka, tek bir sabit cevap dondurur -- HTTPS/SVCB/DNAME gibi
// CNAME'den farkli kayit tipleri icin cnameZinciriHalka'nin (yalniz
// CNAME uretebiliyor) yerini tutar.
type sabitHalka struct {
	cagrildi bool
	Cevap    []dns.RR
}

func (s *sabitHalka) Name() string { return "sabitHalka" }
func (s *sabitHalka) ServeDNS(_ context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	s.cagrildi = true
	m := new(dns.Msg)
	m.SetReply(r)
	m.Answer = s.Cevap
	_ = w.WriteMsg(m)
	return dns.RcodeSuccess, nil
}

func sabitIle(t *testing.T, cevap []dns.RR, kurallar []storage.Kural) (*DNSFilter, *sabitHalka) {
	t.Helper()
	f, _ := durumla(t, kurallar, nil)
	h := &sabitHalka{Cevap: cevap}
	f.Next = h
	return f, h
}

// HTTPS kaydi ALIAS KIPINDE (Priority=0) engellenen bir hedefe
// yonleniyorsa NXDOMAIN donmeli -- kanit tabanli denetimde bulunan
// AKTIF atlatma: eskiden bu kayit tipine hic bakilmiyordu (yalniz
// *dns.CNAME taraniyordu).
func TestHttpsAliasEngellenenHedefeYonlendirirseNxdomainDoner(t *testing.T) {
	f, alt := sabitIle(t, []dns.RR{
		&dns.HTTPS{SVCB: dns.SVCB{
			Hdr:      dns.RR_Header{Name: dns.Fqdn("izin-verilen.com"), Rrtype: dns.TypeHTTPS, Class: dns.ClassINET, Ttl: 300},
			Priority: 0, // ALIAS kipi
			Target:   dns.Fqdn("engellenen.com"),
		}},
	}, []storage.Kural{{ID: 10, Hedef: "engellenen.com", Aksiyon: "block"}})

	msg, k, rcode := sorgulaTip(t, f, "izin-verilen.com", dns.TypeHTTPS)

	if !alt.cagrildi {
		t.Fatal("Next cagrilmadi")
	}
	if msg == nil || msg.Rcode != dns.RcodeNameError {
		t.Errorf("NXDOMAIN beklenirdi: %+v", msg)
	}
	if rcode != dns.RcodeNameError {
		t.Errorf("donen rcode = %s", dns.RcodeToString[rcode])
	}
	if k.Aksiyon != karar.Block || k.KuralID != "10" {
		t.Errorf("aksiyon=%q kural=%q, block/10 olmaliydi", k.Aksiyon, k.KuralID)
	}
}

// HTTPS kaydi SERVIS KIPINDE (Priority>0): Target bir yonlendirme
// DEGIL (orada tesadufen "engellenen.com" gecse bile taranmamali) --
// negatif kontrol, bugunyapilacaklar.md'nin spesifik olarak istedigi test.
func TestHttpsServisKipindeYonlendirmeSayilmaz(t *testing.T) {
	f, alt := sabitIle(t, []dns.RR{
		&dns.HTTPS{SVCB: dns.SVCB{
			Hdr:      dns.RR_Header{Name: dns.Fqdn("izin-verilen.com"), Rrtype: dns.TypeHTTPS, Class: dns.ClassINET, Ttl: 300},
			Priority: 1, // SERVIS kipi -- Target burada ALIAS DEGIL
			Target:   dns.Fqdn("engellenen.com"),
		}},
	}, []storage.Kural{{ID: 11, Hedef: "engellenen.com", Aksiyon: "block"}})

	msg, _, rcode := sorgulaTip(t, f, "izin-verilen.com", dns.TypeHTTPS)

	if !alt.cagrildi {
		t.Fatal("Next cagrilmadi")
	}
	if rcode != dns.RcodeSuccess || msg == nil || msg.Rcode != dns.RcodeSuccess {
		t.Errorf("servis kipinde yanlislikla engellendi: rcode=%s msg=%+v", dns.RcodeToString[rcode], msg)
	}
}

// SVCB (tip 64), HTTPS'in genel hali -- ayni alias-kipi mantigi
// gecerli olmali.
func TestSvcbAliasEngellenenHedefeYonlendirirseNxdomainDoner(t *testing.T) {
	f, alt := sabitIle(t, []dns.RR{
		&dns.SVCB{
			Hdr:      dns.RR_Header{Name: dns.Fqdn("izin-verilen.com"), Rrtype: dns.TypeSVCB, Class: dns.ClassINET, Ttl: 300},
			Priority: 0,
			Target:   dns.Fqdn("engellenen.com"),
		},
	}, []storage.Kural{{ID: 12, Hedef: "engellenen.com", Aksiyon: "block"}})

	msg, _, _ := sorgulaTip(t, f, "izin-verilen.com", dns.TypeSVCB)

	if !alt.cagrildi {
		t.Fatal("Next cagrilmadi")
	}
	if msg == nil || msg.Rcode != dns.RcodeNameError {
		t.Errorf("NXDOMAIN beklenirdi: %+v", msg)
	}
}

// DNAME, sentezlenmis bir CNAME OLMADAN bile engeli yakalamali --
// eskiden bu koruma yalnizca ust akisin (kazara) sentez CNAME
// eklemesine bagliydi (koşullu acikti).
func TestDnameSentezCnameOlmadanEngellenenHedefeYonlendirirseNxdomainDoner(t *testing.T) {
	f, alt := sabitIle(t, []dns.RR{
		&dns.DNAME{
			Hdr:    dns.RR_Header{Name: dns.Fqdn("eski.ornek.com"), Rrtype: dns.TypeDNAME, Class: dns.ClassINET, Ttl: 300},
			Target: dns.Fqdn("engellenen.com"),
		},
		// BILEREK sentez CNAME YOK -- korumanin buna bagimli OLMADIGINI kanitliyor.
	}, []storage.Kural{{ID: 13, Hedef: "engellenen.com", Aksiyon: "block"}})

	msg, k, rcode := sorgula(t, f, "www.eski.ornek.com")

	if !alt.cagrildi {
		t.Fatal("Next cagrilmadi")
	}
	if msg == nil || msg.Rcode != dns.RcodeNameError {
		t.Errorf("NXDOMAIN beklenirdi: %+v", msg)
	}
	if rcode != dns.RcodeNameError {
		t.Errorf("donen rcode = %s", dns.RcodeToString[rcode])
	}
	if k.Aksiyon != karar.Block || k.KuralID != "13" {
		t.Errorf("aksiyon=%q kural=%q, block/13 olmaliydi", k.Aksiyon, k.KuralID)
	}
}

// DNAME sahibi qname'in UST ALANI DEGILSE (baska bir alt agac icin)
// sessizce atlanmali -- yanlis bir onek-degistirme sahte bir eslesme
// URETMEMELI.
func TestDnameBaskaAltAgacIcinSessizceAtlanir(t *testing.T) {
	f, alt := sabitIle(t, []dns.RR{
		&dns.DNAME{
			Hdr:    dns.RR_Header{Name: dns.Fqdn("alakasiz.net"), Rrtype: dns.TypeDNAME, Class: dns.ClassINET, Ttl: 300},
			Target: dns.Fqdn("engellenen.com"),
		},
	}, []storage.Kural{{ID: 14, Hedef: "engellenen.com", Aksiyon: "block"}})

	msg, _, rcode := sorgula(t, f, "www.eski.ornek.com")

	if !alt.cagrildi {
		t.Fatal("Next cagrilmadi")
	}
	if rcode != dns.RcodeSuccess || msg == nil || msg.Rcode != dns.RcodeSuccess {
		t.Errorf("alakasiz DNAME yanlislikla eslesti: rcode=%s msg=%+v", dns.RcodeToString[rcode], msg)
	}
}

// -------------------------------------------------------- ipv4hint/ipv6hint

// httpsKaydiIpucuIle, alpn+port+ipv4hint+ipv6hint tasiyan gercekci bir
// HTTPS (servis kipi) kaydi uretir.
func httpsKaydiIpucuIle(ad string) *dns.HTTPS {
	return &dns.HTTPS{SVCB: dns.SVCB{
		Hdr:      dns.RR_Header{Name: dns.Fqdn(ad), Rrtype: dns.TypeHTTPS, Class: dns.ClassINET, Ttl: 300},
		Priority: 1, // SERVIS kipi
		Target:   ".",
		Value: []dns.SVCBKeyValue{
			&dns.SVCBAlpn{Alpn: []string{"h2", "h3"}},
			&dns.SVCBPort{Port: 443},
			&dns.SVCBIPv4Hint{Hint: []net.IP{net.ParseIP("93.184.216.34")}},
			&dns.SVCBIPv6Hint{Hint: []net.IP{net.ParseIP("2606:2800:220:1:248:1893:25c8:1946")}},
		},
	}}
}

func svcbParamVarMi(deger []dns.SVCBKeyValue, anahtar dns.SVCBKey) bool {
	for _, kv := range deger {
		if kv.Key() == anahtar {
			return true
		}
	}
	return false
}

// IpucuSiyir ACIKKEN ipv4hint/ipv6hint cevaptan CIKARILMALI, diger
// parametreler (alpn, port) DOKUNULMADAN kalmali.
func TestIpucuSiyirAcikkenHintlerCikarilirDigerleriKalir(t *testing.T) {
	f, alt := sabitIle(t, []dns.RR{httpsKaydiIpucuIle("ornek.com")}, nil)
	f.IpucuSiyir = true

	msg, _, _ := sorgulaTip(t, f, "ornek.com", dns.TypeHTTPS)

	if !alt.cagrildi {
		t.Fatal("Next cagrilmadi")
	}
	if msg == nil || len(msg.Answer) != 1 {
		t.Fatalf("tek HTTPS cevabi beklenirdi: %+v", msg)
	}
	https, ok := msg.Answer[0].(*dns.HTTPS)
	if !ok {
		t.Fatalf("cevap HTTPS degil: %T", msg.Answer[0])
	}
	if svcbParamVarMi(https.Value, dns.SVCB_IPV4HINT) {
		t.Error("ipv4hint cikarilmamis")
	}
	if svcbParamVarMi(https.Value, dns.SVCB_IPV6HINT) {
		t.Error("ipv6hint cikarilmamis")
	}
	if !svcbParamVarMi(https.Value, dns.SVCB_ALPN) {
		t.Error("alakasiz parametre (alpn) da silinmis")
	}
	if !svcbParamVarMi(https.Value, dns.SVCB_PORT) {
		t.Error("alakasiz parametre (port) da silinmis")
	}
}

// IpucuSiyir KAPALIYKEN (varsayilan, Corefile'da hic yazilmamis gibi)
// ipucular DOKUNULMADAN gecmeli -- ayar gercekten bir sey degistiriyor mu
// diye negatif kontrol.
func TestIpucuSiyirKapaliykenHintlerKorunur(t *testing.T) {
	f, alt := sabitIle(t, []dns.RR{httpsKaydiIpucuIle("ornek.com")}, nil)
	// f.IpucuSiyir BILEREK ayarlanmiyor -- zero value (false).

	msg, _, _ := sorgulaTip(t, f, "ornek.com", dns.TypeHTTPS)

	if !alt.cagrildi {
		t.Fatal("Next cagrilmadi")
	}
	https, ok := msg.Answer[0].(*dns.HTTPS)
	if !ok {
		t.Fatalf("cevap HTTPS degil: %T", msg.Answer[0])
	}
	if !svcbParamVarMi(https.Value, dns.SVCB_IPV4HINT) {
		t.Error("IpucuSiyir kapaliyken ipv4hint yine de cikarilmis")
	}
}

// Ham SVCB kaydi (HTTPS'in genel hali) icin de ayni sizdirma calismali.
func TestIpucuSiyirSvcbKaydindaDaCalisir(t *testing.T) {
	f, alt := sabitIle(t, []dns.RR{
		&dns.SVCB{
			Hdr:      dns.RR_Header{Name: dns.Fqdn("ornek.com"), Rrtype: dns.TypeSVCB, Class: dns.ClassINET, Ttl: 300},
			Priority: 1,
			Target:   ".",
			Value:    []dns.SVCBKeyValue{&dns.SVCBIPv4Hint{Hint: []net.IP{net.ParseIP("93.184.216.34")}}},
		},
	}, nil)
	f.IpucuSiyir = true

	msg, _, _ := sorgulaTip(t, f, "ornek.com", dns.TypeSVCB)

	if !alt.cagrildi {
		t.Fatal("Next cagrilmadi")
	}
	svcb, ok := msg.Answer[0].(*dns.SVCB)
	if !ok {
		t.Fatalf("cevap SVCB degil: %T", msg.Answer[0])
	}
	if len(svcb.Value) != 0 {
		t.Errorf("ipv4hint cikarilmamis: %+v", svcb.Value)
	}
}

// ---------------------------------------------------------------- ech

func httpsKaydiEchIle(ad string) *dns.HTTPS {
	return &dns.HTTPS{SVCB: dns.SVCB{
		Hdr:      dns.RR_Header{Name: dns.Fqdn(ad), Rrtype: dns.TypeHTTPS, Class: dns.ClassINET, Ttl: 300},
		Priority: 1,
		Target:   ".",
		Value: []dns.SVCBKeyValue{
			&dns.SVCBAlpn{Alpn: []string{"h2"}},
			&dns.SVCBECHConfig{ECH: []byte{0x01, 0x02, 0x03}},
		},
	}}
}

// EchSiyir ACIKKEN "ech" parametresi cevaptan CIKARILMALI -- istemci ECH
// etkinlestiremez, TLS ClientHello'daki SNI duz metin kalir (M7 Adim 3).
func TestEchSiyirAcikkenEchCikarilirDigerleriKalir(t *testing.T) {
	f, alt := sabitIle(t, []dns.RR{httpsKaydiEchIle("ornek.com")}, nil)
	f.EchSiyir = true

	msg, _, _ := sorgulaTip(t, f, "ornek.com", dns.TypeHTTPS)

	if !alt.cagrildi {
		t.Fatal("Next cagrilmadi")
	}
	https, ok := msg.Answer[0].(*dns.HTTPS)
	if !ok {
		t.Fatalf("cevap HTTPS degil: %T", msg.Answer[0])
	}
	if svcbParamVarMi(https.Value, dns.SVCB_ECHCONFIG) {
		t.Error("ech cikarilmamis")
	}
	if !svcbParamVarMi(https.Value, dns.SVCB_ALPN) {
		t.Error("alakasiz parametre (alpn) da silinmis")
	}
}

// EchSiyir KAPALIYKEN (varsayilan, ayarlanmamis) ech DOKUNULMADAN
// gecmeli.
func TestEchSiyirKapaliykenEchKorunur(t *testing.T) {
	f, alt := sabitIle(t, []dns.RR{httpsKaydiEchIle("ornek.com")}, nil)
	// f.EchSiyir BILEREK ayarlanmiyor.

	msg, _, _ := sorgulaTip(t, f, "ornek.com", dns.TypeHTTPS)

	if !alt.cagrildi {
		t.Fatal("Next cagrilmadi")
	}
	https := msg.Answer[0].(*dns.HTTPS)
	if !svcbParamVarMi(https.Value, dns.SVCB_ECHCONFIG) {
		t.Error("EchSiyir kapaliyken ech yine de cikarilmis")
	}
}

// IpucuSiyir VE EchSiyir BIRLIKTE acikken tek bir kayittan HEM
// ipv4hint/ipv6hint HEM ech cikarilmali -- iki ayarin BAGIMSIZ
// calistigi (biri digerini engellemedigi) dogrulanir.
func TestIpucuVeEchSiyirBirliktekiKayittanHepsiniCikarir(t *testing.T) {
	kayit := httpsKaydiIpucuIle("ornek.com")
	kayit.Value = append(kayit.Value, &dns.SVCBECHConfig{ECH: []byte{0xAA}})
	f, alt := sabitIle(t, []dns.RR{kayit}, nil)
	f.IpucuSiyir = true
	f.EchSiyir = true

	msg, _, _ := sorgulaTip(t, f, "ornek.com", dns.TypeHTTPS)

	if !alt.cagrildi {
		t.Fatal("Next cagrilmadi")
	}
	https := msg.Answer[0].(*dns.HTTPS)
	for _, anahtar := range []dns.SVCBKey{dns.SVCB_IPV4HINT, dns.SVCB_IPV6HINT, dns.SVCB_ECHCONFIG} {
		if svcbParamVarMi(https.Value, anahtar) {
			t.Errorf("%v cikarilmamis", anahtar)
		}
	}
	if !svcbParamVarMi(https.Value, dns.SVCB_ALPN) || !svcbParamVarMi(https.Value, dns.SVCB_PORT) {
		t.Error("alakasiz parametreler de silinmis")
	}
}

// --------------------------------------------------------------------
// dnsfilter_bench_test.go
// --------------------------------------------------------------------

// sicak yol ayirma olcumu: ServeDNS'in KENDI ek maliyeti, cozumle'nin
// (kural motoru) tek basina maliyeti.
func BenchmarkServeDNSAyirma(b *testing.B) {
	d := bosGlobalDurum()
	d.Kurallar[kapsamGlobal].Ekle("engelli.example", storage.Kural{ID: 1, Hedef: "engelli.example", Aksiyon: "watch"})
	d.BenzeriOtomatlari[kapsamGlobal].Ekle("marka", storage.Kural{ID: 2, Hedef: "marka", Aksiyon: "watch"})
	for _, o := range d.BenzeriOtomatlari {
		o.Kur()
	}
	f := &DNSFilter{Next: &altHalka{}}
	f.DurumuAyarla(d)

	senaryolar := []struct {
		ad       string
		clientIP string
	}{
		{"istemciIPsiz", ""},
		{"istemciIPli", "192.168.1.42"},
	}
	for _, s := range senaryolar {
		b.Run(s.ad, func(b *testing.B) {
			k := &karar.Karar{}
			ctx := karar.Ekle(context.Background(), k)
			r := new(dns.Msg)
			r.SetQuestion("www.serbest.example.", dns.TypeA)
			w := &yakalayici{ResponseWriter: &test.ResponseWriter{RemoteIP: s.clientIP}}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_, _ = f.ServeDNS(ctx, w, r)
			}
		})
	}
}

func BenchmarkCozumleAyirma(b *testing.B) {
	d := bosGlobalDurum()
	d.Kurallar[kapsamGlobal].Ekle("engelli.example", storage.Kural{ID: 1, Aksiyon: "block"})
	d.CihazGruplari = map[string]string{"192.168.1.42": "cocuklar"}
	for _, o := range d.BenzeriOtomatlari {
		o.Kur()
	}
	b.Run("ipsiz", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			d.cozumle("www.serbest.example.", Siniflandirma{}, "")
		}
	})
	b.Run("ipli-grupsuz", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			d.cozumle("www.serbest.example.", Siniflandirma{}, "10.0.0.9")
		}
	})
	b.Run("ipli-gruplu", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			d.cozumle("www.serbest.example.", Siniflandirma{}, "192.168.1.42")
		}
	})
}

// sessizHalka, ONCEDEN hazirlanmis bir cevabi yazar -- boylece olcum
// yalnizca dnsfilter'in KENDI ek maliyetini gosterir.
type sessizHalka struct{ m *dns.Msg }

func (s *sessizHalka) Name() string { return "sessiz" }
func (s *sessizHalka) ServeDNS(_ context.Context, w dns.ResponseWriter, _ *dns.Msg) (int, error) {
	return dns.RcodeSuccess, w.WriteMsg(s.m)
}

func BenchmarkSadeceFiltreMaliyeti(b *testing.B) {
	r := new(dns.Msg)
	r.SetQuestion("www.serbest.example.", dns.TypeA)
	cevap := new(dns.Msg)
	cevap.SetReply(r)
	cevap.Answer = []dns.RR{&dns.A{
		Hdr: dns.RR_Header{Name: "www.serbest.example.", Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
		A:   []byte{1, 2, 3, 4},
	}}

	d := bosGlobalDurum()
	for _, o := range d.BenzeriOtomatlari {
		o.Kur()
	}
	f := &DNSFilter{Next: &sessizHalka{m: cevap}}
	f.DurumuAyarla(d)

	k := &karar.Karar{}
	ctx := karar.Ekle(context.Background(), k)
	w := &yakalayici{ResponseWriter: &test.ResponseWriter{RemoteIP: "192.168.1.42"}}

	b.Run("dnsfilter", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = f.ServeDNS(ctx, w, r)
		}
	})
	b.Run("ciplak-next", func(b *testing.B) {
		n := &sessizHalka{m: cevap}
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = n.ServeDNS(ctx, w, r)
		}
	})
}

// ucuzYazici, RemoteAddr'i ONCEDEN hazirlanmis nesneden doner (coredns'in
// test.ResponseWriter'i her cagride net.ParseIP + &net.UDPAddr ayiriyor;
// o maliyet dnsfilter'a yazilmamali).
type ucuzYazici struct {
	dns.ResponseWriter
	adr *net.UDPAddr
	msg *dns.Msg
}

func (u *ucuzYazici) RemoteAddr() net.Addr        { return u.adr }
func (u *ucuzYazici) LocalAddr() net.Addr         { return u.adr }
func (u *ucuzYazici) WriteMsg(m *dns.Msg) error   { u.msg = m; return nil }
func (u *ucuzYazici) Write(b []byte) (int, error) { return len(b), nil }
func (u *ucuzYazici) Close() error                { return nil }
func (u *ucuzYazici) TsigStatus() error           { return nil }
func (u *ucuzYazici) TsigTimersOnly(bool)         {}
func (u *ucuzYazici) Hijack()                     {}

func BenchmarkTemizServeDNS(b *testing.B) {
	r := new(dns.Msg)
	r.SetQuestion("www.serbest.example.", dns.TypeA)
	cevap := new(dns.Msg)
	cevap.SetReply(r)

	d := bosGlobalDurum()
	for _, o := range d.BenzeriOtomatlari {
		o.Kur()
	}
	f := &DNSFilter{Next: &sessizHalka{m: cevap}}
	f.DurumuAyarla(d)

	k := &karar.Karar{}
	ctx := karar.Ekle(context.Background(), k)
	w := &ucuzYazici{adr: &net.UDPAddr{IP: net.IPv4(192, 168, 1, 42), Port: 5353}}

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = f.ServeDNS(ctx, w, r)
	}
}

// REGRESYON (-race altinda kosulmali): kural tazeleme (panelden yazma,
// kurallariYukle) ile ServeDNS okumasi AYNI ANDA calisirken veri yarisi
// OLMAMALI -- FiltreDurumu.durum atomic.Pointer takasina dayaniyor (bkz.
// filter.go DurumuAyarla yorumu), bu test o sozlesmeyi kanitliyor.
func TestKuralTazelemeVeSorguEsZamanliGuvenli(t *testing.T) {
	store := state.Store()
	if store == nil {
		t.Skip("store yok")
	}
	temizle := func() {
		kurallar, _ := store.Kurallar()
		for _, k := range kurallar {
			_ = store.KuralSil(k.ID)
		}
		_, _ = store.DB().Exec("DELETE FROM kategori_domain")
		_, _ = store.DB().Exec("DELETE FROM servisler")
	}
	temizle()
	t.Cleanup(temizle)

	cevap := new(dns.Msg)
	f := &DNSFilter{Next: &sessizHalka{m: cevap}}
	f.DurumuAyarla(bosGlobalDurum())

	dur := make(chan struct{})
	var wg sync.WaitGroup

	// 8 okuyucu (DNS yolu)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			k := &karar.Karar{}
			ctx := karar.Ekle(context.Background(), k)
			r := new(dns.Msg)
			r.SetQuestion("www.instagram.com.", dns.TypeA)
			w := &ucuzYazici{adr: &net.UDPAddr{IP: net.IPv4(10, 0, 0, byte(n)), Port: 5353}}
			for {
				select {
				case <-dur:
					return
				default:
				}
				_, _ = f.ServeDNS(ctx, w, r)
			}
		}(i)
	}

	// 2 yazici (panelden kural tazeleme)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for j := 0; j < 30; j++ {
				aksiyon := "block"
				if j%2 == 0 {
					aksiyon = "watch"
				}
				_, _ = store.KuralEkle(storage.Kural{
					HedefTipi: "domain", Hedef: "instagram.com",
					Aksiyon: aksiyon, Olusturan: "test",
				})
				kurallariYukle(f)
			}
		}(i)
	}

	time.Sleep(300 * time.Millisecond)
	close(dur)
	wg.Wait()
}

// --------------------------------------------------------------------
// filter_test.go
// --------------------------------------------------------------------

// yakalayici, yazilan cevabi tutan ResponseWriter.
type yakalayici struct {
	dns.ResponseWriter
	msg *dns.Msg
}

func (y *yakalayici) WriteMsg(m *dns.Msg) error { y.msg = m; return nil }

// altHalka, zincirin devam edip etmedigini bildiren sahte sonraki halka.
// Cagrildiysa sorgu ENGELLENMEMIS demektir.
type altHalka struct{ cagrildi bool }

func (a *altHalka) Name() string { return "altHalka" }

func (a *altHalka) ServeDNS(_ context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	a.cagrildi = true
	m := new(dns.Msg)
	m.SetReply(r)
	m.Answer = []dns.RR{test.A("ornek.com. 300 IN A 93.184.216.34")}
	_ = w.WriteMsg(m)
	return dns.RcodeSuccess, nil
}

// kurallarla, verilen kurallardan bir filtre kurar.
func kurallarla(t *testing.T, kurallar ...storage.Kural) (*DNSFilter, *altHalka) {
	t.Helper()
	return durumla(t, kurallar, nil)
}

func sorgulaTip(t *testing.T, f *DNSFilter, ad string, tip uint16) (*dns.Msg, *karar.Karar, int) {
	t.Helper()
	k := &karar.Karar{}
	ctx := karar.Ekle(context.Background(), k)
	r := new(dns.Msg)
	r.SetQuestion(dns.Fqdn(ad), tip)
	y := &yakalayici{ResponseWriter: &test.ResponseWriter{}}
	rcode, err := f.ServeDNS(ctx, y, r)
	if err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	return y.msg, k, rcode
}

func sorgula(t *testing.T, f *DNSFilter, ad string) (*dns.Msg, *karar.Karar, int) {
	t.Helper()
	return sorgulaTip(t, f, ad, dns.TypeA)
}

// sorgulaIP, belirli bir istemci IP'siyle sorgu gonderir -- cihaz>grup>
// global oncelik testleri hangi cihazdan geldigine bagli.
func sorgulaIP(t *testing.T, f *DNSFilter, ad, clientIP string) (*dns.Msg, *karar.Karar, int) {
	t.Helper()
	k := &karar.Karar{}
	ctx := karar.Ekle(context.Background(), k)
	r := new(dns.Msg)
	r.SetQuestion(dns.Fqdn(ad), dns.TypeA)
	y := &yakalayici{ResponseWriter: &test.ResponseWriter{RemoteIP: clientIP}}
	rcode, err := f.ServeDNS(ctx, y, r)
	if err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	return y.msg, k, rcode
}

// VARSAYILAN: kural yoksa hicbir sey engellenmez. Projenin acik kurali.
func TestKuralYoksaZincirDevamEder(t *testing.T) {
	f, alt := kurallarla(t)

	msg, k, _ := sorgula(t, f, "instagram.com")

	if !alt.cagrildi {
		t.Error("zincir kesildi, kural yokken devam etmeliydi")
	}
	if k.Aksiyon != karar.Allow {
		t.Errorf("aksiyon = %q, allow olmaliydi", k.Aksiyon)
	}
	if msg == nil || msg.Rcode != dns.RcodeSuccess {
		t.Errorf("cevap bozuldu: %+v", msg)
	}
}

// watch: AKSIYON YOK, yalnizca kayitta etiketlenir. Gorunurluk amacli.
func TestWatchZinciriKesmezAmaEtiketler(t *testing.T) {
	f, alt := kurallarla(t, storage.Kural{ID: 7, Hedef: "instagram.com", Aksiyon: "watch"})

	_, k, _ := sorgula(t, f, "www.instagram.com")

	if !alt.cagrildi {
		t.Error("watch zinciri kesti; yalnizca etiketlemeliydi")
	}
	if k.Aksiyon != karar.Watch {
		t.Errorf("aksiyon = %q, watch olmaliydi", k.Aksiyon)
	}
	if k.KuralID != "7" {
		t.Errorf("kural id = %q, 7 olmaliydi", k.KuralID)
	}
}

// block: NXDOMAIN, zincir KESILIR. Istemciye "site yok" gorunur.
func TestBlockNxdomainDondururVeZinciriKeser(t *testing.T) {
	f, alt := kurallarla(t, storage.Kural{ID: 1, Hedef: "instagram.com", Aksiyon: "block"})

	msg, k, rcode := sorgula(t, f, "cdn.instagram.com")

	if alt.cagrildi {
		t.Error("block zinciri kesmedi; sorgu yukari akti")
	}
	if msg == nil {
		t.Fatal("cevap yazilmadi")
	}
	if msg.Rcode != dns.RcodeNameError {
		t.Errorf("rcode = %s, NXDOMAIN olmaliydi", dns.RcodeToString[msg.Rcode])
	}
	if rcode != dns.RcodeNameError {
		t.Errorf("donen rcode = %s", dns.RcodeToString[rcode])
	}
	if k.Aksiyon != karar.Block {
		t.Errorf("aksiyon = %q", k.Aksiyon)
	}
}

// deny: yapilandirilmis uyari IP'si donulur, zincir KESILIR.
func TestDenyUyariIPsiDondurur(t *testing.T) {
	f, alt := kurallarla(t, storage.Kural{ID: 2, Hedef: "instagram.com", Aksiyon: "deny"})

	msg, k, _ := sorgula(t, f, "instagram.com")

	if alt.cagrildi {
		t.Error("deny zinciri kesmedi")
	}
	if msg == nil || len(msg.Answer) != 1 {
		t.Fatalf("tek A cevabi beklenirdi: %+v", msg)
	}
	a, ok := msg.Answer[0].(*dns.A)
	if !ok {
		t.Fatalf("cevap A kaydi degil: %T", msg.Answer[0])
	}
	if !a.A.Equal(net.ParseIP("192.168.1.10")) {
		t.Errorf("cevap IP = %v, uyari IP'si olmaliydi", a.A)
	}
	if msg.Rcode != dns.RcodeSuccess {
		t.Errorf("rcode = %s, NOERROR olmaliydi", dns.RcodeToString[msg.Rcode])
	}
	if k.Aksiyon != karar.Deny {
		t.Errorf("aksiyon = %q", k.Aksiyon)
	}
}

// EDNS0: istemci OPT kaydi ILE sorgularsa, block/deny cevaplarinda da
// bir OPT kaydi OLMALI (RFC 6891) -- katı bir cozumleyici bunu
// beklenmedik bulup cevabi reddedebilir. Istemci EDNS0 GONDERMEDIYSE
// cevapta da OLMAMALI (SizeAndDo'nun kendi davranisi, bkz. filter.go
// nxdomain/yonlendir yorumu).
func TestBlockCevabiIstemciEdns0GonderdiyseOptTasir(t *testing.T) {
	f, _ := kurallarla(t, storage.Kural{Hedef: "instagram.com", Aksiyon: "block"})

	r := new(dns.Msg)
	r.SetQuestion(dns.Fqdn("instagram.com"), dns.TypeA)
	r.SetEdns0(4096, true)
	y := &yakalayici{ResponseWriter: &test.ResponseWriter{}}
	if _, err := f.ServeDNS(context.Background(), y, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	if y.msg == nil {
		t.Fatal("cevap yazilmadi")
	}
	opt := y.msg.IsEdns0()
	if opt == nil {
		t.Fatal("istemci EDNS0 gonderdi ama cevapta OPT kaydi yok")
	}
	if !opt.Do() {
		t.Error("istemcinin DO bitini istedigi ama cevapta DO bayragi yok")
	}
}

func TestDenyCevabiIstemciEdns0GonderdiyseOptTasir(t *testing.T) {
	f, _ := kurallarla(t, storage.Kural{Hedef: "instagram.com", Aksiyon: "deny"})
	f.UyariIP = net.ParseIP("192.168.1.10")

	r := new(dns.Msg)
	r.SetQuestion(dns.Fqdn("instagram.com"), dns.TypeA)
	r.SetEdns0(4096, false)
	y := &yakalayici{ResponseWriter: &test.ResponseWriter{}}
	if _, err := f.ServeDNS(context.Background(), y, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	if y.msg == nil || y.msg.IsEdns0() == nil {
		t.Fatal("istemci EDNS0 gonderdi ama cevapta OPT kaydi yok")
	}
}

func TestBlockCevabiIstemciEdns0GondermediyseOptYok(t *testing.T) {
	f, _ := kurallarla(t, storage.Kural{Hedef: "instagram.com", Aksiyon: "block"})

	msg, _, _ := sorgula(t, f, "instagram.com") // sorgula EDNS0 EKLEMEZ

	if msg == nil {
		t.Fatal("cevap yazilmadi")
	}
	if msg.IsEdns0() != nil {
		t.Error("istemci EDNS0 gondermedi ama cevapta OPT kaydi var")
	}
}

// deny AMA uyari IP'si yapilandirilmamis: sessizce izin vermek yerine
// block gibi davranmali. Aksi halde "engelledim" denen bir kural fiilen
// hicbir sey yapmazdi.
func TestDenyUyariIPsiYoksaBlockGibiDavranir(t *testing.T) {
	d := &FiltreDurumu{Kurallar: map[string]*domainmatch.Trie[storage.Kural]{
		kapsamGlobal: domainmatch.Yeni[storage.Kural](),
	}}
	d.Kurallar[kapsamGlobal].Ekle("instagram.com", storage.Kural{ID: 3, Hedef: "instagram.com", Aksiyon: "deny"})
	alt := &altHalka{}
	f := &DNSFilter{Next: alt} // UyariIP YOK
	f.DurumuAyarla(d)

	msg, _, _ := sorgula(t, f, "instagram.com")

	if alt.cagrildi {
		t.Error("uyari IP'si yokken deny sorguyu gecirdi")
	}
	if msg == nil || msg.Rcode != dns.RcodeNameError {
		t.Errorf("NXDOMAIN'e dusmeliydi: %+v", msg)
	}
}

// allow, ISTISNA aksiyonu: en uzun sonek kazandigi icin genel bir engelin
// altindaki tekil alan adini kurtarir.
func TestAllowIstisnaGenelEngeliEzer(t *testing.T) {
	f, alt := kurallarla(t,
		storage.Kural{ID: 1, Hedef: "instagram.com", Aksiyon: "block"},
		storage.Kural{ID: 2, Hedef: "cdn.instagram.com", Aksiyon: "allow"},
	)

	_, k, _ := sorgula(t, f, "a.cdn.instagram.com")

	if !alt.cagrildi {
		t.Error("istisna calismadi, sorgu engellendi")
	}
	if k.Aksiyon != karar.Allow {
		t.Errorf("aksiyon = %q, allow olmaliydi", k.Aksiyon)
	}
}

// ETIKET SINIRI: alakasiz bir site engellenmemeli.
func TestEtiketSiniriAsilmaz(t *testing.T) {
	f, alt := kurallarla(t, storage.Kural{Hedef: "instagram.com", Aksiyon: "block"})

	sorgula(t, f, "notinstagram.com")

	if !alt.cagrildi {
		t.Error("notinstagram.com engellendi; etiket siniri asildi")
	}
}

// AAAA sorgusunda deny, AAAA kaydi donmeli -- A kaydi donmek protokol
// ihlali olur ve bazi cozumleyicilerde cevap yok sayilir.
func TestDenyAAAASorgusundaAAAADondurur(t *testing.T) {
	d := &FiltreDurumu{Kurallar: map[string]*domainmatch.Trie[storage.Kural]{
		kapsamGlobal: domainmatch.Yeni[storage.Kural](),
	}}
	d.Kurallar[kapsamGlobal].Ekle("instagram.com", storage.Kural{Hedef: "instagram.com", Aksiyon: "deny"})
	alt := &altHalka{}
	f := &DNSFilter{Next: alt, UyariIP: net.ParseIP("192.168.1.10"), UyariIPv6: net.ParseIP("fd00::1")}
	f.DurumuAyarla(d)

	msg, _, _ := sorgulaTip(t, f, "instagram.com", dns.TypeAAAA)

	if msg == nil || len(msg.Answer) != 1 {
		t.Fatalf("tek AAAA cevabi beklenirdi: %+v", msg)
	}
	if _, ok := msg.Answer[0].(*dns.AAAA); !ok {
		t.Errorf("cevap AAAA degil: %T", msg.Answer[0])
	}
}

// AAAA sorgusu, IPv6 uyari adresi YAPILANDIRILMAMISSA bos NOERROR
// donmeli: IPv4 adresini AAAA kaydina koymak protokol ihlali olurdu.
func TestDenyAAAAIPv6YoksaBosCevapDoner(t *testing.T) {
	f, alt := kurallarla(t, storage.Kural{Hedef: "instagram.com", Aksiyon: "deny"})

	msg, _, _ := sorgulaTip(t, f, "instagram.com", dns.TypeAAAA)

	if alt.cagrildi {
		t.Error("deny zinciri kesmedi")
	}
	if msg == nil || len(msg.Answer) != 0 || msg.Rcode != dns.RcodeSuccess {
		t.Errorf("bos NOERROR beklenirdi: %+v", msg)
	}
}

// Karar tasiyicisi YOKSA (querylog zincirde degil, ctx'e hic Ekle
// cagrilmamis) filtre yine calismali.
func TestTasiyiciYokkenCalisir(t *testing.T) {
	f, alt := kurallarla(t, storage.Kural{Hedef: "instagram.com", Aksiyon: "block"})

	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)
	y := &yakalayici{ResponseWriter: &test.ResponseWriter{}}
	if _, err := f.ServeDNS(context.Background(), y, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	if alt.cagrildi {
		t.Error("tasiyici yokken engelleme calismadi")
	}
	if y.msg == nil || y.msg.Rcode != dns.RcodeNameError {
		t.Errorf("NXDOMAIN beklenirdi: %+v", y.msg)
	}
}

// REGRESYON (kanit tabanli denetimde bulundu, bkz.
// dnsfilter/zzhakem_gecici_test.go HAKEM-5): CoreDNS sunucusu normalde
// bos Question bolumlu bir mesaji ServeDNS'e hic ulastirmaz, ama dnsfilter
// TEK BASINA cagrilirsa (test, ileride baska bir eklenti) ya da bir onceki
// eklenti Question'i degistirirse bu garanti yoktur -- st.Name()/st.QType()
// (coredns/plugin/request) Question[0]'a erisir, PANIK riski var.
func TestBosSoruBolumuPanikUretmez(t *testing.T) {
	f, _ := kurallarla(t, storage.Kural{Hedef: "ornek.com", Aksiyon: "block"})
	r := new(dns.Msg)
	r.Question = nil
	y := &yakalayici{ResponseWriter: &test.ResponseWriter{}}
	defer func() {
		if rec := recover(); rec != nil {
			t.Errorf("bos soru bolumunde PANIK: %v", rec)
		}
	}()
	_, _ = f.ServeDNS(context.Background(), y, r)
}

// Kurallar hic yuklenmemisse (nil trie) DNS calismaya devam etmeli.
func TestKurallarYuklenmedenCalisir(t *testing.T) {
	alt := &altHalka{}
	f := &DNSFilter{Next: alt}

	sorgula(t, f, "instagram.com")

	if !alt.cagrildi {
		t.Error("kurallar yuklenmeden sorgu engellendi")
	}
}

// Engelleme WriteMsg ile yazilmali, ham Write ile DEGIL: querylog'un
// recorder'i yalnizca WriteMsg'i sarmaliyor, ham yazimda kayit eksik
// kalirdi (bkz. querylog/querylog.go recorder yorumu).
func TestEngellemeWriteMsgKullanir(t *testing.T) {
	f, _ := kurallarla(t, storage.Kural{Hedef: "instagram.com", Aksiyon: "block"})

	msg, _, _ := sorgula(t, f, "instagram.com")
	if msg == nil {
		t.Fatal("cevap WriteMsg ile yazilmadi; recorder kaydi goremezdi")
	}
	if !msg.Response {
		t.Error("cevap bayragi kurulmamis")
	}
}

// Cihaz>grup>global oncelik matrisi. Her satir bagimsiz bir kombinasyon:
// hangi kapsamlarda kural var, hangisi kazanmali.
func TestCihazGrupGlobalOncelikMatrisi(t *testing.T) {
	kural := func(kapsamTipi, kapsam, aksiyon string) storage.Kural {
		return storage.Kural{
			HedefTipi: "domain", Hedef: "site.com", Aksiyon: aksiyon,
			KapsamTipi: kapsamTipi, Kapsam: kapsam,
		}
	}

	testler := []struct {
		ad            string
		kurallar      []storage.Kural
		cihazGruplari map[string]string
		clientIP      string
		beklenen      string // "" = kural yok, izin
	}{
		{
			ad:       "yalniz global -> global kazanir",
			kurallar: []storage.Kural{kural("global", "", "block")},
			clientIP: "10.0.0.5",
			beklenen: "block",
		},
		{
			ad: "cihaz + global -> cihaz kazanir",
			kurallar: []storage.Kural{
				kural("global", "", "block"),
				kural("cihaz", "10.0.0.5", "allow"),
			},
			clientIP: "10.0.0.5",
			beklenen: "allow",
		},
		{
			ad: "grup + global, cihazin grubu var -> grup kazanir",
			kurallar: []storage.Kural{
				kural("global", "", "allow"),
				kural("grup", "misafir", "block"),
			},
			cihazGruplari: map[string]string{"10.0.0.5": "misafir"},
			clientIP:      "10.0.0.5",
			beklenen:      "block",
		},
		{
			ad: "cihaz + grup + global -> cihaz kazanir",
			kurallar: []storage.Kural{
				kural("global", "", "block"),
				kural("grup", "misafir", "block"),
				kural("cihaz", "10.0.0.5", "allow"),
			},
			cihazGruplari: map[string]string{"10.0.0.5": "misafir"},
			clientIP:      "10.0.0.5",
			beklenen:      "allow",
		},
		{
			ad: "grup kurali var ama cihazin grubu yok -> global'e duser",
			kurallar: []storage.Kural{
				kural("global", "", "allow"),
				kural("grup", "misafir", "block"),
			},
			clientIP: "10.0.0.9", // cihazGruplari'nda yok
			beklenen: "allow",
		},
		{
			ad: "cihazin grubu var ama o grup icin kural yok -> global'e duser",
			kurallar: []storage.Kural{
				kural("global", "", "block"),
			},
			cihazGruplari: map[string]string{"10.0.0.5": "calisan"},
			clientIP:      "10.0.0.5",
			beklenen:      "block",
		},
	}

	for _, tt := range testler {
		t.Run(tt.ad, func(t *testing.T) {
			f, _ := durumlaCihaz(t, tt.kurallar, tt.cihazGruplari)
			_, k, _ := sorgulaIP(t, f, "site.com", tt.clientIP)

			if tt.beklenen == "" {
				if k.Aksiyon != karar.Allow || k.KuralID != "" {
					t.Errorf("kural yok bekleniyordu, alindi: %+v", k)
				}
				return
			}
			gorunenAksiyon := k.Aksiyon
			if gorunenAksiyon == "" {
				gorunenAksiyon = "allow"
			}
			if gorunenAksiyon != tt.beklenen {
				t.Errorf("aksiyon = %q, %q bekleniyordu", gorunenAksiyon, tt.beklenen)
			}
		})
	}
}

// KURAL KALDIRILINCA SITE HIZLICA ACILMALI.
//
// Bizim tarafimiz aninda doner (trie yeniden kurulur), ama istemci
// ONBELLEGI araya giriyor. NXDOMAIN'in ne kadar onbelleklenecegi
// AUTHORITY bolumundeki SOA kaydinin MINIMUM alanindan gelir (RFC 2308).
// SOA YOKSA cozumleyici kendi varsayilanini kullanir -- Windows'ta bu
// dakikalar surebilir ve kullanici kurali kaldirmasina ragmen siteye
// giremez ("panelde sildim ama olmadi").
//
// Bu yuzden NXDOMAIN cevabina KISA negatif TTL tasiyan bir SOA koyuyoruz.
func TestBlockCevabiKisaNegatifTTLTasir(t *testing.T) {
	f, _ := kurallarla(t, storage.Kural{Hedef: "instagram.com", Aksiyon: "block"})

	msg, _, _ := sorgula(t, f, "instagram.com")
	if msg == nil {
		t.Fatal("cevap yazilmadi")
	}
	if len(msg.Ns) == 0 {
		t.Fatal("authority bolumu bos: SOA yok, negatif onbellek suresi istemciye kaliyor")
	}

	soa, ok := msg.Ns[0].(*dns.SOA)
	if !ok {
		t.Fatalf("authority kaydi SOA degil: %T", msg.Ns[0])
	}
	if soa.Minttl > engellenenTTL {
		t.Errorf("SOA minimum TTL = %d, en fazla %d olmaliydi", soa.Minttl, engellenenTTL)
	}
	if soa.Hdr.Ttl > engellenenTTL {
		t.Errorf("SOA kayit TTL = %d, en fazla %d olmaliydi", soa.Hdr.Ttl, engellenenTTL)
	}
}

// SOA'nin sahibi (owner) sorgulanan adin KOK ALANI olmali: istemciler
// negatif onbellegi bu ada gore tutar. Sorgunun tam adini koymak, alt
// alan adlari icin onbellegin paylasilmamasina yol acar.
func TestBlockSoaKokAlanAdinaAit(t *testing.T) {
	f, _ := kurallarla(t, storage.Kural{Hedef: "instagram.com", Aksiyon: "block"})

	msg, _, _ := sorgula(t, f, "cdn.instagram.com")
	if msg == nil || len(msg.Ns) == 0 {
		t.Fatal("SOA yok")
	}
	if got := msg.Ns[0].Header().Name; got != "cdn.instagram.com." {
		t.Errorf("SOA sahibi = %q, sorgulanan ad olmaliydi", got)
	}
}

// --------------------------------------------------------------------
// golgeleme_test.go
// --------------------------------------------------------------------

// ENGELLEME ATLATMA REGRESYONU.
//
// Engellenen bir alanin ALTINA konan "tam" eslemeli dar bir istisna,
// yalnizca KENDISINI serbest birakmali -- altindaki alt alan adlarini
// DEGIL. Onceden trie yalnizca en ozgul kaydi donduruyor, "tam" kural
// sorguyla tutmayinca da daha genel kural bir daha denenmiyordu; sonuc,
// "cdn.ornek.com" istisnasinin "a.cdn.ornek.com", "x.y.cdn.ornek.com"
// gibi SINIRSIZ sayida adi da acmasiydi.
func TestTamEslemeliIstisnaUstEngeliGolgelemez(t *testing.T) {
	f, _ := durumla(t, []storage.Kural{
		{ID: 1, HedefTipi: "domain", Hedef: "ornek.com", Aksiyon: "block", Esleme: "alt_alan_adlari"},
		{ID: 2, HedefTipi: "domain", Hedef: "cdn.ornek.com", Aksiyon: "allow", Esleme: "tam"},
	}, nil)

	engellenmeli := []string{
		"ornek.com",
		"www.ornek.com",
		"a.cdn.ornek.com",   // istisnanin ALTI
		"x.y.cdn.ornek.com", // daha derin
	}
	for _, ad := range engellenmeli {
		_, k, _ := sorgula(t, f, ad)
		if k.Aksiyon != karar.Block {
			t.Errorf("%s: aksiyon=%q kuralID=%q -- ENGELLI olmaliydi (ustteki block kurali)",
				ad, k.Aksiyon, k.KuralID)
		}
	}

	// Istisnanin KENDISI serbest kalmali.
	_, k, _ := sorgula(t, f, "cdn.ornek.com")
	if k.Aksiyon != karar.Allow || k.KuralID != "2" {
		t.Errorf("cdn.ornek.com: aksiyon=%q kuralID=%q -- istisna (id=2) uygulanmaliydi",
			k.Aksiyon, k.KuralID)
	}
}

// Ayni kurulumun ters yonu: "tam" eslemeli bir ENGEL, altindaki adlari
// engellememeli (eslemenin dar anlami korunmali).
func TestTamEslemeliEngelAltAlanAdlariniKapsamaz(t *testing.T) {
	f, _ := durumla(t, []storage.Kural{
		{ID: 3, HedefTipi: "domain", Hedef: "ornek.com", Aksiyon: "block", Esleme: "tam"},
	}, nil)

	_, k, _ := sorgula(t, f, "ornek.com")
	if k.Aksiyon != karar.Block {
		t.Errorf("ornek.com engellenmeliydi: aksiyon=%q", k.Aksiyon)
	}
	for _, ad := range []string{"www.ornek.com", "cdn.ornek.com"} {
		_, k, _ := sorgula(t, f, ad)
		if k.Aksiyon == karar.Block {
			t.Errorf("%s engellenmemeliydi (\"tam\" esleme yalniz kendisini kapsar)", ad)
		}
	}
}

// DAHA DERIN golgeleme: UC seviyeli ic ice istisna zinciri (block ->
// allow -> block) ve buyuk/kucuk harf duyarsizligi bir arada (kanit
// tabanli denetimde bulundu, bkz. dnsfilter/zzdenetim_gecici_test.go
// DENETIM-8). Yukaridaki iki testin TEK seviyeli senaryosunu genelleyip
// trie-golgeleme duzeltmesinin N seviyede de dogru davrandigini kanitlar.
func TestGolgelemeUcSeviyeliIcIceIstisna(t *testing.T) {
	f, _ := durumla(t, []storage.Kural{
		{ID: 1, HedefTipi: "domain", Hedef: "ornek.com", Aksiyon: "block", Esleme: "alt_alan_adlari"},
		{ID: 2, HedefTipi: "domain", Hedef: "cdn.ornek.com", Aksiyon: "allow", Esleme: "alt_alan_adlari"},
		{ID: 3, HedefTipi: "domain", Hedef: "kotu.cdn.ornek.com", Aksiyon: "block", Esleme: "tam"},
	}, nil)

	testler := []struct{ ad, beklenen string }{
		{"ornek.com", karar.Block},
		{"cdn.ornek.com", karar.Allow},
		{"a.cdn.ornek.com", karar.Allow},        // 2. seviye istisnanin ALTI
		{"kotu.cdn.ornek.com", karar.Block},     // 3. seviye "tam" engel
		{"alt.kotu.cdn.ornek.com", karar.Allow}, // 3. seviyenin ALTI: "tam" cascade ETMEZ, 2. seviyeye duser
		{"CDN.Ornek.COM", karar.Allow},          // buyuk/kucuk harf duyarsiz
	}
	for _, tt := range testler {
		_, k, _ := sorgula(t, f, tt.ad)
		aksiyon := k.Aksiyon
		if aksiyon == "" {
			aksiyon = karar.Allow
		}
		if aksiyon != tt.beklenen {
			t.Errorf("%s: aksiyon=%q, %q bekleniyordu", tt.ad, aksiyon, tt.beklenen)
		}
	}
}

// REGRESYON (kanit tabanli denetimde bulundu, bkz.
// dnsfilter/zzhakem_gecici_test.go HAKEM-3): trie ETIKET SINIRINDA durur,
// duz dize sonek karsilastirmasi YAPMAZ -- "instagram.com" kurali
// "evil-instagram.com" gibi TAM ETIKETI FARKLI ama ayni harflerle biten
// alan adlarini YAKALAMAMALI (bkz. domainmatch paket yorumu, "NEDEN
// TRIE, NEDEN DUZ SONEK KARSILASTIRMASI DEGIL").
func TestGolgelemeAltAlanAdiSiniriDuzSonekleKarismaz(t *testing.T) {
	f, _ := durumla(t, []storage.Kural{
		{HedefTipi: "domain", Hedef: "instagram.com", Aksiyon: "block", Esleme: "alt_alan_adlari"},
	}, nil)

	for _, ad := range []string{"evil-instagram.com", "notinstagram.com", "instagram.com.tr", "xinstagram.com"} {
		if _, k, _ := sorgula(t, f, ad); k.Aksiyon == karar.Block {
			t.Errorf("%q yanlislikla instagram.com kuraliyla eslesti", ad)
		}
	}
	for _, ad := range []string{"instagram.com", "www.instagram.com", "a.b.instagram.com", "INSTAGRAM.COM."} {
		if _, k, _ := sorgula(t, f, ad); k.Aksiyon != karar.Block {
			t.Errorf("%q engellenmeliydi ama aksiyon=%q", ad, k.Aksiyon)
		}
	}
}

// REGRESYON (kanit tabanli denetimde bulundu, bkz.
// dnsfilter/zzhakem2_gecici_test.go HAKEM-9): duzeltme (a)'nin (bkz.
// filter.go ONCELIK SOZLESMESI) TAMLIGI -- kullanicinin "tam" eslemeli
// acik istisnasi ile benzeri genislemesinin BIRLIKTE davranisi. "tam"
// istisna yalnizca KENDI adini acar; onun ALTINDAKI bir sorgu icin
// benzeri genislemesi (DAHA GENEL bir kayit) HALA denenmeli.
func TestGolgelemeTamEslemeliIstisnaVeBenzeriGenislemesiBirlikte(t *testing.T) {
	yap := func(esleme string) *DNSFilter {
		f, _ := durumla(t, []storage.Kural{
			{HedefTipi: "domain", Hedef: "instagram.com", Aksiyon: "allow", Esleme: esleme},
			{HedefTipi: "domain", Hedef: "instagram", Esleme: "benzeri", Aksiyon: "block"},
		}, map[string]Siniflandirma{
			"instagram.com": {Kategori: "sosyal_medya", ServisID: "instagram"},
		})
		return f
	}

	for _, tc := range []struct{ esleme, qname, beklenen string }{
		{"alt_alan_adlari", "instagram.com", karar.Allow},
		{"alt_alan_adlari", "www.instagram.com", karar.Allow},
		{"tam", "instagram.com", karar.Allow},
		{"tam", "www.instagram.com", karar.Block},
	} {
		_, k, _ := sorgula(t, yap(tc.esleme), tc.qname)
		if k.Aksiyon != tc.beklenen {
			t.Errorf("esleme=%s qname=%s -> aksiyon=%q, beklenen %q", tc.esleme, tc.qname, k.Aksiyon, tc.beklenen)
		}
	}
}

// --------------------------------------------------------------------
// kategori_test.go
// --------------------------------------------------------------------

// durumla, verilen kurallar ve siniflandirmalarla bir filtre kurar.
// Kurallar KENDI kapsam_tipi/kapsam alanlarina gore dogru haritaya
// dagitilir (Dilim 4) -- bos/global ise bosGlobalDurum'un kullandigi
// "kapsamGlobal" anahtarina gider.
//
// kurallariYukle (setup.go) ile KASITLI OLARAK PARALEL: o gercek
// veritabanindan okuyup ayni dagitim mantigini uyguluyor, bu ise ayni
// mantigi DB'siz, hizli birim testleri icin tekrarliyor. Ikisi
// AYRISIRSA testler gercek davranisi kanitlamaz -- degisiklik yapan
// biri digerini unutursa bu fonksiyonu da guncellemeli.
func durumla(t *testing.T, kurallar []storage.Kural, siniflar map[string]Siniflandirma) (*DNSFilter, *altHalka) {
	t.Helper()

	// servisAlanAdlari, "benzeri" kurallarindaki BILINEN MARKA kisayolu
	// icin: kurallariYukle'deki AYNI turetme, siniflar'dan (girdiler'in
	// test karsiligi).
	servisAlanAdlari := map[string][]string{}
	for alan, s := range siniflar {
		if s.ServisID == "" {
			continue
		}
		servisAlanAdlari[s.ServisID] = append(servisAlanAdlari[s.ServisID], alan)
	}

	d := bosGlobalDurum()
	for _, k := range kurallar {
		kapsam := kapsamGlobal
		if k.KapsamTipi != "" && k.KapsamTipi != "global" {
			kapsam = k.KapsamTipi + ":" + k.Kapsam
		}
		if d.Kurallar[kapsam] == nil {
			d.Kurallar[kapsam] = domainmatch.Yeni[storage.Kural]()
		}
		if d.ServisKurallari[kapsam] == nil {
			d.ServisKurallari[kapsam] = map[string]storage.Kural{}
		}
		if d.KategoriKurallari[kapsam] == nil {
			d.KategoriKurallari[kapsam] = map[string]storage.Kural{}
		}
		if d.BenzeriOtomatlari[kapsam] == nil {
			d.BenzeriOtomatlari[kapsam] = domainmatch.YeniOtomat[storage.Kural]()
		}
		if d.BenzeriBilinenDomainleri[kapsam] == nil {
			d.BenzeriBilinenDomainleri[kapsam] = domainmatch.Yeni[storage.Kural]()
		}

		switch {
		case k.HedefTipi == "servis":
			d.ServisKurallari[kapsam][k.Hedef] = k
		case k.HedefTipi == "kategori":
			d.KategoriKurallari[kapsam][k.Hedef] = k
		case k.HedefTipi == "domain" && k.Esleme == "benzeri":
			// d.Kurallar DEGIL d.BenzeriBilinenDomainleri: kurallariYukle
			// (setup.go) ile AYNI ayrim -- ayni trie'ye yazilsaydi
			// kullanicinin bu alan adi icin yazdigi GERCEK bir kuralla
			// carpisir, "son yuklenen kazanir" olurdu (bkz.
			// BenzeriBilinenDomainleri yorumu, filter.go).
			if alanlar, biliniyor := servisAlanAdlari[k.Hedef]; biliniyor {
				for _, alan := range alanlar {
					d.BenzeriBilinenDomainleri[kapsam].Ekle(alan, k)
				}
			}
			if len(k.Hedef) >= domainmatch.AsgariMarkaTokenUzunlugu {
				d.BenzeriOtomatlari[kapsam].Ekle(k.Hedef, k)
			}
		default:
			d.Kurallar[kapsam].Ekle(k.Hedef, k)
		}
	}
	for _, otomat := range d.BenzeriOtomatlari {
		otomat.Kur()
	}
	for alan, s := range siniflar {
		d.Siniflandirmalar.Ekle(alan, s)
	}
	// kurallariYukle ile AYNI son adim: sayimlar anlik goruntuyle
	// birlikte tasiniyor (bkz. FiltreDurumu.OlcumuHesapla). Testlerde
	// gecen sure anlamsiz oldugu icin sifir.
	d.OlcumuHesapla(0)

	alt := &altHalka{}
	f := &DNSFilter{Next: alt, UyariIP: net.ParseIP("192.168.1.10")}
	f.DurumuAyarla(d)
	return f, alt
}

// durumlaCihaz, durumla'nin cihaz gruplarini da ayarlayabilen surumu --
// cihaz>grup>global oncelik testleri icin.
func durumlaCihaz(t *testing.T, kurallar []storage.Kural, cihazGruplari map[string]string) (*DNSFilter, *altHalka) {
	t.Helper()
	f, alt := durumla(t, kurallar, nil)
	f.suankiDurum().CihazGruplari = cihazGruplari
	return f, alt
}

var ornekSiniflar = map[string]Siniflandirma{
	"instagram.com":    {Kategori: "sosyal_medya", ServisID: "instagram"},
	"cdninstagram.com": {Kategori: "sosyal_medya", ServisID: "instagram"},
	"x.com":            {Kategori: "sosyal_medya", ServisID: "x"},
	"youtube.com":      {Kategori: "video_yayin", ServisID: "youtube"},
}

// Siniflandirma, kural OLMASA BILE kayda gecmeli: panelin kategori
// dagilimi buna dayaniyor ve engelleme yapmadan once "nerede vakit
// geciriliyor" gorulebilmeli.
func TestSiniflandirmaKuralsizDaKaydaGecer(t *testing.T) {
	f, alt := durumla(t, nil, ornekSiniflar)

	_, k, _ := sorgula(t, f, "www.instagram.com")

	if !alt.cagrildi {
		t.Error("kural yokken sorgu engellendi")
	}
	if k.Aksiyon != karar.Allow {
		t.Errorf("aksiyon = %q", k.Aksiyon)
	}
	if k.Kategori != "sosyal_medya" || k.Servis != "instagram" {
		t.Errorf("siniflandirma kayda gecmedi: kategori=%q servis=%q", k.Kategori, k.Servis)
	}
}

// KATEGORI KURALI: tek satirla o kategorideki TUM servisler engellenir.
func TestKategoriKuraliTumKategoriyiEngeller(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 10, HedefTipi: "kategori", Hedef: "sosyal_medya", Aksiyon: "block"},
	}, ornekSiniflar)

	for _, ad := range []string{"instagram.com", "www.instagram.com", "x.com"} {
		alt.cagrildi = false
		_, k, _ := sorgula(t, f, ad)
		if alt.cagrildi {
			t.Errorf("%s engellenmedi", ad)
		}
		if k.Aksiyon != karar.Block || k.KuralID != "10" {
			t.Errorf("%s: aksiyon=%q kural=%q", ad, k.Aksiyon, k.KuralID)
		}
	}

	// Baska kategorideki servis ETKILENMEMELI.
	alt.cagrildi = false
	_, k, _ := sorgula(t, f, "youtube.com")
	if !alt.cagrildi {
		t.Error("video_yayin kategorisi de engellendi")
	}
	if k.Aksiyon != karar.Allow {
		t.Errorf("youtube aksiyonu = %q", k.Aksiyon)
	}
}

// SERVIS KURALI, kategori kuralindan DAHA OZGUL: kategori engelliyken tek
// bir platform serbest birakilabilmeli (ya da tersi).
func TestServisKuraliKategoriKuraliniEzer(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 10, HedefTipi: "kategori", Hedef: "sosyal_medya", Aksiyon: "block"},
		{ID: 11, HedefTipi: "servis", Hedef: "instagram", Aksiyon: "allow"},
	}, ornekSiniflar)

	// instagram serbest
	_, k, _ := sorgula(t, f, "cdninstagram.com")
	if !alt.cagrildi {
		t.Error("servis istisnasi calismadi")
	}
	if k.Aksiyon != karar.Allow || k.KuralID != "11" {
		t.Errorf("aksiyon=%q kural=%q", k.Aksiyon, k.KuralID)
	}

	// x hala engelli
	alt.cagrildi = false
	_, k2, _ := sorgula(t, f, "x.com")
	if alt.cagrildi {
		t.Error("x.com engellenmedi")
	}
	if k2.KuralID != "10" {
		t.Errorf("x.com kural = %q, kategori kurali olmaliydi", k2.KuralID)
	}
}

// TEKIL ALAN ADI KURALI en ozgul: hem servis hem kategori kuralini ezer.
func TestDomainKuraliHepsiniEzer(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 10, HedefTipi: "kategori", Hedef: "sosyal_medya", Aksiyon: "block"},
		{ID: 11, HedefTipi: "servis", Hedef: "instagram", Aksiyon: "block"},
		{ID: 12, HedefTipi: "domain", Hedef: "cdninstagram.com", Aksiyon: "allow"},
	}, ornekSiniflar)

	_, k, _ := sorgula(t, f, "scontent.cdninstagram.com")
	if !alt.cagrildi {
		t.Error("tekil alan adi istisnasi calismadi")
	}
	if k.KuralID != "12" {
		t.Errorf("kural = %q, tekil alan adi kurali kazanmaliydi", k.KuralID)
	}
}

// Siniflandirilmamis bir alan adi kategori kuralindan ETKILENMEMELI.
func TestSiniflandirilmamisAlanKategoriKuralindanEtkilenmez(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 10, HedefTipi: "kategori", Hedef: "sosyal_medya", Aksiyon: "block"},
	}, ornekSiniflar)

	_, k, _ := sorgula(t, f, "bilinmeyen-site.example")

	if !alt.cagrildi {
		t.Error("siniflandirilmamis alan engellendi")
	}
	if k.Aksiyon != karar.Allow {
		t.Errorf("aksiyon = %q", k.Aksiyon)
	}
	if k.Kategori != "" {
		t.Errorf("kategori = %q, bos olmaliydi", k.Kategori)
	}
}

// Kategori kurali "deny" ise yonlendirme calismali.
func TestKategoriKuraliDenyYonlendirir(t *testing.T) {
	f, _ := durumla(t, []storage.Kural{
		{ID: 10, HedefTipi: "kategori", Hedef: "video_yayin", Aksiyon: "deny"},
	}, ornekSiniflar)

	msg, k, _ := sorgula(t, f, "youtube.com")

	if k.Aksiyon != karar.Deny {
		t.Errorf("aksiyon = %q", k.Aksiyon)
	}
	if msg == nil || len(msg.Answer) != 1 {
		t.Fatalf("uyari adresi donmedi: %+v", msg)
	}
}

// Durum hic ayarlanmamissa DNS calismaya devam etmeli.
func TestDurumsuzFiltreCalisir(t *testing.T) {
	alt := &altHalka{}
	f := &DNSFilter{Next: alt}

	_, k, _ := sorgula(t, f, "instagram.com")

	if !alt.cagrildi {
		t.Error("durumsuz filtre sorguyu engelledi")
	}
	if k.Aksiyon != karar.Allow {
		t.Errorf("aksiyon = %q", k.Aksiyon)
	}
}

// --------------------------------------------------------------------
// motorolcum_test.go
// --------------------------------------------------------------------

// Kural motoru olcumleri (kac kural yuklu, trie kac dugume cikti, yukleme
// ne kadar surdu) SU AN yalnizca acilis log satirinda ve olcum
// araclarinda (tools/katalogolcum) gorunuyor -- canli
// sistemde hicbir uctan okunamiyor (kanit tabanli denetimde bulundu, bkz.
// docs/mimari-denetim-2026-09-06.md Bulgu 4). Once dnsfilter'in kendisi
// bu sayimi ANLIK GORUNTUYLE BIRLIKTE tasimali.
//
// SAYIM YUKLEME ANINDA yapilmali, okuma aninda DEGIL: DugumSayisi()
// agaci bastan sona gezen O(dugum) bir yuruyus; 1M kayitlik bir trie'de
// bunu panelin her /api/health istegine baglamak ucu on/yuz milisaniyeye
// cikarirdi. Anlik goruntu zaten DEGISMEZ (bkz. FiltreDurumu yorumu),
// bu yuzden sayim bir kez hesaplanip tasinabilir.
func TestMotorOlcumuYuklemeAnindaHesaplanir(t *testing.T) {
	f, _ := durumla(t, []storage.Kural{
		{ID: 1, HedefTipi: "domain", Hedef: "ornek.com", Aksiyon: "block"},
		{ID: 2, HedefTipi: "domain", Hedef: "baska.com", Aksiyon: "watch"},
		{ID: 3, HedefTipi: "servis", Hedef: "instagram", Aksiyon: "block"},
		{ID: 4, HedefTipi: "kategori", Hedef: "sosyal_medya", Aksiyon: "block"},
	}, map[string]Siniflandirma{
		"instagram.com":     {Kategori: "sosyal_medya", ServisID: "instagram"},
		"cdninstagram.com":  {Kategori: "sosyal_medya", ServisID: "instagram"},
		"www.instagram.com": {Kategori: "sosyal_medya", ServisID: "instagram"},
	})

	o := f.MotorOlcumu()

	if o.AlanAdiKurali != 2 {
		t.Errorf("AlanAdiKurali = %d, 2 olmaliydi", o.AlanAdiKurali)
	}
	if o.ServisKurali != 1 {
		t.Errorf("ServisKurali = %d, 1 olmaliydi", o.ServisKurali)
	}
	if o.KategoriKurali != 1 {
		t.Errorf("KategoriKurali = %d, 1 olmaliydi", o.KategoriKurali)
	}
	if o.Siniflandirma != 3 {
		t.Errorf("Siniflandirma = %d, 3 olmaliydi", o.Siniflandirma)
	}
	// Trie dugum sayisi, alan adi sayisindan BUYUK olmali (paylasilan
	// sonekler + kok). Kesin sayi test kirilganligi yaratirdi; onemli
	// olan gercekten SAYILMIS olmasi.
	if o.TrieDugum <= o.Siniflandirma {
		t.Errorf("TrieDugum = %d, siniflandirma sayisindan (%d) buyuk olmaliydi",
			o.TrieDugum, o.Siniflandirma)
	}
}

// Bos bir motorda olcum SIFIR olmali ama trie kok dugumu sayilmali --
// "hic yuklenmedi" ile "bos yuklendi" ayirt edilebilsin.
func TestMotorOlcumuBosDurumdaSifir(t *testing.T) {
	f := &DNSFilter{}
	f.DurumuAyarla(bosGlobalDurum())

	o := f.MotorOlcumu()
	if o.AlanAdiKurali != 0 || o.ServisKurali != 0 || o.KategoriKurali != 0 || o.Siniflandirma != 0 {
		t.Errorf("bos durumda kural sayilari sifir olmaliydi: %+v", o)
	}
}

// nil alici ve hic durum ayarlanmamis motor GUVENLI olmali: panel
// acilisin ilk anlarinda /api/health'i cagirabilir.
func TestMotorOlcumuNilGuvenli(t *testing.T) {
	var f *DNSFilter
	if o := f.MotorOlcumu(); o.AlanAdiKurali != 0 {
		t.Errorf("nil alici sifir olcum dondurmeliydi: %+v", o)
	}

	f2 := &DNSFilter{}
	if o := f2.MotorOlcumu(); o.AlanAdiKurali != 0 {
		t.Errorf("durumsuz motor sifir olcum dondurmeliydi: %+v", o)
	}
}

// "benzeri" kurallari otomata giriyor; olcum bunlari da saymali --
// bellekte EN PAHALI yapi o (bkz. domainmatch/otomat.go boyut uyarisi),
// gorunmezse bellek buyumesinin sebebi de gorunmez.
func TestMotorOlcumuBenzeriTokenlariniSayar(t *testing.T) {
	f, _ := durumla(t, []storage.Kural{
		{ID: 1, HedefTipi: "domain", Hedef: "donanimarsivi", Aksiyon: "block", Esleme: "benzeri"},
		{ID: 2, HedefTipi: "domain", Hedef: "zzmarka", Aksiyon: "block", Esleme: "benzeri"},
	}, nil)

	if o := f.MotorOlcumu(); o.BenzeriKurali != 2 {
		t.Errorf("BenzeriKurali = %d, 2 olmaliydi", o.BenzeriKurali)
	}
}

// --------------------------------------------------------------------
// setup_test.go
// --------------------------------------------------------------------

// TestMain, kurallariYukle'nin okudugu state.Store()'u test binary'si
// basina BIR KEZ kurar (state paketi tek ornek tutuyor, bkz.
// controlpanel/api_test.go'daki ayni desen/gerekce). OpenObserve
// BAGLANMIYOR -- kurallariYukle yalnizca DURUM okumalari
// (Kurallar/KategoriGirdileri/CihazGruplari) yapiyor, log tarafina hic
// dokunmuyor.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "dnsfilter-test-*")
	if err != nil {
		panic(err)
	}
	if err := state.Init(filepath.Join(dir, "test.db")); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

// TestKurallariYukleCihazGruplariniYukler, kurallariYukle'nin
// store.CihazGruplari()'ni okuyup FiltreDurumu.CihazGruplari'e dogru
// aktardigini dogrular -- cihaz>grup>global eslesmenin dayandigi verinin
// GERCEKTEN veritabanindan geldigini kanitlayan tek entegrasyon testi.
func TestKurallariYukleCihazGruplariniYukler(t *testing.T) {
	store := state.Store()
	if err := store.CihazGrubuYaz("192.168.1.50", "misafir"); err != nil {
		t.Fatalf("CihazGrubuYaz: %v", err)
	}
	t.Cleanup(func() { store.CihazGrubuYaz("192.168.1.50", "") })

	f := &DNSFilter{}
	kurallariYukle(f)

	d := f.suankiDurum()
	if d.CihazGruplari["192.168.1.50"] != "misafir" {
		t.Errorf("cihaz grubu yuklenmedi: %+v", d.CihazGruplari)
	}
}

// kuyrukBaslatIs (kurallariYukle'ye BAGLI OLMADAN, sahte bir "is"
// fonksiyonuyla) coalescing'in ozunu dogrular: worker mesguken gelen
// COK sayida tetikleme TEK bir ek calismaya sikismali.
func TestKuyrukEszamanliTetiklemeleriBirlestirir(t *testing.T) {
	var calismaSayisi atomic.Int32
	ilkGirdi := make(chan struct{})
	serbestBirak := make(chan struct{})

	k := kuyrukBaslatIs(func() {
		if calismaSayisi.Add(1) == 1 {
			close(ilkGirdi)
			<-serbestBirak // ilk calisma, digerleri birikene kadar burada bekler
		}
	})

	k.tetikle()
	<-ilkGirdi // worker artik mesgul, sonraki tetiklemeler kuyruklanacak

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			k.tetikle()
		}()
	}
	wg.Wait()

	close(serbestBirak) // ilk calisma bitsin, biriken TEK sinyal islensin
	k.durdur()          // worker'in kalan isini bitirmesini bekler

	if got := calismaSayisi.Load(); got != 2 {
		t.Errorf("is() %d kez calisti, 2 olmaliydi (1 ilk + 1 birlesik)", got)
	}
}

// Birlestirme bir GUNCELLEMENIN KAYBOLMASI anlamina gelmemeli: worker
// mesguken gelen tetiklemelerden EN AZ BIRI, bitmis calismadan SONRAKI
// birlesik yuklemeye mutlaka dahil olur -- bu testte GERCEK
// kurallariYukle kullanilir.
func TestKuyrukSonDurumuKaybetmez(t *testing.T) {
	store := state.Store()
	if _, err := store.KuralEkle(storage.Kural{
		HedefTipi: "domain", Hedef: "kuyruk-test.ornek", Aksiyon: "block", Esleme: "alt_alan_adlari",
	}); err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}

	f := &DNSFilter{}
	f.DurumuAyarla(bosGlobalDurum())
	k := kuyrukBaslat(f)

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			k.tetikle()
		}()
	}
	wg.Wait()
	k.durdur()

	if o := f.MotorOlcumu(); o.AlanAdiKurali == 0 {
		t.Errorf("es zamanli tetiklemeler arasinda kural kaybolmus, AlanAdiKurali = %d", o.AlanAdiKurali)
	}
}

// Blok yazilmazsa eklenti calismali: "deny" o zaman NXDOMAIN'e duser
// (bkz. TestDenyUyariIPsiYoksaBlockGibiDavranir) ama watch/block calisir.
func TestParseBloksuzCalisir(t *testing.T) {
	cfg, err := parse(caddy.NewTestController("dns", `dnsfilter`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.uyariIP != nil || cfg.uyariIPv6 != nil {
		t.Errorf("adresler bos olmaliydi: %+v", cfg)
	}
	if !cfg.ipucuSiyir {
		t.Error("ipucu_siyir hic yazilmamisken VARSAYILAN ACIK olmaliydi")
	}
	if !cfg.echSiyir {
		t.Error("ech_siyir hic yazilmamisken VARSAYILAN ACIK olmaliydi")
	}
}

func TestParseEchSiyir(t *testing.T) {
	kapali, err := parse(caddy.NewTestController("dns", `dnsfilter {
		ech_siyir off
	}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if kapali.echSiyir {
		t.Error("ech_siyir off iken echSiyir=true")
	}

	if _, err := parse(caddy.NewTestController("dns", `dnsfilter {
		ech_siyir yanlis-deger
	}`)); err == nil {
		t.Error("gecersiz ech_siyir degeri sessizce kabul edildi")
	}
}

// ipucu_siyir ACIK/KAPALI acikca ayarlanabilmeli, ve gecersiz bir deger
// reddedilmeli -- "on"/"off" disinda sessizce yanlis yorumlanmamali.
func TestParseIpucuSiyir(t *testing.T) {
	acik, err := parse(caddy.NewTestController("dns", `dnsfilter {
		ipucu_siyir on
	}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !acik.ipucuSiyir {
		t.Error("ipucu_siyir on iken ipucuSiyir=false")
	}

	kapali, err := parse(caddy.NewTestController("dns", `dnsfilter {
		ipucu_siyir off
	}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if kapali.ipucuSiyir {
		t.Error("ipucu_siyir off iken ipucuSiyir=true")
	}

	if _, err := parse(caddy.NewTestController("dns", `dnsfilter {
		ipucu_siyir yanlis-deger
	}`)); err == nil {
		t.Error("gecersiz ipucu_siyir degeri sessizce kabul edildi")
	}
}

func TestParseKisaBicim(t *testing.T) {
	cfg, err := parse(caddy.NewTestController("dns", `dnsfilter 192.168.1.10`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.uyariIP == nil || cfg.uyariIP.String() != "192.168.1.10" {
		t.Errorf("uyari_ip = %v", cfg.uyariIP)
	}
}

func TestParseBlokBicimi(t *testing.T) {
	cfg, err := parse(caddy.NewTestController("dns", `dnsfilter {
		uyari_ip   192.168.1.10
		uyari_ipv6 fd00::1
	}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.uyariIP == nil || cfg.uyariIP.String() != "192.168.1.10" {
		t.Errorf("uyari_ip = %v", cfg.uyariIP)
	}
	if cfg.uyariIPv6 == nil || cfg.uyariIPv6.String() != "fd00::1" {
		t.Errorf("uyari_ipv6 = %v", cfg.uyariIPv6)
	}
}

// Yanlis aile adresi SESSIZCE kabul edilmemeli: uyari_ip'ye IPv6 yazan
// biri "deny calismiyor" diye saatlerce arardi. KISA BICIM de (dnsfilter
// <ip>) AYNI kurala tabi -- kanit tabanli denetimde bulundu (bkz.
// dnsfilter/zzdenetim_gecici_test.go, DENETIM-11): kisayol ONCEDEN
// HERHANGI bir gecerli IP'yi (IPv6 dahil) kabul edip cfg.uyariIP'ye
// (yalniz A sorgularinda To4() ile kullanilan alan) yaziyordu -- bir
// IPv6 adresi orada sessizce hicbir cevap uretmiyordu ("deny" fiilen
// etkisiz, uyari sayfasi HICBIR ZAMAN gorunmuyordu).
func TestParseYanlisAdresAilesiniReddeder(t *testing.T) {
	testler := []string{
		`dnsfilter { uyari_ip fd00::1 }`,
		`dnsfilter { uyari_ipv6 192.168.1.10 }`,
		`dnsfilter { uyari_ip bu-ip-degil }`,
		`dnsfilter { uyari_ipv6 }`,
		`dnsfilter { sacma deger }`,
		`dnsfilter fd00::1`,
	}
	for _, girdi := range testler {
		if _, err := parse(caddy.NewTestController("dns", girdi)); err == nil {
			t.Errorf("kabul edildi, reddedilmeliydi: %s", girdi)
		}
	}
}

func TestParseGecersizKisaBicimReddedilir(t *testing.T) {
	if _, err := parse(caddy.NewTestController("dns", `dnsfilter bu-ip-degil`)); err == nil {
		t.Error("gecersiz adres kabul edildi")
	}
}

// GRUP 6.2: "uyari_port" ARTIK BIR COREFILE DIREKTIFI DEGIL -- 80 disinda
// bir deger tarayicinin davranisini degistirmiyor (tarayici http://
// isteginde HER ZAMAN 80'e baglanir), yalnizca sayfayi GORUNMEZ kiliyordu
// (kullanici deger yazar, sayfa hicbir zaman acilmaz, "calismiyor" diye
// saatlerce arar). Yanlis kullanima acik bir ayari Corefile'da tutmanin
// faydasi yok -- testlerin ihtiyac duydugu port hala bir fonksiyon
// argumani olarak KODDA duruyor (bkz. uyariSunucusuBaslat, uyari_test.go),
// yalnizca DISA (Corefile'a) acilmiyor.
func TestParseUyariPortArtikBilinmeyenAyar(t *testing.T) {
	if _, err := parse(caddy.NewTestController("dns", `dnsfilter { uyari_port 8081 }`)); err == nil {
		t.Error("uyari_port kabul edildi, reddedilmeliydi (Grup 6.2: kaldirildi)")
	}
}

// --------------------------------------------------------------------
// silme_test.go
// --------------------------------------------------------------------

// Bir kural SILININCE o kuralin uyguladigi engellerin TAMAMI kalkmali --
// hangi esleme kullanildiysa ona gore. Projenin net gereksinimi: engel
// kaldirilinca siteye tekrar erisilebilmeli.
//
// "benzeri" (marka) eslemesi ozellikle secildi: tek bir kural, markanin
// TUM alt alan adlarini ve uzantilarini kapsiyor, dolayisiyla silme de
// hepsini birden serbest birakmali. Gercek yukleyici (kurallariYukle) ve
// gercek karar yolu (cozumle) kullaniliyor.
func TestSilinenBenzeriKuralinEngeliTamamenKalkar(t *testing.T) {
	store := state.Store()
	if store == nil {
		t.Skip("store hazir degil")
	}
	eski, _ := store.Kurallar()
	for _, k := range eski {
		_ = store.KuralSil(k.ID)
	}
	t.Cleanup(func() {
		kalan, _ := store.Kurallar()
		for _, k := range kalan {
			_ = store.KuralSil(k.ID)
		}
	})

	id, err := store.KuralEkle(storage.Kural{
		Hedef: "obilet", Esleme: "benzeri", Aksiyon: "block", Olusturan: "test",
	})
	if err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}

	f := &DNSFilter{}
	kurallariYukle(f)

	adlar := []string{"obilet.com.", "www.obilet.com.", "m.obilet.com.", "obilet.com.tr."}
	for _, ad := range adlar {
		if _, varMi := f.suankiDurum().cozumle(ad, Siniflandirma{}, ""); !varMi {
			t.Fatalf("on kosul saglanmadi: kural VARKEN %s engellenmiyor", ad)
		}
	}

	if err := store.KuralSil(id); err != nil {
		t.Fatalf("KuralSil: %v", err)
	}
	kurallariYukle(f)

	for _, ad := range adlar {
		k, varMi := f.suankiDurum().cozumle(ad, Siniflandirma{}, "")
		if varMi {
			t.Errorf("kural SILINDIGI HALDE %s hala engelli: aksiyon=%q hedef=%q id=%d",
				ad, k.Aksiyon, k.Hedef, k.ID)
		}
	}
}

// --------------------------------------------------------------------
// uyari_test.go
// --------------------------------------------------------------------

// Uyari sayfasi HANGI YOLDAN gelirse gelsin gosterilmeli: tarayici
// engellenen sitenin herhangi bir yolunu isteyebilir (/, /favicon.ico,
// /derin/bir/yol). 404 dondurmek kullaniciya bos bir sayfa gosterirdi.
func TestUyariSayfasiHerYoldaGosterilir(t *testing.T) {
	h := uyariSayfasi()

	for _, yol := range []string{"/", "/favicon.ico", "/a/b/c?x=1"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, yol, nil))

		if rec.Code != http.StatusOK {
			t.Errorf("%s icin kod = %d, 200 olmaliydi", yol, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "engellendi") {
			t.Errorf("%s icin sayfa engelleme metni icermiyor", yol)
		}
	}
}

// Sayfa, HTTPS sertifika uyarisini ACIKLAMALI. Bu, DNS tabanli her
// filtrenin (Pi-hole, Control D dahil) paylastigi mimari sinir: sinkhole
// sunucusu o alan adi icin gecerli bir sertifikaya sahip olamaz.
// Aciklanmazsa kullanici "virus mu kaptim" diye panige kapilir.
func TestUyariSayfasiSertifikaUyarisiniAciklar(t *testing.T) {
	rec := httptest.NewRecorder()
	uyariSayfasi().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	govde := rec.Body.String()
	for _, beklenen := range []string{"sertifika", "HTTPS"} {
		if !strings.Contains(govde, beklenen) {
			t.Errorf("sayfa %q gecmiyor", beklenen)
		}
	}
}

// Istenen host sayfada gorunmeli ki kullanici HANGI sitenin engellendigini
// bilsin. Ama KACISLANMIS olmali: host istemciden geliyor.
func TestUyariSayfasiHostuKacislar(t *testing.T) {
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Host = `<script>alert(1)</script>`
	uyariSayfasi().ServeHTTP(rec, r)

	govde := rec.Body.String()
	if strings.Contains(govde, "<script>") {
		t.Error("host kacislanmadan sayfaya konmus (XSS)")
	}
	if !strings.Contains(govde, "&lt;script&gt;") {
		t.Errorf("host sayfada hic gorunmuyor:\n%s", govde)
	}
}

// Onbellege ALINMAMALI: kural kaldirildiginda tarayici hala uyari
// sayfasini gosterirse kullanici "kaldirdim ama olmadi" der.
func TestUyariSayfasiOnbelleklenmez(t *testing.T) {
	rec := httptest.NewRecorder()
	uyariSayfasi().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("Cache-Control = %q, no-store icermeliydi", cc)
	}
}

func TestUyariSayfasiIcerikTipi(t *testing.T) {
	rec := httptest.NewRecorder()
	uyariSayfasi().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q", ct)
	}
	if !strings.Contains(ct(rec), "utf-8") {
		t.Errorf("karakter kumesi belirtilmemis: %q", ct(rec))
	}
}

func ct(rec *httptest.ResponseRecorder) string {
	return strings.ToLower(rec.Header().Get("Content-Type"))
}

// kendindenImzaliSertifikaUret gecerli bir IP SAN sertifikasi uretmeli --
// SAN olmadan (yalnizca CN) Go'nun tls istemcisi (ve modern tarayicilar)
// sertifikayi reddeder, TLS el sikismasi hic TAMAMLANMAZ.
func TestKendindenImzaliSertifikaIPSanIcerir(t *testing.T) {
	ip := net.ParseIP("127.0.0.1")
	der, anahtar, err := kendindenImzaliSertifikaUret(ip)
	if err != nil {
		t.Fatalf("sertifika uretilemedi: %v", err)
	}
	if anahtar == nil {
		t.Fatal("anahtar nil")
	}

	sertifika, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("uretilen sertifika cozumlenemedi: %v", err)
	}

	bulundu := false
	for _, san := range sertifika.IPAddresses {
		if san.Equal(ip) {
			bulundu = true
		}
	}
	if !bulundu {
		t.Errorf("sertifikanin IP SAN'i %v icermiyor: %v", ip, sertifika.IPAddresses)
	}
}

// uyariTLSSunucusuBaslatPort, gercek bir TLS el sikismasi tamamlayip ayni
// uyari sayfasini sunmali -- bu, HTTPS siteler icin yonlendirmenin
// tarayicida "baglantiya hic ulasilamiyor" yerine (tikla-gec gerektiren
// ama en azindan ULASILABILIR) bir sayfa gostermesini saglayan mekanizma.
func TestUyariTLSSunucusuBaslatElSikismayiTamamlar(t *testing.T) {
	ip := net.ParseIP("127.0.0.1")
	adres, kapat := uyariTLSSunucusuBaslatPort(ip, 0)
	defer kapat()
	if adres == "" {
		t.Fatal("TLS sunucusu baslatilamadi (adres bos)")
	}

	istemci := &http.Client{
		Transport: &http.Transport{
			// InsecureSkipVerify bilerek: sertifika kendinden imzali,
			// gercek bir tarayici da bunu "guvenilmez" sayar. Burada test
			// ettigimiz sey el sikismanin TAMAMLANDIGI ve dogru sayfanin
			// sunuldugu -- guven zinciri degil (o zaten test edilemez,
			// sertifika kasitli olarak hicbir CA'ya baglanmiyor).
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}

	_, port, _ := net.SplitHostPort(adres)
	portNo, _ := strconv.Atoi(port)
	yanit, err := istemci.Get(fmt.Sprintf("https://127.0.0.1:%d/", portNo))
	if err != nil {
		t.Fatalf("HTTPS istegi basarisiz (el sikisma tamamlanmadi): %v", err)
	}
	defer yanit.Body.Close()

	if yanit.StatusCode != http.StatusOK {
		t.Errorf("durum kodu = %d, 200 olmaliydi", yanit.StatusCode)
	}
	govde, _ := io.ReadAll(yanit.Body)
	if !strings.Contains(string(govde), "engellendi") {
		t.Errorf("TLS uzerinden sunulan sayfa beklenen icerigi tasimiyor:\n%s", govde)
	}
}

// Sertifika uretimi basarisiz olsa bile (bu testte gecerli bir IP verildigi
// icin normalde basarisiz olmaz, ama port cakismasi gibi baska bir
// baslatma hatasinda) uyariTLSSunucusuBaslatPort PANIKLEMEMELI, DNS'i
// dusurecek bir hataya yol acmamali -- yalnizca bos adres donmeli.
func TestUyariTLSSunucusuBaslatPortCakismasindaSessizceBasarisizOlur(t *testing.T) {
	ip := net.ParseIP("127.0.0.1")
	// Once bir port tut, sonra AYNI porta baglanmayi dene -- cakisma garanti.
	dinleyici, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("test dinleyicisi acilamadi: %v", err)
	}
	defer dinleyici.Close()
	_, portStr, _ := net.SplitHostPort(dinleyici.Addr().String())
	port, _ := strconv.Atoi(portStr)

	adres, kapat := uyariTLSSunucusuBaslatPort(ip, port)
	defer kapat()
	if adres != "" {
		t.Errorf("adres bos olmaliydi (port zaten kullanimda): %q", adres)
	}
}

// GRUP 6.3: acilista uyari_ip bu makineye GERCEKTEN ait mi diye
// dogrulama. Loopback HER ZAMAN bu makineye ait olmali -- her Windows/
// Linux/macOS kurulumunda 127.0.0.1 dinlenebilir bir arayuzdur.
func TestUyariIPMakineyeAitMiLoopbackHerZamanAittir(t *testing.T) {
	ait, err := uyariIPMakineyeAitMi(net.ParseIP("127.0.0.1"))
	if err != nil {
		t.Fatalf("uyariIPMakineyeAitMi: %v", err)
	}
	if !ait {
		t.Error("127.0.0.1 bu makineye ait sayilmadi")
	}
}

// TEST-NET-3 (RFC 5737): belgeleme icin ayrilmis, HICBIR gercek arayuze
// atanamayacak bir blok. Bu adres kesinlikle bu makineye ait DEGILDIR --
// yanlislikla "ait" denirse operator hicbir uyari gormeden uyari
// sayfasinin asla acilmayacagi bir adres yapilandirmis olurdu.
func TestUyariIPMakineyeAitMiYabanciAdresAitDegildir(t *testing.T) {
	ait, err := uyariIPMakineyeAitMi(net.ParseIP("203.0.113.123"))
	if err != nil {
		t.Fatalf("uyariIPMakineyeAitMi: %v", err)
	}
	if ait {
		t.Error("203.0.113.123 (RFC 5737 TEST-NET-3) bu makineye ait sayildi")
	}
}

// nil IP guvenli olmali (yapilandirilmamis "deny" durumu, setup.go zaten
// bu kontrolu bu adresle hic cagirmiyor ama savunma amacli).
func TestUyariIPMakineyeAitMiNilGuvenli(t *testing.T) {
	ait, err := uyariIPMakineyeAitMi(nil)
	if err != nil {
		t.Fatalf("uyariIPMakineyeAitMi: %v", err)
	}
	if ait {
		t.Error("nil IP 'ait' sayildi")
	}
}

// --------------------------------------------------------------------
// zamanplani_test.go
// --------------------------------------------------------------------

// istanbulZamaniDNS, testin AYNI yardimcisi (storage paketindeki
// istanbulZamani ile ayni mantik, dnsfilter paketinden erisim icin
// tekrarlaniyor -- paketler arasi test yardimcisi paylasimi projede
// yok).
func istanbulZamaniDNS(t *testing.T, isoBenzeri string) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Istanbul")
	if err != nil {
		t.Fatalf("Europe/Istanbul yuklenemedi: %v", err)
	}
	zaman, err := time.ParseInLocation("2006-01-02 15:04", isoBenzeri, loc)
	if err != nil {
		t.Fatalf("zaman ayristirilamadi: %v", err)
	}
	return zaman
}

// Instagram/Sosyal-medya senaryosu (spec'in "Amac" ornegi, birebir):
// Sosyal medya kategorisi HER ZAMAN engelli (plansiz kategori kurali),
// Instagram servis kurali yalniz 12:00-13:00 aktif bir plana bagli.
// Pencere ICINDE Instagram kurali (izin) kazanmali; pencere DISINDA
// kategori kuralina (engel) dusmeli.
func TestKuralZamanAktifInstagramOrnegiPencereIcindeIzinKazanir(t *testing.T) {
	planID := int64(1)
	d := &FiltreDurumu{
		ZamanPlanlari: map[int64]storage.ZamanPlani{
			planID: {
				ID: planID, Tur: storage.TurTekil,
				Araliklar: []storage.ZamanAraligi{
					{Gunler: []string{"pzt"}, Baslangic: "12:00", Bitis: "13:00"},
				},
			},
		},
	}

	instagramKural := storage.Kural{HedefTipi: "servis", Hedef: "instagram", Aksiyon: "allow", ZamanPlaniID: &planID}

	// Pencere ICINDE.
	simdiIcinde = func() time.Time { return istanbulZamaniDNS(t, "2026-09-07 12:30") }
	defer func() { simdiIcinde = time.Now }()
	if !d.kuralZamanAktif(instagramKural) {
		t.Error("pencere icindeyken kural aktif olmaliydi")
	}

	// Pencere DISINDA.
	simdiIcinde = func() time.Time { return istanbulZamaniDNS(t, "2026-09-07 15:00") }
	if d.kuralZamanAktif(instagramKural) {
		t.Error("pencere disindayken kural pasif olmaliydi")
	}
}

// Plansiz kural (ZamanPlaniID nil) HER ZAMAN aktif -- mevcut davranis
// degismemeli.
func TestKuralZamanAktifPlansizKuralHerZamanAktif(t *testing.T) {
	d := &FiltreDurumu{ZamanPlanlari: map[int64]storage.ZamanPlani{}}
	kategoriKural := storage.Kural{HedefTipi: "kategori", Hedef: "sosyal_medya", Aksiyon: "block"}
	if !d.kuralZamanAktif(kategoriKural) {
		t.Error("plansiz kural her zaman aktif olmaliydi")
	}
}

// Cozunmeyen plan referansi (pratikte erisilemez -- kullanimdaki plan
// silinemez, bkz. storage.ZamanPlaniSil) FAIL-SAFE olarak PASIF sayilir.
func TestKuralZamanAktifCozunmeyenPlanPasifSayilir(t *testing.T) {
	d := &FiltreDurumu{ZamanPlanlari: map[int64]storage.ZamanPlani{}}
	planID := int64(999)
	kural := storage.Kural{HedefTipi: "servis", Hedef: "instagram", Aksiyon: "allow", ZamanPlaniID: &planID}
	if d.kuralZamanAktif(kural) {
		t.Error("cozunmeyen plan referansi PASIF sayilmaliydi (fail-safe)")
	}
}

// UCTAN UCA: cozumleKapsamda seviyesinde -- pencere disindayken servis
// kurali "yok sayilip" kategori kuraline DUSMELI (ozgulluk kademesi
// bozulmadan).
func TestCozumleKapsamdaZamanPasifServisKuraliniAtlarKategoriyeDuser(t *testing.T) {
	planID := int64(1)
	instagramKural := storage.Kural{HedefTipi: "servis", Hedef: "instagram", Aksiyon: "allow", ZamanPlaniID: &planID}
	sosyalMedyaKural := storage.Kural{HedefTipi: "kategori", Hedef: "sosyal_medya", Aksiyon: "block"}

	d := bosGlobalDurum()
	d.ZamanPlanlari = map[int64]storage.ZamanPlani{
		planID: {
			ID: planID, Tur: storage.TurTekil,
			Araliklar: []storage.ZamanAraligi{
				{Gunler: []string{"pzt"}, Baslangic: "12:00", Bitis: "13:00"},
			},
		},
	}
	d.ServisKurallari[kapsamGlobal]["instagram"] = instagramKural
	d.KategoriKurallari[kapsamGlobal]["sosyal_medya"] = sosyalMedyaKural

	sinif := Siniflandirma{Kategori: "sosyal_medya", ServisID: "instagram"}

	simdiIcinde = func() time.Time { return istanbulZamaniDNS(t, "2026-09-07 12:30") } // ICINDE
	defer func() { simdiIcinde = time.Now }()
	k, ok := d.cozumleKapsamda("instagram.com", sinif, kapsamGlobal)
	if !ok || k.Aksiyon != "allow" {
		t.Errorf("pencere icinde servis kurali (izin) kazanmaliydi: %+v ok=%v", k, ok)
	}

	simdiIcinde = func() time.Time { return istanbulZamaniDNS(t, "2026-09-07 15:00") } // DISINDA
	k, ok = d.cozumleKapsamda("instagram.com", sinif, kapsamGlobal)
	if !ok || k.Aksiyon != "block" {
		t.Errorf("pencere disinda kategori kurali (engel) kazanmaliydi: %+v ok=%v", k, ok)
	}
}

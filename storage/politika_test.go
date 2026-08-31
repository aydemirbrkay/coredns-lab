package storage

import (
	"strings"
	"testing"
)

func TestKuralEkleVeListele(t *testing.T) {
	s := newTestStore(t)

	id, err := s.KuralEkle(Kural{Hedef: "instagram.com", Aksiyon: "block", Olusturan: "berkay"})
	if err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}
	if id == 0 {
		t.Error("id donmedi")
	}

	kurallar, err := s.Kurallar()
	if err != nil {
		t.Fatalf("Kurallar: %v", err)
	}
	if len(kurallar) != 1 {
		t.Fatalf("%d kural dondu, 1 bekleniyordu", len(kurallar))
	}

	k := kurallar[0]
	if k.Hedef != "instagram.com" || k.Aksiyon != "block" || k.Olusturan != "berkay" {
		t.Errorf("kural yanlis: %+v", k)
	}
	// Varsayilanlar: tekil alan adi, global kapsam.
	if k.HedefTipi != "domain" || k.KapsamTipi != "global" {
		t.Errorf("varsayilanlar uygulanmadi: %+v", k)
	}
	if k.Olusturuldu.IsZero() {
		t.Error("olusturuldu bos")
	}
}

// Bos kural tablosu = HICBIR SEY ENGELLI DEGIL. Projenin acik kurali bu;
// bir regresyon burada yakalanmali.
func TestKurallarBosTabloBosDoner(t *testing.T) {
	s := newTestStore(t)
	kurallar, err := s.Kurallar()
	if err != nil {
		t.Fatalf("Kurallar: %v", err)
	}
	if len(kurallar) != 0 {
		t.Errorf("%d kural dondu, bos olmaliydi", len(kurallar))
	}
}

// Ayni hedefe ikinci kez kural konursa ustune yazilmali. Aksi halde
// panelde ayni alan adi iki satir olarak gorunur ve hangisinin gecerli
// oldugu kayit sirasina kalirdi.
func TestKuralEkleAyniHedefiGunceller(t *testing.T) {
	s := newTestStore(t)

	if _, err := s.KuralEkle(Kural{Hedef: "instagram.com", Aksiyon: "watch"}); err != nil {
		t.Fatalf("ilk ekleme: %v", err)
	}
	if _, err := s.KuralEkle(Kural{Hedef: "instagram.com", Aksiyon: "block"}); err != nil {
		t.Fatalf("ikinci ekleme: %v", err)
	}

	kurallar, _ := s.Kurallar()
	if len(kurallar) != 1 {
		t.Fatalf("%d kural var, 1 olmaliydi (ustune yazilmaliydi)", len(kurallar))
	}
	if kurallar[0].Aksiyon != "block" {
		t.Errorf("aksiyon = %q, guncellenmis olmaliydi", kurallar[0].Aksiyon)
	}
}

// Alan adi NORMALLESTIRILEREK saklanmali: kullanici "  INSTAGRAM.com. "
// yazarsa bu, "instagram.com" ile AYNI kural olmali. Aksi halde ayni site
// icin birden fazla kural olusur ve biri silindiginde digeri kalir.
func TestKuralEkleHedefiNormallestirir(t *testing.T) {
	s := newTestStore(t)

	for _, girdi := range []string{"  INSTAGRAM.com. ", "instagram.COM", "instagram.com"} {
		if _, err := s.KuralEkle(Kural{Hedef: girdi, Aksiyon: "block"}); err != nil {
			t.Fatalf("KuralEkle(%q): %v", girdi, err)
		}
	}

	kurallar, _ := s.Kurallar()
	if len(kurallar) != 1 {
		t.Fatalf("%d kural var, normallestirme sonrasi 1 olmaliydi: %+v", len(kurallar), kurallar)
	}
	if kurallar[0].Hedef != "instagram.com" {
		t.Errorf("hedef = %q, normallestirilmis olmaliydi", kurallar[0].Hedef)
	}
}

func TestKuralSil(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.KuralEkle(Kural{Hedef: "ornek.com", Aksiyon: "block"})

	if err := s.KuralSil(id); err != nil {
		t.Fatalf("KuralSil: %v", err)
	}
	kurallar, _ := s.Kurallar()
	if len(kurallar) != 0 {
		t.Errorf("kural silinmedi: %+v", kurallar)
	}
}

// Olmayan bir id silinmeye calisilirsa bunu SESSIZ gecmemeli: panel
// "silindi" der ama kural durmaya devam ederdi.
func TestKuralSilOlmayanIdHataDoner(t *testing.T) {
	s := newTestStore(t)
	if err := s.KuralSil(9999); err == nil {
		t.Error("olmayan id icin hata beklenirdi")
	}
}

// Gecersiz aksiyon veritabanina GIRMEMELI: dnsfilter bilmedigi bir
// aksiyonla karsilastiginda ne yapacagini bilemez.
func TestKuralEkleGecersizAksiyonuReddeder(t *testing.T) {
	s := newTestStore(t)
	for _, a := range []string{"", "sil", "BLOCK", "engelle"} {
		if _, err := s.KuralEkle(Kural{Hedef: "ornek.com", Aksiyon: a}); err == nil {
			t.Errorf("aksiyon %q kabul edildi, reddedilmeliydi", a)
		}
	}
}

// Bos hedef, domainmatch'te KOK dugumu isaretler ve HER sorguyu
// eslestirirdi -- tek satirlik bir hata tum internetin engellenmesi
// demek olurdu. Depo katmani bunu kabul etmemeli.
func TestKuralEkleBosHedefiReddeder(t *testing.T) {
	s := newTestStore(t)
	for _, h := range []string{"", "   ", ".", "..."} {
		if _, err := s.KuralEkle(Kural{Hedef: h, Aksiyon: "block"}); err == nil {
			t.Errorf("hedef %q kabul edildi, reddedilmeliydi", h)
		}
	}
}

// Kural surumu her DEGISIKLIKTE artmali: dnsfilter bunu izleyip trie'yi
// yeniden kuruyor.
func TestKuralSurumuDegisiklikteArtar(t *testing.T) {
	s := newTestStore(t)
	bas := s.KuralSurumu()

	id, _ := s.KuralEkle(Kural{Hedef: "a.com", Aksiyon: "block"})
	sonraEkleme := s.KuralSurumu()
	if sonraEkleme <= bas {
		t.Errorf("ekleme surumu artirmadi: %d -> %d", bas, sonraEkleme)
	}

	_ = s.KuralSil(id)
	if s.KuralSurumu() <= sonraEkleme {
		t.Errorf("silme surumu artirmadi: %d -> %d", sonraEkleme, s.KuralSurumu())
	}
}

// Cok uzun hedef reddedilmeli: alan adi sinirlari belli (RFC 1035: 253
// bayt) ve sinirsiz metin hem veritabanini hem panel gorunumunu bozar.
func TestKuralEkleCokUzunHedefiReddeder(t *testing.T) {
	s := newTestStore(t)
	uzun := strings.Repeat("a", 300) + ".com"
	if _, err := s.KuralEkle(Kural{Hedef: uzun, Aksiyon: "block"}); err == nil {
		t.Error("300+ karakterlik hedef kabul edildi")
	}
}

// Tek etiketli hedef ("com", "net", "tr") ya da bir public suffix'in
// TAMAMI ("com.tr", "co.uk") reddedilmeli: boyle bir kural o uzantiyi
// tasiyan HER alan adini kapatirdi (windowsupdate.com dahil).
func TestKuralEkleTekEtiketliHedefiReddeder(t *testing.T) {
	s := newTestStore(t)
	for _, h := range []string{"com", "net", "tr", "com.tr", "co.uk"} {
		if _, err := s.KuralEkle(Kural{Hedef: h, Aksiyon: "block"}); err == nil {
			t.Errorf("hedef %q kabul edildi, reddedilmeliydi (public suffix)", h)
		}
	}
	kurallar, _ := s.Kurallar()
	if len(kurallar) != 0 {
		t.Errorf("reddedilen hedefler kaydedilmis: %+v", kurallar)
	}
}

// Bilinmeyen ama COK etiketli bir uzanti (ornegin "twitch.qgl") public
// suffix DEGIL -- kabul edilmeli. Sadece hedefin TAMAMI bir uzanti
// oldugunda reddediliyoruz.
func TestKuralEkleBilinmeyenUzantiliCokEtiketliHedefiKabulEder(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.KuralEkle(Kural{Hedef: "twitch.qgl", Aksiyon: "block"}); err != nil {
		t.Fatalf("twitch.qgl reddedildi: %v", err)
	}
}

// Panele URL yapistirilirsa (adres cubugundan kopyala-yapistir) sema,
// kullanici bilgisi, port ve yol/sorgu/parca temizlenip yalnizca ana
// bilgisayar adi saklanmali.
func TestKuralEkleURLYapistirilinciTemizler(t *testing.T) {
	s := newTestStore(t)
	girdi := "https://user:pass@www.instagram.com:443/accounts/login?x=1#f"
	if _, err := s.KuralEkle(Kural{Hedef: girdi, Aksiyon: "block"}); err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}
	kurallar, _ := s.Kurallar()
	if len(kurallar) != 1 || kurallar[0].Hedef != "www.instagram.com" {
		t.Errorf("hedef = %+v, \"www.instagram.com\" olmaliydi", kurallar)
	}
}

// Gorunmez Unicode karakterler (sifir genislikli bosluk, BOM, kirilmaz
// bosluk) sessizce gecerli bir kurali bozardi -- "instagram.com" ile
// gorunusce ayni ama ASLA eslesmeyen bir hedef olustururdu.
func TestKuralEkleGorunmezKarakterleriTemizler(t *testing.T) {
	s := newTestStore(t)
	girdi := "instagram​.com" // sifir genislikli bosluk
	if _, err := s.KuralEkle(Kural{Hedef: girdi, Aksiyon: "block"}); err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}
	kurallar, _ := s.Kurallar()
	if len(kurallar) != 1 || kurallar[0].Hedef != "instagram.com" {
		t.Errorf("hedef = %+v, \"instagram.com\" olmaliydi", kurallar)
	}
}

// Etiket icinde gecerli bir DNS karakteri olmayan bosluk gibi karakterler
// SESSIZCE kabul edilmemeli -- boyle bir kural hicbir zaman eslesmezdi.
func TestKuralEkleGecersizKarakterIcerenHedefiReddeder(t *testing.T) {
	s := newTestStore(t)
	for _, h := range []string{"instagram .com", "insta gram.com"} {
		if _, err := s.KuralEkle(Kural{Hedef: h, Aksiyon: "block"}); err == nil {
			t.Errorf("hedef %q kabul edildi, reddedilmeliydi", h)
		}
	}
}

// Turkce (ve genel olarak IDN) alan adlari punycode'a cevrilmeli: gercek
// DNS sorgusu punycode formuyla gelir ("xn--trkiye-3ya.com"), Turkce
// harfli kural bu sorguyla HICBIR ZAMAN eslesmezdi.
func TestKuralEkleIDNAlanAdiniPunycodeCevirir(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.KuralEkle(Kural{Hedef: "türkiye.com", Aksiyon: "block"}); err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}
	kurallar, _ := s.Kurallar()
	if len(kurallar) != 1 || kurallar[0].Hedef != "xn--trkiye-3ya.com" {
		t.Errorf("hedef = %+v, punycode'a cevrilmis olmaliydi", kurallar)
	}
}

// Saf bir IP adresi alan adi degildir; boyle bir kural domainmatch
// trie'sinde hicbir DNS sorgusuyla (qname her zaman bir isimdir)
// eslesmez, sessizce ise yaramayan bir kural olusturur.
func TestKuralEkleSafIPHedefiReddeder(t *testing.T) {
	s := newTestStore(t)
	for _, h := range []string{"1.1.1.1", "8.8.8.8"} {
		if _, err := s.KuralEkle(Kural{Hedef: h, Aksiyon: "block"}); err == nil {
			t.Errorf("hedef %q kabul edildi, reddedilmeliydi", h)
		}
	}
}

// Etiket basinda/sonunda tire ya da bos etiket (art arda nokta) RFC
// 1035'e gore gecersizdir -- boyle bir hedef hicbir gercek DNS sorgusuyla
// eslesmez.
func TestKuralEkleGecersizEtiketYapisiniReddeder(t *testing.T) {
	s := newTestStore(t)
	for _, h := range []string{"-instagram.com", "instagram-.com", "a..b.com"} {
		if _, err := s.KuralEkle(Kural{Hedef: h, Aksiyon: "block"}); err == nil {
			t.Errorf("hedef %q kabul edildi, reddedilmeliydi", h)
		}
	}
}

// 63 baytlik etiket sinirini (RFC 1035) asan tek bir etiket, toplam hedef
// 253 bayt sinirinin ALTINDA kalsa bile reddedilmeli.
func TestKuralEkleAsiriUzunEtiketiReddeder(t *testing.T) {
	s := newTestStore(t)
	uzunEtiket := strings.Repeat("a", 64) + ".com" // etiket 64 bayt, sinir 63
	if _, err := s.KuralEkle(Kural{Hedef: uzunEtiket, Aksiyon: "block"}); err == nil {
		t.Error("64 baytlik etiket kabul edildi, reddedilmeliydi")
	}
}

// "benzeri" modu, hedef_tipi=domain icin UCUNCU esleme degeri: kullanici
// bir DOMAIN degil, noktasiz bir MARKA KELIMESI yazar ("instagram"). Bu
// yuzden normal alan adi ardisikligindan (URL ayiklama, IDN, public
// suffix) GECMEZ -- o denetimler bir kelime icin anlamsiz, hatta
// "instagram" gibi tek etiketli bir kelime public suffix korumasina
// takilip YANLISLIKLA reddedilirdi (bkz. TestKuralEkleTekEtiketliHedefiReddeder).
func TestKuralEkleBenzeriModuMarkaTokenKabulEder(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.KuralEkle(Kural{Hedef: "instagram", Esleme: "benzeri", Aksiyon: "block"}); err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}
	kurallar, _ := s.Kurallar()
	if len(kurallar) != 1 || kurallar[0].Hedef != "instagram" || kurallar[0].Esleme != "benzeri" {
		t.Errorf("kural = %+v, hedef=instagram esleme=benzeri olmaliydi", kurallar)
	}
}

// "benzeri" modunda NOKTA ICEREN bir hedef REDDEDILMELI: bu modun butun
// anlami noktasiz bir kelime uzerinden calismak (Aho-Corasick alt dize
// aramasi). Nokta iceren bir girdi kullanicinin yanlis modu sectigini
// gosterir -- "tumu" ya da "esittir" onerilerek reddedilir.
func TestKuralEkleBenzeriModuNoktaliHedefiReddeder(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.KuralEkle(Kural{Hedef: "instagram.com", Esleme: "benzeri", Aksiyon: "block"}); err == nil {
		t.Error("noktali hedef 'benzeri' modunda kabul edildi, reddedilmeliydi")
	}
}

// Buyuk harf ve bosluk normallestirilmeli -- diger tum hedef turleriyle
// AYNI tutarlilik beklentisi.
func TestKuralEkleBenzeriModuBuyukHarfVeBosluguNormallestirir(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.KuralEkle(Kural{Hedef: "  INSTAGRAM  ", Esleme: "benzeri", Aksiyon: "block"}); err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}
	kurallar, _ := s.Kurallar()
	if len(kurallar) != 1 || kurallar[0].Hedef != "instagram" {
		t.Errorf("hedef = %+v, \"instagram\"e normallestirilmis olmaliydi", kurallar)
	}
}

// Gecersiz karakter iceren bir "marka kelimesi" ("insta gram" ic bosluklu,
// "insta_gram" alt cizgili) reddedilmeli -- boyle bir deger hicbir gercek
// DNS etiketinde olusamaz.
func TestKuralEkleBenzeriModuGecersizKarakterIcerenTokenReddeder(t *testing.T) {
	s := newTestStore(t)
	for _, h := range []string{"insta gram", "insta_gram", "insta/gram", "insta@gram"} {
		if _, err := s.KuralEkle(Kural{Hedef: h, Esleme: "benzeri", Aksiyon: "block"}); err == nil {
			t.Errorf("hedef %q kabul edildi, reddedilmeliydi", h)
		}
	}
}

// Asgari uzunluk siniri BILINCLI OLARAK YOK (bkz. tasarim tartismasi:
// kisa markalar -- "x", "vk", "ok" -- gercek ve gecerli; risk kontrolu
// backend'de degil panelin "bu kural neleri kapatacak" onizlemesinde,
// bkz. 3.9).
func TestKuralEkleBenzeriModuTekHarfliTokenKabulEder(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.KuralEkle(Kural{Hedef: "x", Esleme: "benzeri", Aksiyon: "block"}); err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}
}

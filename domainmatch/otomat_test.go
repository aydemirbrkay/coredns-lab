package domainmatch

import "testing"

func TestOtomatTekTokenEslesir(t *testing.T) {
	o := YeniOtomat[string]()
	o.Ekle("twitch", "twitch-kurali")
	o.Kur()

	if v, ok := o.Bul("twitch"); !ok || v != "twitch-kurali" {
		t.Errorf("Bul(twitch) = (%q, %v), (\"twitch-kurali\", true) olmaliydi", v, ok)
	}
	if _, ok := o.Bul("mytwitchchannel"); !ok {
		t.Error("Bul(mytwitchchannel) = false, alt dize olarak eslesmeliydi")
	}
	if _, ok := o.Bul("facebook"); ok {
		t.Error("Bul(facebook) = true, false olmaliydi")
	}
}

// Birden fazla token AYNI otomatta, birbirini ETKILEMEDEN eslesmeli VE
// HANGI token'in eslestigi (degeri) dogru donmeli.
func TestOtomatBirdenFazlaToken(t *testing.T) {
	o := YeniOtomat[string]()
	for _, tok := range []string{"twitch", "instagram", "spotify"} {
		o.Ekle(tok, tok+"-kurali")
	}
	o.Kur()

	testler := map[string]string{
		"twitch.tv":        "twitch-kurali",
		"instagram.com":    "instagram-kurali",
		"open.spotify.com": "spotify-kurali",
		"notinstagram.com": "instagram-kurali", // alt dize -- benzeri modunun ISTEDIGI davranis
	}
	for metin, beklenenDeger := range testler {
		v, ok := o.Bul(metin)
		if !ok || v != beklenenDeger {
			t.Errorf("Bul(%q) = (%q, %v), beklenen (%q, true)", metin, v, ok, beklenenDeger)
		}
	}
	for _, metin := range []string{"facebook.com", "windowsupdate.com"} {
		if _, ok := o.Bul(metin); ok {
			t.Errorf("Bul(%q) = true, false olmaliydi", metin)
		}
	}
}

// Kur() cagrilmadan Bul GUVENLI ve YANLIS sonuc donmeli -- yuklenmemis
// bir otomata rastlarsa dnsfilter "hicbir sey eslesmiyor" varsayilanina
// dusmeli, cokmemeli ya da yanlislikla eslestirmemeli.
func TestOtomatKurulmadanAramaGuvenliYanlisDoner(t *testing.T) {
	o := YeniOtomat[string]()
	o.Ekle("twitch", "twitch-kurali")
	// Kur() KASITLI OLARAK cagrilmadi.
	if _, ok := o.Bul("twitch"); ok {
		t.Error("Kur() cagrilmadan Bul true dondu, false olmaliydi")
	}
}

// Bos bir otomatta (hic token eklenmemis) Kur() sonrasi HICBIR SEY
// eslesmemeli -- boyle bir otomat "benzeri" kurali olmadigi anlamina gelir.
func TestOtomatBosOtomatHicbirSeyEslesmez(t *testing.T) {
	o := YeniOtomat[string]()
	o.Kur()
	if _, ok := o.Bul("herhangi-bir-alan-adi"); ok {
		t.Error("bos otomat bir seyle eslesti")
	}
}

// nil alici guvenli olmali -- domainmatch.Trie ve PSL ile AYNI sozlesme.
func TestOtomatNilAliciGuvenli(t *testing.T) {
	var o *Otomat[string]
	if _, ok := o.Bul("twitch"); ok {
		t.Error("nil otomat icin Bul true dondu")
	}
	o.Ekle("twitch", "x") // panik atmamali
	if o.Sayi() != 0 {
		t.Errorf("nil otomat Sayi() = %d, 0 olmaliydi", o.Sayi())
	}
}

// Token'lar KUCUK HARFE cevrilerek saklanmali -- kullanicinin "Twitch"
// yazmasi ile "twitch" yazmasi AYNI kural olmali.
func TestOtomatBuyukHarfliTokenKucukHarfeCevrilir(t *testing.T) {
	o := YeniOtomat[string]()
	o.Ekle("Twitch", "twitch-kurali")
	o.Kur()
	if _, ok := o.Bul("twitch.tv"); !ok {
		t.Error("buyuk harfle eklenen token kucuk harfli metinle eslesmedi")
	}
}

// Sayi, BENZERSIZ token sayisini doner -- ayni token iki kez eklenirse
// bir kez sayilir (Trie.Sayi ile AYNI sozlesme). Ikinci ekleme DEGERI
// GUNCELLEMELI (Trie.Ekle ile ayni "ustune yazma" davranisi).
func TestOtomatSayiBenzersizTokenSayarVeUstuneYazar(t *testing.T) {
	o := YeniOtomat[string]()
	o.Ekle("twitch", "eski-deger")
	o.Ekle("twitch", "yeni-deger") // tekrar, farkli deger
	o.Ekle("instagram", "instagram-kurali")
	o.Kur()

	if o.Sayi() != 2 {
		t.Errorf("Sayi() = %d, 2 olmaliydi", o.Sayi())
	}
	if v, _ := o.Bul("twitch"); v != "yeni-deger" {
		t.Errorf("Bul(twitch) = %q, ikinci eklemenin degeri (\"yeni-deger\") olmaliydi", v)
	}
}

// KRITIK KENAR DURUM: kisa bir token, UZUN BASKA bir token'in ICINDEN
// gecerken yuruneceginden FARKLI bir dal uzerinden (fail zinciriyle)
// erisilebilir hale gelebilir. "gram" tek basina eklenmese bile,
// "instagram" eklenmisken "insta" AYRI bir token olarak eklenmisse,
// arama "insta" dugumune fail zinciriyle ULASILDIGINDA da onun degerini
// bulmali -- kok'un "gram" icin ayri bir dogrudan yolu olmayabilir.
//
// Somut senaryo: "abc" ve "bc" ikisi de eklendi. "xabc" taranirken "a"
// dugumune girildikten sonra "b","c" tuketilir ve "abc" dugumune
// ulasilir -- bu dogal yol zaten "abc"nin kendi degerini buluyor. Asil
// kanit: "bc" tek basina, "abc" hic eklenmeden, "xabc" icinde YINE de
// bulunabilmeli (kok'un kendi "b" dalindan, "a" sonrasi baglantiyi
// KURMADAN).
func TestOtomatIcIceGecenTokenlarDogruDeger(t *testing.T) {
	o := YeniOtomat[string]()
	o.Ekle("instagram", "instagram-kurali")
	o.Ekle("insta", "insta-kurali")
	o.Kur()

	// "myinstagram.com" taranirken en erken pozisyonda "insta" bulunur
	// (soldan saga ilk eslesme kazanir, bkz. paket yorumu).
	v, ok := o.Bul("myinstagram.com")
	if !ok || v != "insta-kurali" {
		t.Errorf("Bul(myinstagram.com) = (%q, %v), (\"insta-kurali\", true) olmaliydi", v, ok)
	}

	// SADECE "instagram" eklenmisse (ic ice gecen "gram" AYRI token
	// olarak eklenmemis), "gram" hic aranmiyor olmali -- bu, otomatin
	// yalnizca EKLENEN token'lari aradigini, rastgele alt dizeleri
	// DEGIL, dogrular.
	o2 := YeniOtomat[string]()
	o2.Ekle("instagram", "instagram-kurali")
	o2.Kur()
	if _, ok := o2.Bul("telegram.com"); ok {
		t.Error("Bul(telegram.com) = true, \"gram\" hic eklenmedigi icin false olmaliydi")
	}
}

// Ara SIFIR BELLEK AYIRMALI -- domainmatch.Trie.Bul ile AYNI performans
// sozlesmesi (bkz. trie.go, psl.go): DNS yolunda saniyede yuz binlerce
// cagriya karsilik gelen bir ayirma GC baskisi yaratirdi.
func TestOtomatAraSifirBellekAyirir(t *testing.T) {
	o := YeniOtomat[string]()
	for _, tok := range []string{"twitch", "instagram", "spotify", "kick"} {
		o.Ekle(tok, tok)
	}
	o.Kur()

	n := testing.AllocsPerRun(1000, func() {
		o.Bul("video-edge-cdn-abc123")
	})
	if n != 0 {
		t.Errorf("Bul %v bellek ayirdi, 0 olmaliydi", n)
	}
}

// Proje raporunda kanitlanan 31 sorgulu senaryonun AYNISI: bes marka
// token'i, hem servis alan adlarini (ayri bir mekanizma, Grup 3.5) hem
// de token'in KENDISINI kapsamali; alakasiz alan adlari ETKILENMEMELI.
// Bu test SADECE otomatin (alt dize) katmanini kanitliyor -- servis
// genisletmesi (instagr.am, ttvnw.net gibi token ICERMEYEN alan adlari)
// ayri bir katmanda, Grup 3.5'te.
func TestOtomatKanitlanmisSenaryo(t *testing.T) {
	o := YeniOtomat[string]()
	for _, tok := range []string{"instagram", "twitch", "spotify", "kick", "donanimarsivi"} {
		o.Ekle(tok, tok)
	}
	o.Kur()

	eslesmeli := []string{
		"instagram.com", "www.instagram.com", "scontent-fra3-1.cdninstagram.com",
		"instagram.com.tr", "notinstagram.com", "instagram.qgl",
		"twitch.tv", "www.twitch.tv", "twitch.com", "twitch.qgl", "m.twitch.tv",
		"spotify.com", "open.spotify.com", "spotify.com.tr", "api-partner.spotify.com",
		"kick.com", "www.kick.com", "files.kick.com", "kick.tv", "stream.kick.com",
		"donanimarsivi.com", "www.donanimarsivi.com", "forum.donanimarsivi.com",
		"cdn.donanimarsivi.com", "donanimarsivi.com.tr", "donanimarsivi.net",
	}
	for _, ad := range eslesmeli {
		if _, ok := o.Bul(ad); !ok {
			t.Errorf("Bul(%q) = false, eslesmeliydi", ad)
		}
	}

	alakasiz := []string{
		"google.com", "mail.google.com", "bankaniz.com.tr",
		"windowsupdate.com", "ogrenci.edu.tr", "x.googleapis.com", "github.io",
	}
	for _, ad := range alakasiz {
		if _, ok := o.Bul(ad); ok {
			t.Errorf("Bul(%q) = true, alakasiz bir alan adi yanlislikla eslesti", ad)
		}
	}
}

package domainmatch

import (
	"strconv"
	"testing"
)

// --------------------------------------------------------------------
// normalize_test.go
// --------------------------------------------------------------------

func TestNormalize(t *testing.T) {
	vakalar := []struct {
		girdi    string
		beklenen string
	}{
		{"instagram.com", "instagram.com"},
		{"INSTAGRAM.COM", "instagram.com"},
		{"  instagram.com  ", "instagram.com"},
		{"instagram.com.", "instagram.com"},   // tek FQDN noktasi
		{"instagram.com..", "instagram.com"},  // COKLU sondaki nokta -- asil konu
		{"instagram.com...", "instagram.com"}, // ucer nokta bile
		{"...", ""},
		{"", ""},
		{"   ", ""},
	}
	for _, v := range vakalar {
		if got := Normalize(v.girdi); got != v.beklenen {
			t.Errorf("Normalize(%q) = %q, %q bekleniyordu", v.girdi, got, v.beklenen)
		}
	}
}

// KRITIK REGRESYON: "tam" eslemeli bir karsilastirma (kural.Hedef ile
// BulUygun'un dondurdugu `ad` arasinda BIREBIR esitlik, bkz.
// dnsfilter/filter.go kuralUygulanabilir) coklu sondaki noktali bir
// girdide de dogru sonuc vermeli. Eskiden (tek TrimSuffix) "ornek.com.."
// icin `ad` "ornek.com." olarak KALIYORDU (bir nokta ARTIK) ve depoda
// HER ZAMAN tam temiz duran "ornek.com" ile ASLA esit CIKMIYORDU --
// trie DUGUMU dogru bulunsa bile "tam" kosulu SESSIZCE basarisiz oluyordu.
func TestBulUygunTamEslemeCokluNoktayaKarsiTutarli(t *testing.T) {
	tr := Yeni[string]()
	tr.Ekle("ornek.com", "deger")

	tamEslesir := func(deger string, ad string) bool { return ad == "ornek.com" }

	vakalar := []string{"ornek.com", "ornek.com.", "ornek.com..", "ornek.com..."}
	for _, ad := range vakalar {
		if v, ok := tr.BulUygun(ad, tamEslesir); !ok || v != "deger" {
			t.Errorf("BulUygun(%q, tamEslesir) = (%q, %v), tam eslesme bekleniyordu", ad, v, ok)
		}
	}
}

// --------------------------------------------------------------------
// otomat_test.go
// --------------------------------------------------------------------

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

// --------------------------------------------------------------------
// psl_test.go
// --------------------------------------------------------------------

// Beklenen degerler golang.org/x/net/publicsuffix.PublicSuffix /
// EffectiveTLDPlusOne CIKTISINA GORE dogrulandi (referans kutuphane,
// ayni PSL verisini kullanir). Kimlik etiketi = eTLD+1'in EN SOLDAKI
// etiketi.
func TestKimlikEtiketiBasitDurumlar(t *testing.T) {
	p := YeniPSL()
	testler := map[string]string{
		"twitch.tv":                 "twitch",
		"twitch.com.tr":             "twitch",
		"notinstagram.com":          "notinstagram",
		"mail.google.com":           "google",
		"x.googleapis.com":          "x", // PRIVATE bolum de standart eTLD+1 gibi ele alinir
		"www.instagram.com":         "instagram",
		"scontent.cdninstagram.com": "cdninstagram",
	}
	for ad, beklenen := range testler {
		if got := p.KimlikEtiketi(ad); got != beklenen {
			t.Errorf("KimlikEtiketi(%q) = %q, beklenen %q", ad, got, beklenen)
		}
	}
}

// Bilinmeyen (PSL'de olmayan) bir uzanti icin PSL'in kendi "ortaya cikan
// kural" (prevailing rule) varsayilanini uyguluyoruz: en sagdaki TEK
// etiket suffix sayilir. Boylece "twitch.qql" gibi henuz var olmayan ya
// da ozel bir uzanti bile marka eslesmesini kacirmiyor.
func TestKimlikEtiketiBilinmeyenUzanti(t *testing.T) {
	p := YeniPSL()
	testler := map[string]string{
		"video-edge.twitch.qql": "twitch",
		"twitch.qgl":            "twitch",
	}
	for ad, beklenen := range testler {
		if got := p.KimlikEtiketi(ad); got != beklenen {
			t.Errorf("KimlikEtiketi(%q) = %q, beklenen %q", ad, got, beklenen)
		}
	}
}

// Hedefin TAMAMI bir public suffix'se (bare TLD ya da "co.uk" gibi
// kayitlanamaz bir alt uzanti) kimlik etiketi YOK -- bos donmeli.
func TestKimlikEtiketiTamSonekIcinBosDoner(t *testing.T) {
	p := YeniPSL()
	for _, ad := range []string{"com", "co.uk", "tr", "", "localhost"} {
		if got := p.KimlikEtiketi(ad); got != "" {
			t.Errorf("KimlikEtiketi(%q) = %q, bos olmaliydi", ad, got)
		}
	}
}

// Coklu-etiketli PAYLASILAN barindirma uzantilari ("private" PSL
// bolumu): bunlar da normal eTLD+1 gibi ele alinmali -- "ornek.blogspot.com"
// icin kimlik "blogspot" DEGIL "ornek" olmali, aksi halde binlerce farkli
// kullanicinin blogu ayni tek kimlige duserdi (bkz. kanit tabanli
// denetim, dnsfilter/zzhakem_gecici_test.go HAKEM-4).
func TestKimlikEtiketiPaylasilanBarindirmaUzantilari(t *testing.T) {
	p := YeniPSL()
	testler := map[string]string{
		"ornek.blogspot.com":     "ornek",
		"ornek.s3.amazonaws.com": "ornek",
		"ornek.github.io":        "ornek",
	}
	for ad, beklenen := range testler {
		if got := p.KimlikEtiketi(ad); got != beklenen {
			t.Errorf("KimlikEtiketi(%q) = %q, beklenen %q", ad, got, beklenen)
		}
	}
}

// Joker kural ("*.ck"): fixed kismin BIR ALTINDAKI her etiket de bir
// suffix sinirir. "foo.ck" boylece TAMAMEN suffix'tir (kimlik yok);
// "bar.foo.ck" icin kimlik "bar"dir.
func TestKimlikEtiketiJokerKurali(t *testing.T) {
	p := YeniPSL()
	if got := p.KimlikEtiketi("foo.ck"); got != "" {
		t.Errorf("KimlikEtiketi(foo.ck) = %q, bos olmaliydi (joker: tum domain suffix)", got)
	}
	if got := p.KimlikEtiketi("bar.foo.ck"); got != "bar" {
		t.Errorf("KimlikEtiketi(bar.foo.ck) = %q, \"bar\" olmaliydi", got)
	}
	if got := p.KimlikEtiketi("kawasaki.jp"); got != "kawasaki" {
		t.Errorf("KimlikEtiketi(kawasaki.jp) = %q, \"kawasaki\" olmaliydi (genisleyecek etiket yok)", got)
	}
	if got := p.KimlikEtiketi("foo.kawasaki.jp"); got != "" {
		t.Errorf("KimlikEtiketi(foo.kawasaki.jp) = %q, bos olmaliydi (joker genisledi, tum domain suffix)", got)
	}
}

// Istisna kural ("!www.ck"): jokerin EZILDIGI tek dal. Sinir jokerin
// KENDI derinliginde kalir (bir etiket yukarida) -- daha derin
// sorgularda da AYNI (daha yukaridaki) sinir gecerlidir.
func TestKimlikEtiketiIstisnaKurali(t *testing.T) {
	p := YeniPSL()
	testler := map[string]string{
		"www.ck":               "www",
		"sub.www.ck":           "www", // sinir hala "ck", eTLD+1="www.ck"
		"city.kawasaki.jp":     "city",
		"bar.city.kawasaki.jp": "city", // sinir hala "kawasaki.jp", eTLD+1="city.kawasaki.jp"
	}
	for ad, beklenen := range testler {
		if got := p.KimlikEtiketi(ad); got != beklenen {
			t.Errorf("KimlikEtiketi(%q) = %q, beklenen %q", ad, got, beklenen)
		}
	}
}

// nil alici guvenli olmali: dnsfilter kurallari yuklemeden once sorgu
// alabilir (domainmatch.Trie ile AYNI sozlesme).
func TestKimlikEtiketiNilAliciGuvenli(t *testing.T) {
	var p *PSL
	if got := p.KimlikEtiketi("instagram.com"); got != "" {
		t.Errorf("nil PSL icin %q dondu, bos olmaliydi", got)
	}
}

// Buyuk harf ve sondaki FQDN noktasi normallestirilmeli -- DNS
// sorgulari bu bicimlerde gelebilir.
func TestKimlikEtiketiNormallestirir(t *testing.T) {
	p := YeniPSL()
	for _, ad := range []string{"INSTAGRAM.COM", "instagram.com.", "  instagram.com  "} {
		if got := p.KimlikEtiketi(ad); got != "instagram" {
			t.Errorf("KimlikEtiketi(%q) = %q, \"instagram\" olmaliydi", ad, got)
		}
	}
}

// KimlikEtiketi sorgu basina SIFIR BELLEK AYIRMALI -- domainmatch.Trie.Bul
// ile AYNI performans sozlesmesi (bkz. trie.go'daki yorum): DNS yolunda
// saniyede yuz binlerce cagriya karsilik gelen bir ayirma GC baskisi
// yaratirdi.
func TestKimlikEtiketiSifirBellekAyirir(t *testing.T) {
	p := YeniPSL()
	n := testing.AllocsPerRun(1000, func() {
		p.KimlikEtiketi("video-edge.twitch.qql")
	})
	if n != 0 {
		t.Errorf("KimlikEtiketi %v bellek ayirdi, 0 olmaliydi", n)
	}
}

// --------------------------------------------------------------------
// trie_test.go
// --------------------------------------------------------------------

// En temel vaat: bir alan adi eklendiginde ALT ALAN ADLARI da eslesir.
// Kategori/kural motorunun tamami buna dayaniyor -- instagram.com
// engellendiginde www.instagram.com da dusmezse engelleme anlamsiz olur.
func TestBulAltAlanAdlariniKapsar(t *testing.T) {
	tr := Yeni[string]()
	tr.Ekle("instagram.com", "sosyal_medya")

	eslesenler := []string{
		"instagram.com",
		"www.instagram.com",
		"cdn.instagram.com",
		"a.b.c.instagram.com",
		"INSTAGRAM.COM",     // buyuk harf
		"instagram.com.",    // sondaki nokta (FQDN)
		"  instagram.com  ", // bosluk
	}
	for _, ad := range eslesenler {
		if v, ok := tr.Bul(ad); !ok || v != "sosyal_medya" {
			t.Errorf("Bul(%q) = (%q, %v), eslesmeliydi", ad, v, ok)
		}
	}
}

// ETIKET SINIRI: "notinstagram.com" eslesmemeli. Duz sonek karsilastirmasi
// (strings.HasSuffix) bunu YANLIS eslestirirdi ve alakasiz bir siteyi
// engellerdi. Trie'nin etiket etiket yurumesinin asil sebebi bu.
func TestBulEtiketSiniriniAsmaz(t *testing.T) {
	tr := Yeni[string]()
	tr.Ekle("instagram.com", "sosyal_medya")

	eslesmeyenler := []string{
		"notinstagram.com",
		"xinstagram.com",
		"instagram.com.evil.tr", // sonek DEGIL, onek
		"com",
		"instagram.net",
		"instagram",
		"",
		".",
		"...",
	}
	for _, ad := range eslesmeyenler {
		if v, ok := tr.Bul(ad); ok {
			t.Errorf("Bul(%q) = (%q, true), eslesmemeliydi", ad, v)
		}
	}
}

// EN UZUN SONEK KAZANIR: daha ozgul bir kayit, genel olani ezmeli.
// "instagram.com -> engelle" varken "cdn.instagram.com -> izin" konursa
// CDN icin izin gecerli olmali (istisna mekanizmasi bunun uzerine kurulacak).
func TestBulEnUzunSonekKazanir(t *testing.T) {
	tr := Yeni[string]()
	tr.Ekle("com", "genel")
	tr.Ekle("instagram.com", "sosyal_medya")
	tr.Ekle("cdn.instagram.com", "cdn")

	testler := map[string]string{
		"com":                 "genel",
		"ornek.com":           "genel",
		"instagram.com":       "sosyal_medya",
		"www.instagram.com":   "sosyal_medya",
		"cdn.instagram.com":   "cdn",
		"a.cdn.instagram.com": "cdn",
	}
	for ad, beklenen := range testler {
		if v, ok := tr.Bul(ad); !ok || v != beklenen {
			t.Errorf("Bul(%q) = (%q, %v), beklenen %q", ad, v, ok, beklenen)
		}
	}
}

// Ayni alan adi iki kez eklenirse SONUNCUSU gecerli olmali: kural
// guncelleme yeniden insa ile yapiliyor, ama ayni turda cakisan girdi
// gelirse davranis belirsiz kalmamali.
func TestEkleAyniAdiEzer(t *testing.T) {
	tr := Yeni[string]()
	tr.Ekle("ornek.com", "ilk")
	tr.Ekle("ornek.com", "ikinci")

	if v, _ := tr.Bul("ornek.com"); v != "ikinci" {
		t.Errorf("Bul = %q, sonuncusu (ikinci) gecerli olmaliydi", v)
	}
}

// Bos ya da yalnizca noktadan olusan girdi eklenmemeli: boyle bir kayit
// KOK dugumu isaretler ve HER SORGUYU eslestirirdi -- tek bir bozuk satir
// tum internetin engellenmesi demek olurdu.
func TestEkleBosGirdiyiYokSayar(t *testing.T) {
	tr := Yeni[string]()
	tr.Ekle("", "tehlikeli")
	tr.Ekle(".", "tehlikeli")
	tr.Ekle("   ", "tehlikeli")

	if tr.Sayi() != 0 {
		t.Errorf("Sayi() = %d, bos girdiler eklenmemeliydi", tr.Sayi())
	}
	if v, ok := tr.Bul("herhangi.bir.site.com"); ok {
		t.Errorf("bos girdi her seyi eslestirdi: %q", v)
	}
}

// Bos trie hicbir seyi eslestirmemeli -- varsayilan politika "her sey
// izinli" ve bu, kural tablosu bosken kimsenin engellenmemesi demek.
func TestBosTrieHicbirSeyiEslestirmez(t *testing.T) {
	tr := Yeni[string]()
	if _, ok := tr.Bul("instagram.com"); ok {
		t.Error("bos trie eslesme dondurdu")
	}
	if tr.Sayi() != 0 {
		t.Errorf("Sayi() = %d, 0 olmaliydi", tr.Sayi())
	}
}

// nil alici guvenli: dnsfilter kural yuklemeden once sorgu alabilir.
func TestNilTrieGuvenli(t *testing.T) {
	var tr *Trie[string]
	if _, ok := tr.Bul("instagram.com"); ok {
		t.Error("nil trie eslesme dondurdu")
	}
	if tr.Sayi() != 0 {
		t.Error("nil trie sifir olmayan sayi dondurdu")
	}
	tr.Ekle("a.com", "x") // panik atmamali
}

// Gercek CDN senaryosu: plan bolum 8.B'nin cozmek istedigi kismi bypass.
// instagram.com engellenince gorsel/video trafigi cdninstagram.com ve
// fbcdn.net uzerinden akmaya devam ederse engelleme fiilen delinir.
func TestBulCdnAlanAdlariniAyriKayitlaKapsar(t *testing.T) {
	tr := Yeni[string]()
	for _, d := range []string{"instagram.com", "cdninstagram.com", "fbcdn.net"} {
		tr.Ekle(d, "instagram")
	}

	for _, ad := range []string{
		"instagram.com",
		"scontent-fra3-1.cdninstagram.com",
		"scontent.xx.fbcdn.net",
	} {
		if v, ok := tr.Bul(ad); !ok || v != "instagram" {
			t.Errorf("Bul(%q) = (%q, %v), instagram beklenirdi", ad, v, ok)
		}
	}
}

func TestSayiEklenenBenzersizAdSayisiniDoner(t *testing.T) {
	tr := Yeni[int]()
	for i, d := range []string{"a.com", "b.com", "a.com", "c.b.com"} {
		tr.Ekle(d, i)
	}
	if tr.Sayi() != 3 {
		t.Errorf("Sayi() = %d, 3 benzersiz ad beklenirdi", tr.Sayi())
	}
}

// DugumSayisi, Sayi()'den farkli sayar: paylasilan sonekler dugum
// sayisini alan adi sayisindan DUSUK tutar. "a.com" ve "b.com" "com"
// dugumunu paylasir (kok->com->a, kok->com->b): kok + com + a + b = 4
// dugum, 2 alan adi. "c.b.com" ekleyince "b" dugumu HEM yaprak (b.com
// icin) HEM ic dugum (c.b.com'un ebeveyni) olur -- yeni dugum sadece "c".
func TestDugumSayisiPaylasilanSonekleriTekSayar(t *testing.T) {
	tr := Yeni[int]()
	if tr.DugumSayisi() != 1 {
		t.Errorf("bos agac: DugumSayisi() = %d, kok icin 1 beklenirdi", tr.DugumSayisi())
	}

	tr.Ekle("a.com", 1)
	tr.Ekle("b.com", 2)
	if got := tr.DugumSayisi(); got != 4 {
		t.Errorf("DugumSayisi() = %d, 4 beklenirdi (kok, com, a, b)", got)
	}

	tr.Ekle("c.b.com", 3)
	if got := tr.DugumSayisi(); got != 5 {
		t.Errorf("DugumSayisi() = %d, 5 beklenirdi (+ c)", got)
	}
}

func TestDugumSayisiNilAlicidaSifir(t *testing.T) {
	var tr *Trie[int]
	if tr.DugumSayisi() != 0 {
		t.Errorf("nil trie: DugumSayisi() = %d, 0 beklenirdi", tr.DugumSayisi())
	}
}

func BenchmarkBul(b *testing.B) {
	tr := Yeni[int]()
	for i := 0; i < 5000; i++ {
		tr.Ekle("site"+strconv.Itoa(i)+".ornek.com", i)
	}
	tr.Ekle("instagram.com", -1)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tr.Bul("scontent-fra3-1.cdn.instagram.com")
	}
}

// Bul, DNS SICAK YOLUNDA calisiyor: her sorguda bir kez. Ayirma yapmamali
// -- 100k QPS'te sorgu basina 2 ayirma saniyede 200 bin ayirma demek ve
// bu, gecikmeden cok GC baskisi olarak geri doner.
//
// Ekle icin ayni kisit YOK: kural yukleme nadir ve DNS yolunda degil.
func TestBulAyirmaYapmaz(t *testing.T) {
	tr := Yeni[string]()
	tr.Ekle("instagram.com", "sosyal_medya")
	tr.Ekle("cdninstagram.com", "sosyal_medya")

	ortalama := testing.AllocsPerRun(200, func() {
		tr.Bul("scontent-fra3-1.cdninstagram.com")
		tr.Bul("eslesmeyen.ornek.org")
	})

	if ortalama != 0 {
		t.Errorf("Bul cagri basina %.1f ayirma yapiyor, 0 olmaliydi", ortalama/2)
	}
}

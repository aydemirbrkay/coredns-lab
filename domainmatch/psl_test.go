package domainmatch

import "testing"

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
	for _, ad := range []string{"com", "co.uk", "tr", ""} {
		if got := p.KimlikEtiketi(ad); got != "" {
			t.Errorf("KimlikEtiketi(%q) = %q, bos olmaliydi", ad, got)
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

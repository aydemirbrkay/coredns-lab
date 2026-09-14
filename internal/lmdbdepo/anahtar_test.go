package lmdbdepo

import (
	"sort"
	"strings"
	"testing"
)

func TestTersAnahtar(t *testing.T) {
	durumlar := []struct {
		ad      string
		beklsen string // 0x00 yerine "|" ile yaziliyor, okunabilirlik icin
	}{
		{"instagram.com", "com|instagram"},
		{"cdn.instagram.com", "com|instagram|cdn"},
		{"a.b.c.d.example.co.uk", "uk|co|example|d|c|b|a"},
		{"com", "com"},
		{"", ""},
		// Bozuk girdiler: bos etiketler ATLANMALI. domainmatch.Normalize
		// sondaki noktalari zaten kirpiyor ama aradaki cift nokta gibi
		// bozukluklar DNS-DISI yollardan (panel, ice aktarma) gelebilir.
		{"a..b", "b|a"},
		{".instagram.com", "com|instagram"},
	}
	for _, d := range durumlar {
		got, err := TersAnahtar(d.ad, nil)
		if err != nil {
			t.Errorf("TersAnahtar(%q) hata: %v", d.ad, err)
			continue
		}
		bekl := strings.ReplaceAll(d.beklsen, "|", string(rune(AyiracBayt)))
		if string(got) != bekl {
			t.Errorf("TersAnahtar(%q) = %q, beklenen %q",
				d.ad, strings.ReplaceAll(string(got), string(rune(AyiracBayt)), "|"), d.beklsen)
		}
	}
}

func TestDuzAdTersAnahtarDonusumu(t *testing.T) {
	adlar := []string{"instagram.com", "cdn.instagram.com", "a.b.c.example.co.uk", "com"}
	for _, ad := range adlar {
		k, err := TersAnahtar(ad, nil)
		if err != nil {
			t.Fatalf("TersAnahtar(%q): %v", ad, err)
		}
		if geri := DuzAd(k); geri != ad {
			t.Errorf("DuzAd(TersAnahtar(%q)) = %q, beklenen %q", ad, geri, ad)
		}
	}
}

// TestSiralamaEtiketSiniriniKoruyor, ANAHTAR FORMATININ ASIL GEREKCESI.
//
// 0x00 ayiraci sayesinde "com\0instagram" bayt siralamasinda
// "com\0instagram\0..." dizisinden ONCE gelmeli; ve "com\0instagram2"
// gibi FARKLI bir etiket, instagram'in alt alan adlarinin ARASINA
// GIRMEMELI. Nokta ayiracla bu bozulurdu.
func TestSiralamaEtiketSiniriniKoruyor(t *testing.T) {
	adlar := []string{
		"instagram.com",
		"cdn.instagram.com",
		"a.cdn.instagram.com",
		"instagram2.com",
		"notinstagram.com",
	}
	anahtarlar := make([]string, 0, len(adlar))
	for _, a := range adlar {
		k, _ := TersAnahtar(a, nil)
		anahtarlar = append(anahtarlar, string(k))
	}
	sort.Strings(anahtarlar)

	// instagram.com'un anahtari, alt alan adlarinin HEPSINDEN once
	// gelmeli VE aralarina baska bir etiket girmemeli.
	instagram, _ := TersAnahtar("instagram.com", nil)
	onek := string(instagram) + string(rune(AyiracBayt))

	basladi, bitti := -1, -1
	for i, k := range anahtarlar {
		if k == string(instagram) {
			basladi = i
		}
		if strings.HasPrefix(k, onek) {
			bitti = i
		}
	}
	if basladi == -1 || bitti == -1 {
		t.Fatal("anahtarlar bulunamadi")
	}
	// basladi ile bitti ARASINDAKI her sey instagram.com'un alt agaci olmali.
	for i := basladi + 1; i <= bitti; i++ {
		if !strings.HasPrefix(anahtarlar[i], onek) {
			t.Errorf("instagram.com alt agacinin arasina YABANCI anahtar girdi: %q",
				strings.ReplaceAll(anahtarlar[i], string(rune(AyiracBayt)), "|"))
		}
	}
}

func TestSonekAdaylari(t *testing.T) {
	var gorulen []string
	tampon := make([]byte, 0, 256)
	SonekAdaylari("a.cdn.instagram.com", tampon, func(k []byte) bool {
		gorulen = append(gorulen, DuzAd(k))
		return false // hicbirinde durma, hepsini gor
	})
	beklenen := []string{
		"a.cdn.instagram.com",
		"cdn.instagram.com",
		"instagram.com",
		"com",
	}
	if len(gorulen) != len(beklenen) {
		t.Fatalf("aday sayisi %d, beklenen %d: %v", len(gorulen), len(beklenen), gorulen)
	}
	for i := range beklenen {
		if gorulen[i] != beklenen[i] {
			t.Errorf("aday[%d] = %q, beklenen %q", i, gorulen[i], beklenen[i])
		}
	}
}

// TestSonekAdaylariIlkIsabetteDuruyor, "en uzun sonek kazanir"
// semantiginin uygulamasi: is true dondugunde yuruyus DURMALI, yoksa
// daha genel bir kayit ozgul olani EZERDI.
func TestSonekAdaylariIlkIsabetteDuruyor(t *testing.T) {
	sayac := 0
	tampon := make([]byte, 0, 256)
	SonekAdaylari("a.cdn.instagram.com", tampon, func(k []byte) bool {
		sayac++
		return DuzAd(k) == "cdn.instagram.com"
	})
	if sayac != 2 {
		t.Errorf("ilk isabette durmadi: %d aday denendi, 2 bekleniyordu", sayac)
	}
}

func TestSonekAdaylariTekEtiket(t *testing.T) {
	var gorulen []string
	SonekAdaylari("localhost", make([]byte, 0, 64), func(k []byte) bool {
		gorulen = append(gorulen, DuzAd(k))
		return false
	})
	if len(gorulen) != 1 || gorulen[0] != "localhost" {
		t.Errorf("tek etiketli ad icin adaylar: %v", gorulen)
	}
}

// TestSonekAdaylariAyirmaYapmiyor, SICAK YOL SARTI: sorgu basina
// ayirma olmamali. Tampon yeniden kullanildigi surece 0 ayirma
// beklenir.
func TestSonekAdaylariAyirmaYapmiyor(t *testing.T) {
	tampon := make([]byte, 0, 256)
	ayirma := testing.AllocsPerRun(100, func() {
		SonekAdaylari("a.cdn.instagram.com", tampon, func(k []byte) bool { return false })
	})
	if ayirma > 0 {
		t.Errorf("sorgu basina %v ayirma yapildi, 0 bekleniyordu", ayirma)
	}
}

func BenchmarkSonekAdaylari(b *testing.B) {
	tampon := make([]byte, 0, 256)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		SonekAdaylari("a.cdn.instagram.com", tampon, func(k []byte) bool { return false })
	}
}

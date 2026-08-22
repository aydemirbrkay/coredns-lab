package geoflag

import "testing"

// Bayrak emojisi, iki harfli ulke kodunun her harfini 'A' tabanindan
// Regional Indicator tabanina (U+1F1E6) kaydirarak uretilir.
//
// NOT: bu dosyada Turkce/emoji karakteri YOK, hepsi \U kacisi -- proje
// Go kaynaklarinda ASCII disi karakter tutmuyor (bkz. commit f63a7d6).
func TestCountryToFlag(t *testing.T) {
	const bilinmeyen = "\U0001F3F3\uFE0F" // beyaz bayrak

	testler := []struct {
		ad      string
		kod     string
		beklsen string
	}{
		{"turkiye", "TR", "\U0001F1F9\U0001F1F7"},
		{"abd", "US", "\U0001F1FA\U0001F1F8"},
		{"almanya", "DE", "\U0001F1E9\U0001F1EA"},
		{"kucuk harf de kabul edilir", "us", "\U0001F1FA\U0001F1F8"},
		{"bosluklar kirpilir", "  tr  ", "\U0001F1F9\U0001F1F7"},
		{"avrupa birligi gecerli iki harf", "EU", "\U0001F1EA\U0001F1FA"},

		// MaxMind'in dondurebilecegi ozel/bos degerler cokertmemeli.
		{"bos kod", "", bilinmeyen},
		{"anonim proxy A1", "A1", bilinmeyen},
		{"uydu saglayici A2", "A2", bilinmeyen},
		{"uc harf", "USA", bilinmeyen},
		{"tek harf", "T", bilinmeyen},
		{"rakam", "12", bilinmeyen},
		{"ascii disi", "\u00C7C", bilinmeyen},
		{"tire", "--", bilinmeyen},
	}

	for _, tc := range testler {
		t.Run(tc.ad, func(t *testing.T) {
			if got := CountryToFlag(tc.kod); got != tc.beklsen {
				t.Errorf("CountryToFlag(%q) = %q (% x), beklenen %q (% x)",
					tc.kod, got, got, tc.beklsen, tc.beklsen)
			}
		})
	}
}

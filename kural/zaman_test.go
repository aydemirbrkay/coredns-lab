package kural

import (
	"testing"
	"time"
)

// an, 2026-09-28 Pazartesi ile baslayan haftada gun + "SS:DD" anini
// yerel saatle kurar.
func an(t *testing.T, gun, saat string) time.Time {
	t.Helper()
	sira := map[string]int{"pzt": 0, "sal": 1, "car": 2, "per": 3, "cum": 4, "cmt": 5, "paz": 6}
	s, err := time.ParseInLocation("15:04", saat, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	return time.Date(2026, 9, 28+sira[gun], s.Hour(), s.Minute(), 0, 0, time.Local)
}

func tekPlan(t *testing.T, liste ...ZamanPlani) map[int]*ZamanPlani {
	t.Helper()
	planlar, err := planlariDerle(liste)
	if err != nil {
		t.Fatalf("planlariDerle: %v", err)
	}
	return planlar
}

func TestTekilPlanGunIci(t *testing.T) {
	z := tekPlan(t, ZamanPlani{ID: 1, Ad: "ders", Tur: TekilPlan,
		Gunler: []string{"pzt", "sal", "car", "per", "cum"}, Baslangic: "08:30", Bitis: "16:00"})[1]
	testler := []struct {
		gun, saat string
		beklenen  bool
	}{
		{"pzt", "08:30", true},
		{"pzt", "15:59", true},
		{"pzt", "16:00", false},
		{"pzt", "08:29", false},
		{"cmt", "10:00", false},
	}
	for _, tc := range testler {
		if got := z.Icerir(an(t, tc.gun, tc.saat)); got != tc.beklenen {
			t.Errorf("%s %s: Icerir = %v, beklenen %v", tc.gun, tc.saat, got, tc.beklenen)
		}
	}
}

// Spec S3.3: gun maskesi BASLANGIC gunune aittir. "Cuma 22:00-06:00"
// Cumartesi 02:00'de dogru (Cuma'nin diliminde), Cuma 02:00'de yanlis.
func TestTekilPlanGeceYarisiniAsar(t *testing.T) {
	z := tekPlan(t, ZamanPlani{ID: 1, Ad: "gece", Tur: TekilPlan,
		Gunler: []string{"cum"}, Baslangic: "22:00", Bitis: "06:00"})[1]
	testler := []struct {
		gun, saat string
		beklenen  bool
	}{
		{"cum", "23:00", true},
		{"cmt", "02:00", true},
		{"cmt", "06:00", false},
		{"cum", "02:00", false},
		{"cmt", "23:00", false},
	}
	for _, tc := range testler {
		if got := z.Icerir(an(t, tc.gun, tc.saat)); got != tc.beklenen {
			t.Errorf("%s %s: Icerir = %v, beklenen %v", tc.gun, tc.saat, got, tc.beklenen)
		}
	}
}

func TestBirlesikPlanUyeleriBirlestirir(t *testing.T) {
	planlar := tekPlan(t,
		ZamanPlani{ID: 3, Ad: "ikisi", Tur: BirlesikPlan, UyeIDler: []int{1, 2}},
		ZamanPlani{ID: 1, Ad: "sabah", Tur: TekilPlan, Gunler: []string{"pzt"}, Baslangic: "08:00", Bitis: "12:00"},
		ZamanPlani{ID: 2, Ad: "ogle", Tur: TekilPlan, Gunler: []string{"sal"}, Baslangic: "13:00", Bitis: "14:00"},
	)
	z := planlar[3]
	if !z.Icerir(an(t, "pzt", "09:00")) || !z.Icerir(an(t, "sal", "13:30")) {
		t.Error("birlesik plan uyelerinin dilimlerini kapsamali")
	}
	if z.Icerir(an(t, "sal", "09:00")) {
		t.Error("hicbir uyenin kapsamadigi an icerilmemeli")
	}
}

func TestPlanlariDerleHatalar(t *testing.T) {
	tekil := func(ad string, gunler []string, bas, bit string) ZamanPlani {
		return ZamanPlani{ID: 1, Ad: ad, Tur: TekilPlan, Gunler: gunler, Baslangic: bas, Bitis: bit}
	}
	testler := map[string][]ZamanPlani{
		"id sifir":              {{ID: 0, Ad: "a", Tur: TekilPlan, Gunler: []string{"pzt"}, Baslangic: "01:00", Bitis: "02:00"}},
		"ad bos":                {tekil(" ", []string{"pzt"}, "01:00", "02:00")},
		"tekrar id":             {tekil("a", []string{"pzt"}, "01:00", "02:00"), tekil("b", []string{"pzt"}, "01:00", "02:00")},
		"bilinmeyen tur":        {{ID: 1, Ad: "a", Tur: "haftalik"}},
		"bilinmeyen gun":        {tekil("a", []string{"pazartesi"}, "01:00", "02:00")},
		"gecersiz saat":         {tekil("a", []string{"pzt"}, "25:00", "02:00")},
		"tek haneli saat":       {tekil("a", []string{"pzt"}, "8:30", "09:00")},
		"bas bit esit":          {tekil("a", []string{"pzt"}, "09:00", "09:00")},
		"birlesik uyesiz":       {{ID: 1, Ad: "a", Tur: BirlesikPlan}},
		"uye bulunamadi":        {{ID: 1, Ad: "a", Tur: BirlesikPlan, UyeIDler: []int{9}}},
		"birlesik uye birlesik": {{ID: 1, Ad: "a", Tur: BirlesikPlan, UyeIDler: []int{2}}, {ID: 2, Ad: "b", Tur: BirlesikPlan, UyeIDler: []int{1}}},
	}
	for ad, liste := range testler {
		if _, err := planlariDerle(liste); err == nil {
			t.Errorf("%s: hata bekleniyordu", ad)
		}
	}
}

// Gunsuz plan (Gunler bos/nil) REDDEDILMEZ, spec S11'e gore kabul edilir
// ve HER ZAMAN false doner -- eskiden yukleme aninda hata verip tum
// profili dusuruyordu (bulgu 1a-10).
func TestPlanlariDerleGunsuzPlanKabulEdilirHerZamanFalse(t *testing.T) {
	planlar, err := planlariDerle([]ZamanPlani{
		{ID: 1, Ad: "gunsuz", Tur: TekilPlan, Gunler: nil, Baslangic: "08:00", Bitis: "17:00"},
	})
	if err != nil {
		t.Fatalf("gunsuz plan kabul edilmeliydi, gelen hata: %v", err)
	}
	z := planlar[1]
	for _, gun := range []string{"pzt", "sal", "car", "per", "cum", "cmt", "paz"} {
		if z.Icerir(an(t, gun, "09:00")) {
			t.Fatalf("gunsuz plan %s 09:00'da bile false donmeliydi", gun)
		}
	}
}

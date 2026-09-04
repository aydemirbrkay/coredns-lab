package storage

import (
	"testing"
	"time"
)

func istanbulZamani(t *testing.T, isoBenzeri string) time.Time {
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

func TestZamanAraligiAktifMiGunVeSaatEslesmeli(t *testing.T) {
	// 2026-09-07 Pazartesi.
	a := ZamanAraligi{Gunler: []string{"pzt", "sal"}, Baslangic: "12:00", Bitis: "13:00"}

	testler := []struct {
		ad    string
		zaman string
		aktif bool
	}{
		{"pazartesi 12:30 - aralik icinde", "2026-09-07 12:30", true},
		{"pazartesi 11:59 - aralik oncesi", "2026-09-07 11:59", false},
		{"pazartesi 13:00 - bitis HARIC", "2026-09-07 13:00", false},
		{"cuma 12:30 - gun listede yok", "2026-09-11 12:30", false},
	}
	for _, tt := range testler {
		t.Run(tt.ad, func(t *testing.T) {
			got := a.aktifMi(istanbulZamani(t, tt.zaman))
			if got != tt.aktif {
				t.Errorf("aktifMi(%s) = %v, %v bekleniyordu", tt.zaman, got, tt.aktif)
			}
		})
	}
}

// Gece yarisini saran araliklar: baslangic > bitis. Gun listesi, araligin
// BASLADIGI gune gore kontrol edilir -- ertesi gunun erken saatleri de
// (sonraki takvim gunune "cmt" eklemeden) kapsanmali.
func TestZamanAraligiAktifMiGeceYarisiniSarar(t *testing.T) {
	// Cuma 22:00 - 06:00, yalniz "cum" (Cuma) gun olarak isaretli.
	a := ZamanAraligi{Gunler: []string{"cum"}, Baslangic: "22:00", Bitis: "06:00"}

	testler := []struct {
		ad    string
		zaman string
		aktif bool
	}{
		{"cuma 23:00 - aksam kismi", "2026-09-11 23:00", true},
		{"cumartesi 02:00 - sabaha sarkan kisim", "2026-09-12 02:00", true},
		{"cumartesi 06:00 - bitis HARIC", "2026-09-12 06:00", false},
		{"cumartesi 10:00 - pencere disinda", "2026-09-12 10:00", false},
		{"persembe 23:00 - onceki gun, gun listede yok", "2026-09-10 23:00", false},
	}
	for _, tt := range testler {
		t.Run(tt.ad, func(t *testing.T) {
			got := a.aktifMi(istanbulZamani(t, tt.zaman))
			if got != tt.aktif {
				t.Errorf("aktifMi(%s) = %v, %v bekleniyordu", tt.zaman, got, tt.aktif)
			}
		})
	}
}

func TestZamanPlaniAktifMiTekil(t *testing.T) {
	p := ZamanPlani{
		Tur: TurTekil,
		Araliklar: []ZamanAraligi{
			{Gunler: []string{"pzt"}, Baslangic: "12:00", Bitis: "13:00"},
		},
	}
	if !p.AktifMi(istanbulZamani(t, "2026-09-07 12:30")) {
		t.Error("tekil plan aralik icindeyken aktif olmaliydi")
	}
	if p.AktifMi(istanbulZamani(t, "2026-09-07 14:00")) {
		t.Error("tekil plan aralik disindayken pasif olmaliydi")
	}
}

// Birlesik plan degerlendirmesi: dnsfilter tarafinda TEK argumanli
// AktifMi(simdi) cagrilabilsin diye, birlesik planin Araliklar alani
// YUKLEME ANINDA (ZamanPlanlariHaritasi, Task 2) uyelerinin araliklarinin
// BIRLESIMIYLE ONCEDEN DOLDURULUR -- AktifMi'nin kendisi tekil/birlesik
// ayrimi yapmaz, ikisi icin de AYNI "Araliklar'imdan herhangi biri aktif
// mi" mantigini kullanir.
func TestZamanPlaniAktifMiBirlesikOnceflattenedAraliklarlaCalisir(t *testing.T) {
	p := ZamanPlani{
		Tur: TurBirlesik,
		Araliklar: []ZamanAraligi{
			{Gunler: []string{"pzt", "sal", "car", "per", "cum"}, Baslangic: "08:00", Bitis: "15:00"},
			{Gunler: []string{"cmt", "paz"}, Baslangic: "10:00", Bitis: "12:00"},
		},
	}
	if !p.AktifMi(istanbulZamani(t, "2026-09-07 09:00")) { // Pazartesi, ilk uye
		t.Error("hafta ici araliginda aktif olmaliydi")
	}
	if !p.AktifMi(istanbulZamani(t, "2026-09-12 11:00")) { // Cumartesi, ikinci uye
		t.Error("hafta sonu araliginda aktif olmaliydi")
	}
	if p.AktifMi(istanbulZamani(t, "2026-09-12 15:00")) { // Cumartesi, ikisinde de yok
		t.Error("hicbir araliga girmiyorken pasif olmaliydi")
	}
}

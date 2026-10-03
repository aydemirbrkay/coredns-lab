package kural

import (
	"fmt"
	"strings"
	"time"
)

// Plan turleri (spec S3.3).
const (
	TekilPlan    = "tekil"
	BirlesikPlan = "birlesik"
)

// gunBitleri, panel kisaltmasi -> bit. Bit 0 = Pazartesi ... bit 6 = Pazar.
var gunBitleri = map[string]uint8{
	"pzt": 1 << 0, "sal": 1 << 1, "car": 1 << 2, "per": 1 << 3,
	"cum": 1 << 4, "cmt": 1 << 5, "paz": 1 << 6,
}

// ZamanPlani. Iki tur:
//
//	"tekil"    -> Gunler + Baslangic..Bitis
//	"birlesik" -> UyeIDler'deki TEKIL planlarin BIRLESIMI
type ZamanPlani struct {
	ID  int    `json:"id"`
	Ad  string `json:"ad"`
	Tur string `json:"tur"`

	// --- tekil ---
	Gunler    []string `json:"gunler,omitempty"`
	Baslangic string   `json:"baslangic,omitempty"`
	Bitis     string   `json:"bitis,omitempty"`

	// --- birlesik ---
	UyeIDler []int `json:"uye_idler,omitempty"`

	// dilimler, ACILISTA derlenir. Birlesik plan uyelerinin dilimlerinin
	// birlesimidir -- Icerir'in iki ayri dali yok, tur farki yalnizca
	// derleme aninda var.
	dilimler []dilim
}

// dilim, tek bir gun kumesi + saat araligi (gun basindan DAKIKA).
type dilim struct {
	gunler    uint8
	baslangic int
	bitis     int
}

// gunBiti, Go'nun Weekday'ini (Pazar=0) bizim bit duzenimize cevirir.
func gunBiti(g time.Weekday) uint8 {
	return 1 << ((uint(g) + 6) % 7)
}

// icerir: gun ici aralik ya da gece yarisini asan aralik. Asan aralikta
// gun maskesi BASLANGIC gunune aittir -- "Cuma 22:00-06:00" Cumartesi
// 02:00'de DUN (Cuma) maskede oldugu icin dogrudur (spec S3.3).
func (d dilim) icerir(bugun, dun uint8, m int) bool {
	if d.baslangic < d.bitis {
		return d.gunler&bugun != 0 && d.baslangic <= m && m < d.bitis
	}
	return (d.gunler&bugun != 0 && m >= d.baslangic) || (d.gunler&dun != 0 && m < d.bitis)
}

// Icerir, t bu planin icinde mi. Saat t'nin kendi konumundaki duvar
// saatidir (sorgukaydi time.Now() verir: sunucunun yerel saati). Sicak
// yol: ayirma YOK.
func (z *ZamanPlani) Icerir(t time.Time) bool {
	if z == nil {
		return false
	}
	bugun := gunBiti(t.Weekday())
	dun := gunBiti((t.Weekday() + 6) % 7)
	m := t.Hour()*60 + t.Minute()
	for _, d := range z.dilimler {
		if d.icerir(bugun, dun, m) {
			return true
		}
	}
	return false
}

// saatDakika, "SS:DD"yi gun basindan dakikaya cevirir.
func saatDakika(s string) (int, error) {
	t, err := time.Parse("15:04", s)
	if err != nil || len(s) != 5 {
		return 0, fmt.Errorf("gecersiz saat %q (SS:DD olmali)", s)
	}
	return t.Hour()*60 + t.Minute(), nil
}

// planlariDerle, plan listesini dogrular ve derler (spec S3.3, S10). Iki
// gecis: once tekil planlar (dilimleri hesaplanir), sonra birlesik planlar
// uyelerinin dilimlerini toplar -- liste sirasindan bagimsiz.
func planlariDerle(liste []ZamanPlani) (map[int]*ZamanPlani, error) {
	planlar := make(map[int]*ZamanPlani, len(liste))
	for i := range liste {
		z := &liste[i]
		z.Ad = strings.TrimSpace(z.Ad)
		if z.ID <= 0 {
			return nil, fmt.Errorf("plan %q: gecersiz id %d", z.Ad, z.ID)
		}
		if z.Ad == "" {
			return nil, fmt.Errorf("plan %d: ad bos olamaz", z.ID)
		}
		if _, varMi := planlar[z.ID]; varMi {
			return nil, fmt.Errorf("plan id %d iki kez kullanilmis", z.ID)
		}
		planlar[z.ID] = z
		z.dilimler = nil

		switch z.Tur {
		case TekilPlan:
			var maske uint8
			for _, g := range z.Gunler {
				bit, ok := gunBitleri[g]
				if !ok {
					return nil, fmt.Errorf("plan %q: gecersiz gun %q", z.Ad, g)
				}
				maske |= bit
			}
			// Gunsuz plan (maske==0) REDDEDILMEZ: spec S11 "hicbir gunu
			// secilmemis plan -> her zaman false" diyor (bulgu 1a-10).
			// dilim{gunler:0,...}.icerir hicbir gun maskesiyle ESLESMEZ,
			// bu yuzden Icerir dogal olarak hep false doner -- ayrica bir
			// ozel durum GEREKMEZ.
			bas, err := saatDakika(z.Baslangic)
			if err != nil {
				return nil, fmt.Errorf("plan %q: %w", z.Ad, err)
			}
			bit, err := saatDakika(z.Bitis)
			if err != nil {
				return nil, fmt.Errorf("plan %q: %w", z.Ad, err)
			}
			if bas == bit {
				return nil, fmt.Errorf("plan %q: baslangic ve bitis ayni olamaz", z.Ad)
			}
			z.UyeIDler = nil
			z.dilimler = []dilim{{gunler: maske, baslangic: bas, bitis: bit}}
		case BirlesikPlan:
			z.Gunler, z.Baslangic, z.Bitis = nil, "", ""
			if len(z.UyeIDler) == 0 {
				return nil, fmt.Errorf("plan %q: birlesik plan en az bir uye icermeli", z.Ad)
			}
		default:
			return nil, fmt.Errorf("plan %q: gecersiz tur %q", z.Ad, z.Tur)
		}
	}

	for i := range liste {
		z := &liste[i]
		if z.Tur != BirlesikPlan {
			continue
		}
		for _, uid := range z.UyeIDler {
			uye := planlar[uid]
			if uye == nil {
				return nil, fmt.Errorf("plan %q: uye plan %d bulunamadi", z.Ad, uid)
			}
			if uye.Tur != TekilPlan {
				return nil, fmt.Errorf("plan %q: birlesik planin uyesi birlesik olamaz (%q)", z.Ad, uye.Ad)
			}
			z.dilimler = append(z.dilimler, uye.dilimler...)
		}
	}
	return planlar, nil
}

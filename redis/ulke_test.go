package redis

import (
	"context"
	"slices"
	"testing"
	"time"
)

func ulkeKaydi(alan, ulke string, zaman time.Time) CanliKayit {
	return CanliKayit{Zaman: zaman, Cihaz: "10.0.0.1", Tip: "A", Alan: alan, Sonuc: "NOERROR", Karar: "allow", Ulke: ulke}
}

func TestKaydiYazUlkeliKayitHaritayaYazar(t *testing.T) {
	mr := miniredisSunucusu(t)
	c := Yeni(mr.Addr())
	simdi := time.Now().Truncate(time.Second)
	c.KaydiYaz(context.Background(), ulkeKaydi("a.com", "DE,US", simdi))

	if got := mr.HGet(AlanUlkeAnahtari, "a.com"); got != "DE,US" {
		t.Fatalf("dns:alan_ulke a.com = %q", got)
	}
	if skor, err := mr.ZScore("dns:ulke:DE", "a.com"); err != nil || skor != float64(simdi.Unix()) {
		t.Fatalf("ZSCORE = %v, %v", skor, err)
	}
	if uye, _ := mr.SIsMember(UlkelerAnahtari, "US"); !uye {
		t.Fatal("US dns:ulkeler kumesinde olmali")
	}
}

func TestKaydiYazUlkesizKayitHaritayaYazmaz(t *testing.T) {
	mr := miniredisSunucusu(t)
	Yeni(mr.Addr()).KaydiYaz(context.Background(), ulkeKaydi("a.com", "", time.Now()))
	if mr.Exists(AlanUlkeAnahtari) || mr.Exists(UlkelerAnahtari) {
		t.Fatal("ulkesiz kayit haritaya yazilmamali")
	}
}

func TestUlkeDagilimiPenceredekileriSayarAzalanSiralar(t *testing.T) {
	mr := miniredisSunucusu(t)
	c := Yeni(mr.Addr())
	ctx := context.Background()
	simdi := time.Now()
	for _, alan := range []string{"a.com", "b.com", "c.com"} {
		c.KaydiYaz(ctx, ulkeKaydi(alan, "DE", simdi))
	}
	c.KaydiYaz(ctx, ulkeKaydi("a.com", "DE,US", simdi)) // a.com tekrar: DE'de hala 3 alan
	c.KaydiYaz(ctx, ulkeKaydi("eski.com", "FR", simdi.Add(-8*24*time.Hour)))

	d, ok := c.UlkeDagilimi(ctx)
	beklenen := []UlkeSayisi{{"DE", 3}, {"US", 1}}
	if !ok || !slices.Equal(d, beklenen) {
		t.Fatalf("UlkeDagilimi = %v (%v), beklenen %v", d, ok, beklenen)
	}
}

func TestUlkeAlanlariEnYeniOnceVeSinirli(t *testing.T) {
	mr := miniredisSunucusu(t)
	c := Yeni(mr.Addr())
	ctx := context.Background()
	simdi := time.Now()
	c.KaydiYaz(ctx, ulkeKaydi("a.com", "DE", simdi.Add(-3*time.Hour)))
	c.KaydiYaz(ctx, ulkeKaydi("b.com", "DE", simdi.Add(-1*time.Hour)))
	c.KaydiYaz(ctx, ulkeKaydi("c.com", "DE", simdi.Add(-2*time.Hour)))

	got, ok := c.UlkeAlanlari(ctx, "DE", 2)
	if !ok || !slices.Equal(got, []string{"b.com", "c.com"}) {
		t.Fatalf("UlkeAlanlari = %v (%v), beklenen [b.com c.com]", got, ok)
	}
}

func TestAlanUlkeleri(t *testing.T) {
	mr := miniredisSunucusu(t)
	c := Yeni(mr.Addr())
	ctx := context.Background()
	c.KaydiYaz(ctx, ulkeKaydi("a.com", "DE,US", time.Now()))
	if got, ok := c.AlanUlkeleri(ctx, "a.com"); !ok || !slices.Equal(got, []string{"DE", "US"}) {
		t.Fatalf("AlanUlkeleri(a.com) = %v (%v)", got, ok)
	}
	if got, ok := c.AlanUlkeleri(ctx, "yok.com"); !ok || len(got) != 0 {
		t.Fatalf("AlanUlkeleri(yok.com) = %v (%v), beklenen bos/true", got, ok)
	}
}

func TestUlkeHaritasiniBudaPencereDisiniSiler(t *testing.T) {
	mr := miniredisSunucusu(t)
	c := Yeni(mr.Addr())
	ctx := context.Background()
	simdi := time.Now()
	c.KaydiYaz(ctx, ulkeKaydi("eski.com", "DE", simdi.Add(-8*24*time.Hour)))
	c.KaydiYaz(ctx, ulkeKaydi("yeni.com", "DE", simdi))

	c.UlkeHaritasiniBuda(ctx, simdi)

	uyeler, err := mr.ZMembers("dns:ulke:DE")
	if err != nil || !slices.Equal(uyeler, []string{"yeni.com"}) {
		t.Fatalf("budama sonrasi uyeler = %v (%v)", uyeler, err)
	}
}

func TestUlkeOkumalariRedisYokkenBasarisiz(t *testing.T) {
	c := Yeni("127.0.0.1:1")
	if _, ok := c.UlkeDagilimi(context.Background()); ok {
		t.Fatal("Redis yokken ok=false olmali")
	}
}

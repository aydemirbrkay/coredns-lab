package kural

import (
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/coredns/caddy"

	"github.com/aydemirbrkay/coredns-lab/redis"
)

func TestParseVarsayilanRedisAdresi(t *testing.T) {
	c := caddy.NewTestController("dns", `kural`)
	adres, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if adres != varsayilanRedisAdresi {
		t.Errorf("adres = %q, beklenen %q", adres, varsayilanRedisAdresi)
	}
}

func TestParseRedisAdresiOkunur(t *testing.T) {
	c := caddy.NewTestController("dns", `kural {
		redis 10.0.0.5:6379
	}`)
	adres, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if adres != "10.0.0.5:6379" {
		t.Errorf("adres = %q, beklenen 10.0.0.5:6379", adres)
	}
}

func TestParseBilinmeyenAltDirektifHataVerir(t *testing.T) {
	c := caddy.NewTestController("dns", `kural {
		bilinmeyen deger
	}`)
	if _, err := parse(c); err == nil {
		t.Fatal("bilinmeyen alt direktif icin hata bekleniyordu")
	}
}

func TestParseFazlaArgumanHataVerir(t *testing.T) {
	c := caddy.NewTestController("dns", `kural fazla-arguman`)
	if _, err := parse(c); err == nil {
		t.Fatal("fazla arguman icin hata bekleniyordu")
	}
}

// setup, Redis erisilemese bile HATA VERMEMELI: acilista YuklePolitika
// "profil yok" durumuna dusup BOS profille devam eder (spec S10:
// "Redis erisilemez (politika, acilis) -> politika yok -> her sey allow").
func TestSetupRedisErisilemezseBileBasarili(t *testing.T) {
	c := caddy.NewTestController("dns", `kural {
		redis 127.0.0.1:1
	}`)
	if err := setup(c); err != nil {
		t.Fatalf("setup, erisilemeyen Redis'te bile basarili olmali (fail-open): %v", err)
	}
}

// setup, Redis'teki profil DOGRULAMADAN GECMESE de HATA VERMEMELI: spec
// S10 "Profil JSON bozuk -> acilista HATA loglanir, o politika yuklenmez,
// eskisi kalir"; ilke "calisma aninda hicbir hata DNS cozumlemesini
// durdurmaz". Eski panelin yazdigi, block_bicimi'siz bir profil CoreDNS'i
// tamamen acilmaz hale getiriyordu -- DNS'in HIC calismamasi, tek bir
// kuralin uygulanmamasindan cok daha agir bir sonuc.
func TestSetupBozukProfildeBileBasariliEskiPolitikaKalir(t *testing.T) {
	mr := miniredis.RunT(t)
	eskiPanelProfili := `{"ad":"varsayilan","kurallar":[{"id":1,"ad":"eski","aksiyon":"block",` +
		`"kosul":{"combinator":"or","rules":[{"field":"platform","operator":"=","value":"youtube"}]}}]}`
	mr.HSet(redis.ProfilAnahtari, "varsayilan", eskiPanelProfili)

	onceki := &Profil{Ad: "onceki"}
	Takas(onceki)
	t.Cleanup(func() { Takas(nil) })

	c := caddy.NewTestController("dns", `kural {
		redis `+mr.Addr()+`
	}`)
	if err := setup(c); err != nil {
		t.Fatalf("setup, dogrulanamayan profilde bile basarili olmali (fail-open, spec S10): %v", err)
	}
	if Aktif() != onceki {
		t.Fatalf("dogrulanamayan profil yuklenmemeli, onceki politika kalmali; Aktif() = %+v", Aktif())
	}
}

// setup, acilista profil bulamazsa ProfilBekle'yi baslatmali: Redis'e
// SONRADAN yazilan profil CoreDNS yeniden baslatilmadan devreye girer.
func TestSetupProfilYoksaSonradanGeleniYukler(t *testing.T) {
	mr := miniredis.RunT(t)
	profilGoruldu.Store(false)
	bekleyiciBasladi.Store(false)
	eskiAralik := profilBeklemeAraligi
	profilBeklemeAraligi = 5 * time.Millisecond
	t.Cleanup(func() { profilBeklemeAraligi = eskiAralik })

	c := caddy.NewTestController("dns", `kural {
		redis `+mr.Addr()+`
	}`)
	if err := setup(c); err != nil {
		t.Fatalf("setup: %v", err)
	}

	mr.HSet(redis.ProfilAnahtari, "varsayilan", `{"ad":"varsayilan","kurallar":[{"id":1,"ad":"k",`+
		`"aksiyon":"block","block_bicimi":"NXDOMAIN","kosul":{"combinator":"and","rules":[`+
		`{"field":"domain","operator":"=","value":"ornek.com"}]}}]}`)

	son := time.Now().Add(2 * time.Second)
	for time.Now().Before(son) {
		if p := Aktif(); p != nil && len(p.Kurallar) == 1 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("setup'tan sonra Redis'e gelen profil yeniden baslatma olmadan yuklenmeliydi")
}

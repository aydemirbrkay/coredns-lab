package kural

import (
	"testing"

	"github.com/coredns/caddy"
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

package sorgukaydi

import (
	"testing"

	"github.com/coredns/caddy"
)

func TestParseVarsayilanRedisAdresi(t *testing.T) {
	c := caddy.NewTestController("dns", `sorgukaydi`)
	adres, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if adres != varsayilanRedisAdresi {
		t.Errorf("adres = %q, beklenen %q", adres, varsayilanRedisAdresi)
	}
}

func TestParseRedisAdresiOkunur(t *testing.T) {
	c := caddy.NewTestController("dns", `sorgukaydi {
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
	c := caddy.NewTestController("dns", `sorgukaydi {
		bilinmeyen deger
	}`)
	if _, err := parse(c); err == nil {
		t.Fatal("bilinmeyen alt direktif icin hata bekleniyordu, nil dondu")
	}
}

func TestParseFazlaArgumanHataVerir(t *testing.T) {
	c := caddy.NewTestController("dns", `sorgukaydi {
		redis 10.0.0.5:6379 fazladan
	}`)
	if _, err := parse(c); err == nil {
		t.Fatal("fazla arguman icin hata bekleniyordu, nil dondu")
	}
}

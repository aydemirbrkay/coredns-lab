package canlipanel

import (
	"testing"

	"github.com/coredns/caddy"
)

// Blok bossa varsayilan db yolu kullanilmali -- kurulum tek satirla
// calisabilsin diye.
func TestParseVarsayilanDbYolu(t *testing.T) {
	c := caddy.NewTestController("dns", `canlipanel`)
	cfg, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.db != varsayilanDb {
		t.Errorf("db = %q, beklenen %q", cfg.db, varsayilanDb)
	}
}

// "db" ile verilen yol varsayilanin yerine gecmeli.
func TestParseDbYoluOkunur(t *testing.T) {
	c := caddy.NewTestController("dns", `canlipanel {
		db veri/katalog.lmdb
	}`)
	cfg, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.db != "veri/katalog.lmdb" {
		t.Errorf("db = %q, beklenen veri/katalog.lmdb", cfg.db)
	}
}

// Bilinmeyen bir alt direktif SESSIZCE yutulmamali -- yazim hatasi
// kullanicinin fark etmeden yanlis ayarla calismasina yol acar.
func TestParseBilinmeyenAltDirektifHataVerir(t *testing.T) {
	c := caddy.NewTestController("dns", `canlipanel {
		bilinmeyen deger
	}`)
	if _, err := parse(c); err == nil {
		t.Fatal("bilinmeyen alt direktif icin hata bekleniyordu, nil dondu")
	}
}

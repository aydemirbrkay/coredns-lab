package querylog

import (
	"strings"
	"testing"
	"time"

	"github.com/coredns/caddy"
)

// Blok hic yazilmazsa GeoIP KAPALI olmali: mmdb dosyasi olmadan
// calisan bir kurulumu bozmadan yukseltme yapilabilsin.
func TestParseGeoipBlokYoksaKapali(t *testing.T) {
	c := caddy.NewTestController("dns", `querylog {
		dsn test.db
	}`)
	cfg, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.geoip.dosya != "" {
		t.Errorf("geoip dosyasi = %q, bos olmaliydi", cfg.geoip.dosya)
	}
}

func TestParseGeoipAyarlariOkunur(t *testing.T) {
	c := caddy.NewTestController("dns", `querylog {
		dsn test.db
		geoip {
			dosya    veri/GeoLite2-Country.mmdb
			guncelle 24h
		}
	}`)
	cfg, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.geoip.dosya != "veri/GeoLite2-Country.mmdb" {
		t.Errorf("dosya = %q", cfg.geoip.dosya)
	}
	if cfg.geoip.guncelle != 24*time.Hour {
		t.Errorf("guncelle = %v", cfg.geoip.guncelle)
	}
}

// Kisa bicim: "geoip <dosya>" -- alt blok yazmaya deger olmayan hali.
func TestParseGeoipKisaBicim(t *testing.T) {
	c := caddy.NewTestController("dns", `querylog {
		geoip GeoLite2-Country.mmdb
	}`)
	cfg, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.geoip.dosya != "GeoLite2-Country.mmdb" {
		t.Errorf("dosya = %q", cfg.geoip.dosya)
	}
	if cfg.geoip.guncelle != varsayilanGeoipGuncelleme {
		t.Errorf("guncelle = %v, varsayilan olmaliydi", cfg.geoip.guncelle)
	}
}

// Alt blok, DIS blogu erken kapatmamali -- parseOpenObserve'un cozdugu
// caddy NextBlock sorununun aynisi. Alt bloktan SONRA gelen ayar hala
// okunabilmeli.
func TestParseGeoipAltBlokDisBlogyuKapatmaz(t *testing.T) {
	c := caddy.NewTestController("dns", `querylog {
		geoip {
			dosya a.mmdb
		}
		buffer 4096
		console off
	}`)
	cfg, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.buffer != 4096 {
		t.Errorf("buffer = %d -- alt blok dis blogu erken kapatti", cfg.buffer)
	}
	if cfg.console {
		t.Error("console off okunmadi")
	}
}

func TestParseGeoipBilinmeyenAyarHataDoner(t *testing.T) {
	c := caddy.NewTestController("dns", `querylog {
		geoip {
			sacma deger
		}
	}`)
	if _, err := parse(c); err == nil {
		t.Fatal("bilinmeyen ayarda hata beklenirdi")
	}
}

func TestParseGeoipNegatifGuncellemeReddedilir(t *testing.T) {
	c := caddy.NewTestController("dns", `querylog {
		geoip {
			dosya    a.mmdb
			guncelle -1h
		}
	}`)
	_, err := parse(c)
	if err == nil {
		t.Fatal("negatif surede hata beklenirdi")
	}
	if !strings.Contains(err.Error(), "guncelle") {
		t.Errorf("hata hangi ayari kastettigini soylemeli: %v", err)
	}
}

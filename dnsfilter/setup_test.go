package dnsfilter

import (
	"testing"

	"github.com/coredns/caddy"
)

// Blok yazilmazsa eklenti calismali: "deny" o zaman NXDOMAIN'e duser
// (bkz. TestDenyUyariIPsiYoksaBlockGibiDavranir) ama watch/block calisir.
func TestParseBloksuzCalisir(t *testing.T) {
	cfg, err := parse(caddy.NewTestController("dns", `dnsfilter`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.uyariIP != nil || cfg.uyariIPv6 != nil {
		t.Errorf("adresler bos olmaliydi: %+v", cfg)
	}
}

func TestParseKisaBicim(t *testing.T) {
	cfg, err := parse(caddy.NewTestController("dns", `dnsfilter 192.168.1.10`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.uyariIP == nil || cfg.uyariIP.String() != "192.168.1.10" {
		t.Errorf("uyari_ip = %v", cfg.uyariIP)
	}
}

func TestParseBlokBicimi(t *testing.T) {
	cfg, err := parse(caddy.NewTestController("dns", `dnsfilter {
		uyari_ip   192.168.1.10
		uyari_ipv6 fd00::1
	}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.uyariIP == nil || cfg.uyariIP.String() != "192.168.1.10" {
		t.Errorf("uyari_ip = %v", cfg.uyariIP)
	}
	if cfg.uyariIPv6 == nil || cfg.uyariIPv6.String() != "fd00::1" {
		t.Errorf("uyari_ipv6 = %v", cfg.uyariIPv6)
	}
}

// Yanlis aile adresi SESSIZCE kabul edilmemeli: uyari_ip'ye IPv6 yazan
// biri "deny calismiyor" diye saatlerce arardi.
func TestParseYanlisAdresAilesiniReddeder(t *testing.T) {
	testler := []string{
		`dnsfilter { uyari_ip fd00::1 }`,
		`dnsfilter { uyari_ipv6 192.168.1.10 }`,
		`dnsfilter { uyari_ip bu-ip-degil }`,
		`dnsfilter { uyari_ipv6 }`,
		`dnsfilter { sacma deger }`,
	}
	for _, girdi := range testler {
		if _, err := parse(caddy.NewTestController("dns", girdi)); err == nil {
			t.Errorf("kabul edildi, reddedilmeliydi: %s", girdi)
		}
	}
}

func TestParseGecersizKisaBicimReddedilir(t *testing.T) {
	if _, err := parse(caddy.NewTestController("dns", `dnsfilter bu-ip-degil`)); err == nil {
		t.Error("gecersiz adres kabul edildi")
	}
}

func TestParseUyariPort(t *testing.T) {
	cfg, err := parse(caddy.NewTestController("dns", `dnsfilter {
		uyari_ip   192.168.1.10
		uyari_port 8081
	}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.uyariPort != 8081 {
		t.Errorf("uyari_port = %d", cfg.uyariPort)
	}
}

// Gecersiz port SESSIZ kabul edilmemeli: 0 ya da 70000 yazan biri
// "uyari sayfasi acilmiyor" diye ararken sorunun kendi ayarinda
// oldugunu goremezdi.
func TestParseGecersizPortReddedilir(t *testing.T) {
	for _, girdi := range []string{
		`dnsfilter { uyari_port 0 }`,
		`dnsfilter { uyari_port 70000 }`,
		`dnsfilter { uyari_port -1 }`,
		`dnsfilter { uyari_port abc }`,
	} {
		if _, err := parse(caddy.NewTestController("dns", girdi)); err == nil {
			t.Errorf("kabul edildi, reddedilmeliydi: %s", girdi)
		}
	}
}

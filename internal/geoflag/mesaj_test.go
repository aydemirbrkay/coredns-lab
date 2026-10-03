package geoflag

import (
	"slices"
	"testing"

	"github.com/miekg/dns"
)

func yukluCozumleyici(t *testing.T) *CountryResolver {
	t.Helper()
	cr := &CountryResolver{}
	if err := cr.Reload(testVeri(t)); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	return cr
}

func yanit(t *testing.T, kayitlar ...string) *dns.Msg {
	t.Helper()
	m := new(dns.Msg)
	for _, s := range kayitlar {
		rr, err := dns.NewRR(s)
		if err != nil {
			t.Fatalf("NewRR(%q): %v", s, err)
		}
		m.Answer = append(m.Answer, rr)
	}
	return m
}

// CNAME zinciri + karisik A/AAAA: A/AAAA'larin ulkeleri kucuk harf, tekil,
// sirali doner; CNAME yok sayilir.
func TestMesajUlkeleriTekilSiraliKucukHarf(t *testing.T) {
	m := yanit(t,
		"www.ornek.com. 60 IN CNAME cdn.ornek.net.",
		"cdn.ornek.net. 60 IN A 89.160.20.112",
		"cdn.ornek.net. 60 IN A 81.2.69.142",
		"cdn.ornek.net. 60 IN AAAA 2a02:d900::1",
	)
	got := yukluCozumleyici(t).MesajUlkeleri(m)
	if !slices.Equal(got, []string{"gb", "se"}) {
		t.Fatalf("MesajUlkeleri = %v, beklenen [gb se]", got)
	}
}

func TestMesajUlkeleriOzelAdreslerAtlanir(t *testing.T) {
	m := yanit(t, "a.lan. 60 IN A 10.0.0.1", "a.lan. 60 IN A 127.0.0.1")
	if got := yukluCozumleyici(t).MesajUlkeleri(m); got != nil {
		t.Fatalf("ozel adreslerde nil bekleniyordu, %v", got)
	}
}

func TestMesajUlkeleriIPsizYanitNilDoner(t *testing.T) {
	cr := yukluCozumleyici(t)
	if got := cr.MesajUlkeleri(yanit(t, "ornek.com. 60 IN MX 10 posta.ornek.com.")); got != nil {
		t.Fatalf("MX yanitinda nil bekleniyordu, %v", got)
	}
	if got := cr.MesajUlkeleri(nil); got != nil {
		t.Fatalf("nil mesajda nil bekleniyordu, %v", got)
	}
}

// AAAA icinde IPv4-eslenmis adres: Unmap edilmezse mmdb'de bulunmaz.
func TestMesajUlkeleriIPv4EslenmisIPv6yiCozer(t *testing.T) {
	m := yanit(t, "x.com. 60 IN AAAA ::ffff:81.2.69.142")
	if got := yukluCozumleyici(t).MesajUlkeleri(m); !slices.Equal(got, []string{"gb"}) {
		t.Fatalf("MesajUlkeleri = %v, beklenen [gb]", got)
	}
}

// HTTPS/SVCB kaydindaki ipv4hint/ipv6hint parametreleri de okunmali --
// bu IP'ler A/AAAA kaydi OLARAK GELMEZ, eskiden cevap_ulke engeli bu
// sorgu turunde sessizce atlaniyordu (bulgu 1c-2).
func TestMesajUlkeleriHTTPSIpucu(t *testing.T) {
	m := yanit(t, "x.com. 60 IN HTTPS 1 . alpn=h2,h3 ipv4hint=81.2.69.142")
	if got := yukluCozumleyici(t).MesajUlkeleri(m); !slices.Equal(got, []string{"gb"}) {
		t.Fatalf("MesajUlkeleri = %v, beklenen [gb]", got)
	}
}

// Ciplak SVCB kaydi da (HTTPS'in genellestirilmis hali) ayni sekilde
// okunmali.
func TestMesajUlkeleriSVCBIpucu(t *testing.T) {
	m := yanit(t, "x.com. 60 IN SVCB 1 . ipv6hint=2a02:d900::1")
	if got := yukluCozumleyici(t).MesajUlkeleri(m); !slices.Equal(got, []string{"se"}) {
		t.Fatalf("MesajUlkeleri = %v, beklenen [se]", got)
	}
}

func TestMesajUlkeleriYuklenmemisCozumleyicideNil(t *testing.T) {
	m := yanit(t, "x.com. 60 IN A 81.2.69.142")
	if got := (&CountryResolver{}).MesajUlkeleri(m); got != nil {
		t.Fatalf("yuklenmemis cozumleyicide nil bekleniyordu, %v", got)
	}
}

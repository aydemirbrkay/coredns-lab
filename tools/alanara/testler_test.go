package main

import (
	"net"
	"testing"
	"time"

	"github.com/miekg/dns"
)

// sahteSunucu, A ve AAAA sorularina sabit cevap veren yerel bir DNS
// sunucusu baslatir ve adresini doner.
func sahteSunucu(t *testing.T) string {
	t.Helper()

	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("dinlenemedi: %v", err)
	}

	mux := dns.NewServeMux()
	mux.HandleFunc("ornek.test.", func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		switch r.Question[0].Qtype {
		case dns.TypeA:
			// CNAME + A: gercek cevaplar boyle geliyor, CNAME satiri
			// adres listesine KARISMAMALI.
			m.Answer = append(m.Answer,
				&dns.CNAME{
					Hdr:    dns.RR_Header{Name: "ornek.test.", Rrtype: dns.TypeCNAME, Class: dns.ClassINET, Ttl: 60},
					Target: "cdn.ornek.test.",
				},
				&dns.A{
					Hdr: dns.RR_Header{Name: "cdn.ornek.test.", Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
					A:   net.ParseIP("93.184.216.34"),
				})
		case dns.TypeAAAA:
			m.Answer = append(m.Answer, &dns.AAAA{
				Hdr:  dns.RR_Header{Name: "ornek.test.", Rrtype: dns.TypeAAAA, Class: dns.ClassINET, Ttl: 60},
				AAAA: net.ParseIP("2606:2800:220:1:248:1893:25c8:1946"),
			})
		}
		w.WriteMsg(m)
	})

	srv := &dns.Server{PacketConn: pc, Handler: mux}
	go srv.ActivateAndServe()
	t.Cleanup(func() { srv.Shutdown() })
	return pc.LocalAddr().String()
}

// Cozumle, A ve AAAA cevaplarinin IKISINI de toplamali: alan adi
// bugun hem IPv4 hem IPv6'ya cozuluyor.
func TestCozumleHemIPv4HemIPv6Toplar(t *testing.T) {
	adres := sahteSunucu(t)

	ipler, err := cozumle(adres, "ornek.test", 2*time.Second)
	if err != nil {
		t.Fatalf("cozumle: %v", err)
	}

	gorulen := map[string]bool{}
	for _, ip := range ipler {
		gorulen[ip.String()] = true
	}
	for _, beklenen := range []string{"93.184.216.34", "2606:2800:220:1:248:1893:25c8:1946"} {
		if !gorulen[beklenen] {
			t.Errorf("%s adres listesinde yok; gelen: %v", beklenen, ipler)
		}
	}
	if len(ipler) != 2 {
		t.Errorf("adres sayisi = %d, beklenen 2 (CNAME satiri sayilmamali)", len(ipler))
	}
}

// Cevap vermeyen alan adi icin hata degil, BOS liste donmeli: "bu ad
// cozulmuyor" normal bir sonuc.
func TestCozumleCevapsizAlanAdiBosDondurur(t *testing.T) {
	adres := sahteSunucu(t)

	ipler, err := cozumle(adres, "yok.test", 2*time.Second)
	if err != nil {
		t.Fatalf("cozumle: %v", err)
	}
	if len(ipler) != 0 {
		t.Fatalf("adresler = %v, beklenen bos", ipler)
	}
}

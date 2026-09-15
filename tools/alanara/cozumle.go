package main

import (
	"fmt"
	"net"
	"time"

	"github.com/miekg/dns"
)

// cozumle, alan adini verilen DNS sunucusuna A ve AAAA olarak sorar ve
// cevaptaki adresleri doner.
//
// IKI SORU DA SORULUYOR: bugun cogu buyuk platform hem IPv4 hem IPv6
// tasiyor; yalnizca A sormak "resolved_ips" ciktisini eksik birakirdi.
//
// CEVAPSIZ ALAN ADI HATA DEGIL: cozulmeyen bir ad normal bir sonuctur
// (NXDOMAIN, bos NOERROR), bos liste donuyor. Yalnizca ULASILAMAYAN
// sunucu hata sayiliyor -- o durumda cikti yaniltici olurdu.
func cozumle(sunucu, ad string, zamanAsimi time.Duration) ([]net.IP, error) {
	istemci := &dns.Client{Timeout: zamanAsimi}
	tam := dns.Fqdn(ad)

	var ipler []net.IP
	for _, tip := range []uint16{dns.TypeA, dns.TypeAAAA} {
		m := new(dns.Msg)
		m.SetQuestion(tam, tip)
		m.RecursionDesired = true

		cevap, _, err := istemci.Exchange(m, sunucu)
		if err != nil {
			return nil, fmt.Errorf("%s sunucusuna sorulamadi (%s): %w", sunucu, dns.TypeToString[tip], err)
		}

		// CNAME satirlari ATLANIYOR: cevapta zincirin tamami geliyor
		// ama adres yalnizca A/AAAA kayitlarinda.
		for _, rr := range cevap.Answer {
			switch k := rr.(type) {
			case *dns.A:
				ipler = append(ipler, k.A)
			case *dns.AAAA:
				ipler = append(ipler, k.AAAA)
			}
		}
	}
	return ipler, nil
}

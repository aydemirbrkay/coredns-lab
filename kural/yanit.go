package kural

import (
	"net"

	"github.com/miekg/dns"
)

// engelTTL, uretilen her yanitin (pozitif VE negatif) TTL'i.
const engelTTL = 60

// EngellemeYaniti, bir DNS sorgusuna uydurma (sinkhole) bir yanit
// uretir. hedef nil ise bicim uygulanir (ZERO_IP | NXDOMAIN); hedef
// doluysa yonlendirme, bicim yok sayilir.
func EngellemeYaniti(req *dns.Msg, bicim string, hedef *Yonlendirme) *dns.Msg {
	m := new(dns.Msg)
	m.SetReply(req)
	m.Authoritative = true
	m.RecursionAvailable = true

	// EDNS0 OPT kaydi eklenir (UDP boyutu + istemcinin DO biti). DO'yu
	// burada false'a sabitlemenin bir etkisi YOK: CoreDNS'in sunucu
	// sarmalayicisi (request.ScrubWriter -> Request.SizeAndDo) OPT
	// kaydini KENDI mantigiyla yeniden isler ve istemcinin ASIL DO
	// istegini HER ZAMAN geri YUKLER -- burada ne yazarsak yazalim
	// telde CLIENT'IN ISTEDIGI DO cikar (bulgu 1b-3, kanit:
	// TestEngellemeYanitiTeldeDO). Bu ZARARSIZDIR: DNSSEC
	// imzalamiyoruz, yanitta RRSIG YOK -- DO=1 geri gelmesi "dogrulanmis
	// yanit" iddiasi degil, sadece "istemci DO istedi" bayragi.
	if opt := req.IsEdns0(); opt != nil {
		m.SetEdns0(opt.UDPSize(), opt.Do())
	}

	q := req.Question[0]

	// --- YONLENDIRME: hedef bir ALAN ADI ise CNAME, sorgu tipinden BAGIMSIZ
	if hedef != nil && hedef.IP == nil {
		m.Answer = []dns.RR{&dns.CNAME{
			Hdr:    dns.RR_Header{Name: q.Name, Rrtype: dns.TypeCNAME, Class: dns.ClassINET, Ttl: engelTTL},
			Target: dns.Fqdn(hedef.Hedef),
		}}
		return m
	}

	// --- NXDOMAIN
	if hedef == nil && bicim == "NXDOMAIN" {
		m.Rcode = dns.RcodeNameError
		m.Ns = []dns.RR{soaKaydi(q.Name)}
		return m
	}

	// --- ZERO_IP ya da YONLENDIRME(IP): SORGU TIPI DALLANMASI
	switch q.Qtype {
	case dns.TypeA:
		ip := net.IPv4zero
		if hedef != nil {
			v4 := hedef.IP.To4()
			if v4 == nil {
				break // hedef IPv6 ama A soruldu -> bos NOERROR
			}
			ip = v4
		}
		m.Answer = []dns.RR{&dns.A{
			Hdr: dns.RR_Header{Name: q.Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: engelTTL},
			A:   ip,
		}}

	case dns.TypeAAAA:
		ip := net.IPv6zero
		if hedef != nil {
			if hedef.IP.To4() != nil {
				break // hedef IPv4 ama AAAA soruldu -> bos NOERROR
			}
			ip = hedef.IP
		}
		m.Answer = []dns.RR{&dns.AAAA{
			Hdr:  dns.RR_Header{Name: q.Name, Rrtype: dns.TypeAAAA, Class: dns.ClassINET, Ttl: engelTTL},
			AAAA: ip,
		}}

		// default: HTTPS/SVCB/MX/TXT ve digerleri -- Answer BOS kalir,
		// asagida SOA eklenir.
	}

	if len(m.Answer) == 0 {
		m.Ns = []dns.RR{soaKaydi(q.Name)}
	}
	return m
}

// soaKaydi, RFC 2308 uyumlu negatif-onbellekleme SOA'si. Minttl asil is
// yapan alan -- istemciye "bu negatif yaniti en fazla bu kadar sure
// onbellekle" der.
func soaKaydi(zone string) *dns.SOA {
	return &dns.SOA{
		Hdr:     dns.RR_Header{Name: zone, Rrtype: dns.TypeSOA, Class: dns.ClassINET, Ttl: engelTTL},
		Ns:      "ns1.yerel.",
		Mbox:    "hostmaster.yerel.",
		Serial:  1,
		Refresh: 7200,
		Retry:   3600,
		Expire:  1209600,
		Minttl:  engelTTL,
	}
}

package kural

import (
	"net"
	"testing"

	"github.com/coredns/coredns/plugin/pkg/dnstest"
	"github.com/coredns/coredns/plugin/test"
	"github.com/coredns/coredns/request"
	"github.com/miekg/dns"
)

func sorguKur(ad string, tip uint16) *dns.Msg {
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(ad), tip)
	return m
}

func TestEngellemeYanitiZeroIPveA(t *testing.T) {
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeA), "ZERO_IP", nil)
	if len(yanit.Answer) != 1 {
		t.Fatalf("1 kayit bekleniyordu, gelen: %+v", yanit.Answer)
	}
	a, tamam := yanit.Answer[0].(*dns.A)
	if !tamam || !a.A.Equal(net.IPv4zero) {
		t.Fatalf("A kaydi 0.0.0.0 olmali, gelen: %+v", yanit.Answer[0])
	}
	if yanit.Rcode != dns.RcodeSuccess {
		t.Fatalf("Rcode = %d, beklenen RcodeSuccess", yanit.Rcode)
	}
}

func TestEngellemeYanitiZeroIPveAAAA(t *testing.T) {
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeAAAA), "ZERO_IP", nil)
	aaaa, tamam := yanit.Answer[0].(*dns.AAAA)
	if !tamam || !aaaa.AAAA.Equal(net.IPv6zero) {
		t.Fatalf("AAAA kaydi :: olmali, gelen: %+v", yanit.Answer[0])
	}
}

// KRITIK: HTTPS tipi sorguya A/AAAA kaydi DEGIL, BOS NOERROR + SOA
// donmeli. Taslak surumlerde iki kez kacirilan hata (spec S7).
func TestEngellemeYanitiHTTPSTipineBosNoerrorVeSOA(t *testing.T) {
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeHTTPS), "ZERO_IP", nil)
	if len(yanit.Answer) != 0 {
		t.Fatalf("HTTPS sorgusuna Answer BOS olmali, gelen: %+v", yanit.Answer)
	}
	if yanit.Rcode != dns.RcodeSuccess {
		t.Fatalf("Rcode NOERROR olmali, gelen: %d", yanit.Rcode)
	}
	if len(yanit.Ns) != 1 {
		t.Fatalf("negatif yanitta SOA (Ns) OLMALI, gelen: %+v", yanit.Ns)
	}
	if _, tamam := yanit.Ns[0].(*dns.SOA); !tamam {
		t.Fatalf("Ns[0] bir SOA olmali, gelen: %+v", yanit.Ns[0])
	}
}

func TestEngellemeYanitiNXDOMAIN(t *testing.T) {
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeA), "NXDOMAIN", nil)
	if yanit.Rcode != dns.RcodeNameError {
		t.Fatalf("Rcode = %d, beklenen RcodeNameError", yanit.Rcode)
	}
	if len(yanit.Ns) != 1 {
		t.Fatal("NXDOMAIN yanitinda SOA olmali (RFC 2308)")
	}
}

func TestEngellemeYanitiYonlendirIPv4Hedef(t *testing.T) {
	hedef := &Yonlendirme{Ad: "Uyarı sayfası", Hedef: "10.38.0.1", IP: net.ParseIP("10.38.0.1")}
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeA), "ZERO_IP", hedef)
	a, tamam := yanit.Answer[0].(*dns.A)
	if !tamam || !a.A.Equal(net.ParseIP("10.38.0.1").To4()) {
		t.Fatalf("A kaydi hedefe esit olmali, gelen: %+v", yanit.Answer[0])
	}
}

// KRITIK: yonlendirme hedefi IPv4 iken AAAA sorgusuna IPv4'u AAAA
// olarak DONDURMEMELI -- bos NOERROR donmeli (spec S7, "iki kez
// kacirilan hata").
func TestEngellemeYanitiYonlendirIPv4HedefAmaAAAASoruldu(t *testing.T) {
	hedef := &Yonlendirme{Hedef: "10.38.0.1", IP: net.ParseIP("10.38.0.1")}
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeAAAA), "ZERO_IP", hedef)
	if len(yanit.Answer) != 0 {
		t.Fatalf("IPv4 hedef + AAAA sorgusu -> BOS Answer bekleniyordu, gelen: %+v", yanit.Answer)
	}
}

func TestEngellemeYanitiYonlendirAlanAdiHedefCNAME(t *testing.T) {
	hedef := &Yonlendirme{Hedef: "intersys.local", IP: nil}
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeA), "ZERO_IP", hedef)
	cname, tamam := yanit.Answer[0].(*dns.CNAME)
	if !tamam || cname.Target != "intersys.local." {
		t.Fatalf("CNAME beklendi, gelen: %+v", yanit.Answer[0])
	}
}

// Alan adi hedefi sorgu TIPINDEN BAGIMSIZ CNAME donmeli (AAAA sorusa bile).
func TestEngellemeYanitiYonlendirAlanAdiHedefSorguTipindenBagimsiz(t *testing.T) {
	hedef := &Yonlendirme{Hedef: "intersys.local", IP: nil}
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeAAAA), "ZERO_IP", hedef)
	if _, tamam := yanit.Answer[0].(*dns.CNAME); !tamam {
		t.Fatalf("AAAA sorgusunda bile CNAME donmeli, gelen: %+v", yanit.Answer[0])
	}
}

func TestEngellemeYanitiEDNS0Yansitilir(t *testing.T) {
	req := sorguKur("instagram.com", dns.TypeA)
	req.SetEdns0(4096, false)

	yanit := EngellemeYaniti(req, "ZERO_IP", nil)
	opt := yanit.IsEdns0()
	if opt == nil {
		t.Fatal("istemci EDNS0 ile sordu, yanitta OPT olmali")
	}
}

func TestEngellemeYanitiEDNS0YokIsteniyorsaYanitaKonmaz(t *testing.T) {
	req := sorguKur("instagram.com", dns.TypeA) // EDNS0 YOK
	yanit := EngellemeYaniti(req, "ZERO_IP", nil)
	if yanit.IsEdns0() != nil {
		t.Fatal("istemci EDNS0 sormadiysa yanitta OPT OLMAMALI")
	}
}

func TestEngellemeYanitiPaketlenebiliyor(t *testing.T) {
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeA), "ZERO_IP", nil)
	if _, err := yanit.Pack(); err != nil {
		t.Fatalf("uretilen mesaj paketlenemedi: %v", err)
	}
}

func TestEngellemeYanitiAuthoritativeTrue(t *testing.T) {
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeA), "ZERO_IP", nil)
	if !yanit.Authoritative {
		t.Fatal("Authoritative=true olmali (spec S7)")
	}
}

func TestEngellemeYanitiYonlendirIPv6Hedef(t *testing.T) {
	ipv6 := net.ParseIP("2001:db8::1")
	hedef := &Yonlendirme{Hedef: "2001:db8::1", IP: ipv6}
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeAAAA), "ZERO_IP", hedef)
	if len(yanit.Answer) != 1 {
		t.Fatalf("1 kayit bekleniyordu, gelen: %+v", yanit.Answer)
	}
	aaaa, tamam := yanit.Answer[0].(*dns.AAAA)
	if !tamam || !aaaa.AAAA.Equal(ipv6) {
		t.Fatalf("AAAA kaydi hedefe esit olmali, gelen: %+v", yanit.Answer[0])
	}
}

// KRITIK: yonlendirme hedefi IPv6 iken A sorgusuna IPv6'yi A
// olarak DONDURMEMELI -- bos NOERROR donmeli (spec S7).
func TestEngellemeYanitiYonlendirIPv6HedefAmaASoruldu(t *testing.T) {
	ipv6 := net.ParseIP("2001:db8::1")
	hedef := &Yonlendirme{Hedef: "2001:db8::1", IP: ipv6}
	yanit := EngellemeYaniti(sorguKur("instagram.com", dns.TypeA), "ZERO_IP", hedef)
	if len(yanit.Answer) != 0 {
		t.Fatalf("IPv6 hedef + A sorgusu -> BOS Answer bekleniyordu, gelen: %+v", yanit.Answer)
	}
	if yanit.Rcode != dns.RcodeSuccess {
		t.Fatalf("Rcode NOERROR olmali, gelen: %d", yanit.Rcode)
	}
	if len(yanit.Ns) != 1 {
		t.Fatal("bos yanitta SOA olmali (RFC 2308)")
	}
	if _, tamam := yanit.Ns[0].(*dns.SOA); !tamam {
		t.Fatalf("Ns[0] bir SOA olmali, gelen: %+v", yanit.Ns[0])
	}
}

func TestEngellemeYanitiEDNS0DoYansitilir(t *testing.T) {
	req := sorguKur("instagram.com", dns.TypeA)
	req.SetEdns0(4096, true) // istemci DO=true istedi

	yanit := EngellemeYaniti(req, "ZERO_IP", nil)
	opt := yanit.IsEdns0()
	if opt == nil {
		t.Fatal("istemci EDNS0 ile sordu, yanitta OPT olmali")
	}
	if !opt.Do() {
		t.Fatal("DO burada istemcinin istegini yansitmali -- CoreDNS'in " +
			"sunucu katmani (ScrubWriter) zaten boyle yapiyor, bkz. TestEngellemeYanitiTeldeDO")
	}
}

// Telde GERCEKTE ne ciktigini sabitler: CoreDNS'in sunucu katmani
// (request.ScrubWriter -> SizeAndDo) istemcinin DO istegini --
// EngellemeYaniti ne yazarsa yazsin -- HER ZAMAN aynen geri yansitir.
// Bu ZARARSIZDIR (DNSSEC imzalanmiyor, yanitta RRSIG yok); spec'teki
// eski "DO bilerek yansitilmaz" notu bu nedenle KALDIRILDI (bulgu 1b-3).
func TestEngellemeYanitiTeldeDO(t *testing.T) {
	for _, istenenDO := range []bool{true, false} {
		req := sorguKur("instagram.com", dns.TypeA)
		req.SetEdns0(1232, istenenDO)

		m := EngellemeYaniti(req, "ZERO_IP", nil)
		rec := dnstest.NewRecorder(&test.ResponseWriter{})
		sw := request.NewScrubWriter(req, rec)
		if err := sw.WriteMsg(m); err != nil {
			t.Fatalf("WriteMsg: %v", err)
		}
		opt := rec.Msg.IsEdns0()
		if opt == nil {
			t.Fatal("telde OPT olmali")
		}
		if opt.Do() != istenenDO {
			t.Fatalf("istenenDO=%v icin telde DO=%v, CoreDNS'in sunucu katmani "+
				"istemcinin istegini yansitmali", istenenDO, opt.Do())
		}
	}
}

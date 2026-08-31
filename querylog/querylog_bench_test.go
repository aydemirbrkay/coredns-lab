package querylog

import (
	"context"
	"testing"

	"github.com/coredns/coredns/plugin/test"
	"github.com/miekg/dns"
)

// BenchmarkServeDNS, GRUP 7.1'in "sorgu basina sifir bellek ayirma"
// hedefine karsi GERCEK olcum -- recorder havuzu + netip.Addr + karar
// isaretcisinin paylasilan alani sonrasi ServeDNS'in kendisinin kac
// ayirma yaptigini raporlar. Next ZINCIRSIZ (Sink nil, console kapali):
// yalnizca querylog'un KENDI katkisi olculuyor, forward/cache/dnsfilter'in
// kendi maliyetleri DAHIL DEGIL.
func BenchmarkServeDNS(b *testing.B) {
	q := QueryLog{Next: cevapVeren{kayitlar: []dns.RR{
		test.A("ornek.com. 300 IN A 93.184.216.34"),
	}}}

	r := new(dns.Msg)
	r.SetQuestion("ornek.com.", dns.TypeA)
	w := &test.ResponseWriter{}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := q.ServeDNS(context.Background(), w, r); err != nil {
			b.Fatalf("ServeDNS: %v", err)
		}
	}
}

// BenchmarkServeDNSSinkli, YAZILACAK bir Sink varken (gercek uretim
// yapilandirmasina en yakin durum) -- Push'un kendisi ve answers/Category
// gibi alanlarin stringlestirilmesi de olcume dahil.
func BenchmarkServeDNSSinkli(b *testing.B) {
	sink := NewSink(nil, nil, nil, 1024, 256, 0)
	q := QueryLog{
		Next: cevapVeren{kayitlar: []dns.RR{
			test.A("ornek.com. 300 IN A 93.184.216.34"),
		}},
		Sink: sink,
	}

	r := new(dns.Msg)
	r.SetQuestion("ornek.com.", dns.TypeA)
	w := &test.ResponseWriter{}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := q.ServeDNS(context.Background(), w, r); err != nil {
			b.Fatalf("ServeDNS: %v", err)
		}
	}
}

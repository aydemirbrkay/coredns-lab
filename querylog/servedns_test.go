package querylog

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/coredns/coredns/plugin/test"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/geoflag"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// cevapVeren, verilen cevap kayitlarini yazan sahte bir zincir halkasi.
type cevapVeren struct{ kayitlar []dns.RR }

func (h cevapVeren) Name() string { return "cevapVeren" }

func (h cevapVeren) ServeDNS(_ context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	m := new(dns.Msg)
	m.SetReply(r)
	m.Answer = h.kayitlar
	_ = w.WriteMsg(m)
	return dns.RcodeSuccess, nil
}

// sorgulaVeYakala, bir sorguyu zincirden gecirip sink'e dusen kaydi doner.
func sorgulaVeYakala(t *testing.T, q QueryLog, ad string, kayitlar []dns.RR) storage.Event {
	t.Helper()

	sink := NewSink(nil, nil, 8, 4, time.Second) // Start CAGRILMIYOR: kanaldan elle okuyoruz
	q.Sink = sink
	q.Next = cevapVeren{kayitlar: kayitlar}

	r := new(dns.Msg)
	r.SetQuestion(dns.Fqdn(ad), dns.TypeA)
	if _, err := q.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	select {
	case e := <-sink.ch:
		return e
	default:
		t.Fatal("sink'e kayit dusmedi")
		return storage.Event{}
	}
}

func testCozumleyici(t *testing.T) *geoflag.CountryResolver {
	t.Helper()
	yol := filepath.Join("..", "GeoLite2-Country.mmdb")
	if _, err := os.Stat(yol); err != nil {
		t.Skipf("GeoLite2-Country.mmdb yok (%s)", yol)
	}
	cr, err := geoflag.NewCountryResolver(yol)
	if err != nil {
		t.Fatalf("cozumleyici: %v", err)
	}
	t.Cleanup(func() { _ = cr.Close() })
	return cr
}

func TestServeDNSUlkeKoduniKaydaYazar(t *testing.T) {
	q := QueryLog{Geo: testCozumleyici(t)}

	e := sorgulaVeYakala(t, q, "dns.google", []dns.RR{
		test.A("dns.google. 300 IN A 8.8.8.8"),
	})

	if e.CountryCode != "US" {
		t.Errorf("country_code = %q, beklenen US", e.CountryCode)
	}
}

// Ulke ILK A/AAAA cevabindan aliniyor. Cok cevapli bir sorguda (CDN'ler
// tipik olarak boyle) hepsini aramak DNS yolunda gereksiz is olurdu.
func TestServeDNSIlkCevabinUlkesiniAlir(t *testing.T) {
	q := QueryLog{Geo: testCozumleyici(t)}

	e := sorgulaVeYakala(t, q, "cok.example", []dns.RR{
		test.A("cok.example. 300 IN A 8.8.8.8"),
		test.A("cok.example. 300 IN A 140.82.121.3"),
	})

	if e.CountryCode != "US" {
		t.Errorf("country_code = %q, ilk cevabin (8.8.8.8) ulkesi beklenirdi", e.CountryCode)
	}
}

// Cevapsiz sorgu (NXDOMAIN, HTTPS/tip-65) ulke tasimaz -- bu bir hata
// degil, kayit yine yazilmali.
func TestServeDNSCevapYoksaUlkeBosKalir(t *testing.T) {
	q := QueryLog{Geo: testCozumleyici(t)}

	e := sorgulaVeYakala(t, q, "cevapsiz.example", nil)

	if e.CountryCode != "" {
		t.Errorf("country_code = %q, bos olmaliydi", e.CountryCode)
	}
	if e.QName != "cevapsiz.example" {
		t.Errorf("kayit yazilmadi: %+v", e)
	}
}

// GeoIP HIC KURULMAMISSA (dosya yok, kimlik yok) DNS calismaya devam
// etmeli. Kayit tutmadaki eksiklik cozumlemeyi durdurmamali.
func TestServeDNSGeoipYokkenCalismayaDevamEder(t *testing.T) {
	q := QueryLog{} // Geo nil

	e := sorgulaVeYakala(t, q, "dns.google", []dns.RR{
		test.A("dns.google. 300 IN A 8.8.8.8"),
	})

	if e.CountryCode != "" {
		t.Errorf("country_code = %q, bos olmaliydi", e.CountryCode)
	}
	if len(e.Answers) != 1 || e.Answers[0] != "8.8.8.8" {
		t.Errorf("kayit bozuldu: %+v", e)
	}
}

// Ayristirilamayan bir cevap adresi (bozuk kayit) panige donusmemeli.
func TestServeDNSGecersizAdresPanikAtmaz(t *testing.T) {
	q := QueryLog{Geo: testCozumleyici(t)}

	bozuk := &dns.A{
		Hdr: dns.RR_Header{Name: "bozuk.example.", Rrtype: dns.TypeA, Class: dns.ClassINET},
		A:   net.IP{1, 2}, // gecersiz uzunluk
	}
	e := sorgulaVeYakala(t, q, "bozuk.example", []dns.RR{bozuk})

	if e.CountryCode != "" {
		t.Errorf("country_code = %q, bos olmaliydi", e.CountryCode)
	}
}

package querylog

import (
	"context"
	"net"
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

// testCozumleyici, MaxMind'in resmi test fixture'ini kullanir (Apache-2.0,
// geoflag/testdata). Gercek GeoLite2 dosyasi depoda olmadigi icin ona
// baglansaydi bu testler CI'da sessizce ATLANIRDI.
// Fixture adresleri: 81.2.69.142 -> GB, 89.160.20.112 -> SE.
func testCozumleyici(t *testing.T) *geoflag.CountryResolver {
	t.Helper()
	cr, err := geoflag.NewCountryResolver(
		filepath.Join("..", "geoflag", "testdata", "GeoIP2-Country-Test.mmdb"))
	if err != nil {
		t.Fatalf("cozumleyici: %v", err)
	}
	t.Cleanup(func() { _ = cr.Close() })
	return cr
}

func TestServeDNSUlkeKoduniKaydaYazar(t *testing.T) {
	q := QueryLog{Geo: testCozumleyici(t)}

	e := sorgulaVeYakala(t, q, "ornek.uk", []dns.RR{
		test.A("ornek.uk. 300 IN A 81.2.69.142"),
	})

	if e.CountryCode != "GB" {
		t.Errorf("country_code = %q, beklenen GB", e.CountryCode)
	}
}

// Ulke ILK A/AAAA cevabindan aliniyor. Cok cevapli bir sorguda (CDN'ler
// tipik olarak boyle) hepsini aramak DNS yolunda gereksiz is olurdu.
func TestServeDNSIlkCevabinUlkesiniAlir(t *testing.T) {
	q := QueryLog{Geo: testCozumleyici(t)}

	e := sorgulaVeYakala(t, q, "cok.example", []dns.RR{
		test.A("cok.example. 300 IN A 81.2.69.142"),   // GB
		test.A("cok.example. 300 IN A 89.160.20.112"), // SE
	})

	if e.CountryCode != "GB" {
		t.Errorf("country_code = %q, ilk cevabin (81.2.69.142 -> GB) ulkesi beklenirdi", e.CountryCode)
	}
}

// Cevapsiz sorgu (NXDOMAIN, HTTPS/tip-65) ulke tasimaz -- bu bir hata
// degil, kayit yine yazilmali.
// Bu test GERCEK bir veritabani GEREKTIRMIYOR (cevap yok, arama hic
// yapilmiyor) -- bos bir cozumleyiciyle yazildi ki .mmdb bulunmayan
// ortamlarda (CI) da kossun. Aksi halde tam da kapsamda tutmak
// istedigimiz "kayit yine yazilmali" guvencesi CI'da sessizce atlanirdi.
func TestServeDNSCevapYoksaUlkeBosKalir(t *testing.T) {
	q := QueryLog{Geo: &geoflag.CountryResolver{}}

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

	e := sorgulaVeYakala(t, q, "ornek.uk", []dns.RR{
		test.A("ornek.uk. 300 IN A 81.2.69.142"),
	})

	if e.CountryCode != "" {
		t.Errorf("country_code = %q, bos olmaliydi", e.CountryCode)
	}
	if len(e.Answers) != 1 || e.Answers[0] != "81.2.69.142" {
		t.Errorf("kayit bozuldu: %+v", e)
	}
}

// Ayristirilamayan bir cevap adresi (bozuk kayit) panige donusmemeli.
// Bu test de veritabani gerektirmiyor: adres netip.ParseAddr'da eleniyor,
// aramaya hic ulasilmiyor. Bos cozumleyiciyle CI'da da kosuyor -- "panik
// atmaz" guvencesinin atlanan bir testte durmasi anlamsiz olurdu.
func TestServeDNSGecersizAdresPanikAtmaz(t *testing.T) {
	q := QueryLog{Geo: &geoflag.CountryResolver{}}

	bozuk := &dns.A{
		Hdr: dns.RR_Header{Name: "bozuk.example.", Rrtype: dns.TypeA, Class: dns.ClassINET},
		A:   net.IP{1, 2}, // gecersiz uzunluk
	}
	e := sorgulaVeYakala(t, q, "bozuk.example", []dns.RR{bozuk})

	if e.CountryCode != "" {
		t.Errorf("country_code = %q, bos olmaliydi", e.CountryCode)
	}
}

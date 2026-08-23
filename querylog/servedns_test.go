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
	"github.com/aydemirbrkay/coredns-lab/internal/karar"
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

// dnsfilter ZINCIRDE YOKSA karar tasiyicisi bos kalir. Kayda bos bir
// "decision" yazmak REGRESYON olurdu: panel karar etiketini "-" gosterir
// ve mevcut "izin" rozeti kaybolurdu. Hicbir kural uygulanmadiysa dogru
// deger "allow".
func TestServeDNSFiltreYokkenKararAllowYazilir(t *testing.T) {
	q := QueryLog{}

	e := sorgulaVeYakala(t, q, "ornek.com", []dns.RR{
		test.A("ornek.com. 300 IN A 93.184.216.34"),
	})

	if e.Decision != "allow" {
		t.Errorf("decision = %q, allow olmaliydi", e.Decision)
	}
	if e.RuleID != "" {
		t.Errorf("rule_id = %q, bos olmaliydi", e.RuleID)
	}
}

// dnsfilter karari yazdiysa kayda O gecmeli.
func TestServeDNSFiltreKarariniKaydaYazar(t *testing.T) {
	q := QueryLog{Next: kararYazan{aksiyon: "block", kuralID: "42"}}

	sink := NewSink(nil, nil, 8, 4, time.Second)
	q.Sink = sink

	ctx := context.Background()
	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)
	if _, err := q.ServeDNS(ctx, &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	select {
	case e := <-sink.ch:
		if e.Decision != "block" {
			t.Errorf("decision = %q, block olmaliydi", e.Decision)
		}
		if e.RuleID != "42" {
			t.Errorf("rule_id = %q, 42 olmaliydi", e.RuleID)
		}
	default:
		t.Fatal("sink'e kayit dusmedi")
	}
}

// kararYazan, dnsfilter'i taklit eder: ctx tasiyicisina karar yazip
// NXDOMAIN dondurur.
type kararYazan struct {
	aksiyon  string
	kuralID  string
	kategori string
	servis   string
}

func (k kararYazan) Name() string { return "kararYazan" }

func (k kararYazan) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	if tasiyici := karar.Oku(ctx); tasiyici != nil {
		tasiyici.Aksiyon = k.aksiyon
		tasiyici.KuralID = k.kuralID
		tasiyici.Kategori = k.kategori
		tasiyici.Servis = k.servis
	}
	m := new(dns.Msg)
	m.SetRcode(r, dns.RcodeNameError)
	_ = w.WriteMsg(m)
	return dns.RcodeNameError, nil
}

// Siniflandirma da kayda gecmeli: panelin kategori dagilimi ve platform
// kirilimi bu alanlara dayaniyor.
func TestServeDNSSiniflandirmayiKaydaYazar(t *testing.T) {
	q := QueryLog{Next: kararYazan{aksiyon: "allow", kategori: "sosyal_medya", servis: "instagram"}}

	sink := NewSink(nil, nil, 8, 4, time.Second)
	q.Sink = sink

	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)
	if _, err := q.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	select {
	case e := <-sink.ch:
		if e.Category != "sosyal_medya" || e.Service != "instagram" {
			t.Errorf("siniflandirma kayda gecmedi: kategori=%q servis=%q", e.Category, e.Service)
		}
	default:
		t.Fatal("sink'e kayit dusmedi")
	}
}

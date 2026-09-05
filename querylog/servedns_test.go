package querylog

import (
	"context"
	"net"
	"net/netip"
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

// panikliNext, alt zincirde (dnsfilter, cache, forward gibi bir eklentide)
// olusabilecek beklenmedik bir cokmeyi taklit eder.
type panikliNext struct{}

func (panikliNext) Name() string { return "panikliNext" }

func (panikliNext) ServeDNS(context.Context, dns.ResponseWriter, *dns.Msg) (int, error) {
	panic("beklenmedik cokme (test)")
}

// sorgulaVeYakala, bir sorguyu zincirden gecirip sink'e dusen HAM kaydi
// doner (Start CAGRILMIYOR: kanaldan elle okunuyor). GRUP 7.3'TEN SONRA
// bu HAM kayit CountryCode'u HENUZ TASIMAZ -- ulke cozumu artik Sink'in
// arka plan goroutine'inde yapiliyor (bkz. ulkeonbellek_test.go'daki
// TestUlkeKoduEkle* testleri, o mantigin dogrudan sinandigi yer).
func sorgulaVeYakala(t *testing.T, q QueryLog, ad string, kayitlar []dns.RR) storage.Event {
	t.Helper()

	sink := NewSink(nil, nil, nil, 8, 4, time.Second)
	q.Sink = sink
	q.Next = cevapVeren{kayitlar: kayitlar}

	r := new(dns.Msg)
	r.SetQuestion(dns.Fqdn(ad), dns.TypeA)
	if _, err := q.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	return testSinkOlayiOku(t, sink)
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

// GRUP 7.3: ServeDNS ARTIK GeoIP'YE HIC DOKUNMUYOR -- ulke cozumu Sink'in
// arka plan goroutine'ine tasindi (bkz. sink.go:dongu, ulkeKoduEkle).
// Cevap adresleri dogru toplandigi surece (Answers dolu), CountryCode'un
// bu asamada BOS olmasi BEKLENEN davranis; asil cozum mantigi
// TestUlkeKoduEkle* testlerinde (ulkeonbellek_test.go) sinaniyor.
func TestServeDNSCevapVarsaAnswersDolarAmaUlkeHenuzBos(t *testing.T) {
	q := QueryLog{}

	e := sorgulaVeYakala(t, q, "ornek.uk", []dns.RR{
		test.A("ornek.uk. 300 IN A 81.2.69.142"),
	})

	if e.CountryCode != "" {
		t.Errorf("country_code = %q, ServeDNS asamasinda BOS olmaliydi (sink goroutine'inde doldurulur)", e.CountryCode)
	}
	if len(e.Answers) != 1 || e.Answers[0] != "81.2.69.142" {
		t.Errorf("kayit bozuldu: %+v", e)
	}
}

// Cevapsiz sorgu (NXDOMAIN, HTTPS/tip-65) Answers tasimaz -- bu bir hata
// degil, kayit yine yazilmali.
func TestServeDNSCevapYoksaAnswersBosKalir(t *testing.T) {
	q := QueryLog{}

	e := sorgulaVeYakala(t, q, "cevapsiz.example", nil)

	if len(e.Answers) != 0 {
		t.Errorf("answers = %v, bos olmaliydi", e.Answers)
	}
	if e.QName != "cevapsiz.example" {
		t.Errorf("kayit yazilmadi: %+v", e)
	}
}

// Ayristirilamayan bir cevap adresi (bozuk kayit) panige donusmemeli VE
// Answers'a cop bir deger EKLEMEMELI.
func TestServeDNSGecersizAdresPanikAtmazVeAtlanir(t *testing.T) {
	q := QueryLog{}

	bozuk := &dns.A{
		Hdr: dns.RR_Header{Name: "bozuk.example.", Rrtype: dns.TypeA, Class: dns.ClassINET},
		A:   net.IP{1, 2}, // gecersiz uzunluk
	}
	e := sorgulaVeYakala(t, q, "bozuk.example", []dns.RR{bozuk})

	if len(e.Answers) != 0 {
		t.Errorf("answers = %v, gecersiz adres icin bos olmaliydi", e.Answers)
	}
}

// Cok cevapli bir sorguda (CDN'ler tipik olarak boyle) TUM adresler
// Answers'a girmeli -- "ilkini al" karari artik SONRA (ulkeKoduEkle
// icinde) veriliyor, ServeDNS asamasinda DEGIL.
func TestServeDNSCokCevapliSorguTumAdresleriToplar(t *testing.T) {
	q := QueryLog{}

	e := sorgulaVeYakala(t, q, "cok.example", []dns.RR{
		test.A("cok.example. 300 IN A 81.2.69.142"),
		test.A("cok.example. 300 IN A 89.160.20.112"),
	})

	if len(e.Answers) != 2 || e.Answers[0] != "81.2.69.142" || e.Answers[1] != "89.160.20.112" {
		t.Errorf("answers = %v, [81.2.69.142 89.160.20.112] beklenirdi", e.Answers)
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

	sink := NewSink(nil, nil, nil, 8, 4, time.Second)
	q.Sink = sink

	ctx := context.Background()
	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)
	if _, err := q.ServeDNS(ctx, &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	e := testSinkOlayiOku(t, sink)
	if e.Decision != "block" {
		t.Errorf("decision = %q, block olmaliydi", e.Decision)
	}
	if e.RuleID != "42" {
		t.Errorf("rule_id = %q, 42 olmaliydi", e.RuleID)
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

	sink := NewSink(nil, nil, nil, 8, 4, time.Second)
	q.Sink = sink

	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)
	if _, err := q.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	e := testSinkOlayiOku(t, sink)
	if e.Category != "sosyal_medya" || e.Service != "instagram" {
		t.Errorf("siniflandirma kayda gecmedi: kategori=%q servis=%q", e.Category, e.Service)
	}
}

// GRUP 7.1: iki ayri sorgu (iki ayri recorder havuz cikisi) birbirinin
// KARARINI GORMEMELI -- sync.Pool'dan geri kazanilan recorder'in ONCEKI
// sorgunun karar/msg/hamYazildi degerlerini TASIMADIGINI (reset'in
// GERCEKTEN calistigini) kanitlayan regresyon testi.
func TestServeDNSHavuzdanGeriKazanilanRecorderOncekiKarariTasimaz(t *testing.T) {
	// Birinci sorgu: block karari yazar.
	q1 := QueryLog{Next: kararYazan{aksiyon: "block", kuralID: "1"}}
	sink1 := NewSink(nil, nil, nil, 8, 4, time.Second)
	q1.Sink = sink1
	r1 := new(dns.Msg)
	r1.SetQuestion("engelli.com.", dns.TypeA)
	if _, err := q1.ServeDNS(context.Background(), &test.ResponseWriter{}, r1); err != nil {
		t.Fatalf("ServeDNS (1): %v", err)
	}
	e1 := testSinkOlayiOku(t, sink1)
	if e1.Decision != "block" {
		t.Fatalf("ilk sorgu decision = %q, block olmaliydi", e1.Decision)
	}

	// Ikinci sorgu: HICBIR karar yazmaz (Next dogrudan bos cevap doner).
	// recorder havuzdan GERI KAZANILMIS OLABILIR (Put/Get ayni process
	// icinde) -- reset dogru calismiyorsa birinci sorgunun "block"
	// karari burada SIZARDI.
	q2 := QueryLog{Next: cevapVeren{}}
	sink2 := NewSink(nil, nil, nil, 8, 4, time.Second)
	q2.Sink = sink2
	r2 := new(dns.Msg)
	r2.SetQuestion("temiz.com.", dns.TypeA)
	if _, err := q2.ServeDNS(context.Background(), &test.ResponseWriter{}, r2); err != nil {
		t.Fatalf("ServeDNS (2): %v", err)
	}
	e2 := testSinkOlayiOku(t, sink2)
	if e2.Decision != "allow" {
		t.Errorf("ikinci sorgu decision = %q, allow olmaliydi (havuzdan sizinti supheli)", e2.Decision)
	}
	if e2.RuleID != "" {
		t.Errorf("ikinci sorgu rule_id = %q, bos olmaliydi (havuzdan sizinti supheli)", e2.RuleID)
	}
}

// netip.Addr'a donusum dogru calismali: net.IP -> netip.Addr -> String()
// zincirinin, cevap adresini KAYIPSIZ ve BEKLENEN metin bicimiyle
// tasidigini kanitlar (Grup 7.1'in netip.Addr degisikligi).
// K4 (denetim 2026-09-02): alt halkada panik olursa CoreDNS'in kendi
// ust-seviye kurtarmasi (core/dnsserver/server.go, Server.ServeDNS)
// SERVFAIL donuyordu ama q.Sink.Push'a hic sira gelmiyordu -- sorgu
// hicbir kayitta/sayacta gorunmeden kayboluyordu. Bu test ServeDNS'in
// (1) kaydi panik ONCESINDE Sink'e ittigini, (2) panik sayacini
// artirdigini, (3) panigi OLDUGU GIBI YENIDEN FIRLATTIGINI (CoreDNS'in
// SERVFAIL davranisi bozulmadi) kanitlar.
func TestServeDNSPanikYakalanirKaydedilirVeYenidenFirlatilir(t *testing.T) {
	eski := panikSayisi()

	q := QueryLog{Next: panikliNext{}}
	sink := NewSink(nil, nil, nil, 8, 4, time.Second)
	q.Sink = sink

	r := new(dns.Msg)
	r.SetQuestion("panik.example.", dns.TypeA)

	yakalanan := func() (p any) {
		defer func() { p = recover() }()
		_, _ = q.ServeDNS(context.Background(), &test.ResponseWriter{}, r)
		return nil
	}()

	if yakalanan == nil {
		t.Fatal("ServeDNS panigi yutmus olmamali -- CoreDNS'in SERVFAIL kurtarmasi buna dayaniyor")
	}

	e := testSinkOlayiOku(t, sink)
	if e.QName != "panik.example" {
		t.Errorf("qname = %q, panik.example olmaliydi", e.QName)
	}
	if e.Decision != panikKarari {
		t.Errorf("decision = %q, %q olmaliydi", e.Decision, panikKarari)
	}

	if got := panikSayisi(); got != eski+1 {
		t.Errorf("panikSayisi() = %d, %d olmaliydi", got, eski+1)
	}
}

func TestNetipAddrDonusumuIPv4VeIPv6ForDogru(t *testing.T) {
	ipv4 := net.ParseIP("192.0.2.1").To4()
	a4, ok := netip.AddrFromSlice(ipv4)
	if !ok || a4.String() != "192.0.2.1" {
		t.Errorf("ipv4 donusumu = (%q, %v)", a4, ok)
	}

	ipv6 := net.ParseIP("2001:db8::1").To16()
	a6, ok := netip.AddrFromSlice(ipv6)
	if !ok || a6.String() != "2001:db8::1" {
		t.Errorf("ipv6 donusumu = (%q, %v)", a6, ok)
	}
}

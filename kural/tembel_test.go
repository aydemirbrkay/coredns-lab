package kural

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/coredns/coredns/plugin/pkg/dnstest"
	"github.com/coredns/coredns/plugin/test"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/internal/geoflag"
	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/internal/sorgubaglam"
)

// Fixture: 81.2.69.142 -> GB, 89.160.20.112 -> SE.
func geoFixtureYukle(t *testing.T) {
	t.Helper()
	veri, err := os.ReadFile(filepath.Join("..", "internal", "geoflag", "testdata", "GeoIP2-Country-Test.mmdb"))
	if err != nil {
		t.Fatal(err)
	}
	if err := geoflag.Varsayilan().Reload(veri); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { geoflag.Varsayilan().Close() })
}

// sayanNext, zincirin asagisini (cache -> forward) taklit eder.
//
// Yakalanip yakalanmadigi DAVRANISLA olculur: yazdigi an yanit istemciye
// (istemci kaydedicisine) ulasti mi? Yazici turune bakilamaz --
// plugin.NextOrFailure her hopta yaziciyi kendi pluginWriter'iyla sarar.
type sayanNext struct {
	cagri         int
	ip            string // "" ise HICBIR SEY yazmaz
	rcode         int    // yazilan mesajin rcode'u
	donus         int
	hata          error
	istemci       *dnstest.Recorder
	dogrudanYazdi bool
}

func (s *sayanNext) Name() string { return "sayan" }

func (s *sayanNext) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	s.cagri++
	if s.ip != "" {
		m := new(dns.Msg)
		m.SetRcode(r, s.rcode)
		rr, _ := dns.NewRR(r.Question[0].Name + " 60 IN A " + s.ip)
		m.Answer = []dns.RR{rr}
		w.WriteMsg(m)
		s.dogrudanYazdi = s.istemci != nil && s.istemci.Msg != nil
	}
	return s.donus, s.hata
}

func tembelProfil(t *testing.T, kurallar string) {
	t.Helper()
	pol, err := ayristirVeDogrula([]byte(`{"ad":"varsayilan","yonlendirmeler":[],"kurallar":` + kurallar + `}`))
	if err != nil {
		t.Fatalf("profil: %v", err)
	}
	Takas(pol)
	t.Cleanup(func() { Takas(nil) })
}

type tembelSonuc struct {
	rec   *dnstest.Recorder
	rcode int
	err   error
	karar *karar.Karar
	qc    *sorgubaglam.QueryContext
}

func tembelSorgu(next *sayanNext, istemciUlke string) tembelSonuc {
	r := new(dns.Msg)
	r.SetQuestion("site.ornek.", dns.TypeA)
	qc := sorgubaglam.YeniQueryContext("site.ornek.", net.ParseIP("10.0.0.5"), "", "")
	qc.IstemciUlke = istemciUlke
	kd := &karar.Karar{}
	ctx := karar.Ekle(sorgubaglam.Ekle(context.Background(), &qc), kd)
	rec := dnstest.NewRecorder(&test.ResponseWriter{})
	next.istemci = rec
	rcode, err := Handler{Next: next}.ServeDNS(ctx, rec, r)
	return tembelSonuc{rec: rec, rcode: rcode, err: err, karar: kd, qc: &qc}
}

func ilkA(t *testing.T, m *dns.Msg) string {
	t.Helper()
	if m == nil || len(m.Answer) == 0 {
		t.Fatal("yanit yok")
	}
	a, ok := m.Answer[0].(*dns.A)
	if !ok {
		t.Fatalf("ilk kayit A degil: %v", m.Answer[0])
	}
	return a.A.String()
}

const (
	engelleGB = `{"id":1,"ad":"gb","aksiyon":"block","block_bicimi":"ZERO_IP","kosul":{"combinator":"and","rules":[{"field":"cevap_ulke","operator":"=","value":"GB"}]}}`
	engelleSE = `{"id":2,"ad":"se","aksiyon":"block","block_bicimi":"ZERO_IP","kosul":{"combinator":"and","rules":[{"field":"cevap_ulke","operator":"=","value":"SE"}]}}`
)

// Ulke kurali olmayan profilde hicbir sey degismez: yakalama yok, zincir
// bir kez ve GERCEK yaziciyla cagrilir.
func TestTembelUlkeKuraliYokkenNextYakalamasizBirKezCagrilir(t *testing.T) {
	geoFixtureYukle(t)
	tembelProfil(t, `[{"id":1,"ad":"d","aksiyon":"block","block_bicimi":"ZERO_IP","kosul":{"combinator":"and","rules":[{"field":"domain","operator":"=","value":"baska.com"}]}}]`)
	next := &sayanNext{ip: "81.2.69.142"}
	s := tembelSorgu(next, "")
	if next.cagri != 1 {
		t.Fatalf("next %d kez cagrildi", next.cagri)
	}
	if !next.dogrudanYazdi {
		t.Fatal("ulke kurali yokken yanit dogrudan istemciye gitmeli, yakalanmamali")
	}
	if ip := ilkA(t, s.rec.Msg); ip != "81.2.69.142" {
		t.Fatalf("yanit = %s", ip)
	}
}

func TestTembelCevapUlkeEslesinceEngellerYakalananiAtar(t *testing.T) {
	geoFixtureYukle(t)
	tembelProfil(t, `[`+engelleGB+`]`)
	next := &sayanNext{ip: "81.2.69.142"}
	s := tembelSorgu(next, "")
	if next.cagri != 1 {
		t.Fatalf("next %d kez cagrildi", next.cagri)
	}
	if next.dogrudanYazdi {
		t.Fatal("cevap_ulke kurali icin yanit YAKALANMALIYDI (istemciye dogrudan gitti)")
	}
	if ip := ilkA(t, s.rec.Msg); ip != "0.0.0.0" {
		t.Fatalf("engellenen yanit %s, beklenen 0.0.0.0", ip)
	}
	if s.rcode != dns.RcodeSuccess || s.karar.Aksiyon != karar.Block {
		t.Fatalf("rcode=%d karar=%q", s.rcode, s.karar.Aksiyon)
	}
	if !s.qc.CevapCozuldu || !slices.Equal(s.qc.CevapUlkeleri, []string{"gb"}) {
		t.Fatalf("qc cevap = %v/%v", s.qc.CevapCozuldu, s.qc.CevapUlkeleri)
	}
}

// Upstream'e EN FAZLA BIR KEZ: ikinci ulke kurali ayni yakalanan yanitla
// degerlendirilir.
func TestTembelIkinciUlkeKuraliAyniYanitlaDegerlendirilir(t *testing.T) {
	geoFixtureYukle(t)
	tembelProfil(t, `[`+engelleSE+`,`+engelleGB+`]`)
	next := &sayanNext{ip: "81.2.69.142"}
	s := tembelSorgu(next, "")
	if next.cagri != 1 {
		t.Fatalf("next %d kez cagrildi, beklenen 1", next.cagri)
	}
	if ip := ilkA(t, s.rec.Msg); ip != "0.0.0.0" {
		t.Fatalf("ikinci kural engellemeliydi, yanit %s", ip)
	}
}

func TestTembelEslesmeYoksaYakalananYazilir(t *testing.T) {
	geoFixtureYukle(t)
	tembelProfil(t, `[`+engelleSE+`]`)
	next := &sayanNext{ip: "81.2.69.142"}
	s := tembelSorgu(next, "")
	if ip := ilkA(t, s.rec.Msg); ip != "81.2.69.142" {
		t.Fatalf("yakalanan yanit yazilmali, %s", ip)
	}
	if s.rcode != dns.RcodeSuccess || s.err != nil {
		t.Fatalf("rcode=%d err=%v", s.rcode, s.err)
	}
}

func TestTembelIzinVerKuraliYakalananiYazar(t *testing.T) {
	geoFixtureYukle(t)
	tembelProfil(t, `[{"id":1,"ad":"izin","aksiyon":"allow","kosul":{"combinator":"and","rules":[{"field":"cevap_ulke","operator":"=","value":"GB"}]}},`+
		`{"id":2,"ad":"hepsi","aksiyon":"block","block_bicimi":"ZERO_IP","kosul":{"combinator":"and","rules":[{"field":"domain","operator":"=","value":"site.ornek"}]}}]`)
	next := &sayanNext{ip: "81.2.69.142"}
	s := tembelSorgu(next, "")
	if next.cagri != 1 {
		t.Fatalf("next %d kez cagrildi", next.cagri)
	}
	if ip := ilkA(t, s.rec.Msg); ip != "81.2.69.142" {
		t.Fatalf("izin verilen yanit %s", ip)
	}
	if s.karar.Aksiyon != karar.Allow {
		t.Fatalf("karar = %q", s.karar.Aksiyon)
	}
}

// Zincir YAZMADAN hata donerse (ust akis coktu) kod aynen doner, sunucu
// SERVFAIL'i kendisi yazar.
func TestTembelZincirYazmadanHataDonerseKodAynenDoner(t *testing.T) {
	geoFixtureYukle(t)
	tembelProfil(t, `[`+engelleGB+`]`)
	hata := errors.New("upstream yok")
	next := &sayanNext{donus: dns.RcodeServerFailure, hata: hata}
	s := tembelSorgu(next, "")
	if s.rcode != dns.RcodeServerFailure || !errors.Is(s.err, hata) {
		t.Fatalf("rcode=%d err=%v", s.rcode, s.err)
	}
	if s.rec.Msg != nil {
		t.Fatal("yazilmamis yanitta bir sey yazilmamali")
	}
}

// Review Focus / spec S5 not 1: alt eklenti yanit YAZIP ClientWrite-disi
// kod dondururse, yakalanani yazdiktan sonra o kodu donmek sunucunun
// ikinci bir paket yazmasina yol acardi. Handler RcodeSuccess donmeli.
func TestTembelYazanAltEklentininHataKoduYutulur(t *testing.T) {
	geoFixtureYukle(t)
	tembelProfil(t, `[`+engelleSE+`]`)
	next := &sayanNext{ip: "81.2.69.142", rcode: dns.RcodeServerFailure, donus: dns.RcodeServerFailure}
	s := tembelSorgu(next, "")
	if s.rcode != dns.RcodeSuccess || s.err != nil {
		t.Fatalf("rcode=%d err=%v, beklenen RcodeSuccess/nil", s.rcode, s.err)
	}
	if s.rec.Msg == nil || s.rec.Msg.Rcode != dns.RcodeServerFailure {
		t.Fatal("yakalanan SERVFAIL mesaji istemciye aynen yazilmaliydi")
	}
}

// Tembel cozum artik YAPRAK seviyesinde: kuralin BASKA bir kosulu
// (domain) zaten sonucu belirlemisse (kisa devre), cevap_ulke yapragina
// hic ULASILMAZ ve upstream'e HIC GIDILMEZ. Eskiden bu, KURAL
// DUZEYINDE kosulsuzca tetikleniyordu -- site.ornek gibi ALAKASIZ bir
// sorgu, ustteki kuralin domain kosulu tutmasa bile upstream'in
// gecikmesini (yavaş/cokmus olabilir) yasiyordu (bulgu 1b-1/Ana1-4).
func TestTembelCozumKisaDevredeUpstreamaGitmez(t *testing.T) {
	geoFixtureYukle(t)
	tembelProfil(t, `[
		{"id":1,"ad":"ulke","aksiyon":"block","block_bicimi":"ZERO_IP","kosul":{"combinator":"and","rules":[
			{"field":"domain","operator":"=","value":"baska.com"},
			{"field":"cevap_ulke","operator":"=","value":"GB"}
		]}},
		{"id":2,"ad":"direkt","aksiyon":"block","block_bicimi":"NXDOMAIN","kosul":{"combinator":"and","rules":[
			{"field":"domain","operator":"=","value":"site.ornek"}
		]}}
	]`)
	next := &sayanNext{ip: "81.2.69.142"}
	s := tembelSorgu(next, "")
	if next.cagri != 0 {
		t.Fatalf("ilk kuralin domain kosulu eslesmezken (kisa devre) upstream'e HIC gidilmemeliydi, cagri=%d", next.cagri)
	}
	if s.rcode != dns.RcodeSuccess {
		t.Fatalf("rcode=%d", s.rcode)
	}
	if s.karar.Aksiyon != karar.Block {
		t.Fatalf("ikinci kural (direkt domain eslesmesi) engellemeliydi, karar=%q", s.karar.Aksiyon)
	}
}

func TestTembelIstemciUlkesiCozumlemeGerektirmez(t *testing.T) {
	geoFixtureYukle(t)
	tembelProfil(t, `[{"id":1,"ad":"i","aksiyon":"block","block_bicimi":"ZERO_IP","kosul":{"combinator":"and","rules":[{"field":"istemci_ulke","operator":"=","value":"GB"}]}}]`)
	next := &sayanNext{ip: "81.2.69.142"}
	s := tembelSorgu(next, "gb")
	if next.cagri != 0 {
		t.Fatalf("istemci ulkesi icin zincir cagrilmamaliydi (%d)", next.cagri)
	}
	if ip := ilkA(t, s.rec.Msg); ip != "0.0.0.0" {
		t.Fatalf("yanit %s, beklenen 0.0.0.0", ip)
	}
}

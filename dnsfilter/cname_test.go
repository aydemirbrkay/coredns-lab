package dnsfilter

import (
	"context"
	"net"
	"testing"

	"github.com/coredns/coredns/plugin/test"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// cnameZinciriHalka, sabit bir CNAME zinciri + A kaydi dondurur: sorulan
// addan baslayip Hedefler'i sirayla CNAME'ler, son elemanda A kaydiyla
// biter. Gercek bir izleyici/reklam alaninin "once izinli bir isim sor,
// CNAME ile engellenene yonlen" davranisini simule eder.
type cnameZinciriHalka struct {
	cagrildi bool
	Hedefler []string
}

func (c *cnameZinciriHalka) Name() string { return "cnameZinciriHalka" }

func (c *cnameZinciriHalka) ServeDNS(_ context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	c.cagrildi = true
	m := new(dns.Msg)
	m.SetReply(r)

	onceki := r.Question[0].Name
	for _, hedef := range c.Hedefler {
		hedefFqdn := dns.Fqdn(hedef)
		m.Answer = append(m.Answer, &dns.CNAME{
			Hdr:    dns.RR_Header{Name: onceki, Rrtype: dns.TypeCNAME, Class: dns.ClassINET, Ttl: 300},
			Target: hedefFqdn,
		})
		onceki = hedefFqdn
	}
	if len(c.Hedefler) > 0 {
		m.Answer = append(m.Answer, &dns.A{
			Hdr: dns.RR_Header{Name: onceki, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 300},
			A:   net.ParseIP("93.184.216.34"),
		})
	}
	_ = w.WriteMsg(m)
	return dns.RcodeSuccess, nil
}

// boşHalka, hicbir cevap yazmayan sahte sonraki halka -- Next'in hata/bos
// gecis durumunu simule eder.
type bosHalka struct{ cagrildi bool }

func (b *bosHalka) Name() string { return "bosHalka" }
func (b *bosHalka) ServeDNS(_ context.Context, _ dns.ResponseWriter, _ *dns.Msg) (int, error) {
	b.cagrildi = true
	return dns.RcodeServerFailure, nil
}

// cnameIle, verilen kurallar/siniflarla bir durum kurar ama Next'i CNAME
// zinciri donduren sahte halkayla degistirir.
func cnameIle(t *testing.T, hedefler []string, kurallar []storage.Kural, siniflar map[string]Siniflandirma) (*DNSFilter, *cnameZinciriHalka) {
	t.Helper()
	f, _ := durumla(t, kurallar, siniflar)
	c := &cnameZinciriHalka{Hedefler: hedefler}
	f.Next = c
	return f, c
}

// KRITIK SENARYO: sorulan adin kendisi icin kural yok ama CNAME zinciri
// engellenen bir alana yonleniyor. Bu, izleme/reklam alanlarinin bilinen
// atlatma yontemi -- cevap elimize gecmeden goremeyiz.
func TestCnameZinciriEngellenenHedefeYonlendirirseNxdomainDoner(t *testing.T) {
	f, alt := cnameIle(t,
		[]string{"engellenen.com"},
		[]storage.Kural{{ID: 1, Hedef: "engellenen.com", Aksiyon: "block"}},
		nil,
	)

	msg, k, rcode := sorgula(t, f, "izin-verilen.com")

	if !alt.cagrildi {
		t.Fatal("Next hic cagrilmadi; CNAME zincirini kontrol etmek icin cagrilmaliydi")
	}
	if msg == nil || msg.Rcode != dns.RcodeNameError {
		t.Errorf("NXDOMAIN beklenirdi: %+v", msg)
	}
	if rcode != dns.RcodeNameError {
		t.Errorf("donen rcode = %s", dns.RcodeToString[rcode])
	}
	if k.Aksiyon != karar.Block || k.KuralID != "1" {
		t.Errorf("aksiyon=%q kural=%q, block/1 olmaliydi", k.Aksiyon, k.KuralID)
	}
}

// CNAME zincirinde hic kural eslesmiyorsa cevap OLDUGU GIBI istemciye
// gecmeli -- gercek IP dahil.
func TestCnameZincirindeKuralYoksaCevapOlduguGibiGecer(t *testing.T) {
	f, alt := cnameIle(t,
		[]string{"cdn.ornek.net"},
		nil, nil,
	)

	msg, k, _ := sorgula(t, f, "izin-verilen.com")

	if !alt.cagrildi {
		t.Fatal("Next cagrilmadi")
	}
	if msg == nil || len(msg.Answer) != 2 {
		t.Fatalf("CNAME + A cevabi beklenirdi: %+v", msg)
	}
	if _, ok := msg.Answer[0].(*dns.CNAME); !ok {
		t.Errorf("ilk kayit CNAME degil: %T", msg.Answer[0])
	}
	if k.Aksiyon != karar.Allow {
		t.Errorf("aksiyon = %q, allow olmaliydi", k.Aksiyon)
	}
}

// CNAME hedefi "deny" kuraliyla eslesirse uyari adresi donmeli, gercek
// cevap DEGIL.
func TestCnameZinciriDenyIleUyariAdresiDondurur(t *testing.T) {
	f, _ := cnameIle(t,
		[]string{"reklam.ornek.net"},
		[]storage.Kural{{ID: 2, Hedef: "reklam.ornek.net", Aksiyon: "deny"}},
		nil,
	)

	msg, k, _ := sorgula(t, f, "izin-verilen.com")

	if msg == nil || len(msg.Answer) != 1 {
		t.Fatalf("tek A (uyari) cevabi beklenirdi: %+v", msg)
	}
	a, ok := msg.Answer[0].(*dns.A)
	if !ok || !a.A.Equal(net.ParseIP("192.168.1.10")) {
		t.Errorf("cevap uyari IP'si olmaliydi: %+v", msg.Answer[0])
	}
	if k.Aksiyon != karar.Deny || k.KuralID != "2" {
		t.Errorf("aksiyon=%q kural=%q", k.Aksiyon, k.KuralID)
	}
}

// Zincirde birden fazla CNAME varsa hepsi sirayla denenir -- ilk halka
// kuralsiz, ikinci halka engelli olsa bile yakalanmali.
func TestCnameZinciriBirdenFazlaHalkaHepsiDenenir(t *testing.T) {
	f, _ := cnameIle(t,
		[]string{"ara-katman.ornek.net", "engellenen.com"},
		[]storage.Kural{{ID: 3, Hedef: "engellenen.com", Aksiyon: "block"}},
		nil,
	)

	msg, k, _ := sorgula(t, f, "izin-verilen.com")

	if msg == nil || msg.Rcode != dns.RcodeNameError {
		t.Errorf("ikinci halkadaki engel yakalanmadi: %+v", msg)
	}
	if k.KuralID != "3" {
		t.Errorf("kural = %q, 3 olmaliydi", k.KuralID)
	}
}

// CNAME hedefinde "watch" kurali varsa zincir KESILMEMELI (gercek cevap
// gecmeli) ama karar watch olarak etiketlenmeli.
func TestCnameZinciriWatchZinciriKesmezAmaEtiketler(t *testing.T) {
	f, alt := cnameIle(t,
		[]string{"izlenen.ornek.net"},
		[]storage.Kural{{ID: 4, Hedef: "izlenen.ornek.net", Aksiyon: "watch"}},
		nil,
	)

	msg, k, _ := sorgula(t, f, "izin-verilen.com")

	if !alt.cagrildi {
		t.Error("watch zinciri kesti")
	}
	if msg == nil || len(msg.Answer) != 2 {
		t.Errorf("gercek cevap gecmeliydi: %+v", msg)
	}
	if k.Aksiyon != karar.Watch || k.KuralID != "4" {
		t.Errorf("aksiyon=%q kural=%q, watch/4 olmaliydi", k.Aksiyon, k.KuralID)
	}
}

// CNAME hedefinin KENDI siniflandirmasi (kategori/servis) de kural
// motorundan gecmeli -- sorunun degil, HEDEFIN siniflandirmasi kullanilir.
func TestCnameZinciriHedefinSiniflandirmasiylaEslesir(t *testing.T) {
	f, _ := cnameIle(t,
		[]string{"cdninstagram.com"},
		[]storage.Kural{{ID: 10, HedefTipi: "kategori", Hedef: "sosyal_medya", Aksiyon: "block"}},
		ornekSiniflar, // cdninstagram.com -> sosyal_medya/instagram
	)

	msg, k, _ := sorgula(t, f, "izin-verilen.com")

	if msg == nil || msg.Rcode != dns.RcodeNameError {
		t.Errorf("kategori kurali CNAME hedefinde de calismaliydi: %+v", msg)
	}
	if k.KuralID != "10" {
		t.Errorf("kural = %q, 10 olmaliydi", k.KuralID)
	}
}

// Next hicbir cevap yazmazsa (hata/bos gecis) dnsfilter cokmemeli, alinan
// rcode'u oldugu gibi dondurmeli.
func TestCnameZinciriNextHicbirSeyYazmazsaCokmez(t *testing.T) {
	d := bosGlobalDurum()
	alt := &bosHalka{}
	f := &DNSFilter{Next: alt}
	f.DurumuAyarla(d)

	ctx := karar.Ekle(context.Background(), &karar.Karar{})
	r := new(dns.Msg)
	r.SetQuestion(dns.Fqdn("izin-verilen.com"), dns.TypeA)
	y := &yakalayici{ResponseWriter: &test.ResponseWriter{}}
	rcode, err := f.ServeDNS(ctx, y, r)
	if err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	if !alt.cagrildi {
		t.Error("Next cagrilmadi")
	}
	if rcode != dns.RcodeServerFailure {
		t.Errorf("rcode = %s, SERVFAIL olmaliydi", dns.RcodeToString[rcode])
	}
	if y.msg != nil {
		t.Errorf("hicbir cevap yazilmamaliydi: %+v", y.msg)
	}
}

// Dogrudan sorunun kendisi icin kural varsa (block/deny) Next HIC
// cagrilmamali -- CNAME kontrolu icin cevap sormaya gerek yok, zaten
// kesin karar var. (Regresyon kontrolu: mevcut TestBlockNxdomainDondururVeZinciriKeser
// ile ayni ilke, burada CNAME donduren bir Next ile tekrarlaniyor.)
func TestCnameKontroluDogrudanKuralVarsaAtlanir(t *testing.T) {
	f, alt := cnameIle(t,
		[]string{"zararsiz.ornek.net"},
		[]storage.Kural{{ID: 5, Hedef: "izin-verilen.com", Aksiyon: "block"}},
		nil,
	)

	sorgula(t, f, "izin-verilen.com")

	if alt.cagrildi {
		t.Error("dogrudan kural varken Next cagrildi; gereksiz cevap sorgusu")
	}
}

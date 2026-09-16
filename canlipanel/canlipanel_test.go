package canlipanel

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/coredns/coredns/plugin/test"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/internal/redisdepo"
)

func cevapMsg() *dns.Msg {
	m := new(dns.Msg)
	m.Answer = []dns.RR{test.A("instagram.com.	60	IN	A	157.240.221.174")}
	return m
}

// --------------------------------------------------------------------
// satirYaz
// --------------------------------------------------------------------

func TestSatirYazKatalogBilgisiniBasar(t *testing.T) {
	var buf bytes.Buffer
	zaman := time.Date(2026, 9, 16, 14, 30, 0, 0, time.UTC)

	satirYaz(&buf, zaman, "10.38.0.5", "instagram.com", answerIPler(cevapMsg()),
		"sosyal_medya", "instagram", "block")

	cikti := buf.String()
	for _, beklenen := range []string{
		"10.38.0.5", "instagram.com", "157.240.221.174",
		"kategori=sosyal_medya", "platform=instagram", "aksiyon=block",
	} {
		if !strings.Contains(cikti, beklenen) {
			t.Errorf("cikti %q icermeliydi: %q", cikti, beklenen)
		}
	}
}

// Redis'te kayit yoksa (bos string) sutunlar "-" basmali -- terminalde
// "veri yok" acikca gorunsun.
func TestSatirYazBosKatalogTireBasar(t *testing.T) {
	var buf bytes.Buffer
	satirYaz(&buf, time.Now(), "10.38.0.5", "bilinmeyen.example", nil, "", "", "")

	cikti := buf.String()
	for _, beklenen := range []string{"kategori=-", "platform=-", "aksiyon=-"} {
		if !strings.Contains(cikti, beklenen) {
			t.Errorf("cikti %q icermeliydi: %q", cikti, beklenen)
		}
	}
}

// --------------------------------------------------------------------
// ServeDNS
// --------------------------------------------------------------------

type sahteIstemci struct {
	kayit   redisdepo.Kayit
	bulundu bool
}

func (s sahteIstemci) Ara(ctx context.Context, alanAdi string) (redisdepo.Kayit, bool) {
	return s.kayit, s.bulundu
}

// Redis alani NIL iken (dogrudan struct kurulumu) ServeDNS
// PANIKLEMEMELI ve DNS yanitini degistirmeden ILETMELI -- fail-open'in
// en temel garantisi.
func TestServeDNSRedisNilIkenCalismayaDevamEder(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		return dns.RcodeSuccess, w.WriteMsg(cevapMsg())
	})

	var buf bytes.Buffer
	p := CanliPanel{Next: next, Cikti: &buf} // Redis alani ZATEN nil

	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	rcode, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r)
	if err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	if rcode != dns.RcodeSuccess {
		t.Errorf("rcode = %d, beklenen RcodeSuccess", rcode)
	}
	if !strings.Contains(buf.String(), "kategori=-") {
		t.Errorf("Redis yokken sutunlar '-' olmali: %q", buf.String())
	}
}

// Redis'te kayit bulunursa log satirina kategori/platform/aksiyon
// GECMELI -- bu dilimin butun amaci.
func TestServeDNSRedisKaydiBulunursaSatiraGecer(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		return dns.RcodeSuccess, w.WriteMsg(cevapMsg())
	})

	var buf bytes.Buffer
	p := CanliPanel{
		Next:  next,
		Cikti: &buf,
		Redis: sahteIstemci{
			kayit:   redisdepo.Kayit{Kategori: "sosyal_medya", Platform: "instagram", Aksiyon: "block"},
			bulundu: true,
		},
	}

	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	cikti := buf.String()
	for _, beklenen := range []string{"kategori=sosyal_medya", "platform=instagram", "aksiyon=block"} {
		if !strings.Contains(cikti, beklenen) {
			t.Errorf("cikti %q icermeliydi: %q", cikti, beklenen)
		}
	}
}

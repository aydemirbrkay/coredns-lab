package canlipanel

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/coredns/coredns/plugin/test"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/internal/sorgudepo"
)

// --------------------------------------------------------------------
// answerIPler
// --------------------------------------------------------------------

// Gercek cevaplar CNAME + A/AAAA karisik gelir; CNAME satiri adres
// listesine KARISMAMALI, yoksa panelde IP yerine alan adi gorunur.
func TestAnswerIPlerCNAMEyiAtlarAdresleriToplar(t *testing.T) {
	m := new(dns.Msg)
	m.Answer = []dns.RR{
		test.CNAME("instagram.com.	60	IN	CNAME	cdn.instagram.com."),
		test.A("cdn.instagram.com.	60	IN	A	157.240.221.174"),
		test.AAAA("cdn.instagram.com.	60	IN	AAAA	2a03:2880:f10c:83:face:b00c:0:25de"),
	}

	ipler := answerIPler(m)

	if len(ipler) != 2 {
		t.Fatalf("adres sayisi = %d, beklenen 2 (CNAME sayilmamali): %v", len(ipler), ipler)
	}
	if ipler[0].String() != "157.240.221.174" {
		t.Errorf("ipler[0] = %s, beklenen 157.240.221.174", ipler[0])
	}
	if ipler[1].String() != "2a03:2880:f10c:83:face:b00c:0:25de" {
		t.Errorf("ipler[1] = %s, beklenen 2a03:2880:f10c:83:face:b00c:0:25de", ipler[1])
	}
}

// Cevapsiz sorgu (NXDOMAIN, bos NOERROR) icin nil doner -- hata degil.
func TestAnswerIPlerBosCevapNilDondurur(t *testing.T) {
	if ipler := answerIPler(new(dns.Msg)); ipler != nil {
		t.Fatalf("ipler = %v, beklenen nil", ipler)
	}
}

// nil msg (cevap hic yazilmadi) de guvenle nil dondurmeli.
func TestAnswerIPlerNilMesajPanikAtmaz(t *testing.T) {
	if ipler := answerIPler(nil); ipler != nil {
		t.Fatalf("ipler = %v, beklenen nil", ipler)
	}
}

// --------------------------------------------------------------------
// satirYaz
// --------------------------------------------------------------------

// Bir satirda cihaz, alan adi ve adresler okunabilir olmali --
// panelin butun amaci bu. Kategori/platform YOK -- basit tasarim.
func TestSatirYazCihazAlanVeAdresleriBasar(t *testing.T) {
	var buf bytes.Buffer
	zaman := time.Date(2026, 9, 15, 14, 30, 0, 0, time.UTC)

	satirYaz(&buf, zaman, "10.38.0.5", "instagram.com", answerIPler(cevapMsg()))

	cikti := buf.String()
	for _, beklenen := range []string{"10.38.0.5", "instagram.com", "157.240.221.174"} {
		if !strings.Contains(cikti, beklenen) {
			t.Errorf("cikti %q icermeliydi: %q", cikti, beklenen)
		}
	}
}

// Adres cozulmemis (bos) sorgu icin panik atmamali, satir yine
// yazilmali.
func TestSatirYazBosAdresPanikAtmaz(t *testing.T) {
	var buf bytes.Buffer
	satirYaz(&buf, time.Now(), "10.38.0.5", "bilinmeyen.example", nil)
	if !strings.Contains(buf.String(), "bilinmeyen.example") {
		t.Errorf("cikti alan adini icermiyor: %q", buf.String())
	}
}

func cevapMsg() *dns.Msg {
	m := new(dns.Msg)
	m.Answer = []dns.RR{test.A("instagram.com.	60	IN	A	157.240.221.174")}
	return m
}

// --------------------------------------------------------------------
// ServeDNS
// --------------------------------------------------------------------

func testDepo(t *testing.T) *sorgudepo.Depo {
	t.Helper()
	d, err := sorgudepo.Ac(t.TempDir(), 16<<20)
	if err != nil {
		t.Fatalf("Ac: %v", err)
	}
	t.Cleanup(func() { d.Kapat() })
	return d
}

// ServeDNS, GERCEK sorguyu Next'e ILETMELI (engelleme yok) ve gelen
// cevabi degistirmeden dondurmeli -- bu eklenti yalnizca IZLIYOR.
func TestServeDNSNextiDegistirmedenIletir(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		return dns.RcodeSuccess, w.WriteMsg(cevapMsg())
	})

	var buf bytes.Buffer
	p := CanliPanel{Next: next, Depo: testDepo(t), Cikti: &buf}

	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)
	w := &test.ResponseWriter{}

	rcode, err := p.ServeDNS(context.Background(), w, r)
	if err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	if rcode != dns.RcodeSuccess {
		t.Errorf("rcode = %d, beklenen RcodeSuccess", rcode)
	}
}

// Sorgu geldiginde satirda cihaz + alan adi + adresler GORUNMELI.
func TestServeDNSSorguSatirYazar(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		return dns.RcodeSuccess, w.WriteMsg(cevapMsg())
	})

	var buf bytes.Buffer
	p := CanliPanel{Next: next, Depo: testDepo(t), Cikti: &buf}

	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)
	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	cikti := buf.String()
	for _, beklenen := range []string{"instagram.com", "157.240.221.174", "10.240.0.1"} {
		if !strings.Contains(cikti, beklenen) {
			t.Errorf("cikti %q icermeliydi: %q", cikti, beklenen)
		}
	}
}

// ServeDNS SONRASI, sorgu LMDB'ye de yazilmis olmali -- "LMDB ile
// gorunturleme" gereksinimi bu.
func TestServeDNSSorguyuLMDByeYazar(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		return dns.RcodeSuccess, w.WriteMsg(cevapMsg())
	})

	depo := testDepo(t)
	p := CanliPanel{Next: next, Depo: depo, Cikti: &bytes.Buffer{}}

	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)
	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	s, bulundu, err := depo.Getir("instagram.com")
	if err != nil {
		t.Fatalf("Getir: %v", err)
	}
	if !bulundu {
		t.Fatal("sorgu LMDB'ye yazilmamis")
	}
	if s.Cihaz != "10.240.0.1" {
		t.Errorf("Cihaz = %q, beklenen 10.240.0.1", s.Cihaz)
	}
	if len(s.IPler) != 1 || s.IPler[0] != "157.240.221.174" {
		t.Errorf("IPler = %v", s.IPler)
	}
}

// Cevapsiz sorgu (adres yok) da satir olarak gorunmeli -- kullanicinin
// "gelen sorgularin hepsi gozukecek" istegi.
func TestServeDNSAdressizSorguDaSatirYazar(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		m := new(dns.Msg)
		m.SetReply(r)
		return dns.RcodeSuccess, w.WriteMsg(m)
	})

	var buf bytes.Buffer
	p := CanliPanel{Next: next, Depo: testDepo(t), Cikti: &buf}

	r := new(dns.Msg)
	r.SetQuestion("bilinmeyen-alan-adi-12345.example.", dns.TypeA)
	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	if !strings.Contains(buf.String(), "bilinmeyen-alan-adi-12345.example") {
		t.Errorf("adressiz sorgu satir olarak yazilmadi: %q", buf.String())
	}
}

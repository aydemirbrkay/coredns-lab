package kural

import (
	"context"
	"net"
	"testing"

	"github.com/coredns/coredns/plugin/test"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/internal/sorgubaglam"
)

// ctxKur, sorgukaydi'nin GERCEKTE yaptigi seyi taklit eder: QueryContext
// ve Karar tasiyicisini ctx'e NextOrFailure'dan ONCE koyar.
func ctxKur(domain, istemciIP, kategori, platform string) (context.Context, *karar.Karar) {
	qc := sorgubaglam.YeniQueryContext(domain+".", net.ParseIP(istemciIP), kategori, platform)
	ctx := sorgubaglam.Ekle(context.Background(), &qc)
	k := &karar.Karar{}
	ctx = karar.Ekle(ctx, k)
	return ctx, k
}

func basitProfilKur(kurallar ...Kural) {
	for i := range kurallar {
		if err := kurallar[i].Kosul.Bagla(); err != nil {
			panic(err)
		}
	}
	Takas(&Profil{Ad: "test", Kurallar: kurallar})
}

func yaprak(alan, op, deger string) Dugum {
	return Dugum{YaprakMi: true, Alan: alan, Operator: op, Deger: deger}
}
func grup(cocuklar ...Dugum) Dugum {
	return Dugum{Combinator: "and", Cocuklar: cocuklar}
}

func TestServeDNSPolitikaYoksaAllowGibiCalisir(t *testing.T) {
	Takas(nil) // politika HIC yuklenmemis gibi

	cagrildi := false
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		cagrildi = true
		return dns.RcodeSuccess, nil
	})
	h := Handler{Next: next}

	ctx, _ := ctxKur("instagram.com", "10.38.0.14", "", "")
	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	h.ServeDNS(ctx, &test.ResponseWriter{}, r)
	if !cagrildi {
		t.Fatal("politika yokken Next CAGRILMALIYDI (fail-open)")
	}
}

func TestServeDNSAllowKuraliNextCagirir(t *testing.T) {
	basitProfilKur(Kural{ID: 1, Ad: "izin", Aksiyon: Allow, Kosul: grup(yaprak("domain", "=", "instagram.com"))})

	cagrildi := false
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		cagrildi = true
		return dns.RcodeSuccess, nil
	})
	h := Handler{Next: next}

	ctx, _ := ctxKur("instagram.com", "10.38.0.14", "", "")
	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	h.ServeDNS(ctx, &test.ResponseWriter{}, r)
	if !cagrildi {
		t.Fatal("allow kurali eslesince Next CAGRILMALIYDI")
	}
}

func TestServeDNSBlockKuraliNextiCAGIRMAZVeYanitYazar(t *testing.T) {
	basitProfilKur(Kural{
		ID: 1, Ad: "engelle", Aksiyon: Block, BlockBicimi: "ZERO_IP",
		Kosul: grup(yaprak("domain", "=", "instagram.com")),
	})

	cagrildi := false
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		cagrildi = true
		return dns.RcodeSuccess, nil
	})
	h := Handler{Next: next}

	ctx, _ := ctxKur("instagram.com", "10.38.0.14", "", "")
	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	yw := &test.ResponseWriter{}
	rcode, err := h.ServeDNS(ctx, yw, r)
	if err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	if cagrildi {
		t.Fatal("block kurali eslesince Next ASLA cagrilmamali")
	}
	if rcode != dns.RcodeSuccess {
		t.Fatalf("kendi yanitini yazan eklenti RcodeSuccess donmeli (CoreDNS gelenegi), gelen: %d", rcode)
	}
}

func TestServeDNSYonlendirKararaDenyYazar(t *testing.T) {
	basitProfilKur(Kural{
		ID: 1, Ad: "yonlendir", Aksiyon: Yonlendir, HedefID: 1,
		Kosul: grup(yaprak("domain", "=", "instagram.com")),
	})
	Aktif().Yonlendirmeler = []Yonlendirme{{ID: 1, Ad: "uyari", Hedef: "10.38.0.1", IP: net.ParseIP("10.38.0.1")}}

	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		return dns.RcodeSuccess, nil
	})
	h := Handler{Next: next}

	ctx, k := ctxKur("instagram.com", "10.38.0.14", "", "")
	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	h.ServeDNS(ctx, &test.ResponseWriter{}, r)

	if k.Aksiyon != karar.Deny {
		t.Fatalf("kayittaki aksiyon karar.Deny olmali, gelen: %q", k.Aksiyon)
	}
	if k.KuralID != "1" {
		t.Fatalf("KuralID = %q, beklenen \"1\"", k.KuralID)
	}
}

// ILK ESLESEN KAZANIR: allow ustte duruyorsa altindaki block hic
// denenmemeli (istisna deseni, spec S6).
func TestServeDNSIlkEslesenKazanir(t *testing.T) {
	basitProfilKur(
		Kural{ID: 1, Ad: "istisna", Aksiyon: Allow, Kosul: grup(yaprak("platform", "=", "instagram"))},
		Kural{ID: 2, Ad: "genel-engel", Aksiyon: Block, BlockBicimi: "ZERO_IP", Kosul: grup(yaprak("kategori", "=", "sosyal_medya"))},
	)

	cagrildi := false
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		cagrildi = true
		return dns.RcodeSuccess, nil
	})
	h := Handler{Next: next}

	ctx, _ := ctxKur("i.instagram.com", "10.38.0.14", "sosyal_medya", "instagram")
	r := new(dns.Msg)
	r.SetQuestion("i.instagram.com.", dns.TypeA)

	h.ServeDNS(ctx, &test.ResponseWriter{}, r)
	if !cagrildi {
		t.Fatal("ustteki allow kazanmali, block'a hic gecilmemeliydi")
	}
}

func TestServeDNSHicbirKuralEslesmezseAllowGibiCalisir(t *testing.T) {
	basitProfilKur(Kural{ID: 1, Ad: "baska", Aksiyon: Block, BlockBicimi: "ZERO_IP", Kosul: grup(yaprak("domain", "=", "hicalakasiz.com"))})

	cagrildi := false
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		cagrildi = true
		return dns.RcodeSuccess, nil
	})
	h := Handler{Next: next}

	ctx, _ := ctxKur("instagram.com", "10.38.0.14", "", "")
	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	h.ServeDNS(ctx, &test.ResponseWriter{}, r)
	if !cagrildi {
		t.Fatal("hicbir kural eslesmezse varsayilan allow olmali")
	}
}

func TestServeDNSBaglamYoksaPanikAtmazAllowGibiCalisir(t *testing.T) {
	basitProfilKur(Kural{ID: 1, Ad: "x", Aksiyon: Block, BlockBicimi: "ZERO_IP", Kosul: grup(yaprak("domain", "=", "instagram.com"))})

	cagrildi := false
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		cagrildi = true
		return dns.RcodeSuccess, nil
	})
	h := Handler{Next: next}

	// sorgubaglam.Ekle HIC cagrilmadi -- ctx'te QueryContext YOK.
	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	h.ServeDNS(context.Background(), &test.ResponseWriter{}, r)
	if !cagrildi {
		t.Fatal("QueryContext yoksa fail-open (Next cagrilmali), panik atmamali")
	}
}

// Yonlendirme hedefi bir ALAN ADIYSA ve istemci o hedefin KENDISINI
// sorguluyorsa, kural ATLANIR -- hedef kendine isaret eden bir CNAME
// almaz, aksi halde uyari sayfasi (yonlendirme hedefi) HIC acilmazdi
// (bulgu 1b-2).
func TestYonlendirmeHedefiKendiKuralinaTakilmaz(t *testing.T) {
	basitProfilKur(Kural{
		ID: 1, Ad: "genis-yonlendirme", Aksiyon: Yonlendir, HedefID: 1,
		Kosul: grup(yaprak("istemci_ip", "inCIDR", "10.0.0.0/8")),
	})
	Aktif().Yonlendirmeler = []Yonlendirme{{ID: 1, Ad: "uyari", Hedef: "uyari.intersys.local"}}

	cagrildi := false
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		cagrildi = true
		return dns.RcodeSuccess, nil
	})
	h := Handler{Next: next}

	ctx, k := ctxKur("uyari.intersys.local", "10.0.0.5", "", "")
	r := new(dns.Msg)
	r.SetQuestion("uyari.intersys.local.", dns.TypeA)

	h.ServeDNS(ctx, &test.ResponseWriter{}, r)
	if !cagrildi {
		t.Fatal("hedefin kendi sorgusu zincire GECMELIYDI (kural atlanmali)")
	}
	if k.Aksiyon != "" {
		t.Fatalf("kural atlanip hicbir sey eslesmemis sayilmali, karar=%q", k.Aksiyon)
	}
}

// Ayni genis yonlendirme kurali, HEDEFIN DISINDAKI bir ad icin normal
// calismaya devam etmeli (regresyon korumasi).
func TestYonlendirmeBaskaAdaHalaUygulanir(t *testing.T) {
	basitProfilKur(Kural{
		ID: 1, Ad: "genis-yonlendirme", Aksiyon: Yonlendir, HedefID: 1,
		Kosul: grup(yaprak("istemci_ip", "inCIDR", "10.0.0.0/8")),
	})
	Aktif().Yonlendirmeler = []Yonlendirme{{ID: 1, Ad: "uyari", Hedef: "uyari.intersys.local"}}

	cagrildi := false
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		cagrildi = true
		return dns.RcodeSuccess, nil
	})
	h := Handler{Next: next}

	ctx, k := ctxKur("instagram.com", "10.0.0.5", "", "")
	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	h.ServeDNS(ctx, &test.ResponseWriter{}, r)
	if cagrildi {
		t.Fatal("hedef DISINDAKI bir ad icin yonlendirme yine UYGULANMALIYDI")
	}
	if k.Aksiyon != karar.Deny {
		t.Fatalf("karar = %q, beklenen deny", k.Aksiyon)
	}
}

func TestNameKuralDoner(t *testing.T) {
	if (Handler{}).Name() != "kural" {
		t.Fatalf("Name() = %q, beklenen kural", (Handler{}).Name())
	}
}

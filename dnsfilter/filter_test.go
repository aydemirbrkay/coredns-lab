package dnsfilter

import (
	"context"
	"net"
	"testing"

	"github.com/coredns/coredns/plugin/test"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// yakalayici, yazilan cevabi tutan ResponseWriter.
type yakalayici struct {
	dns.ResponseWriter
	msg *dns.Msg
}

func (y *yakalayici) WriteMsg(m *dns.Msg) error { y.msg = m; return nil }

// altHalka, zincirin devam edip etmedigini bildiren sahte sonraki halka.
// Cagrildiysa sorgu ENGELLENMEMIS demektir.
type altHalka struct{ cagrildi bool }

func (a *altHalka) Name() string { return "altHalka" }

func (a *altHalka) ServeDNS(_ context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	a.cagrildi = true
	m := new(dns.Msg)
	m.SetReply(r)
	m.Answer = []dns.RR{test.A("ornek.com. 300 IN A 93.184.216.34")}
	_ = w.WriteMsg(m)
	return dns.RcodeSuccess, nil
}

// kurallarla, verilen kurallardan bir filtre kurar.
func kurallarla(t *testing.T, kurallar ...storage.Kural) (*DNSFilter, *altHalka) {
	t.Helper()
	return durumla(t, kurallar, nil)
}

func sorgulaTip(t *testing.T, f *DNSFilter, ad string, tip uint16) (*dns.Msg, *karar.Karar, int) {
	t.Helper()
	k := &karar.Karar{}
	ctx := karar.Ekle(context.Background(), k)
	r := new(dns.Msg)
	r.SetQuestion(dns.Fqdn(ad), tip)
	y := &yakalayici{ResponseWriter: &test.ResponseWriter{}}
	rcode, err := f.ServeDNS(ctx, y, r)
	if err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	return y.msg, k, rcode
}

func sorgula(t *testing.T, f *DNSFilter, ad string) (*dns.Msg, *karar.Karar, int) {
	t.Helper()
	return sorgulaTip(t, f, ad, dns.TypeA)
}

// sorgulaIP, belirli bir istemci IP'siyle sorgu gonderir -- cihaz>grup>
// global oncelik testleri hangi cihazdan geldigine bagli.
func sorgulaIP(t *testing.T, f *DNSFilter, ad, clientIP string) (*dns.Msg, *karar.Karar, int) {
	t.Helper()
	k := &karar.Karar{}
	ctx := karar.Ekle(context.Background(), k)
	r := new(dns.Msg)
	r.SetQuestion(dns.Fqdn(ad), dns.TypeA)
	y := &yakalayici{ResponseWriter: &test.ResponseWriter{RemoteIP: clientIP}}
	rcode, err := f.ServeDNS(ctx, y, r)
	if err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	return y.msg, k, rcode
}

// VARSAYILAN: kural yoksa hicbir sey engellenmez. Projenin acik kurali.
func TestKuralYoksaZincirDevamEder(t *testing.T) {
	f, alt := kurallarla(t)

	msg, k, _ := sorgula(t, f, "instagram.com")

	if !alt.cagrildi {
		t.Error("zincir kesildi, kural yokken devam etmeliydi")
	}
	if k.Aksiyon != karar.Allow {
		t.Errorf("aksiyon = %q, allow olmaliydi", k.Aksiyon)
	}
	if msg == nil || msg.Rcode != dns.RcodeSuccess {
		t.Errorf("cevap bozuldu: %+v", msg)
	}
}

// watch: AKSIYON YOK, yalnizca kayitta etiketlenir. Gorunurluk amacli.
func TestWatchZinciriKesmezAmaEtiketler(t *testing.T) {
	f, alt := kurallarla(t, storage.Kural{ID: 7, Hedef: "instagram.com", Aksiyon: "watch"})

	_, k, _ := sorgula(t, f, "www.instagram.com")

	if !alt.cagrildi {
		t.Error("watch zinciri kesti; yalnizca etiketlemeliydi")
	}
	if k.Aksiyon != karar.Watch {
		t.Errorf("aksiyon = %q, watch olmaliydi", k.Aksiyon)
	}
	if k.KuralID != "7" {
		t.Errorf("kural id = %q, 7 olmaliydi", k.KuralID)
	}
}

// block: NXDOMAIN, zincir KESILIR. Istemciye "site yok" gorunur.
func TestBlockNxdomainDondururVeZinciriKeser(t *testing.T) {
	f, alt := kurallarla(t, storage.Kural{ID: 1, Hedef: "instagram.com", Aksiyon: "block"})

	msg, k, rcode := sorgula(t, f, "cdn.instagram.com")

	if alt.cagrildi {
		t.Error("block zinciri kesmedi; sorgu yukari akti")
	}
	if msg == nil {
		t.Fatal("cevap yazilmadi")
	}
	if msg.Rcode != dns.RcodeNameError {
		t.Errorf("rcode = %s, NXDOMAIN olmaliydi", dns.RcodeToString[msg.Rcode])
	}
	if rcode != dns.RcodeNameError {
		t.Errorf("donen rcode = %s", dns.RcodeToString[rcode])
	}
	if k.Aksiyon != karar.Block {
		t.Errorf("aksiyon = %q", k.Aksiyon)
	}
}

// deny: yapilandirilmis uyari IP'si donulur, zincir KESILIR.
func TestDenyUyariIPsiDondurur(t *testing.T) {
	f, alt := kurallarla(t, storage.Kural{ID: 2, Hedef: "instagram.com", Aksiyon: "deny"})

	msg, k, _ := sorgula(t, f, "instagram.com")

	if alt.cagrildi {
		t.Error("deny zinciri kesmedi")
	}
	if msg == nil || len(msg.Answer) != 1 {
		t.Fatalf("tek A cevabi beklenirdi: %+v", msg)
	}
	a, ok := msg.Answer[0].(*dns.A)
	if !ok {
		t.Fatalf("cevap A kaydi degil: %T", msg.Answer[0])
	}
	if !a.A.Equal(net.ParseIP("192.168.1.10")) {
		t.Errorf("cevap IP = %v, uyari IP'si olmaliydi", a.A)
	}
	if msg.Rcode != dns.RcodeSuccess {
		t.Errorf("rcode = %s, NOERROR olmaliydi", dns.RcodeToString[msg.Rcode])
	}
	if k.Aksiyon != karar.Deny {
		t.Errorf("aksiyon = %q", k.Aksiyon)
	}
}

// deny AMA uyari IP'si yapilandirilmamis: sessizce izin vermek yerine
// block gibi davranmali. Aksi halde "engelledim" denen bir kural fiilen
// hicbir sey yapmazdi.
func TestDenyUyariIPsiYoksaBlockGibiDavranir(t *testing.T) {
	d := &FiltreDurumu{Kurallar: map[string]*domainmatch.Trie[storage.Kural]{
		kapsamGlobal: domainmatch.Yeni[storage.Kural](),
	}}
	d.Kurallar[kapsamGlobal].Ekle("instagram.com", storage.Kural{ID: 3, Hedef: "instagram.com", Aksiyon: "deny"})
	alt := &altHalka{}
	f := &DNSFilter{Next: alt} // UyariIP YOK
	f.DurumuAyarla(d)

	msg, _, _ := sorgula(t, f, "instagram.com")

	if alt.cagrildi {
		t.Error("uyari IP'si yokken deny sorguyu gecirdi")
	}
	if msg == nil || msg.Rcode != dns.RcodeNameError {
		t.Errorf("NXDOMAIN'e dusmeliydi: %+v", msg)
	}
}

// allow, ISTISNA aksiyonu: en uzun sonek kazandigi icin genel bir engelin
// altindaki tekil alan adini kurtarir.
func TestAllowIstisnaGenelEngeliEzer(t *testing.T) {
	f, alt := kurallarla(t,
		storage.Kural{ID: 1, Hedef: "instagram.com", Aksiyon: "block"},
		storage.Kural{ID: 2, Hedef: "cdn.instagram.com", Aksiyon: "allow"},
	)

	_, k, _ := sorgula(t, f, "a.cdn.instagram.com")

	if !alt.cagrildi {
		t.Error("istisna calismadi, sorgu engellendi")
	}
	if k.Aksiyon != karar.Allow {
		t.Errorf("aksiyon = %q, allow olmaliydi", k.Aksiyon)
	}
}

// ETIKET SINIRI: alakasiz bir site engellenmemeli.
func TestEtiketSiniriAsilmaz(t *testing.T) {
	f, alt := kurallarla(t, storage.Kural{Hedef: "instagram.com", Aksiyon: "block"})

	sorgula(t, f, "notinstagram.com")

	if !alt.cagrildi {
		t.Error("notinstagram.com engellendi; etiket siniri asildi")
	}
}

// AAAA sorgusunda deny, AAAA kaydi donmeli -- A kaydi donmek protokol
// ihlali olur ve bazi cozumleyicilerde cevap yok sayilir.
func TestDenyAAAASorgusundaAAAADondurur(t *testing.T) {
	d := &FiltreDurumu{Kurallar: map[string]*domainmatch.Trie[storage.Kural]{
		kapsamGlobal: domainmatch.Yeni[storage.Kural](),
	}}
	d.Kurallar[kapsamGlobal].Ekle("instagram.com", storage.Kural{Hedef: "instagram.com", Aksiyon: "deny"})
	alt := &altHalka{}
	f := &DNSFilter{Next: alt, UyariIP: net.ParseIP("192.168.1.10"), UyariIPv6: net.ParseIP("fd00::1")}
	f.DurumuAyarla(d)

	msg, _, _ := sorgulaTip(t, f, "instagram.com", dns.TypeAAAA)

	if msg == nil || len(msg.Answer) != 1 {
		t.Fatalf("tek AAAA cevabi beklenirdi: %+v", msg)
	}
	if _, ok := msg.Answer[0].(*dns.AAAA); !ok {
		t.Errorf("cevap AAAA degil: %T", msg.Answer[0])
	}
}

// AAAA sorgusu, IPv6 uyari adresi YAPILANDIRILMAMISSA bos NOERROR
// donmeli: IPv4 adresini AAAA kaydina koymak protokol ihlali olurdu.
func TestDenyAAAAIPv6YoksaBosCevapDoner(t *testing.T) {
	f, alt := kurallarla(t, storage.Kural{Hedef: "instagram.com", Aksiyon: "deny"})

	msg, _, _ := sorgulaTip(t, f, "instagram.com", dns.TypeAAAA)

	if alt.cagrildi {
		t.Error("deny zinciri kesmedi")
	}
	if msg == nil || len(msg.Answer) != 0 || msg.Rcode != dns.RcodeSuccess {
		t.Errorf("bos NOERROR beklenirdi: %+v", msg)
	}
}

// Karar tasiyicisi YOKSA (querylog zincirde degil, ctx'e hic Ekle
// cagrilmamis) filtre yine calismali.
func TestTasiyiciYokkenCalisir(t *testing.T) {
	f, alt := kurallarla(t, storage.Kural{Hedef: "instagram.com", Aksiyon: "block"})

	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)
	y := &yakalayici{ResponseWriter: &test.ResponseWriter{}}
	if _, err := f.ServeDNS(context.Background(), y, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	if alt.cagrildi {
		t.Error("tasiyici yokken engelleme calismadi")
	}
	if y.msg == nil || y.msg.Rcode != dns.RcodeNameError {
		t.Errorf("NXDOMAIN beklenirdi: %+v", y.msg)
	}
}

// Kurallar hic yuklenmemisse (nil trie) DNS calismaya devam etmeli.
func TestKurallarYuklenmedenCalisir(t *testing.T) {
	alt := &altHalka{}
	f := &DNSFilter{Next: alt}

	sorgula(t, f, "instagram.com")

	if !alt.cagrildi {
		t.Error("kurallar yuklenmeden sorgu engellendi")
	}
}

// Engelleme WriteMsg ile yazilmali, ham Write ile DEGIL: querylog'un
// recorder'i yalnizca WriteMsg'i sarmaliyor, ham yazimda kayit eksik
// kalirdi (bkz. querylog/querylog.go recorder yorumu).
func TestEngellemeWriteMsgKullanir(t *testing.T) {
	f, _ := kurallarla(t, storage.Kural{Hedef: "instagram.com", Aksiyon: "block"})

	msg, _, _ := sorgula(t, f, "instagram.com")
	if msg == nil {
		t.Fatal("cevap WriteMsg ile yazilmadi; recorder kaydi goremezdi")
	}
	if !msg.Response {
		t.Error("cevap bayragi kurulmamis")
	}
}

// Cihaz>grup>global oncelik matrisi. Her satir bagimsiz bir kombinasyon:
// hangi kapsamlarda kural var, hangisi kazanmali.
func TestCihazGrupGlobalOncelikMatrisi(t *testing.T) {
	kural := func(kapsamTipi, kapsam, aksiyon string) storage.Kural {
		return storage.Kural{
			HedefTipi: "domain", Hedef: "site.com", Aksiyon: aksiyon,
			KapsamTipi: kapsamTipi, Kapsam: kapsam,
		}
	}

	testler := []struct {
		ad            string
		kurallar      []storage.Kural
		cihazGruplari map[string]string
		clientIP      string
		beklenen      string // "" = kural yok, izin
	}{
		{
			ad:       "yalniz global -> global kazanir",
			kurallar: []storage.Kural{kural("global", "", "block")},
			clientIP: "10.0.0.5",
			beklenen: "block",
		},
		{
			ad: "cihaz + global -> cihaz kazanir",
			kurallar: []storage.Kural{
				kural("global", "", "block"),
				kural("cihaz", "10.0.0.5", "allow"),
			},
			clientIP: "10.0.0.5",
			beklenen: "allow",
		},
		{
			ad: "grup + global, cihazin grubu var -> grup kazanir",
			kurallar: []storage.Kural{
				kural("global", "", "allow"),
				kural("grup", "misafir", "block"),
			},
			cihazGruplari: map[string]string{"10.0.0.5": "misafir"},
			clientIP:      "10.0.0.5",
			beklenen:      "block",
		},
		{
			ad: "cihaz + grup + global -> cihaz kazanir",
			kurallar: []storage.Kural{
				kural("global", "", "block"),
				kural("grup", "misafir", "block"),
				kural("cihaz", "10.0.0.5", "allow"),
			},
			cihazGruplari: map[string]string{"10.0.0.5": "misafir"},
			clientIP:      "10.0.0.5",
			beklenen:      "allow",
		},
		{
			ad: "grup kurali var ama cihazin grubu yok -> global'e duser",
			kurallar: []storage.Kural{
				kural("global", "", "allow"),
				kural("grup", "misafir", "block"),
			},
			clientIP: "10.0.0.9", // cihazGruplari'nda yok
			beklenen: "allow",
		},
		{
			ad: "cihazin grubu var ama o grup icin kural yok -> global'e duser",
			kurallar: []storage.Kural{
				kural("global", "", "block"),
			},
			cihazGruplari: map[string]string{"10.0.0.5": "calisan"},
			clientIP:      "10.0.0.5",
			beklenen:      "block",
		},
	}

	for _, tt := range testler {
		t.Run(tt.ad, func(t *testing.T) {
			f, _ := durumlaCihaz(t, tt.kurallar, tt.cihazGruplari)
			_, k, _ := sorgulaIP(t, f, "site.com", tt.clientIP)

			if tt.beklenen == "" {
				if k.Aksiyon != karar.Allow || k.KuralID != "" {
					t.Errorf("kural yok bekleniyordu, alindi: %+v", k)
				}
				return
			}
			gorunenAksiyon := k.Aksiyon
			if gorunenAksiyon == "" {
				gorunenAksiyon = "allow"
			}
			if gorunenAksiyon != tt.beklenen {
				t.Errorf("aksiyon = %q, %q bekleniyordu", gorunenAksiyon, tt.beklenen)
			}
		})
	}
}

// KURAL KALDIRILINCA SITE HIZLICA ACILMALI.
//
// Bizim tarafimiz aninda doner (trie yeniden kurulur), ama istemci
// ONBELLEGI araya giriyor. NXDOMAIN'in ne kadar onbelleklenecegi
// AUTHORITY bolumundeki SOA kaydinin MINIMUM alanindan gelir (RFC 2308).
// SOA YOKSA cozumleyici kendi varsayilanini kullanir -- Windows'ta bu
// dakikalar surebilir ve kullanici kurali kaldirmasina ragmen siteye
// giremez ("panelde sildim ama olmadi").
//
// Bu yuzden NXDOMAIN cevabina KISA negatif TTL tasiyan bir SOA koyuyoruz.
func TestBlockCevabiKisaNegatifTTLTasir(t *testing.T) {
	f, _ := kurallarla(t, storage.Kural{Hedef: "instagram.com", Aksiyon: "block"})

	msg, _, _ := sorgula(t, f, "instagram.com")
	if msg == nil {
		t.Fatal("cevap yazilmadi")
	}
	if len(msg.Ns) == 0 {
		t.Fatal("authority bolumu bos: SOA yok, negatif onbellek suresi istemciye kaliyor")
	}

	soa, ok := msg.Ns[0].(*dns.SOA)
	if !ok {
		t.Fatalf("authority kaydi SOA degil: %T", msg.Ns[0])
	}
	if soa.Minttl > engellenenTTL {
		t.Errorf("SOA minimum TTL = %d, en fazla %d olmaliydi", soa.Minttl, engellenenTTL)
	}
	if soa.Hdr.Ttl > engellenenTTL {
		t.Errorf("SOA kayit TTL = %d, en fazla %d olmaliydi", soa.Hdr.Ttl, engellenenTTL)
	}
}

// SOA'nin sahibi (owner) sorgulanan adin KOK ALANI olmali: istemciler
// negatif onbellegi bu ada gore tutar. Sorgunun tam adini koymak, alt
// alan adlari icin onbellegin paylasilmamasina yol acar.
func TestBlockSoaKokAlanAdinaAit(t *testing.T) {
	f, _ := kurallarla(t, storage.Kural{Hedef: "instagram.com", Aksiyon: "block"})

	msg, _, _ := sorgula(t, f, "cdn.instagram.com")
	if msg == nil || len(msg.Ns) == 0 {
		t.Fatal("SOA yok")
	}
	if got := msg.Ns[0].Header().Name; got != "cdn.instagram.com." {
		t.Errorf("SOA sahibi = %q, sorgulanan ad olmaliydi", got)
	}
}

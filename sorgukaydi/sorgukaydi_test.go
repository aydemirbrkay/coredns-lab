package sorgukaydi

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coredns/coredns/plugin/test"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/internal/geoflag"
	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/internal/sorgubaglam"
	"github.com/aydemirbrkay/coredns-lab/redis"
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
		"sosyal_medya", "instagram")

	cikti := buf.String()
	for _, beklenen := range []string{
		"10.38.0.5", "instagram.com", "157.240.221.174",
		"kategori=sosyal_medya", "platform=instagram",
	} {
		if !strings.Contains(cikti, beklenen) {
			t.Errorf("cikti %q icermeliydi: %q", cikti, beklenen)
		}
	}
}

// Kayit yoksa sutunlar "-" basmali.
func TestSatirYazBosKatalogTireBasar(t *testing.T) {
	var buf bytes.Buffer
	satirYaz(&buf, time.Now(), "10.38.0.5", "bilinmeyen.example", nil, "", "")

	cikti := buf.String()
	for _, beklenen := range []string{"kategori=-", "platform=-"} {
		if !strings.Contains(cikti, beklenen) {
			t.Errorf("cikti %q icermeliydi: %q", cikti, beklenen)
		}
	}
}

// --------------------------------------------------------------------
// ServeDNS
// --------------------------------------------------------------------

type sahteIstemci struct {
	kayit   redis.Kayit
	bulundu bool
}

func (s sahteIstemci) Ara(ctx context.Context, alanAdi string) (redis.Kayit, bool) {
	return s.kayit, s.bulundu
}

// Redis alani nil iken ServeDNS paniklemeden yaniti iletmeli (fail-open).
func TestServeDNSRedisNilIkenCalismayaDevamEder(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		return dns.RcodeSuccess, w.WriteMsg(cevapMsg())
	})

	var buf bytes.Buffer
	p := SorguKaydi{Next: next, Cikti: &buf} // Redis alani ZATEN nil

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

// --------------------------------------------------------------------
// CanliYazici (panel icin Redis'e canli kayit yazma)
// --------------------------------------------------------------------

type sahteCanliYazici struct {
	geldi chan redis.CanliKayit
}

func (s *sahteCanliYazici) KaydiYaz(ctx context.Context, kayit redis.CanliKayit) {
	s.geldi <- kayit
}

// KaydiYaz goroutine icinde cagrildigi icin test kanaldan okuyup bekler.
func birKayitBekle(t *testing.T, kanal <-chan redis.CanliKayit) redis.CanliKayit {
	t.Helper()
	select {
	case kayit := <-kanal:
		return kayit
	case <-time.After(time.Second):
		t.Fatal("KaydiYaz bir saniye icinde cagrilmadi")
		return redis.CanliKayit{}
	}
}

func TestServeDNSCanliKaydiTipSonucKategoriPlatformDoldurur(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		return dns.RcodeSuccess, w.WriteMsg(cevapMsg())
	})

	yazici := &sahteCanliYazici{geldi: make(chan redis.CanliKayit, 1)}
	p := SorguKaydi{
		Next:        next,
		Cikti:       &bytes.Buffer{},
		CanliYazici: yazici,
		Redis: sahteIstemci{
			kayit:   redis.Kayit{Kategori: "sosyal_medya", Platform: "instagram"},
			bulundu: true,
		},
	}

	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	kayit := birKayitBekle(t, yazici.geldi)
	if kayit.Alan != "instagram.com" {
		t.Errorf("alan = %q, beklenen instagram.com", kayit.Alan)
	}
	if kayit.Tip != "A" {
		t.Errorf("tip = %q, beklenen A", kayit.Tip)
	}
	if kayit.Sonuc != "NOERROR" {
		t.Errorf("sonuc = %q, beklenen NOERROR", kayit.Sonuc)
	}
	if kayit.Kategori != "sosyal_medya" || kayit.Platform != "instagram" {
		t.Errorf("kategori/platform = %q/%q, beklenen sosyal_medya/instagram", kayit.Kategori, kayit.Platform)
	}
	if len(kayit.Ipler) != 1 || kayit.Ipler[0] != "157.240.221.174" {
		t.Errorf("ipler = %+v, beklenen [157.240.221.174]", kayit.Ipler)
	}
}

// Katalogda eslesme yoksa Kategori/Platform panele bos gitmeli.
func TestServeDNSCanliKaydiKatalogdaYoksaKategoriPlatformBos(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		return dns.RcodeSuccess, w.WriteMsg(cevapMsg())
	})

	yazici := &sahteCanliYazici{geldi: make(chan redis.CanliKayit, 1)}
	p := SorguKaydi{
		Next:        next,
		Cikti:       &bytes.Buffer{},
		CanliYazici: yazici,
		Redis:       sahteIstemci{bulundu: false},
	}

	r := new(dns.Msg)
	r.SetQuestion("bilinmeyen.example.", dns.TypeA)

	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	kayit := birKayitBekle(t, yazici.geldi)
	if kayit.Kategori != "" || kayit.Platform != "" {
		t.Errorf("kategori/platform bos olmali, gelen: %q/%q", kayit.Kategori, kayit.Platform)
	}
}

// Kayit bulunursa log satirina kategori/platform gecmeli.
func TestServeDNSRedisKaydiBulunursaSatiraGecer(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		return dns.RcodeSuccess, w.WriteMsg(cevapMsg())
	})

	var buf bytes.Buffer
	p := SorguKaydi{
		Next:  next,
		Cikti: &buf,
		Redis: sahteIstemci{
			kayit:   redis.Kayit{Kategori: "sosyal_medya", Platform: "instagram"},
			bulundu: true,
		},
	}

	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	cikti := buf.String()
	for _, beklenen := range []string{"kategori=sosyal_medya", "platform=instagram"} {
		if !strings.Contains(cikti, beklenen) {
			t.Errorf("cikti %q icermeliydi: %q", cikti, beklenen)
		}
	}
}

// KRITIK REGRESYON TESTI: alt eklenti NXDOMAIN yazip RcodeSuccess
// DONDUGUNDE (CoreDNS gelenegi -- kendi yanitini yazan eklenti boyle
// yapar) log rec.Rcode'u kullanmali, NextOrFailure'in DONUS degerini
// DEGIL. Duzeltme oncesi bu sessizce "NOERROR" yazardi.
func TestServeDNSCanliKaydiRecRcodeKullanirDonusDegeriniDegil(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		m := new(dns.Msg)
		m.SetRcode(r, dns.RcodeNameError)
		w.WriteMsg(m)
		return dns.RcodeSuccess, nil // DONUS degeri RcodeSuccess -- eski hata buradaydi
	})

	yazici := &sahteCanliYazici{geldi: make(chan redis.CanliKayit, 1)}
	p := SorguKaydi{Next: next, Cikti: &bytes.Buffer{}, CanliYazici: yazici}

	r := new(dns.Msg)
	r.SetQuestion("engellenen.com.", dns.TypeA)

	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	kayit := birKayitBekle(t, yazici.geldi)
	if kayit.Sonuc != "NXDOMAIN" {
		t.Errorf("Sonuc = %q, beklenen NXDOMAIN (rec.Rcode kullanilmali)", kayit.Sonuc)
	}
}

// *Karar tasiyicisi NextOrFailure'dan ONCE ctx'e konmali ki ASAGIDAKI
// bir eklenti (gercekte: kural.Handler) ona yazabilsin ve sorgukaydi
// geri dondugunde bunu kayda tasiyabilsin.
func TestServeDNSCanliKaydiKararAlaniniDolduruyor(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		if k := karar.Oku(ctx); k != nil {
			k.Aksiyon = "block"
			k.KuralID = "7"
		}
		return dns.RcodeSuccess, w.WriteMsg(cevapMsg())
	})

	yazici := &sahteCanliYazici{geldi: make(chan redis.CanliKayit, 1)}
	p := SorguKaydi{Next: next, Cikti: &bytes.Buffer{}, CanliYazici: yazici}

	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	kayit := birKayitBekle(t, yazici.geldi)
	if kayit.Karar != "block" {
		t.Errorf("kayit.Karar = %q, beklenen block", kayit.Karar)
	}
}

// Eslesen kuralin ID'si (karar.Karar.KuralID) kayda GECMELIYDI --
// eskiden hicbir yere yazilmiyordu; iki ayri kural AYNI alani
// engelleyebildigi icin bu, kaydin HANGI kural tarafindan
// uretildigini gostermenin tek yoluydu (bulgu 1b-5).
func TestServeDNSCanliKaydiKuralIDDolduruyor(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		if k := karar.Oku(ctx); k != nil {
			k.Aksiyon = "block"
			k.KuralID = "7"
		}
		return dns.RcodeSuccess, w.WriteMsg(cevapMsg())
	})

	yazici := &sahteCanliYazici{geldi: make(chan redis.CanliKayit, 1)}
	p := SorguKaydi{Next: next, Cikti: &bytes.Buffer{}, CanliYazici: yazici}

	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	kayit := birKayitBekle(t, yazici.geldi)
	if kayit.KuralID != "7" {
		t.Errorf("kayit.KuralID = %q, beklenen \"7\"", kayit.KuralID)
	}
}

// Hicbir kural eslesmediginde (alt eklenti karar.Oku(ctx)'e hic
// yazmaz -- siradan izin verilen trafigin yolu budur) k.Aksiyon Go
// sifir degerinde ("") kalir. internal/karar.Karar'in kendi
// dokumantasyonu bu durumda querylog'un Allow'a cevirmesi gerektigini
// soyluyor; bu test CanliKayit.Karar'in gercekten boyle doldugunu
// dogrular.
func TestServeDNSCanliKaydiKararBosKaldiysaAllowaCevrilir(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		// karar.Oku(ctx)'e KASITLI OLARAK yazilmiyor -- "kural eslesmedi"
		// yolunun simulasyonu.
		return dns.RcodeSuccess, w.WriteMsg(cevapMsg())
	})

	yazici := &sahteCanliYazici{geldi: make(chan redis.CanliKayit, 1)}
	p := SorguKaydi{Next: next, Cikti: &bytes.Buffer{}, CanliYazici: yazici}

	r := new(dns.Msg)
	r.SetQuestion("instagram.com.", dns.TypeA)

	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	kayit := birKayitBekle(t, yazici.geldi)
	if kayit.Karar != karar.Allow {
		t.Errorf("kayit.Karar = %q, beklenen %q", kayit.Karar, karar.Allow)
	}
}

// Ust akis coktugunde forward HICBIR SEY YAZMADAN SERVFAIL doner; yaniti
// CoreDNS sunucusu zincirin DISINDA yazar (plugin.ClientWrite). Recorder
// bu durumda hic yazma gormez ve Rcode sifir (NOERROR) kalir -- kayit
// kesinti sirasinda basarisiz sorgulari "NOERROR" diye gosterirdi.
func TestServeDNSCanliKaydiYazilmamisHataKodunuKullanir(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		return dns.RcodeServerFailure, nil // yazmadan, forward'in ust akis hatasi gibi
	})

	yazici := &sahteCanliYazici{geldi: make(chan redis.CanliKayit, 1)}
	p := SorguKaydi{Next: next, Cikti: &bytes.Buffer{}, CanliYazici: yazici}

	r := new(dns.Msg)
	r.SetQuestion("ulasilamayan.com.", dns.TypeA)

	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	kayit := birKayitBekle(t, yazici.geldi)
	if kayit.Sonuc != "SERVFAIL" {
		t.Errorf("Sonuc = %q, beklenen SERVFAIL (yazilmamis hata kodu kaybolmamali)", kayit.Sonuc)
	}
}

type sahteArsiv struct {
	mu       sync.Mutex
	kayitlar []redis.CanliKayit
}

func (s *sahteArsiv) KaydiYaz(kayit redis.CanliKayit) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kayitlar = append(s.kayitlar, kayit)
}

// Arsiv, canli akis yazicisi OLMASA bile ayni kaydi (karar dahil) almali:
// iki hedef birbirinden bagimsiz (spec S8.2 "paralel ikinci hedef").
func TestServeDNSArsiveKaydiGonderir(t *testing.T) {
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		m := new(dns.Msg)
		m.SetRcode(r, dns.RcodeNameError)
		w.WriteMsg(m)
		return dns.RcodeSuccess, nil
	})
	arsiv := &sahteArsiv{}
	p := SorguKaydi{Next: next, Cikti: &bytes.Buffer{}, Arsiv: arsiv}

	r := new(dns.Msg)
	r.SetQuestion("arsivlenen.com.", dns.TypeA)
	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}

	arsiv.mu.Lock()
	defer arsiv.mu.Unlock()
	if len(arsiv.kayitlar) != 1 {
		t.Fatalf("arsive %d kayit gitti, beklenen 1", len(arsiv.kayitlar))
	}
	k := arsiv.kayitlar[0]
	if k.Alan != "arsivlenen.com" || k.Sonuc != "NXDOMAIN" || k.Karar != karar.Allow || k.Tip != "A" {
		t.Errorf("arsiv kaydi beklenmedik: %+v", k)
	}
}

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

// aNext, sorulan ada verilen A adresiyle cevap veren alt eklenti.
func aNext(ip string) test.HandlerFunc {
	return func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		m := new(dns.Msg)
		m.SetReply(r)
		rr, _ := dns.NewRR(r.Question[0].Name + " 60 IN A " + ip)
		m.Answer = []dns.RR{rr}
		w.WriteMsg(m)
		return dns.RcodeSuccess, nil
	}
}

func TestServeDNSKayitCevapUlkesiniYazar(t *testing.T) {
	geoFixtureYukle(t)
	yazici := &sahteCanliYazici{geldi: make(chan redis.CanliKayit, 1)}
	p := SorguKaydi{Next: aNext("81.2.69.142"), Cikti: &bytes.Buffer{}, CanliYazici: yazici}
	r := new(dns.Msg)
	r.SetQuestion("ornek.com.", dns.TypeA)
	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	kayit := birKayitBekle(t, yazici.geldi)
	// Varsayilan test yazicisinin istemcisi 10.240.0.1 (LAN): ulkesi yok.
	if kayit.Ulke != "GB" || kayit.IstemciUlke != "" {
		t.Fatalf("Ulke=%q IstemciUlke=%q, beklenen GB/bos", kayit.Ulke, kayit.IstemciUlke)
	}
}

// Istemci ulkesi NextOrFailure'dan ONCE baglama (kucuk harf, kural icin)
// ve kayda (BUYUK harf) girer.
func TestServeDNSIstemciUlkesiBaglamaVeKaydaGirer(t *testing.T) {
	geoFixtureYukle(t)
	var gorulen string
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		if qc := sorgubaglam.Oku(ctx); qc != nil {
			gorulen = qc.IstemciUlke
		}
		return aNext("81.2.69.142")(ctx, w, r)
	})
	yazici := &sahteCanliYazici{geldi: make(chan redis.CanliKayit, 1)}
	p := SorguKaydi{Next: next, Cikti: &bytes.Buffer{}, CanliYazici: yazici}
	r := new(dns.Msg)
	r.SetQuestion("ornek.com.", dns.TypeA)
	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{RemoteIP: "89.160.20.112"}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	if gorulen != "se" {
		t.Fatalf("baglamdaki IstemciUlke = %q, beklenen se", gorulen)
	}
	if kayit := birKayitBekle(t, yazici.geldi); kayit.IstemciUlke != "SE" {
		t.Fatalf("kayittaki IstemciUlke = %q, beklenen SE", kayit.IstemciUlke)
	}
}

// kural tembel cozumleyip engellediyse istemciye 0.0.0.0 gider; kayda
// engeli tetikleyen GERCEK ulke yazilmali.
func TestServeDNSEngellenenSorgudaGercekUlkeYazilir(t *testing.T) {
	geoFixtureYukle(t)
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		qc := sorgubaglam.Oku(ctx)
		qc.CevapUlkeleri = []string{"de"}
		qc.CevapCozuldu = true
		return aNext("0.0.0.0")(ctx, w, r)
	})
	yazici := &sahteCanliYazici{geldi: make(chan redis.CanliKayit, 1)}
	p := SorguKaydi{Next: next, Cikti: &bytes.Buffer{}, CanliYazici: yazici}
	r := new(dns.Msg)
	r.SetQuestion("ornek.com.", dns.TypeA)
	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	if kayit := birKayitBekle(t, yazici.geldi); kayit.Ulke != "DE" {
		t.Fatalf("Ulke = %q, beklenen DE", kayit.Ulke)
	}
}

// ZONE'LU (link-local) bir IPv6 istemci adresi ("fe80::1%eth0", bind
// Wi-Fi gibi bir arayuzde dinlerken olusur) net.ParseIP ile nil olup
// istemci_ip/grup kurallarini SESSIZCE devre disi birakiyordu (bulgu
// 1b-6/1c-3). netip tabanli ayristirma zone'u anlamali, net.IP'ye
// zone ATILMIS (ama adresin KENDISI aynen kalmis) halde gecmeli.
func TestServeDNSZoneluIPv6IstemciIPAyristirilir(t *testing.T) {
	var gorulenIP net.IP
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		if qc := sorgubaglam.Oku(ctx); qc != nil {
			gorulenIP = qc.IstemciIP
		}
		return aNext("1.2.3.4")(ctx, w, r)
	})
	p := SorguKaydi{Next: next, Cikti: &bytes.Buffer{}}
	r := new(dns.Msg)
	r.SetQuestion("ornek.com.", dns.TypeA)
	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{RemoteIP: "fe80::1", Zone: "eth0"}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	if gorulenIP == nil {
		t.Fatal("zone'lu IPv6 adresi net.ParseIP ile nil oluyordu -- istemci_ip/grup kurallari bu istemciyi hic goremiyordu")
	}
	if !gorulenIP.Equal(net.ParseIP("fe80::1")) {
		t.Fatalf("IstemciIP = %v, beklenen fe80::1 (zone atilmis, adres AYNI)", gorulenIP)
	}
}

// Yonlendirmede (karar=deny) istemciye giden IP GERCEK bir cevap degil,
// YONLENDIRME HEDEFIDIR -- bu IP'nin ulkesini ogrenilmis haritaya
// (dns:alan_ulke) yazmak sorgulanan alan adini YANLIS ulkeye baglardi
// (bulgu 1b-4). cevap_ulke kurali tetiklenmediyse (CevapCozuldu=false)
// Ulke BOS kalmali.
func TestServeDNSYonlendirmedeUlkeOgrenilmez(t *testing.T) {
	geoFixtureYukle(t)
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		if k := karar.Oku(ctx); k != nil {
			k.Aksiyon = karar.Deny
		}
		return aNext("81.2.69.142")(ctx, w, r) // yonlendirme hedefi; GB'de
	})
	yazici := &sahteCanliYazici{geldi: make(chan redis.CanliKayit, 1)}
	p := SorguKaydi{Next: next, Cikti: &bytes.Buffer{}, CanliYazici: yazici}
	r := new(dns.Msg)
	r.SetQuestion("ornek.com.", dns.TypeA)
	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	kayit := birKayitBekle(t, yazici.geldi)
	if kayit.Ulke != "" {
		t.Fatalf("yonlendirme hedefinin ulkesi OGRENILMEMELIYDI, gelen: %q", kayit.Ulke)
	}
}

// zaman yapragi sorgunun anina bakar: sorgukaydi Simdi'yi NextOrFailure'dan
// ONCE ve sorgu basina BIR KEZ doldurur (spec S3.7).
func TestServeDNSSimdiBaglamaGirer(t *testing.T) {
	var gorulen time.Time
	next := test.HandlerFunc(func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		if qc := sorgubaglam.Oku(ctx); qc != nil {
			gorulen = qc.Simdi
		}
		return aNext("1.2.3.4")(ctx, w, r)
	})
	once := time.Now()
	p := SorguKaydi{Next: next, Cikti: &bytes.Buffer{}}
	r := new(dns.Msg)
	r.SetQuestion("ornek.com.", dns.TypeA)
	if _, err := p.ServeDNS(context.Background(), &test.ResponseWriter{}, r); err != nil {
		t.Fatalf("ServeDNS: %v", err)
	}
	if gorulen.Before(once) || time.Since(gorulen) > time.Minute {
		t.Fatalf("Simdi = %v, sorgu anina yakin olmali", gorulen)
	}
}

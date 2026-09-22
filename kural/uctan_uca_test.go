package kural

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/coredns/coredns/plugin"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/redis"
	"github.com/aydemirbrkay/coredns-lab/sorgukaydi"
)

// allowSabitYaniti, "izin ver" ile zincirin sonuna ulasan sorgulari
// karsilayan bir GUDUK -- gercek internete cikmadan "forward"un
// yapacagi seyi TAKLIT eder: sabit bir A kaydi doner.
var allowSabitIP = net.ParseIP("93.184.216.34")

func allowSabitYaniti() plugin.HandlerFunc {
	return func(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
		m := new(dns.Msg)
		m.SetReply(r)
		m.Answer = []dns.RR{&dns.A{
			Hdr: dns.RR_Header{Name: r.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
			A:   allowSabitIP,
		}}
		return dns.RcodeSuccess, w.WriteMsg(m)
	}
}

// uctanUcaSunucuKur, sorgukaydi -> kural zincirini GERCEK bir UDP
// soketine baglar. dns.Server, miekg/dns'in KENDI sunucu uygulamasi --
// dns.Client.Exchange ile SORULAN sorgu GERCEKTEN telden gecer.
func uctanUcaSunucuKur(t *testing.T, redisAdresi string) string {
	t.Helper()

	katalog := redis.YeniKatalogOnbellek(redisAdresi)
	canli := redis.Yeni(redisAdresi)

	zincir := sorgukaydi.SorguKaydi{
		Redis:       katalog,
		CanliYazici: canli,
		Next:        Handler{Next: allowSabitYaniti()},
	}

	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("UDP dinleyici acilamadi: %v", err)
	}

	sunucu := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		zincir.ServeDNS(context.Background(), w, r)
	})}
	go sunucu.ActivateAndServe()
	t.Cleanup(func() {
		sunucu.Shutdown()
		pc.Close()
	})

	return pc.LocalAddr().String()
}

func TestUctanUcaEngellenenAlanAdiSifirIPDoner(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	t.Cleanup(mr.Close)

	istemci := redis.Yeni(mr.Addr())
	profilJSON := []byte(`{
		"ad": "varsayilan",
		"yonlendirmeler": [],
		"kurallar": [
			{
				"id": 1, "ad": "Instagram engelle", "aksiyon": "block", "block_bicimi": "ZERO_IP",
				"kosul": {"combinator":"and","rules":[
					{"field":"domain","operator":"subdomainOf","value":"instagram.com"}
				]}
			}
		]
	}`)
	if err := istemci.ProfilJSONYaz(context.Background(), profilJSON); err != nil {
		t.Fatalf("ProfilJSONYaz: %v", err)
	}
	if err := YuklePolitika(context.Background(), istemci); err != nil {
		t.Fatalf("YuklePolitika: %v", err)
	}

	adres := uctanUcaSunucuKur(t, mr.Addr())

	sorgu := new(dns.Msg)
	sorgu.SetQuestion("instagram.com.", dns.TypeA)

	istemciDNS := &dns.Client{Timeout: 3 * time.Second}
	yanit, _, err := istemciDNS.Exchange(sorgu, adres)
	if err != nil {
		t.Fatalf("miekg/dns sondasi basarisiz: %v", err)
	}

	if len(yanit.Answer) != 1 {
		t.Fatalf("1 kayit bekleniyordu, gelen: %+v", yanit.Answer)
	}
	a, tamam := yanit.Answer[0].(*dns.A)
	if !tamam || !a.A.Equal(net.IPv4zero) {
		t.Fatalf("engellenen alan adi 0.0.0.0 donmeliydi, gelen: %+v", yanit.Answer[0])
	}

	// Kayit satiri da GERCEKTEN Redis'e yazilmis olmali (canli akis).
	// go p.CanliYazici.KaydiYaz goroutine icinde -- kisa bir bekleme ile.
	var kayitlar []redis.CanliKayit
	for deneme := 0; deneme < 20; deneme++ {
		k, tamam := istemci.SonKayitlar(context.Background(), 10)
		if tamam && len(k) > 0 {
			kayitlar = k
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(kayitlar) == 0 {
		t.Fatal("canli akisa hicbir kayit yazilmadi")
	}
	if kayitlar[0].Karar != "block" {
		t.Errorf("kayit.Karar = %q, beklenen block", kayitlar[0].Karar)
	}
	if kayitlar[0].Sonuc != "NOERROR" {
		t.Errorf("kayit.Sonuc = %q, beklenen NOERROR (ZERO_IP NXDOMAIN DEGIL)", kayitlar[0].Sonuc)
	}
}

func TestUctanUcaIzinliAlanAdiGercekYanitDoner(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	t.Cleanup(mr.Close)

	istemci := redis.Yeni(mr.Addr())
	profilJSON := []byte(`{
		"ad": "varsayilan",
		"yonlendirmeler": [],
		"kurallar": [
			{
				"id": 1, "ad": "Instagram engelle", "aksiyon": "block", "block_bicimi": "ZERO_IP",
				"kosul": {"combinator":"and","rules":[
					{"field":"domain","operator":"subdomainOf","value":"instagram.com"}
				]}
			}
		]
	}`)
	istemci.ProfilJSONYaz(context.Background(), profilJSON)
	if err := YuklePolitika(context.Background(), istemci); err != nil {
		t.Fatalf("YuklePolitika: %v", err)
	}

	adres := uctanUcaSunucuKur(t, mr.Addr())

	sorgu := new(dns.Msg)
	sorgu.SetQuestion("youtube.com.", dns.TypeA) // kuralla ESLESMIYOR -> allow

	istemciDNS := &dns.Client{Timeout: 3 * time.Second}
	yanit, _, err := istemciDNS.Exchange(sorgu, adres)
	if err != nil {
		t.Fatalf("miekg/dns sondasi basarisiz: %v", err)
	}

	if len(yanit.Answer) != 1 {
		t.Fatalf("1 kayit bekleniyordu, gelen: %+v", yanit.Answer)
	}
	a, tamam := yanit.Answer[0].(*dns.A)
	if !tamam || !a.A.Equal(allowSabitIP) {
		t.Fatalf("izinli alan adi zincirin SONUNDAKI (allowSabitYaniti) IP'yi donmeliydi, gelen: %+v", yanit.Answer[0])
	}
}

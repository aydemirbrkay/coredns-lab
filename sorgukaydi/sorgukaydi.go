// Package sorgukaydi, zincirden gecen her DNS sorgusu icin bir kayit uretir.
// Yaniti degistirmez; katalogdan kategori/platform ekleyip iki yere yazar:
// terminale okunur bir satir ve Redis'teki canli akisa bir kayit. Paneli
// kendisi cizmez -- ekrani webpanel sunar, verisini buradan okur.
package sorgukaydi

import (
	"context"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/coredns/coredns/plugin"
	"github.com/coredns/coredns/plugin/pkg/dnstest"
	"github.com/coredns/coredns/request"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/redis"
)

type SorguKaydi struct {
	Next        plugin.Handler
	Cikti       io.Writer // logların yazılacağı yer
	Redis       redis.Istemci
	CanliYazici redis.CanliYazici
}

func (p SorguKaydi) Name() string { return "sorgukaydi" }

func (p SorguKaydi) cikti() io.Writer {
	if p.Cikti != nil {
		return p.Cikti
	}
	return os.Stdout // terminale
}

func (p SorguKaydi) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	state := request.Request{W: w, Req: r}         //cihaz ipsi
	qname := strings.TrimSuffix(state.Name(), ".") // alan adının sonu nokta ise sil

	// Yaniti yakalamak icin ResponseWriter'i sarmaliyoruz. CoreDNS'in kendi
	// Recorder'i: log, metrics ve trace eklentileri de bunu kullaniyor.
	rec := dnstest.NewRecorder(w)
	rcode, err := plugin.NextOrFailure(p.Name(), p.Next, ctx, rec, r) // ürettiği yanıt kodunu (NOERROR, NXDOMAIN...) ve hatayı alıyoruz

	queryctx := CreateQueryContext(ctx, p.Redis, qname, state.IP())
	ipler := answerIPler(rec.Msg)
	satirYaz(p.cikti(), time.Now(), state.IP(), qname, ipler, queryctx.kategori, queryctx.platform)

	if p.CanliYazici != nil {
		kayit := redis.CanliKayit{
			Zaman:    time.Now(),
			Cihaz:    state.IP(),
			Tip:      dns.TypeToString[state.QType()],
			Alan:     qname,
			Kategori: queryctx.kategori,
			Platform: queryctx.platform,
			Sonuc:    dns.RcodeToString[rcode],
			Ipler:    ipStrings(ipler),
		}
		// Goroutine: yanıt istemciye zaten gönderildi, Redis'in yavaşlığı
		// DNS yolunu etkilemesin. WithoutCancel, ServeDNS dönünce
		// context iptal edilse de yazımın tamamlanmasını sağlıyor.
		go p.CanliYazici.KaydiYaz(context.WithoutCancel(ctx), kayit)
	}

	return rcode, err
}

func ipStrings(ipler []net.IP) []string {
	if len(ipler) == 0 {
		return nil
	}
	out := make([]string, len(ipler))
	for i, ip := range ipler {
		out[i] = ip.String()
	}
	return out
}

func answerIPler(m *dns.Msg) []net.IP {
	if m == nil {
		return nil
	}

	ipler := make([]net.IP, 0, len(m.Answer))
	for _, rr := range m.Answer {
		switch v := rr.(type) {
		case *dns.A:
			ipler = append(ipler, v.A)
		case *dns.AAAA:
			ipler = append(ipler, v.AAAA)
		}
	}
	return ipler
}

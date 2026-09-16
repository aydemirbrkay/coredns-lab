package canlipanel

import (
	"context"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/coredns/coredns/plugin"
	"github.com/coredns/coredns/request"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/internal/redisdepo"
)

// CanliPanel eklentinin kendisi. Next alani zincirdeki bir sonraki halka.
//
// Eklenti hicbir yere KAYIT TUTMUYOR: gordugu her sorguyu Cikti'ya bir
// satir olarak basip gecer. Kalici/gecici depolama LMDB ile denendi ve
// kaldirildi; canli sorgu akisi artik Redis uzerinden zenginlestiriliyor
// (bkz. Redis alani).
//
// Redis alani NIL OLABILIR: dogrudan struct kurulumunda (testlerde
// oldugu gibi) bos kalir. setup.go Corefile'dan kuruldugunda "redis"
// alt direktifi verilmese bile varsayilan adrese bagli bir istemci
// atar. Her iki durumda da katalog aramasi basarisiz olursa (baglanti
// yok, kayit yok) sutunlar "-" basilir, DNS davranisi degismez
// (fail-open, bkz. redisdepo.Ara).
type CanliPanel struct {
	Next  plugin.Handler
	Cikti io.Writer // logların yazılacağı yer
	Redis redisdepo.Istemci
}

func (p CanliPanel) Name() string { return "canlipanel" }

func (p CanliPanel) cikti() io.Writer {
	if p.Cikti != nil {
		return p.Cikti
	}
	return os.Stdout // terminale
}

func (p CanliPanel) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	state := request.Request{W: w, Req: r}         //cihaz ipsi
	qname := strings.TrimSuffix(state.Name(), ".") // alan adının sonu nokta ise sil

	rec := &recorder{ResponseWriter: w}                               // cevabi yakalamak icin ResponseWriter sarmaliyoruz
	rcode, err := plugin.NextOrFailure(p.Name(), p.Next, ctx, rec, r) // ürettiği yanıt kodunu (NOERROR, NXDOMAIN...) ve hatayı alıyoruz

	var kategori, platform, aksiyon string
	if p.Redis != nil {
		if kayit, bulundu := p.Redis.Ara(ctx, qname); bulundu {
			kategori, platform, aksiyon = kayit.Kategori, kayit.Platform, kayit.Aksiyon
		}
	}

	satirYaz(p.cikti(), time.Now(), state.IP(), qname, answerIPler(rec.msg), kategori, platform, aksiyon)

	return rcode, err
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

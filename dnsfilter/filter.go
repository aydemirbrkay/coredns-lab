// Package dnsfilter, politika kurallarini DNS cozumleme yolunda uygular.
//
// ZINCIRDEKI YERI: querylog -> dnsfilter -> cache -> forward
//
//   - querylog ONDE, cunku cache'ten karsilanan sorgulari da gormeli.
//   - dnsfilter cache'ten ONCE, cunku engellenen sorgu cache'e ve
//     forward'a hic gitmemeli.
//
// KARARI YUKARI TASIMA: kayda karari querylog yaziyor ama karari bu paket
// veriyor. Go context'i asagi aktigi icin querylog ctx'e bir isaretci
// koyuyor, buradaki kod onun icine yaziyor (bkz. internal/karar).
//
// ALTIN KURAL KORUNUYOR: bu yolda veritabani sorgusu, ag cagrisi ya da
// kilit YOK. Kurallar bellekte bir trie'de duruyor ve degisiklikte
// atomik olarak takas ediliyor.
package dnsfilter

import (
	"context"
	"net"
	"strconv"
	"sync/atomic"

	"github.com/coredns/coredns/plugin"
	clog "github.com/coredns/coredns/plugin/pkg/log"
	"github.com/coredns/coredns/request"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

var log = clog.NewWithPlugin("dnsfilter")

// engellenenTTL, engelleme cevaplarinin yasam suresi.
//
// KISA (30 sn) BILEREK: kullanici panelden bir kurali kaldirdiginda etki
// hizlica gorunmeli. Uzun bir TTL, istemci onbelleginde saatlerce "site
// yok" olarak kalirdi ve kullanici kurali kaldirmasina ragmen siteye
// giremezdi -- "panelde degistirdim ama olmadi" deneyimi.
const engellenenTTL = 30

// DNSFilter, eklentinin kendisi.
type DNSFilter struct {
	Next plugin.Handler

	// UyariIP / UyariIPv6, "deny" aksiyonunun dondurecegi adresler.
	// Bu adreste kucuk bir HTTP sunucusu uyari sayfasini sunar.
	//
	// UyariIP bos ise deny, block gibi davranir (NXDOMAIN): sessizce
	// izin vermek, "engelledim" denen bir kurali fiilen etkisiz
	// birakmak olurdu.
	UyariIP   net.IP
	UyariIPv6 net.IP

	// kurallar, alan adi -> kural. Salt okunur kabul edilir; guncelleme
	// yeni bir trie insa edip isaretciyi takas ederek yapilir. Bu
	// sayede DNS yolu kilit beklemez.
	kurallar atomic.Pointer[domainmatch.Trie[storage.Kural]]
}

func (f *DNSFilter) Name() string { return "dnsfilter" }

// KurallariAyarla, yeni kural kumesini ATOMIK olarak devreye alir.
//
// Devam eden sorgular eski kumeyi kullanmayi surdurur (kendi isaretci
// kopyalariyla) ve guvenle biterler; sonraki sorgular yeni kumeyi gorur.
func (f *DNSFilter) KurallariAyarla(tr *domainmatch.Trie[storage.Kural]) {
	if f == nil {
		return
	}
	f.kurallar.Store(tr)
}

// KuralSayisi, o an yuklu kural sayisi (panel/log icin).
func (f *DNSFilter) KuralSayisi() int {
	if f == nil {
		return 0
	}
	return f.kurallar.Load().Sayi()
}

func (f *DNSFilter) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	st := request.Request{W: w, Req: r}
	kural, varMi := f.kurallar.Load().Bul(st.Name())

	// Kural yok: varsayilan izin. Projenin acik kurali "hicbir alan adi
	// bastan engelli degil" -- engelleme YALNIZCA kullanici kararidir.
	if !varMi {
		f.karariYaz(ctx, karar.Allow, storage.Kural{})
		return plugin.NextOrFailure(f.Name(), f.Next, ctx, w, r)
	}

	switch kural.Aksiyon {
	case karar.Block:
		f.karariYaz(ctx, karar.Block, kural)
		return f.nxdomain(w, r)

	case karar.Deny:
		f.karariYaz(ctx, karar.Deny, kural)
		return f.yonlendir(w, r, st.QType())

	case karar.Watch:
		// Aksiyon YOK: yalnizca kayitta etiketlenir. Gorunurluk amacli --
		// "bu alan adini izliyorum" demenin sorguyu bozmadan yolu.
		f.karariYaz(ctx, karar.Watch, kural)

	default:
		// "allow" (istisna kurali) ve bilinmeyen degerler. Bilinmeyen bir
		// aksiyonda IZIN VERIYORUZ: depo katmani gecersiz aksiyonu zaten
		// reddediyor, buraya duserse veri bozulmasi demektir ve o durumda
		// interneti kesmek yanlis taraf olurdu.
		if kural.Aksiyon != karar.Allow {
			log.Warningf("bilinmeyen aksiyon %q (kural id=%d, hedef=%q); izin verildi",
				kural.Aksiyon, kural.ID, kural.Hedef)
		}
		f.karariYaz(ctx, karar.Allow, kural)
	}

	return plugin.NextOrFailure(f.Name(), f.Next, ctx, w, r)
}

// karariYaz, karari ctx tasiyicisina isler. Tasiyici yoksa (querylog
// zincirde degil) sessizce gecer -- filtreleme yine calisir.
func (f *DNSFilter) karariYaz(ctx context.Context, aksiyon string, kural storage.Kural) {
	k := karar.Oku(ctx)
	if k == nil {
		return
	}
	k.Aksiyon = aksiyon
	if kural.ID != 0 {
		k.KuralID = strconv.FormatInt(kural.ID, 10)
	}
}

// nxdomain, "bu alan adi yok" cevabi yazar.
//
// WriteMsg kullaniliyor, ham Write DEGIL: querylog'un recorder'i yalnizca
// WriteMsg'i sarmaliyor; ham yazimda kayit rcode ve cevap alanlari eksik
// kalirdi (bkz. querylog/querylog.go:recorder.Write yorumu -- o yorum tam
// da bu eklentiyi ongorerek yazilmisti).
func (f *DNSFilter) nxdomain(w dns.ResponseWriter, r *dns.Msg) (int, error) {
	m := new(dns.Msg)
	m.SetRcode(r, dns.RcodeNameError)
	m.Authoritative = true
	if err := w.WriteMsg(m); err != nil {
		return dns.RcodeServerFailure, err
	}
	return dns.RcodeNameError, nil
}

// yonlendir, uyari sunucusunun adresini doner ("deny").
//
// Sorgu tipi neyse O tip kayit donuyor: AAAA sorgusuna A kaydi koymak
// protokol ihlali olur ve bazi cozumleyicilerde cevap yok sayilir.
// Istenen tip icin adres yapilandirilmamissa BOS NOERROR donuyoruz --
// istemci diger tipi dener, sorgu yine yukari akmaz.
func (f *DNSFilter) yonlendir(w dns.ResponseWriter, r *dns.Msg, qtype uint16) (int, error) {
	if f.UyariIP == nil && f.UyariIPv6 == nil {
		// Uyari adresi hic yapilandirilmamis. Sessizce izin vermek,
		// "engelledim" denen bir kurali fiilen etkisiz birakmak olurdu.
		return f.nxdomain(w, r)
	}

	m := new(dns.Msg)
	m.SetReply(r)
	m.Authoritative = true

	baslik := func(rrtype uint16) dns.RR_Header {
		return dns.RR_Header{
			Name: r.Question[0].Name, Rrtype: rrtype,
			Class: dns.ClassINET, Ttl: engellenenTTL,
		}
	}

	switch qtype {
	case dns.TypeA:
		if ip4 := f.UyariIP.To4(); ip4 != nil {
			m.Answer = []dns.RR{&dns.A{Hdr: baslik(dns.TypeA), A: ip4}}
		}
	case dns.TypeAAAA:
		if f.UyariIPv6 != nil {
			if ip6 := f.UyariIPv6.To16(); ip6 != nil {
				m.Answer = []dns.RR{&dns.AAAA{Hdr: baslik(dns.TypeAAAA), AAAA: ip6}}
			}
		}
	}
	// Diger tipler (HTTPS/tip-65, TXT, MX...): bos NOERROR. Adres
	// dondurulecek bir tip degil ama sorgu da yukari akmamali.

	if err := w.WriteMsg(m); err != nil {
		return dns.RcodeServerFailure, err
	}
	return dns.RcodeSuccess, nil
}

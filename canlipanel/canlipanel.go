// Package canlipanel, CoreDNS zincirinden gecen HER sorguyu bir CLI
// akisina basan pasif bir eklentidir: alan adi, cihaz (istemci IP'si)
// ve gercek cevaptaki adresler. Kayit ayrica LMDB'ye de yazilir (bkz.
// internal/sorgudepo).
//
// PASIF -- KARAR VERMEZ: bu eklenti hicbir sorguyu engellemiyor,
// hicbir kural uygulamiyor. Next'i degistirmeden cagirir, cevabi
// oldugu gibi dondurur; yalnizca IZLER ve BASAR.
//
// KATEGORI/PLATFORM YOK: bilerek disarida. Basit tasarim -- kural
// motoru ve siniflandirma sonraki bir asamanin isi.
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

	"github.com/aydemirbrkay/coredns-lab/internal/sorgudepo"
)

// CanliPanel eklentinin kendisi. Next alani zincirdeki bir sonraki halka.
type CanliPanel struct {
	Next plugin.Handler
	Depo *sorgudepo.Depo

	// Cikti, satirlarin yazildigi yer. nil ise os.Stdout kullanilir --
	// testler kendi tamponunu verir.
	Cikti io.Writer
}

func (p CanliPanel) Name() string { return "canlipanel" }

func (p CanliPanel) cikti() io.Writer {
	if p.Cikti != nil {
		return p.Cikti
	}
	return os.Stdout
}

// ServeDNS, sorguyu OLDUGU GIBI Next'e iletir, gercek cevabi yakalar,
// LMDB'ye kaydeder ve bir satir basar.
func (p CanliPanel) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	st := request.Request{W: w, Req: r}
	qname := strings.TrimSuffix(st.Name(), ".")

	rec := &recorder{ResponseWriter: w}
	rcode, err := plugin.NextOrFailure(p.Name(), p.Next, ctx, rec, r)

	ipler := answerIPler(rec.msg)
	if p.Depo != nil {
		zaman := time.Now()
		if hataKaydet := p.Depo.Kaydet(st.IP(), qname, ipler, zaman); hataKaydet != nil {
			log.Warningf("sorgu LMDB'ye kaydedilemedi (%s): %v", qname, hataKaydet)
		}
		satirYaz(p.cikti(), zaman, st.IP(), qname, ipler)
	}

	return rcode, err
}

// answerIPler, cevaptaki A/AAAA kayitlarinin adreslerini sirayla
// dondurur. CNAME satirlari BILEREK atlanir -- onlar adres degil,
// yonlendirme.
func answerIPler(m *dns.Msg) []net.IP {
	if m == nil {
		return nil
	}
	var ipler []net.IP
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

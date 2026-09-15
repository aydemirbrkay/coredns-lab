// Package canlipanel, CoreDNS zincirinden gecen HER sorguyu bir CLI
// akisina basan pasif bir eklentidir: alan adi, cihaz (istemci IP'si),
// gercek cevaptaki adresler ve katalogdaki kategori/platform.
//
// PASIF -- KARAR VERMEZ: bu eklenti hicbir sorguyu engellemiyor,
// hicbir kural uygulamiyor. Next'i degistirmeden cagirir, cevabi
// oldugu gibi dondurur; yalnizca IZLER ve BASAR. Kural motoru (bkz.
// docs/superpowers/specs/2026-09-14-lmdb-gecis-design.md) ayri, sonraki
// bir asamanin isi.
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

	"github.com/aydemirbrkay/coredns-lab/internal/katalogdepo"
)

// CanliPanel eklentinin kendisi. Next alani zincirdeki bir sonraki halka.
type CanliPanel struct {
	Next plugin.Handler
	Depo *katalogdepo.Depo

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
// katalogdan kategori/platform arar ve bir satir basar.
//
// LMDB'YE YAZMIYOR: gercek bir istemci tek seferde YALNIZCA bir tip
// sorar (A ya da AAAA, ikisi birden degil); bu tek sorgunun adreslerini
// katalogdepo.IPKaydet ile kaydetmek onceki sorgudaki DIGER ailenin
// (orn. AAAA) kaydini SESSIZCE SILERDI. Bu yuzden IPler DOGRUDAN bu
// sorgunun cevabindan basiliyor, kalici depoya yazilmiyor.
func (p CanliPanel) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	st := request.Request{W: w, Req: r}
	qname := strings.TrimSuffix(st.Name(), ".")

	rec := &recorder{ResponseWriter: w}
	rcode, err := plugin.NextOrFailure(p.Name(), p.Next, ctx, rec, r)

	if p.Depo != nil {
		var kategori, platform string
		if sonuc, bulundu, hataAra := p.Depo.Ara(qname); hataAra == nil && bulundu {
			kategori, platform = sonuc.Kategori, sonuc.Platform
		}
		satirYaz(p.cikti(), time.Now(), st.IP(), qname, kategori, platform, answerIPler(rec.msg))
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

// satirYaz, tek bir sorgunun ozetini w'ye basar.
func satirYaz(w io.Writer, zaman time.Time, cihaz, alan, kategori, platform string, ipler []net.IP) {
	if kategori == "" {
		kategori = "-"
	}
	if platform == "" {
		platform = "-"
	}
	adresler := "-"
	if len(ipler) > 0 {
		parcalar := make([]string, len(ipler))
		for i, ip := range ipler {
			parcalar[i] = ip.String()
		}
		adresler = strings.Join(parcalar, ", ")
	}
	// Sabit genislikli kolonlar: bir CLI akisinda hizli goz taramasi
	// icin. fmt.Fprintf yerine strings.Builder KULLANILMIYOR -- burada
	// sicak yol performansi degil okunabilirlik onceliginin oldugu
	// tek bir yazma cagrisi yeterli.
	_, _ = writeSatir(w, zaman, cihaz, alan, kategori, platform, adresler)
}

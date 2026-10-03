// Package sorgukaydi, zincirden gecen her DNS sorgusu icin bir kayit uretir.
// Yaniti degistirmez; katalogdan kategori/platform ekleyip iki yere yazar:
// terminale okunur bir satir ve Redis'teki canli akisa bir kayit. Paneli
// kendisi cizmez -- ekrani webpanel sunar, verisini buradan okur.
package sorgukaydi

import (
	"context"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/coredns/coredns/plugin"
	"github.com/coredns/coredns/plugin/pkg/dnstest"
	"github.com/coredns/coredns/request"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/internal/arsiv"
	"github.com/aydemirbrkay/coredns-lab/internal/geoflag"
	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/internal/sorgubaglam"
	"github.com/aydemirbrkay/coredns-lab/redis"
)

type SorguKaydi struct {
	Next        plugin.Handler
	Cikti       io.Writer // logların yazılacağı yer
	Redis       redis.Istemci
	CanliYazici redis.CanliYazici
	// Arsiv, kalici arsiv (OpenObserve). nil: arsivleme kapali. KaydiYaz
	// bloklamaz, bu yuzden goroutine'siz cagrilir.
	Arsiv arsiv.Yazici
}

func (p SorguKaydi) Name() string { return "sorgukaydi" }

func (p SorguKaydi) cikti() io.Writer {
	if p.Cikti != nil {
		return p.Cikti
	}
	return os.Stdout
}

func (p SorguKaydi) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	state := request.Request{W: w, Req: r}
	qname := strings.TrimSuffix(state.Name(), ".")

	// Katalog aramasi -- kural.Handler'in QueryContext'i okuyabilmesi
	// icin NextOrFailure'dan ONCE yapiliyor (spec S8.1 madde 3). Ayni
	// arama, sadece daha erken -- toplam is DEGISMEDI.
	kayitliKategori, kayitliPlatform := "", ""
	if p.Redis != nil {
		if kayit, bulundu := p.Redis.Ara(ctx, qname); bulundu {
			kayitliKategori = kayit.Kategori
			kayitliPlatform = kayit.Platform
		}
	}
	istemciIP, istemciAdres := ayristirIstemciIP(state.IP())
	qc := sorgubaglam.YeniQueryContext(qname, istemciIP, kayitliKategori, kayitliPlatform)
	qc.IstemciUlke = istemciUlkesi(istemciAdres)
	qc.Simdi = time.Now()
	ctx = sorgubaglam.Ekle(ctx, &qc)

	// *karar.Karar tasiyicisi NextOrFailure'dan ONCE ctx'e konur --
	// ASAGIDAKI kural.Handler buraya yazar, biz geri donunce okuruz.
	k := &karar.Karar{}
	ctx = karar.Ekle(ctx, k)

	// Yaniti yakalamak icin ResponseWriter'i sarmaliyoruz.
	rec := dnstest.NewRecorder(w)
	rcode, err := plugin.NextOrFailure(p.Name(), p.Next, ctx, rec, r)

	ipler := answerIPler(rec.Msg)
	satirYaz(p.cikti(), time.Now(), state.IP(), qname, ipler, qc.Kategori, qc.Platform)

	if p.CanliYazici != nil || p.Arsiv != nil {
		// k.Aksiyon'un sifir degeri "karar verilmedi" demektir (bkz.
		// internal/karar.Karar dokumantasyonu); bu, hicbir kuralin
		// eslesmedigi sıradan izin verilen trafikte olagandir. querylog
		// BU DONUSUMU yapmakla yukumlu paket oldugu icin burada Allow'a
		// cevriliyor -- internal/karar donmuyor, sadece burada okunuyor.
		kararDegeri := k.Aksiyon
		if kararDegeri == "" {
			kararDegeri = karar.Allow
		}

		// rec.Rcode KULLANILIR, rcode DEGISKENI DEGIL: kendi yanitini
		// yazan bir eklenti CoreDNS gelenegince RcodeSuccess doner, gercek
		// rcode dnstest.Recorder.WriteMsg'de yakalanan budur. ISTISNA:
		// zincir YAZMADAN hata kodu donduyse (ust akis coktugunde forward
		// SERVFAIL) yaniti sunucu yazar, recorder hic gormez -- o zaman
		// donus degeri gercek sonuctur.
		sonucKodu := rec.Rcode
		if !plugin.ClientWrite(rcode) {
			sonucKodu = rcode
		}

		// Engellenen/yonlendirilen sorguda istemciye GERCEK yanit DEGIL
		// gidiyor (0.0.0.0 ya da yonlendirme hedefi) -- bu IP'lerin
		// ulkesini OGRENILMIS HARITAYA (dns:alan_ulke) yazmak alan adini
		// YANLIS ulkeye baglar: ornegin bir IP'ye yonlendirme kuralinda
		// hedef IP'nin ulkesi, sorgulanan alan adinin ulkesi SANILIRDI
		// (bulgu 1b-4). Ulke YALNIZCA iki durumda kaydedilir:
		//   - karar=allow: rec.Msg GERCEK upstream yanitidir.
		//   - kural tembel cozum YAPTIYSA (CevapCozuldu): bu cozum,
		//     nihai aksiyon ne olursa olsun upstream'in GERCEK cevabidir
		//     (spec GeoIP S2.6).
		var ulkeler []string
		switch {
		case qc.CevapCozuldu:
			ulkeler = qc.CevapUlkeleri
		case kararDegeri == karar.Allow:
			ulkeler = geoflag.Varsayilan().MesajUlkeleri(rec.Msg)
		}

		kayit := redis.CanliKayit{
			Zaman:       time.Now(),
			Cihaz:       state.IP(),
			Tip:         dns.TypeToString[state.QType()],
			Alan:        qname,
			Kategori:    qc.Kategori,
			Platform:    qc.Platform,
			Sonuc:       dns.RcodeToString[sonucKodu],
			Karar:       kararDegeri,
			KuralID:     k.KuralID,
			Ipler:       ipStrings(ipler),
			Ulke:        strings.ToUpper(strings.Join(ulkeler, ",")),
			IstemciUlke: strings.ToUpper(qc.IstemciUlke),
		}
		if p.CanliYazici != nil {
			go p.CanliYazici.KaydiYaz(context.WithoutCancel(ctx), kayit)
		}
		if p.Arsiv != nil {
			p.Arsiv.KaydiYaz(kayit)
		}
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

// ayristirIstemciIP, state.IP()'yi (ZONE'LU IPv6 adresler DAHIL) coker
// ve hem net.IP (kural agaci icin) hem netip.Addr (ulke aramasi icin,
// AYNI ayristirmadan -- cift parse yok) formunu doner.
//
// net.ParseIP zone etiketini ("fe80::1%eth0") REDDEDIP nil doner --
// bind Wi-Fi gibi bir arayuzde dinlerken link-local istemciler bu
// bicimde gelir ve istemci_ip/grup kurallari SESSIZCE devre disi
// kaliyordu (bulgu 1b-6/1c-3). netip.ParseAddr zone'u ANLAR; net.IP
// zone TASIMADIGI icin WithZone("") ile atilir, kalan 4/16 baytlik
// adres aynen kalir.
func ayristirIstemciIP(ip string) (net.IP, netip.Addr) {
	adres, err := netip.ParseAddr(ip)
	if err != nil {
		return net.ParseIP(ip), netip.Addr{} // yedek -- normalde buraya dusmemeli
	}
	return net.IP(adres.WithZone("").AsSlice()), adres
}

// istemciUlkesi, istemci adresinin ulke kodunu (KUCUK harf, kural icin)
// doner; LAN adreslerinde, GeoIP kapaliyken ve gecersiz adreste bos.
func istemciUlkesi(adres netip.Addr) string {
	if !adres.IsValid() {
		return ""
	}
	kod, ok := geoflag.Varsayilan().Lookup(adres.Unmap())
	if !ok {
		return ""
	}
	return strings.ToLower(kod)
}

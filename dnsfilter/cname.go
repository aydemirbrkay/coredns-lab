package dnsfilter

import (
	"context"
	"strings"

	"github.com/coredns/coredns/plugin"
	"github.com/coredns/coredns/request"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// cnameYakalayici, zincirin geri kalaninin (cache/forward) yazdigi cevabi
// GERCEK istemciye iletmeden once yakalar -- querylog'un recorder
// deseniyle ayni yontem (bkz. querylog/querylog.go). WriteMsg cagrisini
// gercek yaziciya YONLENDIRMEZ, yalnizca saklar: karar CNAME zincirine
// bakildiktan SONRA verilir.
type cnameYakalayici struct {
	dns.ResponseWriter
	mesaj *dns.Msg
}

func (y *cnameYakalayici) WriteMsg(m *dns.Msg) error {
	y.mesaj = m
	return nil
}

// cevabiZincirIleGonder, sorguyu zincirin geri kalanina iletir ve
// CEVAPTAKI CNAME zincirini de kural motorundan gecirir.
//
// NEDEN GEREKLI: buraya kadarki her karar yalnizca SORUYA bakiyordu. Bir
// izleme/reklam alani, engellenen kendi adini DOGRUDAN sordurmak yerine
// once izin verilen bir isim (orn. bir CDN) sordurup CNAME ile engellenen
// alana yonlendirebilir -- bu, engelleyici atlatmanin bilinen bir
// yontemi. Cevap elimize gecmeden bunu goremeyiz; bu yuzden Next'i GERCEK
// yaziciya degil kendi yakalayicimiza yazdiriyoruz, CNAME hedeflerini
// kontrol edip SONRA gercek yaziciya (ya da engelleme cevabina) karar
// veriyoruz.
//
// Bu fonksiyon YALNIZCA sorunun kendisi icin kesin bir karar (block/deny)
// YOKKEN cagrilir -- kesin karar varsa cevabi sormaya hic gerek yok,
// ServeDNS o durumda Next'e hic dokunmadan doner.
func (f *DNSFilter) cevabiZincirIleGonder(ctx context.Context, w dns.ResponseWriter, r *dns.Msg, st request.Request, d *FiltreDurumu) (int, error) {
	y := &cnameYakalayici{ResponseWriter: w}
	rc, err := plugin.NextOrFailure(f.Name(), f.Next, ctx, y, r)
	if y.mesaj == nil {
		// Next hicbir cevap yazmadi (hata ya da bos gecis) -- gosterecek
		// bir sey yok, oldugu gibi don.
		return rc, err
	}

	if kural, sinif, ok := d.cnameZinciriniCozumle(y.mesaj, st.IP()); ok {
		switch kural.Aksiyon {
		case karar.Block:
			f.karariYaz(ctx, karar.Block, kural, sinif)
			return f.nxdomain(w, r)
		case karar.Deny:
			f.karariYaz(ctx, karar.Deny, kural, sinif)
			return f.yonlendir(w, r, st.QType())
		case karar.Watch:
			f.karariYaz(ctx, karar.Watch, kural, sinif)
		default:
			f.karariYaz(ctx, karar.Allow, kural, sinif)
		}
	}

	if werr := w.WriteMsg(y.mesaj); werr != nil {
		return dns.RcodeServerFailure, werr
	}
	return rc, err
}

// cnameZinciriniCozumle, cevaptaki her CNAME kaydinin HEDEFINI (sorunun
// kendisi degil) ayni kapsam/ozgullluk sirasiyla arar -- qname icin
// kullanilan d.cozumle ile BIREBIR AYNI motor, boylece "CNAME hedefi de
// tekil-alan-adi/benzeri/servis/kategori hiyerarsisine tabi" garantisi
// ayrica bakim gerektirmez. Siniflandirma da HEDEFIN kendisinden
// okunuyor (sorunun degil) -- cdninstagram.com'a CNAME yapan bir alan,
// cdninstagram.com'un kategori/servisiyle degerlendirilmeli.
//
// Zincirde birden fazla CNAME varsa (CDN'lerde yaygin) hepsi sirayla
// denenir, ilk eslesen kural doner.
func (d *FiltreDurumu) cnameZinciriniCozumle(m *dns.Msg, clientIP string) (storage.Kural, Siniflandirma, bool) {
	for _, rr := range m.Answer {
		cn, ok := rr.(*dns.CNAME)
		if !ok {
			continue
		}
		hedef := strings.ToLower(strings.TrimSuffix(cn.Target, "."))
		sinif, _ := d.Siniflandirmalar.Bul(hedef)
		if kural, ok := d.cozumle(hedef, sinif, clientIP); ok {
			return kural, sinif, true
		}
	}
	return storage.Kural{}, Siniflandirma{}, false
}

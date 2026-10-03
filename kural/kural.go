package kural

import (
	"context"
	"strconv"
	"strings"

	"github.com/coredns/coredns/plugin"
	"github.com/coredns/coredns/plugin/pkg/nonwriter"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/internal/geoflag"
	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/internal/sorgubaglam"
)

// Handler, "kural" eklentisinin ServeDNS uygulamasi. Ismi paketin
// kendisiyle (kural) AYNI OLAMAZDI: Kural, JSON kural modelinin adi
// (model.go) -- CoreDNS eklentileri genelde paket adiyla ayni isimli
// struct kullanir (bkz. sorgukaydi.SorguKaydi), burada JSON modeliyle
// CAKISTIGI icin genel "Handler" adi kullanildi.
type Handler struct {
	Next plugin.Handler
}

func (h Handler) Name() string { return "kural" }

func (h Handler) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	pol := Aktif()
	qc := sorgubaglam.Oku(ctx)

	if pol == nil || qc == nil {
		return plugin.NextOrFailure(h.Name(), h.Next, ctx, w, r)
	}

	// Tembel cozumleme (spec GeoIP S2.5): cevap_ulke iceren bir kurala
	// gelinince sorgu zincirin asagisina (cache -> forward) gonderilir ama
	// yanit istemciye YAZILMAZ, yakalanir. Upstream'e EN FAZLA BIR KEZ
	// gidilir; ulke kuralina ulasmayan sorgular hic etkilenmez.
	var yakalanan *nonwriter.Writer
	var yRcode int
	var yErr error
	coz := func() {
		if yakalanan != nil {
			return
		}
		yakalanan = nonwriter.New(w)
		yRcode, yErr = plugin.NextOrFailure(h.Name(), h.Next, ctx, yakalanan, r)
		qc.CevapUlkeleri = geoflag.Varsayilan().MesajUlkeleri(yakalanan.Msg)
		qc.CevapCozuldu = true
	}
	// coz, qc.CevapCoz UZERINDEN YAPRAK SEVIYESINDE (cevap_ulke, bkz.
	// dugum.go) cagrilir -- kural DUZEYINDE kosulsuzca cagirmak, kuralin
	// BASKA bir kosulu zaten sonucu belirlemisken (kisa devre) bile
	// upstream'e gidiyordu (bulgu 1b-1/Ana1-4).
	qc.CevapCoz = coz
	// devam: izin ver ya da eslesme yok. Cozulduyse yakalanan YAZILIR,
	// zincir IKINCI KEZ cagrilmaz.
	devam := func() (int, error) {
		if yakalanan == nil {
			return plugin.NextOrFailure(h.Name(), h.Next, ctx, w, r)
		}
		if yakalanan.Msg != nil {
			w.WriteMsg(yakalanan.Msg)
			// YAZDIYSAK RcodeSuccess: alt eklentinin kodu ClientWrite disi
			// olsaydi sunucu ikinci bir paket yazardi (spec GeoIP S5 not 1).
			// Gercek rcode Msg.Rcode'da; sorgukaydi rec'ten okur.
			return dns.RcodeSuccess, nil
		}
		return yRcode, yErr // yazilmadi (orn. forward SERVFAIL): sunucu yazar
	}

	for i := range pol.Kurallar {
		k := &pol.Kurallar[i]
		if !k.Kosul.Degerlendir(qc) {
			continue
		}

		// Yonlendirme hedefi bir ALAN ADIYSA ve sorgulanan ad TAM OLARAK
		// o hedefse, bu kural ATLANIR (sonraki kurallara gecilir): istemci
		// uyari sayfasini (yonlendirme hedefini) KENDISI sorarken hedef
		// kendine isaret eden bir CNAME alirsa tarayici sonsuz donguye
		// girer, sayfa hic acilmaz (bulgu 1b-2).
		var hedef *Yonlendirme
		if k.Aksiyon == Yonlendir {
			hedef = pol.Hedef(k.HedefID)
			if hedef != nil && hedef.IP == nil && strings.EqualFold(hedef.Hedef, qc.Domain) {
				continue
			}
		}

		// ILK ESLESEN KAZANDI. Alttaki kurallar HIC denenmeyecek (spec S6).
		if kd := karar.Oku(ctx); kd != nil {
			kd.Aksiyon = KayitAksiyonu(k.Aksiyon)
			kd.KuralID = strconv.Itoa(k.ID)
			kd.Kategori = qc.Kategori
			kd.Servis = qc.Platform
		}

		if k.Aksiyon == Allow {
			return devam()
		}

		// engelle / yonlendir: yakalanan yanit (varsa) ATILIR.
		w.WriteMsg(EngellemeYaniti(r, k.BlockBicimi, hedef))

		// CoreDNS gelenegi: kendi yanitini yazan eklenti RcodeSuccess
		// doner. Gercek rcode'u sorgukaydi rec.Rcode'dan okuyor.
		return dns.RcodeSuccess, nil
	}

	return devam()
}

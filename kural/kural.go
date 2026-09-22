package kural

import (
	"context"
	"strconv"

	"github.com/coredns/coredns/plugin"
	"github.com/miekg/dns"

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

	for i := range pol.Kurallar {
		k := &pol.Kurallar[i]
		if !k.Kosul.Degerlendir(qc) {
			continue
		}

		// ILK ESLESEN KAZANDI. Alttaki kurallar HIC denenmeyecek (spec S6).
		if kd := karar.Oku(ctx); kd != nil {
			kd.Aksiyon = KayitAksiyonu(k.Aksiyon)
			kd.KuralID = strconv.Itoa(k.ID)
			kd.Kategori = qc.Kategori
			kd.Servis = qc.Platform
		}

		if k.Aksiyon == Allow {
			return plugin.NextOrFailure(h.Name(), h.Next, ctx, w, r)
		}

		var hedef *Yonlendirme
		if k.Aksiyon == Yonlendir {
			hedef = pol.Hedef(k.HedefID)
		}
		w.WriteMsg(EngellemeYaniti(r, k.BlockBicimi, hedef))

		// CoreDNS gelenegi: kendi yanitini yazan eklenti RcodeSuccess
		// doner. Gercek rcode'u sorgukaydi rec.Rcode'dan okuyor.
		return dns.RcodeSuccess, nil
	}

	return plugin.NextOrFailure(h.Name(), h.Next, ctx, w, r)
}

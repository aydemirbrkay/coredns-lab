// Package webpanel, kontrol panelinin web arayuzunu sunar. DNS zincirine
// katilmaz (ServeDNS yok), tek yaptigi setup asamasinda bir HTTP sunucusu
// baslatmak. Verinin tamami Redis'ten okunur:
//
//   - GET  /api/sorgular         -- sorgukaydi'nin yazdigi canli akis
//   - POST /api/sorgular/temizle -- canli akis listesini siler
//   - GET  /api/katalog          -- katalogun tamami
//
// Paket uc dosyaya bolunmus durumda:
//
//	setup.go   Corefile ayristirma + sunucu baslatma (bu dosya)
//	api.go     HTTP uc noktalari
//	embed.go   derlenmis panelin gomulmesi
//
// Arayuzun KAYNAGI bu pakette degil, depo kokundeki ui/ altinda
// (React + Vite); ayrintisi icin embed.go ve ui/README.md.
package webpanel

import (
	"net/http"

	"github.com/coredns/caddy"
	"github.com/coredns/coredns/plugin"
	clog "github.com/coredns/coredns/plugin/pkg/log"
	"github.com/coredns/coredns/plugin/pkg/reuseport"

	"github.com/aydemirbrkay/coredns-lab/redis"
)

var log = clog.NewWithPlugin("webpanel")

func init() { plugin.Register("webpanel", setup) }

// varsayilanAdres, "webpanel [adres]" satirinda adres verilmezse kullanilir.
const varsayilanAdres = "127.0.0.1:8080"

// parse, "webpanel [adres]" satirini okur.
func parse(c *caddy.Controller) (string, error) {
	adres := varsayilanAdres
	for c.Next() {
		args := c.RemainingArgs()
		if len(args) > 1 {
			return "", c.ArgErr()
		}
		if len(args) == 1 {
			adres = args[0]
		}
		if c.NextBlock() {
			return "", c.ArgErr()
		}
	}
	return adres, nil
}

func setup(c *caddy.Controller) error {
	adres, err := parse(c)
	if err != nil {
		return plugin.Error("webpanel", err)
	}

	altFS, err := panelDosyalari()
	if err != nil {
		return plugin.Error("webpanel", err)
	}

	// istemci, sorgukaydi'nin yazdigi ayni Redis'e baglanir.
	istemci := redis.Yeni(redis.VarsayilanAdres)

	mux := http.NewServeMux()
	uclariBagla(mux, istemci, http.FileServer(http.FS(altFS)))

	// Port SENKRON baglanir, goroutine icinde degil. Boylece port mesgulse
	// hata setup'tan doner ve CoreDNS hic acilmaz; aksi halde DNS calisir
	// ama panel olu olur ve bunu ancak tarayiciyi acinca fark edersin.
	// CoreDNS'in kendi metrics eklentisi de ayni sirayi izliyor.
	ln, err := reuseport.Listen("tcp", adres)
	if err != nil {
		return plugin.Error("webpanel", err)
	}

	// Buradan sonrasi gercekten dinliyor: "hazir" artik dogru.
	go func() {
		if err := http.Serve(ln, mux); err != nil {
			log.Errorf("panel sunucusu durdu: %v", err)
		}
	}()
	log.Infof("panel hazir: http://%s", ln.Addr())
	return nil
}

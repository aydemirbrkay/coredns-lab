package canlipanel

import (
	"github.com/coredns/caddy"
	"github.com/coredns/coredns/core/dnsserver"
	"github.com/coredns/coredns/plugin"
	clog "github.com/coredns/coredns/plugin/pkg/log"

	"github.com/aydemirbrkay/coredns-lab/internal/katalogdepo"
)

var log = clog.NewWithPlugin("canlipanel")

// varsayilanDb, "db" verilmezse kullanilan LMDB dizini.
const varsayilanDb = "data/katalog.lmdb"

func init() { plugin.Register("canlipanel", setup) }

type config struct {
	db string
}

func defaultConfig() config { return config{db: varsayilanDb} }

// parse, Corefile'daki "canlipanel { ... }" blogunu okur.
func parse(c *caddy.Controller) (config, error) {
	cfg := defaultConfig()
	for c.Next() {
		if len(c.RemainingArgs()) > 0 {
			return cfg, c.ArgErr()
		}
		for c.NextBlock() {
			switch c.Val() {
			case "db":
				if !c.NextArg() {
					return cfg, c.ArgErr()
				}
				cfg.db = c.Val()
			default:
				return cfg, c.ArgErr()
			}
		}
	}
	return cfg, nil
}

// setup, Corefile'da "canlipanel" satiri gorulunce cagrilir.
//
// KATALOG ACILAMAZSA DNS BASLAMAZ: eldeki mevcut eklentilerin aksine
// (querylog/setup.go'daki gibi "kayit tutulamasa da DNS calissin"
// felsefesi) bu eklentinin BUTUN ISI katalogu okumak -- katalog yoksa
// eklentinin kendisi anlamsiz, sessizce yarim calismasindansa acikca
// hata vermesi dogru.
func setup(c *caddy.Controller) error {
	cfg, err := parse(c)
	if err != nil {
		return plugin.Error("canlipanel", err)
	}

	depo, err := katalogdepo.Ac(cfg.db, 0)
	if err != nil {
		return plugin.Error("canlipanel", err)
	}
	yazilan, err := depo.Tohumla()
	if err != nil {
		return plugin.Error("canlipanel", err)
	}
	log.Infof("katalog hazir (%s): %d alan adi tohumlandi/dogrulandi", cfg.db, yazilan)

	dnsserver.GetConfig(c).AddPlugin(func(next plugin.Handler) plugin.Handler {
		return CanliPanel{Next: next, Depo: depo}
	})
	return nil
}

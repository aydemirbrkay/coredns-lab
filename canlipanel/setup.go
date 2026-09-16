package canlipanel

import (
	"github.com/coredns/caddy"
	"github.com/coredns/coredns/core/dnsserver"
	"github.com/coredns/coredns/plugin"

	"github.com/aydemirbrkay/coredns-lab/internal/redisdepo"
)

func init() { plugin.Register("canlipanel", setup) }

// varsayilanRedisAdresi, "redis" alt direktifi verilmezse kullanilan
// adres (yerel Memurai/Redis, varsayilan port).
const varsayilanRedisAdresi = "127.0.0.1:6379"

// parse, Corefile'daki "canlipanel" satirini/blogunu okur:
//
//	canlipanel
//	canlipanel {
//	    redis 127.0.0.1:6379
//	}
//
// "redis" verilmezse varsayilanRedisAdresi kullanilir -- eski, bloksuz
// Corefile'lar (bkz. Corefile.test) hala calisir.
func parse(c *caddy.Controller) (redisAdresi string, err error) {
	redisAdresi = varsayilanRedisAdresi
	for c.Next() {
		if len(c.RemainingArgs()) > 0 {
			return "", c.ArgErr()
		}
		for c.NextBlock() {
			switch c.Val() {
			case "redis":
				if !c.NextArg() {
					return "", c.ArgErr()
				}
				redisAdresi = c.Val()
				if c.NextArg() {
					return "", c.ArgErr()
				}
			default:
				return "", c.Errf("bilinmeyen canlipanel ayari %q", c.Val())
			}
		}
	}
	return redisAdresi, nil
}

func setup(c *caddy.Controller) error {
	redisAdresi, err := parse(c)
	if err != nil {
		return plugin.Error("canlipanel", err)
	}

	istemci := redisdepo.Yeni(redisAdresi)

	dnsserver.GetConfig(c).AddPlugin(func(next plugin.Handler) plugin.Handler {
		return CanliPanel{Next: next, Redis: istemci}
	})
	return nil
}

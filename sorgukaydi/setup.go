package sorgukaydi

import (
	"github.com/coredns/caddy"
	"github.com/coredns/coredns/core/dnsserver"
	"github.com/coredns/coredns/plugin"

	"github.com/aydemirbrkay/coredns-lab/redis"
)

func init() { plugin.Register("sorgukaydi", setup) }

// varsayilanRedisAdresi, "redis" alt direktifi verilmezse kullanilan adres.
const varsayilanRedisAdresi = redis.VarsayilanAdres

// parse, Corefile'daki "sorgukaydi" satirini/blogunu okur; "redis"
// verilmezse varsayilanRedisAdresi kullanilir, yani bloksuz yazilis da
// gecerli:
//
//	sorgukaydi
//	sorgukaydi {
//	    redis 127.0.0.1:6379
//	}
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
				return "", c.Errf("bilinmeyen sorgukaydi ayari %q", c.Val())
			}
		}
	}
	return redisAdresi, nil
}

func setup(c *caddy.Controller) error {
	redisAdresi, err := parse(c)
	if err != nil {
		return plugin.Error("sorgukaydi", err)
	}

	// istemci iki is yapar: katalog aramasi (Ara) ve canli akisa yazma (KaydiYaz).
	istemci := redis.Yeni(redisAdresi)

	dnsserver.GetConfig(c).AddPlugin(func(next plugin.Handler) plugin.Handler {
		return SorguKaydi{Next: next, Redis: istemci, CanliYazici: istemci}
	})
	return nil
}

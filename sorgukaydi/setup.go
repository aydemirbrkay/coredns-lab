package sorgukaydi

import (
	"github.com/coredns/caddy"
	"github.com/coredns/coredns/core/dnsserver"
	"github.com/coredns/coredns/plugin"

	"github.com/aydemirbrkay/coredns-lab/redis"
)

func init() { plugin.Register("sorgukaydi", setup) }

const varsayilanRedisAdresi = redis.VarsayilanAdres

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

	// canliIstemci: canli akis kaydi (dns:canli LIST). katalog: RAM
	// onbellekli katalog aramasi (spec S0.4). AYRI baglantilar --
	// KatalogOnbellek kendi ic Client'ini tutuyor; go-redis havuzlari
	// ucuz oldugu icin paylasima gerek yok, basitlik tercih edildi.
	canliIstemci := redis.Yeni(redisAdresi)
	katalog := redis.YeniKatalogOnbellek(redisAdresi)

	dnsserver.GetConfig(c).AddPlugin(func(next plugin.Handler) plugin.Handler {
		return SorguKaydi{Next: next, Redis: katalog, CanliYazici: canliIstemci}
	})
	return nil
}

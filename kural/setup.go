package kural

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/coredns/caddy"
	"github.com/coredns/coredns/core/dnsserver"
	"github.com/coredns/coredns/plugin"

	"github.com/aydemirbrkay/coredns-lab/redis"
)

func init() { plugin.Register("kural", setup) }

// varsayilanRedisAdresi, "redis" alt direktifi verilmezse kullanilir.
const varsayilanRedisAdresi = redis.VarsayilanAdres

// profilBeklemeAraligi, acilista profil bulunamadiginda ProfilBekle'nin
// Redis'e yeniden bakma araligi. Testler kisaltabilsin diye degisken.
var profilBeklemeAraligi = 10 * time.Second

// bekleyiciBasladi: "kural" her sunucu blogunda ayri setup'tan gecer;
// ProfilBekle surec basina TEK kez baslatilir (politika zaten tekil).
var bekleyiciBasladi atomic.Bool

// parse, Corefile'daki "kural" satirini/blogunu okur --
// sorgukaydi/setup.go ile AYNI desen:
//
//	kural
//	kural {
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
				return "", c.Errf("bilinmeyen kural ayari %q", c.Val())
			}
		}
	}
	return redisAdresi, nil
}

func setup(c *caddy.Controller) error {
	redisAdresi, err := parse(c)
	if err != nil {
		return plugin.Error("kural", err)
	}

	depo := redis.Yeni(redisAdresi)
	// YuklePolitika HATA DONEBILIR -- Redis'e erisilemediginde (ErrDepoOkunamadi)
	// VEYA profil JSON'u BOZUKSA. Iki durumda da acilis DURMAZ: spec S10
	// "acilista HATA loglanir, o politika yuklenmez, eskisi kalir" --
	// DNS'in hic calismamasi, kurallarin uygulanmamasindan agir. Redis
	// erisilemezse ProfilBekle (asagida) denemeye devam eder; profil
	// BOZUKSA kullanici panelde duzeltip kaydedince politika devreye girer.
	if err := YuklePolitika(context.Background(), depo); err != nil {
		log.Errorf("%v -- kurallar UYGULANMIYOR, panelden duzeltilip kaydedilene kadar her sey izinli", err)
	}
	if !profilGoruldu.Load() && bekleyiciBasladi.CompareAndSwap(false, true) {
		go ProfilBekle(context.Background(), depo, profilBeklemeAraligi)
	}

	dnsserver.GetConfig(c).AddPlugin(func(next plugin.Handler) plugin.Handler {
		return Handler{Next: next}
	})
	return nil
}

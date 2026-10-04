package sorgukaydi

import (
	"net/url"
	"path/filepath"
	"regexp"
	"sync/atomic"

	"github.com/coredns/caddy"
	"github.com/coredns/coredns/core/dnsserver"
	"github.com/coredns/coredns/plugin"
	clog "github.com/coredns/coredns/plugin/pkg/log"

	"github.com/aydemirbrkay/coredns-lab/internal/arsiv"
	"github.com/aydemirbrkay/coredns-lab/redis"
)

// akimAdiGecerli, OpenObserve akim (stream) adinin uyması gereken bicim.
var akimAdiGecerli = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

func init() { plugin.Register("sorgukaydi", setup) }

var log = clog.NewWithPlugin("sorgukaydi")

// budamaBasladi: ogrenilmis ulke haritasinin budamasi surec basina TEK
// arka plan isinde; her sunucu blogu ayri setup'tan gecse de.
var budamaBasladi atomic.Bool

const varsayilanRedisAdresi = redis.VarsayilanAdres

// ayarlar, Corefile'daki "sorgukaydi" blogunun icerigi. ooURL bossa
// arsivleme kapali (spec S12.3: alt direktif opsiyonel).
type ayarlar struct {
	redisAdresi string
	ooURL       string
	ooAkim      string
}

// parse, "sorgukaydi" satirini/blogunu okur:
//
//	sorgukaydi
//	sorgukaydi {
//	    redis 127.0.0.1:6379
//	    openobserve http://127.0.0.1:5080 dns_sorgulari
//	}
//
// Kimlik bilgisi BURADA YOK: Corefile git'te takip ediliyor, parola
// .gitignore'daki openobserve.env'den okunur (spec S8.2).
func parse(c *caddy.Controller) (ayarlar, error) {
	a := ayarlar{redisAdresi: varsayilanRedisAdresi}
	for c.Next() {
		if len(c.RemainingArgs()) > 0 {
			return ayarlar{}, c.ArgErr()
		}
		for c.NextBlock() {
			switch c.Val() {
			case "redis":
				args := c.RemainingArgs()
				if len(args) != 1 {
					return ayarlar{}, c.ArgErr()
				}
				a.redisAdresi = args[0]
			case "openobserve":
				// Ayni blokta IKINCI bir openobserve satiri eskiden
				// SESSIZCE kazanıyordu (ilki hic uygulanmamis gibi
				// davranirdi, hata yok) -- bulgu 2b-5.
				if a.ooURL != "" {
					return ayarlar{}, c.Err("openobserve en fazla bir kez belirtilebilir")
				}
				args := c.RemainingArgs()
				if len(args) != 2 {
					return ayarlar{}, c.ArgErr()
				}
				u, err := url.Parse(args[0])
				if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
					return ayarlar{}, c.Errf("openobserve URL'si gecersiz (http(s):// ve bir host icermeli): %q", args[0])
				}
				if !akimAdiGecerli.MatchString(args[1]) {
					return ayarlar{}, c.Errf("openobserve akim adi gecersiz (yalnizca harf/sayi/alt cizgi olmali): %q", args[1])
				}
				a.ooURL, a.ooAkim = args[0], args[1]
			default:
				return ayarlar{}, c.Errf("bilinmeyen sorgukaydi ayari %q", c.Val())
			}
		}
	}
	return a, nil
}

func setup(c *caddy.Controller) error {
	a, err := parse(c)
	if err != nil {
		return plugin.Error("sorgukaydi", err)
	}

	// canliIstemci: canli akis kaydi (dns:canli LIST). katalog: RAM
	// onbellekli katalog aramasi (spec S0.4). AYRI baglantilar --
	// KatalogOnbellek kendi ic Client'ini tutuyor; go-redis havuzlari
	// ucuz oldugu icin paylasima gerek yok, basitlik tercih edildi.
	canliIstemci := redis.Yeni(a.redisAdresi)
	// Budama sorgu yolunda DEGIL, burada (spec GeoIP S5 not 2).
	if budamaBasladi.CompareAndSwap(false, true) {
		go canliIstemci.BudamaDongusu()
	}
	katalog := redis.YeniKatalogOnbellek(a.redisAdresi)

	// Arsiv yazicisi interface olarak tutulur: kimlik okunamazsa nil
	// INTERFACE kalmali, nil *OpenObserveYazici degil.
	var arsivYazici arsiv.Yazici
	if a.ooURL != "" {
		// openobserve.env Corefile'in yaninda: tools/openobserve-baslat.ps1
		// onu oraya yazar. Okunamazsa arsiv KAPALI, DNS ACILIR (spec S10).
		envYolu := filepath.Join(filepath.Dir(c.File()), "openobserve.env")
		kimlik, err := arsiv.KimlikOku(envYolu)
		if err != nil {
			log.Errorf("openobserve arsivi KAPALI: %v", err)
		} else {
			arsivYazici = arsiv.Yeni(a.ooURL, a.ooAkim, kimlik.Kullanici, kimlik.Parola)
		}
	}

	dnsserver.GetConfig(c).AddPlugin(func(next plugin.Handler) plugin.Handler {
		return SorguKaydi{Next: next, Redis: katalog, CanliYazici: canliIstemci, Arsiv: arsivYazici}
	})
	return nil
}

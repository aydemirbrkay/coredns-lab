// Package ulke, GeoLite2 ulke veritabanini yukler ve gunluk gunceller.
// ServeDNS'i YOKTUR (webpanel gibi): tek isi surec genelindeki
// geoflag.Varsayilan() cozumleyicisini doldurmak. sorgukaydi ve kural onu
// okur (spec GeoIP S2.2).
package ulke

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/coredns/caddy"
	"github.com/coredns/coredns/plugin"
	clog "github.com/coredns/coredns/plugin/pkg/log"

	"github.com/aydemirbrkay/coredns-lab/internal/envdosya"
	"github.com/aydemirbrkay/coredns-lab/internal/geoflag"
)

func init() { plugin.Register("ulke", setup) }

var log = clog.NewWithPlugin("ulke")

const (
	varsayilanGuncelleme = 24 * time.Hour
	kimlikDosyasi        = "geoip.env"
)

// donguBasladi: "ulke" birden fazla sunucu blogunda yazilsa da guncelleme
// dongusu surec basina TEK kez baslar (cozumleyici zaten tekil).
var donguBasladi atomic.Bool

// ayarlar, Corefile'daki "ulke" blogu.
type ayarlar struct {
	dosya    string
	guncelle time.Duration
}

// parse, blogu okur:
//
//	ulke {
//	    dosya GeoLite2-Country.mmdb
//	    guncelle 24h
//	}
//
// "dosya" zorunlu; "guncelle" verilmezse 24h, 0 otomatik guncellemeyi kapatir.
func parse(c *caddy.Controller) (ayarlar, error) {
	a := ayarlar{guncelle: varsayilanGuncelleme}
	for c.Next() {
		if len(c.RemainingArgs()) > 0 {
			return ayarlar{}, c.ArgErr()
		}
		for c.NextBlock() {
			switch c.Val() {
			case "dosya":
				args := c.RemainingArgs()
				if len(args) != 1 {
					return ayarlar{}, c.ArgErr()
				}
				a.dosya = args[0]
			case "guncelle":
				args := c.RemainingArgs()
				if len(args) != 1 {
					return ayarlar{}, c.ArgErr()
				}
				d, err := time.ParseDuration(args[0])
				if err != nil {
					return ayarlar{}, c.Errf("ulke guncelle suresi cozulemedi %q: %v", args[0], err)
				}
				if d < 0 {
					return ayarlar{}, c.Errf("ulke guncelle suresi negatif olamaz: %q", args[0])
				}
				a.guncelle = d
			default:
				return ayarlar{}, c.Errf("bilinmeyen ulke ayari %q", c.Val())
			}
		}
	}
	if a.dosya == "" {
		return ayarlar{}, c.Err("ulke blogunda 'dosya' ayari zorunlu")
	}
	return a, nil
}

func setup(c *caddy.Controller) error {
	a, err := parse(c)
	if err != nil {
		return plugin.Error("ulke", err)
	}

	// Goreli yollar Corefile'in dizinine gore (openobserve.env ile ayni).
	dizin := filepath.Dir(c.File())
	yol := a.dosya
	if !filepath.IsAbs(yol) {
		yol = filepath.Join(dizin, yol)
	}

	cr := geoflag.Varsayilan()
	if veri, err := os.ReadFile(yol); err != nil {
		log.Warningf("ulke veritabani okunamadi (%v); indirilene kadar ulke kosullari eslesmez", err)
	} else if err := cr.Reload(veri); err != nil {
		log.Errorf("ulke veritabani bozuk (%s): %v", yol, err)
	} else {
		log.Infof("ulke veritabani yuklendi: %s", yol)
	}

	g := guncelleyiciKur(dizin)
	if g == nil || a.guncelle == 0 {
		if !cr.Yuklu() {
			log.Errorf("ulke ozelligi KAPALI: veritabani yok ve otomatik guncelleme calismiyor")
		}
		return nil
	}
	if donguBasladi.CompareAndSwap(false, true) {
		go dongu(g, cr, yol, a.guncelle)
	}
	return nil
}

// guncelleyiciKur, geoip.env'den MaxMind kimligini okur. Dosya ya da
// anahtar yoksa nil: otomatik guncelleme kapali, mevcut dosya kullanilir.
func guncelleyiciKur(dizin string) *geoflag.Guncelleyici {
	yol := filepath.Join(dizin, kimlikDosyasi)
	d, err := envdosya.Oku(yol)
	if err != nil {
		log.Warningf("maxmind kimligi okunamadi (%v); ulke veritabani OTOMATIK GUNCELLENMEYECEK", err)
		return nil
	}
	g := &geoflag.Guncelleyici{HesapID: d["MAXMIND_HESAP_ID"], Anahtar: d["MAXMIND_ANAHTAR"]}
	if g.HesapID == "" || g.Anahtar == "" {
		log.Warningf("%s: MAXMIND_HESAP_ID/MAXMIND_ANAHTAR eksik; ulke veritabani OTOMATIK GUNCELLENMEYECEK", yol)
		return nil
	}
	return g
}

// dongu, ilk turu HEMEN (yerel dosya bayat olabilir), sonra her aralikta
// bir calistirir; hatada geri cekilir (spec GeoIP S2.2 madde 5-6).
func dongu(k kaynak, cr *geoflag.CountryResolver, yol string, aralik time.Duration) {
	hata := 0
	for bekleme := time.Duration(0); ; bekleme = sonrakiAralik(hata, aralik) {
		time.Sleep(bekleme)
		if turCalistir(k, cr, yol) {
			hata = 0
		} else {
			hata++
		}
	}
}

// turCalistir, bir turu panik korumasiyla calistirir ve sonucu loglar.
// Bir arka plan isinin paniği CoreDNS surecini dusurmemeli.
func turCalistir(k kaynak, cr *geoflag.CountryResolver, yol string) (basarili bool) {
	defer func() {
		if r := recover(); r != nil {
			log.Errorf("ulke guncelleme turu panikledi: %v", r)
			basarili = false
		}
	}()
	guncellendi, err := guncelleTur(context.Background(), k, cr, yol)
	if err != nil {
		log.Warningf("ulke veritabani guncellenemedi, mevcut kullaniliyor: %v", err)
		return false
	}
	if guncellendi {
		log.Infof("ulke veritabani guncellendi: %s", yol)
	}
	return true
}

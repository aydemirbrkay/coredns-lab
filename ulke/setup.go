// Package ulke, GeoLite2 ulke veritabanini yukler ve gunluk gunceller.
// ServeDNS'i YOKTUR (webpanel gibi): tek isi surec genelindeki
// geoflag.Varsayilan() cozumleyicisini doldurmak. sorgukaydi ve kural onu
// okur (spec GeoIP S2.2).
package ulke

import (
	"context"
	"errors"
	"fmt"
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

	// guncelleAzamiAlti, "guncelle" icin izin verilen en kisa pozitif
	// deger (0 ayri bir anlam tasir: kapali). Daha kisa bir deger
	// MaxMind'a dakikada/saniyede bir HEAD istegi anlamina gelirdi
	// (bulgu 2c-10).
	guncelleAzamiAlti = time.Hour
)

// donguBasladi: "ulke" birden fazla sunucu blogunda yazilsa da guncelleme
// dongusu surec basina TEK kez baslar (cozumleyici zaten tekil).
var donguBasladi atomic.Bool

// ilkYol: ilk "ulke" blogunun cozumledigi (mutlak) dosya yolu. Tum
// bloklar AYNI surec-geneli cozumleyiciyi (geoflag.Varsayilan())
// paylastigi icin ikinci bir blok FARKLI bir dosya veremez -- biri
// Reload ederken digeri farkli bir dosyanin guncelleme dongusunu
// kurar ve ikisi birbirinin cozumlemesini EZER (bulgu 2c-12).
var ilkYol atomic.Pointer[string]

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
				if d != 0 && d < guncelleAzamiAlti {
					return ayarlar{}, c.Errf("ulke guncelle suresi en az %s olmali (ya da kapatmak icin 0): %q", guncelleAzamiAlti, args[0])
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

	// Ikinci (ucuncu, ...) "ulke" blogu FARKLI bir dosya veremez: tum
	// bloklar ayni surec-geneli cozumleyiciyi paylasir (bulgu 2c-12).
	if onceki := ilkYol.CompareAndSwap(nil, &yol); !onceki {
		if mevcut := ilkYol.Load(); mevcut != nil && *mevcut != yol {
			return plugin.Error("ulke", fmt.Errorf(
				"ikinci 'ulke' blogu farkli bir dosya veremez (%q != %q); tum bloklar AYNI cozumleyiciyi paylasir", yol, *mevcut))
		}
	}

	cr := geoflag.Varsayilan()
	if veri, err := os.ReadFile(yol); err != nil {
		// spec GeoIP §3: "mmdb yok ya da bozuk" -- kimlik olsun ya da
		// olmasin -- ERROR'dur (bulgu 2c-11); asagidaki guncelleyiciKur
		// otomatik indirmenin calisip calismayacagini AYRICA logluyor.
		log.Errorf("ulke veritabani yok (%v); indirilene kadar ulke kosullari eslesmez", err)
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
// sonBasariliUzak surec boyunca TASINIR (bkz. guncelleTur) -- kismi
// basarili (bellekte guncellendi, diske yazilamadi) bir turdan sonra
// ayni surumun TEKRAR indirilmesini onler.
func dongu(k kaynak, cr *geoflag.CountryResolver, yol string, aralik time.Duration) {
	var sonBasariliUzak time.Time
	hata := 0
	for bekleme := time.Duration(0); ; bekleme = sonrakiAralik(hata, aralik) {
		time.Sleep(bekleme)
		var basarili bool
		basarili, sonBasariliUzak = turCalistir(k, cr, yol, sonBasariliUzak)
		if basarili {
			hata = 0
		} else {
			hata++
		}
	}
}

// turCalistir, bir turu panik korumasiyla calistirir ve sonucu loglar.
// Bir arka plan isinin paniği CoreDNS surecini dusurmemeli. kismiHata
// (bellekte guncellendi ama diske/zamana yansitilamadi) BASARILI
// sayilir -- GERI CEKILME tetiklemez, TEK bir Warning'le yetinilir
// (karar: Gorev 5).
func turCalistir(k kaynak, cr *geoflag.CountryResolver, yol string, sonBasariliUzak time.Time) (basarili bool, yeniSonBasariliUzak time.Time) {
	defer func() {
		if r := recover(); r != nil {
			log.Errorf("ulke guncelleme turu panikledi: %v", r)
			basarili, yeniSonBasariliUzak = false, sonBasariliUzak
		}
	}()
	guncellendi, yeni, err := guncelleTur(context.Background(), k, cr, yol, sonBasariliUzak)
	var kh *kismiHata
	if errors.As(err, &kh) {
		log.Warningf("ulke veritabani bellekte guncellendi ama diske yansitilamadi: %v", err)
		return true, yeni
	}
	if err != nil {
		log.Warningf("ulke veritabani guncellenemedi, mevcut kullaniliyor: %v", err)
		return false, yeni
	}
	if guncellendi {
		log.Infof("ulke veritabani guncellendi: %s", yol)
	}
	return true, yeni
}

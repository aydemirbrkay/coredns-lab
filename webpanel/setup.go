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
	"context"
	"net"
	"net/http"
	"sync"
	"time"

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

const (
	okuBasligiZamanAsimi = 5 * time.Second
	okuZamanAsimi        = 30 * time.Second
	yazZamanAsimi        = 30 * time.Second
	bosZamanAsimi        = 120 * time.Second
	kapatmaZamanAsimi    = 5 * time.Second
)

// ayarlar, Corefile'daki "webpanel" blogu.
type ayarlar struct {
	adres       string
	redisAdresi string
	hostlar     []string
}

// parse, "webpanel [adres] { redis HOST:PORT; host AD... }" blogunu okur.
// "redis" verilmezse kural/sorgukaydi ile AYNI varsayilan (redis.VarsayilanAdres)
// kullanilir -- eskiden webpanel bu adresi SABIT kodluyordu, "kural {
// redis BASKA-ADRES }" ile yapilandirilmis bir dagitimda panel BASKA
// bir Redis'e yazip RAM'i (kural eklentisinin) hic gormuyordu (bulgu
// Ö8).
func parse(c *caddy.Controller) (ayarlar, error) {
	a := ayarlar{adres: varsayilanAdres, redisAdresi: redis.VarsayilanAdres}
	for c.Next() {
		args := c.RemainingArgs()
		if len(args) > 1 {
			return ayarlar{}, c.ArgErr()
		}
		if len(args) == 1 {
			a.adres = args[0]
		}
		for c.NextBlock() {
			switch c.Val() {
			case "redis":
				bargs := c.RemainingArgs()
				if len(bargs) != 1 {
					return ayarlar{}, c.ArgErr()
				}
				a.redisAdresi = bargs[0]
			case "host":
				bargs := c.RemainingArgs()
				if len(bargs) == 0 {
					return ayarlar{}, c.ArgErr()
				}
				a.hostlar = append(a.hostlar, bargs...)
			default:
				return ayarlar{}, c.Errf("bilinmeyen webpanel ayari %q", c.Val())
			}
		}
	}
	return a, nil
}

// panelSunucusu, dinleyicinin acilis/kapanis YASAM DONGUSUNU tutar --
// plugin/metrics/metrics.go'nun (CoreDNS'in kendi) ayni deseni: baslat/
// kapat AYRI METOTLAR olarak tutulur ki TESTLER caddy'nin hook
// calistiricisini (caddy.NewTestController bunu YAPMAZ -- kaydedilen
// kancalar gercek bir instance.Start()/Restart() cagrisi olmadan HIC
// CALISMAZ) beklemeden DOGRUDAN cagirabilsin.
//
// srv HER baslat() cagrisinda YENIDEN kurulur, YAPIM ANINDA SABIT
// DEGIL: Go'nun http.Server'i Shutdown()'dan SONRA yeniden Serve
// edilemez (shuttingDown isaretlenince sonraki Serve cagrisi hemen
// http.ErrServerClosed doner) -- OnRestartFailed'in AYNI panelSunucusu
// uzerinde baslat()'i TEKRAR cagirabilmesi icin (final inceleme
// bulgusu) srv alaninin HER seferinde TAZE bir *http.Server olmasi
// sarttir.
type panelSunucusu struct {
	adres   string
	handler http.Handler

	mu  sync.Mutex
	srv *http.Server
}

// baslat, dinleyiciyi SENKRON acar (port mesgulse hata doner, CoreDNS
// acilisi bunu yukari yayip durur) ve sunucuyu arka planda calistirir.
func (p *panelSunucusu) baslat() error {
	ln, err := reuseport.Listen("tcp", p.adres)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           p.handler,
		ReadHeaderTimeout: okuBasligiZamanAsimi,
		ReadTimeout:       okuZamanAsimi,
		WriteTimeout:      yazZamanAsimi,
		IdleTimeout:       bosZamanAsimi,
	}
	p.mu.Lock()
	p.srv = srv
	p.mu.Unlock()
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Errorf("panel sunucusu durdu: %v", err)
		}
	}()
	log.Infof("panel hazir: http://%s", ln.Addr())
	return nil
}

// kapat, sunucuyu nazikce durdurur ve dinleyiciyi serbest birakir --
// AYNI portun bir SONRAKI baslat() cagrisinda (yeniden yukleme)
// kullanilabilmesi icin gerekli. Eskiden bu kanca HIC YOKTU: ikinci
// bir setup cagrisi "bind: ... yalnizca bir kullanima izin veriliyor"
// hatasiyla cakisiyordu (bulgu Ö7).
func (p *panelSunucusu) kapat() error {
	p.mu.Lock()
	srv := p.srv
	p.mu.Unlock()
	if srv == nil {
		return nil
	}
	ctx, iptal := context.WithTimeout(context.Background(), kapatmaZamanAsimi)
	defer iptal()
	return srv.Shutdown(ctx)
}

func setup(c *caddy.Controller) error {
	a, err := parse(c)
	if err != nil {
		return plugin.Error("webpanel", err)
	}

	// 0.0.0.0/::/bos host TUM aglara acik demek -- panelde kimlik
	// dogrulamasi YOK, bu nedenle uyar (bulgu 3c).
	if h, _, serr := net.SplitHostPort(a.adres); serr == nil && (h == "" || h == "0.0.0.0" || h == "::") {
		log.Warningf("panel tum aglara acik; kimlik dogrulamasi yok: %s", a.adres)
	}

	altFS, err := panelDosyalari()
	if err != nil {
		return plugin.Error("webpanel", err)
	}

	istemci := redis.Yeni(a.redisAdresi)

	mux := http.NewServeMux()
	uclariBagla(mux, istemci, http.FileServer(http.FS(altFS)))

	p := &panelSunucusu{
		adres:   a.adres,
		handler: guvenlikSarmalayici(a.hostlar, mux),
	}

	// DUZELTME (final inceleme): bu dort kanca metrics eklentisinin
	// GERCEK deseni (plugin/metrics/setup.go) -- eskiden burada
	// SADECE OnStartup+OnShutdown vardi, ki bu YANLIS SIRALANIYORDU.
	// caddy.Instance.Restart() sirasi (caddy.go): ONCE OnRestart
	// (ESKI ornekte), SONRA startWithListenerFds ile YENI ornek
	// kurulur (bu YENI ornegin OnStartup'ini CAGIRIR), ANCAK BUNDAN
	// SONRA eski ornegin OnShutdown'u calisir. OnStartup+OnShutdown
	// kullanilsaydi YENI ornegin baslat()'i, ESKI dinleyici DAHA
	// KAPANMADAN AYNI porta bind etmeye calisirdi -- Windows'ta
	// reuseport.Listen SO_REUSEPORT ayarlamadigi icin bu HER
	// yeniden yuklemede basarisiz olurdu (bulgu Ö7'nin kendisi
	// DUZELTILMEMIS kalirdi).
	c.OnStartup(p.baslat)
	// OnRestart: ESKI ornekte, YENI ornek kurulmadan ONCE calisir --
	// port, yeni ornegin baslat()'i calismadan ONCE serbest kalir.
	c.OnRestart(p.kapat)
	// OnRestartFailed: YENI ornek baslatilamazsa ESKI ornek portu
	// GERI alir (srv HER baslat() cagrisinda taze kuruldugu icin
	// Shutdown'dan sonra tekrar calismasi guvenli).
	c.OnRestartFailed(p.baslat)
	// OnFinalShutdown: GERCEK kapanista (yeniden yukleme DEGIL)
	// dinleyiciyi serbest birakir.
	c.OnFinalShutdown(p.kapat)

	return nil
}

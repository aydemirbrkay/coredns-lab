// Package controlpanel, kayitlari tarayicidan izlemek icin salt okunur bir
// web paneli sunar.
//
// Eklenti DNS zincirine KATILMAZ -- asagida AddPlugin cagrisi yoktur. Tek
// yaptigi, setup asamasinda bir HTTP sunucusu baslatmak. Veriye CoreDNS ile
// ayni surecte, state.Store() ve state.Bus() uzerinden erisir; bu yuzden
// ayri bir servis, veritabani yoklamasi veya senkronizasyon gerekmez.
// CoreDNS'in kendi prometheus eklentisi de boyle calisir.
package controlpanel

import (
	"context"
	"embed"
	"io/fs"
	"net"
	"net/http"
	"time"

	"github.com/coredns/caddy"
	"github.com/coredns/coredns/plugin"
	clog "github.com/coredns/coredns/plugin/pkg/log"

	"github.com/aydemirbrkay/coredns-lab/auth"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
)

var log = clog.NewWithPlugin("controlpanel")

// Arayuz dosyalari binary'ye gomuluyor. Diskten okunsaydi (http.Dir("web"))
// yol goreli olurdu ve .exe baska bir klasorden calistirildiginda panel bos
// acilirdi. go:embed yalnizca kendi paket dizinini gorebildigi icin web/
// klasoru bu paketin altinda duruyor.
//
//go:embed web
var webFS embed.FS

func init() { plugin.Register("controlpanel", setup) }

// sunucuAdresleri, bu makinenin kendi IP adresleri.
//
// Panel bunlari cihaz listesinden ve sayimlardan dislar: 127.0.0.1 uzerinden
// gelen sorgular sunucunun kendi test araclarindan gelir, bir son kullanici
// cihazi degildir. Agda gercekten DNS trafigi ureten baska bir sunucu varsa
// farkli bir adresten gelir ve listede gorunur -- yalnizca "kendimiz"
// disarida kaliyor. "?self=1" ile bu suzgec kapatilabilir.
var sunucuAdresleri = yerelAdresler()

func yerelAdresler() []string {
	out := []string{"127.0.0.1", "::1"}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return out
	}
	for _, a := range addrs {
		if ipnet, ok := a.(*net.IPNet); ok {
			out = append(out, ipnet.IP.String())
		}
	}
	return out
}

// config, Corefile'dan okunan ayarlar.
type config struct {
	addr    string
	dsn     string
	authDSN string
}

func defaultConfig() config {
	return config{
		// Varsayilan olarak yalnizca bu makineden erisilebilir. Panelde
		// kimlik dogrulamasi var ama parolalar duz HTTP uzerinden gider;
		// aga acmadan once TLS gerekir.
		addr: "127.0.0.1:8080",
		dsn:  "querylog.db",
		// Kimlik bilgileri olcum veritabanindan AYRI dosyada: querylog.db
		// analiz icin disari tasinabilir, paylasilabilir, silinebilir --
		// hesaplar onunla birlikte gitmemeli.
		authDSN: "auth.db",
	}
}

// setup, Corefile'da "controlpanel" satiri gorulunce cagrilir.
func setup(c *caddy.Controller) error {
	cfg, err := parse(c)
	if err != nil {
		return plugin.Error("controlpanel", err)
	}

	// querylog da ayni cagriyi yapiyor; sync.Once sayesinde hangisi once
	// yuklenirse veritabanini o acar, digeri ayni nesneyi alir.
	if err := state.Init(cfg.dsn); err != nil {
		return plugin.Error("controlpanel", err)
	}
	// Bu bloktaki dsn ayari pratikte olu: main.go querylog'u once yukluyor,
	// yani veritabanini her zaman o aciyor. Sessizce yok saymak yerine
	// uyariyoruz.
	if acilan := state.KurulanDSN(); acilan != cfg.dsn {
		log.Warningf("controlpanel dsn %q olarak ayarli ama veritabani %q "+
			"ile acik; querylog once yuklendigi icin onun ayari gecerli",
			cfg.dsn, acilan)
	}

	authStore, err := auth.Open(cfg.authDSN)
	if err != nil {
		return plugin.Error("controlpanel", err)
	}
	if err := authStore.SuresiDolanlariTemizle(); err != nil {
		log.Errorf("suresi dolmus oturumlar temizlenemedi: %v", err)
	}
	kimlik := auth.NewHandlers(authStore)

	// Cihaz adi degisikligi de denetim kaydina dussun. Fonksiyon olarak
	// baglaniyoruz ki controlpanel paketi auth deposunu tasimak zorunda
	// kalmasin; tek ihtiyaci olan sey bu cagri.
	DenetimYaziciAyarla(authStore.Denetle)

	srv := &http.Server{
		Handler: buildMux(kimlik),
		// WriteTimeout BILEREK ayarlanmiyor: SSE baglantisi saatlerce acik
		// kalir, zaman asimi koyarsak canli akis surekli kopar.
		ReadHeaderTimeout: 5 * time.Second,
	}

	c.OnStartup(func() error {
		ln, err := net.Listen("tcp", cfg.addr)
		if err != nil {
			// Panel acilamazsa DNS calismaya devam etmeli. Hata dondurursek
			// CoreDNS hic baslamaz ve ag DNS'siz kalir.
			log.Errorf("panel baslatilamadi (%s): %v", cfg.addr, err)
			return nil
		}
		go func() {
			if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
				log.Errorf("panel durdu: %v", err)
			}
		}()
		log.Infof("panel acik: http://%s", cfg.addr)
		return nil
	})

	c.OnShutdown(func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		err := srv.Shutdown(ctx)
		authStore.Close()
		return err
	})

	// DNS zincirine eklenmiyoruz: AddPlugin cagrisi YOK.
	return nil
}

// parse, su bicimleri kabul eder:
//
//	controlpanel
//	controlpanel 127.0.0.1:8080
//	controlpanel {
//	    addr 127.0.0.1:8080
//	    dsn  querylog.db
//	}
func parse(c *caddy.Controller) (config, error) {
	cfg := defaultConfig()
	seen := false

	for c.Next() {
		if seen {
			return cfg, plugin.ErrOnce
		}
		seen = true

		// RemainingArgs kullaniyoruz, ciplak NextArg degil: NextArg ayni
		// satirdaki "{" karakterini de arguman sanip blogu yutuyor.
		args := c.RemainingArgs()
		switch len(args) {
		case 0:
		case 1:
			cfg.addr = args[0]
		default:
			return cfg, c.ArgErr()
		}

		for c.NextBlock() {
			switch c.Val() {
			case "addr":
				if !c.NextArg() {
					return cfg, c.ArgErr()
				}
				cfg.addr = c.Val()
			case "dsn":
				if !c.NextArg() {
					return cfg, c.ArgErr()
				}
				cfg.dsn = c.Val()
			case "auth_dsn":
				if !c.NextArg() {
					return cfg, c.ArgErr()
				}
				cfg.authDSN = c.Val()
			default:
				return cfg, c.Errf("bilinmeyen ayar %q", c.Val())
			}
		}
	}

	if _, _, err := net.SplitHostPort(cfg.addr); err != nil {
		return cfg, c.Errf("adres cozumlenemedi %q: %v", cfg.addr, err)
	}
	return cfg, nil
}

// buildMux, uclari ve gomulu arayuz dosyalarini baglar.
//
// Tum yonlendirme tablosu auth.Koru ile sarmalanir: oturum dogrulamasi ve
// CSRF kontrolu tek yerde yapilir, her uc icin ayri ayri yazilmaz.
func buildMux(kimlik *auth.Handlers) http.Handler {
	mux := http.NewServeMux()

	// Go 1.22+ metot onekli desenleri destekliyor, ayri bir router gerekmiyor.
	mux.HandleFunc("GET /api/stats", handleStats)
	mux.HandleFunc("GET /api/queries", handleQueries)
	mux.HandleFunc("GET /api/devices", handleDevices)
	mux.HandleFunc("GET /api/reference", handleReference)
	mux.HandleFunc("GET /api/stream", handleStream)

	// Cihaza ad atama panelin tek veri yazma ucu; yonetici yetkisi ister.
	// Izleyici rolu paneli gorur ama hicbir seyi degistiremez.
	mux.Handle("PUT /api/devices/{ip}",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleSetDeviceName)))

	// Kimlik dogrulama ve kullanici yonetimi uclari.
	kimlik.Baglan(mux)

	if sub, err := fs.Sub(webFS, "web"); err != nil {
		log.Errorf("gomulu arayuz dosyalari okunamadi: %v", err)
	} else {
		mux.Handle("GET /", http.FileServer(http.FS(sub)))
	}

	return kimlik.Koru(mux)
}

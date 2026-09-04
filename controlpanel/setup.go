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
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coredns/caddy"
	"github.com/coredns/coredns/plugin"
	clog "github.com/coredns/coredns/plugin/pkg/log"

	"github.com/aydemirbrkay/coredns-lab/auth"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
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

// Panel dinleyicisi SUREC BOYUNCA tek tutuluyor; reload'da yeniden
// acilmiyor.
//
// Sebep: caddy yeni instance'in OnStartup'larini eski instance'i
// durdurmadan ONCE calistirir. Yeni net.Listen eski dinleyici hala
// ayaktayken kosuyor, "address already in use" aliyor ve hata yutuldugu
// icin panel reload sonrasi TAMAMEN KAPALI kaliyordu -- geriye yalnizca
// bir log satiri kaliyordu ve ancak tam yeniden baslatma kurtariyordu.
var (
	panelMu        sync.Mutex
	panelDinleyici net.Listener
	panelSunucu    *http.Server
	panelAdres     string
	panelHandler   atomic.Pointer[http.Handler]
)

// degisenHandler, istegi o anki yonlendirme tablosuna gonderir. Reload'da
// tablo atomik olarak degisir, sunucu ve dinleyici yerinde kalir.
type degisenHandler struct{}

func (degisenHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h := panelHandler.Load(); h != nil {
		(*h).ServeHTTP(w, r)
		return
	}
	http.Error(w, "panel hazir degil", http.StatusServiceUnavailable)
}

// panelBaslat, dinleyiciyi yalnizca gerekliyse acar.
func panelBaslat(adres string) error {
	panelMu.Lock()
	defer panelMu.Unlock()

	if panelDinleyici != nil {
		if panelAdres == adres {
			return nil // reload: mevcut dinleyici korunuyor
		}
		// Adres degismis: eskisini kapatip yenisini acalim.
		_ = panelSunucu.Close()
		panelDinleyici, panelSunucu = nil, nil
	}

	ln, err := net.Listen("tcp", adres)
	if err != nil {
		// Panel acilamazsa DNS calismaya devam etmeli. Hata dondurursek
		// CoreDNS hic baslamaz ve ag DNS'siz kalir.
		log.Errorf("panel baslatilamadi (%s): %v", adres, err)
		return nil
	}

	srv := &http.Server{
		Handler: degisenHandler{},
		// WriteTimeout BILEREK ayarlanmiyor: SSE baglantisi saatlerce acik
		// kalir, zaman asimi koyarsak canli akis surekli kopar. Bunun
		// yerine son tarih baglanti basina veriliyor (bkz. handleStream).
		ReadHeaderTimeout: 5 * time.Second,
	}
	panelDinleyici, panelSunucu, panelAdres = ln, srv, adres

	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Errorf("panel durdu: %v", err)
		}
	}()
	log.Infof("panel acik: http://%s", adres)
	return nil
}

func panelDurdur(ctx context.Context) error {
	panelMu.Lock()
	defer panelMu.Unlock()
	if panelSunucu == nil {
		return nil
	}
	err := panelSunucu.Shutdown(ctx)
	panelDinleyici, panelSunucu, panelAdres = nil, nil, ""
	return err
}

// kesifZamanlayiciBaslat, Gecis A'yi saatlik, Gecis B'yi (ve eski oneri
// temizligini) her gece 03:00'te calistiran iki ayri goroutine baslatir.
// DNS yoluna hic dokunmuyor -- bu tamamen controlpanel surecinin arka
// plan isi (bkz. spec 4.2/4.3 "Tetikleme").
//
// Cagiran, store'un nil OLMADIGINDAN emin olmali (bkz. setup() icindeki
// state.Store() nil kontrolu): burada ayrica kontrol edilmiyor, cunku
// zamanlayici zaten yalnizca store hazirken baslatiliyor.
func kesifZamanlayiciBaslat(store *storage.Store) (durdur func()) {
	durdurCh := make(chan struct{})

	go func() {
		tikTak := time.NewTicker(time.Hour)
		defer tikTak.Stop()
		for {
			select {
			case <-tikTak.C:
				if _, havuzTasti, err := store.KesifTaraIsimEslesmesi(); err != nil {
					log.Warningf("kesif gecis A basarisiz: %v", err)
				} else if havuzTasti {
					log.Warningf("kesif gecis A aday havuzu tasti -- bazi adaylar bu taramada atlanmis olabilir")
				}
			case <-durdurCh:
				return
			}
		}
	}()

	go func() {
		for {
			simdi := time.Now()
			hedef := time.Date(simdi.Year(), simdi.Month(), simdi.Day(), 3, 0, 0, 0, simdi.Location())
			if !hedef.After(simdi) {
				hedef = hedef.Add(24 * time.Hour)
			}
			select {
			case <-time.After(time.Until(hedef)):
				if _, havuzTasti, err := store.KesifTaraZamanselKorelasyon(); err != nil {
					log.Warningf("kesif gecis B basarisiz: %v", err)
				} else if havuzTasti {
					log.Warningf("kesif gecis B aday havuzu tasti -- bazi adaylar bu taramada atlanmis olabilir")
				}
				if _, err := store.KesifEskiOnerileriTemizle(30); err != nil {
					log.Warningf("kesif eski oneri temizligi basarisiz: %v", err)
				}
			case <-durdurCh:
				return
			}
		}
	}()

	return func() { close(durdurCh) }
}

// katalogZamanlayiciBaslat, AdGuard servis katalogunu (+ v2fly
// zenginlestirmesini) her gece 04:00'te otomatik yeniler -- kesif
// zamanlayicisiyla (03:00) AYNI "her gece sabit saat" deseni, YARIM
// SAAT KAYDIRILMIS: ikisi ayni anda tetiklenip GitHub'a/OpenObserve'e
// gereksiz yuk bindirmesin.
//
// Onceden bu tamamen ELLE (panel dugmesi) tetikleniyordu -- AdGuard
// listesi guncellendiginde biz FARKINDA OLMUYORDUK, kullanici tekrar
// tekrar "indir"e basmak zorundaydi. Bu, o boslugu kapatiyor.
//
// BEST-EFFORT: basarisiz olursa (ag sorunu) yalnizca loglanir, bir
// sonraki gece tekrar denenir -- panel kullanicisina hicbir hata
// gostermez (arka plan islemi, kimse izlemiyor olabilir).
func katalogZamanlayiciBaslat(store *storage.Store) (durdur func()) {
	durdurCh := make(chan struct{})

	go func() {
		for {
			simdi := time.Now()
			hedef := time.Date(simdi.Year(), simdi.Month(), simdi.Day(), 4, 0, 0, 0, simdi.Location())
			if !hedef.After(simdi) {
				hedef = hedef.Add(24 * time.Hour)
			}
			select {
			case <-time.After(time.Until(hedef)):
				ctx, iptal := context.WithTimeout(context.Background(), 5*time.Minute)
				servis, alanAdi, v2fly, hagezi, err := katalogYenile(ctx, store, false)
				iptal()
				if err != nil {
					log.Warningf("otomatik katalog yenilemesi basarisiz: %v", err)
				} else {
					log.Infof("otomatik katalog yenilemesi: %d servis, %d alan adi (adguard) + %d alan adi (v2fly) + %d alan adi (hagezi)",
						servis, alanAdi, v2fly, hagezi)
					state.KurallariYenile()
				}
			case <-durdurCh:
				return
			}
		}
	}()

	return func() { close(durdurCh) }
}

// loopbackAdres, dinleme adresinin yalnizca bu makineden erisilebilir
// olup olmadigini soyler.
func loopbackAdres(adres string) bool {
	host, _, err := net.SplitHostPort(adres)
	if err != nil {
		return false
	}
	if host == "" {
		return false // ":8080" = tum arayuzler
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil {
		return strings.EqualFold(host, "localhost")
	}
	return ip.IsLoopback()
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

	// Gorev 9c inceleme duzeltmesi (Bulgu 1): OpenObserve kopyasi eskiden
	// BURADAN, yalnizca controlpanel'in kendi denetle() sarmalayicisindan
	// gecen 3 olay (cihaz_adi, gecmis_gizle, gecmis_goster) icin baglaniyordu.
	// auth/api.go'nun DOGRUDAN h.store.Denetle cagirdigi 13 olay (giris,
	// cikis, parola_degistir, kullanici yonetimi, kurulum) o sarmalayicidan
	// HIC gecmiyordu -- panelin en guvenlik-kritik olaylari OpenObserve'e
	// hic ulasmiyordu.
	//
	// Duzeltme: kanca artik auth.Store.Denetle'nin KENDISINE baglaniyor
	// (EkDenetimYazici) -- boylece TUM yollar (bu paketin sarmalayicisi
	// dahil, cunku o da authStore.Denetle'yi cagiriyor) OpenObserve'e ulasir.
	//
	// Bulgu 2: gonderim ASENKRON -- denetimSink kucuk tamponlu bir kanal +
	// tek isci goroutine ile Ingest ag cagrisini istek yolundan ayirir.
	// Aksi halde (kanca dogrudan store.DenetimYaz cagirsaydi) her giris/
	// parola_degistir/vb. istegi OpenObserve yavaslarsa/asilirsa
	// ingestZamanAsimi'na (15sn, bkz. storage/openobserve.go) kadar
	// bloklanirdi -- Bulgu 1 duzeltmesiyle bu artik TUM denetim olaylarini
	// etkilerdi, yalnizca 3'unu degil.
	//
	// store nil OLABILIR (state.Init hic cagrilmadan state.Store()
	// cagrilirsa): bu durumda kanca hic baglanmiyor, SQLite/dosya kopyasi
	// (asagidaki DenetimYaziciAyarla) ETKILENMEZ.
	var dSink *denetimSink
	if store := state.Store(); store != nil {
		dSink = yeniDenetimSink(store, denetimKanalTamponu)
		authStore.EkDenetimYazici(dSink.Push)
	}

	// controlpanel'in KENDI denetim uclarindan (cihaz_adi, gecmis_gizle,
	// gecmis_goster) gelen olaylar da authStore.Denetle'yi cagirir --
	// imzalari zaten birebir ayni (DenetimYazici), ayrica bir sarmalayici
	// GEREKMIYOR. authStore.Denetle'nin OpenObserve kancasi zaten yukarida
	// baglandigi icin burada AYRICA store.DenetimYaz cagirmiyoruz -- aksi
	// halde ayni olay OpenObserve'e IKI KEZ giderdi (cift yazma).
	DenetimYaziciAyarla(authStore.Denetle)

	// Uzun omurlu baglantilarin oturumu yeniden dogrulayabilmesi icin.
	OturumDogrulayiciAyarla(kimlik.OturumKullanicisi)

	// Cerezin Secure bayragi TEK yerden geliyor. Panel bugun duz HTTP
	// konustugu icin false; TLS eklendiginde burasi true olacak ve
	// yorumda unutulacak bir sey kalmayacak.
	auth.GuvenliCerezAyarla(false)

	// Panel loopback disina baglaniyorsa YUKSEK SESLE uyar.
	//
	// Risk yorumlarda uc yerde dogru yaziliydi ama kodda karsiligi yoktu:
	// parse "0.0.0.0:8080" degerini sessizce kabul ediyor, acilista yalnizca
	// "panel acik" yaziyordu. Tek satirlik bir Corefile duzenlemesi tum
	// kimlik dogrulama katmanini anlamsiz kiliyordu -- parola ve oturum
	// cerezi duz metin gider.
	if !loopbackAdres(cfg.addr) {
		log.Warningf("DIKKAT: panel %s adresinde, yani ag uzerinden erisilebilir", cfg.addr)
		log.Warningf("DIKKAT: tasima duz HTTP -- parolalar ve oturum cerezi ACIK METIN gider")
		log.Warningf("DIKKAT: aga acmadan once TLS gerekir; %s sonrasi Secure bayragi da acilmali",
			"auth.GuvenliCerezAyarla")
	}

	// denetimSink isci goroutine'i: reload ile eslenik yasam donguyu
	// authStore ile ayni (asagida OnShutdown'da authStore.Close ile birlikte
	// kapatiliyor). Start/Close nil aliciyla guvenli (store nil oldugunda
	// dSink de nil kalir, bkz. yukarida).
	c.OnStartup(func() error {
		dSink.Start()
		return nil
	})

	c.OnStartup(func() error {
		// Yonlendirme tablosu her zaman guncelleniyor: reload'da dinleyici
		// ayni kalsa da handler yenisiyle degisir.
		var h http.Handler = buildMux(kimlik)
		panelHandler.Store(&h)
		return panelBaslat(cfg.addr)
	})

	// Kesif zamanlayicisi: Gecis A (isim eslesmesi) saatlik, Gecis B
	// (zamansal korelasyon) ve eski oneri temizligi her gece 03:00'te
	// calisir. store nil olabilir (state.Init hic basarili olmadiysa); bu
	// durumda zamanlayici hic baslatilmiyor.
	//
	// RELOAD davranisi asagidaki OnShutdown ile birlikte querylog'daki
	// geoip/temizlik/tahliye donguleriyle AYNI desen (bkz.
	// querylog/setup.go): her setup() cagrisi kendi kesifDurdur'unu
	// yaratir, asagidaki OnShutdown SADECE bu instance'inkini durdurur --
	// yeni instance'in OnStartup'i (caddy'nin kendi sirasiyla) zaten
	// eskisi durmadan ONCE calisir (bkz. yukaridaki "Panel dinleyicisi"
	// notu), yani goroutine'ler kesintisiz devreder.
	var kesifDurdur func()
	c.OnStartup(func() error {
		if store := state.Store(); store != nil {
			kesifDurdur = kesifZamanlayiciBaslat(store)
		}
		return nil
	})

	// Katalog zamanlayicisi: AYNI RELOAD deseni, kesifDurdur ile birebir
	// paralel (bkz. o yorum).
	var katalogDurdur func()
	c.OnStartup(func() error {
		if store := state.Store(); store != nil {
			katalogDurdur = katalogZamanlayiciBaslat(store)
		}
		return nil
	})

	// RELOAD'da dinleyici kapatilmiyor, yalnizca eski auth baglantisi
	// kapaniyor. OnStartup zaten yeni handler'i takti.
	c.OnShutdown(func() error {
		if kesifDurdur != nil {
			kesifDurdur()
		}
		if katalogDurdur != nil {
			katalogDurdur()
		}
		dSink.Close()
		authStore.Close()
		return nil
	})

	// Surec gercekten cikarken sunucuyu kapat.
	c.OnFinalShutdown(func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return panelDurdur(ctx)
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
	mux.HandleFunc("GET /api/health", handleHealth)

	// Cihaza ad atama panelin tek veri yazma ucu; yonetici yetkisi ister.
	// Izleyici rolu paneli gorur ama hicbir seyi degistiremez.
	mux.Handle("PUT /api/devices/{ip}",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleSetDeviceName)))

	// Gecmis silme: "beni sil" talebinin karsiligi. Yonetici yetkisi ister
	// ve denetim kaydina duser.
	mux.Handle("DELETE /api/devices/{ip}/queries",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleDeleteDeviceQueries)))

	// Gizli cihaz listesi ve gizlemeyi geri alma: Gorev 8, gizlemenin GERI
	// ALINABILIR olmasi icin. Ikisi de yonetici yetkisi ister -- gizli IP
	// listesi basli basina gizlilik acisindan hassas, izleyici rolunun
	// gormesi gizlemenin amacini kismen bosa cikarir.
	//
	// Rota notu: "GET /api/devices" zaten kayitli. Go 1.22 ServeMux daha
	// OZGUL literal deseni tercih eder, yani "GET /api/devices/hidden"
	// guvenli -- ileride "GET /api/devices/{ip}" eklense bile "hidden"
	// yine kazanir (literal segment, joker segmentten once secilir).
	// Politika kurallari: yazma uclari YONETICI gerektirir. Kural yazmak
	// agdaki herkesi etkileyen bir eylem, izleyici rolunun isi degil.
	// Listeleme de yonetici: kimin neyi engelledigi bilgisi de hassas.
	mux.Handle("GET /api/kurallar",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKurallar)))
	mux.Handle("POST /api/kurallar",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKuralEkle)))
	mux.Handle("PUT /api/kurallar/{id}",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKuralGuncelle)))
	mux.Handle("DELETE /api/kurallar/{id}",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKuralSil)))
	// "onizleme" LITERAL segment: Go 1.22 ServeMux daha ozgul deseni
	// tercih eder, "GET /api/kurallar" ile CAKISMAZ (yukaridaki
	// "hidden" notuyla ayni desen).
	mux.Handle("GET /api/kurallar/onizleme",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKuralOnizleme)))

	// Kategori/servis siniflandirmasi: yonetici. Siniflandirmayi
	// degistirmek, kategori kurallarinin kimi kapsadigini degistirir --
	// yani dolayli olarak engellemeyi degistirir.
	mux.Handle("GET /api/kategoriler",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKategoriler)))
	mux.Handle("POST /api/kategoriler",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKategoriYaz)))
	mux.Handle("DELETE /api/kategoriler/{domain}",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKategoriSil)))
	// "kategori-toplu" LITERAL segment: {domain} ile aynı Go 1.22 ServeMux
	// özgüllük ilkesi (bkz. "onizleme" yorumu, kural.go) -- kategori adı ile
	// domain adı aynı desende çakışabileceği için ayrı bir yol öneki gerekti.
	mux.Handle("DELETE /api/kategori-toplu/{kategori}",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKategoriTopluSil)))
	mux.Handle("POST /api/katalog/indir",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKatalogIndir)))
	mux.Handle("POST /api/katalog/metarules-indir",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleMetaRulesIndir)))
	mux.Handle("GET /api/kategori-oneri",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKategoriOneri)))
	mux.Handle("GET /api/zaman-planlari",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleZamanPlanlari)))
	mux.Handle("POST /api/zaman-planlari",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleZamanPlaniOlustur)))
	mux.Handle("PUT /api/zaman-planlari/{id}",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleZamanPlaniGuncelle)))
	mux.Handle("DELETE /api/zaman-planlari/{id}",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleZamanPlaniSil)))

	// Dilim 4: cihaz grubu, kategori presetleri, filtre atama.
	mux.Handle("PUT /api/cihaz-gruplari/{ip}",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleCihazGrupYaz)))

	mux.Handle("GET /api/kategori-presetleri",
		kimlik.YoneticiGerekir(http.HandlerFunc(handlePresetler)))
	mux.Handle("POST /api/kategori-presetleri",
		kimlik.YoneticiGerekir(http.HandlerFunc(handlePresetOlustur)))
	mux.Handle("PUT /api/kategori-presetleri/{id}",
		kimlik.YoneticiGerekir(http.HandlerFunc(handlePresetGuncelle)))
	mux.Handle("DELETE /api/kategori-presetleri/{id}",
		kimlik.YoneticiGerekir(http.HandlerFunc(handlePresetSil)))

	mux.Handle("GET /api/filtre-atama",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleFiltreAtama)))
	mux.Handle("PUT /api/filtre-atama",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleFiltreAtamaYaz)))

	// Kesif onerileri: DNS gecmisinden bilinen servislerin eksik alan
	// adlarini bulup admin onayina sunar. Yoneticiye ozel -- otomatik
	// bulunan adaylari onaylamak/reddetmek dogrudan siniflandirmayi
	// (dolayisiyla engellemeyi) etkiler.
	mux.Handle("GET /api/kesif/oneriler",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKesifOnerileri)))
	mux.Handle("POST /api/kesif/tara",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKesifTara)))
	mux.Handle("POST /api/kesif/{id}/onayla",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKesifOnayla)))
	mux.Handle("POST /api/kesif/toplu-onayla",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKesifTopluOnayla)))
	mux.Handle("POST /api/kesif/{id}/reddet",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleKesifReddet)))

	mux.Handle("GET /api/devices/hidden",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleHiddenDevices)))
	mux.Handle("DELETE /api/devices/{ip}/hidden",
		kimlik.YoneticiGerekir(http.HandlerFunc(handleUnhideDevice)))

	// Kimlik dogrulama ve kullanici yonetimi uclari.
	kimlik.Baglan(mux)

	if sub, err := fs.Sub(webFS, "web"); err != nil {
		log.Errorf("gomulu arayuz dosyalari okunamadi: %v", err)
	} else {
		mux.Handle("GET /", http.FileServer(http.FS(sub)))
	}

	return guvenlikBasliklari(kimlik.Koru(mux))
}

// guvenlikBasliklari, her yanita savunma basliklarini ekler.
//
// Panel tamamen innerHTML sablonlariyla ciziliyor ve besledigi veri
// SALDIRGAN KONTROLUNDE: agdaki herhangi bir cihaz istedigi alan adini
// sorgulayarak panele metin enjekte edebilir. Bugun esc() bu vektoru
// kapatiyor, ama CSP o tek hata payinin sigortasi -- kacirilan tek bir
// alan, HttpOnly cerez calinamasa bile tam devralmaya yeter, cunku ayni
// kokendeki JS CSRF basligini KENDISI ekleyip yeni yonetici acabilir.
//
// Panel hicbir harici kaynak kullanmiyor (gomulu CSS/JS), bu yuzden CSP
// hicbir seyi bozmuyor.
func guvenlikBasliklari(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self'; "+
				"img-src 'self' data:; connect-src 'self'; "+
				"frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")

		// Tum DNS gecmisi duz HTTP uzerinden gidiyor; ara belleklerde
		// kalmasin.
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}

		next.ServeHTTP(w, r)
	})
}

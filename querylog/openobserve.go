package querylog

import (
	"path/filepath"

	"github.com/coredns/caddy"

	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// o2Config, "openobserve" alt blogundan okunan ayarlar (bkz. tasarim
// belgesi bolum 10).
//
// denetimStream BURADA AYRISTIRILIYOR AMA HICBIR YERE BAGLANMIYOR: denetim
// kayitlarinin OpenObserve'e gonderilmesi ayri bir gorev (9c). Alani
// simdiden ayristirmamizin sebebi Corefile yazarinin sozdizimini ONCEDEN
// sabitleyebilmemiz -- alan OLU DEGIL, henuz TUKETILMEMIS; 9c bu deger
// uzerinden denetim akisini OpenObserve'e baglayacak.
type o2Config struct {
	adres         string
	org           string
	stream        string
	denetimStream string // 9c'de tuketilecek (denetim kayitlarini OpenObserve'e gonderme)
	kuyruk        string
}

// defaultO2Config, "openobserve" alt blogu HIC yazilmasa da sistemin
// calismasi icin makul varsayilanlar.
func defaultO2Config() o2Config {
	return o2Config{
		adres:         "http://127.0.0.1:5080",
		org:           "default",
		stream:        "dns_queries",
		denetimStream: "audit",
		kuyruk:        "spool",
	}
}

// parseOpenObserve, "openobserve { ... }" alt blogunu ayristirir.
//
// caddy.Controller.NextBlock IC ICE BLOKLARI DESTEKLEMIYOR (kutuphanenin
// kendi yorumu, caddyfile/dispenser.go:NextBlock): tek bir nesting sayaci
// tutuyor, bu yuzden bir alt blogun kendi "}" satirini DIS blogun kapanisi
// SANIR ve tum disaridaki "querylog { ... }" blogunu erken kapatir. Bu
// yuzden burada NextBlock KULLANILMIYOR; token'lar elle Next()/NextArg()
// ile gezilip kendi kapanis "}"i araniyor -- disardaki dongunun nesting
// sayacina hic dokunulmuyor.
func parseOpenObserve(c *caddy.Controller, cfg *o2Config) error {
	if !c.NextArg() || c.Val() != "{" {
		return c.ArgErr()
	}
	for {
		if !c.Next() {
			return c.ArgErr() // "}" gelmeden girdi bitti
		}
		if c.Val() == "}" {
			return nil
		}
		switch c.Val() {
		case "adres":
			if !c.NextArg() {
				return c.ArgErr()
			}
			cfg.adres = c.Val()
		case "org":
			if !c.NextArg() {
				return c.ArgErr()
			}
			cfg.org = c.Val()
		case "stream":
			if !c.NextArg() {
				return c.ArgErr()
			}
			cfg.stream = c.Val()
		case "denetim_stream":
			if !c.NextArg() {
				return c.ArgErr()
			}
			cfg.denetimStream = c.Val()
		case "kuyruk":
			if !c.NextArg() {
				return c.ArgErr()
			}
			cfg.kuyruk = c.Val()
		default:
			return c.Errf("bilinmeyen openobserve ayari %q", c.Val())
		}
	}
}

// kuyrukUstSinirBayt, OpenObserve'e ulasilamadigi surece diskte biriken
// kuyruk dosyalarinin ust siniri (tasarim belgesi bolum 7). Asilirsa en
// eski dosyalar silinir (bkz. storage/kuyruk.go:buda) -- disk dolmasi
// yuzunden DNS'in etkilenmesi kabul edilemez.
const kuyrukUstSinirBayt = 200 * 1024 * 1024 // 200 MB

// openobserveKur, gercek bir ObserveIstemci ve Kuyruk olusturup Store'a
// bagliyor. Bundan sonra Store.WriteBatch/Query/Stats/Devices/
// EskiKayitlariSil GERCEKTEN OpenObserve'e konusur -- oncesinde
// OpenObserveBagla uretimde hic cagrilmiyordu ve panel hicbir veri
// gostermiyordu.
//
// corefileDir, "kuyruk" ayari GORELI ise cozulecegi VE openobserve.env
// icin aranacagi dizin -- Corefile ile AYNI dizin olmali (bkz. kimlikOku).
//
// HATA YONETIMI: kuyruk dizini acilamazsa BAGLANMADAN geri doner (DNS
// calismaya devam eder, kayit gonderme calismaz -- ama en azindan hicbir
// yere yazamadigimizi biliyoruz). Kimlik bilgisi bulunamazsa ise
// BAGLAMAYA YINE DE DEVAM EDILIR (bos kullanici/parola ile): Ingest 401
// doner ama WriteBatch bunu ErrKuyruklandi olarak kuyruga yazar (bkz.
// storage/store.go); boylece "kimlik yok" senaryosunda kayit
// ErrObserveYok ile GERCEKTEN kaybolmaz, yalnizca yapilandirma
// duzeltilene kadar ERTELENIR.
//
// IDEMPOTENT: state.OpenObserveBaglaTekSefer sayesinde reload'da tekrar
// cagrilsa da yalnizca ILK cagri gercekten baglar; cagiran (setup.go)
// bu yuzden ayrica state.OpenObserveHazir() ile ONCEDEN kontrol edip
// Kuyruk/ObserveIstemci'yi bosuna kurmaktan kacinir.
//
// PANIK GUVENLIGI: cagiran (setup.go, OnStartup) bu fonksiyonu
// guvenliCalistir ile sarar. openobserveKur bugun bariz bir panik yolu
// icermese de dogrudan ana goroutine'de senkron cagrildigi icin olasi bir
// panik DNS baslangicini cokertirdi -- projenin geri kalani (sink.go,
// temizlikDongusu, tahliyeDongusu) ayni riski hep guvenliCalistir ile
// kapatiyor, burasi istisna olmamali.
func openobserveKur(cfg o2Config, corefileDir string) {
	kuyrukDizin := cfg.kuyruk
	if !filepath.IsAbs(kuyrukDizin) {
		kuyrukDizin = filepath.Join(corefileDir, kuyrukDizin)
	}

	kuyruk, err := storage.YeniKuyruk(kuyrukDizin, kuyrukUstSinirBayt)
	if err != nil {
		log.Errorf("openobserve kuyrugu acilamadi (%s): %v", kuyrukDizin, err)
		log.Errorf("DNS calismaya devam ediyor, kayitlar OpenObserve'e GONDERILEMEYECEK")
		return
	}

	kullanici, parola, kerr := kimlikOku(corefileDir)
	if kerr != nil {
		log.Errorf("openobserve kimlik bilgisi okunamadi: %v", kerr)
		log.Errorf("DNS calismaya devam ediyor, kayitlar kuyruga yazilip yapilandirma duzeltilince gonderilecek")
	}

	istemci := storage.YeniObserveIstemci(cfg.adres, cfg.org, kullanici, parola)
	if state.OpenObserveBaglaTekSefer(istemci, kuyruk, cfg.stream) {
		log.Infof("openobserve baglantisi kuruldu: adres=%s org=%s stream=%s kuyruk=%s",
			cfg.adres, cfg.org, cfg.stream, kuyrukDizin)
	}
}

// openobserveKurFn, setup.go'nun OnStartup icinde cagirdigi kanca.
// Degisken olmasinin tek sebebi: testler panik senaryosunu (guvenliCalistir
// sarmalayicisinin gercekten koruyup korumadigini) openobserveKur'un
// GERCEK ic mantigina (dosya sistemi, ag) dokunmadan taklit edebilsin --
// tipki storage/kuyruk.go'daki "simdi" kancasi gibi.
var openobserveKurFn = openobserveKur

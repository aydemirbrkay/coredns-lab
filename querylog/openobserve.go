package querylog

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/coredns/caddy"

	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// --------------------------------------------------------------------
// kimlik.go
// --------------------------------------------------------------------

const openobserveEnvDosyaAdi = "openobserve.env"

// kimlikOku, OpenObserve kullanici adini ve parolasini iki katmanli okur.
// corefileDir, ikinci katmandaki dosyanin ARANACAGI dizin -- cagiran
// (querylog/openobserve.go) bunun Corefile ile ayni dizin oldugunu
// garanti eder.
//
// Katmanlar BIRLESTIRILMEZ: OPENOBSERVE_KULLANICI ve OPENOBSERVE_PAROLA
// ortam degiskenlerinin IKISI de doluysa onlar kullanilir; aksi halde
// (biri ya da ikisi de eksikse) TAMAMEN dosyaya dusulur. Yarim bir ortam
// degiskeni durumunu (ornegin yalnizca kullanici set edilmis) sessizce
// dosyayla birlestirmek kafa karistirir; iki net katman daha guvenli.
//
// PAROLA ASLA LOGLANMAZ: donen hata da parola DEGERINI icermez, yalnizca
// "bulunamadi" der.
func kimlikOku(corefileDir string) (kullanici, parola string, err error) {
	envKullanici := os.Getenv("OPENOBSERVE_KULLANICI")
	envParola := os.Getenv("OPENOBSERVE_PAROLA")
	if envKullanici != "" && envParola != "" {
		return envKullanici, envParola, nil
	}

	yol := filepath.Join(corefileDir, openobserveEnvDosyaAdi)
	degerler, ferr := envDosyasiOku(yol)
	if ferr != nil {
		return "", "", fmt.Errorf(
			"ortam degiskenleri (OPENOBSERVE_KULLANICI/OPENOBSERVE_PAROLA) eksik ve %s okunamadi: %w",
			yol, ferr)
	}
	dosyaKullanici := degerler["OPENOBSERVE_KULLANICI"]
	dosyaParola := degerler["OPENOBSERVE_PAROLA"]
	if dosyaKullanici == "" || dosyaParola == "" {
		return "", "", fmt.Errorf(
			"%s dosyasinda OPENOBSERVE_KULLANICI ve/veya OPENOBSERVE_PAROLA eksik", yol)
	}
	return dosyaKullanici, dosyaParola, nil
}

// KimlikOku, kimlikOku'nun DISA ACIK sarmalayicisi.
//
// NEDEN VAR: tools/dbcheck ayri bir "main" paketi ve querylog paketinin
// kucuk harfli fonksiyonlarina erisemez. Iki secenek vardi -- (a) dbcheck
// icinde BOM soyma/tirnak soyma/iki katmanli okuma mantiginin KUCUK BIR
// ESDEGERINI yazmak ya da (b) tek satirlik bu sarmalayiciyi disa acmak.
// (a) mantigi IKI YERDE tutmak demek: biri degisirse (ornegin BOM soyma
// kaldirilsa) digeri sessizce eskir. (b) TEK dogruluk kaynagini koruyor,
// bu yuzden secildi. kimlikOku'nun kendisi kucuk harfli KALDI (mevcut
// testler ve openobserve.go cagirisi degismesin diye); bu yalnizca ince
// bir disa acma katmani.
func KimlikOku(corefileDir string) (kullanici, parola string, err error) {
	return kimlikOku(corefileDir)
}

// envDosyasiOku, basit bir "KEY=VALUE" .env dosyasini okuyup TUM
// anahtarlari doner.
//
// Iki anahtara sabitlenmis eski surumu genellestirildi: GeoIP de ayni
// bicimde bir dosya (geoip.env) okuyor ve BOM soyma / tirnak soyma /
// "=" icindeki degeri koruma mantiginin IKINCI bir kopyasi olsaydi biri
// degisince digeri sessizce eskirdi (bkz. KimlikOku yorumundaki ayni
// gerekce).
//
// Dayanikli ayristirma: yorum satirlari (#), bos satirlar, '=' etrafindaki
// bosluklar, degerin icindeki '=' (satir yalnizca ILK '='den bolunur),
// tek ya da cift tirnakli degerler (tirnaklar soyulur) -- hepsi
// destekleniyor.
func envDosyasiOku(yol string) (map[string]string, error) {
	f, err := os.Open(yol)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	degerler := make(map[string]string, 4)

	sc := bufio.NewScanner(f)
	ilkSatir := true
	for sc.Scan() {
		satir := sc.Text()
		if ilkSatir {
			// PowerShell'in Out-File/> yonlendirmesi VARSAYILAN olarak
			// BOM'lu (UTF-8 BOM) dosya uretir; openobserve.env de boyle
			// yazilabilir (bkz. Gorev 9b). BOM soyulmezse ilk anahtar
			// hicbir case ile eslesmeyip sessizce yok sayilir.
			satir = strings.TrimPrefix(satir, "\uFEFF")
			ilkSatir = false
		}
		satir = strings.TrimSpace(satir)
		if satir == "" || strings.HasPrefix(satir, "#") {
			continue
		}
		i := strings.IndexByte(satir, '=')
		if i < 0 {
			continue // '=' yok; bicimsiz satir, sessizce atla
		}
		anahtar := strings.TrimSpace(satir[:i])
		degerler[anahtar] = soyTirnak(strings.TrimSpace(satir[i+1:]))
	}
	if serr := sc.Err(); serr != nil {
		return nil, serr
	}
	return degerler, nil
}

// soyTirnak, deger bastan sona tek ya da cift tirnakla sarmalanmissa
// tirnaklari kaldirir.
func soyTirnak(v string) string {
	if len(v) >= 2 {
		ilk, son := v[0], v[len(v)-1]
		if (ilk == '"' && son == '"') || (ilk == '\'' && son == '\'') {
			return v[1 : len(v)-1]
		}
	}
	return v
}

// --------------------------------------------------------------------
// openobserve.go
// --------------------------------------------------------------------

// o2Config, "openobserve" alt blogundan okunan ayarlar (bkz. tasarim
// belgesi bolum 10).
//
// denetimStream, Gorev 9c ile tuketiliyor: openobserveKur bu degeri
// storage.Store.OpenObserveBagla'ya gecirir, Store.DenetimYaz kayitlari
// buraya gonderir (bkz. storage/store.go). DNS kayitlarindan (stream) AYRI
// bir ad -- ikisi farkli OpenObserve stream'i.
type o2Config struct {
	adres         string
	org           string
	stream        string
	denetimStream string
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
	if state.OpenObserveBaglaTekSefer(istemci, kuyruk, cfg.stream, cfg.denetimStream) {
		log.Infof("openobserve baglantisi kuruldu: adres=%s org=%s stream=%s denetim_stream=%s kuyruk=%s",
			cfg.adres, cfg.org, cfg.stream, cfg.denetimStream, kuyrukDizin)
	}
}

// openobserveKurFn, setup.go'nun OnStartup icinde cagirdigi kanca.
// Degisken olmasinin tek sebebi: testler panik senaryosunu (guvenliCalistir
// sarmalayicisinin gercekten koruyup korumadigini) openobserveKur'un
// GERCEK ic mantigina (dosya sistemi, ag) dokunmadan taklit edebilsin --
// tipki storage/kuyruk.go'daki "simdi" kancasi gibi.
var openobserveKurFn = openobserveKur

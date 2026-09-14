package querylog

import (
	"container/list"
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/coredns/caddy"

	"github.com/aydemirbrkay/coredns-lab/geoflag"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// --------------------------------------------------------------------
// geoip.go
// --------------------------------------------------------------------

// varsayilanGeoipGuncelleme, mmdb tazeleme araligi. MaxMind GeoLite2'yi
// haftada bir yayinliyor; daha sik sormanin faydasi yok.
const varsayilanGeoipGuncelleme = 7 * 24 * time.Hour

// geoipConfig, Corefile'daki "geoip" ayarlari.
//
// dosya BOSSA GeoIP tamamen KAPALI: mevcut kurulumlar bu blogu yazmadan
// calismaya devam etmeli, yukseltme kimseyi bozmamali.
type geoipConfig struct {
	dosya    string
	guncelle time.Duration
}

func defaultGeoipConfig() geoipConfig {
	return geoipConfig{guncelle: varsayilanGeoipGuncelleme}
}

// parseGeoip, "geoip <dosya>" kisa bicimini ya da "geoip { ... }" alt
// blogunu ayristirir.
//
// parseOpenObserve ile AYNI elle gezinme yontemi kullaniliyor:
// caddy.Controller.NextBlock ic ice bloklari desteklemiyor (tek nesting
// sayaci tutuyor) ve alt blogun "}" satirini DIS blogun kapanisi sanip
// "querylog { ... }" blogunu erken kapatiyor. Gerekcenin tamami icin bkz.
// querylog/openobserve.go:parseOpenObserve.
func parseGeoip(c *caddy.Controller, cfg *geoipConfig) error {
	if !c.NextArg() {
		return c.ArgErr()
	}

	// Kisa bicim: "geoip GeoLite2-Country.mmdb"
	if c.Val() != "{" {
		cfg.dosya = c.Val()
		return nil
	}

	for {
		if !c.Next() {
			return c.ArgErr() // "}" gelmeden girdi bitti
		}
		if c.Val() == "}" {
			// Blok yazilmis ama "dosya" verilmemis: sessizce kapali
			// kalmak yaniltici olurdu -- operator blogu yazdigi icin
			// GeoIP'nin acik oldugunu sanardi.
			if cfg.dosya == "" {
				return c.Err("geoip blogunda 'dosya' ayari zorunlu")
			}
			return nil
		}
		switch c.Val() {
		case "dosya":
			if !c.NextArg() {
				return c.ArgErr()
			}
			cfg.dosya = c.Val()
		case "guncelle":
			if !c.NextArg() {
				return c.ArgErr()
			}
			d, err := time.ParseDuration(c.Val())
			if err != nil {
				return c.Errf("geoip guncelle suresi cozulemedi %q: %v", c.Val(), err)
			}
			if d < 0 {
				return c.Errf("geoip guncelle suresi negatif olamaz: %q", c.Val())
			}
			// 0 = otomatik guncelleme kapali; elle konulan dosya
			// suresiz kullanilir. Bilincli bir secim olabilir.
			cfg.guncelle = d
		default:
			return c.Errf("bilinmeyen geoip ayari %q", c.Val())
		}
	}
}

// mmdbIndirici, veritabanini indirip icerigini donen fonksiyon.
//
// Somut tip yerine fonksiyon tipi: geoflag.Guncelleyici'nin hedef adresi
// disa acik degil (uretimde MaxMind'den baskasina gitmemeli), bu yuzden
// testler onu sahte bir sunucuya yonlendiremez. Kanca burada aciliyor.
type mmdbIndirici func(context.Context) ([]byte, error)

// geoipKur, verilen cozumleyiciyi doldurur ve (kimlik varsa)
// guncelleyiciyi doner.
//
// Cozumleyici DISARIDAN aliniyor: setup() bos bir cozumleyiciyi hemen
// QueryLog'a verir, bu fonksiyon ise ARKA PLANDA calisir. Boylece dosya
// okuma ve (taze kurulumda) indirme DNS acilisini hic bekletmez.
// Doldurulana kadar Lookup bos doner -- kayitlar ulkesiz yazilir, sistem
// calisir.
//
// HICBIR DURUMDA HATA DONDURMEZ. GeoIP bir kolaylik: dosya yoksa,
// bozuksa ya da indirilemiyorsa kayitlar ulke alani BOS olarak yazilmaya
// devam eder. Kayit tutmadaki bir eksigin DNS'i durdurmasi kabul edilemez
// -- state.Init ve panelin acilisi da ayni ilkeyi izliyor.
// Donen yuklu, veritabaninin GERCEKTEN devrede olup olmadigi. Dongu bunu
// kullanip basarisiz bir acilisi kisa araliklarla yeniden deniyor.
func geoipKur(cfg geoipConfig, corefileDir string, cozumleyici *geoflag.CountryResolver) (guncelleyici *geoflag.Guncelleyici, yuklu bool) {
	if cfg.dosya == "" {
		return nil, false // Corefile'da geoip blogu yok
	}

	yol := geoipYolu(cfg, corefileDir)

	hesapID, anahtar, kerr := geoipKimlikOku(corefileDir)
	if kerr != nil {
		// Dosya VAR ama okunamiyor: bu "kimlik yok"tan farkli, operatorun
		// duzeltmesi gereken bir sorun. Sessizce gecmek, guncellemenin
		// neden calismadigini gorunmez kilardi.
		log.Errorf("geoip kimlik dosyasi okunamadi: %v", kerr)
	}
	if hesapID != "" && anahtar != "" {
		guncelleyici = &geoflag.Guncelleyici{HesapID: hesapID, Anahtar: anahtar}
	} else {
		// Bu uyari HER YOLDA basiliyor -- veritabani gecerli olsa bile.
		// Aksi halde log yalnizca "geoip acik" der, operator her seyin
		// yolunda oldugunu sanir ve veritabaninin aylarca eskidigini
		// fark etmez.
		log.Warningf("maxmind kimligi yok (%s); geoip OTOMATIK GUNCELLEME KAPALI, mevcut dosya suresiz kullanilacak",
			filepath.Join(corefileDir, geoipEnvDosyaAdi))
	}

	if veri, err := os.ReadFile(yol); err == nil {
		if rerr := cozumleyici.Reload(veri); rerr == nil {
			log.Infof("geoip acik: %s", yol)
			return guncelleyici, true
		} else {
			log.Warningf("geoip veritabani bozuk (%s): %v", yol, rerr)
		}
	}

	// Dosya yok ya da bozuk. Kimlik varsa hemen indirelim: taze bir
	// kurulumda kullanicidan dosyayi elle indirmesini beklemek gereksiz.
	if guncelleyici == nil {
		log.Warningf("geoip veritabani yok (%s) ve indirilemez; ulke kaydi KAPALI", yol)
		return nil, false
	}

	if err := geoipGuncelleTur(context.Background(), guncelleyici.Indir, cozumleyici, yol); err != nil {
		// Guncelleyiciyi YINE DE donduruyoruz ve yuklu=false diyoruz:
		// dongu KISA araliklarla yeniden denesin. Yapilandirilmis aralik
		// haftalik oldugu icin buraya duselerdi taze bir kurulum bir
		// hafta ulkesiz calisirdi.
		log.Warningf("geoip ilk indirme basarisiz, kisa araliklarla yeniden denenecek: %v", err)
		return guncelleyici, false
	}
	log.Infof("geoip veritabani indirildi: %s", yol)
	return guncelleyici, true
}

// geoipYolu, yapilandirmadaki yolu mutlak hale getirir. Goreli yol
// Corefile dizinine gore cozulur: .exe baska bir klasorden
// calistirildiginda dosya kaybolmasin.
func geoipYolu(cfg geoipConfig, corefileDir string) string {
	if cfg.dosya == "" || filepath.IsAbs(cfg.dosya) {
		return cfg.dosya
	}
	return filepath.Join(corefileDir, cfg.dosya)
}

// geoipIlkYenidenDeneme / geoipAzamiYenidenDeneme, ACILISTA veritabani
// yuklenemediginde kullanilan geri cekilme sinirlari.
//
// Neden gerekli: Windows servisi ag hazir olmadan acilabiliyor. Dogrudan
// yapilandirilmis araliga (tipik olarak 168h) duselerdi, taze bir kurulum
// ulke kaydi olmadan BIR HAFTA calisirdi.
const (
	geoipIlkYenidenDeneme   = time.Minute
	geoipAzamiYenidenDeneme = time.Hour
)

// geoipSonrakiAralik, bir sonraki denemeye kadar beklenecek sureyi verir.
//
// yuklu ise (veritabani devrede) yapilandirilmis aralik kullanilir. Aksi
// halde ustel geri cekilme: 1dk, 2dk, 4dk ... tavan 1sa. Boylece ag gelir
// gelmez veritabani devreye girer, ama kalici olarak basarisiz bir
// kurulum da dakikada bir MaxMind'e istek yagdirmaz.
func geoipSonrakiAralik(mevcut, yapilandirilmis time.Duration, yuklu bool) time.Duration {
	if yuklu {
		return yapilandirilmis
	}
	if mevcut <= 0 {
		return geoipIlkYenidenDeneme
	}
	sonraki := mevcut * 2
	if sonraki > geoipAzamiYenidenDeneme {
		return geoipAzamiYenidenDeneme
	}
	return sonraki
}

// geoipGuncellemeDongusu, veritabanini periyodik olarak tazeler.
//
// yuklu, acilistaki yuklemenin basarili olup olmadigi. Basarisizsa dongu
// KISA (geri cekilmeli) araliklarla yeniden dener; basarili olunca
// yapilandirilmis araliga gecer. Basarisiz bir tur MEVCUT veritabanini
// bozmaz -- "indirilemezse eski veriyle devam" kurali.
func geoipGuncellemeDongusu(g *geoflag.Guncelleyici, cozumleyici *geoflag.CountryResolver, yol string, aralik time.Duration, yuklu bool, dur <-chan struct{}) {
	if g == nil || aralik <= 0 {
		<-dur // yapacak is yok; yalnizca kapanisi bekle
		return
	}

	bekleme := geoipSonrakiAralik(0, aralik, yuklu)
	for {
		t := time.NewTimer(bekleme)
		select {
		case <-t.C:
		case <-dur:
			t.Stop()
			return
		}

		// Panik ayri goroutine'de sureci oldururdu.
		guvenliCalistir("geoip guncelleme", func() {
			if err := geoipGuncelleTur(context.Background(), g.Indir, cozumleyici, yol); err != nil {
				log.Warningf("geoip guncellenemedi, mevcut veritabani kullanilmaya devam ediyor: %v", err)
				return
			}
			yuklu = true
			log.Infof("geoip veritabani guncellendi: %s", yol)
		})
		bekleme = geoipSonrakiAralik(bekleme, aralik, yuklu)
	}
}

// geoipGuncelleTur, bir guncelleme denemesi yapar.
//
// Sira KRITIK: indir -> DOGRULA (Reload) -> diske yaz. Dogrulama once
// geldigi icin bozuk bir indirme ne calisan cozumleyiciyi ne de diskteki
// saglam dosyayi bozar. Ters sirada (once diske yaz) kismi bir indirme
// bir sonraki acilista GeoIP'yi tamamen devre disi birakirdi.
func geoipGuncelleTur(ctx context.Context, indir mmdbIndirici, cozumleyici *geoflag.CountryResolver, yol string) error {
	veri, err := indir(ctx)
	if err != nil {
		return fmt.Errorf("geoip indirilemedi: %w", err)
	}

	// Reload icerigi acar; gecersizse hata doner ve mevcut veritabani
	// DOKUNULMADAN kalir.
	if err := cozumleyici.Reload(veri); err != nil {
		return fmt.Errorf("indirilen geoip verisi gecersiz: %w", err)
	}

	if err := mmdbYaz(yol, veri); err != nil {
		// Bellekteki cozumleyici ARTIK YENI veriyle calisiyor, yalnizca
		// disk eski kaldi. Hatayi genel "guncellenemedi" mesajina
		// birakmak yaniltici olurdu; cagiran "mevcut veritabani
		// kullanilmaya devam ediyor" der ki dogru degil. Durumu acikca
		// soyluyoruz: guncelleme oldu, KALICI olmadi.
		return fmt.Errorf("geoip bellekte guncellendi ama diske yazilamadi "+
			"(yeniden baslatmada eski surum yuklenecek): %w", err)
	}
	return nil
}

// mmdbYaz, veriyi once gecici bir dosyaya yazip sonra hedefin uzerine
// tasir. Yazma ortasinda bir cokme olursa hedef dosya bozulmaz.
//
// Windows'ta bu ancak dosya BASKA HICBIR YERDE ACIK DEGILSE calisir --
// geoflag'in mmap yerine bellege okumasinin (bkz. NewCountryResolver)
// gerekcelerinden biri tam olarak bu.
func mmdbYaz(yol string, veri []byte) error {
	if err := os.MkdirAll(filepath.Dir(yol), 0o700); err != nil {
		return fmt.Errorf("geoip dizini olusturulamadi: %w", err)
	}

	// BENZERSIZ gecici ad. Sabit bir ".yeni" adi kullanilsaydi, reload
	// sirasinda kisa sure ust uste binen iki guncelleme turu ayni dosyaya
	// yazar ve biri digerinin YARIM ciktisini hedefe tasiyabilirdi.
	f, err := os.CreateTemp(filepath.Dir(yol), filepath.Base(yol)+".*.yeni")
	if err != nil {
		return fmt.Errorf("geoip gecici dosyasi olusturulamadi: %w", err)
	}
	gecici := f.Name()

	// Basarili rename sonrasi bu Remove zararsizdir (dosya artik o adda
	// degil); HER hata yolunda ise ~9 MB'lik yetim dosya birakmiyoruz --
	// onceki surum yalnizca Rename hatasinda temizlik yapiyordu.
	defer func() {
		_ = f.Close()
		_ = os.Remove(gecici)
	}()

	if _, err := f.Write(veri); err != nil {
		return fmt.Errorf("geoip gecici dosyasi yazilamadi: %w", err)
	}
	// Rename'den ONCE kapat: Windows acik bir dosyayi yeniden adlandirmaz.
	if err := f.Close(); err != nil {
		return fmt.Errorf("geoip gecici dosyasi kapatilamadi: %w", err)
	}
	if err := os.Rename(gecici, yol); err != nil {
		return fmt.Errorf("geoip dosyasi degistirilemedi: %w", err)
	}
	return nil
}

// --------------------------------------------------------------------
// geoipkimlik.go
// --------------------------------------------------------------------

// geoipEnvDosyaAdi, MaxMind kimliginin arandigi dosya. Corefile ile ayni
// dizinde durur -- openobserve.env ile birebir ayni yerlesim.
const geoipEnvDosyaAdi = "geoip.env"

// geoipKimlikOku, MaxMind hesap kimligini ve lisans anahtarini iki
// katmanli okur: MAXMIND_HESAP_ID ve MAXMIND_ANAHTAR ortam
// degiskenlerinin IKISI de doluysa onlar; aksi halde TAMAMEN geoip.env
// dosyasi. Katmanlar birlestirilmez (bkz. kimlikOku'daki ayni gerekce).
//
// KIMLIK YOKLUGU HATA DEGIL. openobserve kimliginden ayrildigi tek nokta
// burasi ve bilincli: OpenObserve'suz kayit tutulamaz, ama MaxMind
// kimligi olmadan da GeoIP calisir -- yalnizca OTOMATIK GUNCELLEME kapali
// kalir, elle konulmus bir .mmdb sonsuza kadar kullanilir. Bu yuzden
// bulunamama durumu bos deger + nil hata olarak donuyor; cagiran
// "guncelleme kapali" ile "yapilandirma bozuk" arasini ayirt edebilsin.
//
// LISANS ANAHTARI ASLA LOGLANMAZ: donen hata da anahtar DEGERINI
// icermez.
func geoipKimlikOku(corefileDir string) (hesapID, anahtar string, err error) {
	envHesap := os.Getenv("MAXMIND_HESAP_ID")
	envAnahtar := os.Getenv("MAXMIND_ANAHTAR")
	if envHesap != "" && envAnahtar != "" {
		return envHesap, envAnahtar, nil
	}

	yol := filepath.Join(corefileDir, geoipEnvDosyaAdi)
	degerler, ferr := envDosyasiOku(yol)
	if ferr != nil {
		if os.IsNotExist(ferr) {
			// Dosya HIC YOKSA hata degil: otomatik guncelleme kapali,
			// elle konulmus mmdb ile calisilir. Beklenen bir kurulum.
			return "", "", nil
		}
		// Dosya VAR ama okunamiyor (izin reddi, bozuk, dizin): bu
		// operatorun duzeltmesi gereken bir sorun ve "kimlik yok" ile
		// AYNI SEY DEGIL. Yutmak, guncellemenin neden calismadigini
		// gorunmez kilardi. Hata metni anahtar DEGERINI icermez.
		return "", "", fmt.Errorf("%s okunamadi: %w", yol, ferr)
	}
	return degerler["MAXMIND_HESAP_ID"], degerler["MAXMIND_ANAHTAR"], nil
}

// --------------------------------------------------------------------
// ulkeonbellek.go
// --------------------------------------------------------------------

// ulkeKoduEkle, e.CountryCode BOSSA ilk cevap adresinden doldurur.
//
// GRUP 7.3: bu cagri artik DNS sicak yolunda (querylog.go:ServeDNS)
// DEGIL, Sink'in arka plan goroutine'inde (bkz. sink.go:dongu) yapiliyor
// -- DNS yolunda ne mmdb aramasi ne de bu fonksiyonun kendisi calisir.
//
// geo NIL OLABILIR (GeoIP hic yapilandirilmamis) -- bu durumda e
// DEGISTIRILMEDEN doner. onbellek de nil OLABILIR (testler icin) --
// bu durumda her cagri DOGRUDAN geo.Lookup'a gider (onbellek atlanir).
func ulkeKoduEkle(geo *geoflag.CountryResolver, onbellek *ulkeOnbellegi, e storage.Event) storage.Event {
	if geo == nil || len(e.Answers) == 0 {
		return e
	}
	ip, err := netip.ParseAddr(e.Answers[0])
	if err != nil {
		return e
	}

	if onbellek != nil {
		if kod, ok := onbellek.getir(ip); ok {
			e.CountryCode = kod
			return e
		}
	}

	kod, _ := geo.Lookup(ip)
	if onbellek != nil {
		onbellek.koy(ip, kod)
	}
	e.CountryCode = kod
	return e
}

// ulkeOnbellegiKapasitesi, ulkeOnbellegi'nin varsayilan girdi sayisi
// sinir. GeoIP MaxMind mmdb'sinde arama basina ~400ns + 1 ayirma (olculdu,
// bkz. eski ilkCevabinUlkesi yorumu) -- ayni IP (populer bir CDN adresi
// gibi) binlerce sorguda tekrar tekrar gorunebiliyor. 4096 girdi, tipik
// bir ev agindaki DNS trafiginin gordugu farkli cevap adresi sayisinin
// KAT KAT uzerinde (birkac bin site * birkac CDN ucu).
const ulkeOnbellegiKapasitesi = 4096

// ulkeOnbellegi, IP -> ulke kodu icin sabit kapasiteli bir LRU (en uzun
// suredir kullanilmayani at) onbellek (Grup 7.3).
//
// PAYLASILAN: tum sink shard'lari (Grup 7.2) AYNI onbellek ornegini
// kullanir -- farkli shard'lara dusen sorgular ayni CDN adresine
// cikabiliyor, onbellegin isabet orani boylece maksimize edilir. Bu
// yuzden mutex'li: coklu goroutine'den es zamanli erisim guvenli olmali.
type ulkeOnbellegi struct {
	mu        sync.Mutex
	kapasite  int
	liste     *list.List
	elemanlar map[netip.Addr]*list.Element
}

type ulkeGirdisi struct {
	ip  netip.Addr
	kod string
}

func yeniUlkeOnbellegi(kapasite int) *ulkeOnbellegi {
	return &ulkeOnbellegi{
		kapasite:  kapasite,
		liste:     list.New(),
		elemanlar: make(map[netip.Addr]*list.Element, kapasite),
	}
}

// getir, ip icin onbellekteki ulke kodunu doner ve isabet varsa girdiyi
// "en yeni kullanilan" yapar.
func (c *ulkeOnbellegi) getir(ip netip.Addr) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	el, ok := c.elemanlar[ip]
	if !ok {
		return "", false
	}
	c.liste.MoveToFront(el)
	return el.Value.(*ulkeGirdisi).kod, true
}

// koy, ip -> kod eslemesini onbellege yazar. ip ZATEN varsa deger
// GUNCELLENIR (cift girdi olusmaz). Kapasite asilirsa EN UZUN SUREDIR
// KULLANILMAYAN girdi atilir.
func (c *ulkeOnbellegi) koy(ip netip.Addr, kod string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if el, ok := c.elemanlar[ip]; ok {
		el.Value.(*ulkeGirdisi).kod = kod
		c.liste.MoveToFront(el)
		return
	}

	el := c.liste.PushFront(&ulkeGirdisi{ip: ip, kod: kod})
	c.elemanlar[ip] = el
	if c.liste.Len() > c.kapasite {
		enEski := c.liste.Back()
		if enEski != nil {
			c.liste.Remove(enEski)
			delete(c.elemanlar, enEski.Value.(*ulkeGirdisi).ip)
		}
	}
}

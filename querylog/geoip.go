package querylog

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/coredns/caddy"

	"github.com/aydemirbrkay/coredns-lab/geoflag"
)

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
func geoipKur(cfg geoipConfig, corefileDir string, cozumleyici *geoflag.CountryResolver) *geoflag.Guncelleyici {
	if cfg.dosya == "" {
		return nil // Corefile'da geoip blogu yok
	}

	yol := geoipYolu(cfg, corefileDir)

	hesapID, anahtar, _ := geoipKimlikOku(corefileDir)
	var guncelleyici *geoflag.Guncelleyici
	if hesapID != "" && anahtar != "" {
		guncelleyici = &geoflag.Guncelleyici{HesapID: hesapID, Anahtar: anahtar}
	}

	if veri, err := os.ReadFile(yol); err == nil {
		if rerr := cozumleyici.Reload(veri); rerr == nil {
			log.Infof("geoip acik: %s", yol)
			return guncelleyici
		} else {
			log.Warningf("geoip veritabani bozuk (%s): %v", yol, rerr)
		}
	}

	// Dosya yok ya da bozuk. Kimlik varsa hemen indirelim: taze bir
	// kurulumda kullanicidan dosyayi elle indirmesini beklemek gereksiz.
	if guncelleyici == nil {
		log.Warningf("geoip veritabani yok (%s) ve maxmind kimligi yok; ulke kaydi KAPALI", yol)
		return nil
	}

	if err := geoipGuncelleTur(context.Background(), guncelleyici.Indir, cozumleyici, yol); err != nil {
		// Guncelleyiciyi YINE DE donduruyoruz: dongu calissin, ag geri
		// gelince kendiliginden toparlansin.
		log.Warningf("geoip ilk indirme basarisiz, ulke kaydi simdilik KAPALI: %v", err)
		return guncelleyici
	}
	log.Infof("geoip veritabani indirildi: %s", yol)
	return guncelleyici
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

// geoipGuncellemeDongusu, veritabanini periyodik olarak tazeler.
//
// Ilk tur ARALIK KADAR SONRA calisir, hemen degil: acilistaki ilk yukleme
// zaten geoipKur'un isi. Basarisiz tur sessizce gecilir ve MEVCUT
// veritabani kullanilmaya devam eder -- "indirilemezse eski veriyle
// devam" kurali (bkz. plan, dis kaynak senkron deseni).
func geoipGuncellemeDongusu(g *geoflag.Guncelleyici, cozumleyici *geoflag.CountryResolver, yol string, aralik time.Duration, dur <-chan struct{}) {
	if g == nil || aralik <= 0 {
		<-dur // yapacak is yok; yalnizca kapanisi bekle
		return
	}

	for {
		t := time.NewTimer(aralik)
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
			log.Infof("geoip veritabani guncellendi: %s", yol)
		})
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

	return mmdbYaz(yol, veri)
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

	gecici := yol + ".yeni"
	if err := os.WriteFile(gecici, veri, 0o600); err != nil {
		return fmt.Errorf("geoip gecici dosyasi yazilamadi: %w", err)
	}
	if err := os.Rename(gecici, yol); err != nil {
		_ = os.Remove(gecici)
		return fmt.Errorf("geoip dosyasi degistirilemedi: %w", err)
	}
	return nil
}

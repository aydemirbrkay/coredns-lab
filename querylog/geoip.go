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

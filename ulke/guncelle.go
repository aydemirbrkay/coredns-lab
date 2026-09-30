package ulke

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/aydemirbrkay/coredns-lab/internal/geoflag"
)

const (
	ilkYenidenDeneme   = time.Minute
	azamiYenidenDeneme = time.Hour
)

// kaynak, guncelleme turunun MaxMind'den istedigi iki islem.
// *geoflag.Guncelleyici bunu karsilar; testte sahtesi kullanilir.
type kaynak interface {
	SonDegisim(ctx context.Context) (time.Time, bool, error)
	Indir(ctx context.Context) ([]byte, error)
}

var _ kaynak = (*geoflag.Guncelleyici)(nil)

// guncelleTur, spec GeoIP S2.2'deki gunluk turu yapar:
//
//  1. HEAD ile uzak yayin zamani alinir.
//  2. Cozumleyici YUKLU ve yerel dosya uzak zamandan yeni/esitse DUR.
//     Yuklu degilse (dosya yok ya da bozuk) zaman ne derse desin indirilir.
//  3. Indirilen icerik ONCE bellekte dogrulanir (Reload); gecersizse eski
//     veritabani ve dosya DOKUNULMADAN kalir.
//  4. Dosyaya atomik yazilir, zamani uzak yayin zamanina esitlenir --
//     boylece sonraki HEAD "degismedi" der.
func guncelleTur(ctx context.Context, k kaynak, cr *geoflag.CountryResolver, yol string) (guncellendi bool, err error) {
	uzak, biliniyor, err := k.SonDegisim(ctx)
	if err != nil {
		return false, err
	}
	if biliniyor && cr.Yuklu() {
		if bilgi, serr := os.Stat(yol); serr == nil && !uzak.After(bilgi.ModTime()) {
			return false, nil
		}
	}

	veri, err := k.Indir(ctx)
	if err != nil {
		return false, err
	}
	if err := cr.Reload(veri); err != nil {
		return false, fmt.Errorf("indirilen veritabani gecersiz: %w", err)
	}
	if err := mmdbYaz(yol, veri); err != nil {
		return true, fmt.Errorf("bellekte guncellendi ama diske yazilamadi (yeniden baslatmada eski surum yuklenir): %w", err)
	}
	if biliniyor {
		if err := os.Chtimes(yol, uzak, uzak); err != nil {
			return true, fmt.Errorf("dosya zamani ayarlanamadi (sonraki tur yeniden indirir): %w", err)
		}
	}
	return true, nil
}

// sonrakiAralik, bir sonraki tura kadar beklenecek sure: hata yoksa
// yapilandirilmis aralik; ardisik hatalarda 1 dk'dan baslayip ikiye
// katlanan, 1 sa'te tavanlanan geri cekilme.
func sonrakiAralik(ardisikHata int, aralik time.Duration) time.Duration {
	if ardisikHata == 0 {
		return aralik
	}
	bekleme := ilkYenidenDeneme << min(ardisikHata-1, 6)
	return min(bekleme, azamiYenidenDeneme)
}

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

// kismiHata, bellekte GUNCELLENDI (cr.Reload basarili) ama diske/zamana
// YANSITILAMADI turlari icin. cagiran (turCalistir) bunu NORMAL bir
// hata gibi GERI CEKILME tetiklemek icin kullanmamali: indirilen veri
// zaten GERCEK ve dogrulanmis, yalnizca dosya/zaman senkron degil.
type kismiHata struct{ err error }

func (h *kismiHata) Error() string { return h.err.Error() }
func (h *kismiHata) Unwrap() error { return h.err }

// guncelleTur, spec GeoIP S2.2'deki gunluk turu yapar:
//
//  1. HEAD ile uzak yayin zamani alinir.
//  2. Cozumleyici YUKLU ve esik (dosya mtime ile sonBasariliUzak'in
//     BUYUGU) uzak zamandan yeni/esitse DUR. Yuklu degilse (dosya yok
//     ya da bozuk) zaman ne derse desin indirilir.
//  3. Indirilen icerik ONCE bellekte dogrulanir (Reload); gecersizse eski
//     veritabani ve dosya DOKUNULMADAN kalir.
//  4. Dosyaya atomik yazilir, zamani uzak yayin zamanina esitlenir --
//     boylece sonraki HEAD "degismedi" der.
//
// sonBasariliUzak, son basariyla BELLEGE alinan surumun UZAK
// Last-Modified'i (cagiran -- dongu -- surec omru boyunca tasir).
// Esigin bir PARCASI olmasinin nedeni: dosyaya yazma ya da Chtimes
// basarisiz olursa dosyanin mtime'i ESKI kalir, ama bellek ZATEN
// GUNCEL -- yalnizca dosya mtime'ina bakan eski mantik AYNI surumu
// HER TURDA tekrar indirirdi (bulgu 2c-3, MaxMind'in gunluk indirme
// sinirini tuketebilir). Donen yeniSonBasariliUzak, basarili her
// BELLEK guncellemesinde (dosyaya yazilsa da yazilamasa da) ilerler.
func guncelleTur(ctx context.Context, k kaynak, cr *geoflag.CountryResolver, yol string, sonBasariliUzak time.Time) (guncellendi bool, yeniSonBasariliUzak time.Time, err error) {
	uzak, biliniyor, err := k.SonDegisim(ctx)
	if err != nil {
		return false, sonBasariliUzak, err
	}
	if biliniyor && cr.Yuklu() {
		esik := sonBasariliUzak
		if bilgi, serr := os.Stat(yol); serr == nil && bilgi.ModTime().After(esik) {
			esik = bilgi.ModTime()
		}
		if !uzak.After(esik) {
			return false, sonBasariliUzak, nil
		}
	}

	veri, err := k.Indir(ctx)
	if err != nil {
		return false, sonBasariliUzak, err
	}
	if err := cr.Reload(veri); err != nil {
		return false, sonBasariliUzak, fmt.Errorf("indirilen veritabani gecersiz: %w", err)
	}
	// Bellek GUNCELLENDI. Buradan sonraki hatalar kismiHata ile sarilir.
	if biliniyor {
		sonBasariliUzak = uzak
	}
	if err := mmdbYaz(yol, veri); err != nil {
		return true, sonBasariliUzak, &kismiHata{fmt.Errorf(
			"bellekte guncellendi ama diske yazilamadi (ayni surum TEKRAR INDIRILMEYECEK): %w", err)}
	}
	if biliniyor {
		if err := os.Chtimes(yol, uzak, uzak); err != nil {
			return true, sonBasariliUzak, &kismiHata{fmt.Errorf(
				"bellekte guncellendi ama dosya zamani ayarlanamadi (ayni surum TEKRAR INDIRILMEYECEK): %w", err)}
		}
	}
	return true, sonBasariliUzak, nil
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

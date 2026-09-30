package geoflag

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// denetimZamanAsimi, HEAD denetiminin ust siniri.
const denetimZamanAsimi = 30 * time.Second

// indirmeURL, veritabaninin indirme ucu. SonDegisim (HEAD) ve Indir (GET)
// AYNI adrese gider.
func (g *Guncelleyici) indirmeURL() string {
	adres := g.adres
	if adres == "" {
		adres = indirmeAdresi
	}
	return fmt.Sprintf("%s/%s/download?suffix=tar.gz", adres, g.surum())
}

// SonDegisim, uzak veritabaninin yayin zamanini (Last-Modified) HEAD ile
// ogrenir. MaxMind'e gore "guncel mi" denetimi indirme limitine SAYILMAZ;
// gunluk denetim bu yuzden ucuz. Baslik yoksa ya da cozulemiyorsa
// biliniyor=false ve hata nil doner -- cagiran indirmeyi secer.
func (g *Guncelleyici) SonDegisim(ctx context.Context) (zaman time.Time, biliniyor bool, err error) {
	if g.HesapID == "" || g.Anahtar == "" {
		return time.Time{}, false, errors.New("maxmind hesap kimligi veya lisans anahtari yok")
	}
	ctx, iptal := context.WithTimeout(ctx, denetimZamanAsimi)
	defer iptal()

	istek, err := http.NewRequestWithContext(ctx, http.MethodHead, g.indirmeURL(), nil)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("istek olusturulamadi: %w", err)
	}
	istek.SetBasicAuth(g.HesapID, g.Anahtar)

	istemci := g.istemci
	if istemci == nil {
		istemci = http.DefaultClient
	}
	cevap, err := istemci.Do(istek)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("guncellik denetimi basarisiz: %w", err)
	}
	cevap.Body.Close()
	if cevap.StatusCode != http.StatusOK {
		return time.Time{}, false, fmt.Errorf("guncellik denetimi reddedildi: HTTP %d", cevap.StatusCode)
	}

	zaman, err = http.ParseTime(cevap.Header.Get("Last-Modified"))
	if err != nil {
		return time.Time{}, false, nil
	}
	return zaman, true, nil
}

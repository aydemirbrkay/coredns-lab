package querylog

import (
	"fmt"
	"os"
	"path/filepath"
)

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

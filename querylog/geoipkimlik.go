package querylog

import (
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

	degerler, ferr := envDosyasiOku(filepath.Join(corefileDir, geoipEnvDosyaAdi))
	if ferr != nil {
		// Dosya yoksa ya da okunamiyorsa: guncelleme kapali. Hata
		// dondurmuyoruz cunku bu beklenen bir kurulum bicimi.
		return "", "", nil
	}
	return degerler["MAXMIND_HESAP_ID"], degerler["MAXMIND_ANAHTAR"], nil
}

package querylog

// OpenObserve kimlik bilgisi okuma: iki katmanli.
//
//  1. OPENOBSERVE_KULLANICI / OPENOBSERVE_PAROLA ortam degiskenleri
//  2. Yoksa Corefile ile AYNI dizindeki openobserve.env dosyasi (KEY=VALUE)
//
// Ikinci katman M9 icin ZORUNLU: Windows servisleri *kullanici* ortam
// degiskenlerini devralmaz, yalnizca makine (sistem) seviyesindekileri
// gorur -- ve bir servis olarak calisirken kullanici oturumu hic yoktur.
//
// NEDEN MAKINE SEVIYESI ORTAM DEGISKENI DEGIL: `setx /M` ile yazilan
// sistem degiskenleri HKLM\SYSTEM\CurrentControlSet\Control\Session
// Manager\Environment altinda tutulur ve bu anahtar STANDART KULLANICILAR
// TARAFINDAN OKUNABILIR. Parolayi oraya koymak, K6'da "makinedeki her
// yerel hesap veritabanini okuyabiliyor" diye kapattigimiz acigin parola
// versiyonunu acardi -- az once sikilastirdigimizi geri gevsetmek olurdu.
// ACL'i daraltilmis bir dosya (openobserve.env; kurulum betigi izinlerini
// ayni adimda sikilastirir, bkz. Gorev 9b) ayni erisilebilirligi COK DAHA
// DAR bir okuyucu kumesiyle sagliyor. Bu yuzden ikinci katman DOSYA,
// makine seviyesi ortam degiskeni degil.
import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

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

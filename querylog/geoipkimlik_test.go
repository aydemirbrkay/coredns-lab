package querylog

import (
	"os"
	"path/filepath"
	"testing"
)

// GeoIP kimligi, OpenObserve kimligiyle AYNI iki katmanli deseni izler:
// ortam degiskenlerinin IKISI de doluysa onlar, aksi halde TAMAMEN dosya.
// Yarim bir ortam degiskeni sessizce dosyayla birlestirilmez.
func TestGeoipKimlikOkuOrtamDegiskenleriOncelikli(t *testing.T) {
	t.Setenv("MAXMIND_HESAP_ID", "111")
	t.Setenv("MAXMIND_ANAHTAR", "ortamdan")

	dizin := t.TempDir()
	yaz(t, filepath.Join(dizin, geoipEnvDosyaAdi),
		"MAXMIND_HESAP_ID=222\nMAXMIND_ANAHTAR=dosyadan\n")

	hesap, anahtar, err := geoipKimlikOku(dizin)
	if err != nil {
		t.Fatalf("geoipKimlikOku: %v", err)
	}
	if hesap != "111" || anahtar != "ortamdan" {
		t.Errorf("(%q, %q) -- ortam degiskenleri kazanmaliydi", hesap, anahtar)
	}
}

func TestGeoipKimlikOkuDosyadanOkur(t *testing.T) {
	t.Setenv("MAXMIND_HESAP_ID", "")
	t.Setenv("MAXMIND_ANAHTAR", "")

	dizin := t.TempDir()
	yaz(t, filepath.Join(dizin, geoipEnvDosyaAdi),
		"# yorum satiri\n\nMAXMIND_HESAP_ID = 1397586 \nMAXMIND_ANAHTAR=\"tirnakli-anahtar\"\n")

	hesap, anahtar, err := geoipKimlikOku(dizin)
	if err != nil {
		t.Fatalf("geoipKimlikOku: %v", err)
	}
	if hesap != "1397586" {
		t.Errorf("hesap = %q", hesap)
	}
	if anahtar != "tirnakli-anahtar" {
		t.Errorf("anahtar = %q -- tirnaklar soyulmaliydi", anahtar)
	}
}

// Kimlik yoksa bu bir HATA DEGIL: otomatik guncelleme kapali kalir,
// elle konulmus bir .mmdb ile GeoIP calismaya devam eder. Cagiran bunu
// ayirt edebilmeli, bu yuzden bos deger + nil hata donuyor.
func TestGeoipKimlikOkuYoksaHatasizBosDoner(t *testing.T) {
	t.Setenv("MAXMIND_HESAP_ID", "")
	t.Setenv("MAXMIND_ANAHTAR", "")

	hesap, anahtar, err := geoipKimlikOku(t.TempDir())
	if err != nil {
		t.Fatalf("kimlik yoklugu hata olmamali: %v", err)
	}
	if hesap != "" || anahtar != "" {
		t.Errorf("(%q, %q) -- ikisi de bos olmaliydi", hesap, anahtar)
	}
}

// PowerShell'in "Out-File"/">" yonlendirmesi VARSAYILAN olarak BOM'lu
// dosya uretir; BOM soyulmazsa ilk anahtar hicbir case ile eslesmeyip
// sessizce yok sayilir.
func TestGeoipKimlikOkuBomluDosyayiDogruAyristirir(t *testing.T) {
	t.Setenv("MAXMIND_HESAP_ID", "")
	t.Setenv("MAXMIND_ANAHTAR", "")

	dizin := t.TempDir()
	yaz(t, filepath.Join(dizin, geoipEnvDosyaAdi),
		"\uFEFFMAXMIND_HESAP_ID=1397586\nMAXMIND_ANAHTAR=abc\n")

	hesap, _, err := geoipKimlikOku(dizin)
	if err != nil {
		t.Fatalf("geoipKimlikOku: %v", err)
	}
	if hesap != "1397586" {
		t.Errorf("BOM soyulmadi, hesap = %q", hesap)
	}
}

func yaz(t *testing.T, yol, icerik string) {
	t.Helper()
	if err := os.WriteFile(yol, []byte(icerik), 0o600); err != nil {
		t.Fatalf("dosya yazilamadi: %v", err)
	}
}

// Dosya VAR ama okunamiyorsa (izin hatasi, bozuk) bu "kimlik yok" ile
// AYNI SEY DEGIL: birincisinde operatorun duzeltmesi gereken bir sorun
// var. Hatayi yutmak, guncellemenin neden calismadigini gorunmez kilardi.
func TestGeoipKimlikOkuIzinHatasiniBildirir(t *testing.T) {
	t.Setenv("MAXMIND_HESAP_ID", "")
	t.Setenv("MAXMIND_ANAHTAR", "")

	dizin := t.TempDir()
	// Dosya yerine DIZIN olustur: os.Open basarili olur ama okuma
	// "is a directory" hatasi verir -- izin hatasinin tasinabilir karsiligi.
	if err := os.Mkdir(filepath.Join(dizin, geoipEnvDosyaAdi), 0o700); err != nil {
		t.Fatal(err)
	}

	if _, _, err := geoipKimlikOku(dizin); err == nil {
		t.Error("okunamayan dosya icin hata beklenirdi")
	}
}

// Dosya HIC YOKSA hata degil: otomatik guncelleme kapali, elle konulmus
// mmdb ile calisilir. Bu beklenen bir kurulum bicimi.
func TestGeoipKimlikOkuDosyaYoksaHatasiz(t *testing.T) {
	t.Setenv("MAXMIND_HESAP_ID", "")
	t.Setenv("MAXMIND_ANAHTAR", "")

	hesap, anahtar, err := geoipKimlikOku(t.TempDir())
	if err != nil {
		t.Fatalf("dosya yoklugu hata olmamali: %v", err)
	}
	if hesap != "" || anahtar != "" {
		t.Errorf("(%q, %q) -- ikisi de bos olmaliydi", hesap, anahtar)
	}
}

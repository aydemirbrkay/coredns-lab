package querylog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKimlikOkuOrtamDegiskenleriOncelikli(t *testing.T) {
	t.Setenv("OPENOBSERVE_KULLANICI", "envuser")
	t.Setenv("OPENOBSERVE_PAROLA", "envpass")

	// Dosya HIC olmayan bir dizine isaret ediyor -- env degiskenleri
	// yeterliyse dosyaya hic bakilmamali.
	kullanici, parola, err := kimlikOku(filepath.Join(t.TempDir(), "olmayan-alt-dizin"))
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if kullanici != "envuser" || parola != "envpass" {
		t.Errorf("kullanici=%q parola=%q, ortam degiskenleri kullanilmadi", kullanici, parola)
	}
}

func TestKimlikOkuDosyadanOkur(t *testing.T) {
	t.Setenv("OPENOBSERVE_KULLANICI", "")
	t.Setenv("OPENOBSERVE_PAROLA", "")

	dizin := t.TempDir()
	icerik := "OPENOBSERVE_KULLANICI=admin\nOPENOBSERVE_PAROLA=gizli123\n"
	if err := os.WriteFile(filepath.Join(dizin, "openobserve.env"), []byte(icerik), 0o600); err != nil {
		t.Fatalf("dosya yazilamadi: %v", err)
	}

	kullanici, parola, err := kimlikOku(dizin)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if kullanici != "admin" || parola != "gizli123" {
		t.Errorf("kullanici=%q parola=%q, beklenen admin/gizli123", kullanici, parola)
	}
}

// Iki katmanin da dogru sirada oldugunu (once ortam, sonra dosya)
// dogrulayan test: SADECE bir ortam degiskeni set edilirse (digeri bos)
// katman TAMAMLANMAMIS sayilip dosyaya dusulmeli -- yarim kimlikle
// sessizce devam edilmemeli.
func TestKimlikOkuYariOrtamDegiskeniDosyayaDuser(t *testing.T) {
	t.Setenv("OPENOBSERVE_KULLANICI", "envuser")
	t.Setenv("OPENOBSERVE_PAROLA", "") // parola eksik

	dizin := t.TempDir()
	icerik := "OPENOBSERVE_KULLANICI=dosyauser\nOPENOBSERVE_PAROLA=dosyapass\n"
	if err := os.WriteFile(filepath.Join(dizin, "openobserve.env"), []byte(icerik), 0o600); err != nil {
		t.Fatalf("dosya yazilamadi: %v", err)
	}

	kullanici, parola, err := kimlikOku(dizin)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if kullanici != "dosyauser" || parola != "dosyapass" {
		t.Errorf("kullanici=%q parola=%q, yarim ortam degiskeni dosyaya dusmedi", kullanici, parola)
	}
}

func TestKimlikOkuDosyaAyristirmaDayanikli(t *testing.T) {
	t.Setenv("OPENOBSERVE_KULLANICI", "")
	t.Setenv("OPENOBSERVE_PAROLA", "")

	dizin := t.TempDir()
	icerik := strings.Join([]string{
		"# bu bir yorum satiri",
		"",
		"  OPENOBSERVE_KULLANICI = admin  ",
		`OPENOBSERVE_PAROLA="p=a=r=o=l=a"`,
		"BASKA_ANAHTAR=yoksayilmali",
	}, "\n")
	if err := os.WriteFile(filepath.Join(dizin, "openobserve.env"), []byte(icerik), 0o600); err != nil {
		t.Fatalf("dosya yazilamadi: %v", err)
	}

	kullanici, parola, err := kimlikOku(dizin)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if kullanici != "admin" {
		t.Errorf("kullanici = %q, beklenen \"admin\" (bosluklar kirpilmali)", kullanici)
	}
	if parola != "p=a=r=o=l=a" {
		t.Errorf("parola = %q, beklenen \"p=a=r=o=l=a\" (tirnak soyulmali, ilk '='den sonrasi korunmali)", parola)
	}
}

func TestKimlikOkuTekTirnakliDegerSoyulur(t *testing.T) {
	t.Setenv("OPENOBSERVE_KULLANICI", "")
	t.Setenv("OPENOBSERVE_PAROLA", "")

	dizin := t.TempDir()
	icerik := "OPENOBSERVE_KULLANICI='admin'\nOPENOBSERVE_PAROLA='tek tirnakli parola'\n"
	if err := os.WriteFile(filepath.Join(dizin, "openobserve.env"), []byte(icerik), 0o600); err != nil {
		t.Fatalf("dosya yazilamadi: %v", err)
	}

	kullanici, parola, err := kimlikOku(dizin)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if kullanici != "admin" || parola != "tek tirnakli parola" {
		t.Errorf("kullanici=%q parola=%q, tek tirnaklar soyulmedi", kullanici, parola)
	}
}

// PowerShell'in Out-File/> yonlendirmesi VARSAYILAN olarak BOM'lu (UTF-8
// BOM, EF BB BF) dosya uretir -- Gorev 9b'nin kurulum betigi openobserve.env
// dosyasini tam da bu sekilde yazacak. BOM soyulmezse ilk satirdaki anahtar
// BOM ile birlikte okunur, hicbir case ile eslesmez ve sessizce yok sayilir
// -- dosya gozle dogru gorunur ama sistem "kimlik yok" der.
func TestKimlikOkuBomluDosyayiDogruAyristirir(t *testing.T) {
	t.Setenv("OPENOBSERVE_KULLANICI", "")
	t.Setenv("OPENOBSERVE_PAROLA", "")

	dizin := t.TempDir()
	bom := "\xEF\xBB\xBF" // UTF-8 BOM, ham baytlar
	icerik := bom + "OPENOBSERVE_KULLANICI=admin\nOPENOBSERVE_PAROLA=gizli123\n"
	if err := os.WriteFile(filepath.Join(dizin, "openobserve.env"), []byte(icerik), 0o600); err != nil {
		t.Fatalf("dosya yazilamadi: %v", err)
	}

	kullanici, parola, err := kimlikOku(dizin)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if kullanici != "admin" || parola != "gizli123" {
		t.Errorf("kullanici=%q parola=%q, beklenen admin/gizli123 (BOM soyulmemis olabilir)", kullanici, parola)
	}
}

func TestKimlikOkuHicbirYerdeYoksaHataDoner(t *testing.T) {
	t.Setenv("OPENOBSERVE_KULLANICI", "")
	t.Setenv("OPENOBSERVE_PAROLA", "")

	_, _, err := kimlikOku(t.TempDir())
	if err == nil {
		t.Fatal("ne ortam degiskeni ne dosya varken hata beklenirdi")
	}
}

// Hata mesaji parolayi ASLA icermemeli -- loglarda gecmemesi gereken tek
// deger bu.
func TestKimlikOkuEksikAlanHataDonerParolaSizdirmaz(t *testing.T) {
	t.Setenv("OPENOBSERVE_KULLANICI", "")
	t.Setenv("OPENOBSERVE_PAROLA", "")

	dizin := t.TempDir()
	gizliParola := "cokGizliParola9x"
	icerik := "OPENOBSERVE_PAROLA=" + gizliParola + "\n" // kullanici eksik
	if err := os.WriteFile(filepath.Join(dizin, "openobserve.env"), []byte(icerik), 0o600); err != nil {
		t.Fatalf("dosya yazilamadi: %v", err)
	}

	kullanici, parola, err := kimlikOku(dizin)
	if err == nil {
		t.Fatal("kullanici eksikken hata beklenirdi")
	}
	if kullanici != "" || parola != "" {
		t.Errorf("hata durumunda kullanici/parola bos donmeliydi, aldi: %q/%q", kullanici, parola)
	}
	if strings.Contains(err.Error(), gizliParola) {
		t.Errorf("hata mesaji PAROLAYI SIZDIRIYOR: %v", err)
	}
}

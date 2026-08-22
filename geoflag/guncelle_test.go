package geoflag

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// tarGzYap, testler icin bellekte bir .tar.gz uretir.
func tarGzYap(t *testing.T, girisler map[string]string, dizinler []string) []byte {
	t.Helper()

	var ham bytes.Buffer
	gz := gzip.NewWriter(&ham)
	tw := tar.NewWriter(gz)

	for _, d := range dizinler {
		if err := tw.WriteHeader(&tar.Header{
			Name: d, Typeflag: tar.TypeDir, Mode: 0o755,
		}); err != nil {
			t.Fatalf("dizin basligi: %v", err)
		}
	}
	for ad, icerik := range girisler {
		if err := tw.WriteHeader(&tar.Header{
			Name: ad, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(icerik)),
		}); err != nil {
			t.Fatalf("dosya basligi: %v", err)
		}
		if _, err := tw.Write([]byte(icerik)); err != nil {
			t.Fatalf("dosya icerigi: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar kapatilamadi: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip kapatilamadi: %v", err)
	}
	return ham.Bytes()
}

// MaxMind arsivi, tarihli bir dizinin ICINDE .mmdb tasir:
// GeoLite2-Country_20260818/GeoLite2-Country.mmdb
// Dizin adi her hafta degistigi icin sabit yol aranamaz; uzantiya bakilir.
func TestMmdbCikarTarihliDizinIcindenBulur(t *testing.T) {
	ham := tarGzYap(t,
		map[string]string{
			"GeoLite2-Country_20260818/COPYRIGHT.txt":         "telif",
			"GeoLite2-Country_20260818/LICENSE.txt":           "lisans",
			"GeoLite2-Country_20260818/GeoLite2-Country.mmdb": "SAHTE-MMDB-ICERIGI",
		},
		[]string{"GeoLite2-Country_20260818/"},
	)

	got, err := mmdbCikar(bytes.NewReader(ham))
	if err != nil {
		t.Fatalf("mmdbCikar: %v", err)
	}
	if string(got) != "SAHTE-MMDB-ICERIGI" {
		t.Errorf("icerik = %q", got)
	}
}

func TestMmdbCikarMmdbYoksaHataDoner(t *testing.T) {
	ham := tarGzYap(t, map[string]string{
		"GeoLite2-Country_20260818/COPYRIGHT.txt": "telif",
	}, nil)

	if _, err := mmdbCikar(bytes.NewReader(ham)); err == nil {
		t.Fatal("mmdb yokken hata beklenirdi")
	}
}

// Bozuk indirme sessizce bos icerik olarak gecmemeli: bos bir dosya
// diske yazilirsa bir sonraki acilis GeoIP'yi tamamen devre disi birakir.
func TestMmdbCikarBozukGzipHataDoner(t *testing.T) {
	if _, err := mmdbCikar(strings.NewReader("bu gzip degil")); err == nil {
		t.Fatal("bozuk gzip'te hata beklenirdi")
	}
}

// Dizin girisinin adi .mmdb ile bitiyorsa (kotu niyetli ya da bozuk arsiv)
// icerik olarak alinmamali.
func TestMmdbCikarDizinGirisiniIcerikSanmaz(t *testing.T) {
	ham := tarGzYap(t,
		map[string]string{"GeoLite2-Country_20260818/GeoLite2-Country.mmdb": "GERCEK"},
		[]string{"tuzak.mmdb/"},
	)

	got, err := mmdbCikar(bytes.NewReader(ham))
	if err != nil {
		t.Fatalf("mmdbCikar: %v", err)
	}
	if string(got) != "GERCEK" {
		t.Errorf("dizin girisi icerik sanildi: %q", got)
	}
}

// ------------------------------------------------------------- indirme (HTTP)

func TestIndirTemelKimlikDogrulamasiGonderir(t *testing.T) {
	ham := tarGzYap(t, map[string]string{"X_20260818/X.mmdb": "VERI"}, nil)

	var gorulenKullanici, gorulenParola string
	var gorulenOk bool
	var gorulenYol string
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gorulenKullanici, gorulenParola, gorulenOk = r.BasicAuth()
		gorulenYol = r.URL.Path + "?" + r.URL.RawQuery
		_, _ = w.Write(ham)
	}))
	defer sunucu.Close()

	g := &Guncelleyici{HesapID: "1397586", Anahtar: "gizli-anahtar", adres: sunucu.URL}
	got, err := g.Indir(context.Background())
	if err != nil {
		t.Fatalf("Indir: %v", err)
	}
	if string(got) != "VERI" {
		t.Errorf("icerik = %q", got)
	}
	if !gorulenOk {
		t.Fatal("Basic Auth basligi gonderilmedi")
	}
	if gorulenKullanici != "1397586" || gorulenParola != "gizli-anahtar" {
		t.Errorf("kimlik = %q/%q", gorulenKullanici, gorulenParola)
	}
	if !strings.Contains(gorulenYol, "GeoLite2-Country") {
		t.Errorf("surum yolda yok: %q", gorulenYol)
	}
	if !strings.Contains(gorulenYol, "suffix=tar.gz") {
		t.Errorf("suffix parametresi yok: %q", gorulenYol)
	}
}

// Lisans anahtari bir SIR. Hata mesajlari loglara ve panele gidebilir;
// anahtarin oralara sizmasi kabul edilemez (bkz. querylog/kimlik.go'daki
// ayni ilke: "PAROLA ASLA LOGLANMAZ").
func TestIndirHatasiAnahtariSizdirmaz(t *testing.T) {
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("invalid license key"))
	}))
	defer sunucu.Close()

	const anahtar = "COK-GIZLI-ANAHTAR-123"
	g := &Guncelleyici{HesapID: "1397586", Anahtar: anahtar, adres: sunucu.URL}

	_, err := g.Indir(context.Background())
	if err == nil {
		t.Fatal("401'de hata beklenirdi")
	}
	if strings.Contains(err.Error(), anahtar) {
		t.Errorf("hata mesaji lisans anahtarini iceriyor: %v", err)
	}
	if !strings.Contains(err.Error(), "401") {
		t.Errorf("hata durum kodunu belirtmeli: %v", err)
	}
}

func TestIndirKimlikEksikseIstekAtmaz(t *testing.T) {
	var istekGeldi bool
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		istekGeldi = true
	}))
	defer sunucu.Close()

	g := &Guncelleyici{HesapID: "", Anahtar: "", adres: sunucu.URL}
	if _, err := g.Indir(context.Background()); err == nil {
		t.Fatal("kimlik yokken hata beklenirdi")
	}
	if istekGeldi {
		t.Error("kimlik yokken sunucuya istek atilmamaliydi")
	}
}

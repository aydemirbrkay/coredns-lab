package dnsfilter

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// Uyari sayfasi HANGI YOLDAN gelirse gelsin gosterilmeli: tarayici
// engellenen sitenin herhangi bir yolunu isteyebilir (/, /favicon.ico,
// /derin/bir/yol). 404 dondurmek kullaniciya bos bir sayfa gosterirdi.
func TestUyariSayfasiHerYoldaGosterilir(t *testing.T) {
	h := uyariSayfasi()

	for _, yol := range []string{"/", "/favicon.ico", "/a/b/c?x=1"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, yol, nil))

		if rec.Code != http.StatusOK {
			t.Errorf("%s icin kod = %d, 200 olmaliydi", yol, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "engellendi") {
			t.Errorf("%s icin sayfa engelleme metni icermiyor", yol)
		}
	}
}

// Sayfa, HTTPS sertifika uyarisini ACIKLAMALI. Bu, DNS tabanli her
// filtrenin (Pi-hole, Control D dahil) paylastigi mimari sinir: sinkhole
// sunucusu o alan adi icin gecerli bir sertifikaya sahip olamaz.
// Aciklanmazsa kullanici "virus mu kaptim" diye panige kapilir.
func TestUyariSayfasiSertifikaUyarisiniAciklar(t *testing.T) {
	rec := httptest.NewRecorder()
	uyariSayfasi().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	govde := rec.Body.String()
	for _, beklenen := range []string{"sertifika", "HTTPS"} {
		if !strings.Contains(govde, beklenen) {
			t.Errorf("sayfa %q gecmiyor", beklenen)
		}
	}
}

// Istenen host sayfada gorunmeli ki kullanici HANGI sitenin engellendigini
// bilsin. Ama KACISLANMIS olmali: host istemciden geliyor.
func TestUyariSayfasiHostuKacislar(t *testing.T) {
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Host = `<script>alert(1)</script>`
	uyariSayfasi().ServeHTTP(rec, r)

	govde := rec.Body.String()
	if strings.Contains(govde, "<script>") {
		t.Error("host kacislanmadan sayfaya konmus (XSS)")
	}
	if !strings.Contains(govde, "&lt;script&gt;") {
		t.Errorf("host sayfada hic gorunmuyor:\n%s", govde)
	}
}

// Onbellege ALINMAMALI: kural kaldirildiginda tarayici hala uyari
// sayfasini gosterirse kullanici "kaldirdim ama olmadi" der.
func TestUyariSayfasiOnbelleklenmez(t *testing.T) {
	rec := httptest.NewRecorder()
	uyariSayfasi().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("Cache-Control = %q, no-store icermeliydi", cc)
	}
}

func TestUyariSayfasiIcerikTipi(t *testing.T) {
	rec := httptest.NewRecorder()
	uyariSayfasi().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q", ct)
	}
	if !strings.Contains(ct(rec), "utf-8") {
		t.Errorf("karakter kumesi belirtilmemis: %q", ct(rec))
	}
}

func ct(rec *httptest.ResponseRecorder) string {
	return strings.ToLower(rec.Header().Get("Content-Type"))
}

// kendindenImzaliSertifikaUret gecerli bir IP SAN sertifikasi uretmeli --
// SAN olmadan (yalnizca CN) Go'nun tls istemcisi (ve modern tarayicilar)
// sertifikayi reddeder, TLS el sikismasi hic TAMAMLANMAZ.
func TestKendindenImzaliSertifikaIPSanIcerir(t *testing.T) {
	ip := net.ParseIP("127.0.0.1")
	der, anahtar, err := kendindenImzaliSertifikaUret(ip)
	if err != nil {
		t.Fatalf("sertifika uretilemedi: %v", err)
	}
	if anahtar == nil {
		t.Fatal("anahtar nil")
	}

	sertifika, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("uretilen sertifika cozumlenemedi: %v", err)
	}

	bulundu := false
	for _, san := range sertifika.IPAddresses {
		if san.Equal(ip) {
			bulundu = true
		}
	}
	if !bulundu {
		t.Errorf("sertifikanin IP SAN'i %v icermiyor: %v", ip, sertifika.IPAddresses)
	}
}

// uyariTLSSunucusuBaslatPort, gercek bir TLS el sikismasi tamamlayip ayni
// uyari sayfasini sunmali -- bu, HTTPS siteler icin yonlendirmenin
// tarayicida "baglantiya hic ulasilamiyor" yerine (tikla-gec gerektiren
// ama en azindan ULASILABILIR) bir sayfa gostermesini saglayan mekanizma.
func TestUyariTLSSunucusuBaslatElSikismayiTamamlar(t *testing.T) {
	ip := net.ParseIP("127.0.0.1")
	adres, kapat := uyariTLSSunucusuBaslatPort(ip, 0)
	defer kapat()
	if adres == "" {
		t.Fatal("TLS sunucusu baslatilamadi (adres bos)")
	}

	istemci := &http.Client{
		Transport: &http.Transport{
			// InsecureSkipVerify bilerek: sertifika kendinden imzali,
			// gercek bir tarayici da bunu "guvenilmez" sayar. Burada test
			// ettigimiz sey el sikismanin TAMAMLANDIGI ve dogru sayfanin
			// sunuldugu -- guven zinciri degil (o zaten test edilemez,
			// sertifika kasitli olarak hicbir CA'ya baglanmiyor).
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}

	_, port, _ := net.SplitHostPort(adres)
	portNo, _ := strconv.Atoi(port)
	yanit, err := istemci.Get(fmt.Sprintf("https://127.0.0.1:%d/", portNo))
	if err != nil {
		t.Fatalf("HTTPS istegi basarisiz (el sikisma tamamlanmadi): %v", err)
	}
	defer yanit.Body.Close()

	if yanit.StatusCode != http.StatusOK {
		t.Errorf("durum kodu = %d, 200 olmaliydi", yanit.StatusCode)
	}
	govde, _ := io.ReadAll(yanit.Body)
	if !strings.Contains(string(govde), "engellendi") {
		t.Errorf("TLS uzerinden sunulan sayfa beklenen icerigi tasimiyor:\n%s", govde)
	}
}

// Sertifika uretimi basarisiz olsa bile (bu testte gecerli bir IP verildigi
// icin normalde basarisiz olmaz, ama port cakismasi gibi baska bir
// baslatma hatasinda) uyariTLSSunucusuBaslatPort PANIKLEMEMELI, DNS'i
// dusurecek bir hataya yol acmamali -- yalnizca bos adres donmeli.
func TestUyariTLSSunucusuBaslatPortCakismasindaSessizceBasarisizOlur(t *testing.T) {
	ip := net.ParseIP("127.0.0.1")
	// Once bir port tut, sonra AYNI porta baglanmayi dene -- cakisma garanti.
	dinleyici, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("test dinleyicisi acilamadi: %v", err)
	}
	defer dinleyici.Close()
	_, portStr, _ := net.SplitHostPort(dinleyici.Addr().String())
	port, _ := strconv.Atoi(portStr)

	adres, kapat := uyariTLSSunucusuBaslatPort(ip, port)
	defer kapat()
	if adres != "" {
		t.Errorf("adres bos olmaliydi (port zaten kullanimda): %q", adres)
	}
}

// GRUP 6.3: acilista uyari_ip bu makineye GERCEKTEN ait mi diye
// dogrulama. Loopback HER ZAMAN bu makineye ait olmali -- her Windows/
// Linux/macOS kurulumunda 127.0.0.1 dinlenebilir bir arayuzdur.
func TestUyariIPMakineyeAitMiLoopbackHerZamanAittir(t *testing.T) {
	ait, err := uyariIPMakineyeAitMi(net.ParseIP("127.0.0.1"))
	if err != nil {
		t.Fatalf("uyariIPMakineyeAitMi: %v", err)
	}
	if !ait {
		t.Error("127.0.0.1 bu makineye ait sayilmadi")
	}
}

// TEST-NET-3 (RFC 5737): belgeleme icin ayrilmis, HICBIR gercek arayuze
// atanamayacak bir blok. Bu adres kesinlikle bu makineye ait DEGILDIR --
// yanlislikla "ait" denirse operator hicbir uyari gormeden uyari
// sayfasinin asla acilmayacagi bir adres yapilandirmis olurdu.
func TestUyariIPMakineyeAitMiYabanciAdresAitDegildir(t *testing.T) {
	ait, err := uyariIPMakineyeAitMi(net.ParseIP("203.0.113.123"))
	if err != nil {
		t.Fatalf("uyariIPMakineyeAitMi: %v", err)
	}
	if ait {
		t.Error("203.0.113.123 (RFC 5737 TEST-NET-3) bu makineye ait sayildi")
	}
}

// nil IP guvenli olmali (yapilandirilmamis "deny" durumu, setup.go zaten
// bu kontrolu bu adresle hic cagirmiyor ama savunma amacli).
func TestUyariIPMakineyeAitMiNilGuvenli(t *testing.T) {
	ait, err := uyariIPMakineyeAitMi(nil)
	if err != nil {
		t.Fatalf("uyariIPMakineyeAitMi: %v", err)
	}
	if ait {
		t.Error("nil IP 'ait' sayildi")
	}
}

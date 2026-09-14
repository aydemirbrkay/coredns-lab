package dnsfilter

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	_ "embed"
	"fmt"
	"html"
	"math/big"
	"net"
	"net/http"
	"time"
)

// --------------------------------------------------------------------
// sertifika.go
// --------------------------------------------------------------------

// kendindenImzaliSertifikaUret, uyari sunucusunun HTTPS (443) bacagi icin
// ANLIK, DISKE YAZILMAYAN bir self-signed sertifika uretir.
//
// NEDEN GECERLI BIR SERTIFIKA IMKANSIZ: sunucu, ENGELLENEN alan adinin
// (orn. kick.com) SNI'siyle aranan bir baglantiyi karsiliyor ama o alan
// adinin gercek sertifikasina sahip degil ve olamaz -- bu olsaydi tam bir
// MITM (araya girme) sistemi kurmak gerekirdi, cok daha agir ve guven
// acisindan hassas bir mimari degisiklik. Sertifika bu yuzden SUNUCUNUN
// KENDI kimligi icin (IP SAN) uretiliyor; tarayici HER TURLU "gecersiz
// sertifika" uyarisini gosterecek (hem CA guvenilmez hem alan adi
// eslesmiyor) -- ama en azindan TLS el sikismasi TAMAMLANIR ve tarayici
// "Advanced/Ileri duzey" ile devam edip uyari.html'i GOREBILIR. TLS
// dinleyicisi hic olmasaydi baglanti dogrudan reddedilir, kullanici
// hicbir mesaj gormeden "bu siteye ulasilamiyor" derdi -- uyari.html'deki
// sertifika notu ZATEN bu dinleyicinin var oldugunu varsayarak yazilmisti
// (bkz. dnsfilter/testler_test.go: TestUyariSayfasiSertifikaUyarisiniAciklar).
//
// KALICI DEGIL, HER BASLANGICTA YENIDEN URETILIR: kalicilik (openobserve.env
// gibi) surecler arasinda SABIT bir parmak izi gerektiren bir senaryoda
// deger katardi (kullanicinin sertifikayi cihazina KALICI GUVENILIR olarak
// eklemesi gibi). Burada oyle bir senaryo yok -- tarayici zaten HER
// SEFERINDE tikla-gec istiyor, sertifika kalici guvenilir kilinacak bir
// sey degil. Kalicilik eklememek dosya izinleri/rotasyon gibi ekstra
// karmasiklik gerektirmeden basitligi korur.
func kendindenImzaliSertifikaUret(ip net.IP) (der []byte, anahtar *ecdsa.PrivateKey, err error) {
	anahtar, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("anahtar uretilemedi: %w", err)
	}

	seri, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, nil, fmt.Errorf("seri numara uretilemedi: %w", err)
	}

	simdi := time.Now()
	sablon := &x509.Certificate{
		SerialNumber: seri,
		Subject:      pkix.Name{CommonName: "coredns-lab uyari sunucusu"},
		// NotBefore GECMISE alinmis: makine saati birkac dakika ileri/geri
		// sapmissa bile sertifika "henuz gecerli degil" hatasi vermesin.
		NotBefore:   simdi.Add(-1 * time.Hour),
		NotAfter:    simdi.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses: []net.IP{ip},
	}

	der, err = x509.CreateCertificate(rand.Reader, sablon, sablon, &anahtar.PublicKey, anahtar)
	if err != nil {
		return nil, nil, fmt.Errorf("sertifika olusturulamadi: %w", err)
	}
	return der, anahtar, nil
}

// --------------------------------------------------------------------
// uyari.go
// --------------------------------------------------------------------

// varsayilanUyariPort, uyari sayfasi sunucusunun (HTTP bacagi) portu.
//
// 80 BILEREK: tarayici engellenen siteye giderken port yazmaz. Baska bir
// port secilirse kullanici uyari sayfasini HIC goremez -- tarayici 80'e
// baglanmaya calisir ve "baglanti reddedildi" der.
const varsayilanUyariPort = 80

// uyariTLSPort, uyari sayfasinin HTTPS bacaginin portu. Bu, varsayilanUyariPort'un
// AKSINE YAPILANDIRILAMAZ: tarayicilar https:// istekleri icin HER ZAMAN
// 443'e baglanir, uyari_port ne olursa olsun -- HTTP'nin varsayilan olarak
// hep 80 kullanmasiyla ayni gerekce (yukaridaki nota bak).
const uyariTLSPort = 443

// uyariIPMakineyeAitMi, verilen adresin bu makinenin AG ARAYUZLERINDEN
// birine atanmis olup olmadigini soyler (Grup 6.3).
//
// NEDEN GEREKLI: uyari_ip yanlis yazilirsa (ornegin operator baska bir
// cihazin adresini kopyalarsa) net.Listen zaten basarisiz olur, ama o
// hata genel bir "cannot assign requested address" mesaji -- SORUNUN
// NE OLDUGUNU (adresin bu makineye ait olmadigini) SOYLEMEZ. Bu kontrol,
// bind DENEMEDEN ONCE ACIKCA soyleyen bir uyari uretebilmek icin var
// (bkz. setup.go).
//
// nil IP icin GUVENLI: false, nil doner -- "deny" hic yapilandirilmamis
// demektir, cagiran (setup.go) bu kontrolu zaten yalnizca uyari_ip
// VERILMISSE cagiriyor ama savunma amacli burada da kontrol edildi.
func uyariIPMakineyeAitMi(ip net.IP) (bool, error) {
	if ip == nil {
		return false, nil
	}

	adresler, err := net.InterfaceAddrs()
	if err != nil {
		return false, fmt.Errorf("ag arayuzleri okunamadi: %w", err)
	}
	for _, a := range adresler {
		ipNet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		if ipNet.IP.Equal(ip) {
			return true, nil
		}
	}
	return false, nil
}

// uyariSunucusuBaslat, "deny" aksiyonunun yonlendirdigi adreste uyari
// sayfasini sunar -- hem duz HTTP (80) hem HTTPS (443, kendinden imzali)
// bacagiyla. Ikisi de gerekli: tarayici http:// istekte 80'e, https://
// istekte 443'e baglanir; bugun sitelerin buyuk cogunlugu HTTPS-only
// oldugu icin yalnizca 80'i dinlemek "yonlendirilen siteye hic
// baglanamiyorum" gibi gorunen bir davranisa yol acar (bkz. bu dosyadaki sertifika bolumu
// dosyasindaki NEDEN GECERLI BIR SERTIFIKA IMKANSIZ notu).
//
// BASARISIZLIK DNS'I DURDURMAZ: port 80 doluysa (IIS, baska bir sunucu)
// ya da adres bu makineye ait degilse yalnizca uyari basilir. Engelleme
// calismaya devam eder; kullanici uyari sayfasi yerine bir baglanti
// hatasi gorur -- istenmeyen ama kabul edilebilir bir bozulma. HTTPS
// bacagi (443) AYRICA best-effort: 80 basariyla acildiktan sonra 443
// acilamazsa (izin, port dolu) yalnizca bir uyari loglanir, fonksiyon yine
// basariyla doner -- 443 olmadan da HTTP siteler ve DNS engelleme/
// yonlendirme calismaya devam eder.
func uyariSunucusuBaslat(ip net.IP, port int) (kapat func(), err error) {
	if ip == nil {
		return func() {}, nil // "deny" yapilandirilmamis; sunucu gereksiz
	}
	if port == 0 {
		port = varsayilanUyariPort
	}

	adres := net.JoinHostPort(ip.String(), fmt.Sprint(port))
	dinleyici, err := net.Listen("tcp", adres)
	if err != nil {
		return func() {}, fmt.Errorf("uyari sunucusu %s adresinde acilamadi: %w", adres, err)
	}

	sunucu := &http.Server{
		Handler: uyariSayfasi(),
		// Sayfa statik ve kucuk; uzun suren istekler bu sunucuda
		// beklenmiyor. Baslik zaman asimi yavas istemci saldirilarina
		// karsi (panel sunucusuyla ayni yaklasim).
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      10 * time.Second,
	}

	go func() {
		if err := sunucu.Serve(dinleyici); err != nil && err != http.ErrServerClosed {
			log.Errorf("uyari sunucusu durdu: %v", err)
		}
	}()
	log.Infof("uyari sayfasi acik: http://%s", adres)

	kapatTLS := uyariTLSSunucusuBaslat(ip)

	return func() {
		_ = sunucu.Close()
		kapatTLS()
	}, nil
}

// uyariTLSSunucusuBaslat, ayni uyari sayfasini HTTPS (443) uzerinden de
// sunar. Sertifika kendinden imzali ve surec basina uretilir (bkz.
// sertifika.go). Basarisizlik SESSIZCE (bir uyari loglanip) yutulur --
// bu, ana HTTP sunucusunun (uyariSunucusuBaslat) yaninda IKINCIL,
// "olsa iyi olur" bir katman.
func uyariTLSSunucusuBaslat(ip net.IP) (kapat func()) {
	_, kapat = uyariTLSSunucusuBaslatPort(ip, uyariTLSPort)
	return kapat
}

// uyariTLSSunucusuBaslatPort, uyariTLSSunucusuBaslat'in port PARAMETRELI
// hali. Ayri tutulma sebebi test edilebilirlik: gercek 443'u dinlemek
// (sabit uyariTLSPort) testlerde baska bir yerel servisle (IIS Express,
// baska bir gelistirme sunucusu) CAKISABILIR; testler bunun yerine 0
// (isletim sisteminin sectigi bos bir port) gecirip donen adresi kullanir.
func uyariTLSSunucusuBaslatPort(ip net.IP, port int) (adres string, kapat func()) {
	der, anahtar, err := kendindenImzaliSertifikaUret(ip)
	if err != nil {
		log.Warningf("uyari sayfasi icin TLS sertifikasi uretilemedi, HTTPS siteler icin uyari sayfasi GOSTERILEMEYECEK: %v", err)
		return "", func() {}
	}

	hedefAdres := net.JoinHostPort(ip.String(), fmt.Sprint(port))
	tlsAyari := &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: anahtar}},
	}
	dinleyici, err := tls.Listen("tcp", hedefAdres, tlsAyari)
	if err != nil {
		log.Warningf("uyari sayfasi TLS %s adresinde acilamadi, HTTPS siteler icin uyari sayfasi GOSTERILEMEYECEK: %v", hedefAdres, err)
		return "", func() {}
	}
	gercekAdres := dinleyici.Addr().String()

	sunucu := &http.Server{
		Handler:           uyariSayfasi(),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      10 * time.Second,
	}

	go func() {
		if err := sunucu.Serve(dinleyici); err != nil && err != http.ErrServerClosed {
			log.Errorf("uyari sayfasi TLS sunucusu durdu: %v", err)
		}
	}()
	log.Infof("uyari sayfasi (HTTPS, kendinden imzali -- tarayici guven uyarisi gosterecek) acik: https://%s", gercekAdres)

	return gercekAdres, func() { _ = sunucu.Close() }
}

// uyariSayfasi, engelleme sayfasini ureten islev.
//
// HER YOLA ayni sayfa: tarayici engellenen sitenin herhangi bir yolunu
// isteyebilir (/, /favicon.ico, derin yollar). 404 dondurmek kullaniciya
// bos bir sayfa gosterirdi.
func uyariSayfasi() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		// Onbellege ALINMAMALI: kural kaldirildiginda tarayici hala bu
		// sayfayi gosterirse kullanici "kaldirdim ama olmadi" der.
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
		w.Header().Set("X-Content-Type-Options", "nosniff")

		// Host ISTEMCIDEN geliyor: kacislanmadan sayfaya konursa XSS olur.
		istenen := html.EscapeString(r.Host)
		if istenen == "" {
			istenen = "bu site"
		}

		fmt.Fprintf(w, uyariSablonu, istenen)
	})
}

// uyariSablonu, sayfanin govdesi.
//
// AYRI DOSYADA (go:embed): kullaniciya gorunen metin duzgun Turkce
// karakter icermeli ama proje Go kaynaklarini ASCII tutuyor (bkz. commit
// f63a7d6). Panelin controlpanel/web icin verdigi karar aynen burada da
// gecerli -- arayuz metni varlik dosyasinda, kod ASCII.
//
// Stil de bu dosyada GOMULU: engellenen siteden gelen tarayici, ikinci
// bir istek yapmadan sayfayi tam gormeli.
//
//go:embed uyari.html
var uyariSablonu string

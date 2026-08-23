package dnsfilter

import (
	_ "embed"
	"fmt"
	"html"
	"net"
	"net/http"
	"time"
)

// varsayilanUyariPort, uyari sayfasi sunucusunun portu.
//
// 80 BILEREK: tarayici engellenen siteye giderken port yazmaz. Baska bir
// port secilirse kullanici uyari sayfasini HIC goremez -- tarayici 80'e
// baglanmaya calisir ve "baglanti reddedildi" der.
const varsayilanUyariPort = 80

// uyariSunucusuBaslat, "deny" aksiyonunun yonlendirdigi adreste uyari
// sayfasini sunar.
//
// BASARISIZLIK DNS'I DURDURMAZ: port 80 doluysa (IIS, baska bir sunucu)
// ya da adres bu makineye ait degilse yalnizca uyari basilir. Engelleme
// calismaya devam eder; kullanici uyari sayfasi yerine bir baglanti
// hatasi gorur -- istenmeyen ama kabul edilebilir bir bozulma.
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

	return func() { _ = sunucu.Close() }, nil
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

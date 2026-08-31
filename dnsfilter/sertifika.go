package dnsfilter

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	"net"
	"time"
)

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
// (bkz. dnsfilter/uyari_test.go: TestUyariSayfasiSertifikaUyarisiniAciklar).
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

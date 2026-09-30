// coredns-lab: CoreDNS'i kutuphane gibi kullanan DNS tabanli ag kontrol
// platformu. Bu dosya sadece iki is yapar: kendi eklentilerimizi yukler ve
// eklenti sirasina yerlestirir.
package main

import (
	"github.com/coredns/coredns/core/dnsserver"
	_ "github.com/coredns/coredns/core/plugin" // tum yerlesik eklentiler
	"github.com/coredns/coredns/coremain"

	// Alt cizgili import: tek amaci paketin init() fonksiyonunun calisip
	// plugin.Register'i tetiklemesi. Modul adiyla basladigi icin Go
	// internete cikmaz, .\sorgukaydi\ klasorune bakar.
	_ "github.com/aydemirbrkay/coredns-lab/kural"
	_ "github.com/aydemirbrkay/coredns-lab/sorgukaydi"
	_ "github.com/aydemirbrkay/coredns-lab/ulke"
	_ "github.com/aydemirbrkay/coredns-lab/webpanel"
)

// ourPlugins, kendi eklentilerimizin CoreDNS zincirindeki yeri. Anahtar:
// hangi yerlesik eklentiden ONCE eklenecegi -- sirayi Corefile degil
// dnsserver.Directives belirliyor.
//
// SIRALAMA KISITLARI (spec S2):
//  1. kural, cache'in USTUNDE -- altinda olsaydi onbellekten donen
//     izinli yanit filtreyi hic gormezdi.
//  2. kural, sorgukaydi'nin ALTINDA -- ustunde olsaydi engellenen sorgu
//     kayit yoluna hic girmezdi.
//  3. sorgukaydi, cache'in USTUNDE (mevcut) -- onbellekten donen
//     sorgular da loglansin diye.
//  4. ulke'nin ServeDNS'i yok; listede yalnizca Corefile direktifi olarak
//     taninsin diye var, zincirdeki yeri etkisiz.
var ourPlugins = map[string][]string{
	"cache": {"ulke", "sorgukaydi", "kural", "webpanel"},
}

func init() {
	out := make([]string, 0, len(dnsserver.Directives)+2)
	var bulundu bool
	for _, d := range dnsserver.Directives {
		if _, varmi := ourPlugins[d]; varmi {
			bulundu = true
		}
		out = append(out, ourPlugins[d]...)
		out = append(out, d)
	}

	// Bagli oldugumuz direktif upstream'de degisirse eklentilerimiz listeye
	// HIC girmez ve Corefile "unknown directive" ile reddedilir. Hata
	// mesaji gercek sebebe isaret etmedigi icin burada acikca soyluyoruz.
	if !bulundu {
		panic("coredns-lab: dnsserver.Directives icinde beklenen direktif yok " +
			"(CoreDNS surumu degismis olabilir); ourPlugins anahtarlarini guncelle")
	}

	dnsserver.Directives = out
}

func main() {
	coremain.Run()
}

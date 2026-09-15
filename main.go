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
	// internete cikmaz, .\canlipanel\ klasorune bakar.
	//
	// controlpanel/dnsfilter/querylog BURADA DEGIL: SQLite kaldirma
	// gecisinde (bkz. docs/superpowers/specs/2026-09-14-lmdb-gecis-design.md)
	// hala storage.Store'a bagli ve derlenmiyorlar. canlipanel bunlarin
	// hicbirine bagli degil -- yalnizca internal/katalogdepo (LMDB)
	// kullanir, engelleme/kural motoru YOK, yalnizca IZLER.
	_ "github.com/aydemirbrkay/coredns-lab/canlipanel"
)

// ourPlugins, kendi eklentilerimizin CoreDNS zincirindeki yeri.
// Anahtar: hangi yerlesik eklentiden ONCE eklenecegi.
//
// Corefile'daki satir sirasi eklenti sirasini belirlemez; gercek sira
// CoreDNS'in icindeki dnsserver.Directives listesinde sabittir. Kendi
// eklentimiz o listede olmadigi icin elle ekliyoruz.
//
// canlipanel neden cache'ten once: cache bir cevabi onbellekten
// dondurdugunde istegi asagi hic gondermez. canlipanel sonra gelseydi
// onbellekten karsilanan sorgulari hic gormezdik -- panelde "hepsi
// gozukecek" garantisi bozulurdu.
//
// (Normalde bunun icin CoreDNS'i fork'layip plugin.cfg duzenlemek ve make
// ile derlemek gerekir. Windows'ta make olmadigi icin init() yontemi.)
var ourPlugins = map[string][]string{
	"cache": {"canlipanel"},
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

	// Bagli oldugumuz direktif upstream'de yeniden adlandirilir veya
	// kaldirilirsa eklentilerimiz listeye HIC girmez; Corefile o zaman
	// "unknown directive 'querylog'" ile reddedilir ve CoreDNS baslamaz.
	// Hata mesaji gercek sebebe isaret etmedigi icin burada acikca soyluyoruz.
	if !bulundu {
		panic("coredns-lab: dnsserver.Directives icinde beklenen direktif yok " +
			"(CoreDNS surumu degismis olabilir); ourPlugins anahtarlarini guncelle")
	}

	dnsserver.Directives = out
}

func main() {
	coremain.Run()
}

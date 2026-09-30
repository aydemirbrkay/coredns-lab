package geoflag

// varsayilan, surec genelinde TEK cozumleyici. Sifir degeri kullanilabilir:
// okuyucusu yokken Lookup ("", false) doner -- GeoIP kurulmamis olsa bile
// DNS yolu calisir. ulke eklentisi Reload ile doldurur; sorgukaydi ve kural
// yalnizca okur (spec GeoIP S2.1).
var varsayilan CountryResolver

// Varsayilan, paylasilan cozumleyiciyi doner.
func Varsayilan() *CountryResolver { return &varsayilan }

// Yuklu, cozumleyicide gecerli bir veritabani olup olmadigini soyler.
// ulke eklentisi bunu "yerel dosya guncel ama yuklenemedi" durumunu
// ayirt etmek icin kullanir. nil alici guvenli.
func (cr *CountryResolver) Yuklu() bool {
	return cr != nil && cr.reader.Load() != nil
}

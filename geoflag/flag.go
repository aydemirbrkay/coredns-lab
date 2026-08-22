// Package geoflag, cozulen IP adresini ulke koduna ve bayrak emojisine
// cevirir.
//
// Neden ayri paket: querylog eklentisi DNS yolunda calisiyor ve oradaki
// altin kural "bloklama yok". GeoIP aramasi bellek-eslemeli (mmap) bir
// ikili arama agacinda gectigi icin disk I/O ve kilit gerektirmez --
// arama basina yuzlerce nanosaniye. Yine de sorumlulugu ayirmak, hem
// bagimsiz olculebilmesi (benchmark) hem de mmdb dosyasi hic yokken
// sessizce devre disi kalabilmesi icin onemli.
package geoflag

import "strings"

// bilinmeyenBayrak, ulke belirlenemediginde donen deger (beyaz bayrak).
// Panelde bos hucre yerine bunu gostermek "veri yok" ile "sorgu
// cozulemedi" ayrimini gorsel olarak korur.
const bilinmeyenBayrak = "\U0001F3F3\uFE0F"

// bayrakTabani, Unicode "Regional Indicator Symbol Letter A" kod noktasi.
// Iki bolgesel gosterge harfi yan yana geldiginde tarayici/isletim sistemi
// bunu tek bir bayrak olarak cizer.
const bayrakTabani = 0x1F1E6

// CountryToFlag, iki harfli ISO 3166-1 alpha-2 ulke kodunu bayrak
// emojisine cevirir. Buyuk/kucuk harf ve bastaki/sondaki bosluk onemsiz.
//
// Gecersiz her girdi bilinmeyenBayrak doner, ASLA panik atmaz. Bu bir
// kolaylik degil zorunluluk: MaxMind bos string, kita kodu ya da "A1"
// (anonim proxy) / "A2" (uydu saglayici) gibi ULKE OLMAYAN ozel kodlar
// dondurebilir. Bunlarin herhangi biri DNS yolunda panige donusseydi
// kayit tutma hatasi internet kesintisine donerdi.
func CountryToFlag(countryCode string) string {
	kod := strings.ToUpper(strings.TrimSpace(countryCode))

	// len BAYT sayar, rune degil. Bu BILEREK boyle: gecerli her alpha-2
	// kodu iki ASCII harftir, yani tam 2 bayttir. Cok baytli bir kod
	// noktasi ya bu uzunluk kontrolunden ya da asagidaki A-Z araligindan
	// elenir; iki katman da gecersiz girdiyi durdurur.
	if len(kod) != 2 {
		return bilinmeyenBayrak
	}

	ilk, ikinci := rune(kod[0]), rune(kod[1])
	if ilk < 'A' || ilk > 'Z' || ikinci < 'A' || ikinci > 'Z' {
		return bilinmeyenBayrak
	}

	return string([]rune{
		ilk - 'A' + bayrakTabani,
		ikinci - 'A' + bayrakTabani,
	})
}

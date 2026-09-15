// Package dnsref, DNS sorgu tipi (qtype) ve yanit kodu (rcode)
// kisaltmalarinin insan-okunur aciklamalarini tutar.
//
// SQLite'A BAGIMLI DEGIL -- bu STATIK veri, kullanici degistirmiyor,
// surum yukseltmesi disinda hic degismiyor. Eskiden storage paketinde
// (SQLite'in yerlesik oldugu paket) duruyordu; storage tamamen
// silinirken bu dosyanin SQLite ile hicbir ilgisi olmadigi icin
// buraya tasindi (bkz. commit gecmisi -- storage/referans.go).
package dnsref

// QType, DNS sorgu tipi kisaltmasindan (A, AAAA, HTTPS...) insan
// okunur aciklamaya eslenir.
var QType = map[string]string{
	"A":     "Tip 1 - alan adinin IPv4 adresi",
	"AAAA":  "Tip 28 - alan adinin IPv6 adresi",
	"HTTPS": "Tip 65 - baglanti oncesi yetenek sorgusu: HTTP/3 destegi, ECH yapilandirmasi, IP ipucu. A/AAAA kaydi tasimaz",
	"SVCB":  "Tip 64 - genel servis baglama kaydi. HTTPS bunun HTTP e ozel hali",
	"PTR":   "Tip 12 - ters cozumleme: IP adresinden isim",
	"CNAME": "Tip 5 - takma ad, baska bir isme yonlendirme",
	"NS":    "Tip 2 - alan adinin yetkili isim sunuculari",
	"SOA":   "Tip 6 - bolgenin yetki kaydi",
	"MX":    "Tip 15 - alan adinin posta sunuculari",
	"TXT":   "Tip 16 - serbest metin kaydi (SPF, dogrulama)",
	"SRV":   "Tip 33 - servis konumu: sunucu adi ve port",
	"CAA":   "Tip 257 - hangi sertifika otoritesi bu alan icin sertifika verebilir",
	"ANY":   "Tip 255 - elindeki tum kayitlar. Cogu sunucu artik reddeder",
}

// Rcode, DNS yanit kodu kisaltmasindan (NOERROR, NXDOMAIN...) insan
// okunur aciklamaya eslenir.
var Rcode = map[string]string{
	"NOERROR":  "Kod 0 - basarili. Cevap listesi bos olabilir (NODATA: isim var ama o tipte kayit yok)",
	"FORMERR":  "Kod 1 - sorgu bicimi bozuk, sunucu ayristiramadi",
	"SERVFAIL": "Kod 2 - cozumleme basarisiz. Bu projede sebebi genelde ust sunucu zaman asimi",
	"NXDOMAIN": "Kod 3 - boyle bir alan adi yok",
	"NOTIMP":   "Kod 4 - sunucu bu sorgu turunu desteklemiyor",
	"REFUSED":  "Kod 5 - sunucu cevaplamayi reddetti. Ileride engelleme karari bu kodla verilebilir",
	"YXDOMAIN": "Kod 6 - olmamasi gereken isim var (dinamik guncelleme)",
	"YXRRSET":  "Kod 7 - olmamasi gereken kayit kumesi var",
	"NXRRSET":  "Kod 8 - olmasi gereken kayit kumesi yok",
	"NOTAUTH":  "Kod 9 - sunucu bu bolge icin yetkili degil",
	"NOTZONE":  "Kod 10 - isim belirtilen bolgenin disinda",
}

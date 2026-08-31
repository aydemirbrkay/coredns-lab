// OpenObserve SQL uretimi.
//
// Neden elle kacis: _search ucu parametreli sorgu KABUL ETMIYOR, yalnizca
// duz SQL metni aliyor. Bu yuzden her kullanici girdisi sqlMetin'den
// gecmek ZORUNDA -- atlanan tek yer enjeksiyon acigidir. SQL parcalari
// (histogram()'un araligi gibi) beyaz listeden alinir.
package storage

import (
	"fmt"
	"strings"
	"time"
)

// sqlMetin, degeri tek tirnakli SQL sabitine cevirir.
//
// TEK TIRNAK VE TERS BOLU birlikte ikileniyor. Tek tirnak tek basina
// YETMEZ: alttaki ayristirici (DataFusion / sqlparser-rs) tek tirnakli
// literal icinde ters bolu kacisini onurlandiriyorsa "\'" dizisi
// literali KAPATIR ve kalan metin SQL'e donusur. "\' OR 1=1 --" gibi
// bir girdi WHERE'i "(kapsam AND ulke) OR TRUE" haline getirir; kapsami
// daraltilmis bir izleyici herkesin gecmisini gorurdu.
//
// Lehcenin ters boluyu gercekten kacis sayip saymadigi ONEMSIZ: ikilemek
// her iki durumda da dogru sonuc verir. Bedeli, alan adlarinda zaten hic
// gecmeyen bir karakterin iki katina cikmasi.
//
// NOT: LIKE kaliplarinin kacis karakteri bu yuzden ters bolu DEGIL '!'
// (bkz. likeKacis) -- ters bolu olsaydi buradaki ikileme kalibi bozardi.
func sqlMetin(v string) string {
	return "'" + sqlKacisi.Replace(v) + "'"
}

// sqlKacisi, ES ZAMANLI degistirme yapar: ardisik iki ReplaceAll
// birbirinin ciktisini yeniden isleyip bozabilirdi.
var sqlKacisi = strings.NewReplacer("'", "''", `\`, `\\`)

// sqlListe, adres listesini (a,b,c) bicimine cevirir.
func sqlListe(v []string) string {
	parcalar := make([]string, 0, len(v))
	for _, s := range v {
		parcalar = append(parcalar, sqlMetin(s))
	}
	return "(" + strings.Join(parcalar, ",") + ")"
}

// kosullar, ortak WHERE parcalarini uretir.
func kosullar(clientIP, decision, qnameLike string, only, gizli, exclude []string) []string {
	var w []string
	if clientIP != "" {
		w = append(w, "client_ip = "+sqlMetin(clientIP))
	}
	if decision != "" {
		w = append(w, "decision = "+sqlMetin(decision))
	}
	if qnameLike != "" {
		// likeKacis, LIKE kalibinda joker anlami tasiyan karakterleri kacislar.
		// Bu sayede kullanici "50%" aramasi tam metni bulur, her kaydi degil.
		w = append(w, "qname LIKE "+sqlMetin("%"+likeKacis(qnameLike)+"%")+" ESCAPE '!'")
	}
	// Kapsam ve gizleme SUNUCU tarafinda ekleniyor; istemciden gelen
	// parametre bunlari deldiremez.
	if len(only) > 0 {
		w = append(w, "client_ip IN "+sqlListe(only))
	}
	if len(gizli) > 0 {
		w = append(w, "client_ip NOT IN "+sqlListe(gizli))
	}
	if len(exclude) > 0 {
		w = append(w, "client_ip NOT IN "+sqlListe(exclude))
	}
	return w
}

func whereEkle(q string, w []string) string {
	if len(w) == 0 {
		return q
	}
	return q + " WHERE " + strings.Join(w, " AND ")
}

// kayitSorgusu, kayit listesi sorgusunu uretir.
func kayitSorgusu(f QueryFilter) string {
	q := `SELECT _timestamp, client_ip, qname, base_domain, qtype, rcode, ` +
		`answers, country_code, category, service, decision, rule_id, latency_ms FROM "dns_queries"`
	w := kosullar(f.ClientIP, f.Decision, f.QNameLike, f.OnlyIPs, f.GizliIPs, nil)

	// Ulke kosulu kosullar()'a DEGIL buraya eklendi: o fonksiyon yedi
	// cagirana ortak olan parcalari uretiyor ve ulke yalnizca kayit
	// listesini ilgilendiriyor. Yedinci konumsal parametre eklemek tum
	// cagiranlari kirletirdi.
	//
	// sqlMetin ZORUNLU: _search parametreli sorgu kabul etmiyor, deger
	// dogrudan SQL metnine gomuluyor (bkz. dosya basi yorumu).
	if f.Country != "" {
		w = append(w, "country_code = "+sqlMetin(strings.ToUpper(f.Country)))
	}

	q = whereEkle(q, w)
	return q + " ORDER BY _timestamp DESC"
}

// cihazSorgusu, cihaz basina sayim ve son gorulme.
//
// Isim BURADA YOK: device_names SQLite'ta duruyor ve birlestirme Go'da
// yapiliyor. Sebep degismedi -- isim kaydin degil cihazin ozelligi.
func cihazSorgusu(f DeviceFilter) string {
	q := `SELECT client_ip, count(*) AS adet, max(_timestamp) AS son ` +
		`FROM "dns_queries"`
	q = whereEkle(q, kosullar("", "", "", f.OnlyIPs, f.GizliIPs, f.ExcludeIPs))
	return q + " GROUP BY client_ip ORDER BY adet DESC"
}

// kovaBeyazListe, kovaSorgusu'nun kabul ettigi histogram araliklarinin TEK
// kaynagi -- panelin guncel pencere genislikleri. Paket seviyesinde tutulur
// (fonksiyon icinde degil) ki bucketFor/bucketEtiket'in (store.go) URETTIGI
// her deger BUNA karsi test edilebilsin: bkz. sorgu_test.go:
// TestBucketEtiketHerZamanBeyazlistede. Bu iki yer birbirinden BAGIMSIZ
// duplike bir liste tutsaydi, biri guncellenip digeri unutulunca test bunu
// yakalayamazdi -- ayni kaynagi paylasmalari sart.
var kovaBeyazListe = map[string]bool{
	"5m":  true,
	"15m": true,
	"1h":  true,
	"6h":  true,
}

// kovaSorgusu, zaman ekseni icin histogram sorgusu.
//
// Kova etiketi SQL parcasi, deger degil: histogram()'un araligi saat dilimi
// kodu ("5m" gibi). Beyaz liste ile sinirlanir; panel 5m, 15m, 1h, 6h
// kullanir. Kova etiketi METIN donuyor ("2026-08-20T08:15:00", saat dilimi
// yok) -- adim 0 olcumu. Cagiran UTC kabul edip yerele cevirecek.
func kovaSorgusu(f StatsFilter, kova string) string {
	if !kovaBeyazListe[kova] {
		// Bilinmeyen araligi sessiz kalmayip 1h varsayilan sec.
		kova = "1h"
	}
	q := fmt.Sprintf(
		`SELECT histogram(_timestamp, '%s') AS kova, count(*) AS adet FROM "dns_queries"`,
		kova)
	q = whereEkle(q, kosullar(f.ClientIP, "", "", f.OnlyIPs, f.GizliIPs, f.ExcludeIPs))
	return q + " GROUP BY kova ORDER BY kova"
}

// kovaZamani, histogram etiketini zamana cevirir.
func kovaZamani(etiket string) (time.Time, error) {
	return time.ParseInLocation("2006-01-02T15:04:05", etiket, time.UTC)
}

// patlamaYaricapiSorgusu, "bu kural neleri kapatacak" onizlemesi
// (OlasiEslesmeler) icin ADAY qname'leri (adet ile) getirir.
//
// Aday havuzu BILEREK GENIS tutulur: SQL tarafinda yalniz KABA bir LIKE
// filtresi var (hedef metni GECEN qname'ler). KESIN daraltma -- ozellikle
// "benzeri" modu icin PSL kimlik etiketi sinirlamasi -- SQL'in ifade
// edemeyecegi bir mantik oldugu icin Go tarafinda, OlasiEslesmeler
// icinde yapilir.
func patlamaYaricapiSorgusu(hedef string, gizli []string) string {
	q := `SELECT qname, count(*) AS adet FROM "dns_queries"`
	q = whereEkle(q, kosullar("", "", hedef, nil, gizli, nil))
	return q + " GROUP BY qname ORDER BY adet DESC"
}

// OpenObserve SQL uretimi.
//
// Neden elle kacis: _search ucu parametreli sorgu KABUL ETMIYOR, yalnizca
// duz SQL metni aliyor. Bu yuzden her kullanici girdisi sqlMetin'den
// gecmek ZORUNDA -- atlanan tek yer enjeksiyon acigidir.
package storage

import (
	"fmt"
	"strings"
	"time"
)

// sqlMetin, degeri tek tirnakli SQL sabitine cevirir ve icindeki tek
// tirnaklari ikiler.
func sqlMetin(v string) string {
	return "'" + strings.ReplaceAll(v, "'", "''") + "'"
}

// sqlListe, adres listesini (a,b,c) bicimine cevirir.
func sqlListe(v []string) string {
	parcalar := make([]string, 0, len(v))
	for _, s := range v {
		parcalar = append(parcalar, sqlMetin(s))
	}
	return "(" + strings.Join(parcalar, ",") + ")"
}

// kosullar, ortak WHERE parcalarini uretir.
func kosullar(clientIP, decision, qnameLike string, only, gizli []string) []string {
	var w []string
	if clientIP != "" {
		w = append(w, "client_ip = "+sqlMetin(clientIP))
	}
	if decision != "" {
		w = append(w, "decision = "+sqlMetin(decision))
	}
	if qnameLike != "" {
		w = append(w, "qname LIKE "+sqlMetin("%"+qnameLike+"%"))
	}
	// Kapsam ve gizleme SUNUCU tarafinda ekleniyor; istemciden gelen
	// parametre bunlari deldiremez.
	if len(only) > 0 {
		w = append(w, "client_ip IN "+sqlListe(only))
	}
	if len(gizli) > 0 {
		w = append(w, "client_ip NOT IN "+sqlListe(gizli))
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
		`answers, decision, rule_id, latency_ms FROM "dns_queries"`
	q = whereEkle(q, kosullar(f.ClientIP, f.Decision, f.QNameLike, f.OnlyIPs, f.GizliIPs))
	return q + " ORDER BY _timestamp DESC"
}

// cihazSorgusu, cihaz basina sayim ve son gorulme.
//
// Isim BURADA YOK: device_names SQLite'ta duruyor ve birlestirme Go'da
// yapiliyor. Sebep degismedi -- isim kaydin degil cihazin ozelligi.
func cihazSorgusu(f DeviceFilter) string {
	q := `SELECT client_ip, count(*) AS adet, max(_timestamp) AS son ` +
		`FROM "dns_queries"`
	var w []string
	if len(f.OnlyIPs) > 0 {
		w = append(w, "client_ip IN "+sqlListe(f.OnlyIPs))
	}
	if len(f.GizliIPs) > 0 {
		w = append(w, "client_ip NOT IN "+sqlListe(f.GizliIPs))
	}
	if len(f.ExcludeIPs) > 0 {
		w = append(w, "client_ip NOT IN "+sqlListe(f.ExcludeIPs))
	}
	q = whereEkle(q, w)
	return q + " GROUP BY client_ip ORDER BY adet DESC"
}

// kovaSorgusu, zaman ekseni icin histogram sorgusu.
//
// Kova etiketi METIN donuyor ("2026-08-20T08:15:00", saat dilimi yok) --
// adim 0 olcumu. Cagiran UTC kabul edip yerele cevirecek.
func kovaSorgusu(f StatsFilter, kova string) string {
	q := fmt.Sprintf(
		`SELECT histogram(_timestamp, '%s') AS kova, count(*) AS adet FROM "dns_queries"`,
		kova)
	var w []string
	if f.ClientIP != "" {
		w = append(w, "client_ip = "+sqlMetin(f.ClientIP))
	}
	if len(f.OnlyIPs) > 0 {
		w = append(w, "client_ip IN "+sqlListe(f.OnlyIPs))
	}
	if len(f.GizliIPs) > 0 {
		w = append(w, "client_ip NOT IN "+sqlListe(f.GizliIPs))
	}
	if len(f.ExcludeIPs) > 0 {
		w = append(w, "client_ip NOT IN "+sqlListe(f.ExcludeIPs))
	}
	q = whereEkle(q, w)
	return q + " GROUP BY kova ORDER BY kova"
}

// kovaZamani, histogram etiketini zamana cevirir.
func kovaZamani(etiket string) (time.Time, error) {
	return time.ParseInLocation("2006-01-02T15:04:05", etiket, time.UTC)
}

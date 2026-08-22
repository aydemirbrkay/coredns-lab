package storage

import (
	"strings"
	"testing"
	"time"
)

// SQL enjeksiyonu: OpenObserve'e parametreli sorgu gonderemiyoruz (API
// yalnizca duz SQL metni aliyor), bu yuzden kacis ELDE yapiliyor ve
// testi zorunlu.
func TestSqlMetinTekTirnagiKacislar(t *testing.T) {
	for girdi, bekle := range map[string]string{
		"normal":    "'normal'",
		"o'reilly":  "'o''reilly'",
		"a''b":      "'a''''b'",
		"; DROP --": "'; DROP --'",
	} {
		if got := sqlMetin(girdi); got != bekle {
			t.Errorf("sqlMetin(%q) = %q, beklenen %q", girdi, got, bekle)
		}
	}
}

func TestKayitSorgusuKapsamVeGizlemeEkler(t *testing.T) {
	f := QueryFilter{
		ClientIP:  "10.0.0.5",
		Decision:  "block",
		QNameLike: "insta",
		OnlyIPs:   []string{"10.0.0.5", "10.0.0.6"},
		GizliIPs:  []string{"10.0.0.9"},
		Limit:     50,
	}
	q := kayitSorgusu(f)

	for _, parca := range []string{
		"client_ip = '10.0.0.5'",
		"decision = 'block'",
		"qname LIKE '%insta%'",
		"client_ip IN ('10.0.0.5','10.0.0.6')",
		"client_ip NOT IN ('10.0.0.9')",
		"ORDER BY _timestamp DESC",
	} {
		if !strings.Contains(q, parca) {
			t.Errorf("sorguda %q yok:\n%s", parca, q)
		}
	}
}

func TestKayitSorgusuBosFiltredeKosulsuz(t *testing.T) {
	q := kayitSorgusu(QueryFilter{Limit: 10})
	if strings.Contains(q, "WHERE") {
		t.Errorf("bos filtrede WHERE olmamali:\n%s", q)
	}
}

func TestKovaSorgusuHistogramKullanir(t *testing.T) {
	q := kovaSorgusu(StatsFilter{Since: time.Unix(1000, 0)}, "5m")
	if !strings.Contains(q, "histogram(_timestamp, '5m')") {
		t.Errorf("histogram cagrisi yok:\n%s", q)
	}
	if !strings.Contains(q, "GROUP BY") {
		t.Errorf("GROUP BY yok:\n%s", q)
	}
}

// LIKE joker karakterleri (% ve _) kacislanmali; aksi takdirde
// kullanici "50%" ararsa her kaydi bulur.
func TestQNameAramasiJokerKarakterleriKacislanir(t *testing.T) {
	f := QueryFilter{
		QNameLike: "%test_",
		Limit:     10,
	}
	q := kayitSorgusu(f)

	// Kacis sonrasi, % ve _ literal karakterler olmali (tek tirnakli).
	// sqlMetin() etrafinda tirnak koyar, likeKacis() icindeki % ve _
	// kacislar. Kacis karakteri TERS BOLU DEGIL '!' -- sqlMetin artik ters
	// boluyu ikiledigi icin ikisi cakisirdi (bkz. likeKacis yorumu).
	if !strings.Contains(q, `'%!%test!_%'`) {
		t.Errorf("joker karakterleri kacislanmamis:\n%s", q)
	}
	if !strings.Contains(q, "ESCAPE '!'") {
		t.Errorf("ESCAPE cumlesi yok:\n%s", q)
	}
}

// cihazSorgusu uc IP filtresini de dogru eklemelidir.
func TestCihazSorgusuKapsamVeGizlemeEkler(t *testing.T) {
	f := DeviceFilter{
		OnlyIPs:    []string{"10.0.0.1", "10.0.0.2"},
		GizliIPs:   []string{"10.0.0.99"},
		ExcludeIPs: []string{"127.0.0.1"},
	}
	q := cihazSorgusu(f)

	for _, parca := range []string{
		"client_ip IN ('10.0.0.1','10.0.0.2')",
		"client_ip NOT IN ('10.0.0.99')",
		"client_ip NOT IN ('127.0.0.1')",
		"GROUP BY client_ip",
	} {
		if !strings.Contains(q, parca) {
			t.Errorf("sorguda %q yok:\n%s", parca, q)
		}
	}
}

// kovaSorgusu bilinmeyen aralikta varsayilan (1h) secmelidir.
func TestKovaSorgusuBeyazlisteKontrol(t *testing.T) {
	// Gecerli aralik
	q1 := kovaSorgusu(StatsFilter{Since: time.Unix(1000, 0)}, "5m")
	if !strings.Contains(q1, "histogram(_timestamp, '5m')") {
		t.Errorf("gecerli aralik kabul edilmedi: %s", q1)
	}

	// Bilinmeyen aralik -> 1h varsayilan
	q2 := kovaSorgusu(StatsFilter{Since: time.Unix(1000, 0)}, "invalid")
	if !strings.Contains(q2, "histogram(_timestamp, '1h')") {
		t.Errorf("bilinmeyen aralik 1h varsayilan olmaliydi: %s", q2)
	}
}

// bucketFor/bucketEtiket (store.go) BUGUN tam olarak kovaSorgusu'nun
// beyaz listesiyle (kovaBeyazListe) birebir eslesiyor -- ama bu eslesme
// KAZARA dogru, kilitleyen bir test yoktu. Eger biri ileride bucketFor'a
// yeni bir genislik eklerse (ya da beyazlisteyi daraltirsa) kovaSorgusu
// bunu SESSIZCE "1h" yedegine dusurur ve panelin histogrami operatore
// hicbir hata gorunmeden yanlis genislikte cizilir.
//
// Bu test bucketFor'un URETEBILECEGI HER genislik icin bucketEtiket'in
// donen etiketin GERCEKTEN kovaBeyazListe'de (kovaSorgusu'nun kullandigi
// TEK kaynak, sorgu.go) oldugunu dogruluyor. bucketFor dort dalli: <=1h,
// <=6h, <=24h, digerleri; her dalin sinirini ve icini sinayarak dordunu
// de kapsiyoruz.
func TestBucketEtiketHerZamanBeyazlistede(t *testing.T) {
	pencereler := []time.Duration{
		time.Minute,         // <=1h dali, ic
		time.Hour,           // <=1h dali, sinir
		3 * time.Hour,       // <=6h dali, ic
		6 * time.Hour,       // <=6h dali, sinir
		12 * time.Hour,      // <=24h dali, ic
		24 * time.Hour,      // <=24h dali, sinir
		48 * time.Hour,      // digerleri dali, ic
		30 * 24 * time.Hour, // digerleri dali, genis
	}
	for _, pencere := range pencereler {
		kova := bucketFor(pencere)
		etiket := bucketEtiket(kova)
		if !kovaBeyazListe[etiket] {
			t.Errorf("bucketFor(%s) = %s -> bucketEtiket = %q, kovaSorgusu'nun "+
				"beyaz listesinde YOK; kovaSorgusu bunu sessizce 1h'e dusurur",
				pencere, kova, etiket)
		}
	}
}

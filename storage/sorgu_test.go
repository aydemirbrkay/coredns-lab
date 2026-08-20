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

// LIKE joker karakterleri (% ve _) kaçışlanmalı; aksi takdirde
// kullanıcı "50%" ararsa her kaydı bulur.
func TestQNameAramasiJokerKarakterleriKacislanir(t *testing.T) {
	f := QueryFilter{
		QNameLike: "%test_",
		Limit:     10,
	}
	q := kayitSorgusu(f)

	// Kaçış sonrası, % ve _ literal karakterler olmalı (tek tırnaklı).
	// sqlMetin() etrafında tırnak koyar, likeKacis() içindeki % ve _ kaçışlar.
	if !strings.Contains(q, `'%\%test\_%'`) {
		t.Errorf("joker karakterleri kaçışlanmamış:\n%s", q)
	}
	if !strings.Contains(q, "ESCAPE '\\'") {
		t.Errorf("ESCAPE cümlesi yok:\n%s", q)
	}
}

// cihazSorgusu üç IP filtresini de doğru eklemelidir.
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

// kovaSorgusu bilinmeyen aralıkta varsayılan (1h) seçmelidir.
func TestKovaSorgusuBeyazlisteKontrol(t *testing.T) {
	// Geçerli aralık
	q1 := kovaSorgusu(StatsFilter{Since: time.Unix(1000, 0)}, "5m")
	if !strings.Contains(q1, "histogram(_timestamp, '5m')") {
		t.Errorf("geçerli aralık kabul edilmedi: %s", q1)
	}

	// Bilinmeyen aralık → 1h varsayılan
	q2 := kovaSorgusu(StatsFilter{Since: time.Unix(1000, 0)}, "invalid")
	if !strings.Contains(q2, "histogram(_timestamp, '1h')") {
		t.Errorf("bilinmeyen aralık 1h varsayılan olmalıydı: %s", q2)
	}
}

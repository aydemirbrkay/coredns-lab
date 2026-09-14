package main

import "testing"

func TestGecikmeleriOzetleBosDilimSifirDoner(t *testing.T) {
	got := gecikmeleriOzetle(nil)
	if got != (gecikmeOzeti{}) {
		t.Errorf("bos dilim = %+v, sifir deger olmaliydi", got)
	}
}

func TestGecikmeleriOzetleDogruHesaplar(t *testing.T) {
	// 1..100 ms, siralanmamis girdi -- fonksiyon KENDISI siralamali.
	girdi := make([]float64, 100)
	for i := range girdi {
		girdi[i] = float64(100 - i) // 100, 99, ..., 1 (ters sirali)
	}

	got := gecikmeleriOzetle(girdi)

	if got.Min != 1 {
		t.Errorf("Min = %v, 1 olmaliydi", got.Min)
	}
	if got.Maks != 100 {
		t.Errorf("Maks = %v, 100 olmaliydi", got.Maks)
	}
	if got.P50 <= got.Min || got.P50 >= got.Maks {
		t.Errorf("P50 = %v, Min ve Maks arasinda olmaliydi", got.P50)
	}
	if got.P99 < got.P95 {
		t.Errorf("P99 (%v) < P95 (%v), tersi beklenirdi", got.P99, got.P95)
	}
}

// gecikmeleriOzetle GIRDIYI DEGISTIRMEMELI -- cagiran kendi dilimini
// baska amacla kullanmaya devam edebilmeli.
func TestGecikmeleriOzetleGirdiyiDegistirmez(t *testing.T) {
	girdi := []float64{5, 3, 1, 4, 2}
	kopya := append([]float64(nil), girdi...)

	gecikmeleriOzetle(girdi)

	for i := range girdi {
		if girdi[i] != kopya[i] {
			t.Fatalf("girdi degisti: %v -> istenmedi", girdi)
		}
	}
}

func TestMetrikDegeriBulBasitDurum(t *testing.T) {
	govde := `# HELP go_gc_duration_seconds A summary of the pause duration of garbage collection cycles.
# TYPE go_gc_duration_seconds summary
go_gc_duration_seconds{quantile="0"} 0.0001
go_gc_duration_seconds_sum 1.2345
go_gc_duration_seconds_count 42
coredns_dns_requests_total{server="dns://:53"} 1000
`
	sum, ok := metrikDegeriBul(govde, "go_gc_duration_seconds_sum")
	if !ok || sum != 1.2345 {
		t.Errorf("sum = (%v, %v), (1.2345, true) olmaliydi", sum, ok)
	}
	count, ok := metrikDegeriBul(govde, "go_gc_duration_seconds_count")
	if !ok || count != 42 {
		t.Errorf("count = (%v, %v), (42, true) olmaliydi", count, ok)
	}
}

func TestMetrikDegeriBulBulunamayanMetrik(t *testing.T) {
	if _, ok := metrikDegeriBul("bos_govde 1\n", "yok_boyle_bir_metrik"); ok {
		t.Error("olmayan metrik bulundu")
	}
}

// ETIKETLI (quantile="0" gibi) satirlar ATLANMALI -- yalnizca ETIKETSIZ
// TOPLAM (_sum/_count) satirlari araniyor, tek bir quantile degeri
// yanlislikla toplam sanilmamali.
func TestMetrikDegeriBulEtiketliSatiriAtlar(t *testing.T) {
	govde := `go_gc_duration_seconds{quantile="0.5"} 99.9
go_gc_duration_seconds_sum 0.5
`
	got, ok := metrikDegeriBul(govde, "go_gc_duration_seconds_sum")
	if !ok || got != 0.5 {
		t.Errorf("got = (%v, %v), (0.5, true) olmaliydi (etiketli satir karismis olabilir)", got, ok)
	}
}

func TestJsonSayiAlaniBulBasitDurum(t *testing.T) {
	govde := `{"kayit":{"yazilan":100,"dusen":7,"basarisiz":0}}`
	got, ok := jsonSayiAlaniBul(govde, `"dusen":`)
	if !ok || got != 7 {
		t.Errorf("got = (%v, %v), (7, true) olmaliydi", got, ok)
	}
}

func TestJsonSayiAlaniBulBulunamayanAlan(t *testing.T) {
	if _, ok := jsonSayiAlaniBul(`{"x":1}`, `"yok":`); ok {
		t.Error("olmayan alan bulundu")
	}
}

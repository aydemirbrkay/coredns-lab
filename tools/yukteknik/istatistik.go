package main

import (
	"sort"
	"strconv"
	"strings"
)

// gecikmeOzeti, bir yuk testi turunda toplanan gecikme olculerinin ozeti.
type gecikmeOzeti struct {
	Min, P50, P95, P99, Maks float64
}

// gecikmeleriOzetle, ham (siralanmamis) milisaniye gecikme dilimini
// dnsprobe (tools/dnsprobe) ile AYNI yuzdelik tanimiyla ozetler -- iki
// aracin farkli yontemler kullanmasi karsilastirilamaz sayilar uretirdi.
//
// GIRDIYI DEGISTIRMEZ: kendi kopyasini siralar.
func gecikmeleriOzetle(gecikmelerMs []float64) gecikmeOzeti {
	if len(gecikmelerMs) == 0 {
		return gecikmeOzeti{}
	}
	sirali := append([]float64(nil), gecikmelerMs...)
	sort.Float64s(sirali)
	return gecikmeOzeti{
		Min:  sirali[0],
		P50:  yuzdelik(sirali, 50),
		P95:  yuzdelik(sirali, 95),
		P99:  yuzdelik(sirali, 99),
		Maks: sirali[len(sirali)-1],
	}
}

// yuzdelik, SIRALI bir dilimdeki p. yuzdelik degeri doner.
func yuzdelik(sirali []float64, p int) float64 {
	if len(sirali) == 0 {
		return 0
	}
	i := p * len(sirali) / 100
	if i >= len(sirali) {
		i = len(sirali) - 1
	}
	return sirali[i]
}

// metrikDegeriBul, Prometheus metin bicimindeki govdede TAM OLARAK
// verilen ad ile baslayan (ETIKETSIZ) satiri arayip degerini doner.
//
// TAM BIR PROMETHEUS AYRISTIRICI DEGIL -- yalnizca Go runtime'in
// standart iki sayacini (go_gc_duration_seconds_sum/count) okumak icin
// yeterli; harici bir istemci kutuphanesi gerektirmiyor. ETIKETLI
// satirlar ("ad{quantile=...} deger") BILEREK atlaniyor: alan sayisi
// TAM 2 olmayan (metrik_adi + deger, aralarinda etiket bloğu YOK)
// satirlar eslesmiyor.
func metrikDegeriBul(govde, ad string) (float64, bool) {
	for _, satir := range strings.Split(govde, "\n") {
		satir = strings.TrimSpace(satir)
		if satir == "" || strings.HasPrefix(satir, "#") {
			continue
		}
		alanlar := strings.Fields(satir)
		if len(alanlar) != 2 || alanlar[0] != ad {
			continue
		}
		v, err := strconv.ParseFloat(alanlar[1], 64)
		if err != nil {
			continue
		}
		return v, true
	}
	return 0, false
}

// jsonSayiAlaniBul, govde icinde anahtar (orn. `"dusen":`) DIZESINDEN
// hemen sonra gelen sayisal degeri okur.
//
// TAM BIR JSON AYRISTIRICI DEGIL -- /api/health'in duz (ic ice olmayan
// tirnak/kacis karakteri icermeyen) sayi alanlarini okumak icin yeterli;
// bu arac icin ayrica bir JSON kutuphanesi ithal etmeye deger DEGIL.
func jsonSayiAlaniBul(govde, anahtar string) (float64, bool) {
	i := strings.Index(govde, anahtar)
	if i < 0 {
		return 0, false
	}
	kalan := govde[i+len(anahtar):]
	son := strings.IndexAny(kalan, ",}")
	if son < 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(kalan[:son]), 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

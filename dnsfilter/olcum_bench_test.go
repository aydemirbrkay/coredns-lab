package dnsfilter

import (
	"testing"

	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// bkz. docs/2026-09-10-yuk-bellek-dogruluk-test-plani.md Bolum 3. Bolum
// 2 SADECE insa/restart suresini olcuyor; burada TEK bir sorgunun
// milyonlarca kayitli trie'de kac surede eslestigi (hem hit hem miss
// icin) ve trie/karar katmaninin saniyede kac sorguya cevap verebildigi
// olculur. domainmatch/trie.go'nun "arama suresi N'den bagimsiz, yalnizca
// etiket sayisina bagli" iddiasi bu benchmark'larla kanitlanir/curutulur.

// olcekliDurumKur, GirdiUret (bellek_test.go) ile n adet GERCEKCI domain
// uretip GERCEK kurallariYukle yolundan bir FiltreDurumu insa eder ve
// uretilen kumenin TAM ORTASINDAKI (kesin var olan) domain'i "hit" hedefi
// olarak doner.
func olcekliDurumKur(tb testing.TB, n int) (*FiltreDurumu, string) {
	store := state.Store()
	if store == nil {
		tb.Fatal("state.Store() nil -- TestMain state.Init yapmadi mi?")
	}
	girdiler := GirdiUret(n)
	if err := store.KategoriYaz(girdiler, storage.KaynakElle); err != nil {
		tb.Fatalf("KategoriYaz basarisiz: %v", err)
	}
	f := &DNSFilter{}
	kurallariYukle(f)
	return f.suankiDurum(), girdiler[n/2].Domain
}

// benchmarkTrieBul, ESLESEN tek bir sorgunun suresini olcer. ns/op,
// 100Bin/1M/5M arasinda SABIT kalmali; kalmiyorsa domainmatch'te
// beklenmeyen bir O(N) davranisi var demektir (bug).
func benchmarkTrieBul(b *testing.B, n int) {
	d, hedef := olcekliDurumKur(b, n)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.Siniflandirmalar.Bul(hedef)
	}
}

func BenchmarkTrieBul_100Bin(b *testing.B)  { benchmarkTrieBul(b, 100_000) }
func BenchmarkTrieBul_1Milyon(b *testing.B) { benchmarkTrieBul(b, 1_000_000) }
func BenchmarkTrieBul_5Milyon(b *testing.B) { benchmarkTrieBul(b, 5_000_000) }

// benchmarkKararKapasitesi, GERCEK karar yolunu (Siniflandirmalar.Bul +
// cozumle -- ServeDNS'in kullandigi AYNI iki adim) COK GOROUTINE'DEN
// paralel cagirarak saf katmanin saniyede kac karar uretebildigini olcer.
func benchmarkKararKapasitesi(b *testing.B, n int) {
	d, hedef := olcekliDurumKur(b, n)
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			sinif, _ := d.Siniflandirmalar.Bul(hedef)
			d.cozumle(hedef, sinif, "")
		}
	})
}

func BenchmarkKararKapasitesi_1Milyon(b *testing.B) { benchmarkKararKapasitesi(b, 1_000_000) }
func BenchmarkKararKapasitesi_5Milyon(b *testing.B) { benchmarkKararKapasitesi(b, 5_000_000) }

// ---------------------------------------------------------- 3b: miss yollari
//
// 3a var olan bir domain'i ariyor. Uretimde sorgularin ezici cogunlugu
// listede yok -- iki ayri miss senaryosu var ve maliyetleri farkli olabilir.

// benchmarkTrieBulYuzeyselMiss, ILK etikette kopan miss: sorgunun TLD'si
// bile agacta yok (GirdiUret yalnizca com/net/org/io/co/info/xyz/shop/
// tr/de/ru/co.uk uretiyor -- bkz. bellek_test.go tldHavuzu). Uretimdeki
// en yaygin durum.
func benchmarkTrieBulYuzeyselMiss(b *testing.B, n int) {
	d, _ := olcekliDurumKur(b, n)
	const hedef = "hicbir-listede-yok.ornek-alan-adi.bulunamaz-tld"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.Siniflandirmalar.Bul(hedef)
	}
}

// benchmarkTrieBulDerinMiss, ORTAK SONEKI PAYLASAN ama kayitli OLMAYAN
// sorgu -- yuruyus agacin ICINE girip (com -> bellek-olcum -> grp0) sonra
// basarisiz olur. EN KOTU miss. "grp0" HER n icin GARANTI var: GirdiUret
// grupSayisi = n/50+1 ve i%grupSayisi tum kalanlari (0 dahil) kapsar.
func benchmarkTrieBulDerinMiss(b *testing.B, n int) {
	d, _ := olcekliDurumKur(b, n)
	const hedef = "hicbir-boyle-bir-kayit-yok.grp0.bellek-olcum.com"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.Siniflandirmalar.Bul(hedef)
	}
}

func BenchmarkTrieBulYuzeyselMiss_1Milyon(b *testing.B) { benchmarkTrieBulYuzeyselMiss(b, 1_000_000) }
func BenchmarkTrieBulYuzeyselMiss_5Milyon(b *testing.B) { benchmarkTrieBulYuzeyselMiss(b, 5_000_000) }
func BenchmarkTrieBulDerinMiss_1Milyon(b *testing.B)    { benchmarkTrieBulDerinMiss(b, 1_000_000) }
func BenchmarkTrieBulDerinMiss_5Milyon(b *testing.B)    { benchmarkTrieBulDerinMiss(b, 5_000_000) }

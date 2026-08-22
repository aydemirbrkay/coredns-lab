package geoflag

import (
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// testMmdbYolu, MaxMind'in RESMI TEST FIXTURE'ini doner.
//
// Neden fixture: gercek GeoLite2-Country.mmdb depoya commit EDILMIYOR
// (~9 MB, MaxMind lisansina tabi, haftalik degisiyor). Testler yalnizca
// ona baglansaydi CI'da (windows-latest, dosya yok) sessizce ATLANIRLARDI
// -- ozellikle es zamanlilik ve nil guvenligi testleri, yani tam da
// otomatik kosmasi en kritik olanlar.
//
// Fixture github.com/maxmind/MaxMind-DB deposundan, Apache-2.0 lisansli,
// ~19 KB. Icerdigi adresler: 81.2.69.142 -> GB, 89.160.20.112 -> SE,
// 2a02:d900::1 -> SE.
func testMmdbYolu(t *testing.T) string {
	t.Helper()
	return filepath.Join("testdata", "GeoIP2-Country-Test.mmdb")
}

// gercekMmdbYolu, GERCEK GeoLite2 veritabanini arar; yoksa test atlanir.
// Yalnizca "gercek dunya verisi dogru mu" iddialari icin -- yapisal
// davranis testleri fixture ile kosuyor.
func gercekMmdbYolu(t *testing.T) string {
	t.Helper()
	yol := filepath.Join("..", "GeoLite2-Country.mmdb")
	if _, err := os.Stat(yol); err != nil {
		t.Skipf("gercek GeoLite2-Country.mmdb yok (%s); yapisal testler fixture ile zaten kosuyor", yol)
	}
	return yol
}

func testVeri(t *testing.T) []byte {
	t.Helper()
	veri, err := os.ReadFile(testMmdbYolu(t))
	if err != nil {
		t.Fatalf("mmdb okunamadi: %v", err)
	}
	return veri
}

func TestLookupBilinenAdresleriCozer(t *testing.T) {
	cr, err := NewCountryResolver(testMmdbYolu(t))
	if err != nil {
		t.Fatalf("NewCountryResolver: %v", err)
	}
	defer cr.Close()

	testler := []struct {
		ad  string
		ip  string
		kod string
	}{
		{"birlesik krallik", "81.2.69.142", "GB"},
		{"isvec", "89.160.20.112", "SE"},
		{"isvec ipv6", "2a02:d900::1", "SE"},
	}

	for _, tc := range testler {
		t.Run(tc.ad, func(t *testing.T) {
			kod, ok := cr.Lookup(netip.MustParseAddr(tc.ip))
			if !ok {
				t.Fatalf("%s cozulemedi", tc.ip)
			}
			if kod != tc.kod {
				t.Errorf("%s -> %q, beklenen %q", tc.ip, kod, tc.kod)
			}
			if bayrak := CountryToFlag(kod); bayrak == bilinmeyenBayrak {
				t.Errorf("%s icin bayrak uretilemedi (kod %q)", tc.ip, kod)
			}
		})
	}
}

// Ozel/yerel adresler GeoLite2'de YOK. Bunlar hata degil, "ulke yok"
// durumu -- panelde bos bayrak gorunmeli, kayit yolu bozulmamali.
func TestLookupOzelAdresteBulunamaz(t *testing.T) {
	cr, err := NewCountryResolver(testMmdbYolu(t))
	if err != nil {
		t.Fatalf("NewCountryResolver: %v", err)
	}
	defer cr.Close()

	for _, ip := range []string{"127.0.0.1", "192.168.1.50", "10.0.0.1", "::1"} {
		if kod, ok := cr.Lookup(netip.MustParseAddr(ip)); ok {
			t.Errorf("%s icin ulke donmemeliydi, donen: %q", ip, kod)
		}
	}
}

// DNS yolunda cagriliyor: GeoIP hic kurulmamis olsa bile ASLA panik
// atmamali. Kayit tutma hatasi internet kesintisine donusmemeli.
func TestLookupNilVeBosResolverGuvenli(t *testing.T) {
	var nilCr *CountryResolver
	if kod, ok := nilCr.Lookup(netip.MustParseAddr("8.8.8.8")); ok || kod != "" {
		t.Errorf("nil resolver: (%q, %v)", kod, ok)
	}
	if err := nilCr.Close(); err != nil {
		t.Errorf("nil Close: %v", err)
	}

	bos := &CountryResolver{}
	if kod, ok := bos.Lookup(netip.MustParseAddr("8.8.8.8")); ok || kod != "" {
		t.Errorf("okuyucusuz resolver: (%q, %v)", kod, ok)
	}
}

func TestNewCountryResolverOlmayanDosyaHataDoner(t *testing.T) {
	if _, err := NewCountryResolver(filepath.Join(t.TempDir(), "yok.mmdb")); err == nil {
		t.Fatal("olmayan dosyada hata beklenirdi")
	}
}

func TestNewCountryResolverBozukVeriHataDoner(t *testing.T) {
	yol := filepath.Join(t.TempDir(), "bozuk.mmdb")
	if err := os.WriteFile(yol, []byte("bu bir mmdb degil"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewCountryResolver(yol); err == nil {
		t.Fatal("bozuk veride hata beklenirdi")
	}
}

func TestReloadYeniVeriyiDevreyeAlir(t *testing.T) {
	veri := testVeri(t)

	cr, err := NewCountryResolver(testMmdbYolu(t))
	if err != nil {
		t.Fatalf("NewCountryResolver: %v", err)
	}
	defer cr.Close()

	if err := cr.Reload(veri); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	kod, ok := cr.Lookup(netip.MustParseAddr("81.2.69.142"))
	if !ok || kod != "GB" {
		t.Errorf("reload sonrasi arama bozuldu: (%q, %v)", kod, ok)
	}
}

// Haftalik guncelleme bozuk bir dosya indirirse CALISAN kurulum
// bozulmamali: eski veritabani devrede kalmali.
func TestReloadBozukVeridaEskiVeritabaniKorunur(t *testing.T) {
	cr, err := NewCountryResolver(testMmdbYolu(t))
	if err != nil {
		t.Fatalf("NewCountryResolver: %v", err)
	}
	defer cr.Close()

	if err := cr.Reload([]byte("bozuk indirme")); err == nil {
		t.Fatal("bozuk veride hata beklenirdi")
	}

	kod, ok := cr.Lookup(netip.MustParseAddr("81.2.69.142"))
	if !ok || kod != "GB" {
		t.Errorf("bozuk reload calisan veritabanini bozdu: (%q, %v)", kod, ok)
	}
}

// Plan, GeoIP aramasinin 100k+ QPS senaryosunda darbogaz OLMADIGINI
// dogrulamayi sart kosuyor. Bu olcum tek aramanin maliyetini verir;
// uctan uca DNS olcumu ayrica tools/dnsprobe ile yapiliyor.
func BenchmarkLookup(b *testing.B) {
	// Olcum GERCEK veritabaniyla anlamli: fixture 19 KB, gercek dosya
	// ~9 MB ve agac derinligi cok farkli.
	yol := filepath.Join("..", "GeoLite2-Country.mmdb")
	if _, err := os.Stat(yol); err != nil {
		b.Skipf("gercek GeoLite2-Country.mmdb yok (%s); olcum atlandi", yol)
	}
	cr, err := NewCountryResolver(yol)
	if err != nil {
		b.Fatalf("NewCountryResolver: %v", err)
	}
	defer cr.Close()

	// Karisik kume: IPv4, IPv6 ve GeoLite2'de ULKESI OLMAYAN bir adres
	// (1.1.1.1 anycast oldugu icin kayitsiz). Bulunamayan durum gercek
	// trafikte siradan; olcumun disinda birakmak maliyeti iyimser
	// gosterirdi.
	adresler := []netip.Addr{
		netip.MustParseAddr("8.8.8.8"),
		netip.MustParseAddr("1.1.1.1"),
		netip.MustParseAddr("140.82.121.3"),
		netip.MustParseAddr("2001:4860:4860::8888"),
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cr.Lookup(adresler[i%len(adresler)])
	}
}

// Es zamanli arama: gercek yukte birden fazla DNS goroutine'i ayni
// cozumleyiciyi paylasir. Kilit olmadigi icin olceklenmeli.
func BenchmarkLookupParalel(b *testing.B) {
	// Olcum GERCEK veritabaniyla anlamli: fixture 19 KB, gercek dosya
	// ~9 MB ve agac derinligi cok farkli.
	yol := filepath.Join("..", "GeoLite2-Country.mmdb")
	if _, err := os.Stat(yol); err != nil {
		b.Skipf("gercek GeoLite2-Country.mmdb yok (%s); olcum atlandi", yol)
	}
	cr, err := NewCountryResolver(yol)
	if err != nil {
		b.Fatalf("NewCountryResolver: %v", err)
	}
	defer cr.Close()

	ip := netip.MustParseAddr("8.8.8.8")
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			cr.Lookup(ip)
		}
	})
}

// Haftalik guncelleme, DNS yolu arama yaparken devreye giriyor. Reload
// eski okuyucuyu Close ederse, o an surmekte olan bir Lookup serbest
// birakilmis alanlara erisir -- bellek guvenligi ihlali.
//
// maxminddb'nin kendi dokumani acik: "Close must not be called
// concurrently with other Reader or Result methods" (reader.go:110).
// Ustelik OpenBytes ile acilan bir okuyucuda Close HICBIR kaynak
// birakmaz (hasMappedFile yalnizca mmap yolunda true olur,
// reader.go:285 vs 385) -- yani cagrinin tek etkisi zarar.
//
// Bu test -race altinda kosuyor; yaris varsa CI kirmizi olur.
func TestReloadEszamanliAramaylaGuvenli(t *testing.T) {
	veri := testVeri(t)

	cr, err := NewCountryResolver(testMmdbYolu(t))
	if err != nil {
		t.Fatalf("NewCountryResolver: %v", err)
	}
	defer cr.Close()

	ip := netip.MustParseAddr("81.2.69.142")
	dur := make(chan struct{})
	var wg sync.WaitGroup

	// Sekiz arayici: DNS yolunu taklit ediyor.
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-dur:
					return
				default:
				}
				// Sonucu YOK SAYMIYORUZ: bos donmesi de bir bulgu
				// olurdu ama asil aranan panik/yaris.
				cr.Lookup(ip)
			}
		}()
	}

	// Arayicilar kosarken tekrar tekrar guncelle.
	for i := 0; i < 50; i++ {
		if err := cr.Reload(veri); err != nil {
			close(dur)
			wg.Wait()
			t.Fatalf("Reload %d: %v", i, err)
		}
	}

	close(dur)
	wg.Wait()
}

// Gercek GeoLite2 verisine karsi tek dogrulama: fixture sentetik adresler
// tasiyor, gercek dunyada dogru cevap verdigimizi ayrica gormek istiyoruz.
// Dosya yoksa atlanir -- yapisal davranisi zaten fixture testleri koruyor.
func TestLookupGercekVeritabaniylaCalisir(t *testing.T) {
	cr, err := NewCountryResolver(gercekMmdbYolu(t))
	if err != nil {
		t.Fatalf("NewCountryResolver: %v", err)
	}
	defer cr.Close()

	kod, ok := cr.Lookup(netip.MustParseAddr("8.8.8.8"))
	if !ok || kod != "US" {
		t.Errorf("8.8.8.8 -> (%q, %v), beklenen (\"US\", true)", kod, ok)
	}
}

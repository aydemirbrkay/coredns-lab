package geoflag

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

// testMmdbYolu, gercek GeoLite2-Country.mmdb'yi depo kokunde arar.
//
// Dosya depoya COMMIT EDILMIYOR (~9 MB ikili, MaxMind lisansina tabi,
// haftalik degisiyor) -- bu yuzden yoksa test ATLANIR. CI'da atlanir,
// gelistirme makinesinde calisir. Atlama mesaji nasil edinilecegini
// soyluyor ki sessiz bir kapsam bosluguna donusmesin.
func testMmdbYolu(t *testing.T) string {
	t.Helper()
	yol := filepath.Join("..", "GeoLite2-Country.mmdb")
	if _, err := os.Stat(yol); err != nil {
		t.Skipf("GeoLite2-Country.mmdb yok (%s); MaxMind kimligiyle indirilince bu test calisir", yol)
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
		{"google dns", "8.8.8.8", "US"},
		{"google dns ipv6", "2001:4860:4860::8888", "US"},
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
	kod, ok := cr.Lookup(netip.MustParseAddr("8.8.8.8"))
	if !ok || kod != "US" {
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

	kod, ok := cr.Lookup(netip.MustParseAddr("8.8.8.8"))
	if !ok || kod != "US" {
		t.Errorf("bozuk reload calisan veritabanini bozdu: (%q, %v)", kod, ok)
	}
}

// Plan, GeoIP aramasinin 100k+ QPS senaryosunda darbogaz OLMADIGINI
// dogrulamayi sart kosuyor. Bu olcum tek aramanin maliyetini verir;
// uctan uca DNS olcumu ayrica tools/dnsprobe ile yapiliyor.
func BenchmarkLookup(b *testing.B) {
	yol := filepath.Join("..", "GeoLite2-Country.mmdb")
	if _, err := os.Stat(yol); err != nil {
		b.Skipf("GeoLite2-Country.mmdb yok (%s)", yol)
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
	yol := filepath.Join("..", "GeoLite2-Country.mmdb")
	if _, err := os.Stat(yol); err != nil {
		b.Skipf("GeoLite2-Country.mmdb yok (%s)", yol)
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

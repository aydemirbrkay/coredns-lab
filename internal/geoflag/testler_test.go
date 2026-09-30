package geoflag

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// --------------------------------------------------------------------
// flag_test.go
// --------------------------------------------------------------------

// Bayrak emojisi, iki harfli ulke kodunun her harfini 'A' tabanindan
// Regional Indicator tabanina (U+1F1E6) kaydirarak uretilir.
//
// NOT: bu dosyada Turkce/emoji karakteri YOK, hepsi \U kacisi -- proje
// Go kaynaklarinda ASCII disi karakter tutmuyor (bkz. commit f63a7d6).
func TestCountryToFlag(t *testing.T) {
	const bilinmeyen = "\U0001F3F3\uFE0F" // beyaz bayrak

	testler := []struct {
		ad      string
		kod     string
		beklsen string
	}{
		{"turkiye", "TR", "\U0001F1F9\U0001F1F7"},
		{"abd", "US", "\U0001F1FA\U0001F1F8"},
		{"almanya", "DE", "\U0001F1E9\U0001F1EA"},
		{"kucuk harf de kabul edilir", "us", "\U0001F1FA\U0001F1F8"},
		{"bosluklar kirpilir", "  tr  ", "\U0001F1F9\U0001F1F7"},
		{"avrupa birligi gecerli iki harf", "EU", "\U0001F1EA\U0001F1FA"},

		// MaxMind'in dondurebilecegi ozel/bos degerler cokertmemeli.
		{"bos kod", "", bilinmeyen},
		{"anonim proxy A1", "A1", bilinmeyen},
		{"uydu saglayici A2", "A2", bilinmeyen},
		{"uc harf", "USA", bilinmeyen},
		{"tek harf", "T", bilinmeyen},
		{"rakam", "12", bilinmeyen},
		{"ascii disi", "\u00C7C", bilinmeyen},
		{"tire", "--", bilinmeyen},
	}

	for _, tc := range testler {
		t.Run(tc.ad, func(t *testing.T) {
			if got := CountryToFlag(tc.kod); got != tc.beklsen {
				t.Errorf("CountryToFlag(%q) = %q (% x), beklenen %q (% x)",
					tc.kod, got, got, tc.beklsen, tc.beklsen)
			}
		})
	}
}

// --------------------------------------------------------------------
// guncelle_test.go
// --------------------------------------------------------------------

// tarGzYap, testler icin bellekte bir .tar.gz uretir.
func tarGzYap(t *testing.T, girisler map[string]string, dizinler []string) []byte {
	t.Helper()

	var ham bytes.Buffer
	gz := gzip.NewWriter(&ham)
	tw := tar.NewWriter(gz)

	for _, d := range dizinler {
		if err := tw.WriteHeader(&tar.Header{
			Name: d, Typeflag: tar.TypeDir, Mode: 0o755,
		}); err != nil {
			t.Fatalf("dizin basligi: %v", err)
		}
	}
	for ad, icerik := range girisler {
		if err := tw.WriteHeader(&tar.Header{
			Name: ad, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(icerik)),
		}); err != nil {
			t.Fatalf("dosya basligi: %v", err)
		}
		if _, err := tw.Write([]byte(icerik)); err != nil {
			t.Fatalf("dosya icerigi: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar kapatilamadi: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip kapatilamadi: %v", err)
	}
	return ham.Bytes()
}

// MaxMind arsivi, tarihli bir dizinin ICINDE .mmdb tasir:
// GeoLite2-Country_20260818/GeoLite2-Country.mmdb
// Dizin adi her hafta degistigi icin sabit yol aranamaz; uzantiya bakilir.
func TestMmdbCikarTarihliDizinIcindenBulur(t *testing.T) {
	ham := tarGzYap(t,
		map[string]string{
			"GeoLite2-Country_20260818/COPYRIGHT.txt":         "telif",
			"GeoLite2-Country_20260818/LICENSE.txt":           "lisans",
			"GeoLite2-Country_20260818/GeoLite2-Country.mmdb": "SAHTE-MMDB-ICERIGI",
		},
		[]string{"GeoLite2-Country_20260818/"},
	)

	got, err := mmdbCikar(bytes.NewReader(ham))
	if err != nil {
		t.Fatalf("mmdbCikar: %v", err)
	}
	if string(got) != "SAHTE-MMDB-ICERIGI" {
		t.Errorf("icerik = %q", got)
	}
}

func TestMmdbCikarMmdbYoksaHataDoner(t *testing.T) {
	ham := tarGzYap(t, map[string]string{
		"GeoLite2-Country_20260818/COPYRIGHT.txt": "telif",
	}, nil)

	if _, err := mmdbCikar(bytes.NewReader(ham)); err == nil {
		t.Fatal("mmdb yokken hata beklenirdi")
	}
}

// Bozuk indirme sessizce bos icerik olarak gecmemeli: bos bir dosya
// diske yazilirsa bir sonraki acilis GeoIP'yi tamamen devre disi birakir.
func TestMmdbCikarBozukGzipHataDoner(t *testing.T) {
	if _, err := mmdbCikar(strings.NewReader("bu gzip degil")); err == nil {
		t.Fatal("bozuk gzip'te hata beklenirdi")
	}
}

// Dizin girisinin adi .mmdb ile bitiyorsa (kotu niyetli ya da bozuk arsiv)
// icerik olarak alinmamali.
func TestMmdbCikarDizinGirisiniIcerikSanmaz(t *testing.T) {
	ham := tarGzYap(t,
		map[string]string{"GeoLite2-Country_20260818/GeoLite2-Country.mmdb": "GERCEK"},
		[]string{"tuzak.mmdb/"},
	)

	got, err := mmdbCikar(bytes.NewReader(ham))
	if err != nil {
		t.Fatalf("mmdbCikar: %v", err)
	}
	if string(got) != "GERCEK" {
		t.Errorf("dizin girisi icerik sanildi: %q", got)
	}
}

// ------------------------------------------------------------- indirme (HTTP)

func TestIndirTemelKimlikDogrulamasiGonderir(t *testing.T) {
	ham := tarGzYap(t, map[string]string{"X_20260818/X.mmdb": "VERI"}, nil)

	var gorulenKullanici, gorulenParola string
	var gorulenOk bool
	var gorulenYol string
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gorulenKullanici, gorulenParola, gorulenOk = r.BasicAuth()
		gorulenYol = r.URL.Path + "?" + r.URL.RawQuery
		_, _ = w.Write(ham)
	}))
	defer sunucu.Close()

	g := &Guncelleyici{HesapID: "1397586", Anahtar: "gizli-anahtar", adres: sunucu.URL}
	got, err := g.Indir(context.Background())
	if err != nil {
		t.Fatalf("Indir: %v", err)
	}
	if string(got) != "VERI" {
		t.Errorf("icerik = %q", got)
	}
	if !gorulenOk {
		t.Fatal("Basic Auth basligi gonderilmedi")
	}
	if gorulenKullanici != "1397586" || gorulenParola != "gizli-anahtar" {
		t.Errorf("kimlik = %q/%q", gorulenKullanici, gorulenParola)
	}
	if !strings.Contains(gorulenYol, "GeoLite2-Country") {
		t.Errorf("surum yolda yok: %q", gorulenYol)
	}
	if !strings.Contains(gorulenYol, "suffix=tar.gz") {
		t.Errorf("suffix parametresi yok: %q", gorulenYol)
	}
}

// Lisans anahtari bir SIR. Hata mesajlari loglara ve panele gidebilir;
// anahtarin oralara sizmasi kabul edilemez (bkz. querylog/openobserve.go'daki
// ayni ilke: "PAROLA ASLA LOGLANMAZ").
func TestIndirHatasiAnahtariSizdirmaz(t *testing.T) {
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("invalid license key"))
	}))
	defer sunucu.Close()

	const anahtar = "COK-GIZLI-ANAHTAR-123"
	g := &Guncelleyici{HesapID: "1397586", Anahtar: anahtar, adres: sunucu.URL}

	_, err := g.Indir(context.Background())
	if err == nil {
		t.Fatal("401'de hata beklenirdi")
	}
	if strings.Contains(err.Error(), anahtar) {
		t.Errorf("hata mesaji lisans anahtarini iceriyor: %v", err)
	}
	if !strings.Contains(err.Error(), "401") {
		t.Errorf("hata durum kodunu belirtmeli: %v", err)
	}
}

func TestIndirKimlikEksikseIstekAtmaz(t *testing.T) {
	var istekGeldi bool
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		istekGeldi = true
	}))
	defer sunucu.Close()

	g := &Guncelleyici{HesapID: "", Anahtar: "", adres: sunucu.URL}
	if _, err := g.Indir(context.Background()); err == nil {
		t.Fatal("kimlik yokken hata beklenirdi")
	}
	if istekGeldi {
		t.Error("kimlik yokken sunucuya istek atilmamaliydi")
	}
}

// --------------------------------------------------------------------
// lookup_test.go
// --------------------------------------------------------------------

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
	yol := filepath.Join("..", "..", "GeoLite2-Country.mmdb")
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
	yol := filepath.Join("..", "..", "GeoLite2-Country.mmdb")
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
	yol := filepath.Join("..", "..", "GeoLite2-Country.mmdb")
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

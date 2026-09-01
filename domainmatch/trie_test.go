package domainmatch

import (
	"strconv"
	"testing"
)

// En temel vaat: bir alan adi eklendiginde ALT ALAN ADLARI da eslesir.
// Kategori/kural motorunun tamami buna dayaniyor -- instagram.com
// engellendiginde www.instagram.com da dusmezse engelleme anlamsiz olur.
func TestBulAltAlanAdlariniKapsar(t *testing.T) {
	tr := Yeni[string]()
	tr.Ekle("instagram.com", "sosyal_medya")

	eslesenler := []string{
		"instagram.com",
		"www.instagram.com",
		"cdn.instagram.com",
		"a.b.c.instagram.com",
		"INSTAGRAM.COM",     // buyuk harf
		"instagram.com.",    // sondaki nokta (FQDN)
		"  instagram.com  ", // bosluk
	}
	for _, ad := range eslesenler {
		if v, ok := tr.Bul(ad); !ok || v != "sosyal_medya" {
			t.Errorf("Bul(%q) = (%q, %v), eslesmeliydi", ad, v, ok)
		}
	}
}

// ETIKET SINIRI: "notinstagram.com" eslesmemeli. Duz sonek karsilastirmasi
// (strings.HasSuffix) bunu YANLIS eslestirirdi ve alakasiz bir siteyi
// engellerdi. Trie'nin etiket etiket yurumesinin asil sebebi bu.
func TestBulEtiketSiniriniAsmaz(t *testing.T) {
	tr := Yeni[string]()
	tr.Ekle("instagram.com", "sosyal_medya")

	eslesmeyenler := []string{
		"notinstagram.com",
		"xinstagram.com",
		"instagram.com.evil.tr", // sonek DEGIL, onek
		"com",
		"instagram.net",
		"instagram",
		"",
		".",
		"...",
	}
	for _, ad := range eslesmeyenler {
		if v, ok := tr.Bul(ad); ok {
			t.Errorf("Bul(%q) = (%q, true), eslesmemeliydi", ad, v)
		}
	}
}

// EN UZUN SONEK KAZANIR: daha ozgul bir kayit, genel olani ezmeli.
// "instagram.com -> engelle" varken "cdn.instagram.com -> izin" konursa
// CDN icin izin gecerli olmali (istisna mekanizmasi bunun uzerine kurulacak).
func TestBulEnUzunSonekKazanir(t *testing.T) {
	tr := Yeni[string]()
	tr.Ekle("com", "genel")
	tr.Ekle("instagram.com", "sosyal_medya")
	tr.Ekle("cdn.instagram.com", "cdn")

	testler := map[string]string{
		"com":                 "genel",
		"ornek.com":           "genel",
		"instagram.com":       "sosyal_medya",
		"www.instagram.com":   "sosyal_medya",
		"cdn.instagram.com":   "cdn",
		"a.cdn.instagram.com": "cdn",
	}
	for ad, beklenen := range testler {
		if v, ok := tr.Bul(ad); !ok || v != beklenen {
			t.Errorf("Bul(%q) = (%q, %v), beklenen %q", ad, v, ok, beklenen)
		}
	}
}

// Ayni alan adi iki kez eklenirse SONUNCUSU gecerli olmali: kural
// guncelleme yeniden insa ile yapiliyor, ama ayni turda cakisan girdi
// gelirse davranis belirsiz kalmamali.
func TestEkleAyniAdiEzer(t *testing.T) {
	tr := Yeni[string]()
	tr.Ekle("ornek.com", "ilk")
	tr.Ekle("ornek.com", "ikinci")

	if v, _ := tr.Bul("ornek.com"); v != "ikinci" {
		t.Errorf("Bul = %q, sonuncusu (ikinci) gecerli olmaliydi", v)
	}
}

// Bos ya da yalnizca noktadan olusan girdi eklenmemeli: boyle bir kayit
// KOK dugumu isaretler ve HER SORGUYU eslestirirdi -- tek bir bozuk satir
// tum internetin engellenmesi demek olurdu.
func TestEkleBosGirdiyiYokSayar(t *testing.T) {
	tr := Yeni[string]()
	tr.Ekle("", "tehlikeli")
	tr.Ekle(".", "tehlikeli")
	tr.Ekle("   ", "tehlikeli")

	if tr.Sayi() != 0 {
		t.Errorf("Sayi() = %d, bos girdiler eklenmemeliydi", tr.Sayi())
	}
	if v, ok := tr.Bul("herhangi.bir.site.com"); ok {
		t.Errorf("bos girdi her seyi eslestirdi: %q", v)
	}
}

// Bos trie hicbir seyi eslestirmemeli -- varsayilan politika "her sey
// izinli" ve bu, kural tablosu bosken kimsenin engellenmemesi demek.
func TestBosTrieHicbirSeyiEslestirmez(t *testing.T) {
	tr := Yeni[string]()
	if _, ok := tr.Bul("instagram.com"); ok {
		t.Error("bos trie eslesme dondurdu")
	}
	if tr.Sayi() != 0 {
		t.Errorf("Sayi() = %d, 0 olmaliydi", tr.Sayi())
	}
}

// nil alici guvenli: dnsfilter kural yuklemeden once sorgu alabilir.
func TestNilTrieGuvenli(t *testing.T) {
	var tr *Trie[string]
	if _, ok := tr.Bul("instagram.com"); ok {
		t.Error("nil trie eslesme dondurdu")
	}
	if tr.Sayi() != 0 {
		t.Error("nil trie sifir olmayan sayi dondurdu")
	}
	tr.Ekle("a.com", "x") // panik atmamali
}

// Gercek CDN senaryosu: plan bolum 8.B'nin cozmek istedigi kismi bypass.
// instagram.com engellenince gorsel/video trafigi cdninstagram.com ve
// fbcdn.net uzerinden akmaya devam ederse engelleme fiilen delinir.
func TestBulCdnAlanAdlariniAyriKayitlaKapsar(t *testing.T) {
	tr := Yeni[string]()
	for _, d := range []string{"instagram.com", "cdninstagram.com", "fbcdn.net"} {
		tr.Ekle(d, "instagram")
	}

	for _, ad := range []string{
		"instagram.com",
		"scontent-fra3-1.cdninstagram.com",
		"scontent.xx.fbcdn.net",
	} {
		if v, ok := tr.Bul(ad); !ok || v != "instagram" {
			t.Errorf("Bul(%q) = (%q, %v), instagram beklenirdi", ad, v, ok)
		}
	}
}

func TestSayiEklenenBenzersizAdSayisiniDoner(t *testing.T) {
	tr := Yeni[int]()
	for i, d := range []string{"a.com", "b.com", "a.com", "c.b.com"} {
		tr.Ekle(d, i)
	}
	if tr.Sayi() != 3 {
		t.Errorf("Sayi() = %d, 3 benzersiz ad beklenirdi", tr.Sayi())
	}
}

// DugumSayisi, Sayi()'den farkli sayar: paylasilan sonekler dugum
// sayisini alan adi sayisindan DUSUK tutar. "a.com" ve "b.com" "com"
// dugumunu paylasir (kok->com->a, kok->com->b): kok + com + a + b = 4
// dugum, 2 alan adi. "c.b.com" ekleyince "b" dugumu HEM yaprak (b.com
// icin) HEM ic dugum (c.b.com'un ebeveyni) olur -- yeni dugum sadece "c".
func TestDugumSayisiPaylasilanSonekleriTekSayar(t *testing.T) {
	tr := Yeni[int]()
	if tr.DugumSayisi() != 1 {
		t.Errorf("bos agac: DugumSayisi() = %d, kok icin 1 beklenirdi", tr.DugumSayisi())
	}

	tr.Ekle("a.com", 1)
	tr.Ekle("b.com", 2)
	if got := tr.DugumSayisi(); got != 4 {
		t.Errorf("DugumSayisi() = %d, 4 beklenirdi (kok, com, a, b)", got)
	}

	tr.Ekle("c.b.com", 3)
	if got := tr.DugumSayisi(); got != 5 {
		t.Errorf("DugumSayisi() = %d, 5 beklenirdi (+ c)", got)
	}
}

func TestDugumSayisiNilAlicidaSifir(t *testing.T) {
	var tr *Trie[int]
	if tr.DugumSayisi() != 0 {
		t.Errorf("nil trie: DugumSayisi() = %d, 0 beklenirdi", tr.DugumSayisi())
	}
}

func BenchmarkBul(b *testing.B) {
	tr := Yeni[int]()
	for i := 0; i < 5000; i++ {
		tr.Ekle("site"+strconv.Itoa(i)+".ornek.com", i)
	}
	tr.Ekle("instagram.com", -1)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tr.Bul("scontent-fra3-1.cdn.instagram.com")
	}
}

// Bul, DNS SICAK YOLUNDA calisiyor: her sorguda bir kez. Ayirma yapmamali
// -- 100k QPS'te sorgu basina 2 ayirma saniyede 200 bin ayirma demek ve
// bu, gecikmeden cok GC baskisi olarak geri doner.
//
// Ekle icin ayni kisit YOK: kural yukleme nadir ve DNS yolunda degil.
func TestBulAyirmaYapmaz(t *testing.T) {
	tr := Yeni[string]()
	tr.Ekle("instagram.com", "sosyal_medya")
	tr.Ekle("cdninstagram.com", "sosyal_medya")

	ortalama := testing.AllocsPerRun(200, func() {
		tr.Bul("scontent-fra3-1.cdninstagram.com")
		tr.Bul("eslesmeyen.ornek.org")
	})

	if ortalama != 0 {
		t.Errorf("Bul cagri basina %.1f ayirma yapiyor, 0 olmaliydi", ortalama/2)
	}
}

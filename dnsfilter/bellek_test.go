package dnsfilter

import (
	"fmt"
	"math/rand"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// "DB'deki 5 milyon kategorize edilmiş domain'i
// RAM'e getirmek ne kadar sürer ve ne kadar yer kaplar"

// gercek DNS trafiginde goruldugu gibi agirlikli bir TLD dagilimi --
// .com baskin, geri kalani karisik uzantilardan olusuyor.
var tldHavuzu = []string{
	"com", "com", "com", "com", "com",
	"net", "net",
	"org", "org",
	"io", "co", "info", "xyz", "shop", "tr", "de", "ru", "co.uk",
}

// bazi domain'ler apex, bazilari www/api/cdn gibi tek bir alt-domain
// altinda, bazilari da coklu-etiketli derin bir yapida geliyor.
var altAlanOnekleri = []string{
	"", "", "",
	"www.", "api.", "cdn.", "mail.", "img.", "static.", "edge.",
}

const etiketAlfabesi = "abcdefghijklmnopqrstuvwxyz0123456789"

// rastgeleEtiket, verilen uzunlukta rastgele bir DNS etiketi uretir.
// Tire yalnizca ortada gelir, basta/sonda gelmez ki gecerli bir etiket olsun.
// EN FAZLA BIR tire: iki ardisik tire (3-4. pozisyon) IDNA tarafindan
// ACE-prefix (xn--) sanilip GECERSIZ sayilir -- storage.hedefiNormallestir
// boyle bir etiketi sessizce reddeder (bkz. politika.go idna.Lookup.ToASCII).
func rastgeleEtiket(rng *rand.Rand, uzunluk int) string {
	var b strings.Builder
	tireKullanildi := false
	for i := 0; i < uzunluk; i++ {
		if !tireKullanildi && i > 0 && i < uzunluk-1 && rng.Intn(8) == 0 {
			b.WriteByte('-')
			tireKullanildi = true
			continue
		}
		b.WriteByte(etiketAlfabesi[rng.Intn(len(etiketAlfabesi))])
	}
	return b.String()
}

// GirdiUret, n adet benzersiz test girdisi uretir. Gercek DNS sorgularina
// daha yakin olsun diye domain'ler sabit uzunluk/uzantida degil; TLD,
// alt-domain derinligi ve etiket uzunlugu her kayitta rastgele degisir.
// Uretec sabit bir seed ile deterministik calisir (ayni n icin her kosuda
// ayni domain seti -- olcumler kosular arasi karsilastirilabilir kalir).
// Benzersizlik, her domain'in kok etiketine gomulu indeks (i) ile
// rastgelelikten bagimsiz sekilde garanti edilir.
func GirdiUret(n int) []storage.KategoriGirdisi {
	rng := rand.New(rand.NewSource(1))
	kayitlar := make([]storage.KategoriGirdisi, n)
	grupSayisi := n/50 + 1

	for i := 0; i < n; i++ {
		grup := i % grupSayisi
		kok := rastgeleEtiket(rng, 3+rng.Intn(10))

		onek := altAlanOnekleri[rng.Intn(len(altAlanOnekleri))]
		for derinlik := rng.Intn(3); derinlik > 0; derinlik-- {
			onek += rastgeleEtiket(rng, 1+rng.Intn(6)) + "."
		}

		tld := tldHavuzu[rng.Intn(len(tldHavuzu))]
		// "i%d" kendi basina ayri bir DNS etiketi -- rastgele uretilen
		// etiketlerle asla karisamaz (nokta ile ayrilmis), bu yuzden
		// benzersizligi index uzerinden KESIN garanti eder.
		domain := fmt.Sprintf("%s%s.i%d.grp%d.bellek-olcum.%s", onek, kok, i, grup, tld)

		kayitlar[i] = storage.KategoriGirdisi{
			Domain:   domain,
			Kategori: "test", //sosyal_medya
			ServisID: "",     // netfix,
		}
	}

	return kayitlar
}

// GirdiUret'in n icin gercekten n BENZERSIZ domain urettigini dogrular --
// DB/trie'ye hic dokunmadan, saf string duzeyinde.
func TestGirdiUretBenzersiz(t *testing.T) {
	n := 100_000
	kayitlar := GirdiUret(n)
	gorulen := make(map[string]int, n)
	cakismaSayisi := 0
	for i, k := range kayitlar {
		if oncekiIndex, goruldu := gorulen[k.Domain]; goruldu {
			cakismaSayisi++
			if cakismaSayisi <= 5 {
				t.Logf("cakisma #%d: index=%d ve index=%d ayni domain: %s", cakismaSayisi, oncekiIndex, i, k.Domain)
			}
			continue
		}
		gorulen[k.Domain] = i
	}
	if len(gorulen) != n {
		t.Fatalf("beklenen %d benzersiz domain, bulunan %d (cakisma=%d)", n, len(gorulen), cakismaSayisi)
	}
}

// olcumSonucu, HER IKI test fonksiyonunun (olcekBellekTesti VE
// olcekBellekTepesi) tek bir ORTAK bicimde raporladigi olcum kumesi.
// Alan adlari BILEREK Turkce/anlamli secildi ("heap" gibi Go'ya ozgu
// jargon yerine "RAM" -- ciktiyi okuyan kisi Go runtime terimlerini
// bilmek zorunda kalmasin).
//
// NEDEN TEK YAPI: eskiden iki fonksiyon FARKLI alanlar logluyordu (2a
// yalnizca kalici RAM artisi + dugum/kayit ama zirve YOK; 2b zirve VAR
// ama dugum/kayit YOK) -- bu ikisinin ciktisini yan yana koyup
// karsilastirmayi imkansiz kiliyordu. Artik ikisi de AYNI alanlari, AYNI
// birimle (MB) dolduruyor; tek fark Asama etiketi ("ilk_yukleme" /
// "reload").
type olcumSonucu struct {
	Asama string // "ilk_yukleme" (bos durumdan) ya da "reload" (dolu durumun uzerine)
	Olcek int    // kac domain kaydiyla test edildi

	InsaSuresi time.Duration // kurallariYukle'nin veritabanini okuyup RAM'deki agaci insa etme suresi

	RamOncesiMB  float64 // yukleme BASLAMADAN once kullanilan RAM
	RamZirveMB   float64 // yukleme SIRASINDA gorulen EN YUKSEK RAM (bkz. asagidaki orneklemeci)
	RamSonrasiMB float64 // yukleme BITTIKTEN sonra kalici olarak kullanilan RAM
	RamArtisiMB  float64 // RamSonrasiMB - RamOncesiMB: bu domain listesinin KALICI RAM maliyeti
	ZirveCarpani float64 // RamZirveMB / RamOncesiMB: yukleme anindaki gecici tepe, kalici kullanimin kac KATI

	ToplamDugum     int     // RAM'deki agacta (trie) olusan TOPLAM dugum (dallanma noktasi) sayisi
	ToplamKayit     int     // agaca eklenen TOPLAM domain kaydi sayisi
	DugumKayitOrani float64 // ToplamDugum / ToplamKayit -- gercek veri kalibrasyonunda (2d) kullanilir

	CopToplamaSayisi   uint32  // yukleme sirasinda Go'nun otomatik bellek temizligi (GC) kac kez calisti
	CopToplamaSuresiMs float64 // bu temizliklerin TOPLAM surdurdugu sure (milisaniye) -- DNS'i durdurmaz ama CPU yer
}

// filtreYukleVeOlc, TEK bir kurallariYukle cagrisini olcer: cagri
// SIRASINDA (ayri bir goroutine'le 5ms'de bir orneklemeyle) RAM'in EN
// YUKSEK NOKTASI (zirve), cagri ONCESI/SONRASI kullanilan RAM ve
// FiltreDurumu'nun dugum/kayit sayimlari.
//
// HER IKI test fonksiyonu da bunu kullaniyor -- olcum mantigi TEK
// yerde, iki fonksiyon arasinda ayrisma riski yok.
func filtreYukleVeOlc(f *DNSFilter) olcumSonucu {
	runtime.GC()
	var once runtime.MemStats
	runtime.ReadMemStats(&once)

	dur, bitti := make(chan struct{}), make(chan struct{})
	var zirve uint64
	go func() {
		defer close(bitti)
		var m runtime.MemStats
		for {
			select {
			case <-dur:
				return
			default:
			}
			runtime.ReadMemStats(&m)
			if m.HeapInuse > zirve {
				zirve = m.HeapInuse
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()

	t0 := time.Now()
	kurallariYukle(f)
	insaSuresi := time.Since(t0)

	close(dur)
	<-bitti // happens-before: zirve guvenle okunabilir

	runtime.GC()
	var son runtime.MemStats
	runtime.ReadMemStats(&son)

	d := f.suankiDurum()
	var toplamDugum, toplamKayit int
	for _, trie := range d.Kurallar {
		toplamDugum += trie.DugumSayisi()
		toplamKayit += trie.Sayi()
	}
	if d.Siniflandirmalar != nil {
		toplamDugum += d.Siniflandirmalar.DugumSayisi()
		toplamKayit += d.Siniflandirmalar.Sayi()
	}

	ramOncesiMB := float64(once.HeapInuse) / 1024 / 1024
	ramZirveMB := float64(zirve) / 1024 / 1024
	ramSonrasiMB := float64(son.HeapInuse) / 1024 / 1024
	ramArtisiMB := ramSonrasiMB - ramOncesiMB

	var dugumKayitOrani float64
	if toplamKayit > 0 {
		dugumKayitOrani = float64(toplamDugum) / float64(toplamKayit)
	}

	return olcumSonucu{
		InsaSuresi:         insaSuresi,
		RamOncesiMB:        ramOncesiMB,
		RamZirveMB:         ramZirveMB,
		RamSonrasiMB:       ramSonrasiMB,
		RamArtisiMB:        ramArtisiMB,
		ZirveCarpani:       ramZirveMB / ramOncesiMB,
		ToplamDugum:        toplamDugum,
		ToplamKayit:        toplamKayit,
		DugumKayitOrani:    dugumKayitOrani,
		CopToplamaSayisi:   son.NumGC - once.NumGC,
		CopToplamaSuresiMs: float64(son.PauseTotalNs-once.PauseTotalNs) / 1e6,
	}
}

// olcumRaporuYaz, olcumSonucu'nu TEK, SABIT bir bicimde yazar -- iki test
// fonksiyonunun ciktisi bu sayede satir satir karsilastirilabilir olur.
// Alanlar tek satira sikistirilmiyor; her biri kendi satirinda, alt alta
// listeleniyor (go test -v cok alanli tek-satir ciktilari okumayi
// zorlastiriyordu).
func olcumRaporuYaz(t *testing.T, s olcumSonucu) {
	t.Helper()
	kayitBasina := float64(0)
	if s.Olcek > 0 {
		kayitBasina = s.RamArtisiMB * 1024 * 1024 / float64(s.Olcek)
	}

	satirlar := []struct{ etiket, deger string }{
		{"yukleme_suresi", fmt.Sprintf("%s (orneklemeci yuzunden SISIRILMIS)", s.InsaSuresi)},
		{"ram_yukleme_oncesi", fmt.Sprintf("%.2f MB", s.RamOncesiMB)},
		{"ram_zirve", fmt.Sprintf("%.2f MB", s.RamZirveMB)},
		{"ram_yukleme_sonrasi", fmt.Sprintf("%.2f MB", s.RamSonrasiMB)},
		{"ram_kalici_kullanim", fmt.Sprintf("%.2f MB", s.RamArtisiMB)},
		{"zirve_carpani", fmt.Sprintf("%.2fx (zirve, kalici kullanimin kac kati)", s.ZirveCarpani)},
		{"kayit_basina_ram", fmt.Sprintf("%.1f byte", kayitBasina)},
		{"toplam_dugum_sayisi", fmt.Sprintf("%d", s.ToplamDugum)},
		{"toplam_kayit_sayisi", fmt.Sprintf("%d", s.ToplamKayit)},
		{"dugum_kayit_orani", fmt.Sprintf("%.2f", s.DugumKayitOrani)},
		{"cop_toplama_sayisi", fmt.Sprintf("%d", s.CopToplamaSayisi)},
		{"cop_toplama_toplam_suresi", fmt.Sprintf("%.2fms", s.CopToplamaSuresiMs)},
	}

	var b strings.Builder
	fmt.Fprintf(&b, "asama=%s olcek=%d", s.Asama, s.Olcek)
	for _, sat := range satirlar {
		fmt.Fprintf(&b, "\n  %-19s = %s", sat.etiket, sat.deger)
	}
	t.Log(b.String())
}

// olcekBellekTesti, BOS bir durumdan TEK bir "ilk yukleme" olcer --
// durağan/taban olcum. olcekBellekTepesi'nin "ilk_yukleme" satiriyla
// AYNI n icin karsilastirilinca birbirini dogrulamali (iki ayri kosumda
// da benzer rakam cikmasi beklenir); asil "reload tepesi" karsilastirmasi
// olcekBellekTepesi'nin KENDI iki satiri (ilk_yukleme vs reload) arasinda.
func olcekBellekTesti(t *testing.T, n int) {
	if testing.Short() {
		t.Skip("uzun süreli testler kısa testlerde atlanır")
	}

	store := state.Store()
	if store == nil {
		t.Fatal("state.Store() nil döndü")
		// Fatal : test başarısız olur ve test durur
		// Error : test başarısız olur ama test devam ediyor
	}

	girdiler := GirdiUret(n)
	t0 := time.Now()
	if err := store.KategoriYaz(girdiler, storage.KaynakElle); err != nil {
		t.Fatalf("KategoriYaz hatası: %v", err)
	}
	t.Logf("seed: %d kayit, %s sürede yazildi", n, time.Since(t0))

	f := &DNSFilter{}
	sonuc := filtreYukleVeOlc(f)
	sonuc.Asama = "ilk_yukleme"
	sonuc.Olcek = n
	olcumRaporuYaz(t, sonuc)
}
func TestBellek_100Bin(t *testing.T)  { olcekBellekTesti(t, 100_000) }
func TestBellek_1Milyon(t *testing.T) { olcekBellekTesti(t, 1_000_000) }
func TestBellek_5Milyon(t *testing.T) { olcekBellekTesti(t, 5_000_000) }

// olcekBellekTepesi, GERCEK reload senaryosunu olcer: dnsfilter aktifken
// (dolu bir FiltreDurumu zaten RAM'deyken) kurallar YENIDEN yuklenirse
// -- eski ve yeni anlik goruntu takas anina kadar AYNI ANDA bellekte
// yasarken -- tepe ne oluyor.
//
// IKI satir raporlar: "ilk_yukleme" (olcekBellekTesti ile AYNI senaryo,
// karsilastirma/dogrulama icin) ve "reload" (asil ilgilenilen senaryo --
// eski goruntu HALA canliyken ikinci yukleme). Ikisi AYNI n icin, AYNI
// bicimde raporlandigindan tepe/duragan farkinin SADECE reload'dan mi
// geldigi dogrudan gorulur.
func olcekBellekTepesi(t *testing.T, n int) {
	if testing.Short() {
		t.Skip("uzun süreli testler kısa testlerde atlanır")
	}

	store := state.Store()
	if store == nil {
		t.Fatal("state.Store() nil döndü")
	}
	t0 := time.Now()
	if err := store.KategoriYaz(GirdiUret(n), storage.KaynakElle); err != nil {
		t.Fatalf("KategoriYaz hatası: %v", err)
	}
	t.Logf("seed: %d kayit, %s sürede yazildi", n, time.Since(t0))

	f := &DNSFilter{}

	ilk := filtreYukleVeOlc(f) // BIRINCI yukleme -- bos durumdan
	ilk.Asama = "ilk_yukleme"
	ilk.Olcek = n
	olcumRaporuYaz(t, ilk)

	reload := filtreYukleVeOlc(f) // IKINCI yukleme -- eski goruntu HALA canli
	reload.Asama = "reload"
	reload.Olcek = n
	olcumRaporuYaz(t, reload)
}

func TestBellekTepe_100Bin(t *testing.T)  { olcekBellekTepesi(t, 100_000) }
func TestBellekTepe_1Milyon(t *testing.T) { olcekBellekTepesi(t, 1_000_000) }
func TestBellekTepe_5Milyon(t *testing.T) { olcekBellekTepesi(t, 5_000_000) }

// degerTipiKarsilastirmasi, AYNI domain kumesini trie'ye iki FARKLI
// "deger tipiyle" (Ingilizcesi "payload" -- yani her domain yaprağına EK
// olarak hangi bilginin iliştirildiği) koyup RAM farkini olcer (bkz. plan
// 2c). Tehdit listesi (USOM/blocklist) saf varlik kontrolu -- kategorisi/
// servisi onemli degil. Onu Trie[Siniflandirma] (her yaprakta kategori+
// servis bilgisi de tutuluyor) yerine Trie[struct{}] (yaprakta HICBIR EK
// bilgi yok, yalnizca "bu domain var" bilgisi) ile tutmanin kazanci
// burada olculur -- kazanc yeterliyse bbolt/LMDB gibi disk destekli bir
// yapiya gecmeye GEREK KALMAZ.
func degerTipiKarsilastirmasi(t *testing.T, n int) {
	if testing.Short() {
		t.Skip("uzun süreli testler kısa testlerde atlanır")
	}
	girdiler := GirdiUret(n)

	olc := func(ad string, kur func()) uint64 {
		runtime.GC()
		var once runtime.MemStats
		runtime.ReadMemStats(&once)
		kur()
		runtime.GC()
		var son runtime.MemStats
		runtime.ReadMemStats(&son)
		d := son.HeapAlloc - once.HeapAlloc
		t.Logf("%-45s %8.1f MB  (%5.1f byte/kayit)", ad, float64(d)/1024/1024, float64(d)/float64(n))
		return d
	}

	var agir *domainmatch.Trie[Siniflandirma]
	agirBayt := olc("kategori+servis bilgisi TASIYAN yapraklarla", func() {
		agir = domainmatch.Yeni[Siniflandirma]()
		for _, g := range girdiler {
			agir.Ekle(g.Domain, Siniflandirma{Kategori: g.Kategori, ServisID: g.ServisID})
		}
	})
	runtime.KeepAlive(agir) // ZORUNLU: ikinci ReadMemStats'ten once toplanmasin

	var hafif *domainmatch.Trie[struct{}]
	hafifBayt := olc("HICBIR EK bilgi tasimayan (saf varlik kontrolu) yapraklarla", func() {
		hafif = domainmatch.Yeni[struct{}]()
		for _, g := range girdiler {
			hafif.Ekle(g.Domain, struct{}{})
		}
	})
	runtime.KeepAlive(hafif)

	t.Logf("KAZANC (ek bilgiyi tasimamanin getirisi): %.1f MB (%%%.0f) -- olcek=%d  =>  5M ekstrapolasyon: %.0f MB",
		float64(agirBayt-hafifBayt)/1024/1024,
		100*float64(agirBayt-hafifBayt)/float64(agirBayt),
		n,
		float64(agirBayt-hafifBayt)/1024/1024*(5_000_000/float64(n)),
	)
}

func TestDegerTipiKarsilastirma_100Bin(t *testing.T)  { degerTipiKarsilastirmasi(t, 100_000) }
func TestDegerTipiKarsilastirma_1Milyon(t *testing.T) { degerTipiKarsilastirmasi(t, 1_000_000) }
func TestDegerTipiKarsilastirma_5Milyon(t *testing.T) { degerTipiKarsilastirmasi(t, 5_000_000) }

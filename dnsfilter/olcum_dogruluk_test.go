package dnsfilter

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// bkz. docs/2026-09-10-yuk-bellek-dogruluk-test-plani.md Bolum 4. Bolum
// 2 ve 3 "N kayit yer kapliyor / arama hizli" diyor ama "listedeki domain
// GERCEKTEN engelleniyor mu" demiyor -- ayri bir iddia, burada test edilir.

// olcekliKaraListeKur, n adet domain'i TEK bir kategoriye yazip o
// kategoriye TEK bir "deny" kurali baglar -- gercek AdGuard/HaGeZi ice
// aktarimiyla AYNI desen (bkz. storage/katalog.go KatalogIceAktar): N
// domain -> 1 KategoriGirdisi seti -> 1 Kural, milyonlarca Kural satiri
// DEGIL.
func olcekliKaraListeKur(t *testing.T, n int) *DNSFilter {
	store := state.Store()
	if store == nil {
		t.Fatal("state.Store() nil -- TestMain state.Init yapmadi mi?")
	}

	girdiler := make([]storage.KategoriGirdisi, n)
	for i := 0; i < n; i++ {
		girdiler[i] = storage.KategoriGirdisi{
			Domain:   fmt.Sprintf("kara%d.olcum-liste.com", i),
			Kategori: "olcum_kara_liste",
		}
	}
	if err := store.KategoriYaz(girdiler, storage.KaynakElle); err != nil {
		t.Fatalf("KategoriYaz basarisiz: %v", err)
	}
	if _, err := store.KuralEkle(storage.Kural{
		HedefTipi: "kategori", Hedef: "olcum_kara_liste", Aksiyon: karar.Deny,
	}); err != nil {
		t.Fatalf("KuralEkle basarisiz: %v", err)
	}

	f := &DNSFilter{}
	kurallariYukle(f)
	return f
}

// kararVer, ServeDNS'in kullandigi AYNI iki adimi (Siniflandirmalar.Bul +
// cozumle) tekrar eder.
func kararVer(d *FiltreDurumu, qname string) (storage.Kural, bool) {
	sinif, _ := d.Siniflandirmalar.Bul(qname)
	return d.cozumle(qname, sinif, "")
}

// ---------------------------------------------------------- 4a: olcekte dogruluk

func TestOlcekteEngellemeDogrulugu_1Milyon(t *testing.T) {
	if testing.Short() {
		t.Skip("uzun süreli testler kısa testlerde atlanır")
	}
	d := olcekliKaraListeKur(t, 1_000_000).suankiDurum()

	// Listenin BASI, ORTASI, SONU -- trie'nin TUM derinliginde dogru
	// calistigindan emin olmak icin.
	for _, i := range []int{0, 500_000, 999_999} {
		qname := fmt.Sprintf("kara%d.olcum-liste.com", i)
		k, engelli := kararVer(d, qname)
		if !engelli || k.Aksiyon != karar.Deny {
			t.Errorf("%s engellenmeliydi, karar: %+v (bulundu=%v)", qname, k, engelli)
		}
	}

	// Kontrol grubu: "her sey engelli" yanlisina karsi kanit.
	for _, qname := range []string{"temiz1.baska-alan.com", "temiz2.baska-alan.com"} {
		if _, engelli := kararVer(d, qname); engelli {
			t.Errorf("%s engellenMEMELIYDI ama engellendi", qname)
		}
	}
}

func TestOlcekteEsZamanliDogruluk(t *testing.T) {
	if testing.Short() {
		t.Skip("uzun süreli testler kısa testlerde atlanır")
	}
	d := olcekliKaraListeKur(t, 1_000_000).suankiDurum()

	const goroutineSayisi = 64
	const herBirininSorgusu = 2000
	hata := make(chan string, goroutineSayisi)
	var wg sync.WaitGroup
	for g := 0; g < goroutineSayisi; g++ {
		wg.Add(1)
		go func(taban int) {
			defer wg.Done()
			for i := 0; i < herBirininSorgusu; i++ {
				idx := (taban*herBirininSorgusu + i) % 1_000_000
				qname := fmt.Sprintf("kara%d.olcum-liste.com", idx)
				if _, engelli := kararVer(d, qname); !engelli {
					hata <- qname
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(hata)
	for q := range hata {
		t.Errorf("es zamanli yukte %s engellenMEDI", q)
	}
}

// ---------------------------------------------------------- 4b: otomat sert kural

// otomatToplamSayi, tum kapsamlardaki otomat token sayisini toplar.
func otomatToplamSayi(d *FiltreDurumu) int {
	toplam := 0
	for _, o := range d.BenzeriOtomatlari {
		toplam += o.Sayi()
	}
	return toplam
}

// TestOtomatKatalogOlcegiyleBuyumez: SERT KURAL koruması. Tasarim belgesi
// Bolum 12.2: "Marka otomati: 100k token = 229 MB; 1M'e dogrusal ~2,3 GB.
// Sert kural: katalog verisi ASLA otomata girmez -- trie 59 MB'a karsi
// otomat 2,3 GB, 39 kat." BenzeriOtomatlari YALNIZCA kullanicinin yazdigi
// esleme="benzeri" kurallarindan beslenmeli; kategori_domain (katalog)
// satir sayisi artarken otomat boyutu DEGISMEMELI.
//
// Buyuk olcek GEREKMIYOR (50 bin girdi sizintiyi gostermeye yeter), bu
// yuzden testing.Short() ATLAMASI YOK -- normal CI kosusunda calissin.
func TestOtomatKatalogOlcegiyleBuyumez(t *testing.T) {
	store := state.Store()
	if store == nil {
		t.Fatal("state.Store() nil -- TestMain state.Init yapmadi mi?")
	}

	f := &DNSFilter{}
	kurallariYukle(f)
	onceki := otomatToplamSayi(f.suankiDurum())

	girdiler := make([]storage.KategoriGirdisi, 50_000)
	for i := range girdiler {
		girdiler[i] = storage.KategoriGirdisi{
			Domain:   fmt.Sprintf("otomat%d.olcum-katalog.com", i),
			Kategori: "olcum_otomat",
		}
	}
	if err := store.KategoriYaz(girdiler, storage.KaynakElle); err != nil {
		t.Fatalf("KategoriYaz basarisiz: %v", err)
	}

	kurallariYukle(f)
	sonraki := otomatToplamSayi(f.suankiDurum())

	if sonraki != onceki {
		t.Fatalf("SERT KURAL IHLALI: 50.000 katalog girdisi otomat boyutunu %d -> %d degistirdi; "+
			"katalog verisi otomata SIZIYOR (bkz. docs/2026-09-08-veritabani-tasarimi.md Bolum 12.2 -- "+
			"trie 59 MB'a karsi otomat 2,3 GB, 39 kat bellek riski)", onceki, sonraki)
	}
}

// ---------------------------------------------------------- 4c: canli trafik altinda reload

// TestCanliTrafikAltindaReload, gercek uretim olayini test eder: USOM
// listesi gunde bir kez tam takas ediliyor ve bu SORGULAR AKARKEN oluyor.
// Uc sey birden dogrulanir: (1) takas sirasinda yanlis karar uretilmiyor
// (eski goruntuyle devam etmek DOGRU, yarim goruntu gormek DEGIL), (2)
// veri yarisi yok (-race ile kosulmali), (3) reload suresi trafik altinda
// ne oluyor.
func TestCanliTrafikAltindaReload(t *testing.T) {
	if testing.Short() {
		t.Skip("uzun süreli testler kısa testlerde atlanır")
	}
	f := olcekliKaraListeKur(t, 1_000_000)

	dur := make(chan struct{})
	var wg sync.WaitGroup
	var yanlis, toplam atomic.Int64

	// Sorgu treni: takas boyunca kesintisiz sorgu.
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(taban int) {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-dur:
					return
				default:
				}
				qname := fmt.Sprintf("kara%d.olcum-liste.com", (taban*100_000+i)%1_000_000)
				// suankiDurum HER SORGUDA yeniden okunuyor -- ServeDNS de
				// boyle yapiyor (atomic.Pointer.Load).
				if _, engelli := kararVer(f.suankiDurum(), qname); !engelli {
					yanlis.Add(1)
				}
				toplam.Add(1)
			}
		}(g)
	}

	time.Sleep(200 * time.Millisecond) // tren hizlansin
	for r := 0; r < 3; r++ {
		t0 := time.Now()
		kurallariYukle(f)
		t.Logf("trafik altinda reload #%d: %s", r+1, time.Since(t0))
	}

	close(dur)
	wg.Wait()

	if y := yanlis.Load(); y > 0 {
		t.Errorf("takas sirasinda %d/%d sorgu YANLIS karar aldi", y, toplam.Load())
	}
	t.Logf("takas sirasinda %d sorgu islendi, hepsi dogru", toplam.Load())
}

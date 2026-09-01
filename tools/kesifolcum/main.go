// kesifolcum, Keşif Önerileri hattını GERÇEK OpenObserve verisiyle bir kez
// uçtan uca çalıştırıp (tara -> onayla) trie'nin dallanma/boyut/gecikme
// etkisini ölçen TEK SEFERLİK bir analiz aracı. Canlı querylog.db'ye HİÇ
// dokunmaz -- her zaman bir KOPYA üzerinde çalışır (bkz. -db bayrağı).
//
// Kullanım:
//
//	go run ./tools/kesifolcum -db <kopya-db-yolu> -corefile-dir <openobserve.env dizini>
package main

import (
	"database/sql"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
	"github.com/aydemirbrkay/coredns-lab/querylog"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

func main() {
	dbPath := flag.String("db", "", "kopya veritabani dosyasi (ZORUNLU -- canli querylog.db degil)")
	corefileDir := flag.String("corefile-dir", ".", "openobserve.env dosyasinin aranacagi dizin")
	o2Adres := flag.String("o2-adres", "http://127.0.0.1:5080", "openobserve adresi")
	o2Org := flag.String("o2-org", "default", "openobserve organizasyonu")
	o2Stream := flag.String("o2-stream", "dns_queries", "openobserve dns kayit stream'i")
	gerigidis := flag.Duration("gerigidis", 90*24*time.Hour, "ilk tam tarama icin checkpoint'in ne kadar geriye ayarlanacagi")
	sentetikN := flag.Int("sentetik-n", 1_000_000, "1M-olcek ekstrapolasyonu icin sentetik alan adi sayisi")
	flag.Parse()

	if *dbPath == "" {
		fmt.Fprintln(os.Stderr, "hata: -db zorunlu (canli querylog.db'nin bir KOPYASININ yolu)")
		os.Exit(1)
	}

	store, err := storage.Open(*dbPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "veritabani acilamadi:", err)
		os.Exit(1)
	}
	defer store.Close()

	kullanici, parola, err := querylog.KimlikOku(*corefileDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "openobserve kimligi okunamadi:", err)
		os.Exit(1)
	}
	istemci := storage.YeniObserveIstemci(*o2Adres, *o2Org, kullanici, parola)
	store.OpenObserveBagla(istemci, nil, *o2Stream, "")

	fmt.Println("=== 1. Baslangic durumu (mevcut katalog) ===")
	oncesi := trieRaporu(store)

	fmt.Printf("\n=== 2. Checkpoint %s geriye ayarlaniyor (tam gecmisi taramak icin) ===\n", *gerigidis)
	simdi := time.Now()
	if err := checkpointGeriAl(store.DB(), simdi.Add(-*gerigidis)); err != nil {
		fmt.Fprintln(os.Stderr, "checkpoint ayarlanamadi:", err)
		os.Exit(1)
	}

	fmt.Println("\n=== 3. Gecis A (isim eslesmesi) calistiriliyor ===")
	t0 := time.Now()
	yeniA, havuzA, err := store.KesifTaraIsimEslesmesi()
	sureA := time.Since(t0)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Gecis A basarisiz:", err)
	}
	fmt.Printf("yeni aday=%d, havuz_tasti=%v, sure=%s\n", yeniA, havuzA, sureA)

	fmt.Println("\n=== 4. Gecis B (zamansal korelasyon) calistiriliyor ===")
	t0 = time.Now()
	yeniB, havuzB, err := store.KesifTaraZamanselKorelasyon()
	sureB := time.Since(t0)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Gecis B basarisiz:", err)
	}
	fmt.Printf("yeni aday=%d, havuz_tasti=%v, sure=%s\n", yeniB, havuzB, sureB)

	fmt.Println("\n=== 5. Bulunan aday oneriler ===")
	oneriler, err := store.KesifOnerileri()
	if err != nil {
		fmt.Fprintln(os.Stderr, "oneriler okunamadi:", err)
		os.Exit(1)
	}
	if len(oneriler) == 0 {
		fmt.Println("(hic aday bulunamadi)")
	}
	var idler []int64
	for _, o := range oneriler {
		cdn := ""
		if o.PaylasimliCDN {
			cdn = " [paylasimli CDN]"
		}
		fmt.Printf("  #%d %-45s servis=%-15s yontem=%-20s gorulme=%-4d%s\n",
			o.ID, o.Domain, o.ServisID, o.Yontem, o.Gorulme, cdn)
		idler = append(idler, o.ID)
	}

	if len(idler) > 0 {
		fmt.Printf("\n=== 6. %d aday onaylaniyor (fqdn kapsaminda) ===\n", len(idler))
		if err := store.KesifTopluOnayla(idler, "olcum-araci", "fqdn"); err != nil {
			fmt.Fprintln(os.Stderr, "toplu onay basarisiz:", err)
			os.Exit(1)
		}
	} else {
		fmt.Println("\n=== 6. Onaylanacak aday yok, atlaniyor ===")
	}

	fmt.Println("\n=== 7. Onay sonrasi durum ===")
	sonrasi := trieRaporu(store)

	fmt.Println("\n=== 8. Once/sonra karsilastirma ===")
	karsilastir(oncesi, sonrasi)

	fmt.Println("\n=== 9. Arama (Bul) gecikmesi once/sonra ===")
	gecikmeKarsilastir(oncesi.trie, sonrasi.trie)

	fmt.Printf("\n=== 10. Sentetik %d-alan-adi ekstrapolasyonu (ayri, bellek-ici trie -- DB'ye YAZILMAZ) ===\n", *sentetikN)
	sentetikRapor(*sentetikN)

	fmt.Printf("\n=== 11. SQLite dosya boyutu ekstrapolasyonu (ayri, atilabilir DB) ===\n")
	dbBoyutRaporu(*sentetikN)
}

type trieDurum struct {
	satirSayisi int
	sayi        int
	dugum       int
	insaSuresi  time.Duration
	heapBaytKB  int64
	trie        *domainmatch.Trie[string]
}

func trieRaporu(store *storage.Store) trieDurum {
	girdiler, toplam, err := store.KategoriGirdileri(0, 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, "kategori girdileri okunamadi:", err)
		os.Exit(1)
	}

	runtime.GC()
	var m0 runtime.MemStats
	runtime.ReadMemStats(&m0)

	t0 := time.Now()
	tr := domainmatch.Yeni[string]()
	for _, g := range girdiler {
		tr.Ekle(g.Domain, g.ServisID)
	}
	insaSuresi := time.Since(t0)

	runtime.GC()
	var m1 runtime.MemStats
	runtime.ReadMemStats(&m1)

	d := trieDurum{
		satirSayisi: toplam,
		sayi:        tr.Sayi(),
		dugum:       tr.DugumSayisi(),
		insaSuresi:  insaSuresi,
		heapBaytKB:  int64(m1.HeapAlloc-m0.HeapAlloc) / 1024,
		trie:        tr,
	}
	fmt.Printf("kategori_domain satiri=%d, trie.Sayi()=%d, trie.DugumSayisi()=%d, insa suresi=%s, tahmini heap artisi=%d KB\n",
		d.satirSayisi, d.sayi, d.dugum, d.insaSuresi, d.heapBaytKB)
	return d
}

func karsilastir(once, sonra trieDurum) {
	fmt.Printf("satir      : %d -> %d (%+d)\n", once.satirSayisi, sonra.satirSayisi, sonra.satirSayisi-once.satirSayisi)
	fmt.Printf("Sayi()     : %d -> %d (%+d)\n", once.sayi, sonra.sayi, sonra.sayi-once.sayi)
	fmt.Printf("DugumSayisi: %d -> %d (%+d)\n", once.dugum, sonra.dugum, sonra.dugum-once.dugum)
	fmt.Printf("insa suresi: %s -> %s\n", once.insaSuresi, sonra.insaSuresi)
}

func gecikmeKarsilastir(once, sonra *domainmatch.Trie[string]) {
	const tekrar = 2_000_000
	sorgular := []string{
		"instagram.com",
		"cdn.bilinmeyen-marka-xyz123.net",
		"www.google.com",
	}
	for _, ad := range sorgular {
		t0 := time.Now()
		for i := 0; i < tekrar; i++ {
			once.Bul(ad)
		}
		nsOnce := time.Since(t0).Nanoseconds() / tekrar

		t0 = time.Now()
		for i := 0; i < tekrar; i++ {
			sonra.Bul(ad)
		}
		nsSonra := time.Since(t0).Nanoseconds() / tekrar

		fmt.Printf("  Bul(%-32s): once=%3d ns/op, sonra=%3d ns/op (fark=%+d ns)\n", ad, nsOnce, nsSonra, nsSonra-nsOnce)
	}
}

func sentetikRapor(n int) {
	runtime.GC()
	var m0 runtime.MemStats
	runtime.ReadMemStats(&m0)

	t0 := time.Now()
	tr := domainmatch.Yeni[int]()
	for i := 0; i < n; i++ {
		tr.Ekle(fmt.Sprintf("d%d.grp%d.olcum-sentetik.com", i, i%2000), i)
	}
	insaSuresi := time.Since(t0)

	runtime.GC()
	var m1 runtime.MemStats
	runtime.ReadMemStats(&m1)

	fmt.Printf("sentetik %d alan adi: Sayi()=%d, DugumSayisi()=%d, insa suresi=%s, tahmini heap artisi=%d MB\n",
		n, tr.Sayi(), tr.DugumSayisi(), insaSuresi, int64(m1.HeapAlloc-m0.HeapAlloc)/1024/1024)

	t0 = time.Now()
	const tekrar = 2_000_000
	for i := 0; i < tekrar; i++ {
		tr.Bul("d500000.grp500.olcum-sentetik.com")
	}
	fmt.Printf("sentetik trie Bul() gecikmesi: %d ns/op\n", time.Since(t0).Nanoseconds()/tekrar)
}

// dbBoyutRaporu, ATILABILIR bir SQLite dosyasina gercek KategoriYaz yolundan
// bir miktar sentetik satir yazip dosya boyutu artisini olcer, sonra bunu
// n'e ekstrapole eder. Gercek kopya DB'ye ASLA dokunmuyor -- kendi gecici
// dosyasini acar ve isi bitince siler.
func dbBoyutRaporu(n int) {
	const olcumSatiri = 50_000

	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("kesifolcum-boyut-%d.db", time.Now().UnixNano()))
	defer func() {
		os.Remove(tmp)
		os.Remove(tmp + "-shm")
		os.Remove(tmp + "-wal")
	}()

	st, err := storage.Open(tmp)
	if err != nil {
		fmt.Fprintln(os.Stderr, "olcum db'si acilamadi:", err)
		return
	}
	defer st.Close()

	// Semanin kendisi (bos tablolar/indeksler) de yer kaplar -- baseline
	// bunu disarida birakmak icin schema kurulduktan, veri yazilmadan ONCE
	// alinir.
	checkpoint(st.DB())
	taban := dosyaBoyutu(tmp)

	girdiler := make([]storage.KategoriGirdisi, olcumSatiri)
	for i := 0; i < olcumSatiri; i++ {
		girdiler[i] = storage.KategoriGirdisi{
			Domain:   fmt.Sprintf("d%d.grp%d.olcum-boyut.com", i, i%2000),
			Kategori: "olcum",
			ServisID: "",
		}
	}
	if err := st.KategoriYaz(girdiler, "katalog"); err != nil {
		fmt.Fprintln(os.Stderr, "sentetik yazim basarisiz:", err)
		return
	}
	checkpoint(st.DB())
	dolu := dosyaBoyutu(tmp)

	baytBasinaSatir := float64(dolu-taban) / float64(olcumSatiri)
	fmt.Printf("olcum: %d satir yazildi, dosya %d -> %d bayt (%.1f bayt/satir)\n",
		olcumSatiri, taban, dolu, baytBasinaSatir)
	fmt.Printf("ekstrapolasyon (dogrusal, %d satir icin): ~%.1f MB\n",
		n, baytBasinaSatir*float64(n)/1024/1024)
}

func checkpoint(db *sql.DB) {
	db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
}

func dosyaBoyutu(yol string) int64 {
	fi, err := os.Stat(yol)
	if err != nil {
		return 0
	}
	return fi.Size()
}

func checkpointGeriAl(db *sql.DB, an time.Time) error {
	_, err := db.Exec(`
		INSERT INTO kesif_durum (id, son_tarama_a, son_tarama_b) VALUES (1, ?, ?)
		ON CONFLICT(id) DO UPDATE SET son_tarama_a = excluded.son_tarama_a, son_tarama_b = excluded.son_tarama_b`,
		an.UTC().Format("2006-01-02 15:04:05.000"), an.UTC().Format("2006-01-02 15:04:05.000"))
	return err
}

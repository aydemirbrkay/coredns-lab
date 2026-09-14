// katalogolcum, yeni bir katalog kaynagi (HaGeZi dosyasi vb.) eklemeden
// once/sonra kategori_domain Trie'sinin (RAM/dugum sayisi) etkisini
// tahmin degil GERCEK veriyle OLCER (bkz. plan madde 5).
//
// Canli querylog.db'ye HIC dokunmaz -- her zaman bir KOPYA uzerinde
// calisir (bkz. -db bayragi).
//
// Kullanim:
//
//	go run ./tools/katalogolcum -db <kopya-db-yolu> -kaynak hagezi -force
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

func main() {
	dbPath := flag.String("db", "", "kopya veritabani dosyasi (ZORUNLU -- canli querylog.db degil)")
	kaynak := flag.String("kaynak", "hagezi", "olculecek kaynak: adguard | hagezi | tekdosya")
	adres := flag.String("adres", "", "tekdosya modunda ZORUNLU: tam URL (orn. iki secenegi karsilastirmak icin -- doh.txt vs doh-vpn-proxy-bypass.txt -- bu araci IKI FARKLI kopya DB'ye karsi, her seferinde farkli -adres ile calistirin)")
	kategori := flag.String("kategori", "", "tekdosya modunda ZORUNLU: girdilerin yazilacagi kategori")
	force := flag.Bool("force", false, "ETag onbellegini yoksayip kosulsuz indir (aksi halde ikinci calistirmada 304 alip HICBIR SEY OLCEMEZSINIZ)")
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

	fmt.Println("=== 1. Baslangic durumu ===")
	once := trieRaporu(store)

	ctx := context.Background()
	switch *kaynak {
	case "adguard":
		k := &storage.KatalogKaynagi{}
		servisler, girdiler, degisti, ierr := k.Indir(ctx, store, *force)
		if ierr != nil {
			fmt.Fprintln(os.Stderr, "AdGuard indirilemedi:", ierr)
			os.Exit(1)
		}
		if !degisti {
			fmt.Println("AdGuard: degismedi (304) -- olcum icin -force kullanin")
		} else if n, werr := store.KatalogIceAktar(servisler, girdiler); werr != nil {
			fmt.Fprintln(os.Stderr, "KatalogIceAktar:", werr)
			os.Exit(1)
		} else {
			fmt.Printf("AdGuard: %d servis, %d alan adi ice aktarildi\n", len(servisler), n)
		}
	case "hagezi":
		k := &storage.HaGeZiKaynagi{}
		girdiler, ierr := k.Indir(ctx, store, *force)
		if len(girdiler) > 0 {
			if werr := store.KategoriYaz(girdiler, storage.KaynakKatalogHaGeZi); werr != nil {
				fmt.Fprintln(os.Stderr, "KategoriYaz:", werr)
				os.Exit(1)
			}
			fmt.Printf("HaGeZi: %d alan adi ice aktarildi\n", len(girdiler))
		} else {
			fmt.Println("HaGeZi: hicbir dosya degismedi (304) -- olcum icin -force kullanin")
		}
		if ierr != nil {
			fmt.Fprintln(os.Stderr, "HaGeZi kismen basarisiz (yukaridaki sonuc kismi olabilir):", ierr)
		}
	case "tekdosya":
		// Tek bir adblock-formatli URL'nin etkisini olcer -- orn. HaGeZi'nin
		// doh.txt (dar) ile doh-vpn-proxy-bypass.txt (genis) secenekleri
		// arasinda ONCEDEN karar vermek icin (bkz. plan madde 2).
		if *adres == "" || *kategori == "" {
			fmt.Fprintln(os.Stderr, "hata: tekdosya modunda -adres ve -kategori zorunlu")
			os.Exit(1)
		}
		govde, degisti, ierr := store.ConditionalGet(ctx, nil, *adres, "olcum_tekdosya", 32<<20, *force)
		if ierr != nil {
			fmt.Fprintln(os.Stderr, "indirilemedi:", ierr)
			os.Exit(1)
		}
		if !degisti {
			fmt.Println("degismedi (304) -- olcum icin -force kullanin")
			break
		}
		girdiler := storage.AdblockGovdesiniAyristir(govde, *kategori)
		if werr := store.KategoriYaz(girdiler, storage.KaynakElle); werr != nil {
			fmt.Fprintln(os.Stderr, "KategoriYaz:", werr)
			os.Exit(1)
		}
		fmt.Printf("tekdosya (%s): %d alan adi ice aktarildi\n", *adres, len(girdiler))
	default:
		fmt.Fprintln(os.Stderr, "gecersiz -kaynak (adguard|hagezi|tekdosya olmali):", *kaynak)
		os.Exit(1)
	}

	fmt.Println("\n=== 2. Sonrasi durum ===")
	sonra := trieRaporu(store)
	karsilastir(once, sonra)
}

type trieDurum struct {
	satirSayisi int
	sayi        int
	dugum       int
	insaSuresi  time.Duration
	heapBaytKB  int64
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
	fmt.Printf("tahmini heap artisi: %d KB -> %d KB\n", once.heapBaytKB, sonra.heapBaytKB)
}

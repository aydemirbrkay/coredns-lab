// yukveriuret, Bolum 5 (uctan uca throughput testi) icin AYRI bir
// yuktest.db'ye toplu seed yapar -- bkz.
// docs/2026-09-10-yuk-bellek-dogruluk-test-plani.md Bolum 5a.
//
// Canli data/querylog.db'ye HIC dokunmaz -- her zaman kendi -db bayragiyla
// verilen, tercihen ayri bir dosyaya yazar. Gercek AdGuard/HaGeZi ice
// aktarim yoluyla AYNI deseni kullanir (N domain -> 1 kategori -> TEK bir
// kural, bkz. storage/katalog.go KatalogIceAktar) -- milyonlarca Kural
// satiri yazmiyor.
//
// Kullanim:
//
//	go run ./tools/yukveriuret -db yuktest.db -n 1000000
//	go run ./tools/yukveriuret -db yuktest.db -n 1000000 -engelle
package main

import (
	"bufio"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

func main() {
	dbPath := flag.String("db", "yuktest.db", "yuk testi icin ayri sqlite db (CANLI querylog.db DEGIL)")
	n := flag.Int("n", 1_000_000, "sentetik kategori kaydi sayisi")
	engelle := flag.Bool("engelle", false, "kategoriye TEK bir deny kurali da ekle (gercekten bloklanan trafik olcumu icin)")
	queryFile := flag.String("queries", "tools/yukveriuret/sorgular.txt", "ornek sorgu listesi")
	flag.Parse()

	store, err := storage.Open(*dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()

	girdiler := make([]storage.KategoriGirdisi, *n)
	simdi := time.Now()
	for i := 0; i < *n; i++ {
		girdiler[i] = storage.KategoriGirdisi{
			Domain:   fmt.Sprintf("d%d.grp%d.yuk-testi.com", i, i%2000),
			Kategori: "yuk-testi",
			Eklendi:  simdi,
		}
	}

	t0 := time.Now()
	if err := store.KategoriYaz(girdiler, storage.KaynakElle); err != nil {
		log.Fatalf("KategoriYaz: %v", err)
	}
	log.Printf("%d kayit %s surede yazildi -> %s", *n, time.Since(t0), *dbPath)

	// TEK kural TUM listeyi bloklar (bkz. plan 4a) -- milyonlarca Kural
	// satiri gereksiz.
	if *engelle {
		if _, err := store.KuralEkle(storage.Kural{
			HedefTipi: "kategori", Hedef: "yuk-testi", Aksiyon: karar.Deny,
		}); err != nil {
			log.Fatalf("KuralEkle: %v", err)
		}
		log.Println("kategori 'yuk-testi' icin deny kurali eklendi")
	}

	if f, err := os.Create(*queryFile); err == nil {
		w := bufio.NewWriter(f)
		for i := 0; i < 20; i++ {
			fmt.Fprintf(w, "d%d.grp%d.yuk-testi.com\n", i*1000, (i*1000)%2000)
		}
		w.Flush()
		f.Close()
	} else {
		log.Printf("uyari: ornek sorgu dosyasi yazilamadi (%s): %v", *queryFile, err)
	}
}

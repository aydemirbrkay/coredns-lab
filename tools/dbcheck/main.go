// dbcheck, querylog.db'yi komut satirindan gozle kontrol etmek icin.
// DB Browser for SQLite kurulu degilse M2'nin "bitti kriteri"ni bununla
// dogrulayabilirsin.
//
//	go run ./tools/dbcheck -db querylog.db -limit 20
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/aydemirbrkay/coredns-lab/storage"
)

func main() {
	dbPath := flag.String("db", "querylog.db", "veritabani dosyasi")
	limit := flag.Int("limit", 20, "gosterilecek kayit sayisi")
	client := flag.String("client", "", "istemci IP'sine gore filtrele")
	decision := flag.String("decision", "", "karara gore filtrele (allow/block)")
	search := flag.String("q", "", "alan adinda ara")
	window := flag.Duration("since", 24*time.Hour, "ozet penceresi")
	checkpoint := flag.Bool("checkpoint", false,
		"WAL'i ana dosyaya isle; DB Browser / VS Code gibi harici araclar icin")
	flag.Parse()

	store, err := storage.Open(*dbPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "veritabani acilamadi:", err)
		os.Exit(1)
	}
	defer store.Close()

	// WAL modunda yeni kayitlar bir sure -wal dosyasinda bekler. dbcheck ve
	// DB Browser gercek SQLite motorunu kullandigi icin ikisini birlestirip
	// okur, ama dosyayi ham olarak okuyan araclar (WebAssembly tabanli
	// goruntuleyiciler) WAL'i uygulamaz ve eksik veri gosterir. TRUNCATE kipi
	// WAL'i ana dosyaya isleyip -wal dosyasini sifirlar.
	if *checkpoint {
		var busy, walPages, moved int
		err := store.DB().
			QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").
			Scan(&busy, &walPages, &moved)
		if err != nil {
			fmt.Fprintln(os.Stderr, "checkpoint basarisiz:", err)
			os.Exit(1)
		}
		// Sayac yerine -wal dosyasinin son boyutunu bildiriyoruz: baglanti
		// acilirken SQLite kendiliginden checkpoint yapmis olabilir, o zaman
		// tasinan sayfa sayisi 0 cikar ama is bitmistir. Kullaniciyi
		// ilgilendiren tek sey -wal'in bosalip bosalmadigi.
		_ = walPages
		left := int64(-1)
		if fi, err := os.Stat(*dbPath + "-wal"); err == nil {
			left = fi.Size()
		}
		switch {
		case left == 0:
			fmt.Printf("checkpoint tamam: -wal bosaldi, tum kayitlar %s icinde\n\n", *dbPath)
		case busy != 0:
			fmt.Printf("checkpoint kismi kaldi (baska baglanti mesgul), -wal: %d byte\n\n", left)
		default:
			fmt.Printf("checkpoint: %d sayfa islendi, -wal: %d byte\n\n", moved, left)
		}
	}

	since := time.Now().Add(-*window)

	st, err := store.Stats(storage.StatsFilter{Since: since, ClientIP: *client})
	if err != nil {
		fmt.Fprintln(os.Stderr, "ozet alinamadi:", err)
		os.Exit(1)
	}
	fmt.Printf("son %s: %d sorgu, %d engel, %d bypass, %d cihaz (%d aktif)\n\n",
		*window, st.Total, st.Blocked, st.Bypass, st.Devices, st.Active)

	devs, err := store.Devices(storage.DeviceFilter{Since: since})
	if err != nil {
		fmt.Fprintln(os.Stderr, "cihazlar alinamadi:", err)
		os.Exit(1)
	}
	if len(devs) > 0 {
		fmt.Println("CIHAZLAR")
		for _, d := range devs {
			fmt.Printf("  %-16s %6d sorgu  son: %s\n",
				d.ClientIP, d.Queries, d.LastSeen.Format("15:04:05"))
		}
		fmt.Println()
	}

	if len(st.TopDomains) > 0 {
		fmt.Println("EN COK SORULAN")
		for _, d := range st.TopDomains {
			fmt.Printf("  %-40s %d\n", d.Domain, d.Count)
		}
		fmt.Println()
	}

	rows, err := store.Query(storage.QueryFilter{
		ClientIP:  *client,
		Decision:  *decision,
		QNameLike: *search,
		Limit:     *limit,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "sorgu basarisiz:", err)
		os.Exit(1)
	}

	fmt.Printf("SON %d KAYIT\n", len(rows))
	for _, e := range rows {
		fmt.Printf("  %s  %-16s %-5s %-40s %-9s %-6s %6.1fms %v\n",
			e.TS.Format("15:04:05"), e.ClientIP, e.QType, e.QName,
			e.Rcode, e.Decision, e.LatencyMS, e.Answers)
	}
}

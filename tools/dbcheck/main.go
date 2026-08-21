// dbcheck, querylog.db (cihaz adlari, gizleme listesi) VE OpenObserve'deki
// (dns_queries stream) kayitlari komut satirindan gozle kontrol etmek icin.
// DB Browser for SQLite kurulu degilse M2'nin "bitti kriteri"ni bununla
// dogrulayabilirsin.
//
// Gorev 9a'dan once dns_queries de SQLite'taydi; gocten sonra Stats/
// Devices/Query artik OpenObserve'e HTTP uzerinden gidiyor, bu yuzden
// aractan once tools/openobserve-baslat.ps1 calistirilmis olmali.
//
//	go run ./tools/dbcheck -db querylog.db -limit 20
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/aydemirbrkay/coredns-lab/querylog"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

func main() {
	dbPath := flag.String("db", "querylog.db", "veritabani dosyasi (cihaz adlari + gizleme listesi)")
	limit := flag.Int("limit", 20, "gosterilecek kayit sayisi")
	client := flag.String("client", "", "istemci IP'sine gore filtrele")
	decision := flag.String("decision", "", "karara gore filtrele (allow/block)")
	search := flag.String("q", "", "alan adinda ara")
	window := flag.Duration("since", 24*time.Hour, "ozet penceresi")
	checkpoint := flag.Bool("checkpoint", false,
		"WAL'i ana dosyaya isle; DB Browser / VS Code gibi harici araclar icin")
	// o2Adres/o2Org/o2Stream varsayilanlari querylog/setup.go:defaultO2Config
	// ile AYNI DEGERLER -- Corefile'da "openobserve { ... }" alt blogu hic
	// yazilmamissa (bugunku Corefile'daki durum) uretimde de bu degerler
	// kullanilir. Buradaki tekrar yalnizca DUZ SABIT DEGERLER (parsing
	// mantigi degil), degisirse iki yerin senkron kalmasi kolay.
	o2Adres := flag.String("o2-adres", "http://127.0.0.1:5080", "openobserve adresi")
	o2Org := flag.String("o2-org", "default", "openobserve organizasyonu")
	o2Stream := flag.String("o2-stream", "dns_queries", "openobserve dns kayit stream'i")
	corefileDir := flag.String("corefile-dir", ".",
		"openobserve.env dosyasinin aranacagi dizin (Corefile ile ayni dizin olmali)")
	flag.Parse()

	store, err := storage.Open(*dbPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "veritabani acilamadi:", err)
		os.Exit(1)
	}
	defer store.Close()

	// OpenObserve baglantisini kur. Bunsuz Stats/Devices/Query her zaman
	// storage.ErrObserveYok donerdi (bugune kadarki kirik davranis) --
	// OpenObserveBagla hic cagrilmiyordu. Kuyruk BILEREK nil: dbcheck
	// salt okunur bir arac, WriteBatch hic cagirmiyor, ve Query/Stats/
	// Devices/EskiKayitlariSil kuyruga hic dokunmuyor (bkz. storage/
	// store.go, storage/kuyruk.go:TahliyeTuru). Gercek bir kuyruk dizini
	// acmak bu aracin sundugu deger karsisinda gereksiz bir yan etki
	// olurdu.
	kullanici, parola, kerr := querylog.KimlikOku(*corefileDir)
	if kerr != nil {
		fmt.Fprintln(os.Stderr, "OpenObserve'e baglanilamadi: kimlik bilgisi okunamadi:", kerr)
		fmt.Fprintln(os.Stderr, "tools/openobserve-baslat.ps1 calistirildi mi?")
		os.Exit(1)
	}
	istemci := storage.YeniObserveIstemci(*o2Adres, *o2Org, kullanici, parola)
	// denetimStream BILEREK bos: dbcheck denetim kaydi yazmiyor (DenetimYaz
	// hic cagirmiyor), yalnizca dns_queries stream'ini okuyor.
	store.OpenObserveBagla(istemci, nil, *o2Stream, "")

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
		openobserveHata("ozet alinamadi", err)
	}
	fmt.Printf("son %s: %d sorgu, %d engel, %d bypass, %d cihaz (%d aktif)\n\n",
		*window, st.Total, st.Blocked, st.Bypass, st.Devices, st.Active)

	devs, err := store.Devices(storage.DeviceFilter{Since: since})
	if err != nil {
		openobserveHata("cihazlar alinamadi", err)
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
		openobserveHata("sorgu basarisiz", err)
	}

	fmt.Printf("SON %d KAYIT\n", len(rows))
	for _, e := range rows {
		fmt.Printf("  %s  %-16s %-5s %-40s %-9s %-6s %6.1fms %v\n",
			e.TS.Format("15:04:05"), e.ClientIP, e.QType, e.QName,
			e.Rcode, e.Decision, e.LatencyMS, e.Answers)
	}
}

// openobserveHata, Stats/Devices/Query'den gelen bir hatayi ANLASILIR bir
// mesajla basip cikar. Bu ucu OpenObserveBagla cagirildiktan sonra
// cagirilan cagriler artik AGA gidiyor (bkz. Gorev 9b) -- hata genelde
// "servis kapali" ya da "kimlik bilgisi yanlis" anlamina gelir, ciplak Go
// hatasi (orn. "dial tcp ...: connectex...") kullaniciya hicbir sey
// anlatmaz.
func openobserveHata(baglam string, err error) {
	fmt.Fprintf(os.Stderr, "OpenObserve'e baglanilamadi: %s: %v\n", baglam, err)
	fmt.Fprintln(os.Stderr, "tools/openobserve-baslat.ps1 calistirildi mi?")
	os.Exit(1)
}

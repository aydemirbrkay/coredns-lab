// yukteknik, Grup 7 (olcek sertlestirmesi) icin yuk testi araci.
//
// tools/dnsprobe ile AYNI gecikme olcum yontemini kullanir (bkz.
// istatistik.go:yuzdelik) ama iki ek olcum ekler -- Grup 7.5'in kabul
// kriterinin GEREKTIRDIGI, dnsprobe'da olmayan sinyaller:
//
//   - DUSEN KAYIT: panelin /api/health ucundan (kimlik dogrulamali,
//     -cookie ile gecirilir) test ONCESI/SONRASI "dusen" sayacinin
//     farki -- Sink.Push kuyruk doluyken kaydi SESSIZCE dusurur (bkz.
//     querylog/sink.go), bu fark sifir olmali.
//   - GC DURAKLAMASI: prometheus /metrics ucundan (bkz. main.go:
//     ourPlugins, prometheus zaten core/plugin ile gomulu) Go
//     runtime'inin standart go_gc_duration_seconds_sum/count
//     sayaclarinin farki -- test suresince CoreDNS surecinde ne kadar
//     GC duraklamasi oldugunu gosterir.
//
// Kullanim:
//
//	go run ./tools/yukteknik -server 127.0.0.1:53 -sure 30s -c 64 \
//	    -metrics http://127.0.0.1:9153/metrics \
//	    -health http://127.0.0.1:8080/api/health -cookie "oturum=..."
//
// -metrics ve -health BILEREK ISTEGE BAGLI: ikisi de verilmezse arac
// yine calisir, yalnizca o iki kontrolu "KONTROL EDILMEDI" olarak
// isaretler -- yuk testinin gecikme olcumu icin bir panel/prometheus
// baglantisi ZORUNLU degil.
package main

import (
	"flag"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/miekg/dns"
)

// varsayilanAlanlar, gercekci bir trafik karisimini simule eder: bilinen
// bir servis (trie sonek eslesmesi), bir alt alan adi (PSL kimlik
// etiketi cikarma), bilinmeyen bir domain (hicbir kural eslesmez, "kural
// yok" yolu) -- boylece tek bir "en hizli yol" degil, dnsfilter'in
// GERCEKTE gordugu cesitlilik test ediliyor.
var varsayilanAlanlar = []string{
	"instagram.com", "www.instagram.com", "cdninstagram.com",
	"twitch.tv", "video-edge.twitch.tv", "youtube.com",
	"donanimarsivi.com", "forum.donanimarsivi.com",
	"ornek-yuk-testi-alani.example", "bilinmeyen-marka-testi.example",
}

func main() {
	server := flag.String("server", "127.0.0.1:53", "DNS sunucu adres:port")
	metrics := flag.String("metrics", "", "prometheus /metrics adresi (bos ise GC olcumu atlanir), orn. http://127.0.0.1:9153/metrics")
	health := flag.String("health", "", "panel /api/health adresi (bos ise dusen kayit kontrolu atlanir), orn. http://127.0.0.1:8080/api/health")
	cookie := flag.String("cookie", "", "panel oturum cerezi (health icin gerekli)")
	sure := flag.Duration("sure", 10*time.Second, "yuk testi suresi")
	conc := flag.Int("c", 32, "es zamanli istemci sayisi")
	reuse := flag.Bool("reuse", false, "her goroutine baglantiyi BIR KEZ acip tekrar kullansin (varsayilan: HER sorguda yeni soket, bkz. plan 5c Windows notu -- yuksek -c'de gercek darbogazin sunucu mu istemci mi oldugunu ayirt etmek icin -reuse=true kullan)")
	flag.Parse()

	fmt.Printf("yuk testi: sunucu=%s sure=%s es-zamanli=%d baglanti-tekrar-kullan=%v\n", *server, *sure, *conc, *reuse)

	oncekiGC, gcOk := gcOlcumuAl(*metrics)
	oncekiDusen, saglikOk := dusenKayitAl(*health, *cookie)

	gecikmeler, basarili, hatali := yukUret(*server, *sure, *conc, *reuse)

	sonrakiGC, _ := gcOlcumuAl(*metrics)
	sonrakiDusen, _ := dusenKayitAl(*health, *cookie)

	ozet := gecikmeleriOzetle(gecikmeler)
	fmt.Printf("\n%d basarili, %d hatali sorgu (%.0f sorgu/sn)\n",
		basarili, hatali, float64(basarili+hatali)/sure.Seconds())
	fmt.Printf("gecikme  min %.2fms  p50 %.2fms  p95 %.2fms  p99 %.2fms  max %.2fms\n",
		ozet.Min, ozet.P50, ozet.P95, ozet.P99, ozet.Maks)

	sonuçBasarili := true

	if saglikOk {
		fark := sonrakiDusen - oncekiDusen
		durum := "OK"
		if fark != 0 {
			durum = "BASARISIZ"
			sonuçBasarili = false
		}
		fmt.Printf("dusen kayit (test suresince): %.0f [%s]\n", fark, durum)
	} else {
		fmt.Println("dusen kayit: KONTROL EDILMEDI (-health ve -cookie verilmedi ya da erisilemedi)")
	}

	if gcOk {
		sureFarki := sonrakiGC.toplamSure - oncekiGC.toplamSure
		sayiFarki := sonrakiGC.sayi - oncekiGC.sayi
		fmt.Printf("GC duraklamasi (test suresince): %.0f dongu, toplam %.2fms\n",
			sayiFarki, sureFarki*1000)
	} else {
		fmt.Println("GC duraklamasi: KONTROL EDILMEDI (-metrics verilmedi ya da erisilemedi)")
	}

	if hatali > 0 {
		fmt.Printf("UYARI: %d sorgu basarisiz oldu\n", hatali)
		sonuçBasarili = false
	}

	if !sonuçBasarili {
		os.Exit(1)
	}
}

// yukUret, sure boyunca conc es zamanli goroutine ile varsayilanAlanlar'dan
// rastgele secilen adlara A sorgusu atar. Doner: milisaniye gecikme
// dilimi, basarili sorgu sayisi, hatali sorgu sayisi.
//
// reuse=false (varsayilan): HER sorguda Client.Exchange yeni bir UDP
// soketi acip kapatiyor -- yuksek -c'de Windows'ta soket acma hizi
// darbogaz olabiliyor (bkz. plan 5c). reuse=true: her goroutine
// baglantiyi DONGUDEN ONCE bir kez acar (Client.Dial) ve tum sorgularinda
// AYNI baglantiyi (ExchangeWithConn) kullanir -- soket acma maliyeti
// olcumden cikar, kalan gecikme/QPS tavani DAHA COK sunucu tarafini
// yansitir.
func yukUret(server string, sure time.Duration, conc int, reuse bool) (gecikmelerMs []float64, basarili, hatali int64) {
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		bas atomic.Int64
		hat atomic.Int64
	)

	bitis := time.Now().Add(sure)
	for i := 0; i < conc; i++ {
		wg.Add(1)
		go func(tohum int64) {
			defer wg.Done()
			istemci := &dns.Client{Timeout: 5 * time.Second}
			kaynak := rand.New(rand.NewSource(tohum))

			var conn *dns.Conn
			if reuse {
				var err error
				conn, err = istemci.Dial(server)
				if err != nil {
					hat.Add(1)
					return
				}
				defer conn.Close()
			}

			for time.Now().Before(bitis) {
				ad := varsayilanAlanlar[kaynak.Intn(len(varsayilanAlanlar))]
				m := new(dns.Msg)
				m.SetQuestion(dns.Fqdn(ad), dns.TypeA)

				var (
					rtt time.Duration
					err error
				)
				if reuse {
					_, rtt, err = istemci.ExchangeWithConn(m, conn)
				} else {
					_, rtt, err = istemci.Exchange(m, server)
				}
				if err != nil {
					hat.Add(1)
					continue
				}
				bas.Add(1)
				ms := float64(rtt.Microseconds()) / 1000
				mu.Lock()
				gecikmelerMs = append(gecikmelerMs, ms)
				mu.Unlock()
			}
		}(int64(i) + 1)
	}
	wg.Wait()

	return gecikmelerMs, bas.Load(), hat.Load()
}

// gcOlcumu, go_gc_duration_seconds_{sum,count} sayaclarinin bir aninki
// degeri.
type gcOlcumu struct {
	toplamSure float64 // saniye
	sayi       float64
}

// gcOlcumuAl, prometheus /metrics ucundan Go runtime GC sayaclarini
// okur. adres bos ise (bkz. -metrics) ya da erisilemezse ok=false doner
// -- yuk testi bu durumda GC kontrolunu atlar, HATA VERMEZ.
func gcOlcumuAl(adres string) (gcOlcumu, bool) {
	if adres == "" {
		return gcOlcumu{}, false
	}
	govde, err := metrikGovdesiGetir(adres, "")
	if err != nil {
		return gcOlcumu{}, false
	}
	sure, ok1 := metrikDegeriBul(govde, "go_gc_duration_seconds_sum")
	sayi, ok2 := metrikDegeriBul(govde, "go_gc_duration_seconds_count")
	if !ok1 || !ok2 {
		return gcOlcumu{}, false
	}
	return gcOlcumu{toplamSure: sure, sayi: sayi}, true
}

// dusenKayitAl, panelin /api/health ucundan kayit.dusen sayacini okur.
// adres ya da cookie bos ise (bkz. -health/-cookie) ya da erisilemezse
// ok=false doner.
func dusenKayitAl(adres, cookie string) (float64, bool) {
	if adres == "" || cookie == "" {
		return 0, false
	}
	govde, err := metrikGovdesiGetir(adres, cookie)
	if err != nil {
		return 0, false
	}
	// /api/health JSON doner, Prometheus metin bicimi DEGIL -- basit bir
	// dize aramasiyla "dusen":<sayi> alanini cikariyoruz (tam bir JSON
	// ayristirici gerekmez, tek alan lazim).
	return jsonSayiAlaniBul(govde, `"dusen":`)
}

// metrikGovdesiGetir, adrese GET istegi atip govdeyi metin olarak doner.
// cookie bos DEGILSE Cookie basligina eklenir (health icin gerekli).
func metrikGovdesiGetir(adres, cookie string) (string, error) {
	istek, err := http.NewRequest(http.MethodGet, adres, nil)
	if err != nil {
		return "", err
	}
	if cookie != "" {
		istek.Header.Set("Cookie", cookie)
	}
	istemci := &http.Client{Timeout: 5 * time.Second}
	cevap, err := istemci.Do(istek)
	if err != nil {
		return "", err
	}
	defer cevap.Body.Close()
	if cevap.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", cevap.StatusCode)
	}
	b, err := io.ReadAll(cevap.Body)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

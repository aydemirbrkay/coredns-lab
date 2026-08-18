// dnsprobe, sunucuya port belirterek DNS sorgusu atar.
//
// Windows'un nslookup'i -port= ile her ortamda calismiyor; bu arac hem
// standart port disi testler hem de gecikme olcumu icin.
//
//	go run ./tools/dnsprobe -server 127.0.0.1:53 instagram.com
//	go run ./tools/dnsprobe -server 127.0.0.1:15353 -n 200 -c 8 -quiet example.com
package main

import (
	"flag"
	"fmt"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/miekg/dns"
)

func main() {
	server := flag.String("server", "127.0.0.1:53", "sunucu adres:port")
	qtype := flag.String("type", "A", "sorgu tipi (A, AAAA, HTTPS...)")
	n := flag.Int("n", 1, "her alan adi icin tekrar sayisi")
	conc := flag.Int("c", 1, "es zamanli istek sayisi")
	quiet := flag.Bool("quiet", false, "tek tek satirlari basma, sadece ozet")
	flag.Parse()

	names := flag.Args()
	if len(names) == 0 {
		names = []string{"example.com"}
	}

	qt, ok := dns.StringToType[*qtype]
	if !ok {
		fmt.Fprintf(os.Stderr, "bilinmeyen sorgu tipi: %s\n", *qtype)
		os.Exit(2)
	}

	type job struct{ name string }
	jobs := make(chan job)

	var (
		mu      sync.Mutex
		rtts    []float64
		failed  atomic.Int64
		total   atomic.Int64
		wg      sync.WaitGroup
		started = time.Now()
	)

	for i := 0; i < *conc; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := &dns.Client{Timeout: 5 * time.Second}
			for j := range jobs {
				m := new(dns.Msg)
				m.SetQuestion(dns.Fqdn(j.name), qt)

				r, rtt, err := c.Exchange(m, *server)
				total.Add(1)
				if err != nil {
					failed.Add(1)
					if !*quiet {
						fmt.Printf("%-30s HATA: %v\n", j.name, err)
					}
					continue
				}

				ms := float64(rtt.Microseconds()) / 1000
				mu.Lock()
				rtts = append(rtts, ms)
				mu.Unlock()

				if !*quiet {
					var ips []string
					for _, rr := range r.Answer {
						switch v := rr.(type) {
						case *dns.A:
							ips = append(ips, v.A.String())
						case *dns.AAAA:
							ips = append(ips, v.AAAA.String())
						}
					}
					fmt.Printf("%-30s %-9s %6.1fms %v\n",
						j.name, dns.RcodeToString[r.Rcode], ms, ips)
				}
			}
		}()
	}

	for i := 0; i < *n; i++ {
		for _, name := range names {
			jobs <- job{name}
		}
	}
	close(jobs)
	wg.Wait()

	elapsed := time.Since(started)
	sort.Float64s(rtts)

	fmt.Printf("\n%d sorgu, %d hata, %.1fs (%.0f sorgu/sn)\n",
		total.Load(), failed.Load(), elapsed.Seconds(),
		float64(total.Load())/elapsed.Seconds())
	if len(rtts) > 0 {
		fmt.Printf("gecikme  min %.1fms  ortanca %.1fms  p95 %.1fms  max %.1fms\n",
			rtts[0], pct(rtts, 50), pct(rtts, 95), rtts[len(rtts)-1])
	}
	if failed.Load() > 0 {
		os.Exit(1)
	}
}

func pct(sorted []float64, p int) float64 {
	if len(sorted) == 0 {
		return 0
	}
	i := p * len(sorted) / 100
	if i >= len(sorted) {
		i = len(sorted) - 1
	}
	return sorted[i]
}

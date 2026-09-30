// Gecici dogrulama sondasi: verilen sunucuya bir DNS sorgusu atar ve
// yaniti yazar. nslookup yerine miekg/dns kullaniliyor.
//
//	go run ./tools/dnssonda 127.0.0.1:15353 instagram.com A
package main

import (
	"fmt"
	"os"
	"time"

	"github.com/miekg/dns"
)

func main() {
	sunucu, ad, tip := os.Args[1], dns.Fqdn(os.Args[2]), os.Args[3]

	m := new(dns.Msg)
	m.SetQuestion(ad, dns.StringToType[tip])

	istemci := &dns.Client{Timeout: 5 * time.Second}
	cevap, sure, err := istemci.Exchange(m, sunucu)
	if err != nil {
		fmt.Printf("HATA %s %s: %v\n", ad, tip, err)
		os.Exit(1)
	}

	fmt.Printf("%-34s %-6s -> %-10s (%v)\n", ad, tip, dns.RcodeToString[cevap.Rcode], sure.Round(time.Millisecond))
	for _, rr := range cevap.Answer {
		fmt.Printf("    %s\n", rr.String())
	}
	if len(cevap.Answer) == 0 {
		fmt.Println("    (cevap bolumu bos)")
	}
}

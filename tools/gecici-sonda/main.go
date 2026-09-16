// Komut gecici-sonda, yerel CoreDNS'e (Corefile.test, port 15353) tek bir
// A sorgusu gönderir. nslookup -port='in bu projede DOĞRULANMIŞ yalancı
// "No response" davranışı yüzünden var -- bkz. plan Task 3 notu
// (docs/superpowers/plans/2026-09-16-redis-katalog-gozlem-plan.md).
package main

import (
	"fmt"
	"os"

	"github.com/miekg/dns"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("kullanim: go run ./tools/gecici-sonda <alan-adi>")
		os.Exit(1)
	}

	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(os.Args[1]), dns.TypeA)

	c := new(dns.Client)
	r, _, err := c.Exchange(m, "127.0.0.1:15353")
	if err != nil {
		fmt.Println("hata:", err)
		os.Exit(1)
	}
	fmt.Println(r)
}

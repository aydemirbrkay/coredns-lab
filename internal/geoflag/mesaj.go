package geoflag

import (
	"net"
	"net/netip"
	"slices"
	"strings"

	"github.com/miekg/dns"
)

// MesajUlkeleri, yanitin Answer bolumundeki A/AAAA adreslerinin ulke
// kodlarini KUCUK harf, tekil ve sirali doner. Bulunamayan ya da ozel IP
// atlanir; hic ulke yoksa nil. kural (cevap_ulke) ve sorgukaydi (kayit)
// AYNI fonksiyonu kullanir (spec GeoIP S5 not 4).
func (cr *CountryResolver) MesajUlkeleri(m *dns.Msg) []string {
	if m == nil {
		return nil
	}
	var ulkeler []string
	for _, rr := range m.Answer {
		var ip net.IP
		switch v := rr.(type) {
		case *dns.A:
			ip = v.A
		case *dns.AAAA:
			ip = v.AAAA
		default:
			continue
		}
		adres, ok := netip.AddrFromSlice(ip)
		if !ok {
			continue
		}
		// Unmap: miekg/dns A kaydini 16 baytlik bicimde tutar ve AAAA
		// ::ffff:a.b.c.d olabilir; mmdb'de IPv4 olarak aranmali.
		if kod, ok := cr.Lookup(adres.Unmap()); ok {
			ulkeler = append(ulkeler, strings.ToLower(kod))
		}
	}
	if len(ulkeler) == 0 {
		return nil
	}
	slices.Sort(ulkeler)
	return slices.Compact(ulkeler)
}

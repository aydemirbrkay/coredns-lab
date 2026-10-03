package geoflag

import (
	"net"
	"net/netip"
	"slices"
	"strings"

	"github.com/miekg/dns"
)

// MesajUlkeleri, yanitin Answer bolumundeki A/AAAA adreslerinin VE
// HTTPS/SVCB kayitlarinin ipv4hint/ipv6hint parametrelerindeki
// adreslerin ulke kodlarini KUCUK harf, tekil ve sirali doner.
// Bulunamayan ya da ozel IP atlanir; hic ulke yoksa nil. kural
// (cevap_ulke) ve sorgukaydi (kayit) AYNI fonksiyonu kullanir (spec
// GeoIP S5 not 4).
//
// HTTPS/SVCB ipuclari AYRICA okunur: bu kayitlarin IP'leri A/AAAA
// olarak GELMEZ, SVCB parametresi icinde tasinir -- eskiden hic
// okunmuyordu ve cevap_ulke engeli HTTPS sorgularinda SESSIZCE
// atlaniyordu (bulgu 1c-2).
func (cr *CountryResolver) MesajUlkeleri(m *dns.Msg) []string {
	if m == nil {
		return nil
	}
	var ulkeler []string
	ekle := func(ip net.IP) {
		adres, ok := netip.AddrFromSlice(ip)
		if !ok {
			return
		}
		// Unmap: miekg/dns A kaydini 16 baytlik bicimde tutar ve AAAA
		// ::ffff:a.b.c.d olabilir; mmdb'de IPv4 olarak aranmali.
		if kod, ok := cr.Lookup(adres.Unmap()); ok {
			ulkeler = append(ulkeler, strings.ToLower(kod))
		}
	}
	for _, rr := range m.Answer {
		switch v := rr.(type) {
		case *dns.A:
			ekle(v.A)
		case *dns.AAAA:
			ekle(v.AAAA)
		case *dns.HTTPS:
			svcbIpucuEkle(v.Value, ekle)
		case *dns.SVCB:
			svcbIpucuEkle(v.Value, ekle)
		}
	}
	if len(ulkeler) == 0 {
		return nil
	}
	slices.Sort(ulkeler)
	return slices.Compact(ulkeler)
}

// svcbIpucuEkle, SVCB/HTTPS kaydinin ipv4hint/ipv6hint parametrelerindeki
// her IP'yi ekle'ye verir.
func svcbIpucuEkle(degerler []dns.SVCBKeyValue, ekle func(net.IP)) {
	for _, d := range degerler {
		switch h := d.(type) {
		case *dns.SVCBIPv4Hint:
			for _, ip := range h.Hint {
				ekle(ip)
			}
		case *dns.SVCBIPv6Hint:
			for _, ip := range h.Hint {
				ekle(ip)
			}
		}
	}
}

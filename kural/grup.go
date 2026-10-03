package kural

import (
	"fmt"
	"net"
	"strings"
)

// Grup, bir cihaz kumesi (spec S3.2). Uyeler tek IP ya da CIDR olabilir;
// ikisi de ayni alanda durur cunku "10.38.0.14" ve "10.38.1.0/24"
// kullanicinin gozunde ayni seyin iki yazilisi.
type Grup struct {
	ID     int      `json:"id"`
	Ad     string   `json:"ad"`
	Uyeler []string `json:"uyeler"`

	// aglar, ACILISTA derlenir. Tek IP'ler de /32 (ya da /128) ag olarak
	// durur -- Icerir tek bir dongu gezer, "bu CIDR mi" diye bakmaz.
	aglar []*net.IPNet
}

// Icerir, ip bu gruba ait mi. Sicak yol: ayirma YOK.
func (g *Grup) Icerir(ip net.IP) bool {
	if g == nil || ip == nil {
		return false
	}
	for _, ag := range g.aglar {
		if ag.Contains(ip) {
			return true
		}
	}
	return false
}

// gruplariDerle, grup listesini dogrular ve derler. Ad ve uyeler
// bosluktan kirpilir, bos uye atlanir -- Redis'e bu TEMIZ liste yazilir.
// Bozuk uye, tekrar eden id, bos ad HATA (spec S10).
func gruplariDerle(liste []Grup) (map[int]*Grup, error) {
	gruplar := make(map[int]*Grup, len(liste))
	for i := range liste {
		g := &liste[i]
		g.Ad = strings.TrimSpace(g.Ad)
		if g.ID <= 0 {
			return nil, fmt.Errorf("grup %q: gecersiz id %d", g.Ad, g.ID)
		}
		if g.Ad == "" {
			return nil, fmt.Errorf("grup %d: ad bos olamaz", g.ID)
		}
		if _, varMi := gruplar[g.ID]; varMi {
			return nil, fmt.Errorf("grup id %d iki kez kullanilmis", g.ID)
		}
		temiz := make([]string, 0, len(g.Uyeler))
		g.aglar = nil
		for _, u := range g.Uyeler {
			u = strings.TrimSpace(u)
			if u == "" {
				continue
			}
			ag, err := uyeAgi(u)
			if err != nil {
				return nil, fmt.Errorf("grup %q: %w", g.Ad, err)
			}
			temiz = append(temiz, u)
			g.aglar = append(g.aglar, ag)
		}
		// Uyesiz grup REDDEDILIR: aksi halde "grup != bos-grup" TUM
		// istemcilerle eslesiyordu (belgelenmemis, panelde uyarisi yok
		// bir tuzak -- bulgu 1a-8).
		if len(temiz) == 0 {
			return nil, fmt.Errorf("grup %q en az bir uye icermeli", g.Ad)
		}
		g.Uyeler = temiz
		gruplar[g.ID] = g
	}
	return gruplar, nil
}

// uyeAgi, "10.38.0.14" ya da "10.38.1.0/24" bicimindeki uyeyi aga cevirir.
func uyeAgi(u string) (*net.IPNet, error) {
	if strings.Contains(u, "/") {
		_, ag, err := net.ParseCIDR(u)
		if err != nil {
			return nil, fmt.Errorf("gecersiz uye %q (CIDR cozulemedi)", u)
		}
		return ag, nil
	}
	ip := net.ParseIP(u)
	if ip == nil {
		return nil, fmt.Errorf("gecersiz uye %q (IP ya da CIDR olmali)", u)
	}
	if ip4 := ip.To4(); ip4 != nil {
		return &net.IPNet{IP: ip4, Mask: net.CIDRMask(32, 32)}, nil
	}
	return &net.IPNet{IP: ip, Mask: net.CIDRMask(128, 128)}, nil
}

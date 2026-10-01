// Package kural, panelde kurulan kural agacini Redis'ten okuyup RAM'de
// derler ve her DNS sorgusunda degerlendirerek engelleme/yonlendirme
// uretir. Spec: docs/superpowers/specs/2026-09-21-kural-motoru-design.md
package kural

import (
	"net"

	"github.com/aydemirbrkay/coredns-lab/internal/karar"
)

// Aksiyon sozcukleri -- panel bu ucunu gonderir. "watch" YOK (spec S0.1).
const (
	Allow     = "allow"
	Block     = "block"
	Yonlendir = "yonlendir"
)

// KayitAksiyonu, politika sozcugunu KAYIT etiketine cevirir. "yonlendir"
// kayitta karar.Deny olarak gorunur -- "deny bir kayit etiketi, kullanici
// secenegi degil" (spec S3.6). Taninmayan deger fail-safe olarak
// karar.Allow'a duser.
func KayitAksiyonu(a string) string {
	switch a {
	case Block:
		return karar.Block
	case Yonlendir:
		return karar.Deny
	default:
		return karar.Allow
	}
}

// Yonlendirme, profildeki adres defterinin bir girdisi.
type Yonlendirme struct {
	ID    int    `json:"id"`
	Ad    string `json:"ad"`
	Hedef string `json:"hedef"`

	// IP, ACILISTA (dogrula.go/ayristirVeDogrula) net.ParseIP ile
	// belirlenir, sorgu yolunda DEGIL. nil ise Hedef bir ALAN ADIDIR.
	IP net.IP `json:"-"`
}

// Kural, tek bir kuralin JSON karsiligi. Kosul, RQB agacinin SAF hali --
// panele aynen geri yuklenebilir.
type Kural struct {
	ID          int    `json:"id"`
	Ad          string `json:"ad"`
	Aksiyon     string `json:"aksiyon"`
	BlockBicimi string `json:"block_bicimi,omitempty"`
	HedefID     int    `json:"hedef_id,omitempty"`
	Kosul       Dugum  `json:"kosul"`

	// cevapGerekli, kosul agacinda cevap_ulke yapragi olup olmadigi.
	// ayristirVeDogrula ACILISTA hesaplar; Handler bu kurala gelince
	// yaniti cozer (spec GeoIP S2.5). Disa aktarilmaz, JSON'a girmez.
	cevapGerekli bool
}

// Profil, TEK profilin (spec S13: coklu profil yok) tam icerigi.
type Profil struct {
	Ad             string        `json:"ad"`
	Yonlendirmeler []Yonlendirme `json:"yonlendirmeler"`
	Kurallar       []Kural       `json:"kurallar"`
}

// Hedef, id'ye sahip Yonlendirme'yi bulur; yoksa nil.
func (p *Profil) Hedef(id int) *Yonlendirme {
	if p == nil {
		return nil
	}
	for i := range p.Yonlendirmeler {
		if p.Yonlendirmeler[i].ID == id {
			return &p.Yonlendirmeler[i]
		}
	}
	return nil
}

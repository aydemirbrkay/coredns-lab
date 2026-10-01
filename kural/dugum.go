package kural

import (
	"encoding/json"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	clog "github.com/coredns/coredns/plugin/pkg/log"

	"github.com/aydemirbrkay/coredns-lab/internal/sorgubaglam"
)

var log = clog.NewWithPlugin("kural")

// Dugum, kural agacinin tek bir dugumu: ya bir grup (VE/VEYA) ya bir
// yaprak kosul. RQB'nin cok bicimli "rules" dizisi UnmarshalJSON ile
// BIR KEZ cozulur, sicak yolda yalnizca bu yapi gezilir.
//
// NOT: Bu tur, spec S3.1'deki tam modelin TRIMLENMIS hali -- Grubu/Plan
// alanlari (grup/zaman kosullari) bu turde YOK, kullanicinin acik
// karariyla ertelendi (Dilim 4).
type Dugum struct {
	YaprakMi bool

	// --- grup alanlari ---
	Combinator string
	Not        bool
	Cocuklar   []Dugum

	// --- yaprak alanlari ---
	Alan     string
	Operator string
	Deger    string // ACILISTA kucuk harfe cevrilmis

	// Noktasiz/NoktaDeger -- YALNIZCA subdomainOf icin, Akilli Hibrit
	// Esleme (spec S0.6, S5.2.1.1). Bagla() icinde hesaplanir.
	Noktasiz   bool
	NoktaDeger string

	// Agi -- inCIDR VE "esittir" (tek IP /32 veya /128 olarak) icin,
	// Bagla() icinde ACILISTA derlenir.
	Agi *net.IPNet

	// Grubu/Plan -- grup/zaman yapraklari icin, baglaIle'de ACILISTA
	// derlenmis politikadan cozulur (spec S3.1). Deger bir ID'dir.
	Grubu *Grup
	Plan  *ZamanPlani
}

// UnmarshalJSON, RQB'nin urettigi JSON'u COZER (yalnizca bicimi).
// Bagla, dis baglari (Agi, Noktasiz) ayri bir geciste kurar -- JSON
// paketi UnmarshalJSON'un imzasini sabitledigi icin ek parametre
// gecirilemez.
func (d *Dugum) UnmarshalJSON(b []byte) error {
	// Tip ayrimi "rules" ANAHTARININ VARLIGINA gore. Ham baytlarda dizi
	// aramak yanlis pozitif verirdi: degeri tam olarak "rules" olan bir
	// yaprak kural grup sanilirdi.
	var ham map[string]json.RawMessage
	if err := json.Unmarshal(b, &ham); err != nil {
		return err
	}

	if rulesHam, grupMu := ham["rules"]; grupMu {
		var govde struct {
			Combinator string `json:"combinator"`
			Not        bool   `json:"not"`
		}
		if err := json.Unmarshal(b, &govde); err != nil {
			return err
		}
		var cocukHamlari []json.RawMessage
		if err := json.Unmarshal(rulesHam, &cocukHamlari); err != nil {
			return fmt.Errorf("rules dizisi cozulemedi: %w", err)
		}
		cocuklar := make([]Dugum, len(cocukHamlari))
		for i, ch := range cocukHamlari {
			if err := json.Unmarshal(ch, &cocuklar[i]); err != nil {
				return fmt.Errorf("rules[%d] cozulemedi: %w", i, err)
			}
		}
		d.YaprakMi = false
		d.Combinator = strings.ToLower(strings.TrimSpace(govde.Combinator))
		d.Not = govde.Not
		d.Cocuklar = cocuklar
		return nil
	}

	var yaprak struct {
		Field    string `json:"field"`
		Operator string `json:"operator"`
		Value    string `json:"value"`
		Not      bool   `json:"not"`
	}
	if err := json.Unmarshal(b, &yaprak); err != nil {
		return err
	}
	d.YaprakMi = true
	d.Alan = yaprak.Field
	d.Operator = yaprak.Operator
	d.Deger = strings.ToLower(strings.TrimSpace(yaprak.Value))
	d.Not = yaprak.Not
	return nil
}

// MarshalJSON, UnmarshalJSON'un TERSI: dugumu RQB bicimine geri yazar.
// ProfilKaydet Redis'e bu govdeyi yazar; panel (GET /api/kurallar) ve
// CoreDNS yeniden acilisi (YuklePolitika) AYNI bicimi bekliyor. Derlenmis
// alanlar (Agi, Noktasiz, NoktaDeger) yazilmaz -- Bagla onlari kurar.
// Deger receiver: Kural.Kosul deger olarak tutuluyor.
func (d Dugum) MarshalJSON() ([]byte, error) {
	if d.YaprakMi {
		return json.Marshal(struct {
			Field    string `json:"field"`
			Operator string `json:"operator"`
			Value    string `json:"value"`
			Not      bool   `json:"not,omitempty"`
		}{d.Alan, d.Operator, d.Deger, d.Not})
	}
	// Bos grup da "rules" anahtarini TASIMALI: UnmarshalJSON grup/yaprak
	// ayrimini bu anahtarin varligina gore yapiyor, panel de dizi bekliyor.
	cocuklar := d.Cocuklar
	if cocuklar == nil {
		cocuklar = []Dugum{}
	}
	return json.Marshal(struct {
		Combinator string  `json:"combinator"`
		Not        bool    `json:"not,omitempty"`
		Rules      []Dugum `json:"rules"`
	}{d.Combinator, d.Not, cocuklar})
}

// Bagla, agactaki yapraklarin dis baglarini (CIDR, IP, subdomainOf
// modu) cozer. Bozuk deger HATA dondurur, yutulmaz -- yukleme aninda
// gurultulu, sorgu aninda sessiz ilkesi (spec S10).
func (d *Dugum) Bagla() error { return d.baglaIle(nil, nil) }

// baglaIle, Bagla'nin grup/zaman tablolariyla calisan hali: grup ve
// zaman yapraklari verilen tablolardan cozulur; bulunamayan ID HATA.
func (d *Dugum) baglaIle(gruplar map[int]*Grup, planlar map[int]*ZamanPlani) error {
	if !d.YaprakMi {
		for i := range d.Cocuklar {
			if err := d.Cocuklar[i].baglaIle(gruplar, planlar); err != nil {
				return err
			}
		}
		return nil
	}

	switch d.Alan {
	case "domain":
		if strings.TrimSpace(d.Deger) == "" {
			return fmt.Errorf("domain yapragi bos deger tasiyamaz")
		}
		switch d.Operator {
		case "subdomainOf", "=", "!=", "contains", "doesNotContain", "beginsWith", "endsWith":
		default:
			log.Warningf("bilinmeyen domain operatoru: %q", d.Operator)
		}
		if d.Operator == "subdomainOf" {
			if strings.ContainsRune(d.Deger, '.') {
				d.Noktasiz = false
				d.NoktaDeger = "." + d.Deger
			} else {
				d.Noktasiz = true
			}
		}

	case "kategori", "platform":
		if strings.TrimSpace(d.Deger) == "" {
			return fmt.Errorf("%s yapragi bos deger tasiyamaz", d.Alan)
		}
		if d.Operator != "=" && d.Operator != "!=" {
			log.Warningf("bilinmeyen %s operatoru: %q", d.Alan, d.Operator)
		}

	case "istemci_ip":
		if strings.TrimSpace(d.Deger) == "" {
			return fmt.Errorf("istemci_ip yapragi bos deger tasiyamaz")
		}
		switch d.Operator {
		case "inCIDR":
			_, agi, err := net.ParseCIDR(d.Deger)
			if err != nil {
				return fmt.Errorf("gecersiz CIDR (%s): %w", d.Deger, err)
			}
			d.Agi = agi
		case "=", "!=":
			ip := net.ParseIP(d.Deger)
			if ip == nil {
				return fmt.Errorf("gecersiz IP adresi: %s", d.Deger)
			}
			if ip4 := ip.To4(); ip4 != nil {
				d.Agi = &net.IPNet{IP: ip4, Mask: net.CIDRMask(32, 32)}
			} else {
				d.Agi = &net.IPNet{IP: ip, Mask: net.CIDRMask(128, 128)}
			}
		default:
			log.Warningf("bilinmeyen istemci_ip operatoru: %q", d.Operator)
		}

	case "istemci_ulke", "cevap_ulke":
		if !ulkeKoduMu(d.Deger) {
			return fmt.Errorf("%s: gecersiz ulke kodu %q (iki harfli ISO kodu olmali, orn. DE)", d.Alan, d.Deger)
		}
		if d.Operator != "=" && d.Operator != "!=" {
			log.Warningf("bilinmeyen %s operatoru: %q", d.Alan, d.Operator)
		}

	case "grup":
		id, err := strconv.Atoi(d.Deger)
		if err != nil || gruplar[id] == nil {
			return fmt.Errorf("grup %q bulunamadi", d.Deger)
		}
		d.Grubu = gruplar[id]
		if d.Operator != "=" && d.Operator != "!=" {
			log.Warningf("bilinmeyen grup operatoru: %q", d.Operator)
		}

	case "zaman":
		id, err := strconv.Atoi(d.Deger)
		if err != nil || planlar[id] == nil {
			return fmt.Errorf("zaman plani %q bulunamadi", d.Deger)
		}
		d.Plan = planlar[id]
		if d.Operator != "icinde" && d.Operator != "disinda" {
			log.Warningf("bilinmeyen zaman operatoru: %q", d.Operator)
		}

	default:
		log.Warningf("bilinmeyen alan: %q", d.Alan)
	}

	return nil
}

// Degerlendir, sicak yol yurutucusu. SIFIR AYIRMA: JSON ayrıştırma yok,
// strings.ToLower yok (sabitler onceden kucultulmus), net.ParseCIDR yok
// (ag onceden derlenmis).
func (d *Dugum) Degerlendir(qc *sorgubaglam.QueryContext) bool {
	if d.YaprakMi {
		res := d.yapragiDegerlendir(qc)
		if d.Not {
			return !res
		}
		return res
	}

	// Bos grup -> false, Not UYGULANMAZ. NOT(bos)=true olsaydi yarim/
	// bozuk bir agac HER sorguyla eslesen bir kurala donusurdu --
	// fail-safe ilkesiyle (spec S1) dogrudan celisirdi.
	if len(d.Cocuklar) == 0 {
		return false
	}

	var sonuc bool
	if d.Combinator == "or" {
		for i := range d.Cocuklar {
			if d.Cocuklar[i].Degerlendir(qc) {
				sonuc = true
				break
			}
		}
	} else { // "and" varsayilan
		sonuc = true
		for i := range d.Cocuklar {
			if !d.Cocuklar[i].Degerlendir(qc) {
				sonuc = false
				break
			}
		}
	}

	if d.Not {
		return !sonuc
	}
	return sonuc
}

func (d *Dugum) yapragiDegerlendir(qc *sorgubaglam.QueryContext) bool {
	switch d.Alan {

	case "domain":
		switch d.Operator {
		case "subdomainOf":
			// AKILLI HIBRIT ESLEME (spec S0.6, S5.2.1.1).
			if d.Noktasiz {
				return strings.Contains(qc.Domain, d.Deger)
			}
			return qc.Domain == d.Deger || strings.HasSuffix(qc.Domain, d.NoktaDeger)
		case "=":
			return qc.Domain == d.Deger
		case "!=":
			return qc.Domain != d.Deger
		case "contains":
			return strings.Contains(qc.Domain, d.Deger)
		case "doesNotContain":
			return !strings.Contains(qc.Domain, d.Deger)
		case "beginsWith":
			return strings.HasPrefix(qc.Domain, d.Deger)
		case "endsWith":
			return strings.HasSuffix(qc.Domain, d.Deger)
		}

	case "kategori":
		switch d.Operator {
		case "=":
			return qc.Kategori == d.Deger
		case "!=":
			return qc.Kategori != d.Deger
		}

	case "platform":
		switch d.Operator {
		case "=":
			return qc.Platform == d.Deger
		case "!=":
			return qc.Platform != d.Deger
		}

	case "istemci_ip":
		if d.Agi == nil {
			return false
		}
		eslesme := d.Agi.Contains(qc.IstemciIP)
		if d.Operator == "!=" {
			return !eslesme
		}
		return eslesme

	// K4 (spec GeoIP): ulke BILINMIYORSA iki operator de YANLIS -- "!= TR"
	// GeoIP kapaliyken ya da IP'siz yanitta herkesle eslesmesin.
	case "istemci_ulke":
		if qc.IstemciUlke == "" {
			return false
		}
		switch d.Operator {
		case "=":
			return qc.IstemciUlke == d.Deger
		case "!=":
			return qc.IstemciUlke != d.Deger
		}

	// K3: "=" yanittaki IP'lerden HERHANGI BIRI X'teyse; "!=" bilinen
	// ulkelerin HICBIRI X degilse.
	case "cevap_ulke":
		if len(qc.CevapUlkeleri) == 0 {
			return false
		}
		herhangi := slices.Contains(qc.CevapUlkeleri, d.Deger)
		switch d.Operator {
		case "=":
			return herhangi
		case "!=":
			return !herhangi
		}

	// grup: "=" UYELIK demektir (spec S5.2).
	case "grup":
		if d.Grubu == nil {
			return false
		}
		uye := d.Grubu.Icerir(qc.IstemciIP)
		if d.Operator == "!=" {
			return !uye
		}
		return uye

	case "zaman":
		if d.Plan == nil {
			return false
		}
		icinde := d.Plan.Icerir(qc.Simdi)
		if d.Operator == "disinda" {
			return !icinde
		}
		return icinde
	}

	return false // taninmayan alan/operator -- yuklemede uyari verildi (Bagla)
}

// ulkeKoduMu, degerin iki kucuk harfli ISO kodu olup olmadigini soyler
// (UnmarshalJSON degeri zaten kucultmus olur).
func ulkeKoduMu(s string) bool {
	return len(s) == 2 && s[0] >= 'a' && s[0] <= 'z' && s[1] >= 'a' && s[1] <= 'z'
}

// CevapGerektirir, agacta cevap_ulke yapragi olup olmadigini soyler --
// varsa kural.Handler bu kurali degerlendirmeden ONCE yaniti cozer
// (spec GeoIP S2.5).
func (d *Dugum) CevapGerektirir() bool {
	if d.YaprakMi {
		return d.Alan == "cevap_ulke"
	}
	for i := range d.Cocuklar {
		if d.Cocuklar[i].CevapGerektirir() {
			return true
		}
	}
	return false
}

// ulkeNotKontrol, hicbir ulke yapraginin bir NOT altinda (kendisinde ya da
// bir atasinda) olmadigini dogrular. Bilinmeyen ulkede yaprak false,
// dis NOT onu true yapar ve "degil(cevap_ulke = TR) -> engelle" GeoIP
// kapaliyken HERKESI engellerdi (spec GeoIP S5 not 3).
func (d *Dugum) ulkeNotKontrol(atadaNot bool) error {
	not := atadaNot || d.Not
	if d.YaprakMi {
		if not && (d.Alan == "istemci_ulke" || d.Alan == "cevap_ulke") {
			return fmt.Errorf("ulke kosullari 'degil' altinda kullanilamaz; '!=' (esit degil) operatorunu kullanin")
		}
		return nil
	}
	for i := range d.Cocuklar {
		if err := d.Cocuklar[i].ulkeNotKontrol(not); err != nil {
			return err
		}
	}
	return nil
}

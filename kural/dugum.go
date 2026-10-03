package kural

import (
	"bytes"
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
// NOT: grup/zaman kosullari Dilim 4'te eklendi (Grubu/Plan alanlari
// asagida) -- bu dosyadaki fonksiyonlar artik bunlari da cozuyor.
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

// dugumAzamiDerinlik, bir kosul agacinda KOKTEN itibaren izin verilen
// en fazla ic ice GRUP duzeyi (kok=1. duzey). Asimi reddedilir --
// aksi halde derin/zincirleme bir agacta ayristirma karesel suruyordu
// (bulgu 3c: 155 KB'lik bir govde ~13.7s CPU harciyordu, bkz. asagisi).
const dugumAzamiDerinlik = 32

// UnmarshalJSON, RQB'nin urettigi JSON'u TEK GECISTE cozer (yalnizca
// bicimi; Bagla dis baglari -- Agi, Noktasiz -- AYRI bir geciste kurar,
// JSON paketi UnmarshalJSON'un imzasini sabitledigi icin ek parametre
// gecirilemez).
//
// ESKI uygulama her duzeyde HAM BAYTI (map[string]json.RawMessage +
// struct) IKI KEZ tarıyordu; "rules" degerinin RawMessage'ini uretmek
// o alt agacin TAMAMINI dengeli-parantez taramasindan geciriyordu.
// Zincirleme (tek cocuklu) derin bir agacta bu, her duzeyde kalan alt
// agacin TAMAMINI yeniden taramaya denk geliyor -- derinlik D, toplam
// boyut N icin O(D*N), D~N oldugunda O(N^2). Buradaki tek-geciş
// json.Decoder cozumu TUM agaci TEK token akisinda okur: toplam is
// O(N), derinlikten bagimsiz.
func (d *Dugum) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	nd, err := dugumOku(dec, 1)
	if err != nil {
		return err
	}
	*d = *nd
	return nil
}

// dugumOku, decoder'in akis konumundan TEK bir Dugum nesnesi okur --
// konum, cagrildiginda bu nesnenin acilis "{"sinin TAM ONCESINDE olmali.
// Tum agac AYNI decoder uzerinden okunur, hicbir alt dilim yeniden
// dilimlenmez/taranmaz.
func dugumOku(dec *json.Decoder, derinlik int) (*Dugum, error) {
	if derinlik > dugumAzamiDerinlik {
		return nil, fmt.Errorf("kural agaci cok derin (en fazla %d ic ice grup duzeyi)", dugumAzamiDerinlik)
	}
	if err := dugumBekle(dec, json.Delim('{')); err != nil {
		return nil, fmt.Errorf("kosul dugumu bir JSON nesnesi olmali: %w", err)
	}

	var (
		combinator, field, operator, value string
		not                                bool
		rulesGorulduMu                     bool
		cocuklar                           []Dugum
	)
	for dec.More() {
		anahtarTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		anahtar, ok := anahtarTok.(string)
		if !ok {
			return nil, fmt.Errorf("beklenmeyen anahtar turu: %v", anahtarTok)
		}
		// Tip ayrimi "rules" ANAHTARININ VARLIGINA gore, HARF DUYARSIZ
		// (encoding/json struct alanlarini da harf duyarsiz eslesir;
		// map[string]json.RawMessage ile yapilan ESKI arama bunu
		// kacırıyordu -- bulgu 1a-7: "Rules" yaprak sanılıyordu).
		switch strings.ToLower(anahtar) {
		case "combinator":
			if combinator, err = dugumDizgiOku(dec); err != nil {
				return nil, err
			}
		case "not":
			if not, err = dugumBoolOku(dec); err != nil {
				return nil, err
			}
		case "field":
			if field, err = dugumDizgiOku(dec); err != nil {
				return nil, err
			}
		case "operator":
			if operator, err = dugumDizgiOku(dec); err != nil {
				return nil, err
			}
		case "value":
			if value, err = dugumDizgiOku(dec); err != nil {
				return nil, err
			}
		case "rules":
			rulesGorulduMu = true
			if cocuklar, err = dugumRulesOku(dec, derinlik+1); err != nil {
				return nil, err
			}
		default:
			// Bilinmeyen alan: degerini ATLA (ileride RQB yeni bir alan
			// eklerse eski kurallar bozulmasin) -- ama okumadan GECMEK
			// gerekir, aksi halde decoder konumu kayar.
			if err := dugumAtla(dec); err != nil {
				return nil, err
			}
		}
	}
	if err := dugumBekle(dec, json.Delim('}')); err != nil {
		return nil, err
	}

	d := &Dugum{Not: not}
	if rulesGorulduMu {
		d.YaprakMi = false
		d.Combinator = strings.ToLower(strings.TrimSpace(combinator))
		d.Cocuklar = cocuklar
	} else {
		d.YaprakMi = true
		d.Alan = field
		d.Operator = operator
		d.Deger = strings.ToLower(strings.TrimSpace(value))
	}
	return d, nil
}

// dugumRulesOku, "rules" anahtarinin degerini ([Dugum, ...]) okur.
func dugumRulesOku(dec *json.Decoder, derinlik int) ([]Dugum, error) {
	if err := dugumBekle(dec, json.Delim('[')); err != nil {
		return nil, fmt.Errorf("rules bir JSON dizisi olmali: %w", err)
	}
	var cocuklar []Dugum
	for dec.More() {
		cocuk, err := dugumOku(dec, derinlik)
		if err != nil {
			return nil, fmt.Errorf("rules[%d] cozulemedi: %w", len(cocuklar), err)
		}
		cocuklar = append(cocuklar, *cocuk)
	}
	if err := dugumBekle(dec, json.Delim(']')); err != nil {
		return nil, err
	}
	return cocuklar, nil
}

// dugumBekle, decoder'in SONRAKI token'inin verilen ayracla (delim)
// eslestigini dogrular ve onu tuketir.
func dugumBekle(dec *json.Decoder, delim json.Delim) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	d, ok := tok.(json.Delim)
	if !ok || d != delim {
		return fmt.Errorf("beklenen %q, gelen %v", delim, tok)
	}
	return nil
}

// dugumDizgiOku, sonraki token'i STRING olarak okur (eski struct-bazli
// cozumle AYNI katilikta: baska bir tur gelirse hata).
func dugumDizgiOku(dec *json.Decoder) (string, error) {
	tok, err := dec.Token()
	if err != nil {
		return "", err
	}
	s, ok := tok.(string)
	if !ok {
		return "", fmt.Errorf("dizgi (string) bekleniyordu, gelen: %v", tok)
	}
	return s, nil
}

// dugumBoolOku, sonraki token'i BOOL olarak okur.
func dugumBoolOku(dec *json.Decoder) (bool, error) {
	tok, err := dec.Token()
	if err != nil {
		return false, err
	}
	b, ok := tok.(bool)
	if !ok {
		return false, fmt.Errorf("bool bekleniyordu, gelen: %v", tok)
	}
	return b, nil
}

// dugumAtla, decoder'in konumundaki TEK bir JSON degerini (nesne, dizi
// ya da skaler) OKUMADAN GECER -- konum dengeli parantez/kose parantez
// sayimiyla korunur.
func dugumAtla(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if _, ok := tok.(json.Delim); !ok {
		return nil // skaler deger (string/sayi/bool/null) zaten TUKETILDI
	}
	derinlik := 1
	for derinlik > 0 {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		if d2, ok := tok.(json.Delim); ok {
			switch d2 {
			case '{', '[':
				derinlik++
			case '}', ']':
				derinlik--
			}
		}
	}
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
// gurultulu, sorgu aninda sessiz ilkesi (spec S10). d KOKTUR: kok
// seviyede bos grup bugunku gibi "hic eslesmez" kalir (bkz. baglaIle).
func (d *Dugum) Bagla() error { return d.baglaIle(nil, nil, true) }

// baglaIle, Bagla'nin grup/zaman tablolariyla calisan hali: grup ve
// zaman yapraklari verilen tablolardan cozulur; bulunamayan ID HATA.
// kok=true SADECE en disteki cagiride (Bagla ya da profiliDerle'nin
// kural.Kosul'u icin) verilir; ic ice cocuklar HER ZAMAN false alir.
func (d *Dugum) baglaIle(gruplar map[int]*Grup, planlar map[int]*ZamanPlani, kok bool) error {
	if !d.YaprakMi {
		if d.Combinator != "and" && d.Combinator != "or" {
			return fmt.Errorf("gecersiz combinator: %q (and/or olmali)", d.Combinator)
		}
		// Bos KOK grup bugunku gibi kabul edilir ("hic eslesmez" --
		// kullanici yeni bir kural olusturup HENUZ kosul eklemediyse
		// kaydetmeye calismasi dogal). Ic ice bos bir alt grup ise
		// REDDEDILIR: Degerlendir'de boyle bir grup "bilinmiyor" sonucunu
		// bir ust NOT'a tasir ve NOT onu "true"ya cevirebilir -- yarim/
		// bozuk bir agac SESSIZCE her sorguyla eslesen bir kurala
		// donusurdu (bulgu Ana1-2/1a-1). Kokte bu risk yok: kok dugumun
		// kendisi bir NOT altinda DEGILDIR.
		if len(d.Cocuklar) == 0 && !kok {
			return fmt.Errorf("bos alt grup (kosul ekleyin ya da grubu silin)")
		}
		for i := range d.Cocuklar {
			if err := d.Cocuklar[i].baglaIle(gruplar, planlar, false); err != nil {
				return err
			}
		}
		return nil
	}

	switch d.Alan {
	case "domain":
		// Sondaki nokta SESSIZCE atilir ("instagram.com." == "instagram.com"
		// -- qc.Domain hic nokta tasimaz, bkz. sorgubaglam). Butun domain
		// operatorleri icin dogru (bir metin kalibi olarak da kullanilan
		// endsWith/contains/beginsWith DAHIL -- sondaki nokta onlarda da
		// anlamsiz gurultu).
		d.Deger = strings.TrimSuffix(d.Deger, ".")
		if strings.TrimSpace(d.Deger) == "" {
			return fmt.Errorf("domain yapragi bos deger tasiyamaz")
		}
		switch d.Operator {
		case "subdomainOf", "=", "!=":
			// Bu UC OPERATORDE deger "TAM bir alan adi" anlamina gelir;
			// baştaki "*" ya da "." RQB/wildcard sentaksiyla KARISTIRILMIS
			// bir deger -- hic eslesmeyen sessiz bir kural yerine REDDEDILIR
			// (bulgu 1a-3/Ana1-3). contains/beginsWith/endsWith icin bu
			// karakterler GECERLI birer metin kalibi parcasidir, oraya
			// uygulanmaz (ornegin endsWith=".com" dogru bir kullanimdir).
			if strings.HasPrefix(d.Deger, "*") || strings.HasPrefix(d.Deger, ".") {
				return fmt.Errorf("domain yapragi %q ile baslayamaz; alt alan adlari icin \"subdomainOf\" kullanin", d.Deger[:1])
			}
		case "contains", "doesNotContain", "beginsWith", "endsWith":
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
		// Taninmayan field artik yukleme aninda REDDEDILIR (spec S12.2,
		// 400) -- eskiden sadece uyari basilip kural sessizce hic
		// eslesmeyen bir kurala donusuyordu (bulgu 1a-6).
		return fmt.Errorf("bilinmeyen alan: %q (domain, kategori, platform, istemci_ip, "+
			"istemci_ulke, cevap_ulke, grup, zaman olabilir)", d.Alan)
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

	// istemci_ip: "inCIDR" ve "=" AYNI eslesmeyi uretir (ikisi de Agi'yi
	// ayni sekilde derler, bkz. baglaIle). Taninmayan bir operatorde
	// baglaIle zaten Agi'yi HIC DERLEMEZ (yalnizca inCIDR/=/!= icin
	// derliyor), bu yuzden yukaridaki "Agi==nil->false" kontrolu bu
	// durumu PRATIKTE zaten yakaliyor -- buradaki acik switch, 1a-5'in
	// grup/zaman'daki GERCEK bug'iyla ayni SEKLI izleyen, savunma amacli
	// bir ek netlik (TDD ile dogrulandi: Agi==nil kontrolu olmasa bile
	// bu switch ayni sonucu verir, ama gelecekte Agi derleme kurallari
	// degisirse sessizce "=" davranisina geri DUSMEZ).
	case "istemci_ip":
		if d.Agi == nil {
			return false
		}
		eslesme := d.Agi.Contains(qc.IstemciIP)
		switch d.Operator {
		case "inCIDR", "=":
			return eslesme
		case "!=":
			return !eslesme
		}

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

	// grup: "=" UYELIK demektir (spec S5.2). Taninmayan bir operator
	// (orn. "uyeDegil") eskiden SESSIZCE "=" gibi davranip herkesi uye
	// sayiyordu -- false donmeli (bulgu 1a-5).
	case "grup":
		if d.Grubu == nil {
			return false
		}
		uye := d.Grubu.Icerir(qc.IstemciIP)
		switch d.Operator {
		case "=":
			return uye
		case "!=":
			return !uye
		}

	case "zaman":
		if d.Plan == nil {
			return false
		}
		icinde := d.Plan.Icerir(qc.Simdi)
		switch d.Operator {
		case "icinde":
			return icinde
		case "disinda":
			return !icinde
		}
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

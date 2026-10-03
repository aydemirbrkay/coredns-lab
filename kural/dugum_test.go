package kural

import (
	"encoding/json"
	"net"
	"strings"
	"testing"

	"github.com/aydemirbrkay/coredns-lab/internal/sorgubaglam"
)

func qc(domain string) *sorgubaglam.QueryContext {
	q := sorgubaglam.YeniQueryContext(domain+".", net.ParseIP("10.38.0.14"), "", "")
	return &q
}
func qcTam(domain, ip, kategori, platform string) *sorgubaglam.QueryContext {
	q := sorgubaglam.YeniQueryContext(domain+".", net.ParseIP(ip), kategori, platform)
	return &q
}

// --------------------------------------------------------------------
// UnmarshalJSON -- grup/yaprak ayrimi
// --------------------------------------------------------------------

func TestUnmarshalYaprakDugum(t *testing.T) {
	var d Dugum
	if err := json.Unmarshal([]byte(`{"field":"domain","operator":"=","value":"Instagram.COM"}`), &d); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if !d.YaprakMi {
		t.Fatal("YaprakMi=true olmali")
	}
	if d.Alan != "domain" || d.Operator != "=" {
		t.Fatalf("alan/operator = %q/%q", d.Alan, d.Operator)
	}
	if d.Deger != "instagram.com" {
		t.Fatalf("Deger kucuk harfe cevrilmeli, gelen: %q", d.Deger)
	}
}

func TestUnmarshalGrupDugum(t *testing.T) {
	govde := `{"combinator":"AND","not":false,"rules":[
		{"field":"domain","operator":"=","value":"a.com"},
		{"field":"domain","operator":"=","value":"b.com"}
	]}`
	var d Dugum
	if err := json.Unmarshal([]byte(govde), &d); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if d.YaprakMi {
		t.Fatal("YaprakMi=false olmali (grup)")
	}
	if d.Combinator != "and" {
		t.Fatalf("Combinator kucultulmus olmali, gelen: %q", d.Combinator)
	}
	if len(d.Cocuklar) != 2 {
		t.Fatalf("2 cocuk bekleniyordu, gelen: %d", len(d.Cocuklar))
	}
}

func TestUnmarshalIcIceGrup(t *testing.T) {
	govde := `{"combinator":"and","rules":[
		{"field":"istemci_ip","operator":"inCIDR","value":"10.38.0.0/24"},
		{"combinator":"or","rules":[
			{"field":"platform","operator":"=","value":"instagram"},
			{"field":"platform","operator":"=","value":"twitter"}
		]}
	]}`
	var d Dugum
	if err := json.Unmarshal([]byte(govde), &d); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if len(d.Cocuklar) != 2 || d.Cocuklar[1].YaprakMi {
		t.Fatalf("ikinci cocuk ic ice bir grup olmali: %+v", d.Cocuklar)
	}
	if d.Cocuklar[1].Combinator != "or" {
		t.Fatalf("ic grubun combinator'i or olmali, gelen: %q", d.Cocuklar[1].Combinator)
	}
}

// Degeri tam olarak "rules" olan bir YAPRAK, grup SANILMAMALI.
func TestUnmarshalDegeriRulesOlanYaprakGrupSanilmaz(t *testing.T) {
	var d Dugum
	if err := json.Unmarshal([]byte(`{"field":"domain","operator":"=","value":"rules"}`), &d); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if !d.YaprakMi {
		t.Fatal("value='rules' olan yaprak GRUP sanilmamali")
	}
}

func TestUnmarshalBosGrupTaninir(t *testing.T) {
	var d Dugum
	if err := json.Unmarshal([]byte(`{"combinator":"and","rules":[]}`), &d); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if d.YaprakMi || len(d.Cocuklar) != 0 {
		t.Fatalf("bos grup taninmali: YaprakMi=%v Cocuklar=%+v", d.YaprakMi, d.Cocuklar)
	}
}

func TestUnmarshalNotAlaniKorunur(t *testing.T) {
	var d Dugum
	json.Unmarshal([]byte(`{"combinator":"and","not":true,"rules":[]}`), &d)
	if !d.Not {
		t.Fatal("not:true korunmali")
	}
}

// Buyuk/kucuk harf KARISIK "Rules" anahtari da grup sayilmali --
// map[string]json.RawMessage ile yapilan ESKI arama harf duyarliydi ve
// bunu yaprak saniyordu (bulgu 1a-7).
func TestUnmarshalBuyukHarfliRulesAnahtariTaninir(t *testing.T) {
	var d Dugum
	if err := json.Unmarshal([]byte(`{"Combinator":"AND","Rules":[
		{"field":"domain","operator":"=","value":"a.com"}
	]}`), &d); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if d.YaprakMi {
		t.Fatal("buyuk harfli Rules/Combinator GRUP sayilmali")
	}
	if d.Combinator != "and" || len(d.Cocuklar) != 1 {
		t.Fatalf("Combinator=%q Cocuklar=%+v", d.Combinator, d.Cocuklar)
	}
}

// Bilinmeyen bir anahtar (ornegin RQB'nin eklenebilecegi "id") sessizce
// ATLANMALI -- decoder tabanli tek-gecis ayristirici konumu kaybetmemeli.
func TestUnmarshalBilinmeyenAlanAtlanir(t *testing.T) {
	var d Dugum
	govde := `{"id":"rqb-123","field":"domain","operator":"=","value":"a.com","beklenmeyenNesne":{"x":[1,2,{"y":3}]},"beklenmeyenDizi":[1,2,3]}`
	if err := json.Unmarshal([]byte(govde), &d); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if !d.YaprakMi || d.Alan != "domain" || d.Deger != "a.com" {
		t.Fatalf("bilinmeyen alanlar atlanirken gercek alanlar bozulmamali: %+v", d)
	}
}

// Kural agacinin derinligi SINIRLI: 33 ic ice grup reddedilir. 1c
// ("3c") bulgusu: eski uygulama her duzeyde alt agacin TAMAMINI yeniden
// tarıyordu, bu da derin/zincirleme bir agacta O(n^2) suruyordu.
func TestDerinAgacSinirlanir(t *testing.T) {
	govde := zincirDerinlikte(t, dugumAzamiDerinlik)
	var d Dugum
	if err := json.Unmarshal(govde, &d); err != nil {
		t.Fatalf("%d duzey kabul edilmeliydi: %v", dugumAzamiDerinlik, err)
	}

	govdeAsiri := zincirDerinlikte(t, dugumAzamiDerinlik+1)
	var d2 Dugum
	if err := json.Unmarshal(govdeAsiri, &d2); err == nil {
		t.Fatalf("%d duzey reddedilmeliydi", dugumAzamiDerinlik+1)
	}
}

// zincirDerinlikte, n duzey ic ice grup uretir (en ictekinde bir yaprak).
func zincirDerinlikte(t *testing.T, n int) []byte {
	t.Helper()
	govde := `{"field":"domain","operator":"=","value":"a.com"}`
	for i := 0; i < n-1; i++ {
		govde = `{"combinator":"and","rules":[` + govde + `]}`
	}
	return []byte(govde)
}

// 1 MB'lik GECERLI bir govde makul surede (100ms altinda) ayristirilmali
// -- eski O(n^2) davranista bu olcekte saniyeler surerdi (bulgu 3c).
// `go test -bench BenchmarkBuyukGovdeAyristirma -benchtime=1x -run=^$`
func BenchmarkBuyukGovdeAyristirma(b *testing.B) {
	// Genis (derin DEGIL) bir agac: cok sayida kardes yaprak, 1 MB'a
	// ulasana kadar. Derinlik siniri genis agaçlari etkilemez.
	yaprak := `{"field":"domain","operator":"=","value":"ornek-alan-adi-biraz-uzun.com"}`
	var sb strings.Builder
	sb.WriteString(`{"combinator":"or","rules":[`)
	for sb.Len() < 1<<20 {
		if sb.Len() > len(`{"combinator":"or","rules":[`) {
			sb.WriteByte(',')
		}
		sb.WriteString(yaprak)
	}
	sb.WriteString(`]}`)
	govde := []byte(sb.String())

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var d Dugum
		if err := json.Unmarshal(govde, &d); err != nil {
			b.Fatalf("Unmarshal: %v", err)
		}
	}
}

// --------------------------------------------------------------------
// Bagla -- CIDR/IP derlemesi ve subdomainOf hibrit ayrimi
// --------------------------------------------------------------------

func TestBaglaBozukCIDRHataDoner(t *testing.T) {
	d := Dugum{YaprakMi: true, Alan: "istemci_ip", Operator: "inCIDR", Deger: "10.38.0.0/33"}
	if err := d.Bagla(); err == nil {
		t.Fatal("gecersiz CIDR icin hata bekleniyordu")
	}
}

func TestBaglaGecersizIPHataDoner(t *testing.T) {
	d := Dugum{YaprakMi: true, Alan: "istemci_ip", Operator: "=", Deger: "bu-bir-ip-degil"}
	if err := d.Bagla(); err == nil {
		t.Fatal("gecersiz IP icin hata bekleniyordu")
	}
}

func TestBaglaSubdomainOfNoktaliDegerdeNoktasizFalse(t *testing.T) {
	d := Dugum{YaprakMi: true, Alan: "domain", Operator: "subdomainOf", Deger: "instagram.com"}
	if err := d.Bagla(); err != nil {
		t.Fatalf("Bagla: %v", err)
	}
	if d.Noktasiz {
		t.Fatal("noktali deger icin Noktasiz=false olmali")
	}
	if d.NoktaDeger != ".instagram.com" {
		t.Fatalf("NoktaDeger = %q, beklenen .instagram.com", d.NoktaDeger)
	}
}

func TestBaglaSubdomainOfNoktasizDegerdeNoktasizTrue(t *testing.T) {
	d := Dugum{YaprakMi: true, Alan: "domain", Operator: "subdomainOf", Deger: "instagram"}
	if err := d.Bagla(); err != nil {
		t.Fatalf("Bagla: %v", err)
	}
	if !d.Noktasiz {
		t.Fatal("noktasiz deger icin Noktasiz=true olmali")
	}
}

func TestBaglaBosDegerHataDoner(t *testing.T) {
	d := Dugum{YaprakMi: true, Alan: "domain", Operator: "=", Deger: ""}
	if err := d.Bagla(); err == nil {
		t.Fatal("bos deger icin hata bekleniyordu")
	}
}

func TestBaglaCocuklariOzyinelemeliBaglar(t *testing.T) {
	d := Dugum{Combinator: "and", Cocuklar: []Dugum{
		{YaprakMi: true, Alan: "istemci_ip", Operator: "inCIDR", Deger: "kotu-cidr"},
	}}
	if err := d.Bagla(); err == nil {
		t.Fatal("cocuktaki hata yukari YAYILMALI")
	}
}

// --------------------------------------------------------------------
// Degerlendir -- VE/VEYA/NOT ve tum operatorler
// --------------------------------------------------------------------

func baglaVeDondur(t *testing.T, d Dugum) *Dugum {
	t.Helper()
	if err := d.Bagla(); err != nil {
		t.Fatalf("Bagla: %v", err)
	}
	return &d
}

func TestDegerlendirBosGrupFalseDoner(t *testing.T) {
	d := baglaVeDondur(t, Dugum{Combinator: "and", Cocuklar: nil})
	if d.Degerlendir(qc("herhangi.com")) {
		t.Fatal("bos grup false donmeli")
	}
}

// Bos grup + Not: NOT UYGULANMAZ (fail-safe). NOT(bos)=true olsaydi
// bozuk bir agac her sorguyla eslesirdi.
func TestDegerlendirBosGrupNotIleBileFalseDoner(t *testing.T) {
	d := baglaVeDondur(t, Dugum{Combinator: "and", Not: true, Cocuklar: nil})
	if d.Degerlendir(qc("herhangi.com")) {
		t.Fatal("bos grup Not:true iken bile false donmeli (fail-safe)")
	}
}

func TestDegerlendirVeKisaDevre(t *testing.T) {
	d := baglaVeDondur(t, Dugum{Combinator: "and", Cocuklar: []Dugum{
		{YaprakMi: true, Alan: "domain", Operator: "=", Deger: "yanlis.com"},
		{YaprakMi: true, Alan: "domain", Operator: "=", Deger: "instagram.com"},
	}})
	if d.Degerlendir(qc("instagram.com")) {
		t.Fatal("VE grubunda ilk kosul yanlissa TUM grup false olmali")
	}
}

func TestDegerlendirVeyaHerhangiBiriYeterli(t *testing.T) {
	d := baglaVeDondur(t, Dugum{Combinator: "or", Cocuklar: []Dugum{
		{YaprakMi: true, Alan: "domain", Operator: "=", Deger: "yanlis.com"},
		{YaprakMi: true, Alan: "domain", Operator: "=", Deger: "instagram.com"},
	}})
	if !d.Degerlendir(qc("instagram.com")) {
		t.Fatal("VEYA grubunda bir kosul dogruysa grup true olmali")
	}
}

func TestDegerlendirNotSonucuTersCevirir(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Not: true, Alan: "domain", Operator: "=", Deger: "instagram.com"})
	if d.Degerlendir(qc("instagram.com")) {
		t.Fatal("Not:true iken eslesen yaprak false donmeli")
	}
	if !d.Degerlendir(qc("baska.com")) {
		t.Fatal("Not:true iken eslesmeyen yaprak true donmeli")
	}
}

// --- subdomainOf: Akilli Hibrit Esleme (spec S0.6, S5.2.1.1) ---

func TestDegerlendirSubdomainOfNoktaliEtiketSiniriniKorur(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "domain", Operator: "subdomainOf", Deger: "instagram.com"})
	vakalar := map[string]bool{
		"instagram.com":     true,
		"api.instagram.com": true,
		"notinstagram.com":  false, // ETIKET SINIRI -- KARSIT TEST
		"instagram.com.tr":  false,
		"instagram.net":     false,
	}
	for domain, beklenen := range vakalar {
		if got := d.Degerlendir(qc(domain)); got != beklenen {
			t.Errorf("subdomainOf(instagram.com).Degerlendir(%s) = %v, beklenen %v", domain, got, beklenen)
		}
	}
}

func TestDegerlendirSubdomainOfNoktasizKelimeModuHerYerdeArar(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "domain", Operator: "subdomainOf", Deger: "instagram"})
	// Bu ucu de KASITLI true -- kelime modu genis kapsamlidir (spec S0.6).
	vakalar := map[string]bool{
		"instagram.com":     true,
		"api.instagram.com": true,
		"instagram.com.tr":  true,
		"notinstagram.com":  true, // KASITLI -- FQDN modundan FARKLI davranis
		"baskasite.com":     false,
	}
	for domain, beklenen := range vakalar {
		if got := d.Degerlendir(qc(domain)); got != beklenen {
			t.Errorf("subdomainOf(instagram, kelime modu).Degerlendir(%s) = %v, beklenen %v", domain, got, beklenen)
		}
	}
}

// --- diger domain operatorleri ---

func TestDegerlendirDomainOperatorleri(t *testing.T) {
	vakalar := []struct {
		operator, deger, domain string
		beklenen                bool
	}{
		{"=", "instagram.com", "instagram.com", true},
		{"=", "instagram.com", "www.instagram.com", false},
		{"!=", "instagram.com", "baska.com", true},
		{"contains", "instagram", "cdn-instagram-eu.net", true},
		{"doesNotContain", "facebook", "instagram.com", true},
		{"beginsWith", "www.", "www.instagram.com", true},
		{"endsWith", ".com", "instagram.com", true},
	}
	for _, v := range vakalar {
		d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "domain", Operator: v.operator, Deger: v.deger})
		if got := d.Degerlendir(qc(v.domain)); got != v.beklenen {
			t.Errorf("domain %s(%q) sorgu=%q: got=%v beklenen=%v", v.operator, v.deger, v.domain, got, v.beklenen)
		}
	}
}

// --- kategori/platform ---

func TestDegerlendirKategoriEsittir(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "kategori", Operator: "=", Deger: "sosyal_medya"})
	if !d.Degerlendir(qcTam("instagram.com", "10.38.0.14", "sosyal_medya", "instagram")) {
		t.Fatal("kategori eslesmeliydi")
	}
	if d.Degerlendir(qcTam("whatsapp.net", "10.38.0.14", "mesajlasma", "whatsapp")) {
		t.Fatal("farkli kategori eslesmemeliydi")
	}
}

// Kategori "esit degil": katalogda kaydi OLMAYAN bir alan adi (bos
// kategori) da eslesir -- BU BEKLENEN davranis, hata degil (spec S5.2.2).
func TestDegerlendirKategoriEsitDegilKatalogdaOlmayaniDaYakalar(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "kategori", Operator: "!=", Deger: "sosyal_medya"})
	if !d.Degerlendir(qcTam("bilinmeyen.example", "10.38.0.14", "", "")) {
		t.Fatal("bos kategori 'sosyal_medya' degildir, != esleşmeli -- bu KASITLI (spec S5.2.2)")
	}
}

// --- istemci_ip ---

func TestDegerlendirIstemciIPInCIDR(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "istemci_ip", Operator: "inCIDR", Deger: "10.38.0.0/16"})
	if !d.Degerlendir(qcTam("x.com", "10.38.10.5", "", "")) {
		t.Fatal("10.38.10.5, 10.38.0.0/16 icinde olmali")
	}
}

// beginsWith TARZI bir dizgi onekiyle KARISTIRILMAMALI: "10.38.0."
// oneki 10.38.10.5'i YAKALAMAZ ama /16 aginda GERCEKTEN icerir.
func TestDegerlendirIstemciIPCIDRDizgiOnekiyleAyniDegil(t *testing.T) {
	genisAg := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "istemci_ip", Operator: "inCIDR", Deger: "10.38.0.0/16"})
	if !genisAg.Degerlendir(qcTam("x.com", "10.38.10.5", "", "")) {
		t.Fatal("/16 agi 10.38.10.5'i icermeli")
	}
	// "10.38.0.0/24" onek gibi davransaydi 10.38.10.5 disarida kalirdi --
	// zaten kalıyor, /24'te olmasi BEKLENMIYOR. Karsilastirma amacli:
	darAg := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "istemci_ip", Operator: "inCIDR", Deger: "10.38.0.0/24"})
	if darAg.Degerlendir(qcTam("x.com", "10.38.10.5", "", "")) {
		t.Fatal("/24 agi 10.38.10.5'i ICERMEMELI (farkli subnet)")
	}
}

// eşittir (=), acilista /32 olarak derlenir -- ParseIP'nin 16-baytlik
// v4-in-v6 gosterimi ile /32 (4 bayt) maskesinin dogru calistigini
// (net.IPNet.Contains kendi icinde .To4() ile normallestiriyor) kanitlar.
func TestDegerlendirIstemciIPEsittirTekIP(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "istemci_ip", Operator: "=", Deger: "10.38.0.14"})
	if !d.Degerlendir(qcTam("x.com", "10.38.0.14", "", "")) {
		t.Fatal("tam ayni IP eslesmeliydi")
	}
	if d.Degerlendir(qcTam("x.com", "10.38.0.15", "", "")) {
		t.Fatal("farkli IP eslesmemeliydi")
	}
}

func TestDegerlendirIstemciIPEsitDegil(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "istemci_ip", Operator: "!=", Deger: "10.38.0.14"})
	if d.Degerlendir(qcTam("x.com", "10.38.0.14", "", "")) {
		t.Fatal("ayni IP != icin false donmeli")
	}
	if !d.Degerlendir(qcTam("x.com", "10.38.0.15", "", "")) {
		t.Fatal("farkli IP != icin true donmeli")
	}
}

func TestDegerlendirIstemciIPv6(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "istemci_ip", Operator: "=", Deger: "fe80::1"})
	if !d.Degerlendir(qcTam("x.com", "fe80::1", "", "")) {
		t.Fatal("ayni IPv6 eslesmeliydi")
	}
	if d.Degerlendir(qcTam("x.com", "fe80::2", "", "")) {
		t.Fatal("farkli IPv6 eslesmemeliydi")
	}
}

func TestDegerlendirBaglanmamisAgiFalseDoner(t *testing.T) {
	d := Dugum{YaprakMi: true, Alan: "istemci_ip", Operator: "inCIDR"} // Bagla HIC cagrilmadi
	if d.Degerlendir(qcTam("x.com", "10.38.0.14", "", "")) {
		t.Fatal("Agi nil iken false donmeli, panik atmamali")
	}
}

// --- taninmayan alan/operator -- fail-safe false ---

func TestDegerlendirTaninmayanAlanFalseDoner(t *testing.T) {
	d := Dugum{YaprakMi: true, Alan: "hicbiryerde-tanimli-degil", Operator: "=", Deger: "x"}
	if d.Degerlendir(qc("x.com")) {
		t.Fatal("taninmayan alan icin false donmeli")
	}
}

// Taninmayan operator grup/zaman/istemci_ip yapraklarinda SESSIZCE "="
// (uyelik/icinde) gibi davranmamali -- false donmeli (bulgu 1a-5).
// Karsilastirma icin istemci_ulke/cevap_ulke zaten dogru davraniyordu.
func TestDegerlendirKenarDurumlari(t *testing.T) {
	gruplar, err := gruplariDerle([]Grup{{ID: 1, Ad: "misafir", Uyeler: []string{"10.38.0.0/24"}}})
	if err != nil {
		t.Fatal(err)
	}
	planlar, err := planlariDerle([]ZamanPlani{
		{ID: 1, Ad: "mesai", Tur: TekilPlan, Gunler: []string{"pzt"}, Baslangic: "08:00", Bitis: "17:00"},
	})
	if err != nil {
		t.Fatal(err)
	}
	uyeQC := qcTam("a.com", "10.38.0.5", "", "")
	uyeQC.Simdi = an(t, "pzt", "09:00")

	testler := []struct {
		ad           string
		alan, deger  string
		taninmayanOp string
		gruplar      map[int]*Grup
		planlar      map[int]*ZamanPlani
	}{
		{"grup", "grup", "1", "uyeDegil", gruplar, nil},
		{"zaman", "zaman", "1", "haricinde", nil, planlar},
		{"istemci_ip", "istemci_ip", "10.38.0.5", "yaklasikEsit", nil, nil},
	}
	for _, v := range testler {
		t.Run(v.ad, func(t *testing.T) {
			d := bagliYaprak(t, v.alan, v.taninmayanOp, v.deger, v.gruplar, v.planlar)
			if d.Degerlendir(uyeQC) {
				t.Fatalf("taninmayan operator %q icin false donmeliydi", v.taninmayanOp)
			}
		})
	}
}

// --- domain degeri bicimi: sondaki nokta kirpilir, bastaki */. reddedilir ---

// Sondaki nokta SESSIZCE atilir: "instagram.com." artik "instagram.com"
// ile AYNI sekilde eslesir (bulgu 1a-3/Ana1-3).
func TestBaglaDomainSondakiNoktaKirpilirVeEslesir(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "domain", Operator: "=", Deger: "instagram.com."})
	if !d.Degerlendir(qc("instagram.com")) {
		t.Fatal("sondaki nokta kirpilip eslesmeliydi")
	}
}

func TestBaglaDomainYildizYaDaNoktaIleBaslayanReddedilir(t *testing.T) {
	for _, tc := range []struct{ operator, deger string }{
		{"=", "*.instagram.com"},
		{"=", ".instagram.com"},
		{"subdomainOf", "*.instagram.com"},
		{"!=", ".instagram.com"},
	} {
		d := Dugum{YaprakMi: true, Alan: "domain", Operator: tc.operator, Deger: tc.deger}
		if err := d.Bagla(); err == nil {
			t.Errorf("%s=%q icin hata bekleniyordu", tc.operator, tc.deger)
		}
	}
}

// endsWith/beginsWith/contains icin bastaki "." ya da "*" GECERLI bir
// metin kalibi parcasidir -- domain icin genel kurala TABI DEGIL
// (regresyon: TestDegerlendirDomainOperatorleri'ndeki endsWith=".com").
func TestBaglaDomainEndsWithNoktaIleBaslayanDegerKabulEdilir(t *testing.T) {
	d := baglaVeDondur(t, Dugum{YaprakMi: true, Alan: "domain", Operator: "endsWith", Deger: ".com"})
	if !d.Degerlendir(qc("instagram.com")) {
		t.Fatal("endsWith(.com) eslesmeliydi")
	}
}

// --- bos alt grup: kokte kabul, ic ice REDDEDILIR ---

func TestBaglaKokBosGrupKabulEdilir(t *testing.T) {
	d := Dugum{Combinator: "and", Cocuklar: nil}
	if err := d.Bagla(); err != nil {
		t.Fatalf("kok seviyede bos grup kabul edilmeliydi: %v", err)
	}
}

func TestBaglaIcIceBosAltGrupReddedilir(t *testing.T) {
	d := Dugum{Combinator: "and", Not: true, Cocuklar: []Dugum{
		{Combinator: "and", Cocuklar: []Dugum{}},
	}}
	if err := d.Bagla(); err == nil {
		t.Fatal("ic ice bos alt grup reddedilmeliydi (NOT(AND(bos)) tuzagi, bulgu Ana1-2/1a-1)")
	}
}

func TestBaglaGecersizCombinatorReddedilir(t *testing.T) {
	d := Dugum{Combinator: "xor", Cocuklar: []Dugum{
		{YaprakMi: true, Alan: "domain", Operator: "=", Deger: "a.com"},
	}}
	if err := d.Bagla(); err == nil {
		t.Fatal("gecersiz combinator reddedilmeliydi")
	}
}

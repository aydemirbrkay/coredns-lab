package katalogdepo

import (
	"net"
	"testing"
)

// IP listesi sabit boyutlu kayitlar halinde saklaniyor; kodlama ile
// cozme birbirinin TAM tersi olmali, yoksa "resolved_ips" ciktisi
// sessizce yanlis adres gosterir.
func TestIPleriKodlaCozTurdanTure(t *testing.T) {
	girdi := []net.IP{
		net.ParseIP("157.240.221.174"),
		net.ParseIP("2a03:2880:f10c:83:face:b00c:0:25de"),
	}

	ham := ipleriKodla(girdi)
	if len(ham) != len(girdi)*ipKaydiBayt {
		t.Fatalf("kodlanan boyut = %d, beklenen %d", len(ham), len(girdi)*ipKaydiBayt)
	}

	geri, err := ipleriCoz(ham)
	if err != nil {
		t.Fatalf("ipleriCoz: %v", err)
	}
	if len(geri) != len(girdi) {
		t.Fatalf("cozulen adet = %d, beklenen %d", len(geri), len(girdi))
	}
	for i := range girdi {
		if geri[i] != girdi[i].String() {
			t.Errorf("adres[%d] = %q, beklenen %q", i, geri[i], girdi[i].String())
		}
	}
}

// IPv4 adresi, IPv6'ya gomulu (16 bayt) saklansa bile ciktida NOKTALI
// dortlu olarak gorunmeli -- panel ve CLI kullanicisi "::ffff:157.240..."
// gormemeli.
func TestIPv4NoktaliDortluOlarakDoner(t *testing.T) {
	ham := ipleriKodla([]net.IP{net.ParseIP("8.8.8.8")})

	geri, err := ipleriCoz(ham)
	if err != nil {
		t.Fatalf("ipleriCoz: %v", err)
	}
	if len(geri) != 1 || geri[0] != "8.8.8.8" {
		t.Fatalf("cozulen = %v, beklenen [8.8.8.8]", geri)
	}
}

// Yarim kalmis bir deger sessizce yorumlanmamali: bozuk kayit, yanlis
// adres demek.
func TestBozukUzunlukHataDondurur(t *testing.T) {
	if _, err := ipleriCoz(make([]byte, ipKaydiBayt+3)); err == nil {
		t.Fatal("bozuk uzunlukta hata bekleniyordu, nil dondu")
	}
}

// testDepo, gecici dizinde tohumlanmis bir depo acar.
//
// Harita boyutu KUCUK: Windows'ta LMDB harita boyutunu aninda gercek
// disk olarak ayiriyor (bkz. lmdbdepo/env.go), her test 2 GB isterse
// disk dolar.
func testDepo(t *testing.T) *Depo {
	t.Helper()
	d, err := Ac(t.TempDir(), 16<<20)
	if err != nil {
		t.Fatalf("Ac: %v", err)
	}
	t.Cleanup(func() { d.Kapat() })
	if _, err := d.Tohumla(); err != nil {
		t.Fatalf("Tohumla: %v", err)
	}
	return d
}

// Gomulu listedeki bir alan adi, hem platformunu hem kategorisini
// dondurmeli -- CLI ciktisinin iki alani bu.
func TestAraGomuluAlanAdiPlatformVeKategoriDondurur(t *testing.T) {
	d := testDepo(t)

	sonuc, bulundu, err := d.Ara("instagram.com")
	if err != nil {
		t.Fatalf("Ara: %v", err)
	}
	if !bulundu {
		t.Fatal("instagram.com bulunamadi, gomulu listede var")
	}
	if sonuc.Platform != "Instagram" {
		t.Errorf("Platform = %q, beklenen %q", sonuc.Platform, "Instagram")
	}
	if sonuc.Kategori != "sosyal_medya" {
		t.Errorf("Kategori = %q, beklenen %q", sonuc.Kategori, "sosyal_medya")
	}
}

// EN UZUN SONEK KAZANIR: katalogda yalnizca "instagram.com" var ama
// gercek sorgular alt alan adlarina geliyor.
func TestAraAltAlanAdiUstKayitlaEslesir(t *testing.T) {
	d := testDepo(t)

	sonuc, bulundu, err := d.Ara("scontent-fra3-1.cdninstagram.com")
	if err != nil {
		t.Fatalf("Ara: %v", err)
	}
	if !bulundu {
		t.Fatal("alt alan adi ust kayitla eslesmedi")
	}
	if sonuc.Platform != "Instagram" {
		t.Errorf("Platform = %q, beklenen %q", sonuc.Platform, "Instagram")
	}
}

// Etiket siniri korunmali: "notinstagram.com", "instagram.com"
// kaydiyla eslesMEmeli (domainmatch/trie.go'nun ayni garantisi).
func TestAraEtiketSiniriniAsmaz(t *testing.T) {
	d := testDepo(t)

	_, bulundu, err := d.Ara("notinstagram.com")
	if err != nil {
		t.Fatalf("Ara: %v", err)
	}
	if bulundu {
		t.Fatal("notinstagram.com eslesti, etiket siniri asilmis")
	}
}

// Katalogda olmayan alan adi icin hata degil, "bulunamadi" donmeli.
func TestAraBilinmeyenAlanAdiBulunamadiDondurur(t *testing.T) {
	d := testDepo(t)

	_, bulundu, err := d.Ara("bilinmeyen-alan-adi-12345.example")
	if err != nil {
		t.Fatalf("Ara: %v", err)
	}
	if bulundu {
		t.Fatal("bilinmeyen alan adi bulundu olarak dondu")
	}
}

// DNS yanitindan gelen adresler kaydedilip ayni alan adi sorgulandiginda
// geri okunabilmeli -- CLI ciktisinin "resolved_ips" alani bu.
func TestIPKaydetSonraAraAdresleriDondurur(t *testing.T) {
	d := testDepo(t)

	err := d.IPKaydet("instagram.com", []net.IP{
		net.ParseIP("157.240.221.174"),
		net.ParseIP("2a03:2880:f10c:83:face:b00c:0:25de"),
	})
	if err != nil {
		t.Fatalf("IPKaydet: %v", err)
	}

	sonuc, _, err := d.Ara("instagram.com")
	if err != nil {
		t.Fatalf("Ara: %v", err)
	}
	beklenen := []string{"157.240.221.174", "2a03:2880:f10c:83:face:b00c:0:25de"}
	if len(sonuc.IPler) != len(beklenen) {
		t.Fatalf("IPler = %v, beklenen %v", sonuc.IPler, beklenen)
	}
	for i := range beklenen {
		if sonuc.IPler[i] != beklenen[i] {
			t.Errorf("IPler[%d] = %q, beklenen %q", i, sonuc.IPler[i], beklenen[i])
		}
	}
}

// IP kaydi katalogdan BAGIMSIZ: katalogda olmayan bir alan adi da
// adresleriyle birlikte bulunabilmeli, kategorisi bos kalir.
func TestKatalogDisiAlanAdiIPleriyleBulunur(t *testing.T) {
	d := testDepo(t)

	if err := d.IPKaydet("ornek-sirket.local", []net.IP{net.ParseIP("10.0.0.5")}); err != nil {
		t.Fatalf("IPKaydet: %v", err)
	}

	sonuc, bulundu, err := d.Ara("ornek-sirket.local")
	if err != nil {
		t.Fatalf("Ara: %v", err)
	}
	if !bulundu {
		t.Fatal("IP kaydi olan alan adi bulunamadi")
	}
	if sonuc.Kategori != "" || sonuc.Platform != "" {
		t.Errorf("katalog disi alan adi kategori/platform dondurdu: %+v", sonuc)
	}
}

// Ikinci kayit oncekinin UZERINE yazmali: adresler degisir (CDN,
// cografi yonlendirme) ve eski adresleri biriktirmek yaniltici olur.
func TestIPKaydetOncekiAdresleriEzer(t *testing.T) {
	d := testDepo(t)

	if err := d.IPKaydet("instagram.com", []net.IP{net.ParseIP("1.1.1.1")}); err != nil {
		t.Fatalf("ilk IPKaydet: %v", err)
	}
	if err := d.IPKaydet("instagram.com", []net.IP{net.ParseIP("2.2.2.2")}); err != nil {
		t.Fatalf("ikinci IPKaydet: %v", err)
	}

	sonuc, _, err := d.Ara("instagram.com")
	if err != nil {
		t.Fatalf("Ara: %v", err)
	}
	if len(sonuc.IPler) != 1 || sonuc.IPler[0] != "2.2.2.2" {
		t.Fatalf("IPler = %v, beklenen [2.2.2.2]", sonuc.IPler)
	}
}

// Bos liste yazmak kaydi SILMELI: "artik cozulmuyor" ile "hic
// bakilmadi" ayni sey degil, ama bos bir kayit tutmak ikisini de
// ayni gosterirdi.
func TestIPKaydetBosListeKaydiSiler(t *testing.T) {
	d := testDepo(t)

	if err := d.IPKaydet("instagram.com", []net.IP{net.ParseIP("1.1.1.1")}); err != nil {
		t.Fatalf("IPKaydet: %v", err)
	}
	if err := d.IPKaydet("instagram.com", nil); err != nil {
		t.Fatalf("bos IPKaydet: %v", err)
	}

	sonuc, _, err := d.Ara("instagram.com")
	if err != nil {
		t.Fatalf("Ara: %v", err)
	}
	if len(sonuc.IPler) != 0 {
		t.Fatalf("IPler = %v, beklenen bos", sonuc.IPler)
	}
}

// IP kaydi olmayan alan adinda liste BOS olmali, nil degil: nil bir
// dilim JSON'da "null" olarak cikiyor ve ciktiyi tuketen tarafi
// "resolved_ips" alani yok mu, bos mu diye ayirt etmeye zorluyor.
func TestIPKaydiYokkenListeBosDilimDoner(t *testing.T) {
	d := testDepo(t)

	sonuc, _, err := d.Ara("instagram.com")
	if err != nil {
		t.Fatalf("Ara: %v", err)
	}
	if sonuc.IPler == nil {
		t.Fatal("IPler nil dondu, bos dilim bekleniyordu")
	}
	if len(sonuc.IPler) != 0 {
		t.Fatalf("IPler = %v, beklenen bos", sonuc.IPler)
	}
}

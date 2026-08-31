package dnsfilter

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coredns/caddy"

	"github.com/aydemirbrkay/coredns-lab/internal/state"
)

// TestMain, kurallariYukle'nin okudugu state.Store()'u test binary'si
// basina BIR KEZ kurar (state paketi tek ornek tutuyor, bkz.
// controlpanel/api_test.go'daki ayni desen/gerekce). OpenObserve
// BAGLANMIYOR -- kurallariYukle yalnizca DURUM okumalari
// (Kurallar/KategoriGirdileri/CihazGruplari) yapiyor, log tarafina hic
// dokunmuyor.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "dnsfilter-test-*")
	if err != nil {
		panic(err)
	}
	if err := state.Init(filepath.Join(dir, "test.db")); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

// TestKurallariYukleCihazGruplariniYukler, kurallariYukle'nin
// store.CihazGruplari()'ni okuyup FiltreDurumu.CihazGruplari'e dogru
// aktardigini dogrular -- cihaz>grup>global eslesmenin dayandigi verinin
// GERCEKTEN veritabanindan geldigini kanitlayan tek entegrasyon testi.
func TestKurallariYukleCihazGruplariniYukler(t *testing.T) {
	store := state.Store()
	if err := store.CihazGrubuYaz("192.168.1.50", "misafir"); err != nil {
		t.Fatalf("CihazGrubuYaz: %v", err)
	}
	t.Cleanup(func() { store.CihazGrubuYaz("192.168.1.50", "") })

	f := &DNSFilter{}
	kurallariYukle(f)

	d := f.suankiDurum()
	if d.CihazGruplari["192.168.1.50"] != "misafir" {
		t.Errorf("cihaz grubu yuklenmedi: %+v", d.CihazGruplari)
	}
}

// Blok yazilmazsa eklenti calismali: "deny" o zaman NXDOMAIN'e duser
// (bkz. TestDenyUyariIPsiYoksaBlockGibiDavranir) ama watch/block calisir.
func TestParseBloksuzCalisir(t *testing.T) {
	cfg, err := parse(caddy.NewTestController("dns", `dnsfilter`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.uyariIP != nil || cfg.uyariIPv6 != nil {
		t.Errorf("adresler bos olmaliydi: %+v", cfg)
	}
}

func TestParseKisaBicim(t *testing.T) {
	cfg, err := parse(caddy.NewTestController("dns", `dnsfilter 192.168.1.10`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.uyariIP == nil || cfg.uyariIP.String() != "192.168.1.10" {
		t.Errorf("uyari_ip = %v", cfg.uyariIP)
	}
}

func TestParseBlokBicimi(t *testing.T) {
	cfg, err := parse(caddy.NewTestController("dns", `dnsfilter {
		uyari_ip   192.168.1.10
		uyari_ipv6 fd00::1
	}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.uyariIP == nil || cfg.uyariIP.String() != "192.168.1.10" {
		t.Errorf("uyari_ip = %v", cfg.uyariIP)
	}
	if cfg.uyariIPv6 == nil || cfg.uyariIPv6.String() != "fd00::1" {
		t.Errorf("uyari_ipv6 = %v", cfg.uyariIPv6)
	}
}

// Yanlis aile adresi SESSIZCE kabul edilmemeli: uyari_ip'ye IPv6 yazan
// biri "deny calismiyor" diye saatlerce arardi.
func TestParseYanlisAdresAilesiniReddeder(t *testing.T) {
	testler := []string{
		`dnsfilter { uyari_ip fd00::1 }`,
		`dnsfilter { uyari_ipv6 192.168.1.10 }`,
		`dnsfilter { uyari_ip bu-ip-degil }`,
		`dnsfilter { uyari_ipv6 }`,
		`dnsfilter { sacma deger }`,
	}
	for _, girdi := range testler {
		if _, err := parse(caddy.NewTestController("dns", girdi)); err == nil {
			t.Errorf("kabul edildi, reddedilmeliydi: %s", girdi)
		}
	}
}

func TestParseGecersizKisaBicimReddedilir(t *testing.T) {
	if _, err := parse(caddy.NewTestController("dns", `dnsfilter bu-ip-degil`)); err == nil {
		t.Error("gecersiz adres kabul edildi")
	}
}

// GRUP 6.2: "uyari_port" ARTIK BIR COREFILE DIREKTIFI DEGIL -- 80 disinda
// bir deger tarayicinin davranisini degistirmiyor (tarayici http://
// isteginde HER ZAMAN 80'e baglanir), yalnizca sayfayi GORUNMEZ kiliyordu
// (kullanici deger yazar, sayfa hicbir zaman acilmaz, "calismiyor" diye
// saatlerce arar). Yanlis kullanima acik bir ayari Corefile'da tutmanin
// faydasi yok -- testlerin ihtiyac duydugu port hala bir fonksiyon
// argumani olarak KODDA duruyor (bkz. uyariSunucusuBaslat, uyari_test.go),
// yalnizca DISA (Corefile'a) acilmiyor.
func TestParseUyariPortArtikBilinmeyenAyar(t *testing.T) {
	if _, err := parse(caddy.NewTestController("dns", `dnsfilter { uyari_port 8081 }`)); err == nil {
		t.Error("uyari_port kabul edildi, reddedilmeliydi (Grup 6.2: kaldirildi)")
	}
}

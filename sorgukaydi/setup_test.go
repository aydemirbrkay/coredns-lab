package sorgukaydi

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coredns/caddy"
	"github.com/coredns/coredns/core/dnsserver"
)

func TestParseVarsayilanRedisAdresi(t *testing.T) {
	c := caddy.NewTestController("dns", `sorgukaydi`)
	a, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if a.redisAdresi != varsayilanRedisAdresi {
		t.Errorf("adres = %q, beklenen %q", a.redisAdresi, varsayilanRedisAdresi)
	}
}

func TestParseRedisAdresiOkunur(t *testing.T) {
	c := caddy.NewTestController("dns", `sorgukaydi {
		redis 10.0.0.5:6379
	}`)
	a, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if a.redisAdresi != "10.0.0.5:6379" {
		t.Errorf("adres = %q, beklenen 10.0.0.5:6379", a.redisAdresi)
	}
}

func TestParseBilinmeyenAltDirektifHataVerir(t *testing.T) {
	c := caddy.NewTestController("dns", `sorgukaydi {
		bilinmeyen deger
	}`)
	if _, err := parse(c); err == nil {
		t.Fatal("bilinmeyen alt direktif icin hata bekleniyordu, nil dondu")
	}
}

func TestParseFazlaArgumanHataVerir(t *testing.T) {
	c := caddy.NewTestController("dns", `sorgukaydi {
		redis 10.0.0.5:6379 fazladan
	}`)
	if _, err := parse(c); err == nil {
		t.Fatal("fazla arguman icin hata bekleniyordu, nil dondu")
	}
}

func TestParseOpenObserveOkunur(t *testing.T) {
	c := caddy.NewTestController("dns", `sorgukaydi {
		openobserve http://127.0.0.1:5080 dns_sorgulari
	}`)
	a, err := parse(c)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if a.ooURL != "http://127.0.0.1:5080" || a.ooAkim != "dns_sorgulari" {
		t.Errorf("ayarlar = %+v", a)
	}
}

func TestParseOpenObserveEksikArgumanHataVerir(t *testing.T) {
	c := caddy.NewTestController("dns", `sorgukaydi {
		openobserve http://127.0.0.1:5080
	}`)
	if _, err := parse(c); err == nil {
		t.Fatal("akim adi eksikken hata bekleniyordu")
	}
}

// openobserve URL'si semasiz/hostsuzsa, akim adi gecersiz karakter
// tasiyorsa ya da ayni blokta IKI kez verilmisse setup basarisiz
// olmaliydi -- eskiden ucu de SESSIZCE kabul edilip calisma aninda
// basarisiz oluyordu (bulgu 2b-5).
func TestOpenobserveArgumanDogrulama(t *testing.T) {
	for ad, girdi := range map[string]string{
		"sema yok": `sorgukaydi {
			openobserve 127.0.0.1:5080 dns_sorgulari
		}`,
		"yanlis sema": `sorgukaydi {
			openobserve ftp://127.0.0.1:5080 dns_sorgulari
		}`,
		"host yok": `sorgukaydi {
			openobserve http:// dns_sorgulari
		}`,
		"gecersiz karakter": `sorgukaydi {
			openobserve http://127.0.0.1:5080 dns?x=1
		}`,
		"bos akim adi": `sorgukaydi {
			openobserve http://127.0.0.1:5080 ""
		}`,
		"ikinci satir": `sorgukaydi {
			openobserve http://127.0.0.1:5080 a
			openobserve http://127.0.0.1:5081 b
		}`,
	} {
		if _, err := parse(caddy.NewTestController("dns", girdi)); err == nil {
			t.Errorf("%s: hata bekleniyordu (girdi: %q)", ad, girdi)
		}
	}
}

// kurulanEklenti, setup'in zincire ekledigi SorguKaydi'yi doner.
func kurulanEklenti(t *testing.T, c *caddy.Controller) SorguKaydi {
	t.Helper()
	eklentiler := dnsserver.GetConfig(c).Plugin
	if len(eklentiler) != 1 {
		t.Fatalf("1 eklenti bekleniyordu, %d var", len(eklentiler))
	}
	return eklentiler[0](nil).(SorguKaydi)
}

// Kimlik dosyasi yoksa arsiv KAPALI ama CoreDNS ACILIR (spec S10).
// redis 127.0.0.1:1 -- test gercek yerel Redis'e dokunmasin.
func TestSetupOpenObserveEnvYoksaAcilisDurmaz(t *testing.T) {
	t.Chdir(t.TempDir())
	c := caddy.NewTestController("dns", `sorgukaydi {
		redis 127.0.0.1:1
		openobserve http://127.0.0.1:5080 dns_sorgulari
	}`)
	if err := setup(c); err != nil {
		t.Fatalf("env yokken setup hata vermemeli: %v", err)
	}
	if kurulanEklenti(t, c).Arsiv != nil {
		t.Fatal("kimlik yokken arsiv kurulmamali")
	}
}

// openobserve.env Corefile'in dizininden okunur. NewTestController'da
// Corefile adi "Testfile" oldugu icin dizin calisma dizinidir.
func TestSetupOpenObserveEnvVarsaArsivKurulur(t *testing.T) {
	dizin := t.TempDir()
	t.Chdir(dizin)
	icerik := "OPENOBSERVE_KULLANICI=u\nOPENOBSERVE_PAROLA=p\n"
	if err := os.WriteFile(filepath.Join(dizin, "openobserve.env"), []byte(icerik), 0o600); err != nil {
		t.Fatal(err)
	}
	c := caddy.NewTestController("dns", `sorgukaydi {
		redis 127.0.0.1:1
		openobserve http://127.0.0.1:5080 dns_sorgulari
	}`)
	if err := setup(c); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if kurulanEklenti(t, c).Arsiv == nil {
		t.Fatal("kimlik varken arsiv kurulmaliydi")
	}
}

func TestSetupOpenObserveVerilmezseArsivKapali(t *testing.T) {
	c := caddy.NewTestController("dns", `sorgukaydi {
		redis 127.0.0.1:1
	}`)
	if err := setup(c); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if kurulanEklenti(t, c).Arsiv != nil {
		t.Fatal("openobserve direktifi yokken arsiv kapali olmali")
	}
}

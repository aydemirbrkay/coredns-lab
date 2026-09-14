package lmdbdepo

import (
	"fmt"
	"sync"
	"testing"

	"github.com/PowerDNS/lmdb-go/lmdb"
)

// testEnv, gecici bir dizinde env acar ve testin sonunda kapatir.
// Harita boyutu KUCUK tutuluyor: Windows'ta harita boyutu ANINDA
// gercek disk tuketiyor (bkz. env.go VarsayilanHaritaBoyutu notu),
// her test 2 GB ayirirsa disk dolar.
func testEnv(t *testing.T) (*Env, lmdb.DBI) {
	t.Helper()
	d, err := Ac(t.TempDir(), 16<<20, false) // 16 MB yeter
	if err != nil {
		t.Fatalf("Ac: %v", err)
	}
	t.Cleanup(func() { d.Kapat() })
	dbi, err := d.DBIAc("s")
	if err != nil {
		t.Fatalf("DBIAc: %v", err)
	}
	return d, dbi
}

func TestYazOkuTurdanTure(t *testing.T) {
	d, dbi := testEnv(t)

	girdiler := map[string]Siniflandirma{
		"instagram.com":     {KategoriID: 3, ServisID: 12, Kaynak: KaynakAdGuard},
		"cdn.instagram.com": {KategoriID: 3, ServisID: 12, Kaynak: KaynakV2fly},
		"haber.example.org": {KategoriID: 7, ServisID: 0, Kaynak: KaynakGomulu},
	}

	err := d.Yaz(func(txn *lmdb.Txn) error {
		for ad, s := range girdiler {
			k, err := TersAnahtar(ad, nil)
			if err != nil {
				return err
			}
			if err := txn.Put(dbi, k, s.Kodla(nil), 0); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Yaz: %v", err)
	}

	for ad, beklenen := range girdiler {
		var got Siniflandirma
		err := d.Oku(func(txn *lmdb.Txn) error {
			k, err := TersAnahtar(ad, nil)
			if err != nil {
				return err
			}
			ham, err := txn.Get(dbi, k)
			if err != nil {
				return err
			}
			got, err = SiniflandirmaCoz(ham)
			return err
		})
		if err != nil {
			t.Errorf("Oku(%q): %v", ad, err)
			continue
		}
		if got != beklenen {
			t.Errorf("%q = %+v, beklenen %+v", ad, got, beklenen)
		}
	}
}

// TestEnUzunSonekKazaniyor, "s" DBI'da hem genel hem ozgul kayit
// varken ozgul olanin kazandigini dogrular -- filtreleme dogrulugunun
// temeli.
func TestEnUzunSonekKazaniyor(t *testing.T) {
	d, dbi := testEnv(t)

	d.Yaz(func(txn *lmdb.Txn) error {
		for ad, s := range map[string]Siniflandirma{
			"instagram.com":     {KategoriID: 3, ServisID: 12},
			"cdn.instagram.com": {KategoriID: 9, ServisID: 44},
		} {
			k, _ := TersAnahtar(ad, nil)
			txn.Put(dbi, k, s.Kodla(nil), 0)
		}
		return nil
	})

	ara := func(qname string) (Siniflandirma, bool) {
		var bulunan Siniflandirma
		var varmi bool
		tampon := make([]byte, 0, 256)
		d.Oku(func(txn *lmdb.Txn) error {
			SonekAdaylari(qname, tampon, func(k []byte) bool {
				ham, err := txn.Get(dbi, k)
				if err != nil {
					return false // bu aday yok, bir sonrakine gec
				}
				bulunan, _ = SiniflandirmaCoz(ham)
				varmi = true
				return true // ILK isabet kazanir
			})
			return nil
		})
		return bulunan, varmi
	}

	durumlar := []struct {
		qname       string
		beklServis  uint16
		beklBulundu bool
	}{
		{"a.cdn.instagram.com", 44, true},    // en uzun sonek: cdn.instagram.com
		{"cdn.instagram.com", 44, true},      // birebir
		{"www.instagram.com", 12, true},      // yalniz instagram.com tutar
		{"instagram.com", 12, true},          // birebir
		{"notinstagram.com", 0, false},       // ETIKET SINIRI: eslesmemeli
		{"instagram.com.evil.net", 0, false}, // sonek degil, eslesmemeli
	}
	for _, dd := range durumlar {
		s, bulundu := ara(dd.qname)
		if bulundu != dd.beklBulundu {
			t.Errorf("%q bulundu=%v, beklenen %v", dd.qname, bulundu, dd.beklBulundu)
			continue
		}
		if bulundu && s.ServisID != dd.beklServis {
			t.Errorf("%q servisID=%d, beklenen %d", dd.qname, s.ServisID, dd.beklServis)
		}
	}
}

func TestSiniflandirmaKodlamaTurdanTure(t *testing.T) {
	orijinal := Siniflandirma{KategoriID: 65535, ServisID: 1234, Kaynak: KaynakElle, Bayraklar: BayrakJoker | BayrakKullaniciKilitli}
	cozulen, err := SiniflandirmaCoz(orijinal.Kodla(nil))
	if err != nil {
		t.Fatalf("SiniflandirmaCoz: %v", err)
	}
	if cozulen != orijinal {
		t.Errorf("%+v, beklenen %+v", cozulen, orijinal)
	}
}

func TestBozukDegerReddediliyor(t *testing.T) {
	if _, err := SiniflandirmaCoz([]byte{1, 2, 3}); err == nil {
		t.Error("kisa deger kabul edildi, ErrBozukDeger bekleniyordu")
	}
	if _, err := TehditCoz(nil); err == nil {
		t.Error("bos tehdit degeri kabul edildi")
	}
}

func TestKaynakOnceligi(t *testing.T) {
	// Katalog kullanicinin duzeltmesini EZEMEZ -- gecisin korumasi
	// gereken en onemli davranis.
	if KaynakAdGuard.Ezebilir(KaynakElle) {
		t.Error("katalog, elle duzeltmeyi ezebiliyor")
	}
	if !KaynakElle.Ezebilir(KaynakAdGuard) {
		t.Error("elle duzeltme katalogu ezemiyor")
	}
	if !KaynakAdGuard.Ezebilir(KaynakGomulu) {
		t.Error("katalog gomulu listeyi ezemiyor")
	}
	// Esit oncelik ezebilir (HaGeZi <-> Turk-Adfilter).
	if !KaynakHaGeZi.Ezebilir(KaynakTurkAdfilter) {
		t.Error("esit oncelikli kaynaklar birbirini ezemiyor")
	}
	// Eski/gecis degeri hicbir seyi ezemez.
	if KaynakEskiKatalog.Ezebilir(KaynakGomulu) {
		t.Error("eski katalog degeri yazabiliyor")
	}
}

func TestServisDomainAnahtariBigEndian(t *testing.T) {
	// servisID=1 ve servisID=256 ayni ilk bayti PAYLASMAMALI, yoksa
	// onek taramasi yanlis kayitlari getirirdi.
	tersD, _ := TersAnahtar("instagram.com", nil)
	a1 := ServisDomainAnahtari(1, tersD, nil)
	a256 := ServisDomainAnahtari(256, tersD, nil)
	if a1[0] == a256[0] && a1[1] == a256[1] {
		t.Error("servisID onekleri ayirt edilemiyor")
	}
	if onek := ServisOneki(1, nil); a1[0] != onek[0] || a1[1] != onek[1] {
		t.Error("ServisOneki ile ServisDomainAnahtari uyumsuz")
	}
}

// TestHavuzEsZamanli, havuzun yuk altinda okuyucu yuvasi sizdirmadigini
// dogrular. Sizinti "readers full" ile SERVIS KESINTISI demek.
func TestHavuzEsZamanli(t *testing.T) {
	d, dbi := testEnv(t)
	d.Yaz(func(txn *lmdb.Txn) error {
		k, _ := TersAnahtar("instagram.com", nil)
		return txn.Put(dbi, k, Siniflandirma{ServisID: 12}.Kodla(nil), 0)
	})

	const goroutine, tekrar = 64, 200
	var wg sync.WaitGroup
	hatalar := make(chan error, goroutine)
	for g := 0; g < goroutine; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tampon := make([]byte, 0, 256)
			for i := 0; i < tekrar; i++ {
				err := d.Oku(func(txn *lmdb.Txn) error {
					k, _ := TersAnahtar("instagram.com", tampon)
					_, e := txn.Get(dbi, k)
					return e
				})
				if err != nil {
					hatalar <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(hatalar)
	for err := range hatalar {
		t.Fatalf("es zamanli okuma hatasi: %v", err)
	}

	// Okuyucu yuvalari birakilmis olmali: temizlenecek olu okuyucu
	// kalmamali.
	olu, err := d.Ham().ReaderCheck()
	if err != nil {
		t.Fatalf("ReaderCheck: %v", err)
	}
	if olu != 0 {
		t.Errorf("%d olu okuyucu yuvasi kaldi -- sizinti var", olu)
	}
}

func TestSayiVeKullanilanBayt(t *testing.T) {
	d, dbi := testEnv(t)
	const adet = 500
	d.Yaz(func(txn *lmdb.Txn) error {
		for i := 0; i < adet; i++ {
			k, _ := TersAnahtar(fmt.Sprintf("ornek%d.com", i), nil)
			if err := txn.Put(dbi, k, Siniflandirma{ServisID: uint16(i)}.Kodla(nil), 0); err != nil {
				return err
			}
		}
		return nil
	})

	n, err := d.Sayi(dbi)
	if err != nil {
		t.Fatalf("Sayi: %v", err)
	}
	if n != adet {
		t.Errorf("Sayi = %d, beklenen %d", n, adet)
	}

	// KullanilanBayt, harita boyutunu DEGIL gercek kullanimi vermeli.
	bayt, err := d.KullanilanBayt()
	if err != nil {
		t.Fatalf("KullanilanBayt: %v", err)
	}
	if bayt <= 0 {
		t.Errorf("KullanilanBayt = %d", bayt)
	}
	if bayt >= 16<<20 {
		t.Errorf("KullanilanBayt = %d -- harita boyutunu donduruyor olabilir", bayt)
	}
}

func TestKapatBirdenCokKezGuvenli(t *testing.T) {
	d, err := Ac(t.TempDir(), 16<<20, false)
	if err != nil {
		t.Fatalf("Ac: %v", err)
	}
	if err := d.Kapat(); err != nil {
		t.Errorf("ilk Kapat: %v", err)
	}
	if err := d.Kapat(); err != nil {
		t.Errorf("ikinci Kapat: %v", err)
	}
}

func BenchmarkOkuIsabet(b *testing.B) {
	d, err := Ac(b.TempDir(), 64<<20, false)
	if err != nil {
		b.Fatal(err)
	}
	defer d.Kapat()
	dbi, _ := d.DBIAc("s")
	d.Yaz(func(txn *lmdb.Txn) error {
		for i := 0; i < 10000; i++ {
			k, _ := TersAnahtar(fmt.Sprintf("ornek%d.com", i), nil)
			txn.Put(dbi, k, Siniflandirma{ServisID: uint16(i)}.Kodla(nil), 0)
		}
		return nil
	})

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		tampon := make([]byte, 0, 256)
		i := 0
		for pb.Next() {
			qname := fmt.Sprintf("www.ornek%d.com", i%10000)
			i++
			d.Oku(func(txn *lmdb.Txn) error {
				SonekAdaylari(qname, tampon, func(k []byte) bool {
					_, err := txn.Get(dbi, k)
					return err == nil
				})
				return nil
			})
		}
	})
}

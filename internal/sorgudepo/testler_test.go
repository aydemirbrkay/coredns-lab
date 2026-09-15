package sorgudepo

import (
	"net"
	"testing"
	"time"
)

// testDepo, gecici dizinde bir sorgu deposu acar.
//
// Harita boyutu KUCUK: Windows'ta LMDB harita boyutunu ANINDA gercek
// disk olarak ayiriyor (bkz. lmdbdepo/env.go), her test 2 GB isterse
// disk dolar.
func testDepo(t *testing.T) *Depo {
	t.Helper()
	d, err := Ac(t.TempDir(), 16<<20)
	if err != nil {
		t.Fatalf("Ac: %v", err)
	}
	t.Cleanup(func() { d.Kapat() })
	return d
}

// Bir sorgu kaydedildikten sonra AYNEN geri okunabilmeli -- cihaz,
// alan adi, adresler ve zaman kaybolmamali.
func TestKaydetSonraGetirTurdanTure(t *testing.T) {
	d := testDepo(t)
	zaman := time.Date(2026, 9, 15, 14, 30, 0, 0, time.UTC)
	ipler := []net.IP{net.ParseIP("157.240.221.174"), net.ParseIP("2a03:2880:f10c:83:face:b00c:0:25de")}

	if err := d.Kaydet("10.38.0.5", "instagram.com", ipler, zaman); err != nil {
		t.Fatalf("Kaydet: %v", err)
	}

	s, bulundu, err := d.Getir("instagram.com")
	if err != nil {
		t.Fatalf("Getir: %v", err)
	}
	if !bulundu {
		t.Fatal("kayit bulunamadi")
	}
	if s.Cihaz != "10.38.0.5" {
		t.Errorf("Cihaz = %q, beklenen 10.38.0.5", s.Cihaz)
	}
	if len(s.IPler) != 2 || s.IPler[0] != "157.240.221.174" || s.IPler[1] != "2a03:2880:f10c:83:face:b00c:0:25de" {
		t.Errorf("IPler = %v", s.IPler)
	}
	if !s.Zaman.Equal(zaman) {
		t.Errorf("Zaman = %v, beklenen %v", s.Zaman, zaman)
	}
}

// Hic kaydedilmemis bir alan adi icin hata degil, bulunamadi donmeli.
func TestGetirKayitYoksaBulunamadiDondurur(t *testing.T) {
	d := testDepo(t)
	_, bulundu, err := d.Getir("hic-sorulmamis.example")
	if err != nil {
		t.Fatalf("Getir: %v", err)
	}
	if bulundu {
		t.Fatal("bulundu=true, hic kaydedilmemisti")
	}
}

// Ayni alan adina IKINCI kayit ONCEKININ UZERINE yazmali: bu bir
// GECMIS defteri degil, "bu alan adi EN SON ne zaman/nereden
// soruldu" bilgisi -- basit tasarimin siniri budur.
func TestKaydetIkinciKayitOncekiniEzer(t *testing.T) {
	d := testDepo(t)
	if err := d.Kaydet("10.0.0.1", "instagram.com", []net.IP{net.ParseIP("1.1.1.1")}, time.Now()); err != nil {
		t.Fatalf("ilk Kaydet: %v", err)
	}
	if err := d.Kaydet("10.0.0.2", "instagram.com", []net.IP{net.ParseIP("2.2.2.2")}, time.Now()); err != nil {
		t.Fatalf("ikinci Kaydet: %v", err)
	}

	s, _, err := d.Getir("instagram.com")
	if err != nil {
		t.Fatalf("Getir: %v", err)
	}
	if s.Cihaz != "10.0.0.2" || len(s.IPler) != 1 || s.IPler[0] != "2.2.2.2" {
		t.Errorf("son kayit beklenirken eskisi geldi: %+v", s)
	}
}

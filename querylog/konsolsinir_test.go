package querylog

import (
	"testing"
	"time"
)

// GRUP 7.4: "console on" acikken yuksek QPS'te printf/stdout yazma DNS
// sicak yolunu yavaslatabilir -- konsolSinirlayici saniyede basilacak
// satir sayisina bir TAVAN koyar.
func TestKonsolSinirlayiciIlkCagriIzinVerir(t *testing.T) {
	l := yeniKonsolSinirlayici(10)
	if !l.izinVer() {
		t.Error("ilk cagri izin vermeliydi")
	}
}

// Aralik icinde ARDISIK cagrilar (aralik gecmeden) ATLANMALI.
func TestKonsolSinirlayiciHizliArdisikCagrilariAtlar(t *testing.T) {
	l := yeniKonsolSinirlayici(10) // saniyede 10 -> 100ms araligi
	l.izinVer()                    // ilk cagri: izin

	izinVerilen := 0
	for i := 0; i < 5; i++ {
		if l.izinVer() {
			izinVerilen++
		}
	}
	if izinVerilen != 0 {
		t.Errorf("%d cagri izin verildi, 0 bekleniyordu (aralik henuz gecmedi)", izinVerilen)
	}
}

// Aralik GECTIKTEN sonra tekrar izin verilmeli.
func TestKonsolSinirlayiciAralikGecinceTekrarIzinVerir(t *testing.T) {
	l := yeniKonsolSinirlayici(1000) // saniyede 1000 -> 1ms araligi
	l.izinVer()

	time.Sleep(5 * time.Millisecond)

	if !l.izinVer() {
		t.Error("aralik gectikten sonra izin verilmeliydi")
	}
}

// nil sinirlayici (limit kapali/kurulmamis) HER ZAMAN izin vermeli --
// varsayilan davranis (sinirsiz) bozulmamali.
func TestKonsolSinirlayiciNilHerZamanIzinVerir(t *testing.T) {
	var l *konsolSinirlayici
	for i := 0; i < 100; i++ {
		if !l.izinVer() {
			t.Fatal("nil sinirlayici bir cagriyi reddetti")
		}
	}
}

// Azami satir/saniye <= 0 ise SINIRSIZ (nil) donmeli -- "0 = kapali"
// gibi kafa karistiran bir ozel durum yerine acik bir "sinirlama yok"
// semantigi.
func TestYeniKonsolSinirlayiciSifirVeyaNegatifSinirsizDoner(t *testing.T) {
	for _, n := range []int{0, -1} {
		l := yeniKonsolSinirlayici(n)
		if l != nil {
			t.Errorf("yeniKonsolSinirlayici(%d) = %+v, nil (sinirsiz) olmaliydi", n, l)
		}
	}
}

package state

import (
	"testing"
	"time"
)

// Saklama suresi querylog'un Corefile ayari ("sakla 168h") ama panelde
// gosterilmesi gerekiyor: kullanicinin "verim ne kadar duruyor" sorusunun
// cevabi. Iki eklenti birbirini import etmesin diye baglanti -- tipki
// SinkSayaclariAyarla gibi -- state uzerinden kuruluyor.
func TestSaklamaAyarlanmadanSifirDoner(t *testing.T) {
	t.Cleanup(func() { SaklamaAyarla(0) })
	SaklamaAyarla(0)

	if got := Saklama(); got != 0 {
		t.Errorf("Saklama() = %v, ayarlanmadan 0 olmaliydi", got)
	}
}

func TestSaklamaAyarlananDegeriDoner(t *testing.T) {
	t.Cleanup(func() { SaklamaAyarla(0) })

	SaklamaAyarla(168 * time.Hour)
	if got := Saklama(); got != 168*time.Hour {
		t.Errorf("Saklama() = %v, 168h olmaliydi", got)
	}
}

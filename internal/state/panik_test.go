package state

import "testing"

// PanikSayaclari, alt eklentide (dnsfilter, cache, forward...) olusup
// ServeDNS'e kadar yukselen panik sayisinin BIRIKIMLI toplamini donen
// kopru fonksiyonu -- SinkSayaclari ile ayni gerekce, bkz. denetim K4.
func TestPanikSayaclariAyarlanmadanSifirDoner(t *testing.T) {
	t.Cleanup(func() { PanikSayaclariAyarla(func() uint64 { return 0 }) })
	if got := PanikSayaclari(); got != 0 {
		t.Errorf("PanikSayaclari() = %d, ayarlanmadan 0 olmaliydi", got)
	}
}

func TestPanikSayaclariAyarlananiDoner(t *testing.T) {
	t.Cleanup(func() { PanikSayaclariAyarla(func() uint64 { return 0 }) })
	PanikSayaclariAyarla(func() uint64 { return 4 })

	if got := PanikSayaclari(); got != 4 {
		t.Errorf("PanikSayaclari() = %d, 4 olmaliydi", got)
	}
}

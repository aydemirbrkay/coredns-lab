package state

import "testing"

// TahliyeSayaclari, kuyruk tahliyesinde 3 basarisiz denemeden sonra
// KALICI OLARAK dusurulen (silinen) dosyalarin BIRIKIMLI toplamini donen
// kopru fonksiyonu -- SinkSayaclari ile ayni gerekce: controlpanel
// querylog'u import etmiyor (ve etmemeli), bkz. denetim K2.
func TestTahliyeSayaclariAyarlanmadanSifirDoner(t *testing.T) {
	t.Cleanup(func() { TahliyeSayaclariAyarla(func() uint64 { return 0 }) })
	if got := TahliyeSayaclari(); got != 0 {
		t.Errorf("TahliyeSayaclari() = %d, ayarlanmadan 0 olmaliydi", got)
	}
}

func TestTahliyeSayaclariAyarlananiDoner(t *testing.T) {
	t.Cleanup(func() { TahliyeSayaclariAyarla(func() uint64 { return 0 }) })
	TahliyeSayaclariAyarla(func() uint64 { return 7 })

	if got := TahliyeSayaclari(); got != 7 {
		t.Errorf("TahliyeSayaclari() = %d, 7 olmaliydi", got)
	}
}

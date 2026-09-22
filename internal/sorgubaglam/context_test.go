package sorgubaglam

import (
	"context"
	"net"
	"testing"
)

func TestYeniQueryContextSondakiNoktayiTemizler(t *testing.T) {
	qc := YeniQueryContext("instagram.com.", net.ParseIP("10.38.0.14"), "", "")
	if qc.Domain != "instagram.com" {
		t.Errorf("Domain = %q, beklenen instagram.com (sondaki nokta atilmali)", qc.Domain)
	}
}

func TestYeniQueryContextKucukHarfeCevirir(t *testing.T) {
	qc := YeniQueryContext("Instagram.COM.", net.ParseIP("10.38.0.14"), "", "")
	if qc.Domain != "instagram.com" {
		t.Errorf("Domain = %q, beklenen instagram.com", qc.Domain)
	}
}

func TestYeniQueryContextIstemciIPMetniniOnceHesaplar(t *testing.T) {
	ip := net.ParseIP("10.38.0.14")
	qc := YeniQueryContext("x.com.", ip, "", "")
	if qc.IstemciIPMetni != "10.38.0.14" {
		t.Errorf("IstemciIPMetni = %q, beklenen 10.38.0.14", qc.IstemciIPMetni)
	}
}

func TestYeniQueryContextKategoriPlatformTasir(t *testing.T) {
	qc := YeniQueryContext("instagram.com.", net.ParseIP("10.38.0.14"), "sosyal_medya", "instagram")
	if qc.Kategori != "sosyal_medya" || qc.Platform != "instagram" {
		t.Errorf("kategori/platform = %q/%q, beklenen sosyal_medya/instagram", qc.Kategori, qc.Platform)
	}
}

func TestEkleAsagidakiYazimYukaridaGorunur(t *testing.T) {
	qc := YeniQueryContext("instagram.com.", net.ParseIP("10.38.0.14"), "", "")
	ctx := Ekle(context.Background(), &qc)

	// kural paketinin yapacagi sey:
	okunan := Oku(ctx)
	if okunan == nil {
		t.Fatal("Oku nil dondurdu")
	}
	if okunan.Domain != "instagram.com" {
		t.Errorf("okunan.Domain = %q, beklenen instagram.com", okunan.Domain)
	}
}

func TestOkuTasiyiciYoksaNilDoner(t *testing.T) {
	if qc := Oku(context.Background()); qc != nil {
		t.Errorf("tasiyicisiz ctx'te Oku = %+v, nil olmaliydi", qc)
	}
}

func TestOkuNilCtxGuvenli(t *testing.T) {
	//nolint:staticcheck // nil ctx BILEREK: dayaniklilik testi
	if qc := Oku(nil); qc != nil {
		t.Errorf("nil ctx'te Oku = %+v, nil olmaliydi", qc)
	}
}

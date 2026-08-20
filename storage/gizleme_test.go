package storage

import "testing"

// Gizleme, "beni sil" talebine ANINDA cevap verirken veriyi fiziksel olarak
// silmiyor: dns_queries artik OpenObserve'de ve orada silme ERTELENMIS
// (bkz. AraligiSil). Gizlenen adres okuma sorgularindan disari cikartilir,
// gercek silme saklama suresi dolunca (EskiKayitlariSil) kendiliginden olur.
func TestCihaziGizleVeListele(t *testing.T) {
	s := newTestStore(t)

	liste, err := s.GizlenenCihazlar()
	if err != nil {
		t.Fatalf("GizlenenCihazlar: %v", err)
	}
	if len(liste) != 0 {
		t.Fatalf("baslangicta bos olmali, gelen: %v", liste)
	}

	if err := s.CihaziGizle("10.0.0.1"); err != nil {
		t.Fatalf("CihaziGizle: %v", err)
	}
	liste, err = s.GizlenenCihazlar()
	if err != nil {
		t.Fatalf("GizlenenCihazlar: %v", err)
	}
	if len(liste) != 1 || liste[0] != "10.0.0.1" {
		t.Fatalf("gizleme listesi yanlis: %v", liste)
	}
}

func TestCihaziGizleTekrarCagriTekilKalir(t *testing.T) {
	s := newTestStore(t)

	if err := s.CihaziGizle("10.0.0.1"); err != nil {
		t.Fatalf("CihaziGizle (1): %v", err)
	}
	if err := s.CihaziGizle("10.0.0.1"); err != nil {
		t.Fatalf("CihaziGizle (2): %v", err)
	}
	liste, err := s.GizlenenCihazlar()
	if err != nil {
		t.Fatalf("GizlenenCihazlar: %v", err)
	}
	if len(liste) != 1 {
		t.Fatalf("tekil kalmali, gelen: %v", liste)
	}
}

func TestGizlemeyiKaldir(t *testing.T) {
	s := newTestStore(t)

	if err := s.CihaziGizle("10.0.0.1"); err != nil {
		t.Fatalf("CihaziGizle: %v", err)
	}
	if err := s.GizlemeyiKaldir("10.0.0.1"); err != nil {
		t.Fatalf("GizlemeyiKaldir: %v", err)
	}
	liste, err := s.GizlenenCihazlar()
	if err != nil {
		t.Fatalf("GizlenenCihazlar: %v", err)
	}
	if len(liste) != 0 {
		t.Fatalf("kaldirdiktan sonra bos olmali, gelen: %v", liste)
	}
}

func TestCihaziGizleBosAdresHataVerir(t *testing.T) {
	s := newTestStore(t)
	if err := s.CihaziGizle(""); err == nil {
		t.Error("bos adres icin hata bekleniyordu")
	}
}

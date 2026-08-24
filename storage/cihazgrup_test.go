package storage

import "testing"

func TestCihazGrubuYazVeOku(t *testing.T) {
	s := newTestStore(t)

	if err := s.CihazGrubuYaz("192.168.1.50", "misafir"); err != nil {
		t.Fatalf("CihazGrubuYaz: %v", err)
	}

	gruplar, err := s.CihazGruplari()
	if err != nil {
		t.Fatalf("CihazGruplari: %v", err)
	}
	if gruplar["192.168.1.50"] != "misafir" {
		t.Errorf("grup = %q, \"misafir\" bekleniyordu", gruplar["192.168.1.50"])
	}
}

func TestCihazGruplariBosHaritaDoner(t *testing.T) {
	s := newTestStore(t)
	gruplar, err := s.CihazGruplari()
	if err != nil {
		t.Fatalf("CihazGruplari: %v", err)
	}
	if len(gruplar) != 0 {
		t.Errorf("%d grup dondu, bos bekleniyordu", len(gruplar))
	}
}

func TestCihazGrubuYazAyniIPyiGunceller(t *testing.T) {
	s := newTestStore(t)
	if err := s.CihazGrubuYaz("192.168.1.50", "misafir"); err != nil {
		t.Fatalf("ilk yazma: %v", err)
	}
	if err := s.CihazGrubuYaz("192.168.1.50", "calisan"); err != nil {
		t.Fatalf("ikinci yazma: %v", err)
	}
	gruplar, _ := s.CihazGruplari()
	if len(gruplar) != 1 || gruplar["192.168.1.50"] != "calisan" {
		t.Errorf("guncelleme yerine ikinci satir olusmus olabilir: %+v", gruplar)
	}
}

// Bos grup, device_names'teki SetDeviceName ile ayni "bos = sil" deseni.
func TestCihazGrubuYazBosGrupKaydiSiler(t *testing.T) {
	s := newTestStore(t)
	if err := s.CihazGrubuYaz("192.168.1.50", "misafir"); err != nil {
		t.Fatalf("yazma: %v", err)
	}
	if err := s.CihazGrubuYaz("192.168.1.50", ""); err != nil {
		t.Fatalf("silme: %v", err)
	}
	gruplar, _ := s.CihazGruplari()
	if _, varMi := gruplar["192.168.1.50"]; varMi {
		t.Error("bos grup kaydi silmedi")
	}
}

func TestCihazGrubuYazGecersizGrupReddedilir(t *testing.T) {
	s := newTestStore(t)
	if err := s.CihazGrubuYaz("192.168.1.50", "ebeveyn"); err == nil {
		t.Error("gecersiz grup kabul edildi")
	}
}

func TestCihazGrubuYazBosIPReddedilir(t *testing.T) {
	s := newTestStore(t)
	if err := s.CihazGrubuYaz("", "misafir"); err == nil {
		t.Error("bos IP kabul edildi")
	}
}

package storage

import (
	"errors"
	"testing"
)

func TestPresetOlusturVeListele(t *testing.T) {
	s := newTestStore(t)

	id, err := s.PresetOlustur(Preset{
		Isim:              "Sinirli E-ticaret",
		TabanKategori:     "e_ticaret",
		VarsayilanAksiyon: "allow",
		Girdiler:          []PresetGirdi{{ServisID: "aliexpress", Aksiyon: "block"}},
	})
	if err != nil {
		t.Fatalf("PresetOlustur: %v", err)
	}
	if id == 0 {
		t.Error("id donmedi")
	}

	presetler, err := s.Presetler()
	if err != nil {
		t.Fatalf("Presetler: %v", err)
	}
	if len(presetler) != 1 {
		t.Fatalf("%d preset dondu, 1 bekleniyordu", len(presetler))
	}
	p := presetler[0]
	if p.Isim != "Sinirli E-ticaret" || p.TabanKategori != "e_ticaret" || p.VarsayilanAksiyon != "allow" {
		t.Errorf("preset yanlis: %+v", p)
	}
	if len(p.Girdiler) != 1 || p.Girdiler[0].ServisID != "aliexpress" || p.Girdiler[0].Aksiyon != "block" {
		t.Errorf("girdiler yanlis: %+v", p.Girdiler)
	}
}

func TestPresetOlusturVarsayilanAksiyonWatch(t *testing.T) {
	s := newTestStore(t)
	id, err := s.PresetOlustur(Preset{Isim: "Test", TabanKategori: "haber"})
	if err != nil {
		t.Fatalf("PresetOlustur: %v", err)
	}
	presetler, _ := s.Presetler()
	for _, p := range presetler {
		if p.ID == id && p.VarsayilanAksiyon != "watch" {
			t.Errorf("varsayilan aksiyon = %q, \"watch\" bekleniyordu", p.VarsayilanAksiyon)
		}
	}
}

func TestPresetOlusturGecersizAksiyonReddedilir(t *testing.T) {
	s := newTestStore(t)
	_, err := s.PresetOlustur(Preset{
		Isim: "Test", TabanKategori: "haber", VarsayilanAksiyon: "sil",
	})
	if err == nil {
		t.Error("gecersiz varsayilan aksiyon kabul edildi")
	}

	_, err = s.PresetOlustur(Preset{
		Isim: "Test", TabanKategori: "haber", VarsayilanAksiyon: "allow",
		Girdiler: []PresetGirdi{{ServisID: "x", Aksiyon: "sil"}},
	})
	if err == nil {
		t.Error("gecersiz girdi aksiyonu kabul edildi")
	}
}

func TestPresetOlusturBosIsimReddedilir(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.PresetOlustur(Preset{TabanKategori: "haber"}); err == nil {
		t.Error("bos isim kabul edildi")
	}
}

func TestPresetGuncelleGirdileriDegistirir(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.PresetOlustur(Preset{
		Isim: "Test", TabanKategori: "e_ticaret", VarsayilanAksiyon: "allow",
		Girdiler: []PresetGirdi{{ServisID: "aliexpress", Aksiyon: "block"}},
	})

	err := s.PresetGuncelle(id, Preset{
		Isim: "Test", TabanKategori: "e_ticaret", VarsayilanAksiyon: "block",
		Girdiler: []PresetGirdi{{ServisID: "amazon", Aksiyon: "allow"}},
	}, "berkay")
	if err != nil {
		t.Fatalf("PresetGuncelle: %v", err)
	}

	presetler, _ := s.Presetler()
	if len(presetler) != 1 {
		t.Fatalf("%d preset dondu, 1 bekleniyordu", len(presetler))
	}
	p := presetler[0]
	if p.VarsayilanAksiyon != "block" {
		t.Errorf("varsayilan aksiyon guncellenmedi: %+v", p)
	}
	if len(p.Girdiler) != 1 || p.Girdiler[0].ServisID != "amazon" {
		t.Errorf("girdiler eskiyle yenisi karismis olabilir: %+v", p.Girdiler)
	}
}

func TestPresetGuncelleOlmayanIdHataDoner(t *testing.T) {
	s := newTestStore(t)
	err := s.PresetGuncelle(999, Preset{Isim: "x", TabanKategori: "haber"}, "berkay")
	if !errors.Is(err, ErrPresetYok) {
		t.Errorf("hata = %v, ErrPresetYok bekleniyordu", err)
	}
}

func TestPresetSilKullanilmiyorsaSilinir(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.PresetOlustur(Preset{Isim: "Test", TabanKategori: "haber"})

	if err := s.PresetSil(id); err != nil {
		t.Fatalf("PresetSil: %v", err)
	}
	presetler, _ := s.Presetler()
	if len(presetler) != 0 {
		t.Errorf("preset silinmedi: %+v", presetler)
	}
}

func TestPresetSilOlmayanIdHataDoner(t *testing.T) {
	s := newTestStore(t)
	if err := s.PresetSil(999); !errors.Is(err, ErrPresetYok) {
		t.Errorf("hata = %v, ErrPresetYok bekleniyordu", err)
	}
}

// Kullanimdaki preset silinmeye calisilirsa reddedilmeli -- Task 4'te
// AtamaYap eklendikten sonra bu test gecerli hale gelir, simdiden
// TestPresetSilKullanimdaysaReddedilir olarak Task 4'e tasinacak.

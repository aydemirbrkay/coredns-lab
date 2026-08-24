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

func TestPresetGuncelleAtanmisikenTabanKategoriDegistirmeReddedilir(t *testing.T) {
	s := newTestStore(t)
	s.KategorileriTohumla()
	id, _ := s.PresetOlustur(Preset{Isim: "Test", TabanKategori: "e_ticaret"})
	if err := s.AtamaYap(PresetAtama{
		KapsamTipi: "grup", Kapsam: "misafir", Kategori: "e_ticaret", PresetID: id,
	}, "berkay"); err != nil {
		t.Fatalf("AtamaYap: %v", err)
	}

	err := s.PresetGuncelle(id, Preset{Isim: "Test", TabanKategori: "haber"}, "berkay")
	if err == nil {
		t.Error("atanmis presetin taban kategorisi degistirilmesine izin verildi")
	}

	// Ayni preseti taban kategoriyi DEGISTIRMEDEN guncellemek hala calismali
	// (isim/varsayilan_aksiyon/girdiler serbest).
	if err := s.PresetGuncelle(id, Preset{
		Isim: "Test 2", TabanKategori: "e_ticaret", VarsayilanAksiyon: "block",
	}, "berkay"); err != nil {
		t.Errorf("ayni kategoriyle guncelleme reddedildi: %v", err)
	}
}

func TestPresetGuncelleAtanmamiskenTabanKategoriDegisir(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.PresetOlustur(Preset{Isim: "Test", TabanKategori: "e_ticaret"})

	if err := s.PresetGuncelle(id, Preset{Isim: "Test", TabanKategori: "haber"}, "berkay"); err != nil {
		t.Fatalf("PresetGuncelle: %v", err)
	}

	presetler, _ := s.Presetler()
	if len(presetler) != 1 || presetler[0].TabanKategori != "haber" {
		t.Errorf("taban kategori guncellenmedi: %+v", presetler)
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

func TestAtamaYapPolitikaKurallariniMateryalizeEder(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.KategorileriTohumla(); err != nil {
		t.Fatalf("servis tohumu: %v", err)
	}
	id, _ := s.PresetOlustur(Preset{
		Isim: "Sinirli E-ticaret", TabanKategori: "e_ticaret", VarsayilanAksiyon: "allow",
		Girdiler: []PresetGirdi{{ServisID: "aliexpress", Aksiyon: "block"}},
	})

	err := s.AtamaYap(PresetAtama{
		KapsamTipi: "grup", Kapsam: "misafir", Kategori: "e_ticaret", PresetID: id,
	}, "berkay")
	if err != nil {
		t.Fatalf("AtamaYap: %v", err)
	}

	kurallar, err := s.Kurallar()
	if err != nil {
		t.Fatalf("Kurallar: %v", err)
	}

	var katKural, servisKural *Kural
	for i := range kurallar {
		k := &kurallar[i]
		if k.KapsamTipi != "grup" || k.Kapsam != "misafir" {
			continue
		}
		switch {
		case k.HedefTipi == "kategori" && k.Hedef == "e_ticaret":
			katKural = k
		case k.HedefTipi == "servis" && k.Hedef == "aliexpress":
			servisKural = k
		}
	}
	if katKural == nil || katKural.Aksiyon != "allow" {
		t.Errorf("kategori kurali yazilmadi ya da aksiyonu yanlis: %+v", katKural)
	}
	if servisKural == nil || servisKural.Aksiyon != "block" {
		t.Errorf("servis kurali yazilmadi ya da aksiyonu yanlis: %+v", servisKural)
	}
}

func TestAtamaKaldirMateryalizasyonuTemizler(t *testing.T) {
	s := newTestStore(t)
	s.KategorileriTohumla()
	id, _ := s.PresetOlustur(Preset{Isim: "Test", TabanKategori: "e_ticaret", VarsayilanAksiyon: "block"})
	s.AtamaYap(PresetAtama{KapsamTipi: "grup", Kapsam: "misafir", Kategori: "e_ticaret", PresetID: id}, "berkay")

	if err := s.AtamaKaldir("grup", "misafir", "e_ticaret"); err != nil {
		t.Fatalf("AtamaKaldir: %v", err)
	}

	kurallar, _ := s.Kurallar()
	for _, k := range kurallar {
		if k.KapsamTipi == "grup" && k.Kapsam == "misafir" {
			t.Errorf("atama kaldirilmasina ragmen kural kaldi: %+v", k)
		}
	}
	atamalar, err := s.PresetAtamalari("grup", "misafir")
	if err != nil {
		t.Fatalf("PresetAtamalari: %v", err)
	}
	if len(atamalar) != 0 {
		t.Errorf("atama tablosunda hala satir var: %+v", atamalar)
	}
}

func TestPresetGuncelleTumAtamalariYenidenMateryalizeEder(t *testing.T) {
	s := newTestStore(t)
	s.KategorileriTohumla()
	id, _ := s.PresetOlustur(Preset{
		Isim: "Test", TabanKategori: "e_ticaret", VarsayilanAksiyon: "allow",
		Girdiler: []PresetGirdi{{ServisID: "aliexpress", Aksiyon: "block"}},
	})
	s.AtamaYap(PresetAtama{KapsamTipi: "grup", Kapsam: "misafir", Kategori: "e_ticaret", PresetID: id}, "berkay")
	s.AtamaYap(PresetAtama{KapsamTipi: "grup", Kapsam: "calisan", Kategori: "e_ticaret", PresetID: id}, "berkay")

	err := s.PresetGuncelle(id, Preset{
		Isim: "Test", TabanKategori: "e_ticaret", VarsayilanAksiyon: "block",
		Girdiler: []PresetGirdi{{ServisID: "amazon", Aksiyon: "allow"}},
	}, "berkay")
	if err != nil {
		t.Fatalf("PresetGuncelle: %v", err)
	}

	kurallar, _ := s.Kurallar()
	for _, kapsam := range []string{"misafir", "calisan"} {
		var buldu bool
		for _, k := range kurallar {
			if k.KapsamTipi == "grup" && k.Kapsam == kapsam &&
				k.HedefTipi == "servis" && k.Hedef == "amazon" && k.Aksiyon == "allow" {
				buldu = true
			}
			if k.KapsamTipi == "grup" && k.Kapsam == kapsam &&
				k.HedefTipi == "servis" && k.Hedef == "aliexpress" {
				t.Errorf("%s: eski girdi (aliexpress) temizlenmemis", kapsam)
			}
		}
		if !buldu {
			t.Errorf("%s: yeni girdi (amazon) materyalize edilmemis", kapsam)
		}
	}
}

func TestPresetSilKullanimdaysaReddedilir(t *testing.T) {
	s := newTestStore(t)
	s.KategorileriTohumla()
	id, _ := s.PresetOlustur(Preset{Isim: "Test", TabanKategori: "e_ticaret"})
	s.AtamaYap(PresetAtama{KapsamTipi: "grup", Kapsam: "misafir", Kategori: "e_ticaret", PresetID: id}, "berkay")

	err := s.PresetSil(id)
	if !errors.Is(err, ErrPresetKullanimda) {
		t.Errorf("hata = %v, ErrPresetKullanimda bekleniyordu", err)
	}
}

func TestAtamaYapKategoriUyusmazsaReddedilir(t *testing.T) {
	s := newTestStore(t)
	s.KategorileriTohumla()
	id, _ := s.PresetOlustur(Preset{Isim: "Test", TabanKategori: "e_ticaret"})

	err := s.AtamaYap(PresetAtama{
		KapsamTipi: "grup", Kapsam: "misafir", Kategori: "haber", PresetID: id,
	}, "berkay")
	if err == nil {
		t.Error("kategori/preset uyusmazligi kabul edildi")
	}
}

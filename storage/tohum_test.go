package storage

import "testing"

func TestKategorileriTohumla(t *testing.T) {
	s := newTestStore(t)

	n, err := s.KategorileriTohumla()
	if err != nil {
		t.Fatalf("KategorileriTohumla: %v", err)
	}
	if n < 100 {
		t.Errorf("%d alan adi tohumlandi, curated liste daha genis olmali", n)
	}

	girdiler, _, _ := s.KategoriGirdileri(0, 0)
	bul := func(d string) KategoriGirdisi {
		for _, g := range girdiler {
			if g.Domain == d {
				return g
			}
		}
		return KategoriGirdisi{}
	}

	// CDN alan adlari da listede olmali: instagram.com engellenip
	// cdninstagram.com acik kalirsa engelleme fiilen delinir (plan 8.B).
	for _, d := range []string{"instagram.com", "cdninstagram.com"} {
		g := bul(d)
		if g.Kategori != "sosyal_medya" || g.ServisID != "instagram" {
			t.Errorf("%s yanlis siniflandirilmis: %+v", d, g)
		}
	}

	// fbcdn.net Meta'nin PAYLASILAN CDN'i: hem Facebook hem Instagram
	// icerigini tasiyor. Servis sahipligi "facebook" olarak dogru
	// isaretli, ama KATEGORI ayni oldugu icin kategori duzeyinde
	// engelleme ikisini de kapsiyor.
	//
	// Bilinen sinir: yalnizca "instagram" SERVISINI engellemek
	// fbcdn.net'i kapsamaz ve gorseller yuklenmeye devam edebilir. Bu
	// gercek bir altyapi ozelligi, siniflandirma hatasi degil -- yanlis
	// sahiplik yazarak "cozmek" paneli yalan soyler hale getirirdi.
	if g := bul("fbcdn.net"); g.Kategori != "sosyal_medya" {
		t.Errorf("fbcdn.net kategorisi = %q, sosyal_medya olmaliydi", g.Kategori)
	}
	if g := bul("youtube.com"); g.Kategori != "video_yayin" {
		t.Errorf("youtube.com = %+v", g)
	}
	if g := bul("binance.com"); g.Kategori != "finans" {
		t.Errorf("binance.com = %+v", g)
	}
	// Bankalar ve kripto AYNI kategoride (plan bolum 4 karari).
	if g := bul("ziraatbank.com.tr"); g.Kategori != "finans" {
		t.Errorf("ziraatbank.com.tr = %+v", g)
	}
}

// Tohumlama IDEMPOTENT: her acilista calisiyor, tekrar tekrar cagrilmasi
// zararsiz olmali.
func TestKategorileriTohumlaIdempotent(t *testing.T) {
	s := newTestStore(t)

	n1, err := s.KategorileriTohumla()
	if err != nil {
		t.Fatalf("ilk tohumlama: %v", err)
	}
	if _, err := s.KategorileriTohumla(); err != nil {
		t.Fatalf("ikinci tohumlama: %v", err)
	}

	girdiler, _, _ := s.KategoriGirdileri(0, 0)
	if len(girdiler) != n1 {
		t.Errorf("%d girdi var, %d olmaliydi -- tohumlama kopya uretti", len(girdiler), n1)
	}
}

// Gomulu liste, kullanicinin ELLE duzeltmesini EZMEMELI. Bu, tohumlamanin
// her acilista calismasini guvenli kilan sey.
func TestTohumlamaElleDuzeltmeyiEzmez(t *testing.T) {
	s := newTestStore(t)

	// Kullanici instagram.com'u baska bir kategoriye tasidi.
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "instagram.com", Kategori: "egitim"},
	}, KaynakElle); err != nil {
		t.Fatalf("elle yazim: %v", err)
	}

	if _, err := s.KategorileriTohumla(); err != nil {
		t.Fatalf("tohumlama: %v", err)
	}

	girdiler, _, _ := s.KategoriGirdileri(0, 0)
	for _, g := range girdiler {
		if g.Domain == "instagram.com" {
			if g.Kategori != "egitim" {
				t.Errorf("elle duzeltme ezildi: %+v", g)
			}
			return
		}
	}
	t.Error("instagram.com bulunamadi")
}

func TestGomuluKategoriler(t *testing.T) {
	kategoriler := GomuluKategoriler()
	beklenen := map[string]bool{
		"sosyal_medya": true, "video_yayin": true, "oyun": true,
		"e_ticaret": true, "egitim": true, "haber": true, "finans": true,
	}
	for _, k := range kategoriler {
		delete(beklenen, k)
	}
	if len(beklenen) != 0 {
		t.Errorf("eksik kategoriler: %v (donen: %v)", beklenen, kategoriler)
	}
}

// Gomulu listede AYNI alan adi iki servise ait olmamali: hangisinin
// kazandigi yazim sirasina kalirdi ve panelde tutarsiz gorunurdu.
func TestGomuluListedeKopyaAlanAdiYok(t *testing.T) {
	liste, err := gomuluListeyiCoz()
	if err != nil {
		t.Fatalf("liste cozulemedi: %v", err)
	}

	sahip := map[string]string{}
	for _, sv := range liste.Servisler {
		for _, alan := range sv.Alanlar {
			if onceki, varmi := sahip[alan]; varmi {
				t.Errorf("%s hem %q hem %q servisinde", alan, onceki, sv.ID)
			}
			sahip[alan] = sv.ID
		}
	}
}

// Servis id'leri benzersiz olmali: SQLite birincil anahtar zaten zorlar
// ama sessizce ustune yazar; burada gorunur bir hata istiyoruz.
func TestGomuluListedeKopyaServisIdYok(t *testing.T) {
	liste, _ := gomuluListeyiCoz()
	gorulen := map[string]bool{}
	for _, sv := range liste.Servisler {
		if gorulen[sv.ID] {
			t.Errorf("kopya servis id: %q", sv.ID)
		}
		gorulen[sv.ID] = true
		if sv.ID == "" || sv.Ad == "" || sv.Kategori == "" || len(sv.Alanlar) == 0 {
			t.Errorf("eksik alanli servis: %+v", sv)
		}
	}
}

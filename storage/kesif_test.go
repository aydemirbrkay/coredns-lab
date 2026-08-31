package storage

import (
	"testing"
	"time"
)

func kesifAdaySatiriEkle(t *testing.T, s *Store, domain, servisID, kategori string) int64 {
	t.Helper()
	simdi := time.Now().UTC().Format(tsLayout)
	res, err := s.db.Exec(
		`INSERT INTO kesif_onerileri (domain, servis_id, kategori, yontem, gorulme, ilk_gorulen, son_gorulme)
		 VALUES (?,?,?,'isim_eslesmesi',1,?,?)`,
		domain, servisID, kategori, simdi, simdi)
	if err != nil {
		t.Fatalf("aday eklenemedi: %v", err)
	}
	id, _ := res.LastInsertId()
	return id
}

func TestKesifOnerileriListelerBekleyenleri(t *testing.T) {
	s := newTestStore(t)
	kesifAdaySatiriEkle(t, s, "igcdn2.net", "instagram", "sosyal_medya")

	oneriler, err := s.KesifOnerileri()
	if err != nil {
		t.Fatalf("KesifOnerileri: %v", err)
	}
	if len(oneriler) != 1 || oneriler[0].Domain != "igcdn2.net" {
		t.Fatalf("oneriler = %+v", oneriler)
	}
}

func TestKesifOnaylaKategoriDomainYazarVeDurumGuncellenir(t *testing.T) {
	s := newTestStore(t)
	id := kesifAdaySatiriEkle(t, s, "igcdn2.net", "instagram", "sosyal_medya")

	if err := s.KesifOnayla(id, "berkay", "fqdn"); err != nil {
		t.Fatalf("KesifOnayla: %v", err)
	}

	girdiler, err := s.KategoriGirdileri()
	if err != nil {
		t.Fatalf("KategoriGirdileri: %v", err)
	}
	var bulundu bool
	for _, g := range girdiler {
		if g.Domain == "igcdn2.net" {
			bulundu = true
			if g.Kaynak != KaynakElle || g.ServisID != "instagram" {
				t.Errorf("girdi yanlis: %+v", g)
			}
		}
	}
	if !bulundu {
		t.Fatal("igcdn2.net kategori_domain'e yazilmadi")
	}

	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 0 {
		t.Fatalf("onaylanan oneri hala bekliyor listesinde: %+v", oneriler)
	}
}

func TestKesifOnaylaElleKaydinUzerineYazmaz(t *testing.T) {
	s := newTestStore(t)
	// onceden ELLE duzeltilmis bir kayit var
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "igcdn2.net", Kategori: "e_ticaret", ServisID: "baska-servis"},
	}, KaynakElle); err != nil {
		t.Fatalf("on kosul KategoriYaz: %v", err)
	}

	id := kesifAdaySatiriEkle(t, s, "igcdn2.net", "instagram", "sosyal_medya")
	if err := s.KesifOnayla(id, "berkay", "fqdn"); err != nil {
		t.Fatalf("KesifOnayla: %v", err)
	}

	girdiler, _ := s.KategoriGirdileri()
	for _, g := range girdiler {
		if g.Domain == "igcdn2.net" && g.ServisID != "baska-servis" {
			t.Errorf("elle kayit ezildi: %+v", g)
		}
	}

	// Siniflandirma yazilmasa da ADMININ ONAY KARARI gecerli olmali --
	// oneri 'bekliyor' listesinde KALMAMALI (final inceleme, Important #2).
	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 0 {
		t.Fatalf("elle korumasi nedeniyle yazilmayan oneri hala bekliyor listesinde: %+v", oneriler)
	}
}

func TestKesifReddetBirDahaOnerilmez(t *testing.T) {
	s := newTestStore(t)
	id := kesifAdaySatiriEkle(t, s, "igcdn2.net", "instagram", "sosyal_medya")

	if err := s.KesifReddet(id); err != nil {
		t.Fatalf("KesifReddet: %v", err)
	}
	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 0 {
		t.Fatalf("reddedilen hala bekliyor listesinde: %+v", oneriler)
	}
}

func TestKesifTopluOnaylaBirdenFazlaOneriyiTekSeferdeYazar(t *testing.T) {
	s := newTestStore(t)
	id1 := kesifAdaySatiriEkle(t, s, "igcdn2.net", "instagram", "sosyal_medya")
	id2 := kesifAdaySatiriEkle(t, s, "edge-x9.io", "facebook", "sosyal_medya")

	if err := s.KesifTopluOnayla([]int64{id1, id2}, "berkay", "fqdn"); err != nil {
		t.Fatalf("KesifTopluOnayla: %v", err)
	}

	girdiler, _ := s.KategoriGirdileri()
	bulunan := map[string]bool{}
	for _, g := range girdiler {
		bulunan[g.Domain] = true
	}
	if !bulunan["igcdn2.net"] || !bulunan["edge-x9.io"] {
		t.Fatalf("her iki domain de kategori_domain'e yazilmis olmali: %+v", girdiler)
	}
	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 0 {
		t.Fatalf("onaylanan oneriler hala bekliyor listesinde: %+v", oneriler)
	}
}

func TestKesifSemaYuklenir(t *testing.T) {
	s := newTestStore(t)

	if _, err := s.db.Exec(
		`INSERT INTO kesif_onerileri (domain, servis_id, kategori, yontem, ilk_gorulen, son_gorulme)
		 VALUES (?,?,?,?,?,?)`,
		"igcdn2.net", "instagram", "sosyal_medya", "isim_eslesmesi", "2026-08-31", "2026-08-31"); err != nil {
		t.Fatalf("kesif_onerileri'ne yazilamadi: %v", err)
	}

	if _, err := s.db.Exec(`INSERT INTO kesif_durum (id) VALUES (1)`); err != nil {
		t.Fatalf("kesif_durum'a yazilamadi: %v", err)
	}
}

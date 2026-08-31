package storage

import "testing"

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

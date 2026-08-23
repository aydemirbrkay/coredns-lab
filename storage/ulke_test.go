package storage

import (
	"testing"
	"time"
)

// country_code, kaydin OpenObserve'e giden alanlarindan biri: cevaptaki
// ilk A/AAAA adresinin ulkesi. Panelde bayrak olarak gosteriliyor.
//
// Yeni bir log alani eklemenin ALTI DOSYALIK recetesi var (Event,
// eventKayda, kayitEvent, kayitSorgusu, observetest semasi+INSERT,
// controlpanel row/newRow). Bu test, storage tarafindaki dortunu birden
// zorluyor: alan yazilip geri okunabiliyor mu.
func TestCountryCodeYazilipGeriOkunur(t *testing.T) {
	s, _ := newTestStoreObserve(t)

	in := Event{
		TS:          time.Now().Truncate(time.Millisecond),
		ClientIP:    "192.168.1.50",
		QName:       "github.com",
		QType:       "A",
		Rcode:       "NOERROR",
		Answers:     []string{"140.82.121.3"},
		Decision:    "allow",
		CountryCode: "DE",
		LatencyMS:   12.5,
	}
	if _, err := s.WriteBatch([]Event{in}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	got, err := s.Query(QueryFilter{})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("%d kayit dondu, 1 bekleniyordu", len(got))
	}
	if got[0].CountryCode != "DE" {
		t.Errorf("country_code = %q, beklenen %q", got[0].CountryCode, "DE")
	}
}

// Ulke bilinmiyorsa (ozel adres, anycast, cevapsiz sorgu) alan bos kalir.
// Bu bir hata DEGIL: yazma da okuma da sorunsuz calismali.
func TestCountryCodeBosOlabilir(t *testing.T) {
	s, _ := newTestStoreObserve(t)

	if _, err := s.WriteBatch([]Event{{
		TS:       time.Now(),
		ClientIP: "192.168.1.50",
		QName:    "one.one.one.one",
		QType:    "A",
		Rcode:    "NOERROR",
		Answers:  []string{"1.1.1.1"},
		Decision: "allow",
	}}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	got, err := s.Query(QueryFilter{})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(got) != 1 || got[0].CountryCode != "" {
		t.Errorf("bos ulke kodu beklenirdi: %+v", got)
	}
}

// Ulkeye gore suzme. Kullanici girdisi SQL METNINE gomuldugu icin
// (OpenObserve _search parametreli sorgu kabul etmiyor, bkz.
// storage/sorgu.go bas yorumu) kacislama ZORUNLU -- asagidaki enjeksiyon
// testi tam da bunu bekliyor.
func TestQueryUlkeyeGoreSuzer(t *testing.T) {
	s, _ := newTestStoreObserve(t)

	kayitlar := []Event{
		{TS: time.Now(), ClientIP: "192.168.1.1", QName: "a.example", QType: "A", Rcode: "NOERROR", CountryCode: "US"},
		{TS: time.Now(), ClientIP: "192.168.1.2", QName: "b.example", QType: "A", Rcode: "NOERROR", CountryCode: "DE"},
		{TS: time.Now(), ClientIP: "192.168.1.3", QName: "c.example", QType: "A", Rcode: "NOERROR", CountryCode: "US"},
	}
	if _, err := s.WriteBatch(kayitlar); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	got, err := s.Query(QueryFilter{Country: "US"})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("%d kayit dondu, 2 bekleniyordu: %+v", len(got), got)
	}
	for _, e := range got {
		if e.CountryCode != "US" {
			t.Errorf("suzme calismadi: %+v", e)
		}
	}
}

// Tek tirnak iceren bir ulke kodu sorguyu BOZMAMALI. Kacislama
// atlanirsa bu girdi SQL sozdizimini kirar ve hata doner; kacislanirsa
// yalnizca "eslesme yok" olur.
func TestQueryUlkeKoduEnjeksiyonaKapali(t *testing.T) {
	s, _ := newTestStoreObserve(t)

	if _, err := s.WriteBatch([]Event{
		{TS: time.Now(), ClientIP: "192.168.1.1", QName: "a.example", QType: "A", Rcode: "NOERROR", CountryCode: "US"},
	}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	got, err := s.Query(QueryFilter{Country: "US' OR '1'='1"})
	if err != nil {
		t.Fatalf("kacislanmis girdi hata vermemeli: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("enjeksiyon calisti, %d kayit dondu: %+v", len(got), got)
	}
}

// category, kaydin OpenObserve'e giden alanlarindan biri. dnsfilter
// dolduruyor, panel kategori dagilimini buna dayandiriyor.
func TestCategoryYazilipGeriOkunur(t *testing.T) {
	s, _ := newTestStoreObserve(t)

	if _, err := s.WriteBatch([]Event{{
		TS:       time.Now().Truncate(time.Millisecond),
		ClientIP: "192.168.1.50",
		QName:    "instagram.com",
		QType:    "A",
		Rcode:    "NOERROR",
		Category: "sosyal_medya",
		Service:  "instagram",
		Decision: "block",
	}}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	got, err := s.Query(QueryFilter{})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("%d kayit dondu", len(got))
	}
	if got[0].Category != "sosyal_medya" {
		t.Errorf("category = %q", got[0].Category)
	}
	if got[0].Service != "instagram" {
		t.Errorf("service = %q", got[0].Service)
	}
}

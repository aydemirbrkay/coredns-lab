package storage

import (
	"testing"
	"time"
)

// "tam": yalniz BIREBIR ayni qname eslesmeli.
func TestOlasiEslesmelerTamSadeceBirebirAyni(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	simdi := time.Now().Add(-time.Hour)
	seed(t, s, simdi,
		ev("twitch.tv", 5), ev("www.twitch.tv", 3), ev("nottwitch.tv", 1))

	sonuc, err := s.OlasiEslesmeler("twitch.tv", "tam")
	if err != nil {
		t.Fatalf("OlasiEslesmeler: %v", err)
	}
	if len(sonuc.Eslesenler) != 1 || sonuc.Eslesenler[0].Domain != "twitch.tv" || sonuc.Eslesenler[0].Count != 5 {
		t.Errorf("eslesenler = %+v, yalniz twitch.tv(5) olmaliydi", sonuc.Eslesenler)
	}
}

// "alt_alan_adlari" (tumu): hedef VE tum alt alan adlari eslesmeli,
// alakasiz benzer isimli bir alan adi (nottwitch.tv) ETKILENMEMELI.
func TestOlasiEslesmelerTumuAltAlanAdlariniKapsar(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	simdi := time.Now().Add(-time.Hour)
	seed(t, s, simdi,
		ev("twitch.tv", 5), ev("www.twitch.tv", 3), ev("video-edge.twitch.tv", 2), ev("nottwitch.tv", 1))

	sonuc, err := s.OlasiEslesmeler("twitch.tv", "alt_alan_adlari")
	if err != nil {
		t.Fatalf("OlasiEslesmeler: %v", err)
	}
	if len(sonuc.Eslesenler) != 3 {
		t.Fatalf("%d eslesen var, 3 olmaliydi: %+v", len(sonuc.Eslesenler), sonuc.Eslesenler)
	}
	for _, e := range sonuc.Eslesenler {
		if e.Domain == "nottwitch.tv" {
			t.Error("nottwitch.tv yanlislikla eslesti")
		}
	}
	if sonuc.ToplamSorgu != 10 {
		t.Errorf("ToplamSorgu = %d, 10 olmaliydi (5+3+2)", sonuc.ToplamSorgu)
	}
}

// "benzeri": PSL KIMLIK ETIKETI daraltmasi kullanilmali -- gercek DNS
// karar mantigiyla (dnsfilter/filter.go) AYNI sonucu vermeli.
//
//   - "mail.google.com" YAKALANMAMALI: kimlik etiketi "google" (mail bir
//     ALT ALAN ADI, kayitli alan degil).
//   - "hotmail.com" YAKALANMALI: kimlik etiketi "hotmail" ve "mail" onun
//     ALT DIZESI -- "notinstagram"/"instagram" ile AYNI kural, "benzeri"
//     modunun TANIMI geregi (alt dize arama).
//   - "yahoo.com" YAKALANMAMALI: kimlik etiketinde "mail" hic gecmiyor.
func TestOlasiEslesmelerBenzeriKimlikEtiketiDaraltmasi(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	simdi := time.Now().Add(-time.Hour)
	seed(t, s, simdi,
		ev("mail.com", 4), ev("mail.google.com", 9), ev("hotmail.com", 2), ev("yahoo.com", 6))

	sonuc, err := s.OlasiEslesmeler("mail", "benzeri")
	if err != nil {
		t.Fatalf("OlasiEslesmeler: %v", err)
	}
	alanlar := map[string]int64{}
	for _, e := range sonuc.Eslesenler {
		alanlar[e.Domain] = e.Count
	}
	if alanlar["mail.google.com"] != 0 {
		t.Errorf("mail.google.com yanlislikla eslesti (adet=%d) -- kimlik etiketi 'google' olmaliydi", alanlar["mail.google.com"])
	}
	if alanlar["mail.com"] != 4 {
		t.Errorf("mail.com = %d, 4 olmaliydi", alanlar["mail.com"])
	}
	if alanlar["hotmail.com"] != 2 {
		t.Errorf("hotmail.com = %d, 2 olmaliydi ('mail' onun alt dizesi -- benzeri modunun tanimi geregi eslesmeli)", alanlar["hotmail.com"])
	}
	if alanlar["yahoo.com"] != 0 {
		t.Error("yahoo.com yanlislikla eslesti -- kimlik etiketinde 'mail' hic gecmiyor")
	}
}

// "benzeri" + BILINEN SERVIS: token bir servis kimligiyle BIREBIR
// ayniysa GERCEK enforcement gibi yalniz SERVISIN KENDI alan adlari
// eslesmeli, alt dize/substring ARANMAMALI. Bu, onizlemenin
// dnsfilter'daki "bilinen marka kisayolu" (Grup 3.6) ile TUTARLI
// kalmasini kanitlar -- aksi halde onizleme "notinstagram.com"u
// gosterir ama gercek kural onu HIC ENGELLEMEZDI.
func TestOlasiEslesmelerBenzeriBilinenServisSadeceKendiAlanlari(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	simdi := time.Now().Add(-time.Hour)
	seed(t, s, simdi,
		ev("instagram.com", 7), ev("cdninstagram.com", 3), ev("notinstagram.com", 1))

	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "instagram.com", Kategori: "sosyal_medya", ServisID: "instagram"},
		{Domain: "cdninstagram.com", Kategori: "sosyal_medya", ServisID: "instagram"},
	}, KaynakGomulu); err != nil {
		t.Fatalf("KategoriYaz: %v", err)
	}

	sonuc, err := s.OlasiEslesmeler("instagram", "benzeri")
	if err != nil {
		t.Fatalf("OlasiEslesmeler: %v", err)
	}
	alanlar := map[string]bool{}
	for _, e := range sonuc.Eslesenler {
		alanlar[e.Domain] = true
	}
	if !alanlar["instagram.com"] || !alanlar["cdninstagram.com"] {
		t.Errorf("bilinen servis alan adlari eksik: %+v", sonuc.Eslesenler)
	}
	if alanlar["notinstagram.com"] {
		t.Error("notinstagram.com yanlislikla eslesti -- bilinen marka alt dize aramasi KULLANMAMALIYDI")
	}
}

// Bos hedef ya da OpenObserve baglantisi yoksa GUVENLI davranmali.
func TestOlasiEslesmelerBosHedefBosSonucDoner(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	sonuc, err := s.OlasiEslesmeler("", "tam")
	if err != nil {
		t.Fatalf("OlasiEslesmeler: %v", err)
	}
	if len(sonuc.Eslesenler) != 0 {
		t.Errorf("bos hedef icin eslesen donmemeliydi: %+v", sonuc.Eslesenler)
	}
}

func TestOlasiEslesmelerBaglantiYokIseHataDoner(t *testing.T) {
	s := newTestStore(t) // OpenObserveBagla cagrilmadi
	if _, err := s.OlasiEslesmeler("twitch", "benzeri"); err == nil {
		t.Error("baglanti yokken hata beklenirdi")
	}
}

// ---- test yardimcilari ----

type tohumKayit struct {
	qname string
	adet  int
}

func ev(qname string, adet int) tohumKayit { return tohumKayit{qname: qname, adet: adet} }

// seed, her tohumKayit icin "adet" kadar tekrar eden Event yazar --
// OlasiEslesmeler'in GROUP BY ... count(*) sorgusunun gercek sorgu
// tekrarlarini dogru saydigini kanitlamak icin.
func seed(t *testing.T, s *Store, taban time.Time, kayitlar ...tohumKayit) {
	t.Helper()
	var events []Event
	for _, k := range kayitlar {
		for i := 0; i < k.adet; i++ {
			events = append(events, Event{
				TS:       taban.Add(time.Duration(i) * time.Second),
				ClientIP: "192.168.1.50", QName: k.qname, QType: "A", Rcode: "NOERROR", Decision: "allow",
			})
		}
	}
	if _, err := s.WriteBatch(events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
}

package storage

import (
	"strings"
	"testing"
)

func TestKuralEkleVeListele(t *testing.T) {
	s := newTestStore(t)

	id, err := s.KuralEkle(Kural{Hedef: "instagram.com", Aksiyon: "block", Olusturan: "berkay"})
	if err != nil {
		t.Fatalf("KuralEkle: %v", err)
	}
	if id == 0 {
		t.Error("id donmedi")
	}

	kurallar, err := s.Kurallar()
	if err != nil {
		t.Fatalf("Kurallar: %v", err)
	}
	if len(kurallar) != 1 {
		t.Fatalf("%d kural dondu, 1 bekleniyordu", len(kurallar))
	}

	k := kurallar[0]
	if k.Hedef != "instagram.com" || k.Aksiyon != "block" || k.Olusturan != "berkay" {
		t.Errorf("kural yanlis: %+v", k)
	}
	// Varsayilanlar: tekil alan adi, global kapsam.
	if k.HedefTipi != "domain" || k.KapsamTipi != "global" {
		t.Errorf("varsayilanlar uygulanmadi: %+v", k)
	}
	if k.Olusturuldu.IsZero() {
		t.Error("olusturuldu bos")
	}
}

// Bos kural tablosu = HICBIR SEY ENGELLI DEGIL. Projenin acik kurali bu;
// bir regresyon burada yakalanmali.
func TestKurallarBosTabloBosDoner(t *testing.T) {
	s := newTestStore(t)
	kurallar, err := s.Kurallar()
	if err != nil {
		t.Fatalf("Kurallar: %v", err)
	}
	if len(kurallar) != 0 {
		t.Errorf("%d kural dondu, bos olmaliydi", len(kurallar))
	}
}

// Ayni hedefe ikinci kez kural konursa ustune yazilmali. Aksi halde
// panelde ayni alan adi iki satir olarak gorunur ve hangisinin gecerli
// oldugu kayit sirasina kalirdi.
func TestKuralEkleAyniHedefiGunceller(t *testing.T) {
	s := newTestStore(t)

	if _, err := s.KuralEkle(Kural{Hedef: "instagram.com", Aksiyon: "watch"}); err != nil {
		t.Fatalf("ilk ekleme: %v", err)
	}
	if _, err := s.KuralEkle(Kural{Hedef: "instagram.com", Aksiyon: "block"}); err != nil {
		t.Fatalf("ikinci ekleme: %v", err)
	}

	kurallar, _ := s.Kurallar()
	if len(kurallar) != 1 {
		t.Fatalf("%d kural var, 1 olmaliydi (ustune yazilmaliydi)", len(kurallar))
	}
	if kurallar[0].Aksiyon != "block" {
		t.Errorf("aksiyon = %q, guncellenmis olmaliydi", kurallar[0].Aksiyon)
	}
}

// Alan adi NORMALLESTIRILEREK saklanmali: kullanici "  INSTAGRAM.com. "
// yazarsa bu, "instagram.com" ile AYNI kural olmali. Aksi halde ayni site
// icin birden fazla kural olusur ve biri silindiginde digeri kalir.
func TestKuralEkleHedefiNormallestirir(t *testing.T) {
	s := newTestStore(t)

	for _, girdi := range []string{"  INSTAGRAM.com. ", "instagram.COM", "instagram.com"} {
		if _, err := s.KuralEkle(Kural{Hedef: girdi, Aksiyon: "block"}); err != nil {
			t.Fatalf("KuralEkle(%q): %v", girdi, err)
		}
	}

	kurallar, _ := s.Kurallar()
	if len(kurallar) != 1 {
		t.Fatalf("%d kural var, normallestirme sonrasi 1 olmaliydi: %+v", len(kurallar), kurallar)
	}
	if kurallar[0].Hedef != "instagram.com" {
		t.Errorf("hedef = %q, normallestirilmis olmaliydi", kurallar[0].Hedef)
	}
}

func TestKuralSil(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.KuralEkle(Kural{Hedef: "ornek.com", Aksiyon: "block"})

	if err := s.KuralSil(id); err != nil {
		t.Fatalf("KuralSil: %v", err)
	}
	kurallar, _ := s.Kurallar()
	if len(kurallar) != 0 {
		t.Errorf("kural silinmedi: %+v", kurallar)
	}
}

// Olmayan bir id silinmeye calisilirsa bunu SESSIZ gecmemeli: panel
// "silindi" der ama kural durmaya devam ederdi.
func TestKuralSilOlmayanIdHataDoner(t *testing.T) {
	s := newTestStore(t)
	if err := s.KuralSil(9999); err == nil {
		t.Error("olmayan id icin hata beklenirdi")
	}
}

// Gecersiz aksiyon veritabanina GIRMEMELI: dnsfilter bilmedigi bir
// aksiyonla karsilastiginda ne yapacagini bilemez.
func TestKuralEkleGecersizAksiyonuReddeder(t *testing.T) {
	s := newTestStore(t)
	for _, a := range []string{"", "sil", "BLOCK", "engelle"} {
		if _, err := s.KuralEkle(Kural{Hedef: "ornek.com", Aksiyon: a}); err == nil {
			t.Errorf("aksiyon %q kabul edildi, reddedilmeliydi", a)
		}
	}
}

// Bos hedef, domainmatch'te KOK dugumu isaretler ve HER sorguyu
// eslestirirdi -- tek satirlik bir hata tum internetin engellenmesi
// demek olurdu. Depo katmani bunu kabul etmemeli.
func TestKuralEkleBosHedefiReddeder(t *testing.T) {
	s := newTestStore(t)
	for _, h := range []string{"", "   ", ".", "..."} {
		if _, err := s.KuralEkle(Kural{Hedef: h, Aksiyon: "block"}); err == nil {
			t.Errorf("hedef %q kabul edildi, reddedilmeliydi", h)
		}
	}
}

// Kural surumu her DEGISIKLIKTE artmali: dnsfilter bunu izleyip trie'yi
// yeniden kuruyor.
func TestKuralSurumuDegisiklikteArtar(t *testing.T) {
	s := newTestStore(t)
	bas := s.KuralSurumu()

	id, _ := s.KuralEkle(Kural{Hedef: "a.com", Aksiyon: "block"})
	sonraEkleme := s.KuralSurumu()
	if sonraEkleme <= bas {
		t.Errorf("ekleme surumu artirmadi: %d -> %d", bas, sonraEkleme)
	}

	_ = s.KuralSil(id)
	if s.KuralSurumu() <= sonraEkleme {
		t.Errorf("silme surumu artirmadi: %d -> %d", sonraEkleme, s.KuralSurumu())
	}
}

// Cok uzun hedef reddedilmeli: alan adi sinirlari belli (RFC 1035: 253
// bayt) ve sinirsiz metin hem veritabanini hem panel gorunumunu bozar.
func TestKuralEkleCokUzunHedefiReddeder(t *testing.T) {
	s := newTestStore(t)
	uzun := strings.Repeat("a", 300) + ".com"
	if _, err := s.KuralEkle(Kural{Hedef: uzun, Aksiyon: "block"}); err == nil {
		t.Error("300+ karakterlik hedef kabul edildi")
	}
}

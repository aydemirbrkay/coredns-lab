package storage

import (
	"testing"
)

func TestKategoriEkleVeAra(t *testing.T) {
	s := newTestStore(t)

	err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "instagram.com", Kategori: "sosyal_medya", ServisID: "instagram"},
		{Domain: "cdninstagram.com", Kategori: "sosyal_medya", ServisID: "instagram"},
	}, KaynakGomulu)
	if err != nil {
		t.Fatalf("KategoriYaz: %v", err)
	}

	girdiler, err := s.KategoriGirdileri()
	if err != nil {
		t.Fatalf("KategoriGirdileri: %v", err)
	}
	if len(girdiler) != 2 {
		t.Fatalf("%d girdi dondu, 2 bekleniyordu", len(girdiler))
	}
	if girdiler[0].Kategori != "sosyal_medya" || girdiler[0].ServisID != "instagram" {
		t.Errorf("girdi yanlis: %+v", girdiler[0])
	}
}

// ONCELIK KURALI: dusuk oncelikli bir kaynak, yuksek oncelikli bir satirin
// UZERINE YAZAMAZ. Kullanici bir alan adini elle duzelttikten sonra katalog
// yeniden indirildiginde duzeltmesi KORUNMALI -- aksi halde her senkronda
// ayni duzeltmeyi tekrar yapmak gerekirdi.
func TestKategoriYazDusukOncelikYuksegiEzmez(t *testing.T) {
	s := newTestStore(t)

	// Kullanici elle duzeltti.
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "ornek.com", Kategori: "egitim"},
	}, KaynakElle); err != nil {
		t.Fatalf("elle yazim: %v", err)
	}

	// Katalog senkronu ayni alan adini baska bir kategoriye koymak istiyor.
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "ornek.com", Kategori: "oyun"},
	}, KaynakKatalog); err != nil {
		t.Fatalf("katalog yazimi: %v", err)
	}

	girdiler, _ := s.KategoriGirdileri()
	if len(girdiler) != 1 {
		t.Fatalf("%d girdi, 1 olmaliydi", len(girdiler))
	}
	if girdiler[0].Kategori != "egitim" {
		t.Errorf("kategori = %q, elle duzeltme korunmaliydi", girdiler[0].Kategori)
	}
}

// Yuksek oncelikli kaynak dusugu EZEBILIR: kullanici katalogdan gelen bir
// siniflandirmayi duzeltebilmeli.
func TestKategoriYazYuksekOncelikDusuguEzer(t *testing.T) {
	s := newTestStore(t)

	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "ornek.com", Kategori: "oyun"},
	}, KaynakKatalog); err != nil {
		t.Fatalf("katalog yazimi: %v", err)
	}
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "ornek.com", Kategori: "egitim"},
	}, KaynakElle); err != nil {
		t.Fatalf("elle yazim: %v", err)
	}

	girdiler, _ := s.KategoriGirdileri()
	if girdiler[0].Kategori != "egitim" {
		t.Errorf("kategori = %q, elle duzeltme kazanmaliydi", girdiler[0].Kategori)
	}
	if girdiler[0].Kaynak != KaynakElle {
		t.Errorf("kaynak = %q", girdiler[0].Kaynak)
	}
}

// Ayni kaynak kendi kaydini GUNCELLEYEBILIR: katalog yeniden
// indirildiginde bir servisin kategorisi degismis olabilir.
func TestKategoriYazAyniKaynakKendiniGunceller(t *testing.T) {
	s := newTestStore(t)

	_ = s.KategoriYaz([]KategoriGirdisi{{Domain: "a.com", Kategori: "oyun"}}, KaynakKatalog)
	_ = s.KategoriYaz([]KategoriGirdisi{{Domain: "a.com", Kategori: "video_yayin"}}, KaynakKatalog)

	girdiler, _ := s.KategoriGirdileri()
	if girdiler[0].Kategori != "video_yayin" {
		t.Errorf("kategori = %q, ayni kaynak kendini guncelleyebilmeliydi", girdiler[0].Kategori)
	}
}

// Alan adi NORMALLESTIRILMELI: kullanici "  INSTAGRAM.com. " yazarsa bu,
// katalogdan gelen "instagram.com" ile AYNI satir olmali. Aksi halde iki
// kayit olusur ve hangisinin gecerli oldugu belirsizlesir.
func TestKategoriYazDomainiNormallestirir(t *testing.T) {
	s := newTestStore(t)

	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "  INSTAGRAM.com. ", Kategori: "sosyal_medya"},
	}, KaynakElle); err != nil {
		t.Fatalf("KategoriYaz: %v", err)
	}

	girdiler, _ := s.KategoriGirdileri()
	if len(girdiler) != 1 || girdiler[0].Domain != "instagram.com" {
		t.Errorf("normallestirilmemis: %+v", girdiler)
	}
}

// Bos alan adi ya da bos kategori kabul EDILMEMELI: bos alan adi
// domainmatch'te kok dugumu isaretleyip her sorguyu eslestirirdi.
func TestKategoriYazGecersizGirdiyiAtlar(t *testing.T) {
	s := newTestStore(t)

	err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "", Kategori: "sosyal_medya"},
		{Domain: ".", Kategori: "sosyal_medya"},
		{Domain: "gecerli.com", Kategori: ""},
		{Domain: "gecerli.com", Kategori: "oyun"},
	}, KaynakGomulu)
	if err != nil {
		t.Fatalf("KategoriYaz: %v", err)
	}

	girdiler, _ := s.KategoriGirdileri()
	if len(girdiler) != 1 || girdiler[0].Domain != "gecerli.com" {
		t.Errorf("gecersiz girdiler atlanmadi: %+v", girdiler)
	}
}

func TestServisYazVeListele(t *testing.T) {
	s := newTestStore(t)

	err := s.ServisYaz([]Servis{
		{ID: "instagram", Ad: "Instagram", Kategori: "sosyal_medya"},
		{ID: "youtube", Ad: "YouTube", Kategori: "video_yayin"},
	}, KaynakGomulu)
	if err != nil {
		t.Fatalf("ServisYaz: %v", err)
	}

	servisler, err := s.Servisler()
	if err != nil {
		t.Fatalf("Servisler: %v", err)
	}
	if len(servisler) != 2 {
		t.Fatalf("%d servis, 2 bekleniyordu", len(servisler))
	}
}

// Kategori kumesi degisince surum artmali: dnsfilter bunu izleyip
// siniflandirma trie'sini yeniden kuruyor (kural surumuyle ayni desen).
func TestKategoriSurumuDegisiklikteArtar(t *testing.T) {
	s := newTestStore(t)
	bas := s.KategoriSurumu()

	_ = s.KategoriYaz([]KategoriGirdisi{{Domain: "a.com", Kategori: "oyun"}}, KaynakGomulu)
	if s.KategoriSurumu() <= bas {
		t.Errorf("yazim surumu artirmadi: %d -> %d", bas, s.KategoriSurumu())
	}
}

// Elle konan bir siniflandirma silinebilmeli -- kullanici yanlis
// duzeltmesini geri alabilmeli.
func TestKategoriSil(t *testing.T) {
	s := newTestStore(t)
	_ = s.KategoriYaz([]KategoriGirdisi{{Domain: "a.com", Kategori: "oyun"}}, KaynakElle)

	if err := s.KategoriSil("a.com"); err != nil {
		t.Fatalf("KategoriSil: %v", err)
	}
	girdiler, _ := s.KategoriGirdileri()
	if len(girdiler) != 0 {
		t.Errorf("silinmedi: %+v", girdiler)
	}
}

func TestKategoriSilOlmayanHataDoner(t *testing.T) {
	s := newTestStore(t)
	if err := s.KategoriSil("yok.com"); err == nil {
		t.Error("olmayan alan adi icin hata beklenirdi")
	}
}

// Bos batch hicbir sey yapmamali ve HATA VERMEMELI: katalog indirme bos
// bir sonuc dondurebilir.
func TestKategoriYazBosBatchGuvenli(t *testing.T) {
	s := newTestStore(t)
	if err := s.KategoriYaz(nil, KaynakKatalog); err != nil {
		t.Errorf("bos batch hata verdi: %v", err)
	}
}

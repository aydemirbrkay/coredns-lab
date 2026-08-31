package storage

import (
	"testing"
	"time"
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

// KategoriYaz, hedefin TAMAMI bir public suffix ("edu.tr" gibi) olsa
// bile kabul etmeli: bu, TUM bir ust duzey uzantiyi bir kategoriye
// TOPLU olarak etiketlemek icin mesru bir kullanim (bkz. kategoriler.json
// "edu_tr" servisi). Fiilen ENGELLEME ancak kullanici ayrica
// hedef_tipi="kategori" bir politika kurali eklerse gerceklesir --
// siniflandirma tek basina davranisi degistirmez.
//
// KuralEkle (politika kurali) AYNI degeri REDDETMELI: orada dogrudan bir
// aksiyon (block/deny) bagli ve tum uzantiyi aninda kapatirdi.
func TestKategoriYazPublicSuffixDegeriKabulEderKuralEkleReddeder(t *testing.T) {
	s := newTestStore(t)

	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "edu.tr", Kategori: "egitim"},
	}, KaynakGomulu); err != nil {
		t.Fatalf("KategoriYaz: %v", err)
	}
	girdiler, _ := s.KategoriGirdileri()
	if len(girdiler) != 1 || girdiler[0].Domain != "edu.tr" {
		t.Errorf("siniflandirma reddedildi/degisti: %+v", girdiler)
	}

	if _, err := s.KuralEkle(Kural{Hedef: "edu.tr", Aksiyon: "block"}); err == nil {
		t.Error("politika kurali 'edu.tr' kabul edildi, reddedilmeliydi")
	}
}

// KategoriGecersizleriTemizle: Grup 0/1 duzeltmelerinden ONCE yazilmis
// bozuk siniflandirma satirlarini (eski AdGuard ayristirici hatasinin
// urettigi "@@ornek.com" gibi cop kayitlar) veritabanindan siler.
// Dogrudan SQL ile yazildi -- KategoriYaz zaten bu girdileri REDDEDIYOR,
// eski/bozuk veriyi simule etmenin tek yolu dogrudan INSERT.
func TestKategoriGecersizleriTemizleBozukKayitlariSiler(t *testing.T) {
	s := newTestStore(t)

	simdi := time.Now()
	bozukVeGecerli := []struct {
		domain string
		bozuk  bool
	}{
		// "@@||ornek.com" -- eski (Grup 1'den ONCEKI) kuralindanAlanAdi'nin
		// "@@||ornek.com^" girdisinden GERCEKTEN uretecegi deger: "||"
		// oneki "@@" ile basladigi icin TrimPrefix'e YAKALANMAZ, sadece
		// sondaki "^" atilir.
		{"@@||ornek.com", true},
		{"ornek.com##.reklam", true},
		{"~digerdomain.com", true},
		{"1.2.3.4", true},
		{"gecerli.com", false},
		{"cdninstagram.com", false},
	}
	for _, g := range bozukVeGecerli {
		if _, err := s.db.Exec(
			`INSERT INTO kategori_domain (domain, kategori, servis_id, kaynak, oncelik, eklendi)
			 VALUES (?, 'sosyal_medya', '', ?, 1, ?)`,
			g.domain, KaynakKatalog, simdi); err != nil {
			t.Fatalf("dogrudan ekleme (%s): %v", g.domain, err)
		}
	}

	silinen, err := s.KategoriGecersizleriTemizle()
	if err != nil {
		t.Fatalf("KategoriGecersizleriTemizle: %v", err)
	}
	if silinen != 4 {
		t.Errorf("silinen = %d, 4 olmaliydi", silinen)
	}

	kalan, _ := s.KategoriGirdileri()
	if len(kalan) != 2 {
		t.Fatalf("%d girdi kaldi, 2 olmaliydi: %+v", len(kalan), kalan)
	}
	kalanlar := map[string]bool{}
	for _, g := range kalan {
		kalanlar[g.Domain] = true
	}
	if !kalanlar["gecerli.com"] || !kalanlar["cdninstagram.com"] {
		t.Errorf("gecerli kayitlar da silinmis: %+v", kalan)
	}
}

// Idempotent: ikinci cagrida (temizlenecek bir sey kalmayinca) 0 donmeli
// ve gecerli veriye dokunulmamali.
func TestKategoriGecersizleriTemizleIkinciCagridaSifirDoner(t *testing.T) {
	s := newTestStore(t)
	_ = s.KategoriYaz([]KategoriGirdisi{{Domain: "gecerli.com", Kategori: "oyun"}}, KaynakGomulu)

	if _, err := s.KategoriGecersizleriTemizle(); err != nil {
		t.Fatalf("ilk cagri: %v", err)
	}
	ikinci, err := s.KategoriGecersizleriTemizle()
	if err != nil {
		t.Fatalf("ikinci cagri: %v", err)
	}
	if ikinci != 0 {
		t.Errorf("ikinci cagri %d sildi, 0 olmaliydi", ikinci)
	}

	kalan, _ := s.KategoriGirdileri()
	if len(kalan) != 1 || kalan[0].Domain != "gecerli.com" {
		t.Errorf("gecerli veri bozuldu: %+v", kalan)
	}
}

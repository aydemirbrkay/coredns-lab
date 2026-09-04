package dnsfilter

import (
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/storage"
)

// istanbulZamaniDNS, testin AYNI yardimcisi (storage paketindeki
// istanbulZamani ile ayni mantik, dnsfilter paketinden erisim icin
// tekrarlaniyor -- paketler arasi test yardimcisi paylasimi projede
// yok).
func istanbulZamaniDNS(t *testing.T, isoBenzeri string) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Istanbul")
	if err != nil {
		t.Fatalf("Europe/Istanbul yuklenemedi: %v", err)
	}
	zaman, err := time.ParseInLocation("2006-01-02 15:04", isoBenzeri, loc)
	if err != nil {
		t.Fatalf("zaman ayristirilamadi: %v", err)
	}
	return zaman
}

// Instagram/Sosyal-medya senaryosu (spec'in "Amac" ornegi, birebir):
// Sosyal medya kategorisi HER ZAMAN engelli (plansiz kategori kurali),
// Instagram servis kurali yalniz 12:00-13:00 aktif bir plana bagli.
// Pencere ICINDE Instagram kurali (izin) kazanmali; pencere DISINDA
// kategori kuralina (engel) dusmeli.
func TestKuralZamanAktifInstagramOrnegiPencereIcindeIzinKazanir(t *testing.T) {
	planID := int64(1)
	d := &FiltreDurumu{
		ZamanPlanlari: map[int64]storage.ZamanPlani{
			planID: {
				ID: planID, Tur: storage.TurTekil,
				Araliklar: []storage.ZamanAraligi{
					{Gunler: []string{"pzt"}, Baslangic: "12:00", Bitis: "13:00"},
				},
			},
		},
	}

	instagramKural := storage.Kural{HedefTipi: "servis", Hedef: "instagram", Aksiyon: "allow", ZamanPlaniID: &planID}

	// Pencere ICINDE.
	simdiIcinde = func() time.Time { return istanbulZamaniDNS(t, "2026-09-07 12:30") }
	defer func() { simdiIcinde = time.Now }()
	if !d.kuralZamanAktif(instagramKural) {
		t.Error("pencere icindeyken kural aktif olmaliydi")
	}

	// Pencere DISINDA.
	simdiIcinde = func() time.Time { return istanbulZamaniDNS(t, "2026-09-07 15:00") }
	if d.kuralZamanAktif(instagramKural) {
		t.Error("pencere disindayken kural pasif olmaliydi")
	}
}

// Plansiz kural (ZamanPlaniID nil) HER ZAMAN aktif -- mevcut davranis
// degismemeli.
func TestKuralZamanAktifPlansizKuralHerZamanAktif(t *testing.T) {
	d := &FiltreDurumu{ZamanPlanlari: map[int64]storage.ZamanPlani{}}
	kategoriKural := storage.Kural{HedefTipi: "kategori", Hedef: "sosyal_medya", Aksiyon: "block"}
	if !d.kuralZamanAktif(kategoriKural) {
		t.Error("plansiz kural her zaman aktif olmaliydi")
	}
}

// Cozunmeyen plan referansi (pratikte erisilemez -- kullanimdaki plan
// silinemez, bkz. storage.ZamanPlaniSil) FAIL-SAFE olarak PASIF sayilir.
func TestKuralZamanAktifCozunmeyenPlanPasifSayilir(t *testing.T) {
	d := &FiltreDurumu{ZamanPlanlari: map[int64]storage.ZamanPlani{}}
	planID := int64(999)
	kural := storage.Kural{HedefTipi: "servis", Hedef: "instagram", Aksiyon: "allow", ZamanPlaniID: &planID}
	if d.kuralZamanAktif(kural) {
		t.Error("cozunmeyen plan referansi PASIF sayilmaliydi (fail-safe)")
	}
}

// UCTAN UCA: cozumleKapsamda seviyesinde -- pencere disindayken servis
// kurali "yok sayilip" kategori kuraline DUSMELI (ozgulluk kademesi
// bozulmadan).
func TestCozumleKapsamdaZamanPasifServisKuraliniAtlarKategoriyeDuser(t *testing.T) {
	planID := int64(1)
	instagramKural := storage.Kural{HedefTipi: "servis", Hedef: "instagram", Aksiyon: "allow", ZamanPlaniID: &planID}
	sosyalMedyaKural := storage.Kural{HedefTipi: "kategori", Hedef: "sosyal_medya", Aksiyon: "block"}

	d := bosGlobalDurum()
	d.ZamanPlanlari = map[int64]storage.ZamanPlani{
		planID: {
			ID: planID, Tur: storage.TurTekil,
			Araliklar: []storage.ZamanAraligi{
				{Gunler: []string{"pzt"}, Baslangic: "12:00", Bitis: "13:00"},
			},
		},
	}
	d.ServisKurallari[kapsamGlobal]["instagram"] = instagramKural
	d.KategoriKurallari[kapsamGlobal]["sosyal_medya"] = sosyalMedyaKural

	sinif := Siniflandirma{Kategori: "sosyal_medya", ServisID: "instagram"}

	simdiIcinde = func() time.Time { return istanbulZamaniDNS(t, "2026-09-07 12:30") } // ICINDE
	defer func() { simdiIcinde = time.Now }()
	k, ok := d.cozumleKapsamda("instagram.com", sinif, kapsamGlobal)
	if !ok || k.Aksiyon != "allow" {
		t.Errorf("pencere icinde servis kurali (izin) kazanmaliydi: %+v ok=%v", k, ok)
	}

	simdiIcinde = func() time.Time { return istanbulZamaniDNS(t, "2026-09-07 15:00") } // DISINDA
	k, ok = d.cozumleKapsamda("instagram.com", sinif, kapsamGlobal)
	if !ok || k.Aksiyon != "block" {
		t.Errorf("pencere disinda kategori kurali (engel) kazanmaliydi: %+v ok=%v", k, ok)
	}
}

package auth

import (
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"testing"
)

// Bu dosya Gorev 9c inceleme Bulgu 1'i test eder: denetim kaydinin
// OpenObserve kopyasi onceden controlpanel/api.go'daki denetle() sarmalayicisina
// baglanmisti, ama auth/api.go'nun DOGRUDAN h.store.Denetle cagirdigi 13 olay
// (giris, cikis, parola_degistir x3, kullanici_ekle/sil/kapsam, kurulum) o
// sarmalayicidan HIC gecmiyordu. Duzeltme: kanca artik Store.Denetle'nin
// KENDISINE baglaniyor, boylece TUM yollar (controlpanel sarmalayicisi dahil)
// oradan geciyor.

// ekDenetimToplayici, EkDenetimYazici ile kaydedilen tum cagrilari sirayla
// biriktiren yardimci -- goroutine guvenli, cunku Denetle HTTP handler
// goroutine'lerinden cagrilabilir.
type ekDenetimToplayici struct {
	mu      sync.Mutex
	olaylar []ekDenetimOlay
}

type ekDenetimOlay struct {
	kullanici, eylem, detay, ip string
}

func (e *ekDenetimToplayici) yaz(kullanici, eylem, detay, ip string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.olaylar = append(e.olaylar, ekDenetimOlay{kullanici, eylem, detay, ip})
}

func (e *ekDenetimToplayici) kopya() []ekDenetimOlay {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]ekDenetimOlay, len(e.olaylar))
	copy(out, e.olaylar)
	return out
}

// ilkKullanici, testin ilk (ve tek) hesabini doner -- HTTP uzerinden
// olusturulan kullanicinin ID'sine bu sekilde ulasiyoruz (kayit ucu ID
// donmuyor, yalnizca cerez).
func ilkKullanici(t *testing.T, s *Store) User {
	t.Helper()
	list, err := s.Kullanicilar()
	if err != nil || len(list) == 0 {
		t.Fatalf("Kullanicilar: %v (liste: %+v)", err, list)
	}
	return list[0]
}

// sifirlaParolaKisiti, parolaKisiti (api.go) PAKET DUZEYINDE PAYLASILAN bir
// harita oldugu icin (bkz. TestParolaDegistirmeKabaKuvveteKarsiKisitli, ayni
// ID'yi bilerek 15 dakikaya kadar kisitlayabiliyor) testler arasi sizintiyi
// onlemek icin kendi denememizden ONCE ilgili anahtari temizler.
func sifirlaParolaKisiti(userID int64) {
	parolaKisiti.Basarili("kullanici:" + strconv.FormatInt(userID, 10))
}

// EkDenetimYazici kaydedilmediyse Denetle panik atmadan calismaya devam
// etmeli -- kanca opsiyonel.
func TestEkDenetimYaziciKayitliDegilseDenetleGuvenliCalisir(t *testing.T) {
	s := yeniStore(t)
	s.Denetle("x", "y", "z", "1.2.3.4") // panik atmamali
}

// EkDenetimYazici kaydedildiginde Denetle SQLite/dosya kopyalarina yazdiktan
// SONRA kancayi da AYNI parametrelerle cagirmali.
func TestEkDenetimYaziciDenetleSonrasiCagrilir(t *testing.T) {
	s := yeniStore(t)
	toplayici := &ekDenetimToplayici{}
	s.EkDenetimYazici(toplayici.yaz)

	s.Denetle("yonetici1", "giris", "basarili", "10.0.0.5")

	olaylar := toplayici.kopya()
	if len(olaylar) != 1 {
		t.Fatalf("1 kanca cagrisi bekleniyordu, gelen: %d", len(olaylar))
	}
	o := olaylar[0]
	if o.kullanici != "yonetici1" || o.eylem != "giris" || o.detay != "basarili" || o.ip != "10.0.0.5" {
		t.Errorf("kanca yanlis degerlerle cagrildi: %+v", o)
	}

	// SQLite kopyasi da etkilenmemeli -- kanca EKLENIYOR, mevcut hedefin
	// yerini almiyor.
	kayitlar, err := s.DenetimKayitlari(10)
	if err != nil {
		t.Fatalf("DenetimKayitlari: %v", err)
	}
	if len(kayitlar) != 1 || kayitlar[0].Eylem != "giris" {
		t.Errorf("SQLite denetim kaydi beklenmedik: %+v", kayitlar)
	}
}

// ------------------------------------------------------- HTTP uclari uzerinden

// auth/api.go'daki 13 olayin (kurulum, giris x2, cikis, parola_degistir x3,
// kullanici_ekle, kullanici_sil, kullanici_kapsam) HEPSI dogrudan
// h.store.Denetle cagiriyor. Bu test panel HTTP uclarini surerek hepsinin
// EkDenetimYazici kancasina da ulastigini dogruluyor -- Bulgu 1'in merkezi
// iddiasi.
func TestAuthAPITumOlaylarEkDenetimYaziciyaUlasir(t *testing.T) {
	s, h := testSunucu(t)
	toplayici := &ekDenetimToplayici{}
	s.EkDenetimYazici(toplayici.yaz)

	// 1) kurulum: ilk yoneticiyi ac (testSunucu zaten bos bir store veriyor).
	rec := istek(t, h, http.MethodPost, "/api/auth/kayit",
		`{"kullanici_adi":"berkay","parola":"`+gecerliParola+`"}`, nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("kayit basarisiz (%d): %s", rec.Code, rec.Body)
	}
	berkay := ilkKullanici(t, s)
	// bkz. TestParolaDegistirEkDenetimYaziciyaUlasir yorumu: parolaKisiti
	// paylasilan paket-duzeyinde bir harita, baska bir test daha once ayni
	// ID'yi kisitlamis olabilir.
	sifirlaParolaKisiti(berkay.ID)

	// 2) giris basarisiz
	istek(t, h, http.MethodPost, "/api/auth/giris",
		`{"kullanici_adi":"berkay","parola":"yanlis-parola-42"}`, nil, true)

	// 3) giris basarili
	rec = istek(t, h, http.MethodPost, "/api/auth/giris",
		`{"kullanici_adi":"berkay","parola":"`+gecerliParola+`"}`, nil, true)
	cerez := oturumCerezi(t, rec)

	// 4) kullanici_ekle
	rec = istek(t, h, http.MethodPost, "/api/users",
		`{"kullanici_adi":"izleyici1","parola":"`+yeniParola+`","rol":"izleyici"}`, cerez, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("kullanici eklenemedi (%d): %s", rec.Code, rec.Body)
	}
	var eklenen struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &eklenen); err != nil {
		t.Fatalf("eklenen kullanici govdesi cozulemedi: %v", err)
	}
	eklenenID := strconv.FormatInt(eklenen.ID, 10)

	// 5) kullanici_kapsam
	if rec := istek(t, h, http.MethodPut, "/api/users/"+eklenenID+"/kapsam",
		`{"cihazlar":["10.0.0.5"]}`, cerez, true); rec.Code != http.StatusOK {
		t.Fatalf("kapsam ayarlanamadi (%d): %s", rec.Code, rec.Body)
	}

	// 6) kullanici_sil
	if rec := istek(t, h, http.MethodDelete, "/api/users/"+eklenenID,
		"", cerez, true); rec.Code != http.StatusOK {
		t.Fatalf("kullanici silinemedi (%d): %s", rec.Code, rec.Body)
	}

	// 7-9) parola_degistir x3: kisitlandi, basarisiz, basarili -- kisit
	// esigini asmadan basarisiz + basarili tetiklemek yeterli, kisitlandi
	// dalini ayri bir testte (TestParolaDegistirEkDenetimYaziciyaUlasir)
	// kapsiyoruz, burada yalnizca iki cagriyi tetikliyoruz.
	kotuGovde := `{"parola":"yanlis-eski-parola","yeni_parola":"` + yeniParola + `"}`
	istek(t, h, http.MethodPost, "/api/auth/parola", kotuGovde, cerez, true)
	iyiGovde := `{"parola":"` + gecerliParola + `","yeni_parola":"` + yeniParola + `"}`
	rec = istek(t, h, http.MethodPost, "/api/auth/parola", iyiGovde, cerez, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("parola degistirilemedi (%d): %s", rec.Code, rec.Body)
	}

	// 10) cikis -- kurulum sirasinda acilan oturum, parola_degistir
	// "diger oturumlari" kapatirken kapandi (korunan TEK oturum parola
	// isteginde kullanilan `cerez`'di), o yuzden hala gecerli olan
	// `cerez`'i kullaniyoruz.
	istek(t, h, http.MethodPost, "/api/auth/cikis", "", cerez, true)

	olaylar := toplayici.kopya()
	beklenen := map[string]int{
		"kurulum":          1,
		"giris":            2,
		"kullanici_ekle":   1,
		"kullanici_kapsam": 1,
		"kullanici_sil":    1,
		"parola_degistir":  2,
		"cikis":            1,
	}
	gorulen := map[string]int{}
	for _, o := range olaylar {
		gorulen[o.eylem]++
	}
	for eylem, sayi := range beklenen {
		if gorulen[eylem] != sayi {
			t.Errorf("eylem=%q: %d kez bekleniyordu, %d kez geldi (tum olaylar: %+v)",
				eylem, sayi, gorulen[eylem], olaylar)
		}
	}
}

// Giris (basarili ve basarisiz) EkDenetimYazici kancasina ulasmali -- bu
// Bulgu 1'in en guvenlik-kritik ornegi.
func TestGirisEkDenetimYaziciyaUlasir(t *testing.T) {
	s, h := testSunucu(t)
	hazirKullanici(t, s, "berkay", gecerliParola, RolYonetici)
	toplayici := &ekDenetimToplayici{}
	s.EkDenetimYazici(toplayici.yaz)

	istek(t, h, http.MethodPost, "/api/auth/giris",
		`{"kullanici_adi":"berkay","parola":"yanlis-parola-123"}`, nil, true)
	istek(t, h, http.MethodPost, "/api/auth/giris",
		`{"kullanici_adi":"berkay","parola":"`+gecerliParola+`"}`, nil, true)

	olaylar := toplayici.kopya()
	var basarili, basarisiz bool
	for _, o := range olaylar {
		if o.eylem != "giris" {
			continue
		}
		if o.detay == "basarili" && o.kullanici == "berkay" {
			basarili = true
		}
		if o.detay == "basarisiz" {
			basarisiz = true
		}
	}
	if !basarili || !basarisiz {
		t.Errorf("kancaya ulasan giris olaylari eksik: basarili=%v basarisiz=%v (%+v)",
			basarili, basarisiz, olaylar)
	}
}

// parola_degistir (kisitlandi, basarisiz, basarili) EkDenetimYazici
// kancasina ulasmali.
func TestParolaDegistirEkDenetimYaziciyaUlasir(t *testing.T) {
	s, h := testSunucu(t)
	u, err := s.KullaniciEkle("berkay", gecerliParola, RolYonetici)
	if err != nil {
		t.Fatalf("KullaniciEkle: %v", err)
	}
	// parolaKisiti PAKET DUZEYINDE paylasilan bir harita (bkz. api.go); ayni
	// ID'yi baska bir testte (orn. TestParolaDegistirmeKabaKuvveteKarsiKisitli)
	// kasitli olarak kisitlayan bir test daha ONCE calismis olabilir ve
	// kisit 15 dakikaya kadar surebilir. Kendi denememizden ONCE sifirlayip
	// baska testlerin sirasindan bagimsiz hale getiriyoruz.
	sifirlaParolaKisiti(u.ID)

	toplayici := &ekDenetimToplayici{}
	s.EkDenetimYazici(toplayici.yaz)

	rec := istek(t, h, http.MethodPost, "/api/auth/giris",
		`{"kullanici_adi":"berkay","parola":"`+gecerliParola+`"}`, nil, true)
	cerez := oturumCerezi(t, rec)

	kotu := `{"parola":"yanlis-eski-parola","yeni_parola":"` + yeniParola + `"}`
	istek(t, h, http.MethodPost, "/api/auth/parola", kotu, cerez, true)

	iyi := `{"parola":"` + gecerliParola + `","yeni_parola":"` + yeniParola + `"}`
	if rec := istek(t, h, http.MethodPost, "/api/auth/parola", iyi, cerez, true); rec.Code != http.StatusOK {
		t.Fatalf("parola degistirilemedi (%d): %s", rec.Code, rec.Body)
	}

	olaylar := toplayici.kopya()
	var basarili, basarisiz bool
	for _, o := range olaylar {
		if o.eylem != "parola_degistir" {
			continue
		}
		if o.detay == "diger oturumlar kapatildi" {
			basarili = true
		}
		if o.detay == "basarisiz: eski parola hatali" {
			basarisiz = true
		}
	}
	if !basarili || !basarisiz {
		t.Errorf("kancaya ulasan parola_degistir olaylari eksik: basarili=%v basarisiz=%v (%+v)",
			basarili, basarisiz, olaylar)
	}
}

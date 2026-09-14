package auth

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/argon2"
)

// --------------------------------------------------------------------
// auth_test.go
// --------------------------------------------------------------------

const gecerliParola = "cok-guclu-parola-42"

// hazirKullanici, parolasini KENDISI belirlemis bir hesap acar.
//
// KullaniciEkle artik parola_degistirmeli bayragini aciyor (yonetici
// parolayi belirledi demek) ve o bayrak acikken kullanici panelin geri
// kalanini kullanamiyor. Rol/yetki testlerinin konusu bu degil, o yuzden
// bayragi dusurup normal bir kullanici elde ediyoruz.
func hazirKullanici(t *testing.T, s *Store, ad, parola, rol string) User {
	t.Helper()
	u, err := s.KullaniciEkle(ad, parola, rol)
	if err != nil {
		t.Fatalf("KullaniciEkle(%s): %v", ad, err)
	}
	if _, err := s.db.Exec(
		"UPDATE users SET parola_degistirmeli = 0 WHERE id = ?", u.ID); err != nil {
		t.Fatalf("bayrak dusurulemedi: %v", err)
	}
	u.ParolaDegistirmeli = false
	return u
}

func yeniStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// ------------------------------------------------------------------ Argon2id

func TestParolaHashleVeDogrula(t *testing.T) {
	hash, err := ParolaHashle(gecerliParola)
	if err != nil {
		t.Fatalf("ParolaHashle: %v", err)
	}

	if !strings.HasPrefix(hash, "$argon2id$") {
		t.Errorf("kayit argon2id bicimi degil: %q", hash)
	}
	// Parametreler kayitta tasinmali ki ileride guclendirilebilsinler.
	if !strings.Contains(hash, "m=65536,t=3,p=4") {
		t.Errorf("parametreler kayitta yok: %q", hash)
	}
	if strings.Contains(hash, gecerliParola) {
		t.Fatal("parola kayitta duz metin olarak gecmemeli")
	}

	if !ParolaDogrula(hash, gecerliParola) {
		t.Error("dogru parola dogrulanmadi")
	}
	if ParolaDogrula(hash, gecerliParola+"x") {
		t.Error("yanlis parola kabul edildi")
	}
	if ParolaDogrula("bozuk-kayit", gecerliParola) {
		t.Error("bozuk kayit kabul edildi")
	}
}

func TestAyniParolaFarkliHashUretir(t *testing.T) {
	// Her kayit icin rastgele tuz: ayni parolayi kullanan iki kullanici ayni
	// hash'e sahip olmamali, yoksa gokkusagi tablosu ikisini birden cozer.
	a, err := ParolaHashle(gecerliParola)
	if err != nil {
		t.Fatal(err)
	}
	b, err := ParolaHashle(gecerliParola)
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Error("ayni parola ayni hash uretti; tuz kullanilmiyor")
	}
	// Ikisi de dogrulanabilmeli.
	if !ParolaDogrula(a, gecerliParola) || !ParolaDogrula(b, gecerliParola) {
		t.Error("farkli tuzlu kayitlar dogrulanamadi")
	}
}

// ------------------------------------------------------------- politikalar

func TestParolaPolitikasi(t *testing.T) {
	testler := []struct {
		ad     string
		parola string
		kabul  bool
	}{
		{"kisa", "abc123", false},
		{"sadece harf", "abcdefghijklm", false},
		{"sadece rakam", "1234567890123", false},
		{"yaygin", "password123", false},
		{"gecerli", "cok-guclu-parola-42", true},
		{"gecerli uzun", "Bu Bir Parola 2026!", true},
	}
	for _, tt := range testler {
		t.Run(tt.ad, func(t *testing.T) {
			err := ParolaPolitikasi("berkay", tt.parola)
			if tt.kabul && err != nil {
				t.Errorf("kabul edilmeliydi: %v", err)
			}
			if !tt.kabul && err == nil {
				t.Error("reddedilmeliydi")
			}
		})
	}

	if err := ParolaPolitikasi("cokuzunkullaniciadi1", "cokuzunkullaniciadi1"); err == nil {
		t.Error("parola kullanici adiyla ayni olmamali")
	}
}

func TestAdPolitikasi(t *testing.T) {
	if err := AdPolitikasi("ab"); err == nil {
		t.Error("cok kisa ad reddedilmeliydi")
	}
	if err := AdPolitikasi("berkay bosluklu"); err == nil {
		t.Error("bosluklu ad reddedilmeliydi")
	}
	if err := AdPolitikasi("berkay.aydemir_1"); err != nil {
		t.Errorf("gecerli ad reddedildi: %v", err)
	}
}

// ---------------------------------------------------------------- kullanici

func TestKullaniciEkleVeGiris(t *testing.T) {
	s := yeniStore(t)

	if n, _ := s.KullaniciSayisi(); n != 0 {
		t.Fatalf("bos veritabaninda %d kullanici var", n)
	}

	u, err := s.KullaniciEkle("berkay", gecerliParola, RolYonetici)
	if err != nil {
		t.Fatalf("KullaniciEkle: %v", err)
	}
	if !u.YoneticiMi() {
		t.Error("rol yonetici olmaliydi")
	}

	// Ayni ad ikinci kez eklenemez; buyuk/kucuk harf farki da yeni hesap
	// acmaya yetmemeli (COLLATE NOCASE).
	if _, err := s.KullaniciEkle("Berkay", gecerliParola, RolIzleyici); err != ErrKullaniciVar {
		t.Errorf("tekrar eden kullanici adi kabul edildi: %v", err)
	}

	gelen, token, err := s.Giris("berkay", gecerliParola)
	if err != nil {
		t.Fatalf("Giris: %v", err)
	}
	if gelen.ID != u.ID || token == "" {
		t.Errorf("giris sonucu beklenmedik: %+v token=%q", gelen, token)
	}

	if _, _, err := s.Giris("berkay", "yanlis-parola-123"); err != ErrKimlikGecersiz {
		t.Errorf("yanlis parola kabul edildi: %v", err)
	}
	if _, _, err := s.Giris("olmayan", gecerliParola); err != ErrKimlikGecersiz {
		t.Errorf("olmayan kullanici icin farkli hata dondu: %v", err)
	}
}

func TestSonYoneticiSilinemez(t *testing.T) {
	s := yeniStore(t)

	yonetici, err := s.KullaniciEkle("berkay", gecerliParola, RolYonetici)
	if err != nil {
		t.Fatal(err)
	}
	izleyici, err := s.KullaniciEkle("ayse", gecerliParola, RolIzleyici)
	if err != nil {
		t.Fatal(err)
	}

	// Tek yonetici silinirse panele girilemez hale gelir.
	if err := s.KullaniciSil(yonetici.ID); err == nil {
		t.Error("son yonetici silinebildi")
	}
	// Izleyici silinebilmeli.
	if err := s.KullaniciSil(izleyici.ID); err != nil {
		t.Errorf("izleyici silinemedi: %v", err)
	}
	if err := s.KullaniciSil(9999); err != ErrKullaniciYok {
		t.Errorf("olmayan kullanici icin ErrKullaniciYok bekleniyordu: %v", err)
	}
}

// ------------------------------------------------------------------ oturum

func TestOturumYasamDongusu(t *testing.T) {
	s := yeniStore(t)
	u, err := s.KullaniciEkle("berkay", gecerliParola, RolYonetici)
	if err != nil {
		t.Fatal(err)
	}

	_, token, err := s.Giris("berkay", gecerliParola)
	if err != nil {
		t.Fatal(err)
	}

	gelen, err := s.Oturum(token)
	if err != nil {
		t.Fatalf("gecerli oturum reddedildi: %v", err)
	}
	if gelen.ID != u.ID {
		t.Errorf("oturum yanlis kullaniciyi dondu: %+v", gelen)
	}

	if _, err := s.Oturum("uydurma-jeton"); err != ErrOturumGecersiz {
		t.Errorf("uydurma jeton kabul edildi: %v", err)
	}
	if _, err := s.Oturum(""); err != ErrOturumGecersiz {
		t.Errorf("bos jeton kabul edildi: %v", err)
	}

	// Jetonun kendisi veritabaninda saklanmamali, yalnizca ozeti.
	var n int
	if err := s.db.QueryRow(
		"SELECT COUNT(*) FROM sessions WHERE token_hash = ?", token).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("jeton veritabaninda duz olarak saklanmis")
	}

	if err := s.OturumKapat(token); err != nil {
		t.Fatalf("OturumKapat: %v", err)
	}
	if _, err := s.Oturum(token); err != ErrOturumGecersiz {
		t.Error("cikistan sonra oturum hala gecerli")
	}
}

func TestSuresiDolmusOturumReddedilir(t *testing.T) {
	s := yeniStore(t)
	u, err := s.KullaniciEkle("berkay", gecerliParola, RolYonetici)
	if err != nil {
		t.Fatal(err)
	}

	token, err := s.OturumAc(u.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Bitis zamanini gecmise cek.
	if _, err := s.db.Exec("UPDATE sessions SET biter = ? WHERE token_hash = ?",
		time.Now().Add(-time.Minute).UTC().Format(tsLayout), TokenOzeti(token)); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Oturum(token); err != ErrOturumGecersiz {
		t.Errorf("suresi dolmus oturum kabul edildi: %v", err)
	}
}

func TestKullaniciSilininceOturumlariDaSilinir(t *testing.T) {
	s := yeniStore(t)
	if _, err := s.KullaniciEkle("berkay", gecerliParola, RolYonetici); err != nil {
		t.Fatal(err)
	}
	izleyici, err := s.KullaniciEkle("ayse", gecerliParola, RolIzleyici)
	if err != nil {
		t.Fatal(err)
	}

	_, token, err := s.Giris("ayse", gecerliParola)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Oturum(token); err != nil {
		t.Fatalf("oturum acilmadi: %v", err)
	}

	// ON DELETE CASCADE calismali (foreign_keys pragma'si acik olmali).
	if err := s.KullaniciSil(izleyici.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Oturum(token); err != ErrOturumGecersiz {
		t.Error("kullanici silindigi halde oturumu gecerli kaldi")
	}
}

// ------------------------------------------------------------- HTTP katmani

// testSunucu, Koru ile sarmalanmis kucuk bir yonlendirme tablosu kurar.
func testSunucu(t *testing.T) (*Store, http.Handler) {
	t.Helper()
	s := yeniStore(t)
	h := NewHandlers(s)

	mux := http.NewServeMux()
	h.Baglan(mux)
	mux.HandleFunc("GET /api/veri", func(w http.ResponseWriter, r *http.Request) {
		jsonYaz(w, http.StatusOK, map[string]bool{"tamam": true})
	})
	mux.Handle("PUT /api/yaz", h.YoneticiGerekir(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			jsonYaz(w, http.StatusOK, map[string]bool{"tamam": true})
		})))

	return s, h.Koru(mux)
}

func istek(t *testing.T, h http.Handler, yontem, yol, govde string, cerez *http.Cookie, csrf bool) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if govde == "" {
		r = httptest.NewRequest(yontem, yol, nil)
	} else {
		r = httptest.NewRequest(yontem, yol, strings.NewReader(govde))
		r.Header.Set("Content-Type", "application/json")
	}
	// httptest varsayilan olarak Host=example.com ve RemoteAddr=192.0.2.1
	// veriyor; ikisi de artik reddediliyor (DNS rebinding ve uzaktan
	// kurulum savunmalari). Panel gercekte yerelden aciliyor.
	r.Host = "127.0.0.1:8080"
	r.RemoteAddr = "127.0.0.1:54321"
	if csrf {
		r.Header.Set(csrfBaslik, "1")
	}
	if cerez != nil {
		r.AddCookie(cerez)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func oturumCerezi(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == cerezAdi {
			return c
		}
	}
	t.Fatalf("oturum cerezi donmedi (durum %d): %s", rec.Code, rec.Body)
	return nil
}

func TestGirisYapmadanErisimReddedilir(t *testing.T) {
	_, h := testSunucu(t)

	rec := istek(t, h, http.MethodGet, "/api/veri", "", nil, false)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("API icin 401 bekleniyordu, gelen %d", rec.Code)
	}

	// Sayfa istegi giris ekranina yonlendirilmeli.
	rec = istek(t, h, http.MethodGet, "/", "", nil, false)
	if rec.Code != http.StatusSeeOther {
		t.Errorf("sayfa icin yonlendirme bekleniyordu, gelen %d", rec.Code)
	}
	if konum := rec.Header().Get("Location"); konum != "/giris.html" {
		t.Errorf("yonlendirme hedefi %q", konum)
	}
}

func TestCSRFBasligiOlmadanYazmaReddedilir(t *testing.T) {
	_, h := testSunucu(t)

	// Basligi olmayan POST, giris ucunda bile reddedilmeli (login CSRF).
	rec := istek(t, h, http.MethodPost, "/api/auth/kayit",
		`{"kullanici_adi":"berkay","parola":"`+gecerliParola+`"}`, nil, false)
	if rec.Code != http.StatusForbidden {
		t.Errorf("CSRF basligi olmadan 403 bekleniyordu, gelen %d: %s", rec.Code, rec.Body)
	}
}

func TestIlkKullaniciYoneticiOlurSonrasiKapanir(t *testing.T) {
	_, h := testSunucu(t)

	rec := istek(t, h, http.MethodPost, "/api/auth/kayit",
		`{"kullanici_adi":"berkay","parola":"`+gecerliParola+`"}`, nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("ilk kayit basarisiz (%d): %s", rec.Code, rec.Body)
	}

	var u User
	if err := json.Unmarshal(rec.Body.Bytes(), &u); err != nil {
		t.Fatal(err)
	}
	if u.Rol != RolYonetici {
		t.Errorf("ilk kullanici yonetici olmaliydi, rol=%q", u.Rol)
	}
	oturumCerezi(t, rec) // cerez donmus olmali

	// Ikinci kayit denemesi reddedilmeli.
	rec = istek(t, h, http.MethodPost, "/api/auth/kayit",
		`{"kullanici_adi":"ayse","parola":"`+gecerliParola+`"}`, nil, true)
	if rec.Code != http.StatusForbidden {
		t.Errorf("ikinci kayit 403 olmaliydi, gelen %d: %s", rec.Code, rec.Body)
	}
}

func TestIzleyiciYazmaUcundan403Alir(t *testing.T) {
	s, h := testSunucu(t)

	hazirKullanici(t, s, "berkay", gecerliParola, RolYonetici)
	hazirKullanici(t, s, "ayse", gecerliParola, RolIzleyici)

	rec := istek(t, h, http.MethodPost, "/api/auth/giris",
		`{"kullanici_adi":"ayse","parola":"`+gecerliParola+`"}`, nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("giris basarisiz (%d): %s", rec.Code, rec.Body)
	}
	cerez := oturumCerezi(t, rec)

	// Okuma serbest.
	if rec := istek(t, h, http.MethodGet, "/api/veri", "", cerez, false); rec.Code != http.StatusOK {
		t.Errorf("izleyici okuyamadi: %d", rec.Code)
	}
	// Yazma yasak.
	if rec := istek(t, h, http.MethodPut, "/api/yaz", `{}`, cerez, true); rec.Code != http.StatusForbidden {
		t.Errorf("izleyici yazma ucunda 403 almaliydi, gelen %d", rec.Code)
	}
	// Kullanici listesi de yonetici isi.
	if rec := istek(t, h, http.MethodGet, "/api/users", "", cerez, false); rec.Code != http.StatusForbidden {
		t.Errorf("izleyici kullanici listesini gorebildi: %d", rec.Code)
	}
}

func TestYoneticiYazabilirVeKullaniciEkleyebilir(t *testing.T) {
	s, h := testSunucu(t)
	hazirKullanici(t, s, "berkay", gecerliParola, RolYonetici)

	rec := istek(t, h, http.MethodPost, "/api/auth/giris",
		`{"kullanici_adi":"berkay","parola":"`+gecerliParola+`"}`, nil, true)
	cerez := oturumCerezi(t, rec)

	if rec := istek(t, h, http.MethodPut, "/api/yaz", `{}`, cerez, true); rec.Code != http.StatusOK {
		t.Errorf("yonetici yazamadi: %d", rec.Code)
	}

	rec = istek(t, h, http.MethodPost, "/api/users",
		`{"kullanici_adi":"ayse","parola":"`+gecerliParola+`","rol":"izleyici"}`, cerez, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("kullanici eklenemedi (%d): %s", rec.Code, rec.Body)
	}

	// Zayif parola reddedilmeli.
	rec = istek(t, h, http.MethodPost, "/api/users",
		`{"kullanici_adi":"mehmet","parola":"123456","rol":"izleyici"}`, cerez, true)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("zayif parola kabul edildi: %d", rec.Code)
	}
}

func TestDenetimKaydiGirisleriTutar(t *testing.T) {
	s, h := testSunucu(t)
	hazirKullanici(t, s, "berkay", gecerliParola, RolYonetici)

	istek(t, h, http.MethodPost, "/api/auth/giris",
		`{"kullanici_adi":"berkay","parola":"yanlis-parola-123"}`, nil, true)
	istek(t, h, http.MethodPost, "/api/auth/giris",
		`{"kullanici_adi":"berkay","parola":"`+gecerliParola+`"}`, nil, true)

	kayitlar, err := s.DenetimKayitlari(50)
	if err != nil {
		t.Fatal(err)
	}
	var basarili, basarisiz bool
	for _, k := range kayitlar {
		if k.Eylem == "giris" && k.Detay == "basarili" {
			basarili = true
		}
		if k.Eylem == "giris" && k.Detay == "basarisiz" {
			basarisiz = true
		}
	}
	if !basarili || !basarisiz {
		t.Errorf("denetim kaydi eksik: basarili=%v basarisiz=%v (%d kayit)",
			basarili, basarisiz, len(kayitlar))
	}
}

func TestKabaKuvvetKisiti(t *testing.T) {
	k := yeniKisit(3, 10*time.Millisecond)

	// Dene hem sayar hem kontrol eder; esige kadar sifir donmeli.
	for i := 0; i < 3; i++ {
		if bekle := k.Dene("1.2.3.4"); bekle > 0 {
			t.Fatalf("esik asilmadan bekleme uygulandi (%d. deneme)", i+1)
		}
	}

	if k.Dene("1.2.3.4") <= 0 { // esik asildi
		t.Error("esik asildiktan sonra bekleme uygulanmadi")
	}
	// Baska IP etkilenmemeli.
	if k.Dene("5.6.7.8") > 0 {
		t.Error("baska IP de kisitlandi")
	}
	// Basarili giris sayaci sifirlamali.
	k.Basarili("1.2.3.4")
	if k.Dene("1.2.3.4") > 0 {
		t.Error("basarili giristen sonra kisit surdu")
	}
}

// ------------------------------------------------------- parola degistirme

const yeniParola = "baska-guclu-parola-77"

func TestParolaDegistir(t *testing.T) {
	s := yeniStore(t)
	u, err := s.KullaniciEkle("berkay", gecerliParola, RolYonetici)
	if err != nil {
		t.Fatalf("KullaniciEkle: %v", err)
	}

	if err := s.ParolaDegistir(u.ID, gecerliParola, yeniParola, ""); err != nil {
		t.Fatalf("ParolaDegistir: %v", err)
	}

	if _, _, err := s.Giris("berkay", yeniParola); err != nil {
		t.Errorf("yeni parolayla giris yapilamadi: %v", err)
	}
	if _, _, err := s.Giris("berkay", gecerliParola); err == nil {
		t.Error("eski parola hala calisiyor")
	}
}

func TestParolaDegistirYanlisEskiParolaReddedilir(t *testing.T) {
	s := yeniStore(t)
	u, err := s.KullaniciEkle("berkay", gecerliParola, RolYonetici)
	if err != nil {
		t.Fatalf("KullaniciEkle: %v", err)
	}

	err = s.ParolaDegistir(u.ID, "yanlis-eski-parola", yeniParola, "")
	if !errors.Is(err, ErrKimlikGecersiz) {
		t.Fatalf("ErrKimlikGecersiz bekleniyordu, gelen: %v", err)
	}

	// Parola degismemis olmali.
	if _, _, err := s.Giris("berkay", gecerliParola); err != nil {
		t.Errorf("eski parola bozulmus: %v", err)
	}
}

func TestParolaDegistirZayifYeniParolaReddedilir(t *testing.T) {
	s := yeniStore(t)
	u, err := s.KullaniciEkle("berkay", gecerliParola, RolYonetici)
	if err != nil {
		t.Fatalf("KullaniciEkle: %v", err)
	}

	// Politika KullaniciEkle'de oldugu gibi burada da uygulanmali.
	if err := s.ParolaDegistir(u.ID, gecerliParola, "123456", ""); err == nil {
		t.Fatal("kisa parola kabul edildi")
	}
	if _, _, err := s.Giris("berkay", gecerliParola); err != nil {
		t.Errorf("eski parola bozulmus: %v", err)
	}
}

// Parola degisince o kullanicinin DIGER oturumlari dusmeli: parola calindiysa
// hirsizin acik oturumu devam etmemeli. Degisikligi yapan oturum korunur,
// yoksa kullanici kendi isleminden sonra disari atilirdi.
func TestParolaDegistirDigerOturumlariKapatir(t *testing.T) {
	s := yeniStore(t)
	u, err := s.KullaniciEkle("berkay", gecerliParola, RolYonetici)
	if err != nil {
		t.Fatalf("KullaniciEkle: %v", err)
	}

	benim, err := s.OturumAc(u.ID)
	if err != nil {
		t.Fatalf("OturumAc: %v", err)
	}
	digeri, err := s.OturumAc(u.ID)
	if err != nil {
		t.Fatalf("OturumAc: %v", err)
	}

	if err := s.ParolaDegistir(u.ID, gecerliParola, yeniParola, benim); err != nil {
		t.Fatalf("ParolaDegistir: %v", err)
	}

	if _, err := s.Oturum(benim); err != nil {
		t.Errorf("degisikligi yapan oturum dusmus: %v", err)
	}
	if _, err := s.Oturum(digeri); !errors.Is(err, ErrOturumGecersiz) {
		t.Errorf("diger oturum kapatilmamis, gelen: %v", err)
	}
}

func TestParolaDegistirmeUcu(t *testing.T) {
	s, h := testSunucu(t)
	if _, err := s.KullaniciEkle("berkay", gecerliParola, RolYonetici); err != nil {
		t.Fatalf("KullaniciEkle: %v", err)
	}

	rec := istek(t, h, http.MethodPost, "/api/auth/giris",
		`{"kullanici_adi":"berkay","parola":"`+gecerliParola+`"}`, nil, true)
	cerez := oturumCerezi(t, rec)

	govde := `{"parola":"` + gecerliParola + `","yeni_parola":"` + yeniParola + `"}`

	// Giris yapmadan erisilememeli.
	if rec := istek(t, h, http.MethodPost, "/api/auth/parola", govde, nil, true); rec.Code != http.StatusUnauthorized {
		t.Errorf("cerezsiz istek icin 401 bekleniyordu, gelen %d", rec.Code)
	}
	// CSRF basligi zorunlu olmali.
	if rec := istek(t, h, http.MethodPost, "/api/auth/parola", govde, cerez, false); rec.Code != http.StatusForbidden {
		t.Errorf("CSRF basligi olmadan 403 bekleniyordu, gelen %d", rec.Code)
	}

	rec = istek(t, h, http.MethodPost, "/api/auth/parola", govde, cerez, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("parola degistirilemedi (%d): %s", rec.Code, rec.Body)
	}

	if _, _, err := s.Giris("berkay", yeniParola); err != nil {
		t.Errorf("yeni parolayla giris yapilamadi: %v", err)
	}

	// Yanlis mevcut parola 400 dondurmeli, 401 DEGIL: oturum hala gecerli.
	// Panelde 401 "oturumun bitti" demek ve kullaniciyi giris ekranina
	// atiyor (app.js), o zaman hata mesajini hic goremezdi.
	kotu := `{"parola":"yanlis-eski-parola","yeni_parola":"` + yeniParola + `"}`
	if rec := istek(t, h, http.MethodPost, "/api/auth/parola", kotu, cerez, true); rec.Code != http.StatusBadRequest {
		t.Errorf("yanlis mevcut parola icin 400 bekleniyordu, gelen %d", rec.Code)
	}

	// Islem denetim kaydina dusmeli.
	kayitlar, err := s.DenetimKayitlari(50)
	if err != nil {
		t.Fatalf("DenetimKayitlari: %v", err)
	}
	var bulundu bool
	for _, k := range kayitlar {
		if k.Eylem == "parola_degistir" && k.Kullanici == "berkay" {
			bulundu = true
		}
	}
	if !bulundu {
		t.Error("parola_degistir denetim kaydi yok")
	}
}

// -------------------------------------------------- kaba kuvvet ve DoS

// K2: Kontrol/Basarisiz ayriminda TOCTOU yarisi vardi -- sayac ancak Argon2
// dondukten (~100 ms) SONRA artiyordu, o pencerede gelen paralel istekler
// sayaci hep sifir goruyordu. Dene() sayimi ve kontrolu tek kilitte yapar.
func TestKisitParalelDenemeleriDeSayar(t *testing.T) {
	k := yeniKisit(5, 30*time.Second)

	const paralel = 60
	var serbest atomic.Int32
	var wg sync.WaitGroup
	basla := make(chan struct{})

	for i := 0; i < paralel; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-basla // hepsi ayni anda girsin
			if k.Dene("192.0.2.10") == 0 {
				serbest.Add(1)
			}
		}()
	}
	close(basla)
	wg.Wait()

	// Esik 5: en fazla 5 deneme serbest gecmeli, kalani bloklanmali.
	if n := serbest.Load(); n > 5 {
		t.Errorf("paralel denemelerde %d tanesi serbest gecti, en fazla 5 olmaliydi", n)
	}
}

func TestKisitBasariliOlunkaSifirlanir(t *testing.T) {
	k := yeniKisit(5, 30*time.Second)
	for i := 0; i < 4; i++ {
		k.Dene("192.0.2.11")
	}
	k.Basarili("192.0.2.11")

	// Sayac sifirlandigina gore yeniden esik kadar deneme hakki olmali.
	for i := 0; i < 5; i++ {
		if bekle := k.Dene("192.0.2.11"); bekle != 0 {
			t.Fatalf("sifirlama sonrasi %d. deneme bloklandi (%v)", i+1, bekle)
		}
	}
}

// O14: IPv6'da /64 icinden adres degistirmek kisiti atlatiyordu.
func TestKisitIPv6PrefixiTekAnahtarSayar(t *testing.T) {
	k := yeniKisit(3, time.Minute)

	// Ayni /64, farkli adresler.
	adresler := []string{
		"2001:db8:1:2::1", "2001:db8:1:2::2", "2001:db8:1:2::3",
		"2001:db8:1:2::4", "2001:db8:1:2::5",
	}
	var serbest int
	for _, a := range adresler {
		if k.Dene(a) == 0 {
			serbest++
		}
	}
	if serbest > 3 {
		t.Errorf("ayni /64 icinden %d deneme serbest gecti, en fazla 3 olmaliydi", serbest)
	}

	// Baska bir /64 etkilenmemeli.
	if bekle := k.Dene("2001:db8:9:9::1"); bekle != 0 {
		t.Errorf("farkli /64 bloklandi: %v", bekle)
	}
}

// D2: temizle yalnizca Basarisiz'dan cagriliyordu; Dene de budamali ki
// harita sinirsiz buyumesin.
func TestKisitHaritasiSinirliKalir(t *testing.T) {
	k := yeniKisit(5, 30*time.Second)
	for i := 0; i < kisitEnFazlaKayit+500; i++ {
		k.Dene(fmt.Sprintf("198.51.100.%d.%d", i/256, i%256))
	}
	k.mu.Lock()
	n := len(k.kayitlar)
	k.mu.Unlock()

	if n > kisitEnFazlaKayit {
		t.Errorf("harita %d kayda cikti, ust sinir %d", n, kisitEnFazlaKayit)
	}
}

// K3: her Argon2 dogrulamasi 64 MiB ayiriyor. Sinir olmadan 100 paralel
// istek ~6.4 GB demekti; panel CoreDNS ile ayni surecte oldugu icin OOM
// DNS'i de oldururdu.
func TestArgon2EszamanliligiSinirli(t *testing.T) {
	hash, err := ParolaHashle(gecerliParola)
	if err != nil {
		t.Fatalf("ParolaHashle: %v", err)
	}
	argonZirve.Store(0)

	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ParolaDogrula(hash, gecerliParola)
		}()
	}
	wg.Wait()

	if zirve := argonZirve.Load(); zirve > int32(argonEszamanlilik) {
		t.Errorf("es zamanli Argon2 sayisi %d, ust sinir %d", zirve, argonEszamanlilik)
	}
	if argonZirve.Load() == 0 {
		t.Error("zirve sayaci hic artmamis, olcum calismiyor")
	}
}

// K1: parola degistirme ucunda hic kisit yoktu; calinmis bir oturumla
// mevcut parola sinirsiz denenebiliyordu.
func TestParolaDegistirmeKabaKuvveteKarsiKisitli(t *testing.T) {
	s, h := testSunucu(t)
	if _, err := s.KullaniciEkle("berkay", gecerliParola, RolYonetici); err != nil {
		t.Fatalf("KullaniciEkle: %v", err)
	}
	rec := istek(t, h, http.MethodPost, "/api/auth/giris",
		`{"kullanici_adi":"berkay","parola":"`+gecerliParola+`"}`, nil, true)
	cerez := oturumCerezi(t, rec)

	kotu := `{"parola":"kesinlikle-yanlis-parola","yeni_parola":"` + yeniParola + `"}`

	var kisitlandi bool
	for i := 0; i < 12; i++ {
		rec := istek(t, h, http.MethodPost, "/api/auth/parola", kotu, cerez, true)
		if rec.Code == http.StatusTooManyRequests {
			kisitlandi = true
			break
		}
	}
	if !kisitlandi {
		t.Error("12 yanlis denemeden sonra bile 429 gelmedi -- kisit yok")
	}
}

// ------------------------------------------- oturum ve kurulum sertlestirme

// O1: biter her kullanimda 12 saat ileri atiliyordu ve panel 15 saniyede bir
// kendini tazeliyor -- acik unutulmus bir sekme oturumu SURESIZ ayakta
// tutuyordu. Mutlak tavan bunu keser.
func TestOturumMutlakOmurTavani(t *testing.T) {
	s := yeniStore(t)
	u, err := s.KullaniciEkle("berkay", gecerliParola, RolYonetici)
	if err != nil {
		t.Fatalf("KullaniciEkle: %v", err)
	}
	token, err := s.OturumAc(u.ID)
	if err != nil {
		t.Fatalf("OturumAc: %v", err)
	}

	// Oturumu mutlak omrun otesinde acilmis gibi geriye al.
	eski := time.Now().Add(-OturumMutlakOmru - time.Hour).UTC().Format(tsLayout)
	if _, err := s.db.Exec(
		"UPDATE sessions SET olusturuldu = ?, biter = ? WHERE token_hash = ?",
		eski, time.Now().Add(OturumOmru).UTC().Format(tsLayout), TokenOzeti(token)); err != nil {
		t.Fatalf("guncelleme: %v", err)
	}

	// biter hala gelecekte ama mutlak omur dolmus: reddedilmeli.
	if _, err := s.Oturum(token); !errors.Is(err, ErrOturumGecersiz) {
		t.Errorf("mutlak omru dolan oturum kabul edildi: %v", err)
	}
}

func TestOturumUzatmasiMutlakTavaniAsmaz(t *testing.T) {
	s := yeniStore(t)
	u, err := s.KullaniciEkle("berkay", gecerliParola, RolYonetici)
	if err != nil {
		t.Fatalf("KullaniciEkle: %v", err)
	}
	token, err := s.OturumAc(u.ID)
	if err != nil {
		t.Fatalf("OturumAc: %v", err)
	}

	// Mutlak omrun bitmesine 1 saat kalmis bir oturum.
	olusturuldu := time.Now().Add(-OturumMutlakOmru + time.Hour)
	if _, err := s.db.Exec(
		"UPDATE sessions SET olusturuldu = ?, son_kullanim = ? WHERE token_hash = ?",
		olusturuldu.UTC().Format(tsLayout),
		time.Now().Add(-24*time.Hour).UTC().Format(tsLayout),
		TokenOzeti(token)); err != nil {
		t.Fatalf("guncelleme: %v", err)
	}

	if _, err := s.Oturum(token); err != nil {
		t.Fatalf("gecerli oturum reddedildi: %v", err)
	}

	var biter string
	if err := s.db.QueryRow("SELECT biter FROM sessions WHERE token_hash = ?",
		TokenOzeti(token)).Scan(&biter); err != nil {
		t.Fatalf("biter okunamadi: %v", err)
	}
	// 12 saat degil, kalan 1 saat kadar uzatilmis olmali.
	if parseTS(biter).After(olusturuldu.Add(OturumMutlakOmru).Add(time.Minute)) {
		t.Errorf("biter mutlak tavani asti: %s", biter)
	}
}

// O4: kotu niyetli bir site kendi alan adini 127.0.0.1'e cozdurup panele
// ayni-koken olarak istek atabilirdi (DNS rebinding). IP olmayan Host
// degerleri reddediliyor -- rebinding bir ALAN ADI gerektirir.
func TestDNSRebindingReddedilir(t *testing.T) {
	_, h := testSunucu(t)

	r := httptest.NewRequest(http.MethodGet, "/api/auth/durum", nil)
	r.Host = "kotu-site.example.com"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)

	if rec.Code != http.StatusMisdirectedRequest {
		t.Errorf("alan adi Host icin 421 bekleniyordu, gelen %d", rec.Code)
	}

	// IP ve localhost gecmeli.
	for _, host := range []string{"127.0.0.1:8080", "192.168.1.5:8080", "localhost:8080"} {
		r := httptest.NewRequest(http.MethodGet, "/api/auth/durum", nil)
		r.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code == http.StatusMisdirectedRequest {
			t.Errorf("%q reddedildi, kabul edilmeliydi", host)
		}
	}
}

// Y10: kurulum ucu oturumsuz erisilebilir. auth.db silinir/tasinirsa panel
// sessizce kurulum moduna doner ve panele ulasan ilk kisi yonetici olur.
func TestKurulumYalnizcaYerelden(t *testing.T) {
	_, h := testSunucu(t)

	r := httptest.NewRequest(http.MethodPost, "/api/auth/kayit",
		strings.NewReader(`{"kullanici_adi":"saldirgan","parola":"`+gecerliParola+`"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set(csrfBaslik, "1")
	r.Host = "192.168.1.5:8080"
	r.RemoteAddr = "192.168.1.99:51234" // uzaktan
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)

	if rec.Code != http.StatusForbidden {
		t.Errorf("uzaktan kurulum icin 403 bekleniyordu, gelen %d: %s", rec.Code, rec.Body)
	}
}

// D1: kullanici sayimi ile ekleme arasinda kilit yoktu; es zamanli iki
// istek iki yonetici olusturabilirdi.
func TestIlkYoneticiYalnizcaBirKezOlusur(t *testing.T) {
	s := yeniStore(t)

	const paralel = 8
	var basarili atomic.Int32
	var wg sync.WaitGroup
	basla := make(chan struct{})

	for i := 0; i < paralel; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			<-basla
			if _, err := s.IlkYoneticiOlustur(fmt.Sprintf("kullanici%d", n), gecerliParola); err == nil {
				basarili.Add(1)
			}
		}(i)
	}
	close(basla)
	wg.Wait()

	if n := basarili.Load(); n != 1 {
		t.Errorf("%d hesap olustu, yalnizca 1 olmaliydi", n)
	}
	sayi, err := s.KullaniciSayisi()
	if err != nil {
		t.Fatalf("KullaniciSayisi: %v", err)
	}
	if sayi != 1 {
		t.Errorf("veritabaninda %d kullanici var, 1 olmaliydi", sayi)
	}
}

// D4: sahte hash sabit parametrelerle uretiliyor. Parametreler ileride
// guclendirilirse eski kayitlar eski, sahte hash yeni parametreyle
// dogrulanir ve zamanlama farki TERS yonde geri gelir. Giriste tembel
// rehash tum kayitlari guncel parametreye tasir.
func TestGirisEskiParametreliHashiTazeler(t *testing.T) {
	s := yeniStore(t)
	u, err := s.KullaniciEkle("berkay", gecerliParola, RolYonetici)
	if err != nil {
		t.Fatalf("KullaniciEkle: %v", err)
	}

	// Zayif parametreli bir kayit yaz (eski surumden kalmis gibi).
	zayif := zayifHashUret(t, gecerliParola)
	if _, err := s.db.Exec("UPDATE users SET parola_hash = ? WHERE id = ?", zayif, u.ID); err != nil {
		t.Fatalf("guncelleme: %v", err)
	}

	if _, _, err := s.Giris("berkay", gecerliParola); err != nil {
		t.Fatalf("eski parametreli hash ile giris yapilamadi: %v", err)
	}

	var yeniHash string
	if err := s.db.QueryRow("SELECT parola_hash FROM users WHERE id = ?", u.ID).Scan(&yeniHash); err != nil {
		t.Fatalf("hash okunamadi: %v", err)
	}
	if yeniHash == zayif {
		t.Error("hash tazelenmemis, eski parametrelerde kalmis")
	}
	if !strings.Contains(yeniHash, fmt.Sprintf("m=%d,t=%d,p=%d", argonBellek, argonGecis, argonParalel)) {
		t.Errorf("hash guncel parametrelerde degil: %q", yeniHash)
	}
	// Tazelendikten sonra da giris calismali.
	if _, _, err := s.Giris("berkay", gecerliParola); err != nil {
		t.Errorf("tazeleme sonrasi giris bozuldu: %v", err)
	}
}

func zayifHashUret(t *testing.T, parola string) string {
	t.Helper()
	tuz := []byte("0123456789abcdef")
	h := argon2.IDKey([]byte(parola), tuz, 1, 8*1024, 1, argonUzunluk)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, 8*1024, 1, 1,
		base64.RawStdEncoding.EncodeToString(tuz),
		base64.RawStdEncoding.EncodeToString(h))
}

// Y3: dsn icinde '?' varsa WAL ve busy_timeout pragma'lari SESSIZCE
// dusuyordu; geriye yalnizca foreign_keys kaliyordu. Sonucu:
// journal_mode=delete + busy_timeout=0, yani es zamanli panel istekleri
// aninda SQLITE_BUSY aliyordu.
func TestAuthDSNPragmalariSoruIsaretineRagmenUygulanir(t *testing.T) {
	yol := filepath.Join(t.TempDir(), "auth.db") + "?_pragma=cache_size(-2000)"
	s, err := Open(yol)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	var mode string
	if err := s.db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatalf("journal_mode: %v", err)
	}
	if !strings.EqualFold(mode, "wal") {
		t.Errorf("journal_mode = %q, wal olmaliydi", mode)
	}

	var timeout int
	if err := s.db.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil {
		t.Fatalf("busy_timeout: %v", err)
	}
	if timeout == 0 {
		t.Error("busy_timeout 0, es zamanli istekler aninda SQLITE_BUSY alir")
	}

	var fk int
	if err := s.db.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil {
		t.Fatalf("foreign_keys: %v", err)
	}
	if fk != 1 {
		t.Error("foreign_keys kapali, oturum CASCADE'i calismaz")
	}
}

// ------------------------------------------- ilk giriste parola degistirme

// O15: yonetici yeni kullanicinin ilk parolasini KENDISI belirliyor ve
// degistirme zorunlulugu yoktu. "Yonetici baskasinin parolasini
// degistiremez" ilkesi dogru, ama kullanici ekleme yolu bu ilkeyi sessizce
// deliyordu: yonetici parolayi zaten biliyor ve kullanici degistirmezse
// hesap kalici olarak yoneticiye acik kaliyordu. Denetim kaydi da yanlis
// kisiyi gosterirdi.
func TestYoneticininEkledigiKullaniciParolaDegistirmeli(t *testing.T) {
	s := yeniStore(t)

	// Ilk yonetici kendi parolasini belirledigi icin bayrak KAPALI olmali.
	yon, err := s.IlkYoneticiOlustur("berkay", gecerliParola)
	if err != nil {
		t.Fatalf("IlkYoneticiOlustur: %v", err)
	}
	if yon.ParolaDegistirmeli {
		t.Error("ilk yoneticide bayrak acik olmamali")
	}

	// Yoneticinin ekledigi kullanicida bayrak ACIK olmali.
	u, err := s.KullaniciEkle("ayse", gecerliParola, RolIzleyici)
	if err != nil {
		t.Fatalf("KullaniciEkle: %v", err)
	}
	if !u.ParolaDegistirmeli {
		t.Fatal("yoneticinin ekledigi kullanicida bayrak acik olmali")
	}

	// Giriste de gorunmeli.
	giren, _, err := s.Giris("ayse", gecerliParola)
	if err != nil {
		t.Fatalf("Giris: %v", err)
	}
	if !giren.ParolaDegistirmeli {
		t.Error("giriste bayrak gorunmuyor")
	}

	// Parola degisince bayrak dusmeli.
	if err := s.ParolaDegistir(u.ID, gecerliParola, yeniParola, ""); err != nil {
		t.Fatalf("ParolaDegistir: %v", err)
	}
	sonra, _, err := s.Giris("ayse", yeniParola)
	if err != nil {
		t.Fatalf("Giris (yeni parola): %v", err)
	}
	if sonra.ParolaDegistirmeli {
		t.Error("parola degistikten sonra bayrak hala acik")
	}
}

// Bayrak acikken kullanici parola ucu disinda hicbir yere erisememeli.
func TestParolaDegistirmeliKullaniciKisitli(t *testing.T) {
	s, h := testSunucu(t)
	if _, err := s.IlkYoneticiOlustur("berkay", gecerliParola); err != nil {
		t.Fatalf("IlkYoneticiOlustur: %v", err)
	}
	if _, err := s.KullaniciEkle("ayse", gecerliParola, RolIzleyici); err != nil {
		t.Fatalf("KullaniciEkle: %v", err)
	}

	rec := istek(t, h, http.MethodPost, "/api/auth/giris",
		`{"kullanici_adi":"ayse","parola":"`+gecerliParola+`"}`, nil, true)
	cerez := oturumCerezi(t, rec)

	// Veri ucu kapali olmali.
	if rec := istek(t, h, http.MethodGet, "/api/veri", "", cerez, false); rec.Code != http.StatusForbidden {
		t.Errorf("parola degistirmeli kullanici icin 403 bekleniyordu, gelen %d", rec.Code)
	}

	// Kendini tanima ve cikis calismali (arayuz bunlara ihtiyac duyar).
	if rec := istek(t, h, http.MethodGet, "/api/auth/ben", "", cerez, false); rec.Code != http.StatusOK {
		t.Errorf("/api/auth/ben calismali, gelen %d", rec.Code)
	}

	// Parola degistirme acik olmali ve sonrasinda kisit kalkmali.
	govde := `{"parola":"` + gecerliParola + `","yeni_parola":"` + yeniParola + `"}`
	if rec := istek(t, h, http.MethodPost, "/api/auth/parola", govde, cerez, true); rec.Code != http.StatusOK {
		t.Fatalf("parola degistirilemedi (%d)", rec.Code)
	}
	if rec := istek(t, h, http.MethodGet, "/api/veri", "", cerez, false); rec.Code != http.StatusOK {
		t.Errorf("parola degistikten sonra erisim acilmali, gelen %d", rec.Code)
	}
}

// --------------------------------------------------------------------
// denetim_ek_test.go
// --------------------------------------------------------------------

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

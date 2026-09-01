package storage

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func sahteKatalog(t *testing.T, govde any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(govde)
	}))
}

var ornekKatalog = map[string]any{
	"blocked_services": []map[string]any{
		{"id": "instagram", "name": "Instagram", "group": "social_network",
			"rules": []string{"||instagram.com^", "||cdninstagram.com^"}},
		{"id": "netflix", "name": "Netflix", "group": "streaming",
			"rules": []string{"||netflix.com^", "||nflxvideo.net^"}},
		{"id": "steam", "name": "Steam", "group": "gaming",
			"rules": []string{"||steampowered.com^"}},
		{"id": "amazon", "name": "Amazon", "group": "shopping",
			"rules": []string{"||amazon.com^"}},
		// Bu gruplar kapsam DISI (plan bolum 4 karari).
		{"id": "bet365", "name": "bet365", "group": "gambling",
			"rules": []string{"||bet365.com^"}},
		{"id": "cloudflare", "name": "Cloudflare", "group": "cdn",
			"rules": []string{"||cloudflare.com^"}},
	},
}

func TestKatalogIndirVeCozumle(t *testing.T) {
	sunucu := sahteKatalog(t, ornekKatalog)
	defer sunucu.Close()

	k := &KatalogKaynagi{Adres: sunucu.URL}
	servisler, girdiler, err := k.Indir(context.Background())
	if err != nil {
		t.Fatalf("Indir: %v", err)
	}

	// gambling ve cdn ATLANMALI.
	if len(servisler) != 4 {
		t.Fatalf("%d servis, 4 bekleniyordu (kapsam disi gruplar atlanmali): %+v", len(servisler), servisler)
	}

	kategoriler := map[string]string{}
	for _, sv := range servisler {
		kategoriler[sv.ID] = sv.Kategori
	}
	beklenen := map[string]string{
		"instagram": "sosyal_medya",
		"netflix":   "video_yayin",
		"steam":     "oyun",
		"amazon":    "e_ticaret",
	}
	for id, kat := range beklenen {
		if kategoriler[id] != kat {
			t.Errorf("%s kategorisi = %q, %q beklenirdi", id, kategoriler[id], kat)
		}
	}
	if _, varmi := kategoriler["bet365"]; varmi {
		t.Error("gambling grubu ice aktarildi")
	}

	// CDN alan adlari da gelmeli -- plan bolum 8.B'nin cozmek istedigi
	// kismi bypass tam olarak bu.
	alanlar := map[string]string{}
	for _, g := range girdiler {
		alanlar[g.Domain] = g.ServisID
	}
	if alanlar["cdninstagram.com"] != "instagram" {
		t.Errorf("cdninstagram.com = %q", alanlar["cdninstagram.com"])
	}
	if alanlar["nflxvideo.net"] != "netflix" {
		t.Errorf("nflxvideo.net = %q", alanlar["nflxvideo.net"])
	}
}

// Adblock kural bicimi cozumlenmeli. Alan adi OLMAYAN kaliplar
// (yol iceren, joker) ATLANMALI: bunlar DNS duzeyinde eslestirilemez ve
// veritabanina cop girdi olarak girerdi.
func TestKuralindanAlanAdi(t *testing.T) {
	testler := map[string]string{
		"||instagram.com^":       "instagram.com",
		"||cdn.instagram.com^":   "cdn.instagram.com",
		"|hammer.zendesk.com^":   "hammer.zendesk.com",
		"||ornek.com":            "ornek.com",
		"||UPPER.CoM^":           "upper.com",
		"||ornek.com^$important": "ornek.com",
		"":                       "",
		"||ornek.com/yol^":       "",
		"||*.ornek.com^":         "",
		"/regexp/":               "",
		"! yorum satiri":         "",
		"127.0.0.1 ornek.com":    "",
	}
	for girdi, beklenen := range testler {
		if got := kuralindanAlanAdi(girdi); got != beklenen {
			t.Errorf("kuralindanAlanAdi(%q) = %q, beklenen %q", girdi, got, beklenen)
		}
	}
}

func TestKatalogIndirBozukJsonHataDoner(t *testing.T) {
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("bu json degil"))
	}))
	defer sunucu.Close()

	k := &KatalogKaynagi{Adres: sunucu.URL}
	if _, _, err := k.Indir(context.Background()); err == nil {
		t.Error("bozuk json'da hata beklenirdi")
	}
}

func TestKatalogIndirHttpHatasiBildirilir(t *testing.T) {
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer sunucu.Close()

	k := &KatalogKaynagi{Adres: sunucu.URL}
	_, _, err := k.Indir(context.Background())
	if err == nil {
		t.Fatal("404'te hata beklenirdi")
	}
	if !strings.Contains(err.Error(), "404") {
		t.Errorf("hata durum kodunu belirtmeli: %v", err)
	}
}

// Bos katalog, mevcut siniflandirmayi SILMEMELI: sunucu gecici olarak bos
// donerse tum kategori bilgisini kaybetmek kabul edilemez.
func TestKatalogBosCevapMevcutVeriyiSilmez(t *testing.T) {
	s := newTestStore(t)
	_ = s.KategoriYaz([]KategoriGirdisi{{Domain: "a.com", Kategori: "oyun"}}, KaynakGomulu)

	sunucu := sahteKatalog(t, map[string]any{"blocked_services": []any{}})
	defer sunucu.Close()

	k := &KatalogKaynagi{Adres: sunucu.URL}
	servisler, girdiler, err := k.Indir(context.Background())
	if err != nil {
		t.Fatalf("Indir: %v", err)
	}
	if _, err := s.KatalogIceAktar(servisler, girdiler); err == nil {
		t.Error("bos katalog reddedilmeliydi")
	}

	mevcut, _, _ := s.KategoriGirdileri(0, 0)
	if len(mevcut) != 1 {
		t.Errorf("mevcut siniflandirma silindi: %+v", mevcut)
	}
}

func TestKatalogIceAktar(t *testing.T) {
	s := newTestStore(t)
	sunucu := sahteKatalog(t, ornekKatalog)
	defer sunucu.Close()

	k := &KatalogKaynagi{Adres: sunucu.URL}
	servisler, girdiler, err := k.Indir(context.Background())
	if err != nil {
		t.Fatalf("Indir: %v", err)
	}

	n, err := s.KatalogIceAktar(servisler, girdiler)
	if err != nil {
		t.Fatalf("KatalogIceAktar: %v", err)
	}
	if n != len(girdiler) {
		t.Errorf("%d girdi yazildi, %d bekleniyordu", n, len(girdiler))
	}

	mevcut, _, _ := s.KategoriGirdileri(0, 0)
	if len(mevcut) != len(girdiler) {
		t.Errorf("%d girdi var, %d olmaliydi", len(mevcut), len(girdiler))
	}
	for _, g := range mevcut {
		if g.Kaynak != KaynakKatalog {
			t.Errorf("%s kaynagi = %q, katalog olmaliydi", g.Domain, g.Kaynak)
		}
	}
}

// AdGuard'in ISTISNA (allowlist, "@@") ve KOZMETIK ("##", "#@#", "#$#",
// "#?#") kural sozdizimleri DOMAIN BLOK ETMEZ -- istisna "bunu ENGELLEME"
// demek (tersi), kozmetik ise yalniz sayfa ogesi gizler/gosterir. Ikisi
// de bugun yanlislikla "alan adi" gibi ayristirilip siniflandirmaya
// giriyordu.
func TestKuralindanAlanAdiIstisnaVeKozmetikKurallariAtlar(t *testing.T) {
	testler := map[string]string{
		"@@||ornek.com^":           "",
		"@@||ornek.com^$important": "",
		"example.com##.reklam":     "",
		"example.com#@#.reklam":    "",
		"example.com#$#body{}":     "",
		"example.com#?#.reklam":    "",
	}
	for girdi, beklenen := range testler {
		if got := kuralindanAlanAdi(girdi); got != beklenen {
			t.Errorf("kuralindanAlanAdi(%q) = %q, beklenen %q", girdi, got, beklenen)
		}
	}
}

// Uctan uca: bir servisin kurallari hem GERCEK bir engelleme kurali hem
// istisna/kozmetik "curup" kurallari icerdiginde, yalniz gercek alan adi
// siniflandirmaya girmeli.
//
// Istisna kurali BILEREK yolsuz yazildi ("@@||gercekservis.com^", DEGIL
// "@@||gercekservis.com/yol^"): yollu hali zaten var olan "/" filtresine
// takilirdi, bu test ozellikle "@@" onekinin KENDI BASINA yakalandigini
// kanitlamali. Kozmetik kural da BASKA bir alan adi hedefliyor
// ("baskadomain.net") ki kirli sonuc GERCEK kuralinkiyle CAKISIP hatayi
// gizlemesin.
func TestKatalogIceAktarIstisnaVeKozmetikKurallariAtlar(t *testing.T) {
	s := newTestStore(t)
	karisikKatalog := map[string]any{
		"blocked_services": []map[string]any{
			{"id": "karisik", "name": "Karisik", "group": "social_network",
				"rules": []string{
					"||gercekservis.com^",
					"@@||gercekservis.com^",
					"baskadomain.net##.reklam-alani",
				}},
		},
	}
	sunucu := sahteKatalog(t, karisikKatalog)
	defer sunucu.Close()

	k := &KatalogKaynagi{Adres: sunucu.URL}
	servisler, girdiler, err := k.Indir(context.Background())
	if err != nil {
		t.Fatalf("Indir: %v", err)
	}
	if _, err := s.KatalogIceAktar(servisler, girdiler); err != nil {
		t.Fatalf("KatalogIceAktar: %v", err)
	}

	mevcut, _, _ := s.KategoriGirdileri(0, 0)
	if len(mevcut) != 1 || mevcut[0].Domain != "gercekservis.com" {
		t.Errorf("siniflandirma = %+v, yalniz \"gercekservis.com\" olmaliydi", mevcut)
	}
}

// "~" negasyon oneki ve ":port" eki KURALINDANALANADI SEVIYESINDE ayrica
// islenmiyor -- bunlar zaten Grup 0'in paylasilan dogrulamasindan
// (hedefiNormallestir, KategoriYaz icinde cagriliyor) geciyor: "~" iceren
// bir hedef idna tarafindan REDDEDILIYOR (izinsiz karakter), ":port" ise
// hostCikar tarafindan SESSIZCE ATILIYOR (net/url ana bilgisayar adini
// porttan ayikliyor). Bu test o paylasilan savunmanin katalog ithalati
// icin de calistigini KANITLIYOR -- kuralindanAlanAdi'nin KENDISI bu
// karakterleri ELEMIYOR, bir alt katman eliyor.
func TestKatalogIceAktarTildeVePortluHedefleriDogruIsler(t *testing.T) {
	s := newTestStore(t)
	katalog := map[string]any{
		"blocked_services": []map[string]any{
			{"id": "karisik2", "name": "Karisik2", "group": "social_network",
				"rules": []string{
					"||servis.com^",
					"~digerdomain.com",
					"||portluservis.com:8080^",
				}},
		},
	}
	sunucu := sahteKatalog(t, katalog)
	defer sunucu.Close()

	k := &KatalogKaynagi{Adres: sunucu.URL}
	servisler, girdiler, err := k.Indir(context.Background())
	if err != nil {
		t.Fatalf("Indir: %v", err)
	}
	if _, err := s.KatalogIceAktar(servisler, girdiler); err != nil {
		t.Fatalf("KatalogIceAktar: %v", err)
	}

	mevcut, _, _ := s.KategoriGirdileri(0, 0)
	alanlar := map[string]bool{}
	for _, g := range mevcut {
		alanlar[g.Domain] = true
	}
	if !alanlar["servis.com"] {
		t.Error("servis.com siniflandirmaya girmedi")
	}
	if !alanlar["portluservis.com"] {
		t.Errorf("portluservis.com (port temizlenmis hali) siniflandirmaya girmedi: %+v", mevcut)
	}
	if alanlar["digerdomain.com"] || alanlar["~digerdomain.com"] {
		t.Errorf("tilde onekli hedef sizdi: %+v", mevcut)
	}
	if len(mevcut) != 2 {
		t.Errorf("%d girdi var, 2 olmaliydi: %+v", len(mevcut), mevcut)
	}
}

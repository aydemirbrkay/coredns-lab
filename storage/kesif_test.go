package storage

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func kesifAdaySatiriEkle(t *testing.T, s *Store, domain, servisID, kategori string) int64 {
	t.Helper()
	simdi := time.Now().UTC().Format(tsLayout)
	res, err := s.db.Exec(
		`INSERT INTO kesif_onerileri (domain, servis_id, kategori, yontem, gorulme, ilk_gorulen, son_gorulme)
		 VALUES (?,?,?,'isim_eslesmesi',1,?,?)`,
		domain, servisID, kategori, simdi, simdi)
	if err != nil {
		t.Fatalf("aday eklenemedi: %v", err)
	}
	id, _ := res.LastInsertId()
	return id
}

func TestKesifOnerileriListelerBekleyenleri(t *testing.T) {
	s := newTestStore(t)
	kesifAdaySatiriEkle(t, s, "igcdn2.net", "instagram", "sosyal_medya")

	oneriler, err := s.KesifOnerileri()
	if err != nil {
		t.Fatalf("KesifOnerileri: %v", err)
	}
	if len(oneriler) != 1 || oneriler[0].Domain != "igcdn2.net" {
		t.Fatalf("oneriler = %+v", oneriler)
	}
}

func TestKesifOnaylaKategoriDomainYazarVeDurumGuncellenir(t *testing.T) {
	s := newTestStore(t)
	id := kesifAdaySatiriEkle(t, s, "igcdn2.net", "instagram", "sosyal_medya")

	if err := s.KesifOnayla(id, "berkay", "fqdn"); err != nil {
		t.Fatalf("KesifOnayla: %v", err)
	}

	girdiler, _, err := s.KategoriGirdileri(0, 0)
	if err != nil {
		t.Fatalf("KategoriGirdileri: %v", err)
	}
	var bulundu bool
	for _, g := range girdiler {
		if g.Domain == "igcdn2.net" {
			bulundu = true
			if g.Kaynak != KaynakElle || g.ServisID != "instagram" {
				t.Errorf("girdi yanlis: %+v", g)
			}
		}
	}
	if !bulundu {
		t.Fatal("igcdn2.net kategori_domain'e yazilmadi")
	}

	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 0 {
		t.Fatalf("onaylanan oneri hala bekliyor listesinde: %+v", oneriler)
	}
}

func TestKesifOnaylaElleKaydinUzerineYazmaz(t *testing.T) {
	s := newTestStore(t)
	// onceden ELLE duzeltilmis bir kayit var
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "igcdn2.net", Kategori: "e_ticaret", ServisID: "baska-servis"},
	}, KaynakElle); err != nil {
		t.Fatalf("on kosul KategoriYaz: %v", err)
	}

	id := kesifAdaySatiriEkle(t, s, "igcdn2.net", "instagram", "sosyal_medya")
	if err := s.KesifOnayla(id, "berkay", "fqdn"); err != nil {
		t.Fatalf("KesifOnayla: %v", err)
	}

	girdiler, _, _ := s.KategoriGirdileri(0, 0)
	for _, g := range girdiler {
		if g.Domain == "igcdn2.net" && g.ServisID != "baska-servis" {
			t.Errorf("elle kayit ezildi: %+v", g)
		}
	}

	// Siniflandirma yazilmasa da ADMININ ONAY KARARI gecerli olmali --
	// oneri 'bekliyor' listesinde KALMAMALI (final inceleme, Important #2).
	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 0 {
		t.Fatalf("elle korumasi nedeniyle yazilmayan oneri hala bekliyor listesinde: %+v", oneriler)
	}
}

func TestKesifReddetBirDahaOnerilmez(t *testing.T) {
	s := newTestStore(t)
	id := kesifAdaySatiriEkle(t, s, "igcdn2.net", "instagram", "sosyal_medya")

	if err := s.KesifReddet(id); err != nil {
		t.Fatalf("KesifReddet: %v", err)
	}
	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 0 {
		t.Fatalf("reddedilen hala bekliyor listesinde: %+v", oneriler)
	}
}

func TestKesifTopluOnaylaBirdenFazlaOneriyiTekSeferdeYazar(t *testing.T) {
	s := newTestStore(t)
	id1 := kesifAdaySatiriEkle(t, s, "igcdn2.net", "instagram", "sosyal_medya")
	id2 := kesifAdaySatiriEkle(t, s, "edge-x9.io", "facebook", "sosyal_medya")

	if err := s.KesifTopluOnayla([]int64{id1, id2}, "berkay", "fqdn"); err != nil {
		t.Fatalf("KesifTopluOnayla: %v", err)
	}

	girdiler, _, _ := s.KategoriGirdileri(0, 0)
	bulunan := map[string]bool{}
	for _, g := range girdiler {
		bulunan[g.Domain] = true
	}
	if !bulunan["igcdn2.net"] || !bulunan["edge-x9.io"] {
		t.Fatalf("her iki domain de kategori_domain'e yazilmis olmali: %+v", girdiler)
	}
	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 0 {
		t.Fatalf("onaylanan oneriler hala bekliyor listesinde: %+v", oneriler)
	}
}

func TestKesifTaraIsimEslesmesiYeniDomainBulur(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	simdi := time.Now().Add(-time.Hour)

	// Checkpoint'i ONCEDEN 3 saat geriye ayarla -- taramanin "ilk
	// calistirma" ozel durumuna (checkpoint yok -> sadece son 1 dakika)
	// DUSMEMESI icin. Bu test STEADY-STATE (duzenli tekrarlanan tarama)
	// davranisini sinamak istiyor, "hic hic calismamis sistem" durumunu
	// DEGIL -- o ayri, kucuk bir teste ait (bkz.
	// TestKesifTaraIsimEslesmesiIlkCalistirmaKisaPencere asagida).
	if err := s.kesifCheckpointYaz("son_tarama_a", time.Now().Add(-3*time.Hour)); err != nil {
		t.Fatalf("checkpoint on kosulu: %v", err)
	}

	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "instagram.com", Kategori: "sosyal_medya", ServisID: "instagram"},
	}, KaynakKatalog); err != nil {
		t.Fatalf("on kosul KategoriYaz: %v", err)
	}
	if _, err := s.db.Exec(`INSERT INTO servisler (id, ad, kategori, kaynak) VALUES ('instagram','Instagram','sosyal_medya','katalog')`); err != nil {
		t.Fatalf("servis eklenemedi: %v", err)
	}

	seed(t, s, simdi,
		ev("instagram.com", 5), // zaten katalogda, aday OLMAMALI
		ev("igcdn2.net", 8),    // "instagram" kimlik etiketinde YOK -- aday OLMAMALI
		ev("metadata.com", 3))  // ayri bir servis icin negatif kontrol asagida

	if _, err := s.db.Exec(`INSERT INTO servisler (id, ad, kategori, kaynak) VALUES ('meta','Meta','sosyal_medya','katalog')`); err != nil {
		t.Fatalf("servis eklenemedi: %v", err)
	}
	seed(t, s, simdi.Add(time.Minute),
		ev("digital-meta.com", 4), // "meta" etiketin BASINDA degil ama '-' ile ayrilmis -- KABUL
		ev("metadatax.com", 2))    // "meta" etiketin ICINDE, sinirsiz -- RET

	yeni, _, err := s.KesifTaraIsimEslesmesi()
	if err != nil {
		t.Fatalf("KesifTaraIsimEslesmesi: %v", err)
	}
	if yeni != 1 {
		t.Fatalf("yeni aday sayisi = %d, 1 bekleniyordu (sadece digital-meta.com)", yeni)
	}

	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 1 || oneriler[0].Domain != "digital-meta.com" || oneriler[0].ServisID != "meta" {
		t.Fatalf("oneriler = %+v", oneriler)
	}
	if oneriler[0].Yontem != "isim_eslesmesi" {
		t.Errorf("yontem = %q, isim_eslesmesi bekleniyordu", oneriler[0].Yontem)
	}
}

func TestKesifTaraIsimEslesmesiCheckpointIlerler(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	if err := s.kesifCheckpointYaz("son_tarama_a", time.Now().Add(-3*time.Hour)); err != nil {
		t.Fatalf("checkpoint on kosulu: %v", err)
	}
	if _, err := s.db.Exec(`INSERT INTO servisler (id, ad, kategori, kaynak) VALUES ('netflix','Netflix','video_yayin','gomulu')`); err != nil {
		t.Fatalf("servis eklenemedi: %v", err)
	}
	seed(t, s, time.Now().Add(-time.Hour), ev("netflix-cdn2.net", 3))

	yeni1, _, err := s.KesifTaraIsimEslesmesi()
	if err != nil || yeni1 != 1 {
		t.Fatalf("ilk tarama: yeni=%d err=%v", yeni1, err)
	}

	// checkpoint ilerledigi icin AYNI kayitlar ikinci taramada TEKRAR
	// islenmemeli (yeni domain bulunmamali, ama var olan oneri de
	// silinmemeli).
	yeni2, _, err := s.KesifTaraIsimEslesmesi()
	if err != nil {
		t.Fatalf("ikinci tarama: %v", err)
	}
	if yeni2 != 0 {
		t.Errorf("ikinci tarama yeni=%d, 0 bekleniyordu (checkpoint ilerlemis olmali)", yeni2)
	}
	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 1 {
		t.Fatalf("oneri kayboldu: %+v", oneriler)
	}
}

// TestKesifTaraIsimEslesmesiIlkCalistirmaKisaPencere, checkpoint HIC
// yokken (sistem yeni acilmis) taramanin sadece son 1 dakikaya baktigini
// dogrular -- kullanicinin tasarim karari geregi ("sistem ilk acildiginda
// gecmise donuk buyuk bir tarama YAPMASIN, simdiden itibaren birikmeye
// baslasin", bkz. spec). Yukaridaki iki test bunun DISINDA, checkpoint
// ONCEDEN ayarlanmis "duzenli calisan sistem" durumunu sinar.
func TestKesifTaraIsimEslesmesiIlkCalistirmaKisaPencere(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	if _, err := s.db.Exec(`INSERT INTO servisler (id, ad, kategori, kaynak) VALUES ('spotify','Spotify','video_yayin','gomulu')`); err != nil {
		t.Fatalf("servis eklenemedi: %v", err)
	}
	// Cok yeni bir olay (10 saniye once) -- "son 1 dakika" penceresine
	// GIRMELI.
	seed(t, s, time.Now().Add(-10*time.Second), ev("spotify-cdn3.net", 2))

	yeni, _, err := s.KesifTaraIsimEslesmesi()
	if err != nil {
		t.Fatalf("KesifTaraIsimEslesmesi: %v", err)
	}
	if yeni != 1 {
		t.Fatalf("yeni aday = %d, 1 bekleniyordu (ilk calistirmanin kisa penceresi icinde)", yeni)
	}
}

// TestKesifPaylasimliCDNMiSinirDurumlari, kesifPaylasimliCDNMi'nin nokta
// ("."+kok) siniri kontrolunu dogru uyguladigini dogrular -- naif bir
// strings.HasSuffix(domain, kok) (bastaki "." OLMADAN) "notcloudfront.net"
// gibi benzer gorunen ama ALAKASIZ bir domaini de eslesmis sayardi. Bu
// test SADECE saf fonksiyonu (kesifPaylasimliCDNMi) hedefliyor -- DB/agla
// ilgisi yok, newTestStore GEREKMIYOR.
func TestKesifPaylasimliCDNMiSinirDurumlari(t *testing.T) {
	vakalar := []struct {
		domain   string
		beklenen bool
	}{
		{"cloudfront.net", true},                   // kok alan adinin tam kendisi
		{"d111.cloudfront.net", true},              // gercek alt alan adi
		{"notcloudfront.net", false},               // benzer gorunen dizgi ama nokta siniri YOK -- naif suffix tuzagi
		{"evilcloudfront.net.attacker.com", false}, // "cloudfront.net" iceriyor ama tamamen FARKLI bir kayitli alan adi
		{"example.com", false},                     // hic alakasiz -- temel saglik kontrolu
	}
	for _, v := range vakalar {
		t.Run(v.domain, func(t *testing.T) {
			if got := kesifPaylasimliCDNMi(v.domain); got != v.beklenen {
				t.Errorf("kesifPaylasimliCDNMi(%q) = %v, %v bekleniyordu", v.domain, got, v.beklenen)
			}
		})
	}
}

func TestKesifPaylasimliCDNIsaretlenir(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "netflix.com", Kategori: "video_yayin", ServisID: "netflix"},
	}, KaynakKatalog); err != nil {
		t.Fatalf("on kosul: %v", err)
	}
	if _, err := s.db.Exec(`INSERT INTO servisler (id, ad, kategori, kaynak) VALUES ('netflix','Netflix','video_yayin','katalog')`); err != nil {
		t.Fatalf("servis eklenemedi: %v", err)
	}
	// "cloudfront" kimlik etiketinde "netflix" gecmiyor, bu yuzden Gecis
	// A ile degil ZAMANSAL korelasyonla eslesmis gibi davranan bir test
	// kurulumu yerine, dogrudan upsert cagirip isaretlemeyi test ediyoruz
	// -- OpenObserve'e hic sorgu gitmiyor, bu yuzden bir seed() cagrisina
	// gerek YOK (Task 3/4'teki checkpoint-penceresi meselesi burada
	// gecerli degil).
	if _, err := s.kesifAdayUpsert("d111.cloudfront.net", "netflix", "video_yayin", "zamansal_korelasyon", 5, time.Now().UTC().Format(tsLayout)); err != nil {
		t.Fatalf("kesifAdayUpsert: %v", err)
	}
	if err := s.kesifPaylasimliCDNGuncelle(); err != nil {
		t.Fatalf("kesifPaylasimliCDNGuncelle: %v", err)
	}

	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 1 || !oneriler[0].PaylasimliCDN {
		t.Fatalf("cloudfront.net altindaki oneri isaretlenmedi: %+v", oneriler)
	}
}

func TestKesifEskiOnerileriTemizle(t *testing.T) {
	s := newTestStore(t)
	id := kesifAdaySatiriEkle(t, s, "eski-aday.net", "instagram", "sosyal_medya")

	// son_gorulme'yi 31 gun onceye cek
	eski := time.Now().Add(-31 * 24 * time.Hour).UTC().Format(tsLayout)
	if _, err := s.db.Exec(`UPDATE kesif_onerileri SET son_gorulme = ? WHERE id = ?`, eski, id); err != nil {
		t.Fatalf("son_gorulme guncellenemedi: %v", err)
	}

	silinen, err := s.KesifEskiOnerileriTemizle(30)
	if err != nil {
		t.Fatalf("KesifEskiOnerileriTemizle: %v", err)
	}
	if silinen != 1 {
		t.Fatalf("silinen = %d, 1 bekleniyordu", silinen)
	}
	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 0 {
		t.Fatalf("eski oneri hala duruyor: %+v", oneriler)
	}
}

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

func TestKesifZamanselKorelasyonEsikGecenAdayiOnerir(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	// Checkpoint'i ONCEDEN 3 saat geriye ayarla -- "ilk calistirma, son 1
	// dakika" ozel durumuna DUSMEMESI icin (bkz. Task 3'teki ayni gerekce).
	if err := s.kesifCheckpointYaz("son_tarama_b", time.Now().Add(-3*time.Hour)); err != nil {
		t.Fatalf("checkpoint on kosulu: %v", err)
	}
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "facebook.com", Kategori: "sosyal_medya", ServisID: "facebook"},
	}, KaynakKatalog); err != nil {
		t.Fatalf("on kosul: %v", err)
	}

	// AYNI cihazdan, 6 FARKLI "oturumda" (birbirinden en az 60sn uzak),
	// facebook.com ile birlikte "edge-x9.io" da soruluyor.
	var events []Event
	taban := time.Now().Add(-2 * time.Hour)
	for oturum := 0; oturum < 6; oturum++ {
		an := taban.Add(time.Duration(oturum) * 5 * time.Minute)
		events = append(events,
			Event{TS: an, ClientIP: "10.0.0.5", QName: "facebook.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
			Event{TS: an.Add(2 * time.Second), ClientIP: "10.0.0.5", QName: "edge-x9.io", QType: "A", Rcode: "NOERROR", Decision: "allow"},
		)
	}
	if _, err := s.WriteBatch(events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	yeni, _, err := s.KesifTaraZamanselKorelasyon()
	if err != nil {
		t.Fatalf("KesifTaraZamanselKorelasyon: %v", err)
	}
	if yeni != 1 {
		t.Fatalf("yeni aday = %d, 1 bekleniyordu", yeni)
	}
	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 1 || oneriler[0].Domain != "edge-x9.io" || oneriler[0].Yontem != "zamansal_korelasyon" {
		t.Fatalf("oneriler = %+v", oneriler)
	}
}

func TestKesifZamanselKorelasyonEsikAltiAdayiOnermez(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	if err := s.kesifCheckpointYaz("son_tarama_b", time.Now().Add(-3*time.Hour)); err != nil {
		t.Fatalf("checkpoint on kosulu: %v", err)
	}
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "facebook.com", Kategori: "sosyal_medya", ServisID: "facebook"},
	}, KaynakKatalog); err != nil {
		t.Fatalf("on kosul: %v", err)
	}

	// SADECE 2 farkli oturum -- K=5 esigini GECMIYOR.
	var events []Event
	taban := time.Now().Add(-2 * time.Hour)
	for oturum := 0; oturum < 2; oturum++ {
		an := taban.Add(time.Duration(oturum) * 5 * time.Minute)
		events = append(events,
			Event{TS: an, ClientIP: "10.0.0.5", QName: "facebook.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
			Event{TS: an.Add(2 * time.Second), ClientIP: "10.0.0.5", QName: "az-goruleyen.io", QType: "A", Rcode: "NOERROR", Decision: "allow"},
		)
	}
	if _, err := s.WriteBatch(events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	yeni, _, err := s.KesifTaraZamanselKorelasyon()
	if err != nil {
		t.Fatalf("KesifTaraZamanselKorelasyon: %v", err)
	}
	if yeni != 0 {
		t.Fatalf("yeni aday = %d, 0 bekleniyordu (esik gecilmedi)", yeni)
	}
}

func TestKesifZamanselKorelasyonArkaPlanGurultusunuEler(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	if err := s.kesifCheckpointYaz("son_tarama_b", time.Now().Add(-3*time.Hour)); err != nil {
		t.Fatalf("checkpoint on kosulu: %v", err)
	}
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "facebook.com", Kategori: "sosyal_medya", ServisID: "facebook"},
		{Domain: "netflix.com", Kategori: "video_yayin", ServisID: "netflix"},
	}, KaynakKatalog); err != nil {
		t.Fatalf("on kosul: %v", err)
	}

	// "telemetri.example.com", HEM facebook HEM netflix oturumlarinda
	// ESIT sikilikta goruluyor -- S'ye ozgu degil, genel arka plan
	// gurultusu. Ozgullux suzgeci bunu ELEMELI.
	var events []Event
	taban := time.Now().Add(-2 * time.Hour)
	for oturum := 0; oturum < 6; oturum++ {
		an := taban.Add(time.Duration(oturum) * 5 * time.Minute)
		events = append(events,
			Event{TS: an, ClientIP: "10.0.0.5", QName: "facebook.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
			Event{TS: an.Add(1 * time.Second), ClientIP: "10.0.0.5", QName: "telemetri.example.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
		)
	}
	for oturum := 0; oturum < 6; oturum++ {
		an := taban.Add(time.Duration(oturum)*5*time.Minute + 90*time.Second)
		events = append(events,
			Event{TS: an, ClientIP: "10.0.0.5", QName: "netflix.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
			Event{TS: an.Add(1 * time.Second), ClientIP: "10.0.0.5", QName: "telemetri.example.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
		)
	}
	if _, err := s.WriteBatch(events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	if _, _, err := s.KesifTaraZamanselKorelasyon(); err != nil {
		t.Fatalf("KesifTaraZamanselKorelasyon: %v", err)
	}
	oneriler, _ := s.KesifOnerileri()
	for _, o := range oneriler {
		if o.Domain == "telemetri.example.com" {
			t.Errorf("telemetri.example.com onerildi, arka plan gurultusu olarak elenmeliydi: %+v", o)
		}
	}
}

// TestKesifZamanselKorelasyonFarkliCihazlarinOturumlariKarismaz, final
// incelemede bulunan Critical hatayi hedefler: oturum sayimi
// (sonOturumAnkoru) FARKLI cihazlar arasinda PAYLASILMAMALI. client_ip
// alfabetik sirada "10.0.0.1" < "10.0.0.9" oldugu icin A once islenir;
// B'nin ILK oturumu A'nin SON ankorundan sadece 10 saniye sonra --
// paylasilan-ankor (hatali) kodda bu, "A oturumunun devami" sayilip
// YENI oturum olarak SAYILMAZDI.
func TestKesifZamanselKorelasyonFarkliCihazlarinOturumlariKarismaz(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	if err := s.kesifCheckpointYaz("son_tarama_b", time.Now().Add(-3*time.Hour)); err != nil {
		t.Fatalf("checkpoint on kosulu: %v", err)
	}
	if err := s.KategoriYaz([]KategoriGirdisi{
		{Domain: "facebook.com", Kategori: "sosyal_medya", ServisID: "facebook"},
	}, KaynakKatalog); err != nil {
		t.Fatalf("on kosul: %v", err)
	}

	var events []Event
	taban := time.Now().Add(-2 * time.Hour)

	// Cihaz A ("10.0.0.1"): 2 oturum, 5 dakika arayla.
	for oturum := 0; oturum < 2; oturum++ {
		an := taban.Add(time.Duration(oturum) * 5 * time.Minute)
		events = append(events,
			Event{TS: an, ClientIP: "10.0.0.1", QName: "facebook.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
			Event{TS: an.Add(2 * time.Second), ClientIP: "10.0.0.1", QName: "shared-cdn.net", QType: "A", Rcode: "NOERROR", Decision: "allow"},
		)
	}
	cihazASonAnkoru := taban.Add(1 * 5 * time.Minute)

	// Cihaz B ("10.0.0.9"): 3 oturum, 5 dakika arayla, ILK oturumu
	// Cihaz A'nin SON ankorundan sadece 10 SANIYE sonra.
	cihazBIlkAnkor := cihazASonAnkoru.Add(10 * time.Second)
	for oturum := 0; oturum < 3; oturum++ {
		an := cihazBIlkAnkor.Add(time.Duration(oturum) * 5 * time.Minute)
		events = append(events,
			Event{TS: an, ClientIP: "10.0.0.9", QName: "facebook.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
			Event{TS: an.Add(2 * time.Second), ClientIP: "10.0.0.9", QName: "shared-cdn.net", QType: "A", Rcode: "NOERROR", Decision: "allow"},
		)
	}

	if _, err := s.WriteBatch(events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	yeni, _, err := s.KesifTaraZamanselKorelasyon()
	if err != nil {
		t.Fatalf("KesifTaraZamanselKorelasyon: %v", err)
	}
	// Dogru davranis: Cihaz A 2 + Cihaz B 3 = 5 farkli oturum (K=5 esigini
	// TAM karsiliyor) -- HER cihazin kendi ilk gorulmesi kosulsuz yeni
	// oturum sayilmali, digerinin son ankoruna BAKILMAKSIZIN.
	if yeni != 1 {
		t.Fatalf("yeni aday = %d, 1 bekleniyordu (farkli cihazlarin oturumlari yanlislikla birlestiriliyor olabilir)", yeni)
	}
	oneriler, _ := s.KesifOnerileri()
	if len(oneriler) != 1 || oneriler[0].Domain != "shared-cdn.net" {
		t.Fatalf("oneriler = %+v", oneriler)
	}
}

// TestKesifTaraIsimEslesmesiEszamanliIkinciTaramayiReddeder, Finding 1
// (final inceleme, Important): kesifAdayUpsert'in UPDATE -> COUNT(*) ->
// INSERT desenindeki TOCTOU yarisini kesifTaramaKilit'in nasil kapattigini
// dogrular. Iki goroutine AYNI ANDA KesifTaraIsimEslesmesi'ni cagirir --
// TAM OLARAK biri basarili olmali, digeri SQL UNIQUE ihlaliyle DEGIL, net
// bir "tarama zaten calisiyor" hatasiyla donmeli (bkz. store.go'daki
// kesifTaramaKilit yorumu).
func TestKesifTaraIsimEslesmesiEszamanliIkinciTaramayiReddeder(t *testing.T) {
	s, _ := newTestStoreObserve(t)

	// Taramanin (kilit TUTULURKEN) yeterince uzun surmesini saglamak icin
	// -- gercek bir OpenObserve HTTP turu + yuzlerce satirlik islem,
	// ikinci goroutine'in TryLock cagrisinin (fonksiyonun EN BASINDA,
	// diger tum is YAPILMADAN once) ilk goroutine hala kilidi tutarken
	// calismasini GUVENILIR kilar.
	var kayitlar []tohumKayit
	for i := 0; i < 300; i++ {
		kayitlar = append(kayitlar, ev(fmt.Sprintf("dolgu-%d.example.com", i), 1))
	}
	seed(t, s, time.Now().Add(-time.Hour), kayitlar...)

	basla := make(chan struct{})
	var wg sync.WaitGroup
	hatalar := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-basla
			_, _, err := s.KesifTaraIsimEslesmesi()
			hatalar[idx] = err
		}(i)
	}
	close(basla)
	wg.Wait()

	var basarili, reddedilen int
	for _, err := range hatalar {
		switch {
		case err == nil:
			basarili++
		case strings.Contains(err.Error(), "zaten calisiyor"):
			reddedilen++
		default:
			t.Errorf("beklenmeyen hata (SQL constraint ihlali olabilir): %v", err)
		}
	}
	if basarili != 1 || reddedilen != 1 {
		t.Fatalf("basarili=%d reddedilen=%d, tam olarak 1'er bekleniyordu (hatalar: %v)", basarili, reddedilen, hatalar)
	}
}

// TestKesifTaraIsimEslesmesiAdayHavuzuTastiIsaretlenir, Finding 2 (final
// inceleme, Important): OpenObserve'den donen aday qname sayisi
// kesifAdayUstSinir'i (5000) DOLDURDUGUNDA havuzTasti'nin true dondugunu
// dogrular -- onizleme.go'daki AdayHavuzuTasti ile AYNI gerekce (bkz. spec
// 4.2 adim 3, 8. bolum test plani -- Task 3/4'te sessizce dusurulmustu).
func TestKesifTaraIsimEslesmesiAdayHavuzuTastiIsaretlenir(t *testing.T) {
	s, _ := newTestStoreObserve(t)
	if err := s.kesifCheckpointYaz("son_tarama_a", time.Now().Add(-3*time.Hour)); err != nil {
		t.Fatalf("checkpoint on kosulu: %v", err)
	}

	// kesifAdayUstSinir (5000) SINIRINI ASAN bir aday havuzu tohumla --
	// hicbiri bilinen bir servis kimlik etiketiyle eslesmiyor (aday
	// URETILMESI gerekmiyor, sadece havuzTasti bayraginin OpenObserve'den
	// donen HAM hit sayisina gore hesaplandigini dogruluyoruz).
	var kayitlar []tohumKayit
	for i := 0; i <= kesifAdayUstSinir; i++ {
		kayitlar = append(kayitlar, ev(fmt.Sprintf("dolgu-%d.example.com", i), 1))
	}
	seed(t, s, time.Now().Add(-time.Hour), kayitlar...)

	_, havuzTasti, err := s.KesifTaraIsimEslesmesi()
	if err != nil {
		t.Fatalf("KesifTaraIsimEslesmesi: %v", err)
	}
	if !havuzTasti {
		t.Error("havuzTasti = false, aday sayisi ust siniri astigi icin true bekleniyordu")
	}
}

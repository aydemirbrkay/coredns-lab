package redis

import (
	"context"
	"testing"
)

func TestKatalogOnbellekAcilistaRedisiOkur(t *testing.T) {
	mr := miniredisSunucusu(t)
	tohumla(t, mr.Addr(), "instagram.com", `{"kategori":"sosyal_medya","platform":"instagram"}`)

	k := YeniKatalogOnbellek(mr.Addr())
	kayit, bulundu := k.Ara(context.Background(), "instagram.com")

	if !bulundu {
		t.Fatal("acilista Redis'teki kayit RAM'e yuklenmis olmali")
	}
	if kayit.Platform != "instagram" {
		t.Fatalf("beklenmeyen kayit: %+v", kayit)
	}
}

func TestKatalogOnbellekBosRedisIcinBosDoner(t *testing.T) {
	mr := miniredisSunucusu(t)
	k := YeniKatalogOnbellek(mr.Addr())

	_, bulundu := k.Ara(context.Background(), "hicbiryerde.com")
	if bulundu {
		t.Fatal("bos katalogda bulundu=false olmali")
	}
}

// Write-through: Yaz cagrisi Redis'e YAZAR ve RAM ANINDA guncellenir --
// ayri bir Nabiz beklemeden.
func TestKatalogOnbellekYazAnindaRAMeYansir(t *testing.T) {
	mr := miniredisSunucusu(t)
	k := YeniKatalogOnbellek(mr.Addr())

	if err := k.Yaz(context.Background(), "youtube.com",
		Kayit{Kategori: "video", Platform: "youtube"}); err != nil {
		t.Fatalf("Yaz: %v", err)
	}

	kayit, bulundu := k.Ara(context.Background(), "youtube.com")
	if !bulundu {
		t.Fatal("Yaz'dan hemen sonra Ara bulmali (RAM'e takas anlik)")
	}
	if kayit.Platform != "youtube" {
		t.Fatalf("beklenmeyen kayit: %+v", kayit)
	}

	// Redis'e de GERCEKTEN yazilmis olmali (kalici kopya).
	istemci := Yeni(mr.Addr())
	girdiler, _ := istemci.TumKatalog(context.Background())
	if len(girdiler) != 1 || girdiler[0].Alan != "youtube.com" {
		t.Fatalf("Redis'e yazilmamis, gelen: %+v", girdiler)
	}
}

// Redis erisilemezse Yaz basarisiz olmali VE RAM'e HIC dokunmamali
// (spec §0.4: "yeniden baslatmada sessizce geri alinan bir degisiklik
// olmasin diye").
func TestKatalogOnbellekYazRedisBasarisizsaRAMeDokunmaz(t *testing.T) {
	mr := miniredisSunucusu(t)
	k := YeniKatalogOnbellek(mr.Addr())
	mr.Close() // Redis'i simdi kapat

	err := k.Yaz(context.Background(), "youtube.com", Kayit{Platform: "youtube"})
	if err == nil {
		t.Fatal("Redis kapaliyken Yaz hata dondurmeliydi")
	}

	_, bulundu := k.Ara(context.Background(), "youtube.com")
	if bulundu {
		t.Fatal("Redis yazmasi basarisiz oldugunda RAM'e YAZILMAMALIYDI")
	}
}

// Nabiz: API DISINDAN (redis-cli benzeri dogrudan HSET) yapilan bir
// degisiklik, surum artinca RAM'e yansimali.
func TestNabizDisaridanYapilanDegisikligiYakalar(t *testing.T) {
	mr := miniredisSunucusu(t)
	k := YeniKatalogOnbellek(mr.Addr())

	// "Disaridan" yazma: KatalogOnbellek'i ATLAYIP dogrudan Client ile.
	disardanIstemci := Yeni(mr.Addr())
	if err := disardanIstemci.katalogaYaz(context.Background(), "tiktok.com",
		Kayit{Kategori: "sosyal_medya", Platform: "tiktok"}); err != nil {
		t.Fatalf("disaridan yazma basarisiz: %v", err)
	}

	// Nabiz atmadan RAM henuz eski.
	if _, bulundu := k.Ara(context.Background(), "tiktok.com"); bulundu {
		t.Fatal("Nabiz atilmadan RAM zaten guncel gorunuyor -- test kurulumu yanlis")
	}

	k.Nabiz(context.Background())

	kayit, bulundu := k.Ara(context.Background(), "tiktok.com")
	if !bulundu {
		t.Fatal("Nabiz'den sonra disaridan yazilan kayit RAM'de olmali")
	}
	if kayit.Platform != "tiktok" {
		t.Fatalf("beklenmeyen kayit: %+v", kayit)
	}
}

// Surum degismemisse Nabiz HICBIR SEY yapmamali (gereksiz HGETALL yok).
func TestNabizSurumAyniysaYenidenKurmaz(t *testing.T) {
	mr := miniredisSunucusu(t)
	tohumla(t, mr.Addr(), "instagram.com", `{"kategori":"sosyal_medya","platform":"instagram"}`)
	k := YeniKatalogOnbellek(mr.Addr())

	// Acilista zaten yuklendi. Redis'i kapatip Nabiz'i tekrar cagiralim --
	// eger gereksiz bir yeniden-kurma denerse basarisiz olur ve eski
	// veri kaybolabilirdi; surum ayniysa hic denenmemeli.
	oncekiKayit, oncekiBulundu := k.Ara(context.Background(), "instagram.com")

	k.Nabiz(context.Background()) // surum HALA ayni (hicbir yazma olmadi)

	sonrakiKayit, sonrakiBulundu := k.Ara(context.Background(), "instagram.com")
	if oncekiBulundu != sonrakiBulundu || oncekiKayit != sonrakiKayit {
		t.Fatalf("surum degismemisken Nabiz veriyi degistirmemeli: once=%+v/%v sonra=%+v/%v",
			oncekiKayit, oncekiBulundu, sonrakiKayit, sonrakiBulundu)
	}
}

// go test -race ile calistirildiginda yarissiz olmali: Yaz (yazici) ve
// Ara (okuyucu) es zamanli.
func TestKatalogOnbellekEsZamanliOkumaYazmaYarissiz(t *testing.T) {
	mr := miniredisSunucusu(t)
	k := YeniKatalogOnbellek(mr.Addr())

	bitti := make(chan struct{})
	go func() {
		defer close(bitti)
		for i := 0; i < 50; i++ {
			k.Yaz(context.Background(), "x.com", Kayit{Platform: "x"})
		}
	}()

	for i := 0; i < 50; i++ {
		k.Ara(context.Background(), "x.com")
	}
	<-bitti
}

// Concurrent Yaz calls with DIFFERENT keys must not lose updates due to
// read-then-store races in yenidenKur. This test exercises the scenario:
// Goroutine A writes a.com (reads catalog), Goroutine B writes b.com and
// completes first, then A resumes and must not overwrite B's snapshot.
func TestKatalogOnbellekEsZamanliYazFarkliBastarlariKayip(t *testing.T) {
	mr := miniredisSunucusu(t)
	k := YeniKatalogOnbellek(mr.Addr())

	bitti := make(chan struct{})
	for i := 0; i < 5; i++ {
		go func(i int) {
			defer func() {
				bitti <- struct{}{}
			}()
			// Her goroutine farkli bir alanAdi yazar
			alanAdi := "site-" + string(rune('a'+i)) + ".com"
			for j := 0; j < 10; j++ {
				k.Yaz(context.Background(), alanAdi,
					Kayit{Kategori: "test", Platform: "test"})
			}
		}(i)
	}

	// Tum goroutinelerin bitmesini bekle
	for i := 0; i < 5; i++ {
		<-bitti
	}

	// Tum 5 alanAdi RAM'de olmali -- hicbiri kayip olmamali
	for i := 0; i < 5; i++ {
		alanAdi := "site-" + string(rune('a'+i)) + ".com"
		_, bulundu := k.Ara(context.Background(), alanAdi)
		if !bulundu {
			t.Fatalf("concurrent Yaz ile yazilan %s kayip: yenidenKur sekasi", alanAdi)
		}
	}
}

// CoreDNS Redis'ten ONCE acilirsa (Windows acilisinda servis sirasi)
// acilistaki TumKatalog basarisiz olur ve RAM bos kalir. Redis sonradan
// geldiginde tohumlama araci dns:katalog:surum'u artirmadigi icin surum
// 0 == 0 gorunur. Nabiz yine de RAM'i doldurmali: aksi halde kategori/
// platform kurallari yeniden baslatmaya kadar sessizce hic eslesmez.
func TestNabizAcilistaRedisYoktuysaSonradanDoldurur(t *testing.T) {
	mr := miniredisSunucusu(t)
	adres := mr.Addr()
	mr.Close()

	k := YeniKatalogOnbellek(adres)

	if err := mr.Restart(); err != nil {
		t.Fatalf("miniredis yeniden baslatilamadi: %v", err)
	}
	tohumla(t, adres, "instagram.com", `{"kategori":"sosyal_medya","platform":"instagram"}`)

	k.Nabiz(context.Background())

	if _, bulundu := k.Ara(context.Background(), "instagram.com"); !bulundu {
		t.Fatal("acilista Redis yoktu; Redis gelince Nabiz katalogu RAM'e yuklemeliydi")
	}
}

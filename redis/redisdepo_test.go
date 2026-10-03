package redis

import (
	"context"
	"io"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
)

func miniredisSunucusu(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis baslatilamadi: %v", err)
	}
	t.Cleanup(mr.Close)
	return mr
}

// tohumla, test verisini gercek go-redis istemcisiyle yazar -- Ara() ile
// ayni yoldan gitsin.
func tohumla(t *testing.T, adres, alanAdi, deger string) {
	t.Helper()
	c := goredis.NewClient(&goredis.Options{Addr: adres})
	defer c.Close()
	if err := c.HSet(context.Background(), KatalogAnahtari, alanAdi, deger).Err(); err != nil {
		t.Fatalf("tohumlama basarisiz: %v", err)
	}
}

func TestAraKayitBulunur(t *testing.T) {
	mr := miniredisSunucusu(t)
	tohumla(t, mr.Addr(), "instagram.com",
		`{"kategori":"sosyal_medya","platform":"instagram"}`)

	istemci := Yeni(mr.Addr())
	kayit, bulundu := istemci.Ara(context.Background(), "instagram.com")

	if !bulundu {
		t.Fatal("kayit bulunmali, bulunamadi=false bekleniyordu ama true/false ters cikti")
	}
	if kayit.Kategori != "sosyal_medya" || kayit.Platform != "instagram" {
		t.Fatalf("beklenmeyen kayit: %+v", kayit)
	}
}

func TestAraKayitYoksaBulunamadiDoner(t *testing.T) {
	mr := miniredisSunucusu(t)

	istemci := Yeni(mr.Addr())
	_, bulundu := istemci.Ara(context.Background(), "olmayan-domain.com")

	if bulundu {
		t.Fatal("kayit olmamali ama bulundu=true dondu")
	}
}

func TestAraBozukJSONFailOpen(t *testing.T) {
	mr := miniredisSunucusu(t)
	tohumla(t, mr.Addr(), "bozuk.com", "{ gecerli olmayan json")

	istemci := Yeni(mr.Addr())
	_, bulundu := istemci.Ara(context.Background(), "bozuk.com")

	if bulundu {
		t.Fatal("bozuk json icin bulundu=false donmeli")
	}
}

func TestAraRedisErisilemezFailOpenVeHizli(t *testing.T) {
	istemci := Yeni("127.0.0.1:1") // bu portta hicbir sey dinlemiyor

	ctx, iptal := context.WithTimeout(context.Background(), 2*time.Second)
	defer iptal()

	basla := time.Now()
	_, bulundu := istemci.Ara(ctx, "instagram.com")
	sure := time.Since(basla)

	if bulundu {
		t.Fatal("erisilemeyen redis icin bulundu=false donmeli")
	}
	if sure > time.Second {
		t.Fatalf("fail-open cok yavas: %v (kisa zaman asimi bekleniyordu)", sure)
	}
}

func TestAraNilClientPanikAtmaz(t *testing.T) {
	var istemci *Client
	_, bulundu := istemci.Ara(context.Background(), "instagram.com")
	if bulundu {
		t.Fatal("nil client icin bulundu=false donmeli")
	}
}

// --------------------------------------------------------------------
// KaydiYaz / SonKayitlar
// --------------------------------------------------------------------

func ornekKayit(alan string) CanliKayit {
	return CanliKayit{
		Zaman:    time.Date(2026, 9, 16, 14, 30, 0, 0, time.UTC),
		Cihaz:    "10.38.0.5",
		Tip:      "A",
		Alan:     alan,
		Kategori: "sosyal_medya",
		Platform: "instagram",
		Sonuc:    "NOERROR",
		Ipler:    []string{"157.240.221.174"},
	}
}

func TestKaydiYazSonKayitlarDaGeriGelir(t *testing.T) {
	mr := miniredisSunucusu(t)
	istemci := Yeni(mr.Addr())

	istemci.KaydiYaz(context.Background(), ornekKayit("instagram.com"))

	kayitlar, tamam := istemci.SonKayitlar(context.Background(), 10)
	if !tamam {
		t.Fatal("tamam=true bekleniyordu")
	}
	if len(kayitlar) != 1 {
		t.Fatalf("1 kayit bekleniyordu, gelen: %d", len(kayitlar))
	}
	if kayitlar[0].Alan != "instagram.com" || kayitlar[0].Kategori != "sosyal_medya" ||
		kayitlar[0].Platform != "instagram" ||
		kayitlar[0].Sonuc != "NOERROR" || kayitlar[0].Tip != "A" {
		t.Fatalf("beklenmeyen kayit: %+v", kayitlar[0])
	}
	if len(kayitlar[0].Ipler) != 1 || kayitlar[0].Ipler[0] != "157.240.221.174" {
		t.Fatalf("beklenmeyen ipler: %+v", kayitlar[0].Ipler)
	}
}

// Katalogda kayit yoksa Kategori/Platform bos kalmali, uydurma deger konmamali.
func TestKaydiYazBosKategoriPlatformJSONdaBosKalir(t *testing.T) {
	mr := miniredisSunucusu(t)
	istemci := Yeni(mr.Addr())

	k := ornekKayit("bilinmeyen.example")
	k.Kategori = ""
	k.Platform = ""
	istemci.KaydiYaz(context.Background(), k)

	kayitlar, tamam := istemci.SonKayitlar(context.Background(), 10)
	if !tamam || len(kayitlar) != 1 {
		t.Fatalf("1 kayit bekleniyordu: tamam=%v kayitlar=%+v", tamam, kayitlar)
	}
	if kayitlar[0].Kategori != "" || kayitlar[0].Platform != "" {
		t.Fatalf("kategori/platform bos kalmali, gelen: %+v", kayitlar[0])
	}
}

func TestSonKayitlarEnYeniEnBastaGelir(t *testing.T) {
	mr := miniredisSunucusu(t)
	istemci := Yeni(mr.Addr())

	istemci.KaydiYaz(context.Background(), ornekKayit("birinci.com"))
	istemci.KaydiYaz(context.Background(), ornekKayit("ikinci.com"))
	istemci.KaydiYaz(context.Background(), ornekKayit("ucuncu.com"))

	kayitlar, tamam := istemci.SonKayitlar(context.Background(), 10)
	if !tamam {
		t.Fatal("tamam=true bekleniyordu")
	}
	istenen := []string{"ucuncu.com", "ikinci.com", "birinci.com"}
	if len(kayitlar) != len(istenen) {
		t.Fatalf("%d kayit bekleniyordu, gelen: %d", len(istenen), len(kayitlar))
	}
	for i, alan := range istenen {
		if kayitlar[i].Alan != alan {
			t.Fatalf("sira[%d] = %q, beklenen %q", i, kayitlar[i].Alan, alan)
		}
	}
}

func TestSonKayitlarKapasiteSinirli(t *testing.T) {
	mr := miniredisSunucusu(t)
	istemci := Yeni(mr.Addr())

	toplam := canliKapasite + 5
	for i := 0; i < toplam; i++ {
		istemci.KaydiYaz(context.Background(), ornekKayit(strconv.Itoa(i)))
	}

	kayitlar, tamam := istemci.SonKayitlar(context.Background(), canliKapasite+50)
	if !tamam {
		t.Fatal("tamam=true bekleniyordu")
	}
	if len(kayitlar) != canliKapasite {
		t.Fatalf("liste %d ile sinirli olmali, gelen: %d", canliKapasite, len(kayitlar))
	}
	// LTRIM eskileri silmeli, yenileri degil.
	if kayitlar[0].Alan != strconv.Itoa(toplam-1) {
		t.Fatalf("en yeni kayit basta olmali, gelen: %q", kayitlar[0].Alan)
	}
}

func TestSonKayitlarBozukKayitAtlanir(t *testing.T) {
	mr := miniredisSunucusu(t)
	istemci := Yeni(mr.Addr())

	istemci.KaydiYaz(context.Background(), ornekKayit("gecerli.com"))
	// Bozuk deger KaydiYaz atlanarak elle eklenir.
	goredisIstemci := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	defer goredisIstemci.Close()
	if err := goredisIstemci.LPush(context.Background(), CanliAnahtari, "{ gecerli olmayan json").Err(); err != nil {
		t.Fatalf("bozuk kayit eklenemedi: %v", err)
	}

	kayitlar, tamam := istemci.SonKayitlar(context.Background(), 10)
	if !tamam {
		t.Fatal("tamam=true bekleniyordu (bozuk kayit atlanmali, hepsi basarisiz olmamali)")
	}
	if len(kayitlar) != 1 || kayitlar[0].Alan != "gecerli.com" {
		t.Fatalf("yalnizca gecerli kayit donmeli, gelen: %+v", kayitlar)
	}
}

func TestSonKayitlarRedisErisilemezFailOpen(t *testing.T) {
	istemci := Yeni("127.0.0.1:1")

	ctx, iptal := context.WithTimeout(context.Background(), 2*time.Second)
	defer iptal()

	basla := time.Now()
	kayitlar, tamam := istemci.SonKayitlar(ctx, 10)
	sure := time.Since(basla)

	if tamam {
		t.Fatal("erisilemeyen redis icin tamam=false donmeli")
	}
	if kayitlar != nil {
		t.Fatalf("erisilemeyen redis icin kayitlar nil donmeli, gelen: %+v", kayitlar)
	}
	if sure > time.Second {
		t.Fatalf("fail-open cok yavas: %v", sure)
	}
}

func TestSonKayitlarNilClientPanikAtmaz(t *testing.T) {
	var istemci *Client
	kayitlar, tamam := istemci.SonKayitlar(context.Background(), 10)
	if tamam || kayitlar != nil {
		t.Fatalf("nil client icin tamam=false, kayitlar=nil donmeli, gelen: tamam=%v kayitlar=%+v", tamam, kayitlar)
	}
}

func TestKaydiYazNilClientPanikAtmaz(t *testing.T) {
	var istemci *Client
	istemci.KaydiYaz(context.Background(), ornekKayit("instagram.com")) // panik atmamali
}

func TestKaydiYazRedisErisilemezPanikAtmazVeHizli(t *testing.T) {
	istemci := Yeni("127.0.0.1:1")

	ctx, iptal := context.WithTimeout(context.Background(), 2*time.Second)
	defer iptal()

	basla := time.Now()
	istemci.KaydiYaz(ctx, ornekKayit("instagram.com")) // panik atmamali
	sure := time.Since(basla)

	if sure > time.Second {
		t.Fatalf("fail-open cok yavas: %v", sure)
	}
}

// --------------------------------------------------------------------
// Temizle
// --------------------------------------------------------------------

func TestTemizleListeyiBosaltir(t *testing.T) {
	mr := miniredisSunucusu(t)
	istemci := Yeni(mr.Addr())
	istemci.KaydiYaz(context.Background(), ornekKayit("instagram.com"))

	basarili := istemci.Temizle(context.Background())
	if !basarili {
		t.Fatal("basarili=true bekleniyordu")
	}

	kayitlar, tamam := istemci.SonKayitlar(context.Background(), 10)
	if !tamam {
		t.Fatal("tamam=true bekleniyordu")
	}
	if len(kayitlar) != 0 {
		t.Fatalf("liste bos olmali, gelen: %+v", kayitlar)
	}
}

func TestTemizleRedisErisilemezFailOpen(t *testing.T) {
	istemci := Yeni("127.0.0.1:1")

	ctx, iptal := context.WithTimeout(context.Background(), 2*time.Second)
	defer iptal()

	basla := time.Now()
	basarili := istemci.Temizle(ctx)
	sure := time.Since(basla)

	if basarili {
		t.Fatal("erisilemeyen redis icin basarili=false donmeli")
	}
	if sure > time.Second {
		t.Fatalf("fail-open cok yavas: %v", sure)
	}
}

func TestTemizleNilClientPanikAtmaz(t *testing.T) {
	var istemci *Client
	if istemci.Temizle(context.Background()) {
		t.Fatal("nil client icin basarili=false donmeli")
	}
}

// --------------------------------------------------------------------
// TumKatalog
// --------------------------------------------------------------------

func TestTumKatalogTumGirdileriDoner(t *testing.T) {
	mr := miniredisSunucusu(t)
	tohumla(t, mr.Addr(), "instagram.com", `{"kategori":"sosyal_medya","platform":"instagram"}`)
	tohumla(t, mr.Addr(), "youtube.com", `{"kategori":"video","platform":"youtube"}`)

	istemci := Yeni(mr.Addr())
	girdiler, tamam := istemci.TumKatalog(context.Background())

	if !tamam {
		t.Fatal("tamam=true bekleniyordu")
	}
	if len(girdiler) != 2 {
		t.Fatalf("2 girdi bekleniyordu, gelen: %+v", girdiler)
	}
	bulunan := map[string]KatalogGirdi{}
	for _, g := range girdiler {
		bulunan[g.Alan] = g
	}
	if g, ok := bulunan["instagram.com"]; !ok || g.Kategori != "sosyal_medya" || g.Platform != "instagram" {
		t.Fatalf("instagram.com girdisi beklenmeyen: %+v (bulundu=%v)", g, ok)
	}
	if g, ok := bulunan["youtube.com"]; !ok || g.Kategori != "video" || g.Platform != "youtube" {
		t.Fatalf("youtube.com girdisi beklenmeyen: %+v (bulundu=%v)", g, ok)
	}
}

func TestTumKatalogBosKatalogBosDilimDoner(t *testing.T) {
	mr := miniredisSunucusu(t)
	istemci := Yeni(mr.Addr())

	girdiler, tamam := istemci.TumKatalog(context.Background())
	if !tamam {
		t.Fatal("tamam=true bekleniyordu")
	}
	if len(girdiler) != 0 {
		t.Fatalf("bos katalog icin bos dilim bekleniyordu, gelen: %+v", girdiler)
	}
}

func TestTumKatalogBozukKayitAtlanir(t *testing.T) {
	mr := miniredisSunucusu(t)
	tohumla(t, mr.Addr(), "gecerli.com", `{"kategori":"video","platform":"youtube"}`)
	tohumla(t, mr.Addr(), "bozuk.com", "{ gecerli olmayan json")

	istemci := Yeni(mr.Addr())
	girdiler, tamam := istemci.TumKatalog(context.Background())

	if !tamam {
		t.Fatal("tamam=true bekleniyordu (bozuk kayit atlanmali, hepsi basarisiz olmamali)")
	}
	if len(girdiler) != 1 || girdiler[0].Alan != "gecerli.com" {
		t.Fatalf("yalnizca gecerli girdi donmeli, gelen: %+v", girdiler)
	}
}

func TestTumKatalogRedisErisilemezFailOpen(t *testing.T) {
	istemci := Yeni("127.0.0.1:1")

	ctx, iptal := context.WithTimeout(context.Background(), 2*time.Second)
	defer iptal()

	basla := time.Now()
	girdiler, tamam := istemci.TumKatalog(ctx)
	sure := time.Since(basla)

	if tamam {
		t.Fatal("erisilemeyen redis icin tamam=false donmeli")
	}
	if girdiler != nil {
		t.Fatalf("erisilemeyen redis icin girdiler nil donmeli, gelen: %+v", girdiler)
	}
	if sure > time.Second {
		t.Fatalf("fail-open cok yavas: %v", sure)
	}
}

// yeniGecikmeliVekil, hedef'e giden bir TCP ara katmani acar; SUNUCUDAN
// GELEN yanit yonune (buyuk bir HGetAll cevabini taklit etmek icin)
// gecikme ekler, ISTEK yonu ANINDA gecer. Gercek bir buyuk katalogdaki
// (yuzbinlerce kayit) TEK HGetAll cevabinin TRANSFERININ kisaZamanAsimi
// (100ms) gibi kisa bir sureyi asabildigini -- gercek bir Redis'i
// yuzbinlerce kayitla doldurmadan -- DETERMINISTIK olarak kurar.
func yeniGecikmeliVekil(t *testing.T, hedef string, gecikme time.Duration) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("vekil dinleyicisi acilamadi: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				s, err := net.Dial("tcp", hedef)
				if err != nil {
					c.Close()
					return
				}
				go func() { io.Copy(s, c); s.Close() }() // istek yonu: aninda
				go func() {
					time.Sleep(gecikme) // yanit yonu: GECIKMELI
					io.Copy(c, s)
					c.Close()
				}()
			}()
		}
	}()
	return ln.Addr().String()
}

// TumKatalog'un KENDI zaman asimi (katalogZamanAsimi, 10s) var: DNS
// sicak yolunun kisaZamanAsimi'ni (100ms) asan ama yine de makul bir
// yanit suresi (300ms) BASARISIZ sayilmamali -- eskiden 100ms'yi asan
// buyuk katalog yanitlari sessizce "basarisiz" donuyordu (bulgu 2a-6).
func TestTumKatalogUzunZamanAsimi(t *testing.T) {
	mr := miniredisSunucusu(t)
	mr.HSet(KatalogAnahtari, "a.com", `{"kategori":"x","platform":"y"}`)

	vekilAdres := yeniGecikmeliVekil(t, mr.Addr(), 300*time.Millisecond)
	istemci := Yeni(vekilAdres)

	basla := time.Now()
	girdiler, tamam := istemci.TumKatalog(context.Background())
	gecenSure := time.Since(basla)

	if gecenSure < 300*time.Millisecond {
		t.Fatalf("test gecikmeyi gercekten yasamadi (sure=%v), kanit gecersiz", gecenSure)
	}
	if !tamam {
		t.Fatalf("300ms'de gelen bir yanit BASARILI sayilmaliydi (katalogZamanAsimi=%v)", katalogZamanAsimi)
	}
	if len(girdiler) != 1 || girdiler[0].Alan != "a.com" {
		t.Fatalf("girdiler = %+v, beklenen [a.com]", girdiler)
	}
}

func TestTumKatalogNilClientPanikAtmaz(t *testing.T) {
	var istemci *Client
	girdiler, tamam := istemci.TumKatalog(context.Background())
	if tamam || girdiler != nil {
		t.Fatalf("nil client icin tamam=false, girdiler=nil donmeli, gelen: tamam=%v girdiler=%+v", tamam, girdiler)
	}
}

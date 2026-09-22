package redis

import (
	"context"
	"testing"
)

func TestKatalogAraTamEslesme(t *testing.T) {
	k := YeniKatalog([]KatalogGirdi{
		{Alan: "instagram.com", Kategori: "sosyal_medya", Platform: "instagram"},
	})
	kayit, bulundu := k.Ara("instagram.com")
	if !bulundu {
		t.Fatal("kayit bulunmali")
	}
	if kayit.Kategori != "sosyal_medya" || kayit.Platform != "instagram" {
		t.Fatalf("beklenmeyen kayit: %+v", kayit)
	}
}

// Ata yurusu: cdn.instagram.com -> instagram.com bulunmali (§0.4'un asil
// duzelttigi tam-eslesme sorunu).
func TestKatalogAraAtaYurusu(t *testing.T) {
	k := YeniKatalog([]KatalogGirdi{
		{Alan: "instagram.com", Kategori: "sosyal_medya", Platform: "instagram"},
	})
	kayit, bulundu := k.Ara("cdn.instagram.com")
	if !bulundu {
		t.Fatal("cdn.instagram.com, instagram.com ustunden bulunmali")
	}
	if kayit.Platform != "instagram" {
		t.Fatalf("beklenmeyen kayit: %+v", kayit)
	}
}

// Etiket siniri korunmali: notinstagram.com, instagram.com'un ata
// zincirinde DEGIL.
func TestKatalogAraEtiketSiniriniKorur(t *testing.T) {
	k := YeniKatalog([]KatalogGirdi{
		{Alan: "instagram.com", Kategori: "sosyal_medya", Platform: "instagram"},
	})
	_, bulundu := k.Ara("notinstagram.com")
	if bulundu {
		t.Fatal("notinstagram.com bulunmamali (etiket siniri)")
	}
}

func TestKatalogAraBulunamayanBosDoner(t *testing.T) {
	k := YeniKatalog(nil)
	_, bulundu := k.Ara("hicbir-yerde-yok.com")
	if bulundu {
		t.Fatal("bos katalogda hicbir sey bulunmamali")
	}
}

func TestKatalogAraNilKatalogPanikAtmaz(t *testing.T) {
	var k *Katalog
	_, bulundu := k.Ara("instagram.com")
	if bulundu {
		t.Fatal("nil katalogda bulundu=false donmeli")
	}
}

// --------------------------------------------------------------------
// katalogaYaz / katalogSurumu -- write-through emniyet agi (§0.4)
// --------------------------------------------------------------------

func TestKatalogaYazSurumuArtirir(t *testing.T) {
	mr := miniredisSunucusu(t)
	istemci := Yeni(mr.Addr())

	ilk, err := istemci.katalogSurumu(context.Background())
	if err != nil {
		t.Fatalf("katalogSurumu: %v", err)
	}
	if ilk != 0 {
		t.Fatalf("ilk surum 0 olmali (anahtar hic yok), gelen: %d", ilk)
	}

	if err := istemci.katalogaYaz(context.Background(), "instagram.com",
		Kayit{Kategori: "sosyal_medya", Platform: "instagram"}); err != nil {
		t.Fatalf("katalogaYaz: %v", err)
	}

	yeni, err := istemci.katalogSurumu(context.Background())
	if err != nil {
		t.Fatalf("katalogSurumu: %v", err)
	}
	if yeni != ilk+1 {
		t.Fatalf("surum artmali: ilk=%d yeni=%d", ilk, yeni)
	}

	// Yazilan kayit gercekten dns_veritabani'nda -- TumKatalog ile dogrula.
	girdiler, tamam := istemci.TumKatalog(context.Background())
	if !tamam || len(girdiler) != 1 || girdiler[0].Alan != "instagram.com" {
		t.Fatalf("katalogaYaz gercekten HSET yapmali, gelen: tamam=%v girdiler=%+v", tamam, girdiler)
	}
}

func TestKatalogaYazRedisErisilemezHataDoner(t *testing.T) {
	istemci := Yeni("127.0.0.1:1")
	err := istemci.katalogaYaz(context.Background(), "instagram.com", Kayit{})
	if err == nil {
		t.Fatal("erisilemeyen redis icin hata bekleniyordu")
	}
}

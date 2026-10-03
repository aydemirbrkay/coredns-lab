package redis

import (
	"context"
	"testing"
)

func TestProfilJSONYokkenBulunamadiDoner(t *testing.T) {
	mr := miniredisSunucusu(t)
	istemci := Yeni(mr.Addr())

	_, tamam, err := istemci.ProfilJSON(context.Background())
	if tamam {
		t.Fatal("hic profil yazilmamisken tamam=false olmali")
	}
	if err != nil {
		t.Fatalf("hic profil yazilmamis olmak hata DEGILDIR, gelen: %v", err)
	}
}

func TestProfilJSONYazVeOku(t *testing.T) {
	mr := miniredisSunucusu(t)
	istemci := Yeni(mr.Addr())

	govde := []byte(`{"ad":"varsayilan","yonlendirmeler":[],"kurallar":[]}`)
	if err := istemci.ProfilJSONYaz(context.Background(), govde); err != nil {
		t.Fatalf("ProfilJSONYaz: %v", err)
	}

	okunan, tamam, err := istemci.ProfilJSON(context.Background())
	if !tamam || err != nil {
		t.Fatalf("yazilan profil okunabilmeli, tamam=%v err=%v", tamam, err)
	}
	if string(okunan) != string(govde) {
		t.Fatalf("okunan = %q, beklenen %q", okunan, govde)
	}
}

func TestProfilJSONYazUzerineYazar(t *testing.T) {
	mr := miniredisSunucusu(t)
	istemci := Yeni(mr.Addr())

	istemci.ProfilJSONYaz(context.Background(), []byte(`{"ad":"eski"}`))
	istemci.ProfilJSONYaz(context.Background(), []byte(`{"ad":"yeni"}`))

	okunan, _, _ := istemci.ProfilJSON(context.Background())
	if string(okunan) != `{"ad":"yeni"}` {
		t.Fatalf("okunan = %q, beklenen en son yazilan", okunan)
	}
}

// Redis'e ERISILEMEZSE (baglanti reddedildi/zaman asimi) bu "profil
// yok" ile KARISTIRILMAZ: err non-nil doner. Inceleme bulgusu: eskiden
// ikisi ayni (nil,false) ile donuyordu, kaydet() da bu hatayi "bos
// profil" sayip Redis'e BOS profil yaziyordu (bulgu Ö1/1a-2/1c-1/2a-1).
func TestProfilJSONRedisHatasiniAyirir(t *testing.T) {
	istemci := Yeni("127.0.0.1:1")
	_, tamam, err := istemci.ProfilJSON(context.Background())
	if tamam {
		t.Fatal("erisilemeyen redis icin tamam=false donmeli")
	}
	if err == nil {
		t.Fatal("erisilemeyen redis icin err NON-NIL donmeli (anahtar yok ile karistirilmamali)")
	}

	mr := miniredisSunucusu(t)
	bosIstemci := Yeni(mr.Addr())
	_, tamam, err = bosIstemci.ProfilJSON(context.Background())
	if tamam {
		t.Fatal("hic yazilmamis anahtar icin tamam=false olmali")
	}
	if err != nil {
		t.Fatalf("hic yazilmamis anahtar HATA degildir, gelen: %v", err)
	}
}

func TestProfilJSONYazRedisErisilemezHataDoner(t *testing.T) {
	istemci := Yeni("127.0.0.1:1")
	if err := istemci.ProfilJSONYaz(context.Background(), []byte(`{}`)); err == nil {
		t.Fatal("erisilemeyen redis icin hata bekleniyordu")
	}
}

func TestProfilJSONNilClientPanikAtmaz(t *testing.T) {
	var istemci *Client
	if _, tamam, err := istemci.ProfilJSON(context.Background()); tamam || err == nil {
		t.Fatalf("nil client icin tamam=false VE err non-nil donmeli, gelen tamam=%v err=%v", tamam, err)
	}
	if err := istemci.ProfilJSONYaz(context.Background(), []byte(`{}`)); err == nil {
		t.Fatal("nil client icin hata donmeli")
	}
}

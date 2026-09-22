package redis

import (
	"context"
	"testing"
)

func TestProfilJSONYokkenBulunamadiDoner(t *testing.T) {
	mr := miniredisSunucusu(t)
	istemci := Yeni(mr.Addr())

	_, tamam := istemci.ProfilJSON(context.Background())
	if tamam {
		t.Fatal("hic profil yazilmamisken tamam=false olmali")
	}
}

func TestProfilJSONYazVeOku(t *testing.T) {
	mr := miniredisSunucusu(t)
	istemci := Yeni(mr.Addr())

	govde := []byte(`{"ad":"varsayilan","yonlendirmeler":[],"kurallar":[]}`)
	if err := istemci.ProfilJSONYaz(context.Background(), govde); err != nil {
		t.Fatalf("ProfilJSONYaz: %v", err)
	}

	okunan, tamam := istemci.ProfilJSON(context.Background())
	if !tamam {
		t.Fatal("yazilan profil okunabilmeli")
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

	okunan, _ := istemci.ProfilJSON(context.Background())
	if string(okunan) != `{"ad":"yeni"}` {
		t.Fatalf("okunan = %q, beklenen en son yazilan", okunan)
	}
}

func TestProfilJSONRedisErisilemezFailOpen(t *testing.T) {
	istemci := Yeni("127.0.0.1:1")
	_, tamam := istemci.ProfilJSON(context.Background())
	if tamam {
		t.Fatal("erisilemeyen redis icin tamam=false donmeli")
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
	if _, tamam := istemci.ProfilJSON(context.Background()); tamam {
		t.Fatal("nil client icin tamam=false donmeli")
	}
	if err := istemci.ProfilJSONYaz(context.Background(), []byte(`{}`)); err == nil {
		t.Fatal("nil client icin hata donmeli")
	}
}

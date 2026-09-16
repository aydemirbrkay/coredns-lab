package redis

import (
	"context"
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

// tohumla, test verisini miniredis'in kendi Go API'sine bagimli kalmadan,
// GERCEK go-redis istemcisiyle (RESP protokolu uzerinden) yazar --
// boylece Ara() ile ayni yoldan dogrulanmis olur.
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
		`{"kategori":"sosyal_medya","platform":"instagram","aksiyon":"block"}`)

	istemci := Yeni(mr.Addr())
	kayit, bulundu := istemci.Ara(context.Background(), "instagram.com")

	if !bulundu {
		t.Fatal("kayit bulunmali, bulunamadi=false bekleniyordu ama true/false ters cikti")
	}
	if kayit.Kategori != "sosyal_medya" || kayit.Platform != "instagram" || kayit.Aksiyon != "block" {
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

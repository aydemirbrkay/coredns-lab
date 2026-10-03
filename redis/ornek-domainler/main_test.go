package main

import (
	"bytes"
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"

	"github.com/aydemirbrkay/coredns-lab/redis"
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

// dns:katalog:surum HICBIR YAZMA olmadan 0 (yok) kalir; ilk senkronEt
// cagrisinda BIR KEZ artmali -- RAM kataloglari bu sayaca bakarak
// kendini yeniliyor (spec §0.4 "emniyet agi"); eskiden bu arac sayaci
// hic artirmiyordu (bulgu 2a-2).
func TestTohumlamaSurumuArtirir(t *testing.T) {
	mr := miniredisSunucusu(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	defer rdb.Close()
	ctx := context.Background()

	if err := senkronEt(ctx, rdb, map[string]string{
		"a.com": `{"kategori":"x","platform":"y"}`,
	}, &bytes.Buffer{}); err != nil {
		t.Fatalf("senkronEt: %v", err)
	}
	ilkSurum, err := mr.Get(redis.KatalogSurumAnahtari)
	if err != nil {
		t.Fatalf("Get surum: %v", err)
	}
	if ilkSurum != "1" {
		t.Fatalf("ilk senkrondan sonra surum = %q, beklenen \"1\"", ilkSurum)
	}

	// Ikinci senkron (farkli bir alan ekleyip birini silerek) surumu
	// TEKRAR artirmali.
	if err := senkronEt(ctx, rdb, map[string]string{
		"b.com": `{"kategori":"x","platform":"y"}`,
	}, &bytes.Buffer{}); err != nil {
		t.Fatalf("ikinci senkronEt: %v", err)
	}
	surum, err := mr.Get(redis.KatalogSurumAnahtari)
	if err != nil {
		t.Fatalf("Get surum: %v", err)
	}
	if surum != "2" {
		t.Fatalf("ikinci senkrondan sonra surum = %q, beklenen \"2\"", surum)
	}

	// Katalogun KENDISI de dogru guncellenmis olmali: a.com silinmis,
	// b.com eklenmis olmali.
	if mr.HGet(redis.KatalogAnahtari, "a.com") != "" {
		t.Fatal("a.com silinmis olmaliydi")
	}
	if mr.HGet(redis.KatalogAnahtari, "b.com") == "" {
		t.Fatal("b.com yazilmis olmaliydi")
	}
}

// domainler ve Redis'teki katalog ikisi de BOSSA (silinecek/yazilacak
// hicbir sey yok) surum HIC artirilmamali -- bos bir pipeline'i
// calistirip gereksiz bir "degisti" sinyali uretmek RAM kataloglarini
// bosuna yeniden kurdururdu.
func TestTohumlamaIkisiDeBoskenSurumArtirilmaz(t *testing.T) {
	mr := miniredisSunucusu(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	defer rdb.Close()

	if err := senkronEt(context.Background(), rdb, map[string]string{}, &bytes.Buffer{}); err != nil {
		t.Fatalf("senkronEt: %v", err)
	}
	if mr.Exists(redis.KatalogSurumAnahtari) {
		t.Fatal("hicbir degisiklik yapilmadiysa surum anahtari hic olusmamali")
	}
}

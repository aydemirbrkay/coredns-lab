package main

import (
	"context"
	"fmt"
	"os"

	goredis "github.com/redis/go-redis/v9"

	"github.com/aydemirbrkay/coredns-lab/redis"
)

// Domainler, alan adı (key) -> katalog kaydı (JSON değer) eşlemesi.
var Domainler = map[string]string{
	"instagram.com":         `{"kategori":"sosyal_medya","platform":"instagram"}`,
	"youtube.com":           `{"kategori":"video","platform":"youtube"}`,
	"tiktok.com":            `{"kategori":"sosyal_medya","platform":"tiktok"}`,
	"twitter.com":           `{"kategori":"sosyal_medya","platform":"twitter"}`,
	"netflix.com":           `{"kategori":"video","platform":"netflix"}`,
	"facebook.com":          `{"kategori":"sosyal_medya","platform":"facebook"}`,
	"api.twitter.com":       `{"kategori":"sosyal_medya","platform":"twitter"}`,
	"i.instagram.com":       `{"kategori":"sosyal_medya","platform":"instagram"}`,
	"www.instagram.com":     `{"kategori":"sosyal_medya","platform":"instagram"}`,
	"gateway.instagram.com": `{"kategori":"sosyal_medya","platform":"instagram"}`,
}

// açıklama eklenebilir kullanıcı engeli mi yoksa usomdan kaynaklı oltalama sitesi mi
// bet sitesi mi olduğundan dolayı engellendi söylenebilir

// hangi ülkeden dönüyor ip bu olabilir

// main, Domainler'i Redis katalogunda birebir yansitir: fazlalik alanlari
// siler, sonra hepsini yazar.
func main() {
	rdb := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:6379"})
	defer rdb.Close()

	ctx := context.Background()

	// HSet map'ten cikarilan alanlari silmez; yetim kalmasinlar diye once
	// katalogdaki fazlalik alanlari temizle.
	mevcutAlanlar, err := rdb.HKeys(ctx, redis.KatalogAnahtari).Result()
	if err != nil {
		fmt.Fprintf(os.Stderr, "hata (HKeys): %v\n", err)
		os.Exit(1)
	}
	for _, alan := range mevcutAlanlar {
		if _, varMi := Domainler[alan]; varMi {
			continue
		}
		if err := rdb.HDel(ctx, redis.KatalogAnahtari, alan).Err(); err != nil {
			fmt.Fprintf(os.Stderr, "hata (HDel %s): %v\n", alan, err)
			os.Exit(1)
		}
		fmt.Printf("silindi: %s\n", alan)
	}

	for alan, deger := range Domainler {
		if err := rdb.HSet(ctx, redis.KatalogAnahtari, alan, deger).Err(); err != nil {
			fmt.Fprintf(os.Stderr, "hata (%s): %v\n", alan, err)
			os.Exit(1)
		}
		fmt.Printf("yazildi: %s\n", alan)
	}
}

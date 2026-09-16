// Komut gecici-tohum, dns:rules hash'ine 10 örnek domain yazar --
// gözlem dilimini elle test etmek için. RedisInsight/redis-cli
// KULLANMADAN, projenin zaten bağımlı olduğu go-redis ile yazar.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/redis/go-redis/v9"

	"github.com/aydemirbrkay/coredns-lab/internal/redisdepo"
)

var kayitlar = map[string]string{
	"instagram.com":    `{"kategori":"sosyal_medya","platform":"instagram","aksiyon":"block"}`,
	"youtube.com":      `{"kategori":"video","platform":"youtube","aksiyon":"allow"}`,
	"tiktok.com":       `{"kategori":"sosyal_medya","platform":"tiktok","aksiyon":"block"}`,
	"twitter.com":      `{"kategori":"sosyal_medya","platform":"twitter","aksiyon":"watch"}`,
	"netflix.com":      `{"kategori":"video","platform":"netflix","aksiyon":"allow"}`,
	"facebook.com":     `{"kategori":"sosyal_medya","platform":"facebook","aksiyon":"block"}`,
	"steampowered.com": `{"kategori":"oyun","platform":"steam","aksiyon":"allow"}`,
	"bet365.com":       `{"kategori":"kumar","platform":"bet365","aksiyon":"block"}`,
	"spotify.com":      `{"kategori":"muzik","platform":"spotify","aksiyon":"allow"}`,
	"reddit.com":       `{"kategori":"forum","platform":"reddit","aksiyon":"watch"}`,
}

func main() {
	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	defer rdb.Close()

	ctx := context.Background()
	for alan, deger := range kayitlar {
		if err := rdb.HSet(ctx, redisdepo.KatalogAnahtari, alan, deger).Err(); err != nil {
			fmt.Fprintf(os.Stderr, "hata (%s): %v\n", alan, err)
			os.Exit(1)
		}
		fmt.Printf("yazildi: %s\n", alan)
	}
}

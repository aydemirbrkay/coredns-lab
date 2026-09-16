// Komut ornek-domainler, dns:rules hash'ine gözlem/test için örnek domain
// kayıtları yazar (bkz. docs/superpowers/specs/2026-09-16-redis-katalog-gozlem-design.md).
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
	rdb := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:6379"})
	defer rdb.Close()

	ctx := context.Background()
	for alan, deger := range Domainler {
		if err := rdb.HSet(ctx, redis.KatalogAnahtari, alan, deger).Err(); err != nil {
			fmt.Fprintf(os.Stderr, "hata (%s): %v\n", alan, err)
			os.Exit(1)
		}
		fmt.Printf("yazildi: %s\n", alan)
	}
}

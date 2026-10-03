package main

import (
	"context"
	"fmt"
	"io"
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

func main() {
	rdb := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:6379"})
	defer rdb.Close()

	if err := senkronEt(context.Background(), rdb, Domainler, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "hata: %v\n", err)
		os.Exit(1)
	}
}

// senkronEt, domainler'i Redis katalogunda birebir yansitir: fazlalik
// alanlari siler, sonra hepsini yazar. Degisiklikler TEK bir
// pipeline'da gonderilir ve -- herhangi bir HDel/HSet varsa -- AYNI
// pipeline icinde dns:katalog:surum BIR KEZ artirilir.
//
// NEDEN: RAM'deki katalog onbellegi (redis.KatalogOnbellek.Nabiz) bu
// sayacin DEGISIP DEGISMEDIGINE bakarak kendini yeniliyor -- bu, API
// DISINDAN (bu araç gibi) yapilan yazmalarin da CoreDNS'i yeniden
// baslatmadan RAM'e yansimasini saglayan "emniyet agi" (spec §0.4).
// Eskiden bu araç sayaci HIC artirmiyordu: yaptigi degisiklikler
// CoreDNS acikken hic gorulmuyordu (bulgu 2a-2).
func senkronEt(ctx context.Context, rdb *goredis.Client, domainler map[string]string, gunluk io.Writer) error {
	mevcutAlanlar, err := rdb.HKeys(ctx, redis.KatalogAnahtari).Result()
	if err != nil {
		return fmt.Errorf("HKeys: %w", err)
	}

	pipe := rdb.TxPipeline()
	degisiklikVar := false

	// HSet map'ten cikarilan alanlari silmez; yetim kalmasinlar diye once
	// katalogdaki fazlalik alanlari temizle.
	for _, alan := range mevcutAlanlar {
		if _, varMi := domainler[alan]; varMi {
			continue
		}
		pipe.HDel(ctx, redis.KatalogAnahtari, alan)
		fmt.Fprintf(gunluk, "silindi: %s\n", alan)
		degisiklikVar = true
	}

	for alan, deger := range domainler {
		pipe.HSet(ctx, redis.KatalogAnahtari, alan, deger)
		fmt.Fprintf(gunluk, "yazildi: %s\n", alan)
		degisiklikVar = true
	}

	if !degisiklikVar {
		return nil
	}
	pipe.Incr(ctx, redis.KatalogSurumAnahtari)
	_, err = pipe.Exec(ctx)
	return err
}

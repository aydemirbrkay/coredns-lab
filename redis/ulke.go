package redis

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

// Ogrenilmis domain->ulke haritasi (spec GeoIP S2.7). KARAR YOLUNDA
// OKUNMAZ; yalnizca panelin "Ulke dagilimi" karti icin.
const (
	// AlanUlkeAnahtari: Hash, alan adi -> "DE,US" (son gorulen).
	AlanUlkeAnahtari = "dns:alan_ulke"
	// UlkelerAnahtari: Set, gorulmus ulke kodlari.
	UlkelerAnahtari = "dns:ulkeler"
	// ulkeAnahtarOneki + KOD: Sorted set, uye = alan adi, skor = son
	// gorulme (Unix sn).
	ulkeAnahtarOneki = "dns:ulke:"

	// AlanUlkeZamanAnahtari: Sorted set, uye = alan adi, skor = o alanin
	// AlanUlkeAnahtari'ndaki (dns:alan_ulke HASH) son GORULME zamani
	// (Unix sn). dns:alan_ulke'nin KENDISI hic budanmiyordu -- bu zset,
	// hangi alanin ESKI oldugunu bilmenin tek yolu (bulgu Ö9).
	AlanUlkeZamanAnahtari = "dns:alan_ulke:zaman"

	// UlkePenceresi, dagilimin kapsadigi sure.
	UlkePenceresi = 7 * 24 * time.Hour

	budamaAraligi     = 10 * time.Minute
	ulkeAlanlariAzami = 500
)

// alanUlkeAzami, dns:alan_ulke'nin tasiyabilecegi en fazla alan adi --
// pencere disina dusmemis olsa bile. Acik olmayan bir ag arayuzunde
// (bind Wi-Fi, acl yok) HERHANGI bir istemci rastgele alan adlari
// sorgulayip haritayi doldurabilir (bulgu Ö9); asilirsa EN ESKI
// alanlar silinir. var: testler 100k'yi beklemeden sinamak icin
// kucultebilsin diye (const degil).
var alanUlkeAzami int64 = 100_000

// UlkeSayisi, /api/ulkeler'in bir satiri.
type UlkeSayisi struct {
	Ulke       string `json:"ulke"`
	AlanSayisi int64  `json:"alan_sayisi"`
}

// UlkeOkuyucu, ogrenilmis haritayi okuyan tur (webpanel).
type UlkeOkuyucu interface {
	UlkeDagilimi(ctx context.Context) ([]UlkeSayisi, bool)
	UlkeAlanlari(ctx context.Context, kod string, n int) ([]string, bool)
	AlanUlkeleri(ctx context.Context, alan string) ([]string, bool)
}

var _ UlkeOkuyucu = (*Client)(nil)

// ulkeYazimlari, KaydiYaz'in pipeline'ina harita yazimlarini ekler: ek
// round-trip YOK. Budama burada DEGIL, arka planda (spec GeoIP S5 not 2).
func ulkeYazimlari(ctx context.Context, pipe goredis.Pipeliner, kayit CanliKayit) {
	if kayit.Ulke == "" {
		return
	}
	skor := float64(kayit.Zaman.Unix())
	pipe.HSet(ctx, AlanUlkeAnahtari, kayit.Alan, kayit.Ulke)
	pipe.ZAdd(ctx, AlanUlkeZamanAnahtari, goredis.Z{Score: skor, Member: kayit.Alan})
	for _, kod := range strings.Split(kayit.Ulke, ",") {
		pipe.ZAdd(ctx, ulkeAnahtarOneki+kod, goredis.Z{Score: skor, Member: kayit.Alan})
		pipe.SAdd(ctx, UlkelerAnahtari, kod)
	}
}

// pencereAlti, pencerenin alt siniri (Unix sn, dizgi).
func pencereAlti(simdi time.Time) string {
	return strconv.FormatInt(simdi.Add(-UlkePenceresi).Unix(), 10)
}

// UlkeDagilimi, son 7 gunde her ulkeye cozulen farkli alan adi sayisi;
// sayiya gore azalan, esitlikte koda gore.
func (c *Client) UlkeDagilimi(ctx context.Context) ([]UlkeSayisi, bool) {
	if c == nil || c.rdb == nil {
		return nil, false
	}
	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	kodlar, err := c.rdb.SMembers(ctx, UlkelerAnahtari).Result()
	if err != nil {
		return nil, false
	}
	alt := pencereAlti(time.Now())
	pipe := c.rdb.Pipeline()
	sayilar := make([]*goredis.IntCmd, len(kodlar))
	for i, kod := range kodlar {
		sayilar[i] = pipe.ZCount(ctx, ulkeAnahtarOneki+kod, alt, "+inf")
	}
	if len(kodlar) > 0 {
		if _, err := pipe.Exec(ctx); err != nil {
			return nil, false
		}
	}

	sonuc := make([]UlkeSayisi, 0, len(kodlar))
	for i, kod := range kodlar {
		if n := sayilar[i].Val(); n > 0 {
			sonuc = append(sonuc, UlkeSayisi{Ulke: kod, AlanSayisi: n})
		}
	}
	slices.SortFunc(sonuc, func(a, b UlkeSayisi) int {
		if a.AlanSayisi != b.AlanSayisi {
			return cmp.Compare(b.AlanSayisi, a.AlanSayisi)
		}
		return cmp.Compare(a.Ulke, b.Ulke)
	})
	return sonuc, true
}

// UlkeAlanlari, bir ulkeye son 7 gunde cozulen alan adlari, en yeni once;
// en fazla n (1..500).
func (c *Client) UlkeAlanlari(ctx context.Context, kod string, n int) ([]string, bool) {
	if c == nil || c.rdb == nil {
		return nil, false
	}
	n = min(max(n, 1), ulkeAlanlariAzami)
	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	alanlar, err := c.rdb.ZRevRangeByScore(ctx, ulkeAnahtarOneki+kod, &goredis.ZRangeBy{
		Min: pencereAlti(time.Now()), Max: "+inf", Offset: 0, Count: int64(n),
	}).Result()
	if err != nil {
		return nil, false
	}
	return alanlar, true
}

// AlanUlkeleri, bir alan adinin son gorulen ulkeleri; hic gorulmediyse bos.
func (c *Client) AlanUlkeleri(ctx context.Context, alan string) ([]string, bool) {
	if c == nil || c.rdb == nil {
		return nil, false
	}
	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	deger, err := c.rdb.HGet(ctx, AlanUlkeAnahtari, alan).Result()
	if err == goredis.Nil {
		return []string{}, true
	}
	if err != nil {
		return nil, false
	}
	return strings.Split(deger, ","), true
}

// UlkeHaritasiniBuda, pencere disina dusmus uyeleri siler. Sorgu yolunda
// DEGIL, BudamaDongusu'nden cagrilir. Okuma zaten pencereyle sinirli
// oldugu icin ulke zset'lerindeki budama yalnizca bellek icindir --
// ama dns:alan_ulke HASH'i (AlanUlkeAnahtari) ayni korumadan FAYDALANMAZ,
// o yuzden AYRICA budanir (bulgu Ö9).
func (c *Client) UlkeHaritasiniBuda(ctx context.Context, simdi time.Time) {
	if c == nil || c.rdb == nil {
		return
	}
	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	if kodlar, err := c.rdb.SMembers(ctx, UlkelerAnahtari).Result(); err == nil && len(kodlar) > 0 {
		ust := "(" + pencereAlti(simdi) // pencere sinirindaki uye kalsin
		pipe := c.rdb.Pipeline()
		for _, kod := range kodlar {
			pipe.ZRemRangeByScore(ctx, ulkeAnahtarOneki+kod, "-inf", ust)
		}
		pipe.Exec(ctx)
	}

	c.alanUlkeHaritasiniBuda(ctx, simdi)
}

// alanUlkeHaritasiniBuda, dns:alan_ulke HASH'ini dns:alan_ulke:zaman
// zset'iyle AYNI pencereye gore buda; AYRICA ust sinira (alanUlkeAzami)
// gore kalan en eski fazlalik uyeleri siler. Her iki durumda da silinen
// uyeler HEM zset'ten HEM hash'ten KALDIRILIR -- biri eksik kalirsa
// zset hash'siz uyeler tasir ya da hash sonsuza kadar buyur.
func (c *Client) alanUlkeHaritasiniBuda(ctx context.Context, simdi time.Time) {
	ust := "(" + pencereAlti(simdi)
	eskiler, err := c.rdb.ZRangeByScore(ctx, AlanUlkeZamanAnahtari, &goredis.ZRangeBy{
		Min: "-inf", Max: ust,
	}).Result()
	if err != nil {
		return
	}

	silinecek := eskiler
	if toplam, err := c.rdb.ZCard(ctx, AlanUlkeZamanAnahtari).Result(); err == nil {
		if fazlalik := toplam - int64(len(eskiler)) - alanUlkeAzami; fazlalik > 0 {
			// Pencere ici KALANLARIN en eskilerinden fazlalik kadarini al
			// -- eskiler ZATEN silinecek, onlari Offset ile ATLA.
			if fazlaUyeler, err := c.rdb.ZRangeByScore(ctx, AlanUlkeZamanAnahtari, &goredis.ZRangeBy{
				Min: "-inf", Max: "+inf", Offset: int64(len(eskiler)), Count: fazlalik,
			}).Result(); err == nil {
				silinecek = append(silinecek, fazlaUyeler...)
			}
		}
	}

	if len(silinecek) == 0 {
		return
	}
	pipe := c.rdb.Pipeline()
	pipe.ZRem(ctx, AlanUlkeZamanAnahtari, dizgileriAnySlice(silinecek)...)
	pipe.HDel(ctx, AlanUlkeAnahtari, silinecek...)
	pipe.Exec(ctx)
}

// dizgileriAnySlice, ZRem gibi variadic'leri interface{} isteyen
// metotlara bir []string gecirmek icin.
func dizgileriAnySlice(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// BudamaDongusu, UlkeHaritasiniBuda'yi budamaAraligi'nda bir cagirir;
// hic donmez. Surec basina BIR KEZ baslatilir (sorgukaydi setup).
func (c *Client) BudamaDongusu() {
	tik := time.NewTicker(budamaAraligi)
	defer tik.Stop()
	for simdi := range tik.C {
		c.UlkeHaritasiniBuda(context.Background(), simdi)
	}
}

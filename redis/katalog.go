package redis

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	goredis "github.com/redis/go-redis/v9"
)

// KatalogSurumAnahtari, dns:katalog:surum -- her katalogaYaz'da ATOMIK
// artan sayac. KatalogOnbellek.Nabiz bunu okuyarak "degisti mi" diye
// kontrol eder; API DISINDAN (redis-cli, tohumlama araci) yapilan
// yazmalari da yakalar (spec §0.4 "emniyet agi"). DISA ACIK: tohumlama
// araci (redis/ornek-domainler) kendi HSet/HDel pipeline'inda AYNI
// anahtari artirmak icin bunu kullanir -- aksi halde "emniyet agi"
// yalnizca bu paketin KENDI yazdigi degisiklikleri yakalar, DISARIDAN
// yapilan senkronu asla goremez (bulgu 2a-2).
const KatalogSurumAnahtari = "dns:katalog:surum"

// Katalog, RAM'deki katalog anlik goruntusu. ACILISTA ve her yazmada
// YENIDEN KURULUR, yerinde degistirilmez -- Politika ile ayni desen
// (kural.Aktif/Takas).
type Katalog struct {
	m map[string]Kayit
}

// YeniKatalog, TumKatalog()'un dondurdugu girdilerden bir Katalog kurar.
func YeniKatalog(girdiler []KatalogGirdi) *Katalog {
	m := make(map[string]Kayit, len(girdiler))
	for _, g := range girdiler {
		m[g.Alan] = Kayit{Kategori: g.Kategori, Platform: g.Platform}
	}
	return &Katalog{m: m}
}

// Ara, qname icin EN OZGUL katalog kaydini bulur: once tam ad, sonra
// sirayla ust alan adlari (cdn.instagram.com -> instagram.com -> com).
//
// SIFIR AYIRMA: Go'da dizgi dilimlemesi ayni arka diziyi paylasir, yeni
// dize URETMEZ. ETIKET SINIRI DOGAL KORUNUR: kesme her zaman bir
// NOKTADAN yapilir -- "notinstagram.com" hicbir adimda "instagram.com"
// haline gelemez.
func (k *Katalog) Ara(qname string) (Kayit, bool) {
	if k == nil {
		return Kayit{}, false
	}
	for ad := qname; ad != ""; {
		if kayit, varMi := k.m[ad]; varMi {
			return kayit, true
		}
		i := strings.IndexByte(ad, '.')
		if i < 0 {
			break
		}
		ad = ad[i+1:]
	}
	return Kayit{}, false
}

// katalogaYaz, tek bir katalog kaydini HSET eder ve dns:katalog:surum'u
// AYNI pipeline icinde INCR eder -- ikisi ATOMIK, yazma yarim kalmaz.
func (c *Client) katalogaYaz(ctx context.Context, alanAdi string, kayit Kayit) error {
	if c == nil || c.rdb == nil {
		return fmt.Errorf("redis istemcisi yok")
	}
	veri, err := json.Marshal(kayit)
	if err != nil {
		return err
	}

	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	pipe := c.rdb.TxPipeline()
	pipe.HSet(ctx, KatalogAnahtari, alanAdi, veri)
	pipe.Incr(ctx, KatalogSurumAnahtari)
	_, err = pipe.Exec(ctx)
	return err
}

// katalogSurumu, dns:katalog:surum'u okur. Anahtar hic yoksa (ilk
// calistirma, henuz hic yazma olmadi) 0 doner, HATA DEGIL.
func (c *Client) katalogSurumu(ctx context.Context) (uint64, error) {
	if c == nil || c.rdb == nil {
		return 0, fmt.Errorf("redis istemcisi yok")
	}

	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	deger, err := c.rdb.Get(ctx, KatalogSurumAnahtari).Uint64()
	if err != nil {
		if err == goredis.Nil {
			return 0, nil
		}
		return 0, err
	}
	return deger, nil
}

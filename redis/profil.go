package redis

import (
	"context"
	"fmt"
)

// ProfilAnahtari, TEK profilin (bugun coklu profil yok, spec S13)
// tutuldugu Redis Hash'i. Alt anahtar sabit "varsayilan".
const ProfilAnahtari = "dns:profiller"

const varsayilanProfilAltAnahtari = "varsayilan"

// ProfilJSON, kayitli profilin HAM JSON'unu doner. Hic yazilmamissa ya
// da Redis erisilemezse (nil, false) doner -- kural.YuklePolitika bunu
// "profil yok, hicbir sey engelli degil" olarak ele alir.
func (c *Client) ProfilJSON(ctx context.Context) ([]byte, bool) {
	if c == nil || c.rdb == nil {
		return nil, false
	}
	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	deger, err := c.rdb.HGet(ctx, ProfilAnahtari, varsayilanProfilAltAnahtari).Result()
	if err != nil {
		return nil, false
	}
	return []byte(deger), true
}

// ProfilJSONYaz, ham profil JSON'unu kalici olarak yazar (uzerine
// yazar). Cagiran (kural.ProfilKaydet) buraya YALNIZCA dogrulanmis bir
// govde vermeli -- bu fonksiyon dogrulama YAPMAZ, sadece saklar.
func (c *Client) ProfilJSONYaz(ctx context.Context, veri []byte) error {
	if c == nil || c.rdb == nil {
		return fmt.Errorf("redis istemcisi yok")
	}
	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	return c.rdb.HSet(ctx, ProfilAnahtari, varsayilanProfilAltAnahtari, veri).Err()
}

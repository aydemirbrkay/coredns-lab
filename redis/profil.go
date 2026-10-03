package redis

import (
	"context"
	"errors"
	"fmt"

	goredis "github.com/redis/go-redis/v9"
)

// ProfilAnahtari, TEK profilin (bugun coklu profil yok, spec S13)
// tutuldugu Redis Hash'i. Alt anahtar sabit "varsayilan".
const ProfilAnahtari = "dns:profiller"

const varsayilanProfilAltAnahtari = "varsayilan"

// ProfilJSON, kayitli profilin HAM JSON'unu doner. Hic yazilmamissa
// (nil, false, nil) doner -- kural.YuklePolitika bunu "profil yok,
// hicbir sey engelli degil" olarak ele alir. Redis'e ERISILEMEZSE ya da
// zaman asimina ugrarsa bunu ASLA "profil yok" ile KARISTIRMAZ: ucuncu
// deger (err) non-nil doner. Inceleme bulgusu: eskiden ikisi ayni
// (nil,false) ile donup gecici bir Redis hatasi grup/plan kaydinda bos
// profilin kalici olarak yazilmasina yol aciyordu.
func (c *Client) ProfilJSON(ctx context.Context) ([]byte, bool, error) {
	if c == nil || c.rdb == nil {
		return nil, false, fmt.Errorf("redis istemcisi yok")
	}
	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	deger, err := c.rdb.HGet(ctx, ProfilAnahtari, varsayilanProfilAltAnahtari).Result()
	if err != nil {
		if errors.Is(err, goredis.Nil) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return []byte(deger), true, nil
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

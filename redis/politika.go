package redis

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
)

// Gruplar ve zaman planlari: id -> JSON hash'leri (spec S9). kural.Depo
// bunlari JSON DIZISI olarak gorur; donusum burada.
const (
	GruplarAnahtari = "dns:gruplar"
	PlanlarAnahtari = "dns:zaman_planlari"
)

func (c *Client) GruplarJSON(ctx context.Context) ([]byte, bool, error) {
	return c.listeOku(ctx, GruplarAnahtari)
}

func (c *Client) GruplarJSONYaz(ctx context.Context, veri []byte) error {
	return c.listeYaz(ctx, GruplarAnahtari, veri)
}

func (c *Client) PlanlarJSON(ctx context.Context) ([]byte, bool, error) {
	return c.listeOku(ctx, PlanlarAnahtari)
}

func (c *Client) PlanlarJSONYaz(ctx context.Context, veri []byte) error {
	return c.listeYaz(ctx, PlanlarAnahtari, veri)
}

// listeOku, hash'i id SIRASIYLA bir JSON dizisine cevirir. Anahtar hic
// yoksa HGetAll bos bir harita ve hata VERMEZ -- bu yuzden "varMi=false"
// burada SADECE gercek bir Redis hatasinda (baglanti/zaman asimi) olusur
// ve ayni zamanda err non-nil doner (bkz. Depo arayuzu, dogrula.go).
func (c *Client) listeOku(ctx context.Context, anahtar string) ([]byte, bool, error) {
	if c == nil || c.rdb == nil {
		return nil, false, fmt.Errorf("redis istemcisi yok")
	}
	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	alanlar, err := c.rdb.HGetAll(ctx, anahtar).Result()
	if err != nil {
		return nil, false, err
	}
	idler := make([]int, 0, len(alanlar))
	for k := range alanlar {
		if id, err := strconv.Atoi(k); err == nil {
			idler = append(idler, id)
		}
	}
	slices.Sort(idler)
	ogeler := make([]json.RawMessage, 0, len(idler))
	for _, id := range idler {
		ogeler = append(ogeler, json.RawMessage(alanlar[strconv.Itoa(id)]))
	}
	veri, err := json.Marshal(ogeler)
	if err != nil {
		return nil, false, err
	}
	return veri, true, nil
}

// listeYaz, JSON dizisinin her ogesini kendi "id"siyle yazar; eski alanlar
// silinir. DEL + HSET TEK MULTI'de: okuyan taraf yarim liste gormez.
// Cagiran (kural.kaydet) yalnizca DOGRULANMIS govde verir.
func (c *Client) listeYaz(ctx context.Context, anahtar string, veri []byte) error {
	if c == nil || c.rdb == nil {
		return fmt.Errorf("redis istemcisi yok")
	}
	var ogeler []json.RawMessage
	if err := json.Unmarshal(veri, &ogeler); err != nil {
		return fmt.Errorf("liste JSON gecersiz: %w", err)
	}
	alanlar := make(map[string]any, len(ogeler))
	for _, o := range ogeler {
		var kimlik struct {
			ID int `json:"id"`
		}
		if err := json.Unmarshal(o, &kimlik); err != nil || kimlik.ID <= 0 {
			return fmt.Errorf("liste ogesinde gecerli id yok: %s", o)
		}
		alanlar[strconv.Itoa(kimlik.ID)] = string(o)
	}

	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()
	pipe := c.rdb.TxPipeline()
	pipe.Del(ctx, anahtar)
	if len(alanlar) > 0 {
		pipe.HSet(ctx, anahtar, alanlar)
	}
	_, err := pipe.Exec(ctx)
	return err
}

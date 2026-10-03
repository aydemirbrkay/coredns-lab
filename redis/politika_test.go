package redis

import (
	"context"
	"slices"
	"testing"
)

// Review Focus: hash sirasi rastgele; panel listeyi id sirasiyla gormeli.
func TestListeOkuIdSirasiyla(t *testing.T) {
	mr := miniredisSunucusu(t)
	c := Yeni(mr.Addr())
	ctx := context.Background()
	if err := c.GruplarJSONYaz(ctx, []byte(`[{"id":10,"ad":"b"},{"id":2,"ad":"a"}]`)); err != nil {
		t.Fatalf("GruplarJSONYaz: %v", err)
	}
	veri, ok, err := c.GruplarJSON(ctx)
	if !ok || err != nil || string(veri) != `[{"id":2,"ad":"a"},{"id":10,"ad":"b"}]` {
		t.Fatalf("GruplarJSON = %s (%v, %v)", veri, ok, err)
	}
}

func TestListeYazEskiAlanlariSiler(t *testing.T) {
	mr := miniredisSunucusu(t)
	c := Yeni(mr.Addr())
	ctx := context.Background()
	c.PlanlarJSONYaz(ctx, []byte(`[{"id":1,"ad":"a"},{"id":2,"ad":"b"}]`))
	if err := c.PlanlarJSONYaz(ctx, []byte(`[{"id":2,"ad":"b"}]`)); err != nil {
		t.Fatal(err)
	}
	anahtarlar, _ := mr.HKeys(PlanlarAnahtari)
	if !slices.Equal(anahtarlar, []string{"2"}) {
		t.Fatalf("hash alanlari = %v, beklenen [2]", anahtarlar)
	}
}

func TestListeYazBosListeAnahtariSiler(t *testing.T) {
	mr := miniredisSunucusu(t)
	c := Yeni(mr.Addr())
	ctx := context.Background()
	c.GruplarJSONYaz(ctx, []byte(`[{"id":1,"ad":"a"}]`))
	if err := c.GruplarJSONYaz(ctx, []byte(`[]`)); err != nil {
		t.Fatal(err)
	}
	if mr.Exists(GruplarAnahtari) {
		t.Fatal("bos liste anahtari silmeli")
	}
	if veri, ok, err := c.GruplarJSON(ctx); !ok || err != nil || string(veri) != "[]" {
		t.Fatalf("bos okuma = %s (%v, %v), beklenen [] / true / nil", veri, ok, err)
	}
}

func TestListeYazIdsizVeBozukGovdeyiReddeder(t *testing.T) {
	mr := miniredisSunucusu(t)
	c := Yeni(mr.Addr())
	for _, govde := range []string{`[{"ad":"x"}]`, `{bozuk`, `[{"id":0}]`} {
		if err := c.GruplarJSONYaz(context.Background(), []byte(govde)); err == nil {
			t.Errorf("%s icin hata bekleniyordu", govde)
		}
	}
}

func TestListeOkuRedisYokkenBasarisiz(t *testing.T) {
	_, ok, err := Yeni("127.0.0.1:1").PlanlarJSON(context.Background())
	if ok {
		t.Fatal("Redis yokken ok=false olmali")
	}
	if err == nil {
		t.Fatal("Redis yokken err NON-NIL olmali (anahtar yok ile karistirilmamali)")
	}
}

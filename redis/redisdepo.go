// Package redis, "bu alan adı ne?" sorusunu Redis'teki dns:rules
// hash'ine sorar. CoreDNS'e veya caddy'ye HİÇ bağımlı değil -- yalnızca
// Redis + stdlib. Bkz. tasarım belgesi:
// docs/superpowers/specs/2026-09-16-redis-katalog-gozlem-design.md
package redis

import (
	"context"
	"encoding/json"
	"time"

	// goredis takma adi bilerek: bu paketin kendisi de "redis" -- ayni
	// dosyada iki farkli "redis" gorunmesin diye disaridan gelen istemci
	// acikca ayirt ediliyor.
	goredis "github.com/redis/go-redis/v9"
)

// KatalogAnahtari, tüm kayıtların tutulduğu Redis Hash'inin adı.
const KatalogAnahtari = "dns:rules"

// kisaZamanAsimi, DNS sıcak yolunun Redis erişilemezken uzun süre
// beklememesi için bağlantı/okuma zaman aşımı. Fail-open ilkesi bu
// sürenin kısa kalmasına bağlı.
const kisaZamanAsimi = 100 * time.Millisecond

// Kayit, dns:rules hash'indeki bir alan adı kaydının JSON karşılığı.
//
// Bilerek YOK: "kaynak" alanı (henüz tek kaynak var, çakışma çözümü
// gerekmiyor) ve gerçek bir kural motoru (aksiyon burada sadece
// GÖZLEMLENIYOR, hiçbir yerde uygulanmıyor).
type Kayit struct {
	Kategori string `json:"kategori"`
	Platform string `json:"platform"`
	Aksiyon  string `json:"aksiyon"`
}

// Istemci, katalog araması yapan herhangi bir tür. canlipanel bunu
// kullanır; testlerde sahte bir implementasyonla değiştirilebilir.
type Istemci interface {
	Ara(ctx context.Context, alanAdi string) (Kayit, bool)
}

// Client, gerçek Redis bağlantısını saran Istemci implementasyonu.
type Client struct {
	rdb *goredis.Client
}

var _ Istemci = (*Client)(nil)

// Yeni, verilen adrese (örn. "127.0.0.1:6379") bağlanan bir Client
// oluşturur. Bağlantı tembel kurulur -- Yeni asla hata döndürmez, ilk
// gerçek komutta (Ara) başarısız olursa fail-open davranır.
func Yeni(adres string) *Client {
	return &Client{
		rdb: goredis.NewClient(&goredis.Options{
			Addr:         adres,
			DialTimeout:  kisaZamanAsimi,
			ReadTimeout:  kisaZamanAsimi,
			WriteTimeout: kisaZamanAsimi,
			// go-redis'in kendi baglanti havuzu DialTimeout'a ragmen
			// dahili olarak tekrar tekrar dial dener (olculdu: 5 deneme,
			// toplamda ~1.8 saniye) -- fail-open ilkesini tek basina
			// DialTimeout garanti edemiyor. Asagidaki Ara()'daki context
			// zaman asimi asil garantiyi veriyor; MaxRetries burada
			// yalnizca gereksiz komut-seviyesi tekrarlari onluyor.
			MaxRetries: -1,
		}),
	}
}

// Ara, alanAdi için dns:rules hash'inden tek bir HGET yapar (bu dilimde
// TAM eşleşme -- sonek yürüyüşü yok).
//
// FAIL-OPEN: bağlantı hatası, zaman aşımı, kayıt yok, bozuk JSON --
// hepsi aynı şekilde "bulunamadı" (false) olarak dönüyor. DNS
// çözümlemesi hiçbir zaman bu fonksiyonun başarısızlığı yüzünden
// etkilenmemeli.
func (c *Client) Ara(ctx context.Context, alanAdi string) (Kayit, bool) {
	if c == nil || c.rdb == nil {
		return Kayit{}, false
	}

	// Sert zaman siniri: go-redis'in ic tekrar deneme davranisindan
	// bagimsiz olarak Ara()'nin DNS sicak yolunu kisaZamanAsimi'ndan
	// fazla bloklamamasini GARANTI eder (bkz. Yeni() yorumu).
	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	deger, err := c.rdb.HGet(ctx, KatalogAnahtari, alanAdi).Result()
	if err != nil {
		return Kayit{}, false
	}

	var kayit Kayit
	if err := json.Unmarshal([]byte(deger), &kayit); err != nil {
		return Kayit{}, false
	}
	return kayit, true
}

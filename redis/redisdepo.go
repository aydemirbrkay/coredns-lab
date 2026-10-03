// Package redis, alan adı katalogunu ve canlı sorgu akışını Redis üzerinde
// tutar. CoreDNS'e bağımlı değil -- yalnızca Redis + stdlib.
package redis

import (
	"context"
	"encoding/json"
	"log"
	"time"

	// goredis takma adi: bu paketin kendisi de "redis".
	goredis "github.com/redis/go-redis/v9"
)

// KatalogAnahtari, tüm kayıtların tutulduğu Redis Hash'inin adı.
const KatalogAnahtari = "dns_veritabani"

// VarsayilanAdres, adres verilmediğinde kullanılan Redis adresi. sorgukaydi
// ve webpanel aynı sunucuya bağlanır, ikisi de bunu kullanır.
const VarsayilanAdres = "127.0.0.1:6379"

// kisaZamanAsimi, bağlantı/okuma zaman aşımı -- DNS sıcak yolu Redis
// erişilemezken uzun süre beklemesin.
const kisaZamanAsimi = 100 * time.Millisecond

// katalogZamanAsimi, TumKatalog'un KENDI zaman asimi. kisaZamanAsimi'nin
// aksine bu cagiri DNS sicak yolunda calismaz -- arka planda
// (KatalogOnbellek.Nabiz, en fazla 30 saniyede bir) ya da bir panel
// isteginde calisir. 100 ms, buyuk bir katalogda (spec §11: 100k+
// kayit) HGetAll'i yarida kesip SESSIZCE "basarisiz" sayiyordu (bulgu
// 2a-6).
const katalogZamanAsimi = 10 * time.Second

// Kayit, dns_veritabani hash'indeki bir alan adı kaydının JSON karşılığı.
type Kayit struct {
	Kategori string `json:"kategori"`
	Platform string `json:"platform"`
}

// Istemci, katalog araması yapan tür. Testlerde sahte bir
// implementasyonla değiştirilebilir.
type Istemci interface {
	Ara(ctx context.Context, alanAdi string) (Kayit, bool)
}

// Client, gerçek Redis bağlantısını saran Istemci implementasyonu.
type Client struct {
	rdb *goredis.Client
}

var _ Istemci = (*Client)(nil)

// Yeni, verilen adrese bağlanan bir Client oluşturur. Bağlantı tembel
// kurulur, bu yüzden hata döndürmez.
func Yeni(adres string) *Client {
	return &Client{
		rdb: goredis.NewClient(&goredis.Options{
			Addr:         adres,
			DialTimeout:  kisaZamanAsimi,
			ReadTimeout:  kisaZamanAsimi,
			WriteTimeout: kisaZamanAsimi,
			// go-redis havuzu DialTimeout'a ragmen kendi icinde tekrar
			// dial dener (~1.8 sn); komut tekrarlarini kapatiyoruz, asil
			// zaman sinirini asagidaki context veriyor.
			MaxRetries: -1,
		}),
	}
}

// CanliAnahtari, canlı sorgu akışının tutulduğu Redis LIST'inin adı.
const CanliAnahtari = "dns:canli"

// canliKapasite, listenin LTRIM ile sınırlandığı azami kayıt sayısı.
// Kalıcı bir log değil, panelin beslendiği dönen pencere -- eski kayıtların
// düşmesi beklenen davranış.
const canliKapasite = 5000

// CanliKayit, "Canlı akış" panelinin tek bir satırı. Kategori/Platform
// yalnızca katalogda bu alan adı için kayıt varsa dolar, yoksa boş kalır.
type CanliKayit struct {
	Zaman    time.Time `json:"zaman"`
	Cihaz    string    `json:"cihaz"`
	Tip      string    `json:"tip"`
	Alan     string    `json:"alan"`
	Kategori string    `json:"kategori"`
	Platform string    `json:"platform"`
	Sonuc    string    `json:"sonuc"`
	Karar    string    `json:"karar"`
	// KuralID, eslesen kuralin ID'si (karar.Karar.KuralID'den); hicbir
	// kural eslesmediyse ("allow" varsayilani) bos. Birden fazla kural
	// AYNI alani engelleyebildigi icin, kaydin HANGI kural tarafindan
	// uretildigini gostermenin tek yolu bu (bulgu 1b-5).
	KuralID string   `json:"kural_id,omitempty"`
	Ipler   []string `json:"ipler"`
	// Ulke, cevap IP'lerinin ulke kodlari: BUYUK harf, tekil, virgulle
	// ("DE,US"); bilinmiyorsa bos (spec GeoIP S2.6).
	Ulke string `json:"ulke"`
	// IstemciUlke, istemci IP'sinin ulkesi (BUYUK harf); LAN'da bos.
	IstemciUlke string `json:"istemci_ulke"`
}

// CanliYazici, canlı sorgu satırı yazan tür. KaydiYaz senkron çalışır --
// çağıran taraf kendi goroutine'i içinde çağırmaktan sorumlu.
type CanliYazici interface {
	KaydiYaz(ctx context.Context, kayit CanliKayit)
}

// CanliOkuyucu, en son yazılan canlı sorgu satırlarını okuyan tür.
type CanliOkuyucu interface {
	SonKayitlar(ctx context.Context, n int) ([]CanliKayit, bool)
}

// CanliTemizleyici, canlı sorgu akışını sıfırlayan tür ("Temizle" butonu).
type CanliTemizleyici interface {
	Temizle(ctx context.Context) bool
}

var (
	_ CanliYazici        = (*Client)(nil)
	_ CanliOkuyucu       = (*Client)(nil)
	_ CanliTemizleyici   = (*Client)(nil)
	_ KatalogListeleyici = (*Client)(nil)
)

// KaydiYaz, kaydı listenin başına ekler (LPUSH) ve listeyi canliKapasite
// ile sınırlar (LTRIM). Hata/zaman aşımı sessizce yutulur (fail-open).
func (c *Client) KaydiYaz(ctx context.Context, kayit CanliKayit) {
	if c == nil || c.rdb == nil {
		return
	}

	veri, err := json.Marshal(kayit)
	if err != nil {
		return
	}

	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	pipe := c.rdb.TxPipeline()
	pipe.LPush(ctx, CanliAnahtari, veri)
	pipe.LTrim(ctx, CanliAnahtari, 0, canliKapasite-1)
	ulkeYazimlari(ctx, pipe, kayit)
	pipe.Exec(ctx)
}

// SonKayitlar, listedeki en yeni n kaydı (en yeni ilk sırada) döner.
// Hatada (nil, false) döner; bozuk JSON içeren kayıt atlanır.
func (c *Client) SonKayitlar(ctx context.Context, n int) ([]CanliKayit, bool) {
	if c == nil || c.rdb == nil {
		return nil, false
	}

	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	degerler, err := c.rdb.LRange(ctx, CanliAnahtari, 0, int64(n-1)).Result()
	if err != nil {
		return nil, false
	}

	kayitlar := make([]CanliKayit, 0, len(degerler))
	for _, deger := range degerler {
		var kayit CanliKayit
		if err := json.Unmarshal([]byte(deger), &kayit); err != nil {
			continue
		}
		kayitlar = append(kayitlar, kayit)
	}
	return kayitlar, true
}

// Temizle, canlı akış listesini tamamen siler. Hatada false döner.
func (c *Client) Temizle(ctx context.Context) bool {
	if c == nil || c.rdb == nil {
		return false
	}

	ctx, iptal := context.WithTimeout(ctx, kisaZamanAsimi)
	defer iptal()

	return c.rdb.Del(ctx, CanliAnahtari).Err() == nil
}

// Ara, alanAdi için katalogdan tek bir HGET yapar (tam eşleşme, sonek
// yürüyüşü yok). Hata, kayıt yok, bozuk JSON -- hepsi "bulunamadı"
// döner, DNS çözümlemesi bundan etkilenmez.
func (c *Client) Ara(ctx context.Context, alanAdi string) (Kayit, bool) {
	if c == nil || c.rdb == nil {
		return Kayit{}, false
	}

	// Sert zaman siniri: go-redis kendi icinde tekrar dial dense de Ara
	// DNS yolunu kisaZamanAsimi'ndan fazla bloklamaz.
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

// KatalogGirdi, /api/katalog uç noktasının tek bir satırı. Alan, hash'in
// anahtarı -- Kayit'in kendisinde yok, bu yüzden ayrı bir tür.
type KatalogGirdi struct {
	Alan     string `json:"alan"`
	Kategori string `json:"kategori"`
	Platform string `json:"platform"`
}

// KatalogListeleyici, katalogun tamamını okuyan tür.
type KatalogListeleyici interface {
	TumKatalog(ctx context.Context) ([]KatalogGirdi, bool)
}

// TumKatalog, katalogdaki tüm kayıtları döner. Hatada (nil, false) döner
// ve bir Warning loglar (eskiden sessizce yutuluyordu, bulgu 2a-6);
// bozuk JSON içeren kayıt atlanır.
func (c *Client) TumKatalog(ctx context.Context) ([]KatalogGirdi, bool) {
	if c == nil || c.rdb == nil {
		return nil, false
	}

	ctx, iptal := context.WithTimeout(ctx, katalogZamanAsimi)
	defer iptal()

	// c.rdb.WithTimeout: BAGLANTI HAVUZUNUN kendi ReadTimeout/WriteTimeout'u
	// (kisaZamanAsimi, 100ms) ctx'in deadline'indan KISAYSA go-redis HER
	// ZAMAN kisa olani kullanir (bkz. go-redis internal/pool.Conn.deadline)
	// -- ctx'i uzatmak TEK BASINA YETMEZ, baglanti klonunun kendi suresini
	// de katalogZamanAsimi'na UZATMAK gerekir. WithTimeout AYNI havuzu
	// paylasan bir klon dondurur, c.rdb'nin varsayilan suresini DEGISTIRMEZ.
	degerler, err := c.rdb.WithTimeout(katalogZamanAsimi).HGetAll(ctx, KatalogAnahtari).Result()
	if err != nil {
		log.Printf("[WARNING] redis: katalog okunamadi: %v", err)
		return nil, false
	}

	girdiler := make([]KatalogGirdi, 0, len(degerler))
	for alan, deger := range degerler {
		var kayit Kayit
		if err := json.Unmarshal([]byte(deger), &kayit); err != nil {
			continue
		}
		girdiler = append(girdiler, KatalogGirdi{Alan: alan, Kategori: kayit.Kategori, Platform: kayit.Platform})
	}
	return girdiler, true
}

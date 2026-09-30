package redis

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// nabizAraligi, Nabiz'in ne siklikla dns:katalog:surum'u yokladigi.
const nabizAraligi = 30 * time.Second

// KatalogOnbellek, Istemci arayuzunu RAM'den karsilar. Var olan
// cagiranlar (sorgubaglam uzerinden Ara cagiran her yer) HICBIR SEY
// DEGISTIRMEZ -- yalnizca setup.go'da hangi implementasyonun enjekte
// edildigi degisir (redis.Yeni yerine redis.YeniKatalogOnbellek).
//
// aktif, Katalog TIPINE isaret eder (duz map'e DEGIL) -- boylece Ara()
// algoritmasi TEK yerde (Katalog.Ara) yasar, burada TEKRARLANMAZ.
type KatalogOnbellek struct {
	aktif  atomic.Pointer[Katalog]
	kaynak *Client

	// surumOkunan, son gorulen dns:katalog:surum. IKI AYRI goroutine
	// tarafindan dokunulur -- Yaz (cagiran goroutine, coklu olabilir)
	// ve Nabiz (arka plan ticker goroutine'i) -- bu yuzden atomic.Uint64.
	surumOkunan atomic.Uint64

	// yenidenKurKilit, yenidenKur'un tamamini korur -- ikili goroutine
	// yenidenKur cagrisi yapabilir (coklu Yaz arasi + Nabiz arasi vs.)
	// ve read-then-store sekasini onlemek icin gerekli.
	yenidenKurKilit sync.Mutex
}

var _ Istemci = (*KatalogOnbellek)(nil)

// YeniKatalogOnbellek, RAM onbellegini KURAR (acilista bir kez
// TumKatalog okur) ve arka planda Nabiz dongusunu baslatir.
func YeniKatalogOnbellek(adres string) *KatalogOnbellek {
	k := &KatalogOnbellek{kaynak: Yeni(adres)}
	k.yenidenKur(context.Background())
	go k.dongu()
	return k
}

// Ara, ctx'i YOK SAYAR -- RAM okumasi zaman asimina hic ihtiyac duymaz.
func (k *KatalogOnbellek) Ara(ctx context.Context, alanAdi string) (Kayit, bool) {
	kat := k.aktif.Load()
	if kat == nil {
		return Kayit{}, false
	}
	return kat.Ara(alanAdi)
}

// Yaz, write-through sirasini uygular (spec §0.4): once Redis HSET +
// surum INCR, BASARILI olursa RAM yeniden kurulup atomik takas edilir.
// Redis basarisiz olursa RAM'e HIC dokunulmaz.
func (k *KatalogOnbellek) Yaz(ctx context.Context, alanAdi string, kayit Kayit) error {
	if err := k.kaynak.katalogaYaz(ctx, alanAdi, kayit); err != nil {
		return err
	}
	k.yenidenKur(ctx)
	return nil
}

// Nabiz, dns:katalog:surum'u okur; surumOkunan ile ayniysa hicbir sey
// yapmaz, farkliysa RAM'i yeniden kurar. API DISINDAN (redis-cli,
// tohumlama araci) yapilan yazmalar boylece en gec nabizAraligi
// icinde RAM'e yansir.
//
// RAM hic dolmadiysa (acilista Redis yoktu) surum karsilastirmasi
// ATLANIR: tohumlama araci surumu artirmadigi icin 0 == 0 gorunur ve
// katalog yeniden baslatmaya kadar bos kalirdi.
func (k *KatalogOnbellek) Nabiz(ctx context.Context) {
	surum, err := k.kaynak.katalogSurumu(ctx)
	if err != nil {
		return
	}
	if k.aktif.Load() != nil && surum == k.surumOkunan.Load() {
		return
	}
	k.yenidenKur(ctx)
}

// yenidenKur, Redis'ten TAM katalogu okuyup yeni bir Katalog kurar ve
// atomik olarak takas eder. Redis erisilemezse ESKI katalog KORUNUR.
// yenidenKurKilit altinda calisir -- ikili eşzamanlı yenidenKur
// cagrisinin read-then-store sekasini onlemek icin.
func (k *KatalogOnbellek) yenidenKur(ctx context.Context) {
	k.yenidenKurKilit.Lock()
	defer k.yenidenKurKilit.Unlock()

	girdiler, tamam := k.kaynak.TumKatalog(ctx)
	if !tamam {
		return
	}
	k.aktif.Store(YeniKatalog(girdiler))
	if surum, err := k.kaynak.katalogSurumu(ctx); err == nil {
		k.surumOkunan.Store(surum)
	}
}

// dongu, Nabiz'i periyodik calistiran arka plan goroutine'i.
func (k *KatalogOnbellek) dongu() {
	tik := time.NewTicker(nabizAraligi)
	defer tik.Stop()
	for range tik.C {
		k.Nabiz(context.Background())
	}
}

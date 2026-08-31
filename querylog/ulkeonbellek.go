package querylog

import (
	"container/list"
	"net/netip"
	"sync"

	"github.com/aydemirbrkay/coredns-lab/geoflag"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// ulkeKoduEkle, e.CountryCode BOSSA ilk cevap adresinden doldurur.
//
// GRUP 7.3: bu cagri artik DNS sicak yolunda (querylog.go:ServeDNS)
// DEGIL, Sink'in arka plan goroutine'inde (bkz. sink.go:dongu) yapiliyor
// -- DNS yolunda ne mmdb aramasi ne de bu fonksiyonun kendisi calisir.
//
// geo NIL OLABILIR (GeoIP hic yapilandirilmamis) -- bu durumda e
// DEGISTIRILMEDEN doner. onbellek de nil OLABILIR (testler icin) --
// bu durumda her cagri DOGRUDAN geo.Lookup'a gider (onbellek atlanir).
func ulkeKoduEkle(geo *geoflag.CountryResolver, onbellek *ulkeOnbellegi, e storage.Event) storage.Event {
	if geo == nil || len(e.Answers) == 0 {
		return e
	}
	ip, err := netip.ParseAddr(e.Answers[0])
	if err != nil {
		return e
	}

	if onbellek != nil {
		if kod, ok := onbellek.getir(ip); ok {
			e.CountryCode = kod
			return e
		}
	}

	kod, _ := geo.Lookup(ip)
	if onbellek != nil {
		onbellek.koy(ip, kod)
	}
	e.CountryCode = kod
	return e
}

// ulkeOnbellegiKapasitesi, ulkeOnbellegi'nin varsayilan girdi sayisi
// sinir. GeoIP MaxMind mmdb'sinde arama basina ~400ns + 1 ayirma (olculdu,
// bkz. eski ilkCevabinUlkesi yorumu) -- ayni IP (populer bir CDN adresi
// gibi) binlerce sorguda tekrar tekrar gorunebiliyor. 4096 girdi, tipik
// bir ev agindaki DNS trafiginin gordugu farkli cevap adresi sayisinin
// KAT KAT uzerinde (birkac bin site * birkac CDN ucu).
const ulkeOnbellegiKapasitesi = 4096

// ulkeOnbellegi, IP -> ulke kodu icin sabit kapasiteli bir LRU (en uzun
// suredir kullanilmayani at) onbellek (Grup 7.3).
//
// PAYLASILAN: tum sink shard'lari (Grup 7.2) AYNI onbellek ornegini
// kullanir -- farkli shard'lara dusen sorgular ayni CDN adresine
// cikabiliyor, onbellegin isabet orani boylece maksimize edilir. Bu
// yuzden mutex'li: coklu goroutine'den es zamanli erisim guvenli olmali.
type ulkeOnbellegi struct {
	mu        sync.Mutex
	kapasite  int
	liste     *list.List
	elemanlar map[netip.Addr]*list.Element
}

type ulkeGirdisi struct {
	ip  netip.Addr
	kod string
}

func yeniUlkeOnbellegi(kapasite int) *ulkeOnbellegi {
	return &ulkeOnbellegi{
		kapasite:  kapasite,
		liste:     list.New(),
		elemanlar: make(map[netip.Addr]*list.Element, kapasite),
	}
}

// getir, ip icin onbellekteki ulke kodunu doner ve isabet varsa girdiyi
// "en yeni kullanilan" yapar.
func (c *ulkeOnbellegi) getir(ip netip.Addr) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	el, ok := c.elemanlar[ip]
	if !ok {
		return "", false
	}
	c.liste.MoveToFront(el)
	return el.Value.(*ulkeGirdisi).kod, true
}

// koy, ip -> kod eslemesini onbellege yazar. ip ZATEN varsa deger
// GUNCELLENIR (cift girdi olusmaz). Kapasite asilirsa EN UZUN SUREDIR
// KULLANILMAYAN girdi atilir.
func (c *ulkeOnbellegi) koy(ip netip.Addr, kod string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if el, ok := c.elemanlar[ip]; ok {
		el.Value.(*ulkeGirdisi).kod = kod
		c.liste.MoveToFront(el)
		return
	}

	el := c.liste.PushFront(&ulkeGirdisi{ip: ip, kod: kod})
	c.elemanlar[ip] = el
	if c.liste.Len() > c.kapasite {
		enEski := c.liste.Back()
		if enEski != nil {
			c.liste.Remove(enEski)
			delete(c.elemanlar, enEski.Value.(*ulkeGirdisi).ip)
		}
	}
}

// Package arsiv, DNS kayitlarini UZUN VADELI arsive (OpenObserve) tasir.
//
// Neden AYRI paket, sorgukaydi/openobserve.go DEGIL: internal/karar ve
// internal/sorgubaglam ile AYNI ilke -- tek sorumluluklu, dar arayuzlu
// paketler. sorgukaydi zaten iki is yapiyor (kayit uret + Redis canli
// yaz); ucuncu bir sorumluluk (HTTP toplu gonderim, arka plan goroutine
// yasam dongusu) onu sisirirdi (spec S8.2).
package arsiv

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	clog "github.com/coredns/coredns/plugin/pkg/log"

	"github.com/aydemirbrkay/coredns-lab/redis"
)

var log = clog.NewWithPlugin("arsiv")

const (
	kuyrukKapasitesi = 10000
	azamiToplu       = 500
	azamiBekleme     = 1 * time.Second
	gonderZamanAsimi = 5 * time.Second
	// OpenObserve OSS tek org ile gelir.
	org = "default"
)

// Yazici, DNS kayitlarini arsive tasir. sorgukaydi bunu redis.CanliYazici
// ile AYNI CAGRI BICIMINDE kullanir -- farkli hedef, ayni desen.
//
// KaydiYaz HIC BLOKLAMAZ: DNS sicak yolu arsivin yavasligindan ya da
// kapaliligindan ETKILENMEMELI (redis.KaydiYaz'in fail-open ilkesi).
type Yazici interface {
	KaydiYaz(kayit redis.CanliKayit)
}

// OpenObserveYazici, kayitlari bir kuyrukta biriktirip arka planda toplu
// halde OpenObserve'un _json alim ucuna gonderir. Kayip BILINCLI ve
// sayilir: kuyruk doluysa, gonderim basarisizsa ya da CoreDNS kapanirken
// kuyrukta bekleyen kayit varsa (retry yok, drain yok -- spec S8.2).
type OpenObserveYazici struct {
	kuyruk     chan redis.CanliKayit
	istemci    *http.Client // SERT zaman asimi: takilan gonderim kuyrugu doldurur
	ingestURL  string
	kullanici  string
	parola     string
	topluBoyut int
	bekleme    time.Duration

	dusurulen atomic.Uint64 // arsive HIC ulasmayan kayit sayisi
	hatada    atomic.Bool   // son gonderim basarisiz miydi -- log yalnizca DEGISINCE

	// sonRedNedeni/sonRedNedeniZamani: kismi red (HTTP 200 ama failed>0)
	// nedeninin log sikligini sinirlar. SADECE calistir() goroutine'inden
	// (gonder uzerinden) dokunulur -- atomic/kilit GEREKMEZ.
	sonRedNedeni       string
	sonRedNedeniZamani time.Time
}

var _ Yazici = (*OpenObserveYazici)(nil)

// Yeni, kuyrugu kurar ve arka plan toplu-gonderim goroutine'ini baslatir.
// url OpenObserve'un kok adresi (orn. http://127.0.0.1:5080), akim stream adi.
func Yeni(url, akim, kullanici, parola string) *OpenObserveYazici {
	return yeni(url, akim, kullanici, parola, kuyrukKapasitesi, azamiToplu, azamiBekleme)
}

func yeni(url, akim, kullanici, parola string, kapasite, topluBoyut int, bekleme time.Duration) *OpenObserveYazici {
	y := &OpenObserveYazici{
		kuyruk:     make(chan redis.CanliKayit, kapasite),
		istemci:    &http.Client{Timeout: gonderZamanAsimi},
		ingestURL:  ingestAdresi(url, akim),
		kullanici:  kullanici,
		parola:     parola,
		topluBoyut: topluBoyut,
		bekleme:    bekleme,
	}
	go y.calistir()
	return y
}

// ingestAdresi, OpenObserve'un toplu JSON alim ucu: /api/<org>/<akim>/_json.
func ingestAdresi(url, akim string) string {
	return strings.TrimRight(url, "/") + "/api/" + org + "/" + akim + "/_json"
}

// KaydiYaz, kaydi kuyruga koyar; kuyruk DOLUYSA kaydi dusurur ve sayar.
func (y *OpenObserveYazici) KaydiYaz(kayit redis.CanliKayit) {
	select {
	case y.kuyruk <- kayit:
	default:
		y.dusurulen.Add(1)
	}
}

// Dusurulen, kuyruk dolu oldugu ya da gonderim basarisiz oldugu icin
// arsive HIC ulasmayan kayit sayisi.
func (y *OpenObserveYazici) Dusurulen() uint64 { return y.dusurulen.Load() }

// calistir, iki tetikleyiciden hangisi once gelirse toplu isi gonderir:
// toplu boyut dolar ya da bekleme suresi gecer.
func (y *OpenObserveYazici) calistir() {
	toplu := make([]redis.CanliKayit, 0, y.topluBoyut)
	tik := time.NewTicker(y.bekleme)
	defer tik.Stop()
	for {
		select {
		case k := <-y.kuyruk:
			toplu = append(toplu, k)
			if len(toplu) >= y.topluBoyut {
				y.gonderVeKaydet(toplu)
				toplu = toplu[:0]
			}
		case <-tik.C:
			if len(toplu) > 0 {
				y.gonderVeKaydet(toplu)
				toplu = toplu[:0]
			}
		}
	}
}

// arsivSatiri, OpenObserve'e giden tek satir. Alanlar redis.CanliKayit'in
// KENDISI (gomulu -- ikinci bir DTO yok, spec S8.2); yalnizca zaman ekseni
// icin _timestamp (mikrosaniye) eklenir. Yoksa OpenObserve ALIM zamanini
// kullanirdi ve toplu gonderim her kaydi 1 saniyeye kadar kaydirirdi.
type arsivSatiri struct {
	redis.CanliKayit
	Timestamp int64 `json:"_timestamp"`
}

// ingestYaniti, _json alim ucunun govdesi:
//
//	{"code":200,"status":[{"name":"dns_sorgulari","successful":3,"failed":0}]}
//
// Kismi redde OpenObserve "error" alanina NEDENI de yazar (orn. "Too
// old data, retention period is 30 days") -- eskiden bu metin hic
// okunmuyordu, yalnizca "failed" SAYISI kullanilip metin atiliyordu
// (bulgu 2b-8).
type ingestYaniti struct {
	Status []struct {
		Failed int    `json:"failed"`
		Error  string `json:"error"`
	} `json:"status"`
}

// gonder, bir toplu isi POST eder ve arsive YAZILAMAYAN kayit sayisini
// doner. HTTP 200 tek basina YETMEZ: OpenObserve satir basina reddi
// govdedeki "failed" ile bildirir.
func (y *OpenObserveYazici) gonder(toplu []redis.CanliKayit) (int, error) {
	satirlar := make([]arsivSatiri, len(toplu))
	for i, k := range toplu {
		satirlar[i] = arsivSatiri{CanliKayit: k, Timestamp: k.Zaman.UnixMicro()}
	}
	govde, err := json.Marshal(satirlar)
	if err != nil {
		return len(toplu), err
	}
	istek, err := http.NewRequest(http.MethodPost, y.ingestURL, bytes.NewReader(govde))
	if err != nil {
		return len(toplu), err
	}
	istek.Header.Set("Content-Type", "application/json")
	istek.SetBasicAuth(y.kullanici, y.parola)

	yanit, err := y.istemci.Do(istek)
	if err != nil {
		return len(toplu), err
	}
	defer yanit.Body.Close()
	if yanit.StatusCode < 200 || yanit.StatusCode >= 300 {
		return len(toplu), fmt.Errorf("HTTP %d", yanit.StatusCode)
	}

	var iy ingestYaniti
	if err := json.NewDecoder(yanit.Body).Decode(&iy); err != nil {
		return len(toplu), fmt.Errorf("alim yaniti cozulemedi: %w", err)
	}
	basarisiz := 0
	neden := ""
	for _, s := range iy.Status {
		basarisiz += s.Failed
		if neden == "" && s.Error != "" {
			neden = s.Error
		}
	}
	if basarisiz > 0 {
		y.kismiRedNedeniLogla(neden)
		return basarisiz, fmt.Errorf("%d kayit reddedildi", basarisiz)
	}
	return 0, nil
}

// kismiRedNedeniLogla, OpenObserve'un kismi redde dondurdugu "error"
// metnini (ilk 200 karakter) loglar. gonderVeKaydet'teki hatada/basarili
// GECISI logu (satir basi, OpenObserve TAMAMEN kapaliyken bir kez basar)
// kismi redlerde SURER kalirsa hic tekrarlanmaz -- bu AYRI log, AYNI
// neden art arda gelirse dakikada bir kez tekrarlanir; neden DEGISIRSE
// hemen loglanir.
func (y *OpenObserveYazici) kismiRedNedeniLogla(neden string) {
	if neden == "" {
		return
	}
	if len(neden) > 200 {
		neden = neden[:200]
	}
	simdi := time.Now()
	if neden == y.sonRedNedeni && simdi.Sub(y.sonRedNedeniZamani) < time.Minute {
		return
	}
	y.sonRedNedeni = neden
	y.sonRedNedeniZamani = simdi
	log.Warningf("openobserve kismi red: %s", neden)
}

// gonderVeKaydet, gonderir, kaybi sayar ve YALNIZCA DURUM DEGISINCE loglar:
// OpenObserve kapaliyken her saniye bir satir basmak logu bogardi.
func (y *OpenObserveYazici) gonderVeKaydet(toplu []redis.CanliKayit) {
	kayip, err := y.gonder(toplu)
	y.dusurulen.Add(uint64(kayip))
	if err != nil {
		if !y.hatada.Swap(true) {
			log.Warningf("openobserve'e yazilamadi (%v) -- arsiv kayitlari dusuyor, DNS etkilenmiyor", err)
		}
		return
	}
	if y.hatada.Swap(false) {
		log.Infof("openobserve'e yazim yeniden basarili (toplam dusen: %d)", y.Dusurulen())
	}
}

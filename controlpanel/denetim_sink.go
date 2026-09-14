package controlpanel

import (
	"runtime/debug"
	"sync"
	"sync/atomic"

	"github.com/aydemirbrkay/coredns-lab/storage"
)

// denetimKanalTamponu, denetim gonderim kanalinin tampon boyutu. Denetim
// hacmi DNS sorgu hacminden cok dusuk (kullanici basina birkac giris/
// cikis/islem), 256 comert bir pay birakiyor.
const denetimKanalTamponu = 256

// denetimSink, denetim kaydinin OpenObserve kopyasini (storage.Store.
// DenetimYaz) istek yolundan AYIRIR (Gorev 9c inceleme Bulgu 2).
//
// auth.Store.Denetle senkron ve HIZLI (yerel SQLite + dosya) ama
// EkDenetimYazici uzerinden buraya baglanan OpenObserve gonderimi bir ag
// cagrisi (Ingest, ingestZamanAsimi=15sn, bkz. storage/openobserve.go).
// Kanca dogrudan store.DenetimYaz cagirsaydi HER giris/parola_degistir/
// kullanici_ekle/vb. istegi OpenObserve yavaslarsa ya da asilirsa 15
// saniyeye kadar bloklanirdi -- Bulgu 1 duzeltmesi bunu daha kotu hale
// getirir, cunku artik TUM denetim olaylari (yalnizca 3 degil, 16) bu
// yoldan geciyor.
//
// querylog.Sink (querylog/sink.go) ile AYNI desen: kucuk tamponlu kanal +
// tek isci goroutine. TEK FARK: querylog.Sink kanal doluysa DNS kaydini
// dusurebilir (yuksek hacim, istatistiksel bir kayip kabul edilebilir);
// burada denetim kaydi bir guvenlik izi oldugu icin KAYIP KABUL EDILEMEZ --
// kanal doluysa kayit Ingest'i HIC denemeden dogrudan diske kuyruklanir
// (bkz. Push, storage.Store.DenetimKuyrukla).
type denetimSink struct {
	store *storage.Store
	ch    chan denetimOlayi

	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
	started  atomic.Bool
}

type denetimOlayi struct {
	kullanici, eylem, detay, ip string
}

// yeniDenetimSink, isci goroutine'ini BASLATMADAN tamponu kurar (bkz.
// Start). tampon parametresi testlerin kucuk bir deger vererek "kanal
// dolu" senaryosunu deterministik uretebilmesi icin ayri tutuluyor;
// uretimde denetimKanalTamponu kullanilir (bkz. setup.go).
func yeniDenetimSink(store *storage.Store, tampon int) *denetimSink {
	return &denetimSink{
		store: store,
		ch:    make(chan denetimOlayi, tampon),
		stop:  make(chan struct{}),
		done:  make(chan struct{}),
	}
}

// Start, isci goroutine'ini baslatir. nil alicida ve tekrar cagrildiginda
// guvenli -- querylog.Sink.Start ile AYNI desen (atomic CompareAndSwap:
// Start OnStartup'tan, Close OnShutdown'dan cagrilir, farkli goroutine'ler).
func (d *denetimSink) Start() {
	if d == nil || !d.started.CompareAndSwap(false, true) {
		return
	}
	go d.run()
}

// Push, denetim olayini gonderim kanalina birakir. auth.Store.
// EkDenetimYazici'ye baglanan fonksiyon TAM OLARAK bu (bkz. setup.go).
//
// ASLA BLOKLAMAZ ve kaydi ASLA DUSURMEZ: kanal DOLUYSA (isci ag zaman
// asimina takilmis olabilir) Ingest'i hic denemeden dogrudan diske
// kuyruklar -- bkz. storage.Store.DenetimKuyrukla (yalnizca yerel dosya
// yazmasi, ag'a hic dokunmaz, bu yuzden burada da bloklama riski yok).
func (d *denetimSink) Push(kullanici, eylem, detay, ip string) {
	if d == nil {
		return
	}
	select {
	case d.ch <- denetimOlayi{kullanici, eylem, detay, ip}:
	default:
		if d.store != nil {
			d.store.DenetimKuyrukla(kullanici, eylem, detay, ip)
		}
	}
}

// Close, kalan kayitlari yazip isci goroutine'ini durdurur. nil aliciyla ve
// hic Start edilmemisse guvenli -- querylog.Sink.Close ile AYNI desen.
func (d *denetimSink) Close() {
	if d == nil || !d.started.Load() {
		return
	}
	d.stopOnce.Do(func() { close(d.stop) })
	<-d.done
}

func (d *denetimSink) run() {
	defer close(d.done)
	// Panik olursa paneli/DNS'i dusurmek yerine denetim OpenObserve
	// gonderimini durduruyoruz -- SQLite/dosya kopyalari (auth.Store.
	// Denetle'nin kendi hedefleri) bundan ETKILENMEZ, cunku kanca Denetle
	// TAMAMLANDIKTAN SONRA cagrilir.
	if guvenliCalistirDenetim("denetim sink", d.dongu) {
		log.Errorf("denetim OpenObserve gonderimi durduruldu; SQLite/dosya kopyalari calismaya devam ediyor")
	}
}

func (d *denetimSink) dongu() {
	for {
		select {
		case e := <-d.ch:
			d.yaz(e)

		case <-d.stop:
			// Kapanmadan once kuyrukta (kanalda) kalanlari bosalt --
			// querylog.Sink.dongu ile AYNI desen.
		drain:
			for {
				select {
				case e := <-d.ch:
					d.yaz(e)
				default:
					break drain
				}
			}
			return
		}
	}
}

func (d *denetimSink) yaz(e denetimOlayi) {
	if d.store == nil {
		return
	}
	d.store.DenetimYaz(e.kullanici, e.eylem, e.detay, e.ip)
}

// guvenliCalistirDenetim, f'yi calistirir ve paniklerse sureci oldurmek
// yerine loglar. Donen deger: panik olustu mu.
//
// querylog/sink.go:guvenliCalistir ile AYNI gerekce (bir goroutine'deki
// kurtarilmamis panik TUM sureci oldurur, CoreDNS'in kendi recover'i
// yalnizca ServeDNS yiginini kapsar) ama KOPYA: controlpanel querylog
// paketini import ETMIYOR (katmanlama, dongusel import da olustururdu),
// bu yuzden oradaki unexported yardimciyi dogrudan kullanamiyoruz.
func guvenliCalistirDenetim(ad string, f func()) (paniklendi bool) {
	defer func() {
		if r := recover(); r != nil {
			paniklendi = true
			log.Errorf("%s paniklendi, kurtarildi: %v", ad, r)
			log.Errorf("yigin izi: %s", debug.Stack())
		}
	}()
	f()
	return false
}

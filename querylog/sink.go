package querylog

import (
	"errors"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// Sink, ServeDNS ile veritabani arasindaki tamponu yonetir.
//
// ALTIN KURAL: ServeDNS icinde asla db.Exec cagirma. DNS gecikmeye cok
// duyarli; bir SQLite yazmasi onlarca milisaniye surebilir. Bunun yerine
// kayit tamponlu bir kanala birakilir, arka plandaki goroutine toplu yazar.
// Birkac kayit kaybetmek, DNS'i yavaslatmaktan iyidir.
type Sink struct {
	ch        chan storage.Event
	store     *storage.Store
	bus       *state.EventBus
	batchSize int
	flush     time.Duration

	dropped     atomic.Uint64 // kuyruk dolu oldugu icin atilan
	written     atomic.Uint64 // OpenObserve'e basariyla yazilan
	failed      atomic.Uint64 // GERCEKTEN kaybolan (kuyruk yok ya da kuyruk da basarisiz)
	kuyruklanan atomic.Uint64 // OpenObserve'e ulasilamadi ama diske kuyuklandi -- kayip DEGIL
	reported    uint64        // en son loglanan dropped degeri

	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
	started  atomic.Bool
}

// NewSink, yazici tamponunu kurar. Start cagrilmadan yazma baslamaz.
func NewSink(store *storage.Store, bus *state.EventBus, buffer, batchSize int, flush time.Duration) *Sink {
	return &Sink{
		ch:        make(chan storage.Event, buffer),
		store:     store,
		bus:       bus,
		batchSize: batchSize,
		flush:     flush,
		stop:      make(chan struct{}),
		done:      make(chan struct{}),
	}
}

func (s *Sink) Start() {
	// atomic: Start OnStartup'tan, Close OnShutdown'dan cagriliyor ve
	// bunlar farkli goroutine'ler. Duz bool'da Close yaris kazanip
	// started=false gorurse drenaj YAPMADAN doner ve tamponda bekleyen
	// binlerce kayit sessizce kaybolur.
	if s == nil || !s.started.CompareAndSwap(false, true) {
		return
	}
	go s.run()
}

// Push, kaydi kuyruga birakir. select + default sayesinde ASLA BLOKLAMAZ.
func (s *Sink) Push(e storage.Event) {
	if s == nil {
		return
	}
	select {
	case s.ch <- e:
	default:
		s.dropped.Add(1)
	}
}

// Close, kalan kayitlari yazip arka plan goroutine'ini durdurur.
func (s *Sink) Close() {
	if s == nil || !s.started.Load() {
		return
	}
	s.stopOnce.Do(func() { close(s.stop) })
	<-s.done
}

// Stats, tanilama sayaclari.
//
// nil alici guvenli: veritabani acilamadiysa sink hic olusturulmuyor
// (bkz. setup.go) ama panel saglik ucundan yine sorulabilir.
//
// failed VE kuyruklanan AYRI: failed GERCEKTEN kaybolan kayitlari sayar,
// kuyruklanan ise OpenObserve'e ulasilamadi ama diske yazildigi icin
// gonderilmeyi bekleyen kayitlari. Ikisini birlestirmek "kuyruk zaten dolu
// oldugu icin panel her zaman kirmizi" yanlis izlenimini verirdi -- oysa
// kuyruklama TAM OLARAK kuyrugun var olma sebebi.
func (s *Sink) Stats() (written, dropped, failed, kuyruklanan uint64) {
	if s == nil {
		return 0, 0, 0, 0
	}
	return s.written.Load(), s.dropped.Load(), s.failed.Load(), s.kuyruklanan.Load()
}

// guvenliCalistir, f'yi calistirir ve paniklerse sureci oldurmek yerine
// loglar. Donen deger: panik olustu mu.
//
// Neden gerekli: Go'da bir goroutine'deki kurtarilmamis panik TUM sureci
// oldurur. CoreDNS'in kendi recover'i yalnizca Server.ServeDNS cagri
// yigininda calisir, ayri goroutine'leri KORUMAZ. Yani sink'te (bozuk DB
// sayfasi, disk hatasi, surucu kusuru) olusacak bir panik evin DNS'ini
// tamamen dusururdu: kayit tutma hatasi internet kesintisine donusurdu.
func guvenliCalistir(ad string, f func()) (paniklendi bool) {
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

func (s *Sink) run() {
	defer close(s.done)

	// Panik olursa DNS'i dusurmek yerine yazmayi durduruyoruz. Sorgular
	// cozulmeye devam eder, yalnizca kayit tutulmaz -- dogru oncelik.
	if guvenliCalistir("querylog yazici", s.dongu) {
		log.Errorf("kayit tutma durduruldu; DNS calismaya devam ediyor")
	}
}

func (s *Sink) dongu() {

	batch := make([]storage.Event, 0, s.batchSize)
	ticker := time.NewTicker(s.flush)
	defer ticker.Stop()

	for {
		select {
		case e := <-s.ch:
			// Canli akisi (M3/SSE) beklettirmemek icin olayi hemen yayinla,
			// diske yazmayi toplu yap.
			if s.bus != nil {
				s.bus.Publish(e)
			}
			batch = append(batch, e)
			if len(batch) >= s.batchSize {
				batch = s.writeBatch(batch)
			}

		case <-ticker.C:
			batch = s.writeBatch(batch)
			s.reportDropped()

		case <-s.stop:
			// Kapanmadan once kuyrukta kalanlari bosalt.
		drain:
			for {
				select {
				case e := <-s.ch:
					if s.bus != nil {
						s.bus.Publish(e)
					}
					batch = append(batch, e)
					if len(batch) >= s.batchSize {
						batch = s.writeBatch(batch)
					}
				default:
					break drain
				}
			}
			s.writeBatch(batch)
			w, d, f, k := s.Stats()
			log.Infof("kapaniyor: %d kayit yazildi, %d dusuruldu, %d hatali, %d kuyruklandi", w, d, f, k)
			return
		}
	}
}

// writeBatch, biriken kayitlari tek transaction'da yazar ve tamponu sifirlar.
func (s *Sink) writeBatch(batch []storage.Event) []storage.Event {
	if len(batch) == 0 {
		return batch
	}
	if s.store == nil {
		return batch[:0]
	}

	// WriteBatch OpenObserve'e ulasamazsa kayitlari DISKE KUYRUKLAR ve
	// errors.Is(err, storage.ErrKuyruklandi) ile isaretli bir hata doner --
	// bu GERCEK kayip DEGIL, ertelenmis gonderim. Ikisini ayirmazsak (eskiden
	// oldugu gibi tek "failed" sayaciyla) kuyruk TAM OLARAK isini yaptigi
	// anda panel ve loglar surekli "kayit kayboldu" derdi.
	yazilan, err := s.store.WriteBatch(batch)
	s.written.Add(uint64(yazilan))
	if err != nil {
		kayip := uint64(len(batch) - yazilan)
		if errors.Is(err, storage.ErrKuyruklandi) {
			s.kuyruklanan.Add(kayip)
			log.Warningf("openobserve'e ulasilamadi, %d/%d kayit diske kuyuklandi (kayip degil, sonra gonderilecek): %v",
				kayip, len(batch), err)
		} else {
			s.failed.Add(kayip)
			log.Errorf("yazma hatasi (%d/%d kayit kayboldu): %v",
				kayip, len(batch), err)
		}
	}
	return batch[:0]
}

// reportDropped, kuyruk tasmasini periyodik olarak bildirir. Push'un icinde
// loglamak sicak yolu yavaslatirdi.
func (s *Sink) reportDropped() {
	d := s.dropped.Load()
	if d == s.reported {
		return
	}
	log.Warningf("kuyruk dolu: toplam %d kayit dusuruldu (buffer degerini artir)", d)
	s.reported = d
}

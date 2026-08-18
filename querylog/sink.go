package querylog

import (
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

	dropped  atomic.Uint64 // kuyruk dolu oldugu icin atilan
	written  atomic.Uint64 // diske yazilan
	failed   atomic.Uint64 // yazma hatasi yuzunden kaybolan
	reported uint64        // en son loglanan dropped degeri

	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
	started  bool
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
	if s == nil || s.started {
		return
	}
	s.started = true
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
	if s == nil || !s.started {
		return
	}
	s.stopOnce.Do(func() { close(s.stop) })
	<-s.done
}

// Stats, tanilama sayaclari. M3'te panelde gosterilebilir.
func (s *Sink) Stats() (written, dropped, failed uint64) {
	return s.written.Load(), s.dropped.Load(), s.failed.Load()
}

func (s *Sink) run() {
	defer close(s.done)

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
			w, d, f := s.Stats()
			log.Infof("kapaniyor: %d kayit yazildi, %d dusuruldu, %d hatali", w, d, f)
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

	if err := s.store.WriteBatch(batch); err != nil {
		s.failed.Add(uint64(len(batch)))
		log.Errorf("toplu yazma basarisiz (%d kayit): %v", len(batch), err)
	} else {
		s.written.Add(uint64(len(batch)))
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

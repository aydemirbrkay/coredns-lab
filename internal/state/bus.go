package state

import (
	"sync"
	"sync/atomic"

	"github.com/aydemirbrkay/coredns-lab/storage"
)

// subBuffer, her abonenin kanal kapasitesi. Yavas bir abone (or. donmus bir
// tarayici sekmesi) yayinlayiciyi bloklamasin diye tamponlu.
const subBuffer = 256

// EventBus, basit bir yayin (fan-out) mekanizmasi. Abone kanallari tutar,
// yeni olay geldiginde hepsine BLOKLAMADAN gonderir.
//
// M3'teki SSE canli akisi bunu kullanacak. Kutuphane gerekmiyor.
type EventBus struct {
	mu      sync.RWMutex
	subs    map[chan storage.Event]struct{}
	closed  bool
	dropped atomic.Uint64
}

func NewEventBus() *EventBus {
	return &EventBus{subs: make(map[chan storage.Event]struct{})}
}

// Subscribe, yeni bir abone kanali acar. Cagiran taraf isi bitince
// Unsubscribe cagirmak zorunda, yoksa kanal sizar.
func (b *EventBus) Subscribe() chan storage.Event {
	ch := make(chan storage.Event, subBuffer)

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		close(ch)
		return ch
	}
	b.subs[ch] = struct{}{}
	return ch
}

func (b *EventBus) Unsubscribe(ch chan storage.Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.subs[ch]; !ok {
		return
	}
	delete(b.subs, ch)
	close(ch)
}

// Publish, olayi tum abonelere gonderir. Kanali dolu olan abone o olayi
// kacirir -- DNS yolunu yavaslatmaktansa bir satir kaybetmek yeglenir.
func (b *EventBus) Publish(e storage.Event) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	for ch := range b.subs {
		select {
		case ch <- e:
		default:
			b.dropped.Add(1)
		}
	}
}

// Dropped, abone kanali dolu oldugu icin dusurulen olay sayisi.
func (b *EventBus) Dropped() uint64 { return b.dropped.Load() }

// Subscribers, aktif abone sayisi.
func (b *EventBus) Subscribers() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subs)
}

func (b *EventBus) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for ch := range b.subs {
		delete(b.subs, ch)
		close(ch)
	}
}

package state

import (
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/storage"
)

func TestBusDeliversToAllSubscribers(t *testing.T) {
	b := NewEventBus()
	a := b.Subscribe()
	c := b.Subscribe()

	if b.Subscribers() != 2 {
		t.Fatalf("abone sayisi %d, 2 bekleniyordu", b.Subscribers())
	}

	b.Publish(storage.Event{QName: "instagram.com"})

	for i, ch := range []chan storage.Event{a, c} {
		select {
		case e := <-ch:
			if e.QName != "instagram.com" {
				t.Errorf("abone %d yanlis olay aldi: %+v", i, e)
			}
		case <-time.After(time.Second):
			t.Errorf("abone %d olay almadi", i)
		}
	}
}

// En kritik davranis: dolu bir abone kanali yayinlayiciyi BLOKLAMAMALI.
// Bloklarsa DNS yolundaki sink goroutine'i durur.
func TestPublishNeverBlocks(t *testing.T) {
	b := NewEventBus()
	ch := b.Subscribe()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < subBuffer*3; i++ {
			b.Publish(storage.Event{QName: "yuk.com"})
		}
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Publish blokladi")
	}

	if b.Dropped() == 0 {
		t.Error("kanal tasmasina ragmen dropped sayaci artmadi")
	}
	if len(ch) != subBuffer {
		t.Errorf("kanal doluluğu %d, %d bekleniyordu", len(ch), subBuffer)
	}
}

func TestUnsubscribeStopsDelivery(t *testing.T) {
	b := NewEventBus()
	ch := b.Subscribe()
	b.Unsubscribe(ch)

	if b.Subscribers() != 0 {
		t.Errorf("abone sayisi %d, 0 bekleniyordu", b.Subscribers())
	}
	if _, ok := <-ch; ok {
		t.Error("kanal kapatilmamis")
	}

	// Ikinci Unsubscribe panik atmamali (kapali kanali tekrar kapatma).
	b.Unsubscribe(ch)
	// Abonesi kalmayan bus'a yayin yapmak da guvenli olmali.
	b.Publish(storage.Event{QName: "x.com"})
}

func TestCloseIsIdempotent(t *testing.T) {
	b := NewEventBus()
	ch := b.Subscribe()
	b.Close()
	b.Close()

	if _, ok := <-ch; ok {
		t.Error("Close abone kanalini kapatmadi")
	}
	// Kapandiktan sonra abone olmak kapali kanal dondurmeli, panik degil.
	if _, ok := <-b.Subscribe(); ok {
		t.Error("kapali bus acik kanal dondurdu")
	}
}

package querylog

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

func newTestSink(t *testing.T, buffer, batch int, flush time.Duration) (*Sink, *storage.Store, *state.EventBus) {
	t.Helper()

	store, err := storage.Open(filepath.Join(t.TempDir(), "sink.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	bus := state.NewEventBus()
	return NewSink(store, bus, buffer, batch, flush), store, bus
}

func TestSinkWritesToStore(t *testing.T) {
	s, store, _ := newTestSink(t, 128, 4, 50*time.Millisecond)
	s.Start()

	for i := 0; i < 10; i++ {
		s.Push(storage.Event{
			TS: time.Now(), ClientIP: "192.168.1.50",
			QName: "instagram.com", QType: "A", Rcode: "NOERROR",
		})
	}
	s.Close() // kalanlari diske doker

	got, err := store.Query(storage.QueryFilter{Limit: 100})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(got) != 10 {
		t.Errorf("%d kayit yazildi, 10 bekleniyordu", len(got))
	}

	written, dropped, failed := s.Stats()
	if written != 10 || dropped != 0 || failed != 0 {
		t.Errorf("sayaclar: written=%d dropped=%d failed=%d", written, dropped, failed)
	}
}

// Altin kural testi: kuyruk dolu olsa bile Push bloklamamali, cunku Push
// ServeDNS'in icinden cagriliyor.
func TestPushNeverBlocksWhenFull(t *testing.T) {
	s, _, _ := newTestSink(t, 4, 4, time.Hour)
	// Start CAGIRILMIYOR: kuyrugu bosaltan kimse yok, kesin dolacak.

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 100; i++ {
			s.Push(storage.Event{QName: "yuk.com"})
		}
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Push blokladi - DNS yolu kilitlenirdi")
	}

	if _, dropped, _ := s.Stats(); dropped != 96 {
		t.Errorf("dropped = %d, 96 bekleniyordu (100 push - 4 kapasite)", dropped)
	}
}

func TestSinkPublishesToBus(t *testing.T) {
	s, _, bus := newTestSink(t, 128, 256, 50*time.Millisecond)
	ch := bus.Subscribe()
	defer bus.Unsubscribe(ch)

	s.Start()
	defer s.Close()

	s.Push(storage.Event{TS: time.Now(), QName: "tiktok.com"})

	select {
	case e := <-ch:
		if e.QName != "tiktok.com" {
			t.Errorf("yanlis olay yayinlandi: %+v", e)
		}
	case <-time.After(2 * time.Second):
		// Canli akis batch'i beklememeli; olay kanaldan cikar cikmaz
		// yayinlanmali.
		t.Fatal("olay bus'a yayinlanmadi")
	}
}

func TestSinkFlushesOnInterval(t *testing.T) {
	s, store, _ := newTestSink(t, 128, 1000, 50*time.Millisecond)
	s.Start()
	defer s.Close()

	// batch (1000) asla dolmayacak; yaziyi tetikleyen tek sey zamanlayici.
	s.Push(storage.Event{TS: time.Now(), QName: "example.com"})

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		got, err := store.Query(storage.QueryFilter{Limit: 10})
		if err != nil {
			t.Fatalf("Query: %v", err)
		}
		if len(got) == 1 {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Error("flush suresi gectigi halde kayit diske yazilmadi")
}

func TestNilSinkIsSafe(t *testing.T) {
	var s *Sink
	s.Push(storage.Event{QName: "x.com"})
	s.Start()
	s.Close()
}

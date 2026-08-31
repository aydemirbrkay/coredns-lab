package querylog

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
	"github.com/aydemirbrkay/coredns-lab/storage/observetest"
)

// newTestSink, dns_queries artik OpenObserve'de oldugu icin (bkz. Gorev 6b)
// SQLite deposunu bir sahte OpenObserve sunucusuyla baglayarak kurar --
// aksi halde Sink'in yazdigi her kayit ve testin okudugu her Query,
// storage.ErrObserveYok ile patlar.
func newTestSink(t *testing.T, buffer, batch int, flush time.Duration) (*Sink, *storage.Store, *state.EventBus) {
	t.Helper()

	store, err := storage.Open(filepath.Join(t.TempDir(), "sink.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	sunucu := observetest.Yeni(t)
	kuyruk, err := storage.YeniKuyruk(filepath.Join(t.TempDir(), "spool"), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	istemci := storage.YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	store.OpenObserveBagla(istemci, kuyruk, "dns_queries", "audit")

	bus := state.NewEventBus()
	return NewSink(store, bus, nil, buffer, batch, flush), store, bus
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

	written, dropped, failed, kuyruklanan := s.Stats()
	if written != 10 || dropped != 0 || failed != 0 || kuyruklanan != 0 {
		t.Errorf("sayaclar: written=%d dropped=%d failed=%d kuyruklanan=%d",
			written, dropped, failed, kuyruklanan)
	}
}

// Gorev 6b duzeltmesi: OpenObserve'e ulasilamayip kayitlar KUYRUGA
// alindiginda (storage.ErrKuyruklandi) bu "failed" DEGIL "kuyruklanan"
// sayilmali. Onceden ikisi ayni sayaca giriyordu ve panel/loglar kuyrugun
// tam olarak isini yaptigi anda "kayit kayboldu" diyordu.
func TestSinkKuyruklananFailedSayilmaz(t *testing.T) {
	dizin := t.TempDir()
	store, err := storage.Open(filepath.Join(dizin, "sink.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	// Ulasilamayan adres: baglanti reddi (kesin hata), sahte sunucu YOK.
	istemci := storage.YeniObserveIstemci("http://127.0.0.1:1", "default", "u", "p")
	kuyruk, err := storage.YeniKuyruk(filepath.Join(dizin, "spool"), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	store.OpenObserveBagla(istemci, kuyruk, "dns_queries", "audit")

	bus := state.NewEventBus()
	s := NewSink(store, bus, nil, 128, 4, 50*time.Millisecond)
	s.Start()
	s.Push(storage.Event{TS: time.Now(), ClientIP: "10.0.0.1", QName: "a.com"})
	s.Close()

	written, dropped, failed, kuyruklanan := s.Stats()
	if failed != 0 {
		t.Errorf("failed = %d, kuyruklanan kayit failed SAYILMAMALI", failed)
	}
	if kuyruklanan != 1 {
		t.Errorf("kuyruklanan = %d, 1 bekleniyordu", kuyruklanan)
	}
	if written != 0 || dropped != 0 {
		t.Errorf("written=%d dropped=%d, ikisi de 0 olmaliydi", written, dropped)
	}

	d, err := kuyruk.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}
	if len(d) != 1 {
		t.Fatalf("kayit kuyruga yazilmadi: %d dosya", len(d))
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

	if _, dropped, _, _ := s.Stats(); dropped != 96 {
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

// K5: Go'da bir goroutine'deki kurtarilmamis panik TUM sureci oldurur.
// CoreDNS'in kendi recover'i yalnizca ServeDNS cagri yiginini korur, ayri
// goroutine'leri korumaz -- yani sink'teki bir panik evin DNS'ini
// dusururdu.
func TestGuvenliCalistirPanigiYutar(t *testing.T) {
	paniklendi := guvenliCalistir("test", func() {
		panic("kasitli panik")
	})
	if !paniklendi {
		t.Error("panik bildirilmedi")
	}

	// Panik yutuldugu icin buraya ulasabiliyoruz; ulasamasaydik surec
	// coktan olmustu.
	if p := guvenliCalistir("test", func() {}); p {
		t.Error("paniklemeyen fonksiyon icin panik bildirildi")
	}
}

// K4: veritabani acilamazsa querylog artik plugin.Error dondurmuyor, sink
// nil kaliyor. Nil sink uzerindeki her cagri guvenli olmali, yoksa DNS
// yolunda panik olur.
func TestNilSinkGuvenli(t *testing.T) {
	var s *Sink
	s.Start()
	s.Push(storage.Event{QName: "ornek.com"})
	s.Close()
	if w, d, f, k := s.Stats(); w != 0 || d != 0 || f != 0 || k != 0 {
		t.Errorf("nil sink sayaclari sifir olmaliydi: %d %d %d %d", w, d, f, k)
	}
}

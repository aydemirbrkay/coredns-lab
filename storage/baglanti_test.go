package storage

import (
	"sync"
	"testing"
)

// OpenObserveBagla, o2/kuyruk/stream alanlarini yaziyor; panel ise
// KuyrukDurumu ile ayni alanlari HTTP goroutine'inden okuyor.
//
// Tetiklenme senaryosu: acilista state.Init basarisiz olur (dosya kilitli,
// disk dolu) -> OpenObserve hic baglanmaz. Panel dinleyicisi SUREC OMURLU
// oldugu icin (controlpanel/setup.go) reload'da kapanmaz ve istek servis
// etmeye devam eder. Operator sorunu duzeltip reload edince yeni instance
// OpenObserveBagla'yi cagirir -- tam o sirada gelen bir /api/health istegi
// ayni alanlari okur. Aralarinda happens-before kenari yoktur.
//
// Bu test -race altinda kosuyor; alanlar korunmazsa CI kirmizi olur.
func TestOpenObserveBaglaEszamanliOkumaylaGuvenli(t *testing.T) {
	s := newTestStore(t)

	kuyruk, err := YeniKuyruk(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	o2 := YeniObserveIstemci("http://127.0.0.1:1", "default", "u", "p")

	var wg sync.WaitGroup
	dur := make(chan struct{})

	// Panel tarafi: saglik ucunu doven okuyucular.
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-dur:
					return
				default:
				}
				_, _ = s.KuyrukDurumu()
			}
		}()
	}

	// Kurulum tarafi: reload'da yeniden baglama.
	for i := 0; i < 50; i++ {
		s.OpenObserveBagla(o2, kuyruk, "dns_queries", "audit")
	}

	close(dur)
	wg.Wait()
}

// testStore, OpenObserve baglantisi kurulmus bir Store uretir.
//
// Alanlar artik tek bir atomik anlik goruntude tutuldugu icin (bkz.
// o2Baglanti) testler struct literal'i ile dogrudan dolduramiyor;
// baglama URETIM YOLUYLA, OpenObserveBagla uzerinden yapiliyor -- bu
// ayni zamanda testlerin gercek kurulum yolunu kullanmasini sagliyor.
func testStore(o2 *ObserveIstemci, kuyruk *Kuyruk, stream, denetimStream string) *Store {
	s := &Store{}
	s.OpenObserveBagla(o2, kuyruk, stream, denetimStream)
	return s
}

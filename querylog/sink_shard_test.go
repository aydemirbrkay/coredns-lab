package querylog

import (
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/storage"
)

// GRUP 7.2: shardIcin DETERMINISTIK olmali -- ayni istemci IP'si HER
// ZAMAN ayni shard'a gitmeli, aksi halde ayni cihazin ardisik sorgulari
// farkli shard'larda BATCH sirasini bozar (bu onemli degil ama kod
// TESTLENEBILIR ve TAHMIN EDILEBILIR olmali).
func TestShardIcinDeterministik(t *testing.T) {
	for _, ip := range []string{"192.168.1.50", "10.0.0.1", ""} {
		a := shardIcin(ip)
		b := shardIcin(ip)
		if a != b {
			t.Errorf("shardIcin(%q) tutarsiz: %d != %d", ip, a, b)
		}
		if a >= sinkShardSayisi {
			t.Errorf("shardIcin(%q) = %d, [0,%d) araliginda olmaliydi", ip, a, sinkShardSayisi)
		}
	}
}

// Farkli istemci IP'leri farkli shard'lara DAGILMALI -- hepsi ayni
// shard'a duserse paralellik hicbir fayda saglamaz. Kesin bir cakismasiz
// dagilim garanti edilemez (hash carpismasi teorik olarak mumkun) ama
// makul sayida farkli IP en az BIRDEN FAZLA shard kullanmali.
func TestShardIcinFarkliIplerDagilir(t *testing.T) {
	gorulen := map[uint32]bool{}
	for i := 0; i < 100; i++ {
		ip := "10.0." + string(rune('a'+i%26)) + "." + string(rune('a'+(i/26)%26))
		gorulen[shardIcin(ip)] = true
	}
	if len(gorulen) < 2 {
		t.Errorf("100 farkli IP yalnizca %d shard'a dagildi, en az 2 beklenirdi", len(gorulen))
	}
}

// SHARDLI Sink, FARKLI istemci IP'lerinden gelen olaylari da (hepsi ayni
// tek kanaldan degil, kendi shard'larindan) DOGRU sekilde depoya
// yazmali -- sharding'in kendisi veri kaybina yol acmamali.
func TestSinkFarkliIstemcilerdenGelenOlaylariYazar(t *testing.T) {
	s, store, _ := newTestSink(t, 128, 4, 50*time.Millisecond)
	s.Start()

	const n = 50
	for i := 0; i < n; i++ {
		s.Push(storage.Event{
			TS:       time.Now(),
			ClientIP: "10.0.0." + string(rune('0'+i%10)),
			QName:    "ornek.com",
			QType:    "A",
			Rcode:    "NOERROR",
		})
	}
	s.Close()

	got, err := store.Query(storage.QueryFilter{Limit: 200})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(got) != n {
		t.Errorf("%d kayit yazildi, %d bekleniyordu", len(got), n)
	}

	written, dropped, _, _ := s.Stats()
	if written != n || dropped != 0 {
		t.Errorf("written=%d dropped=%d, written=%d dropped=0 bekleniyordu", written, dropped, n)
	}
}

// testSinkOlayiOku (yalniz testler icin), sink'in HANGI shard'ina
// dustugune bakmaksizin bir sonraki olayi okur. Start() cagrilmadigi
// icin arka plan goroutine'i yok, kanallardan DOGRUDAN okumak guvenli --
// eski (shardsiz) Sink'in tek kanalindan okuyan testlerin yerini alir.
func testSinkOlayiOku(t *testing.T, s *Sink) storage.Event {
	t.Helper()
	for _, sh := range s.shards {
		select {
		case e := <-sh.ch:
			return e
		default:
		}
	}
	t.Fatal("sink'e kayit dusmedi")
	return storage.Event{}
}

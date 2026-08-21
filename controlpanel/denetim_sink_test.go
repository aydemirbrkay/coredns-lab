package controlpanel

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/storage"
)

// Bu dosya Gorev 9c inceleme Bulgu 2'yi test eder: DenetimYaz -> Ingest
// SENKRON calisiyordu ve HTTP handler'inin (auth.Store.Denetle ->
// EkDenetimYazici) icinden tetikleniyordu. OpenObserve asilirsa/yavaslarsa
// panel istegi ingestZamanAsimi'na (15sn, bkz. storage/openobserve.go)
// kadar bloklanirdi. denetimSink, querylog.Sink ile AYNI desenle (kucuk
// tamponlu kanal + tek isci goroutine) gonderimi istek yolundan ayirir.

// yeniHangingSunucu, cevap vermeyen (bitir() cagrilana kadar) bir HTTP
// sunucusu kurar. OpenObserve'un "asili kaldigi" durumu deterministik
// olarak taklit etmek icin -- gercekten 15sn zaman asimini beklemeden.
//
// bitir(), donen kapanis fonksiyonu, ONCE bekleyen istekleri serbest
// birakir SONRA sunucuyu kapatir. SIRA KRITIK: httptest.Server.Close()
// bekleyen istekler bitene kadar bloklar; serbest birakmadan cagrilsaydi
// SONSUZA kadar (test zaman asimina kadar) beklerdi.
//
// CAGIRAN SORUMLULUGU: testler bitir()'i sink.Close()'dan ONCE cagirmali
// (bkz. asagidaki testler) -- aksi halde sink.Close() kanalda kalan
// olaylari bosaltirken hala asili duran sunucuya Ingest atmaya calisir ve
// gercek ag zaman asimi (15sn) kadar bekler. Go'da defer LIFO calistigi
// icin dogru sira: "defer sink.Close()" ONCE, "defer bitir()" SONRA
// yazilmali (son yazilan ilk calisir).
func yeniHangingSunucu(t *testing.T) (url string, bitir func()) {
	t.Helper()
	release := make(chan struct{})
	var kapandi bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"code":200,"status":[]}`))
	}))
	bitir = func() {
		if kapandi {
			return
		}
		kapandi = true
		close(release)
		srv.Close()
	}
	// Guvenlik agi: test bitir()'i unutursa bile (orn. erken Fatal) sunucu
	// yine de kapanir -- ama bu durumda Close() gercek zaman asimini
	// bekleyebilir, bu yuzden testler ASIL kapanisi kendileri yapmali.
	t.Cleanup(bitir)
	return srv.URL, bitir
}

func yeniDenetimSinkTestStore(t *testing.T, sunucuURL string, kuyrukDizin string) *storage.Store {
	t.Helper()
	s, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })

	kuyruk, err := storage.YeniKuyruk(kuyrukDizin, 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	istemci := storage.YeniObserveIstemci(sunucuURL, "default", "u", "p")
	s.OpenObserveBagla(istemci, kuyruk, "dns_queries", "audit")
	return s
}

// Push, kanal BOS/BOSTA iken ASLA network cagrisi beklemeden hemen
// donmeli -- yalnizca kanala eleman biraktigi icin.
func TestDenetimSinkPushKanalBostaykenHemenDoner(t *testing.T) {
	url, bitir := yeniHangingSunucu(t)
	store := yeniDenetimSinkTestStore(t, url, filepath.Join(t.TempDir(), "spool"))

	sink := yeniDenetimSink(store, 256)
	sink.Start()
	defer sink.Close()
	defer bitir()

	basla := time.Now()
	sink.Push("yonetici1", "giris", "basarili", "10.0.0.5")
	sure := time.Since(basla)

	if sure > 200*time.Millisecond {
		t.Errorf("Push %s surdu, kanal bostayken aninda donmesi bekleniyordu", sure)
	}
}

// Isci gorevi kaptiktan sonra (Ingest'in cevabini ASILI SUNUCUDA bekliyor)
// bile, kanal DOLU olmadigi surece sonraki Push cagrilari hizli donmeli --
// bu, gonderimin istek yolundan gercekten AYRILDIGININ kaniti (Bulgu 2).
func TestDenetimSinkIsciAsilaKalanSunucudaBileSonrakiPushlarHizliDoner(t *testing.T) {
	url, bitir := yeniHangingSunucu(t)
	store := yeniDenetimSinkTestStore(t, url, filepath.Join(t.TempDir(), "spool"))

	sink := yeniDenetimSink(store, 256)
	sink.Start()
	defer sink.Close()
	defer bitir()

	// Ilk Push isciyi asili sunucuya gonderir (isci onu kanaldan hemen
	// alip DenetimYaz -> Ingest cagirir ve bitir() cagrilana kadar orada
	// takilir).
	sink.Push("yonetici1", "giris", "basarili", "10.0.0.5")

	// Iscinin kanaldan almasi icin kisa bir sure taniyoruz.
	time.Sleep(50 * time.Millisecond)

	basla := time.Now()
	for i := 0; i < 10; i++ {
		sink.Push("yonetici1", "giris", "basarili", "10.0.0.5")
	}
	sure := time.Since(basla)

	if sure > 500*time.Millisecond {
		t.Errorf("10 Push cagrisi %s surdu, isci asili sunucuda takiliyken bile hizli donmesi bekleniyordu", sure)
	}
}

// Kanal DOLU oldugunda (isci asili sunucuda takiliyken tampon da
// tukendiginde) kayit DUSURULMEMELI -- dogrudan diske kuyruklanmali. Bu,
// gorevin ana ilkesi: denetim kaydi sessizce kaybolmamali.
func TestDenetimSinkKanalDoluysaKayitDusurulmezDogrudanKuyruklanir(t *testing.T) {
	url, bitir := yeniHangingSunucu(t)
	spool := filepath.Join(t.TempDir(), "spool")
	store := yeniDenetimSinkTestStore(t, url, spool)

	// Tampon KUCUK (1): isciyi asili sunucuyla mesgul ettikten sonra
	// kanali hizla doldurabilelim.
	sink := yeniDenetimSink(store, 1)
	sink.Start()
	defer sink.Close()
	defer bitir()

	// 1) isciyi asili sunucuya gonder.
	sink.Push("kullanici-A", "giris", "basarili", "10.0.0.1")
	time.Sleep(50 * time.Millisecond) // isci kanaldan alsin

	// 2) kanalin tek yerini doldur.
	sink.Push("kullanici-B", "giris", "basarili", "10.0.0.2")

	// 3) kanal artik DOLU (isci mesgul, tampon dolu) -- bu kayit
	// DOGRUDAN kuyruga gitmeli, Ingest'i HIC denemeden.
	basla := time.Now()
	sink.Push("kullanici-C", "cikis", "", "10.0.0.3")
	sure := time.Since(basla)

	if sure > 200*time.Millisecond {
		t.Errorf("kanal doluyken Push %s surdu, hizli donmesi bekleniyordu", sure)
	}

	// kullanici-C'nin kaydi kuyrukta olmali (kayip degil).
	kuyruk, err := storage.YeniKuyruk(spool, 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	var bulundu bool
	// Kisa bir yoklama: dogrudan-kuyrukla yazma senkron oldugu icin Push
	// dondugunde dosya zaten diskte olmali, ama dosya sistemi
	// gecikmelerine karsi kisa bir toleransla okuyoruz.
	for i := 0; i < 20; i++ {
		dosyalar, err := kuyruk.Dosyalar()
		if err != nil {
			t.Fatalf("Dosyalar: %v", err)
		}
		for _, d := range dosyalar {
			kayitlar, err := storage.KuyruktanOku(d.Yol)
			if err != nil {
				continue
			}
			for _, k := range kayitlar {
				if k["kullanici"] == "kullanici-C" && k["eylem"] == "cikis" {
					bulundu = true
				}
			}
		}
		if bulundu {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !bulundu {
		t.Error("kanal doluyken dusen kayit kuyrukta bulunamadi -- kayit KAYBOLDU")
	}
}

// nil sink guvenli: store hic baglanmadiysa (setup.go'da state.Store() nil
// donerse) yeniDenetimSink hic cagrilmaz, ama Push/Start/Close nil aliciyla
// da panik atmamali -- querylog.Sink ile AYNI desen.
func TestDenetimSinkNilAliciGuvenli(t *testing.T) {
	var sink *denetimSink
	sink.Start()
	sink.Push("x", "y", "z", "1.2.3.4")
	sink.Close()
}

// Isci goroutine'inde panik olursa (orn. store nil oldugu icin
// store.DenetimYaz nil pointer dereference'la patlarsa) surec COKMEMELI --
// querylog.Sink.guvenliCalistir ile AYNI korumayi bekliyoruz. Close()
// panikten sonra da HIZLA donmeli (sonsuza kadar bloklanmamali).
func TestDenetimSinkIsciPaniklerseKurtarilirSurecCokmez(t *testing.T) {
	sink := yeniDenetimSink(nil, 8) // store nil -> DenetimYaz cagrisi panikler
	sink.Start()

	sink.Push("x", "giris", "", "1.2.3.4")

	kapandi := make(chan struct{})
	go func() {
		sink.Close()
		close(kapandi)
	}()
	select {
	case <-kapandi:
	case <-time.After(2 * time.Second):
		t.Fatal("Close() panikten sonra donmedi -- kurtarma calismiyor gibi")
	}
}

package state

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/storage"
)

// --------------------------------------------------------------------
// bus_test.go
// --------------------------------------------------------------------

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
		t.Errorf("kanal dolulugu %d, %d bekleniyordu", len(ch), subBuffer)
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

// --------------------------------------------------------------------
// init_test.go
// --------------------------------------------------------------------

// K4: Init eskiden sync.Once kullaniyordu ve BASARISIZ denemeyi de
// "yapildi" sayip hatayi kalici olarak onbellekliyordu. Veritabani gecici
// bir sebeple acilamadiysa (dosya kilitli, disk dolu) sorun duzeltilse
// bile reload kurtarmiyordu.
func TestInitHatasiKaliciDegil(t *testing.T) {
	// Once TempDir, sonra Close: t.Cleanup LIFO calisir, yani baglanti
	// dizin silinmeden ONCE kapanmali. Ters sirada Windows dosyayi acik
	// oldugu icin silemez.
	dizin := t.TempDir()
	t.Cleanup(func() { _ = Close() })

	// Var olmayan bir alt dizin: acilamaz.
	if err := Init(filepath.Join(dizin, "olmayan-dizin", "a.db")); err == nil {
		t.Fatal("gecersiz yol icin hata bekleniyordu")
	}
	if Ready() {
		t.Fatal("basarisiz Init sonrasi Ready true")
	}

	// Ayni surecte gecerli bir yolla yeniden denenebilmeli.
	yol := filepath.Join(dizin, "gercek.db")
	if err := Init(yol); err != nil {
		t.Fatalf("ikinci Init basarisiz: %v", err)
	}
	if !Ready() {
		t.Error("basarili Init sonrasi Ready false")
	}
	if KurulanDSN() != yol {
		t.Errorf("KurulanDSN = %q, beklenen %q", KurulanDSN(), yol)
	}

	// Ikinci kez cagrilinca ilk acilan dosya korunmali.
	if err := Init(filepath.Join(dizin, "baska.db")); err != nil {
		t.Fatalf("tekrar Init: %v", err)
	}
	if KurulanDSN() != yol {
		t.Errorf("dsn degisti: %q", KurulanDSN())
	}
}

// --------------------------------------------------------------------
// kural_test.go
// --------------------------------------------------------------------

// Panel bir kural yazdiginda dnsfilter'in bunu HEMEN gormesi gerekiyor:
// kullanici "engelle" dedikten sonra siteye hala girebiliyorsa ozellik
// calismiyor demektir. Yoklama (polling) yerine dogrudan bildirim --
// SinkSayaclariAyarla ile ayni kopru deseni, iki eklenti birbirini
// import etmesin diye.
func TestKurallariYenileKayitliIsleviCagirir(t *testing.T) {
	t.Cleanup(func() { KuralYenileyiciAyarla(nil) })

	var sayac int
	KuralYenileyiciAyarla(func() { sayac++ })

	KurallariYenile()
	KurallariYenile()

	if sayac != 2 {
		t.Errorf("yenileyici %d kez cagrildi, 2 olmaliydi", sayac)
	}
}

// Yenileyici kayitli DEGILSE (dnsfilter Corefile'da yok) panelin kural
// yazmasi PANIKLEMEMELI -- kural kaydedilir, yalnizca uygulayan yoktur.
func TestKurallariYenileKayitYokkenGuvenli(t *testing.T) {
	t.Cleanup(func() { KuralYenileyiciAyarla(nil) })
	KuralYenileyiciAyarla(nil)
	KurallariYenile() // panik atmamali
}

// CoreDNS reload'da dnsfilter yeniden kaydolur; eskisi degil YENISI
// cagrilmali, aksi halde bildirim olu bir eklentiye giderdi.
func TestKuralYenileyiciAyarlaSonKaydiKullanir(t *testing.T) {
	t.Cleanup(func() { KuralYenileyiciAyarla(nil) })

	var eski, yeni int
	KuralYenileyiciAyarla(func() { eski++ })
	KuralYenileyiciAyarla(func() { yeni++ })

	KurallariYenile()

	if eski != 0 {
		t.Errorf("eski yenileyici cagrildi (%d)", eski)
	}
	if yeni != 1 {
		t.Errorf("yeni yenileyici %d kez cagrildi, 1 olmaliydi", yeni)
	}
}

// Panel es zamanli istek servis ediyor; kayit ile cagri yarismalidir.
func TestKurallariYenileEszamanliGuvenli(t *testing.T) {
	t.Cleanup(func() { KuralYenileyiciAyarla(nil) })
	KuralYenileyiciAyarla(func() {})

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				KurallariYenile()
			}
		}()
	}
	for i := 0; i < 20; i++ {
		KuralYenileyiciAyarla(func() {})
	}
	wg.Wait()
}

// RELOAD SIRASI: caddy, YENI instance'in OnStartup'larini ESKI instance'i
// durdurmadan ONCE calistirir (projenin kendi deneyimi, bkz.
// controlpanel/setup.go:64 -- panel dinleyicisi tam bu yuzden surec
// omurlu tutuluyor).
//
// Dolayisiyla sira soyle: yeni kaydolur, SONRA eski kaydini kaldirir.
// Kaldirma kosulsuz olsaydi YENININ kaydini silerdi ve reload'dan sonra
// panelden yazilan kurallar filtreye HIC ulasmazdi -- kullanici
// "engelle" der, panel "tamam" der, site acilmaya devam ederdi.
func TestKaldirmaYeniKaydiEzmez(t *testing.T) {
	t.Cleanup(func() { KuralYenileyiciAyarla(nil) })

	var eski, yeni int
	eskiKaldir := KuralYenileyiciAyarla(func() { eski++ })
	KuralYenileyiciAyarla(func() { yeni++ }) // reload: yeni instance kaydoldu

	eskiKaldir() // eski instance simdi kapaniyor

	KurallariYenile()

	if yeni != 1 {
		t.Errorf("yeni yenileyici %d kez cagrildi, 1 olmaliydi -- kaydi ezilmis", yeni)
	}
	if eski != 0 {
		t.Errorf("eski yenileyici cagrildi (%d)", eski)
	}
}

// Kendi kaydini kaldiran son sahip gercekten temizlemeli.
func TestKaldirmaSonSahibiTemizler(t *testing.T) {
	t.Cleanup(func() { KuralYenileyiciAyarla(nil) })

	var sayac int
	kaldir := KuralYenileyiciAyarla(func() { sayac++ })
	kaldir()

	KurallariYenile()

	if sayac != 0 {
		t.Errorf("kaldirilan yenileyici cagrildi (%d)", sayac)
	}
}

// --------------------------------------------------------------------
// kuralmotoru_test.go
// --------------------------------------------------------------------

// controlpanel dnsfilter'i import ETMIYOR (ve etmemeli) -- kural motoru
// olcumleri de SinkSayaclari/PanikSayaclari ile AYNI kopru uzerinden
// gecmeli (bkz. docs/mimari-denetim-2026-09-06.md Bulgu 4).
func TestKuralMotoruAyarlanmadigindaSifirDoner(t *testing.T) {
	t.Cleanup(func() { KuralMotoruAyarla(nil) })
	KuralMotoruAyarla(nil)

	if d := KuralMotoru(); d != (KuralMotoruDurumu{}) {
		t.Errorf("kayit yokken sifir durum donmeliydi: %+v", d)
	}
}

func TestKuralMotoruKayitliOlcumuDoner(t *testing.T) {
	t.Cleanup(func() { KuralMotoruAyarla(nil) })
	KuralMotoruAyarla(func() KuralMotoruDurumu {
		return KuralMotoruDurumu{
			AlanAdiKurali: 7, ServisKurali: 2, KategoriKurali: 1,
			BenzeriKurali: 3, Siniflandirma: 2279, TrieDugum: 4102,
			SonYuklemeMS: 12.5,
		}
	})

	d := KuralMotoru()
	if d.AlanAdiKurali != 7 || d.Siniflandirma != 2279 || d.TrieDugum != 4102 {
		t.Errorf("kayitli olcum dogru donmedi: %+v", d)
	}
	if d.SonYuklemeMS != 12.5 {
		t.Errorf("SonYuklemeMS = %v, 12.5 olmaliydi", d.SonYuklemeMS)
	}
}

// --------------------------------------------------------------------
// openobserve_test.go
// --------------------------------------------------------------------

// OpenObserveBaglaTekSefer, Store.OpenObserveBagla'nin dokumantasyonundaki
// "yalnizca sunucu/sink baslamadan once TEK KEZ cagrilmali" kuralini
// reload'lar arasinda korumali. CoreDNS OnStartup'i HER reload'da yeniden
// calistirir; store singleton oldugu (reload'lar arasi ayni nesne, bkz.
// Init) icin ikinci bir baglama cagrisi, halihazirda calismakta olan
// ONCEKI sink'in kilitsiz okudugu alanlara veri yarisi olustururdu. Bu
// test ikinci cagrinin SESSIZCE hicbir sey yapmadigini kilitler.
func TestOpenObserveBaglaTekSeferIkinciCagriyiYokSayar(t *testing.T) {
	dizin := t.TempDir()
	t.Cleanup(func() { _ = Close() })

	if err := Init(filepath.Join(dizin, "test.db")); err != nil {
		t.Fatalf("Init: %v", err)
	}

	if OpenObserveHazir() {
		t.Fatal("Init sonrasi, bagla hic cagrilmadan OpenObserveHazir true olmamali")
	}

	istemci1 := storage.YeniObserveIstemci("http://ilk", "org", "u", "p")
	kuyruk1, err := storage.YeniKuyruk(filepath.Join(dizin, "spool1"), 1024)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	if !OpenObserveBaglaTekSefer(istemci1, kuyruk1, "stream1", "audit1") {
		t.Fatal("ilk cagri true donmeliydi (gercekten bagladi)")
	}
	if !OpenObserveHazir() {
		t.Fatal("ilk cagridan sonra OpenObserveHazir true olmaliydi")
	}

	istemci2 := storage.YeniObserveIstemci("http://ikinci", "org", "u", "p")
	kuyruk2, err := storage.YeniKuyruk(filepath.Join(dizin, "spool2"), 1024)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	if OpenObserveBaglaTekSefer(istemci2, kuyruk2, "stream2", "audit2") {
		t.Fatal("ikinci cagri false donmeliydi (reload guvenligi -- ilk baglanti korunmali)")
	}
	if !OpenObserveHazir() {
		t.Fatal("ikinci (yok sayilan) cagridan sonra da hazir olmaya devam etmeli")
	}
}

// store hic kurulmadan (Init cagrilmadan) OpenObserveBaglaTekSefer
// cagrilirsa panik atmamali, sadece false donmeli.
func TestOpenObserveBaglaTekSeferStoreYoksaFalseDoner(t *testing.T) {
	t.Cleanup(func() { _ = Close() })
	_ = Close() // onceki testten kalan durum varsa temizle

	if OpenObserveBaglaTekSefer(nil, nil, "", "") {
		t.Fatal("store kurulmadan bagla true donmemeliydi")
	}
	if OpenObserveHazir() {
		t.Fatal("store kurulmadan OpenObserveHazir true olmamaliydi")
	}
}

// Close, WAL checkpoint'inin yaninda OpenObserve baglanti bayragini da
// sifirlamali -- aksi halde surec ici bir sonraki Init+bagla dongusunde
// (ornegin testlerde) OpenObserveHazir yanlislikla true kalirdi.
func TestCloseOpenObserveBaglantisiniSifirlar(t *testing.T) {
	dizin := t.TempDir()
	if err := Init(filepath.Join(dizin, "test.db")); err != nil {
		t.Fatalf("Init: %v", err)
	}
	istemci := storage.YeniObserveIstemci("http://x", "org", "u", "p")
	kuyruk, err := storage.YeniKuyruk(filepath.Join(dizin, "spool"), 1024)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	OpenObserveBaglaTekSefer(istemci, kuyruk, "s", "a")
	if !OpenObserveHazir() {
		t.Fatal("bagla sonrasi hazir olmaliydi")
	}

	if err := Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if OpenObserveHazir() {
		t.Fatal("Close sonrasi OpenObserveHazir false olmaliydi")
	}
}

// --------------------------------------------------------------------
// panik_test.go
// --------------------------------------------------------------------

// PanikSayaclari, alt eklentide (dnsfilter, cache, forward...) olusup
// ServeDNS'e kadar yukselen panik sayisinin BIRIKIMLI toplamini donen
// kopru fonksiyonu -- SinkSayaclari ile ayni gerekce, bkz. denetim K4.
func TestPanikSayaclariAyarlanmadanSifirDoner(t *testing.T) {
	t.Cleanup(func() { PanikSayaclariAyarla(func() uint64 { return 0 }) })
	if got := PanikSayaclari(); got != 0 {
		t.Errorf("PanikSayaclari() = %d, ayarlanmadan 0 olmaliydi", got)
	}
}

func TestPanikSayaclariAyarlananiDoner(t *testing.T) {
	t.Cleanup(func() { PanikSayaclariAyarla(func() uint64 { return 0 }) })
	PanikSayaclariAyarla(func() uint64 { return 4 })

	if got := PanikSayaclari(); got != 4 {
		t.Errorf("PanikSayaclari() = %d, 4 olmaliydi", got)
	}
}

// --------------------------------------------------------------------
// saklama_test.go
// --------------------------------------------------------------------

// Saklama suresi querylog'un Corefile ayari ("sakla 168h") ama panelde
// gosterilmesi gerekiyor: kullanicinin "verim ne kadar duruyor" sorusunun
// cevabi. Iki eklenti birbirini import etmesin diye baglanti -- tipki
// SinkSayaclariAyarla gibi -- state uzerinden kuruluyor.
func TestSaklamaAyarlanmadanSifirDoner(t *testing.T) {
	t.Cleanup(func() { SaklamaAyarla(0) })
	SaklamaAyarla(0)

	if got := Saklama(); got != 0 {
		t.Errorf("Saklama() = %v, ayarlanmadan 0 olmaliydi", got)
	}
}

func TestSaklamaAyarlananDegeriDoner(t *testing.T) {
	t.Cleanup(func() { SaklamaAyarla(0) })

	SaklamaAyarla(168 * time.Hour)
	if got := Saklama(); got != 168*time.Hour {
		t.Errorf("Saklama() = %v, 168h olmaliydi", got)
	}
}

// --------------------------------------------------------------------
// tahliye_test.go
// --------------------------------------------------------------------

// TahliyeSayaclari, kuyruk tahliyesinde 3 basarisiz denemeden sonra
// KALICI OLARAK dusurulen (silinen) dosyalarin BIRIKIMLI toplamini donen
// kopru fonksiyonu -- SinkSayaclari ile ayni gerekce: controlpanel
// querylog'u import etmiyor (ve etmemeli), bkz. denetim K2.
func TestTahliyeSayaclariAyarlanmadanSifirDoner(t *testing.T) {
	t.Cleanup(func() { TahliyeSayaclariAyarla(func() uint64 { return 0 }) })
	if got := TahliyeSayaclari(); got != 0 {
		t.Errorf("TahliyeSayaclari() = %d, ayarlanmadan 0 olmaliydi", got)
	}
}

func TestTahliyeSayaclariAyarlananiDoner(t *testing.T) {
	t.Cleanup(func() { TahliyeSayaclariAyarla(func() uint64 { return 0 }) })
	TahliyeSayaclariAyarla(func() uint64 { return 7 })

	if got := TahliyeSayaclari(); got != 7 {
		t.Errorf("TahliyeSayaclari() = %d, 7 olmaliydi", got)
	}
}

// --------------------------------------------------------------------
// udpsayac_test.go
// --------------------------------------------------------------------

// UDP alma tamponu tastiginda paketler CEKIRDEKTE dusuyor -- surec
// bunlari HIC gormedigi icin projedeki hicbir sayac (Sink.dropped,
// tahliye_dusen, panik) bu kaybi yakalayamaz (bkz.
// docs/mimari-denetim-2026-09-06.md Bulgu 3). Isletim sisteminin kendi
// sayacini panele tasimak icin SinkSayaclari ile ayni kopru deseni.
func TestUDPSayaclariAyarlanmadigindaDesteklenmiyorDoner(t *testing.T) {
	t.Cleanup(func() { UDPSayaclariAyarla(nil) })
	UDPSayaclariAyarla(nil)

	deger, destekleniyor := UDPSayaclari()
	if destekleniyor {
		t.Errorf("kayit yokken destekleniyor=false olmaliydi")
	}
	if deger != 0 {
		t.Errorf("kayit yokken deger sifir olmaliydi: %d", deger)
	}
}

func TestUDPSayaclariKayitliDegeriDoner(t *testing.T) {
	t.Cleanup(func() { UDPSayaclariAyarla(nil) })
	UDPSayaclariAyarla(func() (uint64, bool) { return 42, true })

	deger, destekleniyor := UDPSayaclari()
	if !destekleniyor {
		t.Errorf("kayit varken destekleniyor=true olmaliydi")
	}
	if deger != 42 {
		t.Errorf("deger = %d, 42 olmaliydi", deger)
	}
}

// Isletim sistemi sayaci okunamiyorsa (desteklenmeyen platform, API
// hatasi) kayit VAR ama destekleniyor=false doner -- panel "0 hata" ile
// "olculemiyor"u AYIRT EDEBILMELI, aksi halde kor nokta kapatilmis gibi
// gorunurdu.
func TestUDPSayaclariOkunamadigindaDesteklenmiyorDoner(t *testing.T) {
	t.Cleanup(func() { UDPSayaclariAyarla(nil) })
	UDPSayaclariAyarla(func() (uint64, bool) { return 0, false })

	if _, destekleniyor := UDPSayaclari(); destekleniyor {
		t.Errorf("okunamadiginda destekleniyor=false olmaliydi")
	}
}

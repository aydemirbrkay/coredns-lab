package state

import (
	"path/filepath"
	"testing"

	"github.com/aydemirbrkay/coredns-lab/storage"
)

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

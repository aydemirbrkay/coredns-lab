package querylog

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/internal/state"
)

// defaultConfig().sakla 168 saat (7 gun) olmali -- Bulgu 1: bu deger daha
// once 720h (30 gun) idi ve docs/gizlilik-notu.md "7 gune dusuruldu" derken
// aslinda hicbir zaman dusurulmemis bir degisikligi anlatiyordu. Bu test o
// belgenin artik dogru oldugunu kilitliyor.
func TestDefaultConfigSaklaYediGun(t *testing.T) {
	got := defaultConfig().sakla
	want := 7 * 24 * time.Hour
	if got != want {
		t.Errorf("defaultConfig().sakla = %s, %s (168h) olmaliydi", got, want)
	}
}

// openobserveOnStartup, openobserveKurFn'i (ag baglantisi, dosya sistemi
// iceren gercek is) guvenliCalistir ile sarmali: panik ana goroutine'de
// senkron olustugu icin sarilmazsa dogrudan DNS baslangicini cokertirdi
// (bkz. Bulgu 2). Bu test openobserveKurFn'i panik atan bir kancayla
// degistirip openobserveOnStartup'in yine de nil donup donmedigini
// dogruluyor -- gercek ag/dosya sistemine hic dokunmadan.
func TestOpenobserveOnStartupPanigiYutar(t *testing.T) {
	dizin := t.TempDir()
	t.Cleanup(func() { _ = state.Close() })
	if err := state.Init(filepath.Join(dizin, "querylog.db")); err != nil {
		t.Fatalf("state.Init: %v", err)
	}

	eskiFn := openobserveKurFn
	defer func() { openobserveKurFn = eskiFn }()
	openobserveKurFn = func(o2Config, string) {
		panic("openobserveKur paniklendi (test)")
	}

	err := openobserveOnStartup(o2Config{}, dizin)
	if err != nil {
		t.Fatalf("openobserveOnStartup panik sonrasi hata donmemeliydi, DNS baslamali: %v", err)
	}
	if state.OpenObserveHazir() {
		t.Error("panik atan openobserveKurFn sonrasi OpenObserveHazir true olmamaliydi")
	}
}

// tahliyeSonrakiAralik: bir dosya gonderildiyse servis donmus demektir,
// aralik baslangica sifirlanir (hizlan). Aksi halde (bos ya da basarisiz
// tur) aralik ikiye katlanir, azami sinirda durur.
func TestTahliyeSonrakiAralikBasariliTurdaSifirlanir(t *testing.T) {
	got := tahliyeSonrakiAralik(4*time.Minute, 3)
	if got != tahliyeBaslangicAralik {
		t.Errorf("gonderilen>0: aralik = %s, %s olmaliydi", got, tahliyeBaslangicAralik)
	}
}

func TestTahliyeSonrakiAralikBosTurdaIkiyeKatlanir(t *testing.T) {
	got := tahliyeSonrakiAralik(30*time.Second, 0)
	if want := 60 * time.Second; got != want {
		t.Errorf("aralik = %s, %s olmaliydi", got, want)
	}
}

func TestTahliyeSonrakiAralikAzamiSinirdaDurur(t *testing.T) {
	got := tahliyeSonrakiAralik(8*time.Minute, 0)
	if got != tahliyeAzamiAralik {
		t.Errorf("aralik = %s, azami %s'i asmamali", got, tahliyeAzamiAralik)
	}

	// Zaten azamideyken bir tur daha bos gecerse azamide kalmali, asmamali.
	got2 := tahliyeSonrakiAralik(tahliyeAzamiAralik, 0)
	if got2 != tahliyeAzamiAralik {
		t.Errorf("aralik = %s, azami %s'te sabit kalmaliydi", got2, tahliyeAzamiAralik)
	}
}

// tahliyeDongusu, dur kanali kapatilinca hemen donmeli -- OnShutdown'da
// goroutine sizintisi olmamali. Ilk zamanlayici tahliyeBaslangicAralik
// (30sn) kadar beklese de dur kapaninca select onu beklemeden secilmeli.
func TestTahliyeDongusuKapaninceHizliCikar(t *testing.T) {
	dur := make(chan struct{})
	bitti := make(chan struct{})
	go func() {
		tahliyeDongusu(dur)
		close(bitti)
	}()
	close(dur)

	select {
	case <-bitti:
	case <-time.After(2 * time.Second):
		t.Fatal("tahliyeDongusu dur kapatildiktan sonra donmedi")
	}
}

// tahliyeDusenSayaciEkle, tahliyeTur'un okudugu "dusurulen" sayisini
// birikimli sayaca ekler -- gercek bir store/ag hatasi olusturmadan TEK
// BASINA sinanabilsin diye ayri bir fonksiyon (bkz. denetim K2).
func TestTahliyeDusenSayaciEkleBirikir(t *testing.T) {
	eski := tahliyeDusenToplam.Load()
	t.Cleanup(func() { tahliyeDusenToplam.Store(eski) })

	tahliyeDusenSayaciEkle(2)
	tahliyeDusenSayaciEkle(3)

	if got := tahliyeDusenSayisi(); got != eski+5 {
		t.Errorf("tahliyeDusenSayisi() = %d, %d olmaliydi", got, eski+5)
	}
}

func TestTahliyeDusenSayaciEkleSifiriYoksaymaz(t *testing.T) {
	eski := tahliyeDusenToplam.Load()
	t.Cleanup(func() { tahliyeDusenToplam.Store(eski) })

	tahliyeDusenSayaciEkle(0)

	if got := tahliyeDusenSayisi(); got != eski {
		t.Errorf("tahliyeDusenSayisi() = %d, degismemeliydi (baslangic %d)", got, eski)
	}
}

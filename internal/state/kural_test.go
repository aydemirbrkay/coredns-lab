package state

import (
	"sync"
	"testing"
)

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

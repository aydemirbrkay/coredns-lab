package controlpanel

import (
	"path/filepath"
	"testing"

	"github.com/aydemirbrkay/coredns-lab/auth"
	"github.com/aydemirbrkay/coredns-lab/storage"
	"github.com/aydemirbrkay/coredns-lab/storage/observetest"
)

// denetimYazicisiOlustur, hem SQLite/yerel-dosya (auth.Store.Denetle) hem
// OpenObserve (storage.Store.DenetimYaz) hedefine BIRLIKTE yazan bir
// DenetimYazici uretir. Gorev 9c: setup.go daha once YALNIZCA
// authStore.Denetle'yi bagliyordu, OpenObserve kopyasi HIC gitmiyordu --
// tasarim belgesi bolum 2 ("O3 yerinde kaliyor, ustune OpenObserve
// kopyasi ekleniyor") ihlal ediliyordu.
func TestDenetimYazicisiOlusturHerIkiHedefeDeYazar(t *testing.T) {
	authStore, err := auth.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("auth.Open: %v", err)
	}
	t.Cleanup(func() { authStore.Close() })

	store, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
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

	yaz := denetimYazicisiOlustur(authStore, store)
	yaz("yonetici1", "cihaz_adi", "10.0.0.5 -> salon", "127.0.0.1")

	// SQLite kaydi hala olusuyor mu -- yalnizca OpenObserve'e BAKMIYORUZ,
	// eski hedef SESSIZCE devre disi kalmis olmasin diye ayrica dogruluyoruz.
	kayitlar, err := authStore.DenetimKayitlari(10)
	if err != nil {
		t.Fatalf("DenetimKayitlari: %v", err)
	}
	if len(kayitlar) != 1 {
		t.Fatalf("SQLite'ta 1 denetim kaydi bekleniyordu, gelen: %d", len(kayitlar))
	}
	if kayitlar[0].Eylem != "cihaz_adi" {
		t.Errorf("eylem = %q", kayitlar[0].Eylem)
	}

	// OpenObserve'e de gitmis mi.
	istekler := sunucu.IngestIstekleriKopyasi()
	if len(istekler) != 1 || istekler[0].Stream != "audit" {
		t.Fatalf("audit stream'ine 1 ingest bekleniyordu, gelen: %+v", istekler)
	}
}

// store nil olabilir (savunmaci): panik atmamali, SQLite kaydi yine de
// olusmali -- OpenObserve tarafi opsiyonel, SQLite/dosya kopyasi degil.
func TestDenetimYazicisiOlusturStoreNilIsePanikYokSQLiteYineDeYazar(t *testing.T) {
	authStore, err := auth.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("auth.Open: %v", err)
	}
	t.Cleanup(func() { authStore.Close() })

	yaz := denetimYazicisiOlustur(authStore, nil)
	yaz("yonetici1", "giris", "", "127.0.0.1")

	kayitlar, err := authStore.DenetimKayitlari(10)
	if err != nil {
		t.Fatalf("DenetimKayitlari: %v", err)
	}
	if len(kayitlar) != 1 {
		t.Fatalf("SQLite'ta 1 denetim kaydi bekleniyordu, gelen: %d", len(kayitlar))
	}
}

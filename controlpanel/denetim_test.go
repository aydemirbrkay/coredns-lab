package controlpanel

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/auth"
	"github.com/aydemirbrkay/coredns-lab/storage"
	"github.com/aydemirbrkay/coredns-lab/storage/observetest"
)

// Gorev 9c inceleme duzeltmesi: eskiden bu dosya denetimYazicisiOlustur adli
// bir sarmalayicinin authStore.Denetle VE store.DenetimYaz'i AYNI ANDA,
// SENKRON cagirdigini test ediyordu. Bu, iki inceleme bulgusuna yol acti:
//
//   - Bulgu 1: auth/api.go'nun DOGRUDAN h.store.Denetle cagirdigi 13 olay
//     (giris, cikis, parola_degistir, kullanici yonetimi, kurulum) bu
//     sarmalayicidan HIC gecmiyordu -- yalnizca controlpanel'in kendi 3
//     olayi (cihaz_adi, gecmis_gizle, gecmis_goster) OpenObserve'e ulasiyordu.
//   - Bulgu 2: store.DenetimYaz -> Ingest SENKRON ve HTTP handler icinden
//     cagriliyordu; OpenObserve asilirsa istek 15sn'ye kadar bloklanirdi.
//
// Duzeltme: OpenObserve kancasi artik auth.Store.EkDenetimYazici ile
// auth.Store.Denetle'nin ICINE baglaniyor (TUM olaylari kapsar) ve gonderim
// denetimSink (kucuk tamponlu kanal + isci goroutine) uzerinden ASENKRON
// yapiliyor (istek yolunu bloklamaz). controlpanel'in denetle() sarmalayicisi
// artik SADECE authStore.Denetle'yi cagiriyor -- ayrica store.DenetimYaz
// cagirmiyor, aksi halde authStore.Denetle'nin kendi kancasi zaten
// OpenObserve'e yazdigi icin ayni olay IKI KEZ gonderilirdi (cift yazma).
func TestDenetleSarmalayicisiHemSQLiteHemOpenObserveyeUlasirCiftYazmaYok(t *testing.T) {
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

	// setup.go'daki GERCEK baglanti sirasi: EkDenetimYazici (asenkron sink)
	// + DenetimYaziciAyarla(authStore.Denetle) (SQLite/dosya, senkron).
	sink := yeniDenetimSink(store, denetimKanalTamponu)
	sink.Start()
	t.Cleanup(sink.Close)
	authStore.EkDenetimYazici(sink.Push)
	DenetimYaziciAyarla(authStore.Denetle)

	denetle("yonetici1", "cihaz_adi", "10.0.0.5 -> salon", "127.0.0.1")

	// SQLite kaydi SENKRON olusmus olmali.
	kayitlar, err := authStore.DenetimKayitlari(10)
	if err != nil {
		t.Fatalf("DenetimKayitlari: %v", err)
	}
	if len(kayitlar) != 1 || kayitlar[0].Eylem != "cihaz_adi" {
		t.Fatalf("SQLite'ta 1 denetim kaydi bekleniyordu, gelen: %+v", kayitlar)
	}

	// OpenObserve'e ASENKRON gider (denetimSink kanal+isci) -- kisa bir
	// yoklamayla bekleniyor.
	var istekler []observetest.IngestIstegi
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		istekler = sunucu.IngestIstekleriKopyasi()
		if len(istekler) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// TAM OLARAK 1 istek: cift yazma OLMAMALI (authStore.Denetle'nin kendi
	// kancasi zaten OpenObserve'e yaziyor; denetle() sarmalayicisi AYRICA
	// store.DenetimYaz cagirsaydi bu sayi 2 olurdu).
	if len(istekler) != 1 {
		t.Fatalf("TAM OLARAK 1 ingest istegi bekleniyordu (cift yazma olmamali), gelen: %d (%+v)",
			len(istekler), istekler)
	}
	if istekler[0].Stream != "audit" {
		t.Errorf("stream = %q, beklenen audit", istekler[0].Stream)
	}
	if len(istekler[0].Kayitlar) != 1 {
		t.Fatalf("1 kayit bekleniyordu, gelen: %d", len(istekler[0].Kayitlar))
	}
	k := istekler[0].Kayitlar[0]
	if k["kullanici"] != "yonetici1" || k["eylem"] != "cihaz_adi" {
		t.Errorf("kayit yanlis: %+v", k)
	}
}

// EkDenetimYazici hic baglanmadiysa (store nil, setup.go'daki savunmaci
// kontrol) denetle() -> authStore.Denetle YINE DE SQLite/dosya kopyalarina
// yazmali -- OpenObserve tarafi opsiyonel, SQLite/dosya kopyasi degil.
func TestDenetleSarmalayicisiEkDenetimYaziciYokkenYineDeSQLiteYazar(t *testing.T) {
	authStore, err := auth.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("auth.Open: %v", err)
	}
	t.Cleanup(func() { authStore.Close() })

	DenetimYaziciAyarla(authStore.Denetle)

	denetle("yonetici1", "giris", "", "127.0.0.1")

	kayitlar, err := authStore.DenetimKayitlari(10)
	if err != nil {
		t.Fatalf("DenetimKayitlari: %v", err)
	}
	if len(kayitlar) != 1 {
		t.Fatalf("SQLite'ta 1 denetim kaydi bekleniyordu, gelen: %d", len(kayitlar))
	}
}

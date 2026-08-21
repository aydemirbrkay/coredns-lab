package storage

import (
	"path/filepath"
	"testing"

	"github.com/aydemirbrkay/coredns-lab/storage/observetest"
)

// DenetimKuyrukla, Gorev 9c inceleme Bulgu 2 icin eklendi: denetim
// kanalinin (controlpanel'deki denetimSink) DOLU oldugu ender durumda,
// kaydi Ingest'i HIC denemeden dogrudan diske kuyruklar. Amac: senkron bir
// Ingest denemesi cagiran HTTP istegini (auth.Store.Denetle -> EkDenetimYazici
// -> ... -> burasi) ag zaman asimina (15sn) kadar bloklayabilirdi; bu yuzden
// kanal doldugunda ag'a HIC dokunulmuyor, yalnizca yerel bir dosya yazmasi
// yapiliyor.
//
// DenetimYaz'a (store.go) DOKUNULMADI -- bu YENI ve AYRI bir metot.

func TestDenetimKuyruklaAgaHicDokunmadanDiskeYazar(t *testing.T) {
	sunucu := observetest.Yeni(t)
	kuyruk, err := YeniKuyruk(filepath.Join(t.TempDir(), "spool"), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	istemci := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s := &Store{o2: istemci, kuyruk: kuyruk, stream: "dns_queries", denetimStream: "audit"}

	s.DenetimKuyrukla("yonetici1", "giris", "basarili", "10.0.0.5")

	// Ingest HIC cagrilmamali -- kanal dolu senaryosunda amac tam olarak
	// ag cagrisindan KACINMAK.
	if n := len(sunucu.IngestIstekleriKopyasi()); n != 0 {
		t.Errorf("DenetimKuyrukla ag'a istek atmamali, gelen istek sayisi: %d", n)
	}

	dosyalar, err := kuyruk.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}
	if len(dosyalar) != 1 {
		t.Fatalf("kuyrukta 1 dosya bekleniyordu, gelen: %d", len(dosyalar))
	}
	if dosyalar[0].Stream != "audit" {
		t.Errorf("kuyruk dosyasi stream = %q, beklenen audit", dosyalar[0].Stream)
	}

	kayitlar, err := KuyruktanOku(dosyalar[0].Yol)
	if err != nil {
		t.Fatalf("KuyruktanOku: %v", err)
	}
	if len(kayitlar) != 1 {
		t.Fatalf("1 kayit bekleniyordu, gelen: %d", len(kayitlar))
	}
	k := kayitlar[0]
	if k["kullanici"] != "yonetici1" || k["eylem"] != "giris" || k["detay"] != "basarili" || k["ip"] != "10.0.0.5" {
		t.Errorf("kuyruktaki kayit yanlis: %+v", k)
	}
	if _, ok := k["ts"].(string); !ok {
		t.Errorf("ts alani string olmali, gelen: %#v", k["ts"])
	}
	if _, ok := k["_timestamp"]; !ok {
		t.Error("_timestamp alani eksik")
	}
}

// kuyruk nil ise (OpenObserveBagla hic cagrilmamis) DenetimKuyrukla
// SESSIZCE hicbir sey yapmamali -- panik yok.
func TestDenetimKuyruklaKuyrukYokIseGuvenli(t *testing.T) {
	s := newTestStore(t) // OpenObserveBagla cagrilmadi
	s.DenetimKuyrukla("x", "y", "z", "1.2.3.4")
}

// denetimStream bos ise (yapilandirilmamis) DenetimKuyrukla hicbir dosya
// yazmamali.
func TestDenetimKuyruklaDenetimStreamBosIseGuvenli(t *testing.T) {
	kuyruk, err := YeniKuyruk(filepath.Join(t.TempDir(), "spool"), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	s := &Store{kuyruk: kuyruk, stream: "dns_queries"} // denetimStream BILEREK bos

	s.DenetimKuyrukla("x", "y", "z", "1.2.3.4")

	dosyalar, err := kuyruk.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}
	if len(dosyalar) != 0 {
		t.Errorf("denetimStream bosken %d dosya yazildi, 0 bekleniyordu", len(dosyalar))
	}
}

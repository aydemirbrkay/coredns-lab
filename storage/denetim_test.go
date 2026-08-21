package storage

import (
	"path/filepath"
	"testing"

	"github.com/aydemirbrkay/coredns-lab/storage/observetest"
)

// DenetimYaz, denetim kaydini OpenObserve'deki denetim stream'ine (varsayilan
// "audit") gonderir. Bu, auth.Store.Denetle'nin SQLite + yerel dosya
// kopyalarina EK ucuncu bir kopya -- ikisinin yerini almiyor (bkz. tasarim
// belgesi bolum 2: "O3 yerinde kaliyor, ustune OpenObserve kopyasi ekleniyor").
func TestDenetimYazBasariylaAuditStreamineGonderilir(t *testing.T) {
	s, sunucu := newTestStoreObserve(t)

	s.DenetimYaz("yonetici1", "cihaz_adi", "10.0.0.5 -> salon", "127.0.0.1")

	istekler := sunucu.IngestIstekleriKopyasi()
	if len(istekler) != 1 {
		t.Fatalf("1 ingest istegi bekleniyordu, gelen: %d", len(istekler))
	}
	if istekler[0].Stream != "audit" {
		t.Errorf("stream = %q, beklenen audit", istekler[0].Stream)
	}
	if len(istekler[0].Kayitlar) != 1 {
		t.Fatalf("1 kayit bekleniyordu, gelen: %d", len(istekler[0].Kayitlar))
	}

	k := istekler[0].Kayitlar[0]
	if k["kullanici"] != "yonetici1" {
		t.Errorf("kullanici = %v", k["kullanici"])
	}
	if k["eylem"] != "cihaz_adi" {
		t.Errorf("eylem = %v", k["eylem"])
	}
	if k["detay"] != "10.0.0.5 -> salon" {
		t.Errorf("detay = %v", k["detay"])
	}
	if k["ip"] != "127.0.0.1" {
		t.Errorf("ip = %v", k["ip"])
	}
	if _, ok := k["ts"].(string); !ok {
		t.Errorf("ts alani string olmali, gelen: %#v", k["ts"])
	}
	if _, ok := k["_timestamp"]; !ok {
		t.Error("_timestamp alani eksik")
	}
}

// OpenObserve erisilemezken DenetimYaz PANIK ATMAMALI ve kaydi kuyruga
// yazmali -- DNS kayitlarindaki (WriteBatch) yolun aynisi.
func TestDenetimYazErisilemezKenKuyrugaYazarPanikYok(t *testing.T) {
	dizin := t.TempDir()
	o := YeniObserveIstemci("http://127.0.0.1:1", "default", "u", "p")
	kuyruk, err := YeniKuyruk(filepath.Join(dizin, "spool"), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	s := &Store{o2: o, kuyruk: kuyruk, stream: "dns_queries", denetimStream: "audit"}

	s.DenetimYaz("yonetici1", "giris", "", "127.0.0.1")

	d, err := kuyruk.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}
	if len(d) != 1 {
		t.Fatalf("denetim kaydi kuyruga yazilmadi: %d dosya", len(d))
	}
	if d[0].Stream != "audit" {
		t.Errorf("kuyruk dosyasi stream = %q, beklenen audit", d[0].Stream)
	}
}

// s.o2 nil ise (OpenObserveBagla hic cagrilmamis) DenetimYaz sessizce
// hicbir sey yapmamali -- panik yok, kuyruk erisimi yok.
func TestDenetimYazO2NilIseGuvenli(t *testing.T) {
	s := newTestStore(t) // OpenObserveBagla cagrilmadi
	s.DenetimYaz("x", "y", "z", "1.2.3.4")
}

// denetimStream bos ise (yapilandirilmamis) DenetimYaz sessizce hicbir
// sey yapmamali -- OpenObserve'e HICBIR istek gitmemeli.
func TestDenetimYazDenetimStreamBosIseGuvenli(t *testing.T) {
	sunucu := observetest.Yeni(t)
	s := &Store{
		o2:     YeniObserveIstemci(sunucu.URL, "default", "u", "p"),
		stream: "dns_queries",
		// denetimStream BILEREK bos birakildi.
	}

	s.DenetimYaz("x", "y", "z", "1.2.3.4")

	if n := len(sunucu.IngestIstekleriKopyasi()); n != 0 {
		t.Errorf("denetimStream bosken %d istek atildi, 0 bekleniyordu", n)
	}
}

// Kuyruga elle yazilmis bir denetim kaydi, tahliye dongusunde (TahliyeTuru)
// DOGRU stream'e (audit) gonderilmeli. Kuyruk stream adini dosya adinda
// tasidigi icin (bkz. kuyruk.go:Yaz/adiCoz) bunun icin DenetimYaz'a ozel
// bir kod GEREKMEMELI -- bu test o varsayimi dogruluyor.
func TestDenetimYazKuyruktakiKayitTahliyeDongusundeDogruStreameGider(t *testing.T) {
	k, err := YeniKuyruk(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	if err := k.Yaz("audit", []map[string]any{{"kullanici": "y", "eylem": "giris"}}, 0); err != nil {
		t.Fatalf("Yaz: %v", err)
	}

	sunucu := observetest.Yeni(t)
	s := &Store{o2: YeniObserveIstemci(sunucu.URL, "default", "u", "p"), kuyruk: k, stream: "dns_queries"}

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 1 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d, (1,0) bekleniyordu", gonderilen, dusurulen)
	}

	istekler := sunucu.IngestIstekleriKopyasi()
	if len(istekler) != 1 || istekler[0].Stream != "audit" {
		t.Fatalf("audit stream'ine 1 ingest bekleniyordu, gelen: %+v", istekler)
	}
}

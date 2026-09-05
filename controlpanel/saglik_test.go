package controlpanel

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// /api/health, kuyruk durumunu ve saklama suresini de dondurmeli.
//
// Neden: kayit kaybinin iki kaynagi var ve ikisi de panelde gorunmuyordu.
// (1) Sink tamponu dolunca Push kaydi duserir -- "dusen" sayaci vardi ama
// arayuzde hicbir yerde gosterilmiyordu. (2) Kuyruk 200 MB'i asinca en eski
// dosyalar SILINIR -- bunun sayaci hic yoktu. Ayrica kullanicinin "verim ne
// kadar duruyor" sorusunun cevabi (saklama suresi) de hicbir uctan
// okunamiyordu.
// K2 (denetim 2026-09-02): kuyruk tahliyesinde 3 basarisiz denemeden
// sonra KALICI OLARAK dusurulen dosya sayisi ne /api/health'te ne
// panelde gorunuyordu -- sistemin en buyuk kayip yolu, kaybi gostermek
// icin var olan yerde gorunmuyordu.
func TestHealthTahliyeDusenAlaniDoner(t *testing.T) {
	t.Cleanup(func() { state.TahliyeSayaclariAyarla(func() uint64 { return 0 }) })
	state.TahliyeSayaclariAyarla(func() uint64 { return 3 })

	rec := istek(t, handleHealth, "/api/health")
	var govde map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	kayit, ok := govde["kayit"].(map[string]any)
	if !ok {
		t.Fatalf("govdede kayit alani yok: %v", govde)
	}
	if kayit["tahliye_dusen"] != float64(3) {
		t.Errorf("kayit.tahliye_dusen = %v, 3 olmaliydi", kayit["tahliye_dusen"])
	}
}

// K4 (denetim 2026-09-02): alt eklentide panik olursa CoreDNS SERVFAIL
// donuyordu ama kayit hicbir sayacta gorunmuyordu.
func TestHealthPanikAlaniDoner(t *testing.T) {
	t.Cleanup(func() { state.PanikSayaclariAyarla(func() uint64 { return 0 }) })
	state.PanikSayaclariAyarla(func() uint64 { return 2 })

	rec := istek(t, handleHealth, "/api/health")
	var govde map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	kayit, ok := govde["kayit"].(map[string]any)
	if !ok {
		t.Fatalf("govdede kayit alani yok: %v", govde)
	}
	if kayit["panik"] != float64(2) {
		t.Errorf("kayit.panik = %v, 2 olmaliydi", kayit["panik"])
	}
}

func TestHealthKuyrukDurumuVeSaklamaDoner(t *testing.T) {
	t.Cleanup(func() { state.SaklamaAyarla(0) })
	state.SaklamaAyarla(168 * time.Hour)

	rec := istek(t, handleHealth, "/api/health")
	if rec.Code != http.StatusOK {
		t.Fatalf("beklenen 200, gelen %d: %s", rec.Code, rec.Body)
	}

	var govde map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}

	kuyruk, ok := govde["kuyruk"].(map[string]any)
	if !ok {
		t.Fatalf("govdede kuyruk alani yok: %v", govde)
	}
	for _, alan := range []string{"dosya", "bayt", "budanan_dosya", "budanan_bayt"} {
		if _, varmi := kuyruk[alan]; !varmi {
			t.Errorf("kuyruk.%s alani yok: %v", alan, kuyruk)
		}
	}

	if govde["saklama_saat"] != float64(168) {
		t.Errorf("saklama_saat = %v, 168 olmaliydi", govde["saklama_saat"])
	}
}

// Saklama ayarlanmadiysa (temizlik kapali) alan 0 donmeli, kaybolmamali --
// panel "suresiz" yazabilsin.
func TestHealthSaklamaAyarlanmadiysaSifir(t *testing.T) {
	t.Cleanup(func() { state.SaklamaAyarla(0) })
	state.SaklamaAyarla(0)

	rec := istek(t, handleHealth, "/api/health")
	var govde map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}
	if govde["saklama_saat"] != float64(0) {
		t.Errorf("saklama_saat = %v, 0 olmaliydi", govde["saklama_saat"])
	}
}

// Kuyruk durumu OKUNAMAZSA panel sifir gostermemeli.
//
// Bu commit'in tezi "sessiz kayip kabul edilemez". Hata durumunda alani
// govdeye hic koymamak, spool dizini okunamadiginda (izin sorunu, disk
// hatasi) panelin "Budanan: 0 dosya" yani "her sey yolunda" demesine yol
// acardi -- tam bir basarisizlik mukemmel saglik gibi gorunurdu.
func TestHealthKuyrukOkunamazsaHataAlaniDoner(t *testing.T) {
	govde := kuyrukGovdesi(storage.KuyrukDurumu{}, errors.New("spool dizini okunamadi"))

	if govde["hata"] == nil || govde["hata"] == "" {
		t.Errorf("hata alani bos: %v", govde)
	}
	if _, varmi := govde["dosya"]; varmi {
		t.Errorf("hata durumunda sayilar konmamali (sifir yaniltir): %v", govde)
	}
}

func TestHealthKuyrukOkunduysaSayilariDoner(t *testing.T) {
	govde := kuyrukGovdesi(storage.KuyrukDurumu{
		DosyaSayisi: 3, ToplamBayt: 1024, BudananDosya: 1, BudananBayt: 512,
		UstSinir: 200 << 20,
	}, nil)

	if govde["hata"] != nil {
		t.Errorf("hata olmamaliydi: %v", govde)
	}
	if govde["dosya"] != 3 || govde["budanan_dosya"] != uint64(1) {
		t.Errorf("sayilar yanlis: %v", govde)
	}
	// Ust sinir panelde SABIT KODLU olmamali; kaynak querylog'daki
	// kuyrukUstSinirBayt ve panel onu buradan okumali.
	if govde["ust_sinir"] == nil {
		t.Errorf("ust_sinir alani yok: %v", govde)
	}
}

// dsn (veritabani DOSYA YOLU) yalnizca yoneticiye gosterilir.
//
// Izleyici rolunun amaci "izle, isletme bilgisine karisma". Sunucunun
// dosya sistemi duzenini ogrenmek tek basina devralma degil ama kesif
// degeri var ve rol modelinin niyetiyle celisiyor. Sayaclar herkese acik
// kaliyor: Sistem durumu bolumu izleyici icin de anlamli.
func TestHealthDsnYalnizcaYoneticiye(t *testing.T) {
	rec := istek(t, handleHealth, "/api/health")

	var govde map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &govde); err != nil {
		t.Fatalf("json cozulemedi: %v", err)
	}

	// istek() Koru'yu atladigi icin context'te kullanici YOK -- yonetici
	// olmayan durumun ta kendisi.
	if _, varmi := govde["dsn"]; varmi {
		t.Errorf("dsn yonetici olmayana sizdi: %v", govde["dsn"])
	}
	// Sayaclar yine de donmeli.
	if _, varmi := govde["kayit"]; !varmi {
		t.Errorf("kayit sayaclari kayboldu: %v", govde)
	}
}

package controlpanel

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/internal/state"
)

// /api/health, kuyruk durumunu ve saklama suresini de dondurmeli.
//
// Neden: kayit kaybinin iki kaynagi var ve ikisi de panelde gorunmuyordu.
// (1) Sink tamponu dolunca Push kaydi duserir -- "dusen" sayaci vardi ama
// arayuzde hicbir yerde gosterilmiyordu. (2) Kuyruk 200 MB'i asinca en eski
// dosyalar SILINIR -- bunun sayaci hic yoktu. Ayrica kullanicinin "verim ne
// kadar duruyor" sorusunun cevabi (saklama suresi) de hicbir uctan
// okunamiyordu.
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

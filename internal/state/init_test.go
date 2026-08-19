package state

import (
	"path/filepath"
	"testing"
)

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

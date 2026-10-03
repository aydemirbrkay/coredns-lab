package ulke

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// mmdbYaz artik Sync() -> Close() -> Rename sirasini izliyor (bulgu
// 2c-9). Bu test dogrudan fsync'i GOZLEMLEYEMEZ (bunun icin ozel bir
// dosya sistemi sahtesi gerekirdi), ama KOD YOLUNU calistirir: Sync
// basarili bir cagriysa icerik eksiksiz ve dogru adda olmali.
func TestMmdbYazSync(t *testing.T) {
	yol := filepath.Join(t.TempDir(), "alt", "ulke.mmdb")
	veri := []byte("test-icerik-12345")

	if err := mmdbYaz(yol, veri); err != nil {
		t.Fatalf("mmdbYaz: %v", err)
	}

	disk, err := os.ReadFile(yol)
	if err != nil {
		t.Fatalf("yazilan dosya okunamadi: %v", err)
	}
	if !bytes.Equal(disk, veri) {
		t.Fatalf("yazilan icerik = %q, beklenen %q", disk, veri)
	}

	// Gecici dosya KALMAMALI (Sync/Close/Rename sirasi basarili tamamlandi).
	girdiler, err := os.ReadDir(filepath.Dir(yol))
	if err != nil {
		t.Fatalf("dizin okunamadi: %v", err)
	}
	if len(girdiler) != 1 || girdiler[0].Name() != "ulke.mmdb" {
		t.Fatalf("dizinde beklenmeyen girdiler: %v", girdiler)
	}
}

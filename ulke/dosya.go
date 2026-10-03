package ulke

import (
	"fmt"
	"os"
	"path/filepath"
)

// mmdbYaz, veritabanini ATOMIK olarak diske yazar: benzersiz gecici
// dosya, kapat, yeniden adlandir. Yarim yazilmis bir dosya hedef adda hic
// gorunmez. (ca39f90 querylog/geoip.go'dan tasindi.)
func mmdbYaz(yol string, veri []byte) error {
	if err := os.MkdirAll(filepath.Dir(yol), 0o700); err != nil {
		return fmt.Errorf("ulke dizini olusturulamadi: %w", err)
	}

	// BENZERSIZ gecici ad: ust uste binen iki tur ayni gecici dosyaya
	// yazip birinin YARIM ciktisini hedefe tasiyamasin.
	f, err := os.CreateTemp(filepath.Dir(yol), filepath.Base(yol)+".*.yeni")
	if err != nil {
		return fmt.Errorf("ulke gecici dosyasi olusturulamadi: %w", err)
	}
	gecici := f.Name()

	// Basarili rename sonrasi bu Remove zararsiz (dosya artik o adda
	// degil); HER hata yolunda ~9 MB'lik yetim dosya birakmiyoruz.
	defer func() {
		_ = f.Close()
		_ = os.Remove(gecici)
	}()

	if _, err := f.Write(veri); err != nil {
		return fmt.Errorf("ulke gecici dosyasi yazilamadi: %w", err)
	}
	// Rename'den ONCE veriyi DISKE ZORLA yaz: Sync olmadan guc
	// kesintisinde hedef adda sifir uzunlukta/bozuk bir dosya kalabilir
	// (bulgu 2c-9) -- isletim sistemi Write'i sayfa onbellekte tutup
	// Rename'i gercek veriden ONCE kalici hale getirebilir.
	if err := f.Sync(); err != nil {
		return fmt.Errorf("ulke gecici dosyasi diske yazilamadi (fsync): %w", err)
	}
	// Rename'den ONCE kapat: Windows acik bir dosyayi yeniden adlandirmaz.
	if err := f.Close(); err != nil {
		return fmt.Errorf("ulke gecici dosyasi kapatilamadi: %w", err)
	}
	if err := os.Rename(gecici, yol); err != nil {
		return fmt.Errorf("ulke dosyasi degistirilemedi: %w", err)
	}
	return nil
}

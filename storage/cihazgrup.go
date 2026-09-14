// Cihaz gruplari: Kullanicilar sekmesinden yonetilen, cihazi (IP) sabit
// bir gruba (misafir/admin/calisan) atayan durum verisi.
//
// device_names ile BIREBIR ayni kalip (storage/store.go:cihazAdlari):
// tek satir = tek cihaz, bos deger = kaydi sil.
package storage

import (
	"fmt"
	"strings"
	"time"
)

var gecerliGruplar = map[string]bool{
	"misafir": true, "admin": true, "calisan": true,
}

// CihazGruplari, client_ip -> grup haritasini doner.
func (s *Store) CihazGruplari() (map[string]string, error) {
	if s == nil || s.db == nil {
		return nil, ErrVeritabaniYok
	}
	rows, err := s.db.Query("SELECT client_ip, grup FROM cihaz_gruplari")
	if err != nil {
		return nil, fmt.Errorf("cihaz gruplari okunamadi: %w", err)
	}
	defer rows.Close()

	out := map[string]string{}
	for rows.Next() {
		var ip, grup string
		if err := rows.Scan(&ip, &grup); err != nil {
			return nil, fmt.Errorf("cihaz grubu cozulemedi: %w", err)
		}
		out[ip] = grup
	}
	return out, rows.Err()
}

// CihazGrubuYaz, bir cihazi bir gruba atar. Bos grup, atamayi kaldirir --
// "ismi kaldir" ayri bir uc gerektirmesin diye device_names'teki
// SetDeviceName ile ayni sozlesme.
func (s *Store) CihazGrubuYaz(clientIP, grup string) error {
	if s == nil || s.db == nil {
		return ErrVeritabaniYok
	}
	clientIP = strings.TrimSpace(clientIP)
	if clientIP == "" {
		return fmt.Errorf("cihaz IP'si bos olamaz")
	}

	if grup == "" {
		if _, err := s.db.Exec("DELETE FROM cihaz_gruplari WHERE client_ip = ?", clientIP); err != nil {
			return fmt.Errorf("cihaz grubu silinemedi: %w", err)
		}
		return nil
	}

	if !gecerliGruplar[grup] {
		return fmt.Errorf("gecersiz grup: %q (misafir, admin ya da calisan olmali)", grup)
	}

	_, err := s.db.Exec(`
		INSERT INTO cihaz_gruplari (client_ip, grup, updated) VALUES (?,?,?)
		ON CONFLICT(client_ip) DO UPDATE SET grup = excluded.grup, updated = excluded.updated`,
		clientIP, grup, time.Now().UTC().Format(tsLayout))
	if err != nil {
		return fmt.Errorf("cihaz grubu yazilamadi: %w", err)
	}
	return nil
}

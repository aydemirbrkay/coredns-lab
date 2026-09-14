package storage

import (
	"fmt"
	"strings"
	"time"
)

// Cihaz gizleme: "beni sil" talebine ANINDA cevap vermek icin -- ama
// SADECE izleyici rolunden. Yonetici (loglari fiilen inceleyecek kisi)
// gizlemeden ETKILENMEZ, HER ZAMAN her cihazin gecmisini gorur (bkz.
// controlpanel/api.go:gizliKapsam). Bu ayrim SONRADAN eklendi: onceden
// gizleme yoneticiyi de korlestiriyordu -- bir cihazi gizleyen yoneticinin
// KENDISI bile o cihazin loglarini goremiyordu, oysa "beni sil" talebinin
// muhatabi DIGER goruntuleyicilerdir (izleyici hesaplari), yonetici degil.
//
// dns_queries artik OpenObserve'de ve orada gercek silme ERTELENMIS (bkz.
// openobserve.go:AraligiSil, dosyalar en erken 1 saat sonra gider). Kullanici
// "gecmisimi sil" dediginde bu sureyi bekleyemez -- SQLite'ta tutulan bu
// kucuk liste, o cihazin izleyiciye acik okuma sorgularindan ANINDA
// cikartilmasini saglar. Fiziksel silme saklama suresi dolunca
// EskiKayitlariSil ile zaten olacak; burasi yalnizca izleyiciye gorunurlugu
// kapatiyor.

// CihaziGizle, bir istemciyi izleyici rolunun TUM okuma sorgularindan
// (Query/Stats/Devices) disari cikartir. Yonetici etkilenmez. Veri SILINMEZ.
//
// DAVRANIS: gizleme GELECEKTEKI kayitlari da kapsar -- cihaz yeniden sorgu
// atsa bile izleyicinin Devices() listesinde GORUNMEZ. Yoneticiye gizli
// IP listesi GET /api/devices/hidden ile ayrica gosteriliyor (bkz.
// controlpanel/api.go:handleHiddenDevices) ki yonetici gizli cihazlari
// tek tek bulup "goster"e basabilsin. Geri almak GizlemeyiKaldir'i
// cagirir; HTTP ucu DELETE /api/devices/{ip}/hidden (handleUnhideDevice) --
// yani gizleme GERI ALINABILIR (bkz. Gorev 8).
func (s *Store) CihaziGizle(clientIP string) error {
	clientIP = strings.TrimSpace(clientIP)
	if clientIP == "" {
		return fmt.Errorf("istemci adresi bos olamaz")
	}
	_, err := s.db.Exec(`
		INSERT INTO gizlenen_cihazlar (client_ip, gizlendi) VALUES (?,?)
		ON CONFLICT(client_ip) DO UPDATE SET gizlendi = excluded.gizlendi`,
		clientIP, time.Now().UTC().Format(tsLayout))
	if err != nil {
		return fmt.Errorf("cihaz gizlenemedi: %w", err)
	}
	return nil
}

// GizlemeyiKaldir, bir cihazi gizleme listesinden cikartir; okuma
// sorgularinda tekrar gorunur olur.
func (s *Store) GizlemeyiKaldir(clientIP string) error {
	clientIP = strings.TrimSpace(clientIP)
	if clientIP == "" {
		return fmt.Errorf("istemci adresi bos olamaz")
	}
	_, err := s.db.Exec("DELETE FROM gizlenen_cihazlar WHERE client_ip = ?", clientIP)
	if err != nil {
		return fmt.Errorf("gizleme kaldirilamadi: %w", err)
	}
	return nil
}

// GizlenenCihazlar, su anda gizli olan tum istemci adreslerini doner.
//
// CAGIRAN (controlpanel/api.go:gizliKapsam) bunu YALNIZCA istek sahibi
// izleyici ise okuyup QueryFilter/StatsFilter/DeviceFilter.GizliIPs
// alanina yazar -- yonetici icin bu alan BOS birakilir. Gizleme boylece
// SUNUCU tarafinda zorlanir (istemciden gelen bir parametre bunu
// deldiremez) ama SADECE izleyici rolu icin.
func (s *Store) GizlenenCihazlar() ([]string, error) {
	rows, err := s.db.Query("SELECT client_ip FROM gizlenen_cihazlar")
	if err != nil {
		return nil, fmt.Errorf("gizleme listesi okunamadi: %w", err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var ip string
		if err := rows.Scan(&ip); err != nil {
			return nil, err
		}
		out = append(out, ip)
	}
	return out, rows.Err()
}

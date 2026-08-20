-- M2'de bastan genis kurulan sema, OpenObserve gecisiyle DARALDI: DNS
-- sorgu kayitlari (dns_queries) ve o tabloya bakan v_sorgular gorunumu
-- burada YOK -- ikisi de OpenObserve'in "dns_queries" stream'inde. SQLite
-- artik yalnizca DURUM tutuyor: cihaz adlari, gizleme listesi, SNI olaylari.

-- Cihaz adlari. "bu adres kimindi?" sorusunu cozer.
--
-- Neden ayri tablo: isim, kaydin degil CIHAZIN ozelligi. Sorgu kaydina
-- yazsaydik, bir cihaza sonradan isim verildiginde gecmis tum kayitlari
-- yeniden yazmak gerekirdi. Burada isim tek satirda durur, okuma aninda
-- birlestirilir; isim degisince gecmis kendiliginden guncel olur.
CREATE TABLE IF NOT EXISTS device_names (
    client_ip TEXT PRIMARY KEY,
    name      TEXT NOT NULL,
    updated   DATETIME NOT NULL
);

-- Gizlenen cihazlar. "beni sil" talebine ANINDA cevap vermek icin.
--
-- dns_queries OpenObserve'de ve orada gercek silme ERTELENMIS (dosyalar en
-- erken 1 saat sonra gider, bkz. storage/openobserve.go:AraligiSil).
-- Kullanici bu sureyi bekleyemez. Buraya eklenen adres Query/Stats/Devices
-- sorgularindan SUNUCU TARAFINDA disari cikartilir (bkz. storage/gizleme.go);
-- veri fiziksel olarak SILINMEZ, yalnizca gorunurluk kapanir. Gercek silme
-- saklama suresi dolunca EskiKayitlariSil ile zaten gerceklesir.
CREATE TABLE IF NOT EXISTS gizlenen_cihazlar (
    client_ip TEXT PRIMARY KEY,
    gizlendi  DATETIME NOT NULL
);

-- M8'de sniffer dolduracak, tabloyu simdiden olusturuyoruz.
CREATE TABLE IF NOT EXISTS sni_events (
    id       INTEGER PRIMARY KEY AUTOINCREMENT,
    ts       DATETIME NOT NULL,
    src_ip   TEXT NOT NULL,
    dst_ip   TEXT NOT NULL,
    dst_port INTEGER,
    sni      TEXT NOT NULL,
    proto    TEXT
);

CREATE INDEX IF NOT EXISTS idx_sni_src_ts ON sni_events(src_ip, ts);
CREATE INDEX IF NOT EXISTS idx_sni_name   ON sni_events(sni);

-- M2: Sema bastan genis kuruluyor.
-- decision / rule_id / profile / service sutunlari M4-M5'e kadar bos kalacak,
-- ama simdi eklendigi icin sonradan migration yazmak gerekmiyor.

CREATE TABLE IF NOT EXISTS dns_queries (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    ts          DATETIME NOT NULL,
    client_ip   TEXT NOT NULL,
    client_name TEXT,
    profile     TEXT,
    qname       TEXT NOT NULL,
    base_domain TEXT,
    service     TEXT,
    qtype       TEXT,
    rcode       TEXT,
    answers     TEXT,
    decision    TEXT,
    rule_id     TEXT,
    latency_ms  REAL
);

CREATE INDEX IF NOT EXISTS idx_q_ts        ON dns_queries(ts);
CREATE INDEX IF NOT EXISTS idx_q_client_ts ON dns_queries(client_ip, ts);
CREATE INDEX IF NOT EXISTS idx_q_decision  ON dns_queries(decision);
CREATE INDEX IF NOT EXISTS idx_q_base      ON dns_queries(base_domain);

-- Cihaz adlari. "bu adres kimindi?" sorusunu cozer.
--
-- Neden ayri tablo: isim, kaydin degil CIHAZIN ozelligi. dns_queries.client_name
-- sutununa yazsaydik, bir cihaza sonradan isim verildiginde gecmis 780 satiri
-- yeniden yazmak gerekirdi. Burada isim tek satirda durur, okuma aninda
-- birlestirilir; isim degisince gecmis kendiliginden guncel olur.
CREATE TABLE IF NOT EXISTS device_names (
    client_ip TEXT PRIMARY KEY,
    name      TEXT NOT NULL,
    updated   DATETIME NOT NULL
);

-- Okunabilir gorunum. Ham tablo yerine bunu ac: basliklar acik, saat yerel,
-- bos cevabin sebebi yaziyor. Tip/Sonuc kisaltmalarinin aciklamasi artik
-- veritabaninda degil: bkz. storage/referans.go. Panel bu aciklamalari
-- /api/reference ucundan alip kendisi gosteriyor; gorunumun bunlari icermesi
-- gerekmiyor.
-- IF NOT EXISTS yerine DROP+CREATE: sema dosyasi degisince gorunum de guncellensin.
DROP VIEW IF EXISTS v_sorgular;
CREATE VIEW v_sorgular AS
SELECT
    q.id                                                  AS "id",
    datetime(q.ts, 'localtime')                           AS "Zaman",
    q.client_ip                                           AS "Cihaz",
    q.qtype                                               AS "Tip",
    q.qname                                               AS "Alan adi",
    q.rcode                                               AS "Sonuc",
    COALESCE(NULLIF(q.answers, ''), '-')                  AS "Cevap IP",
    CASE
        WHEN q.answers IS NOT NULL AND q.answers <> '' THEN ''
        WHEN q.rcode = 'SERVFAIL' THEN 'Ust sunucu cevap vermedi - gercek kayip'
        WHEN q.rcode = 'NXDOMAIN' THEN 'Isim yok, cevaplanacak bir sey de yok'
        WHEN q.qtype IN ('HTTPS', 'SVCB') THEN 'Normal - bu tip A/AAAA kaydi tasimaz'
        WHEN q.qtype = 'AAAA' THEN 'Normal - ismin IPv6 kaydi yok (NODATA)'
        ELSE 'Bu tipte IP dondurulmez'
    END                                                   AS "Cevap neden bos",
    ROUND(q.latency_ms, 1)                                AS "Sure ms",
    COALESCE(NULLIF(q.decision, ''), '-')                 AS "Karar",
    COALESCE(NULLIF(q.rule_id, ''), '-')                  AS "Kural"
FROM dns_queries q
ORDER BY q.ts DESC;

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

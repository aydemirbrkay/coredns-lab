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

-- Referans tablolari: ham tabloya bakarken "bu kisaltma ne demek" sorusunun
-- cevabi veritabaninin icinde dursun. Harici goruntuleyicilerde (DB Browser,
-- VS Code eklentisi) tooltip yazamadigimiz icin aciklama veri olarak duruyor.
CREATE TABLE IF NOT EXISTS ref_qtype (
    qtype    TEXT PRIMARY KEY,
    aciklama TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS ref_rcode (
    rcode    TEXT PRIMARY KEY,
    aciklama TEXT NOT NULL
);

INSERT OR REPLACE INTO ref_qtype (qtype, aciklama) VALUES
    ('A',     'Tip 1 - alan adinin IPv4 adresi'),
    ('AAAA',  'Tip 28 - alan adinin IPv6 adresi'),
    ('HTTPS', 'Tip 65 - baglanti oncesi yetenek sorgusu: HTTP/3 destegi, ECH yapilandirmasi, IP ipucu. A/AAAA kaydi tasimaz'),
    ('SVCB',  'Tip 64 - genel servis baglama kaydi. HTTPS bunun HTTP e ozel hali'),
    ('PTR',   'Tip 12 - ters cozumleme: IP adresinden isim'),
    ('CNAME', 'Tip 5 - takma ad, baska bir isme yonlendirme'),
    ('NS',    'Tip 2 - alan adinin yetkili isim sunuculari'),
    ('SOA',   'Tip 6 - bolgenin yetki kaydi'),
    ('MX',    'Tip 15 - alan adinin posta sunuculari'),
    ('TXT',   'Tip 16 - serbest metin kaydi (SPF, dogrulama)'),
    ('SRV',   'Tip 33 - servis konumu: sunucu adi ve port'),
    ('CAA',   'Tip 257 - hangi sertifika otoritesi bu alan icin sertifika verebilir'),
    ('ANY',   'Tip 255 - elindeki tum kayitlar. Cogu sunucu artik reddeder');

INSERT OR REPLACE INTO ref_rcode (rcode, aciklama) VALUES
    ('NOERROR',  'Kod 0 - basarili. Cevap listesi bos olabilir (NODATA: isim var ama o tipte kayit yok)'),
    ('FORMERR',  'Kod 1 - sorgu bicimi bozuk, sunucu ayristiramadi'),
    ('SERVFAIL', 'Kod 2 - cozumleme basarisiz. Bu projede sebebi genelde ust sunucu zaman asimi'),
    ('NXDOMAIN', 'Kod 3 - boyle bir alan adi yok'),
    ('NOTIMP',   'Kod 4 - sunucu bu sorgu turunu desteklemiyor'),
    ('REFUSED',  'Kod 5 - sunucu cevaplamayi reddetti. Ileride engelleme karari bu kodla verilebilir'),
    ('YXDOMAIN', 'Kod 6 - olmamasi gereken isim var (dinamik guncelleme)'),
    ('YXRRSET',  'Kod 7 - olmamasi gereken kayit kumesi var'),
    ('NXRRSET',  'Kod 8 - olmasi gereken kayit kumesi yok'),
    ('NOTAUTH',  'Kod 9 - sunucu bu bolge icin yetkili degil'),
    ('NOTZONE',  'Kod 10 - isim belirtilen bolgenin disinda');

-- Okunabilir gorunum. Ham tablo yerine bunu ac: basliklar acik, saat yerel,
-- kisaltmalarin karsisinda aciklamasi var, bos cevabin sebebi yaziyor.
-- IF NOT EXISTS yerine DROP+CREATE: sema dosyasi degisince gorunum de guncellensin.
DROP VIEW IF EXISTS v_sorgular;
CREATE VIEW v_sorgular AS
SELECT
    q.id                                                  AS "id",
    datetime(q.ts, 'localtime')                           AS "Zaman",
    q.client_ip                                           AS "Cihaz",
    q.qtype                                               AS "Tip",
    COALESCE(t.aciklama, 'bilinmeyen sorgu tipi')         AS "Tip ne demek",
    q.qname                                               AS "Alan adi",
    q.rcode                                               AS "Sonuc",
    COALESCE(r.aciklama, 'bilinmeyen sonuc kodu')         AS "Sonuc ne demek",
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
LEFT JOIN ref_qtype t ON t.qtype = q.qtype
LEFT JOIN ref_rcode r ON r.rcode = q.rcode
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

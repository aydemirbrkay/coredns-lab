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

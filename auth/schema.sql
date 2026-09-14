-- M3.5: kimlik dogrulama ve yetkilendirme.
--
-- Bu sema querylog.db'den AYRI bir dosyada (auth.db) yasar. Sebep: olcum
-- veritabani analiz icin disari tasinabilir, paylasilabilir, silinebilir --
-- kimlik bilgileri onunla birlikte gitmemeli. Saklama sureleri de bagimsiz:
-- M9'da dns_queries 30 gunde temizlenecek, hesaplar temizlenmemeli.

CREATE TABLE IF NOT EXISTS users (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    -- COLLATE NOCASE: "Berkay" ile "berkay" ayni hesap sayilir, iki farkli
    -- kullanici acilamaz.
    kullanici_adi TEXT NOT NULL UNIQUE COLLATE NOCASE,
    parola_hash   TEXT NOT NULL,
    rol           TEXT NOT NULL CHECK (rol IN ('yonetici', 'izleyici')),
    olusturuldu   DATETIME NOT NULL,
    son_giris     DATETIME,
    -- Parolayi YONETICI belirlediyse 1: kullanici ilk girisinde
    -- degistirmek zorunda. Bkz. auth.go User.ParolaDegistirmeli.
    parola_degistirmeli INTEGER NOT NULL DEFAULT 0
);

-- Oturumlar.
--
-- Jetonun KENDISI degil, SHA-256 ozeti saklanir: veritabani sizarsa acik
-- oturumlar ele gecirilemez.
--
-- Burada SHA-256 kullanmak DOGRU -- parolada yanlis olmasinin sebebi
-- parolalarin dusuk entropili ve tahmin edilebilir olmasiydi. Oturum jetonu
-- 256 bitlik kriptografik rastgele bir deger; sozluk saldirisi diye bir sey
-- soz konusu degil, o yuzden yavas hash gerekmiyor.
CREATE TABLE IF NOT EXISTS sessions (
    token_hash   TEXT PRIMARY KEY,
    user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    olusturuldu  DATETIME NOT NULL,
    son_kullanim DATETIME NOT NULL,
    biter        DATETIME NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_sessions_user  ON sessions(user_id);
CREATE INDEX IF NOT EXISTS idx_sessions_biter ON sessions(biter);

-- Denetim kaydi: kim ne zaman ne yapti.
--
-- kullanici alani metin olarak tutuluyor, users tablosuna referans degil:
-- hesap silinse bile gecmis kayit anlamli kalmali. Basarisiz girislerde de
-- var olmayan bir kullanici adi yazilabilir.
CREATE TABLE IF NOT EXISTS audit (
    id        INTEGER PRIMARY KEY AUTOINCREMENT,
    ts        DATETIME NOT NULL,
    kullanici TEXT,
    eylem     TEXT NOT NULL,
    detay     TEXT,
    ip        TEXT
);

CREATE INDEX IF NOT EXISTS idx_audit_ts ON audit(ts);

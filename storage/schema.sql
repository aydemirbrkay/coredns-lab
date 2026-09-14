-- M2'de bastan genis kurulan sema, OpenObserve gecisiyle DARALDI: DNS
-- sorgu kayitlari (dns_queries) ve o tabloya bakan v_sorgular gorunumu
-- burada YOK -- ikisi de OpenObserve'in "dns_queries" stream'inde. SQLite
-- artik yalnizca DURUM tutuyor: cihaz adlari, gizleme listesi, SNI olaylari.
--
-- OpenObserve erisilemez oldugu surelerde (Docker/WSL2 kapali, uzun
-- kesintiler) kayitlar SESSIZCE KAYBOLMAZ: storage/kuyruk.go diske
-- kuyruklar, servis donunce gonderir. Bu kuyrugun eskiden (KRITIK bulgu,
-- bkz. docs/denetim-2026-09-02.md K1) 4 saatlik sessiz bir tazelik siniri
-- vardi; 720 saate (30 gun, OpenObserve'un kendi ingest penceresiyle
-- eslesecek sekilde, bkz. tools/openobserve-baslat.ps1) genisletildi.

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

-- M4 politika motoru: "firewall" kurallari.
--
-- Neden SQLite (OpenObserve degil): bu DURUM verisi, log degil. Kurallar
-- okunup yazilan, guncellenen, silinen bir kume; zaman serisi degil.
-- Projenin ayrimi net: log -> OpenObserve, durum -> SQLite.
--
-- VARSAYILAN: hicbir alan adi bastan engelli DEGIL. Bu tablo bosken her
-- sorgu "allow" alir; engelleme YALNIZCA kullanicinin koydugu bir satirla
-- olusur.
--
-- hedef_tipi bugun yalnizca 'domain'. 'kategori' ve 'servis' Dilim 3'te,
-- kapsam_tipi'nin 'cihaz'/'grup' degerleri Dilim 4'te devreye girecek --
-- CHECK kisitlari simdiden genis tutuldu ki o dilimler sema gocu
-- gerektirmesin (storage paketinde goc mekanizmasi YOK, bkz. store.go).
--
-- aksiyon icinde 'allow' de var: kategori genelinde engel varken tekil bir
-- alan adina ISTISNA tanimak icin gerekli olacak (en uzun sonek kazanir,
-- bkz. domainmatch). Bugun panel yalnizca watch/block/deny sunuyor.


CREATE TABLE IF NOT EXISTS politika_kurallari (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    hedef_tipi  TEXT NOT NULL DEFAULT 'domain'
                CHECK(hedef_tipi IN ('domain','kategori','servis')),
    hedef       TEXT NOT NULL,
    aksiyon     TEXT NOT NULL
                CHECK(aksiyon IN ('allow','watch','block','deny')),
    kapsam_tipi TEXT NOT NULL DEFAULT 'global'
                CHECK(kapsam_tipi IN ('global','cihaz','grup')),
    kapsam      TEXT NOT NULL DEFAULT '',
    oncelik     INTEGER NOT NULL DEFAULT 0,
    olusturuldu DATETIME NOT NULL,
    olusturan   TEXT NOT NULL DEFAULT ''
);

-- Ayni hedefe ayni kapsamda IKI kural olamaz: ikincisi birincinin uzerine
-- yazilir (bkz. KuralEkle). Aksi halde hangisinin kazandigi kayit
-- sirasina kalirdi ve panelde ayni satir iki kez gorunurdu.
CREATE UNIQUE INDEX IF NOT EXISTS idx_kural_hedef
    ON politika_kurallari(hedef_tipi, hedef, kapsam_tipi, kapsam);

-- Dilim 3: kategori ve servis siniflandirmasi.
--
-- servisler: "instagram", "youtube" gibi PLATFORMLAR. Kategori kirilimina
-- inildiginde ("sosyal medyada en cok nerede vakit gecirdi") gosterilecek
-- olan birim bu.
--
-- kategori_domain: alan adi -> kategori + servis. Tek satir = tek alan adi;
-- ONCELIK sutunu hangi kaynagin kazandigini belirler (guncel siralama
-- icin bkz. storage/kategori.go:kaynakOncelikleri -- 0 gomulu, sonra
-- katalog kaynaklari (metarules < hagezi < v2fly < adguard), en ustte
-- elle). CHECK kisiti calisma zamaninda kaynakKisitiniGenislet ile
-- genisletiliyor (bkz. store.go) -- burada hala ESKI/dar hali duruyor,
-- eslemeKisitiniGenislet'teki AYNI kasitli desen (schema.sql "genesis"
-- halini tutuyor, goc Go tarafinda).
--
-- Neden tek satir + oncelik (her kaynak icin ayri satir DEGIL): okuma yolu
-- her sorguda calisiyor ve "hangi kaynak kazandi" hesabini orada yapmak
-- gereksiz. Yazma aninda cozuluyor: dusuk oncelikli bir kaynak, yuksek
-- oncelikli bir satirin UZERINE YAZAMAZ (bkz. storage/kategori.go).
-- Boylece katalog yeniden indirildiginde kullanicinin elle duzeltmeleri
-- korunur.
CREATE TABLE IF NOT EXISTS servisler (
    id       TEXT PRIMARY KEY,
    ad       TEXT NOT NULL,
    kategori TEXT NOT NULL,
    kaynak   TEXT NOT NULL DEFAULT 'gomulu',
    oncelik  INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS kategori_domain (
    domain    TEXT PRIMARY KEY,
    kategori  TEXT NOT NULL,
    servis_id TEXT NOT NULL DEFAULT '',
    kaynak    TEXT NOT NULL
              CHECK(kaynak IN ('gomulu','katalog','elle')),
    oncelik   INTEGER NOT NULL,
    eklendi   DATETIME NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_kategori_domain_kategori
    ON kategori_domain(kategori);
CREATE INDEX IF NOT EXISTS idx_kategori_domain_servis
    ON kategori_domain(servis_id);

-- Kategori anahtarindan (kategori_domain.kategori/servisler.kategori
-- ile AYNI serbest metin) panelde gosterilecek OKUNABILIR ada eslesme.
--
-- NEDEN GEREKLI (10 Eylul 2026): kategoriler kendi basina bir varlik
-- DEGIL, yalnizca servisler/kategori_domain uzerinde serbest metin
-- olarak duruyordu -- gorunen ad hicbir yerde saklanmiyordu, panel
-- (controlpanel/web/app.js) sabit bir KATEGORI_ADLARI sozlugune
-- guveniyordu. Kullanici panelden YENI bir kategori olusturdugunda bu
-- sozlukte karsiligi olmadigi icin ham anahtar (orn. "saglik") ekranda
-- ciplak gorunuyordu. Bu tablo o sozlugun YERINI aliyor -- gomulu 14
-- kategori KategorileriTohumla ile (bkz. kategoriAdlariniTohumla)
-- onceden dolduruluyor, kullanicinin kendi olusturdugu kategoriler de
-- ayni yoldan (KategoriAdiYaz) buraya yaziliyor.
CREATE TABLE IF NOT EXISTS kategoriler (
    anahtar TEXT PRIMARY KEY,
    ad      TEXT NOT NULL
);

-- Kullanicinin "kategoriyi kalici sil" dedigi kategori adlari.
--
-- NEDEN GEREKLI: KategorileriTohumla HER ACILISTA gomulu listeyi yeniden
-- yazar, katalog indirme de kendi listesini tekrar yazabilir -- yalnizca
-- kategori_domain/servisler satirlarini silmek YETMEZ, bir sonraki
-- tohumlama/indirmede kategori SESSIZCE GERI GELIR. Buraya yazilan bir
-- kategori adi KategoriYaz/ServisYaz tarafindan kontrol edilir ve o
-- kategoriye ELLE DISI (gomulu/katalog) hicbir yeni satir yazilmaz (bkz.
-- storage/kategori.go KategoriKaliciSil).
CREATE TABLE IF NOT EXISTS kategori_kalici_silinmis (
    kategori TEXT PRIMARY KEY,
    silindi  DATETIME NOT NULL
);

-- Katalog kaynaklarinin (AdGuard/v2fly/HaGeZi/meta-rules-dat) HTTP
-- ETag/Last-Modified onbellegi -- kosullu indirme (If-None-Match) icin.
-- kaynak_adresi indirilen HTTP adresi, DNS'te filtrelenen bir alan adi
-- DEGIL (bkz. storage/katalog.go paket yorumu) -- salt fetch-onbellek
-- muhasebesi, dnsfilter'in domain-esleme motoruna hic girmiyor. Birincil
-- anahtar KAYNAK ADI degil ADRES: HaGeZi tek dosya degil, en az 5 ayri
-- adres barindiriyor (doh.txt, native.samsung.txt...), her biri kendi
-- ETag'ini bagimsiz tasimali.
CREATE TABLE IF NOT EXISTS katalog_meta (
    kaynak_adresi TEXT PRIMARY KEY,
    kaynak        TEXT NOT NULL,
    etag          TEXT NOT NULL DEFAULT '',
    son_degisim   TEXT NOT NULL DEFAULT '',
    son_kontrol   DATETIME NOT NULL
);

-- Dilim 4: cihaz gruplari, kategori presetleri, preset atamalari.
--
-- Uc sabit grup: misafir/admin/calisan. "admin" panelin var olan
-- "yonetici" ROLUNDEN farkli bir kavram (biri panele giris, digeri bu
-- cihazin hangi guven katmaninda oldugu) -- kasitli isim benzerligi,
-- karistirilmasi arayuz tarafinda cozuluyor.
CREATE TABLE IF NOT EXISTS cihaz_gruplari (
    client_ip TEXT PRIMARY KEY,
    grup      TEXT NOT NULL CHECK(grup IN ('misafir','admin','calisan')),
    updated   DATETIME NOT NULL
);

-- Adlandirilmis, yeniden kullanilabilir kategori preseti. "varsayilan_aksiyon"
-- preset icinde ayrica belirtilmeyen platformlara uygulanir; "watch" (izle)
-- fiilen "engelleme yok, yalniz logla" ile ayni sey oldugu icin varsayilan
-- deger o. olusturan/olusturuldu YOK: provenance zaten denetim kaydinda.
CREATE TABLE IF NOT EXISTS kategori_presetleri (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    isim               TEXT NOT NULL,
    taban_kategori     TEXT NOT NULL,
    varsayilan_aksiyon TEXT NOT NULL DEFAULT 'watch'
                       CHECK(varsayilan_aksiyon IN ('allow','watch','block','deny'))
);

-- Preset icindeki platform bazli istisnalar ("AliExpress: engelle").
CREATE TABLE IF NOT EXISTS kategori_preset_girdileri (
    preset_id INTEGER NOT NULL REFERENCES kategori_presetleri(id),
    servis_id TEXT NOT NULL,
    aksiyon   TEXT NOT NULL CHECK(aksiyon IN ('allow','watch','block','deny')),
    PRIMARY KEY (preset_id, servis_id)
);

-- Bu kapsam (cihaz/grup) + bu kategori icin hangi preset aktif.
CREATE TABLE IF NOT EXISTS preset_atamalari (
    kapsam_tipi TEXT NOT NULL CHECK(kapsam_tipi IN ('cihaz','grup')),
    kapsam      TEXT NOT NULL,
    kategori    TEXT NOT NULL,
    preset_id   INTEGER NOT NULL REFERENCES kategori_presetleri(id),
    atandi      DATETIME NOT NULL,
    PRIMARY KEY (kapsam_tipi, kapsam, kategori)
);

-- M6 zamanlama: adlandirilmis, yeniden kullanilabilir zaman planlari.
-- tur='tekil': coklu gun secimi + TEK saat araligi (zaman_plani_araliklari).
-- tur='birlesik': birden fazla tekil planin birlesimi (zaman_plani_uyeleri,
-- OR semantigi). "grup" DEGIL "birlesik" -- kapsam_tipi='grup' (cihaz
-- gruplari) ile ayni kelimeyi paylasip karismasin diye (bkz.
-- docs/superpowers/specs/2026-09-04-zaman-planlari-design.md).
CREATE TABLE IF NOT EXISTS zaman_planlari (
    id   INTEGER PRIMARY KEY AUTOINCREMENT,
    isim TEXT NOT NULL,
    tur  TEXT NOT NULL CHECK(tur IN ('tekil','birlesik'))
);

CREATE TABLE IF NOT EXISTS zaman_plani_araliklari (
    plan_id   INTEGER NOT NULL REFERENCES zaman_planlari(id),
    gunler    TEXT NOT NULL,
    baslangic TEXT NOT NULL,
    bitis     TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_zaman_plani_araliklari_plan
    ON zaman_plani_araliklari(plan_id);

CREATE TABLE IF NOT EXISTS zaman_plani_uyeleri (
    birlesik_id INTEGER NOT NULL REFERENCES zaman_planlari(id),
    uye_id      INTEGER NOT NULL REFERENCES zaman_planlari(id)
);
CREATE INDEX IF NOT EXISTS idx_zaman_plani_uyeleri_birlesik
    ON zaman_plani_uyeleri(birlesik_id);

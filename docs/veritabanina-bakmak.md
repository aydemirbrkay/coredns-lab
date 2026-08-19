# Veritabanına Nasıl Bakılır

## Üç dosya, tek veritabanı

| Dosya | Nedir | Açılır mı |
|---|---|---|
| `querylog.db` | Ana veritabanı | ✅ **Açılacak dosya bu** |
| `querylog.db-wal` | Write-Ahead Log — henüz ana dosyaya işlenmemiş son yazmalar | ❌ Veritabanı değil |
| `querylog.db-shm` | WAL için paylaşılan bellek indeksi, kalıcı veri taşımaz | ❌ Veritabanı değil |

`-wal` veya `-shm` dosyasını bir SQLite aracıyla açmaya çalışırsan
`SQLITE_NOTADB: file is not a database` hatası alırsın. Bu doğru davranıştır,
araç bozuk değildir — o dosyalar veritabanı biçiminde değildir.

Üçü de ikili (binary) biçimdedir; `querylog.db` dahil hiçbiri metin editörüyle
okunmaz.

**`-wal` dosyasını asla elle silme.** İçinde ana dosyaya henüz yazılmamış
kayıtlar bulunur.

---

## WAL sorunu: araç neden eksik veri gösterebilir

WAL modunda yeni kayıtlar önce `-wal` dosyasına yazılır, ana dosyaya sonra
işlenir. Ölçüm sırasında `-wal` birkaç megabayta kadar büyüyebilir.

- **Gerçek SQLite motorunu kullanan araçlar** (`dbcheck`, DB Browser for
  SQLite, `sqlite3` CLI) iki dosyayı otomatik birleştirip **tam veriyi**
  gösterir. Ekstra bir şey yapman gerekmez.
- **Dosyayı ham okuyan araçlar** — özellikle VS Code'un WebAssembly tabanlı
  SQLite görüntüleyicileri — WAL'ı uygulamaz. `querylog.db`'yi açsan bile
  **eski ve eksik** veri görürsün.

Gözlenen örnek: ana dosya 200 KB iken `-wal` 4.1 MB idi; yani kayıtların
büyük çoğunluğu ana dosyada değildi.

### Çözüm: checkpoint

```
go run ./tools/dbcheck -checkpoint
```

WAL'ı ana dosyaya işler ve `-wal` dosyasını sıfırlar. Çıktı:

```
checkpoint tamam: -wal bosaldi, tum kayitlar querylog.db icinde
```

Bundan sonra `querylog.db`'yi herhangi bir görüntüleyiciyle açabilirsin.
Sunucu çalışmaya devam ettikçe `-wal` yeniden dolar; ham okuyan bir araçla
bakacaksan her seferinde önce checkpoint çalıştır.

Sunucu çalışırken checkpoint güvenlidir — kayıt kaybolmaz, sadece verinin
konumu değişir.

---

## `v_sorgular` — ham tablo yerine bunu aç

Görüntüleyicilerin arayüzüne tooltip ekleyemeyiz (üçüncü parti araçlar), bu
yüzden açıklamalar **veritabanının içine** kondu. Şemada iki referans tablosu
ve bir görünüm var:

| Nesne | İçeriği |
|---|---|
| `ref_qtype` | 13 sorgu tipinin açıklaması |
| `ref_rcode` | 11 sonuç kodunun açıklaması |
| `v_sorgular` | `dns_queries` + açıklamalar, okunabilir başlıklarla |

Herhangi bir SQLite aracında tablo listesinden `v_sorgular`'ı seç:

```sql
SELECT * FROM v_sorgular LIMIT 50;
```

Ham tablodan farkları:

- **Başlıklar açık:** `ts` → *Zaman*, `qtype` → *Tip*, `rcode` → *Sonuç*
- **Saat yerel:** `datetime(ts, 'localtime')` ile Türkiye saati. Ham tabloda
  UTC görünmesi tasarım gereğidir (M8 korelasyonu), burada çevrilmiş hâli var
- **Kısaltmanın yanında anlamı:** *Tip ne demek* ve *Sonuç ne demek*
  sütunları. `HTTPS` satırında "Tip 65 - bağlantı öncesi yetenek sorgusu…"
  yazar
- **Boş cevabın sebebi yazılı:** *Cevap neden boş* sütunu, hangi durumun
  normal hangisinin gerçek kayıp olduğunu söyler:

| Durum | Sütunda görünen |
|---|---|
| `HTTPS` / `SVCB`, cevap boş | Normal - bu tip A/AAAA kaydı taşımaz |
| `AAAA`, cevap boş | Normal - ismin IPv6 kaydı yok (NODATA) |
| `SERVFAIL` | Üst sunucu cevap vermedi - **gerçek kayıp** |
| `NXDOMAIN` | İsim yok, cevaplanacak bir şey de yok |

Referans tabloları şema dosyasında tanımlı
([storage/schema.sql](../storage/schema.sql)); veritabanı her açıldığında
tazelenir, elle bakım gerekmez. Aynı metinler M3 panelindeki `?` ipuçlarını da
besleyecek.

---

## Hangi aracı ne zaman

| Araç | Kurulum | Ne zaman |
|---|---|---|
| `tools/dbcheck` | Hazır, projede | Hızlı özet: cihazlar, en çok sorulan alanlar, son kayıtlar. Filtreler: `-client`, `-q`, `-decision`, `-since`, `-limit` |
| `sqlite3` CLI | `winget install -e --id SQLite.SQLite` | Serbest SQL sorgusu: `sqlite3 querylog.db "SELECT ..."` |
| DB Browser for SQLite | `winget install -e --id DBBrowserForSQLite.DBBrowserForSQLite` | Tabloyu gözle gezmek, SQL yazmak. Sunucu çalışırken **"Read only"** kipinde aç |
| VS Code SQLite eklentisi | `code --install-extension qwtel.sqlite-viewer` | Editörden hızlı bakış — **önce checkpoint çalıştır** |

---

## Sık kullanılan sorgular

```sql
-- Tip x sonuc dagilimi
SELECT qtype, rcode, COUNT(*) FROM dns_queries
GROUP BY qtype, rcode ORDER BY 3 DESC;

-- Bir cihazin son gezinmesi
SELECT ts, qname, answers FROM dns_queries
WHERE client_ip = '192.168.1.50' AND qtype = 'A'
ORDER BY ts DESC LIMIT 50;

-- En cok sorulan alan adlari
SELECT qname, COUNT(*) c FROM dns_queries
GROUP BY qname ORDER BY c DESC LIMIT 20;

-- Yavas sorgular (ust sunucu zaman asimi)
SELECT qtype, qname, rcode, latency_ms FROM dns_queries
WHERE latency_ms > 1000 ORDER BY latency_ms DESC LIMIT 20;
```

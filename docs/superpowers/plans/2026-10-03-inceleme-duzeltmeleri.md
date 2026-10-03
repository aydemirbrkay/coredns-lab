# İnceleme Düzeltmeleri — Uygulama Planı

> **Ajanlar için:** superpowers:executing-plans ile görev görev uygulanır. Her düzeltme TDD: önce bulguyu yeniden üreten test, kırmızı, sonra kod, yeşil, sonra paketin tamamı. Adımlar `- [ ]` ile izlenir.

**Amaç:** 2026-10-03 çok ajanlı incelemenin (3 ana + 9 alt ajan) doğrulanmış bulgularının hepsini, küçükler dahil, kapatmak.

**Mimari:** Yeni özellik yok; mevcut akış yerinde düzeltiliyor. Tek yapısal değişiklik, depo arayüzünün "kayıt yok" ile "Redis hatası"nı ayırması (Görev 1). Birçok bulgu bu kökten çıkıyor.

**Teknoloji:** Go 1.26.6 / CoreDNS 1.14.6, go-redis v9 (Memurai), React 19 + react-querybuilder 8.24.1, Vite, PowerShell 5.1 betikleri.

**Spec'ler:** `docs/superpowers/specs/2026-09-21-kural-motoru-design.md`, `docs/superpowers/specs/2026-10-01-geoip-ulke-design.md`. Spec'in bulguyla çeliştiği yerde (GET davranışı, DO biti, POST /api/katalog, günsüz plan) karar aşağıda yazılı ve spec aynı görevde güncellenir.

**Plan biçimi notu:** Bu bir düzeltme listesi. Kök nedenler incelemede bulundu ve kod izleriyle doğrulandı. Bu yüzden görevler tam kod yerine **karar + test adı + beklenen davranış** taşır. Kod TDD döngüsünde yazılır. Bulgu kaynakları: `scratchpad/raporlar.md` + konuşmadaki 1b ve Ana Ajan 3 raporları.

## Global Kısıtlar

- Canlı Redis'e (127.0.0.1:6379) test yazılacaksa önce `HGET` ile yedek alınır, sonra birebir geri yüklenir. Testler sahte depo ya da atılabilir Memurai örneği kullanır.
- `openobserve.env` / `geoip.env` içeriği okunmaz, yazdırılmaz. MaxMind'a indirme yapılmaz.
- `webpanel/web/` derleme çıktısı commit'lenir (`npm run build`). go:embed derleme zamanında çalışır.
- Her görev sonunda `go test ./... -race -count=1` yeşil; UI görevlerinde `npm run build` temiz.
- Commit iletileri Türkçe, `alan: özet` biçiminde (ör. `kural: ...`, `ui: ...`).

## İnceleme Odağı (testlerin kaçırabileceği beş durum)

1. Redis yeniden başladıktan sonraki **ilk** komut hata verir (Windows'ta connCheck yok, MaxRetries=-1). Kayıt yolu bunu "kayıt yok" sanmamalı. Görev 1'de TCP vekiliyle restart taklidi testi.
2. Gerçek klavye girişi (tuş tuş) RQB'de odağı korumalı. Playwright `fill()` bunu yakalamaz; `pressSequentially` kullanılır (Görev 8).
3. Panel açıkken Redis düşerse "kural yok" ekranı çıkmamalı; o ekrandan kayıt yapılamamalı (Görev 7 + 9).
4. Bağlı kuralların olduğu bir grubu aynı taslakta silip yeni grup eklemek, kuralı yeni gruba bağlamamalı (Görev 9).
5. `cevap_ulke` kuralına ulaşan ama alan adı yaprağı yanlış olan sorgu upstream'e gitmemeli (Görev 3, sayaçlı sahte Next).

---

### Görev 1: Depo, "kayıt yok" ile "Redis hatası"nı ayırır

**Bulgular:** Ö1/1a-2/1c-1/2a-1 (profil okunamazken grup/plan kaydı boş profili derleyip RAM'e takıyor ve Redis'i tutarsız bırakıyor), 1c-5 (ikinci blok setup'ı politikayı boşla eziyor), 1a-4/1c-4 (ProfilBekle ile panel kaydı yarışı), 2a "açılışta yarım okuma".

**Kararlar:**
- `kural.Depo` metotları `(veri []byte, var bool, err error)` döner. `redis.Client` uygulaması `redis.Nil` → `(nil,false,nil)`, diğer her hata → `err`.
- `kaydet`: üç okumadan biri `err` dönerse **hiçbir şey yazılmaz, takas yapılmaz**. Hata `ErrDepoOkunamadi` ile sarılır; webpanel bunu 503'e çevirir (Görev 7).
- `YuklePolitika`: okuma hatasında, zaten yüklü bir politika varsa **ona dokunmaz** ve hatayı döner. Politika yoksa `ProfilBekle` başlar. Böylece ikinci blok birincinin politikasını ezemez.
- `politikayiYukle` `kaydetKilit`'i alır. ProfilBekle'nin okuması ile takası arasında panel kaydı araya giremez.

**Dosyalar:** `kural/dogrula.go`, `kural/setup.go`, `redis/profil.go`, `redis/politika.go`, ilgili `_test.go` dosyaları, `webpanel/api.go` (yalnızca imza uyumu).

- [ ] `TestKaydetProfilOkumaHatasindaYazmazTakasEtmez`: sahte depo ProfilJSON'da hata döner. `GruplarKaydet("[]")` hata vermeli, RAM'deki kural sayısı değişmemeli, gruplar Redis'e yazılmamalı. Kırmızı → düzelt → yeşil.
- [ ] `TestYuklePolitikaGeciciHatadaMevcutPolitikayiKorur`: önce başarılı yükleme, sonra okuma hatası. Kural sayısı korunmalı, hata dönmeli.
- [ ] `TestProfilBekleKayitlaYarismaz`: ProfilBekle'nin okuması ile takası arasına panel kaydı sokulur (kanca ile). Sonunda RAM'de yeni profil olmalı. `-race` ile.
- [ ] `TestProfilJSONRedisHatasiniAyirir` (redis paketi): kapalı porta bağlı istemci `err != nil` dönmeli; boş anahtar `(nil,false,nil)` dönmeli.
- [ ] `TestRestartSonrasiIlkKomutKaydiBozmaz`: TCP vekiliyle restart taklidi (scratchpad `2a/proxy_test.go` deseninden). Kayıt ya hata döner ya doğru çalışır; ASLA boş profil takası yok.
- [ ] Commit: `kural: depo okuma hatasi kayit yok sayilmaz; hata varken yazma/takas yok`

### Görev 2: Kural ağacı ve politika doğrulaması

**Bulgular:** Ana1-2/1a-1 (NOT altında boş alt grup her şeyle eşleşir), 1a-3/Ana1-3 (alan adı değerinde sondaki nokta, `*.`, baştaki nokta), 1a-5 (grup/zaman bilinmeyen operatör "=" gibi), 1a-6 (bilinmeyen field 400 değil), 1a-7 (combinator doğrulanmıyor; `"Rules"` yaprak sayılıyor), 1a-8 (üyesiz grup), 1a-9/1b-7/Ana1-5 (hedef kırpılmıyor; yinelenen kural ve yönlendirme id'leri), 3c (derin iç içe ağaçta karesel ayrıştırma; loopback/0.0.0.0 hedef), 1a-10 (günsüz plan; bayat yorum), 3a (`null` gövde her şeyi siler; `kurallar:null`).

**Kararlar:**
- **Boş alt grup:** kök dışındaki boş grup doğrulamada **reddedilir**: `kural "X": bos alt grup (kosul ekleyin ya da grubu silin)`. Kökte boş grup bugünkü gibi "hiç eşleşmez" kalır. Ek emniyet: çalışma anında boş grup kendi NOT'u ne olursa olsun **kuralı** eşleşmez yapar (üst gruba "bilinmiyor" yayılır, NOT bunu çeviremez).
- **Alan adı değeri:** sondaki nokta sessizce atılır. `*` ya da `.` ile başlayan değer reddedilir: `alt alan adlari icin "subdomainOf" kullanin`.
- **Bilinmeyen field:** doğrulama hatası (spec §12.2, 400).
- **Bilinmeyen operatör** (grup, zaman, ülke): çalışma anında `false` (spec §10), doğrulamada uyarı log'u kalır.
- **combinator:** yalnızca `and`/`or` (büyük-küçük harf duyarsız, normalleştirilir). Başka değer → hata. Grup ayrımı anahtarlara harf duyarsız bakar.
- **Derinlik sınırı:** 32. Ayrıştırma her düzeyde ham baytı yeniden taramaz (tek geçiş, `json.RawMessage` yerine `json.Decoder` ile ağaç). Hedef: 1 MB'lık geçerli gövde < 100 ms.
- **Üyesiz grup:** reddedilir: `grup "X" en az bir uye icermeli`.
- **Günsüz plan:** spec §11'e uyulur: kabul edilir, her zaman `false`. Panel bunu uyarıyla gösterir (Görev 9).
- **Yönlendirme:** hedef kırpılır. IP hedefte `0.0.0.0`, `::` ve loopback reddedilir (`engelleme icin "block" kullanin`). Yinelenen yönlendirme id'si ve yinelenen kural id'si reddedilir.
- **`null` ya da boş gövde:** profil, gruplar ve planlar için 400 (`bos govde`). Bütün silme işlemi açık bir `[]` / `{"kurallar":[]}` gönderimiyle yapılır. GET hiçbir zaman `null` dönmez, `[]` döner.
- `dugum.go:22-24`'teki bayat yorum düzeltilir.

**Dosyalar:** `kural/dugum.go`, `kural/dogrula.go`, `kural/grup.go`, `kural/zaman.go`, `kural/model.go`, testler.

- [ ] Her karar için tablo testi `TestDogrulaReddeder` (alt test adı = bulgu) ve `TestDegerlendirKenarDurumlari`. Hepsi önce kırmızı.
- [ ] `TestDerinAgacSinirlanir` (33 düzey → hata) ve `BenchmarkBuyukGovdeAyristirma` (1 MB < 100 ms).
- [ ] Commit(ler): `kural: bos alt grup, alan adi bicimi, combinator ve derinlik dogrulamasi`, `kural: yonlendirme hedefi ve yinelenen id dogrulamasi`

### Görev 3: DNS yolu davranışı

**Bulgular:** 1b-1/Ana1-4 (tembel çözüm kural düzeyinde), 1c-2 (HTTPS/SVCB ipv4hint/ipv6hint ülke engelini atlıyor), 1b-2 (alan adı hedefi kendi kuralına takılıp kendine CNAME dönüyor), 1b-6/1c-3 (zone'lu IPv6 → nil IP), 1b-4 (IP'ye yönlendirmede hedef IP'nin ülkesi öğrenilmiş haritaya yazılıyor), 1b-5 (KuralID kayda yazılmıyor), 1b-3 (DO biti telde yansıyor).

**Kararlar:**
- **Tembel çözüm yaprak düzeyinde:** `QueryContext` bir `CevapCoz func()` alanı taşır. `cevap_ulke` yaprağı yalnızca kendisi değerlendirildiğinde onu çağırır (en fazla bir kez). Kısa devre (VE'de önce yanlış, VEYA'da önce doğru) upstream çağrısını önler. Yaprak sırası kullanıcının sırasıdır.
- **HTTPS/SVCB:** `MesajUlkeleri` ipv4hint/ipv6hint değerlerini de okur. Engellenen yanıt zaten SOA'lı boş NOERROR olarak dönüyor (spec §7 tablosu).
- **Yönlendirme döngüsü:** sorgu adı, kuralın alan adı hedefinin kendisiyse (FQDN, harf duyarsız) o yönlendirme kuralı **atlanır**; sonraki kurallara geçilir. Uyarı sayfasının adı böylece normal çözülür.
- **Zone'lu IPv6:** `netip.ParseAddr` → `WithZone("")` → `net.IP`. İki yol (IP ve ülke) aynı ayrıştırmayı kullanır.
- **Ülke kaydı:** karar `allow` değilse (block/yönlendir) yanıttan ülke **öğrenilmez**, `CanliKayit.Ulke` boş kalır.
- **KuralID:** `CanliKayit` ve arşiv kaydına `kural_id` eklenir. Canlı akış tablosuna "Kural" sütunu eklenir (Görev 9).
- **DO biti:** CoreDNS'in `ScrubWriter`'ı istemcinin DO bitini zaten yansıtıyor ve bu engelleme yanıtında zararsız (RRSIG yok). Karar: spec'teki "DO yansıtılmaz" notu kaldırılır, `yanit.go`'daki gereksiz EDNS yansıtma sadeleştirilir. Telde ne çıktığını sabitleyen test eklenir.

**Dosyalar:** `kural/kural.go`, `kural/dugum.go`, `kural/yanit.go`, `internal/sorgubaglam/context.go`, `internal/geoflag/mesaj.go`, `sorgukaydi/sorgukaydi.go`, `redis/redisdepo.go`, `internal/arsiv/arsiv.go`, testler.

- [ ] `TestTembelCozumKisaDevredeUpstreamaGitmez` (sayaçlı sahte Next: `domain=baska.com VE cevap_ulke=GB` + `site.ornek` → çağrı 0).
- [ ] `TestMesajUlkeleriHTTPSIpucu`, `TestYonlendirmeHedefiKendiKuralinaTakilmaz`, `TestZoneluIPv6IstemciIP`, `TestYonlendirmedeUlkeOgrenilmez`, `TestKayittaKuralID`, `TestEngellemeYanitiTeldeDO`.
- [ ] Commit(ler): `kural: tembel cozum yaprak duzeyinde`, `geoflag: HTTPS/SVCB ipuclarindan ulke`, `kural: yonlendirme hedefi kendi kuralindan muaf`, `sorgukaydi: zone'lu IPv6, yonlendirmede ulke ogrenme yok, kural_id kaydi`

### Görev 4: Redis katalog ve öğrenilmiş ülke haritası

**Bulgular:** 2a-2 (tohumlama aracı INCR yapmıyor; spec §0.4), 2a-6 (200k katalog 100 ms'ye takılıp sessizce boş), Ö9 (`dns:alan_ulke` sınırsız büyüyor).

**Kararlar:**
- `redis/ornek-domainler` HDel/HSet ile aynı pipeline'da `INCR dns:katalog:surum` yapar.
- `TumKatalog` arka planda çalıştığı için kendi zaman aşımını kullanır (10 sn). Başarısızlık `Warning` ile loglanır.
- `dns:alan_ulke` için son görülme zamanı ayrı bir zset'te tutulur (`dns:alan_ulke:zaman`). Budama, ülke zset'leriyle aynı pencereyle eski alanları hem zset'ten hem hash'ten siler. Ek üst sınır: 100 000 alan; aşılırsa en eskiler silinir.

- [ ] `TestTohumlamaSurumuArtirir` (atılabilir Memurai ya da miniredis yerine mevcut test deseni), `TestTumKatalogUzunZamanAsimi`, `TestAlanUlkeBudanir`, `TestAlanUlkeUstSinir`.
- [ ] Commit: `redis: tohumlama surumu artirir, katalog zaman asimi, alan_ulke budamasi`

### Görev 5: GeoIP güncelleyici

**Bulgular:** 2c-3 (yazma/Chtimes hatasında aynı veritabanını tekrar tekrar indirme), 2c-9 (fsync yok), 2c-10 (`guncelle` alt sınırı yok), 2c-11 (ERROR yerine Warning), 2c-12 (çok blokta farklı `dosya`), `guncelle.go:58` yanlış mesaj.

**Kararlar:**
- Güncelleyici son başarılı **uzak** `Last-Modified` değerini bellekte tutar. HEAD karşılaştırması `max(dosya mtime, bellekteki)` ile yapılır. Bellekte güncellenip diske yazılamayan tur "kısmi başarı" sayılır: geri çekilme yok, normal aralık, tek bir `Warning`.
- `mmdbYaz`: geçici dosyada `Sync()` → `Close()` → `Rename`.
- `guncelle` < 1h → setup hatası (`0` = kapalı, kalır).
- mmdb yok + kimlik var → `Error`.
- İkinci `ulke` bloğu farklı `dosya` verirse setup hatası.

- [ ] `TestDiskeYazilamayincaTekrarIndirmez` (24 saatlik simülasyon: indirme sayısı ≤ 1), `TestMmdbYazSync` (kod yolu), `TestGuncelleAltSinir`, `TestFarkliDosyaliIkinciBlokReddedilir`.
- [ ] Commit: `ulke: diske yazilamayan surum yeniden indirilmez; fsync; aralik alt siniri`

### Görev 6: Arşiv ve env

**Bulgular:** 2b-4 (envdosya tırnak/`export`/harf, ps1 ile ayrışma), 2b-5 (openobserve argümanları doğrulanmıyor), 2b-8 (red nedeni loglanmıyor).

**Kararlar:**
- `envdosya.Oku`, ps1 ile birebir aynı kuralları uygular: eşleşen dış tırnak (`"…"` / `'…'`) soyulur, baştaki `export ` atılır, anahtar büyük harfe çevrilir.
- `openobserve` URL'si `http`/`https` şeması ve host taşımalı. Akım adı `^[A-Za-z0-9_]+$`. Aynı blokta ikinci `openobserve` satırı hata.
- Kısmi redde yanıttaki `error` metni (ilk 200 karakter) loglanır. Aynı neden art arda gelirse dakikada bir kez loglanır.

- [ ] `TestEnvdosyaPs1IleAyni` (tablo: tırnak, export, küçük harf anahtar), `TestOpenobserveArgumanDogrulama`, `TestKismiRedNedeniLoglanir`.
- [ ] Commit: `envdosya: ps1 ile ayni ayristirma; arsiv: arguman dogrulama ve red nedeni`

### Görev 7: Web panel sunucusu

**Bulgular:** Ö2 (GET hata ile "kayıt yok"u ayırt edemiyor), Ö7 (yaşam döngüsü kancası yok, reload kırık; bayat metrics yorumu), Ö8 (Redis adresi sabit), Ö10 (clickjacking), bilinen DNS rebinding (3c derece itirazı), 3a küçükler (400 yerine 503, iç hata sızıyor; metot kontrolü/`Allow`; POST /api/katalog; `/api/ulkeler` yol tutarsızlıkları; `/api/kurallar/`; ReadHeaderTimeout; paket yorumu), 3c (0.0.0.0 uyarısız), 3a test kalitesi.

**Kararlar:**
- **GET okuma hatası → 503** `{"hata":"redis okunamadi"}`. Spec §11 güncellenir. Kayıt yolundaki depo okuma ve yazma hataları da 503. İç hata metni yalnızca log'a gider. Doğrulama hataları 400 kalır.
- **Yaşam döngüsü:** dinleyici `c.OnStartup`'ta açılır, `c.OnShutdown`'da `http.Server.Shutdown` ile kapanır (metrics eklentisinin deseni). Port meşgulse `OnStartup` hata döner ve CoreDNS yine açılmaz. Bayat yorum düzeltilir.
- **`webpanel ADRES { redis HOST:PORT; host AD... }`** alt ayarları eklenir. `redis` verilmezse `kural` ile aynı varsayılan kullanılır.
- **Güvenlik başlıkları** (her yanıtta): `X-Frame-Options: DENY`, `Content-Security-Policy: frame-ancestors 'none'`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`.
- **Host denetimi (DNS rebinding):** `Host` başlığı bir IP literali, `localhost` ya da `host` alt ayarında listelenen bir ad değilse 421 dönülür. Böylece saldırganın alan adı 127.0.0.1'e çözülse bile istek reddedilir.
- **Metotlar:** salt-okunur uçlar yalnızca GET/HEAD kabul eder. 405 yanıtı `Allow` başlığı taşır. `POST /api/katalog` → 405; spec §0.4'teki POST ifadesi "yalnızca GET" olarak düzeltilir.
- **Yollar:** `/api/ulkeler/<KOD>`: yalnızca tam iki ASCII harf. Sondaki `/` ve kodlanmış `/` 404. `ToUpper` ASCII'ye sınırlanır, "ıt" kabul edilmez. `/api/kurallar/` → `/api/kurallar` ile aynı.
- `http.Server{ReadHeaderTimeout: 5s, ReadTimeout: 30s, WriteTimeout: 30s, IdleTimeout: 120s}`.
- Adres `0.0.0.0` ya da `::` ise `Warning`: "panel tum aglara acik; kimlik dogrulamasi yok".
- **Test kalitesi:** `sahteDepo.yazHatasi` kullanan test; setup testi canlı Redis yerine kullanılmayan bir porta işaret eder ve dinleyiciyi kapatır; `uclariBagla` üzerinden rota testi; `TestHandleGruplarGetBosDizi` → `TestHandleGruplarGetRedisHatasi503`.

- [ ] Her karar için test: `TestGetRedisHatasi503`, `TestKayitRedisYazmaHatasi503IcMetinSizmaz`, `TestGuvenlikBasliklari`, `TestYabanciHost421`, `TestSaltOkunurUcMetot405Allow`, `TestUlkeYoluKatı`, `TestSetupRedisAltAyari`, `TestYasamDongusuIkinciSetupPortCakismasiz` (OnShutdown sonrası aynı port yeniden açılır).
- [ ] Commit(ler): `webpanel: 503 ve ic hata gizleme`, `webpanel: yasam dongusu, redis/host alt ayarlari, zaman asimlari`, `webpanel: guvenlik basliklari ve Host denetimi`, `webpanel: metot ve yol katiligi`

### Görev 8: UI — DNS kuralları sekmesi

**Bulgular:** K1 (RQB her render'da yeni id, her tuşta odak kaybı), Ö5 (kategori kutusu ilk seçeneği gösteriyor ama değer boş), Ö6 (çift kaydet; arada yapılan düzenleme "kaydedildi" sayılıyor), 3b küçükler (istemci tarafı doğrulama yok, spec S12.1; `istemci_ip` için `!=` yok; "(kategorisiz)" değer olarak sunuluyor; boş koşul uyarısı yok), Ö10'un hafifletmesi (kural silmede onay yok).

**Kararlar:**
- **Kural id'leri state'te kalır:** sunucudan yüklenen her koşul ve `BOS_KOSUL` bir kez `prepareRuleGroup` ile id'lenir. Kayıtta `json_without_ids` kalır.
- **Kategori/Platform kutusu:** boş değerde `<option value="" disabled>seçin…</option>` gösterilir.
- **Kaydet:** istek sürerken devre dışı. Bir düzenleme sürümü tutulur; yanıt geldiğinde sürüm değişmişse durum "kaydedilmemiş değişiklik var" kalır.
- **İstemci tarafı doğrulama** (S12.1): boş değer, geçersiz CIDR/IP, boş alt grup, yönlendirme hedefsiz → Kaydet devre dışı + satır içi açıklama. Sunucu doğrulaması yine asıl kaynaktır.
- `istemci_ip` operatörlerine `!=` eklenir. "(kategorisiz)" kural değeri listesinden çıkarılır.
- Koşulsuz kural "hiçbir sorguyla eşleşmez" uyarısını gösterir. Kural silme `confirm()` ister.

- [ ] Playwright testleri (`pressSequentially`, gerçek tuş olayları): `odak tus tus korunur`, `acik liste yoklamada kapanmaz`, `kategori bos deger yer tutucu`, `kaydet suruyorken devre disi`, `arada duzenleme kaydedildi sayilmaz`, `gecersiz CIDR kaydeti kapatir`. Önce kırmızı (bugünkü build'e karşı).
- [ ] `npm run build`, `webpanel/web/` commit'i.
- [ ] Commit: `ui: RQB id'leri korunur, kaydet kilidi, istemci dogrulamasi, kategori yer tutucusu`

### Görev 9: UI — genel

**Bulgular:** Ö3 (silinen id yeniden kullanılıyor; dört yerde aynı desen: kural, grup, plan, yönlendirme), Ö4 (sekme değişince taslak kayboluyor), Ö2'nin UI yarısı ("Henüz kural yok" ekranından kayıt her şeyi siliyor), 3b küçükler (Gruplar'da yükleniyor durumu yok; plan silme onaysız; UlkeDagilimi yarışı ve klavye erişimi; yoklamada koruma yok; sekme ok tuşları, `aria-controls`, etiketsiz girdiler, diyaloğun `aria-labelledby` eksiği), Görev 3'ün "Kural" sütunu, günsüz plan uyarısı.

**Kararlar:**
- **Monoton id:** her liste için "bu oturumda görülen en büyük id" bir ref'te tutulur. Silme onu düşürmez; yeni id = ref + 1.
- **Sekmeler bağlı kalır:** sekmeler koşullu render yerine hep render edilir, etkin olmayanlar `hidden` olur. App.jsx'teki yorum buna göre güncellenir. Kaydedilmemiş değişiklik varken `beforeunload` uyarısı verilir.
- **GET hatası:** 503 gelirse sekme "Redis'e ulaşılamadı, veriler yüklenemedi" der, düzenleme ve Kaydet kapalı kalır, "Yeniden dene" düğmesi gösterilir. Boş liste yalnızca 200 + `[]` ile gösterilir.
- Gruplar ve Zaman planları sekmelerinde "yükleniyor…" durumu gösterilir. Plan silme onay ister.
- **UlkeDagilimi:** son isteğin kimliği tutulur, eski yanıt atılır. Satır `<button>` ile açılır.
- **Yoklama:** devam eden istek varken yenisi başlamaz. `AbortController` ile Temizle sonrası eski yanıt yazılmaz.
- **Erişilebilirlik:** sekmelerde ←/→/Home/End, `aria-controls` her zaman var olan panele işaret eder (bağlı kalma sayesinde), YonlendirmeSecici girdilerine `aria-label`, plan diyaloğuna `aria-labelledby`.
- Canlı akışa "Kural" sütunu eklenir. Günsüz plan "hiçbir zaman etkin değil" uyarısıyla gösterilir.

- [ ] Playwright: `silinen grup id'si yeniden kullanilmaz` (4 liste için), `sekme degisince taslak korunur`, `GET 503'te kaydet kapali`, `ulke dagilimi gec yanit eski satira yazilmaz`, `sekmeler ok tuslariyla gezilir`.
- [ ] `npm run build`, `webpanel/web/` commit'i.
- [ ] Commit(ler): `ui: monoton id, bagli sekmeler, 503 durumu`, `ui: yoklama korumasi, ulke dagilimi yarisi, erisilebilirlik`

### Görev 10: Betikler

**Bulgular:** Ö11 (sır dosyaları ve ikili tüm yerel kullanıcılara yazılabilir; `geoip.env` hiç sıkılaştırılmıyor; servis LocalSystem), 2b-13 (`docs/openobserve.md` atfı).

**Kararlar:**
- `Sikilastir-Izin` her çalıştırmada uygulanır (yalnızca dosya oluşturulduğunda değil). `geoip.env` için de uygulanır: devralma kapatılır; yalnızca SYSTEM, Administrators ve geçerli kullanıcı.
- `windows-servis-kur.ps1`: kurulumdan önce `coredns-lab.exe`, `Corefile` ve env dosyalarında `BUILTIN\Users` yazma izni varsa durur ve sıkılaştırmayı önerir (`-Sikilastir` anahtarıyla uygular).
- `openobserve-baslat.ps1:80`'deki atıf, var olan belgeye (`docs/superpowers/plans/2026-10-01-dilim3-openobserve.md`) çevrilir.

- [ ] Doğrulama: atılabilir bir geçici dizinde betik fonksiyonları çağrılır, `icacls` çıktısı kontrol edilir. Gerçek env dosyalarının içeriği okunmaz.
- [ ] Commit: `tools: izin sikilastirma her calistirmada, geoip.env dahil; servis kurulumu ACL denetimi`

### Görev 11: Belgeler

- [ ] Kural motoru spec'i: §0.4 (POST /api/katalog yok, tohumlama INCR), §7 (DO notu), §9.2 (politika tek `*Profil` işaretçisi), §11 (GET 503, günsüz plan), §12.2 (yeni doğrulama hataları).
- [ ] GeoIP spec'i: §2.2 (diske yazılamayan tur), alan_ulke budaması (satır ~219'daki gerekçe değişir), HTTPS ipuçları.
- [ ] Dilim 3 planı §8.2: "doğrulanmamış" notu kaldırılır, kısmi red sayımı eklenir, `ArsivYazici` → `Arsiv`.
- [ ] Commit: `docs: inceleme duzeltmeleriyle spec guncellemesi`

### Görev 12: Canlı doğrulama ve son inceleme

- [ ] `Corefile.test` ile CoreDNS (DNS 127.0.0.1:15353, panel 127.0.0.1:18080). Canlı Redis profili önce `HGET` ile yedeklenir.
- [ ] Tarayıcı: kural koşuluna tuş tuş değer yazma, sekme değiştirip dönme, grup sil+ekle, Kaydet çift tıklama.
- [ ] `tools/dnssonda`: engelleme, yönlendirme hedefinin kendi sorgusu, HTTPS sorgusunda ülke engeli.
- [ ] Panel: `curl -H "Host: kotu.ornek"` → 421; başlıklar; Memurai'yi durdurup GET → 503.
- [ ] Canlı profil birebir geri yüklenir, test anahtarları silinir.
- [ ] Son inceleme: review-package + en yetenekli modelle code-reviewer. Kritik/Önemli bulgular tek bir düzeltme geçişinde kapatılır.

---

## Kapsam dışı (bilerek)

- **CNAME cloaking:** spec'te ertelenmiş iş olarak duruyor.
- **Yalnızca CNAME dönen yönlendirme yanıtı:** stub çözümleyicilerin bunu izleyip izlemediği gerçek bir istemcide denenmeden karar verilemez. Görev 12'de Windows istemciyle denenir; çalışmıyorsa ayrı iş olarak açılır.
- **Doğrulanmamış şüpheler:** sorgu başına goroutine birikmesi; OpenObserve'ün gövdesi hatalı 200 yanıtı.
- **Ortama ait konular:** git geçmişindeki MaxMind hesap kimliği (geçmişi yeniden yazmak yıkıcı, kullanıcının kararı), güvenlik duvarındaki eski kurallar (sistem değişikliği, ayrıca sorulur), canlı Redis'teki eski profil (kullanıcı panelden bir kez Kaydet'e basar).

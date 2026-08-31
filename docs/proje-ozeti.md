# Proje Özeti — CoreDNS Ağ Kontrol Platformu

Bu belge projenin **tek bakışta** anlaşılmasını sağlamak için yazıldı: ne
yapıyor, nasıl kuruldu, neden bu kararlar verildi, bugün nerede duruyor ve
kılavuzdaki yol haritasına göre önümüzde ne var. Diğer `docs/` belgelerinin
ve `proje-kilavuzu.md`'nin (Masaüstü) yerini tutmuyor — onların özetidir;
bir konuda derine inmek gerekirse ilgili belgeye yönlendirme yapılmıştır.

---

## 1. Proje ne yapıyor

Kendi bilgisayarını ağın DNS sunucusuna dönüştürüyorsun. Ağdaki cihazlar
(telefon, tablet, diğer bilgisayarlar) isim çözümlemek için sana soruyor;
sen hem cevabı veriyorsun hem de **kim, ne zaman, hangi isme gitmek istedi,
hangi IP döndü, ne kadar sürdü** bilgisini kaydediyorsun. Control D / Pi-hole
benzeri ama kendi yazdığın ve ölçtüğün bir sistem.

### Ne yapamıyor — sınırlar baştan bilinmeli

- **DNS sorgusu ≠ ziyaret.** Bir ismin çözülmesi sayfanın açıldığını
  kanıtlamaz (önizleme, prefetch, arka plan yenilemesi de sorgu üretir).
- **İçeriği göremez.** Hangi ismin soruldğunu bilir, o siteden ne
  indirildiğini değil.
- **Şifreli DNS (DoH/DoT) baypas eder.** Cihaz bunu kullanırsa sorgu sana
  hiç gelmez. Sabit IP ile kendi DoH sunucusunu kuran kararlı bir kullanıcı
  atlatabilir.
- **IP yazan trafik DNS'e hiç uğramaz**, IP seviyesi engelleme güvenlik
  duvarının işi.
- **Telefonda port seviyesi zorlama yapılamaz** (trafik PC'den geçmiyor).
- **Cihaz kimliği IP'ye dayanır** — DHCP ile IP değişirse aynı cihaz farklı
  görünür.

Bunlar başarısızlık değil, DNS katmanının doğal sınırı.

---

## 2. Temel mimari kararlar

### CoreDNS'i kütüphane olarak gömme

Sıfırdan DNS sunucusu yazmak yerine CoreDNS'i **kütüphane olarak** kullanıyoruz
— `main.go` yalnızca kendi eklentimizi kayıt ettirip `coremain.Run()` çağırıyor.
DNS protokolünün karmaşıklığıyla (mesaj ayrıştırma, EDNS, üst sunucu yönetimi)
biz uğraşmıyoruz, CoreDNS'in eklenti mimarisi bunu zaten çözüyor.

**Eklenti zinciri:** Corefile'daki satır sırası zinciri belirlemez — gerçek
sıra CoreDNS'in içindeki sabit `dnsserver.Directives` listesinde. Kendi
eklentimiz (`querylog`) o listede olmadığı için `main.go`'daki bir `init()`
ile elle ekleniyor, `cache`'ten **önceye** yerleştiriliyor ki önbellekten
karşılanan sorgular da kayda geçsin.

### Recorder deseni

Bir eklentinin `ServeDNS`'i çağrıldığında elinde yalnızca **soru** vardır;
cevabı zincirin altındaki `forward` üretir ve doğrudan istemciye yazar.
Cevabı görmek için gerçek `ResponseWriter`'ı kendi sarmalayıcımıza
(`recorder`) sarıp zincire onu gönderiyoruz — `forward` cevabı yazmaya
çalıştığında önce bizim koda uğruyor, biz kopyasını alıp gerçek yazıcıya
devrediyoruz.

### DNS yolunda asla bloklama

**Altın kural: `ServeDNS` içinde asla `db.Exec` yok.** Kayıt tamponlu bir
kanala bırakılır (`Sink.Push`, `select`+`default` ile **asla bloklamaz**),
arka plandaki bir goroutine toplu halde yazar. Kuyruk dolarsa kayıt düşürülür
ve sayaç artar — birkaç kaydı kaybetmek DNS'i yavaşlatmaktan iyidir. Aynı
ilke panelin canlı akışı (`EventBus`) için de geçerli: donmuş bir tarayıcı
sekmesi DNS yolunu yavaşlatamaz.

Bu ilke performansın sonradan eklenen bir optimizasyon değil, **baştan
mimari** olmasının sebebi: yazma DNS yolunda olsaydı ölçtüğün `latency_ms`
kendi yazma süreninle kirlenirdi — ölçüm aracının kendisi ölçümü bozardı.

### Panel CoreDNS'in içinde gömülü

Panel ayrı bir `.exe` olarak değil, `controlpanel` eklentisi olarak aynı
süreçte çalışıyor. DNS zincirine katılmıyor, yalnızca `setup` aşamasında bir
HTTP sunucusu başlatıyor. Kurallar/veriler bellekte aynı nesnede olduğu için
panelden yapılan bir değişiklik senkronizasyon gerekmeden anında etkili olur.

---

## 3. Bugüne kadar tamamlananlar

`proje-kilavuzu.md`'deki faz sırasına göre:

| Faz | Durum | Özet |
|---|---|---|
| Faz 0 — Ortam hazırlığı | ✅ | Güvenlik duvarı, port 53 çakışması, uyku kapatma |
| M0 — İskelet | ✅ | CoreDNS gömülü, `forward` ile çalışan sunucu |
| M1 — querylog eklentisi | ✅ | Recorder deseni, her sorgu konsola |
| M2 — Depolama katmanı | ✅ | Bloklamayan kuyruk, toplu yazma, paylaşılan durum |
| M3 — Kontrol paneli | ✅ | Metrik kartları, zaman grafiği, canlı akış (SSE), filtreli kayıtlar |
| M3.5 — Kimlik doğrulama | ✅ | Argon2id, oturum, roller, CSRF, denetim kaydı |
| **OpenObserve göçü** | ✅ | Aşağıda ayrı bölüm — kılavuzda yoktu, sonradan eklendi |
| M4 — Kural motoru | ⬜ | Henüz başlanmadı |

53 commit, 194 test (tüm paketlerde yeşil).

### Önemli sapma: M4'e henüz girilmedi, bunun yerine OpenObserve göçü yapıldı

Kılavuz sırası M3.5'ten sonra M4 (engelleme) öngörüyordu. Bunun yerine
depolama katmanı SQLite'tan OpenObserve'e taşındı — kılavuzda **hiç yok**,
projeye kullanıcı kararıyla sonradan eklendi. Sebebi bölüm 4'te.

---

## 4. OpenObserve göçü — neden SQLite yetmedi

### Eski durum

M2'de sorgu kayıtları `querylog.db` adlı düz bir SQLite dosyasındaydı. Tek
süreç, tek dosya, dış bağımlılık yoktu — basit ve o aşamada doğru bir
karardı.

### Neden değişti

Saf SQLite yaklaşımının kısıtları büyüdükçe ortaya çıktı:

- **Zaman serisi sorguları pahalılaşıyor.** Saatlik/günlük histogram, en çok
  sorulan alan adları gibi sorgular veri büyüdükçe SQLite'ta yavaşlıyor —
  SQLite bir zaman serisi motoru değil, genel amaçlı bir ilişkisel veritabanı.
- **Saklama süresi yönetimi elle.** Eski kayıtları silmek, `VACUUM` çalıştırmak,
  dosya boyutunu kontrol altında tutmak hep elle yazılan bakım işiydi.
- **Tek dosya = tek hata noktası.** SQLite yazması başarısız olursa (disk
  dolu, kilit çakışması) kayıt **gerçekten kayboluyordu**, geri kazanma yolu
  yoktu.

### OpenObserve'in getirdiği

OpenObserve, log/zaman-serisi verisi için tasarlanmış açık kaynak bir depo:

- **SQL ile sorgulanabilir** (`_search` ucu) ama zaman serisi için optimize —
  histogram, saklama süresi yönetimi yerleşik.
- **Saklama süresi otomatik.** `sakla 168h` (7 gün) ayarıyla eski kayıtlar
  kendiliğinden temizleniyor (`data_by_time_range` silme ucu).
- **Kayıp yerine kuyruk.** OpenObserve ulaşılamazsa (kapalı, ağ sorunu)
  kayıtlar artık **diske kuyruklanıyor** (`storage/kuyruk.go`) ve servis
  dönünce arka planda gönderiliyor — eski tasarımdan **daha güvenli**: eskiden
  SQLite yazması başarısız olunca kayıt gerçekten kaybolurdu, şimdi kaybolmuyor.

### Ne SQLite'ta kaldı, ne taşındı

Ayrım "hangi tablo" değil, **"log mu, durum mu"**:

| Veri | Nitelik | Yer |
|---|---|---|
| DNS sorguları | Olay, değişmez, sürekli birikir | OpenObserve → `dns_queries` stream |
| Denetim kaydı | Olay, aynı nitelik | OpenObserve → `audit` stream (+ SQLite + yerel dosya, üç kopya) |
| Hesaplar, oturumlar | Durum, değişir, benzersizlik ister | SQLite (`auth.db`) |
| Cihaz adları, gizleme listesi | Durum, değişir | SQLite (`querylog.db`) |

Log depoları `UPDATE`, benzersizlik kısıtı ve transaction sunmaz — oturum
yönetimi bunlar olmadan çalışmaz, bu yüzden durum verisi SQLite'ta kaldı.

### Neden Docker gerekiyor

OpenObserve OSS'in **Windows için yayınlanmış bir binary'si yok** — bu proje
sırasında doğrulandı (12 sürümde 0 Windows varlığı, belgede yazan adresler
403 döndü). Bu yüzden OpenObserve bir **Docker kapsayıcısı** olarak çalışıyor;
sabitlenmiş sürüm (`openobserve/openobserve:v0.92.2`, `latest` değil, çünkü
kullanılan uçların davranışı sürüme bağlı).

`tools/openobserve-baslat.ps1` betiği Docker'ın çalıştığını kontrol eder,
kapsayıcıyı başlatır, rastgele bir kimlik dosyası (`openobserve.env`,
git'e girmiyor) üretir ve dosya izinlerini `icacls` ile sıkıştırır.

**Docker kapalıyken de DNS çalışır.** OpenObserve'e ulaşılamazsa kayıtlar
kuyruğa yazılır, DNS çözümlemesi hiç etkilenmez — bu, projenin "kayıt hatası
DNS'i düşürmez" ilkesinin OpenObserve'e taşındıktan sonraki hâli.

### "Tek süreç, dış bağımlılık yok" ilkesi ne oldu

Eskiden literal doğruydu (tek `.exe`, düz SQLite dosyası). Artık değil:

```
CoreDNS kayit tutabilsin diye -> OpenObserve kapsayicisi calismali
                               -> Docker Desktop calismali
                               -> WSL2 calismali
```

Ama ilkenin **amacı** korundu — "bir parça çökünce sistem veri kaybetmesin
ve DNS durmasın" hâlâ geçerli, yalnızca gerçekleştirme yolu değişti: eskiden
"dış bağımlılık yok" ile sağlanan dayanıklılık, şimdi "dış bağımlılık var
ama kapalıyken de sistem çalışıyor ve veri kaybetmiyor" ile sağlanıyor.

Ayrıntı: [openobserve.md](openobserve.md), [gizlilik-notu.md](gizlilik-notu.md),
[projeyi-anlamak.md](projeyi-anlamak.md) bölüm 1b.

---

## 5. Panel ve kimlik doğrulama (M3 / M3.5)

`http://127.0.0.1:8080` — yalnızca bu makineden erişilebilir (düz HTTP, ağa
açmadan önce TLS gerekir).

- **Panel sekmesi:** metrik kartları, zaman grafiği (5dk/15dk/1s/6s dilim),
  en çok sorulan alan adları, canlı akış (SSE), cihaz listesi
- **Kayıtlar sekmesi:** cihaz/alan adı/karar/tarih filtreleri, sayfalama
- **Kullanıcılar sekmesi** (yönetici): hesap yönetimi, denetim kaydı, gizli
  cihazları listeleme/geri gösterme

**Roller:** `yonetici` (her şey) ve `izleyici` (yalnızca görüntüleme).
Parolalar Argon2id ile saklanır. CSRF koruması (`X-Panel-Istek` başlığı),
oturum çerezi, kaba kuvvet kısıtı var.

**Cihaz gizleme (KVKK "beni sil" karşılığı):** OpenObserve'in silme ucu en
erken 1 saat sonra çalıştığı için, gizlenen bir cihaz **anında** panelden
kayboluyor (gerçek silme saklama süresi dolunca arka planda gerçekleşiyor).
Gizleme **geri alınabilir** — `DELETE /api/devices/{ip}/hidden` ile cihaz
yeniden görünür hale gelir, ama süresi dolup fiilen silinmiş kayıtlar
geri gelmez.

**Denetim kaydı üç yerde:** SQLite (`audit` tablosu), yerel yalnızca-ekleme
dosya (`auth.db.denetim.log`, kurcalanma kanıtı) ve OpenObserve (`audit`
stream). Panelin `/api/audit` ucu hâlâ SQLite'tan okuyor; OpenObserve kopyası
ek bir kanıt katmanı. Kanca `auth.Store.Denetle`'nin kendisine takılı olduğu
için giriş, çıkış, parola değişimi, kullanıcı yönetimi dahil **tüm** denetim
olayları üç yere de gidiyor.

---

## 6. Bugünkü doğrulanmış durum

- Tüm birim/entegrasyon testleri yeşil (194 test, 6 Go paketi), `-race`
  temiz, `go vet`/`gofmt` temiz.
- Gerçek OpenObserve kapsayıcısına (Docker) karşı uçtan uca sınandı: DNS
  çözümleme çalışıyor, OpenObserve kapalıyken/erişilemezken kayıtlar diske
  kuyruklanıp kaybolmuyor, panel taze kurulumda (henüz veri yokken) hata
  değil boş sonuç gösteriyor, denetim kaydı OpenObserve'e gerçekten ulaşıyor.
- Kuyruğun **geri döndüğü** (tahliye) gerçek koşulda doğrulama süreci bu
  belgeyi yazarken hâlâ sürüyordu — OpenObserve'ün stream silme işlemi
  saatler sürebiliyor (belgelenmemiş bir kısıt, bkz. bölüm 4'teki Docker
  notu) ve bu pencereyi kuyruğun asıl sınavı olarak kullanıyoruz.

---

## 7. Yol haritası — kılavuza göre sıradakiler

`proje-kilavuzu.md`'deki M4-M11, henüz uygulanmadı. Her biri için hazır olan
altyapı ve neden o sırayla gidildiği:

### M4 — Kural motoru (sıradaki)

`dnsfilter` adlı ikinci bir eklenti: alan adı engelleme. Zincirde
`querylog`'dan sonra, `forward`'dan önce duracak. Karar (`allow`/`block`),
`internal/decision` paketi üzerinden `context` ile `querylog`'a taşınacak
ki loglama tek yerde kalsın.

*Hazır altyapı:* OpenObserve'deki kayıt alanları (`decision`, `rule_id`)
zaten var ama şu an hep `allow`; `Stats()` engelleme sayımını zaten yapıyor,
panel renkli karar etiketlerini zaten çiziyor.

### M5 — Servis grupları ve cihaz profilleri

Tek tek alan adı yazmak yerine küratörlü gruplar (`config/services.json`:
"Instagram" → `instagram.com`, `cdninstagram.com`, `fbcdn.net`...) ve
cihaz → profil eşlemesi (`config/profiles.json`).

*Hazır altyapı:* `storage/enrich.go` için `publicsuffix` kütüphanesi
kılavuzda belirtilmiş; henüz eklenmedi.

### M6 — Zamanlama

Saat/gün bazlı kurallar ("ders saatinde TikTok kapalı"). Gece yarısını
geçen aralıklar ve yaz saati için dikkatli karşılaştırma gerekiyor.

### M7 — Bypass engelleme

DoH/DoT ile sunucuyu atlatma girişimlerini engelleme ve ölçme. Firefox'un
DoH kanarya alan adı (`use-application-dns.net`) zaten `Corefile`'da
NXDOMAIN döndürüyor — bu M7'nin bir parçası, kısmen tamamlanmış durumda.

*Hazır altyapı:* Ölçümde baypas yolları (`mask.icloud.com`,
`_dns.resolver.arpa`) tespit edildi, `docs/projeyi-anlamak.md` bölüm 7'de
belgelendi.

### M8 — SNI doğrulama

Pasif paket yakalama (`gopacket`) ile TLS `ClientHello`'daki SNI'ı okuyup
DNS kaydıyla karşılaştırma — "engelledim" yerine "engelledim ve doğruladım"
diyebilmek. Yalnızca kendi PC'de çalışır, telefon trafiği PC'den geçmiyor.

*Hazır altyapı:* `sni_events` tablosu şemada zaten var (M2'den beri), UTC
zaman ekseni SNI/DNS korelasyonu için hazır.

### M9 — Servis kurulumu ve veri saklama

Windows servisi olarak otomatik başlatma. **Veri saklama kısmı fiilen
tamamlandı** — OpenObserve göçüyle birlikte `sakla 168h` ayarı ve otomatik
temizlik zaten çalışıyor; kılavuzdaki SQLite `DELETE`/`VACUUM` yöntemi
OpenObserve'in kendi silme ucuyla değiştirildi. Kalan: Windows servisi kaydı.

### M10 — Tarayıcı karşılaştırma deneyi

Firefox/Chrome/Opera'nın DoH/prefetch/HTTPS-RR davranış farklarını
Playwright ile otomatikleştirilmiş turlarla ölçme. Raporun "Bulgular"
bölümünü besleyecek.

### M11 — SNI proxy yönlendirme (bonus)

Engellemek yerine kendi bilgilendirme sayfana yönlendirme — M8'in
`ParseSNI` fonksiyonu pasif bileşenden aktif bir TCP tüneline dönüşüyor.

---

## 8. Bilinen açık uçlar

- **`e2e-admin` hesabı `auth.db`'de duruyor.** Uçtan uca doğrulama sırasında
  oluşturuldu, temizlenmedi. Kullanıcı yönetimi sekmesinden silinebilir.
- **Reklam listesi entegrasyonu** (M5 Adım 5) henüz yok.
- **Windows servisi kaydı** (M9 Adım 1) henüz yapılmadı — sistem şu an elle
  başlatılıyor.

---

## 9. Hızlı başvuru

```powershell
# OpenObserve'i baslat (Docker Desktop calisiyor olmali)
.\tools\openobserve-baslat.ps1

# CoreDNS'i derle ve calistir
go build -o coredns.exe .
coredns.exe -conf Corefile

# Testler
go test ./...

# Veritabanini/OpenObserve'i komut satirindan kontrol et
go run ./tools/dbcheck
```

Panel: `http://127.0.0.1:8080` · Sorgu kayıtları: OpenObserve `dns_queries`
stream · Cihaz adları/gizleme: `querylog.db` · Hesaplar/oturumlar/denetim:
`auth.db`.

Daha fazla ayrıntı için: [projeyi-anlamak.md](projeyi-anlamak.md) (mimari
gerekçeler), [openobserve.md](openobserve.md) (kurulum, sorun giderme),
[gizlilik-notu.md](gizlilik-notu.md) (KVKK), [m2-m3.md](m2-m3.md) ve
[m3-m35.md](m3-m35.md) (panel ve kimlik doğrulama ayrıntıları).

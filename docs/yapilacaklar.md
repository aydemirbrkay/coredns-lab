# Yapılacaklar

Bu liste 27 Ağustos 2026 tasarım oturumundan çıktı. Sıra **bağımlılığa ve
riske** göre: Grup 0 bağımsız ve en yüksek getirili, sonrakiler ona dayanıyor.

Ölçüm gerektiren maddelerde sayılar bu makinede alınmış gerçek değerler.

---

## Grup 0 — Sessiz hatalar (kritik, bağımsız) ✅ TAMAMLANDI (30 Ağustos 2026)

Ortak sorun: kural hedefinin geçerli bir alan adı olduğu **hiç kontrol
edilmiyor**du. Bozuk kural kaydediliyor, panel "başarılı" diyor, hiçbir şey
engellenmiyordu. Hepsi `storage/politika.go` içindeki `hedefiNormallestir` ve
`kuraliDogrula` fonksiyonlarında, TDD ile düzeltildi.

| # | İş | Durum | Süre |
|---|---|---|---|
| 0.1 | Girdi temizleme: şema (`https://`), kullanıcı bilgisi (`user@`), yol/sorgu/parça, port, görünmez karakterler (U+200B, U+200C, U+200D, U+FEFF, U+00A0) | ✅ `hostCikar` (net/url) + `gorunmezKarakterler` | 1 sa |
| 0.2 | IDN → punycode (`golang.org/x/net/idna`, `idna.Lookup.ToASCII`) | ✅ | 1 sa |
| 0.3 | Alan adı geçerlilik doğrulaması: etiket 1-63 bayt (boş/aşırı uzun etiket dahil), saf IP yok — karakter/tire denetimi `idna.Lookup.ToASCII`'nin kendisinden geliyor, ayrı regex gerekmedi | ✅ `etiketleriGecerliMi` + `net.ParseIP` | 2 sa |
| **0.4** | **Public suffix koruması** — tek etiketli hedef ve public suffix'in tamamı reddedilir | ✅ `genelSonekMi` (`golang.org/x/net/publicsuffix`) | 3 sa |
| 0.5 | Konuşan hata mesajları | ✅ `kuraliDogrula`/`hedefiNormallestir` içinde `%w` ile açıklayıcı hatalar | 1 sa |

### Kanıt — bugün kabul edilen hedefler (düzeltmeden ÖNCE ölçüldü)

| Hedef | Eski sonuç | Yeni sonuç |
|---|---|---|
| `com` · `net` · `tr` | O uzantının **tamamı** kapanır (`windowsupdate.com` dahil) | **reddedilir** |
| `com.tr` · `co.uk` | Tüm uzantı kapanır | **reddedilir** |
| `twitch.qgl` (bilinmeyen ama çok etiketli) | kabul | **kabul edilir** (regresyon değil, kasıtlı) |
| `https://user:pass@www.instagram.com:443/giris?x=1#f` | Hiç eşleşmez, sessiz bozuk kural | `www.instagram.com`'a **normalleştirilir** |
| `instagram​.com` (görünmez karakter) | Hiç eşleşmez, sessiz bozuk kural | `instagram.com`'a **normalleştirilir** |
| `instagram .com` (iç boşluk) | Hiç eşleşmez, sessiz bozuk kural | **reddedilir** |
| `türkiye.com` | Sorgu `xn--trkiye-3ya.com` gelir → eşleşmez | `xn--trkiye-3ya.com`'a **çevrilir** |
| `1.1.1.1` | kabul, hiçbir sorguyla eşleşmez | **reddedilir** |
| `-instagram.com` · `instagram-.com` · `a..b.com` | kabul, hiçbir sorguyla eşleşmez | **reddedilir** |
| 64 baytlık tek etiket | kabul (yalnızca toplam 253 bayt kontrolü vardı) | **reddedilir** |

**Önemli tasarım ayrımı (yol boyunca ortaya çıktı):** public suffix koruması
yalnızca **politika kurallarında** (`KuralEkle`) uygulanıyor, **sınıflandırmada**
(`KategoriYaz`) değil. Sebep: `storage/kategoriler.json`'daki `edu_tr` servisi
`edu.tr`'yi (tüm bir üst düzey uzantı) bilinçli olarak "eğitim" kategorisine
toplu etiketliyor — bu meşru bir sınıflandırma, gerçek engelleme değil.
İlk denemede bu ayrım gözden kaçtı ve `TestKategorileriTohumlaIdempotent`
regresyonuyla yakalandı (190 → 189 girdi); `genelSonekMi` kontrolü
`hedefiNormallestir`'den çıkarılıp yalnızca `kuraliDogrula`'ya taşındı.

**Kabul kriteri:** ✅ Yukarıdaki tablonun her satırı için bir test
(`storage/politika_test.go`, 9 yeni test), artı ayrımı belgeleyen bir test
(`storage/kategori_test.go`,
`TestKategoriYazPublicSuffixDegeriKabulEderKuralEkleReddeder`). Tüm proje:
`go build` ✅ `go vet` ✅ `go test ./...` ✅ (regresyon yok).

---

## Grup 1 — Sınıflandırma verisi bozuk ✅ TAMAMLANDI (30 Ağustos 2026)

AdGuard katalog ayrıştırıcısı (`storage/katalog.go` → `kuralindanAlanAdi`)
alan adı olmayan girdileri sınıflandırmaya sokuyordu.

**Grup 0'ın uçtan uca boru hattı zaten kapattığı (uygulama başında ölçüldü,
bu grupta kod değişikliği gerekmedi — yalnızca test):**

| AdGuard kuralı | Bugün nerede yakalanıyor |
|---|---|
| `~ornek.com` | `hedefiNormallestir` → `idna` (`~` izinsiz karakter) |
| `\|\|ornek.com:8080^` | `hedefiNormallestir` → `hostCikar` (port `net/url` ile atılıyor) |
| `1.2.3.4` | `hedefiNormallestir` → `net.ParseIP` |
| `\|\|ornek..com^` | `hedefiNormallestir` → `etiketleriGecerliMi` (boş etiket) |
| `\|\|-ornek.com^` | `hedefiNormallestir` → `idna` (baştaki tire) |

**Bu grupta gerçekten düzeltilen (`kuralindanAlanAdi` seviyesinde, aksi
halde `hostCikar`'ın URL-hoşgörülü fragment/yol ayıklaması bu ikisini
sessizce "geçerli" bir alan adına indirgiyordu):**

| # | İş | Durum | Süre |
|---|---|---|---|
| 1.1 | `@@` (istisna) ve `#` içeren her şey (`##`, `#@#`, `#$#`, `#?#` kozmetik) **tamamen atla** | ✅ `kuralindanAlanAdi`'da iki yeni erken çıkış | 1 sa |
| 1.2 | `~` negasyonu ve `:port` eki | ✅ Grup 0'da zaten kapanmış, uçtan uca testle kanıtlandı | — |
| 1.3 | Ayrıştırıcı çıktısını Grup 0'daki doğrulamadan geçir | ✅ Grup 0'da zaten yapılmış (`KategoriYaz` → `hedefiNormallestir`) | — |
| **1.4** | **Mevcut veritabanındaki bozuk satırları temizleyen tek seferlik geçiş** | ✅ `KategoriGecersizleriTemizle` + açılışta otomatik çalışır | 2 sa |

**1.4'te ortaya çıkan ek tasarım inceliği:** basit "`hedefiNormallestir` hata
veriyor mu" kontrolü yetmiyordu — `ornek.com##.reklam` gibi kozmetik kural
artıkları `hostCikar`'ın URL-hoşgörülü fragment ayıklaması yüzünden hata
**vermeden** `ornek.com`'a sessizce indirgeniyordu. Çözüm: yeni
`depoAlanAdiGecersizMi` yalnızca hata kontrolü yapmıyor, `hostCikar`'ın
saklanan değeri **değiştirip değiştirmediğini** de kontrol ediyor —
değiştiriyorsa (şema/kullanıcı bilgisi/port/yol/fragment atılmışsa) o
satır zaten geçerli bir alan adı olarak yazılmamış demektir. Eski
IDN kayıtları (`türkiye.com`) ve meşru toplu sınıflandırmalar (`edu.tr`)
bu kontrolden yanlışlıkla etkilenmiyor — ayrıca doğrulandı.

**Kabul kriteri:** ✅ `storage/katalog_test.go`'da 3 yeni test (birim +
uçtan uca, biri kirli/gerçek alan adı çakışmasını önlemek için özel
kurgulandı), `storage/kategori_test.go`'da 2 yeni test (temizlik +
idempotentlik). Tüm proje: `go build` ✅ `go vet` ✅ `go test ./...` ✅.

---

## Grup 2 — Panel düzeltmeleri ✅ TAMAMLANDI (30 Ağustos 2026)

| # | İş | Durum | Nerede |
|---|---|---|---|
| 2.1 | **Canlı öneri:** kural yazarken zaten kural olan hedefler altta listelenir (native `<datalist>`, `#cihaz-listesi` ile aynı desen) | ✅ | `index.html`, `app.js` (`yukleKurallar`) |
| 2.2 | **Yeni kategori kutusunda kategori alanı sabit** — satırdaki "New"den açılınca alan önceden dolu ve `readOnly`; başlıktaki genel "New"de boş ve düzenlenebilir kalır | ✅ | `app.js` (`kategoriYeniAc`), `style.css` (`input:read-only`) |
| 2.3 | **Platform alanı tamamen kaldırıldı** — diyalog artık yalnızca Kategori + Alan adı. `servis_id` alan adından otomatik türetilir (TLD'nin solundaki etiket) | ✅ | `index.html`, `app.js` (`alanAdindanPlatformTuret`) |
| 2.4 | **Kaydırma sızması** — `dialog#kategori-goruntule-kutu .tablewrap`'e `overscroll-behavior: contain` | ✅ | `style.css` |

**Doğrulama:** Playwright + Chromium ile gerçek tarayıcıda uçtan uca test
edildi (ilk yönetici kaydı → giriş → kural ekleme → kategori diyalogları →
ekran görüntüleri). Dört madde de otomatik kontrolden ve gözle
incelemeden geçti:
- 2.1: `facebook.com` kuralı eklendikten sonra datalist'te göründü
- 2.2: satırdan açılan diyalogda alan gri/pasif ve `readOnly=true`,
  değeri kategoriyle birebir aynı; genel "New"de `readOnly=false` ve boş
- 2.3: `ornekmarket.com` yazılıp kaydedilince platform sütununda hiç
  sorulmadan `ornekmarket` göründü
- 2.4: `getComputedStyle(...).overscrollBehaviorY === 'contain'`

`go build` ✅ `go vet` ✅ (saf HTML/JS/CSS değişikliği, Go tarafında
regresyon riski yok).

---

## Grup 3 — Eşleşme motoru ✅ TAMAMLANDI (30 Ağustos 2026)

| # | İş | Dosya | Durum | Süre |
|---|---|---|---|---|
| **3.1** | **PSL'yi kendi ağacına yükle + kimlik etiketi çıkarma, sıfır bellek ayırma** | ✅ `domainmatch/psl.go` + gömülü `public_suffix_list.dat` | tamamlandı | 4 sa |
| **3.2** | **`esleme` üç mod: `tam` / `alt_alan_adlari` / `benzeri`** — CHECK kısıtı genişletme geçişi dahil | ✅ `storage/politika.go`, `storage/store.go` | tamamlandı | 3 sa |
| **3.3** | **Girdi yönlendirme: `benzeri` modunda hedef bir marka kelimesi, alan adı değil** | ✅ `storage/politika.go` (`markaTokenNormallestir`) | tamamlandı | 2 sa |
| **3.4** | **Aho-Corasick otomatı** — harf ağacı + başarısızlık bağları, atomik takas | ✅ `domainmatch/otomat.go` (generic `Otomat[T]`) | tamamlandı | 1 gün |
| **3.5** | **Servis genişletmesi** — bilinen marka, servisin kendi alan adlarını (`instagr.am`, `ttvnw.net`) trie'ye ekler | ✅ `dnsfilter/setup.go` (`servisAlanAdlari`) | tamamlandı | 4 sa |
| **3.6** | **Bilinen marka kısayolu** — token servisse alt dize aramasına HİÇ girmiyor | ✅ `dnsfilter/setup.go` (aynı geçişte 3.5 ile) | tamamlandı | 2 sa |
| **3.7** | **Karar sırasına otomat katmanı: trie → benzeri-otomat → servis → kategori** | ✅ `dnsfilter/filter.go` (`cozumleKapsamda`, PSL kimlik etiketiyle daraltılmış) | tamamlandı | 3 sa |
| **3.8** | **DNS ekranı yalnızca üç seçenek**; kategori/servis engelleme ayrı ekrana taşındı | ✅ `index.html`, `app.js` (yeni "Kategori ve servisler" sekmesi) | tamamlandı | 4 sa |
| **3.9** | **"Bu kural neleri kapatacak" önizlemesi** — geçmiş 7 günün kayıtlarından patlama yarıçapı | ✅ `storage/onizleme.go`, `controlpanel/kural.go` (`GET /api/kurallar/onizleme`), panel (canlı, 300ms gecikmeli) | tamamlandı | 1 gün |

### 3.8/3.9 detayı

**Panel yeniden yapılandırması:** "DNS sorgu kuralları" sekmesi artık
yalnızca kural formu + kural listesi. "Kategori dağılımı", "Platformlar",
"Özelleştirilmiş kategori filtreleri", "Sınıflandırma" bölümleri yeni
**"Kategori ve servisler"** sekmesine taşındı (yönetici-only, diğer
yönetici sekmeleriyle aynı görünürlük kuralı). `k-esleme` seçeneği artık
üç değer taşıyor: `eşittir` / `tüm benzerleri` / `benzeri — marka kelimesi,
uzantısız`. `benzeri` seçilince `#k-hedef`'in placeholder'ı da değişiyor
("örn. instagram (uzantısız)") — kullanıcı hiçbir zaman uzantı yazmaz.

**Patlama yarıçapı önizlemesi**, GERÇEK DNS karar mantığıyla (PSL kimlik
etiketi daraltması + bilinen marka kısayolu) **birebir aynı** eşleştirme
kuralını kullanıyor — aksi halde önizleme "bunu kapatacak" derken gerçek
kural farklı bir şeyi kapatabilirdi. Aday havuzu OpenObserve'den kaba bir
`LIKE` filtresiyle çekiliyor (azami 500), kesin daraltma Go tarafında
yapılıyor; sonuç en çok sorulandan aza sıralanıp ilk 20 gösteriliyor, aday
havuzu taştıysa panel "en az" ibaresiyle uyarıyor. Panelde yazarken 300ms
gecikmeli (debounce) tetikleniyor, yarış durumuna karşı istek sıra
numarasıyla korunuyor.

**Doğrulama:** `storage/onizleme_test.go` (6 test: tam/tümü/benzeri modları,
PSL daraltması, bilinen servis kısayolu, boş girdi, bağlantı hatası),
`controlpanel/onizleme_test.go` (3 test: uçtan uca eşleşme, salt-okunurluk
kanıtı, normalleştirme). Panel Playwright + Chromium ile gerçek tarayıcıda
test edildi: yeni sekme, DNS sekmesinin sadeleşmesi, üç eşleme seçeneği,
placeholder değişimi, önizleme isteğinin atılması ve (mock backend ile)
render çıktısının doğruluğu — ekran görüntüsüyle gözle de doğrulandı.

`go build` ✅ `go vet` ✅ `go test ./...` ✅ (tüm paketler, tam — önbelleksiz
— çalıştırıldı).

### Doğrulanmış davranış

Tasarım daha önce simüle edilmişti (31/31 sorgu); şimdi **gerçek kod**
üzerinden aynı senaryo hem `domainmatch` paketinde (`TestOtomatKanitlanmisSenaryo`)
hem tam DNS karar zincirinde (`dnsfilter/benzeri_test.go`) test edildi:

| Kullanıcı yazar | Mekanizma | Kapanan |
|---|---|---|
| `instagram` *(servis kataloğunda VAR)* | 3.6: servis genişletmesi (trie) | `instagram.com`, `cdninstagram.com` ve alt alan adları — alt dize araması **hiç çalışmıyor** |
| `donanimarsivi` *(katalogda YOK)* | 3.4/3.5: Aho-Corasick | `.com`, `www.`, `forum.`, `cdn.`, `.com.tr`, `.net` |
| `mail` *(kısa/riskli token)* | PSL kimlik etiketi daraltması | `mail.com` ✅ engellenir, `mail.google.com` ❌ **engellenmez** (kimlik etiketi "google") |

Yanlış engelleme kontrolü temiz: `google.com`, `mail.google.com`,
`bankaniz.com.tr`, `windowsupdate.com`, `ogrenci.edu.tr`, `x.googleapis.com`,
`notinstagram.com` *(instagram bilinen marka olduğu için)* hiçbiri etkilenmedi.

**Öncelik sırası da test edildi:** tekil alan adı (trie) kuralı, aynı sorguda
eşleşen bir `benzeri` kuralını ezer; cihaza özel `benzeri` kuralı global
`benzeri` kuralını ezer — kapsam hiyerarşisi diğer kural tipleriyle birebir
aynı.

**Ölçülmüş maliyet (gerçek implementasyon, bu makinede):** trie 104 ns +
Aho-Corasick 178-204 ns (100 ilâ 1.000.000 token arasında hemen hemen sabit)
+ PSL kimlik etiketi çıkarma (sıfır ayırma) ≈ **~400 ns toplam**, sorgu
başına **0 bayt** ayırma. Aho-Corasick belleği trie'den pahalı (1M token
~828 MB'a karşı trie'de ~65 MB) — bu yüzden yalnızca kullanıcının elle
yazdığı marka kelimeleri için kullanılıyor, USOM gibi milyonlarca kaydı
taşıyan listeler Grup 5'te trie'ye gidiyor.

**Kabul kriteri:** ✅ `domainmatch/otomat_test.go` (9 test, "iç içe geçen
token" fail-zinciri kenar durumu dahil), `dnsfilter/benzeri_test.go` (6
uçtan uca test: bilinmeyen marka, bilinen marka, PSL yanlış-eşleşme
önleme, trie önceliği, kapsam sırası, regresyon yok). Tüm proje:
`go build` ✅ `go vet` ✅ `go test ./...` ✅.

---

## Grup 4 — Doğruluk ✅ TAMAMLANDI (30 Ağustos 2026)

| # | İş | Durum | Süre |
|---|---|---|---|
| 4.1 | **CNAME zinciri** — `dnsfilter` bugün yalnızca soruya bakıyor, cevaba değil. Recorder sarmalayıcı ekle, cevaptaki CNAME zincirini de ağaçta ara | ✅ `dnsfilter/cname.go` (`cnameYakalayici`, `cevabiZincirIleGonder`, `cnameZinciriniCozumle`) | 1 gün |

İzleme şirketlerinin engelleyici atlatma yöntemi tam olarak bu: engellenen
alan adı doğrudan sorulmaz, önce izin verilen bir isim (bir CDN gibi)
sorulur, o isim CNAME ile engellenen alana yönlendirir.

**Nasıl çalışıyor:** `ServeDNS`, sorunun kendisi için kesin bir karar
(block/deny) yoksa artık `Next`'i (cache/forward) doğrudan gerçek
`ResponseWriter`'a değil kendi yakalayıcısına yazdırıyor; dönen cevaptaki
her `CNAME` kaydının **hedefini** — sorunun kendisi değil — aynı
kapsam/özgüllük sırasıyla (`d.cozumle`) tekrar kontrol ediyor. Eşleşen bir
`block`/`deny` bulunursa gerçek cevap hiç istemciye gitmiyor; `watch`
bulunursa cevap geçiyor ama karar etiketleniyor; eşleşme yoksa cevap
olduğu gibi iletiliyor. Sınıflandırma da CNAME **hedefinin** kendi
kategorisinden okunuyor (sorunun değil) — `cdninstagram.com`'a CNAME yapan
bir alan, `cdninstagram.com`'un kategori/servisiyle değerlendiriliyor.

**Kabul kriteri:** ✅ `dnsfilter/cname_test.go` (8 test): engellenen hedefe
CNAME → NXDOMAIN, kural yoksa cevap değişmeden geçer, deny → uyarı adresi,
zincirde birden fazla CNAME'in hepsi denenir, watch zinciri kesmez ama
etiketler, CNAME hedefinin kendi sınıflandırması da devreye girer, `Next`
hiçbir şey yazmazsa çökmez, doğrudan soru üzerinde kesin karar varsa
`Next` hiç çağrılmaz (gereksiz cevap sorgusu yok). Tüm proje: `go build`
✅ `go vet` ✅ `go test ./...` ✅ (regresyon yok, mevcut 437 satırlık
`filter_test.go` dahil tüm dnsfilter testleri değişmeden geçti).

---

## Grup 5 — Tehdit listesi 🔶 GERİ ALINDI (30 Ağustos 2026) — kullanıcı kendi ekleyecek

Bu grup TAM olarak uygulanmış, testleri geçmiş ve doğrulanmıştı (5.1 +
5.2, aşağıdaki tasarım aynen çalışıyordu) — ama kullanıcı, USOM
entegrasyonunu **kendisi, öğrenerek** eklemeye karar verdiği için tüm
kod bilinçli olarak kaldırıldı (`storage/tehdit.go`,
`dnsfilter/tehdit_zamanlama.go`, ilgili testler, `tehdit_listesi`/
`tehdit_surum` tabloları). `dns-kontrol` projesindeki "öğrenme kipi"
ilkesiyle aynı: hazır kod yerine ipucu.

**Kanıtlanmış tasarım (kod silindi ama karar kalıcı — yeniden
uygulanırken bu spesifikasyonu takip edin):**

- **Ayrı tablo + ayrı sürüm sayacı** — `politika_kurallari`'ndan bağımsız.
  Ölçüldü: 1M satırlık bir trie'yi yeniden kurmak ~585ms tutuyor; tek
  yapıda olsaydı panelde HER kural eklemek bu maliyeti tetiklerdi.
  `dnsfilter/setup.go:kurallariYukle` kendi ağacını yalnızca sürüm
  DEĞİŞTİYSE yeniden kurmalı, aksi halde ÖNCEKİ anlık görüntüdeki
  işaretçiyi (aynı `*domainmatch.Trie`) devralmalı.
- **Öncelik sırası: en düşük.** `d.cozumle`'de cihaz→grup→global kapsam
  sırasının TAMAMI tükendiğinde SON ÇARE olarak devreye girmeli —
  kullanıcının yazdığı HERHANGİ bir kural (bir `allow` istisnası dahil)
  onu ezebilsin, böylece bir USOM yanlış pozitifi panelden tek satırla
  kurtarılabilsin.
- **CNAME zinciriyle (Grup 4) otomatik etkileşim** — eğer aynı
  `d.cozumle` motoru CNAME hedefleri için de çağrılırsa (zaten öyle),
  tehdit trie kontrolü ayrıca kod yazmadan CNAME hedeflerine de uygulanır.
- **Tam değiştirme, ekleme değil** — USOM her gün YENİ bir TAM liste
  yayınlıyor; artık listede olmayan bir alan adı sonsuza dek engelli
  kalmamalı. Yazma tek transaction içinde: önce sil, sonra yeni kümeyi
  yaz.
- **Boş/hatalı indirme mevcut listeyi bozmamalı** — ağ hatası ya da boş
  gövdede reddet, eski liste dokunulmadan kalsın.
- Satır başına tam URL geliyor, alan adı gerekiyor — Grup 0'ın
  `hedefiNormallestir` doğrulamasını (host ayıklama dahil) yeniden
  kullanmak IP/bozuk satırları otomatik eler.

---

## Grup 6 — Engelleme sunumu ✅ TAMAMLANDI (30 Ağustos 2026, 6.1 kısmi)

| # | İş | Durum | Süre |
|---|---|---|---|
| 6.1 | Uyarı sunucusu **adanmış IP**'ye; `uyari_ip` Corefile'da boş bırakılır | ⚠️ KISMİ — bkz. not | 3 sa |
| 6.2 | **`uyari_port` direktifini kaldır** — 80 dışında bir değer sayfayı görünmez kılıyor, yalnızca yanlış kullanıma açık. Test parametresi kodda kalır | ✅ `dnsfilter/setup.go` (`parse`'tan `uyari_port` case'i tamamen çıkarıldı) | 1 sa |
| 6.3 | Açılışta doğrulama: `uyari_ip` bu makineye ait değilse gürültülü uyarı | ✅ `dnsfilter/uyari.go` (`uyariIPMakineyeAitMi`, `net.InterfaceAddrs` ile) + `setup.go` (`c.OnStartup` içinde bind'dan ÖNCE çağrılıyor) | 2 sa |

**6.1 neden kısmi:** kod tarafı (adanmış bir IP'ye yönlendirmeyi
DESTEKLEMEK) zaten tamdı — `uyariSunucusuBaslat` hangi IP verilirse ona
bağlanıyor, `deny` `UyariIP == nil` ise zaten NXDOMAIN'e (block gibi)
düşüyor. Eksik olan, kullanıcının **canlı** `Corefile`'ındaki
`uyari_ip`'yi gerçekten ayrı/adanmış bir ikincil IP'ye taşımak —
bu, işletim sistemi seviyesinde yeni bir IP ataması (`New-NetIPAddress`)
gerektiriyor ve kullanıcının hangi adresi/aralığı kullanmak istediğine
bağlı; kodun tek taraflı olarak canlı ağ yapılandırmasını değiştirmesi
riskli olurdu. `Corefile`'daki yorum satırları bu adımı ve komutu
belgeliyor; `uyari_ip` şimdilik mevcut (çalışan) LAN adresinde bırakıldı.

**Kabul kriteri:** ✅ `dnsfilter/setup_test.go`
(`TestParseUyariPortArtikBilinmeyenAyar`: `uyari_port` artık reddediliyor),
`dnsfilter/uyari_test.go` (3 yeni test: loopback her zaman "ait",
RFC 5737 TEST-NET-3 adresi "ait değil", nil güvenli). Tüm proje:
`go build` ✅ `go vet` ✅ `go test ./... -count=1` ✅.

---

## Grup 7 — Ölçek sertleştirmesi ✅ TAMAMLANDI (30 Ağustos 2026)

100.000+ sorgu/sn hedefi düşünüldüğünde sıcak yolun bugünkü hâli yetmiyor:
sorgu başına birkaç bellek ayırması var, tek yazıcı goroutine'i darboğaz
olur, GeoIP her sorguda mmap araması yapıyor, önbellek kapasitesi küçük.

| # | İş | Durum | Nerede | Süre |
|---|---|---|---|---|
| 7.1 | Sorgu başına bellek ayırmayı azalt: `recorder` için `sync.Pool`, `Karar` ayırmasını ortadan kaldır, `answers` için `netip.Addr` | ⚠️ KISMİ — bkz. not | `querylog/querylog.go`, `internal/karar/karar.go`, `dnsfilter/filter.go` | 1 gün |
| 7.2 | Sink parçalama: istemci IP hash'ine göre 8 shard (kilitlenme yok, paralel yazma); `buffer`/`batch`/`flush` büyütme | ✅ `querylog/sink.go` | 1 gün |
| 7.3 | GeoIP'i sıcak yoldan çıkar — DNS yolunda mmap araması yapma, sink goroutine'ine taşı + IP→ülke LRU önbelleği | ✅ `querylog/ulkeonbellek.go`, `sink.go` | 4 sa |
| 7.4 | Önbellek kapasitesi büyütme + `console on` için üretimde gürültülü uyarı/hız sınırı | ✅ Corefile, `querylog/konsolsinir.go`, `setup.go` | 2 sa |
| 7.5 | `prometheus` eklentisiyle ölçüm + yük testi: kabul kriteri düşen kayıt = 0, p99 gecikme, GC duraklaması | ✅ Corefile, yeni `tools/yukteknik/` | 1 gün |

**7.1 neden kısmi — TDD tam da bunun için var:** plan `context.WithValue`'yu
tamamen kaldırıp dnsfilter'ın kendisine geçirilen `w`'yi bir arayüze tür
doğrulamasıyla sınamasını öneriyordu. Bunu tam olarak uyguladım (yeni bir
`karar.Tasiyici` arayüzü + `karar.Yaz`), testler GEÇMEDİ: coredns'in kendi
`plugin.NextOrFailure`'ı `w`'yi HER hopta kendi `pluginWriter`'ıyla
sarmalıyor (`plugin/plugin.go`), ve `pluginWriter` gömülü bir **arayüz**
alanı taşıdığı için (`dns.ResponseWriter`), Go'nun metot yükseltmesi
yalnızca o arayüzün metotlarını taşıyor — iki katman aşağıdaki gerçek
`recorder`'ın `KararTasi()` metodu `pluginWriter` üzerinden hiçbir zaman
görünmüyor. Yani dnsfilter'a ulaşan `w` her zaman bir `*pluginWriter`,
tür doğrulaması HER SEFERİNDE sessizce başarısız oluyordu — kayıtlar
"allow"da sabit kalıyordu. Bu coredns'in kendi mimarisinin bir kısıtı,
değiştirilemez.

**Uygulanan orta yol:** `context.WithValue` KALDI (katman sayısından
bağımsız çalışan tek mekanizma bu), ama **ayrı bir `*Karar` ayırması
ortadan kalktı** — `karar.Ekle` artık kendisi `&Karar{}` ayırmıyor,
çağırandan (querylog'un zaten `sync.Pool`'dan geri kazandığı `recorder`'ın
kendi `Karar` alanının adresi) alıyor. `sync.Pool` (recorder ayırmasını
ortadan kaldırıyor) ve `netip.Addr` (adres başına `.String()` ayırmasını
ortadan kaldırıyor) plandaki gibi TAM uygulandı. Gerçek ölçüm
(`BenchmarkServeDNS`, `querylog/querylog_bench_test.go`): sink'siz 425
ns/op, **5 ayırma/op**; sink'li (üretim yapılandırmasına en yakın) 773
ns/op, **12 ayırma/op**. "Sıfır" değil ama önemli bir bölümü (recorder +
ekstra Karar ayırması, coredns'in kendi `pluginWriter` sarmalaması hariç)
ortadan kalktı.

**7.2/7.4 sayı seçimleri de ÖLÇÜLEREK küçültüldü:** yapılacaklar.md'nin
kendi ham rakamları (`buffer` 1M, `success` 2.000.000) "100.000+ sorgu/sn"
senaryosu içindi. Ölçtüm: `sizeof(storage.Event)` = 256 bayt; `1.000.000 ×
8 shard × 256 bayt ≈ 1,95 GB` — bu makine (ev ağı, tek Windows kutusu)
için ölçüsüz, CoreDNS açılışında hemen ayrılacak boş bellek demek. Bunun
yerine `buffer` 8192→**32768** (shard başına, sharding'in kendisi zaten
toplam kapasiteyi 8 katına çıkarıyor → toplam ~262K kayıt, ~64 MB boş
yapı), `batch` 256→**2048**, `success` 100.000, `denial` 20.000 (birkaç
on MB) seçildi — güvenli, gerekçeli bir büyüme, rastgele büyük bir sayı
değil. `flush` (500ms→250ms) tek başına belleğe mal olmadığı için
plandaki gibi bırakıldı.

**7.3 (GeoIP taşıma):** `ulkeKoduEkle` artık ServeDNS'te DEĞİL, sink'in
arka plan goroutine'inde çağrılıyor (`sink.go:dongu`); `ulkeOnbellegi`
(gerçek bir `container/list` tabanlı LRU, tüm shard'lar arasında
PAYLAŞILAN) aynı IP'nin tekrar tekrar mmdb'de aranmasını önlüyor.
`QueryLog.Geo` alanı kaldırıldı — `NewSink`'e doğrudan geçiriliyor.

**7.4 (console hız sınırı):** `konsolSinirlayici`, saniyede en fazla 200
satıra izin veren, kilitlenmesiz (tek atomik CAS) bir sınırlayıcı;
`console on` açıkken açılışta GÜRÜLTÜLÜ bir uyarı da basılıyor.

**7.5 (prometheus + yük testi):** `prometheus` CoreDNS'in yerleşik
eklentisi (`core/plugin` zaten gömüyor), Corefile'a `prometheus
127.0.0.1:9153` satırı eklendi. `tools/yukteknik/` yeni bir yük testi
aracı: DNS sorgu üretimi + gecikme p50/p95/p99 (`tools/dnsprobe` ile aynı
yüzdelik yöntemi) + `-metrics` verilirse `/metrics`'ten GC duraklaması
farkı + `-health`/`-cookie` verilirse panelin `/api/health`'inden düşen
kayıt farkı, PASS/FAIL özetiyle.

**DÜRÜST NOT — canlı yük testi ÇALIŞTIRILMADI:** bu, kullanıcının gerçek
ağına bağlı, gerçek bir Windows makinesinde çalışan sistem. Aracı
gerçekten çalıştırmak CoreDNS'i başlatıp port 53'ü dinlemeyi ve ağ
trafiği üretmeyi gerektirirdi — kullanıcının açıkça istemediği bir canlı
sistem eylemi. Araç derlendi, kendi saf mantığı (yüzdelik hesaplama,
metrik ayrıştırma) testlerle kanıtlandı; gerçek "düşen kayıt = 0" kabul
kriteri kullanıcı isterse `go run ./tools/yukteknik ...` ile
doğrulanabilir.

**Kabul kriteri:** ✅ `internal/karar/karar_test.go` (5 test, yeniden
yazıldı), `querylog/*_test.go` (sink sharding, LRU önbellek, console
sınırlayıcı, GeoIP taşıma, recorder havuzu sızıntı testi dahil ~25 yeni
test), `tools/yukteknik/istatistik_test.go` (7 test). Tüm proje: `go
build` ✅ `go vet` ✅ `go test ./... -count=1` ✅ (11 paket) `go test
-race ./querylog/... ./dnsfilter/... ./internal/karar/...` ✅ (yarış
tespit edilmedi). Tam `dns.exe` ikili dosyası derlendi ve bağlandı ✅.
Corefile'ın değişen `querylog`/`dnsfilter` bloklarının sözdizimi gerçek
metinleriyle ayrıca doğrulandı (geçici testlerle, silindi).

---

## Karara bağlandı — yapılmayacak

### Saklama süresi ile DNS TTL'i farklı şeyler

*"DNS sorgularında zaten TTL cache mevcut, neden 7 günlük sınır var, erken
biten TTL süreleri için ne olacak?"*

İkisi farklı katman, çelişmiyorlar:

| | DNS TTL | Saklama süresi (168h) |
|---|---|---|
| Neyin ömrü | **Cevabın** — `instagram.com`'un IP'si ne kadar geçerli | **Kaydın** — "telefon 14:03'te bu ismi sordu" bilgisi |
| Ölçek | 30 sn – 24 sa | 7 gün |
| Kim kullanır | Çözümleyici ve istemci önbelleği | Panel, raporlama |
| Amaç | Doğru cevap vermek | Geçmişi gösterebilmek |

TTL dolduğunda **cevap** eskir; kayıt eskimez. "Saat 14:03'te sordu" bilgisi
14:08'de de doğrudur, ertesi gün de. Kayıt bir olayın tutanağı, bir önbellek
girdisi değil.

Saklama süresini TTL'e bağlamak sistemi bozardı: tipik TTL'ler dakikalar
mertebesinde, kayıtlar dakikalar içinde silinirdi ve "geçen hafta ne yaptı"
raporu diye bir şey kalmazdı.

**Tasarım hatası değil.** Tek saklama süresi (168h) tüm kayıtlar için geçerli
kalıyor.

---

## Ertelenmiş — listede dursun

- Log küçültme: sayısal kayıt şeması (225 B → ~9 B), sütunlu tampon,
  Parquet + zstd
- Yerel kök sertifika otoritesi — `deny`'in HTTPS'te gerçekten sayfa göstermesi
- SNI dinleme (`gopacket`) — DoH kullanan cihazın gittiği domaini görmek
- `answers` alanı kalsın mı kararı
- ICS (`SharedAccess`) servisinin kapatılması — port 53'ü paylaşıyor

**Hazır ama yapılmamış:** `view` eklentisiyle IP aralığına göre yönlendirme.
Kod gerekmiyor, yalnızca Corefile. İstenildiği an eklenir.

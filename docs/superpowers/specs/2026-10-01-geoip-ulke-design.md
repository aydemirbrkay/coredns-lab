# GeoIP — Ülke koşulları, kayıtta ülke ve öğrenilmiş harita

**Tarih:** 2026-10-01
**Durum:** Spec onaylandı (2026-10-01), kullanıcının 4 teknik notu §5'te işlendi
**Üst belge:** `docs/superpowers/specs/2026-09-21-kural-motoru-design.md`. Bu belge onun §5 (değerlendirme), §8 (kayıt yolu) ve §10 (fail-open) bölümlerini GENİŞLETİR, hiçbirini tersine çevirmez.

---

## 0. Kararlar ve dayanakları

| # | Karar | Dayanak |
|---|---|---|
| K1 | İki ayrı kural alanı: `istemci_ulke` (sorguyu atan IP'nin ülkesi) ve `cevap_ulke` (yanıttaki IP'lerin ülkesi = sitenin barındığı yer). Kural yazılırken hangisi olduğu seçilir. | Kullanıcı isteği. Cloudflare Gateway'in "Source IP Geolocation" / "Resolved Country IP Geolocation" seçici ikilisiyle aynı model. |
| K2 | `cevap_ulke` **yanıta göre** değerlendirilir: kural motoru bu alana ilk geldiğinde sorguyu upstream'e gönderir, yanıtı istemciye yazmadan yakalar, IP'lerin ülkesine bakıp değerlendirmeye kaldığı yerden devam eder (**tembel çözümleme**). | RPZ: "All policies are conceptually applied after recursion" (draft-ietf-dnsop-dns-rpz §4). Cloudflare: yanıt özniteliği içeren koşul "will be evaluated when the response is received". |
| K3 | Çok IP'li yanıtta `= X`, IP'lerden **herhangi biri** X'teyse doğrudur. | RPZ Response IP tetikleyicisi yanıttaki A/AAAA'lardan herhangi biri eşleşince çalışır. Engelleme için güvenli taraf. |
| K4 | Ülke **bilinmiyorsa** (IP'siz yanıt, özel/LAN IP, GeoIP kapalı) ülke yaprağı **hem `=` hem `≠` için YANLIŞ** döner. | Fail-safe: "≠ TR → engelle" gibi bir kural GeoIP kapalıyken ya da MX sorgusunda herkesi engellememeli. Kategori `≠` tuzağından (üst belge §5.2.2) bilinçli olarak farklı. |
| K5 | Karar **önbellekten değil yanıttan** verilir. Öğrenilmiş domain→ülke haritası **yalnızca gösterim/analiz** içindir, karar yolunda okunmaz. | Önbellekten karar: bir domain'in ilk sorgusu engellenmez, CDN'lerde harita bayatlar. Yanıta göre karar ek gecikme getirmez, yanıt zaten beklenecekti. |
| K6 | "Hangi ülkeye kaç domain" toplulaştırması iki kaynaktan gelir: kalıcı analiz için OpenObserve arşivi (her kayıtta `ulke` alanı), panel için Redis'teki öğrenilmiş harita (son 7 gün). | Kullanıcı "aynısı + öğrenilmiş harita" seçeneğini seçti. |
| K7 | GeoLite2 **günde bir** denetlenir, yalnızca değiştiyse indirilir: HEAD isteğinin `Last-Modified`'ı yerel dosyanın değiştirilme zamanından yeniyse. | Kullanıcı "günlük" istedi. MaxMind: GeoLite Country salı ve cuma güncellenir, günlük limit 30 indirme, güncelleme denetimi limite sayılmaz. Lisans eski dosyanın yeni sürümden sonra 30 gün içinde değiştirilmesini şart koşar. |

**Doğrulanmış gerçekler (2026-10-01):**
- `HEAD https://download.maxmind.com/geoip/databases/GeoLite2-Country/download?suffix=tar.gz` (Basic Auth, `geoip.env` kimliği) → `200`, `Last-Modified: Tue, 29 Sep 2026 17:01:08 GMT`, `ETag`, `Content-Disposition: ...GeoLite2-Country_20260929.tar.gz`. Yerel `GeoLite2-Country.mmdb` 21 Ağustos tarihli, yani 30 günlük lisans sınırı aşılmış. İlk denetim hemen yeni sürümü indirir.
- `github.com/oschwald/maxminddb-golang/v2 v2.5.0` modül grafiğinde (CoreDNS'in yerleşik `geoip` eklentisi getiriyor). Yeni bağımlılık yok.
- `github.com/coredns/coredns/plugin/pkg/nonwriter`: yanıtı yakalayıp istemciye yazmayan `ResponseWriter`. Tembel çözümleme bunu kullanır.
- Git geçmişinde (`ca39f90`) `geoflag` paketi var: `CountryResolver` (bellekte açılan mmdb, eşzamanlı aramayla yarışmayan `Reload`, nil-güvenli `Lookup`), `Guncelleyici.Indir` (tar.gz'den .mmdb çıkarma, boyut tavanı), `CountryToFlag` ve 17 test (resmi MaxMind test fixture'ıyla). `querylog/geoip.go`'da güncelleme döngüsü var: geri çekilmeli yeniden deneme ve atomik dosya yazımı.

---

## 1. Kapsam

**Var:**
1. `internal/geoflag`: git geçmişinden geri gelir, yol dışında değişmez. Tek ek `Varsayilan()` paylaşılan çözümleyicisi.
2. `ulke` eklentisi: Corefile ayarı, mmdb yükleme, günlük koşullu güncelleme. DNS zincirine katılmaz.
3. Kural motoru: `istemci_ulke` ve `cevap_ulke` alanları, tembel çözümleme.
4. Kayıt: `redis.CanliKayit`'e `ulke` ve `istemci_ulke` alanları. Aynı tip arşive de gider (üst belge §8.2 "tek tip").
5. Öğrenilmiş harita (Redis) ve üç okuma ucu.
6. Panel: iki yeni RQB alanı, ülke değer kutusu, canlı akışta Ülke sütunu, Panel sekmesinde "Ülke dağılımı" kartı.

**Yok:**
- Şehir/ASN (City veritabanı): yalnızca Country.
- Öğrenilmiş haritadan karar vermek (K5).
- Ülke adlarının sunucuda üretilmesi: adlar tarayıcıda `Intl.DisplayNames('tr')` ile üretilir.
- Kayıtlar sekmesini OpenObserve'e bağlamak (ayrı iş).

---

## 2. Bileşenler

### 2.1 `internal/geoflag` — geri gelen paket

`git show ca39f90:geoflag/...` ile `internal/geoflag/` altına geri gelir: `lookup.go`, `flag.go`, `testler_test.go`, `testdata/GeoIP2-Country-Test.mmdb`, `testdata/README.md`. Paket adı `geoflag` kalır. `.gitignore`'daki `!geoflag/testdata/*.mmdb` istisnası `!internal/geoflag/testdata/*.mmdb` olur. Aksi hâlde test fixture'ı `*.mmdb` kuralına takılır.

Tek ekleme, süreç genelinde paylaşılan çözümleyici:

```go
// varsayilan, surec genelinde TEK cozumleyici. Sifir degeri kullanilabilir:
// okuyucusu yokken Lookup ("", false) doner -- GeoIP kurulmamis olsa bile
// DNS yolu calisir. ulke eklentisi Reload ile doldurur; sorgukaydi ve
// kural yalnizca okur.
var varsayilan CountryResolver

func Varsayilan() *CountryResolver { return &varsayilan }
```

### 2.2 `ulke` eklentisi

Corefile (yalnızca `.:53` bloğunda, çözümleyici süreç genelinde tek):

```
ulke {
    dosya GeoLite2-Country.mmdb
    guncelle 24h
}
```

- `dosya` zorunlu. Göreli yol Corefile'ın dizinine göre çözülür (`filepath.Dir(c.File())`, `openobserve.env` ile aynı).
- `guncelle` varsayılanı `24h`. `0` otomatik güncellemeyi kapatır; `0`'dan farklı bir değer **en az 1 saat** olmalı (`guncelleAzamiAlti`, Görev 5) — daha kısa bir değer MaxMind'in günlük indirme sınırını (günde 30) hızla tüketebilirdi.
- Birden fazla `ulke` bloğu VARSA hepsi **aynı** `dosya`'yı çözmeli; ilk blok çözdüğü (mutlak) yolu süreç ömrü boyunca tutar, farklı bir yola çözen ikinci blok setup hatası verir (Görev 5).
- Kimlik `geoip.env`'den okunur (Corefile'ın yanında, `.gitignore`'da): `MAXMIND_HESAP_ID`, `MAXMIND_ANAHTAR`. Ayrıştırıcı `internal/arsiv.KimlikOku` ile aynı kurallara uyar: ilk `=`, yorum/boş satır, CRLF, BOM.
- `webpanel` gibi `ServeDNS`'i yoktur. `main.go`'daki `ourPlugins` listesine eklenir, zincirdeki yeri önemsizdir.
- `setup` dosyayı **eşzamanlı** okur ve `geoflag.Varsayilan().Reload` eder (~9 MB, milisaniyeler). Güncelleme döngüsünü goroutine'de başlatır. Döngü süreç başına bir kez başlar (`atomic.Bool`, `kural.bekleyiciBasladi` deseni).

**Günlük güncelleme turu:**
1. `HEAD` ile uzak `Last-Modified` alınır.
2. Yerel dosya yoksa ya da `Last-Modified` dosyanın `ModTime`'ından yeniyse `GET` ile indirilir (`geoflag.Guncelleyici.Indir`). Başlık yoksa ya da çözülemiyorsa da indirilir: günde en fazla bir indirme, limit 30.
3. İndirilen içerik `Reload` ile **önce bellekte doğrulanır**. Geçersizse eski veritabanı ve dosya DOKUNULMADAN kalır.
4. Geçerliyse dosyaya **atomik** yazılır (geçici dosya + `f.Sync()` + yeniden adlandırma — `fsync`, Görev 5'te eklendi: rename'den önce verinin diske GERÇEKTEN ulaştığından emin olmak için). Ardından `os.Chtimes` ile dosyanın zamanı uzak `Last-Modified`'a eşitlenir, böylece sonraki HEAD "değişmedi" der.

   **DÜZELTME (Görev 5/11 incelemesi) — diske yazılamayan tur:** Adım 4
   (dosya yazma ya da `Chtimes`) başarısız olursa (örn. disk dolu, izin
   sorunu) bu bir **kısmi hata** (`kismiHata`) sayılır, TAM bir hata
   DEĞİL: bellek (adım 3) ZATEN başarıyla güncellenmiş ve DNS yanıtları
   bu yeni veriyi kullanıyor; yalnızca dosya/zaman senkron değil. Eski
   mantık bu ayrımı yapmıyordu — dosyaya yazma sürekli başarısız olsaydı
   dosyanın `ModTime`'ı asla ilerlemez, bu da AYNI (zaten bellekte olan)
   sürümün HER turda yeniden indirilmesine yol açardı (bulgu 2c-3,
   MaxMind'in günlük 30 indirme sınırını tüketebilir). Çözüm: ilerleme
   eşiği dosyanın `ModTime`'ı DEĞİL, ayrı tutulan `sonBasariliUzak`
   (son başarıyla BELLEĞE alınan sürümün uzak `Last-Modified`'ı) —
   bu, dosya yazımı başarısız olsa bile BELLEK güncellemesiyle birlikte
   ilerler. `turCalistir` bu durumu TEK bir `Warning` log'uyla bildirir
   ve geri çekilmeli yeniden deneme sayacını ARTIRMAZ (adım 6) — veri
   zaten geçerli ve bellekte, bu bir "başarısızlık" değil.
5. İlk tur **setup'tan hemen sonra** çalışır, 24 saat beklenmez: yerel dosya bayat olabilir (bugün öyle).
6. Başarısız (bellek güncellemesi de başarısız olan) turdan sonra geri çekilmeli yeniden deneme: 1 dk → … → 1 sa (eski `geoipSonrakiAralik`). Başarılı (ya da kısmi başarılı, bkz. adım 4'teki düzeltme notu) turdan sonra `guncelle` aralığı.

### 2.3 Kural alanları

| Alan | Etiket | Operatörler | Değer |
|---|---|---|---|
| `istemci_ulke` | İstemci ülkesi | `=`, `!=` | ISO 3166-1 alpha-2 |
| `cevap_ulke` | Cevap ülkesi (sitenin barındığı yer) | `=`, `!=` | ISO 3166-1 alpha-2 |

`Dugum.UnmarshalJSON` değeri zaten küçültüyor (`"DE"` → `"de"`). `Bagla` değerin tam olarak iki `a-z` harfi olduğunu doğrular, aksi hâlde **yükleme hatası** verir (bozuk CIDR ile aynı sınıf, üst belge §10). Tanınmayan operatör uyarı verir ve yaprak `false` olur (mevcut davranış).

**Semantik (K3, K4):**

```go
case "istemci_ulke":
	if qc.IstemciUlke == "" { return false }          // bilinmiyor
	esit := qc.IstemciUlke == d.Deger
	// "=" -> esit, "!=" -> !esit
case "cevap_ulke":
	if len(qc.CevapUlkeleri) == 0 { return false }    // bilinmiyor / cozulmedi
	herhangi := slices.Contains(qc.CevapUlkeleri, d.Deger)
	// "=" -> herhangi, "!=" -> !herhangi (bilinen ulkelerin HICBIRI X degil)
```

**Ülke yaprağı bir "değil" (NOT) altında OLAMAZ** (§5 not 3). Bilinmeyen ülkede yaprak `false`, dıştaki NOT onu `true` yapar ve GeoIP kapalıyken "değil(cevap_ulke = TR) → engelle" herkesi engeller. `ayristirVeDogrula` yaprağın kendisinde ya da herhangi bir atasında `not: true` görürse **yükleme hatası** verir: "ülke koşulları 'değil' altında kullanılamaz; '≠' operatörünü kullanın" (panelde 400). Kontrol sunucuda, çünkü panel atlanıp doğrudan API'ye yazılabilir. Panel ipucu da bunu söyler.

### 2.4 `QueryContext` değişiklikleri (`internal/sorgubaglam`)

```go
IstemciUlke   string   // kucuk harf ISO kodu; "" = bilinmiyor
CevapUlkeleri []string // kucuk harf, tekil, sirali; nil = cozulmedi ya da bilinmiyor
CevapCozuldu  bool     // kural tembel cozumlemeyi YAPTI mi (sorgukaydi okur)
```

- `IstemciUlke`, `sorgukaydi`'de `NextOrFailure`'dan önce `geoflag.Varsayilan().Lookup(istemciIP)` ile doldurulur. LAN IP'leri mmdb'de bulunmadığı için boş kalır.
- `CevapUlkeleri` ve `CevapCozuldu` yalnızca `kural` tembel çözümleme yaptıysa doldurulur.

### 2.5 Tembel çözümleme (`kural.Handler.ServeDNS`)

`Kural`'a derleme sırasında hesaplanan bir alan eklenir: `cevapGerekli bool`, yani ağaçta `cevap_ulke` yaprağı var mı. `ayristirVeDogrula` bunu `Bagla`'dan sonra `k.Kosul.CevapGerektirir()` ile doldurur.

```go
var yakalanan *nonwriter.Writer
var yRcode int
var yErr error
coz := func() {
	if yakalanan != nil {
		return // upstream'e EN FAZLA BIR KEZ gidilir
	}
	yakalanan = nonwriter.New(w)
	yRcode, yErr = plugin.NextOrFailure(h.Name(), h.Next, ctx, yakalanan, r)
	qc.CevapUlkeleri = cevapUlkeleri(yakalanan.Msg) // A/AAAA -> Lookup -> tekil
	qc.CevapCozuldu = true
}
// devam: izin ver ya da eslesme yok. Cozulduyse yakalanani YAZ; zinciri
// ikinci kez CAGIRMA.
devam := func() (int, error) {
	if yakalanan == nil {
		return plugin.NextOrFailure(h.Name(), h.Next, ctx, w, r)
	}
	if yakalanan.Msg != nil {
		w.WriteMsg(yakalanan.Msg)
		// YAZDIYSAK RcodeSuccess: alt eklentinin kodu ClientWrite disi
		// (SERVFAIL/REFUSED/...) olsaydi sunucu ikinci bir paket yazardi
		// (bkz. S5 not 1). Gercek rcode Msg.Rcode'da, sorgukaydi rec'ten okur.
		return dns.RcodeSuccess, nil
	}
	return yRcode, yErr // yazilmadi (orn. forward SERVFAIL): sunucu yazar
}

for i := range pol.Kurallar {
	k := &pol.Kurallar[i]
	if k.cevapGerekli {
		coz()
	}
	if !k.Kosul.Degerlendir(qc) {
		continue
	}
	// ... karar tasiyicisi (mevcut) ...
	if k.Aksiyon == Allow {
		return devam()
	}
	// engelle / yonlendir: yakalanan (varsa) ATILIR
	w.WriteMsg(EngellemeYaniti(r, k.BlockBicimi, hedef))
	return dns.RcodeSuccess, nil
}
return devam()
```

**Özellikler:**
- `cevap_ulke` içeren bir kurala ulaşmayan sorgular **hiç değişmez**: yakalama yok, ek iş yok.
- Sıra korunur: ilk eşleşen kazanır, ülke kuralının altındaki kurallar da yakalanan yanıt üzerinden değerlendirilir.
- `kural` `cache`'in üstünde olduğu için tekrar eden sorgularda yakalanan yanıt önbellekten gelir, upstream'e gidilmez.
- `cevapUlkeleri`: `Answer` bölümündeki bütün A/AAAA kayıtları, CNAME zinciri dahil. `forward` zinciri tam döndürür.
- **DÜZELTME (Görev 3/11 incelemesi) — HTTPS/SVCB ipuçları:** `MesajUlkeleri`
  yalnızca A/AAAA kayıtlarına bakmıyor; `Answer`'daki `*dns.HTTPS`/
  `*dns.SVCB` kayıtlarının `Value []SVCBKeyValue` alanındaki
  `*dns.SVCBIPv4Hint`/`*dns.SVCBIPv6Hint` ipuçlarını da (`svcbIpucuEkle`
  yardımcısıyla) tarar. Gerekçe: HTTPS RR'li (RFC 9460) bir yanıtta
  istemci bağlanacağı gerçek IP'yi doğrudan A/AAAA'dan DEĞİL, bu
  ipuçlarından alabilir — yalnızca A/AAAA'ya bakmak böyle bir yanıtın
  ülkesini KAÇIRIRDI.

**Cevaptan ülke çıkarma** (§5 not 4): `geoflag`'de tek fonksiyon; `kural` ve `sorgukaydi` aynısını kullanır:

```go
// MesajUlkeleri, yanitin Answer bolumundeki A/AAAA adreslerinin ulke
// kodlarini KUCUK harf, tekil ve sirali doner. Bulunamayan/ozel IP atlanir;
// hic ulke yoksa nil.
func (cr *CountryResolver) MesajUlkeleri(m *dns.Msg) []string
```

`Lookup` `netip.Addr` aldığı için `net.IP` önce `netip.AddrFromSlice(ip)` ve ardından `.Unmap()` ile çevrilir (IPv4-in-IPv6 biçimi mmdb'de IPv4 olarak aranmalı).

### 2.6 Kayıt ve arşiv

`redis.CanliKayit`'e iki alan eklenir:

```go
Ulke        string `json:"ulke"`         // cevap IP'lerinin ulkeleri, BUYUK harf, tekil, virgulle: "DE,US"
IstemciUlke string `json:"istemci_ulke"` // BUYUK harf; LAN istemcisinde bos
```

`sorgukaydi` `Ulke`'yi şöyle doldurur: `qc.CevapCozuldu` ise `qc.CevapUlkeleri`. Böylece engellenen sorguda istemciye 0.0.0.0 gitse bile engeli tetikleyen **gerçek** ülke yazılır. Değilse `rec.Msg`'deki cevap IP'lerinden aranır. Arşiv aynı tipi kullandığı için alanlar OpenObserve'e kendiliğinden gider (üst belge §8.2).

### 2.7 Öğrenilmiş harita (Redis)

| Anahtar | Tip | İçerik |
|---|---|---|
| `dns:alan_ulke` | Hash | alan adı → `"DE,US"` (son görülen) |
| `dns:alan_ulke:zaman` | Sorted set | üye = alan adı, skor = `dns:alan_ulke`'deki son GÖRÜLME zamanı (Görev 4) |
| `dns:ulke:<KOD>` | Sorted set | üye = alan adı, skor = son görülme (Unix sn) |
| `dns:ulkeler` | Set | görülmüş ülke kodları |

- **Yazma:** `redis.Client.KaydiYaz` zaten `sorgukaydi`'nin arka plan goroutine'inde çalışıyor. `kayit.Ulke` doluysa **aynı pipeline'a** eklenenler şunlar: `HSET dns:alan_ulke`, `ZADD dns:alan_ulke:zaman`, her kod için `ZADD dns:ulke:<KOD>`, `SADD dns:ulkeler`. Ek round-trip yok, hata sessizce yutulur (mevcut fail-open).
- **Budama sorgu yolunda DEĞİL** (§5 not 2): 10 dakikada bir çalışan bir arka plan işi `SMEMBERS dns:ulkeler` alır ve her kod için `ZREMRANGEBYSCORE dns:ulke:<KOD> -inf <şimdi-7g>` çalıştırır. İş `sorgukaydi` setup'ında süreç başına bir kez başlar. Okuma zaten `ZCOUNT <şimdi-7g> +inf` ile sınırlı olduğu için budama yalnızca bellek içindir, doğruluğu etkilemez.

  **DÜZELTME (Görev 4/11 incelemesi) — `dns:alan_ulke` budaması:** Bu
  budama yalnızca `dns:ulke:<KOD>` ZSET'lerini kapsıyordu; `dns:alan_ulke`
  HASH'inin KENDİSİ hiç budanmıyordu. Gerekçe o zaman "zaman penceresi
  dışındaki veriyi temizle"ydi (bellek/doğruluk, yukarıdaki paragraf) —
  ama `dns:alan_ulke` farklı bir risk taşıyor: her GÖRÜLEN benzersiz
  alan adı için kalıcı bir girdi biriktiriyor, kendi bir zaman
  boyutu/TTL'i olmadığı için SINIRSIZ büyüyebilir (7 günlük pencere
  sorgusu yalnızca OKUMA tarafında, `dns:ulke:<KOD>` için geçerli).
  Bu yüzden `dns:alan_ulke:zaman` (yukarıdaki tablo) eklendi:
  `UlkeHaritasiniBuda` artık `alanUlkeHaritasiniBuda`'yı da çağırıp
  `dns:alan_ulke`'yi HEM 7 günlük pencereye HEM üst sınıra
  (`alanUlkeAzami = 100.000` girdi, en eskiler önce) göre budar.
  Gerekçe artık ikisinin BİRLEŞİMİ: bellek VE sınırsız büyüme.
- **Okuma uçları** (`webpanel`):
  - `GET /api/ulkeler` → `[{"ulke":"DE","alan_sayisi":1000}, ...]`, `alan_sayisi`'na göre azalan. Her kod için `ZCOUNT <şimdi-7g> +inf`.
  - `GET /api/ulkeler/<KOD>?n=100` → o ülkeye son 7 günde çözülen alan adları, en yeni önce (`ZREVRANGEBYSCORE`, en fazla `n`, üst sınır 500).
  - `GET /api/alan-ulke?alan=<ad>` → `{"alan":"...","ulkeler":["DE","US"]}` ya da `ulkeler: []`.
- `dns:alan_ulke` budanmaz. Boyutu görülen farklı alan adı sayısıyla sınırlı, kısa dizgiler. Bilinen ödünç olarak bırakılır.

### 2.8 Panel

- **RQB:** `rqbAlanlar`'a iki alan eklenir. `KosulDegerKutusu`'na ülke dalı eklenir: açılır liste, `ui/src/ulkeler.js`'teki ISO kod dizisi, Türkçe ad `new Intl.DisplayNames(['tr'], {type: 'region'}).of(kod)`, önde bayrak.
  - `cevap_ulke` ipucu (ⓘ): "Yanıt geldikten sonra değerlendirilir. IP'lerden herhangi biri bu ülkedeyse eşleşir. Ülkesi bilinmeyen yanıtlar (IP içermeyen, yerel IP) hiçbir ülke koşuluyla eşleşmez."
  - `istemci_ulke` ipucu: "Yerel ağdaki cihazların ülkesi yoktur. Bu alan yalnızca internetten gelen sorgularda eşleşir."
- **Canlı akış:** Ülke sütunu `k.ulke`'den bayrak ve kod gösterir. İlk iki kod ve fazlası varsa `+n`, boşsa `-`.
- **Ülke dağılımı kartı** (Panel sekmesi, `KategoriDagilimi` tablo deseni): satırlarda bayrak, Türkçe ad, alan adı sayısı. Satıra tıklayınca o ülkenin alan adları açılır. Kartın başında "alan adı → ülkeler" arama kutusu var. Veri 30 sn'de bir tazelenir.

---

## 3. Hata davranışı (üst belge §10'a eklenir)

| Durum | Davranış |
|---|---|
| `ulke` bloğu yok | Özellik kapalı. Ülke alanları boş, ülke yaprakları `false`. |
| mmdb yok ya da bozuk, kimlik var | ERROR loglanır, ilk tur indirmeyi dener. Başarana kadar özellik kapalı. |
| mmdb yok ya da bozuk, kimlik yok | ERROR loglanır, özellik kapalı. DNS etkilenmez. |
| HEAD/GET başarısız | WARNING, eski veritabanı kalır, geri çekilmeli yeniden deneme. |
| İndirilen içerik geçersiz | Eski veritabanı kalır, dosyaya yazılmaz. |
| Ülke değeri iki harf değil | Profil yükleme hatası (panelde 400). |
| Tembel çözümlemede zincir yazmadan hata döndü | Ülke bilinmez, yapraklar `false`. Eşleşme yoksa hata kodu aynen döner, sunucu yazar. |
| Redis erişilemez | Harita yazılmaz ya da okunmaz. Uçlar boş dizi döner (mevcut uçlarla aynı). |

---

## 4. Test stratejisi

- **`internal/geoflag`:** geri gelen 17 test aynen (resmi fixture ile, `-race` altında eşzamanlı `Reload` testi dahil).
- **`ulke` eklentisi:** Corefile ayrıştırma. Koşullu güncelleme turu `httptest` sahte MaxMind ile: Last-Modified eskiyse indirme YOK, yeniyse indirme ve `Chtimes`, başlık yoksa indirme, geçersiz içerikte eski dosya korunur. Kimlik/dosya yokken `setup` hata vermez.
- **Yaprak semantiği:** `=`/`!=` × {eşleşen, eşleşmeyen, bilinmeyen} × {istemci, cevap}. Çok IP'de "herhangi biri". Bilinmeyende iki operatör de `false`.
- **Tembel çözümleme (`kural`):**
  - Ülke kuralı yokken `Next` bir kez, yakalamasız çağrılır.
  - Ülke kuralı varken `Next` **tam bir kez** çağrılır.
  - Eşleşen engelle kuralı yakalananı atıp engelleme yanıtı yazar.
  - Eşleşmeyen ülke kuralından sonra alttaki kural yakalanan yanıt üzerinden değerlendirilir ve izin verilirse yakalanan yazılır.
  - Zincir yazmadan SERVFAIL dönerse rcode aynen döner.
- **`sorgukaydi`:** `IstemciUlke` ve `Ulke` doldurulur. Engellenen sorguda gerçek ülke yazılır.
- **Harita:** miniredis ile pipeline yazımı, 7 gün budaması, üç uç.
- **Uçtan uca:** gerçek mmdb ile `cevap_ulke = US → engelle` kuralı, sonda ile `google.com` → 0.0.0.0, canlı akışta `US`, `/api/ulkeler`'de US satırı. Tarayıcıda ülke değer kutusu ve kart.

---

## 5. Spec incelemesinde eklenen notlar (kullanıcı, 2026-10-01)

1. **`devam()` çift yazma:** yakalanan yanıt yazıldıysa `dns.RcodeSuccess, nil` dönülür (§2.5). CoreDNS sunucusu ClientWrite olmayan bir rcode görürse yanıtı kendisi yazar, yazdıktan sonra alt eklentinin kodunu dönmek çift paket üretebilirdi. Bu, kodda zaten var olan "kendi yanıtını yazan eklenti RcodeSuccess döner" sözleşmesiyle aynı.
2. **Budama sıklığı:** `ZREMRANGEBYSCORE` her sorguda değil, 10 dakikada bir arka planda çalışır (§2.7).
3. **NOT tuzağı:** ülke yaprağı NOT altında reddedilir. Kontrol sunucuda, `ayristirVeDogrula`'da (§2.3).
4. **`MesajUlkeleri`:** `geoflag`'de tek uygulama, `netip` dönüşümüyle (§2.5).

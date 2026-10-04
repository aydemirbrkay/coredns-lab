# Kural motoru — queryContext üzerinde ağaç tabanlı politika

**Tarih:** 21 Eylül 2026 (son güncelleme: 22 Eylül 2026)
**Durum:** ONAYLANDI (22 Eylül 2026) — Dilim 1 (arayüz) + Dilim 2 (motor)
için, TEK bir uygulama turu olarak, uçtan uca bağlantılı ve
doğrulanmış: kuralın panelde yazılması GERÇEK bir DNS engellemesi
üretmeli. Dilim 3 (OpenObserve) ve Dilim 4 (Gruplar/Zaman planları,
§12.4) bu turun DIŞINDA — kullanıcı açıkça erteledi. Uygulama planı
(writing-plans) bu onayla başlıyor.
**Kapsam:** Panelde kurulan kural ağacının Redis'te saklanması, CoreDNS
açılışında RAM'e derlenmesi ve her DNS sorgusunda `QueryContext` üzerinde
yürütülerek gerçek engelleme üretmesi.

> **Önceki dilimle bağ:** `2026-09-16-redis-katalog-gozlem-design.md`
> aksiyonu bilerek katalog değerinin İÇİNE koymuş ve şu notu düşmüştü:
> *"Gerçek ölçekli kural motoru kurulurken aksiyon buradan çıkarılıp ayrı
> tabloya taşınacak."* Bu belge o taşımayı yapıyor: katalog yalnızca
> `alan adı → kategori/platform` sınıflandırması olarak kalıyor, aksiyon
> ayrı bir profil/kural yapısına geçiyor.

---

## 0. Bu sürümde değişenler

Belgenin ilk hâli panel arayüzü kurulduktan sonra yazılmıştı. Kullanıcı
incelemesi ve sonraki inceleme turları tasarımı altı noktada (§0.1–§0.6)
değiştirdi; hepsi burada, gerekçesiyle, kronolojik sırayla.

### 0.1 `watch` aksiyonu KALDIRILDI

İlk hâlde üç aksiyon vardı: `allow` · `watch` · `block`. `watch`'un
savunulan işi "engelleme ama kayıtta göreyim"di. İnceleme şunu ortaya
çıkardı:

- **Kayıt zaten var.** §2.1'in kendisi "her sorgu, kararı ne olursa olsun
  kaydedilir; bu bir kural değil zincir sırasının garantisi" diyor.
  `watch` kayıt üretmiyor, var olan kayda bir kelime ekliyor.
- **O kelime yeni bilgi vermiyor.** Panel canlı akışı alan adına,
  kategoriye, platforma ve cihaza göre zaten süzüyor.
- **Aktif bir tuzak.** §6 gereği ilk eşleşen kazanır ve `watch` terminal
  bir aksiyondu. Yani bir `izle` kuralı, altındaki `engelle` kuralını
  SESSİZCE devre dışı bırakırdı. Kullanıcı "yalnızca izliyorum" sanırken
  engellemeyi kapatmış olurdu.

Faydası olmayan ama zararı olan bir kavram. Kaldırıldı.

`internal/karar.Watch` sabiti paket değişmeden geri geldiği için duruyor;
**hiçbir kod yolu onu üretmiyor.** Bkz. §8.

"X sorulunca haberim olsun" ileride istenirse bu bir **bildirim**
özelliğidir, politika aksiyonu değil.

### 0.2 Engelleme biçimi ve yönlendirme hedefi KURALA taşındı

İlk hâl "kural NİYETİ söyler, profil MEKANİZMAYI söyler" ayrımını
kuruyordu: `Profil.BlockBicimi` ve `Profil.YonlendirmeHedefi`. Gerekçe
tutarlılıktı — tüm engellemeler aynı biçimde dönsün.

Bu ayrım pratikte kırıldı: iki farklı hedef (uyarı sayfası ve boş sunucu)
gerektiği anda profil düzeyinde tek bir hedef yetmiyor. Üstelik ilk hâl
kendi içinde tutarsızdı — hedefi profile koyup kuralda seçtirmek, aynı
kararı iki yere bölmek olurdu.

**Yeni model: her şey kuralın kendi satırında.**

```
▾ ⠿ 1  [Telefonda sosyal medya ]  [engelle   ▾]  [0.0.0.0 döndür ▾]   Sil
▾ ⠿ 2  [Reklam ağları          ]  [yönlendir ▾]  [Uyarı sayfası  ▾]   Sil
▾ ⠿ 3  [Instagram serbest      ]  [izin ver  ▾]                       Sil
```

`Profil.BlockBicimi` → `Kural.BlockBicimi`.
`Profil.YonlendirmeHedefi` → `Profil.Yonlendirmeler` adres defteri +
`Kural.HedefID`.

Panelde **"Profil ayarları" bölümü tamamen kaldırıldı.**

> **Bilinen ödünç:** aynı ağda bazı kurallar `NXDOMAIN`, bazıları
> `0.0.0.0` dönerse istemciler tutarsız davranabilir — bazı çözümleyiciler
> NXDOMAIN'de yedek DNS aramaya başlar. Kural başına seçilebilir olması
> bilinçli bir kullanıcı kararıdır, gözden kaçmış bir ayrıntı değil.

### 0.3 `grup` ve `zaman` birer KOŞUL ALANI oldu

Cihaz grupları ve zaman planları kurala ayrı birer alan (`GrupID`,
`ZamanPlaniID`) olarak eklenebilirdi. Eklenmedi: **koşul alanı** olarak
eklendiler.

Sebep: ikisi de "bu sorgu bu kurala uyuyor mu" sorusunun parçası, tıpkı
`istemci_ip` gibi. Koşul alanı yapılınca RQB hiç değişmeden ikisini de
gösteriyor, VE/VEYA/DEĞİL kombinasyonları bedava geliyor, ve `Dugum`
dışında yeni bir değerlendirme yolu açılmıyor.

Panel ↔ motor sözleşmesi dörtten **altıya** çıktı:
`domain` · `istemci_ip` · `kategori` · `platform` · **`grup`** · **`zaman`**

### 0.4 Katalog RAM'e ALINIYOR — §0.4'ün ilk kararı TERSİNE ÇEVRİLDİ

İlk hâl "katalog Redis'te kalıyor, ~300 µs darboğaz değil" diyordu.
**~100 qps varsayımıyla doğruydu.** Hedef 10.000 qps olunca üçü birden
çöküyor:

| | Redis `HGet` (tam eşleşme) | RAM (`map` + ata yürüyüşü) |
|---|---|---|
| Gidiş-dönüş | ~150 µs | ~150 ns (**~1000×**) |
| 10k qps'de CPU maliyeti | ~1,5 çekirdek-saniye/saniye | çekirdeğin ~%0,15'i |
| Sorgu başına ayırma | `[]byte(deger)` + `json.Unmarshal` (3-4 ayırma) | **0** |
| Redis 100 ms takılırsa | ~1000 sorgu uçuşta bekler | etkilenmez |

Üçüncü satır §5.1'in "sıcak yolda 0 allocs" hedefiyle doğrudan
çelişiyordu — `Degerlendir` 0 ayırma yapsa da `Ara` sorgu başına çöp
üretiyordu. **Karar tersine çevrildi: katalog açılışta RAM'e yüklenir,
sorgu yolu yalnızca RAM'i okur.**

**Ayrıca `redis.Ara`'nın `HGET`'i TAM EŞLEŞME yapıyor** — `cdn.instagram.com`
sorgusu katalogdaki `instagram.com` kaydını bulmuyor. Gerçek trafikle
kesişimi neredeyse sıfır (bkz. proje belleği "Katalog eşleştirme
stratejisi"). RAM'e taşıma bu ikinci sorunu da düzeltiyor: arama artık
**ata yürüyüşü** ile yapılıyor.

```go
// redis/katalog.go -- ayni paket, bu yuzden Kayit'e "redis." ONEKI
// GEREKMEZ (§9.0'daki KatalogOnbellek da ayni dosyada/pakette).

// Katalog, RAM'deki katalog anlik goruntusu. ACILISTA ve her yazmada
// YENIDEN KURULUR, yerinde degistirilmez (ayni Politika deseni, §9.2).
type Katalog struct {
	m map[string]Kayit // TAM ALAN ADI -> kayit, kucuk harfli
}

// YeniKatalog, TumKatalog()'un dondurdugu girdilerden bir Katalog kurar.
// hem acilista hem her write-through/nabiz dongusunde CAGRILIR.
func YeniKatalog(girdiler []KatalogGirdi) *Katalog {
	m := make(map[string]Kayit, len(girdiler))
	for _, g := range girdiler {
		m[g.Alan] = Kayit{Kategori: g.Kategori, Platform: g.Platform}
	}
	return &Katalog{m: m}
}

// Ara, qname icin EN OZGUL katalog kaydini bulur: once tam ad, sonra
// sirayla ust alan adlari.
//   cdn.instagram.com -> instagram.com -> com -> (bulunamadi)
//
// SIFIR AYIRMA: Go'da dizgi dilimlemesi ayni arka diziyi paylasir, yeni
// bir dize URETMEZ. Dongu ETIKET SAYISI kadar doner (tipik 2-5),
// KAYIT SAYISINDAN BAGIMSIZ.
//
// ETIKET SINIRI DOGAL KORUNUR: kesme her zaman bir NOKTADAN yapiliyor,
// rastgele bir konumdan degil -- "notinstagram.com" hicbir adimda
// "instagram.com" haline gelemez.
func (k *Katalog) Ara(qname string) (Kayit, bool) {
	for ad := qname; ad != ""; {
		if kayit, varMi := k.m[ad]; varMi {
			return kayit, true
		}
		i := strings.IndexByte(ad, '.')
		if i < 0 {
			break
		}
		ad = ad[i+1:]
	}
	return Kayit{}, false
}
```

**Neden `map` + ata yürüyüşü, Trie DEĞİL:** depoda daha önce bir
`domainmatch.Trie[T]` paketi vardı (git geçmişinde duruyor,
`git restore domainmatch/` ile geri gelir). Değerlendirildi ve
**kullanılmıyor.** DNS etiket derinliğinde (2-5 etiket) trie'nin
"adım başına tek etiket hash'ler" avantajı ölçülemez; iki yaklaşım da
O(etiket), ikisi de 0 ayırma, ikisi de etiket sınırını koruyor. Trie'nin
üstünlüğü yalnızca milyonlarca kayıtta ve düğüm başına paylaşılan önek
maliyetinde ortaya çıkıyor — bugün burada değil. 286 satır generic kod
yerine 15 satırlık bir döngü tercih edildi. Gerekirse (adlandırılmış
listeler, §13) `Katalog.Ara`'nın **arkasında**, arayüz değişmeden trie'ye
geçilebilir.

**RediSearch de değerlendirildi ve reddedildi.** `FT.SEARCH` de bir Redis
komutu — aynı TCP loopback üzerinden gidiyor, `HGET`'in üzerine sorgu
ayrıştırma+skorlama ekliyor, yani **daha yavaş**, `HGET`'in yerini
almıyor. Ayrıca `miniredis` (CI'da kullanılan sahte Redis) `FT.*`
komutlarını bilmiyor — o kod yolu test edilemez kalırdı. Panelin
"Kategori ve servisler" sekmesi `HGETALL` yüzünden yavaşladığında (bugün
60 kayıtta sorun değil) RediSearch **panel tarafında** yeniden
değerlendirilebilir; sıcak yolda hiçbir zaman.

**DÜZELTME (Görev 7 incelemesi):** Bu altbölüm ilk yazıldığında panelin
katalogu bir `POST /api/katalog` ucuyla YAZACAĞI varsayılıyordu. Gerçek
uygulamada böyle bir uç YOK: `/api/katalog` (webpanel/api.go,
`handleKatalog`) `saltOkunur` ile sarılı, YALNIZCA GET/HEAD kabul eder;
POST 405 döner. Katalog her zaman aşağıdaki "yalnızca okuma + versiyon
yoklama" yoluyla güncellenir — bu, "API dışından yazanlar için emniyet
ağı" DEĞİL, TEK yazma yoludur:

```
redis/ornek-domainler aracı ya da redis-cli  ← KATALOGUN TEK yazma yolu,
   │                                            Redis'e DOĞRUDAN HSET + INCR
   ├─ 1. dns:katalog alanına HSET
   └─ 2. dns:katalog:surum sayacına INCR  (yalnızca GERÇEKTEN bir
          HSET/HDel kuyruklandıysa -- degisiklik yoksa surum artmaz,
          Gorev 4'teki senkronEt() tek TxPipeline ile atomik yapar)
```

```
CoreDNS (redis.Client arka plan dongusu)
   │
   ├─ her 30 saniyede bir dns:katalog:surum OKUNUR  (~150 µs, DNS yolunun disinda)
   ├─ degismemisse hicbir sey yapilmaz
   └─ degismisse: HGETALL + YeniKatalog() + atomic.Pointer Store() (takas)
```

100k kayıtta bile yeniden kurma arka planda ~200 ms — sorgu yolunu
etkilemez. `/api/katalog` GET'i panelin "Kategori ve servisler"
sekmesi ile kural yazma ekranındaki kategori/platform açılır
listelerini bu RAM anlık görüntüsünden (dolaylı olarak, `redis.Client`
üzerinden `HGETALL`) besler; panelden yapılan bir değişiklik yoktur,
yalnızca GÖRÜNTÜLEME vardır.

### 0.5 `benzeri` operatörü EKLENMEDİ — `içeriyor` zaten aynı iş

Bir ara aşamada "tüm sorgu adında alt dize arayan ayrı bir `benzeri`
operatörü" önerildi (PSL kimlik etiketiyle sınırlı bir önceki tasarımın
yerine). Sonra fark edildi: kullanıcının istediği davranış ("instagram
geçen HER sorgu, alt alan adları dahil") panelde zaten var olan
**`içeriyor`** operatörüyle BİREBİR aynı — `strings.Contains(qc.Domain,
deger)`. İki isim, tek davranış olurdu.

**Karar: yeni operatör YOK.** 7 alan adı operatörü değişmeden kalıyor
(§5.2). Panelde yalnızca `içeriyor`'un etiketi netleştirildi: "içeriyor —
adın herhangi bir yerinde". Bunun doğal sonucu: eski `domainmatch/otomat.go`
(Aho-Corasick) da **bu dilimlerin hiçbirinde gelmiyor** — tek token için
`strings.Contains` yeterli ve daha hızlı (~15 ns vs ~178 ns sabit
maliyet). Çok token'lı (yüzlerce marka kelimesi tek yaprakta) senaryo bugün
istenmiyor; gerekirse ayrı bir dilim olarak açılır (§13).

> `subdomainOf`'un kendisi sonradan (§0.6) "noktasız değer →
> `strings.Contains`" dalını kazandı. Bu, `içeriyor`'u GEREKSİZ KILMIYOR
> — ikisi ayrı operatör olarak duruyor; §0.6'da gerekçesi var.

### 0.6 `subdomainOf` — Akıllı Hibrit Eşleme eklendi (bir sonraki inceleme turunda tersine çevrildi)

Bir önceki turda bu tam olarak önerilmiş ve **reddedilmişti**: admin
`instagram.com` yerine yalnızca `instagram` yazınca `subdomainOf`'un
noktalama işaretine bakıp otomatik olarak `içeriyor` gibi davranması —
gerekçe, `subdomainOf`'un var olma sebebi olan etiket-sınırı garantisini
(`notinstagram.com` tuzağı, `aca7ebf` testi) tam da en çok gerektiği
yerde (TLD unutulduğunda) sessizce ortadan kaldırması.

**Kullanıcı bu itirazı görüp ısrar etti** — somut kod ve eşleşme
matrisiyle. Bu proje ilkesiyle karşılandı: *"bir endişeyi belirtip
kullanıcı ısrar ederse, bu onun kararıdır."* Karar tersine çevrildi:

- Değerde **nokta VAR** (`instagram.com`) → FQDN modu, etiket sınırı
  aynen korunur (§0.2/ilk tasarımdaki gibi)
- Değerde **nokta YOK** (`instagram`) → kelime modu, `strings.Contains`
  — `notinstagram.com` DAHIL, KASITLI

`Dugum.Noktasiz` alanı derleme anında (`Bagla`) belirlenir, sıcak yolda
yalnızca okunur — 0-alloc bozulmuyor. Tam davranış, eşleşme matrisi ve
panel ipucu metni §5.2.1.1'de. `POST` artık nokta şartı ARAMIYOR
(§12.2); tek şart her yaprağın boş olmaması.

**`notinstagram.com`'un yakalanması artık bir hata değil, belgelenen bir
ödünç:** admin uzantısız bir kelime yazdığında geniş kapsamlı tarama
istediği kabul ediliyor.

---

## 1. Sabit kısıtlar

- **CGo yasak** (`.github/workflows/ci.yml`, "cgo KAPALI -- saf Go sarti").
  `encoding/json`, `net`, `time`, `miekg/dns`, `go-redis/v9` — hepsi saf Go.
- **CI `windows-latest`**, Docker servis konteyneri yok. Redis'e karşı
  testler `miniredis` ile.
- **Panel çıktısı `webpanel/web/` commit'li** — `//go:embed` derleme
  zamanında çalışıyor. Kaynak `ui/` altında (bkz. `ui/README.md`).
- **Varsayılan politika:** hiçbir alan adı baştan engelli değil.
  Engelleme YALNIZCA kullanıcı kararıdır.

---

## 2. Mimari — zincir sırası

```
DNS sorgusu
   │
   ├─ sorgukaydi    *Karar taşıyıcısını ctx'e koyar
   │                QueryContext'i kurar (Redis: kategori/platform)
   │                ── NextOrFailure ──┐
   │                                   │
   ├─ kural ───────────────────────────┤  QueryContext'i ctx'ten okur
   │                                   │  profil kurallarını sırayla dener
   │                                   │  kararı *Karar'a yazar
   ├─ cache                            │
   └─ forward                          │
                    ◄──────────────────┘
      sorgukaydi geri döner: rec.Rcode + *Karar ile LOGLAR
```

Üç sıralama kısıtı, üçü de zorunlu:

1. **`kural`, `cache`'in ÜSTÜNDE.** Altında olsaydı önbellekten dönen
   izinli yanıt filtreyi hiç görmezdi.
2. **`kural`, `sorgukaydi`'nın ALTINDA.** Üstünde olsaydı engellenen
   sorgu kayıt yoluna hiç girmezdi — "her sorgu gözlenir" garantisi
   çökerdi.
3. **`sorgukaydi`, `cache`'in ÜSTÜNDE** (mevcut durum, `main.go`).
   Önbellekten dönen sorgular da loglansın diye.

`main.go` değişikliği:

```go
var ourPlugins = map[string][]string{
	"cache": {"sorgukaydi", "kural", "webpanel"},
}
```

### 2.1 Kaydetmek bir aksiyon değil, bir garanti

Her DNS sorgusu, kararı ne olursa olsun kaydedilir. Bu bir kural değil,
**zincir sırasının sağladığı bir garanti** (kısıt 2).

İlk sürümdeki `watch` aksiyonu tam da bu garanti yüzünden gereksizdi;
kaldırılma gerekçesi §0.1'de.

---

## 3. Veri modeli

### 3.1 `Dugum` — derlenmiş kural ağacı

`react-querybuilder`'ın ürettiği JSON'un **derlenmiş** hali. JSON
ayrıştırma YALNIZCA yükleme anında olur; sıcak yolda asla.

```go
// Dugum, kural agacinin tek bir dugumu: ya bir grup (AND/OR) ya bir
// yaprak kosul. RQB'nin cok bicimli "rules" dizisi UnmarshalJSON ile
// BIR KEZ cozulur, sicak yolda yalnizca bu yapi gezilir.
type Dugum struct {
	YaprakMi bool

	// --- grup alanlari ---
	Combinator string // "and" | "or" -- kucuk harfe cevrilmis
	Not        bool
	Cocuklar   []Dugum

	// --- yaprak alanlari ---
	Alan     string // domain|istemci_ip|kategori|platform|grup|zaman
	Operator string // RQB'nin camelCase bicimi, DEGISTIRILMEZ
	Deger    string // ACILISTA kucuk harfe cevrilmis

	// Noktasiz VE NoktaDeger -- YALNIZCA subdomainOf icin, AKILLI HIBRIT
	// ESLEME (§5.2.1). Deger'de nokta VARSA ("instagram.com") Noktasiz
	// false, NoktaDeger="."+Deger, ETIKET SINIRI korunur. Deger'de nokta
	// YOKSA ("instagram") Noktasiz true, gerceklestirici strings.Contains'e
	// duser -- GENIS KAPSAMLI kelime/marka kurali.
	//
	// "."+Deger birlestirmesi bir AYIRMA yapar; 0 allocs/op hedefini
	// bozmamak icin ACILISTA (Bagla'da) hesaplanir, sicak yolda degil.
	Noktasiz   bool
	NoktaDeger string

	// --- ACILISTA COZULEN BAGLAR ---
	// Ucu de ayni deseni izler: sicak yolda ayristirma/arama YOK,
	// yalnizca isaretci takibi. Cozulemezse YUKLEME HATASI (§10).

	Agi   *net.IPNet  // Operator == "inCIDR"
	Grubu *Grup       // Alan == "grup"    -- Deger bir Grup.ID
	Plan  *ZamanPlani // Alan == "zaman"   -- Deger bir ZamanPlani.ID
}
```

`Agi`, `Grubu` ve `Plan` aynı ilkenin üç örneği: **sıcak yolda
`net.ParseCIDR` yok, harita araması yok, `time.Parse` yok.** Hepsi
açılışta bir işaretçiye dönüşür. `NoktaDeger` de aynı ilkenin dizgi
tarafındaki karşılığı.

### 3.2 `Grup` — cihaz grubu

```go
// Grup, bir cihaz kumesi. Uyeler tek IP ya da CIDR olabilir; ikisi de
// ayni alanda durur cunku "10.38.0.14" ve "10.38.1.0/24" kullanicinin
// gozunde ayni seyin iki yazilisi.
type Grup struct {
	ID     int      `json:"id"`
	Ad     string   `json:"ad"`     // "misafir"
	Uyeler []string `json:"uyeler"` // "10.38.0.14" | "10.38.1.0/24"

	// ACILISTA derlenir. Tek IP'ler de /32 (ya da /128) ag olarak
	// saklanir -- boylece Icerir'de tek bir dongu yeter, iki ayri
	// dilimi ayri ayri gezmek gerekmez.
	aglar []*net.IPNet
}

// Icerir, ip bu gruba ait mi. Sicak yol: ayirma YOK.
func (g *Grup) Icerir(ip net.IP) bool
```

**Neden tek IP de `/32` olarak saklanıyor:** `Uyeler` içinde hem düz IP
hem CIDR bulunabildiği için değerlendirme ya iki ayrı dilim gezer ya da
her seferinde "bu bir CIDR mi" diye bakar. İkisi de sıcak yolda
gereksiz; açılışta tek biçime indirgemek hem daha hızlı hem daha az kod.

### 3.3 `ZamanPlani` — tekil ve birleşik

Model paneldeki ölü markup'ta zaten tasarlanmıştı (`zp-tekil-kutu`,
`zp-birlesik-kutu`); birebir korunuyor.

```go
// ZamanPlani. Iki tur:
//   "tekil"    -> Gunler + Baslangic..Bitis
//   "birlesik" -> UyeIDler'deki TEKIL planlarin BIRLESIMI
type ZamanPlani struct {
	ID  int    `json:"id"`
	Ad  string `json:"ad"`
	Tur string `json:"tur"` // "tekil" | "birlesik"

	// --- tekil ---
	Gunler    []string `json:"gunler,omitempty"`    // pzt sal car per cum cmt paz
	Baslangic string   `json:"baslangic,omitempty"` // "08:30"
	Bitis     string   `json:"bitis,omitempty"`     // "16:00"

	// --- birlesik ---
	UyeIDler []int `json:"uye_idler,omitempty"`

	// ACILISTA derlenir. BIRLESIK plan, uyelerinin dilimlerinin
	// BIRLESTIRILMISI olarak derlenir -- boylece Icerir'in iki ayri
	// dali olmaz, tur farki yalnizca derleme aninda vardir.
	dilimler []dilim
}

// dilim, tek bir gun kumesi + saat araligi.
type dilim struct {
	gunler    uint8 // bit 0 = Pazartesi ... bit 6 = Pazar
	baslangic int   // gun basindan DAKIKA, 0..1439
	bitis     int   // gun basindan DAKIKA, 1..1440
}

// Icerir, t bu planin icinde mi. Sicak yol: ayirma YOK.
func (z *ZamanPlani) Icerir(t time.Time) bool
```

**Birleşik plan neden ayrı bir değerlendirme dalı DEĞİL:** üyelerinin
dilimleri açılışta tek bir `dilimler` diliminde birleştirilir. `Icerir`
her iki tür için aynı kodu çalıştırır. Tür farkı yalnızca derleme
anındadır.

**Döngü riski yok:** birleşik plan yalnızca **tekil** planlara üye
olabilir (paneldeki `zp-birlesik-uyeler` listesi de yalnızca tekilleri
gösteriyor). Bir birleşik planın üyesi birleşik olamaz; doğrulama bunu
`POST`'ta reddeder.

#### Gece yarısını aşan aralık

`22:00–06:00` gibi bir aralık `baslangic > bitis` demektir. Bu **sessizce
yanlış çalışan klasik yer** — naif bir `baslangic <= m && m < bitis`
kontrolü böyle bir aralıkta HİÇBİR ZAMAN doğru olmaz.

Doğru kontrol iki parçalı ve **gün maskesi başlangıç gününe aittir**:

```
aralik gun icinde  (baslangic <= bitis):
    bugun maskede  &&  baslangic <= m < bitis

aralik gece yarisini asiyor  (baslangic > bitis):
    bugun maskede  &&  m >= baslangic      // aksam yarisi
      VEYA
    DUN maskede    &&  m <  bitis          // sabah yarisi
```

"Cuma 22:00–06:00" planı **Cumartesi 02:00'de de doğrudur** — çünkü o an
Cuma'nın diliminin içindedir. `DUN maskede` parçası tam olarak bunu
sağlar. §11'de kendi test vakası var.

**Saat dilimi:** sunucunun yerel saati (`time.Now()`). Plan saatleri
kullanıcının duvar saatidir; UTC'ye çevrilmez.

### 3.4 `Yonlendirme` — adres defteri girdisi

```go
// Yonlendirme, profildeki adres defterinin bir girdisi. Alisveris
// sitelerindeki kayitli adresler mantigi: bir kez tanimlanir, kurallar
// ona ID ile baglanir.
type Yonlendirme struct {
	ID    int    `json:"id"`
	Ad    string `json:"ad"`    // "Uyarı sayfası"
	Hedef string `json:"hedef"` // "intersys.local" | "10.38.0.1"

	// ACILISTA net.ParseIP ile belirlenir, sorgu yolunda DEGIL.
	// nil ise Hedef bir ALAN ADIDIR -> CNAME donulur (§7).
	IP net.IP `json:"-"`
}
```

**Kullanılmayan adres kaydederken düşer.** Panelde ayrı bir "adresleri
yönet" ekranı YOK — açılır listede yalnızca kayıtlı adresler ve
"+ yeni adres…" var. Silme ihtiyacı şöyle karşılanıyor: `POST` sırasında
hiçbir kuralın `HedefID`'siyle işaret etmediği girdi deftere yazılmaz.
Ölü adres birikmez, ekstra ekran da gerekmez.

> Yan etki, bilinerek kabul edildi: bir adres oluşturup hiçbir kurala
> bağlamadan kaydedersen kaybolur. Panel bunu açılır listenin yanındaki
> ipucunda söyler.

### 3.5 `Kural`, `Profil`

Aksiyon ağacın **dışında**. Sebep: RQB kendi ağacını bir bütün olarak
`query` / `onQueryChange` ile yönetir; düğüme kendi alanımızı enjekte
edersek grup taşıma/kopyalama sırasında düşebilir. `Kosul` alanı RQB'nin
ürettiği JSON'un birebir kopyasıdır ve panele aynen geri yüklenebilir.

```go
type Kural struct {
	// ID, KIMLIK. Uc isi var: (a) log satirinda "bunu hangi kural
	// engelledi" -- karar.Karar.KuralID tam bunun icin, (b) panelden
	// duzenleme/silme, (c) ileride kural -> zaman plani bagi.
	//
	// DIKKAT: ID ile SIRA farkli seylerdir. Sira = oncelik, kullanici
	// surukle-birakla degistirir ve dizi indeksi her surukleyiste
	// kayar. Kimlik indekse baglanirsa her yeniden siralamada bozulur.
	ID int `json:"id"`

	// Ad, insan icin. Logda ve panelde "Aksam sosyal medya" gorunur;
	// "kural #3" hicbir sey anlatmaz.
	Ad string `json:"ad"`

	// Aksiyon: Allow | Block | Yonlendir. Watch YOK (§0.1).
	Aksiyon string `json:"aksiyon"`

	// BlockBicimi, Aksiyon == Block iken ZORUNLU: "ZERO_IP"|"NXDOMAIN".
	// Diger aksiyonlarda bos.
	BlockBicimi string `json:"block_bicimi,omitempty"`

	// HedefID, Aksiyon == Yonlendir iken ZORUNLU. Profil.Yonlendirmeler
	// icindeki bir girdinin ID'si; yoksa yukleme/POST hatasi.
	HedefID int `json:"hedef_id,omitempty"`

	// Kosul, RQB agaci -- SAF. Icine hicbir sey eklenmedigi icin panele
	// aynen geri yuklenebilir.
	Kosul Dugum `json:"kosul"`
}

type Profil struct {
	Ad string `json:"ad"`

	// Adres defteri. Yalnizca kurallarin isaret ettigi girdiler
	// saklanir (§3.4).
	Yonlendirmeler []Yonlendirme `json:"yonlendirmeler"`

	// SIRALI: oncelik dizideki sira. Kullanici panelde surukle-birakla
	// belirler; ILK ESLESEN kazanir.
	Kurallar []Kural `json:"kurallar"`
}
```

**`VarsayilanAksiyon` alanı kaldırıldı.** İlk sürümde "ileride bir profili
beyaz-liste moduna çevirebilmek için" duruyordu. "Profil ayarları" ekranı
kalktığı için artık hiçbir yerden ayarlanamıyor; ayarlanamayan bir alanı
JSON'da tutmak, olmayan bir yeteneği varmış gibi göstermek olurdu.
Varsayılan `allow` **koda gömülü** ve §1'in ilkesi olarak duruyor.

### 3.6 Aksiyon sözcük dağarcığı — `kural` paketinde

```go
const (
	Allow     = "allow"
	Block     = "block"
	Yonlendir = "yonlendir"
)

// KayitAksiyonu, politika sozcugunu KAYIT etiketine cevirir.
// "yonlendir" kayitta karar.Deny olarak gorunur.
func KayitAksiyonu(a string) string
```

**Neden `internal/karar`'a yeni sabit EKLENMİYOR:** §8, o paketin git
geçmişinden **değiştirilmeden** geri gelmesini şart koşuyor — içindeki
uzun yorum CoreDNS mimarisine dair test edilmiş bir bulguyu belgeliyor ve
o dosyaya dokunmak onu riske atar. Politika sözcükleri `kural` paketinin
malı; `karar` sabitleri kayıt etiketleri.

Eşleme:

| `Kural.Aksiyon` | Kayda yazılan |
|---|---|
| `allow` | `karar.Allow` |
| `block` | `karar.Block` |
| `yonlendir` | `karar.Deny` |

`karar.Deny`'nin yönlendirmeyi temsil etmesi ilk sürümde de böyleydi:
*"deny bir kayıt etiketi, kullanıcı seçeneği değil."* O cümle aynen
geçerli.

`karar.Watch` sabiti duruyor ama **hiçbir kod yolu onu üretmiyor.**
`karar.Siddet()` de değişmeden kalıyor (yalnızca kapsam dışı CNAME
zinciri kontrolü için).

### 3.7 `QueryContext` — TEK tip

Bugün `sorgukaydi/context.go` içinde `queryContext` olarak var. Bu belge
onu dışa açıp **`internal/sorgubaglam`** paketine taşıyor.
**İkinci bir kopya tanımlanmaz.**

```go
type QueryContext struct {
	Domain         string // NORMALLESTIRILMIS: kucuk harf + SONDAKI NOKTA atilmis
	IstemciIP      net.IP
	IstemciIPMetni string // .String() SORGU BASINA BIR KEZ, yaprak basina degil
	Kategori       string
	Platform       string
	Simdi          time.Time // SORGU BASINA BIR KEZ (zaman yapragi icin)
}

// YeniQueryContext, ham qname'den normallestirilmis bir baglam kurar.
// NORMALLESTIRME BURADA yapilir -- CAGIRANDA DEGIL.
//
// NEDEN: request.Name() (CoreDNS) HER ZAMAN sonda nokta ile doner --
// "instagram.com." -- cunku DNS tel formati FQDN'dir (dogrulandi:
// coredns/request.Request.Name() -> strings.ToLower(dns.Name(...).String())).
// Sondaki nokta temizlenmezse qc.Domain=="instagram.com" karsilastirmasi
// ve strings.HasSuffix(qc.Domain, ".instagram.com") HICBIR ZAMAN eslesmez.
//
// Bu normalizasyon BUGUN sorgukaydi.go'da CAGIRANIN sorumlulugunda
// (qname := strings.TrimSuffix(state.Name(), ".")) -- dogru ama ORTUK:
// yeni bir cagiran bunu unutursa sessizce kirilir. YeniQueryContext
// kendi girdisini normallestirerek bu varsayimi ORTADAN KALDIRIR; kim
// cagirirsa cagirsin (ham state.Name() bile verilse) sonuc dogrudur.
func YeniQueryContext(qname string, istemciIP net.IP, kategori, platform string, simdi time.Time) QueryContext {
	domain := strings.ToLower(strings.TrimSuffix(qname, "."))
	return QueryContext{
		Domain:         domain,
		IstemciIP:      istemciIP,
		IstemciIPMetni: istemciIP.String(),
		Kategori:       kategori,
		Platform:       platform,
		Simdi:          simdi,
	}
}
```

**Paket neden ayrı:** `sorgukaydi` yazıyor, `kural` okuyor. Tip
`kural`'da olsaydı `sorgukaydi -> kural` bağımlılığı doğardı — kayıt
eklentisinin kural motoruna bağlanması yanlış yön. `internal/karar`'a da
konamaz (§8: değiştirilmeden geri gelir). İki yön simetrik oluyor:

```
internal/karar        karari YUKARI tasir   (kural yazar, sorgukaydi okur)
internal/sorgubaglam  olguyu ASAGI tasir    (sorgukaydi yazar, kural okur)
```

`IstemciIPMetni` ve `Simdi` bilerek önceden hesaplanıyor: `net.IP.String()`
ayırma yapar ve `time.Now()` her çağrıda yeni bir okuma demektir. Yaprak
başına çağrılsalardı sorgu başına maliyet yaprak sayısıyla çarpılırdı —
ve `Simdi` için daha kötüsü, aynı ağacın iki zaman yaprağı **farklı
anları** görebilirdi.

---

## 4. JSON → `Dugum` derlemesi

Yalnızca iki anda çalışır: CoreDNS açılışı ve panelden kural yazılması.

```go
func (d *Dugum) UnmarshalJSON(b []byte) error {
	// Tip ayrimi "rules" ANAHTARININ VARLIGINA gore. Ham baytlarda dizi
	// aramak (bytes.Contains) yanlis pozitif verir: degeri tam olarak
	// "rules" olan bir yaprak kural grup sanilirdi.
	var ham map[string]json.RawMessage
	if err := json.Unmarshal(b, &ham); err != nil {
		return err
	}

	if _, grupMu := ham["rules"]; grupMu {
		// grup dali: Combinator kucultulur, Cocuklar ozyinelemeli cozulur
		return nil
	}
	// yaprak dali: Deger kucultulur
	return nil
}
```

`UnmarshalJSON` **yalnızca biçimi** çözer. `Agi`, `Grubu` ve `Plan`
bağları ayrı bir adımda kurulur:

```go
// Bagla, agactaki yapraklarin dis baglarini cozer. Grup ve plan
// tablolari cagirandan gelir cunku UnmarshalJSON'a parametre
// gecirilemez -- json paketi imzayi belirliyor.
func (d *Dugum) Bagla(gruplar map[int]*Grup, planlar map[int]*ZamanPlani) error
```

**Neden iki adım:** `json.Unmarshal` çağrısına ek parametre geçirilemez;
`UnmarshalJSON`'un imzası sabittir. Grup ve plan tabloları dışarıdan
geldiği için bağlama ayrı bir geçişte yapılır. Yükleme sırası:

```
1. gruplar + zaman planlari okunur ve derlenir
2. profil JSON'u cozulur           -> Dugum agaci (bagsiz)
3. agac Bagla ile baglanir         -> Agi, Grubu, Plan dolar
4. yonlendirmeler cozulur          -> Yonlendirme.IP dolar
5. butun profil DOGRULANIR         -> hata varsa HICBIRI yuklenmez
6. atomic.Pointer takas edilir
```

Beş kural:

- **Bozuk CIDR HATA döndürür, yutulmaz.** Ayrıştırma açılışta olduğu için
  hata döndürmek bedava. `10.38.0.0/33` yazan kullanıcı yüklemede gürültülü
  bir hata alır; sessizce hiç eşleşmeyen bir kuralla kalmaz.
- **Bulunamayan grup/plan ID'si HATA döndürür.** Silinmiş bir gruba işaret
  eden bir kural sessizce "hiç eşleşmeyen" bir kurala dönüşmemeli.
- **`Operator` küçültülmez**, `Combinator` küçültülür. RQB operatörleri
  camelCase üretir (`beginsWith`, `doesNotContain`, `inCIDR`);
  karşılaştırma bu biçimde yapılır. Asimetri bilinçlidir.
- **`subdomainOf` için `Noktasiz`/`NoktaDeger` burada belirlenir**
  (§5.2.1): `d.Deger`'de `strings.ContainsRune(d.Deger, '.')` kontrolü
  yapılır. Nokta yoksa `Noktasiz = true` (`NoktaDeger` boş kalır); varsa
  `Noktasiz = false`, `NoktaDeger = "." + d.Deger`. Tek bir dallanma,
  yükleme anında; sıcak yolda tekrarlanmaz.
- **Adım 5 ya hep ya hiç.** Kısmen geçerli bir profil yüklenmez; eski
  profil yerinde kalır.

---

## 5. Değerlendirme

### 5.1 Ağaç yürütücüsü

```go
func (d *Dugum) Degerlendir(qc *sorgubaglam.QueryContext) bool
```

- Yaprak → `yapragiDegerlendir`
- Grup → çocuklar üzerinde kısa devre; `and`'de ilk `false`, `or`'da ilk
  `true` döngüyü kırar
- `Not` sonuca en sonda uygulanır
- **Boş grup → `false`.** Kural eşleşmez, engelleme olmaz. Fail-safe;
  "varsayılan: her şey izinli" ilkesiyle uyumlu.

Sıcak yolda **sıfır ayırma**: JSON ayrıştırma yok, `strings.ToLower` yok
(sabitler önceden küçültülmüş), `net.ParseCIDR` yok (ağ önceden
derlenmiş), `IP.String()` yok (sorgu başına bir kez hesaplanmış),
harita araması yok (grup/plan işaretçiye çözülmüş), `time.Parse` yok
(dakikalar `int`'e derlenmiş).

```go
func (d *Dugum) yapragiDegerlendir(qc *sorgubaglam.QueryContext) bool {
	switch d.Alan {

	case "domain":
		switch d.Operator {
		case "subdomainOf":
			// AKILLI HIBRIT ESLEME (§5.2.1). Noktasiz derleme aninda
			// (Bagla) belirlendi, sicak yolda yalnizca okunur.
			if d.Noktasiz {
				// Admin "instagram" yazdi (nokta YOK): genis kapsamli
				// kelime/marka kurali -- her yerde alt dize.
				return strings.Contains(qc.Domain, d.Deger)
			}
			// Admin "instagram.com" yazdi (nokta VAR): etiket sinirina
			// saygili FQDN modu.
			return qc.Domain == d.Deger || strings.HasSuffix(qc.Domain, d.NoktaDeger)
		case "=":              return qc.Domain == d.Deger
		case "!=":             return qc.Domain != d.Deger
		case "contains":       return strings.Contains(qc.Domain, d.Deger)
		case "doesNotContain": return !strings.Contains(qc.Domain, d.Deger)
		case "beginsWith":     return strings.HasPrefix(qc.Domain, d.Deger)
		case "endsWith":       return strings.HasSuffix(qc.Domain, d.Deger)
		}

	case "kategori":
		switch d.Operator {
		case "=":  return qc.Kategori == d.Deger
		case "!=": return qc.Kategori != d.Deger
		}

	case "platform":
		switch d.Operator {
		case "=":  return qc.Platform == d.Deger
		case "!=": return qc.Platform != d.Deger
		}

	case "istemci_ip":
		// HER IKI operator de (inCIDR VE "esittir") AYNI yoldan geciyor:
		// "esittir" ACILISTA /32 (IPv6 ise /128) bir aga derlenir (§5.2.1).
		// Tek kod yolu, ve IPv6 yazim farklari dogal olarak cozulur.
		if d.Agi == nil {
			return false
		}
		return d.Agi.Contains(qc.IstemciIP)

	case "grup":
		if d.Grubu == nil {
			return false
		}
		uye := d.Grubu.Icerir(qc.IstemciIP)
		if d.Operator == "!=" {
			return !uye
		}
		return uye // "="

	case "zaman":
		if d.Plan == nil {
			return false
		}
		icinde := d.Plan.Icerir(qc.Simdi)
		if d.Operator == "disinda" {
			return !icinde
		}
		return icinde // "icinde"
	}

	return false // taninmayan alan/operator -- yuklemede uyari verildi (§10)
}
```

### 5.2 Operatörler

| Operator | Alan | Davranış |
|---|---|---|
| `=` | domain, kategori, platform, istemci_ip, grup | tam eşitlik / üyelik |
| `!=` | aynısı | eşitsizlik / üye değil |
| `beginsWith` | domain | `strings.HasPrefix` |
| `endsWith` | domain | `strings.HasSuffix` |
| `contains` | domain | `strings.Contains` |
| `doesNotContain` | domain | `!strings.Contains` |
| `subdomainOf` | domain | noktalı değerde: kendisi **ve** alt alanları · noktasız değerde: her yerde alt dize (§5.2.1.1) |
| `inCIDR` | istemci_ip | `d.Agi.Contains(qc.IstemciIP)` |
| `icinde` | zaman | `d.Plan.Icerir(qc.Simdi)` |
| `disinda` | zaman | `!d.Plan.Icerir(qc.Simdi)` |

`grup` alanında `=` **üyelik** demektir (`d.Grubu.Icerir(qc.IstemciIP)`),
eşitlik değil. Kullanıcı açısından "istemci bu grupta mı" sorusunun
doğal yazılışı budur; ayrı bir `memberOf` operatörü aynı şeyi ikinci bir
kelimeyle söylemek olurdu.

**`subdomainOf` neden ayrı bir operatör (noktalı değer için):** alt alan
adlarını engellemenin doğru yolu `contains` değil. `contains "instagram"`
ifadesi `notinstagram.com`'u da yakalar; `subdomainOf "instagram.com"`
ise etiket sınırına saygı duyar. Bu ayrım yalnızca **noktalı** değer
girildiğinde geçerli — noktasız değerde `subdomainOf` bilerek
`contains`'e eşdeğer davranır (§5.2.1.1):

```
instagram.com        ✓        notinstagram.com     ✗
www.instagram.com    ✓        instagram.com.tr     ✗
i.instagram.com      ✓
```

Uygulama: `qc.Domain == deger || strings.HasSuffix(qc.Domain, "."+deger)`.
Baştaki nokta kontrolü tam olarak etiket sınırını koruyan şey. Projede bu
tuzağa daha önce girilmişti — `aca7ebf` commit'indeki *"notinstagram.com
yanlış eşleşmiyor"* testi bunun içindi.

> `"."+deger` birleştirmesi bir ayırma yapar. Sıfır ayırma hedefini
> korumak için bu önek **açılışta** hesaplanıp `Dugum`'da saklanır;
> `Deger`'in yanında `nokta Deger` biçiminde ikinci bir alan durur.

**Kapsam farkı — bu belgenin en çok karıştırılan noktası:**

| Alan | Neyi kapsar |
|---|---|
| `kategori` / `platform` | YALNIZCA katalogda kayıtlı alan adlarını |
| `domain` + `subdomainOf` | **her** alan adını, katalogda olmasa da |

`platform = instagram` kuralı katalogdaki instagram kayıtlarını yakalar
ama katalogda olmayan `instagram.fasr1-3.fna.fbcdn.net`'i yakalamaz.
İkisi birbirini tamamlar, biri diğerinin yerini tutmaz.

**`inCIDR` neden gerekli:** `beginsWith "10.38.0."` bir subnet değil.
`10.38.10.5` adresi `10.38.0.0/16` içindedir ama bu önekle eşleşmez;
`"10.3"` ise `10.30.x.x`'i de yakalar. Proje zaten CIDR kullanıyor —
`Corefile:6`, `view ozel_ag` bloğunda
`expr incidr(client_ip(), '10.38.0.0/24')`. IP eşleştirmesi dize öneki
değil, ağ üyeliği olmalı.

Tanınmayan operatör `false` döner (fail-safe) ama yükleme sırasında
**uyarı loglar** — sessiz kalmaz.

### 5.2.1 Alan adı — 7 operatörün somut davranışı

`qname = www.instagram.com` için:

| Panel etiketi | Değer | Sonuç | Not |
|---|---|---|---|
| bu alan adı ve alt alanları — **noktalı değer** | `instagram.com` | ✓ | `qname==deger` **veya** `.instagram.com` ile bitiyor |
| | `notinstagram.com` | ✗ | baştaki nokta etiket sınırını koruyor |
| bu alan adı ve alt alanları — **noktasız değer** | `instagram` | ✓ | `strings.Contains`; **etiket sınırı YOK, bilinçli** — aşağıya bkz |
| | `notinstagram.com` | ✓ | aynı sebep — bkz. "Akıllı Hibrit Eşleme" |
| eşittir (yalnızca bu ad) | `instagram.com` | ✗ | tam eşitlik; `www.` öneki var |
| | `www.instagram.com` | ✓ | |
| eşit değil | `instagram.com` | ✓ | |
| içeriyor — adın herhangi bir yerinde | `instagram` | ✓ | alt dize, tüm qname'de |
| içermiyor | `facebook` | ✓ | |
| ile başlıyor | `www.` | ✓ | |
| ile bitiyor | `.com` | ✓ | **etiket sınırı YOK** — `xinstagram.com` da `instagram.com` ile eşleşir |

> `ile bitiyor` ile `bu alan adı ve alt alanları` karıştırılmamalı:
> `ile bitiyor "instagram.com"` `notinstagram.com`'u da yakalar. Alt alan
> adlarını engellemek için her zaman **bu alan adı ve alt alanları**
> kullanılır. Panel bunu operatör seçilince ipucu olarak gösterir.

### 5.2.1.1 `subdomainOf` — Akıllı Hibrit Eşleme

`bu alan adı ve alt alanları` (`subdomainOf`), admin'in yazdığı değerde
**nokta olup olmadığına** göre derleme anında (`Bagla`, §4) iki farklı
moda dallanır:

| Admin'in yazdığı | Mod | Davranış |
|---|---|---|
| `instagram.com` (nokta VAR) | **FQDN modu** | etiket sınırına saygılı: `qc.Domain==deger` veya `.deger` ile bitiyor |
| `instagram` (nokta YOK) | **kelime/marka modu** | `strings.Contains(qc.Domain, deger)` — qname'in **herhangi bir yerinde** |

**Kelime modu bilinçli olarak `notinstagram.com`'u da yakalar.** Bu,
projenin `aca7ebf` commit'inde düzeltilen "etiket sınırı" tuzağının aynısı
— ama burada **istenen davranış**: admin uzantı yazmadan geniş bir marka
taraması istiyor, ve `instagram.com`, `l.instagram.com`,
`instagram.com.tr`, `notinstagram.com` hepsi "instagram" kelimesini
gerçekten içeriyor. Noktalı bir değer yazıldığında (`instagram.com`)
etiket sınırı **tam olarak eskisi gibi korunur** — geniş tarama yalnızca
admin bilerek uzantısız bir kelime yazdığında devreye girer.

**Panel ipucu**, operatör seçilince gösterilir: *"Alan adı yazarsanız
(`instagram.com`), yalnızca bu ad ve alt alanları engellenir. Yalnızca
kelime yazarsanız (`instagram`), bu kelimenin geçtiği TÜM alan adları —
uzantısı ne olursa olsun — engellenir."* Bu bir hata mesajı değil,
davranışı **açıklayan** bir bilgi notu; `POST` hiçbir değeri bu operatör
için reddetmez (yalnızca genel "boş olamaz" kuralı geçerli, §12.2).

**0-alloc korunuyor:** nokta kontrolü (`strings.ContainsRune`) yalnızca
`Bagla`'da, yükleme anında bir kez çalışır; sıcak yolda `d.Noktasiz`
zaten hesaplanmış bir `bool` olarak okunur, hiçbir arama tekrarlanmaz.

### 5.2.2 Kategori / Platform — `!=` tuzağı

Katalogda olmayan bir alan adı için `qc.Kategori`/`qc.Platform` **boş
dizgi**'dir (§0.4). `kategori != sosyal_medya` koşulu bu durumda
**doğru** olur:

| Sorgu | Katalogda | `kategori = sosyal_medya` | `kategori != sosyal_medya` |
|---|---|---|---|
| `i.instagram.com` | `sosyal_medya` | ✓ | ✗ |
| `g.whatsapp.net` | `mesajlasma` | ✗ | ✓ |
| `star.c10r.facebook.com` | **yok** → `""` | ✗ | **✓** |

Son satır ciddi: *"sosyal medya olmayan her şeyi engelle"* diye
yazılmış bir `!=` kuralı, katalogda hiç kaydı olmayan **tüm interneti**
kapsar. Teknik olarak doğru (`"" != "sosyal_medya"`), kullanıcının
kastı değil.

**Önlem:** panel `eşit değil` seçilince kategori/platform için uyarı
gösterir — *"Bu koşul, katalogda kaydı olmayan alan adlarını da
yakalar. Tek başına kullanma; bir `eşittir` ya da `alan adı`
koşuluyla birlikte kullan."* §11'e bu davranışın açık bir testi
girer; "düzeltilecek bir hata" sanılıp değiştirilmemesi için.

### 5.2.3 İstemci IP — operatöre göre değer biçimi

Panelde iki operatör, İKİ FARKLI değer biçimi:

| Operatör | Değer biçimi | Yer tutucu | Doğrulama | Açılışta derlenen ağ |
|---|---|---|---|---|
| şu ağda (`inCIDR`) | CIDR | `örn. 10.38.0.0/24` | `net.ParseCIDR` | yazıldığı gibi |
| eşittir (`=`) | düz IP adresi | `örn. 10.38.0.14` | `net.ParseIP` | `/32` (IPv6: `/128`) olarak sarılır |

İkisi de §5.1'deki AYNI kod yolundan geçer (`d.Agi.Contains`) — `=`
yalnızca en dar ağı temsil eden bir CIDR'dir.

**Panel davranışı:** operatör değişince yer tutucu VE değer birlikte
güncellenir. `şu ağda` iken `10.38.0.0/24` yazılıyken kullanıcı
`eşittir`e geçerse **değer temizlenir** — dönüştürülmez. Gerekçe:
`10.38.0.0/24`'ü sessizce `10.38.0.0`'a çevirmek kullanıcının
yazmadığı bir değeri kabul ettirmek olurdu; boş kutu + yeni yer
tutucu kullanıcıya doğru biçimi açıkça gösterir. Bu kural yalnızca
`istemci_ip` için değil, **operatör bir alanı değiştirdiğinde eski
değer o yeni operatörle anlamsızsa** genel olarak uygulanır (aşağıya
bkz., "geçersiz değerle Tamam'a basılamaz" §12.1).

### 5.3 Çoklu değer: VEYA grubu, özel operatör değil

*"platform instagram VEYA twitter"* ihtiyacı RQB'nin **kendi VEYA
grubuyla** karşılanır. `in` / `notIn` gibi çoklu değerli bir operatör
**eklenmiyor**: RQB'nin doğal kullanımı bu, ve her değerin kendi satırı
olması panelde ne olduğunu tek bakışta okunur kılıyor.

```
┌ [VE ▾] ─────────────────────────────────────┐
│  [Grup  ▾][eşittir ▾][misafir          ]    │
│  [Zaman ▾][içinde  ▾][Ders saatleri    ]    │
│  ┌ [VEYA ▾] ──────────────────────────────┐ │
│  │ [Platform ▾][eşittir ▾][instagram]     │ │
│  │ [Platform ▾][eşittir ▾][twitter  ]     │ │
│  └────────────────────────────────────────┘ │
└─────────────────────────────────────────────┘
```

### 5.4 Uçtan uca örnek (gerçek katalog verisiyle)

Mevcut ortam: tek cihaz `10.38.0.14`, katalogda 60 kayıt
(`sosyal_medya`/`instagram`, `mesajlasma`/`whatsapp`, `video`/`youtube` …).

Hedef politika: *"Telefonumda sosyal medya engellensin — ama Instagram
serbest kalsın."*

> **İstisna örneği neden WhatsApp DEĞİL:** katalogda WhatsApp
> `mesajlasma` kategorisinde (`g.whatsapp.net` →
> `{"kategori":"mesajlasma","platform":"whatsapp"}`), `sosyal_medya`
> değil. "Sosyal medyayı engelle" kuralı WhatsApp'a **zaten
> dokunmuyor** — istisnaya gerek yok. Gerçek istisna için aynı kategori
> içinden bir platform seçmek gerekiyor; Instagram gerçekten
> `sosyal_medya`.

İstisna **Yöntem A** ile kuruluyor: üstte `allow` kuralı, altta `block`.
İlk eşleşen kazandığı için `allow` eşleşirse alttaki hiç denenmez.

```json
{
  "ad": "varsayilan",
  "yonlendirmeler": [],
  "kurallar": [
    {
      "id": 1,
      "ad": "Instagram serbest",
      "aksiyon": "allow",
      "kosul": {
        "combinator": "and",
        "rules": [
          { "field": "istemci_ip", "operator": "inCIDR", "value": "10.38.0.0/24" },
          { "field": "platform",   "operator": "=",      "value": "instagram" }
        ]
      }
    },
    {
      "id": 2,
      "ad": "Telefonda sosyal medya",
      "aksiyon": "block",
      "block_bicimi": "ZERO_IP",
      "kosul": {
        "combinator": "and",
        "rules": [
          { "field": "istemci_ip", "operator": "inCIDR", "value": "10.38.0.0/24" },
          { "field": "kategori",   "operator": "=",      "value": "sosyal_medya" }
        ]
      }
    }
  ]
}
```

Dört sorgunun izi:

| Sorgu | Katalog | Kural 1 (allow) | Kural 2 (block) | Sonuç |
|---|---|---|---|---|
| `i.instagram.com` A | `sosyal_medya`/`instagram` | **eşleşti** | denenmez | `allow` → forward |
| `gcp.api.snapchat.com` A | `sosyal_medya`/`snapchat` | platform ✗ | **eşleşti** | `block` → `0.0.0.0` |
| `gcp.api.snapchat.com` **HTTPS** | `sosyal_medya`/`snapchat` | ✗ | eşleşti | `block` → **boş NOERROR** |
| `g.whatsapp.net` A | `mesajlasma`/`whatsapp` | platform ✗ | kategori ✗ | `allow` (varsayılan) |

Birinci satır "ilk eşleşen kazanır"ın tüm değeri: Instagram hem
`allow` kuralına hem `block` kuralına uyuyor, sıra kararı veriyor.
İki kural yer değiştirse Instagram engellenirdi.

Üçüncü satır ayrı bir kritik nokta: canlı akışta `HTTPS` tipi sorgular
gerçekten var ve bunlara `0.0.0.0` içeren bir A kaydı dönmek bozuk
yanıttır (§7).

**Alternatif (Yöntem B):** tek `block` kuralına
`{"field":"platform","operator":"!=","value":"instagram"}` yaprağı
eklemek de aynı sonucu verir. Çalışır ama tercih edilmez: istisna
panelde bir satır olarak görünmez, ve beş istisna beş ayrı `!=` yaprağı
demektir — Yöntem A'da tek bir `allow` kuralı yeter.

Katalogda **olmayan** bir alan adı (ör. `star.c10r.facebook.com`,
canlı akışta var ama katalogda yok) `kategori` boş gelir, kural
eşleşmez, `allow` olur. Kategori bazlı politikanın kapsamı katalogun
kapsamı kadardır — katalog büyüdükçe politika da genişler.

---

## 6. Öncelik

**İLK EŞLEŞEN kazanır.** `Profil.Kurallar` sıralı. Eşleşen ilk kuralın
aksiyonu alınır ve **döngüden çıkılır** — sonraki kurallar hiç denenmez.

Bu, `allow`'u **terminal bir aksiyon** yapar: yalnızca "varsayılan"
değil, üstte duran bir `allow` kuralı alttaki `block`'u gölgeler. İstisna
deseni (§5.4, Yöntem A) tamamen buna dayanıyor.

Sırayı kullanıcı panelde sürükle-bırakla belirler; sıra
`Profil.Kurallar` dizisinin indeksidir, ayrı bir alan değil.

Üç aksiyonun üçü de terminaldir. §0.1'de kaldırılan `watch`, terminal
olmasına rağmen hiçbir şey yapmadığı için tehlikeliydi; geriye kalan üç
aksiyonun her biri gözle görülür bir sonuç üretir.

---

## 7. Engelleme yanıtı

```go
// engelTTL, uretilen her yanitin (pozitif VE negatif) TTL'i. Pi-hole 2 sn
// (agresif) kullanir, kamu cozumleyicileri 300 kullanir; 60 "kurali
// kaldirdim, bir dakika icinde acildi" ile makul yuk arasinda duruyor.
// Ileride Corefile ayari olabilir, bugun sabit.
const engelTTL = 60

// hedef nil  -> bicim uygulanir ("ZERO_IP" | "NXDOMAIN")
// hedef !nil -> yonlendirme; bicim YOK SAYILIR
func EngellemeYaniti(req *dns.Msg, bicim string, hedef *Yonlendirme) *dns.Msg
```

**`kural`, `cache`'in ÜSTÜNDE olduğu için** (§2) ürettiğimiz yanıtlar
CoreDNS'in kendi önbelleğine hiç girmiyor — kural değişikliği sunucu
tarafında **anında** etkili. Tek gecikme kaynağı istemcinin **kendi**
DNS önbelleği, onu da `engelTTL` sınırlıyor.

**EDNS0 yansıtılır.** İstemci `OPT` kaydıyla sorguysa yanıt da `OPT`
taşımalı; yoksa bazı çözümleyiciler yanıtı bozuk sayıp TCP'ye düşer ve
tekrar dener — gereksiz tur.

**SOA kaydı negatif yanıtlarda ZORUNLU.** NXDOMAIN ve boş NOERROR
yanıtlarında `Ns` alanına bir SOA konmazsa istemcinin negatif
önbellekleme için hiçbir yönergesi olmaz (RFC 2308); bazı çözümleyiciler
bunu bozuk yanıt sayıp gereksiz yere tekrar sorar. `Minttl` alanı
`engelTTL` ile aynı tutulur — asıl iş bu alanda.

**Tam gövde:**

```go
func EngellemeYaniti(req *dns.Msg, bicim string, hedef *Yonlendirme) *dns.Msg {
	m := new(dns.Msg)
	m.SetReply(req)
	m.Authoritative = true
	m.RecursionAvailable = true // sunucu baska yerde zaten recursive calisiyor

	// EDNS0 OPT kaydi eklenir (UDP boyutu + istemcinin DO biti). DO'yu
	// burada sabitlemenin bir etkisi YOK: CoreDNS'in sunucu sarmalayicisi
	// (request.ScrubWriter -> Request.SizeAndDo) OPT kaydini KENDI
	// mantigiyla yeniden isler ve istemcinin ASIL DO istegini HER ZAMAN
	// geri YUKLER -- telde CLIENT'IN ISTEDIGI DO cikar (inceleme bulgusu
	// 1b-3; eski "DO bilerek yansitilmaz" notu bu yuzden KALDIRILDI).
	// Bu ZARARSIZDIR: DNSSEC imzalamiyoruz (§7.2), yanitta RRSIG YOK --
	// DO=1 geri gelmesi "dogrulanmis yanit" iddiasi degil, sadece
	// "istemci DO istedi" bayragi.
	if opt := req.IsEdns0(); opt != nil {
		m.SetEdns0(opt.UDPSize(), opt.Do())
	}

	q := req.Question[0] // q.Name HAM wire-format, sonda nokta VAR -- qc.Domain DEGIL

	// --- YONLENDIRME: hedef bir ALAN ADI ise CNAME, sorgu tipinden BAGIMSIZ
	if hedef != nil && hedef.IP == nil {
		m.Answer = []dns.RR{&dns.CNAME{
			Hdr:    dns.RR_Header{Name: q.Name, Rrtype: dns.TypeCNAME, Class: dns.ClassINET, Ttl: engelTTL},
			Target: dns.Fqdn(hedef.Hedef),
		}}
		return m
	}

	// --- NXDOMAIN
	if hedef == nil && bicim == "NXDOMAIN" {
		m.Rcode = dns.RcodeNameError
		m.Ns = []dns.RR{soaKaydi(q.Name)}
		return m
	}

	// --- ZERO_IP ya da YONLENDIRME(IP): SORGU TIPI DALLANMASI
	switch q.Qtype {
	case dns.TypeA:
		ip := net.IPv4zero
		if hedef != nil {
			v4 := hedef.IP.To4()
			if v4 == nil {
				break // hedef IPv6 ama A soruldu -> bos NOERROR
			}
			ip = v4
		}
		m.Answer = []dns.RR{&dns.A{
			Hdr: dns.RR_Header{Name: q.Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: engelTTL},
			A:   ip,
		}}

	case dns.TypeAAAA:
		ip := net.IPv6zero
		if hedef != nil {
			if hedef.IP.To4() != nil {
				break // hedef IPv4 ama AAAA soruldu -> bos NOERROR
			}
			ip = hedef.IP
		}
		m.Answer = []dns.RR{&dns.AAAA{
			Hdr:  dns.RR_Header{Name: q.Name, Rrtype: dns.TypeAAAA, Class: dns.ClassINET, Ttl: engelTTL},
			AAAA: ip,
		}}

	// default: HTTPS/SVCB/MX/TXT ve digerleri -- Answer BOS kalir, asagida SOA eklenir
	}

	if len(m.Answer) == 0 {
		m.Ns = []dns.RR{soaKaydi(q.Name)}
	}
	return m
}

// soaKaydi, RFC 2308 uyumlu negatif-onbellekleme SOA'si. Minttl asil is
// yapan alan -- istemciye "bu negatif yaniti en fazla bu kadar sure
// onbellekle" der.
func soaKaydi(zone string) *dns.SOA {
	return &dns.SOA{
		Hdr:     dns.RR_Header{Name: zone, Rrtype: dns.TypeSOA, Class: dns.ClassINET, Ttl: engelTTL},
		Ns:      "ns1.yerel.",
		Mbox:    "hostmaster.yerel.",
		Serial:  1,
		Refresh: 7200,
		Retry:   3600,
		Expire:  1209600,
		Minttl:  engelTTL,
	}
}
```

`zone` parametresi `q.Name` (yukarıdan) — HAM wire-format, sonda nokta
VAR. `qc.Domain` (kural eşleştirme için normalleştirilmiş, §3.7) burada
KULLANILMAZ; yanıt yazma katmanı her zaman `req *dns.Msg`'in kendi
alanlarından çalışır.

**Sorgu tipi dallanması HER yolu sarar.** Yönlendirme hedefi yalnızca
"hangi IP" sorusunu değiştirir, "hangi kayıt tipi" sorusunu değiştirmez.
Yönlendirme dalında da AAAA'ya AAAA, HTTPS/SVCB/MX/TXT'ye boş NOERROR
dönülür. Canlı akışta bol `HTTPS` tipi sorgu var; hepsine A kaydı dönmek
bozuk yanıt üretir. Bu, taslak sürümlerde **iki kez kaçırıldı**:
`ZERO_IP` dalında doğru yapılıp yönlendirme dalında atlanması kolay.

| Durum | A | AAAA | HTTPS / SVCB / MX / TXT |
|---|---|---|---|
| `ZERO_IP` | `0.0.0.0` | `::` | boş NOERROR |
| `NXDOMAIN` | `RcodeNameError` | `RcodeNameError` | `RcodeNameError` |
| hedef = IPv4 | hedef | boş NOERROR | boş NOERROR |
| hedef = IPv6 | boş NOERROR | hedef | boş NOERROR |
| hedef = alan adı | **CNAME** | **CNAME** | **CNAME** |

**Hedef ALAN ADI ise kural farklı:** CNAME tek bir kayıttır ve sorgu
tipinden bağımsız döner; A/AAAA ayrımı yapılmaz. Çözümleme istemciye
bırakılır — Corefile'daki `intersys.local` yönlendirmesinin karşılığı
budur.

**Hedefin IP mi alan adı mı olduğu YÜKLEME anında belirlenir**
(`Yonlendirme.IP`), sorgu yolunda değil.

`Authoritative = true` bilinçli: yetkili olmadığımız bir ad için teknik
olarak doğru değil, ama sinkhole'larda yaygın kabul (Pi-hole da yapar).

> `YonlendirmeHedefi boşsa NXDOMAIN'e düş` kuralı **artık gerekmiyor**:
> hedef bir adres defteri girdisidir ve boş hedefli bir girdi yükleme
> doğrulamasından geçemez (§10). Bozuk paket riski kaynağında kesildi.

### 7.1 Biçimlere göre istemci deneyimi — panelde hangisi seçilirse ne olur

| Biçim | İstemci ne yaşar | Bilinen sınır |
|---|---|---|
| `ZERO_IP` | Anında bağlantı reddi (RST); tarayıcı saniyeler içinde hata gösterir | Kullanıcı *neden* engellendiğini anlamaz, sıradan ağ hatası gibi görünür |
| `NXDOMAIN` | "Böyle bir ad yok"; uygulama denemeyi bırakır | **Bazı istemciler NXDOMAIN'de yedek DNS'e geçer** — cihazda ikincil DNS varsa engel atlanabilir. `ZERO_IP` bunu tetiklemez |
| Yönlendir → IP | İstemci o IP'ye bağlanır; orada bir "engellendi" sayfası olabilir | **HTTPS'te sertifika uyarısı çıkar** — sunucunun elinde `instagram.com` için geçerli sertifika yoktur, tarayıcı güzel bir sayfa yerine kırmızı güvenlik uyarısı gösterir. Düz HTTP'de ve istemcilere özel kök sertifika kurulan ortamlarda sorunsuz |
| Yönlendir → alan adı | CNAME döner, istemci hedefi kendi tekrar sorar (Corefile'daki `intersys.local` bloğu çözer) | Fazladan bir sorgu turu; sertifika sorunu aynen geçerli |

### 7.2 DNSSEC — bilinen ve kaçınılmaz sınır

`DO` biti ile doğrulama isteyen bir istemci, uydurduğumuz yanıt için
imza bulamaz ve **SERVFAIL** alır. Bu tüm DNS sinkhole'larının ortak
sınırı (Pi-hole, AdGuard, NextDNS hepsinde aynı) — engellemek zaten
"yalan söylemek" demek, doğrulanabilir bir yalan üretilemez. Yanıtta
`AD` biti **hiçbir zaman** set edilmez; doğrulanmış olduğu iddia
edilmez. Çözüm yok, kapsam dışı.

---

## 8. `internal/karar` ve kayıt yolu

Paket git geçmişinden **değiştirilmeden** geri gelir
(`git restore internal/karar/` yeterli — dosyalar çalışma ağacından
silinmiş ama HEAD'de duruyor). İçindeki uzun yorum, `context.WithValue`
dışındaki yolların neden çalışmadığını test ederek belgeliyor: CoreDNS
her hop'ta `w`'yi kendi `pluginWriter`'ıyla sarmalar ve gömülü arayüz
alanı taşıdığı için tür doğrulaması her zaman başarısız olur. Bu CoreDNS
mimarisinin kısıtıdır, yeniden çözülmeye çalışılmamalı.

`Watch` ve `Siddet()` dokunulmadan kalır; §0.1 ve §3.6'da açıklandığı
gibi `Watch`'u üreten bir kod yolu yoktur.

### 8.1 `sorgukaydi` değişiklikleri

1. **`rec.Rcode` düzeltmesi.** Bugün `Sonuc` alanı `NextOrFailure`'ın
   döndürdüğü `rcode`'dan geliyor. Kendi yanıtını yazan bir eklenti
   CoreDNS geleneğince `dns.RcodeSuccess` döner — yani `kural` NXDOMAIN
   yazdığında log **"NOERROR"** derdi. Doğrusu `rec.Rcode`;
   `dnstest.Recorder` bu alanı `WriteMsg`'de zaten dolduruyor.
2. **`*Karar` taşıyıcısı** `NextOrFailure`'dan ÖNCE ctx'e konur.
3. **`QueryContext` kurulumu `NextOrFailure`'dan ÖNCEye alınır.** Bugün
   sonra çalışıyor. Yeni Redis araması EKLENMİYOR — aynı arama sadece
   daha erken yapılıyor. Gecikme etkisi §0.4'te.
4. `QueryContext` `internal/sorgubaglam`'a taşınır; `sorgukaydi/context.go`
   silinir.
5. Kayıt satırına `karar` alanı eklenir (`redis.CanliKayit`; panelin
   "Karar" sütunu bugün `-` basıyor).

### 8.2 OpenObserve — asenkron kalıcı arşiv

**Doğrulanmış mevcut durum:** OpenObserve bugün yalnızca **altyapı**
olarak var — `tools/openobserve-baslat.ps1` Docker kapsayıcısını
(`openobserve/openobserve:v0.92.2`) ayağa kaldırıyor, `openobserve.env`
kök kullanıcı kimliğini tutuyor. **Go tarafında SIFIR entegrasyon** —
`grep -r openobserve --include=*.go` boş dönüyor. Bu bölüm o boşluğu
dolduruyor.

**`dns:canli` (Redis LIST) ile ÇAKIŞMIYOR, YERİNİ ALMIYOR.** Redis LIST
panelin "Canlı akış" sekmesinin kaynağı — dönen bir pencere,
`canliKapasite=5000` ile sınırlı, kalıcı değil. OpenObserve **paralel**
ikinci bir hedef: uzun vadeli, sorgulanabilir arşiv. Aynı kayıt iki yere
yazılır; biri kısa ömürlü gösterge, diğeri kalıcı log.

```go
// internal/arsiv/arsiv.go
//
// Neden AYRI paket, sorgukaydi/openobserve.go DEGIL: internal/karar ve
// internal/sorgubaglam ile AYNI ilke -- tek sorumluluklu, dar arayuzlu
// paketler. sorgukaydi zaten iki is yapiyor (kayit uret + Redis canli
// yaz); ucuncu bir sorumluluk (HTTP toplu gonderim, arka plan goroutine
// yasam dongusu) onu sismirirdi.

// Yazici, DNS kayitlarini UZUN VADELI arsive tasir. sorgukaydi bunu
// redis.CanliYazici ile AYNI CAGRI BICIMINDE kullanir -- farkli hedef,
// ayni desen.
//
// KaydiYaz HIC BLOKLAMAZ: kuyruk doluysa kayit SESSIZCE DUSURULUR.
// DNS sicak yolu arsivin yavasligindan/kapaliligindan ETKILENMEMELI --
// redis.KaydiYaz'in fail-open ilkesiyle AYNI (bkz. redisdepo.go).
type Yazici interface {
	KaydiYaz(kayit redis.CanliKayit)
}

type OpenObserveYazici struct {
	kuyruk        chan redis.CanliKayit
	istemci       *http.Client // SERT zaman asimi -- gonder() sonsuza
	                           // kadar bloklarsa toplu isleme goroutine'i
	                           // de durur, kuyruk dolar, YENI kayitlar
	                           // dusmeye baslar
	url, akim     string
	kullanici, parola string

	dusurulenSayisi atomic.Uint64 // gozlemlenebilirlik: /metrics'e eklenebilir
}

// Yeni, kuyruk (10.000 kapasite) + arka plan toplu-gonderim
// goroutine'ini baslatir.
func Yeni(url, akim, kullanici, parola string) *OpenObserveYazici

func (y *OpenObserveYazici) KaydiYaz(kayit redis.CanliKayit) {
	select {
	case y.kuyruk <- kayit:
	default:
		y.dusurulenSayisi.Add(1) // kuyruk DOLU -- DNS yolu bloklanamaz
	}
}
```

**Toplu gönderim döngüsü** — iki tetikleyici, hangisi önce gelirse:

```go
const (
	azamiToplu   = 500
	azamiBekleme = 1 * time.Second
)

func (y *OpenObserveYazici) calistir() {
	toplu := make([]redis.CanliKayit, 0, azamiToplu)
	tik := time.NewTicker(azamiBekleme)
	defer tik.Stop()

	for {
		select {
		case k := <-y.kuyruk:
			toplu = append(toplu, k)
			if len(toplu) >= azamiToplu {
				y.gonder(toplu)
				toplu = toplu[:0]
			}
		case <-tik.C:
			if len(toplu) > 0 {
				y.gonder(toplu)
				toplu = toplu[:0]
			}
		}
	}
}
```

**Kimlik bilgileri Corefile'a GİRMEZ, `openobserve.env`'den okunur.**
Doğrulandı: `.gitignore` `openobserve.env`'i (satır 40) ve `geoip.env`'i
(satır 48) **AYNI** kuralla dışlıyor — *"ASLA commit edilmemeli"* notuyla.
`Corefile` ise git'e **takip ediliyor**. Bu ikisi aynı dosyaya karışırsa
parola commit edilebilirdi. Bölüştürme:

| Bilgi | Kaynak | Gerekçe |
|---|---|---|
| URL, akım (stream) adı | `Corefile` (`sorgukaydi { openobserve <url> <akim> }`) | sır değil, `redis <adres>` alt direktifiyle AYNI desen |
| Kullanıcı, parola | `openobserve.env` (basit `ANAHTAR=DEGER` ayrıştırıcı, ~10 satır) | sır; zaten oradan başka bir amaçla (kapsayıcı kurulumu) okunuyor |

**Fail-open, kaybı belgelenmiş:**

| Durum | Davranış |
|---|---|
| Kuyruk dolu (10.000) | yeni kayıt SESSİZCE düşer, DNS yolu bloklanmaz |
| `gonder()` (HTTP POST) başarısız/zaman aşımı | O TOPLU İŞ kaybolur — yeniden kuyruğa KONMAZ; retry yok |
| **Kısmi red** (HTTP `200` ama gövdede `failed > 0`) | reddedilen satır sayısı AYNI düşen sayaca (`Dusurulen`) eklenir; OpenObserve'un "error" alanındaki NEDEN (örn. "Too old data, retention period is 30 days") aynı-neden-tekrarında dakikada bir, neden DEĞİŞİNCE hemen loglanır (Görev 6/11 incelemesi — eskiden `failed` SAYISI okunup metin atılıyordu) |
| CoreDNS kapanırken kuyrukta bekleyen kayıtlar | **kaybolur** — düzgün kapanışta boşaltma (drain) YOK |

Dördü de bilinçli: canlı akış zaten kayıplı (`canliKapasite` sınırı), ve
DNS sunucusunun kapanış sırasını bir log arşivine bağlamak riski
kazancından fazla. `redis.KaydiYaz`'ın "hata/zaman aşımı sessizce
yutulur" ilkesiyle birebir aynı aile.

**Kayıt biçimi TEKRARLANMIYOR:** OpenObserve'a giden ve Redis LIST'e
giden aynı `redis.CanliKayit` tipi — ikinci bir DTO tanımlanmıyor
(§3.7'nin "tek tip" ilkesiyle aynı disiplin).

**DÜZELTME (Görev 6/11 incelemesi):** Yukarıdaki not eskiden "Doğrulanmamış,
uygulamada teyit edilecek: OpenObserve'un tam alım (ingest) uç noktası
ve gövde biçimi ... varsayılan olarak alınmıştır" diyordu. Artık
DOĞRULANDI: `internal/arsiv/arsiv.go`, çalışan `v0.92.2` kapsayıcısına
karşı `/api/<org>/<akim>/_json` ucunu Basic Auth ile toplu JSON dizisi
olarak kullanıyor; alım yanıtının `{"code":200,"status":[{"failed":N,
"error":"..."}]}` biçimi de (yukarıdaki kısmi red satırı) gerçek
kapsayıcıya karşı doğrulandı.

---

## 9. Depolama

```
dns_veritabani       (Redis Hash)    alan adı → {kategori, platform}   -- MEVCUT, degismiyor
dns:katalog:surum    (Redis String)  sayac, her HSET'te INCR           -- YENI (§0.4)
dns:profiller        (Redis Hash)    profil adı → JSON
dns:gruplar          (Redis Hash)    grup id    → JSON
dns:zaman_planlari   (Redis Hash)    plan id    → JSON
```

### 9.0 Katalog önbelleği — paket yerleşimi

§0.4'teki `Katalog` tipi **`redis` paketinde** yaşar, `kural`'da değil:
katalog `sorgukaydi`'nin `QueryContext.Kategori`/`Platform` alanlarını
doldurmak için kullanılır (§3.7), kural ağacı değerlendirmesinden ÖNCE
ve ondan BAĞIMSIZ. `redis` paketi zaten `Kayit`, `KatalogAnahtari`,
`TumKatalog()`'un sahibi; RAM önbelleği de aynı paketin doğal uzantısı.

```go
// redis/katalogram.go

// KatalogOnbellek, redis.Istemci arayuzunu RAM'den karsilar. Var olan
// cagiranlar (sorgubaglam.YeniQueryContext) HICBIR SEY DEGISTIRMEZ --
// yalnizca setup.go'da hangi implementasyonun enjekte edildigi degisir.
//
// aktif, §0.4'teki Katalog TIPINE isaret eder (duz map'e degil) --
// boylece Ara() algoritmasi TEK yerde (Katalog.Ara, §0.4) yasar,
// burada TEKRARLANMAZ. Ikisi ayni paketin (redis) ici oldugu icin
// Katalog'un ic alanlari (m map[string]Kayit) paket-nitelikli
// ONEK OLMADAN kullanilir.
type KatalogOnbellek struct {
	aktif  atomic.Pointer[Katalog]
	kaynak *Client // HGETALL + HSET icin

	// surumOkunan, son gorulen dns:katalog:surum. IKI AYRI goroutine
	// tarafindan dokunulur -- Yaz (HTTP istek goroutine'i, coklu) ve
	// Nabiz (tek ticker goroutine'i) -- bu yuzden atomic.Uint64. Duz
	// uint64 olsaydi go test -race bunu YARIS olarak isaretlerdi.
	surumOkunan atomic.Uint64
}

var _ Istemci = (*KatalogOnbellek)(nil) // Ara(ctx, alanAdi) (Kayit, bool)

// Ara, ctx'i YOK SAYAR -- RAM okumasi zaman asimina hic ihtiyac duymaz.
// TEK YAPTIGI ISI: aktif Katalog'a delege etmek. Algoritmanin kendisi
// (ata yurusu) Katalog.Ara'da, §0.4'te -- burada TEKRARLANMAZ.
func (k *KatalogOnbellek) Ara(ctx context.Context, alanAdi string) (Kayit, bool) {
	kat := k.aktif.Load()
	if kat == nil {
		return Kayit{}, false
	}
	return kat.Ara(alanAdi)
}

// Yaz, write-through sirasini uygular (§0.4): once Redis HSET (ayni
// zamanda dns:katalog:surum'u ATOMIK INCR eder), basarili olursa yeni
// harita kurulup atomik takas edilir VE surumOkunan yerel olarak da
// guncellenir -- boylece bir sonraki Nabiz() tik'i bu yazmayi "degisiklik
// var" sanip GEREKSIZ bir HGETALL daha yapmaz. Redis basarisiz olursa
// RAM'e ve surumOkunan'a HIC dokunulmaz.
func (k *KatalogOnbellek) Yaz(ctx context.Context, alanAdi string, kayit Kayit) error

// Nabiz, 30 saniyede bir cagrilir (setup.go'da baslatilan bir ticker
// ile): dns:katalog:surum'u okur, surumOkunan ile ayniysa hicbir sey
// yapmaz; farkliysa HGETALL + yeniden kurma + takas + surumOkunan guncelle.
func (k *KatalogOnbellek) Nabiz(ctx context.Context)
```

`sorgukaydi/setup.go` bugün `redis.Yeni(adres)` (`*Client`) enjekte
ediyor; değişiklik `redis.YeniKatalogOnbellek(adres)` (`*KatalogOnbellek`)
enjekte etmesi — `Istemci` arayüzü aynı kaldığı için `SorguKaydi` struct'ı
ve `sorgubaglam.YeniQueryContext` (§3.7) **değişmiyor**.

---

Erişim projenin mevcut deseniyle, **dar arayüzler** arkasından
(`redis/redisdepo.go`'daki `Istemci`, `CanliYazici`, `KatalogListeleyici`
gibi). Arayüzler `kural` paketinde tanımlanır — tüketicinin tarafında,
Go'nun alışkanlığı budur:

```go
// Depo, politikanin HAM JSON'unu tasir. Tipler (Profil, Grup,
// ZamanPlani) DEGIL: bkz. asagidaki "neden ham bayt".
type Depo interface {
	ProfilJSON(ctx context.Context, ad string) ([]byte, bool)
	ProfilJSONYaz(ctx context.Context, ad string, veri []byte) error

	GrupJSONlari(ctx context.Context) ([][]byte, bool)
	GrupJSONlariYaz(ctx context.Context, veri [][]byte) error

	ZamanPlaniJSONlari(ctx context.Context) ([][]byte, bool)
	ZamanPlaniJSONlariniYaz(ctx context.Context, veri [][]byte) error
}
```

**Neden ham bayt, tip değil — IMPORT DÖNGÜSÜ:** `kural` paketi Corefile
ayrıştırırken bir Redis istemcisi kuruyor, yani `kural → redis`. Arayüz
`Profil` gibi tipler taşısaydı `redis.Client`'ın onları tanıması
gerekirdi, yani `redis → kural`. Döngü. Ham JSON sınırı bu bağı tamamen
kesiyor: `redis` paketi politikanın *şeklini* hiç bilmiyor, yalnızca
baytları saklıyor. Ayrıştırma ve derleme zaten tek bir yerde olmalı
(§4) — orası `kural`.

Bu aynı zamanda `redis` paketinin bugünkü karakterini koruyor: orada
`Kayit` ve `CanliKayit` gibi **kendi** DTO'ları var, başka paketin
alan modeli yok.

**Grup ve plan neden profilin İÇİNDE değil:** ikisi de kendi panel
ekranından yönetiliyor ve kurallardan bağımsız yaşıyor. Profilin içine
gömülseydi, "Gruplar" sekmesindeki bir kaydetme bütün kural listesini de
yeniden yazmak zorunda kalırdı — iki ekranın birbirinin değişikliğini
ezmesi için açık davet.

**Neden Redis, SQLite değil:** kural ağacı ilişkisel değil, bir JSON
belgesi — SQLite'a konsa da `TEXT` sütununda blob olarak dururdu, join ya
da indeks işe yaramazdı. Redis zaten bağımlılık, panel zaten ona bağlı, ve
kural değişince CoreDNS yeniden başlamadan devreye girer.

**SQLite'a geçiş tetikleyicisi:** "Kullanıcılar" sekmesi (roller + denetim
kaydı) gerçekten yazıldığında. O noktada veri gerçekten ilişkiseldir ve
`modernc.org/sqlite` (saf Go, cgo YOK — CI'ı kırmaz) savunulabilir olur.
Arayüzler sayesinde geçiş üst katmanı etkilemez.

> İlk sürümde tetikleyici "Filtre atama VEYA Kullanıcılar" idi. **"Filtre
> atama" sekmesi kaldırıldığı için** (§12.1) geriye yalnızca
> "Kullanıcılar" kaldı.

Geldiğinde SQLite'ın görevi **yapılandırmanın kalıcı ve ilişkisel kaydı**
olmaktır — sorgu yolunda okunan hiçbir şey ona girmez:

| Katman | Yeri | Sorgu yolunda okunur mu |
|---|---|---|
| Derlenmiş ağaçlar, profil, gruplar, planlar | **RAM** | evet — tek okunan |
| Alan adı kataloğu | **Redis** | evet (bkz. §0.4) |
| Canlı akış | **Redis LIST** | hayır (yazılır) |
| Profil/grup/plan kalıcı kopya | Redis → *SQLite* | **hayır** |
| Kullanıcılar, roller, denetim kaydı | *SQLite* | hayır |

### 9.1 SQLite geldiğinde — hedef şema

Bugünkü Redis JSON'unun sorunsuz taşınabilmesi için hedef şema şimdiden
sabitleniyor. **Kural koşulu burada da JSON sütunudur** — ağaç ilişkisel
değildir, `Dugum` yine aynı `UnmarshalJSON` ile derlenir.

```sql
CREATE TABLE profiller (
    id INTEGER PRIMARY KEY,
    ad TEXT NOT NULL UNIQUE
);

CREATE TABLE yonlendirmeler (
    id        INTEGER PRIMARY KEY,
    profil_id INTEGER NOT NULL REFERENCES profiller(id) ON DELETE CASCADE,
    ad        TEXT NOT NULL,
    hedef     TEXT NOT NULL      -- IP ADRESI ya da ALAN ADI
);

CREATE TABLE kurallar (
    id           INTEGER PRIMARY KEY,
    profil_id    INTEGER NOT NULL REFERENCES profiller(id) ON DELETE CASCADE,
    sira         INTEGER NOT NULL,  -- oncelik; Redis'te dizi indeksiydi
    ad           TEXT NOT NULL,
    aksiyon      TEXT NOT NULL,     -- allow | block | yonlendir
    block_bicimi TEXT,              -- aksiyon='block' iken dolu
    hedef_id     INTEGER REFERENCES yonlendirmeler(id),
    kosul_json   TEXT NOT NULL,     -- SAF RQB agaci, blob
    UNIQUE (profil_id, sira)
);

CREATE TABLE gruplar (
    id INTEGER PRIMARY KEY,
    ad TEXT NOT NULL UNIQUE
);

CREATE TABLE grup_uyeleri (
    grup_id INTEGER NOT NULL REFERENCES gruplar(id) ON DELETE CASCADE,
    uye     TEXT NOT NULL      -- IP ya da CIDR
);

CREATE TABLE zaman_planlari (
    id        INTEGER PRIMARY KEY,
    ad        TEXT NOT NULL UNIQUE,
    tur       TEXT NOT NULL,   -- tekil | birlesik
    gunler    TEXT,            -- tekil: "pzt,sal,car"
    baslangic TEXT,            -- tekil: "08:30"
    bitis     TEXT             -- tekil: "16:00"
);

CREATE TABLE zaman_plani_uyeleri (
    plan_id INTEGER NOT NULL REFERENCES zaman_planlari(id) ON DELETE CASCADE,
    uye_id  INTEGER NOT NULL REFERENCES zaman_planlari(id)
);
-- kullanicilar, roller, denetim_kaydi: ayni desen, o sekme yazilirken.
```

Taşıma sırasında dikkat: Redis'te sıra **dizi indeksiydi**, SQLite'ta
açık bir `sira` sütunu olur. `Kural` struct'ına `Sira` alanı eklemek
gerekmez — depo katmanı `ORDER BY sira` ile okuyup dilimi doğru sırada
döndürür.

### 9.2 Sıcak takas — eşzamanlılık

**CoreDNS her sorguyu ayrı goroutine'de işler.** Panel kural
güncellediğinde RAM'deki ağaç değişecek; okuma sürerken yazmak veri
yarışıdır (`go test -race` yakalar).

**DÜZELTME (Görev 11 incelemesi):** Bu altbölüm ilk yazıldığında ayrı
bir `Politika{Profil, Gruplar, Planlar}` sarmalayıcısının TEK bir
`atomic.Pointer`'da birlikte takas edileceği varsayılıyordu. Gerçek
kodda (`kural/politika.go`) böyle bir sarmalayıcı YOK — işaretçi
doğrudan `*Profil`:

```go
// kural/politika.go
var aktifProfil atomic.Pointer[Profil]

func Aktif() *Profil   // sicak yol, kilitsiz
func Takas(p *Profil)  // panel POST'undan / acilis yuklemesinden sonra
```

**Üç şeyin TEK pakette birlikte takas edilmesi GEREKMEDİ**, çünkü grup/
plan çözümlemesi **takastan ÖNCE, derleme sırasında** oluyor:
`profiliDerle` → `Dugum.baglaIle` her `grup`/`zaman` yaprağının
`Grubu *Grup`/`Plan *ZamanPlani` alanını O ANDA, verilen `gruplar`/
`planlar` tablolarından çözüp ağaca GÖMÜYOR (`kural/dugum.go`). Takas
anında elde tek, TAMAMEN kendine yeterli bir `*Profil` ağacı var —
içindeki her yaprak zaten ihtiyaç duyduğu `Grup`/`ZamanPlani`
nesnesine doğrudan bakıyor. Bu yüzden profili ayrı takas etmek "eski
ağacı yeni grup tablosuyla görme" riskini hiç doğurmuyor: ağaç ve
baktığı grup/plan nesneleri zaten AYNI derleme çağrısında, aynı anda
üretiliyor.

- Okuyucular (sorgu yolu) `Load()` ile kilitsiz okur — **hiç bloklanmaz**
- Yazıcı (panel/açılış yüklemesi) yeni profili TAMAMEN (grup/plan
  çözümlemesi dahil) derler, sonra tek bir `Store()` ile işaretçiyi
  takas eder

Derlenmiş profil takastan sonra **salt-okunur** kabul edilir; yerinde
değiştirilmez. Güncelleme her zaman "yenisini derle, işaretçiyi takas et"
biçimindedir.

**Tutucu `kural` paketinde, paket düzeyinde.** Bu bir global durumdur ve
bilerek kabul edildi: tek profil var (§13) ve `webpanel` ona yazmak
zorunda. Çoklu profil geldiğinde tutucu bir kurucuya taşınır.

---

## 10. Hata davranışı — fail-open

> Bu bölüm tespit edilmiş hataların listesi DEĞİL; "bir şey ters giderse
> sistem ne yapsın" **politikasıdır**.

> **DÜZELTME (Görev 11 incelemesi):** Koddaki `spec S12.2` yorumları
> (`kural/dogrula.go`, `kural/dugum.go`) bu tabloyu kastediyor — doğrulama
> kataloğu belgenin ilk taslağında §12.2 numarasını taşıyordu, yeniden
> düzenlemede bu bölüme (§10) taşındı ama yorumlardaki numara
> güncellenmedi. Tam bir numara denetimi bu görevin kapsamı dışında;
> okuyucu "§12.2" gören bir kod yorumuyla karşılaşırsa BURASI kastedilir.

| Durum | Davranış (= karar) |
|---|---|
| Redis erişilemez (katalog) | `kategori`/`platform` boş kalır; kural diğer alanlardan değerlendirilir |
| Redis erişilemez (politika, açılış) | politika yok → her şey `allow` |
| Redis erişilemez (`GET`/`POST` `/api/kurallar`, `/api/gruplar`, `/api/zamanplanlari`) | `503` + genel hata metni; panel düzenleme ekranını GÖSTERMEZ (bulgu Ö2'nin arayüz tarafı, Görev 7/9) |
| Profil/grup/plan JSON bozuk | açılışta HATA loglanır, o politika yüklenmez, eskisi kalır |
| Tanınmayan aksiyon | yükleme hatası (sessiz `allow`'a düşmez) |
| `block` ama `block_bicimi` boş/geçersiz | yükleme hatası |
| `yonlendir` ama `hedef_id` deftere uymuyor | yükleme hatası |
| `Yonlendirme.Hedef` ne IP ne geçerli alan adı | yükleme hatası |
| `Yonlendirme.Hedef` loopback/unspecified IP (`127.0.0.1`, `0.0.0.0`, `::1`, `::`) | yükleme hatası — "yönlendirme" değil "engelleme" demek, `block` kullanılmalı (Görev 1) |
| Tekrarlanan yönlendirme ID'si / tekrarlanan kural ID'si | yükleme hatası (Görev 1) |
| Bozuk CIDR (yaprak ya da grup üyesi) | yükleme hatası |
| Bulunamayan grup/plan ID'si | yükleme hatası |
| Cihaz grubu sıfır üyeli | yükleme hatası (Görev 2) |
| Birleşik planın üyesi birleşik | yükleme hatası |
| Geçersiz saat (`"25:00"`) ya da gün adı | yükleme hatası |
| Hiçbir günü seçilmemiş (`gunler` boş) tekil zaman planı | **yükleme hatası DEĞİL** — kabul edilir, sorgu anında HER ZAMAN `false` (Görev 2 kararı — spec S11); panel bu planı kullanan kuralda uyarı gösterir (Görev 9) |
| `domain` yaprağı `subdomainOf`/`=`/`!=` operatörüyle `*` ya da `.` ile BAŞLAYAN bir değer taşıyor | yükleme hatası — `contains`/`beginsWith`/`endsWith` bu kısıtlamaya tabi değil (Görev 2) |
| Tanınmayan alan (`field`) | yükleme hatası — eskiden yalnızca uyarı basılıp kural sessizce hiç eşleşmeyen bir kurala dönüşüyordu (Görev 2) |
| Tanınmayan operatör | `false` + yüklemede uyarı |
| Boş alt grup (ağaçta, KÖK DEĞİL) | yükleme hatası — yarım bir ağaç bir `NOT` altında sessizce `true`'ya dönebilirdi (Görev 2) |
| Boş KÖK grup (kurala henüz koşul eklenmemiş) | yükleme hatası DEĞİL — `false` (hiçbir sorguyla eşleşmez); panel bu kuralda uyarı gösterir (Görev 9) |

İlke: **yükleme anında gürültülü, sorgu anında sessiz.** Yapılandırma
hataları kullanıcıya anında görünür; çalışma anında hiçbir hata DNS
çözümlemesini durdurmaz.

Aksiyon ile operatör arasındaki asimetri bilinçli: tanınmayan bir
**aksiyon** sessizce `allow`'a düşerse engelleme hiç çalışmaz ve kimse
fark etmez — bu yüzden yükleme hatası. Tanınmayan bir **operatör** ise
yalnızca o yaprağı `false` yapar, en kötü ihtimalle kural eşleşmez;
fail-safe olduğu için uyarı yeterli.

---

## 11. Test stratejisi

**Birim — `Dugum.UnmarshalJSON` + `Bagla`**
- iç içe grup (VE içinde VEYA)
- boş grup `{"combinator":"and","rules":[]}` → grup olarak tanınır
- değeri tam olarak `"rules"` olan yaprak → yaprak olarak tanınır
- `not: true` round-trip
- bozuk CIDR → hata döner
- bulunamayan grup/plan ID'si → hata döner
- `Deger` küçültülmüş, `Operator` küçültülmemiş

**Birim — `Degerlendir`**
- VE/VEYA × kısa devre × `Not` dört kombinasyon
- her operatör
- `inCIDR`: `10.38.10.5` ∈ `10.38.0.0/16`, **ve** `beginsWith "10.38.0."`
  ile eşleşmediğini gösteren karşıt test
- **`subdomainOf` — noktalı (FQDN modu)**: değer `instagram.com` iken
  `api.instagram.com` ✓, `notinstagram.com` ✗ — etiket sınırının
  korunduğunu gösteren karşıt test
- **`subdomainOf` — noktasız (kelime modu, §5.2.1.1)**: değer `instagram`
  iken `api.instagram.com` ✓, `instagram.com.tr` ✓, `notinstagram.com`
  ✓ — bu üçü de KASITLI, iki modun FARKLI davrandığını gösteren
  karşılaştırmalı test
- boş grup → `false`

**Birim — `Grup.Icerir`**
- tek IP üyesi, CIDR üyesi, ikisi karışık
- IPv6 üye
- **`istemci_ip` + `eşittir`**: `net.ParseIP` (16 bayt, v4-in-v6) +
  `net.CIDRMask(32,32)` (4 bayt) kombinasyonu doğru eşleşiyor —
  `net.IPNet.Contains` bunu içeride `.To4()` ile kendi normalleştiriyor,
  ekstra dönüşüm gerekmiyor (dış inceleme sırasında panic/hatalı sonuç
  iddia edildi, empirik test bunu çürüttü; bu test o kanıt)

**Birim — `ZamanPlani.Icerir`** *(en yoğun test edilen yer)*
- gün içi aralık: sınırlar dahil/hariç (`08:00` ✓, `16:00` ✗)
- **gece yarısını aşan aralık** `22:00–06:00`:
  - Cuma 23:00 ✓ (akşam yarısı)
  - **Cumartesi 02:00 ✓** (Cuma diliminin sabah yarısı — §3.3'ün asıl vakası)
  - Cumartesi 07:00 ✗
  - Cumartesi 23:00 ✗ *(plan yalnızca Cuma başlangıçlı ise)*
- **bitiş tam gece yarısı `22:00–00:00`** (dış inceleme sonrası eklendi,
  bkz. altındaki not): Cuma 23:59 ✓, **Cumartesi 00:00 ✗**, Cumartesi
  00:01 ✗ — ertesi güne SIZMAMALI. Algoritma `bitis=0` iken `dün
  maskede && m<0` dalının hiçbir zaman tetiklenmemesiyle bunu doğal
  olarak sağlıyor; 1440'a normalize etmeye GEREK YOK — bu test o
  iddianın karşıt kanıtı olarak duruyor
- birleşik plan = üyelerinin birleşimi
- hiçbir günü seçilmemiş plan → her zaman `false`

**Benchmark — `go test -bench . -benchmem`**
- `Degerlendir` **0 allocs/op**. Bu sayı tasarımın ispatı: JSON
  ayrıştırma, `ToLower`, `ParseCIDR`, `IP.String()` veya harita araması
  sıcak yola sızarsa burada görünür.
- Altı alanlı, iç içe gruplu gerçekçi bir ağaç üzerinde ölçülür.

**Yük testi — §0.4'ün 10k qps hedefini doğrular**
- N eşzamanlı sorgu altında uçtan uca gecikme, `Katalog.Ara` RAM'den
  (§0.4) beslenirken. Hedef: 10.000 qps'de darboğaz `kural`/`redis`
  katmanı değil, UDP soketi/`forward` olmalı.
- Ayrı bir benchmark: `Katalog.Ara` **0 allocs/op**, 100 → 100.000 kayıt
  arasında adım sayısının (etiket derinliği) kayıt sayısından bağımsız
  kaldığını gösterir.
- `KatalogOnbellek.Nabiz` yeniden kurma süresi 100k kayıtta ölçülür;
  sorgu yolunu bloklamadığı (ayrı goroutine, atomik takas) `go test -race`
  ile doğrulanır.

**Birim/entegrasyon — `Otomat` nokta simgesi (yalnızca ayrı bir dilimde gerekirse)**
- `domainmatch/otomat.go` geri getirilirse: alfabe 38'den 39 simgeye
  çıkarılıp `.` kendi kovasına ayrılmalı, yoksa `a_b` metni `a.b` ile
  yanlışlıkla eşleşir (§0.5'in son notu). Bugün Dilim 1-4'ün hiçbirinde
  bu paket kullanılmadığı için (§13) bu test yalnızca `Otomat` gerçekten
  getirildiğinde eklenir.

**Birim — `EngellemeYaniti`**
- A / AAAA / HTTPS / MX × (`ZERO_IP`, `NXDOMAIN`, IPv4 hedef, IPv6 hedef,
  alan adı hedefi)
- **yönlendirme + AAAA sorgusu → A kaydı DEĞİL** (taslakta iki kez
  kaçırılan hata)
- alan adı hedefi → CNAME (sorgu tipinden bağımsız)
- üretilen mesaj `dns.Msg.Pack()` ile paketlenebiliyor

**Eklenti — `kural.ServeDNS`**
- `block` → aşağı GEÇMEZ, yanıt yazılır
- `allow` → `NextOrFailure` çağrılır
- `yonlendir` iken kayda yazılan aksiyon `karar.Deny` oluyor
- `*Karar` doğru dolduruluyor (`KuralID` dahil)

**`sorgukaydi`**
- alt eklenti NXDOMAIN yazıp `RcodeSuccess` döndüğünde log `NXDOMAIN`
  yazıyor (`rec.Rcode` düzeltmesinin regresyon testi)

**HTTP — `/api/kurallar`, `/api/gruplar`, `/api/zamanplanlari`**
- `POST` doğrulama tablosunun (§10'daki güncel katalog, bkz. "DÜZELTME"
  notu) her satırı → yükleme hatası sınıfındakiler `400`, depo
  okuma/yazma hatası sınıfındakiler `503`
- geçersiz gövde hiçbir şey yazmıyor (Redis'e de, RAM'e de)
- kullanılmayan yönlendirme adresi kaydedilmiyor (§3.4)
- **DÜZELTME (Görev 7/11 incelemesi):** "Redis kapalıyken `GET` →
  `200` + boş" eski ifadesi YANLIŞTI/eksikti — bu yalnızca "Redis
  erişilebilir ama kayıt yok" (`varMi=false, err=nil`) durumu için
  doğru. **Redis'e erişilemezse** (`err != nil`, bağlantı/zaman aşımı)
  `GET` → `503` döner; ikisi eskiden AYNI "boş" gövdeyi dönüyordu, bu da
  Redis geçici çökmüşken panelden yapılan bir kaydın KAYITLI VERİYİ
  SİLMESİNE yol açabiliyordu (bulgu Ö2). İki durumu ayırt eden test:
  `okuHatasi` ile sahte depo → `503`; `varMi=false` ile sahte depo →
  `200` + boş.

**Eşzamanlılık — `go test -race`**
- N goroutine sürekli `Degerlendir` çağırırken paralel olarak politika
  takas edilir; yarış dedektörü temiz kalmalı (§9.2)

**Uçtan uca**
- Redis'e profil yaz → CoreDNS başlat → miekg/dns sondasıyla engellenen
  ve izinli alan adını sorgula → yanıt + kayıt satırı doğrula
- **`nslookup -port=` KULLANILMAZ**: yerel doğrulamada yalancı
  "No response" veriyor, miekg/dns sondası kullanılır

---

## 12. Kalan iş — dört dilim, ÖNCE ARAYÜZ

Uygulama dört dilime bölündü. **Veri modelinin tamamı bu belgede şimdi
sabitleniyor** (sonraki dilimler öncekini bozmasın diye) ama kodlama
sırayla ilerliyor ve her dilim sonunda durulup gösteriliyor.

### 12.0 İki farklı eksen: KAPSAM önceliği ≠ YAPIM sırası

Bunlar karıştırılmamalı, ikisi de gerekçeli ama farklı sorulara cevap
veriyor:

**Kapsam önceliği** — nihai üründe ne olmazsa olmaz:

| Öncelik | İçerik |
|---|---|
| **1 — çekirdek** | kural yazma/sıralama, akıllı `subdomainOf`, üç aksiyon (izin ver/engelle/yönlendir), RAM katalog, atomik takas, OpenObserve kalıcı log |
| **2 — görsel** | react-querybuilder ile iç içe VE/VEYA ağacı |
| **3 — ertelendi** | Gruplar, Zaman planları, SQLite (kullanıcı/rol sistemi gelene kadar) |

**Yapım sırası** — hangisi önce kodlanır. Bu belge boyunca RQB'nin
davranışı defalarca tartışılıp değişti (§0.2, §0.6, panel mekaniği) —
projenin en yüksek belirsizlikli parçası burası. Backend'i önce yazıp
UI'ı sonradan ona uydurmak, UI her değiştiğinde backend'i de
sarsıntıya sokardı. Bu yüzden **yapım sırası tersine çevrildi: önce
arayüz, sonra motor.**

```
Dilim 1 (Arayüz)     RQB + kural satırı + /api/kurallar (webpanel,
                     HAFİF doğrulama) — kural KAYDEDİLİR ama henüz
                     HİÇBİR DNS sorgusunu ETKİLEMEZ
                        │
Dilim 2 (Motor)      internal/karar + sorgubaglam + redis/katalog* +
                     kural/ paketi — Dilim 1'in yazdığı kurallar
                     GERÇEKTEN engellemeye başlar, AŞAMA AŞAMA
                     miekg/dns sondasıyla doğrulanır
                        │
Dilim 3 (OpenObserve)  internal/arsiv (§8.2) — sorgukaydi'ye enjekte edilir
                        │
Dilim 4 (ertelendi)   Gruplar + Zaman planları sekmeleri ve motor tarafı
```

**Dilim 1'in `/api/kurallar`'ı `kural/` paketine BAĞIMLI DEĞİL.**
`webpanel` zaten `ServeDNS` içermeyen, DNS zincirine katılmayan ayrı
bir eklenti (bkz. dosya başı yorumu); ham profil JSON'unu Redis'e
okuyup yazmak için `kural/dugum.go`'nun (henüz yok) derleme mantığına
ihtiyaç duymaz. Dilim 1'de `POST` yalnızca **hafif** doğrulama yapar:
JSON biçimi, bilinen aksiyon/operatör/alan sözcükleri, boş olmayan
değerler. §12.2'nin **geri kalanı** (CIDR ayrıştırma, `Dugum.Bagla`,
grup/zaman ID varlığı) `kural/` paketiyle birlikte Dilim 2'de gelir —
Dilim 1'de geçerli bir kural her zaman geçerli kalır, yalnızca hatalı
girdiler için doğrulama Dilim 2'de sıkılaşır.

### 12.1 Dilim 1 — arayüz (react-querybuilder + kural yazma)

**Bu dilimde `kural/` paketi YOK, `internal/karar` YOK, `internal/sorgubaglam`
YOK.** Yalnızca `webpanel` (var olan, DNS zincirine katılmayan eklenti)
ve `ui/` değişir. Kural kaydedilir, Redis'e gerçekten yazılır — ama
henüz hiçbir DNS sorgusunu etkilemez (bkz. §12.0).

```bash
npm --prefix ui install react-querybuilder @react-querybuilder/dnd @dnd-kit/core
```

**react-querybuilder entegrasyonu:**

- `KuralKutusu.jsx` **silinir**. Modalin tek katkısı düz koşul listesiydi;
  ad ve aksiyon zaten liste satırında düzenleniyor.
  Bu, o dosyadaki *"boş satır eklemek kullanıcıyı yarım bir kuralla baş
  başa bırakırdı"* gerekçesini **bilinçli olarak tersine çeviriyor** — o
  gerekçe koşul düzenlenemezken geçerliydi. Yeni davranış: "+ Yeni kural"
  satırı doğrudan ekler, **açık** gelir, ad alanına odaklanır.
- `KosulOzeti` (salt-okunur) yerini RQB'ye bırakır; `.kosul-yuvasi`
  düzenlenebilir olur.
- **Davranış RQB'nin kendisi**, özel operatör eklenmez (§5.3).
  `showNotToggle` açık (`Dugum.Not` motorda zaten var).
- **`fields` dizisi bu dilimde DÖRT alan**: `domain`, `istemci_ip`,
  `kategori`, `platform`. `grup`/`zaman` **eklenmez** — motor tarafı
  Dilim 4'e kadar yok, erken eklemek panelde çalışmayan bir seçenek
  gösterirdi.
- **Görünüm panele uydurulur:** RQB'nin yapısal CSS'i alınır, renk /
  kenarlık / tipografi `style.css` değişkenlerinden gelir. Etiketler
  Türkçe; operatör **kimlikleri** bugünkü `OPERATORLER` sabitinden birebir
  taşınır.
- Kaydedilen JSON'da RQB `id`'leri **yok**:
  `formatQuery(q, 'json_without_ids')`. Go bilinmeyen anahtarları yok
  sayardı ama gövde küçülüyor ve diff gürültüsü olmuyor; RQB geri
  yüklerken id'leri kendi üretiyor.

**Panel tarafı — kural listesi ve satır mekaniği:**

- `ORNEK_KURALLAR` sabiti silinir; liste `GET`'ten gelir, boş olabilir
- Aksiyon listesi: `izin ver` / `engelle` / `yönlendir` (`izle` **yok**, §0.1)
- **"Profil ayarları" bölümü silinir**
- **"Filtre atama" sekmesi silinir**: yaptığı iş (kategori → filtre
  eşlemesi) kural ağacının `kategori` alanının bir alt kümesi. Onunla
  birlikte `preset-kutu` diyalogu ve `atama-*` stilleri de gider.

**HTTP tarafı — HAFİF doğrulama (§12.0'da gerekçesi):**

`webpanel/api.go`'daki closure-factory desenine (`handleSorgular` gibi)
`/api/kurallar`: `GET` ham profil JSON'unu Redis'ten döner (yoksa boş
profil), `POST` YALNIZCA şunu doğrular — JSON biçimi geçerli,
`aksiyon`/`field`/`operator` bilinen sözcüklerden, hiçbir yaprak değeri
boş değil — sonra doğrudan `dns:profiller`'a yazar. **CIDR ayrıştırma,
grup/zaman ID kontrolü, `Dugum.Bagla` derlemesi YOK** — bunlar `kural/`
paketiyle birlikte Dilim 2'de gelir (§12.2). RAM'e atomik takas da bu
dilimde YOK, çünkü okuyacak bir motor yok.

**Kaydetme/silme akışı — somut:**

```
Açılış        GET /api/kurallar      → profil Redis'ten gelir (bos da olabilir)
Sil           taslaktan cikar        → "kaydedilmemiş değişiklik var"
Ekle/Düzenle  taslagi guncelle       → "kaydedilmemiş değişiklik var"
Sürükle       sirayi degistir        → "kaydedilmemiş değişiklik var"
Kaydet        POST /api/kurallar     → HAFIF dogrulama → Redis'e yaz
Geri al       GET'ten geleni geri yukle
```

- **`POST` profilin TAMAMINI değiştirir** — ayrı bir "sil" ucu yok.
  1 numaralı kural silinip kaydedilirse Redis'te yalnızca kalan kurallar
  durur; sıra da böylece korunur (dizi indeksinden gelir, §3.5).
- **Bu dilimde doğrulama HAFİF** (yukarı bkz.); tam "ya hepsi ya hiçbiri"
  derleme kontrolü (§12.2) Dilim 2'de `kural/` paketiyle gelir.
- **Kaydettiğin an DNS'i ETKİLEMEZ** — okuyacak motor henüz yok
  (§12.0). Redis'e gerçekten yazılır, panelden tekrar `GET` ile
  doğrulanabilir; "gerçekten engelliyor mu" sorusu Dilim 2'nin konusu.
- `gonderilecekJSON` önizleme bölümü kalkar — artık gerçek `POST` gövdesi.

**Aksiyon seçildiğinde ikinci kutu:**

```
engelle    → [0.0.0.0 döndür ▾ / NXDOMAIN ▾]                      (Kural.BlockBicimi)
yönlendir  → [Uyarı sayfası ▾ / Boş sunucu ▾ / + yeni adres…]      (Kural.HedefID)
izin ver   → (ikinci kutu yok)
```

`yönlendir` seçilince açılan adres defteri dropdown'u, `+ yeni adres…`
seçilince **modal AÇMADAN** aynı satırda iki alana dönüşür (Ad + Hedef)
ve `Ekle`/`Vazgeç` mini düğmeleriyle kapanır. `Ekle` taslağa yeni bir
`Yonlendirme` ekler ve onu o kural için seçili yapar — henüz Redis'e
gitmez, `Kaydet`'e kadar taslakta durur. Varolan bir kuralı
düzenlerken dropdown mevcut `HedefID`'yi önceden seçili gösterir.
**Ayrı bir "adresleri yönet" ekranı yok**: `Kaydet` sırasında hiçbir
kuralın işaret etmediği adres gövdeye hiç girmez (§3.4) — dropdown'un
altında bunu söyleyen bir ipucu durur.

**Operatör değişince değer davranışı — genel kural:** bir yaprakta
operatör değişip eski değer yeni operatörle biçimsel olarak geçersiz
kalıyorsa (örn. `istemci_ip`'te `10.38.0.0/24` iken `eşittir`e geçmek,
§5.2.3), **değer temizlenir, dönüştürülmez**. Kullanıcının yazmadığı bir
değeri sessizce kabul ettirmemek için. `alan adı` alanında operatör
değişince değerin sıfırlanması zaten bugünkü davranış (`KuralKutusu.jsx`
`alanDegistir`); aynı ilke tüm alanlara genelleniyor.

**Kategori/Platform `eşit değil` uyarısı** (§5.2.2): operatör `!=`
seçilince kutunun altında *"Bu koşul, katalogda kaydı olmayan alan
adlarını da yakalar…"* ipucu belirir. Engelleyici değil, yalnızca uyarı —
`POST` bunu reddetmez.

**"Tamam" yalnızca geçerli değerlerle etkin:** her yaprağın değeri boş
olamaz (mevcut davranış); `istemci_ip` için CIDR/IP biçimi anlık
doğrulanır (`net.ParseCIDR`/`net.ParseIP`, istemci tarafında JS
karşılığıyla), geçersizken buton devre dışı kalır. Sunucu tarafı
doğrulama (§12.2) bunun ATLANAMAZ hâli.

### 12.2 Dilim 2 — motor (gerçek engelleme burada başlıyor)

Dilim 1'in yazdığı kurallar bu dilimden itibaren **gerçekten** DNS
sorgularını engelliyor. Adımlar, engelleme miekg/dns sondasıyla
doğrulanarak **AŞAMA AŞAMA** ilerler (§11'in "Uçtan uca" testi).

**Go tarafı**

1. `git restore internal/karar/` — paket değiştirilmeden geri gelir
2. `internal/sorgubaglam` — `QueryContext` + `YeniQueryContext` (§3.7);
   `sorgukaydi/context.go` buraya taşınır ve silinir
3. `sorgukaydi` — §8.1'in beş maddesi
4. `redis/katalog.go` + `redis/katalogram.go` — `Katalog`, `YeniKatalog`,
   `KatalogOnbellek` (§0.4, §9.0)
5. `kural/` paketi:
   - `dugum.go` — `Dugum`, `UnmarshalJSON`, `Bagla`, `Degerlendir`
   - `politika.go` — `Politika`, `atomic.Pointer`, `Aktif`, `Takas`
   - `yanit.go` — `EngellemeYaniti`
   - `kural.go` — `ServeDNS`
   - `setup.go` — `plugin.Register`, Corefile ayrıştırma
6. `main.go` — `"cache": {"sorgukaydi", "kural", "webpanel"}`
7. `Corefile` ve `Corefile.test` — `kural` direktifi
8. Açılışta Redis'ten politika → RAM

**`webpanel/api.go`'nun `/api/kurallar` `POST`'u DERİNLEŞİR:** Dilim
1'in hafif kontrolü yerini tam doğrulamaya bırakır (aşağıdaki tablo),
ve başarılı yazmadan sonra **RAM'e atomik takas** eklenir — Dilim
1'de yalnızca Redis'e yazan `POST`, artık `kural.Takas`'ı da çağırır.
Dilim 1'de geçerli olan bir kural burada da geçerli kalır; yalnızca
önceden reddedilmeyen bazı hatalı girdiler (bozuk CIDR, var olmayan
grup/zaman ID'si) artık `400` almaya başlar.

#### `POST` doğrulaması — tam liste

Derleme başarısızsa **hiçbir şey yazılmaz** — ne Redis'e ne RAM'e.

| Kontrol | Başarısızsa |
|---|---|
| `aksiyon` ∈ `{allow, block, yonlendir}` | `400` |
| `block` iken `block_bicimi` ∈ `{ZERO_IP, NXDOMAIN}` | `400` |
| `yonlendir` iken `hedef_id` deftede var | `400` |
| `Yonlendirme.Hedef` geçerli IP ya da alan adı | `400` |
| `field` ∈ altı alandan biri (`domain` `istemci_ip` `kategori` `platform` `grup` `zaman`) | `400` |
| `istemci_ip` + `inCIDR` değeri geçerli CIDR | `400` |
| `istemci_ip` + `=` değeri geçerli IP (CIDR DEĞİL) | `400` |
| `grup`/`zaman` değeri var olan bir ID | `400` |
| boş yaprak değeri (hiçbir alan/operatör için) | `400` — `subdomainOf` dahil, ama nokta ZORUNLU DEĞİL (§5.2.1.1) |
| `Dugum`'a derleme + `Bagla` | `400` |

### 12.3 Dilim 3 — OpenObserve

Tasarım §8.2'de. Bu dilimde panelde **görsel değişiklik yok** —
OpenObserve tamamen arka planda çalışan bir arşiv katmanı;
`sorgukaydi`'ye `arsiv.Yazici` enjekte edilmesi ve `Corefile`'a
`openobserve <url> <akim>` alt direktifinin eklenmesi yeterli.

1. `internal/arsiv` paketi (§8.2)
2. `sorgukaydi/setup.go` — `openobserve.env`'i okuyup `arsiv.Yeni(...)`
   ile yazıcıyı kurar, `SorguKaydi.Arsiv` alanına (`arsiv.Yazici`
   arayüzü) enjekte eder
3. `Corefile`/`Corefile.test` — `openobserve` alt direktifi (opsiyonel;
   verilmezse arşivleme kapalı kalır, DNS ve panel etkilenmez)

### 12.4 Dilim 4 (ertelendi) — gruplar ve zaman planları

**Yeni sekme: Gruplar.** `Kullanıcılar` sekmesindeki ölü "Cihaz grupları"
bölümü buraya taşınır — canlı bir özelliği tamamen ölü bir sekmenin
(auth katmanı hiç yok) içinde bırakmak yanlış olur.

**Zaman planları sekmesi canlanır.** Ölü markup'taki iki diyalog
(`zp-tekil-kutu`, `zp-birlesik-kutu`) gerçek hâle gelir; model §3.3'te.

**Yeni uçlar:** `/api/gruplar`, `/api/zamanplanlari` — `/api/kurallar`
ile aynı desen.

**Motor tarafı:** `Grup`, `ZamanPlani`, `Dugum.Grubu`, `Dugum.Plan`,
`QueryContext.Simdi`, `grup`/`zaman` operatörleri.

**Panel tarafı:** RQB'nin `fields` dizisine iki alan daha; değerleri
ilgili sekmelerden gelir.

Sekmeler bu dilim sonunda:
`Panel · Kayıtlar · DNS sorgu kuralları · Kategori ve servisler · Gruplar · Zaman planları · Kullanıcılar(ölü)`

---

## 13. Bu belgenin DIŞINDA

- **CNAME zinciri kontrolü** — `karar.Siddet()` hazır geliyor ama
  kullanılmıyor
- **Çoklu profil / cihaz→profil ataması** — tek `varsayilan` profil.
  Grup bazlı ayrım artık `grup` koşul alanıyla yapılıyor, ayrı profile
  gerek kalmadı
- **Adlandırılmış alan adı listeleri / toplu içe aktarma** — "1000
  alan adını tek kuralda engelle" ihtiyacı bugün istenmedi. §5.3'ün
  RQB'nin kendi VEYA grubu (her değer kendi satırı) bugünkü ölçekte
  yeterli. Gerçekten binlerce kayıtlı bir liste istendiğinde
  `domainmatch/otomat.go` (Aho-Corasick, §0.5'in nokta-simgesi
  düzeltmesiyle) ve yeni bir "Listeler" sekmesi ayrı bir dilim olarak
  açılır — bugün kod yazılmıyor, yalnızca yol açık bırakılıyor
  (`Katalog.Ara`'nın arkası değişebilir arayüzü gibi, §0.4).
- **Katalog için RediSearch** — §0.4'te reddedildi (sıcak yolda);
  panelin "Kategori ve servisler" sekmesindeki `HGETALL` gerçekten
  yavaşladığında (bugün 60 kayıtta sorun değil) **yalnızca panel
  tarafında** yeniden değerlendirilebilir
- **Kullanıcılar / roller / denetim kaydı** — SQLite tetikleyicisi (§9).
  Auth katmanı hiç yok; SQLite'ın gelme koşulu budur, Dilim 1-4'ten
  hiçbiri onu tetiklemiyor
- **Bildirimler** — "X sorulunca haber ver"; `watch`'un yerini alacak
  gerçek özellik, ama politika aksiyonu değil (§0.1)
- **DNSSEC doğrulanmış yanıt üretimi** — kapsam dışı, tüm sinkhole'ların
  ortak sınırı (§7.2)

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// --------------------------------------------------------------------
// katalog.go
// --------------------------------------------------------------------

// Servis katalogu: AdGuard HostlistsRegistry'den siniflandirma indirme.
//
// NEDEN INDIRILIYOR, NEDEN GOMULU DEGIL: kaynak depo GPL-3.0 lisansli.
// Veriyi kaynak agacimiza koyup binary'ye gommek, projenin tamamina GPL
// bulasma tartismasi acardi. Pi-hole/AdGuard kullanicilarinin liste
// aboneligiyle ayni model: veri bizim depomuza girmez, kullanicinin kendi
// tercihiyle CALISMA ANINDA cekilir.
//
// Gomulu curated liste (kategoriler.json) bundan BAGIMSIZ ve her zaman
// var: katalog hic indirilmese de sistem offline calisir.

// VarsayilanKatalogAdresi, AdGuard HostlistsRegistry servis katalogu.
const VarsayilanKatalogAdresi = "https://raw.githubusercontent.com/AdguardTeam/HostlistsRegistry/main/assets/services.json"

// katalogZamanAsimi, indirme icin ust sinir. Katalog birkac MB olabilir
// (ikonlar dahil) ve panelden tetikleniyor; kullanici sonsuza kadar
// beklememeli.
const katalogZamanAsimi = 60 * time.Second

// katalogAzamiBoyut, indirilecek govde icin ust sinir. Sinirsiz okumak
// bozuk ya da degistirilmis bir kaynagin bellegi tuketmesine izin verirdi.
const katalogAzamiBoyut = 32 << 20 // 32 MB

// gruplarKategoriler, AdGuard grup adlarini bizim taksonomimize esler.
//
// "hosting" ve "cdn" BILEREK ice aktarilmiyor: "cdn" ozellikle tehlikeli
// olurdu -- Cloudflare/Akamai gibi paylasilan altyapiyi bir kategoriye
// koyup engellemek internetin buyuk bolumunu keserdi. "ai" ve "gambling"
// ise (eskiden ayni sebeple disarida tutulmustu) katalog kaynak
// stratejisi genisletmesiyle ICERI ALINDI -- kullanicinin acik ilgisi
// (uretken AI araclari) ve ebeveyn-kontrolu bagliminda "kumar_bahis"in
// dogrudan ilgisi nedeniyle; ikisi de digerleri gibi varsayilan_aksiyon
// 'watch' ile baslar, hicbir sey bastan engellenmez.
var gruplarKategoriler = map[string]string{
	"social_network": "sosyal_medya",
	"streaming":      "video_yayin",
	"gaming":         "oyun",
	"ai":             "ai_araclari",
	"gambling":       "kumar_bahis",
	"shopping":       "e_ticaret",
}

// KatalogKaynagi, katalogu indiren istemci.
type KatalogKaynagi struct {
	// Adres bos ise VarsayilanKatalogAdresi kullanilir. Testler burayi
	// sahte bir sunucuya yonlendiriyor.
	Adres   string
	Istemci *http.Client
}

// katalogGovdesi, services.json'un ihtiyacimiz olan kismi.
//
// icon_svg BILEREK COZULMUYOR: 111 servisin SVG'si govdeyi birkac MB
// sisiriyor ve bize gerekmiyor. Panel ikonlari kendi cizecek.
type katalogGovdesi struct {
	BlockedServices []struct {
		ID    string   `json:"id"`
		Name  string   `json:"name"`
		Group string   `json:"group"`
		Rules []string `json:"rules"`
	} `json:"blocked_services"`
}

// Indir, katalogu cekip servis ve siniflandirma listelerine cevirir.
//
// Diske ya da veritabanina YAZMAZ (KategoriGirdisi/Servis anlaminda):
// cagiran once sonucu degerlendirir (bos mu, makul mu), sonra
// KatalogIceAktar ile devreye alir. Bozuk bir indirmenin calisan
// siniflandirmayi bozmamasi icin. store PARAMETRESI yalniz ETag/
// Last-Modified ONBELLEGI (katalog_meta) icin kullanilir -- bkz.
// store.ConditionalGet.
//
// degisti=false (force=false iken sunucu 304 donduyse) servisler/
// girdiler BOS doner ama bu bir HATA DEGIL: mevcut siniflandirma zaten
// gunceldir, cagiran KatalogIceAktar'i hic cagirmamali (bkz.
// katalogYenile).
func (k *KatalogKaynagi) Indir(ctx context.Context, store *Store, force bool) (servisler []Servis, girdiler []KategoriGirdisi, degisti bool, err error) {
	adres := k.Adres
	if adres == "" {
		adres = VarsayilanKatalogAdresi
	}

	ctx, iptal := context.WithTimeout(ctx, katalogZamanAsimi)
	defer iptal()

	govde, degisti, err := store.ConditionalGet(ctx, k.Istemci, adres, KaynakKatalogAdGuard, katalogAzamiBoyut, force)
	if err != nil {
		return nil, nil, false, fmt.Errorf("katalog indirilemedi: %w", err)
	}
	if !degisti {
		return nil, nil, false, nil
	}

	var g katalogGovdesi
	if err := json.Unmarshal(govde, &g); err != nil {
		return nil, nil, false, fmt.Errorf("katalog cozulemedi: %w", err)
	}

	for _, sv := range g.BlockedServices {
		kategori, kapsamda := gruplarKategoriler[sv.Group]
		if !kapsamda || sv.ID == "" {
			continue
		}
		servisler = append(servisler, Servis{ID: sv.ID, Ad: sv.Name, Kategori: kategori})
		for _, kural := range sv.Rules {
			if alan := kuralindanAlanAdi(kural); alan != "" {
				girdiler = append(girdiler, KategoriGirdisi{
					Domain:   alan,
					Kategori: kategori,
					ServisID: sv.ID,
				})
			}
		}
	}
	return servisler, girdiler, true, nil
}

// kuralindanAlanAdi, adblock bicimli bir kuraldan alan adini cikarir.
//
// Kabul edilen bicimler:
//
//	||ornek.com^        -> ornek.com   (en yaygin)
//	|alt.ornek.com^     -> alt.ornek.com
//	||ornek.com^$modifier -> ornek.com
//
// ALAN ADI OLMAYAN kaliplar bos doner ve cagiran tarafindan atlanir:
// yol iceren kurallar, jokerler, regexp'ler, yorum satirlari. Bunlar DNS
// DUZEYINDE eslestirilemez -- veritabanina yazilsalardi hicbir zaman
// eslesmeyen cop girdilere donusurlerdi.
//
// ISTISNA ("@@||ornek.com^") ve KOZMETIK ("ornek.com##.sec",
// "ornek.com#@#.sec", "ornek.com#$#..." gibi "#" iceren) kurallar da
// BILEREK atlanir -- ikisi de DOMAIN BLOK ETMEZ: istisna "bunu ENGELLEME"
// demek (tam tersi), kozmetik ise yalniz sayfa ogesi gizler/gosterir.
// Bu ayirt edilmeden gecirilirse (ornegin sadece "@@"/"#" karakterleri
// kirpilirsa) yanlislikla siniflandirmaya giren bir alan adi, kullanici
// hicbir kural yazmadan "engelli" gorunurdu.
func kuralindanAlanAdi(kural string) string {
	s := strings.TrimSpace(kural)
	if s == "" || strings.HasPrefix(s, "!") || strings.HasPrefix(s, "#") {
		return "" // yorum
	}
	if strings.HasPrefix(s, "/") {
		return "" // regexp kurali
	}
	if strings.HasPrefix(s, "@@") {
		return "" // istisna (allowlist) kurali
	}
	if strings.Contains(s, "#") {
		return "" // kozmetik kural (##, #@#, #$#, #?#...) -- gecerli bir alan adinda "#" hic bulunmaz
	}

	// Modifier'lari at: "||ornek.com^$important"
	if i := strings.IndexByte(s, '$'); i >= 0 {
		s = s[:i]
	}

	s = strings.TrimPrefix(s, "||")
	s = strings.TrimPrefix(s, "|")
	s = strings.TrimSuffix(s, "^")
	s = strings.TrimSuffix(s, "|")
	s = strings.ToLower(strings.TrimSpace(s))

	if s == "" {
		return ""
	}
	// Yol, joker ya da bosluk iceren hicbir sey alan adi degildir.
	if strings.ContainsAny(s, "/*? \t") {
		return ""
	}
	// En az bir nokta olmali ve nokta ile baslayip bitmemeli.
	if !strings.Contains(s, ".") || strings.HasPrefix(s, ".") || strings.HasSuffix(s, ".") {
		return ""
	}
	return s
}

// AdblockGovdesiniAyristir, duz adblock-formatli (satir basi bir kural,
// "||domain^") bir govdeyi TEK bir kategoriye siniflandirma girdilerine
// cevirir. HaGeZiKaynagi.Indir'in kullandigi ayni ayristirici
// (kuralindanAlanAdi) -- birden fazla YERDE (HaGeZi'nin kendi dosyalari,
// tools/katalogolcum'un tek-dosya olcum modu) tekrar kullanilabilsin
// diye AYRI bir fonksiyon.
func AdblockGovdesiniAyristir(govde []byte, kategori string) []KategoriGirdisi {
	var girdiler []KategoriGirdisi
	for _, satir := range strings.Split(string(govde), "\n") {
		if alan := kuralindanAlanAdi(satir); alan != "" {
			girdiler = append(girdiler, KategoriGirdisi{Domain: alan, Kategori: kategori})
		}
	}
	return girdiler
}

// ErrKatalogBos, indirilen katalogda kullanilabilir girdi olmadiginda
// doner.
var ErrKatalogBos = errors.New("katalog bos")

// KatalogIceAktar, indirilen katalogu veritabanina yazar.
//
// BOS KATALOGU REDDEDER: sunucu gecici olarak bos donerse ya da bicim
// degisirse, sessizce hicbir sey yapmak yerine hata donuyoruz. Cagiran
// boylece kullaniciya "katalog guncellenemedi" diyebilir; mevcut
// siniflandirma dokunulmadan kalir.
//
// Kaynak "katalog" onceliginde yaziliyor: kullanicinin ELLE koydugu
// duzeltmeler EZILMEZ (bkz. KategoriYaz).
func (s *Store) KatalogIceAktar(servisler []Servis, girdiler []KategoriGirdisi) (int, error) {
	if s == nil || s.db == nil {
		return 0, ErrVeritabaniYok
	}
	if len(girdiler) == 0 {
		return 0, ErrKatalogBos
	}

	if err := s.ServisYaz(servisler, KaynakKatalogAdGuard); err != nil {
		return 0, fmt.Errorf("katalog servisleri yazilamadi: %w", err)
	}
	if err := s.KategoriYaz(girdiler, KaynakKatalogAdGuard); err != nil {
		return 0, fmt.Errorf("katalog siniflandirmalari yazilamadi: %w", err)
	}
	return len(girdiler), nil
}

// --------------------------------------------------------------------
// katalogmeta.go
// --------------------------------------------------------------------

// Katalog kaynaklarinin (AdGuard/HaGeZi/meta-rules-dat) HTTP ETag/
// Last-Modified onbellegi -- kosullu indirme (If-None-Match/
// If-Modified-Since) icin. Burada saklanan "adres" DNS'te filtrelenen
// bir alan adi DEGIL, panelin katalog verisini indirdigi HTTP kaynagi
// (bir GitHub raw dosya adresi) -- salt HTTP fetch-onbellek muhasebesi,
// dnsfilter'in domain-esleme motoruna hic girmiyor (bkz. schema.sql
// katalog_meta yorumu).
//
// v2fly BILEREK KAPSAM DISI: servis basina ayri bir dosya cekiyor
// (KullanimdakiServisler() ile yuzlerce URL olabilir), buraya
// eklenirse katalog_meta tablosu orantisiz buyur ve paralel
// fetch'lerin (v2flyEsZamanliSinir) es zamanli yazimlari ek
// senkronizasyon gerektirirdi -- v2fly zaten kendi maliyet kontrolune
// sahip (KullanimdakiServisler daraltmasi + eszamanli sinir), bu
// oturumda ETag'siz kaliyor.

// katalogMetaOku, verilen adresin kayitli ETag/Last-Modified bilgisini
// okur. Kayit yoksa bulundu=false doner (hata degil).
func (s *Store) katalogMetaOku(kaynakAdresi string) (etag, sonDegisim string, bulundu bool, err error) {
	if s == nil || s.db == nil {
		return "", "", false, ErrVeritabaniYok
	}
	err = s.db.QueryRow(
		`SELECT etag, son_degisim FROM katalog_meta WHERE kaynak_adresi = ?`, kaynakAdresi,
	).Scan(&etag, &sonDegisim)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, fmt.Errorf("katalog_meta okunamadi: %w", err)
	}
	return etag, sonDegisim, true, nil
}

// katalogMetaYaz, basarili (200) bir indirmeden sonra ETag/Last-Modified'i
// UPSERT'ler.
func (s *Store) katalogMetaYaz(kaynakAdresi, kaynak, etag, sonDegisim string) error {
	_, err := s.db.Exec(`
		INSERT INTO katalog_meta (kaynak_adresi, kaynak, etag, son_degisim, son_kontrol)
		VALUES (?,?,?,?,?)
		ON CONFLICT(kaynak_adresi) DO UPDATE SET
			kaynak      = excluded.kaynak,
			etag        = excluded.etag,
			son_degisim = excluded.son_degisim,
			son_kontrol = excluded.son_kontrol`,
		kaynakAdresi, kaynak, etag, sonDegisim, time.Now())
	if err != nil {
		return fmt.Errorf("katalog_meta yazilamadi: %w", err)
	}
	return nil
}

// katalogMetaSonKontroluGuncelle, bir 304 sonrasi yalniz son_kontrol'u
// gunceller -- ETag/son_degisim KORUNUR (304 yaniti genelde bu
// basliklari tekrar etmez; korumazsak bir sonraki istek kosulsuz
// indirmeye doner).
func (s *Store) katalogMetaSonKontroluGuncelle(kaynakAdresi string, simdi time.Time) error {
	_, err := s.db.Exec(
		`UPDATE katalog_meta SET son_kontrol = ? WHERE kaynak_adresi = ?`, simdi, kaynakAdresi)
	return err
}

// ConditionalGet, kaynakAdresi'ni HTTP ile ceker.
//
// force=false ise ONCE katalog_meta'daki ETag/Last-Modified,
// If-None-Match/If-Modified-Since olarak gonderilir -- sunucu 304
// donerse govde INDIRILMEZ, degisti=false + bos govde doner (parse
// adimi cagiran tarafindan atlanmali). force=true KOSULSUZ indirir
// (kosullu basliklar hic eklenmez, katalog_meta'daki kayit yine de
// basarili indirmeden sonra GUNCELLENIR).
//
// Basarili (200) bir indirimden sonra yeni ETag/Last-Modified
// katalog_meta'ya yazilir -- bir SONRAKI cagrinin (force olmadan)
// kosullu istek gonderebilmesi icin.
func (s *Store) ConditionalGet(ctx context.Context, istemci *http.Client, kaynakAdresi, kaynak string, azamiBoyut int64, force bool) (govde []byte, degisti bool, err error) {
	if s == nil || s.db == nil {
		return nil, false, ErrVeritabaniYok
	}
	if istemci == nil {
		istemci = http.DefaultClient
	}

	istek, err := http.NewRequestWithContext(ctx, http.MethodGet, kaynakAdresi, nil)
	if err != nil {
		return nil, false, fmt.Errorf("istek olusturulamadi: %w", err)
	}

	if !force {
		if etag, sonDegisim, bulundu, merr := s.katalogMetaOku(kaynakAdresi); merr == nil && bulundu {
			if etag != "" {
				istek.Header.Set("If-None-Match", etag)
			}
			if sonDegisim != "" {
				istek.Header.Set("If-Modified-Since", sonDegisim)
			}
		}
	}

	cevap, err := istemci.Do(istek)
	if err != nil {
		return nil, false, fmt.Errorf("indirilemedi: %w", err)
	}
	defer cevap.Body.Close()

	if cevap.StatusCode == http.StatusNotModified {
		_ = s.katalogMetaSonKontroluGuncelle(kaynakAdresi, time.Now())
		return nil, false, nil
	}
	if cevap.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("HTTP %d", cevap.StatusCode)
	}

	b, err := io.ReadAll(http.MaxBytesReader(nil, cevap.Body, azamiBoyut))
	if err != nil {
		return nil, false, fmt.Errorf("govde okunamadi: %w", err)
	}

	// Onbellek yazimi basarisiz olsa da INDIRME basarilidir -- bilerek
	// yutuluyor: bir SONRAKI cagri kosulsuz indirir (ETag kayitli
	// olmadigi icin), bu bir veri kaybi degil yalniz bir verimlilik
	// kaybi.
	_ = s.katalogMetaYaz(kaynakAdresi, kaynak, cevap.Header.Get("ETag"), cevap.Header.Get("Last-Modified"))
	return b, true, nil
}

// --------------------------------------------------------------------
// katalogmetarules.go
// --------------------------------------------------------------------

// meta-rules-dat (MetaCubeX): https://github.com/MetaCubeX/meta-rules-dat
// -- GPL-3.0, "meta" dalindaki geo/geosite/<ad>.list dosyalari duz metin,
// AMA v2fly'in TAM TERSI sozdizimi: onek YOK = TAM eslesme (yalniz bu ad),
// "+." oneki = alan adi + TUM alt alan adlari. Bu, v2fly'daki "onek yoksa
// alt alan adlari dahil" varsayilaniyla TERSTIR -- katalogv2fly.go'daki
// Getir() reuse EDILEMEZ, storage/katalog.go'daki kuralindanAlanAdi de
// kullanilamaz (o adblock/"||domain^" formati icin).
//
// kategori_domain'de zaten satir-basina esleme (tam/alt_alan_adlari) AYRIMI
// YOK (yalniz politika_kurallari.esleme'de var) -- bu yuzden "+." oneki
// burada yalniz TEMIZLENIYOR, ayri bir semantik tasimiyor: her iki turden
// gelen alan adi da diger tum katalog kaynaklariyla AYNI sekilde (suffix
// eslesmeli) davraniyor.
//
// TEMKINLI KAPSAM: bu repo v2fly+Loyalsoldier+blackmatrix7+EasyList'i
// yeniden paketliyor (kaynak verinin dogruluk/guncelligi bize degil,
// upstream'e ait bir sorumluluk) -- bu yuzden nightly
// katalogZamanlayiciBaslat'a OTOMATIK BAGLANMIYOR, yalniz elle (panelden)
// tetiklenir (bkz. controlpanel/kategori.go:handleMetaRulesIndir).

// VarsayilanMetaRulesTabani, meta-rules-dat'in "meta" dalindaki
// geosite liste dizini.
const VarsayilanMetaRulesTabani = "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/"

// metaRulesListeleri, dosya adi -> bizim kategori taksonomimiz.
//
// Ikisi de kullanicinin/orijinal analizin ozellikle adlandirdigi
// dosyalar (bkz. plan): "category-ai-chat-!cn" (uretken AI araclari --
// kategoriler.json'daki elle-yazilan ai_araclari tohumlarindan COK daha
// genis, gercek altyapi domain'lerini iceriyor) ve "category-games-!cn"
// (oyun kategorisini AdGuard'in "gaming" grubunun otesinde genisletir).
// "!cn" oneki Cin-ozel varyantlari HARIC tutan uluslararasi listeyi
// secer -- bu projenin kapsamina uygun varsayilan.
var metaRulesListeleri = map[string]string{
	"category-ai-chat-!cn.list": "ai_araclari",
	"category-games-!cn.list":   "oyun",
}

// metaRulesAzamiBoyut, tek bir liste dosyasi icin ust sinir.
const metaRulesAzamiBoyut = 8 << 20 // 8 MB

// MetaRulesKaynagi, meta-rules-dat liste dosyalarini indiren istemci.
type MetaRulesKaynagi struct {
	// Taban bos ise VarsayilanMetaRulesTabani kullanilir. Testler burayi
	// sahte bir sunucuya yonlendiriyor.
	Taban   string
	Istemci *http.Client
}

// Indir, metaRulesListeleri'ndeki TUM dosyalari indirip siniflandirma
// girdilerine cevirir. store, her dosya icin BAGIMSIZ ETag/Last-Modified
// onbellegi (katalog_meta) icin kullanilir -- bkz. store.ConditionalGet.
// force=false iken degismeyen (304) dosyalar ATLANIR.
//
// HATA IZOLASYONU DOSYA DUZEYINDE: HaGeZiKaynagi.Indir ile AYNI ilke --
// bir dosyanin basarisiz olmasi digerlerinin denenmesini ENGELLEMEZ.
func (k *MetaRulesKaynagi) Indir(ctx context.Context, store *Store, force bool) ([]KategoriGirdisi, error) {
	taban := k.Taban
	if taban == "" {
		taban = VarsayilanMetaRulesTabani
	}

	var girdiler []KategoriGirdisi
	var hatalar []error
	for dosya, kategori := range metaRulesListeleri {
		govde, degisti, err := store.ConditionalGet(ctx, k.Istemci, taban+dosya, KaynakKatalogMetaRules, metaRulesAzamiBoyut, force)
		if err != nil {
			hatalar = append(hatalar, fmt.Errorf("%s: %w", dosya, err))
			continue
		}
		if !degisti {
			continue
		}
		girdiler = append(girdiler, metaRulesGovdesiniAyristir(govde, kategori)...)
	}

	if len(hatalar) == 0 {
		return girdiler, nil
	}
	return girdiler, fmt.Errorf("meta-rules-dat: %d/%d dosya basarisiz: %w",
		len(hatalar), len(metaRulesListeleri), errors.Join(hatalar...))
}

// metaRulesGovdesiniAyristir, v2fly'in TERSI sozdizimini cozer: onek
// yok = tam eslesme, "+." oneki = alan adi + alt alan adlari. "#" ile
// baslayan satirlar yorum.
func metaRulesGovdesiniAyristir(govde []byte, kategori string) []KategoriGirdisi {
	var girdiler []KategoriGirdisi
	for _, satir := range strings.Split(string(govde), "\n") {
		s := strings.TrimSpace(satir)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		s = strings.TrimPrefix(s, "+.")
		d, err := hedefiNormallestir(s, "domain")
		if err != nil || d == "" {
			continue // gecersiz/bozuk satir -- sessizce atla (katalog.go ile ayni ilke)
		}
		girdiler = append(girdiler, KategoriGirdisi{Domain: d, Kategori: kategori})
	}
	return girdiler
}

// --------------------------------------------------------------------
// katalogv2fly.go
// --------------------------------------------------------------------

// v2fly/domain-list-community zenginlestirmesi.
//
// AdGuard katalogundan (katalog.go) FARKLI bir kaynak: MIT lisansli
// (GPL degil -- ayni "gomulu olamaz" kisiti burada YOK, ama yine de
// calisma aninda cekiyoruz, veri BAKIMI depomuzda degil), ve servis
// BASINA ayri bir metin dosyasi (data/netflix, data/instagram gibi) --
// AdGuard'in aksine kategori/grup BILGISI TASIMAZ. Bu yuzden v2fly TEK
// BASINA yeni bir kategori/servis KESFEDEMEZ -- yalnizca ZATEN
// kategorisini bildigimiz bir servisin (gomulu liste ya da az once
// inen AdGuard sonucu) domain listesini ZENGINLESTIRIR. Bkz.
// handleKatalogIndir: "Servis katalogunu indir" tek tikla ikisini
// birden calistirir.

// VarsayilanV2flyTabani, v2fly/domain-list-community'nin "data/" dizini.
// Dosya adi = servis ID'si (orn. Taban+"netflix").
const VarsayilanV2flyTabani = "https://raw.githubusercontent.com/v2fly/domain-list-community/master/data/"

// ErrV2flyServisYok, istenen servis icin v2fly'da dosya OLMADIGINI
// belirtir (HTTP 404) -- bu bir HATA degil, "bu servis icin ek veri
// yok" demek; cagiran sessizce atlamali.
var ErrV2flyServisYok = errors.New("v2fly: bu servis icin dosya yok")

// v2flyAzamiBoyut, tek bir servis dosyasi icin ust sinir. En buyuk
// dosyalar (google, amazon gibi) bile bunun cok altinda; sinirsiz okumak
// beklenmedik derecede buyuk/bozuk bir dosyanin bellegi tuketmesine izin
// verirdi.
const v2flyAzamiBoyut = 4 << 20 // 4 MB

// V2flyKaynagi, v2fly domain listelerini indiren istemci.
type V2flyKaynagi struct {
	// Taban bos ise VarsayilanV2flyTabani kullanilir. Testler burayi
	// sahte bir sunucuya yonlendiriyor.
	Taban   string
	Istemci *http.Client
}

// Getir, tek bir servisin v2fly dosyasini indirip GECERLI alan
// adlarina cevirir.
//
// Format (v2fly domain-list): her satirda bir GIRDI, "#" ile baslayan
// satirlar yorum. Taninan onekler:
//
//	(onek yok)   -> alan adi + tum alt alan adlari (bizim icin: duz domain)
//	full:ornek   -> yalnizca bu tam ad
//	regexp:...   -> duzenli ifade -- DNS DUZEYINDE eslestirilemez, ATLANIR
//	keyword:...  -> alt dize arama -- ayni sekilde ATLANIR
//	include:...  -> baska bir dosyayi ice aktarir -- BU SURUMDE ATLANIR
//	               (once kapsam sinirli tutuluyor; zincirleme include'lari
//	               takip etmek ayri bir gorev, bkz. proje notlari)
//
// Atlanan satirlar HATA DEGIL: dondurulen alan adi listesi yalnizca DNS
// seviyesinde anlamli girdileri icerir.
func (k *V2flyKaynagi) Getir(ctx context.Context, servisAdi string) ([]string, error) {
	if servisAdi == "" {
		return nil, errors.New("v2fly: servis adi bos olamaz")
	}
	taban := k.Taban
	if taban == "" {
		taban = VarsayilanV2flyTabani
	}

	istek, err := http.NewRequestWithContext(ctx, http.MethodGet, taban+servisAdi, nil)
	if err != nil {
		return nil, fmt.Errorf("v2fly istegi olusturulamadi (%s): %w", servisAdi, err)
	}

	istemci := k.Istemci
	if istemci == nil {
		istemci = http.DefaultClient
	}
	cevap, err := istemci.Do(istek)
	if err != nil {
		return nil, fmt.Errorf("v2fly indirilemedi (%s): %w", servisAdi, err)
	}
	defer cevap.Body.Close()

	if cevap.StatusCode == http.StatusNotFound {
		return nil, ErrV2flyServisYok
	}
	if cevap.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("v2fly indirilemedi (%s): HTTP %d", servisAdi, cevap.StatusCode)
	}

	govde, err := io.ReadAll(http.MaxBytesReader(nil, cevap.Body, v2flyAzamiBoyut))
	if err != nil {
		return nil, fmt.Errorf("v2fly govdesi okunamadi (%s): %w", servisAdi, err)
	}

	var alanlar []string
	for _, satir := range strings.Split(string(govde), "\n") {
		s := strings.TrimSpace(satir)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		if strings.HasPrefix(s, "regexp:") || strings.HasPrefix(s, "keyword:") || strings.HasPrefix(s, "include:") {
			continue
		}
		s = strings.TrimPrefix(s, "full:")
		// Satir sonu aciklamalari ("ornek.com @acme kaynak notu" gibi)
		// v2fly biciminde bosluktan sonra gelebiliyor.
		if i := strings.IndexByte(s, ' '); i >= 0 {
			s = s[:i]
		}
		d, err := hedefiNormallestir(s, "domain")
		if err != nil || d == "" {
			continue // gecersiz/bozuk satir -- sessizce atla (katalog.go ile ayni ilke)
		}
		alanlar = append(alanlar, d)
	}
	return alanlar, nil
}

// v2flyEsZamanliSinir, ayni anda kac servis dosyasinin indirilecegi.
// Denenecek servis sayisi (gomulu + AdGuard'dan gelen TUMU) yuzlerce
// olabilir -- sirayla indirmek dakikalar surerdi, sinirsiz paralellik
// ise GitHub'i gereksiz yere yorardi.
const v2flyEsZamanliSinir = 8

// v2flyServisZamanAsimi, TEK bir servis dosyasi icin ust sinir --
// yavas/asili kalan bir istek digerlerini bloklamamali.
const v2flyServisZamanAsimi = 10 * time.Second

// V2flyZenginlestir, verilen servislerin HER BIRI icin v2fly'da bir
// dosya olup olmadigini dener (sinirli paralellik) ve bulunanlarin
// domain listesini o servisin BILDIGIMIZ kategorisiyle "katalog"
// kaynagina yazar.
//
// v2fly TEK BASINA yeni bir kategori/servis KESFEDEMEZ (dosyalarinda
// kategori bilgisi yok, bkz. paket yorumu) -- bu yuzden `servisler`
// parametresi cagiran tarafindan (gomulu liste + az once inen AdGuard
// sonucu) VERILMELI; yalnizca ID'si zaten var olan servisleri
// ZENGINLESTIRIR.
//
// BEST-EFFORT: tek bir servisin basarisiz olmasi (404 = ErrV2flyServisYok,
// ag hatasi, zaman asimi) digerlerini ENGELLEMEZ, yalnizca o servis
// sessizce atlanir -- "Servis kataloğunu indir" akisinin BUTUNU bu
// yuzden basarisiz olmamali.
func (s *Store) V2flyZenginlestir(ctx context.Context, kaynak *V2flyKaynagi, servisler []Servis) (int, error) {
	if s == nil || s.db == nil {
		return 0, ErrVeritabaniYok
	}
	if kaynak == nil {
		kaynak = &V2flyKaynagi{}
	}

	tur := make(chan Servis)
	sonuclar := make(chan []KategoriGirdisi, v2flyEsZamanliSinir)
	var wg sync.WaitGroup
	for i := 0; i < v2flyEsZamanliSinir; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for sv := range tur {
				bagCtx, iptal := context.WithTimeout(ctx, v2flyServisZamanAsimi)
				alanlar, err := kaynak.Getir(bagCtx, sv.ID)
				iptal()
				if err != nil {
					continue // ErrV2flyServisYok DAHIL -- sessizce atla
				}
				girdiler := make([]KategoriGirdisi, 0, len(alanlar))
				for _, a := range alanlar {
					girdiler = append(girdiler, KategoriGirdisi{Domain: a, Kategori: sv.Kategori, ServisID: sv.ID})
				}
				if len(girdiler) > 0 {
					sonuclar <- girdiler
				}
			}
		}()
	}

	go func() {
		defer close(tur)
		for _, sv := range servisler {
			if sv.ID == "" || sv.Kategori == "" {
				continue
			}
			select {
			case tur <- sv:
			case <-ctx.Done():
				return
			}
		}
	}()

	go func() {
		wg.Wait()
		close(sonuclar)
	}()

	var tumGirdiler []KategoriGirdisi
	for g := range sonuclar {
		tumGirdiler = append(tumGirdiler, g...)
	}

	if len(tumGirdiler) == 0 {
		return 0, nil
	}
	if err := s.KategoriYaz(tumGirdiler, KaynakKatalogV2fly); err != nil {
		return 0, fmt.Errorf("v2fly zenginlestirmesi yazilamadi: %w", err)
	}
	return len(tumGirdiler), nil
}

// KullanimdakiServisler, EN AZ BIR kuralla fiilen KULLANILAN servisleri
// doner -- v2fly gibi pahali (ag + zaman) bir zenginlestirmeyi yalnizca
// gercekten bir blok/izin kararina KATKISI OLABILECEK servislerle
// sinirlamak icin (bkz. dnsfilter/setup.go BenzeriBilinenDomainleri
// yorumu: bir servisin domain listesi ancak ONA ait bir kural varsa
// -- ya da o servisin KATEGORISINE ait bir kural varsa -- DNS kararini
// etkiler; hicbir kuralla bagi olmayan bir servisi zenginlestirmek
// yalnizca depoyu/belleği buyutur, hicbir sey engellemez).
//
// Iki yoldan "kullanimda" sayilir:
//  1. Kuralın kendisi o servisi HEDEFLIYOR: hedef_tipi="servis" (dogrudan)
//     ya da hedef_tipi="domain" + esleme="benzeri" VE hedef, servis
//     ID'siyle BIREBIR ayni (bkz. setup.go "BILINEN MARKA GENISLEMESI").
//  2. Kuralın hedef_tipi="kategori" ve o servisin KENDI kategorisiyle
//     ayni: kategori kurali o kategorideki HER servisi kapsar, tek tek
//     servis kurali gerekmez.
func (s *Store) KullanimdakiServisler() ([]Servis, error) {
	if s == nil || s.db == nil {
		return nil, ErrVeritabaniYok
	}

	kurallar, err := s.Kurallar()
	if err != nil {
		return nil, fmt.Errorf("kurallar okunamadi: %w", err)
	}
	servisler, err := s.Servisler()
	if err != nil {
		return nil, fmt.Errorf("servisler okunamadi: %w", err)
	}

	servisIDKullanimda := map[string]bool{}
	kategoriKullanimda := map[string]bool{}
	for _, k := range kurallar {
		switch {
		case k.HedefTipi == "servis":
			servisIDKullanimda[k.Hedef] = true
		case k.HedefTipi == "kategori":
			kategoriKullanimda[k.Hedef] = true
		case (k.HedefTipi == "" || k.HedefTipi == "domain") && k.Esleme == "benzeri":
			servisIDKullanimda[k.Hedef] = true
		}
	}

	var kullanimda []Servis
	for _, sv := range servisler {
		if servisIDKullanimda[sv.ID] || kategoriKullanimda[sv.Kategori] {
			kullanimda = append(kullanimda, sv)
		}
	}
	return kullanimda, nil
}

// --------------------------------------------------------------------
// katalughagezi.go
// --------------------------------------------------------------------

// HaGeZi DNS Lists: https://github.com/hagezi/dns-blocklists -- GPL-3.0
// lisansli, AYNI "asla gomme, calisma aninda cek" kurali (bkz. katalog.go
// paket yorumu) -- veri kaynak agacimiza girmiyor.
//
// Dar allowlist: yalnizca servis-siniflandirmaya uyan DAR listeler
// (DoH tespiti, OEM/isletim sistemi telemetrisi) -- HaGeZi'nin genel
// reklam/mega-blocklist dosyalari (pro/ultimate vb.) BILEREK disarida.
// Bu proje servis SINIFLANDIRMASI yapiyor, genel reklam engelleme
// AYRI bir ozellik (bkz. plan: OISD degerlendirmesi, bilerek kapsam disi).
//
// Format AdGuard ile AYNI (adblock, "||domain^"): kuralindanAlanAdi
// (katalog.go) DEGISTIRILMEDEN yeniden kullaniliyor.

// VarsayilanHaGeZiTabani, HaGeZi'nin adblock-formatli liste dizini.
const VarsayilanHaGeZiTabani = "https://raw.githubusercontent.com/hagezi/dns-blocklists/main/adblock/"

// hageziListeleri, dosya adi -> bizim kategori taksonomimiz.
//
// Bilerek DISARIDA birakilanlar: native.tiktok*.txt (TikTok zaten
// sosyal_medya'da ayri ele aliniyor, cakisma riski), amazon/huawei/
// lgwebos/roku/vivo/oppo-realme (kullanicinin cihaz parkurunda yok),
// doh-vpn-proxy-bypass.txt (doh.txt'den ~5 kat genis, dar tutuluyor --
// bkz. plan madde 5 olcum notu).
var hageziListeleri = map[string]string{
	"doh.txt":              "sifreli_dns",
	"native.samsung.txt":   "cihaz_telemetri",
	"native.xiaomi.txt":    "cihaz_telemetri",
	"native.winoffice.txt": "cihaz_telemetri",
	"native.apple.txt":     "cihaz_telemetri",
}

// hageziAzamiBoyut, tek bir liste dosyasi icin ust sinir. En buyuk HaGeZi
// dosyalari (bu proje kapsamindaki dar listeler) bunun cok altinda.
const hageziAzamiBoyut = 8 << 20 // 8 MB

// HaGeZiKaynagi, HaGeZi liste dosyalarini indiren istemci.
type HaGeZiKaynagi struct {
	// Taban bos ise VarsayilanHaGeZiTabani kullanilir. Testler burayi
	// sahte bir sunucuya yonlendiriyor.
	Taban   string
	Istemci *http.Client
}

// Indir, hageziListeleri'ndeki TUM dosyalari indirip siniflandirma
// girdilerine cevirir. store, her dosya icin BAGIMSIZ ETag/Last-Modified
// onbellegi (katalog_meta) icin kullanilir -- bkz. store.ConditionalGet.
// force=false iken degismeyen (304) dosyalar ATLANIR (yeni girdi
// URETMEZ, hata da SAYILMAZ): o dosyanin onceki calistirmadan gelen
// satirlari zaten DB'de.
//
// HATA IZOLASYONU DOSYA DUZEYINDE: bir dosyanin basarisiz olmasi
// digerlerinin denenmesini ENGELLEMEZ (katalogYenile'deki kaynaklar-arasi
// izolasyonla AYNI ilke, bir katman asagida). TUMU basarisizsa girdiler
// bos + hata doner; en az biri basarili/degismemisse BASARILI olanlarin
// girdileri + basarisizlarin BIRLESTIRILMIS hatasi (errors.Join) doner --
// cagiran (katalogYenile) boylece kismi sonucu yine de DB'ye yazabilir,
// hatayi ayrica loglar.
func (k *HaGeZiKaynagi) Indir(ctx context.Context, store *Store, force bool) ([]KategoriGirdisi, error) {
	taban := k.Taban
	if taban == "" {
		taban = VarsayilanHaGeZiTabani
	}

	var girdiler []KategoriGirdisi
	var hatalar []error
	for dosya, kategori := range hageziListeleri {
		govde, degisti, err := store.ConditionalGet(ctx, k.Istemci, taban+dosya, KaynakKatalogHaGeZi, hageziAzamiBoyut, force)
		if err != nil {
			hatalar = append(hatalar, fmt.Errorf("%s: %w", dosya, err))
			continue
		}
		if !degisti {
			continue
		}
		girdiler = append(girdiler, AdblockGovdesiniAyristir(govde, kategori)...)
	}

	if len(hatalar) == 0 {
		return girdiler, nil
	}
	return girdiler, fmt.Errorf("hagezi: %d/%d dosya basarisiz: %w",
		len(hatalar), len(hageziListeleri), errors.Join(hatalar...))
}

// --------------------------------------------------------------------
// katalogturkadfilter.go
// --------------------------------------------------------------------

// Turk-Adfilter: https://github.com/omerdduran/turk-adfilter -- Turkiye
// odakli, topluluk bakimli reklam/izleyici engelleme listesi. AYNI
// "asla gomme, calisma aninda cek" kurali (bkz. katalog.go paket yorumu).
//
// Format HaGeZi/AdGuard ile AYNI (adblock, "||domain^"):
// AdblockGovdesiniAyristir (katalog.go) DEGISTIRILMEDEN yeniden
// kullaniliyor. Kategori TEK: bu liste servis siniflandirmasi degil,
// HaGeZi'nin "sifreli_dns"/"cihaz_telemetri" gibi cok-dosyali ayrimi
// YOK -- tum liste "reklam_takip" kategorisine yaziliyor.
const turkAdfilterKategori = "reklam_takip"

// VarsayilanTurkAdfilterAdresi, Turk-Adfilter'in AdGuard/uBlock formatli
// (adblock) dosyasi -- hosts.txt DEGIL, bu proje adblock ayristiricisini
// (kuralindanAlanAdi) kullaniyor, hosts formati AYRI bir sozdizimi olurdu.
const VarsayilanTurkAdfilterAdresi = "https://raw.githubusercontent.com/omerdduran/turk-adfilter/main/turk-adfilter.txt"

// turkAdfilterAzamiBoyut, tek dosyalik liste icin ust sinir -- HaGeZi'nin
// tek dosyalik sinirlariyla (8 MB) AYNI mertebede.
const turkAdfilterAzamiBoyut = 8 << 20 // 8 MB

// TurkAdfilterKaynagi, Turk-Adfilter liste dosyasini indiren istemci.
type TurkAdfilterKaynagi struct {
	// Taban bos ise VarsayilanTurkAdfilterAdresi kullanilir. Testler
	// burayi sahte bir sunucuya yonlendiriyor.
	Taban   string
	Istemci *http.Client
}

// Indir, Turk-Adfilter dosyasini indirip siniflandirma girdilerine cevirir.
// store, ETag/Last-Modified onbellegi (katalog_meta) icin kullanilir --
// bkz. store.ConditionalGet. force=false iken degismeyen (304) dosya
// ATLANIR (yeni girdi URETMEZ, hata da SAYILMAZ).
func (k *TurkAdfilterKaynagi) Indir(ctx context.Context, store *Store, force bool) ([]KategoriGirdisi, error) {
	adres := k.Taban
	if adres == "" {
		adres = VarsayilanTurkAdfilterAdresi
	}

	govde, degisti, err := store.ConditionalGet(ctx, k.Istemci, adres, KaynakKatalogTurkAdfilter, turkAdfilterAzamiBoyut, force)
	if err != nil {
		return nil, fmt.Errorf("turk-adfilter: %w", err)
	}
	if !degisti {
		return nil, nil
	}
	return AdblockGovdesiniAyristir(govde, turkAdfilterKategori), nil
}

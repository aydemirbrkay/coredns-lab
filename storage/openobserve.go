package storage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// --------------------------------------------------------------------
// openobserve.go
// --------------------------------------------------------------------

// OpenObserve istemcisi: ingest, arama ve zaman araligi silme.
//
// Neden standart kutuphane: proje "yeni bagimlilik eklemeden" ilkesini
// koruyor ve ihtiyacimiz olan sey duz JSON uzerinden birkac HTTP cagrisi.

// Zaman asimlari. Ingest bilerek UZUN tutuluyor: WriteBatch DNS yolunda
// DEGIL, ayri bir goroutine'de kosuyor (querylog/sink.go), yani ingest
// gecikmesi DNS gecikmesine dokunmuyor.
//
// Asil sebep kopya kayit: zaman asimi "yazilmadi" demek degil, "cevabi
// gormedim" demek. Kayit sunucuya ulasmis olabilir; kuyruktan yeniden
// gondermek kopya uretir ve panelin sayimlarini sisirir. Uzun zaman asimi
// bu belirsiz durumu nadirlestiriyor.
const (
	ingestZamanAsimi = 15 * time.Second
	sorguZamanAsimi  = 10 * time.Second
	silmeZamanAsimi  = 30 * time.Second
)

type ObserveIstemci struct {
	adres     string // sondaki / olmadan
	org       string
	kullanici string
	parola    string
	istemci   *http.Client
}

func YeniObserveIstemci(adres, org, kullanici, parola string) *ObserveIstemci {
	return &ObserveIstemci{
		adres:     strings.TrimRight(adres, "/"),
		org:       org,
		kullanici: kullanici,
		parola:    parola,
		istemci:   &http.Client{},
	}
}

// ingestYaniti, POST _json ucunun govdesi.
//
// Adim 0 olcumu:
//
//	{"code":200,"status":[{"name":"dns_queries","successful":3,"failed":0}]}
type ingestYaniti struct {
	Code   int `json:"code"`
	Status []struct {
		Name       string `json:"name"`
		Successful int    `json:"successful"`
		Failed     int    `json:"failed"`
	} `json:"status"`
	Message string `json:"message"`
}

// Ingest, kayitlari bir stream'e yazar.
//
// HTTP 200 tek basina YETERLI DEGIL: yanit govdesindeki failed alani sifir
// olmayabilir ve bu sessiz veri kaybi demektir. Bu yuzden govde de
// kontrol ediliyor.
func (o *ObserveIstemci) Ingest(stream string, kayitlar []map[string]any) error {
	if len(kayitlar) == 0 {
		return nil
	}

	govde, err := json.Marshal(kayitlar)
	if err != nil {
		return fmt.Errorf("kayitlar kodlanamadi: %w", err)
	}

	url := fmt.Sprintf("%s/api/%s/%s/_json", o.adres, o.org, stream)
	yanit, err := o.istek(http.MethodPost, url, govde, ingestZamanAsimi)
	if err != nil {
		return err
	}

	var y ingestYaniti
	if err := json.Unmarshal(yanit, &y); err != nil {
		return fmt.Errorf("ingest yaniti cozumlenemedi: %w", err)
	}

	var basarisiz int
	for _, s := range y.Status {
		basarisiz += s.Failed
	}
	if basarisiz > 0 {
		return fmt.Errorf("%d/%d kayit reddedildi", basarisiz, len(kayitlar))
	}
	return nil
}

// istek, ortak HTTP calistirma yolu.
func (o *ObserveIstemci) istek(yontem, url string, govde []byte, zamanAsimi time.Duration) ([]byte, error) {
	r, err := http.NewRequest(yontem, url, bytes.NewReader(govde))
	if err != nil {
		return nil, fmt.Errorf("istek olusturulamadi: %w", err)
	}
	r.SetBasicAuth(o.kullanici, o.parola)
	if govde != nil {
		r.Header.Set("Content-Type", "application/json")
	}

	// zamanAsimi, ucun turune gore sabit bir varsayilan (ingest/sorgu/silme).
	// o.istemci'nin bir KOPYASI uzerinde ayarlaniyor ki es zamanli cagrilar
	// (Ingest 15sn, Ara 10sn, AraligiSil 30sn) birbirinin Timeout'unu
	// EZMESIN. Testler gercek zaman asimini beklemek yerine
	// o.istemci.Transport'a bir RoundTripper enjekte eder (bkz.
	// storage/testler_test.go).
	istemci := *o.istemci
	istemci.Timeout = zamanAsimi

	yanit, err := istemci.Do(r)
	if err != nil {
		return nil, fmt.Errorf("openobserve'e ulasilamadi: %w", err)
	}
	defer yanit.Body.Close()

	b := new(bytes.Buffer)
	if _, err := b.ReadFrom(yanit.Body); err != nil {
		return nil, fmt.Errorf("yanit okunamadi: %w", err)
	}

	if yanit.StatusCode < 200 || yanit.StatusCode >= 300 {
		// Govdedeki "code" alanini AYRICA cikariyoruz: HTTP durum kodu
		// (orn. 400) birden fazla farkli anlama gelebiliyor -- "arama
		// yapilan stream henuz olusturulmadi" (code 20002, veri yok
		// demek) ile gercek bir sorgu hatasi (orn. gecersiz zaman
		// araligi) ikisi de 400 donuyor. Ara() bu ikisini AYIRT ETMEK
		// zorunda (bkz. asagida govdeKodu), duz metin karsilastirmasi
		// (HTTP govdesinde "not found" arama gibi) kirilgan olurdu --
		// mesaj metni surumler arasi degisebilir, kod alani sabit.
		var govdeYaniti struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		}
		mesaj := strings.TrimSpace(b.String())
		if json.Unmarshal(b.Bytes(), &govdeYaniti) == nil && govdeYaniti.Code != 0 {
			return nil, &observeHatasi{httpKod: yanit.StatusCode, govdeKodu: govdeYaniti.Code, mesaj: mesaj}
		}
		return nil, fmt.Errorf("openobserve %d: %s", yanit.StatusCode, mesaj)
	}
	return b.Bytes(), nil
}

// observeHatasi, OpenObserve'un JSON govdesindeki "code" alanini tasiyan
// bir HTTP hatasi. Ara() bu alana bakarak "stream henuz yok" (20002,
// veri kaybi degil) ile gercek hatalari ayirt eder -- bkz. asagida
// aramaStreamYokKodu.
type observeHatasi struct {
	httpKod   int
	govdeKodu int
	mesaj     string
}

func (e *observeHatasi) Error() string {
	return fmt.Sprintf("openobserve %d: %s", e.httpKod, e.mesaj)
}

// aramaStreamYokKodu, OpenObserve'un (v0.92.2, adim 0 olcumu) hic ingest
// edilmemis bir stream'e _search yapilinca dondugu govde kodu:
//
//	HTTP 400 {"code":20002,"message":"Search stream not found: dns_queries"}
//
// Taze bir kurulumda ilk DNS sorgusu ingest edilmeden panel bu hatayi
// alir. Bu VERI KAYBI degil -- henuz veri YOK demektir; Ara() bunu bos
// sonuc olarak ele alir (bkz. asagida).
const aramaStreamYokKodu = 20002

// AramaSonucu, _search ucunun bize gereken alanlari.
type AramaSonucu struct {
	Hits      []map[string]any `json:"hits"`
	Total     int              `json:"total"`
	IsPartial bool             `json:"is_partial"`
}

// Ara, SQL sorgusunu calistirir.
//
// Zaman araligi ZORUNLU: verilmezse OpenObserve tum veriyi tarar.
// Mikrosaniye cinsinden gonderiliyor.
func (o *ObserveIstemci) Ara(sql string, baslangic, bitis time.Time, limit, offset int) (*AramaSonucu, error) {
	istek := map[string]any{
		"query": map[string]any{
			"sql":        sql,
			"start_time": baslangic.UnixMicro(),
			"end_time":   bitis.UnixMicro(),
			"from":       offset,
			"size":       limit,
		},
	}
	govde, err := json.Marshal(istek)
	if err != nil {
		return nil, fmt.Errorf("sorgu kodlanamadi: %w", err)
	}

	url := fmt.Sprintf("%s/api/%s/_search", o.adres, o.org)
	yanit, err := o.istek(http.MethodPost, url, govde, sorguZamanAsimi)
	if err != nil {
		var oe *observeHatasi
		if errors.As(err, &oe) && oe.govdeKodu == aramaStreamYokKodu {
			// Stream henuz olusturulmadi (hic ingest edilmemis): veri
			// yok demek, hata degil. Taze kurulumda ilk DNS sorgusu
			// gelmeden panel hata gostermemeli -- bos gostermeli.
			return &AramaSonucu{}, nil
		}
		return nil, err
	}

	var s AramaSonucu
	if err := json.Unmarshal(yanit, &s); err != nil {
		return nil, fmt.Errorf("arama yaniti cozumlenemedi: %w", err)
	}

	// is_partial: OpenObserve kismi sonuc donebiliyor (adim 0 olcumu).
	// Sayima veya listelemeye dayanan hicbir karar eksik veriyle
	// alinmamali -- sessizce yanlis rakam gostermektense hata veriyoruz.
	if s.IsPartial {
		return nil, fmt.Errorf("openobserve kismi sonuc dondu, sorgu guvenilir degil")
	}
	return &s, nil
}

// SaatBasinaYuvarla, zamani saat basina ASAGI yuvarlar.
//
// data_by_time_range yalnizca dakika ve saniyesi sifir olan sinir kabul
// ediyor (adim 0'da hata mesajindan ogrenildi, belgede yok):
//
//	"Error# Start time must be with zero minute and second"
//
// Yuvarlama ASAGI olmali: yukari yuvarlamak, saklama penceresi ICINDEKI
// veriyi silmek demek olurdu.
func SaatBasinaYuvarla(t time.Time) time.Time {
	return t.Truncate(time.Hour)
}

// AraligiSil, verilen zaman araligindaki kayitlari silmek icin bir is
// baslatir ve is numarasini doner.
//
// Silme ERTELENMIS: is kuyruga alinir, dosyalar en erken 1 saat sonra
// gider (ZO_COMPACT_DELETE_FILES_DELAY_HOURS 1'den kucuk olamaz). Bu
// yuzden cagiran isin bitmesini BEKLEMIYOR -- bekleyecek bir sey yok.
func (o *ObserveIstemci) AraligiSil(stream string, baslangic, bitis time.Time) (string, error) {
	bas := SaatBasinaYuvarla(baslangic)
	bit := SaatBasinaYuvarla(bitis)
	if !bas.Before(bit) {
		return "", nil // yuvarlandiktan sonra silinecek tam saat kalmadi
	}

	url := fmt.Sprintf("%s/api/%s/streams/%s/data_by_time_range?start=%d&end=%d",
		o.adres, o.org, stream, bas.UnixMicro(), bit.UnixMicro())

	yanit, err := o.istek(http.MethodDelete, url, nil, silmeZamanAsimi)
	if err != nil {
		return "", err
	}

	var y struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(yanit, &y); err != nil {
		return "", fmt.Errorf("silme yaniti cozumlenemedi: %w", err)
	}
	return y.ID, nil
}

// --------------------------------------------------------------------
// sorgu.go
// --------------------------------------------------------------------

// OpenObserve SQL uretimi.
//
// Neden elle kacis: _search ucu parametreli sorgu KABUL ETMIYOR, yalnizca
// duz SQL metni aliyor. Bu yuzden her kullanici girdisi sqlMetin'den
// gecmek ZORUNDA -- atlanan tek yer enjeksiyon acigidir. SQL parcalari
// (histogram()'un araligi gibi) beyaz listeden alinir.

// sqlMetin, degeri tek tirnakli SQL sabitine cevirir.
//
// TEK TIRNAK VE TERS BOLU birlikte ikileniyor. Tek tirnak tek basina
// YETMEZ: alttaki ayristirici (DataFusion / sqlparser-rs) tek tirnakli
// literal icinde ters bolu kacisini onurlandiriyorsa "\'" dizisi
// literali KAPATIR ve kalan metin SQL'e donusur. "\' OR 1=1 --" gibi
// bir girdi WHERE'i "(kapsam AND ulke) OR TRUE" haline getirir; kapsami
// daraltilmis bir izleyici herkesin gecmisini gorurdu.
//
// Lehcenin ters boluyu gercekten kacis sayip saymadigi ONEMSIZ: ikilemek
// her iki durumda da dogru sonuc verir. Bedeli, alan adlarinda zaten hic
// gecmeyen bir karakterin iki katina cikmasi.
//
// NOT: LIKE kaliplari bunu KULLANMAZ, sqlLikeMetin'i kullanir --
// buradaki ters bolu ikilemesi LIKE kacisini bozardi (bkz. asagisi).
func sqlMetin(v string) string {
	return "'" + sqlKacisi.Replace(v) + "'"
}

// sqlKacisi, ES ZAMANLI degistirme yapar: ardisik iki ReplaceAll
// birbirinin ciktisini yeniden isleyip bozabilirdi.
var sqlKacisi = strings.NewReplacer("'", "''", `\`, `\\`)

// sqlLikeMetin, ZATEN likeKacis'ten gecmis bir LIKE kalibini tek tirnakli
// sabite cevirir. sqlMetin'den farki: ters boluyu IKILEMEZ.
//
// Neden ayri: LIKE kacis karakteri ters bolu olmak ZORUNDA (OpenObserve
// baskasini reddediyor) ve DataFusion metin literalinde ters boluyu
// kacis SAYMAZ -- yani kalibin motora TEK ters boluyla ulasmasi gerekir.
// sqlMetin'den gecirilseydi "\%" literalde "\\%" olur, motor bunu
// "kacislanmis ters bolu + JOKER %" diye okurdu; kullanicinin aradigi
// "50%" yine tum kayitlari getirirdi.
//
// GUVENLIK: sqlMetin'in ters bolu ikilemesi burada KAYBOLMUYOR, yalnizca
// yer degistiriyor -- likeKacis kullanicidan gelen her ters boluyu zaten
// ikiliyor (`\` -> `\\`). Dolayisiyla "\' OR 1=1 --" girdisi burada da
// "\\” OR 1=1 --" olur: ters bolu kacisini onurlandiran bir ayristirici
// icin "\\" tek ters bolu, "”" ise kacislanmis tirnaktir; literal
// KAPANMAZ. sqlMetin yorumundaki tehdit modeli aynen gecerli kaliyor.
func sqlLikeMetin(v string) string {
	return "'" + strings.ReplaceAll(v, "'", "''") + "'"
}

// sqlListe, adres listesini (a,b,c) bicimine cevirir.
func sqlListe(v []string) string {
	parcalar := make([]string, 0, len(v))
	for _, s := range v {
		parcalar = append(parcalar, sqlMetin(s))
	}
	return "(" + strings.Join(parcalar, ",") + ")"
}

// kosullar, ortak WHERE parcalarini uretir.
func kosullar(clientIP, decision, qnameLike string, only, gizli, exclude []string) []string {
	var w []string
	if clientIP != "" {
		w = append(w, "client_ip = "+sqlMetin(clientIP))
	}
	if decision != "" {
		w = append(w, "decision = "+sqlMetin(decision))
	}
	if qnameLike != "" {
		// likeKacis, LIKE kalibinda joker anlami tasiyan karakterleri kacislar.
		// Bu sayede kullanici "50%" aramasi tam metni bulur, her kaydi degil.
		//
		// ESCAPE karakteri TEK ters bolu olmak zorunda. OpenObserve baska
		// bir karakteri ("LIKE does not support escape_char other than
		// the backslash") ve iki karakterlik bir literali ("Invalid
		// escape character ... Expected a single char") reddediyor.
		// Eskiden '!' yaziliyordu; sonucu, qname ile suzen HER sorgunun
		// (panelin "Alan adi" filtresi, kural onizlemesi) HTTP 400
		// almasiydi -- arama fiilen hic calismiyordu.
		w = append(w, "qname LIKE "+sqlLikeMetin("%"+likeKacis(qnameLike)+"%")+` ESCAPE '\'`)
	}
	// Kapsam ve gizleme SUNUCU tarafinda ekleniyor; istemciden gelen
	// parametre bunlari deldiremez.
	if len(only) > 0 {
		w = append(w, "client_ip IN "+sqlListe(only))
	}
	if len(gizli) > 0 {
		w = append(w, "client_ip NOT IN "+sqlListe(gizli))
	}
	if len(exclude) > 0 {
		w = append(w, "client_ip NOT IN "+sqlListe(exclude))
	}
	return w
}

func whereEkle(q string, w []string) string {
	if len(w) == 0 {
		return q
	}
	return q + " WHERE " + strings.Join(w, " AND ")
}

// kayitSorgusu, kayit listesi sorgusunu uretir.
func kayitSorgusu(f QueryFilter) string {
	q := `SELECT _timestamp, client_ip, qname, base_domain, qtype, rcode, ` +
		`answers, country_code, category, service, decision, rule_id, latency_ms FROM "dns_queries"`
	w := kosullar(f.ClientIP, f.Decision, f.QNameLike, f.OnlyIPs, f.GizliIPs, nil)

	// Ulke kosulu kosullar()'a DEGIL buraya eklendi: o fonksiyon yedi
	// cagirana ortak olan parcalari uretiyor ve ulke yalnizca kayit
	// listesini ilgilendiriyor. Yedinci konumsal parametre eklemek tum
	// cagiranlari kirletirdi.
	//
	// sqlMetin ZORUNLU: _search parametreli sorgu kabul etmiyor, deger
	// dogrudan SQL metnine gomuluyor (bkz. dosya basi yorumu).
	if f.Country != "" {
		w = append(w, "country_code = "+sqlMetin(strings.ToUpper(f.Country)))
	}

	q = whereEkle(q, w)
	return q + " ORDER BY _timestamp DESC"
}

// cihazSorgusu, cihaz basina sayim ve son gorulme.
//
// Isim BURADA YOK: device_names SQLite'ta duruyor ve birlestirme Go'da
// yapiliyor. Sebep degismedi -- isim kaydin degil cihazin ozelligi.
func cihazSorgusu(f DeviceFilter) string {
	q := `SELECT client_ip, count(*) AS adet, max(_timestamp) AS son ` +
		`FROM "dns_queries"`
	q = whereEkle(q, kosullar("", "", "", f.OnlyIPs, f.GizliIPs, f.ExcludeIPs))
	return q + " GROUP BY client_ip ORDER BY adet DESC"
}

// kovaBeyazListe, kovaSorgusu'nun kabul ettigi histogram araliklarinin TEK
// kaynagi -- panelin guncel pencere genislikleri. Paket seviyesinde tutulur
// (fonksiyon icinde degil) ki bucketFor/bucketEtiket'in (store.go) URETTIGI
// her deger BUNA karsi test edilebilsin: bkz. testler_test.go:
// TestBucketEtiketHerZamanBeyazlistede. Bu iki yer birbirinden BAGIMSIZ
// duplike bir liste tutsaydi, biri guncellenip digeri unutulunca test bunu
// yakalayamazdi -- ayni kaynagi paylasmalari sart.
var kovaBeyazListe = map[string]bool{
	"5m":  true,
	"15m": true,
	"1h":  true,
	"6h":  true,
}

// kovaSorgusu, zaman ekseni icin histogram sorgusu.
//
// Kova etiketi SQL parcasi, deger degil: histogram()'un araligi saat dilimi
// kodu ("5m" gibi). Beyaz liste ile sinirlanir; panel 5m, 15m, 1h, 6h
// kullanir. Kova etiketi METIN donuyor ("2026-08-20T08:15:00", saat dilimi
// yok) -- adim 0 olcumu. Cagiran UTC kabul edip yerele cevirecek.
func kovaSorgusu(f StatsFilter, kova string) string {
	if !kovaBeyazListe[kova] {
		// Bilinmeyen araligi sessiz kalmayip 1h varsayilan sec.
		kova = "1h"
	}
	q := fmt.Sprintf(
		`SELECT histogram(_timestamp, '%s') AS kova, count(*) AS adet FROM "dns_queries"`,
		kova)
	q = whereEkle(q, kosullar(f.ClientIP, "", "", f.OnlyIPs, f.GizliIPs, f.ExcludeIPs))
	return q + " GROUP BY kova ORDER BY kova"
}

// kovaZamani, histogram etiketini zamana cevirir.
func kovaZamani(etiket string) (time.Time, error) {
	return time.ParseInLocation("2006-01-02T15:04:05", etiket, time.UTC)
}

// patlamaYaricapiSorgusu, "bu kural neleri kapatacak" onizlemesi
// (OlasiEslesmeler) icin ADAY qname'leri (adet ile) getirir.
//
// Aday havuzu BILEREK GENIS tutulur: SQL tarafinda yalniz KABA bir LIKE
// filtresi var (hedef metni GECEN qname'ler). KESIN daraltma -- ozellikle
// "benzeri" modu icin PSL kimlik etiketi sinirlamasi -- SQL'in ifade
// edemeyecegi bir mantik oldugu icin Go tarafinda, OlasiEslesmeler
// icinde yapilir.
func patlamaYaricapiSorgusu(hedef string, gizli []string) string {
	q := `SELECT qname, count(*) AS adet FROM "dns_queries"`
	q = whereEkle(q, kosullar("", "", hedef, nil, gizli, nil))
	return q + " GROUP BY qname ORDER BY adet DESC"
}

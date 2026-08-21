// OpenObserve istemcisi: ingest, arama ve zaman araligi silme.
//
// Neden standart kutuphane: proje "yeni bagimlilik eklemeden" ilkesini
// koruyor ve ihtiyacimiz olan sey duz JSON uzerinden birkac HTTP cagrisi.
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
	// storage/kuyruk_test.go).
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

package geoflag

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// mmdbAzamiBoyut, arsivden cikarilacak .mmdb icin ust sinir.
//
// Neden gerekli: tar girisinin bildirdigi boyuta guvenip sinirsiz okumak,
// bozuk ya da kotu niyetli bir arsivin bellegi tuketmesine izin verirdi
// (zip bombasi). GeoLite2-Country bugun ~9 MB; 128 MB fazlasiyla genis bir
// tavan ama sinirsiz DEGIL.
const mmdbAzamiBoyut = 128 << 20

// mmdbCikar, MaxMind'in .tar.gz arsivinden .mmdb icerigini cikarir.
//
// Arsivin yapisi: GeoLite2-Country_<TARIH>/GeoLite2-Country.mmdb, yaninda
// COPYRIGHT.txt ve LICENSE.txt. Dizin adindaki TARIH her yayinda degistigi
// icin sabit bir yol aranamaz -- uzantiya bakiyoruz.
//
// Icerik bellege aliniyor, diske akitilmiyor: cagiran (Indir) once yeni
// veriyi DOGRULUYOR, ancak gecerliyse mevcut dosyanin ustune yaziyor.
// Bozuk bir indirme calisan kurulumu bozmamali.
func mmdbCikar(r io.Reader) ([]byte, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("arsiv acilamadi (gzip): %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		basli, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("arsiv okunamadi (tar): %w", err)
		}

		// Typeflag kontrolu ONEMLI: adi ".mmdb" ile biten bir DIZIN
		// girisi (bozuk ya da kotu niyetli arsiv) icerik sanilmamali --
		// okunacak bir govdesi yoktur, sessizce bos icerik dondururdu.
		if basli.Typeflag != tar.TypeReg {
			continue
		}
		if !strings.HasSuffix(strings.ToLower(basli.Name), ".mmdb") {
			continue
		}

		icerik, err := io.ReadAll(io.LimitReader(tr, mmdbAzamiBoyut+1))
		if err != nil {
			return nil, fmt.Errorf("mmdb okunamadi: %w", err)
		}
		if len(icerik) > mmdbAzamiBoyut {
			return nil, fmt.Errorf("mmdb beklenenden buyuk (>%d bayt)", mmdbAzamiBoyut)
		}
		return icerik, nil
	}

	return nil, errors.New("arsivde .mmdb dosyasi yok")
}

// ------------------------------------------------------------- indirme (HTTP)

const (
	// VarsayilanSurum, City degil COUNTRY: yalnizca ulke kodu/bayrak
	// gerekiyor. Country veritabani cok daha kucuk (birkac MB), yuklenme
	// suresi ve bellek ayak izi dusuk, agac derinligi az.
	VarsayilanSurum = "GeoLite2-Country"

	// indirmeAdresi, MaxMind'in hesap kimligi + lisans anahtariyla Temel
	// Kimlik Dogrulamasi kullanan guncel ucu.
	indirmeAdresi = "https://download.maxmind.com/geoip/databases"

	// indirmeZamanAsimi, tum indirme icin ust sinir. Guncelleme haftada
	// bir calisan arka plan isi; DNS yolunu etkilemez ama sonsuza kadar
	// asili kalmamali.
	indirmeZamanAsimi = 2 * time.Minute
)

// Guncelleyici, GeoLite2 veritabanini MaxMind'den indirir.
//
// Kimlik bilgisi (HesapID + Anahtar) DISARIDAN veriliyor: bu paket dosya
// ya da ortam degiskeni okumaz. Sir yonetimi cagiranin (querylog) isi ve
// orada zaten tek bir desen var (bkz. querylog/kimlik.go).
type Guncelleyici struct {
	HesapID string
	Anahtar string
	Surum   string // bos ise VarsayilanSurum

	// adres ve istemci yalnizca TEST icin degistirilebilir; uretimde
	// sifir degerleri kullanilir.
	adres   string
	istemci *http.Client
}

func (g *Guncelleyici) surum() string {
	if g.Surum == "" {
		return VarsayilanSurum
	}
	return g.Surum
}

// Indir, veritabanini indirip .mmdb icerigini BELLEKTE doner.
//
// Diske YAZMAZ ve calisan cozumleyiciye dokunmaz -- bunlar cagiranin isi.
// Sebep: bozuk bir indirme calisan kurulumu bozmamali. Cagiran once icerigi
// dogrular (OpenBytes), ancak gecerliyse devreye alir ve diske yazar.
func (g *Guncelleyici) Indir(ctx context.Context) ([]byte, error) {
	// Kimlik yoksa aga hic cikma: MaxMind kimliksiz istegi 401 ile
	// reddederdi, ama bosuna istek atmak hem gurultu hem de (tekrarlanan
	// guncelleme dongusunde) gereksiz oran tuketimi.
	if g.HesapID == "" || g.Anahtar == "" {
		return nil, errors.New("maxmind hesap kimligi veya lisans anahtari yok")
	}

	ctx, iptal := context.WithTimeout(ctx, indirmeZamanAsimi)
	defer iptal()

	adres := g.adres
	if adres == "" {
		adres = indirmeAdresi
	}
	tam := fmt.Sprintf("%s/%s/download?suffix=tar.gz", adres, g.surum())

	istek, err := http.NewRequestWithContext(ctx, http.MethodGet, tam, nil)
	if err != nil {
		return nil, fmt.Errorf("istek olusturulamadi: %w", err)
	}
	istek.SetBasicAuth(g.HesapID, g.Anahtar)

	istemci := g.istemci
	if istemci == nil {
		istemci = http.DefaultClient
	}
	cevap, err := istemci.Do(istek)
	if err != nil {
		// url.Error, istegin URL'sini hata metnine koyar. Anahtar
		// SORGU DIZESINDE DEGIL Authorization basliginda gittigi icin
		// buraya sizmaz -- eski "?license_key=" bicimi secilseydi
		// sizardi. Bu, adres bicimini secmenin gerekcelerinden biri.
		return nil, fmt.Errorf("indirme basarisiz: %w", err)
	}
	defer cevap.Body.Close()

	if cevap.StatusCode != http.StatusOK {
		// Govde OKUNMUYOR ve hataya KONULMUYOR: MaxMind'in hata govdesi
		// istegi yansitabilir. Yalnizca durum kodu bildiriliyor.
		return nil, fmt.Errorf("indirme reddedildi: HTTP %d (%s surumu, hesap kimligi/lisans anahtarini kontrol et)",
			cevap.StatusCode, g.surum())
	}

	return mmdbCikar(cevap.Body)
}

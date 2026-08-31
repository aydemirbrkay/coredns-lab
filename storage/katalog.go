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
package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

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
// Haritada OLMAYAN gruplar (gambling, hosting, cdn, ai) BILEREK ice
// aktarilmiyor: plan bolum 4'te kapsam disi birakildilar. Ozellikle "cdn"
// grubu tehlikeli olurdu -- Cloudflare/Akamai gibi genel altyapiyi bir
// kategoriye koyup engellemek internetin buyuk bolumunu keserdi.
var gruplarKategoriler = map[string]string{
	"social_network": "sosyal_medya",
	"streaming":      "video_yayin",
	"gaming":         "oyun",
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
// Diske ya da veritabanina YAZMAZ: cagiran once sonucu degerlendirir
// (bos mu, makul mu), sonra KatalogIceAktar ile devreye alir. Bozuk bir
// indirmenin calisan siniflandirmayi bozmamasi icin.
func (k *KatalogKaynagi) Indir(ctx context.Context) ([]Servis, []KategoriGirdisi, error) {
	adres := k.Adres
	if adres == "" {
		adres = VarsayilanKatalogAdresi
	}

	ctx, iptal := context.WithTimeout(ctx, katalogZamanAsimi)
	defer iptal()

	istek, err := http.NewRequestWithContext(ctx, http.MethodGet, adres, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("katalog istegi olusturulamadi: %w", err)
	}

	istemci := k.Istemci
	if istemci == nil {
		istemci = http.DefaultClient
	}
	cevap, err := istemci.Do(istek)
	if err != nil {
		return nil, nil, fmt.Errorf("katalog indirilemedi: %w", err)
	}
	defer cevap.Body.Close()

	if cevap.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("katalog indirilemedi: HTTP %d", cevap.StatusCode)
	}

	var govde katalogGovdesi
	sinirli := http.MaxBytesReader(nil, cevap.Body, katalogAzamiBoyut)
	if err := json.NewDecoder(sinirli).Decode(&govde); err != nil {
		return nil, nil, fmt.Errorf("katalog cozulemedi: %w", err)
	}

	var servisler []Servis
	var girdiler []KategoriGirdisi
	for _, sv := range govde.BlockedServices {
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
	return servisler, girdiler, nil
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

	if err := s.ServisYaz(servisler, KaynakKatalog); err != nil {
		return 0, fmt.Errorf("katalog servisleri yazilamadi: %w", err)
	}
	if err := s.KategoriYaz(girdiler, KaynakKatalog); err != nil {
		return 0, fmt.Errorf("katalog siniflandirmalari yazilamadi: %w", err)
	}
	return len(girdiler), nil
}

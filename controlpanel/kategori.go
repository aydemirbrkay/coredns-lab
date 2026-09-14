package controlpanel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/aydemirbrkay/coredns-lab/auth"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// --------------------------------------------------------------------
// atama.go
// --------------------------------------------------------------------

// Filtre atama uclari: bir preset'in bir cihaza/gruba baglanmasi/
// kaldirilmasi. Preset TANIMI preset.go'da.

// handleFiltreAtama, bir kapsamin (cihaz/grup) guncel atamalarini doner.
func handleFiltreAtama(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	kapsamTipi := r.URL.Query().Get("kapsam_tipi")
	kapsamDegeri := r.URL.Query().Get("kapsam")

	atamalar, err := store.PresetAtamalari(kapsamTipi, kapsamDegeri)
	if err != nil {
		writeStoreErr(w, err)
		return
	}

	// Kapsam SUNUCU TARAFINDA uygulaniyor -- handleKurallar ile AYNI ilke
	// (bkz. o yorum): yalnizca CIHAZA ozel atamalar suzuluyor, grup
	// atamalari kapsam disi kalmiyor.
	kullaniciKapsam := kullaniciKapsami(r)
	suzulmus := atamalar[:0:0]
	for _, a := range atamalar {
		if a.KapsamTipi == "cihaz" && !kapsamdaMi(kullaniciKapsam, a.Kapsam) {
			continue
		}
		suzulmus = append(suzulmus, a)
	}
	atamalar = suzulmus

	if atamalar == nil {
		atamalar = []storage.PresetAtama{}
	}
	writeJSON(w, atamalar)
}

// handleFiltreAtamaYaz, bir presetin atanmasini ya da kaldirilmasini
// (preset_id null) isler.
func handleFiltreAtamaYaz(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	var govde struct {
		KapsamTipi   string `json:"kapsam_tipi"`
		Kapsam       string `json:"kapsam"`
		Kategori     string `json:"kategori"`
		PresetID     *int64 `json:"preset_id"`
		ZamanPlaniID *int64 `json:"zaman_plani_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())

	if govde.PresetID == nil {
		if err := store.AtamaKaldir(govde.KapsamTipi, govde.Kapsam, govde.Kategori); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		denetle(u.Ad, "filtre_atama_kaldir",
			fmt.Sprintf("%s:%s / %s", govde.KapsamTipi, govde.Kapsam, govde.Kategori), istemciIP(r))
	} else {
		if err := store.AtamaYap(storage.PresetAtama{
			KapsamTipi: govde.KapsamTipi, Kapsam: govde.Kapsam,
			Kategori: govde.Kategori, PresetID: *govde.PresetID,
			ZamanPlaniID: govde.ZamanPlaniID,
		}, u.Ad); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		denetle(u.Ad, "filtre_atama",
			fmt.Sprintf("%s:%s / %s -> preset %d", govde.KapsamTipi, govde.Kapsam, govde.Kategori, *govde.PresetID),
			istemciIP(r))
	}

	state.KurallariYenile()
	writeJSON(w, map[string]any{"ok": true})
}

// --------------------------------------------------------------------
// kategori.go
// --------------------------------------------------------------------

// kategorilerVarsayilanSayfa, ?limit= verilmediginde panele donulen sayfa
// boyutu: kategori basina binlerce girdi birikebiliyor (katalog), tumunu
// tek seferde cizmek DOM'u kilitler.
const kategorilerVarsayilanSayfa = 100

// Kategori/servis siniflandirmasinin panel uclari.
//
// Hepsi YONETICI gerektiriyor: siniflandirma degisikligi kategori
// kurallarinin kimi kapsadigini degistirir, yani dolayli olarak
// engellemeyi degistirir.

// handleKategoriler, siniflandirmayi ve servis listesini doner.
//
// Girdi sayisi binlerce olabilir (katalog indirildiyse ~1500). Tamamini
// gondermek yerine OZET +
// istege bagli filtre veriyoruz: panel once kategori dagilimini gosteriyor,
// kullanici bir kategoriye tiklayinca yalnizca onun girdileri isteniyor --
// o girdiler de kendi icinde `limit`/`offset` ile SAYFALANIYOR (panel
// sonsuz kaydirmayla sayfa sayfa cekiyor, bkz. controlpanel/web/app.js).
//
// "toplam" alani DEGISMEDI: hala TUM siniflandirilmis alan adi sayisi
// (ust bilgi cubugunda gosteriliyor). Suzgeçlenmis/sayfalanmis kumenin
// toplami ayri bir alanda, "girdiler_toplam", donuyor -- ikisini
// karistirmak ust bilgi cubugunu yanlis gosterirdi.
// katalogKaynakliVarMi, kaynak sayimlarinda EN AZ BIR katalog-kaynakli
// (katalog_adguard/katalog_v2fly/katalog_hagezi/katalog_metarules ya da
// eski gecis-donemi bare 'katalog') satir olup olmadigini soyler --
// panelin "hic katalog indirilmedi" bos-durumunu gostermesi icin.
func katalogKaynakliVarMi(kaynakSayimlari map[string]int) bool {
	for kaynak, sayi := range kaynakSayimlari {
		if sayi > 0 && (kaynak == storage.KaynakKatalog || strings.HasPrefix(kaynak, "katalog_")) {
			return true
		}
	}
	return false
}

func handleKategoriler(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	girdiler, toplam, err := store.KategoriGirdileri(0, 0)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	servisler, err := store.Servisler()
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	// kategoriAdlari, panelin ARTIK sabit bir sozluk (eski KATEGORI_ADLARI,
	// app.js) yerine bu ucun donduguyle katAd() cozdugu dinamik harita --
	// bkz. storage.Store.Kategoriler yorumu (10 Eylul 2026).
	kategoriAdlari, err := store.Kategoriler()
	if err != nil {
		writeStoreErr(w, err)
		return
	}

	// Kategori suzgeci: bos ise yalnizca ozet doner, girdiler bos kalir.
	suzgec := strings.TrimSpace(r.URL.Query().Get("kategori"))

	sayimlar := map[string]int{}
	kaynakSayimlari := map[string]int{}
	eslesen := []storage.KategoriGirdisi{}
	for _, g := range girdiler {
		sayimlar[g.Kategori]++
		kaynakSayimlari[g.Kaynak]++
		if suzgec != "" && g.Kategori == suzgec {
			eslesen = append(eslesen, g)
		}
	}

	limit := kategorilerVarsayilanSayfa
	if v, hata := strconv.Atoi(r.URL.Query().Get("limit")); hata == nil && v > 0 {
		limit = v
	}
	offset := 0
	if v, hata := strconv.Atoi(r.URL.Query().Get("offset")); hata == nil && v > 0 {
		offset = v
	}
	girdilerToplam := len(eslesen)
	baslangic := offset
	if baslangic > girdilerToplam {
		baslangic = girdilerToplam
	}
	// "limit" client'tan geliyor ve asiri buyuk olabilir (ornegin
	// math.MaxInt64) -- once girdilerToplam'a KIRPILMADAN "baslangic + limit"
	// toplamini almak int TASMASINA (ve dolayisiyla negatif bir "bitis"
	// degeriyle slice panige) yol acabilirdi. Bunun yerine kalan satir
	// sayisiyla sinirliyoruz, boylece toplam asla girdilerToplam'i gecmiyor.
	kalan := girdilerToplam - baslangic
	if limit > kalan {
		limit = kalan
	}
	bitis := baslangic + limit
	sayfa := eslesen[baslangic:bitis]

	if servisler == nil {
		servisler = []storage.Servis{}
	}
	writeJSON(w, map[string]any{
		"kategoriler":     sayimlar,
		"kategori_adlari": kategoriAdlari,
		"kaynaklar":       kaynakSayimlari,
		"toplam":          toplam,
		"servisler":       servisler,
		"girdiler":        sayfa,
		"girdiler_toplam": girdilerToplam,
		"katalog_hazir":   katalogKaynakliVarMi(kaynakSayimlari),
	})
}

// handleKategoriYaz, bir alan adina ELLE siniflandirma atar.
//
// "elle" en yuksek oncelikli kaynak: katalog yeniden indirildiginde bu
// duzeltme korunur (bkz. storage/kategori.go).
func handleKategoriYaz(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	var govde struct {
		Domain   string `json:"domain"`
		Kategori string `json:"kategori"`
		ServisID string `json:"servis_id"`
		// Ad, kategori icin YENI bir gorunen ad -- YALNIZCA panelde "Yeni
		// kategori" akisinda (bkz. app.js kategoriYeniAc(null)) dolu
		// gelir; mevcut bir kategoriye domain eklerken bos gecilir (adin
		// yanlislikla degistirilmesini onlemek icin -- bkz. KategoriAdiYaz,
		// verilirse UZERINE yazar).
		Ad string `json:"ad"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}
	if strings.TrimSpace(govde.Domain) == "" || strings.TrimSpace(govde.Kategori) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("alan adi ve kategori zorunlu"))
		return
	}

	if err := store.KategoriYaz([]storage.KategoriGirdisi{{
		Domain:   govde.Domain,
		Kategori: govde.Kategori,
		ServisID: govde.ServisID,
	}}, storage.KaynakElle); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	if ad := strings.TrimSpace(govde.Ad); ad != "" {
		// Ad yazimi BASARISIZ olsa bile siniflandirma zaten yazildi --
		// bu ikincil bir adim, isteğin tamamini basarisiz saymiyoruz,
		// yalniz logluyoruz.
		if err := store.KategoriAdiYaz(govde.Kategori, ad); err != nil {
			log.Warningf("kategori adi yazilamadi (%s): %v", govde.Kategori, err)
		}
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "kategori_yaz",
		fmt.Sprintf("%s -> %s", govde.Domain, govde.Kategori), istemciIP(r))

	// Siniflandirma degisti: dnsfilter trie'yi yeniden kursun. Bu satir
	// olmadan kategori kurallari eski siniflandirmayla eslesmeye devam
	// ederdi.
	state.KurallariYenile()

	writeJSON(w, map[string]any{"ok": true})
}

// handleKategoriSil, bir alan adinin siniflandirmasini kaldirir.
func handleKategoriSil(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	domain := r.PathValue("domain")
	if err := store.KategoriSil(domain); err != nil {
		if errors.Is(err, storage.ErrKategoriYok) {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "kategori_sil", domain, istemciIP(r))
	state.KurallariYenile()

	writeJSON(w, map[string]any{"ok": true})
}

// handleKategoriTopluSil, bir kategoriyi KAYNAK GOZETMEKSIZIN (gomulu/
// katalog/elle farketmez) topluca ve KALICI olarak siler ("kategoriyi
// sil" panelde bunu ifade ediyor) -- kullanici gomulu/katalog kaynakli
// bir kategoriyi hic istemiyorsa bu yol onu tamamen kaldirir ve kategori
// adi bir daha otomatik (tohumlama/katalog indirme) geri gelmez. Bkz.
// storage.KategoriKaliciSil yorumu.
func handleKategoriTopluSil(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	kategori := r.PathValue("kategori")
	silinen, err := store.KategoriKaliciSil(kategori)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "kategori_kalici_sil",
		fmt.Sprintf("%s (%d girdi)", kategori, silinen), istemciIP(r))
	state.KurallariYenile()

	writeJSON(w, map[string]any{"ok": true, "silinen": silinen})
}

// handleKategoriOneri, tek bir domain icin kategori/servis onerisi doner.
//
// "DNS sorgu kurallari" ekraninda kullanici bir domain yazarken (Grup 3.9)
// ve "Kategori ve servisler" ekranindaki "DNS Kurallari" satirinda halihazirda
// engellenmis ama siniflandirilmamis domainler icin kullanilir -- ikisi de
// AYNI ucu cagirir, farkli baglamlarda.
//
// ok=false (200, "ok":false) donmesi HATA degil: katalogda karsiligi
// olmayan bir domain icin beklenen, normal sonuc -- kullanici elle girer.
func handleKategoriOneri(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	domain := strings.TrimSpace(r.URL.Query().Get("domain"))
	if domain == "" {
		writeErr(w, http.StatusBadRequest, errors.New("domain zorunlu"))
		return
	}

	kategori, servisID, guven, ok := store.KategoriOner(domain)
	writeJSON(w, map[string]any{
		"ok":        ok,
		"kategori":  kategori,
		"servis_id": servisID,
		"guven":     guven,
	})
}

// katalogKaynagi / v2flyKaynagi, testlerin sahte bir sunucuya
// yonlendirebilmesi icin degiskenler. Uretimde sifir degerleri
// (varsayilan adresler) kullanilir.
var katalogKaynagi = &storage.KatalogKaynagi{}
var v2flyKaynagi = &storage.V2flyKaynagi{}
var hageziKaynagi = &storage.HaGeZiKaynagi{}
var turkAdfilterKaynagi = &storage.TurkAdfilterKaynagi{}

// v2flyToplamZamanAsimi, "Servis katalogunu indir" akisinin v2fly
// zenginlestirme ASAMASININ TAMAMI icin ust sinir -- denenecek servis
// sayisi yuzlerce olabilir (gomulu + AdGuard), tek tek 10s'lik zaman
// asimlari toplansa dakikalar surebilirdi. Bu asama BEST-EFFORT: sure
// dolunca ne toplandiysa YAZILIR, hata DONMEZ (bkz. handleKatalogIndir).
const v2flyToplamZamanAsimi = 60 * time.Second

// katalogYenile, AdGuard katalogunu indirip ice aktarir ve ardindan
// v2fly ile ZENGINLESTIRIR. HEM panel dugmesi (handleKatalogIndir) HEM
// arka plan zamanlayicisi (katalogZamanlayiciBaslat) bu TEK fonksiyonu
// cagirir -- HTTP'ye ozel hicbir sey (auth, denetim kaydi, writeJSON)
// burada YOK, cagiran ekliyor.
//
// Bos ya da bozuk katalog MEVCUT siniflandirmayi bozmaz: KatalogIceAktar
// bos girdiyi reddediyor ve "elle" duzeltmeler zaten daha yuksek
// oncelikte (bkz. storage/katalog.go).
//
// IKINCI ASAMA (v2fly): AdGuard ice aktarimi bittikten SONRA,
// store.KullanimdakiServisler() ile SINIRLI bir kumeye (en az bir
// kuralla fiilen kullanilan servisler -- bkz. o fonksiyonun yorumu)
// v2fly/domain-list-community'de ayni ID'li bir dosya var mi denenir;
// varsa o servisin domain listesi ZENGINLESTIRILIR. BILEREK TUM
// servisler DENENMIYOR: kullanilmayan yuzlerce servisi zenginlestirmek
// depoyu/bellegi buyutur ama HICBIR blok/izin kararini etkilemez (bkz.
// KullanimdakiServisler yorumu) -- hem ag/zaman israfi hem gereksiz
// depolama. Bu asama BEST-EFFORT: basarisiz olursa (ag sorunu, zaman
// asimi) TUM islem basarisiz SAYILMAZ -- AdGuard sonucu zaten
// yazilmis olur, v2fly sayisi 0 doner.
//
// HATA IZOLASYONU KAYNAKLAR ARASI: AdGuard, v2fly ve HaGeZi BAGIMSIZ
// denenir, biri basarisiz olsa bile digerleri ATLANMAZ. Eskiden AdGuard
// ASIMETRIKTI -- Indir/KatalogIceAktar hatasi TUM fonksiyonu erken
// `return err` ile durduruyordu, digerlerine hic sira gelmiyordu (v2fly
// kendi hatasini zaten izole ediyordu). Koda karsi dogrulanan bu
// asimetri, katalog kaynaklarinin sayisi arttikca daha sik yuzeye
// cikardi: bir kaynagin GECICI ag hatasi (timeout/500/503) o gece DIGER
// kaynaklarin da guncellenmesini engellememeli.
//
// EN AZ BIR kaynak (kismen de olsa) basariliysa fonksiyon nil hata
// doner -- caller'in (handleKatalogIndir, katalogZamanlayiciBaslat)
// state.KurallariYenile()'yi cagirmasi boylece basarili kismi kapsayan
// yeniden yuklemeyi tetikler. TUMU basarisizsa SON hata donulur.
// force=false ise AdGuard/HaGeZi ETag/Last-Modified ile KOSULLU indirir
// (bkz. storage.ConditionalGet) -- sunucu 304 donerse (icerik degismedi)
// o kaynak icin YENIDEN YAZMA YAPILMAZ, bu bir hata SAYILMAZ. force=true
// onbellegi yoksayip KOSULSUZ indirir -- olçüm/test yolunda kullanilir,
// panelin "Katalogları Yenile" dugmesi normalde force=false cagirir
// (nightly ile ayni davranis).
func katalogYenile(ctx context.Context, store *storage.Store, force bool) (servisSayisi, alanAdi, v2flyAlanAdi, hageziAlanAdi, turkAdfilterAlanAdi int, err error) {
	var herhangiBasarili bool
	var sonHata error

	servisler, girdiler, degisti, aerr := katalogKaynagi.Indir(ctx, store, force)
	if aerr != nil {
		log.Warningf("AdGuard katalogu indirilemedi (diger kaynaklar yine de denenecek): %v", aerr)
		sonHata = aerr
	} else if !degisti {
		herhangiBasarili = true // onbellek gecerli, yeniden yazmaya gerek yok -- bu bir basari
	} else if n, ierr := store.KatalogIceAktar(servisler, girdiler); ierr != nil {
		log.Warningf("AdGuard katalogu ice aktarilamadi (diger kaynaklar yine de denenecek): %v", ierr)
		sonHata = ierr
	} else {
		servisSayisi, alanAdi = len(servisler), n
		herhangiBasarili = true
	}

	if kullanimda, kerr := store.KullanimdakiServisler(); kerr != nil {
		log.Warningf("kullanimdaki servisler okunamadi (v2fly atlaniyor): %v", kerr)
	} else if len(kullanimda) > 0 {
		v2flyCtx, iptal := context.WithTimeout(ctx, v2flyToplamZamanAsimi)
		sayi, verr := store.V2flyZenginlestir(v2flyCtx, v2flyKaynagi, kullanimda)
		iptal()
		if verr != nil {
			log.Warningf("v2fly zenginlestirmesi basarisiz: %v", verr)
			sonHata = verr
		} else {
			v2flyAlanAdi = sayi
			herhangiBasarili = true
		}
	}

	hgirdiler, herr := hageziKaynagi.Indir(ctx, store, force)
	if len(hgirdiler) > 0 {
		if yerr := store.KategoriYaz(hgirdiler, storage.KaynakKatalogHaGeZi); yerr != nil {
			log.Warningf("hagezi siniflandirmalari yazilamadi: %v", yerr)
			sonHata = yerr
		} else {
			hageziAlanAdi = len(hgirdiler)
			herhangiBasarili = true
		}
	} else if herr == nil {
		herhangiBasarili = true // hicbir dosya degismedi (304) -- onbellek gecerli, bu bir basari
	}
	if herr != nil {
		// KISMI basarisizlik da olabilir (bazi dosyalar indi, bazilari
		// degil, bkz. HaGeZiKaynagi.Indir yorumu) -- hgirdiler'in DB'ye
		// yazilmasini ENGELLEMEDI (yukarida zaten yazildi), yalniz loglanir.
		log.Warningf("hagezi katalogu tam indirilemedi: %v", herr)
		if len(hgirdiler) == 0 {
			sonHata = herr
		}
	}

	tgirdiler, terr := turkAdfilterKaynagi.Indir(ctx, store, force)
	if terr != nil {
		log.Warningf("turk-adfilter katalogu indirilemedi (diger kaynaklar yine de denenecek): %v", terr)
		sonHata = terr
	} else if len(tgirdiler) == 0 {
		herhangiBasarili = true // onbellek gecerli (304) ya da bos donus -- bu bir basari
	} else if yerr := store.KategoriYaz(tgirdiler, storage.KaynakKatalogTurkAdfilter); yerr != nil {
		log.Warningf("turk-adfilter siniflandirmalari yazilamadi: %v", yerr)
		sonHata = yerr
	} else {
		turkAdfilterAlanAdi = len(tgirdiler)
		herhangiBasarili = true
	}

	if !herhangiBasarili {
		return 0, 0, 0, 0, 0, sonHata
	}
	return servisSayisi, alanAdi, v2flyAlanAdi, hageziAlanAdi, turkAdfilterAlanAdi, nil
}

// handleKatalogIndir, panelden ELLE tetiklenen katalog indirme ucu.
//
// SENKRON calisiyor (arka plana atilmiyor): kullanici dugmeye basip
// sonucu gormeli. Indirme birkac saniye surer; panel bu sure boyunca
// "indiriliyor" gosteriyor. OTOMATIK (zamanlanmis) yenileme icin bkz.
// katalogZamanlayiciBaslat -- bu iki yol AYNI katalogYenile'yi cagirir.
func handleKatalogIndir(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	servisSayisi, alanAdi, v2flyAlanAdi, hageziAlanAdi, turkAdfilterAlanAdi, err := katalogYenile(r.Context(), store, false)
	if err != nil {
		// Ag hatasi: 502. Sunucumuzun degil, dis kaynagin sorunu --
		// kullaniciya "tekrar dene" demek anlamli.
		writeErr(w, http.StatusBadGateway, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "katalog_indir",
		fmt.Sprintf("%d servis, %d alan adi (adguard) + %d alan adi (v2fly) + %d alan adi (hagezi) + %d alan adi (turk-adfilter)",
			servisSayisi, alanAdi, v2flyAlanAdi, hageziAlanAdi, turkAdfilterAlanAdi),
		istemciIP(r))

	state.KurallariYenile()

	writeJSON(w, map[string]any{
		"ok":                    true,
		"servis":                servisSayisi,
		"alan_adi":              alanAdi,
		"v2fly_alan_adi":        v2flyAlanAdi,
		"hagezi_alan_adi":       hageziAlanAdi,
		"turkadfilter_alan_adi": turkAdfilterAlanAdi,
	})
}

// metaRulesKaynagi, testlerin sahte bir sunucuya yonlendirebilmesi icin
// degisken. Uretimde sifir degeri (varsayilan adres) kullanilir.
var metaRulesKaynagi = &storage.MetaRulesKaynagi{}

// handleMetaRulesIndir, meta-rules-dat'i panelden ELLE tetikler.
//
// katalogYenile/katalogZamanlayiciBaslat'a BILEREK BAGLANMIYOR: bu
// kaynak upstream'in (v2fly+Loyalsoldier+blackmatrix7+EasyList)
// dogruluk/guncelligini miras aliyor, bizim dogrudan kontrolumuzde
// degil -- otomatik gece yenilemesine almadan once bir sure elle
// izlenip guvenilirligi degerlendirilecek (bkz.
// storage/katalog.go meta-rules bolumu, "TEMKINLI KAPSAM").
func handleMetaRulesIndir(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	girdiler, ierr := metaRulesKaynagi.Indir(r.Context(), store, false)
	if len(girdiler) == 0 && ierr != nil {
		writeErr(w, http.StatusBadGateway, ierr)
		return
	}
	if len(girdiler) > 0 {
		if werr := store.KategoriYaz(girdiler, storage.KaynakKatalogMetaRules); werr != nil {
			writeErr(w, http.StatusInternalServerError, werr)
			return
		}
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "metarules_indir", fmt.Sprintf("%d alan adi", len(girdiler)), istemciIP(r))

	state.KurallariYenile()

	govde := map[string]any{"ok": true, "alan_adi": len(girdiler)}
	if ierr != nil {
		// KISMI basarisizlik (bazi dosyalar indi, bazilari degil) --
		// zaten yazilan girdiler kalici, kullaniciya bilgi amacli
		// bildirilir, istek yine de basarili sayilir (200).
		govde["uyari"] = ierr.Error()
	}
	writeJSON(w, govde)
}

// --------------------------------------------------------------------
// preset.go
// --------------------------------------------------------------------

// Kategori preseti uclari: adlandirilmis, yeniden kullanilabilir filtre
// profillerinin CRUD'u. Atama (bir preset'i bir cihaza/gruba baglama)
// atama.go'da.

// presetYaniti, Preset'e panelin listede gosterdigi "kullanim sayisi"
// sutununu ekleyen sarma tipi. storage.Preset'e eklenmiyor: bu tumuyle
// sunum katmanina ait, hesaplanmis bir alan, veritabaninda karsiligi yok.
type presetYaniti struct {
	storage.Preset
	Kullanim int `json:"kullanim"`
}

// handlePresetler, tum presetleri kullanim sayilariyla birlikte listeler.
func handlePresetler(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	presetler, err := store.Presetler()
	if err != nil {
		writeStoreErr(w, err)
		return
	}

	atamalar, err := store.PresetAtamalari("", "")
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	sayilar := map[int64]int{}
	for _, a := range atamalar {
		sayilar[a.PresetID]++
	}

	out := make([]presetYaniti, 0, len(presetler))
	for _, p := range presetler {
		out = append(out, presetYaniti{Preset: p, Kullanim: sayilar[p.ID]})
	}
	writeJSON(w, out)
}

type presetGovde struct {
	Isim              string                `json:"isim"`
	TabanKategori     string                `json:"taban_kategori"`
	VarsayilanAksiyon string                `json:"varsayilan_aksiyon"`
	Girdiler          []storage.PresetGirdi `json:"girdiler"`
}

// handlePresetOlustur, yeni bir preset yazar.
func handlePresetOlustur(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	var govde presetGovde
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}

	id, err := store.PresetOlustur(storage.Preset{
		Isim: govde.Isim, TabanKategori: govde.TabanKategori,
		VarsayilanAksiyon: govde.VarsayilanAksiyon, Girdiler: govde.Girdiler,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "preset_olustur",
		fmt.Sprintf("%s (%s)", govde.Isim, govde.TabanKategori), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true, "id": id})
}

// handlePresetGuncelle, var olan bir preseti gunceller.
func handlePresetGuncelle(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("gecersiz preset id: %q", r.PathValue("id")))
		return
	}

	var govde presetGovde
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	if err := store.PresetGuncelle(id, storage.Preset{
		Isim: govde.Isim, TabanKategori: govde.TabanKategori,
		VarsayilanAksiyon: govde.VarsayilanAksiyon, Girdiler: govde.Girdiler,
	}, u.Ad); err != nil {
		if errors.Is(err, storage.ErrPresetYok) {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	denetle(u.Ad, "preset_guncelle", fmt.Sprintf("id=%d %s", id, govde.Isim), istemciIP(r))
	state.KurallariYenile()

	writeJSON(w, map[string]any{"ok": true})
}

// handlePresetSil, kullanimda olmayan bir preseti siler.
func handlePresetSil(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("gecersiz preset id: %q", r.PathValue("id")))
		return
	}

	if err := store.PresetSil(id); err != nil {
		if errors.Is(err, storage.ErrPresetYok) {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		if errors.Is(err, storage.ErrPresetKullanimda) {
			writeErr(w, http.StatusConflict, err)
			return
		}
		writeStoreErr(w, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "preset_sil", strconv.FormatInt(id, 10), istemciIP(r))

	writeJSON(w, map[string]any{"ok": true})
}

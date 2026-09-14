package controlpanel

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aydemirbrkay/coredns-lab/auth"
	"github.com/aydemirbrkay/coredns-lab/geoflag"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// defaultRange, "range" parametresi verilmediginde kullanilan pencere.
const defaultRange = 24 * time.Hour

// maxLimit, tek istekte donulecek en fazla kayit. Tarayiciyi bogmamak icin.
const maxLimit = 500

// maxRange ve maxOffset, tam tablo taramasini onleyen tavanlar.
//
// Onceden range yalnizca "pozitif mi" diye bakiliyordu: ?range=100000h
// 16667 kova uretip depolama katmanindaki 512 sinirina takiliyor ve 500
// donduruyordu. offset'in de tavani yoktu. Giris yapmis herhangi bir
// kullanici (izleyici dahil) derin OFFSET taramasi tetikleyebiliyordu ve
// ayni baglanti havuzu paylasildigi icin bu, kayit yazma yolunu da
// yavaslatiyordu.
const (
	maxRange  = 30 * 24 * time.Hour
	maxOffset = 100_000
)

var errNotReady = errors.New("veritabani henuz hazir degil")

// ---------------------------------------------------------------- uclar

// handleStats, metrik kartlarini ve saatlik dagilim grafigini besler.
func handleStats(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	since, err := parseRange(r, defaultRange)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	gizli, err := gizliKapsam(r, store)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	st, err := store.Stats(storage.StatsFilter{
		Since: since,
		// Bos ise tum cihazlar. Panelin ust barindaki cihaz secici bunu
		// doldurur; kartlar ve grafik birlikte suzulur.
		ClientIP:   r.URL.Query().Get("client"),
		ExcludeIPs: haricTutulacaklar(r),
		OnlyIPs:    kullaniciKapsami(r),
		GizliIPs:   gizli,
	})
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, st)
}

// handleQueries, filtreli kayit listesini doner.
//
// Filtreleme motoru burada yazilmiyor: storage.Store.Query() cihaz, karar,
// alan adi aramasi ve tarih araligini zaten destekliyor. Bu ucun tek isi URL
// parametrelerini QueryFilter yapisina cevirmek.
func handleQueries(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	q := r.URL.Query()

	limit, err := parseInt(q.Get("limit"), 100)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("limit: %w", err))
		return
	}
	if limit > maxLimit {
		limit = maxLimit
	}

	offset, err := parseInt(q.Get("offset"), 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("offset: %w", err))
		return
	}
	if offset > maxOffset {
		writeErr(w, http.StatusBadRequest,
			fmt.Errorf("offset en fazla %d olabilir", maxOffset))
		return
	}

	gizli, err := gizliKapsam(r, store)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	filter := storage.QueryFilter{
		ClientIP:  q.Get("client"),
		Decision:  q.Get("decision"),
		QNameLike: q.Get("q"),
		Limit:     limit,
		Offset:    offset,
		OnlyIPs:   kullaniciKapsami(r),
		GizliIPs:  gizli,
	}

	// Ulke kodu YAPISAL olarak dogrulaniyor. Kacislama (sqlMetin) tek
	// basina yeterli bir savunma degil: dogrulugu alttaki SQL lehcesinin
	// ters bolu davranisina bagli. "tam iki ASCII harf" kisiti lehceden
	// BAGIMSIZ ve kesin -- enjeksiyon icin gereken hicbir karakter gecemez.
	// Bedeli sifir, cunku gecerli her alpha-2 kodu zaten iki harf.
	if kod := q.Get("country"); kod != "" {
		if !ulkeKoduGecerli(kod) {
			writeErr(w, http.StatusBadRequest,
				fmt.Errorf("gecersiz ulke kodu: iki harfli olmali (ornek: TR)"))
			return
		}
		filter.Country = kod
	}

	// Zaman araligi iki bicimde verilebilir:
	//   range=24h            hazir pencere
	//   since=...&until=...  serbest aralik (tarih secicilerden)
	// Serbest aralik verilmisse hazir pencereyi ezer; ikisi ayni anda
	// uygulanirsa kullanici hangi kisitin gecerli oldugunu bilemez.
	serbest := false
	if v := q.Get("since"); v != "" {
		t, err := parseZaman(v)
		if err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("baslangic: %w", err))
			return
		}
		filter.Since = t
		serbest = true
	}
	if v := q.Get("until"); v != "" {
		t, err := parseZaman(v)
		if err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("bitis: %w", err))
			return
		}
		filter.Until = t
		serbest = true
	}
	if !filter.Since.IsZero() && !filter.Until.IsZero() && filter.Until.Before(filter.Since) {
		writeErr(w, http.StatusBadRequest,
			errors.New("bitis tarihi baslangictan once olamaz"))
		return
	}

	if !serbest && q.Get("range") != "" {
		since, err := parseRange(r, defaultRange)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		filter.Since = since
	}

	events, err := store.Query(filter)
	if err != nil {
		writeStoreErr(w, err)
		return
	}

	rows := make([]row, 0, len(events))
	for _, e := range events {
		rows = append(rows, newRow(e))
	}

	writeJSON(w, queriesResponse{
		Rows: rows,
		// Donen kayit sayisi limite esitse muhtemelen devami var. Ayri bir
		// COUNT sorgusu calistirmaktansa sayfalamayi buna gore yonetiyoruz.
		More:   len(events) == limit,
		Offset: offset,
		Limit:  limit,
	})
}

// handleDevices, kayit birakmis istemcileri doner.
func handleDevices(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	since, err := parseRange(r, defaultRange)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	gizli, err := gizliKapsam(r, store)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	devs, err := store.Devices(storage.DeviceFilter{
		Since:      since,
		ExcludeIPs: haricTutulacaklar(r),
		OnlyIPs:    kullaniciKapsami(r),
		GizliIPs:   gizli,
	})
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if devs == nil {
		devs = []storage.Device{}
	}
	writeJSON(w, devs)
}

// handleSetDeviceName, bir istemci adresine okunabilir ad atar.
//
// Panelin tek yazma ucu. "bu adres kimindi?" sorusunu cozuyor; ad ayri bir
// tabloda tutuldugu icin gecmis kayitlar yeniden yazilmiyor, okuma aninda
// birlestiriliyor.
func handleSetDeviceName(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	ip := r.PathValue("ip")
	if ip == "" {
		writeErr(w, http.StatusBadRequest, errors.New("istemci adresi verilmedi"))
		return
	}
	// Adres AYRISTIRILIYOR: onceden herhangi bir metin kabul ediliyor ve
	// device_names tablosuna sinirsiz sahte satir yazilabiliyordu. Kod
	// calistirmaz (arayuz kacis yapiyor) ama cihaz listesini, secicileri ve
	// oneri listesini copler doldurup paneli kullanilamaz hale getirirdi.
	if _, err := netip.ParseAddr(ip); err != nil {
		writeErr(w, http.StatusBadRequest,
			fmt.Errorf("gecersiz istemci adresi %q", ip))
		return
	}

	var govde struct {
		Name string `json:"name"`
	}
	// Govde kucuk; sinir koyup okuyoruz ki bozuk bir istek bellek sismesine
	// yol acmasin.
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&govde); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("govde cozulemedi: %w", err))
		return
	}

	if err := store.SetDeviceName(ip, govde.Name); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	u, _ := auth.KullaniciCtx(r.Context())
	ad := strings.TrimSpace(govde.Name)
	if ad == "" {
		ad = "(ad kaldirildi)"
	}
	denetle(u.Ad, "cihaz_adi", ip+" -> "+ad, istemciIP(r))

	writeJSON(w, map[string]string{
		"client_ip": ip,
		"name":      strings.TrimSpace(govde.Name),
	})
}

// DenetimYazici, denetim kaydina yazan fonksiyonun tipi.
type DenetimYazici func(kullanici, eylem, detay, ip string)

// denetimYazici, setup asamasinda auth deposuna baglanir; baglanmadiysa
// (testlerde) yazma sessizce atlanir.
//
// atomic.Pointer: setup reload goroutine'inden YAZIYOR, HTTP handler'lari
// ayri goroutine'lerden OKUYOR. Duz bir fonksiyon degiskeninde bu klasik
// bir veri yarisiydi; reload sirasinda ucusta bir istek varsa yarim
// okunmus fonksiyon degeri handler'da panige yol acabilirdi.
var denetimYazici atomic.Pointer[DenetimYazici]

// DenetimYaziciAyarla, denetim kaydi hedefini baglar.
func DenetimYaziciAyarla(f DenetimYazici) { denetimYazici.Store(&f) }

func denetle(kullanici, eylem, detay, ip string) {
	if f := denetimYazici.Load(); f != nil {
		(*f)(kullanici, eylem, detay, ip)
	}
}

func istemciIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// haricTutulacaklar, sayimlarin ve cihaz listesinin disinda tutulacak
// adresleri doner: varsayilan olarak sunucunun kendi adresleri.
// "?self=1" ile suzgec kapatilir.
func haricTutulacaklar(r *http.Request) []string {
	if r.URL.Query().Get("self") == "1" {
		return nil
	}
	return sunucuAdresleri
}

// handleReference, qtype/rcode aciklamalarini doner. Sayfa acilisinda bir kez
// cekilir ve onbellege alinir; her satir icin istek atilmaz.
func handleReference(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	ref, err := store.Reference()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, ref)
}

// handleStream, canli akisi Server-Sent Events ile yayinlar.
//
// WebSocket yerine SSE: tek yonlu bir akis icin yeterli, kutuphane
// gerektirmiyor ve tarayici tarafinda EventSource kopan baglantiyi
// kendiliginden yeniden kuruyor.
func handleStream(w http.ResponseWriter, r *http.Request) {
	if !state.Ready() {
		writeErr(w, http.StatusServiceUnavailable, errNotReady)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError,
			errors.New("akis desteklenmiyor"))
		return
	}

	// Es zamanli akis sayisi sinirli: her abone 256 slotluk bir kanal tutar
	// ve Publish tum aboneleri tek tek dolasir. Sinirsiz birakilirsa yetkili
	// bir kullanici yuzlerce baglanti acip sink'i yavaslatabilir; kuyruk
	// dolar ve KAYITLAR DUSMEYE baslar -- yani izleyici, kendisinin
	// izlenmesini bozabilir.
	kullanici, _ := auth.KullaniciCtx(r.Context())
	kapsam := kullanici.GorebilecegiCihazlar
	yonetici := kullanici.YoneticiMi()
	if !akisYeriAl(kullanici.ID) {
		writeErr(w, http.StatusServiceUnavailable,
			errors.New("bu hesap icin acik canli akis sayisi doldu"))
		return
	}
	defer akisYeriBirak(kullanici.ID)

	// Gizleme (Query/Stats/Devices'ta uygulanan liste) canli akista da
	// uygulanmali -- ama SADECE izleyici icin (bkz. gizliKapsam yorumu):
	// aksi halde bir izleyicinin acik SSE sekmesi gizlenen cihazin YENI
	// sorgularini akitmaya devam eder, "beni sil" talebi yalnizca gecmis
	// icin gecerli olmus olur. Yonetici HER ZAMAN goruyor.
	var gizli []string
	if !yonetici {
		var err error
		gizli, err = state.Store().GizlenenCihazlar()
		if err != nil {
			writeErr(w, http.StatusInternalServerError,
				fmt.Errorf("gizleme listesi okunamadi: %w", err))
			return
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	ch := state.Bus().Subscribe()
	defer state.Bus().Unsubscribe(ch)

	// Ara katmanlar sessiz baglantiyi kesebilir; duzenli bir yorum satiri
	// baglantiyi canli tutar. Yorumlar istemcide olay olarak gorunmez.
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()

	// Oturum yalnizca baglanti kurulurken BIR KEZ dogrulaniyordu: cikis
	// yapilsa, hesap silinse veya parola degistirilse bile acik akis tum
	// agin DNS sorgularini akitmaya devam ediyordu -- suresiz ve denetim
	// kaydina hic iz birakmadan.
	//
	// Ayni tick gizleme listesini de tazeler: akis acikken yapilan bir
	// gizleme islemi en gec bu 30 saniyede etkili olur -- oturum iptalinde
	// zaten kabul edilen gecikmeyle ayni kisit, ikinci bir ticker acmaya
	// gerek yok.
	dogrula := time.NewTicker(30 * time.Second)
	defer dogrula.Stop()

	// WriteTimeout sunucu genelinde bilerek kapali (SSE saatlerce acik
	// kalir). Son tarihi bu yuzden BAGLANTI BASINA koyuyoruz: okumayi
	// durduran bir istemcide yazma aksi halde sonsuza kadar bloklanir,
	// baglanti context'i hic tetiklenmez, Unsubscribe calismaz ve asili
	// goroutine + 256 slotluk kanal kalici olarak sizar.
	rc := http.NewResponseController(w)
	sonTarih := func() { _ = rc.SetWriteDeadline(time.Now().Add(10 * time.Second)) }

	for {
		select {
		case <-r.Context().Done():
			return

		case <-dogrula.C:
			tazeKullanici, gecerli, tazeVar := oturumHalaGecerli(r)
			if !gecerli {
				return
			}
			// Kapsami (ve rolu) da TAZELE: yonetici bir izleyicinin
			// gorebilecegi cihazlari daralttiginda, acik kalan akis eski
			// genis kapsamla yayin yapmaya devam etmemeli.
			if tazeVar {
				kapsam = tazeKullanici.GorebilecegiCihazlar
				yonetici = tazeKullanici.YoneticiMi()
			}
			// Gizli listesi role GORE tazelenir (bkz. gizliKapsam): yonetici
			// ise BOS (her zaman her seyi gorur), izleyici ise guncel gizli
			// liste. Hata olursa eski listeyle devam: akisi kesmek gizlemeyi
			// tazeleyememekten daha kotu bir sonuc olurdu. Bir sonraki
			// tick'te tekrar denenir.
			if yonetici {
				gizli = nil
			} else if yeni, err := state.Store().GizlenenCihazlar(); err == nil {
				gizli = yeni
			}

		case <-ping.C:
			sonTarih()
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()

		case e, open := <-ch:
			if !open {
				return
			}
			// Canli akis da kapsamli: aksi halde kullanici goremeyecegi
			// cihazlarin sorgularini SSE uzerinden izleyebilirdi. Ayrica
			// gizlenen cihazlar da suzuluyor (bkz. yukaridaki gizli listesi).
			if !kapsamdaMi(kapsam, e.ClientIP) || ipListesinde(gizli, e.ClientIP) {
				continue
			}
			b, err := json.Marshal(newRow(e))
			if err != nil {
				continue
			}
			sonTarih()
			// id: alani SSE'nin standart yeniden-baglanma alani (bkz.
			// https://html.spec.whatwg.org/#server-sent-events). Bu akis
			// Last-Event-ID'yi henuz OKUMUYOR (EventBus kalici bir GUNLUK
			// degil, yalniz o an abone olanlara yayin yapan bellek-ici bir
			// dagitici -- kopan bir baglantinin kacirdigi olaylari GERI
			// OYNATACAK bir kaynak yok). id yine de yaziliyor ki istemci
			// TARAYICININ KENDI otomatik yeniden baglanmasinda gonderecegi
			// Last-Event-ID en azindan DOGRU ve ARTAN kalsin -- ileride
			// (bkz. M8/M11 sonrasi) gercek bir olay gunlugu eklenirse
			// kaldigi yerden devam etme buradan baslar.
			if _, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", e.TS.UnixNano(), b); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// handleDeleteDeviceQueries, tek bir cihazin sorgu gecmisini IZLEYICI
// ROLUNDEN GORUNURLUKTEN KALDIRIR.
//
// "Beni sil" talebinin teknik karsiligi. Cihaz ADI korunuyor: kullanici
// gecmisin silinmesini istedi, cihazin tanimlanmasini degil.
//
// DIKKAT: bu artik fiziksel silme DEGIL VE YONETICIYI ETKILEMEZ (bkz.
// gizliKapsam). dns_queries OpenObserve'de ve orada silme ERTELENMIS (bkz.
// storage.Store.EskiKayitlariSil). Cihaz gizleme listesine eklenir ve
// SADECE izleyici rolunun okuma sorgularindan ANINDA dislanir -- yonetici
// (loglari fiilen incelemesi gereken kisi) HER ZAMAN gorur. Gercek silme
// saklama suresi dolunca kendiliginden olur. Yanit metni bunu ACIKCA
// soylemeli -- "silindi" DEMEMELI, aksi halde kullanici veriye hala
// erisilebildigini bilmeden yanlis bir guvence hissine kapilir.
func handleDeleteDeviceQueries(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	ip := r.PathValue("ip")
	if _, err := netip.ParseAddr(ip); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("gecersiz istemci adresi %q", ip))
		return
	}

	if _, err := store.CihazGecmisiniSil(ip); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	// Gizleme islemi MUTLAKA denetime dussun: gecmisi gorunmez kilan bir
	// yetkinin izi kalmali.
	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "gecmis_gizle", ip, istemciIP(r))

	writeJSON(w, map[string]any{
		"client_ip": ip,
		"mesaj":     "izleyici rolunden gorunurlukten kaldirildi (yonetici gormeye devam eder), en gec saklama suresi sonunda diskten silinir",
	})
}

// handleHiddenDevices, su anda gizli olan cihazlarin IP listesini doner.
//
// Yonetici yetkisi ister (bkz. setup.go): gizli IP listesi basli basina
// gizlilik acisindan hassas bir sey -- listenin kendisi "kim gecmisini
// gizletti" sorusunun cevabi. Izleyici rolunun bunu gormesi gizlemenin
// amacini kismen bosa cikarir.
//
// Bu uc olmadan gizleme GERI ALINAMAZ bir islem gibi davraniyordu: cihaz
// Devices() listesinden dustugu icin yonetici onu gorup GizlemeyiKaldir
// cagirmak icin gereken IP'yi bile bulamiyordu.
func handleHiddenDevices(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	gizli, err := store.GizlenenCihazlar()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// Kapsam SUNUCU TARAFINDA uygulaniyor -- Stats/Devices/Query ile AYNI
	// ilke (bkz. kullaniciKapsami yorumu). Onceden bu uc tum gizli cihaz
	// IP'lerini kapsami daraltilmis bir yoneticiye de gosteriyordu; gizli
	// IP listesi basli basina hassas oldugu icin bu bir sizinti.
	kapsam := kullaniciKapsami(r)
	out := make([]string, 0, len(gizli))
	for _, ip := range gizli {
		if kapsamdaMi(kapsam, ip) {
			out = append(out, ip)
		}
	}
	writeJSON(w, map[string]any{"cihazlar": out})
}

// handleUnhideDevice, CihaziGizle ile gorunurlukten kaldirilmis bir cihazi
// Query/Stats/Devices ve canli akista TEKRAR GORUNUR yapar.
//
// "Beni sil" talebi geri alinabilir olmali: yanlislikla (ya da kotu niyetle)
// gizlenen bir cihaz bu uc olmadan panelden kalici olarak kaybolurdu.
//
// DIKKAT: bu "geri yukleme" DEGIL. Saklama suresi icinde kalan kayitlar
// tekrar gorunur olur; suresi dolup diskten zaten silinmis olanlar GERI
// GELMEZ (bkz. storage.Store.EskiKayitlariSil). Yanit metni fazla vaat
// etmemeli.
func handleUnhideDevice(w http.ResponseWriter, r *http.Request) {
	store, err := readyStore()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}

	ip := r.PathValue("ip")
	if _, err := netip.ParseAddr(ip); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("gecersiz istemci adresi %q", ip))
		return
	}

	if err := store.GizlemeyiKaldir(ip); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	// Gizleme denetime dusuyorsa geri alma da dusmeli: aksi halde denetim
	// izi tek tarafli kalir ve "bu veri neden yeniden gorundu" sorusu
	// cevapsiz kalir.
	u, _ := auth.KullaniciCtx(r.Context())
	denetle(u.Ad, "gecmis_goster", ip, istemciIP(r))

	writeJSON(w, map[string]any{
		"client_ip": ip,
		"mesaj": "cihaz yeniden gorunur; saklama suresi icinde kalan kayitlar " +
			"goruntulenir, suresi dolup diskten silinmis olanlar geri gelmez",
	})
}

// handleHealth, isletim sayaclarini doner.
//
// Onceden written/dropped/failed hicbir ucdan gorunmuyordu: kuyruk tasip
// kayit dustugunde operatorun bunu gorebilecegi tek yer log satiriydi.
// "buffer degerini artir" sinyali artik panelden okunabiliyor.
//
// "kuyruklanan" ile "basarisiz" AYRI alanlar: kuyruklanan, OpenObserve'e
// ulasilamayip diske yazilan (GERCEKTEN kaybolmayan, sonra gonderilecek)
// kayitlari sayar. Ikisi birlestirilseydi kuyruk gorevini tam olarak yaptigi
// anda panel yaniltici bicimde "kayit kayboluyor" gosterirdi.
func handleHealth(w http.ResponseWriter, r *http.Request) {
	yazilan, dusen, basarisiz, kuyruklanan := state.SinkSayaclari()
	akisSayisi, akisHesap := AkisSayilari()
	udpHatasi, udpDestekleniyor := state.UDPSayaclari()

	govde := map[string]any{
		"veritabani_hazir": state.Ready(),
		"kayit": map[string]uint64{
			"yazilan":     yazilan,
			"dusen":       dusen, // kuyruk dolu oldugu icin atilan
			"basarisiz":   basarisiz,
			"kuyruklanan": kuyruklanan, // openobserve'e ulasilamadi, diskte bekliyor -- kayip degil
			// K2: kuyruk tahliyesinde 3 basarisiz denemeden sonra kalici
			// silinen dosya sayisi -- GERCEK kayip, once yalnizca logdaydi.
			"tahliye_dusen": state.TahliyeSayaclari(),
			// K4: alt eklentide panik olup buraya kadar yukselen sorgu
			// sayisi -- GERCEK kayip, once hicbir sayacta yoktu.
			"panik": state.PanikSayaclari(),
		},
		"canli_akis": map[string]int{
			"acik_baglanti": akisSayisi,
			"hesap":         akisHesap,
		},
		// Cekirdek UDP giris hatasi: UDP alma tamponu tastiginda paketler
		// surece HIC ULASMADAN dusuyor -- yukaridaki "kayit" sayaclarinin
		// HICBIRI bunu goremez (bkz. docs/mimari-denetim-2026-09-06.md
		// Bulgu 3). SISTEM GENELI bir sayac: mutlak degeri "kac DNS
		// sorgusu kayboldu" DEGIL, yuk altindaki FARKI anlamlidir.
		//
		// "destekleniyor" alani SART: 0 hata ile "olculemiyor" ayirt
		// edilemezse arayuz kor noktayi kapatilmis gibi gosterir.
		"udp": map[string]any{
			"giris_hatasi":  udpHatasi,
			"destekleniyor": udpDestekleniyor,
		},
		// Kural motoru olcumu: kac kural yuklu, trie kac dugume cikti,
		// son yukleme ne kadar surdu. Bu sayilar FiltreDurumu icinde
		// ZATEN vardi ama hicbir uctan okunamiyordu -- "kural sayisi
		// buyudugunde bellekte ne oluyor" sorusunun canli cevabi yoktu
		// (bkz. docs/mimari-denetim-2026-09-06.md Bulgu 4). dnsfilter
		// Corefile'da degilse SIFIR doner, alan yine de bulunur.
		"kural_motoru":              state.KuralMotoru(),
		"argon2_zirve_eszamanlilik": auth.ArgonZirve(),
		// Saklama suresi: "verim ne kadar duruyor" sorusunun cevabi.
		// 0 = temizlik kapali (kayitlar suresiz durur).
		"saklama_saat": state.Saklama().Hours(),
	}

	// Kuyruk durumu: OpenObserve'e ulasilamayinca kayitlar diske yazilir
	// (kayip DEGIL). Ama ust sinir asilirsa en eski dosyalar SILINIR -- o
	// gercek kayiptir ve tek gorunur oldugu yer burasi.
	kd, kerr := state.Store().KuyrukDurumu()
	govde["kuyruk"] = kuyrukGovdesi(kd, kerr)

	// dsn (veritabani DOSYA YOLU) yalnizca yoneticiye. Izleyici rolunun
	// amaci "izle, isletme bilgisine karisma"; sunucunun dosya sistemi
	// duzeni kesif degeri tasiyor. Sayaclar herkese acik kaliyor --
	// Sistem durumu bolumu izleyici icin de anlamli.
	if u, ok := auth.KullaniciCtx(r.Context()); ok && u.YoneticiMi() {
		govde["dsn"] = state.KurulanDSN()
	}
	if b := state.Bus(); b != nil {
		govde["yayin"] = map[string]any{
			"abone": b.Subscribers(),
			"dusen": b.Dropped(),
		}
	}
	writeJSON(w, govde)
}

// gizliKapsam, cagiran YONETICI ise BOS doner -- yonetici, gizlenen
// cihazlar da DAHIL olmak uzere TUM cihazlarin gecmisini gorebilmeli
// (bkz. storage/gizleme.go paket yorumu: gizleme "beni sil" talebine karsi
// DIGER goruntuleyicilerden -- izleyici rolunden -- anlik gizleme icindir,
// yoneticinin kendisinden DEGIL). Onceden bu ayrim yoktu ve gizleme
// yoneticiyi de korlestiriyordu -- bir cihaz gizlendiginde onu panelden
// gizleyen YONETICININ KENDISI bile o cihazin loglarini goremiyordu, oysa
// loglari inceleyecek olan tam olarak yoneticidir.
//
// Izleyici ise gercek gizli listesi donuyor: Query/Stats/Devices/SSE
// bu listeyi disliyor (bkz. cagiran yerler).
func gizliKapsam(r *http.Request, store *storage.Store) ([]string, error) {
	if u, ok := auth.KullaniciCtx(r.Context()); ok && u.YoneticiMi() {
		return nil, nil
	}
	return store.GizlenenCihazlar()
}

// kullaniciKapsami, istegi yapan kullanicinin gorebilecegi cihazlar.
// Bos donerse kisit yok.
//
// Kapsam SUNUCU TARAFINDA uygulaniyor: istemcinin gonderdigi "client"
// parametresiyle degil, oturumdaki kullanicinin kaydiyla belirleniyor.
func kullaniciKapsami(r *http.Request) []string {
	u, ok := auth.KullaniciCtx(r.Context())
	if !ok {
		return nil
	}
	return u.GorebilecegiCihazlar
}

// kapsamdaMi, adres kullanicinin gorebilecegi kumede mi. Bos kapsam =
// kisit yok.
func kapsamdaMi(kapsam []string, ip string) bool {
	if len(kapsam) == 0 {
		return true
	}
	for _, k := range kapsam {
		if k == ip {
			return true
		}
	}
	return false
}

// ipListesinde, adres verilen listede mi. kapsamdaMi'nin aksine bos liste
// "her sey eslesir" DEMEZ -- gizleme listesi bos oldugunda hicbir cihaz
// gizli olmamali, "kisit yok" anlamina gelmemeli.
func ipListesinde(liste []string, ip string) bool {
	for _, k := range liste {
		if k == ip {
			return true
		}
	}
	return false
}

// ---------------------------------------------------- canli akis sayaclari

// Kullanici basina ve toplamda acik SSE baglantisi sayisi sinirli.
//
// Ust sinir olmadan yetkili bir kullanici yuzlerce baglanti acabilirdi.
// Her baglanti bir goroutine ve 256 slotluk bir kanal tutar; Publish de
// sink goroutine'i uzerinde tum aboneleri dolasir, yani abone sayisi
// buyudukce KAYIT YAZMA yolu yavaslar.
const (
	akisKullaniciBasina = 4
	akisToplam          = 64
)

var (
	akisMu      sync.Mutex
	akisSayaci  = map[int64]int{}
	akisToplami int
)

func akisYeriAl(kullaniciID int64) bool {
	akisMu.Lock()
	defer akisMu.Unlock()
	if akisToplami >= akisToplam || akisSayaci[kullaniciID] >= akisKullaniciBasina {
		return false
	}
	akisSayaci[kullaniciID]++
	akisToplami++
	return true
}

func akisYeriBirak(kullaniciID int64) {
	akisMu.Lock()
	defer akisMu.Unlock()
	if akisSayaci[kullaniciID] <= 1 {
		delete(akisSayaci, kullaniciID)
	} else {
		akisSayaci[kullaniciID]--
	}
	akisToplami--
}

// AkisSayilari, acik canli akis sayilarini doner (saglik ucu icin).
func AkisSayilari() (toplam, hesapSayisi int) {
	akisMu.Lock()
	defer akisMu.Unlock()
	return akisToplami, len(akisSayaci)
}

// ------------------------------------------------------ oturum yeniden dogrulama

// OturumDogrulayici, uzun omurlu baglantilarin oturumu yeniden
// dogrulamasi icin setup asamasinda baglanir.
//
// Kullaniciyi da DONDURUYOR: yalnizca "gecerli mi" bilgisi yetmiyordu.
// Canli akis, kullanicinin gorebilecegi cihaz kapsamini baglanti
// KURULURKEN bir kez okuyor; kapsam sonradan daraltilirsa acik kalan
// akis eski (genis) kapsamla yayin yapmaya devam ediyordu. Sira disi
// istekler kapsami her istekte veritabanindan okuyor (bkz. auth.Oturum),
// yani kisit "aninda etkili" sayiliyor -- akisin bu garantiyi bozmamasi
// icin taze kullaniciyi buradan alip kapsami tazeliyoruz.
type OturumDogrulayici func(r *http.Request) (auth.User, bool)

var oturumDogrulayici atomic.Pointer[OturumDogrulayici]

// OturumDogrulayiciAyarla, dogrulama fonksiyonunu baglar.
func OturumDogrulayiciAyarla(f OturumDogrulayici) { oturumDogrulayici.Store(&f) }

// oturumHalaGecerli, baglanmamissa (testlerde) gecerli sayar ve ikinci
// donus degeriyle "taze kullanici okunamadi" der.
func oturumHalaGecerli(r *http.Request) (auth.User, bool, bool) {
	f := oturumDogrulayici.Load()
	if f == nil {
		return auth.User{}, true, false
	}
	u, ok := (*f)(r)
	return u, ok, ok
}

// ------------------------------------------------------------- veri bicimi

// row, arayuzun bekledigi kayit bicimi. storage.Event'i dogrudan
// gondermiyoruz cunku panel iki ek alana ihtiyac duyuyor: bos cevabin sebebi
// ve gosterime hazir cevap listesi.
type row struct {
	TS       time.Time `json:"ts"`
	ClientIP string    `json:"client_ip"`
	QName    string    `json:"qname"`
	QType    string    `json:"qtype"`
	Rcode    string    `json:"rcode"`
	Answers  []string  `json:"answers"`

	// CountryCode/CountryFlag, cevaptaki ilk A/AAAA adresinin ulkesi.
	// Bayrak SUNUCUDA uretiliyor (geoflag.CountryToFlag) ki formul ve
	// "gecersiz kodda ne olur" kurali tek yerde kalsin; istemcide
	// ikinci bir kopya tutulsaydi biri degisince digeri eskirdi.
	//
	// Ulke bilinmiyorsa IKISI DE bos kalir -- beyaz bayrak degil.
	// Her satira sembol koymak, cozulmus ulkelerle bilinmeyenleri
	// gorsel olarak esitlerdi.
	CountryCode string `json:"country_code,omitempty"`
	CountryFlag string `json:"country_flag,omitempty"`

	// Category/Service, alan adinin siniflandirmasi. Kural OLMASA da
	// dolu gelir: panelin kategori dagilimi ve platform kirilimi buna
	// dayaniyor, engelleme yapmadan once "nerede vakit geciriliyor"
	// gorulebilmeli.
	Category string `json:"category,omitempty"`
	Service  string `json:"service,omitempty"`

	Decision  string  `json:"decision"`
	RuleID    string  `json:"rule_id,omitempty"`
	LatencyMS float64 `json:"latency_ms"`

	// EmptyReason, cevap listesi bos oldugunda sebebini soyler. Bos string
	// "cevap var" demektir.
	EmptyReason string `json:"empty_reason,omitempty"`
}

func newRow(e storage.Event) row {
	answers := e.Answers
	if answers == nil {
		answers = []string{}
	}
	return row{
		TS:          e.TS,
		ClientIP:    e.ClientIP,
		QName:       e.QName,
		QType:       e.QType,
		Rcode:       e.Rcode,
		Answers:     answers,
		CountryCode: e.CountryCode,
		CountryFlag: ulkeBayragi(e.CountryCode),
		Category:    e.Category,
		Service:     e.Service,
		Decision:    e.Decision,
		RuleID:      e.RuleID,
		LatencyMS:   e.LatencyMS,
		EmptyReason: emptyReason(e),
	}
}

// emptyReason, bos cevap hucresinin yanina yazilacak aciklamayi uretir.
//
// Bu ayrim onceden schema.sql'deki v_sorgular gorunumunde de tanimliydi;
// dns_queries OpenObserve'e tasininca o gorunum kalkti (SQLite artik ham
// veriyi tutmuyor). Bu fonksiyon simdi TEK kaynak.
func emptyReason(e storage.Event) string {
	if len(e.Answers) > 0 {
		return ""
	}
	switch {
	case e.Rcode == "SERVFAIL":
		return "Ust sunucu cevap vermedi - gercek kayip"
	case e.Rcode == "NXDOMAIN":
		return "Isim yok, cevaplanacak bir sey de yok"
	case e.QType == "HTTPS" || e.QType == "SVCB":
		return "Normal - bu tip A/AAAA kaydi tasimaz"
	case e.QType == "AAAA":
		return "Normal - ismin IPv6 kaydi yok (NODATA)"
	default:
		return "Bu tipte IP dondurulmez"
	}
}

type queriesResponse struct {
	Rows   []row `json:"rows"`
	More   bool  `json:"more"`
	Offset int   `json:"offset"`
	Limit  int   `json:"limit"`
}

// --------------------------------------------------------------- yardimcilar

func readyStore() (*storage.Store, error) {
	if !state.Ready() {
		return nil, errNotReady
	}
	return state.Store(), nil
}

// parseRange, "range=24h" bicimindeki pencereyi baslangic zamanina cevirir.
func parseRange(r *http.Request, def time.Duration) (time.Time, error) {
	d := def
	if v := r.URL.Query().Get("range"); v != "" {
		parsed, err := time.ParseDuration(v)
		if err != nil {
			return time.Time{}, fmt.Errorf("range cozumlenemedi %q: %w", v, err)
		}
		if parsed <= 0 {
			return time.Time{}, fmt.Errorf("range pozitif olmali")
		}
		if parsed > maxRange {
			return time.Time{}, fmt.Errorf("range en fazla %s olabilir", maxRange)
		}
		d = parsed
	}
	return time.Now().Add(-d), nil
}

// parseZaman, tarih secicilerinden gelen degeri cozer.
//
// Tarayicinin <input type="datetime-local"> alani "2026-08-19T13:45" bicimini
// gonderir; saat dilimi tasimaz ve KULLANICININ YEREL saatini kasteder. O
// yuzden time.Local ile ayristiriyoruz -- UTC varsayarsak secilen aralik saat
// farki kadar kayar. Tam RFC3339 gonderilirse o da kabul edilir.
func parseZaman(v string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, v, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("tarih cozumlenemedi %q", v)
}

func parseInt(v string, def int) (int, error) {
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("sayi bekleniyordu, %q geldi", v)
	}
	if n < 0 {
		return 0, fmt.Errorf("negatif olamaz")
	}
	return n, nil
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Errorf("json yazilamadi: %v", err)
	}
}

func writeErr(w http.ResponseWriter, code int, err error) {
	log.Errorf("istek basarisiz (%d): %v", code, err)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

// writeStoreErr, storage.Store'un log metotlarindan (Query/Stats/Devices)
// donen hatayi uygun HTTP koduna cevirir.
//
// storage.ErrObserveYok OZEL: OpenObserveBagla hic cagrilmadiysa (kurulum
// eksik/gecikmis) bu 503'tur, veritabani gercekten bozuk oldugu icin 500
// degil -- istemci tarafinda ayni "gecici, tekrar dene" davranisini
// (errNotReady ile) tetiklemesi gerekiyor.
func writeStoreErr(w http.ResponseWriter, err error) {
	if errors.Is(err, storage.ErrObserveYok) {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	writeErr(w, http.StatusInternalServerError, err)
}

// ulkeBayragi, ulke kodundan bayrak emojisi uretir. Kod BOSSA bos doner:
// geoflag.CountryToFlag gecersiz girdide beyaz bayrak dondurur, ama panel
// "ulke bilinmiyor" durumunda hucreyi BOS birakmali.
func ulkeBayragi(kod string) string {
	if kod == "" {
		return ""
	}
	return geoflag.CountryToFlag(kod)
}

// ulkeKoduGecerli, degerin tam olarak iki ASCII harf olup olmadigini
// soyler. Bos deger GECERLI sayilir: "filtre yok" demektir.
func ulkeKoduGecerli(kod string) bool {
	if kod == "" {
		return true
	}
	if len(kod) != 2 {
		return false
	}
	for i := 0; i < 2; i++ {
		c := kod[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return true
}

// kuyrukGovdesi, kuyruk durumunu saglik ucunun govdesine cevirir.
//
// HATA DURUMUNDA SAYI DONMEZ, "hata" alani doner. Sifir gostermek burada
// yaniltici olurdu: spool dizini okunamadiginda panel "Budanan: 0 dosya"
// yani "her sey yolunda" derdi -- tam bir basarisizlik mukemmel saglik
// gibi gorunurdu. Bu uc tam da sessiz kaybi gorunur kilmak icin var.
func kuyrukGovdesi(kd storage.KuyrukDurumu, err error) map[string]any {
	if err != nil {
		return map[string]any{"hata": err.Error()}
	}
	return map[string]any{
		"dosya":         kd.DosyaSayisi,
		"bayt":          kd.ToplamBayt,
		"budanan_dosya": kd.BudananDosya, // ust sinir asildi, SILINDI = kayip
		"budanan_bayt":  kd.BudananBayt,
		// Ust sinir SUNUCUDAN geliyor: panel bunu sabit kodlarsa deger
		// degistiginde sessizce yalan soylerdi (bkz. bayragin sunucuda
		// uretilme gerekcesi).
		"ust_sinir": kd.UstSinir,
	}
}

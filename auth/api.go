package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	clog "github.com/coredns/coredns/plugin/pkg/log"
)

var log = clog.NewWithPlugin("auth")

const (
	// cerezAdi, oturum jetonunu tasiyan cerez.
	cerezAdi = "panel_oturum"

	// csrfBaslik, durum degistiren isteklerde aranan ozel baslik.
	//
	// CSRF savunmasi: baska bir siteden gonderilen form veya img istegi bu
	// basligi EKLEYEMEZ -- tarayici ozel baslikli capraz kaynak isteklerini
	// once CORS on kontrolune sokar, bizim sunucu da ona izin vermez.
	// SameSite=Lax cerezle birlikte iki katman olur, jeton yonetimi gerekmez.
	csrfBaslik = "X-Panel-Istek"
)

// kullaniciAnahtari, dogrulanmis kullaniciyi context'e koymak icin.
type kullaniciAnahtari struct{}

// KullaniciCtx, ara katmanin context'e koydugu kullaniciyi doner.
func KullaniciCtx(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(kullaniciAnahtari{}).(User)
	return u, ok
}

type Handlers struct {
	store *Store
}

func NewHandlers(s *Store) *Handlers { return &Handlers{store: s} }

// Baglan, kimlik dogrulama uclarini yonlendirme tablosuna ekler.
func (h *Handlers) Baglan(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/durum", h.durum)
	mux.HandleFunc("POST /api/auth/kayit", h.kayit)
	mux.HandleFunc("POST /api/auth/giris", h.giris)
	mux.HandleFunc("POST /api/auth/cikis", h.cikis)
	mux.HandleFunc("POST /api/auth/parola", h.parola)
	mux.HandleFunc("GET /api/auth/ben", h.ben)

	// Kullanici yonetimi ve denetim kaydi yalnizca yoneticiye acik.
	mux.Handle("GET /api/users", h.YoneticiGerekir(http.HandlerFunc(h.kullanicilar)))
	mux.Handle("POST /api/users", h.YoneticiGerekir(http.HandlerFunc(h.kullaniciEkle)))
	mux.Handle("DELETE /api/users/{id}", h.YoneticiGerekir(http.HandlerFunc(h.kullaniciSil)))
	mux.Handle("PUT /api/users/{id}/kapsam", h.YoneticiGerekir(http.HandlerFunc(h.kullaniciKapsam)))
	mux.Handle("GET /api/audit", h.YoneticiGerekir(http.HandlerFunc(h.denetim)))
}

// ------------------------------------------------------------ ara katmanlar

// serbestYollar, oturum gerektirmeyen adresler. Giris sayfasinin kendisi ve
// stilini de dahil etmek zorundayiz, yoksa giris ekrani cizilemez.
var serbestYollar = map[string]bool{
	"/giris.html":     true,
	"/style.css":      true,
	"/giris.js":       true,
	"/api/auth/durum": true,
	"/api/auth/kayit": true,
	"/api/auth/giris": true,
}

// Koru, oturum dogrulamasi ve CSRF kontrolu yapan ana ara katman.
//
// Sirasi onemli: CSRF kontrolu serbest yollar dahil TUM durum degistiren
// isteklere uygulanir. Giris ucunu disarida biraksaydik "login CSRF"
// mumkun olurdu -- saldirgan kurbani kendi hesabina giris yaptirip
// sonraki islemlerini izleyebilir.
func (h *Handlers) Koru(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// DNS rebinding savunmasi CSRF'ten once: rebinding basarili olursa
		// istek AYNI KOKEN sayilir ve asagidaki CSRF katmani da devre disi
		// kalir, cunku tarayici on kontrol yapmaz.
		if !hostGecerli(r.Host) {
			jsonYaz(w, http.StatusMisdirectedRequest,
				map[string]string{"error": "beklenmeyen Host basligi"})
			return
		}

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get(csrfBaslik) == "" {
				jsonYaz(w, http.StatusForbidden,
					map[string]string{"error": "istek dogrulanamadi (CSRF)"})
				return
			}
		}

		if serbestYollar[r.URL.Path] {
			next.ServeHTTP(w, r)
			return
		}

		u, err := h.store.Oturum(cerezOku(r))
		if err != nil {
			// API istegiyse durum kodu, sayfa istegiyse giris ekranina yonlendir.
			if strings.HasPrefix(r.URL.Path, "/api/") {
				jsonYaz(w, http.StatusUnauthorized, map[string]string{"error": "giris gerekli"})
			} else {
				http.Redirect(w, r, "/giris.html", http.StatusSeeOther)
			}
			return
		}

		// Parolasini yonetici belirlemis kullanici, degistirene kadar
		// yalnizca parola ekranini kullanabilir. Aksi halde "yonetici
		// baskasinin parolasini degistiremez" ilkesi anlamsiz kalirdi:
		// yonetici ilk parolayi biliyor ve hesabi kullanabilirdi.
		if u.ParolaDegistirmeli && !parolaEkraniYolu(r.URL.Path) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				jsonYaz(w, http.StatusForbidden, map[string]string{
					"error": "devam etmeden once parolani degistirmelisin"})
				return
			}
			// Sayfa istegi: arayuz yuklensin, parola kutusunu kendisi acar.
		}

		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), kullaniciAnahtari{}, u)))
	})
}

// parolaEkraniYolu, parola degistirmesi gereken kullanicinin
// erisebilecegi yollar. Arayuzun cizilebilmesi ve parolanin
// degistirilebilmesi icin gereken asgari kume.
func parolaEkraniYolu(yol string) bool {
	switch yol {
	case "/api/auth/parola", "/api/auth/ben", "/api/auth/cikis":
		return true
	}
	// Statik dosyalar: arayuz yuklenmezse kullanici parolayi hic
	// degistiremez ve hesap kilitlenirdi.
	return !strings.HasPrefix(yol, "/api/")
}

// hostGecerli, DNS rebinding'e karsi Host basligini dogrular.
//
// Kotu niyetli bir site kendi alan adini 127.0.0.1'e cozdurup panele
// AYNI KOKEN olarak istek atabilir. O durumda ne SameSite ne de ozel
// baslik savunmasi devreye girer -- tarayici on kontrol (preflight)
// yapmaz, cunku istek kendi kokenine gidiyor gorunur.
//
// Rebinding bir ALAN ADI gerektirir: saldirganin sahibi oldugu ad, DNS
// cevabiyla loopback'e yonlendirilir. Bu yuzden IP literalleri ve
// "localhost" serbest, baska her ad reddediliyor. Panel hangi adrese
// baglanirsa baglansin (127.0.0.1 ya da LAN IP'si) calismaya devam eder.
func hostGecerli(host string) bool {
	if host == "" {
		return false
	}
	ad := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		ad = h
	}
	ad = strings.Trim(ad, "[]")
	if strings.EqualFold(ad, "localhost") {
		return true
	}
	_, err := netip.ParseAddr(ad)
	return err == nil
}

// yerelIstek, istegin sunucunun kendisinden gelip gelmedigini soyler.
func yerelIstek(r *http.Request) bool {
	adres, err := netip.ParseAddr(istemciIP(r))
	return err == nil && adres.IsLoopback()
}

// OturumGecerliMi, istegin cerezindeki oturumun HALA gecerli olup
// olmadigini soyler.
//
// Koru oturumu yalnizca baglanti kurulurken BIR KEZ dogrular. SSE gibi
// saatlerce acik kalan baglantilar icin bu yetmez: cikis yapilsa, hesap
// silinse ya da parola degistirilse bile akis surer. Uzun omurlu
// baglantilar bunu periyodik olarak cagirmali.
func (h *Handlers) OturumGecerliMi(r *http.Request) bool {
	_, err := h.store.Oturum(cerezOku(r))
	return err == nil
}

// YoneticiGerekir, yalnizca yonetici rolune izin verir. Koru'dan SONRA
// calisir, yani kullanici context'te hazir.
func (h *Handlers) YoneticiGerekir(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := KullaniciCtx(r.Context())
		if !ok {
			jsonYaz(w, http.StatusUnauthorized, map[string]string{"error": "giris gerekli"})
			return
		}
		if !u.YoneticiMi() {
			jsonYaz(w, http.StatusForbidden,
				map[string]string{"error": "bu islem icin yonetici yetkisi gerekli"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ------------------------------------------------------------------- uclar

// durum, giris ekraninin hangi formu gosterecegini soyler.
func (h *Handlers) durum(w http.ResponseWriter, r *http.Request) {
	n, err := h.store.KullaniciSayisi()
	if err != nil {
		jsonHata(w, http.StatusInternalServerError, err)
		return
	}
	jsonYaz(w, http.StatusOK, map[string]bool{"kurulum_gerekli": n == 0})
}

// kayit, YALNIZCA ilk kullaniciyi olusturur ve onu yonetici yapar.
//
// Sonrasinda kapanir: bir DNS izleme panelinde serbest kayit, panele
// ulasabilen herkesin tum gezinme gecmisini gorebilmesi demek olurdu.
func (h *Handlers) kayit(w http.ResponseWriter, r *http.Request) {
	// Kurulum penceresi YALNIZCA yerelden acik. auth.db silinir, tasinir
	// ya da yeni bir makineye kopyalanmazsa panel sessizce kurulum moduna
	// doner; o anda panele ulasabilen ilk kisi kendini yonetici yapip tum
	// DNS gecmisini devralabilirdi.
	if !yerelIstek(r) {
		jsonYaz(w, http.StatusForbidden, map[string]string{
			"error": "ilk kurulum yalnizca sunucunun kendisinden yapilabilir"})
		return
	}

	ip := istemciIP(r)
	// girisKisiti ile AYNI gerekce/desen (bkz. kayitKisiti yorumu): kurulum
	// ACIKKEN bu uc yine Argon2id calistirir, paylasilan semaforu (bkz.
	// argonEszamanlilik) doldurup giris/parola-degistirmeyi kuyruga sokabilir.
	if bekle := kayitKisiti.Dene(ip); bekle > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(bekle.Seconds())+1))
		jsonYaz(w, http.StatusTooManyRequests, map[string]string{
			"error": "cok fazla deneme, " + bekle.Round(time.Second).String() + " sonra tekrar dene",
		})
		return
	}

	g, err := govdeOku(r)
	if err != nil {
		jsonHata(w, http.StatusBadRequest, err)
		return
	}

	// Sayim ve ekleme tek SQL ifadesinde; es zamanli iki istek iki yonetici
	// olusturamaz.
	u, err := h.store.IlkYoneticiOlustur(g.Ad, g.Parola)
	if errors.Is(err, ErrKayitKapali) {
		// Basarili sayilmiyor (kisit sifirlanmiyor): kurulum zaten
		// kapaliysa bu uca tekrar tekrar vurmanin bir maliyeti olmali.
		h.store.Denetle(g.Ad, "kurulum", "reddedildi: kayit kapali", ip)
		jsonYaz(w, http.StatusForbidden, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		jsonHata(w, http.StatusBadRequest, err)
		return
	}
	kayitKisiti.Basarili(ip)

	token, err := h.store.OturumAc(u.ID)
	if err != nil {
		jsonHata(w, http.StatusInternalServerError, err)
		return
	}
	cerezYaz(w, token)

	h.store.Denetle(u.Ad, "kurulum", "ilk yonetici olusturuldu", ip)
	jsonYaz(w, http.StatusOK, u)
}

func (h *Handlers) giris(w http.ResponseWriter, r *http.Request) {
	g, err := govdeOku(r)
	if err != nil {
		jsonHata(w, http.StatusBadRequest, err)
		return
	}

	ip := istemciIP(r)
	// Deneme Argon2'den ONCE sayiliyor; sonra saysaydik paralel istekler
	// sayaci sifir gorup esigi atlardi.
	if bekle := girisKisiti.Dene(ip); bekle > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(bekle.Seconds())+1))
		jsonYaz(w, http.StatusTooManyRequests, map[string]string{
			"error": "cok fazla basarisiz deneme, " + bekle.Round(time.Second).String() + " sonra tekrar dene",
		})
		return
	}

	u, token, err := h.store.Giris(g.Ad, g.Parola)
	if err != nil {
		h.store.Denetle(g.Ad, "giris", "basarisiz", ip)
		// Sebep ayrintisi VERILMEZ: "kullanici yok" ile "parola yanlis"
		// ayrimi hangi hesaplarin var oldugunu ele verir.
		jsonYaz(w, http.StatusUnauthorized, map[string]string{"error": ErrKimlikGecersiz.Error()})
		return
	}

	girisKisiti.Basarili(ip)
	cerezYaz(w, token)
	h.store.Denetle(u.Ad, "giris", "basarili", ip)
	jsonYaz(w, http.StatusOK, u)
}

func (h *Handlers) cikis(w http.ResponseWriter, r *http.Request) {
	if token := cerezOku(r); token != "" {
		_ = h.store.OturumKapat(token)
	}
	if u, ok := KullaniciCtx(r.Context()); ok {
		h.store.Denetle(u.Ad, "cikis", "", istemciIP(r))
	}
	cerezSil(w)
	jsonYaz(w, http.StatusOK, map[string]bool{"tamam": true})
}

// parola, giris yapmis kullanicinin kendi parolasini degistirmesini saglar.
//
// Yonetici baskasinin parolasini degistiremez -- bilerek. Boyle bir yetki,
// yoneticinin bir izleyicinin hesabini devralip onun adiyla islem yapmasina
// izin verirdi; denetim kaydi da yanlis kisiyi gosterirdi. Parolasini unutan
// kullanicinin hesabi silinip yeniden acilir.
func (h *Handlers) parola(w http.ResponseWriter, r *http.Request) {
	u, ok := KullaniciCtx(r.Context())
	if !ok {
		jsonYaz(w, http.StatusUnauthorized, map[string]string{"error": "giris gerekli"})
		return
	}

	g, err := govdeOku(r)
	if err != nil {
		jsonHata(w, http.StatusBadRequest, err)
		return
	}

	ip := istemciIP(r)

	// Mevcut parola burada da denenebiliyor, yani bu uc de bir kaba kuvvet
	// yuzeyi. Kullanici basina kisitliyoruz.
	kisitAnahtar := "kullanici:" + strconv.FormatInt(u.ID, 10)
	if bekle := parolaKisiti.Dene(kisitAnahtar); bekle > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(bekle.Seconds())+1))
		h.store.Denetle(u.Ad, "parola_degistir", "kisitlandi: cok fazla deneme", ip)
		jsonYaz(w, http.StatusTooManyRequests, map[string]string{
			"error": "cok fazla basarisiz deneme, " + bekle.Round(time.Second).String() + " sonra tekrar dene",
		})
		return
	}

	// Kendi oturumumuz korunuyor, digerleri kapatiliyor.
	err = h.store.ParolaDegistir(u.ID, g.Parola, g.YeniParola, cerezOku(r))
	switch {
	case errors.Is(err, ErrKimlikGecersiz):
		// Basarisiz deneme de kayda gecsin: calinmis bir oturumla parola
		// degistirme girisimi buradan gorulur.
		h.store.Denetle(u.Ad, "parola_degistir", "basarisiz: eski parola hatali", ip)
		// 401 DEGIL: oturum gecerli, yanlis olan sey mevcut parola. Panelde
		// 401 "oturumun bitti" demek ve kullaniciyi giris ekranina atiyor;
		// o zaman hata mesajini hic goremezdi.
		jsonYaz(w, http.StatusBadRequest,
			map[string]string{"error": "mevcut parola hatali"})
		return
	case err != nil:
		jsonHata(w, http.StatusBadRequest, err)
		return
	}

	parolaKisiti.Basarili(kisitAnahtar)
	h.store.Denetle(u.Ad, "parola_degistir", "diger oturumlar kapatildi", ip)
	jsonYaz(w, http.StatusOK, map[string]bool{"tamam": true})
}

func (h *Handlers) ben(w http.ResponseWriter, r *http.Request) {
	u, ok := KullaniciCtx(r.Context())
	if !ok {
		jsonYaz(w, http.StatusUnauthorized, map[string]string{"error": "giris gerekli"})
		return
	}
	jsonYaz(w, http.StatusOK, u)
}

func (h *Handlers) kullanicilar(w http.ResponseWriter, r *http.Request) {
	list, err := h.store.Kullanicilar()
	if err != nil {
		jsonHata(w, http.StatusInternalServerError, err)
		return
	}
	jsonYaz(w, http.StatusOK, list)
}

func (h *Handlers) kullaniciEkle(w http.ResponseWriter, r *http.Request) {
	g, err := govdeOku(r)
	if err != nil {
		jsonHata(w, http.StatusBadRequest, err)
		return
	}
	if g.Rol == "" {
		g.Rol = RolIzleyici
	}

	u, err := h.store.KullaniciEkle(g.Ad, g.Parola, g.Rol)
	if err != nil {
		jsonHata(w, http.StatusBadRequest, err)
		return
	}

	yapan, _ := KullaniciCtx(r.Context())
	h.store.Denetle(yapan.Ad, "kullanici_ekle", u.Ad+" ("+u.Rol+")", istemciIP(r))
	jsonYaz(w, http.StatusOK, u)
}

func (h *Handlers) kullaniciSil(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		jsonHata(w, http.StatusBadRequest, errors.New("gecersiz kullanici numarasi"))
		return
	}

	yapan, _ := KullaniciCtx(r.Context())
	if yapan.ID == id {
		jsonHata(w, http.StatusBadRequest, errors.New("kendi hesabini silemezsin"))
		return
	}

	if err := h.store.KullaniciSil(id); err != nil {
		kod := http.StatusBadRequest
		if errors.Is(err, ErrKullaniciYok) {
			kod = http.StatusNotFound
		}
		jsonHata(w, kod, err)
		return
	}

	h.store.Denetle(yapan.Ad, "kullanici_sil", "id="+strconv.FormatInt(id, 10), istemciIP(r))
	jsonYaz(w, http.StatusOK, map[string]bool{"tamam": true})
}

// kullaniciKapsam, bir hesabin gorebilecegi cihazlari belirler.
//
// Bos liste kisiti kaldirir (tum cihazlar). Rol ayrimi yalnizca yazmadaydi;
// bu, OKUMA kapsamini daraltmayi mumkun kiliyor.
func (h *Handlers) kullaniciKapsam(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		jsonHata(w, http.StatusBadRequest, errors.New("gecersiz kullanici numarasi"))
		return
	}

	var govde struct {
		Cihazlar []string `json:"cihazlar"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 8192)).Decode(&govde); err != nil {
		jsonHata(w, http.StatusBadRequest, errors.New("istek govdesi cozumlenemedi"))
		return
	}

	if err := h.store.KullaniciKapsamiAyarla(id, govde.Cihazlar); err != nil {
		kod := http.StatusBadRequest
		if errors.Is(err, ErrKullaniciYok) {
			kod = http.StatusNotFound
		}
		jsonHata(w, kod, err)
		return
	}

	yapan, _ := KullaniciCtx(r.Context())
	detay := "tum cihazlar"
	if len(govde.Cihazlar) > 0 {
		detay = strings.Join(govde.Cihazlar, ",")
	}
	h.store.Denetle(yapan.Ad, "kullanici_kapsam",
		"id="+strconv.FormatInt(id, 10)+" -> "+detay, istemciIP(r))

	jsonYaz(w, http.StatusOK, map[string]any{"id": id, "cihazlar": govde.Cihazlar})
}

func (h *Handlers) denetim(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	kayitlar, err := h.store.DenetimKayitlari(limit)
	if err != nil {
		jsonHata(w, http.StatusInternalServerError, err)
		return
	}
	jsonYaz(w, http.StatusOK, kayitlar)
}

// ------------------------------------------------------- kaba kuvvet kisiti

// girisKisiti, basarisiz giris denemelerini IP basina sinirlar.
//
// Hesap KILITLEME degil, gecikme kullaniyoruz: kilitleme, saldirganin bir
// kullanicinin hesabini bilerek kilitleyip hizmet disi birakmasina izin
// verirdi. Gecikme yalnizca saldirganin kendi IP'sini yavaslatir.
var girisKisiti = yeniKisit(5, 30*time.Second)

// parolaKisiti, parola degistirme denemelerini KULLANICI basina sinirlar.
//
// IP degil kullanici anahtarlaniyor: bu uca ancak oturumu olan biri
// erisebiliyor, yani kimlik zaten belli. Calinmis bir oturumla farkli
// IP'lerden denemek de kisiti atlatmasin.
var parolaKisiti = yeniKisit(5, 30*time.Second)

// kayitKisiti, /api/auth/kayit denemelerini IP basina sinirlar.
//
// Uc zaten yerelIstek ile 127.0.0.1'e kapali (asagida) ve kurulum
// kapandiktan sonra IlkYoneticiOlustur artik Argon2id'yi bile calistirmiyor
// (bkz. auth.go on kontrolu) -- ama kurulum ACIKKEN (henuz yonetici yokken)
// Argon2id yine de her denemede calisir ve girisKisiti ile AYNI paylasilan
// semaforu (argonEszamanlilik) kullanir. Bu kisit olmadan o dar pencerede
// bile ayni makinedeki baska bir surec kurulumu tekrar tekrar deneyip
// semaforu doldurabilirdi.
var kayitKisiti = yeniKisit(5, 30*time.Second)

// kisitEnFazlaKayit, kisit haritasinin ust siniri.
const kisitEnFazlaKayit = 4096

// ---------------------------------------------------------------- yardimci

type govde struct {
	Ad         string `json:"kullanici_adi"`
	Parola     string `json:"parola"`
	Rol        string `json:"rol,omitempty"`
	YeniParola string `json:"yeni_parola,omitempty"`
}

func govdeOku(r *http.Request) (govde, error) {
	var g govde
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 8192)).Decode(&g); err != nil {
		return g, errors.New("istek govdesi cozumlenemedi")
	}
	return g, nil
}

// guvenliCerez, oturum cerezine Secure bayragi konup konmayacagi.
//
// TEK ANAHTAR: onceden bu bir yorumdu ("panel TLS'e tasinirsa burasi
// acilmali") ve TLS'e gecerken elle duzeltilmesi gerekiyordu. Artik
// yapilandirmadan geliyor, yani unutulmasi mumkun degil.
//
// Bugun false: panel duz HTTP uzerinden calisiyor ve Secure cerez HTTPS
// olmadan hic gonderilmez -- acik birakilsa giris calismazdi.
var guvenliCerez atomic.Bool

// GuvenliCerezAyarla, panel TLS uzerinden sunuluyorsa true verilmeli.
func GuvenliCerezAyarla(v bool) { guvenliCerez.Store(v) }

func cerezYaz(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:  cerezAdi,
		Value: token,
		Path:  "/",
		// HttpOnly: JavaScript okuyamaz, XSS ile jeton calinamaz.
		HttpOnly: true,
		// SameSite=Lax: capraz siteden gelen POST'larla cerez gonderilmez.
		SameSite: http.SameSiteLaxMode,
		Secure:   guvenliCerez.Load(),
		// MaxAge, Expires'a tercih ediliyor: saati kaymis istemcilerde
		// Expires yaniltir. Deger sunucudaki kayan pencereyle ayni.
		MaxAge: int(OturumOmru / time.Second),
	})
}

func cerezSil(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: cerezAdi, Value: "", Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1,
	})
}

func cerezOku(r *http.Request) string {
	c, err := r.Cookie(cerezAdi)
	if err != nil {
		return ""
	}
	return c.Value
}

func istemciIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func jsonYaz(w http.ResponseWriter, kod int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(kod)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Errorf("json yazilamadi: %v", err)
	}
}

func jsonHata(w http.ResponseWriter, kod int, err error) {
	jsonYaz(w, kod, map[string]string{"error": err.Error()})
}

// kisit, IP basina basarisiz giris denemelerini sayar ve artan bekleme uygular.
//
// Esik asildiktan sonra bekleme her denemede ikiye katlanir (30 sn, 1 dk,
// 2 dk...), bir ust sinira kadar. Argon2id zaten her denemeyi ~100 ms'ye
// cikariyor; bu ikinci katman.
type kisit struct {
	mu       sync.Mutex
	esik     int
	temel    time.Duration
	enFazla  time.Duration
	kayitlar map[string]*kisitKaydi
}

type kisitKaydi struct {
	basarisiz int
	sonDeneme time.Time
	acilir    time.Time // bu ana kadar yeni deneme kabul edilmez
}

func yeniKisit(esik int, temel time.Duration) *kisit {
	return &kisit{
		esik:     esik,
		temel:    temel,
		enFazla:  15 * time.Minute,
		kayitlar: make(map[string]*kisitKaydi),
	}
}

// Dene, bir denemeyi KAYDEDER ve gerekiyorsa beklenmesi gereken sureyi
// doner. Sifir ise deneme serbest.
//
// Sayim ve kontrol TEK kilitte yapiliyor. Onceki surumde Kontrol ve
// Basarisiz ayri cagrilardi; sayac ancak Argon2 dondukten (~100 ms) SONRA
// artiyordu ve o pencerede paralel gelen denemelerin hepsi sayaci sifir
// gorup esigi tamamen atliyordu. Denemeleri seri degil paralel gonderen
// bir betik icin kisit fiilen yoktu.
func (k *kisit) Dene(ip string) time.Duration {
	anahtar := kisitAnahtari(ip)

	k.mu.Lock()
	defer k.mu.Unlock()
	k.temizle()

	kayit, varmi := k.kayitlar[anahtar]
	if !varmi {
		if len(k.kayitlar) >= kisitEnFazlaKayit {
			k.enEskileriAt()
		}
		kayit = &kisitKaydi{}
		k.kayitlar[anahtar] = kayit
	}

	if kalan := time.Until(kayit.acilir); kalan > 0 {
		return kalan
	}

	kayit.basarisiz++
	kayit.sonDeneme = time.Now()

	if kayit.basarisiz > k.esik {
		bekleme := k.temel << (kayit.basarisiz - k.esik - 1)
		if bekleme > k.enFazla || bekleme <= 0 {
			bekleme = k.enFazla
		}
		kayit.acilir = time.Now().Add(bekleme)
		return bekleme
	}
	return 0
}

// Basarili, sayaci sifirlar: dogru parolayi bilen kullanici cezalandirilmaz.
func (k *kisit) Basarili(ip string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.kayitlar, kisitAnahtari(ip))
}

// kisitAnahtari, IP'yi kisit anahtarina cevirir.
//
// IPv6'da tam adres DEGIL /64 prefixi kullaniliyor: saglayicilar tek
// aboneye en az bir /64 verir, yani ayni kisi her denemede o blok icinden
// yeni bir adresle gelebilir. Tam adres anahtarlansaydi kisit IPv6
// uzerinden hic devreye girmezdi.
func kisitAnahtari(ip string) string {
	adres, err := netip.ParseAddr(ip)
	if err != nil {
		return ip // ayristirilamayan degeri oldugu gibi anahtarla
	}
	if adres.Is6() && !adres.Is4In6() {
		if p, err := adres.Prefix(64); err == nil {
			return p.String()
		}
	}
	return adres.String()
}

// enEskileriAt, harita tavana dayandiginda en eski %10'u atar.
//
// Ust sinir olmasaydi cok sayida farkli kaynak adresi (ozellikle IPv6)
// haritayi sinirsiz buyutebilirdi. temizle() zaten once calistigi icin
// suresi dolmus kayitlar bu noktaya gelmez.
func (k *kisit) enEskileriAt() {
	atilacak := len(k.kayitlar) / 10
	if atilacak < 1 {
		atilacak = 1
	}
	for i := 0; i < atilacak; i++ {
		var enEski string
		var enEskiZaman time.Time
		for anahtar, kayit := range k.kayitlar {
			if enEski == "" || kayit.sonDeneme.Before(enEskiZaman) {
				enEski, enEskiZaman = anahtar, kayit.sonDeneme
			}
		}
		if enEski == "" {
			return
		}
		delete(k.kayitlar, enEski)
	}
}

// temizle, uzun suredir dokunulmamis kayitlari atar. Kilit zaten tutuluyor.
func (k *kisit) temizle() {
	sinir := time.Now().Add(-time.Hour)
	for ip, kayit := range k.kayitlar {
		if kayit.sonDeneme.Before(sinir) && time.Now().After(kayit.acilir) {
			delete(k.kayitlar, ip)
		}
	}
}

// OturumKullanicisi, OturumGecerliMi'nin kullaniciyi da donduren hali.
//
// Uzun omurlu baglantilar (canli akis) icin: yalnizca "oturum gecerli mi"
// yetmiyor, kullanicinin GUNCEL kapsami (gorebilecegi cihazlar) da
// gerekiyor -- kapsam baglanti acikken daraltilirsa akis eski genis
// kapsamla devam etmemeli.
func (h *Handlers) OturumKullanicisi(r *http.Request) (User, bool) {
	u, err := h.store.Oturum(cerezOku(r))
	if err != nil {
		return User{}, false
	}
	return u, true
}

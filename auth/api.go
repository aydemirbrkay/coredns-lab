package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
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

		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), kullaniciAnahtari{}, u)))
	})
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
	n, err := h.store.KullaniciSayisi()
	if err != nil {
		jsonHata(w, http.StatusInternalServerError, err)
		return
	}
	if n > 0 {
		jsonYaz(w, http.StatusForbidden,
			map[string]string{"error": "kayit kapali, yoneticiden hesap iste"})
		return
	}

	g, err := govdeOku(r)
	if err != nil {
		jsonHata(w, http.StatusBadRequest, err)
		return
	}

	u, err := h.store.KullaniciEkle(g.Ad, g.Parola, RolYonetici)
	if err != nil {
		jsonHata(w, http.StatusBadRequest, err)
		return
	}

	token, err := h.store.OturumAc(u.ID)
	if err != nil {
		jsonHata(w, http.StatusInternalServerError, err)
		return
	}
	cerezYaz(w, token)

	h.store.Denetle(u.Ad, "kurulum", "ilk yonetici olusturuldu", istemciIP(r))
	jsonYaz(w, http.StatusOK, u)
}

func (h *Handlers) giris(w http.ResponseWriter, r *http.Request) {
	g, err := govdeOku(r)
	if err != nil {
		jsonHata(w, http.StatusBadRequest, err)
		return
	}

	ip := istemciIP(r)
	if bekle := girisKisiti.Kontrol(ip); bekle > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(bekle.Seconds())+1))
		jsonYaz(w, http.StatusTooManyRequests, map[string]string{
			"error": "cok fazla basarisiz deneme, " + bekle.Round(time.Second).String() + " sonra tekrar dene",
		})
		return
	}

	u, token, err := h.store.Giris(g.Ad, g.Parola)
	if err != nil {
		girisKisiti.Basarisiz(ip)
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

func cerezYaz(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:  cerezAdi,
		Value: token,
		Path:  "/",
		// HttpOnly: JavaScript okuyamaz, XSS ile jeton calinamaz.
		HttpOnly: true,
		// SameSite=Lax: capraz siteden gelen POST'larla cerez gonderilmez.
		SameSite: http.SameSiteLaxMode,
		// Secure BILEREK kapali: panel http://127.0.0.1 uzerinden calisiyor,
		// Secure cerez HTTPS olmadan gonderilmez ve giris hic calismazdi.
		// Panel TLS'e tasinirsa BURASI ACILMALI.
		Secure:  false,
		Expires: time.Now().Add(OturumOmru),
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

// Kontrol, bu IP'nin ne kadar beklemesi gerektigini doner. Sifir ise serbest.
func (k *kisit) Kontrol(ip string) time.Duration {
	k.mu.Lock()
	defer k.mu.Unlock()

	kayit, varmi := k.kayitlar[ip]
	if !varmi {
		return 0
	}
	if kalan := time.Until(kayit.acilir); kalan > 0 {
		return kalan
	}
	return 0
}

func (k *kisit) Basarisiz(ip string) {
	k.mu.Lock()
	defer k.mu.Unlock()

	k.temizle()

	kayit, varmi := k.kayitlar[ip]
	if !varmi {
		kayit = &kisitKaydi{}
		k.kayitlar[ip] = kayit
	}
	kayit.basarisiz++
	kayit.sonDeneme = time.Now()

	if kayit.basarisiz > k.esik {
		bekleme := k.temel << (kayit.basarisiz - k.esik - 1)
		if bekleme > k.enFazla || bekleme <= 0 {
			bekleme = k.enFazla
		}
		kayit.acilir = time.Now().Add(bekleme)
	}
}

// Basarili, sayaci sifirlar: dogru parolayi bilen kullanici cezalandirilmaz.
func (k *kisit) Basarili(ip string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.kayitlar, ip)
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

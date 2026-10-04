package webpanel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/aydemirbrkay/coredns-lab/kural"
	"github.com/aydemirbrkay/coredns-lab/redis"
)

// HTTP uc noktalari. Hepsi ayni deseni izliyor: handler bir CLOSURE
// FACTORY, bagimliligi ARAYUZ olarak aliyor. Bunun iki faydasi var --
// testte sahte bir implementasyonla degistirilebiliyor (bkz.
// setup_test.go) ve nil bagimlilik guvenli.
//
// Ortak ilke: BACKEND ERISILEMEZSE DE HTTP 200 DONULUR, hata kodu degil.
// Panelin gostergesi "canli" kalsin, tablolar bos gorunsun. Hata kodu
// donmek paneli bozuk gosterirdi; oysa Redis'in kapali olmasi panelin
// degil ortamin durumu.

// saltOkunur, salt-okunur bir ucu (GET/HEAD disinda hicbir metot kabul
// etmeyen) sarar. Eskiden handleKatalog/handleUlkeler/handleAlanUlke/
// handleSorgular METOT kontrolu YAPMIYORDU -- POST /api/katalog gibi
// bir istek sessizce 200 donuyordu (bulgu 3a).
func saltOkunur(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		h(w, r)
	}
}

// ikiliYolBagla, bir YOL icin HEM tam hali HEM sondaki "/" ile biten
// halini (orn. /api/kurallar ve /api/kurallar/) AYNI handler'a baglar.
// Eskiden sondaki "/" STATIK dosya sunucusuna dusup kafa karistirici
// bir 404 veriyordu (bulgu 3a); yol TAM OLARAK bu ikisinden biri degilse
// (orn. /api/kurallar/x) 404 kalir.
func ikiliYolBagla(mux *http.ServeMux, yol string, h http.HandlerFunc) {
	mux.HandleFunc(yol, h)
	mux.HandleFunc(yol+"/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != yol+"/" {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	})
}

// redisHatasiYaz, depo okuma/yazma hatasini 503 ile doner. IC HATA
// METNI yalnizca LOGA gider, istemciye GENEL bir mesaj gider -- aksi
// halde Redis baglanti dizgisi/zaman asimi ayrintilari (orn. ic agin
// yapisi) istemciye SIZARDI (bulgu 3a).
func redisHatasiYaz(w http.ResponseWriter, baglam string, err error) {
	log.Warningf("%s: %v", baglam, err)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusServiceUnavailable)
	w.Write([]byte(`{"hata":"redis okunamadi"}`))
}

// sorgularLimiti, /api/sorgular'in her cagrida dondurdugu azami kayit
// sayisi -- sayfalama yok, tablo hepsini gosterir.
const sorgularLimiti = 100

// handleSorgular, /api/sorgular uc noktasini uretir. okuyucu nil olabilir;
// Redis'e ulasilamasa da her zaman HTTP 200 + bos dizi doner.
func handleSorgular(okuyucu redis.CanliOkuyucu) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")

		// nil degil bos dilim: nil dilim JSON'da "null" basar, biz "[]" istiyoruz.
		kayitlar := []redis.CanliKayit{}
		if okuyucu != nil {
			if son, tamam := okuyucu.SonKayitlar(r.Context(), sorgularLimiti); tamam {
				kayitlar = son
			}
		}

		veri, err := json.Marshal(kayitlar)
		if err != nil {
			w.Write([]byte("[]"))
			return
		}
		w.Write(veri)
	}
}

// handleTemizle, /api/sorgular/temizle uc noktasini uretir ("Temizle"
// butonu). Yalnizca POST kabul eder; temizleyici nil ise ya da Redis
// basarisiz olursa {"tamam":false} doner.
func handleTemizle(temizleyici redis.CanliTemizleyici) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		tamam := false
		if temizleyici != nil {
			tamam = temizleyici.Temizle(r.Context())
		}

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		json.NewEncoder(w).Encode(struct {
			Tamam bool `json:"tamam"`
		}{tamam})
	}
}

// handleKatalog, /api/katalog uc noktasini uretir. Panel bunu iki yerde
// kullaniyor: "Kategori ve servisler" sekmesi ve kural yazma ekranindaki
// kategori/platform acilir listeleri.
//
// handleSorgular ile ayni ilke: hatada da bos dizi doner.
func handleKatalog(listeleyici redis.KatalogListeleyici) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")

		girdiler := []redis.KatalogGirdi{}
		if listeleyici != nil {
			if tumu, tamam := listeleyici.TumKatalog(r.Context()); tamam {
				girdiler = tumu
			}
		}

		veri, err := json.Marshal(girdiler)
		if err != nil {
			w.Write([]byte("[]"))
			return
		}
		w.Write(veri)
	}
}

// bosProfilJSON, hic profil yazilmamisken /api/kurallar GET'inin
// dondurdugu govde -- kural.Profil{}'in sifir degeriyle AYNI bicim.
const bosProfilJSON = `{"ad":"varsayilan","yonlendirmeler":[],"kurallar":[]}`

// parcaUcu, /api/kurallar, /api/gruplar ve /api/zamanplanlari'nin ORTAK
// davranisi. depo nil olabilir (Redis kapali): GET bos varsayilani doner,
// POST 503 ile basarisiz olur.
//
// Diger handle* fonksiyonlarinin aksine POST bir HATA KODU dondurebilir
// (400/415/503): buradaki "hata" panelin degil KULLANICININ girdisinin
// gecersizligi -- panelin gostermesi gereken bir mesaj.
func parcaUcu(depo kural.Depo, oku func(kural.Depo, context.Context) ([]byte, bool, error), bos string,
	kaydet func(context.Context, kural.Depo, []byte) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			if depo == nil {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.Write([]byte(bos))
				return
			}
			// "Redis'e erisilemedi" (err!=nil, 503) ile "kayit yok"
			// (tamam=false, err=nil, 200+varsayilan) ARTIK AYRI: eskiden
			// ikisi ayni "bos" govdeyi donuyordu, bu da Redis cokmusken
			// panelden yapilan bir kaydin KAYITLI VERIYI SILMESINE yol
			// aciyordu (bulgu Ö2).
			ham, tamam, err := oku(depo, r.Context())
			if err != nil {
				redisHatasiYaz(w, "GET okuma hatasi", err)
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			if !tamam {
				w.Write([]byte(bos))
				return
			}
			w.Write(ham)

		case http.MethodPost:
			// CSRF kalkani: tarayici application/json govdeyi baska bir
			// kokenden ON-KONTROLSUZ gonderemez (CORS preflight gerekir,
			// bu sunucu izin vermez). text/plain kabul edilseydi makinede
			// acilan herhangi bir sayfa kurallari -- "yonlendir" dahil --
			// yeniden yazabilirdi.
			if tip, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); tip != "application/json" {
				http.Error(w, "icerik tipi application/json olmali", http.StatusUnsupportedMediaType)
				return
			}
			if depo == nil {
				redisHatasiYaz(w, "POST depo yok", errors.New("redis baglantisi yok"))
				return
			}
			ham, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "govde okunamadi", http.StatusBadRequest)
				return
			}
			if err := kaydet(r.Context(), depo, ham); err != nil {
				// Depo okuma/yazma hatasi (gecici altyapi sorunu) 503;
				// KULLANICININ govdesiyle ilgili her sey (dogrulama) 400
				// kalir -- ic hata metni (orn. Redis zaman asimi ayrintisi)
				// YALNIZCA loga gider (bulgu 3a).
				if errors.Is(err, kural.ErrDepoOkunamadi) || errors.Is(err, kural.ErrDepoYazilamadi) {
					redisHatasiYaz(w, "POST kaydet hatasi", err)
					return
				}
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusOK)

		default:
			w.Header().Set("Allow", "GET, HEAD, POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}
}

// handleKurallar, /api/kurallar: profil (kural listesi + adres defteri).
func handleKurallar(depo kural.Depo) http.HandlerFunc {
	return parcaUcu(depo, kural.Depo.ProfilJSON, bosProfilJSON, kural.ProfilKaydet)
}

// handleGruplar, /api/gruplar: cihaz gruplarinin TAM listesi (spec S12.4).
func handleGruplar(depo kural.Depo) http.HandlerFunc {
	return parcaUcu(depo, kural.Depo.GruplarJSON, "[]", kural.GruplarKaydet)
}

// handleZamanPlanlari, /api/zamanplanlari: zaman planlarinin TAM listesi.
func handleZamanPlanlari(depo kural.Depo) http.HandlerFunc {
	return parcaUcu(depo, kural.Depo.PlanlarJSON, "[]", kural.PlanlarKaydet)
}

// ulkeAlanlariVarsayilan, /api/ulkeler/<KOD>'da n verilmezse kac alan adi
// donecegi (ust sinir redis.UlkeAlanlari'nda: 500).
const ulkeAlanlariVarsayilan = 100

// handleUlkeler, iki ucu uretir: /api/ulkeler (son 7 gunde her ulkeye
// cozulen alan adi sayisi) ve /api/ulkeler/<KOD> (o ulkenin alan adlari,
// en yeni once). Diger GET uclari gibi: backend erisilemezse 200 + [].
//
// Yol KATI eslesir: /api/ulkeler/de/ ve kodlanmis bir "/" (%2F) iceren
// yollar 404 alir -- eskiden Trim(cutset) HER iki ucundaki fazlalik
// "/" karakterlerini sessizce yutup gecerli bir koda indirgeyordu
// (bulgu 3a).
func handleUlkeler(okuyucu redis.UlkeOkuyucu) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		kalan := strings.TrimPrefix(r.URL.Path, "/api/ulkeler")
		if kalan == "" {
			dagilim := []redis.UlkeSayisi{}
			if okuyucu != nil {
				if d, ok := okuyucu.UlkeDagilimi(r.Context()); ok {
					dagilim = d
				}
			}
			jsonYaz(w, dagilim)
			return
		}
		// TEK bir "/" ayiraci, ardindan BASKA "/" ICERMEYEN, BOS OLMAYAN
		// bir kod bekleniyor.
		if !strings.HasPrefix(kalan, "/") || strings.Contains(kalan[1:], "/") || kalan[1:] == "" {
			http.NotFound(w, r)
			return
		}
		// ASCII'ye SINIRLI buyultme: strings.ToUpper Unicode kurallarina
		// gore 'ı' (Turkce noktasiz i) gibi harfleri de "I"ye cevirip
		// ASCII-olmayan bir girdiyi gecerli bir kod SANDIRABILIRDI
		// (bulgu 3a, "ıt" -> "IT").
		kod := asciiBuyult(kalan[1:])
		if !ulkeKoduMu(kod) {
			http.Error(w, "gecersiz ulke kodu", http.StatusBadRequest)
			return
		}
		n := ulkeAlanlariVarsayilan
		if s := r.URL.Query().Get("n"); s != "" {
			if v, err := strconv.Atoi(s); err == nil {
				n = v
			}
		}
		alanlar := []string{}
		if okuyucu != nil {
			if a, ok := okuyucu.UlkeAlanlari(r.Context(), kod, n); ok {
				alanlar = a
			}
		}
		jsonYaz(w, alanlar)
	}
}

// handleAlanUlke, /api/alan-ulke?alan=<ad>: bir alan adinin son gorulen
// ulkeleri. Alan adi kucuk harfe ve sondaki noktasiz bicime cevrilir
// (haritaya o bicimde yaziliyor).
func handleAlanUlke(okuyucu redis.UlkeOkuyucu) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		alan := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(r.URL.Query().Get("alan")), "."))
		if alan == "" {
			http.Error(w, "alan parametresi gerekli", http.StatusBadRequest)
			return
		}
		ulkeler := []string{}
		if okuyucu != nil {
			if u, ok := okuyucu.AlanUlkeleri(r.Context(), alan); ok {
				ulkeler = u
			}
		}
		jsonYaz(w, struct {
			Alan    string   `json:"alan"`
			Ulkeler []string `json:"ulkeler"`
		}{alan, ulkeler})
	}
}

// ulkeKoduMu: iki BUYUK harf (Redis anahtarlari buyuk harfli).
func ulkeKoduMu(s string) bool {
	return len(s) == 2 && s[0] >= 'A' && s[0] <= 'Z' && s[1] >= 'A' && s[1] <= 'Z'
}

// asciiBuyult, SADECE ASCII 'a'-'z' baytlarini buyutur. strings.ToUpper
// Unicode kurallarina gore calisir ve "ı" (U+0131, Turkce noktasiz i)
// gibi ASCII-olmayan harfleri de "I"ye cevirebilir -- bu da gecersiz
// bir girdiyi (orn. "ıt") gecerli bir ulke koduna ("IT") DONUSTURURDU
// (bulgu 3a). Bayt duzeyinde calistigi icin UTF-8 coklu-bayt
// karakterlerinin devam baytlarina (>=0x80) DOKUNMAZ.
func asciiBuyult(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 'a' + 'A'
		}
	}
	return string(b)
}

// jsonYaz, degeri JSON olarak yazar; kodlama hatasinda "[]".
func jsonYaz(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	veri, err := json.Marshal(v)
	if err != nil {
		w.Write([]byte("[]"))
		return
	}
	w.Write(veri)
}

// uclariBagla, tum HTTP yollarini tek yerde toplar. Yeni bir uc eklerken
// (orn. /api/kurallar) yalnizca burasi ve yukaridaki desen degisir.
// Salt-okunur uclar saltOkunur ile (GET/HEAD disinda 405), kurallar/
// gruplar/zamanplanlari/sorgular/temizle/katalog/alan-ulke ikiliYolBagla
// ile (sondaki "/" varyanti da AYNI handler'a) baglanir (bulgu 3a).
func uclariBagla(mux *http.ServeMux, istemci *redis.Client, panel http.Handler) {
	ikiliYolBagla(mux, "/api/sorgular", saltOkunur(handleSorgular(istemci)))
	ikiliYolBagla(mux, "/api/sorgular/temizle", handleTemizle(istemci))
	ikiliYolBagla(mux, "/api/katalog", saltOkunur(handleKatalog(istemci)))
	ikiliYolBagla(mux, "/api/kurallar", handleKurallar(istemci))
	ikiliYolBagla(mux, "/api/gruplar", handleGruplar(istemci))
	ikiliYolBagla(mux, "/api/zamanplanlari", handleZamanPlanlari(istemci))
	mux.HandleFunc("/api/ulkeler", saltOkunur(handleUlkeler(istemci)))
	mux.HandleFunc("/api/ulkeler/", saltOkunur(handleUlkeler(istemci)))
	ikiliYolBagla(mux, "/api/alan-ulke", saltOkunur(handleAlanUlke(istemci)))

	// Kok EN SONA baglanir: ServeMux en uzun eslesen deseni sectigi icin
	// sira aslinda onemli degil, ama okurken "once API, sonra statik"
	// siralamasi niyeti gosteriyor.
	mux.Handle("/", panel)
}

// guvenlikSarmalayici, HER yanita tiklama-hirsizligi (clickjacking)
// karsitligi basliklarini ekler ve Host basligini DENETLER. Content-
// Type kalkani (parcaUcu) CSRF'e karsi YETERLI DEGILDI: saldirganin
// kontrol ettigi bir alan adi (DNS rebinding ile) 127.0.0.1'e cozulup
// AYNI KOKENDEN gorunerek application/json govdeyi sorunsuz
// gonderebilirdi -- Host kontrolu bu yolu KAPATIR (bulgu Ö10, bilinen
// DNS rebinding maddesinin 3c'nin itirazi uzerine yukseltilmesi).
func guvenlikSarmalayici(izinliHostlar []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")

		if !hostGecerliMi(r.Host, izinliHostlar) {
			http.Error(w, "gecersiz Host basligi", http.StatusMisdirectedRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// hostGecerliMi, Host basliginin bir IP literali, "localhost" ya da
// yapilandirilmis (webpanel { host AD }) bir ad OLUP OLMADIGINI soyler.
// Saldirganin alan adi 127.0.0.1'e cozulse bile Host basligi o alan
// adini TASIR (tarayici degistirmez) -- bu kontrol boyle bir istegi
// reddeder.
func hostGecerliMi(host string, izinliHostlar []string) bool {
	h := host
	if hh, _, err := net.SplitHostPort(host); err == nil {
		h = hh
	}
	if h == "localhost" {
		return true
	}
	if net.ParseIP(h) != nil {
		return true
	}
	for _, izinli := range izinliHostlar {
		if strings.EqualFold(h, izinli) {
			return true
		}
	}
	return false
}

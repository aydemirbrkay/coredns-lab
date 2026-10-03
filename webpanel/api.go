package webpanel

import (
	"context"
	"encoding/json"
	"io"
	"mime"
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
		case http.MethodGet:
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			if depo == nil {
				w.Write([]byte(bos))
				return
			}
			// TODO(Gorev 7): err burada 503'e cevrilecek -- "Redis'e
			// erisilemedi" ile "kayit yok" bu ucta HENUZ ayrilmiyor,
			// yalnizca Depo imzasi (Gorev 1) burada uyumlu tutuluyor.
			ham, tamam, _ := oku(depo, r.Context())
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
				http.Error(w, "redis baglantisi yok", http.StatusServiceUnavailable)
				return
			}
			ham, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "govde okunamadi", http.StatusBadRequest)
				return
			}
			if err := kaydet(r.Context(), depo, ham); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusOK)

		default:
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
func handleUlkeler(okuyucu redis.UlkeOkuyucu) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		kod := strings.ToUpper(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/ulkeler"), "/"))
		if kod == "" {
			dagilim := []redis.UlkeSayisi{}
			if okuyucu != nil {
				if d, ok := okuyucu.UlkeDagilimi(r.Context()); ok {
					dagilim = d
				}
			}
			jsonYaz(w, dagilim)
			return
		}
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
func uclariBagla(mux *http.ServeMux, istemci *redis.Client, panel http.Handler) {
	mux.HandleFunc("/api/sorgular", handleSorgular(istemci))
	mux.HandleFunc("/api/sorgular/temizle", handleTemizle(istemci))
	mux.HandleFunc("/api/katalog", handleKatalog(istemci))
	mux.HandleFunc("/api/kurallar", handleKurallar(istemci))
	mux.HandleFunc("/api/gruplar", handleGruplar(istemci))
	mux.HandleFunc("/api/zamanplanlari", handleZamanPlanlari(istemci))
	mux.HandleFunc("/api/ulkeler", handleUlkeler(istemci))
	mux.HandleFunc("/api/ulkeler/", handleUlkeler(istemci))
	mux.HandleFunc("/api/alan-ulke", handleAlanUlke(istemci))

	// Kok EN SONA baglanir: ServeMux en uzun eslesen deseni sectigi icin
	// sira aslinda onemli degil, ama okurken "once API, sonra statik"
	// siralamasi niyeti gosteriyor.
	mux.Handle("/", panel)
}

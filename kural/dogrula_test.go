package kural

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// sahteDepo, Depo arayuzunu bellekte karsilar -- redis.Client'a
// BAGIMLI OLMADAN dogrulama mantigini test etmek icin. okuHatasi/
// gruplarOkuHatasi/planlarOkuHatasi set edilirse o parcanin okuma
// metodu (nil,false,hata) doner -- Redis'e erisilemedigi durumu
// taklit eder, "anahtar yok" (varMi=false, err=nil) ile KARISTIRILMAZ.
type sahteDepo struct {
	govde      []byte
	varMi      bool
	okuHatasi  error
	yazHatasi  error
	sonYazilan []byte

	gruplar, planlar, sonGruplar, sonPlanlar []byte
	gruplarOkuHatasi, planlarOkuHatasi       error
}

func (s *sahteDepo) ProfilJSON(ctx context.Context) ([]byte, bool, error) {
	if s.okuHatasi != nil {
		return nil, false, s.okuHatasi
	}
	return s.govde, s.varMi, nil
}
func (s *sahteDepo) ProfilJSONYaz(ctx context.Context, veri []byte) error {
	if s.yazHatasi != nil {
		return s.yazHatasi
	}
	s.sonYazilan = veri
	return nil
}

func (s *sahteDepo) GruplarJSON(context.Context) ([]byte, bool, error) {
	if s.gruplarOkuHatasi != nil {
		return nil, false, s.gruplarOkuHatasi
	}
	return s.gruplar, s.gruplar != nil, nil
}
func (s *sahteDepo) GruplarJSONYaz(_ context.Context, veri []byte) error {
	if s.yazHatasi != nil {
		return s.yazHatasi
	}
	s.sonGruplar = veri
	return nil
}
func (s *sahteDepo) PlanlarJSON(context.Context) ([]byte, bool, error) {
	if s.planlarOkuHatasi != nil {
		return nil, false, s.planlarOkuHatasi
	}
	return s.planlar, s.planlar != nil, nil
}
func (s *sahteDepo) PlanlarJSONYaz(_ context.Context, veri []byte) error {
	if s.yazHatasi != nil {
		return s.yazHatasi
	}
	s.sonPlanlar = veri
	return nil
}

func gecerliProfilJSON() []byte {
	return []byte(`{
		"ad": "varsayilan",
		"yonlendirmeler": [{"id": 1, "ad": "Uyarı sayfası", "hedef": "intersys.local"}],
		"kurallar": [
			{
				"id": 1, "ad": "Instagram serbest", "aksiyon": "allow",
				"kosul": {"combinator":"and","rules":[
					{"field":"platform","operator":"=","value":"instagram"}
				]}
			},
			{
				"id": 2, "ad": "Sosyal medya engelle", "aksiyon": "block", "block_bicimi": "ZERO_IP",
				"kosul": {"combinator":"and","rules":[
					{"field":"kategori","operator":"=","value":"sosyal_medya"}
				]}
			},
			{
				"id": 3, "ad": "Reklamlari yonlendir", "aksiyon": "yonlendir", "hedef_id": 1,
				"kosul": {"combinator":"and","rules":[
					{"field":"kategori","operator":"=","value":"reklam"}
				]}
			}
		]
	}`)
}

// --------------------------------------------------------------------
// YuklePolitika
// --------------------------------------------------------------------

func TestYuklePolitikaProfilYoksaBosProfilYuklerHataVermez(t *testing.T) {
	depo := &sahteDepo{varMi: false}
	if err := YuklePolitika(context.Background(), depo); err != nil {
		t.Fatalf("profil yokken YuklePolitika hata vermemeliydi: %v", err)
	}
	if Aktif() == nil {
		t.Fatal("profil yoksa BOS bir profil devreye girmeliydi (nil DEGIL)")
	}
	if len(Aktif().Kurallar) != 0 {
		t.Fatalf("bos profilde kural olmamali, gelen: %+v", Aktif().Kurallar)
	}
}

func TestYuklePolitikaGecerliProfiliYukler(t *testing.T) {
	depo := &sahteDepo{govde: gecerliProfilJSON(), varMi: true}
	if err := YuklePolitika(context.Background(), depo); err != nil {
		t.Fatalf("YuklePolitika: %v", err)
	}
	if len(Aktif().Kurallar) != 3 {
		t.Fatalf("3 kural bekleniyordu, gelen: %d", len(Aktif().Kurallar))
	}
}

func TestYuklePolitikaBozukJSONHataDonerEskiKalir(t *testing.T) {
	// Once GECERLI bir profil yukle.
	Takas(&Profil{Ad: "eski-gecerli"})

	depo := &sahteDepo{govde: []byte("{ gecerli olmayan json"), varMi: true}
	if err := YuklePolitika(context.Background(), depo); err == nil {
		t.Fatal("bozuk JSON icin hata bekleniyordu")
	}
	if Aktif().Ad != "eski-gecerli" {
		t.Fatalf("hata durumunda ESKI profil KORUNMALIYDI, gelen: %+v", Aktif())
	}
}

// Redis'e GECICI olarak erisilemezse (baglanti/zaman asimi) mevcut
// politika KORUNUR -- "anahtar yok" ile "Redis hatasi" ARTIK ayni
// (nil,false) ile donup bos profili devreye SOKMAZ (bulgu
// Ö1/1a-2/1c-1/2a-1).
func TestYuklePolitikaGeciciHatadaMevcutPolitikayiKorur(t *testing.T) {
	depo := &sahteDepo{govde: gecerliProfilJSON(), varMi: true}
	if err := YuklePolitika(context.Background(), depo); err != nil {
		t.Fatalf("once basarili yukleme bekleniyordu: %v", err)
	}
	if len(Aktif().Kurallar) != 3 {
		t.Fatalf("3 kural bekleniyordu, gelen: %d", len(Aktif().Kurallar))
	}

	depo.okuHatasi = context.DeadlineExceeded
	if err := YuklePolitika(context.Background(), depo); err == nil {
		t.Fatal("Redis hatasinda YuklePolitika hata DONMELIYDI")
	}
	if len(Aktif().Kurallar) != 3 {
		t.Fatalf("Redis hatasinda MEVCUT politika kalmaliydi, gelen kural sayisi: %d", len(Aktif().Kurallar))
	}
}

// --------------------------------------------------------------------
// ProfilKaydet -- POST dogrulamasi (spec S12.2 tablosunun tamami)
// --------------------------------------------------------------------

func TestProfilKaydetGecerliProfiliRedisVeRAMeYazar(t *testing.T) {
	depo := &sahteDepo{}
	if err := ProfilKaydet(context.Background(), depo, gecerliProfilJSON()); err != nil {
		t.Fatalf("ProfilKaydet: %v", err)
	}
	if depo.sonYazilan == nil {
		t.Fatal("Redis'e YAZILMALIYDI")
	}
	if len(Aktif().Kurallar) != 3 {
		t.Fatalf("RAM'e de yansimaliydi, gelen: %d kural", len(Aktif().Kurallar))
	}
}

func TestProfilKaydetGecersizAksiyon400Doner(t *testing.T) {
	depo := &sahteDepo{}
	ham := []byte(`{"ad":"x","kurallar":[{"id":1,"ad":"k","aksiyon":"BILINMEYEN","kosul":{"combinator":"and","rules":[]}}]}`)
	if err := ProfilKaydet(context.Background(), depo, ham); err == nil {
		t.Fatal("gecersiz aksiyon icin hata bekleniyordu")
	}
	if depo.sonYazilan != nil {
		t.Fatal("dogrulama basarisizsa Redis'e HICBIR SEY yazilmamali")
	}
}

func TestProfilKaydetBlockGecersizBicimHataDoner(t *testing.T) {
	depo := &sahteDepo{}
	ham := []byte(`{"ad":"x","kurallar":[{"id":1,"ad":"k","aksiyon":"block","block_bicimi":"YANLIS","kosul":{"combinator":"and","rules":[]}}]}`)
	if err := ProfilKaydet(context.Background(), depo, ham); err == nil {
		t.Fatal("gecersiz block_bicimi icin hata bekleniyordu")
	}
}

func TestProfilKaydetYonlendirVarOlmayanHedefIDHataDoner(t *testing.T) {
	depo := &sahteDepo{}
	ham := []byte(`{"ad":"x","yonlendirmeler":[],"kurallar":[{"id":1,"ad":"k","aksiyon":"yonlendir","hedef_id":99,"kosul":{"combinator":"and","rules":[]}}]}`)
	if err := ProfilKaydet(context.Background(), depo, ham); err == nil {
		t.Fatal("var olmayan hedef_id icin hata bekleniyordu")
	}
}

func TestProfilKaydetYonlendirmeHedefiGecersizHataDoner(t *testing.T) {
	depo := &sahteDepo{}
	ham := []byte(`{"ad":"x","yonlendirmeler":[{"id":1,"ad":"kotu","hedef":""}],"kurallar":[]}`)
	if err := ProfilKaydet(context.Background(), depo, ham); err == nil {
		t.Fatal("bos hedef icin hata bekleniyordu")
	}
}

// hedef, bos DEGIL ama ne gecerli bir IP ne gecerli bir alan adi --
// dns.IsDomainName'in reddettigi (cift bos etiket) tek bir sekli.
func TestProfilKaydetYonlendirmeHedefiNeIPNeAlanAdiHataDoner(t *testing.T) {
	depo := &sahteDepo{}
	ham := []byte(`{"ad":"x","yonlendirmeler":[{"id":1,"ad":"kotu","hedef":"foo..bar"}],"kurallar":[]}`)
	if err := ProfilKaydet(context.Background(), depo, ham); err == nil {
		t.Fatal("ne IP ne alan adi olan hedef icin hata bekleniyordu")
	}
}

func TestProfilKaydetBozukCIDRHataDoner(t *testing.T) {
	depo := &sahteDepo{}
	ham := []byte(`{"ad":"x","kurallar":[{"id":1,"ad":"k","aksiyon":"allow","kosul":{"combinator":"and","rules":[
		{"field":"istemci_ip","operator":"inCIDR","value":"kotu-cidr"}
	]}}]}`)
	if err := ProfilKaydet(context.Background(), depo, ham); err == nil {
		t.Fatal("bozuk CIDR icin hata bekleniyordu")
	}
}

func TestProfilKaydetBosKuralAdiHataDoner(t *testing.T) {
	depo := &sahteDepo{}
	ham := []byte(`{"ad":"x","kurallar":[{"id":1,"ad":"","aksiyon":"allow","kosul":{"combinator":"and","rules":[]}}]}`)
	if err := ProfilKaydet(context.Background(), depo, ham); err == nil {
		t.Fatal("bos kural adi icin hata bekleniyordu")
	}
}

// Gruplar/Zaman planlari kaydinda profil OKUNAMAZSA (Redis hatasi)
// hicbir sey yazilmaz, politika takas edilmez -- eskiden bu hata
// "profil yok" sayilip BOS profil derlenip Redis'e YAZILIYORDU, bu da
// kullanilan bir grubun korumasini atlatiyordu (bulgu Ö1/1a-2/1c-1/2a-1).
func TestKaydetProfilOkumaHatasindaYazmazTakasEtmez(t *testing.T) {
	Takas(&Profil{Ad: "korunan", Kurallar: []Kural{{ID: 1, Ad: "k", Aksiyon: Allow}}})
	depo := &sahteDepo{okuHatasi: context.DeadlineExceeded, gruplar: []byte(birGrup)}

	err := GruplarKaydet(context.Background(), depo, []byte(`[]`))
	if err == nil {
		t.Fatal("profil okunamazken GruplarKaydet hata DONMELIYDI")
	}
	if !errors.Is(err, ErrDepoOkunamadi) {
		t.Fatalf("hata ErrDepoOkunamadi ile sarilmaliydi, gelen: %v", err)
	}
	if depo.sonGruplar != nil {
		t.Fatalf("profil okunamazken gruplar Redis'e YAZILMAMALIYDI, gelen: %s", depo.sonGruplar)
	}
	if len(Aktif().Kurallar) != 1 || Aktif().Ad != "korunan" {
		t.Fatalf("RAM'deki politika DEGISMEMELIYDI, gelen: %+v", Aktif())
	}
}

func TestProfilKaydetRedisHatasindaRAMeDokunmaz(t *testing.T) {
	Takas(&Profil{Ad: "korunan-eski"})
	depo := &sahteDepo{yazHatasi: context.DeadlineExceeded}

	if err := ProfilKaydet(context.Background(), depo, gecerliProfilJSON()); err == nil {
		t.Fatal("Redis yazma hatasi ProfilKaydet'ten YUKARI YANSIMALI")
	}
	if Aktif().Ad != "korunan-eski" {
		t.Fatalf("Redis basarisizsa RAM DEGISMEMELI, gelen: %+v", Aktif())
	}
}

// KULLANILMAYAN yonlendirme adresi, kaydedilen govdeden DUSER (spec S3.4).
func TestProfilKaydetKullanilmayanYonlendirmeDuser(t *testing.T) {
	depo := &sahteDepo{}
	ham := []byte(`{
		"ad": "x",
		"yonlendirmeler": [
			{"id": 1, "ad": "kullanilan", "hedef": "10.38.0.1"},
			{"id": 2, "ad": "kullanilmayan", "hedef": "10.38.0.2"}
		],
		"kurallar": [
			{"id": 1, "ad": "k", "aksiyon": "yonlendir", "hedef_id": 1,
			 "kosul": {"combinator":"and","rules":[{"field":"platform","operator":"=","value":"x"}]}}
		]
	}`)
	if err := ProfilKaydet(context.Background(), depo, ham); err != nil {
		t.Fatalf("ProfilKaydet: %v", err)
	}
	if len(Aktif().Yonlendirmeler) != 1 || Aktif().Yonlendirmeler[0].Ad != "kullanilan" {
		t.Fatalf("yalnizca KULLANILAN adres kalmaliydi, gelen: %+v", Aktif().Yonlendirmeler)
	}
}

// ProfilKaydet'in Redis'e yazdigi govde, panelin gonderdigi RQB BICIMINDE
// kalmali: GET /api/kurallar bu govdeyi AYNEN panele dondurur ve CoreDNS
// yeniden acilinca YuklePolitika onu Dugum.UnmarshalJSON ile tekrar
// cozer. Derlenmis ic yapi (YaprakMi/Cocuklar/Agi) yazilirsa panel
// agaci acinca coker ve yeniden acilista her kosul bos yapraga donusur
// -- kurallar ilk yeniden baslatmada sessizce devre disi kalir.
func TestProfilKaydetRedisteRQBBiciminiKorurVeYenidenYuklenir(t *testing.T) {
	govde := []byte(`{"ad":"varsayilan","yonlendirmeler":[],"kurallar":[
		{"id":1,"ad":"instagram","aksiyon":"block","block_bicimi":"ZERO_IP",
		 "kosul":{"combinator":"and","rules":[
			{"field":"domain","operator":"subdomainOf","value":"instagram.com"},
			{"combinator":"or","not":true,"rules":[
				{"field":"istemci_ip","operator":"inCIDR","value":"10.0.0.0/8"}
			]}
		 ]}}
	]}`)
	depo := &sahteDepo{}
	if err := ProfilKaydet(context.Background(), depo, govde); err != nil {
		t.Fatalf("ProfilKaydet: %v", err)
	}

	yazilan := string(depo.sonYazilan)
	if strings.Contains(yazilan, "YaprakMi") || strings.Contains(yazilan, "Cocuklar") {
		t.Fatalf("Redis'e derlenmis ic yapi yazildi, RQB bicimi bekleniyordu: %s", yazilan)
	}
	var geri struct {
		Kurallar []struct {
			Kosul struct {
				Combinator string            `json:"combinator"`
				Rules      []json.RawMessage `json:"rules"`
			} `json:"kosul"`
		} `json:"kurallar"`
	}
	if err := json.Unmarshal(depo.sonYazilan, &geri); err != nil {
		t.Fatalf("yazilan govde cozulemedi: %v", err)
	}
	if len(geri.Kurallar) != 1 || geri.Kurallar[0].Kosul.Combinator != "and" || len(geri.Kurallar[0].Kosul.Rules) != 2 {
		t.Fatalf("kosul RQB bicimde geri okunamadi: %s", yazilan)
	}

	// CoreDNS yeniden acilisi: yazilan govde tekrar yuklenir ve AYNI
	// sekilde degerlendirilir (NOT dahil).
	Takas(nil)
	if err := YuklePolitika(context.Background(), &sahteDepo{govde: depo.sonYazilan, varMi: true}); err != nil {
		t.Fatalf("yazilan govde yeniden yuklenemedi: %v", err)
	}
	kosul := &Aktif().Kurallar[0].Kosul
	if !kosul.Degerlendir(qcTam("www.instagram.com", "127.0.0.1", "", "")) {
		t.Error("yeniden yuklemeden sonra 127.0.0.1'den www.instagram.com eslesmeliydi")
	}
	if kosul.Degerlendir(qcTam("www.instagram.com", "10.1.2.3", "", "")) {
		t.Error("NOT'lu grup yeniden yuklemede kayboldu: 10.1.2.3 eslesmemeliydi")
	}
	if kosul.Degerlendir(qcTam("google.com", "127.0.0.1", "", "")) {
		t.Error("google.com eslesmemeliydi")
	}
}

// --------------------------------------------------------------------
// Gorev 2: kural agaci ve politika dogrulamasi -- reddedilen girdiler
// --------------------------------------------------------------------

// TestDogrulaReddeder, Gorev 2 kararlarindan REDDEDILMESI gereken her
// girdiyi tek tek sinar. Alt test adlari ilgili bulgu kodunu tasir.
func TestDogrulaReddeder(t *testing.T) {
	kosulluProfil := func(kosulJSON string) []byte {
		return []byte(`{"ad":"x","kurallar":[{"id":1,"ad":"k","aksiyon":"allow","kosul":` + kosulJSON + `}]}`)
	}

	testler := map[string]func() error{
		"Ana1-2_1a-1_ic_ice_bos_alt_grup": func() error {
			ham := kosulluProfil(`{"combinator":"and","not":true,"rules":[
				{"combinator":"and","rules":[]}
			]}`)
			return ProfilKaydet(context.Background(), &sahteDepo{}, ham)
		},
		"1a-6_bilinmeyen_field": func() error {
			ham := kosulluProfil(`{"combinator":"and","rules":[
				{"field":"domian","operator":"=","value":"a.com"}
			]}`)
			return ProfilKaydet(context.Background(), &sahteDepo{}, ham)
		},
		"1a-7_gecersiz_combinator": func() error {
			ham := kosulluProfil(`{"combinator":"xor","rules":[
				{"field":"domain","operator":"=","value":"a.com"}
			]}`)
			return ProfilKaydet(context.Background(), &sahteDepo{}, ham)
		},
		"1a-8_uyesiz_grup": func() error {
			return GruplarKaydet(context.Background(), &sahteDepo{}, []byte(`[{"id":1,"ad":"bos","uyeler":[]}]`))
		},
		"Ana1-5_yinelenen_kural_id": func() error {
			ham := []byte(`{"ad":"x","kurallar":[
				{"id":1,"ad":"a","aksiyon":"allow","kosul":{"combinator":"and","rules":[]}},
				{"id":1,"ad":"b","aksiyon":"allow","kosul":{"combinator":"and","rules":[]}}
			]}`)
			return ProfilKaydet(context.Background(), &sahteDepo{}, ham)
		},
		"Ana1-5_yinelenen_yonlendirme_id": func() error {
			ham := []byte(`{"ad":"x","yonlendirmeler":[
				{"id":1,"ad":"a","hedef":"10.0.0.1"},
				{"id":1,"ad":"b","hedef":"10.0.0.2"}
			],"kurallar":[
				{"id":1,"ad":"k","aksiyon":"yonlendir","hedef_id":1,
				 "kosul":{"combinator":"and","rules":[{"field":"domain","operator":"=","value":"a.com"}]}}
			]}`)
			return ProfilKaydet(context.Background(), &sahteDepo{}, ham)
		},
		"3c_loopback_hedef": func() error {
			ham := []byte(`{"ad":"x","yonlendirmeler":[{"id":1,"ad":"a","hedef":"127.0.0.1"}],"kurallar":[
				{"id":1,"ad":"k","aksiyon":"yonlendir","hedef_id":1,
				 "kosul":{"combinator":"and","rules":[{"field":"domain","operator":"=","value":"a.com"}]}}
			]}`)
			return ProfilKaydet(context.Background(), &sahteDepo{}, ham)
		},
		"3c_unspecified_hedef": func() error {
			ham := []byte(`{"ad":"x","yonlendirmeler":[{"id":1,"ad":"a","hedef":"0.0.0.0"}],"kurallar":[
				{"id":1,"ad":"k","aksiyon":"yonlendir","hedef_id":1,
				 "kosul":{"combinator":"and","rules":[{"field":"domain","operator":"=","value":"a.com"}]}}
			]}`)
			return ProfilKaydet(context.Background(), &sahteDepo{}, ham)
		},
		"3a_bos_govde_profil": func() error {
			return ProfilKaydet(context.Background(), &sahteDepo{}, []byte(""))
		},
		"3a_null_govde_profil": func() error {
			return ProfilKaydet(context.Background(), &sahteDepo{}, []byte("null"))
		},
		"3a_null_govde_gruplar": func() error {
			return GruplarKaydet(context.Background(), &sahteDepo{}, []byte("null"))
		},
		"3a_null_govde_planlar": func() error {
			return PlanlarKaydet(context.Background(), &sahteDepo{}, []byte("null"))
		},
	}
	for ad, yap := range testler {
		t.Run(ad, func(t *testing.T) {
			if err := yap(); err == nil {
				t.Fatalf("%s: hata bekleniyordu", ad)
			}
		})
	}
}

// Bastaki/sondaki bosluklu bir IP hedef KIRPILIR ve kirpilmis haliyle
// ayristirilir -- aksi halde ne IP ne alan adi sayilip bozuk bir CNAME
// uretiyordu (bulgu 1a-9).
func TestProfiliDerleYonlendirmeHedefiKirpilirVeEslesir(t *testing.T) {
	ham := []byte(`{"ad":"x","yonlendirmeler":[{"id":1,"ad":"a","hedef":" 10.0.0.2 "}],"kurallar":[
		{"id":1,"ad":"k","aksiyon":"yonlendir","hedef_id":1,
		 "kosul":{"combinator":"and","rules":[{"field":"domain","operator":"=","value":"a.com"}]}}
	]}`)
	pol, err := ayristirVeDogrula(ham)
	if err != nil {
		t.Fatalf("ayristirVeDogrula: %v", err)
	}
	hedef := pol.Hedef(1)
	if hedef == nil || hedef.Hedef != "10.0.0.2" {
		t.Fatalf("hedef kirpilmis olarak saklanmaliydi, gelen: %+v", hedef)
	}
	if hedef.IP == nil || hedef.IP.String() != "10.0.0.2" {
		t.Fatalf("IP dogru ayristirilmamis: %+v", hedef)
	}
}

// Dogrula, salt-okunur tanilama araclarinin (tools/redis-profil-dogrula)
// kullandigi disa acik yuzey -- derle'nin ince bir sarmalayicisi,
// hicbir sey YAZMAZ/TAKAS ETMEZ.
func TestDogrula(t *testing.T) {
	if err := Dogrula(gecerliProfilJSON(), nil, nil); err != nil {
		t.Fatalf("gecerli profil icin Dogrula hata dondurdu: %v", err)
	}

	gecersiz := []byte(`{"ad":"x","kurallar":[{"id":1,"ad":"k","aksiyon":"GECERSIZ","kosul":{"combinator":"and","rules":[]}}]}`)
	if err := Dogrula(gecersiz, nil, nil); err == nil {
		t.Fatal("gecersiz profil icin Dogrula nil dondurdu")
	}
}

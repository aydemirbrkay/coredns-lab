package kural

import (
	"context"
	"testing"
)

// sahteDepo, Depo arayuzunu bellekte karsilar -- redis.Client'a
// BAGIMLI OLMADAN dogrulama mantigini test etmek icin.
type sahteDepo struct {
	govde      []byte
	varMi      bool
	yazHatasi  error
	sonYazilan []byte
}

func (s *sahteDepo) ProfilJSON(ctx context.Context) ([]byte, bool) {
	return s.govde, s.varMi
}
func (s *sahteDepo) ProfilJSONYaz(ctx context.Context, veri []byte) error {
	if s.yazHatasi != nil {
		return s.yazHatasi
	}
	s.sonYazilan = veri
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

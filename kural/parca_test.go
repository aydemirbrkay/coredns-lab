package kural

import (
	"context"
	"strings"
	"sync"
	"testing"
)

const (
	grupluProfil = `{"ad":"varsayilan","yonlendirmeler":[],"kurallar":[{"id":1,"ad":"misafir engel","aksiyon":"block","block_bicimi":"ZERO_IP",` +
		`"kosul":{"combinator":"and","rules":[{"field":"grup","operator":"=","value":"1"}]}}]}`
	birGrup = `[{"id":1,"ad":"misafir","uyeler":["10.38.0.0/24"]}]`
)

// Review Focus: kuralin kullandigi grup silinemez; hicbir sey yazilmaz.
func TestGruplarKaydetKullanilanGrubuSilmeyiReddeder(t *testing.T) {
	depo := &sahteDepo{govde: []byte(grupluProfil), varMi: true, gruplar: []byte(birGrup)}
	err := GruplarKaydet(context.Background(), depo, []byte(`[]`))
	if err == nil || !strings.Contains(err.Error(), "grup") {
		t.Fatalf("kullanilan grup silinememeli, err=%v", err)
	}
	if depo.sonGruplar != nil {
		t.Fatal("gecersiz kayitta Redis'e yazilmamali")
	}
}

func TestProfilKaydetBulunamayanGrubaBakanKuraliReddeder(t *testing.T) {
	depo := &sahteDepo{gruplar: []byte(`[]`)}
	if err := ProfilKaydet(context.Background(), depo, []byte(grupluProfil)); err == nil {
		t.Fatal("olmayan gruba bakan kural reddedilmeli")
	}
	if depo.sonYazilan != nil {
		t.Fatal("gecersiz profil yazilmamali")
	}
}

// Grup uyeleri degisince AYNI kural yeni uyeleri gormeli: profil
// yeniden derlenip tek isaretcide takas edilir.
func TestGruplarKaydetYeniUyelerHemenDevrede(t *testing.T) {
	depo := &sahteDepo{govde: []byte(grupluProfil), varMi: true, gruplar: []byte(birGrup)}
	t.Cleanup(func() { Takas(nil) })
	if err := GruplarKaydet(context.Background(), depo, []byte(`[{"id":1,"ad":" misafir ","uyeler":[" 192.168.5.0/24 "]}]`)); err != nil {
		t.Fatalf("GruplarKaydet: %v", err)
	}
	if !strings.Contains(string(depo.sonGruplar), `"ad":"misafir","uyeler":["192.168.5.0/24"]`) {
		t.Fatalf("normallestirilmis liste yazilmali: %s", depo.sonGruplar)
	}
	kosul := &Aktif().Kurallar[0].Kosul
	if !kosul.Degerlendir(qcTam("a.com", "192.168.5.9", "", "")) || kosul.Degerlendir(qcTam("a.com", "10.38.0.5", "", "")) {
		t.Fatal("yeni uyeler devrede olmali, eskiler olmamali")
	}
}

func TestPlanlarKaydetBirlesikUyesiBirlesikReddedilir(t *testing.T) {
	depo := &sahteDepo{}
	ham := `[{"id":1,"ad":"a","tur":"birlesik","uye_idler":[2]},{"id":2,"ad":"b","tur":"birlesik","uye_idler":[1]}]`
	if err := PlanlarKaydet(context.Background(), depo, []byte(ham)); err == nil || !strings.Contains(err.Error(), "birlesik") {
		t.Fatalf("birlesik uye reddedilmeli, err=%v", err)
	}
	if depo.sonPlanlar != nil {
		t.Fatal("gecersiz plan listesi yazilmamali")
	}
}

func TestYuklePolitikaUcParcayiBirlikteYukler(t *testing.T) {
	profil := `{"ad":"varsayilan","yonlendirmeler":[],"kurallar":[{"id":1,"ad":"k","aksiyon":"block","block_bicimi":"ZERO_IP",` +
		`"kosul":{"combinator":"and","rules":[{"field":"grup","operator":"=","value":"1"},{"field":"zaman","operator":"icinde","value":"1"}]}}]}`
	planlar := `[{"id":1,"ad":"hep","tur":"tekil","gunler":["pzt","sal","car","per","cum","cmt","paz"],"baslangic":"00:00","bitis":"23:59"}]`
	depo := &sahteDepo{govde: []byte(profil), varMi: true, gruplar: []byte(birGrup), planlar: []byte(planlar)}
	t.Cleanup(func() { Takas(nil) })
	if err := YuklePolitika(context.Background(), depo); err != nil {
		t.Fatalf("YuklePolitika: %v", err)
	}
	q := qcTam("a.com", "10.38.0.5", "", "")
	q.Simdi = an(t, "car", "12:00")
	if !Aktif().Kurallar[0].Kosul.Degerlendir(q) {
		t.Fatal("grup + zaman kurali eslesmeliydi")
	}
}

// Review Focus: Redis'teki profil bozukken (eski panelin block_bicimi'siz
// kurali) grup kaydi reddedilir -- hata sorunlu kurali ADIYLA soyler.
func TestGruplarKaydetBozukMevcutProfildeKuraliAdlandirir(t *testing.T) {
	eski := `{"ad":"varsayilan","kurallar":[{"id":1,"ad":"ytb veya tw","aksiyon":"block",` +
		`"kosul":{"combinator":"or","rules":[{"field":"platform","operator":"=","value":"youtube"}]}}]}`
	depo := &sahteDepo{govde: []byte(eski), varMi: true}
	err := GruplarKaydet(context.Background(), depo, []byte(birGrup))
	if err == nil || !strings.Contains(err.Error(), "ytb veya tw") {
		t.Fatalf("hata sorunlu kurali adlandirmali, err=%v", err)
	}
	// Gruplar sekmesindeki kullanici sorunun KURALLARDA oldugunu ve nereye
	// bakacagini gormeli.
	if !strings.Contains(err.Error(), "DNS sorgu kurallari") {
		t.Fatalf("hata DNS sorgu kurallari sekmesini isaret etmeli, err=%v", err)
	}
	perr := PlanlarKaydet(context.Background(), depo, []byte(`[]`))
	if perr == nil || !strings.Contains(perr.Error(), "DNS sorgu kurallari") {
		t.Fatalf("plan kaydinda da ayni baglam olmali, err=%v", perr)
	}
}

// Profil KENDISI kaydedilirken baglam eklenmez: kullanici zaten kurallar
// sekmesinde, mesaj kisa kalmali.
func TestProfilKaydetHatasindaSekmeBaglamiYok(t *testing.T) {
	err := ProfilKaydet(context.Background(), &sahteDepo{gruplar: []byte(`[]`)}, []byte(grupluProfil))
	if err == nil || strings.Contains(err.Error(), "DNS sorgu kurallari") {
		t.Fatalf("profil kaydinda sekme baglami olmamali, err=%v", err)
	}
}

// Review Focus / spec S11: N goroutine surekli Degerlendir cagirirken
// politika kaydedilip takas edilir; -race temiz kalmali.
func TestKayitVeDegerlendirmeEszamanliYarissiz(t *testing.T) {
	depo := &esZamanliDepo{govde: []byte(grupluProfil), varMi: true, gruplar: []byte(birGrup)}
	t.Cleanup(func() { Takas(nil) })
	if err := YuklePolitika(context.Background(), depo); err != nil {
		t.Fatalf("YuklePolitika: %v", err)
	}
	var wg sync.WaitGroup
	dur := make(chan struct{})
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			q := qcTam("a.com", "10.38.0.5", "", "")
			for {
				select {
				case <-dur:
					return
				default:
				}
				if p := Aktif(); p != nil && len(p.Kurallar) > 0 {
					p.Kurallar[0].Kosul.Degerlendir(q)
				}
			}
		}()
	}
	for i := 0; i < 50; i++ {
		uye := "10.38.0.0/24"
		if i%2 == 1 {
			uye = "192.168.0.0/16"
		}
		if err := GruplarKaydet(context.Background(), depo, []byte(`[{"id":1,"ad":"misafir","uyeler":["`+uye+`"]}]`)); err != nil {
			t.Fatal(err)
		}
	}
	close(dur)
	wg.Wait()
}

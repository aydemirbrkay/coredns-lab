package dnsfilter

import (
	"net"
	"testing"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// durumla, verilen kurallar ve siniflandirmalarla bir filtre kurar.
// Kurallar KENDI kapsam_tipi/kapsam alanlarina gore dogru haritaya
// dagitilir (Dilim 4) -- bos/global ise bosGlobalDurum'un kullandigi
// "kapsamGlobal" anahtarina gider.
//
// kurallariYukle (setup.go) ile KASITLI OLARAK PARALEL: o gercek
// veritabanindan okuyup ayni dagitim mantigini uyguluyor, bu ise ayni
// mantigi DB'siz, hizli birim testleri icin tekrarliyor. Ikisi
// AYRISIRSA testler gercek davranisi kanitlamaz -- degisiklik yapan
// biri digerini unutursa bu fonksiyonu da guncellemeli.
func durumla(t *testing.T, kurallar []storage.Kural, siniflar map[string]Siniflandirma) (*DNSFilter, *altHalka) {
	t.Helper()

	// servisAlanAdlari, "benzeri" kurallarindaki BILINEN MARKA kisayolu
	// icin: kurallariYukle'deki AYNI turetme, siniflar'dan (girdiler'in
	// test karsiligi).
	servisAlanAdlari := map[string][]string{}
	for alan, s := range siniflar {
		if s.ServisID == "" {
			continue
		}
		servisAlanAdlari[s.ServisID] = append(servisAlanAdlari[s.ServisID], alan)
	}

	d := bosGlobalDurum()
	for _, k := range kurallar {
		kapsam := kapsamGlobal
		if k.KapsamTipi != "" && k.KapsamTipi != "global" {
			kapsam = k.KapsamTipi + ":" + k.Kapsam
		}
		if d.Kurallar[kapsam] == nil {
			d.Kurallar[kapsam] = domainmatch.Yeni[storage.Kural]()
		}
		if d.ServisKurallari[kapsam] == nil {
			d.ServisKurallari[kapsam] = map[string]storage.Kural{}
		}
		if d.KategoriKurallari[kapsam] == nil {
			d.KategoriKurallari[kapsam] = map[string]storage.Kural{}
		}
		if d.BenzeriOtomatlari[kapsam] == nil {
			d.BenzeriOtomatlari[kapsam] = domainmatch.YeniOtomat[storage.Kural]()
		}

		switch {
		case k.HedefTipi == "servis":
			d.ServisKurallari[kapsam][k.Hedef] = k
		case k.HedefTipi == "kategori":
			d.KategoriKurallari[kapsam][k.Hedef] = k
		case k.HedefTipi == "domain" && k.Esleme == "benzeri":
			if alanlar, biliniyor := servisAlanAdlari[k.Hedef]; biliniyor {
				for _, alan := range alanlar {
					d.Kurallar[kapsam].Ekle(alan, k)
				}
			} else {
				d.BenzeriOtomatlari[kapsam].Ekle(k.Hedef, k)
			}
		default:
			d.Kurallar[kapsam].Ekle(k.Hedef, k)
		}
	}
	for _, otomat := range d.BenzeriOtomatlari {
		otomat.Kur()
	}
	for alan, s := range siniflar {
		d.Siniflandirmalar.Ekle(alan, s)
	}

	alt := &altHalka{}
	f := &DNSFilter{Next: alt, UyariIP: net.ParseIP("192.168.1.10")}
	f.DurumuAyarla(d)
	return f, alt
}

// durumlaCihaz, durumla'nin cihaz gruplarini da ayarlayabilen surumu --
// cihaz>grup>global oncelik testleri icin.
func durumlaCihaz(t *testing.T, kurallar []storage.Kural, cihazGruplari map[string]string) (*DNSFilter, *altHalka) {
	t.Helper()
	f, alt := durumla(t, kurallar, nil)
	f.suankiDurum().CihazGruplari = cihazGruplari
	return f, alt
}

var ornekSiniflar = map[string]Siniflandirma{
	"instagram.com":    {Kategori: "sosyal_medya", ServisID: "instagram"},
	"cdninstagram.com": {Kategori: "sosyal_medya", ServisID: "instagram"},
	"x.com":            {Kategori: "sosyal_medya", ServisID: "x"},
	"youtube.com":      {Kategori: "video_yayin", ServisID: "youtube"},
}

// Siniflandirma, kural OLMASA BILE kayda gecmeli: panelin kategori
// dagilimi buna dayaniyor ve engelleme yapmadan once "nerede vakit
// geciriliyor" gorulebilmeli.
func TestSiniflandirmaKuralsizDaKaydaGecer(t *testing.T) {
	f, alt := durumla(t, nil, ornekSiniflar)

	_, k, _ := sorgula(t, f, "www.instagram.com")

	if !alt.cagrildi {
		t.Error("kural yokken sorgu engellendi")
	}
	if k.Aksiyon != karar.Allow {
		t.Errorf("aksiyon = %q", k.Aksiyon)
	}
	if k.Kategori != "sosyal_medya" || k.Servis != "instagram" {
		t.Errorf("siniflandirma kayda gecmedi: kategori=%q servis=%q", k.Kategori, k.Servis)
	}
}

// KATEGORI KURALI: tek satirla o kategorideki TUM servisler engellenir.
func TestKategoriKuraliTumKategoriyiEngeller(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 10, HedefTipi: "kategori", Hedef: "sosyal_medya", Aksiyon: "block"},
	}, ornekSiniflar)

	for _, ad := range []string{"instagram.com", "www.instagram.com", "x.com"} {
		alt.cagrildi = false
		_, k, _ := sorgula(t, f, ad)
		if alt.cagrildi {
			t.Errorf("%s engellenmedi", ad)
		}
		if k.Aksiyon != karar.Block || k.KuralID != "10" {
			t.Errorf("%s: aksiyon=%q kural=%q", ad, k.Aksiyon, k.KuralID)
		}
	}

	// Baska kategorideki servis ETKILENMEMELI.
	alt.cagrildi = false
	_, k, _ := sorgula(t, f, "youtube.com")
	if !alt.cagrildi {
		t.Error("video_yayin kategorisi de engellendi")
	}
	if k.Aksiyon != karar.Allow {
		t.Errorf("youtube aksiyonu = %q", k.Aksiyon)
	}
}

// SERVIS KURALI, kategori kuralindan DAHA OZGUL: kategori engelliyken tek
// bir platform serbest birakilabilmeli (ya da tersi).
func TestServisKuraliKategoriKuraliniEzer(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 10, HedefTipi: "kategori", Hedef: "sosyal_medya", Aksiyon: "block"},
		{ID: 11, HedefTipi: "servis", Hedef: "instagram", Aksiyon: "allow"},
	}, ornekSiniflar)

	// instagram serbest
	_, k, _ := sorgula(t, f, "cdninstagram.com")
	if !alt.cagrildi {
		t.Error("servis istisnasi calismadi")
	}
	if k.Aksiyon != karar.Allow || k.KuralID != "11" {
		t.Errorf("aksiyon=%q kural=%q", k.Aksiyon, k.KuralID)
	}

	// x hala engelli
	alt.cagrildi = false
	_, k2, _ := sorgula(t, f, "x.com")
	if alt.cagrildi {
		t.Error("x.com engellenmedi")
	}
	if k2.KuralID != "10" {
		t.Errorf("x.com kural = %q, kategori kurali olmaliydi", k2.KuralID)
	}
}

// TEKIL ALAN ADI KURALI en ozgul: hem servis hem kategori kuralini ezer.
func TestDomainKuraliHepsiniEzer(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 10, HedefTipi: "kategori", Hedef: "sosyal_medya", Aksiyon: "block"},
		{ID: 11, HedefTipi: "servis", Hedef: "instagram", Aksiyon: "block"},
		{ID: 12, HedefTipi: "domain", Hedef: "cdninstagram.com", Aksiyon: "allow"},
	}, ornekSiniflar)

	_, k, _ := sorgula(t, f, "scontent.cdninstagram.com")
	if !alt.cagrildi {
		t.Error("tekil alan adi istisnasi calismadi")
	}
	if k.KuralID != "12" {
		t.Errorf("kural = %q, tekil alan adi kurali kazanmaliydi", k.KuralID)
	}
}

// Siniflandirilmamis bir alan adi kategori kuralindan ETKILENMEMELI.
func TestSiniflandirilmamisAlanKategoriKuralindanEtkilenmez(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 10, HedefTipi: "kategori", Hedef: "sosyal_medya", Aksiyon: "block"},
	}, ornekSiniflar)

	_, k, _ := sorgula(t, f, "bilinmeyen-site.example")

	if !alt.cagrildi {
		t.Error("siniflandirilmamis alan engellendi")
	}
	if k.Aksiyon != karar.Allow {
		t.Errorf("aksiyon = %q", k.Aksiyon)
	}
	if k.Kategori != "" {
		t.Errorf("kategori = %q, bos olmaliydi", k.Kategori)
	}
}

// Kategori kurali "deny" ise yonlendirme calismali.
func TestKategoriKuraliDenyYonlendirir(t *testing.T) {
	f, _ := durumla(t, []storage.Kural{
		{ID: 10, HedefTipi: "kategori", Hedef: "video_yayin", Aksiyon: "deny"},
	}, ornekSiniflar)

	msg, k, _ := sorgula(t, f, "youtube.com")

	if k.Aksiyon != karar.Deny {
		t.Errorf("aksiyon = %q", k.Aksiyon)
	}
	if msg == nil || len(msg.Answer) != 1 {
		t.Fatalf("uyari adresi donmedi: %+v", msg)
	}
}

// Durum hic ayarlanmamissa DNS calismaya devam etmeli.
func TestDurumsuzFiltreCalisir(t *testing.T) {
	alt := &altHalka{}
	f := &DNSFilter{Next: alt}

	_, k, _ := sorgula(t, f, "instagram.com")

	if !alt.cagrildi {
		t.Error("durumsuz filtre sorguyu engelledi")
	}
	if k.Aksiyon != karar.Allow {
		t.Errorf("aksiyon = %q", k.Aksiyon)
	}
}

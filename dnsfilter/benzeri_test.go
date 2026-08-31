package dnsfilter

import (
	"testing"

	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// BILINMEYEN marka (hicbir siniflandirmada ServisID olarak gecmiyor):
// Aho-Corasick alt dize aramasina duser. Bilinmeyen TLD varyantlari
// (twitch.qgl) DAHIL yakalanmali, alakasiz alan adlari ETKILENMEMELI.
func TestBenzeriBilinmeyenMarkaAltDizeOlarakEslesir(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 20, HedefTipi: "domain", Esleme: "benzeri", Hedef: "donanimarsivi", Aksiyon: "block"},
	}, nil) // siniflandirma YOK -- "donanimarsivi" hicbir servise bagli degil

	eslesmeli := []string{
		"donanimarsivi.com", "www.donanimarsivi.com", "forum.donanimarsivi.com",
		"donanimarsivi.com.tr", "donanimarsivi.net",
	}
	for _, ad := range eslesmeli {
		alt.cagrildi = false
		_, k, _ := sorgula(t, f, ad)
		if alt.cagrildi {
			t.Errorf("%s engellenmedi", ad)
		}
		if k.Aksiyon != karar.Block || k.KuralID != "20" {
			t.Errorf("%s: aksiyon=%q kural=%q", ad, k.Aksiyon, k.KuralID)
		}
	}

	alakasiz := []string{"google.com", "bankaniz.com.tr", "windowsupdate.com"}
	for _, ad := range alakasiz {
		alt.cagrildi = false
		_, k, _ := sorgula(t, f, ad)
		if !alt.cagrildi {
			t.Errorf("%s yanlislikla engellendi", ad)
		}
		if k.Aksiyon != karar.Allow {
			t.Errorf("%s: aksiyon = %q, allow olmaliydi", ad, k.Aksiyon)
		}
	}
}

// BILINEN marka (bir siniflandirmada ServisID olarak geciyor): alt dize
// aramasi HIC KULLANILMAZ, servisin KENDI alan adlari trie'ye eklenir.
// "notinstagram.com" gibi SADECE alt dize icin eslesecek bir alan adi
// bu modda YAKALANMAMALI -- bu, otomatin degil trie'nin devrede oldugunu
// kanitlar.
func TestBenzeriBilinenMarkaServisAlanAdlarinaGenisler(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 21, HedefTipi: "domain", Esleme: "benzeri", Hedef: "instagram", Aksiyon: "block"},
	}, ornekSiniflar) // ornekSiniflar: instagram.com, cdninstagram.com -> ServisID "instagram"

	for _, ad := range []string{"instagram.com", "cdninstagram.com", "scontent.cdninstagram.com"} {
		alt.cagrildi = false
		_, k, _ := sorgula(t, f, ad)
		if alt.cagrildi {
			t.Errorf("%s engellenmedi", ad)
		}
		if k.Aksiyon != karar.Block || k.KuralID != "21" {
			t.Errorf("%s: aksiyon=%q kural=%q", ad, k.Aksiyon, k.KuralID)
		}
	}

	// "notinstagram.com" servis listesinde YOK ve otomat devrede
	// OLMADIGI icin (bilinen marka kisayolu) engellenmemeli.
	alt.cagrildi = false
	_, k, _ := sorgula(t, f, "notinstagram.com")
	if !alt.cagrildi {
		t.Error("notinstagram.com yanlislikla engellendi -- bilinen marka kisayolu alt dize aramasini KULLANMAMALIYDI")
	}
	if k.Aksiyon != karar.Allow {
		t.Errorf("notinstagram.com aksiyonu = %q, allow olmaliydi", k.Aksiyon)
	}
}

// KRITIK: PSL kimlik etiketi daraltmasi olmasa "mail" tokeni
// "mail.google.com" gibi HER "mail." alt alan adini yanlislikla
// yakalardi. Kimlik etiketi "google" oldugu icin (mail bir alt alan
// adi, kayitli alan degil) bu YANLIS eslesme olusmamali.
func TestBenzeriKimlikEtiketiYanlisEslesmeyiOnler(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 22, HedefTipi: "domain", Esleme: "benzeri", Hedef: "mail", Aksiyon: "block"},
	}, nil)

	_, k, _ := sorgula(t, f, "mail.google.com")
	if !alt.cagrildi {
		t.Error("mail.google.com yanlislikla engellendi -- kimlik etiketi 'google', 'mail' degil")
	}
	if k.Aksiyon != karar.Allow {
		t.Errorf("aksiyon = %q, allow olmaliydi", k.Aksiyon)
	}

	// Ama gercek "mail.com" gibi kayitli alanin KENDISI kimlik etiketi
	// "mail" oldugu icin ENGELLENMELI.
	alt.cagrildi = false
	_, k2, _ := sorgula(t, f, "mail.com")
	if alt.cagrildi {
		t.Error("mail.com engellenmedi -- kimlik etiketi TAM OLARAK 'mail'")
	}
	if k2.Aksiyon != karar.Block {
		t.Errorf("mail.com aksiyonu = %q, block olmaliydi", k2.Aksiyon)
	}
}

// ONCELIK: tekil alan adi (trie) kurali, benzeri (otomat) kuralindan
// DAHA OZGUL -- ikisi de eslesirse trie kazanmali (bkz. cozumleKapsamda
// sirasi: trie -> benzeri -> servis -> kategori).
func TestBenzeriTrieKuraliOncelikliKazanir(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 30, HedefTipi: "domain", Esleme: "benzeri", Hedef: "twitch", Aksiyon: "block"},
		{ID: 31, HedefTipi: "domain", Esleme: "alt_alan_adlari", Hedef: "cdn.twitch.tv", Aksiyon: "allow"},
	}, nil)

	// cdn.twitch.tv, HEM benzeri("twitch") HEM tekil trie kuraliyla
	// eslesir -- trie (daha ozgul) KAZANMALI.
	_, k, _ := sorgula(t, f, "cdn.twitch.tv")
	if !alt.cagrildi {
		t.Error("cdn.twitch.tv engellendi -- daha ozgul trie istisnasi kazanmaliydi")
	}
	if k.KuralID != "31" {
		t.Errorf("kural = %q, trie kurali (31) kazanmaliydi", k.KuralID)
	}

	// twitch.tv'nin BASKA bir alt alan adi hala benzeri kuraliyla engelli.
	alt.cagrildi = false
	_, k2, _ := sorgula(t, f, "www.twitch.tv")
	if alt.cagrildi {
		t.Error("www.twitch.tv engellenmedi")
	}
	if k2.KuralID != "30" {
		t.Errorf("kural = %q, benzeri kurali (30) kazanmaliydi", k2.KuralID)
	}
}

// KAPSAM SIRASI benzeri kurallar icin de GECERLI: cihaza ozel benzeri
// kurali, global benzeri kuralindan once denenir.
func TestBenzeriKapsamSirasi(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 40, HedefTipi: "domain", Esleme: "benzeri", Hedef: "twitch", Aksiyon: "block"},
		{ID: 41, HedefTipi: "domain", Esleme: "benzeri", Hedef: "twitch", Aksiyon: "allow",
			KapsamTipi: "cihaz", Kapsam: "10.0.0.5"},
	}, nil)

	// 10.0.0.5: cihaza ozel istisna kazanmali.
	_, k, _ := sorgulaIP(t, f, "twitch.tv", "10.0.0.5")
	if k.Aksiyon != karar.Allow || k.KuralID != "41" {
		t.Errorf("10.0.0.5 icin aksiyon=%q kural=%q, allow/41 olmaliydi", k.Aksiyon, k.KuralID)
	}

	// Baska bir cihaz: global kural (block) gecerli.
	alt.cagrildi = false
	_, k2, _ := sorgulaIP(t, f, "twitch.tv", "10.0.0.99")
	if alt.cagrildi {
		t.Error("10.0.0.99 icin twitch.tv engellenmedi")
	}
	if k2.Aksiyon != karar.Block || k2.KuralID != "40" {
		t.Errorf("10.0.0.99 icin aksiyon=%q kural=%q, block/40 olmaliydi", k2.Aksiyon, k2.KuralID)
	}
}

// Otomatin BOS oldugu (hic benzeri kurali olmayan) siradan durumda
// mevcut testlerin hicbiri BOZULMAMALI -- bu, entegrasyonun opsiyonel
// bir yol oldugunu, var olan trie/servis/kategori davranisini
// ETKILEMEDIGINI kanitlar (bkz. TestKuralYoksaZincirDevamEder ve
// digerleri zaten bu dosyanin DISINDA, degismeden geciyor).
func TestBenzeriOtomatYokkenNormalCalisir(t *testing.T) {
	f, alt := durumla(t, []storage.Kural{
		{ID: 50, HedefTipi: "domain", Esleme: "alt_alan_adlari", Hedef: "instagram.com", Aksiyon: "block"},
	}, nil)

	_, k, _ := sorgula(t, f, "www.instagram.com")
	if alt.cagrildi {
		t.Error("www.instagram.com engellenmedi")
	}
	if k.KuralID != "50" {
		t.Errorf("kural = %q, 50 olmaliydi", k.KuralID)
	}
}

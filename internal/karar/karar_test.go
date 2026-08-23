package karar

import (
	"context"
	"testing"
)

// Asil vaat: dnsfilter ZINCIRDE ASAGIDA calisiyor ama karari YUKARIDAKI
// querylog kayda yaziyor. Go context'i asagi akar, YUKARI AKMAZ -- bu
// yuzden querylog ctx'e bir ISARETCI koyuyor, dnsfilter onun icine
// yaziyor ve querylog geri dondugunde ayni yapiyi okuyor.
func TestAsagidakiYazimYukaridaGorunur(t *testing.T) {
	ctx, k := Ekle(context.Background())
	if k == nil {
		t.Fatal("Ekle nil tasiyici dondurdu")
	}

	// dnsfilter'in yapacagi sey:
	asagida := Oku(ctx)
	if asagida == nil {
		t.Fatal("Oku nil dondurdu; tasiyici ctx'e konmamis")
	}
	asagida.Aksiyon = "block"
	asagida.KuralID = "42"
	asagida.Kategori = "sosyal_medya"

	// querylog'un geri dondugunde gordugu:
	if k.Aksiyon != "block" || k.KuralID != "42" || k.Kategori != "sosyal_medya" {
		t.Errorf("asagidaki yazim yukarida gorunmedi: %+v", k)
	}
}

// dnsfilter YUKLU DEGILSE (Corefile'da satir yok) tasiyici hic konmaz.
// Oku nil donmeli ve cagiran bunu "karar yok" olarak ele alabilmeli --
// panik ya da ozel durum kodu gerekmemeli.
func TestOkuTasiyiciYoksaNilDoner(t *testing.T) {
	if k := Oku(context.Background()); k != nil {
		t.Errorf("tasiyicisiz ctx'te Oku = %+v, nil olmaliydi", k)
	}
}

// Iki ayri sorgu birbirinin kararini GORMEMELI: her ServeDNS cagrisi
// kendi tasiyicisini alir.
func TestHerCagriKendiTasiyicisiniAlir(t *testing.T) {
	ctx1, k1 := Ekle(context.Background())
	_, k2 := Ekle(context.Background())

	Oku(ctx1).Aksiyon = "block"

	if k1.Aksiyon != "block" {
		t.Error("birinci tasiyici yazilmadi")
	}
	if k2.Aksiyon != "" {
		t.Errorf("ikinci tasiyici birincinin yazimini gordu: %+v", k2)
	}
}

// Tasiyicinin sifir degeri "karar verilmedi" demek. querylog bunu
// varsayilan "allow"a cevirir; burada bos kalmasi yeterli.
func TestYeniTasiyiciBos(t *testing.T) {
	_, k := Ekle(context.Background())
	if k.Aksiyon != "" || k.KuralID != "" || k.Kategori != "" || k.Servis != "" || k.Profil != "" {
		t.Errorf("yeni tasiyici bos olmaliydi: %+v", k)
	}
}

// nil ctx panik atmamali: DNS yolunda hicbir sey cozumlemeyi durdurmamali.
func TestOkuNilCtxGuvenli(t *testing.T) {
	//nolint:staticcheck // nil ctx BILEREK: dayaniklilik testi
	if k := Oku(nil); k != nil {
		t.Errorf("nil ctx'te Oku = %+v, nil olmaliydi", k)
	}
}

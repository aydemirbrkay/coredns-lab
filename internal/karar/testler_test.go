package karar

import (
	"context"
	"testing"
)

// Asil vaat: dnsfilter ZINCIRDE ASAGIDA calisiyor ama karari YUKARIDAKI
// querylog kayda yaziyor. Go context'i asagi akar, YUKARI AKMAZ -- bu
// yuzden querylog ctx'e bir ISARETCI koyuyor, dnsfilter onun icine
// yaziyor ve querylog geri dondugunde ayni yapiyi okuyor.
func TestEkleAsagidakiYazimYukaridaGorunur(t *testing.T) {
	k := &Karar{}
	ctx := Ekle(context.Background(), k)

	// dnsfilter'in yapacagi sey:
	asagida := Oku(ctx)
	if asagida == nil {
		t.Fatal("Oku nil dondurdu; tasiyici ctx'e konmamis")
	}
	asagida.Aksiyon = "block"
	asagida.KuralID = "42"
	asagida.Kategori = "sosyal_medya"

	// querylog'un geri dondugunde gordugu (AYNI isaretci, k):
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
// KENDI isaretcisiyle Ekle cagirir.
func TestHerCagriKendiTasiyicisiniAlir(t *testing.T) {
	k1 := &Karar{}
	k2 := &Karar{}
	ctx1 := Ekle(context.Background(), k1)
	_ = Ekle(context.Background(), k2)

	Oku(ctx1).Aksiyon = "block"

	if k1.Aksiyon != "block" {
		t.Error("birinci tasiyici yazilmadi")
	}
	if k2.Aksiyon != "" {
		t.Errorf("ikinci tasiyici birincinin yazimini gordu: %+v", k2)
	}
}

// nil ctx panik atmamali: DNS yolunda hicbir sey cozumlemeyi durdurmamali.
func TestOkuNilCtxGuvenli(t *testing.T) {
	//nolint:staticcheck // nil ctx BILEREK: dayaniklilik testi
	if k := Oku(nil); k != nil {
		t.Errorf("nil ctx'te Oku = %+v, nil olmaliydi", k)
	}
}

// GRUP 7.1: Ekle ARTIK KENDISI AYIRMIYOR -- cagirandan (querylog'un
// sync.Pool'dan geri kazandigi recorder'in Karar alani) VERILEN
// isaretciyi kullaniyor. Bu, isaretcinin AYNEN korundugunu (Ekle'nin
// kopyalamadigini) kanitlar.
func TestEkleVerilenIsaretciyiKopyalamaz(t *testing.T) {
	k := &Karar{Aksiyon: "onceden-dolu"}
	ctx := Ekle(context.Background(), k)

	if Oku(ctx) != k {
		t.Error("Oku farkli bir isaretci dondurdu; Ekle kopyalamis olabilir")
	}
}

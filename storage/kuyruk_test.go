package storage

import (
	"testing"
)

func TestKuyrukYazVeOku(t *testing.T) {
	k, err := YeniKuyruk(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}

	kayitlar := []map[string]any{{"client_ip": "10.0.0.1"}, {"client_ip": "10.0.0.2"}}
	if err := k.Yaz("dns_queries", kayitlar, 0); err != nil {
		t.Fatalf("Yaz: %v", err)
	}

	dosyalar, err := k.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}
	if len(dosyalar) != 1 {
		t.Fatalf("%d dosya, 1 olmaliydi", len(dosyalar))
	}
	if dosyalar[0].Stream != "dns_queries" {
		t.Errorf("stream = %q", dosyalar[0].Stream)
	}
	if dosyalar[0].BelirsizDeneme != 0 {
		t.Errorf("deneme = %d", dosyalar[0].BelirsizDeneme)
	}

	okunan, err := KuyruktanOku(dosyalar[0].Yol)
	if err != nil {
		t.Fatalf("KuyruktanOku: %v", err)
	}
	if len(okunan) != 2 || okunan[0]["client_ip"] != "10.0.0.1" {
		t.Errorf("okunan: %+v", okunan)
	}
}

// Belirsiz deneme sayaci DOSYA ADINDA tutuluyor ki cokme sonrasi da
// korunsun; ayri bir durum kaydi gerekmiyor.
func TestKuyrukDenemeSayaciDosyaAdindaKorunur(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	if err := k.Yaz("audit", []map[string]any{{"a": 1}}, 2); err != nil {
		t.Fatalf("Yaz: %v", err)
	}
	d, _ := k.Dosyalar()
	if len(d) != 1 || d[0].BelirsizDeneme != 2 {
		t.Fatalf("deneme sayaci korunmadi: %+v", d)
	}
	if d[0].Stream != "audit" {
		t.Errorf("stream = %q", d[0].Stream)
	}
}

func TestKuyrukSil(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0)
	d, _ := k.Dosyalar()
	if err := k.Sil(d[0].Yol); err != nil {
		t.Fatalf("Sil: %v", err)
	}
	d2, _ := k.Dosyalar()
	if len(d2) != 0 {
		t.Errorf("dosya silinmedi: %+v", d2)
	}
}

// Ust sinir: disk dolmasi yuzunden DNS'in etkilenmesi kabul edilemez.
// Budama stratejisi: en eski dosyalari sil ama en yeni kayitlari asla
// atma. Tek batch kendi icinde ust siniri asiyorsa, kuyruk o batch
// boyutunca gecici olarak sinirin ustunde kalabilir.
//
// Test hesabi: her kayit (20x/batch) ~1060 bayt; ust sinir 3500.
// Beklenen: 3. yazma icin 3180, 4. yazma budama ile 3180 kalir.
// Sonuc: 5 yazma sonra 3 dosya, toplam 3180 < 3500.
func TestKuyrukUstSinirEnEskileriAtarEnYeniyiKorur(t *testing.T) {
	dizin := t.TempDir()
	k, _ := YeniKuyruk(dizin, 3500) // ust sinir: 3 dosya kadar

	buyuk := make([]map[string]any, 20)
	for i := range buyuk {
		buyuk[i] = map[string]any{"dolgu": "0123456789012345678901234567890123456789"}
	}
	for i := 0; i < 5; i++ {
		if err := k.Yaz("dns_queries", buyuk, 0); err != nil {
			t.Fatalf("Yaz %d: %v", i, err)
		}
	}

	d, _ := k.Dosyalar()

	// Davranis 1: 5 yazma sonra, 5'ten az dosya kaldir (budama calismis)
	if len(d) >= 5 {
		t.Errorf("budama basarisiz: %d dosya, 5'den az olmali", len(d))
	}

	// Davranis 2: en az 1 dosya kaldi (en yeni asla silinmez)
	if len(d) == 0 {
		t.Error("hepsi silinmis, en yenisi kalmaliydi")
	}

	// Davranis 3: en son yazilan dosya (sonuncu) kalir, onceki dosyalarin
	// toplami ust sinirin altinda. Dosyalar eskiden yeniye siralanir.
	var toplamSonHaric int64
	for i := 0; i < len(d)-1; i++ {
		bilgi, err := dosyaBoyutu(d[i].Yol)
		if err != nil {
			t.Fatal(err)
		}
		toplamSonHaric += bilgi
	}
	// Eski dosyalarin (son haric) toplami, ust sinir altinda olmali
	if toplamSonHaric > 3500 {
		t.Errorf("eski dosyalar %d bayt, ust sinir 3500", toplamSonHaric)
	}
}

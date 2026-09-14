package dnsfilter

import (
	"fmt"
	"math/rand"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// "Benzeri" (marka kelimesi, Aho-Corasick) motorunun bellek/hız ölçümleri
// -- bkz. docs/2026-09-10-yuk-bellek-dogruluk-test-plani.md madde 8.
// GirdiUret (bellek_test.go) TAM ALAN ADI üretiyor (trie/kategori
// senaryosu için); burada AYRI, KISA bir "marka kelimesi" üreteci var
// çünkü "benzeri" kural hedefleri gerçek kullanımda tam alan adı değil
// marka kelimeleridir (instagram, netflix gibi).

// benzeriTokenUret, n adet benzersiz, kısa marka-kelimesi benzeri token
// üretir. Benzersizlik, GirdiUret'teki AYNI teknikle (index'i token'ın
// kendisine gömmek) rastgelelikten BAĞIMSIZ garanti edilir.
func benzeriTokenUret(n int) []string {
	rng := rand.New(rand.NewSource(2))
	const alfabe = "abcdefghijklmnopqrstuvwxyz"
	out := make([]string, n)
	for i := 0; i < n; i++ {
		uzunluk := 4 + rng.Intn(6) // 4-9 harf, gerçekçi marka kelimesi uzunluğu
		b := make([]byte, uzunluk)
		for j := range b {
			b[j] = alfabe[rng.Intn(len(alfabe))]
		}
		out[i] = fmt.Sprintf("%s%d", string(b), i)
	}
	return out
}

// otomatKur, token listesini GERÇEK "benzeri" kural nesneleriyle
// (storage.Kural, Aksiyon=Block) dolu bir otomata yükler --
// kurallariYukle'nin FiltreDurumu.BenzeriOtomatlari'na yazdığı AYNI tip.
func otomatKur(tokenlar []string) *domainmatch.Otomat[storage.Kural] {
	otomat := domainmatch.YeniOtomat[storage.Kural]()
	for i, tok := range tokenlar {
		otomat.Ekle(tok, storage.Kural{ID: int64(i), Hedef: tok, Esleme: "benzeri", Aksiyon: karar.Block})
	}
	otomat.Kur()
	return otomat
}

// otomatOlcumSonucu, bellek_test.go'daki olcumSonucu ile AYNI ruhta ama
// otomata özgü alanlar taşır -- domainmatch.Otomat düğüm sayısını dışa
// açmıyor (bkz. o paketin yorumu), bu yüzden ToplamDugum YOK; bunun
// yerine token sayısı + RAM kullanımı + arama süresi raporlanır. TÜM
// senaryolar (tek başına/uçtan uca/karma) AYNI biçimde yazar ki çıktılar
// satır satır karşılaştırılabilsin (bkz. bellek_test.go'daki AYNI
// gerekçe).
//
// InsaSuresi ve RamKullanimiMB YALNIZCA "otomat_tek_basina" ve "karma_*"
// senaryolarinda doldurulur -- "benzeri_uctan_uca" senaryosu otomatI
// zaten kurulu kabul edip YALNIZCA arama/karar hizini olcer, bu yuzden bu
// iki alani BOS (sifir) birakir. otomatOlcumRaporuYaz sifir oldugunda bu
// satirlari HIC YAZMAZ -- "0.00 MB kullanildi" gibi YANLIS bir izlenim
// vermesin diye.
type otomatOlcumSonucu struct {
	Senaryo         string
	TokenSayisi     int
	InsaSuresi      time.Duration // otomatin kurulma suresi (yalnizca ilgili senaryolarda)
	RamKullanimiMB  float64       // otomatin kapladigi RAM (yalnizca ilgili senaryolarda)
	TokenBasinaByte float64
	AramaSuresiNs   float64 // GELEN SORGUYU otomatta ARAMANIN ORTALAMA suresi (ns/op) -- ne arandigi asagida (bkz. benzeriUctanUcaOlc)
	Not             string
}

func otomatOlcumRaporuYaz(t *testing.T, s otomatOlcumSonucu) {
	t.Helper()
	var satirlar []struct{ etiket, deger string }
	if s.InsaSuresi > 0 {
		satirlar = append(satirlar, struct{ etiket, deger string }{"kurulma_suresi", s.InsaSuresi.String()})
	}
	if s.RamKullanimiMB > 0 {
		satirlar = append(satirlar, struct{ etiket, deger string }{"ram_kullanimi", fmt.Sprintf("%.2f MB", s.RamKullanimiMB)})
		satirlar = append(satirlar, struct{ etiket, deger string }{"token_basina_ram", fmt.Sprintf("%.1f byte", s.TokenBasinaByte)})
	}
	satirlar = append(satirlar, struct{ etiket, deger string }{"arama_suresi", fmt.Sprintf("%.1f ns/op", s.AramaSuresiNs)})

	var b strings.Builder
	fmt.Fprintf(&b, "senaryo=%s token=%d", s.Senaryo, s.TokenSayisi)
	for _, sat := range satirlar {
		fmt.Fprintf(&b, "\n  %-17s = %s", sat.etiket, sat.deger)
	}
	if s.Not != "" {
		fmt.Fprintf(&b, "\n  %-17s = %s", "not", s.Not)
	}
	t.Log(b.String())
}

// ---------------------------------------------------------- otomat tek başına

// otomatTekBasinaOlc, N token'i BOŞ bir otomata yükleyip bellek + arama
// süresini ölçer -- domainmatch.Otomat TEK BAŞINA, dnsfilter/storage
// katmanları devre dışı. Mevcut 828 MB (1M token) tahmininin
// güncellenmesi/doğrulanması için (bkz. denetim Ek A).
func otomatTekBasinaOlc(t *testing.T, n int) {
	if testing.Short() {
		t.Skip("uzun süreli testler kısa testlerde atlanır")
	}
	tokenlar := benzeriTokenUret(n)

	runtime.GC()
	var once runtime.MemStats
	runtime.ReadMemStats(&once)

	t0 := time.Now()
	otomat := otomatKur(tokenlar)
	insaSuresi := time.Since(t0)

	runtime.GC()
	var son runtime.MemStats
	runtime.ReadMemStats(&son)

	// Aranan metin: hedef token'ı ORTASINDA BARINDIRAN, gerçek bir PSL
	// kimlik etiketine benzer sarmalanmış bir dize -- yalnızca ham
	// token'ın kendisini değil, alt dize aramasının GERÇEK maliyetini
	// ölçmek için.
	hedefTok := tokenlar[n/2]
	sarili := "on-" + hedefTok + "-arasinda-bir-metin-icinde"
	const ornekSayisi = 200_000
	t0 = time.Now()
	for i := 0; i < ornekSayisi; i++ {
		otomat.Bul(sarili)
	}
	aramaSuresi := time.Since(t0)
	runtime.KeepAlive(otomat)

	ramKullanimiMB := float64(son.HeapAlloc-once.HeapAlloc) / 1024 / 1024
	otomatOlcumRaporuYaz(t, otomatOlcumSonucu{
		Senaryo:         "otomat_tek_basina",
		TokenSayisi:     n,
		InsaSuresi:      insaSuresi,
		RamKullanimiMB:  ramKullanimiMB,
		TokenBasinaByte: ramKullanimiMB * 1024 * 1024 / float64(n),
		AramaSuresiNs:   float64(aramaSuresi.Nanoseconds()) / float64(ornekSayisi),
	})
}

func TestOtomatTekBasina_100Bin(t *testing.T)  { otomatTekBasinaOlc(t, 100_000) }
func TestOtomatTekBasina_500Bin(t *testing.T)  { otomatTekBasinaOlc(t, 500_000) }
func TestOtomatTekBasina_1Milyon(t *testing.T) { otomatTekBasinaOlc(t, 1_000_000) }

// ---------------------------------------------------------- uçtan uca karar yolu

// benzeriUctanUcaOlc, N "benzeri" kuralını GERÇEK FiltreDurumu içine
// (BenzeriOtomatlari) yükleyip, ÇOK DERİN bir alt alan adı sorgusunun
// GERÇEK karar yolundan (cozumleKapsamda: PSL kimlik etiketi çıkarma +
// otomat.Bul) ne sürede yakalandığını ölçer.
//
// NE ARANIYOR, KİME KARŞI: N adet sahte marka-kelimesi ("ibnjujssh50000"
// gibi -- bkz. benzeriTokenUret) otomata YÜKLENİYOR. Sonra bunlardan TEK
// BİRİ, GELEN bir DNS sorgusunun İÇİNE gömülüyor (asağıdaki qname). Ölçülen
// "arama", bu GELEN sorgunun METNİNİN, YÜKLÜ N kelimeden herhangi biri
// GEÇİYOR MU diye otomatta taranması -- yani trie'deki gibi "bu TAM domain
// var mı" değil, "bu domain metninin İÇİNDE bilinen bir marka kelimesi
// geçiyor mu" sorusu. Bu farkli soru yuzunden ayrı bir veri yapısı
// (Aho-Corasick otomatı) kullanılıyor.
//
// Sorgu KASITLI OLARAK derin: "a.b.c.mail.<token-gömülü-etiket>.com" --
// PSL kimlik etiketi çıkarımı kaç alt alan adı düzeyi olursa olsun AYNI
// (public suffix'ten hemen önceki etiket) etiketi bulmalı, yani
// kullanıcının sorduğu "tüm alt sorguları dahil arayarak yakalama"
// tam olarak budur: derinlik ARAMA SONUCUNU DEĞİŞTİRMEMELİ.
func benzeriUctanUcaOlc(t *testing.T, n int) {
	if testing.Short() {
		t.Skip("uzun süreli testler kısa testlerde atlanır")
	}
	tokenlar := benzeriTokenUret(n)

	d := bosGlobalDurum()
	d.BenzeriOtomatlari[kapsamGlobal] = otomatKur(tokenlar)

	hedefTok := tokenlar[n/2]
	// Identity etiketi "ornek-<token>" (public suffix ".com"dan hemen
	// once); onceki "a.b.c.mail." alt alan adlari kimlik etiketini
	// DEGISTIRMEMELI -- PSL her zaman public suffix'e en yakin etiketi
	// secer.
	qname := fmt.Sprintf("a.b.c.mail.ornek-%s.com", hedefTok)
	sinif := Siniflandirma{}

	const ornekSayisi = 200_000
	var kural storage.Kural
	var bulunduMu bool
	t0 := time.Now()
	for i := 0; i < ornekSayisi; i++ {
		kural, bulunduMu = d.cozumle(qname, sinif, "")
	}
	sure := time.Since(t0)
	if !bulunduMu || kural.Aksiyon != karar.Block {
		t.Fatalf("derin alt alan adi sorgusu (%s) benzeri kuralla YAKALANMADI: bulundu=%v kural=%+v",
			qname, bulunduMu, kural)
	}

	otomatOlcumRaporuYaz(t, otomatOlcumSonucu{
		Senaryo:       "benzeri_uctan_uca",
		TokenSayisi:   n,
		AramaSuresiNs: float64(sure.Nanoseconds()) / float64(ornekSayisi),
		Not:           fmt.Sprintf("derin_sorgu=%s (PSL+otomat+kapsam ZINCIRI dahil)", qname),
	})
}

func TestBenzeriUctanUca_100Bin(t *testing.T)  { benzeriUctanUcaOlc(t, 100_000) }
func TestBenzeriUctanUca_500Bin(t *testing.T)  { benzeriUctanUcaOlc(t, 500_000) }
func TestBenzeriUctanUca_1Milyon(t *testing.T) { benzeriUctanUcaOlc(t, 1_000_000) }

// ---------------------------------------------------------- karma (gerçekçi) senaryo

// karmaTrieBoyutu, karma senaryodaki trie tarafının sabit ölçeği --
// kullanıcının tarif ettiği "USOM + elle benzeri karışık, 1 milyon
// yasaklı domain" senaryosundaki trie payı (bkz. plan madde 8).
const karmaTrieBoyutu = 1_000_000

// karmaSenaryoOlc, İKİ yapıyı AYNI ANDA bellekte tutar: ~1M domain'lik
// bir trie (USOM/HaGeZi ölçeğinde, GirdiUret ile üretilmiş -- bkz.
// bellek_test.go) VE N token'lık bir "benzeri" otomatı. Amaç: "gerçekten
// üretimde bu ölçekte ne olur" sorusuna, trie-tek-başına (bellek_test.go)
// veya otomat-tek-başına (yukarıdaki) ölçümlerin AYRI AYRI veremeyeceği
// cevabı vermek -- ikisi de aynı anda bellekte dururken TOPLAM bellek,
// ve trie'de KESİN OLARAK KAYBOLUP en sona (otomat katmanına) düşen bir
// sorgunun TOPLAM gecikmesi.
//
// Trie doğrudan domainmatch.Trie ile kuruluyor (storage/DB'den DEĞİL --
// 1M satırı tek tek KuralEkle ile doğrulayarak yazmak bu ölçek için
// dakikalar sürer ve burada asıl ölçülen şey zaten storage katmanı
// değil, bkz. bellek_test.go'nun KategoriYaz ile toplu yazımı da AYNI
// gerekçeyle DB katmanını atlıyor).
func karmaSenaryoOlc(t *testing.T, otomatBoyutu int) {
	if testing.Short() {
		t.Skip("uzun süreli testler kısa testlerde atlanır")
	}

	runtime.GC()
	var once runtime.MemStats
	runtime.ReadMemStats(&once)

	t0 := time.Now()
	trie := domainmatch.Yeni[storage.Kural]()
	for _, g := range GirdiUret(karmaTrieBoyutu) {
		trie.Ekle(g.Domain, storage.Kural{HedefTipi: "domain", Hedef: g.Domain, Aksiyon: karar.Block})
	}
	tokenlar := benzeriTokenUret(otomatBoyutu)
	otomat := otomatKur(tokenlar)
	insaSuresi := time.Since(t0)

	runtime.GC()
	var son runtime.MemStats
	runtime.ReadMemStats(&son)

	d := bosGlobalDurum()
	d.Kurallar[kapsamGlobal] = trie
	d.BenzeriOtomatlari[kapsamGlobal] = otomat

	// EN KOTU DURUM sorgusu: trie'de KESIN eslesmez (GirdiUret'in
	// ".bellek-olcum.<tld>" uzantilarindan TAMAMEN farkli bir kok), yani
	// cozumleKapsamda TRIE aramasinin TAM maliyetini oder, SONRA otomat
	// katmanina duser ve orada yakalanir.
	hedefTok := tokenlar[otomatBoyutu/2]
	qname := fmt.Sprintf("a.b.c.mail.ornek-%s.com", hedefTok)
	sinif := Siniflandirma{}

	const ornekSayisi = 200_000
	var kural storage.Kural
	var bulunduMu bool
	t1 := time.Now()
	for i := 0; i < ornekSayisi; i++ {
		kural, bulunduMu = d.cozumle(qname, sinif, "")
	}
	sorguSuresi := time.Since(t1)
	if !bulunduMu || kural.Aksiyon != karar.Block {
		t.Fatalf("karma senaryoda derin sorgu (%s) YAKALANMADI: bulundu=%v kural=%+v", qname, bulunduMu, kural)
	}

	ramKullanimiMB := float64(son.HeapAlloc-once.HeapAlloc) / 1024 / 1024
	otomatOlcumRaporuYaz(t, otomatOlcumSonucu{
		Senaryo:        fmt.Sprintf("karma_trie%dM_otomat%d", karmaTrieBoyutu/1_000_000, otomatBoyutu),
		TokenSayisi:    otomatBoyutu,
		InsaSuresi:     insaSuresi,
		RamKullanimiMB: ramKullanimiMB,
		AramaSuresiNs:  float64(sorguSuresi.Nanoseconds()) / float64(ornekSayisi),
		Not:            fmt.Sprintf("trie=%d domain + otomat=%d token AYNI ANDA bellekte", karmaTrieBoyutu, otomatBoyutu),
	})
}

func TestKarmaSenaryo_Otomat100Bin(t *testing.T)  { karmaSenaryoOlc(t, 100_000) }
func TestKarmaSenaryo_Otomat500Bin(t *testing.T)  { karmaSenaryoOlc(t, 500_000) }
func TestKarmaSenaryo_Otomat1Milyon(t *testing.T) { karmaSenaryoOlc(t, 1_000_000) }

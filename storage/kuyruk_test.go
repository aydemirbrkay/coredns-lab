package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/aydemirbrkay/coredns-lab/storage/observetest"
)

// sahteZamanAsimi, net.Error arayuzunu saglayan sahte bir zaman asimi
// hatasi. Gercek bir sunucuyu bekletip zaman asimina ugratmak yerine
// RoundTripper uzerinden dogrudan enjekte edilir -- testler deterministik
// ve hizli kalir.
type sahteZamanAsimi struct{}

func (sahteZamanAsimi) Error() string   { return "sahte zaman asimi" }
func (sahteZamanAsimi) Timeout() bool   { return true }
func (sahteZamanAsimi) Temporary() bool { return true }

// hataTasiyici, her istekte sabit bir hata donduren http.RoundTripper.
// belirsizMi/kesin ayrimini gercek ag kosullarini taklit etmeden test
// etmek icin kullanilir (syscall.ECONNRESET, syscall.ECONNREFUSED, vb).
type hataTasiyici struct{ err error }

func (h hataTasiyici) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, h.err
}

// sayanTasiyici, altindaki RoundTripper'i cagirmadan once atomik bir
// sayaci artiran bir http.RoundTripper. "kalan dosyalar denenmedi" gibi
// istek SAYISINA dayali iddialari dogrulamak icin kullanilir.
type sayanTasiyici struct {
	ic    http.RoundTripper
	sayac *int32
}

func (s sayanTasiyici) RoundTrip(r *http.Request) (*http.Response, error) {
	atomic.AddInt32(s.sayac, 1)
	return s.ic.RoundTrip(r)
}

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

// Ayni tikte (saat cozunurlugu kaba -- Windows'ta olculen adim ~0.5ms) art
// arda cagrilan Yaz, HER batch icin AYRI bir dosya uretmeli. Gercek saate
// guvenmek yerine "simdi" kancasi donduruluyor: bu, testi zamanlama
// sansina degil, gercekten ayni ana denk gelen bir carpismaya dayandirir.
// Ad carpismasi varsa eski os.WriteFile sessizce ustune yazar ve bir batch
// kaybolur -- bu test tam da bu veri kaybini yakalamak icin var.
func TestYazAyniTiktekiCagrilarBirbirininUstuneYazmaz(t *testing.T) {
	eskiSimdi := simdi
	defer func() { simdi = eskiSimdi }()
	simdi = func() int64 { return 1755781200000000000 }

	k, err := YeniKuyruk(t.TempDir(), 1<<30)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}

	const n = 500
	for i := 0; i < n; i++ {
		if err := k.Yaz("dns_queries", []map[string]any{{"idx": i}}, 0); err != nil {
			t.Fatalf("Yaz %d: %v", i, err)
		}
	}

	dosyalar, err := k.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}

	gorulen := make(map[int]bool, n)
	for _, d := range dosyalar {
		kayitlar, err := KuyruktanOku(d.Yol)
		if err != nil {
			t.Fatalf("KuyruktanOku(%s): %v", d.Yol, err)
		}
		for _, kayit := range kayitlar {
			idxF, ok := kayit["idx"].(float64)
			if !ok {
				t.Fatalf("beklenmeyen kayit: %+v", kayit)
			}
			gorulen[int(idxF)] = true
		}
	}

	if len(gorulen) != n {
		var eksik []int
		for i := 0; i < n; i++ {
			if !gorulen[i] {
				eksik = append(eksik, i)
			}
		}
		t.Fatalf("carpisma nedeniyle veri kayboldu: %d/%d batch bulundu, eksik idx: %v (dosya sayisi=%d)",
			len(gorulen), n, eksik, len(dosyalar))
	}
}

// Var olan bir dosya adiyla carpisma zorlandiginda (Yaz'in bir sonraki
// cagrida uretecegi tam adi elle onceden olusturarak) Yaz sessizce ustune
// yazmamali: sayaci artirip farkli bir ada yazmali. O_EXCL olmadan eski
// os.WriteFile bu durumda var olan dosyanin icerigini sessizce silerdi.
func TestYazVarOlanAdaCarpismaSessizceUstuneYazmaz(t *testing.T) {
	eskiSimdi := simdi
	defer func() { simdi = eskiSimdi }()
	simdi = func() int64 { return 42 }

	dizin := t.TempDir()
	k, err := YeniKuyruk(dizin, 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}

	// Yaz'in bir sonraki cagrida uretecegi TAM adi onceden tahmin edip o
	// dosyayi elle olusturarak carpismayi kesin olarak zorluyoruz.
	sonrakiSayac := dosyaSayaci.Load() + 1
	celismeYolu := filepath.Join(dizin, fmt.Sprintf("dns_queries-42-%020d-0.jsonl", sonrakiSayac))
	oncedenVarIcerik := []byte("onceden-var-olan-icerik\n")
	if err := os.WriteFile(celismeYolu, oncedenVarIcerik, 0o600); err != nil {
		t.Fatalf("on-hazirlik yazilamadi: %v", err)
	}

	if err := k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0); err != nil {
		t.Fatalf("Yaz: %v", err)
	}

	sonIcerik, err := os.ReadFile(celismeYolu)
	if err != nil {
		t.Fatalf("onceden var olan dosya kaybolmus: %v", err)
	}
	if string(sonIcerik) != string(oncedenVarIcerik) {
		t.Errorf("onceden var olan dosyanin ustune yazilmis: %q", sonIcerik)
	}

	d, err := k.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}
	// onceden var olan dosya + Yaz'in urettigi (carpismayi asip farkli
	// adla yazdigi) yeni dosya.
	if len(d) != 2 {
		t.Fatalf("2 dosya bekleniyordu (biri onceden var olan, biri yeni), bulundu: %+v", d)
	}
}

// adiCoz, dosya adini sondan sabit sayida (deneme, sayac, zaman) segment
// soyerek parcalar; kalan govde -- icinde '-' olsa bile -- stream sayilir.
// Bu tabloda hem duz bir stream adi hem de '-' iceren bir stream adi
// (dns-queries) doguruluyor.
func TestAdiCoz(t *testing.T) {
	durumlar := []struct {
		ad           string
		istenenOk    bool
		istenenAkis  string
		istenenDenem int
	}{
		{"dns_queries-1700000000000000000-000001-0.jsonl", true, "dns_queries", 0},
		{"dns-queries-1700000000000000000-000042-2.jsonl", true, "dns-queries", 2},
		{"a-b-c-1700000000000000000-000001-3.jsonl", true, "a-b-c", 3},
		{"eksik-segment.jsonl", false, "", 0},
		{"stream-zaman-sayac-deneme.jsonl", false, "", 0},                // deneme sayi degil
		{"not-a-queue-file-0.jsonl", false, "", 0},                       // zaman VE sayac segmenti sayi degil ("a-queue" / "file")
		{"dns_queries-1700000000000000000-abcdef-0.jsonl", false, "", 0}, // sayac segmenti sayi degil
		{"dns_queries-cokeski-000001-0.jsonl", false, "", 0},             // zaman segmenti sayi degil
	}
	for _, d := range durumlar {
		t.Run(d.ad, func(t *testing.T) {
			akis, deneme, ok := adiCoz(d.ad)
			if ok != d.istenenOk {
				t.Fatalf("ok = %v, %v bekleniyordu", ok, d.istenenOk)
			}
			if !ok {
				return
			}
			if akis != d.istenenAkis {
				t.Errorf("stream = %q, %q bekleniyordu", akis, d.istenenAkis)
			}
			if deneme != d.istenenDenem {
				t.Errorf("deneme = %d, %d bekleniyordu", deneme, d.istenenDenem)
			}
		})
	}
}

// Ucdan uca: stream adinda '-' olan gercek bir Yaz/Dosyalar dongusu de
// dogru calismali (adiCoz'un sentetik tablo testinin otesinde).
func TestYazStreamAdindaTireOlanDurumuDogruCozer(t *testing.T) {
	k, err := YeniKuyruk(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	if err := k.Yaz("dns-queries", []map[string]any{{"a": 1}}, 1); err != nil {
		t.Fatalf("Yaz: %v", err)
	}
	d, err := k.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}
	if len(d) != 1 {
		t.Fatalf("%d dosya, 1 olmaliydi", len(d))
	}
	if d[0].Stream != "dns-queries" {
		t.Errorf("stream = %q, \"dns-queries\" bekleniyordu", d[0].Stream)
	}
	if d[0].BelirsizDeneme != 1 {
		t.Errorf("deneme = %d, 1 bekleniyordu", d[0].BelirsizDeneme)
	}
}

// Kuyruk dizinine dusmus, gercek bir Yaz cagrisiyla uretilmemis alakasiz
// bir dosya Dosyalar() ciktisina GIRMEMELI. "not-a-queue-file-0.jsonl"
// deneme segmentinde ("0") sayisal gorunse de zaman/sayac konumundaki
// segmentler ("a-queue" / "file") sayi DEGIL -- adiCoz bunlari da sayisal
// dogrulamazsa dosya yanlislikla bir kuyruk kaydi sanilir.
func TestDosyalarAlakasizDosyayiYokSayar(t *testing.T) {
	dizin := t.TempDir()
	k, err := YeniKuyruk(dizin, 1<<20)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}
	if err := k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0); err != nil {
		t.Fatalf("Yaz: %v", err)
	}
	alakasizYol := filepath.Join(dizin, "not-a-queue-file-0.jsonl")
	if err := os.WriteFile(alakasizYol, []byte("{}\n"), 0o600); err != nil {
		t.Fatalf("alakasiz dosya yazilamadi: %v", err)
	}

	d, err := k.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}
	if len(d) != 1 {
		t.Fatalf("%d dosya bulundu, yalnizca gercek kuyruk dosyasi (1) beklenirdi: %+v", len(d), d)
	}
	for _, dosya := range d {
		if dosya.Yol == alakasizYol {
			t.Errorf("alakasiz dosya kuyruk kaydi sanilmis: %+v", dosya)
		}
	}
}

// Bulgu 1 (RED->GREEN): dosyaSayaci 999999 sinirinin iki yanina dusen iki
// dosya uretildiginde, dosya adi string siralamasi numerik siralamayla AYNI
// olmali. Sayac genisligi %06d iken 999999 -> 1000000 gecisinde string
// karsilastirmasi "999999..." > "1000000..." cikardigi (7. hane tasmasi,
// '9' > '1') icin numerik olarak SONRA uretilen dosya (sayac=1000000)
// Dosyalar()'de daha ONCE gorunurdu -- bu da buda()'nin en yeni dosyayi asla
// silmeme guvencesini kirip GERCEK en yeni dosyanin silinmesine yol acardi.
func TestDosyalarSayacTasmasiSiralamayiBozmaz(t *testing.T) {
	eskiSimdi := simdi
	defer func() { simdi = eskiSimdi }()
	simdi = func() int64 { return 777 } // her iki dosya da AYNI zaman damgasini alsin

	dizin := t.TempDir()
	k, err := YeniKuyruk(dizin, 1<<30)
	if err != nil {
		t.Fatalf("YeniKuyruk: %v", err)
	}

	// sayaci sinirin hemen altina kur: ilk Yaz sayaci 999999'a, ikinci
	// Yaz 1000000'a tasir (7 haneye gecis).
	dosyaSayaci.Store(999998)

	if err := k.Yaz("dns_queries", []map[string]any{{"idx": 0}}, 0); err != nil {
		t.Fatalf("Yaz (idx=0, sayac=999999): %v", err)
	}
	if err := k.Yaz("dns_queries", []map[string]any{{"idx": 1}}, 0); err != nil {
		t.Fatalf("Yaz (idx=1, sayac=1000000): %v", err)
	}

	d, err := k.Dosyalar()
	if err != nil {
		t.Fatalf("Dosyalar: %v", err)
	}
	if len(d) != 2 {
		t.Fatalf("%d dosya, 2 olmaliydi: %+v", len(d), d)
	}

	// Dosyalar() eskiden yeniye doner: idx=0 (sayac 999999, ONCE uretildi)
	// idx=1'den (sayac 1000000, SONRA uretildi) ONCE gelmeli.
	ilkKayit, err := KuyruktanOku(d[0].Yol)
	if err != nil {
		t.Fatalf("KuyruktanOku(%s): %v", d[0].Yol, err)
	}
	if len(ilkKayit) != 1 {
		t.Fatalf("ilk dosyada %d kayit, 1 olmaliydi", len(ilkKayit))
	}
	ilkIdx, _ := ilkKayit[0]["idx"].(float64)
	if int(ilkIdx) != 0 {
		t.Errorf("siralama bozuldu: Dosyalar()[0].idx = %v, 0 olmaliydi "+
			"(sayac tasmasi (999999->1000000) string siralamasini bozdu, dosya=%s)",
			ilkIdx, d[0].Yol)
	}
}

// ------------------------------------------------------------- TahliyeTuru

// Basarili gonderim dosyayi siler.
func TestTahliyeBasariliOlunkaDosyayiSiler(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0)

	sunucu := observetest.Yeni(t)
	s := testStore(YeniObserveIstemci(sunucu.URL, "default", "u", "p"), k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 1 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d, (1,0) bekleniyordu", gonderilen, dusurulen)
	}

	d, _ := k.Dosyalar()
	if len(d) != 0 {
		t.Errorf("basarili gonderimden sonra dosya kalmis: %+v", d)
	}
}

// Kesin hata (bu testte 401 -- kimlik dogrulama hatasi): dosyaya
// dokunulmaz, deneme sayaci artmaz. Boyle bir hata sinirsiz yeniden
// denenecek cunku kopya riski yok.
func TestTahliyeKesinHatadaDosyaKorunurSayacArtmiyor(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0)

	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"code":401,"message":"yetkisiz"}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 0 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d, ikisi de 0 olmaliydi", gonderilen, dusurulen)
	}

	d, _ := k.Dosyalar()
	if len(d) != 1 {
		t.Fatalf("dosya sayisi = %d, 1 olmaliydi", len(d))
	}
	if d[0].BelirsizDeneme != 0 {
		t.Errorf("deneme sayaci artmis: %d", d[0].BelirsizDeneme)
	}
}

// Kesin hatada dosyaya dokunulmaz ama tur DEVAM EDER: bir dosyanin kesin
// hatayla reddedilmesi digerlerinin de erisilemez oldugu anlamina gelmez.
// Istek sayaciyla dogrulaniyor -- iki dosya kuyrukta, ikisi de denenmeli.
func TestTahliyeKesinHatadaDigerDosyalarDaDenenir(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 2}}, 0)

	var istekSayisi int32
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&istekSayisi, 1)
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"code":401,"message":"yetkisiz"}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s := testStore(o, k, "dns_queries", "")

	if _, _, err := s.TahliyeTuru(); err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}

	if got := atomic.LoadInt32(&istekSayisi); got != 2 {
		t.Errorf("istek sayisi = %d, 2 olmaliydi (her iki dosya da denenmeliydi)", got)
	}

	d, _ := k.Dosyalar()
	if len(d) != 2 {
		t.Fatalf("dosya sayisi = %d, 2 olmaliydi (hicbiri silinmemeli)", len(d))
	}
}

// Bir stream'deki kesin hata (kimlik/format sorunu) BASKA bir stream'in
// saglam dosyasini engellememeli -- tur devam ettigi icin ayni turda
// gonderilebiliyor olmali.
func TestTahliyeKesinHatadanSonraSaglamDosyaGonderilir(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0) // bu kesin hatayla reddedilecek
	_ = k.Yaz("audit", []map[string]any{{"a": 2}}, 0)       // bu basarili olmali

	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "dns_queries") {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"code":401,"message":"yetkisiz"}`)
			return
		}
		io.WriteString(w, `{"code":200,"status":[]}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 1 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d, (1,0) bekleniyordu", gonderilen, dusurulen)
	}

	d, _ := k.Dosyalar()
	if len(d) != 1 || d[0].Stream != "dns_queries" {
		t.Fatalf("yalnizca kesin hatali dns_queries dosyasi kalmaliydi, kalan: %+v", d)
	}
}

// OpenObserve'un kabul penceresinden (openObserveTazeSinir) eski bir dosya
// HIC gonderilmeye calisilmadan dusurulmeli -- gerci Ingest hic
// cagrilmadigi icin istek sayaciyla da dogrulaniyor. Gercek hayatta bu,
// uzun bir OpenObserve kesintisinden sonra kuyrukta biriken ve OpenObserve
// tarafindan "Too old data" diye sonsuza dek reddedilecek dosyalarin
// sonsuza dek KESIN hata olarak yeniden denenmesini onluyor.
func TestTahliyeCokEskiDosyaGonderilmedenDusurulur(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	eski := time.Now().Add(-2 * openObserveTazeSinir).UnixMicro()
	_ = k.Yaz("dns_queries", []map[string]any{{"_timestamp": eski, "a": 1}}, 0)

	var istekSayisi int32
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&istekSayisi, 1)
		io.WriteString(w, `{"code":200,"status":[]}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 0 || dusurulen != 1 {
		t.Errorf("gonderilen=%d dusurulen=%d, (0,1) bekleniyordu", gonderilen, dusurulen)
	}
	if got := atomic.LoadInt32(&istekSayisi); got != 0 {
		t.Errorf("istek sayisi = %d, 0 olmaliydi (Ingest hic cagrilmamaliydi)", got)
	}

	d, _ := k.Dosyalar()
	if len(d) != 0 {
		t.Errorf("cok eski dosya silinmeliydi, kalan: %+v", d)
	}
}

// Taze bir dosya (openObserveTazeSinir icinde) normal sekilde gonderilmeye
// calisilmali -- yas kontrolu YANLISLIKLA yeni kayitlari da dusurmuyor.
func TestTahliyeTazeDosyaNormalGonderilir(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	taze := time.Now().Add(-1 * time.Minute).UnixMicro()
	_ = k.Yaz("dns_queries", []map[string]any{{"_timestamp": taze, "a": 1}}, 0)

	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"code":200,"status":[]}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 1 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d, (1,0) bekleniyordu", gonderilen, dusurulen)
	}
}

// _timestamp alani olmayan (eski surumden kalma ya da bozuk) kayitlarda
// yas kontrolu ATLANMALI -- korkup dusurmek yerine normal gonderim yoluna
// devam etmeli. Mevcut testlerin cogu zaten _timestamp'siz kayit kullaniyor
// (orn. {"a": 1}); bu test o varsayimi ACIKCA dogruluyor.
func TestTahliyeZamanDamgasizKayitYasKontroluAtlar(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0)

	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"code":200,"status":[]}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 1 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d, (1,0) bekleniyordu (yas kontrolu atlanmali)", gonderilen, dusurulen)
	}
}

// Belirsiz hata (zaman asimi): sayac artar, dosya deneme sayisi guncel
// yeni bir adla yeniden yazilir, eskisi silinir.
//
// Zaman asimi RoundTripper enjeksiyonuyla taklit ediliyor: gercek bir
// sunucuyu bekletip zaman asimina ugratmak yerine deterministik ve hizli.
func TestTahliyeBelirsizDenemedeSayaciArtirirDosyayiYenidenYazar(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0)

	o := YeniObserveIstemci("http://sahte.invalid", "default", "u", "p")
	o.istemci.Transport = hataTasiyici{err: sahteZamanAsimi{}}
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 0 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d beklenmiyordu", gonderilen, dusurulen)
	}

	d, _ := k.Dosyalar()
	if len(d) != 1 {
		t.Fatalf("dosya sayisi = %d, 1 olmaliydi", len(d))
	}
	if d[0].BelirsizDeneme != 1 {
		t.Errorf("deneme sayaci = %d, 1 olmaliydi", d[0].BelirsizDeneme)
	}
}

// Kesin hata (baglanti reddi) sinirsiz yeniden denenir; BELIRSIZ hata
// (zaman asimi) sayaci artirir ve 3'te dusurulur.
func TestTahliyeBelirsizDenemede3teDusurur(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 2) // zaten 2 deneme

	o := YeniObserveIstemci("http://sahte.invalid", "default", "u", "p")
	o.istemci.Transport = hataTasiyici{err: sahteZamanAsimi{}}
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 0 || dusurulen != 1 {
		t.Errorf("gonderilen=%d dusurulen=%d, (0,1) bekleniyordu", gonderilen, dusurulen)
	}

	d, _ := k.Dosyalar()
	if len(d) != 0 {
		t.Errorf("3. belirsiz denemede dosya dusurulmeliydi, kalan: %+v", d)
	}
}

// Bos kuyrukta hata olmamali.
func TestTahliyeBosKuyrukHataVermez(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	o := YeniObserveIstemci("http://127.0.0.1:0", "default", "u", "p")
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil || gonderilen != 0 || dusurulen != 0 {
		t.Errorf("bos kuyrukta beklenmeyen sonuc: gonderilen=%d dusurulen=%d err=%v",
			gonderilen, dusurulen, err)
	}
}

// o2 ya da kuyruk nil iken TahliyeTuru sessizce (0,0,nil) donmeli --
// OpenObserveBagla hic cagrilmamis olabilir (adim 9'a kadar uretimde
// budur).
func TestTahliyeNilAlanlarGuvenli(t *testing.T) {
	var s Store
	if g, d, err := s.TahliyeTuru(); g != 0 || d != 0 || err != nil {
		t.Errorf("bos Store ile beklenmeyen sonuc: g=%d d=%d err=%v", g, d, err)
	}

	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	s2 := testStore(nil, k, "dns_queries", "") // o2 hala nil
	if g, d, err := s2.TahliyeTuru(); g != 0 || d != 0 || err != nil {
		t.Errorf("o2 nil ile beklenmeyen sonuc: g=%d d=%d err=%v", g, d, err)
	}
}

// ---------------------------------------------------------------- belirsizMi

// belirsizMi, akis ortasinda kopan baglantiyi (ECONNRESET, EPIPE, beklenmeyen
// EOF) belirsiz saymali -- bunlar "cevabi goremedim" durumudur, istek
// sunucuya ulasmis olabilir. Baglanti reddi ve duz HTTP hatalari KESIN
// kalmali -- istek hic islenmemistir, kopya riski yok.
func TestBelirsizMi(t *testing.T) {
	durumlar := []struct {
		ad       string
		ic       error
		belirsiz bool
	}{
		{"baglanti sifirlama", syscall.ECONNRESET, true},
		{"kirik boru", syscall.EPIPE, true},
		{"beklenmeyen EOF", io.ErrUnexpectedEOF, true},
		{"EOF", io.EOF, true},
		{"zaman asimi", sahteZamanAsimi{}, true},
		{"context deadline", context.DeadlineExceeded, true},
		{"baglanti reddi", syscall.ECONNREFUSED, false},
		{"duz 5xx", errors.New("openobserve 500: sunucu hatasi"), false},
	}
	for _, d := range durumlar {
		t.Run(d.ad, func(t *testing.T) {
			// istek() gercekte hatayi sarar (%w); sarili haliyle test
			// ederek gercek zinciri dogruluyoruz.
			sarili := fmt.Errorf("openobserve'e ulasilamadi: %w", d.ic)
			if got := belirsizMi(sarili); got != d.belirsiz {
				t.Errorf("belirsizMi(%v) = %v, %v bekleniyordu", d.ic, got, d.belirsiz)
			}
		})
	}
}

// ----------------------------------------------------- ECONNRESET/ECONNREFUSED

// Akis ortasinda kopan baglanti (ECONNRESET) BELIRSIZ muamele gormeli:
// sayac artar, dosya kesin hatadaki gibi dokunulmadan birakilmaz.
func TestTahliyeBaglantiSifirlamaBelirsizSayilirSayacArtar(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0)

	o := YeniObserveIstemci("http://sahte.invalid", "default", "u", "p")
	o.istemci.Transport = hataTasiyici{err: syscall.ECONNRESET}
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 0 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d, ikisi de 0 olmaliydi", gonderilen, dusurulen)
	}

	d, _ := k.Dosyalar()
	if len(d) != 1 {
		t.Fatalf("dosya sayisi = %d, 1 olmaliydi", len(d))
	}
	if d[0].BelirsizDeneme != 1 {
		t.Errorf("ECONNRESET kesin muamele gormus: deneme sayaci = %d, 1 olmaliydi", d[0].BelirsizDeneme)
	}
}

// Baglanti reddi (ECONNREFUSED) KESIN muamele gormeli: sayac artmaz,
// dosyaya dokunulmaz. Servis tamamen erisilemez oldugu icin ikinci dosya
// da ayni kesin hatayla karsilasir ama YINE DE DENENIR -- tur erken
// bitirilmez.
func TestTahliyeBaglantiReddiKesinSayilirDigerDosyalarDaDenenir(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 1}}, 0)
	_ = k.Yaz("dns_queries", []map[string]any{{"a": 2}}, 0)

	var istekSayisi int32
	o := YeniObserveIstemci("http://sahte.invalid", "default", "u", "p")
	o.istemci.Transport = sayanTasiyici{ic: hataTasiyici{err: syscall.ECONNREFUSED}, sayac: &istekSayisi}
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 0 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d, ikisi de 0 olmaliydi", gonderilen, dusurulen)
	}
	if got := atomic.LoadInt32(&istekSayisi); got != 2 {
		t.Errorf("istek sayisi = %d, 2 olmaliydi (her iki dosya da denenmeliydi)", got)
	}

	d, _ := k.Dosyalar()
	if len(d) != 2 {
		t.Fatalf("dosya sayisi = %d, 2 olmaliydi (hicbiri silinmemeli)", len(d))
	}
	if d[0].BelirsizDeneme != 0 {
		t.Errorf("deneme sayaci artmis: %d", d[0].BelirsizDeneme)
	}
}

// -------------------------------------------------------------- bozuk dosya

// Tamami bozuk (JSON olarak cozulemeyen) bir kuyruk dosyasi kayip veri
// demektir. Ingest BOS govdeyle cagrilmamali -- bos govdeli istek sunucuya
// gidip basariyla donerse kayip veri "gonderildi" sayilirdi (bkz. Bulgu 3).
func TestTahliyeTamamenBozukDosyaIngestCagrilmaz(t *testing.T) {
	dizin := t.TempDir()
	k, _ := YeniKuyruk(dizin, 1<<20)
	bozukYol := filepath.Join(dizin, "dns_queries-1-000000-0.jsonl")
	if err := os.WriteFile(bozukYol, []byte("bu gecerli json degil\n{de gecersiz\n"), 0o600); err != nil {
		t.Fatalf("bozuk dosya yazilamadi: %v", err)
	}

	var istekSayisi int32
	sunucu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&istekSayisi, 1)
		io.WriteString(w, `{"code":200,"status":[]}`)
	}))
	defer sunucu.Close()

	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if got := atomic.LoadInt32(&istekSayisi); got != 0 {
		t.Errorf("istek sayisi = %d, 0 olmaliydi (Ingest hic cagrilmamaliydi)", got)
	}
	if gonderilen != 0 || dusurulen != 1 {
		t.Errorf("gonderilen=%d dusurulen=%d, (0,1) bekleniyordu", gonderilen, dusurulen)
	}

	d, _ := k.Dosyalar()
	if len(d) != 0 {
		t.Errorf("bozuk dosya silinmeliydi, kalan: %+v", d)
	}
}

// Kismen bozuk bir dosyada saglam kayitlar gonderilmeye devam etmeli;
// yalnizca cozulemeyen satirlar atlanir.
func TestTahliyeKismenBozukDosyaSaglamKayitlariGonderir(t *testing.T) {
	dizin := t.TempDir()
	k, _ := YeniKuyruk(dizin, 1<<20)
	yol := filepath.Join(dizin, "dns_queries-1-000000-0.jsonl")
	icerik := "{\"client_ip\":\"10.0.0.1\"}\nbu satir gecersiz json\n{\"client_ip\":\"10.0.0.2\"}\n"
	if err := os.WriteFile(yol, []byte(icerik), 0o600); err != nil {
		t.Fatalf("dosya yazilamadi: %v", err)
	}

	sunucu := observetest.Yeni(t)
	o := YeniObserveIstemci(sunucu.URL, "default", "u", "p")
	s := testStore(o, k, "dns_queries", "")

	gonderilen, dusurulen, err := s.TahliyeTuru()
	if err != nil {
		t.Fatalf("TahliyeTuru: %v", err)
	}
	if gonderilen != 1 || dusurulen != 0 {
		t.Errorf("gonderilen=%d dusurulen=%d, (1,0) bekleniyordu", gonderilen, dusurulen)
	}

	d, _ := k.Dosyalar()
	if len(d) != 0 {
		t.Errorf("saglam kayitlar gonderildikten sonra dosya kalmis: %+v", d)
	}
}

// ------------------------------------------------------------ kuyruk durumu

// Budama SESSIZ veri kaybiydi: buda() en eski dosyalari siliyor ama hicbir
// sayac artmiyor, hicbir log basilmiyordu (kod yorumu "gurultulu sekilde
// uyariyoruz" dedigi halde). Operatorun kuyrugun tastigini ve kayit
// kaybettigini gorebilecegi hicbir yer yoktu.
func TestBudamaSilinenDosyalariSayar(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 3500) // ust sinir: ~3 dosya kadar

	buyuk := make([]map[string]any, 20)
	for i := range buyuk {
		buyuk[i] = map[string]any{"dolgu": "0123456789012345678901234567890123456789"}
	}
	for i := 0; i < 5; i++ {
		if err := k.Yaz("dns_queries", buyuk, 0); err != nil {
			t.Fatalf("Yaz %d: %v", i, err)
		}
	}

	d, err := k.Durum()
	if err != nil {
		t.Fatalf("Durum: %v", err)
	}
	if d.BudananDosya == 0 {
		t.Error("budanan dosya sayaci 0; budama sessiz kaldi")
	}
	if d.BudananBayt == 0 {
		t.Error("budanan bayt sayaci 0; silinen dosyalarin boyutu sayilmadi")
	}
}

// Panelin "kuyrukta ne kadar veri bekliyor" sorusuna cevap verebilmesi icin
// dosya sayisi ve toplam boyut tek cagrida donmeli.
func TestKuyrukDurumuDosyaSayisiVeBoyutDoner(t *testing.T) {
	k, _ := YeniKuyruk(t.TempDir(), 1<<20)
	for i := 0; i < 3; i++ {
		if err := k.Yaz("dns_queries", []map[string]any{{"client_ip": "10.0.0.1"}}, 0); err != nil {
			t.Fatalf("Yaz %d: %v", i, err)
		}
	}

	d, err := k.Durum()
	if err != nil {
		t.Fatalf("Durum: %v", err)
	}
	if d.DosyaSayisi != 3 {
		t.Errorf("dosya sayisi = %d, 3 olmaliydi", d.DosyaSayisi)
	}
	if d.ToplamBayt <= 0 {
		t.Errorf("toplam bayt = %d, pozitif olmaliydi", d.ToplamBayt)
	}
	if d.BudananDosya != 0 {
		t.Errorf("budanan = %d, ust sinir asilmadi budama olmamaliydi", d.BudananDosya)
	}
}

// Kuyruk nil alici guvenli olmali: OpenObserveBagla hic cagrilmamissa
// (kimlik yok, kurulum yarim) /api/health yine de cevap vermeli.
func TestKuyrukDurumuNilAliciGuvenli(t *testing.T) {
	var k *Kuyruk
	d, err := k.Durum()
	if err != nil {
		t.Fatalf("Durum: %v", err)
	}
	if d.DosyaSayisi != 0 || d.ToplamBayt != 0 || d.BudananDosya != 0 {
		t.Errorf("nil kuyrukta sifir beklenirdi: %+v", d)
	}
}

// Store.KuyrukDurumu, kuyruk baglanmamissa panige dusmeden sifir donmeli.
func TestStoreKuyrukDurumuKuyrukYokkenSifirDoner(t *testing.T) {
	s := &Store{}
	d, err := s.KuyrukDurumu()
	if err != nil {
		t.Fatalf("KuyrukDurumu: %v", err)
	}
	if d.DosyaSayisi != 0 || d.ToplamBayt != 0 {
		t.Errorf("kuyruk yokken sifir olmali: %+v", d)
	}
}

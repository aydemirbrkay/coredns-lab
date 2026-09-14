// Disk kuyrugu: OpenObserve'e gonderilemeyen kayitlari diskte tutar.
//
// Neden gerekli: OpenObserve ayri bir surec ve zinciri derin (kapsayici ->
// Docker Desktop -> WSL2). "Kapali" durumu istisna degil, siradan. Kuyruk
// olmadan o suredeki tum kayitlar kaybolurdu.
//
// Bu, BUGUNKUNDEN daha iyi: su an SQLite yazmasi basarisiz olursa kayit
// gercekten kayboluyor.
package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// simdi, "su an"i UnixNano olarak doner. Degisken olmasinin tek sebebi:
// testler saati sabitleyip ayni-tik carpismasini gercek saat sansina
// bel baglamadan deterministik olarak zorlayabilsin.
var simdi = func() int64 { return time.Now().UnixNano() }

// dosyaSayaci, surec ici benzersizlik icin kullanilan atomik sayac. Ad
// carpismasi artik SADECE saat cozunurlugune bagli degil: her Yaz cagrisi
// bu sayactan farkli bir deger alir. Surec yeniden baslayinca sayac
// sifirlanir ama bu sorun degil -- yeni zaman damgasi bir onceki surecin
// en buyuk damgasindan daima buyuk olacagi icin dosya adi siralamasi
// (Dosyalar()'in dayandigi string karsilastirmasi) kronolojik kalir.
var dosyaSayaci atomic.Uint64

type Kuyruk struct {
	dizin    string
	ustSinir int64
	mu       sync.Mutex

	// Budama sayaclari: ust sinir asildigi icin SILINEN dosyalar. Bu
	// gercek veri kaybidir (kayitlar OpenObserve'e hic ulasmadi) ve
	// daha once hicbir yere yansimiyordu. Atomik, cunku Durum() mu'yu
	// tutmayan cagiranlardan da okunabilsin.
	budananDosya atomic.Uint64
	budananBayt  atomic.Uint64
}

type KuyrukDosyasi struct {
	Yol            string
	Stream         string
	BelirsizDeneme int

	// Zaman/Sayac, dosya adindan cozulen (bkz. adiCoz) KRONOLOJIK sira
	// alanlari. dosyalarKilitsiz bunlara gore siralar -- Yol'a (dolayisiyla
	// Stream adina) gore alfabetik siralama YANLIS SONUC verirdi: "audit-*"
	// alfabetik olarak "dns_queries-*"ten ONCE geldigi icin, tavan
	// asildiginda budama saniyeler once yazilmis bir denetim dosyasini
	// SAATLER once yazilmis bir DNS dosyasindan ONCE silerdi.
	Zaman int64
	Sayac int64

	// Boyut, dizin girisinden okunur (ayri bir os.Stat turu yok).
	// Okunamadiysa 0 kalir; cagiranlar bunu "bilinmiyor" olarak ele alir.
	Boyut int64
}

func YeniKuyruk(dizin string, ustSinirBayt int64) (*Kuyruk, error) {
	if err := os.MkdirAll(dizin, 0o700); err != nil {
		return nil, fmt.Errorf("kuyruk dizini olusturulamadi: %w", err)
	}
	return &Kuyruk{dizin: dizin, ustSinir: ustSinirBayt}, nil
}

// adAdaySayisi, ayni dosya adiyla karsilasilirsa Yaz'in kac kez farkli bir
// sayac degeriyle yeniden denedigi. Sayac atomik ve her denemede kesin
// olarak artan bir deger urettigi icin pratikte ilk denemede basarili
// olunur; bu sinir sadece "sonsuz donguye girme" garantisi icindir.
const adAdaySayisi = 5

// Yaz, bir batch'i kuyruga alir.
//
// Dosya adi: <stream>-<zaman>-<sayac>-<deneme>.jsonl
//
// Benzersizlik saat cozunurlugune bel baglamiyor: Windows'ta time.Now()
// cozunurlugu kaba oldugu icin (bu makinede olculdu: bos dongude art
// arda 2000 cagrinin 2000'i ayni nanosaniye degerini dondurdu) ayni tikte
// yazilan iki batch, sadece zaman damgasina guvenilseydi ayni adi
// uretebilirdi. Sayac (surec ici atomik, sifir dolgulu sabit genislikte)
// bu carpismayi zamanlamadan bagimsiz cozer -- zaman once gelmeye devam
// eder ki Dosyalar()'in dayandigi dosya adi string siralamasi kronolojik
// kalsin, sayac sadece AYNI tik icindeki sirayi belirler.
//
// Genislik 20 hanedir (%020d), 6 hane DEGIL: uint64'un ust siniri
// (18446744073709551615) tam 20 hanedir, yani dosyaSayaci hicbir zaman bu
// genisligi asamaz -- tasma matematiksel olarak imkansiz. Daha dar bir
// genislik (orn. 6 hane) dosyaSayaci surec omru boyunca artip 999999'u
// astiginda 7 haneye tasar ve Dosyalar()'in dayandigi string
// karsilastirmasini bozardi: "999999..." > "1000000..." cikar ('9' >
// '1'), yani numerik olarak SONRA uretilen dosya siralamada ONCE
// gorunurdu -- buda()'nin "en yeni dosyayi asla silme" guvencesini kirip
// gercek en yeni dosyanin silinmesine yol acardi.
//
// Sayacin surec yeniden baslayinca sifirlanmasi sorun degil: yeni surecte
// uretilecek ilk zaman damgasi onceki surecin en buyuk damgasindan daima
// buyuk olacagi icin genel siralama yine de kronolojik kalir.
//
// O_EXCL ile ad carpismasi ayrica sessiz olmaktan cikariliyor: dosya zaten
// varsa (ayni ad her nedense once uretilmis olsun) ustune YAZILMAZ, sayaci
// artirip yeniden denenir; adAdaySayisi tukenirse hata donulur. Boylece
// carpisma ya cozulur ya da gorunur bir hata olur -- asla sessiz veri
// kaybi olmaz.
//
// Deneme sayaci (belirsizDeneme) ADDA tutuluyor ki cokme sonrasi da
// korunsun.
func (k *Kuyruk) Yaz(stream string, kayitlar []map[string]any, belirsizDeneme int) error {
	if len(kayitlar) == 0 {
		return nil
	}

	var b strings.Builder
	for _, kayit := range kayitlar {
		satir, err := json.Marshal(kayit)
		if err != nil {
			continue // tek bozuk kayit tum batch'i goturmesin
		}
		b.Write(satir)
		b.WriteByte('\n')
	}
	icerik := []byte(b.String())

	zaman := simdi()

	k.mu.Lock()
	defer k.mu.Unlock()

	var f *os.File
	var sonHata error
	for deneme := 0; deneme < adAdaySayisi; deneme++ {
		sayac := dosyaSayaci.Add(1)
		ad := fmt.Sprintf("%s-%d-%020d-%d.jsonl", stream, zaman, sayac, belirsizDeneme)
		yol := filepath.Join(k.dizin, ad)

		acilan, err := os.OpenFile(yol, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			f = acilan
			break
		}
		if !os.IsExist(err) {
			return fmt.Errorf("kuyruga yazilamadi: %w", err)
		}
		sonHata = err
	}
	if f == nil {
		return fmt.Errorf("kuyruga yazilamadi: ad carpismasi %d denemede cozulemedi: %w", adAdaySayisi, sonHata)
	}
	defer f.Close()

	if _, err := f.Write(icerik); err != nil {
		return fmt.Errorf("kuyruga yazilamadi: %w", err)
	}

	return k.buda()
}

// buda, kuyruk ust siniri asildiysa en ESKI dosyalari atar.
//
// Stratejisi: en eski dosyalari sil ama en yeni dosya asla silme.
// Sebep: kuyruk verilerimizi kaydetmek icin var; en yeni kayitlari
// atma amacin tam tersi olurdu.
//
// Odunlesim: tek batch kendi icinde ust siniri asiyorsa, kuyruk
// gecici olarak sinirin ustunde kalabilir (1 dosya boyutunca).
// Diskin dolmasi acisinden bunu ihmal edilebilir; bunu almamak yok,
// cunku batch boyutu denetim disi.
//
// Disk dolmasi yuzunden DNS'in etkilenmesi kabul edilemez; en yeni
// kayitlari tutup gurultulu sekilde uyariyoruz.
func (k *Kuyruk) buda() error {
	dosyalar, err := k.dosyalarKilitsiz()
	if err != nil {
		return err
	}

	// Boyutlar dizin girisinden geliyor (bkz. dosyalarKilitsiz): ayri bir
	// os.Stat turu YOK. Boyutu okunamayan dosya (arada silinmis olabilir)
	// Boyut=0 tasir ve asagida budama adayi SAYILMAZ -- eskiden boyle bir
	// dosya toplami dusurmeden silinebiliyordu, yani dongu "toplam hala
	// buyuk" deyip en yeni haric HER SEYI silebilirdi.
	var toplam int64
	for _, d := range dosyalar {
		toplam += d.Boyut
	}

	// dosyalarKilitsiz eskiden yeniye sirali doner.
	var silinen int
	var silinenBayt int64
	for i := 0; i < len(dosyalar)-1 && toplam > k.ustSinir; i++ {
		if dosyalar[i].Boyut <= 0 {
			continue // boyutu bilinmiyor; silmek toplami dusurmezdi
		}
		if err := os.Remove(dosyalar[i].Yol); err == nil {
			toplam -= dosyalar[i].Boyut
			silinen++
			silinenBayt += dosyalar[i].Boyut
		}
	}

	// Budama GERCEK veri kaybidir: bu dosyalar OpenObserve'e hic
	// gonderilemeden gitti. Sessiz kalmasi kabul edilemez. Hem sayaca
	// islenir (panel /api/health uzerinden gosterir) hem de loglanir --
	// kod yorumu bastan beri "gurultulu sekilde uyariyoruz" diyordu ama
	// ortada ne uyari ne sayac vardi.
	if silinen > 0 {
		k.budananDosya.Add(uint64(silinen))
		k.budananBayt.Add(uint64(silinenBayt))
		log.Printf("kuyruk ust siniri asildi: %d dosya (%d bayt) SILINDI, bu kayitlar KAYBOLDU; surec basindan beri budanan: %d dosya",
			silinen, silinenBayt, k.budananDosya.Load())
	}
	return nil
}

func dosyaBoyutu(yol string) (int64, error) {
	bilgi, err := os.Stat(yol)
	if err != nil {
		return 0, err
	}
	return bilgi.Size(), nil
}

// Dosyalar, kuyruktaki dosyalari eskiden yeniye doner.
func (k *Kuyruk) Dosyalar() ([]KuyrukDosyasi, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.dosyalarKilitsiz()
}

func (k *Kuyruk) dosyalarKilitsiz() ([]KuyrukDosyasi, error) {
	girisler, err := os.ReadDir(k.dizin)
	if err != nil {
		return nil, fmt.Errorf("kuyruk okunamadi: %w", err)
	}

	var out []KuyrukDosyasi
	for _, g := range girisler {
		if g.IsDir() || !strings.HasSuffix(g.Name(), ".jsonl") {
			continue
		}
		stream, zaman, sayac, deneme, ok := adiCoz(g.Name())
		if !ok {
			continue
		}
		// Info() dizin taramasinda zaten okunmus meta veriyi doner;
		// dosya basina ayri bir os.Stat syscall'i yapmiyoruz. Kuyruk
		// binlerce dosyaya ulastiginda (200 MB sinirina yaklasirken) bu
		// fark kilit altinda gecen sureyi belirgin sekilde kisaltiyor --
		// ayni kilidi DNS kayit yazma yolu da (Yaz) aliyor.
		var boyut int64
		if bilgi, err := g.Info(); err == nil {
			boyut = bilgi.Size()
		}

		out = append(out, KuyrukDosyasi{
			Yol:            filepath.Join(k.dizin, g.Name()),
			Stream:         stream,
			BelirsizDeneme: deneme,
			Zaman:          zaman,
			Sayac:          sayac,
			Boyut:          boyut,
		})
	}
	// ZAMAN/SAYAC'a gore sirala, Yol'a (dolayisiyla Stream adina) GORE
	// DEGIL -- bkz. KuyrukDosyasi.Zaman yorumu. Sayac, ayni zaman
	// damgasinda (ayni milisaniyede) yazilan dosyalar icin ikincil
	// kirici: paket duzeyinde atomik olarak artan, hicbir zaman
	// sifirlanmayan bir sayac (bkz. Yaz, dosyaSayaci).
	sort.Slice(out, func(i, j int) bool {
		if out[i].Zaman != out[j].Zaman {
			return out[i].Zaman < out[j].Zaman
		}
		return out[i].Sayac < out[j].Sayac
	})
	return out, nil
}

// adiCoz, "<stream>-<zaman>-<sayac>-<deneme>.jsonl" adini parcalar.
// zaman VE sayac da donuyor -- dosyalarKilitsiz bunlari KRONOLOJIK
// siralama icin kullaniyor (bkz. o fonksiyonun yorumu); stream adina
// gore alfabetik siralama YANLIS SONUC verirdi.
//
// Stream adinda '-' bulunabilecegi icin (orn. "dns-queries") bastan
// bolmek yerine sondan sabit sayida (deneme, sayac, zaman) segment
// soyulur; kalan govde -- ne olursa olsun -- stream sayilir.
func adiCoz(ad string) (stream string, zaman int64, sayac int64, deneme int, ok bool) {
	govde := strings.TrimSuffix(ad, ".jsonl")

	son := strings.LastIndexByte(govde, '-')
	if son < 0 {
		return "", 0, 0, 0, false
	}
	d, err := strconv.Atoi(govde[son+1:])
	if err != nil {
		return "", 0, 0, 0, false
	}
	deneme = d
	govde = govde[:son]

	// sayac segmenti.
	son = strings.LastIndexByte(govde, '-')
	if son < 0 {
		return "", 0, 0, 0, false
	}
	s, err := strconv.ParseInt(govde[son+1:], 10, 64)
	if err != nil {
		return "", 0, 0, 0, false
	}
	sayac = s
	govde = govde[:son]

	// zaman segmenti.
	son = strings.LastIndexByte(govde, '-')
	if son < 0 {
		return "", 0, 0, 0, false
	}
	z, err := strconv.ParseInt(govde[son+1:], 10, 64)
	if err != nil {
		return "", 0, 0, 0, false
	}
	return govde[:son], z, sayac, deneme, true
}

func (k *Kuyruk) Sil(yol string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := os.Remove(yol); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("kuyruk dosyasi silinemedi: %w", err)
	}
	return nil
}

// belirsizUstSinir, zaman asimina ugrayan bir batch'in kac kez yeniden
// denenecegi.
//
// Zaman asimi "yazilmadi" demek DEGIL, "cevabi gormedim" demek. Kayit
// sunucuya ulasmis olabilir; yeniden gondermek kopya uretir ve panelin
// sayimlarini sisirir. Uc kez zaman asimina ugramis bir batch buyuk
// olasilikla zaten uc kez yazilmistir -- dorduncuyu eklemek veriyi
// kurtarmaz, yalnizca bozar. Kabul edilen odunlesim: kayip yerine kopya,
// ama sinirsiz kopya degil.
const belirsizUstSinir = 3

// openObserveTazeSinir, bir kaydin OpenObserve'a gonderilmek icin en fazla
// ne kadar "eski" olabilecegi.
//
// OpenObserve'un kendi ingest penceresi (ZO_INGEST_ALLOWED_UPTO, bkz.
// tools/openobserve-baslat.ps1) bunu 720 saate (30 gun) genisletiyor --
// varsayilani (5 saat) kullanmaya devam edersen daha eski veriyi HTTP 200
// icinde "failed" olarak sessizce reddeder (canli hatayla dogrulandi:
// "Too old data, only last 5 hours data can be ingested. Data
// discarded."). Bu sabit OpenObserve'un penceresinin BIRAZ ALTINDA
// tutuluyor: kuyruk isleme gecikmesi + makine saati sapmasi sinirin TAM
// UZERINDE "gonder, reddedilsin, sonra KESIN hata olarak sonsuza dek
// yeniden dene" donugusune sokmasin.
//
// ONCEDEN 4 saatti (KRITIK bulgu, bkz. docs/denetim-2026-09-02.md K1):
// OpenObserve gunlerce kapali kalabilen bir gelistirme ortaminda (Docker/
// WSL2 elle baslatiliyor) bu, kuyrugun GERCEK ust sinirinin 200 MB degil
// 4 saat olmasi demekti -- proje 7/24 kesintisiz calismali ilkesini
// ihlal ediyordu. Iki taraf (buradaki sabit VE OpenObserve'un kendi
// ZO_INGEST_ALLOWED_UPTO'su) BIRLIKTE genisletildi; yalniz birini
// degistirmek digerinin daha dar penceresinde ayni "kesin red, asla
// duzelmez" durumunu baska bir esikte yeniden yaratirdi.
//
// Operator ZO_INGEST_ALLOWED_UPTO'yu degistirirse bu sabit senkron
// KALMAYABILIR -- o durumda en kotu ihtimalle dosya erken (gereksiz yere)
// dusurulur ya da OpenObserve'a bosuna gonderilip KESIN hatayla surekli
// yeniden denenir; ikisi de bu sabitin YANLIS olmasindan once de var olan
// davranislar, yeni bir veri kaybi TURU yaratmaz.
const openObserveTazeSinir = 696 * time.Hour

// enYeniKayitZamani, bir batch'teki kayitlarin EN YENI _timestamp'ini
// (mikrosaniye, bkz. store.go WriteBatch) doner. Hicbir kayitta gecerli
// bir _timestamp yoksa (beklenmez ama gecmis surum kayitlariyla olabilir)
// ok=false doner -- cagiran bu durumda yas kontrolunu ATLAYIP normal
// gonderim yoluna devam etmeli, sessizce dusurmemeli.
func enYeniKayitZamani(kayitlar []map[string]any) (en time.Time, ok bool) {
	for _, k := range kayitlar {
		us := int64(sayi(k["_timestamp"]))
		if us == 0 {
			continue
		}
		t := time.UnixMicro(us)
		if !ok || t.After(en) {
			en, ok = t, true
		}
	}
	return en, ok
}

// belirsizMi, hatanin "teslim edildi mi" sorusunu belirsiz birakip
// birakmadigini soyler. true ise (zaman asimi, akis ortasinda kopan
// baglanti) kayit sunucuya ulasmis olabilir. false ise (baglanti reddi,
// kimlik hatasi, 4xx/5xx) kayit KESINLIKLE ulasmamistir; kopya riski
// olmadigi icin sinirsiz yeniden denenir.
//
// Ayrimin gerekcesi: baglanti REDDI ("connection refused") istegin sunucuya
// hic ULASMADIGI anlamina gelir -- TCP el sikismasi bile kurulmamistir,
// dolayisiyla yeniden gondermek kopya uretmez. Baglanti SIFIRLAMASI
// ("connection reset") ise farklidir: TCP baglantisi kurulmus, istek
// muhtemelen gonderilmis, ama cevap gelmeden baglanti koptugu icin sunucunun
// istegi isleyip islemedigini GOREMIYORUZ -- tipki zaman asiminda oldugu
// gibi. Bu yuzden ECONNRESET/EPIPE ve akis ortasinda kesilen govdeyi
// (io.ErrUnexpectedEOF, io.EOF) belirsiz sayiyoruz; ECONNREFUSED KESIN
// kalmaya devam ediyor.
func belirsizMi(err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
		return true
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return true
	}
	return false
}

// TahliyeTuru, kuyruktaki dosyalari BIR KEZ gonderilmeyi dener; dongu,
// geri cekilme ve loglama cagiranin (querylog) isi.
//
// Dosyalar en eskiden baslanarak sirayla denenir:
//
//   - okuma hatasi -> dosya silinmis olabilir (os.ErrNotExist) ya da gecici
//     bir erisim sorunu (izin, kilit) olabilir; iki durumda da dosyaya
//     dokunulmaz, sonraki dosyaya gecilir
//
//   - okunan kayit sayisi 0 (dosya tamamen bozuk, tek satiri bile JSON
//     olarak cozulemedi) -> Ingest HIC cagrilmadan dosya silinir,
//     dusurulen++ (kayip veriyi "gonderildi" saymamak icin)
//
//   - basarili -> dosya silinir, gonderilen++
//
//   - KESIN hata (baglanti reddi, kimlik hatasi, 4xx/5xx) -> dosyaya
//     dokunulmaz (sinirsiz yeniden denenecek), sonraki dosyaya gecilir --
//     bu dosyanin gonderilememesi digerlerinin de erisilemez oldugu
//     anlamina gelmez (orn. kimlik hatasi tek bir stream'e ozel olabilir,
//     ya da servis bu dosyayi isleyip cevap dondururken kesilmis olabilir);
//     tek bir kalici bozuk dosya yuzunden ayni turdaki saglam dosyalarin
//     hepsini beklemeye birakmiyoruz
//
//   - BELIRSIZ hata (zaman asimi, akis ortasinda kopan baglanti) -> deneme
//     sayaci artirilarak yeniden yazilir, eskisi silinir; sayac
//     belirsizUstSinir'e ulasirsa dosya yeniden yazilmadan dusurulur
//     (dusurulen++)
//
//   - TUM KAYITLARI COK ESKI dosya (bkz. openObserveTazeSinir) -> Ingest
//     HIC cagrilmadan dusurulur (dusurulen++). OpenObserve varsayilan
//     olarak belirli bir pencereden eski veriyi reddediyor (canli hatayla
//     dogrulandi: "Too old data, only last 5 hours data can be ingested");
//     bu tur bir red KESIN sayilir ama zamanla DUZELMEZ -- dosya sinirsiz
//     yeniden denenirse hicbir zaman basarili olmadan sonsuza dek kuyrukta
//     kalir. Erken tespit hem bosuna HTTP cagrisini hem bu sonsuz donguyu
//     onler.
//
// s.kuyruk ya da s.o2 nil ise (OpenObserveBagla hic cagrilmamis) sessizce
// (0, 0, nil) doner -- bu bir hata degil, henuz kurulmamis bir durum.
func (s *Store) TahliyeTuru() (gonderilen, dusurulen int, err error) {
	b := s.bag()
	if b.kuyruk == nil || b.o2 == nil {
		return 0, 0, nil
	}

	dosyalar, err := b.kuyruk.Dosyalar()
	if err != nil {
		return 0, 0, fmt.Errorf("kuyruk listelenemedi: %w", err)
	}

	for _, d := range dosyalar {
		kayitlar, rerr := KuyruktanOku(d.Yol)
		if rerr != nil {
			// os.ErrNotExist: dosya arada silinmis olabilir (es zamanli
			// buda() ya da baska bir tahliye turu) -- beklenen, sessizce
			// sonraki dosyaya gecilir.
			//
			// Diger okuma hatalari (izin reddi, Windows'ta bir AV/indeksleyici
			// kilidi -- paylasim ihlali) GECICI olabilir; dosyaya DOKUNULMAZ,
			// bir sonraki turda yeniden denenir.
			//
			// Iki durum da AYNI eylemi gerektirdigi icin ayri dal yok:
			// dosya silinmez, sonraki dosyaya gecilir.
			continue
		}

		if len(kayitlar) == 0 {
			// Dosyada veri VARDI (Yaz bos batch'i hic yazmaz) ama hicbir
			// satir JSON olarak cozulemedi -- bu KAYIP veri demektir. Ingest'i
			// bos govdeyle cagirmak sunucuya anlamsiz bir istek gonderir;
			// buyuk olasilikla basariyla doner ve kayip veri "gonderildi"
			// sayilir (bkz. Bulgu 3). Ingest'i hic cagirmadan dusuruyoruz.
			_ = b.kuyruk.Sil(d.Yol)
			dusurulen++
			continue
		}

		if en, ok := enYeniKayitZamani(kayitlar); ok && time.Since(en) > openObserveTazeSinir {
			// Dosyadaki EN YENI kayit bile OpenObserve'un kabul penceresinden
			// eski: gonderim denemek bosuna bir HTTP cagrisi ve KESIN hata
			// dalina (asagida) dusup sinirsiz yeniden denenen ama hicbir
			// zaman basarili OLAMAYACAK bir dosya yaratir -- veri zamanla
			// DAHA da eskir, asla tazelenmez. Gercek kayip; yuksek sesle
			// logluyoruz (bkz. buda() ile ayni gerekce).
			log.Printf("kuyruk dosyasi COK ESKI (en yeni kaydi %s once), OpenObserve'e gonderilmeden DUSURULDU (veri KAYBOLDU): %s",
				time.Since(en).Round(time.Minute), d.Yol)
			_ = b.kuyruk.Sil(d.Yol)
			dusurulen++
			continue
		}

		if ierr := b.o2.Ingest(d.Stream, kayitlar); ierr != nil {
			if !belirsizMi(ierr) {
				// KESIN hata: bu dosya icin servis erisilemez ya da istek
				// gecersiz. Dosyaya dokunulmaz (sinirsiz yeniden denenecek)
				// ama TUR DEVAM EDER -- ayni sorun diger dosyalar icin de
				// gecerli olmayabilir, tek bozuk dosya saglam olanlari
				// bekletmemeli.
				continue
			}

			deneme := d.BelirsizDeneme + 1
			if deneme >= belirsizUstSinir {
				_ = b.kuyruk.Sil(d.Yol)
				dusurulen++
				continue
			}
			if werr := b.kuyruk.Yaz(d.Stream, kayitlar, deneme); werr == nil {
				_ = b.kuyruk.Sil(d.Yol)
			}
			// Yaz basarisiz olduysa eski dosya oldugu gibi kalir; bir
			// sonraki turda ayni deneme sayisiyla yeniden denenir.
			continue
		}

		if b.kuyruk.Sil(d.Yol) == nil {
			gonderilen++
		}
	}

	return gonderilen, dusurulen, nil
}

// KuyruktanOku, bir kuyruk dosyasindaki kayitlari doner.
func KuyruktanOku(yol string) ([]map[string]any, error) {
	ham, err := os.ReadFile(yol)
	if err != nil {
		return nil, fmt.Errorf("kuyruk dosyasi okunamadi: %w", err)
	}
	var out []map[string]any
	for _, satir := range strings.Split(string(ham), "\n") {
		if strings.TrimSpace(satir) == "" {
			continue
		}
		var kayit map[string]any
		if err := json.Unmarshal([]byte(satir), &kayit); err != nil {
			continue
		}
		out = append(out, kayit)
	}
	return out, nil
}

// ------------------------------------------------------------ kuyruk durumu

// KuyrukDurumu, kuyrugun o anki halini tek bir yapida toplar.
//
// Neden gerekli: kuyruk "kayip degil, ertelendi" vaadinin tasiyicisi. Ama
// ust sinir asildiginda buda() en eski dosyalari SILER -- bu gercek veri
// kaybidir ve daha once hicbir sayaca, hicbir loga yansimiyordu. Operatorun
// gorebilecegi tek yer yoktu. Budanan* alanlari bu kaybi gorunur kilar.
type KuyrukDurumu struct {
	DosyaSayisi  int    // gonderilmeyi bekleyen dosya
	ToplamBayt   int64  // bu dosyalarin toplam boyutu
	BudananDosya uint64 // ust sinir asildigi icin SILINEN dosya (surec omru)
	BudananBayt  uint64 // silinen dosyalarin toplam boyutu

	// UstSinir, budamanin tetiklendigi esik. Panel bunu SUNUCUDAN
	// okusun diye burada: arayuzde sabit kodlanirsa deger degistiginde
	// panel sessizce yanlis sayi gosterirdi.
	UstSinir int64
}

// Durum, kuyrugu tek gecisde olcer. nil alici guvenli.
func (k *Kuyruk) Durum() (KuyrukDurumu, error) {
	if k == nil {
		return KuyrukDurumu{}, nil
	}

	k.mu.Lock()
	defer k.mu.Unlock()

	dosyalar, err := k.dosyalarKilitsiz()
	if err != nil {
		return KuyrukDurumu{}, err
	}

	d := KuyrukDurumu{
		DosyaSayisi:  len(dosyalar),
		BudananDosya: k.budananDosya.Load(),
		BudananBayt:  k.budananBayt.Load(),
		UstSinir:     k.ustSinir,
	}
	for _, f := range dosyalar {
		d.ToplamBayt += f.Boyut
	}
	return d, nil
}

// KuyrukDurumu, kuyruk baglanmamissa (OpenObserveBagla hic cagrilmadi)
// sifir doner -- /api/health her durumda cevap verebilmeli.
func (s *Store) KuyrukDurumu() (KuyrukDurumu, error) {
	if s == nil {
		return KuyrukDurumu{}, nil
	}
	return s.bag().kuyruk.Durum()
}

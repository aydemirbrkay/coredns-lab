// Package state, eklentiler arasinda paylasilan tek ornekli (singleton)
// durumu tutar.
//
// Neden gerekli: querylog (M2), dnsfilter (M4) ve controlpanel (M3) ayni
// veritabanina ve ayni kural setine erisecek. Her biri kendi baglantisini
// acarsa panelden yapilan bir kural degisikligi filtre eklentisine ulasmaz.
// Ilk Init cagrisi kurar, sonraki cagrilar ayni nesneyi alir.
package state

import (
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aydemirbrkay/coredns-lab/storage"
)

var (
	mu         sync.RWMutex
	store      *storage.Store
	bus        *EventBus
	kurulanDSN string
	o2Baglandi bool
)

// Init, paylasilan durumu bir kez kurar. Birden fazla eklenti setup'i
// cagirabilir; yalnizca ilk BASARILI cagri is yapar.
//
// sync.Once KULLANILMIYOR: Once, basarisiz denemeyi de "yapildi" sayar ve
// hatayi kalici olarak onbellekler. Veritabani gecici bir sebeple (dosya
// kilitli, disk dolu) acilamadiysa reload ile duzeltme sansi kalmazdi.
func Init(dsn string) error {
	mu.Lock()
	defer mu.Unlock()

	if store != nil {
		return nil // zaten kurulu
	}

	s, err := storage.Open(dsn)
	if err != nil {
		return err // yeniden denenebilir
	}
	store, bus, kurulanDSN = s, NewEventBus(), dsn
	return nil
}

// Store, paylasilan SQLite katmanini doner. Init cagrilmadiysa nil.
func Store() *storage.Store {
	mu.RLock()
	defer mu.RUnlock()
	return store
}

// Bus, olay yayin hattini doner. Init cagrilmadiysa nil.
func Bus() *EventBus {
	mu.RLock()
	defer mu.RUnlock()
	return bus
}

// Ready, Init'in basariyla tamamlanip tamamlanmadigini soyler.
func Ready() bool {
	mu.RLock()
	defer mu.RUnlock()
	return store != nil && bus != nil
}

// SinkSayaclariFn, kayit yazicisinin sayaclarini donen fonksiyon.
//
// kuyruklanan, basarisiz'dan AYRI: OpenObserve'e ulasilamayip diske
// kuyuklanan kayitlar GERCEKTEN kaybolmadi, yalnizca ertelendi (bkz.
// querylog/sink.go, storage.ErrKuyruklandi). Ikisini birlestirmek
// /api/health'i kuyruk isini yaptigi anda yaniltici bicimde kirmizi
// gosterirdi.
type SinkSayaclariFn func() (yazilan, dusen, basarisiz, kuyruklanan uint64)

var sinkSayaclari atomic.Pointer[SinkSayaclariFn]

// SinkSayaclariAyarla, querylog tarafindan cagrilir. controlpanel bu
// sayaclari saglik ucunda gosteriyor; iki eklenti birbirini import
// etmesin diye baglanti buradan kuruluyor.
func SinkSayaclariAyarla(f SinkSayaclariFn) { sinkSayaclari.Store(&f) }

// SinkSayaclari, kayit yazicisi baglanmadiysa sifir doner.
func SinkSayaclari() (yazilan, dusen, basarisiz, kuyruklanan uint64) {
	if f := sinkSayaclari.Load(); f != nil {
		return (*f)()
	}
	return 0, 0, 0, 0
}

// -------------------------------------------------- kuyruk tahliyesi sayaci

// TahliyeSayaclariFn, kuyruk tahliyesinde 3 basarisiz denemeden sonra
// KALICI OLARAK dusurulen (silinen) dosyalarin BIRIKIMLI toplamini donen
// fonksiyon. SinkSayaclariFn ile ayni kopru gerekcesi.
type TahliyeSayaclariFn func() uint64

var tahliyeSayaclari atomic.Pointer[TahliyeSayaclariFn]

// TahliyeSayaclariAyarla, querylog tarafindan setup sirasinda cagrilir.
func TahliyeSayaclariAyarla(f TahliyeSayaclariFn) { tahliyeSayaclari.Store(&f) }

// TahliyeSayaclari, hic ayarlanmadiysa sifir doner.
func TahliyeSayaclari() uint64 {
	if f := tahliyeSayaclari.Load(); f != nil {
		return (*f)()
	}
	return 0
}

// ------------------------------------------------------------ panik sayaci

// PanikSayaclariFn, ServeDNS zincirinde alt bir eklentide olusup buraya
// kadar yukselen panik sayisinin BIRIKIMLI toplamini donen fonksiyon.
type PanikSayaclariFn func() uint64

var panikSayaclari atomic.Pointer[PanikSayaclariFn]

// PanikSayaclariAyarla, querylog tarafindan setup sirasinda cagrilir.
func PanikSayaclariAyarla(f PanikSayaclariFn) { panikSayaclari.Store(&f) }

// PanikSayaclari, hic ayarlanmadiysa sifir doner.
func PanikSayaclari() uint64 {
	if f := panikSayaclari.Load(); f != nil {
		return (*f)()
	}
	return 0
}

// --------------------------------------------------- cekirdek UDP sayaci

// UDPSayaclariFn, isletim sisteminin UDP giris hatasi sayacini ve o
// sayacin bu platformda OKUNABILIR olup olmadigini doner.
//
// IKINCI DONUS DEGERI (destekleniyor) SART: "0 hata" ile "olculemiyor"
// ayirt edilemezse panel kor noktayi KAPATILMIS gibi gosterir -- oysa
// desteklenmeyen bir platformda hicbir sey olculmemistir (bkz.
// querylog/udpsayac_diger.go).
type UDPSayaclariFn func() (uint64, bool)

var udpSayaclari atomic.Pointer[UDPSayaclariFn]

// UDPSayaclariAyarla, querylog tarafindan setup sirasinda cagrilir.
// nil vermek kaydi temizler (testler icin).
func UDPSayaclariAyarla(f UDPSayaclariFn) {
	if f == nil {
		udpSayaclari.Store(nil)
		return
	}
	udpSayaclari.Store(&f)
}

// UDPSayaclari, hic ayarlanmadiysa (0, false) doner -- yani
// "olculemiyor", "0 hata" DEGIL.
func UDPSayaclari() (uint64, bool) {
	if f := udpSayaclari.Load(); f != nil {
		return (*f)()
	}
	return 0, false
}

// ------------------------------------------------------ kural motoru olcumu

// KuralMotoruDurumu, dnsfilter'in O AN yuklu anlik goruntusunun sayimlari.
//
// NEDEN GEREKLI (kanit tabanli denetimde bulundu, bkz.
// docs/mimari-denetim-2026-09-06.md Bulgu 4): bu sayilarin tamami
// FiltreDurumu icinde ZATEN vardi ama disariya HIC acilmiyordu --
// Trie.DugumSayisi() yalnizca tools/katalogolcum icinden,
// DNSFilter.KuralSayisi() yalnizca acilis log satirindan
// gorunuyordu. Sonuc: "kural sayisi buyudugunde bellekte ne oluyor"
// sorusunun CANLI sistemde cevabi yoktu; trie'nin heap payi
// Prometheus'un genel go_memstats_heap_alloc_bytes metriginden de
// ayristirilamiyordu.
//
// SonYuklemeMS AYRICA onemli: 1M satirlik bir trie'yi yeniden kurmak
// olculdu ~585ms (bkz. docs/yapilacaklar.md Grup 5 notu) -- panelden
// yapilan HER kural degisikligi bu maliyeti tetikledigi icin, sure
// gorunur olmadan "panel neden takildi" sorusu cevaplanamaz.
type KuralMotoruDurumu struct {
	AlanAdiKurali  int     `json:"alan_adi_kurali"`
	ServisKurali   int     `json:"servis_kurali"`
	KategoriKurali int     `json:"kategori_kurali"`
	BenzeriKurali  int     `json:"benzeri_kurali"`
	Siniflandirma  int     `json:"siniflandirma"`
	TrieDugum      int     `json:"trie_dugum"`
	SonYuklemeMS   float64 `json:"son_yukleme_ms"`
}

// KuralMotoruFn, o anki olcumu donen fonksiyon. SinkSayaclariFn /
// PanikSayaclariFn ile AYNI kopru gerekcesi: controlpanel dnsfilter'i
// import etmiyor (ve etmemeli).
type KuralMotoruFn func() KuralMotoruDurumu

var kuralMotoru atomic.Pointer[KuralMotoruFn]

// KuralMotoruAyarla, dnsfilter tarafindan setup sirasinda cagrilir.
// nil vermek kaydi temizler (testler ve "dnsfilter Corefile'da yok"
// durumu icin).
func KuralMotoruAyarla(f KuralMotoruFn) {
	if f == nil {
		kuralMotoru.Store(nil)
		return
	}
	kuralMotoru.Store(&f)
}

// KuralMotoru, hic ayarlanmadiysa SIFIR DEGERLI bir durum doner (hata
// degil): dnsfilter Corefile'da olmayabilir. Panel alani kosulsuz
// okuyabilsin diye eksik degil sifir donuyoruz.
func KuralMotoru() KuralMotoruDurumu {
	if f := kuralMotoru.Load(); f != nil {
		return (*f)()
	}
	return KuralMotoruDurumu{}
}

// OpenObserveBaglaTekSefer, store'a OpenObserve baglantisini SADECE hic
// kurulmamissa baglar.
//
// storage.Store.OpenObserveBagla'nin kendi dokumantasyonu acikca soyluyor:
// bu metot o2/kuyruk/stream alanlarini KILITSIZ yazar ve YALNIZCA kurulum
// sirasinda, sunucu/sink baslamadan once, TEK KEZ cagrilmalidir; sonradan
// tekrar cagrilirsa GERCEK bir veri yarisi olusur. CoreDNS ise OnStartup'i
// HER reload'da yeniden calistirir -- store singleton oldugu (reload'lar
// arasi AYNI nesne, bkz. Init) icin ikinci bir baglama cagrisi, o anda
// hala calismakta olan ONCEKI sink'in kilitsiz okudugu alanlara tam da o
// veri yarisini yaratirdi. Bu fonksiyon farki tek yerde kapatiyor: ikinci
// ve sonraki cagrilar SESSIZCE hicbir sey yapmaz, ilk baglanti korunur.
//
// Donen deger: bu cagrinin GERCEKTEN baglayip baglamadigi (ilk basarili
// cagri mi). querylog bunu yalnizca bilgi logu icin kullanir; kaynaklari
// (Kuyruk, ObserveIstemci) bosuna kurmamak icin cagiran OpenObserveHazir'i
// ONCEDEN kontrol etmeli.
func OpenObserveBaglaTekSefer(o2 *storage.ObserveIstemci, kuyruk *storage.Kuyruk, stream, denetimStream string) bool {
	mu.Lock()
	defer mu.Unlock()

	if o2Baglandi || store == nil {
		return false
	}
	store.OpenObserveBagla(o2, kuyruk, stream, denetimStream)
	o2Baglandi = true
	return true
}

// OpenObserveHazir, OpenObserveBaglaTekSefer'in daha once basariyla
// cagrilip cagrilmadigini soyler. querylog OnStartup'ta Kuyruk/
// ObserveIstemci gibi kaynaklari reload'larda bosuna yeniden kurmamak
// icin bunu once kontrol eder.
func OpenObserveHazir() bool {
	mu.RLock()
	defer mu.RUnlock()
	return o2Baglandi
}

// KurulanDSN, veritabaninin GERCEKTEN hangi dosyayla acildigini doner.
//
// Reload'da Corefile'daki dsn degistirilse bile ilk acilan dosya
// kullanilmaya devam eder. Cagiranlar bunu kendi ayarlariyla karsilastirip
// uyarabilsin diye disari veriliyor -- onceki surumde log yeni dsn'i
// yaziyordu ama yazma eski dosyaya gidiyordu.
func KurulanDSN() string {
	mu.RLock()
	defer mu.RUnlock()
	return kurulanDSN
}

// Close, kapanista WAL'i ana dosyaya isleyip veritabanini kapatir.
//
// Onceki surumde bu fonksiyon URETIMDE HIC CAGRILMIYORDU (yalnizca bir
// testte): baglanti kapanmiyor, WAL hic checkpoint edilmiyordu. Sonucu
// megabaytlarca sisen -wal dosyasi ve ham okuyan harici araclarda eksik
// gorunen veriydi.
func Close() error {
	mu.Lock()
	defer mu.Unlock()

	if bus != nil {
		bus.Close()
		bus = nil
	}
	if store == nil {
		return nil
	}

	// TRUNCATE kipi WAL'i ana dosyaya isler ve -wal dosyasini sifirlar.
	// Hata kritik degil: kapanisi engellememeli.
	var busy, walSayfa, tasinan int
	if err := store.DB().QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").
		Scan(&busy, &walSayfa, &tasinan); err != nil {
		log.Printf("wal checkpoint yapilamadi: %v", err)
	}

	err := store.Close()
	store, kurulanDSN, o2Baglandi = nil, "", false
	return err
}

// ----------------------------------------------------------- saklama suresi

// saklama, DNS kayitlarinin ne kadar sure saklandigi (querylog'un "sakla"
// ayari). Panelde gosterilebilmesi icin buraya kopyalaniyor: controlpanel
// querylog'u import etmiyor (ve etmemeli), SinkSayaclari ile ayni gerekce.
var saklama atomic.Int64

// SaklamaAyarla, querylog tarafindan setup sirasinda cagrilir. 0 = temizlik
// kapali (kayitlar suresiz durur).
func SaklamaAyarla(d time.Duration) { saklama.Store(int64(d)) }

// Saklama, ayarlanmadiysa 0 doner.
func Saklama() time.Duration { return time.Duration(saklama.Load()) }

// -------------------------------------------------------- kural bildirimi

// kuralYenileyici, dnsfilter'in kurallari yeniden yukleyen islevi.
//
// Neden bildirim, neden yoklama DEGIL: kullanici panelden "engelle"
// dedikten sonra etkiyi HEMEN gormeli. Saniyede bir yoklama hem gereksiz
// uyanma hem de en kotu durumda bir saniyelik gecikme demekti.
//
// Neden state uzerinden: controlpanel dnsfilter'i import etmiyor (ve
// etmemeli) -- SinkSayaclariAyarla ile birebir ayni kopru gerekcesi.
var kuralYenileyici atomic.Pointer[func()]

// KuralYenileyiciAyarla, dnsfilter tarafindan cagrilir ve kaydi KALDIRAN
// islevi doner. nil vermek kaydi kosulsuz temizler (testler icin).
//
// Donen kaldirma islevi KOSULLU calisir: yalnizca hala BU kayit gecerliyse
// temizler. Sebep RELOAD SIRASI: caddy, yeni instance'in OnStartup'larini
// eski instance'i durdurmadan ONCE calistiriyor (projenin kendi deneyimi,
// bkz. controlpanel/setup.go:64). Yani eski instance kapanirken yerine
// coktan yenisi kaydolmus oluyor; kosulsuz bir temizlik YENININ kaydini
// silerdi ve reload'dan sonra panelden yazilan kurallar filtreye hic
// ulasmazdi -- kullanici "engelle" der, panel "tamam" der, site acilmaya
// devam ederdi. Sessiz ve bulmasi zor bir hata.
func KuralYenileyiciAyarla(f func()) (kaldir func()) {
	if f == nil {
		kuralYenileyici.Store(nil)
		return func() {}
	}
	kayit := &f
	kuralYenileyici.Store(kayit)
	return func() { kuralYenileyici.CompareAndSwap(kayit, nil) }
}

// KurallariYenile, kayitli yenileyiciyi cagirir. Kayit yoksa (dnsfilter
// Corefile'da degil) sessizce gecer: kural yine de kaydedilmistir,
// yalnizca uygulayan yoktur.
func KurallariYenile() {
	if f := kuralYenileyici.Load(); f != nil {
		(*f)()
	}
}

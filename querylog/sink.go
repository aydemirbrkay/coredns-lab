package querylog

import (
	"errors"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aydemirbrkay/coredns-lab/geoflag"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// sinkShardSayisi, PARALEL yazici sayisi (Grup 7.2).
//
// NEDEN GEREKLI: eskiden TUM trafik TEK bir kanal + TEK bir goroutine
// uzerinden geciyordu -- coklu cekirdekli bir makinede bile OpenObserve'e
// giden yazma istekleri hep SIRAYLA atiliyordu, tek goroutine darbogaz
// oluyordu. Istemci IP'sine gore 8 shard'a bolmek, farkli cihazlardan
// gelen sorgularin BAGIMSIZ goroutine'lerde, PARALEL olarak islenmesini
// sagliyor. 4-8 arasi onerilmisti (yapilacaklar.md Grup 7.2); 8 secildi --
// tipik bir ev/kucuk ofis agindaki cihaz sayisindan (birkac ile birkac
// on arasi) bagimsiz sabit bir deger, host cekirdek sayisina gore
// otomatik olcekleme (runtime.NumCPU tabanli) kapsam disi birakildi.
const sinkShardSayisi = 8

// Sink, ServeDNS ile veritabani arasindaki tamponu yonetir.
//
// ALTIN KURAL: ServeDNS icinde asla db.Exec cagirma. DNS gecikmeye cok
// duyarli; bir SQLite yazmasi onlarca milisaniye surebilir. Bunun yerine
// kayit tamponlu bir kanala birakilir, arka plandaki goroutine'ler toplu
// yazar. Birkac kayit kaybetmek, DNS'i yavaslatmaktan iyidir.
//
// Grup 7.2'den ITIBAREN Sink kendisi bir kanal TUTMUYOR -- ic ice
// "shards" alanindaki her biri KENDI kanalini/goroutine'ini tasiyor.
// Disariya acilan API (NewSink/Start/Push/Close/Stats) DEGISMEDI, yalniz
// Push artik istemci IP'sine gore DOGRU shard'a yonlendiriyor.
type Sink struct {
	shards []*sink

	dropped  atomic.Uint64 // TUM shard'lar icin ORTAK -- kuyruk dolu oldugu icin atilan
	reported atomic.Uint64 // en son loglanan dropped degeri (CAS ile coklu shard'tan guvenli)

	started   atomic.Bool
	closeOnce sync.Once
}

// sink, TEK BIR shard'in kendi kanali/goroutine'i. Disariya HIC acilmiyor
// (kucuk harfle basliyor, paket disina export edilmiyor) -- yalnizca
// Sink tarafindan kullaniliyor. Grup 7.2'den ONCEKI (shardsiz) Sink'in
// TUMU buradaki tek bir ornege karsilik geliyordu.
type sink struct {
	ch        chan storage.Event
	store     *storage.Store
	bus       *state.EventBus
	batchSize int
	flush     time.Duration

	written     atomic.Uint64 // OpenObserve'e basariyla yazilan
	failed      atomic.Uint64 // GERCEKTEN kaybolan (kuyruk yok ya da kuyruk da basarisiz)
	kuyruklanan atomic.Uint64 // OpenObserve'e ulasilamadi ama diske kuyuklandi -- kayip DEGIL

	// dropped/reported, PARENT Sink'in alanlarina isaretci -- shard'lar
	// arasi PAYLASILAN tek bir sayac (Push hangi shard'a yonlendigine
	// BAKMAKSIZIN "kuyruk dolu" olayini sayar).
	dropped  *atomic.Uint64
	reported *atomic.Uint64

	// geo/onbellek, GRUP 7.3: GeoIP cozumu ARTIK BURADA (DNS sicak
	// yolunda DEGIL) -- bkz. dongu, ulkeKoduEkle. onbellek TUM shard'lar
	// ARASINDA PAYLASILAN tek bir ornek (ayni CDN adresine farkli
	// shard'lardan dusen sorgular da isabet alsin diye).
	geo      *geoflag.CountryResolver
	onbellek *ulkeOnbellegi

	stop chan struct{}
	done chan struct{}
}

// NewSink, yazici tamponunu kurar. Start cagrilmadan yazma baslamaz.
//
// buffer/batchSize ARTIK SHARD BASINA: toplam kapasite buffer*sinkShardSayisi
// (sirasiyla batchSize*sinkShardSayisi) kadardir. Bu, shard sayisi arttikca
// toplam kapasitenin de dogal olarak buyumesi anlamina gelir -- ayri bir
// "toplam kapasite" hesabi/bolme islemi gerekmiyor.
//
// geo NIL OLABILIR: Corefile'da geoip blogu yoksa ya da mmdb acilamadiysa
// GeoIP sessizce devre disi kalir (bkz. ulkeKoduEkle).
func NewSink(store *storage.Store, bus *state.EventBus, geo *geoflag.CountryResolver, buffer, batchSize int, flush time.Duration) *Sink {
	s := &Sink{shards: make([]*sink, sinkShardSayisi)}
	onbellek := yeniUlkeOnbellegi(ulkeOnbellegiKapasitesi)
	for i := range s.shards {
		s.shards[i] = &sink{
			ch:        make(chan storage.Event, buffer),
			store:     store,
			bus:       bus,
			batchSize: batchSize,
			flush:     flush,
			dropped:   &s.dropped,
			reported:  &s.reported,
			geo:       geo,
			onbellek:  onbellek,
			stop:      make(chan struct{}),
			done:      make(chan struct{}),
		}
	}
	return s
}

func (s *Sink) Start() {
	// atomic: Start OnStartup'tan, Close OnShutdown'dan cagriliyor ve
	// bunlar farkli goroutine'ler. Duz bool'da Close yaris kazanip
	// started=false gorurse drenaj YAPMADAN doner ve tamponda bekleyen
	// binlerce kayit sessizce kaybolur.
	if s == nil || !s.started.CompareAndSwap(false, true) {
		return
	}
	for _, sh := range s.shards {
		go sh.run()
	}
}

// shardIcin, bir istemci IP'sini [0, sinkShardSayisi) araligina esler.
//
// SIFIR BELLEK AYIRMALI kendi FNV-1a dongusu -- hash/fnv paketinin
// New32a() cagrisi kucuk bir struct ayirir; bu fonksiyon Push icinden
// (DNS yolunun ucundan) her sorguda cagrildigi icin o ayirma bile
// istenmiyor.
//
// DETERMINISTIK olmasi ONEMLI: hash tuzu (seed) YOK, ayni girdi HER
// ZAMAN ayni shard'i verir -- testler bunu varsayiyor.
func shardIcin(clientIP string) uint32 {
	var h uint32 = 2166136261
	for i := 0; i < len(clientIP); i++ {
		h ^= uint32(clientIP[i])
		h *= 16777619
	}
	return h % sinkShardSayisi
}

// Push, kaydi ILGILI shard'in kuyruguna birakir. select + default
// sayesinde ASLA BLOKLAMAZ.
func (s *Sink) Push(e storage.Event) {
	if s == nil {
		return
	}
	sh := s.shards[shardIcin(e.ClientIP)]
	select {
	case sh.ch <- e:
	default:
		s.dropped.Add(1)
	}
}

// Close, kalan kayitlari yazip TUM shard goroutine'lerini durdurur.
func (s *Sink) Close() {
	if s == nil || !s.started.Load() {
		return
	}
	s.closeOnce.Do(func() {
		for _, sh := range s.shards {
			close(sh.stop)
		}
		for _, sh := range s.shards {
			<-sh.done
		}
	})
}

// Stats, tanilama sayaclari -- TUM shard'larin toplami.
//
// nil alici guvenli: veritabani acilamadiysa sink hic olusturulmuyor
// (bkz. setup.go) ama panel saglik ucundan yine sorulabilir.
func (s *Sink) Stats() (written, dropped, failed, kuyruklanan uint64) {
	if s == nil {
		return 0, 0, 0, 0
	}
	for _, sh := range s.shards {
		written += sh.written.Load()
		failed += sh.failed.Load()
		kuyruklanan += sh.kuyruklanan.Load()
	}
	dropped = s.dropped.Load()
	return
}

// guvenliCalistir, f'yi calistirir ve paniklerse sureci oldurmek yerine
// loglar. Donen deger: panik olustu mu.
//
// Neden gerekli: Go'da bir goroutine'deki kurtarilmamis panik TUM sureci
// oldurur. CoreDNS'in kendi recover'i yalnizca Server.ServeDNS cagri
// yigininda calisir, ayri goroutine'leri KORUMAZ. Yani sink'te (bozuk DB
// sayfasi, disk hatasi, surucu kusuru) olusacak bir panik evin DNS'ini
// tamamen dusururdu: kayit tutma hatasi internet kesintisine donusurdu.
func guvenliCalistir(ad string, f func()) (paniklendi bool) {
	defer func() {
		if r := recover(); r != nil {
			paniklendi = true
			log.Errorf("%s paniklendi, kurtarildi: %v", ad, r)
			log.Errorf("yigin izi: %s", debug.Stack())
		}
	}()
	f()
	return false
}

func (sh *sink) run() {
	defer close(sh.done)

	// Panik olursa DNS'i dusurmek yerine yazmayi durduruyoruz. Sorgular
	// cozulmeye devam eder, yalnizca kayit tutulmaz -- dogru oncelik.
	if guvenliCalistir("querylog yazici", sh.dongu) {
		log.Errorf("kayit tutma durduruldu; DNS calismaya devam ediyor")
	}
}

func (sh *sink) dongu() {
	batch := make([]storage.Event, 0, sh.batchSize)
	ticker := time.NewTicker(sh.flush)
	defer ticker.Stop()

	for {
		select {
		case e := <-sh.ch:
			// GRUP 7.3: GeoIP cozumu BURADA -- DNS sicak yolundan (querylog.go)
			// TASINDI. Canli akis (SSE) da zenginlestirilmis olayi gormeli,
			// bu yuzden Publish'ten ONCE.
			e = ulkeKoduEkle(sh.geo, sh.onbellek, e)
			// Canli akisi beklettirmemek icin olayi hemen yayinla, diske
			// yazmayi toplu yap.
			if sh.bus != nil {
				sh.bus.Publish(e)
			}
			batch = append(batch, e)
			if len(batch) >= sh.batchSize {
				batch = sh.writeBatch(batch)
			}

		case <-ticker.C:
			batch = sh.writeBatch(batch)
			sh.reportDropped()

		case <-sh.stop:
			// Kapanmadan once kuyrukta kalanlari bosalt.
		drain:
			for {
				select {
				case e := <-sh.ch:
					e = ulkeKoduEkle(sh.geo, sh.onbellek, e)
					if sh.bus != nil {
						sh.bus.Publish(e)
					}
					batch = append(batch, e)
					if len(batch) >= sh.batchSize {
						batch = sh.writeBatch(batch)
					}
				default:
					break drain
				}
			}
			sh.writeBatch(batch)
			log.Infof("shard kapaniyor: %d kayit yazildi, %d hatali, %d kuyruklandi",
				sh.written.Load(), sh.failed.Load(), sh.kuyruklanan.Load())
			return
		}
	}
}

// writeBatch, biriken kayitlari tek transaction'da yazar ve tamponu sifirlar.
func (sh *sink) writeBatch(batch []storage.Event) []storage.Event {
	if len(batch) == 0 {
		return batch
	}
	if sh.store == nil {
		return batch[:0]
	}

	// WriteBatch OpenObserve'e ulasamazsa kayitlari DISKE KUYRUKLAR ve
	// errors.Is(err, storage.ErrKuyruklandi) ile isaretli bir hata doner --
	// bu GERCEK kayip DEGIL, ertelenmis gonderim. Ikisini ayirmazsak (eskiden
	// oldugu gibi tek "failed" sayaciyla) kuyruk TAM OLARAK isini yaptigi
	// anda panel ve loglar surekli "kayit kayboldu" derdi.
	yazilan, err := sh.store.WriteBatch(batch)
	sh.written.Add(uint64(yazilan))
	if err != nil {
		kayip := uint64(len(batch) - yazilan)
		if errors.Is(err, storage.ErrKuyruklandi) {
			sh.kuyruklanan.Add(kayip)
			log.Warningf("openobserve'e ulasilamadi, %d/%d kayit diske kuyuklandi (kayip degil, sonra gonderilecek): %v",
				kayip, len(batch), err)
		} else {
			sh.failed.Add(kayip)
			log.Errorf("yazma hatasi (%d/%d kayit kayboldu): %v",
				kayip, len(batch), err)
		}
	}
	return batch[:0]
}

// reportDropped, kuyruk tasmasini periyodik olarak bildirir. Push'un icinde
// loglamak sicak yolu yavaslatirdi.
//
// CAS ILE KORUNUYOR: birden fazla shard'in ticker'i AYNI ANDA tetiklenip
// AYNI (paylasilan) dropped/reported sayacini okuyabilir -- adi bir
// karsilastir-sonra-yaz burada bir veri yarisina (data race) yol acardi.
// CompareAndSwap kazanan TEK goroutine'in loglamasini garanti eder.
func (sh *sink) reportDropped() {
	d := sh.dropped.Load()
	onceki := sh.reported.Load()
	if d == onceki {
		return
	}
	if sh.reported.CompareAndSwap(onceki, d) {
		log.Warningf("kuyruk dolu: toplam %d kayit dusuruldu (buffer degerini artir)", d)
	}
}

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

// sinkIscilSayisi, PARALEL yazici goroutine sayisi.
//
// 10 Eylul 2026 YENIDEN TASARIM (bkz. docs/2026-09-10-yuk-bellek-dogruluk-test-plani.md
// madde 4b): eskiden (Grup 7.2) bu sayi kadar SABIT "shard" vardi ve her
// istemci IP'si (FNV-1a hash ile) HEP AYNI shard'a gonderiliyordu --
// amac coklu cekirdekte paralel yazma saglamakti (tek goroutine
// darbogaz olmasin diye). Ama bu, YUK DAGILIMINI istemci KIMLIGINE
// bagliyordu: tek bir yogun istemcinin trafigi HER ZAMAN KENDI
// shard'inin kapasitesiyle sinirli kaliyordu -- diger 7 shard bos dursa
// bile (canli olcum: 40 push -> yalnizca 4 kabul, 36 dusme). 10.000
// istemcili bir sirket aginda bu sorun KUCULMEZ -- darbogaz hic bir
// zaman "kac istemci var" degil, "TEK bir kanalin TOPLAM kapasitesi ne
// kadar" sorusuydu; hash-partisyonlu bir yama (orn. dolu shard'dan
// komsulara tasma) sorunu ERTELER, KOKUNDEN COZMEZ.
//
// YENI TASARIM: istemci IP'sine gore hash'leme YOK. TEK bir paylasimli,
// tamponlu kanal (ch) + bu kanaldan ceken N isci goroutine'i (klasik
// worker-pool). Yuk dagilimi artik "kim once bosta kalip kanaldan okur"
// ilkesine dayaniyor -- hangi istemcinin trafigi oldugu ONEMSIZ, TOPLAM
// kapasite = kanal tamponu + N iscinin islem hizi, ve bu TAMAMEN
// istemci SAYISINDAN BAGIMSIZ: 5 istemci de 10.000 istemci de AYNI
// davranisi gorur. Tek gercek darbogaz zaten SQLite/OpenObserve yazma
// hizi (ag + disk I/O), kanal push/pop'u degil -- bu varsayim kullanicinin
// kendi yuk testinde N=1000+ istemciyle dogrulanmali (bkz. yuk testi
// belgesi madde 4b).
//
// BILINEN ODUN: eski "shardIcin" fonksiyonunun "ayni istemci HEP ayni
// shard'a gider" determinizmi artik YOK -- ama bu determinizm hicbir
// ZAMAN bir dogruluk sarti degildi (GeoIP onbellegi zaten TUM shard'lar
// arasinda PAYLASIMLIYDI), sadece eski testlerin varsaydigi bir
// ayrintiydi.
const sinkIscilSayisi = 8

// Sink, ServeDNS ile veritabani arasindaki tamponu yonetir.
//
// ALTIN KURAL: ServeDNS icinde asla db.Exec cagirma. DNS gecikmeye cok
// duyarli; bir SQLite yazmasi onlarca milisaniye surebilir. Bunun yerine
// kayit tamponlu bir kanala birakilir, arka plandaki goroutine'ler toplu
// yazar. Birkac kayit kaybetmek, DNS'i yavaslatmaktan iyidir.
//
// 10 Eylul 2026: Sink artik istemci IP'sine gore statik shard'lara
// AYRILMIYOR (bkz. sinkIscilSayisi yorumu) -- TEK paylasimli kanal (ch)
// + N isci goroutine'i (calis/dongu metotlari). Disariya acilan API
// (NewSink/Start/Push/Close/Stats) DEGISMEDI.
type Sink struct {
	ch        chan storage.Event
	store     *storage.Store
	bus       *state.EventBus
	batchSize int
	flush     time.Duration

	written     atomic.Uint64 // OpenObserve'e basariyla yazilan (TUM iscilerin toplami)
	failed      atomic.Uint64 // GERCEKTEN kaybolan (kuyruk yok ya da kuyruk da basarisiz)
	kuyruklanan atomic.Uint64 // OpenObserve'e ulasilamadi ama diske kuyuklandi -- kayip DEGIL
	dropped     atomic.Uint64 // kanal dolu oldugu icin atilan
	reported    atomic.Uint64 // en son loglanan dropped degeri (CAS ile coklu isciden guvenli)

	// geo/onbellek, GRUP 7.3: GeoIP cozumu DNS sicak yolunda DEGIL, isci
	// dongusunde yapiliyor. onbellek TUM iscilerin PAYLASTIGI tek ornek
	// (ayni CDN adresine farkli iscilerden dusen sorgular da isabet
	// alsin diye).
	geo      *geoflag.CountryResolver
	onbellek *ulkeOnbellegi

	started   atomic.Bool
	closed    atomic.Bool // Close() BASINDA kapanir -- Push()'un kapali kanala yazmasini onler
	closeOnce sync.Once
	stop      chan struct{}
	bitti     sync.WaitGroup // TUM iscilerin gercekten durdugunu beklemek icin
}

// NewSink, yazici tamponunu kurar. Start cagrilmadan yazma baslamaz.
//
// buffer, kanal basina degil TOPLAM tampon boyutunun hesaplanmasinda
// kullanilir: kanal kapasitesi buffer*sinkIscilSayisi -- eskiden
// shard basina buffer'di (toplam yine buffer*sinkIscilSayisi), yani
// TOPLAM bellek/kapasite zarfi AYNEN korunuyor; tek fark artik TEK bir
// istemcinin de bu toplamin TAMAMINI kullanabilmesi (bkz. yukaridaki
// sinkIscilSayisi yorumu) -- eskiden 1/sinkIscilSayisi'yla sinirliydi.
//
// geo NIL OLABILIR: Corefile'da geoip blogu yoksa ya da mmdb acilamadiysa
// GeoIP sessizce devre disi kalir (bkz. ulkeKoduEkle).
func NewSink(store *storage.Store, bus *state.EventBus, geo *geoflag.CountryResolver, buffer, batchSize int, flush time.Duration) *Sink {
	return &Sink{
		ch:        make(chan storage.Event, buffer*sinkIscilSayisi),
		store:     store,
		bus:       bus,
		batchSize: batchSize,
		flush:     flush,
		geo:       geo,
		onbellek:  yeniUlkeOnbellegi(ulkeOnbellegiKapasitesi),
		stop:      make(chan struct{}),
	}
}

// Start, isci goroutine'lerini baslatir.
//
// atomic: Start OnStartup'tan, Close OnShutdown'dan cagriliyor ve
// bunlar farkli goroutine'ler. Duz bool'da Close yaris kazanip
// started=false gorurse drenaj YAPMADAN doner ve tamponda bekleyen
// binlerce kayit sessizce kaybolur.
func (s *Sink) Start() {
	if s == nil || !s.started.CompareAndSwap(false, true) {
		return
	}
	s.bitti.Add(sinkIscilSayisi)
	for i := 0; i < sinkIscilSayisi; i++ {
		go s.calis()
	}
}

// Push, kaydi paylasimli kanala birakir. select + default sayesinde
// ASLA BLOKLAMAZ.
//
// Start() cagrilmadan Push etmek BILEREK desteklenir (testlerin bircogu
// -- bkz. querylog/testler_test.go -- goroutine baslatip bir SQLite
// deposuna yazip geri okumak yerine dogrudan kanaldan okuyor); kanal
// kapasitesi asilmadigi surece kayit orada guvenle BEKLER. closed
// KONTROLU ISE farkli bir durum: Close() cagrildiktan SONRA (CoreDNS
// graceful shutdown sirasinda hala ucusta olan bir istekten) gelen
// Push'lar artik KAPANMIS kanala yazilmaya CALISMAZ -- goroutine'ler
// zaten durmustur, o kanal bir daha okunmaz; yazilsa hicbir sayaca
// girmeden kaybolurdu.
func (s *Sink) Push(e storage.Event) {
	if s == nil {
		return
	}
	if s.closed.Load() {
		s.dropped.Add(1)
		return
	}
	select {
	case s.ch <- e:
	default:
		s.dropped.Add(1)
	}
}

// Close, kalan kayitlari yazip TUM isci goroutine'lerini durdurur.
//
// started=false OLSA BILE artik erken DONMUYOR (kanit tabanli denetimde
// bulundu, bkz. TestPushBaslamadanOnceSessizceKaybolmaz): Start() hic
// cagrilmamissa isci goroutine'leri hicbir zaman calismamis demektir,
// ama Push() ile kanala birakilmis kayitlar hala ORADA olabilir --
// eskiden bu durumda Close() hicbir sey yapmadan donuyordu, kanaldaki
// kayitlar Sink GC'lenince hicbir sayaca girmeden izsiz kayboluyordu.
// Artik boyle bir durumda (baslamamis) kanal TUKETILMEDEN, yalnizca
// icindekiler SAYILARAK (dropped) kapatiliyor -- goroutine hic yoktu,
// yazmaya calismak anlamsiz, ama en azindan kayip SESSIZ olmuyor.
func (s *Sink) Close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		if !s.started.Load() {
			for {
				select {
				case <-s.ch:
					s.dropped.Add(1)
				default:
					return
				}
			}
		}
		close(s.stop)
		s.bitti.Wait()
		log.Infof("querylog yazicisi kapandi: %d kayit yazildi, %d hatali, %d kuyruklandi, %d dusen",
			s.written.Load(), s.failed.Load(), s.kuyruklanan.Load(), s.dropped.Load())
	})
}

// Stats, tanilama sayaclari.
//
// nil alici guvenli: veritabani acilamadiysa sink hic olusturulmuyor
// (bkz. setup.go) ama panel saglik ucundan yine sorulabilir.
func (s *Sink) Stats() (written, dropped, failed, kuyruklanan uint64) {
	if s == nil {
		return 0, 0, 0, 0
	}
	return s.written.Load(), s.dropped.Load(), s.failed.Load(), s.kuyruklanan.Load()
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

func (s *Sink) calis() {
	defer s.bitti.Done()

	// Panik olursa DNS'i dusurmek yerine bu ISCIYI durduruyoruz --
	// digerleri calismaya devam eder (Close() yine de N isciyi de
	// bekliyor, bkz. bitti.Wait; panikleyen iscinin bitti.Done'i defer
	// ile zaten cagrilir). Sorgular cozulmeye devam eder, yalnizca o
	// iscinin payi kayit tutmaz -- dogru oncelik.
	if guvenliCalistir("querylog yazici", s.dongu) {
		log.Errorf("bir querylog yazici iscisi durduruldu; DNS calismaya devam ediyor")
	}
}

func (s *Sink) dongu() {
	batch := make([]storage.Event, 0, s.batchSize)
	ticker := time.NewTicker(s.flush)
	defer ticker.Stop()

	for {
		select {
		case e := <-s.ch:
			// GRUP 7.3: GeoIP cozumu BURADA -- DNS sicak yolundan (querylog.go)
			// TASINDI. Canli akis (SSE) da zenginlestirilmis olayi gormeli,
			// bu yuzden Publish'ten ONCE.
			e = ulkeKoduEkle(s.geo, s.onbellek, e)
			// Canli akisi beklettirmemek icin olayi hemen yayinla, diske
			// yazmayi toplu yap.
			if s.bus != nil {
				s.bus.Publish(e)
			}
			batch = append(batch, e)
			if len(batch) >= s.batchSize {
				batch = s.writeBatch(batch)
			}

		case <-ticker.C:
			batch = s.writeBatch(batch)
			s.reportDropped()

		case <-s.stop:
			// Kapanmadan once kuyrukta kalanlari bosalt. Kanal PAYLASIMLI
			// oldugu icin diger isciler de AYNI ANDA aynı seklide drenaj
			// yapiyor olabilir -- kanal alimi (receive) tek bir aliciya
			// teslim edildigi icin bu YARIŞ DEGIL, sadece kim hangi
			// kaydi aldigi paylasiliyor; hicbir kayit iki kez islenmez
			// ya da atlanmaz.
		drain:
			for {
				select {
				case e := <-s.ch:
					e = ulkeKoduEkle(s.geo, s.onbellek, e)
					if s.bus != nil {
						s.bus.Publish(e)
					}
					batch = append(batch, e)
					if len(batch) >= s.batchSize {
						batch = s.writeBatch(batch)
					}
				default:
					break drain
				}
			}
			s.writeBatch(batch)
			return
		}
	}
}

// writeBatch, biriken kayitlari tek transaction'da yazar ve tamponu sifirlar.
func (s *Sink) writeBatch(batch []storage.Event) []storage.Event {
	if len(batch) == 0 {
		return batch
	}
	if s.store == nil {
		return batch[:0]
	}

	// WriteBatch OpenObserve'e ulasamazsa kayitlari DISKE KUYRUKLAR ve
	// errors.Is(err, storage.ErrKuyruklandi) ile isaretli bir hata doner --
	// bu GERCEK kayip DEGIL, ertelenmis gonderim. Ikisini ayirmazsak (eskiden
	// oldugu gibi tek "failed" sayaciyla) kuyruk TAM OLARAK isini yaptigi
	// anda panel ve loglar surekli "kayit kayboldu" derdi.
	yazilan, err := s.store.WriteBatch(batch)
	s.written.Add(uint64(yazilan))
	if err != nil {
		kayip := uint64(len(batch) - yazilan)
		if errors.Is(err, storage.ErrKuyruklandi) {
			s.kuyruklanan.Add(kayip)
			log.Warningf("openobserve'e ulasilamadi, %d/%d kayit diske kuyuklandi (kayip degil, sonra gonderilecek): %v",
				kayip, len(batch), err)
		} else {
			s.failed.Add(kayip)
			log.Errorf("yazma hatasi (%d/%d kayit kayboldu): %v",
				kayip, len(batch), err)
		}
	}
	return batch[:0]
}

// reportDropped, kanal tasmasini periyodik olarak bildirir. Push'un icinde
// loglamak sicak yolu yavaslatirdi.
//
// CAS ILE KORUNUYOR: birden fazla iscinin ticker'i AYNI ANDA tetiklenip
// AYNI (paylasilan) dropped/reported sayacini okuyabilir -- adi bir
// karsilastir-sonra-yaz burada bir veri yarisina (data race) yol acardi.
// CompareAndSwap kazanan TEK goroutine'in loglamasini garanti eder.
func (s *Sink) reportDropped() {
	d := s.dropped.Load()
	onceki := s.reported.Load()
	if d == onceki {
		return
	}
	if s.reported.CompareAndSwap(onceki, d) {
		log.Warningf("kanal dolu: toplam %d kayit dusuruldu (buffer degerini artir)", d)
	}
}

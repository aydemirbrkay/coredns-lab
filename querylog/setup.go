package querylog

import (
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/coredns/caddy"
	"github.com/coredns/coredns/core/dnsserver"
	"github.com/coredns/coredns/plugin"

	"github.com/aydemirbrkay/coredns-lab/geoflag"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
)

// init paket yuklenirken otomatik calisir ve eklentiyi merkezi kayit
// defterine yazar. main.go'daki "_" import'unun tek amaci bunu tetiklemek.
func init() { plugin.Register("querylog", setup) }

// config, Corefile'dan okunan ayarlar.
type config struct {
	dsn     string
	buffer  int
	batch   int
	flush   time.Duration
	console bool
	sakla   time.Duration // saklama suresi; 0 = temizlik kapali
	o2      o2Config      // openobserve alt blogu; bkz. openobserve.go
	geoip   geoipConfig   // geoip alt blogu; bkz. geoip.go
}

// GRUP 7.2/7.4 varsayilan buyutmesi -- yapilacaklar.md'deki ham rakamlar
// (buffer 1M, batch 65536) OLCULDU ve BILEREK KULLANILMADI: buffer artik
// SHARD BASINA (bkz. sink.go, 8 shard) -- 1.000.000 x 8 shard x
// sizeof(storage.Event) (256 bayt, olculdu) ~1.95 GB'lik BOS kanal
// arabellegi anlamina gelir; bu makine (ev agi, tek Windows kutusu) icin
// olcusuz. Sharding'in kendisi zaten TOPLAM kapasiteyi 8 KATINA
// cikardigi icin (eskiden tek kanal 8192, simdi 8 kanal), per-shard
// degeri 4 KAT artirmak (8192->32768) toplam kapasiteyi 32 KATINA
// (65.536->262.144 olay, ~64 MB bos yapi, gercekci dolulukta ~125 MB)
// cikariyor -- guvenli ve olculebilir bir buyume, "1M" gibi rastgele
// buyuk bir sayi degil. batch de ayni gerekceyle 256->2048 (8 kat).
func defaultConfig() config {
	return config{
		dsn:     "querylog.db",
		buffer:  32768,
		batch:   2048,
		flush:   250 * time.Millisecond,
		console: true,
		// Varsayilan 7 gun. Suresiz DNS gecmisi bir gozetim sisteminde
		// olculuLugu asar (KVKK md.4: "islendikleri amac icin gerekli olan
		// sure kadar") ve tek bir dosya sizintisi yillarin gecmisini verir.
		// Deger onceden 30 gundu (720h); OpenObserve'e gecisten sonra 7
		// gune (168h) dusuruldu -- bkz. docs/gizlilik-notu.md bolum 3:
		// bir silme talebinin gercek tamamlanma suresi artik saklama
		// suresine esit, kisa saklama ayni zamanda kisa silme demek.
		sakla: 7 * 24 * time.Hour,
		o2:    defaultO2Config(),
		geoip: defaultGeoipConfig(),
	}
}

// setup, Corefile'da "querylog" satiri gorulunce cagrilir.
func setup(c *caddy.Controller) error {
	cfg, err := parse(c)
	if err != nil {
		return plugin.Error("querylog", err)
	}

	// Paylasilan durumu kur. Birden fazla eklenti cagirsa da sync.Once
	// sayesinde tek veritabani baglantisi acilir.
	// Hata DONDURULMUYOR: plugin.Error dondurursek CoreDNS HIC BASLAMAZ ve
	// evin tamami DNS'siz kalir. Oysa querylog yardimci bir ozellik --
	// kayit tutamamak internet kesintisine donusmemeli. Sebep sirandan
	// olabilir: dosya kilitli, disk dolu, .exe salt-okunur klasorde.
	// Panel ayni durumda zaten dogrusunu yapiyor (controlpanel/setup.go).
	if err := state.Init(cfg.dsn); err != nil {
		log.Errorf("kayit veritabani acilamadi (%s): %v", cfg.dsn, err)
		log.Errorf("DNS calismaya devam ediyor, kayit TUTULMAYACAK")
	}

	// GRUP 7.4: "console on" acikken GURULTULU bir uyari + calisma
	// zamaninda satir/saniye TAVANI. Corefile'daki yorum operatorden
	// "uretimde kapat" demeyi bekliyordu; bunu HATIRLAMAYA birakmak
	// yerine hem gorunur bir uyari basiyoruz hem de tavan otomatik
	// devreye giriyor (bkz. konsolsinir.go).
	var konsolSiniri *konsolSinirlayici
	if cfg.console {
		konsolSiniri = yeniKonsolSinirlayici(varsayilanKonsolAzamiSatirSaniye)
		log.Warningf("console on: her sorgu konsola/log dosyasina basiliyor -- "+
			"bu ERISIM DENETIMSIZ ikinci bir kayit kopyasidir ve yuksek trafikte "+
			"performansi etkileyebilir (saniyede en fazla %d satirla sinirlandi). "+
			"Uretimde 'console off' onerilir.", varsayilanKonsolAzamiSatirSaniye)
	}

	// GeoIP: cozumleyici BOS olarak simdi olusturuluyor; dosyanin acilmasi
	// (ve taze kurulumda indirilmesi) ARKA PLANDA oluyor (bkz. asagidaki
	// OnStartup). DNS acilisi GeoIP'yi beklemez -- dolana kadar kayitlar
	// yalnizca ulke alani bos olarak yazilir.
	//
	// SINK'TEN ONCE olusturuluyor (Grup 7.3): ulke cozumu artik DNS sicak
	// yolunda DEGIL, Sink'in arka plan goroutine'inde yapiliyor (bkz.
	// sink.go:dongu, ulkeKoduEkle) -- bu yuzden NewSink'e DOGRUDAN
	// geciriliyor, QueryLog'a DEGIL.
	geoCozumleyici := &geoflag.CountryResolver{}

	// state hazir degilse sink nil kalir; Sink metotlari nil alicida guvenli.
	var sink *Sink
	if state.Ready() {
		sink = NewSink(state.Store(), state.Bus(), geoCozumleyici, cfg.buffer, cfg.batch, cfg.flush)
	}

	// Sayaclari panele acalim: onceden written/dropped/failed hicbir HTTP
	// ucundan gorunmuyordu, yani operator kac kayit dustugunu goremiyordu.
	state.SinkSayaclariAyarla(sink.Stats)

	// K2: kuyruk tahliyesinde dusurulen dosya sayisi da panele acilsin --
	// SinkSayaclariAyarla ile ayni kopru gerekcesi.
	state.TahliyeSayaclariAyarla(tahliyeDusenSayisi)

	// K4: alt eklentide panik olup buraya kadar yukselen sorgu sayisi da
	// panele acilsin -- ayni kopru gerekcesi.
	state.PanikSayaclariAyarla(panikSayisi)

	// Cekirdek UDP giris hatasi sayaci: UDP alma tamponu tastiginda
	// paketler surece HIC ULASMADAN dusuyor, yani buradaki hicbir sayac
	// (dusen/basarisiz/tahliye_dusen/panik) onlari goremiyor -- kaybin
	// EN SESSIZ kanali (bkz. querylog/udpsayac_windows.go ve
	// docs/mimari-denetim-2026-09-06.md Bulgu 3). Ayni kopru gerekcesi.
	state.UDPSayaclariAyarla(udpGirisHatalari)

	// Saklama suresi de panele acilsin: kaydi tutulan kisinin ilk sordugu
	// sey "verim ne kadar duruyor". Ayar burada (Corefile'da "sakla"), ama
	// controlpanel bu paketi import etmiyor -- kopru state uzerinden.
	state.SaklamaAyarla(cfg.sakla)

	// OpenObserve baglantisini kur. Sink'in kendi OnStartup'indan ONCE
	// KAYDEDILIYOR: sink baslamadan once o2/kuyruk baglanmis olmali,
	// aksi halde storage.Store.OpenObserveBagla'nin uyardigi veri
	// yarisina duseriz (bkz. storage/store.go). state.OpenObserveHazir()
	// kontrolu IDEMPOTENT calismasini saglar: reload'da tekrar
	// cagrilirsa (store singleton, ayni nesne) Kuyruk/ObserveIstemci
	// bosuna yeniden kurulmaz ve state.OpenObserveBaglaTekSefer zaten
	// ikinci gercek baglanmayi engeller.
	c.OnStartup(func() error {
		return openobserveOnStartup(cfg.o2, filepath.Dir(c.File()))
	})

	c.OnStartup(func() error {
		if sink == nil {
			return nil
		}
		sink.Start()
		// Gercekten acilan dosyayi yaziyoruz: reload'da Corefile'daki dsn
		// degistirilse bile ilk acilan dosya kullanilmaya devam eder ve
		// onceki surumde log yeni adi yazip yanlis bilgi veriyordu.
		acilan := state.KurulanDSN()
		if acilan != cfg.dsn {
			log.Warningf("dsn %q olarak ayarli ama veritabani %q ile acik; "+
				"degisiklik icin CoreDNS'i yeniden baslat", cfg.dsn, acilan)
		}
		log.Infof("kayit acik: dsn=%s buffer=%d batch=%d flush=%s",
			acilan, cfg.buffer, cfg.batch, cfg.flush)
		return nil
	})

	// Kalan kayitlari diske dok, sonra WAL'i isleyip baglantiyi kapat.
	//
	// Sira onemli: once drenaj, sonra checkpoint. state.Close() onceki
	// surumde uretimde hic cagrilmiyordu ve -wal dosyasi megabaytlarca
	// sisiyordu.
	// Saklama suresi temizligi. Gunde bir kez kosuyor; ilk tur acilistan
	// 1 dakika sonra ki baslangic yavaslamasin.
	temizlikDur := make(chan struct{})
	c.OnStartup(func() error {
		if cfg.sakla <= 0 || !state.Ready() {
			return nil
		}
		go temizlikDongusu(cfg.sakla, temizlikDur)
		return nil
	})

	// Kuyruk tahliye dongusu: OpenObserve'e ulasilamayip diske kuyuklanan
	// kayitlari (bkz. storage.ErrKuyruklandi) servis donunce gonderir.
	// state.Ready() olsa da olmasa da guvenli baslatiliyor: Store.TahliyeTuru
	// o2/kuyruk kurulmadiysa (OpenObserveBagla hic cagrilmadiysa) sessizce
	// hicbir sey yapmaz -- bkz. storage/kuyruk.go.
	tahliyeDur := make(chan struct{})
	c.OnStartup(func() error {
		if !state.Ready() {
			return nil
		}
		go tahliyeDongusu(tahliyeDur)
		return nil
	})

	// GeoIP'nin acilis/guncelleme dongusu (cozumleyicinin kendisi yukarida,
	// sink'ten once olusturuldu -- bkz. o yorumdaki gerekce).
	geoipDur := make(chan struct{})
	c.OnStartup(func() error {
		go guvenliCalistir("geoip kurulumu", func() {
			guncelleyici, yuklu := geoipKur(cfg.geoip, filepath.Dir(c.File()), geoCozumleyici)
			geoipGuncellemeDongusu(guncelleyici, geoCozumleyici, geoipYolu(cfg.geoip, filepath.Dir(c.File())), cfg.geoip.guncelle, yuklu, geoipDur)
		})
		return nil
	})

	c.OnShutdown(func() error {
		sink.Close()
		close(temizlikDur)
		close(tahliyeDur)
		close(geoipDur)
		return nil
	})

	// Veritabani RELOAD'da kapatilmiyor: yeni instance ayni baglantiyi
	// kullanacak. Yalnizca surec gercekten cikarken WAL'i isleyip
	// kapatiyoruz -- OnShutdown reload'da da calistigi icin oraya
	// koyulsaydi her reload baglantiyi dusururdu.
	c.OnFinalShutdown(func() error {
		if err := state.Close(); err != nil {
			log.Errorf("veritabani kapatilamadi: %v", err)
		}
		return nil
	})

	dnsserver.GetConfig(c).AddPlugin(func(next plugin.Handler) plugin.Handler {
		return QueryLog{Next: next, Sink: sink, Console: cfg.console, konsolSiniri: konsolSiniri}
	})

	return nil
}

// openobserveOnStartup, OpenObserve baglantisini kurmayi dener.
//
// openobserveKurFn (ag baglantisi, dosya sistemi) ANA goroutine'de
// senkron cagrilir: olasi bir panik sarilmadan birakilsaydi dogrudan DNS
// baslangicini cokertirdi. Projenin geri kalani (sink.go:guvenliCalistir,
// temizlikDongusu, tahliyeDongusu) ayni riski hep guvenliCalistir ile
// kapatiyor; burasi da OnStartup NIL DONER, panik olsa da CoreDNS baslar --
// OpenObserve baglanmamis olur, kayitlar kuyruga yazilmaya devam eder.
func openobserveOnStartup(cfg o2Config, corefileDir string) error {
	if state.Ready() && !state.OpenObserveHazir() {
		guvenliCalistir("openobserve kurulumu", func() {
			openobserveKurFn(cfg, corefileDir)
		})
	}
	return nil
}

// temizlikDongusu, saklama suresini asan kayitlari periyodik olarak siler.
func temizlikDongusu(sakla time.Duration, dur <-chan struct{}) {
	ilk := time.NewTimer(time.Minute)
	defer ilk.Stop()

	select {
	case <-ilk.C:
	case <-dur:
		return
	}

	for {
		temizle(sakla)

		t := time.NewTimer(24 * time.Hour)
		select {
		case <-t.C:
		case <-dur:
			t.Stop()
			return
		}
	}
}

func temizle(sakla time.Duration) {
	// Panik burada da sureci oldururdu (ayri goroutine).
	guvenliCalistir("saklama temizligi", func() {
		store := state.Store()
		if store == nil {
			return
		}
		n, err := store.EskiKayitlariSil(sakla)
		if err != nil {
			log.Errorf("saklama temizligi: %v", err)
			return
		}
		if n > 0 {
			log.Infof("saklama temizligi: %s'ten eski %d kayit silindi", sakla, n)
		}
	})
}

// tahliyeBaslangicAralik/tahliyeAzamiAralik, kuyruk tahliye dongusunun
// ustel geri cekilme sinirlari.
//
// OpenObserve kapaliyken siki bir dongude yoklamak (ornegin her saniye)
// hem gereksiz CPU/disk IO hem de log gurultusu uretir -- servis genelde
// saniyeler icinde donmez (kapsayici/Docker Desktop/WSL2 zinciri, bkz.
// storage/kuyruk.go paket yorumu). 30sn baslangic makul bir ilk deneme
// sikligi; 10dk azami, servis uzun sure kapaliyken CPU/log israfini
// sinirlar. Bir tur dosya gonderirse aralik hemen 30sn'ye doner --
// servis donduyse hizli tahliye onemli.
const (
	tahliyeBaslangicAralik = 30 * time.Second
	tahliyeAzamiAralik     = 10 * time.Minute
)

// tahliyeDusenToplam, kuyruk tahliyesinde 3 basarisiz denemeden sonra
// KALICI OLARAK dusurulen (silinen) dosyalarin BIRIKIMLI toplami --
// Denetim K2: bu deger daha once yalnizca log.Errorf ile goruluyordu,
// hicbir sayacta/ucta yoktu -- sistemin en buyuk GERCEK kayip yolu,
// kaybi gostermek icin var olan /api/health'te gorunmuyordu.
var tahliyeDusenToplam atomic.Uint64

// tahliyeDusenSayaciEkle, tahliyeTur'un okudugu dusurulen sayisini
// birikimli sayaca ekler. Ayri bir fonksiyon: tahliyeTur gercek
// veritabani/aga bagli (guvenliCalistir icinde calisir), bu ekleme
// mantigi TEK BASINA (sahte bir store kurmadan) sinanabilsin diye.
func tahliyeDusenSayaciEkle(dusurulen int) {
	if dusurulen > 0 {
		tahliyeDusenToplam.Add(uint64(dusurulen))
	}
}

// tahliyeDusenSayisi, controlpanel'in /api/health ucunun okudugu kopru
// fonksiyonu (bkz. setup()'taki state.TahliyeSayaclariAyarla cagrisi).
func tahliyeDusenSayisi() uint64 { return tahliyeDusenToplam.Load() }

// tahliyeDongusu, kuyruktaki dosyalari periyodik olarak tahliye etmeyi
// dener. temizlikDongusu ile AYNI DESENI izler (timer + dur kanali) ama
// farkli olarak ustel geri cekilme kullanir: sabit bir aralikta OpenObserve
// kapaliyken bosuna yoklama TEK BASINA gereksiz olmakla kalmaz, dongu
// gunluk temizlikten farkli olarak "servis geri donunce hizli tepki ver"
// gereksinimi tasir.
//
// temizlikDongusu'nun aksine ilk turu ANINDA (1 dakika bekleme olmadan)
// baslatmiyoruz -- ayni gerekce: baslangic aralik degeri zaten kisa (30sn).
func tahliyeDongusu(dur <-chan struct{}) {
	aralik := tahliyeBaslangicAralik
	t := time.NewTimer(aralik)
	defer t.Stop()

	for {
		select {
		case <-t.C:
		case <-dur:
			return
		}

		gonderilen := tahliyeTur()
		aralik = tahliyeSonrakiAralik(aralik, gonderilen)
		t.Reset(aralik)
	}
}

// tahliyeSonrakiAralik, bir sonraki tahliye turu icin bekleme suresini
// hesaplar. Ayri, saf bir fonksiyon: tahliyeDongusu'nun zamanlayici/kanal
// mekanigini test etmeden geri cekilme mantigini dogrulayabilelim diye.
func tahliyeSonrakiAralik(mevcut time.Duration, gonderilen int) time.Duration {
	if gonderilen > 0 {
		// Servis donmus: hizlan.
		return tahliyeBaslangicAralik
	}
	sonraki := mevcut * 2
	if sonraki > tahliyeAzamiAralik {
		sonraki = tahliyeAzamiAralik
	}
	return sonraki
}

// tahliyeTur, kuyrugu bir kez tahliye eder ve gonderilen dosya sayisini
// doner (tahliyeDongusu'nun geri cekilme kararini bu sayiya gore vermesi
// icin). Panik burada da sureci oldururdu (ayri goroutine).
func tahliyeTur() int {
	var gonderilen int
	guvenliCalistir("kuyruk tahliyesi", func() {
		store := state.Store()
		if store == nil {
			return
		}
		g, d, err := store.TahliyeTuru()
		gonderilen = g
		if err != nil {
			log.Errorf("kuyruk tahliyesi: %v", err)
			return
		}
		if d > 0 {
			tahliyeDusenSayaciEkle(d)
			// Gurultulu logluyoruz: bu GERCEK veri kaybi -- 3 kez
			// belirsiz hataya ugramis bir dosya dusuruldu.
			log.Errorf("kuyruk tahliyesi: %d dosya 3 basarisiz denemeden sonra DUSURULDU (veri kaybi)", d)
		}
		if g > 0 {
			log.Infof("kuyruk tahliyesi: %d dosya OpenObserve'e gonderildi", g)
		}
	})
	return gonderilen
}

// parse, su bicimleri kabul eder:
//
//	querylog
//	querylog kayitlar.db
//	querylog {
//	    dsn     querylog.db
//	    buffer  8192
//	    batch   256
//	    flush   500ms
//	    console off
//	    sakla   168h      (7 gun, varsayilan; 0 = temizlik kapali)
//
//	    openobserve {
//	        adres           http://127.0.0.1:5080
//	        org             default
//	        stream          dns_queries
//	        denetim_stream  audit
//	        kuyruk          spool
//	    }
//	}
func parse(c *caddy.Controller) (config, error) {
	cfg := defaultConfig()
	seen := false

	for c.Next() { // "querylog" kelimesini tuket
		if seen {
			return cfg, plugin.ErrOnce
		}
		seen = true

		// Tek satirlik kisayol: querylog <dsn>
		//
		// RemainingArgs kullaniyoruz, ciplak NextArg degil: NextArg ayni
		// satirdaki "{" karakterini de arguman sanip blogu yutuyor.
		args := c.RemainingArgs()
		switch len(args) {
		case 0:
		case 1:
			cfg.dsn = args[0]
		default:
			return cfg, c.ArgErr()
		}

		for c.NextBlock() {
			switch c.Val() {
			case "dsn":
				if !c.NextArg() {
					return cfg, c.ArgErr()
				}
				cfg.dsn = c.Val()

			case "buffer":
				n, err := intArg(c)
				if err != nil {
					return cfg, err
				}
				if n < 1 {
					return cfg, c.Errf("buffer en az 1 olmali, %d verildi", n)
				}
				cfg.buffer = n

			case "batch":
				n, err := intArg(c)
				if err != nil {
					return cfg, err
				}
				if n < 1 {
					return cfg, c.Errf("batch en az 1 olmali, %d verildi", n)
				}
				cfg.batch = n

			case "flush":
				if !c.NextArg() {
					return cfg, c.ArgErr()
				}
				d, err := time.ParseDuration(c.Val())
				if err != nil {
					return cfg, c.Errf("flush suresi cozumlenemedi %q: %v", c.Val(), err)
				}
				if d <= 0 {
					return cfg, c.Errf("flush suresi pozitif olmali")
				}
				cfg.flush = d

			case "console":
				b, err := boolArg(c)
				if err != nil {
					return cfg, err
				}
				cfg.console = b

			case "sakla":
				if !c.NextArg() {
					return cfg, c.ArgErr()
				}
				// "0" temizligi kapatir; bilincli bir karar olsun diye
				// negatif deger reddediliyor.
				d, err := time.ParseDuration(c.Val())
				if err != nil {
					return cfg, c.Errf("sakla suresi cozumlenemedi %q: %v", c.Val(), err)
				}
				if d < 0 {
					return cfg, c.Errf("sakla suresi negatif olamaz")
				}
				cfg.sakla = d

			case "geoip":
				if err := parseGeoip(c, &cfg.geoip); err != nil {
					return cfg, err
				}

			case "openobserve":
				if err := parseOpenObserve(c, &cfg.o2); err != nil {
					return cfg, err
				}

			default:
				return cfg, c.Errf("bilinmeyen ayar %q", c.Val())
			}
		}
	}

	if cfg.batch > cfg.buffer {
		cfg.batch = cfg.buffer
	}
	return cfg, nil
}

func intArg(c *caddy.Controller) (int, error) {
	if !c.NextArg() {
		return 0, c.ArgErr()
	}
	n, err := strconv.Atoi(c.Val())
	if err != nil {
		return 0, c.Errf("sayi bekleniyordu, %q geldi", c.Val())
	}
	return n, nil
}

func boolArg(c *caddy.Controller) (bool, error) {
	if !c.NextArg() {
		return false, c.ArgErr()
	}
	switch c.Val() {
	case "on", "true", "yes", "1":
		return true, nil
	case "off", "false", "no", "0":
		return false, nil
	}
	return false, c.Errf("on/off bekleniyordu, %q geldi", c.Val())
}

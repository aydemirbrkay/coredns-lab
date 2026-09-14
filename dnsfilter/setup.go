package dnsfilter

import (
	"net"
	"time"

	"github.com/coredns/caddy"
	"github.com/coredns/coredns/core/dnsserver"
	"github.com/coredns/coredns/plugin"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

func init() { plugin.Register("dnsfilter", setup) }

// config, Corefile'daki "dnsfilter" ayarlari.
//
// GRUP 6.2: "uyari_port" ARTIK BIR ALAN/AYAR DEGIL. 80 disinda bir deger
// tarayicinin davranisini degistirmiyordu (http:// istegi HER ZAMAN
// 80'e gider), yalnizca sayfayi GORUNMEZ kiliyordu -- yanlis kullanima
// acik, hicbir mesru kullanim alani olmayan bir ayardi. Testlerin
// ihtiyac duydugu port hala uyariSunucusuBaslat'in bir fonksiyon
// argumani (bkz. uyari.go) -- yalnizca Corefile'a DISA acilmiyor.
type config struct {
	uyariIP    net.IP
	uyariIPv6  net.IP
	ipucuSiyir bool
	echSiyir   bool
}

// setup, Corefile'da "dnsfilter" satiri gorulunce cagrilir.
//
// Corefile sozdizimi:
//
//	dnsfilter {
//	    uyari_ip     192.168.1.10
//	    uyari_ipv6   fd00::1
//	    ipucu_siyir  on
//	    ech_siyir    on
//	}
//
// Kisa bicim de var: "dnsfilter 192.168.1.10"
//
// Blok hic yazilmazsa (yalnizca "dnsfilter") eklenti calisir ama "deny"
// aksiyonu NXDOMAIN'e duser -- yonlendirilecek bir adres yoktur.
func setup(c *caddy.Controller) error {
	cfg, err := parse(c)
	if err != nil {
		return plugin.Error("dnsfilter", err)
	}

	f := &DNSFilter{
		UyariIP: cfg.uyariIP, UyariIPv6: cfg.uyariIPv6,
		IpucuSiyir: cfg.ipucuSiyir, EchSiyir: cfg.echSiyir,
	}

	// Bos bir kume ile basliyoruz: kurallar yuklenene kadar hicbir sey
	// engellenmez. Bu, "varsayilan izin" ilkesinin acilis anindaki
	// karsiligi -- veritabani gec acilirsa internet kesilmemeli.
	f.DurumuAyarla(bosGlobalDurum())

	// Panel bir kural yazdiginda dnsfilter'i uyandiran kopru. Yoklama
	// degil dogrudan bildirim: kullanici "engelle" dedikten sonra etkiyi
	// hemen gormeli.
	//
	// kuyruk ARAYA GIRIYOR: panelden ust uste (or. topluca kural
	// ice aktarirken) gelen bildirimler DOGRUDAN kurallariYukle
	// CAGIRMAZ. Ayni anda 20 istek gelirse 20 es zamanli tam yeniden
	// derleme (her biri butun kural/kategori/cihaz/zaman verisini
	// belleğe kopyalayip trie kuruyor) CPU/RAM'i patlatirdi -- bkz.
	// kuyrukTetikle yorumu.
	kuyruk := kuyrukBaslat(f)
	kaydiKaldir := state.KuralYenileyiciAyarla(kuyruk.tetikle)

	// Panelin /api/health ucu icin kural motoru olcumu koprusu (bkz.
	// state.KuralMotoruDurumu). KALDIRMA KAYDI YOK, bilincli: kayit
	// yalnizca OKUNAN bir sayim donduruyor, bir eylem tetiklemiyor --
	// KuralYenileyiciAyarla'daki reload sirasi tehlikesi (eskinin
	// temizligi YENININ kaydini silmesi) burada bir "kural uygulanmadi"
	// hatasina degil, en fazla kapanmis bir instance'in son sayimini
	// gostermeye yol acardi. Reload'da yeni instance kendi koprusunu
	// zaten setup sirasinda ustune yaziyor.
	state.KuralMotoruAyarla(f.MotorOlcumu)

	c.OnStartup(func() error {
		// Gomulu curated siniflandirma listesini tohumla. IDEMPOTENT ve
		// en dusuk oncelikli: kullanicinin elle duzeltmelerini ve
		// katalogdan gelenleri EZMEZ (bkz. storage/kategori.go KategorileriTohumla).
		//
		// Neden her acilista: liste yeni surumlerde genisliyor. "kuruldu"
		// bayragi olsaydi guncelleme sonrasi eklenen servisler hic
		// yazilmazdi.
		if store := state.Store(); store != nil {
			if n, err := store.KategorileriTohumla(); err != nil {
				log.Errorf("gomulu kategori listesi tohumlanamadi: %v", err)
			} else {
				log.Infof("gomulu kategori listesi hazir: %d alan adi", n)
			}

			// Tek seferlik goc: eski (Grup 1'den ONCE yazilmis) AdGuard
			// ayristirici hatasinin urettigi bozuk siniflandirma
			// satirlarini ("@@ornek.com", "ornek.com##.reklam"...) temizle.
			// IDEMPOTENT -- temizlenecek bir sey kalmayinca sessizce 0 doner.
			if n, err := store.KategoriGecersizleriTemizle(); err != nil {
				log.Errorf("gecersiz siniflandirma kayitlari temizlenemedi: %v", err)
			} else if n > 0 {
				log.Infof("gecersiz siniflandirma kayitlari temizlendi: %d satir", n)
			}
		}

		// Acilista bir kez yukle. Hata DNS'i durdurmaz: kural
		// okunamazsa bos kumeyle (her sey izinli) devam ederiz --
		// kayit tutma ve panelde oldugu gibi, "yan islev bozuldu diye
		// cozumlemeyi durdurma" ilkesi.
		kurallariYukle(f)
		return nil
	})

	// "deny" aksiyonunun yonlendirdigi adreste uyari sayfasi.
	//
	// Acilmamasi DNS'i DURDURMAZ: port 80 dolu olabilir (IIS, baska bir
	// sunucu) ya da adres bu makineye ait olmayabilir. O durumda
	// engelleme calismaya devam eder, kullanici uyari sayfasi yerine bir
	// baglanti hatasi gorur -- istenmeyen ama kabul edilebilir bozulma.
	var uyariKapat = func() {}
	c.OnStartup(func() error {
		// GRUP 6.3: bind DENEMEDEN ONCE net.InterfaceAddrs ile kontrol --
		// net.Listen basarisiz olsa bile HATASI genel ("cannot assign
		// requested address" gibi) kalir ve operator neyin yanlis oldugunu
		// hemen anlamaz. Buradaki GURULTULU uyari sorunu ISMEN soyluyor.
		// KONTROL DNS'i DURDURMAZ (yalnizca log) -- bkz. yukaridaki not.
		if cfg.uyariIP != nil {
			if ait, err := uyariIPMakineyeAitMi(cfg.uyariIP); err != nil {
				log.Warningf("uyari_ip (%s) bu makinenin ag arayuzlerine ait olup olmadigi denetlenemedi: %v",
					cfg.uyariIP, err)
			} else if !ait {
				log.Warningf("uyari_ip (%s) bu makinenin HICBIR AG ARAYUZUNE ait DEGIL -- "+
					"'deny' aksiyonu uyari sayfasi yerine baglanti hatasi gosterecek. "+
					"Bu adresi bu makinenin gercek bir arayuzune atayin (bkz. 'ipconfig' / New-NetIPAddress).",
					cfg.uyariIP)
			}
		}

		kapat, err := uyariSunucusuBaslat(cfg.uyariIP, 0)
		if err != nil {
			log.Warningf("%v; engelleme calisiyor ama uyari sayfasi gosterilemeyecek", err)
			return nil
		}
		uyariKapat = kapat
		return nil
	})

	c.OnShutdown(func() error {
		// Kaydi kaldir: bu instance kapaniyor, bildirim olu bir
		// eklentiye gitmesin. Reload'da yeni instance kendini zaten
		// yeniden kaydediyor.
		// KOSULLU kaldirma: reload'da yeni instance coktan kaydolmus
		// olur (caddy yeni OnStartup'lari eskiyi durdurmadan ONCE
		// calistiriyor). Kosulsuz temizlik YENININ kaydini silerdi.
		kaydiKaldir()
		kuyruk.durdur()
		uyariKapat()
		return nil
	})

	dnsserver.GetConfig(c).AddPlugin(func(next plugin.Handler) plugin.Handler {
		f.Next = next
		return f
	})
	return nil
}

// kuyrukBaslat, kurallariYukle CAGRILARINI BIRLESTIREN (coalescing) tek
// bir arka plan calisanini baslatir ve donen deger uzerinden tetikleme/
// durdurma sagliyor.
//
// NEDEN: kurallariYukle her cagrida kurallari/siniflandirmalari/cihaz
// gruplarini/zaman planlarini bastan okuyup TUM trie yapisini yeniden
// kuruyor -- buyuk kural kumelerinde saniyeler surebilecek agir bir is.
// Panel istekleri net/http'de HER BIRI KENDI GOROUTINE'INDE calisir;
// kuyruk olmadan ust uste gelen N bildirim N ES ZAMANLI tam yeniden
// derleme baslatir (N x bellek, CPU %100) -- toplu kural aktarimi ya da
// hizli art arda panel islemlerinde sistemi kilitleyebilir.
//
// COZUM: kapasite-1 kanal + TEK worker. tetikle non-blocking gonderir;
// kanal doluyken (bir yukleme zaten kuyrukta/surerken) gelen ekstra
// tetiklemeler SESSIZCE dusurulur -- bu veri kaybi DEGIL, cunku her
// tetiklemenin anlami ayni: "veritabanini yeniden oku". Worker bir
// yuklemeyi bitirir bitirmez kanalda bekleyen (en fazla 1) sinyali alip
// TEK bir ek yukleme ile TUM ara donemde birikmis degisiklikleri
// kapsar. Sonuc: N hizli tetiklemeye en fazla 2 kurallariYukle cagrisi
// (biri surmekte olan, biri onu takip eden birlesik cagri).
type kuyrukTuru struct {
	tetik chan struct{}
	bitti chan struct{}
}

func kuyrukBaslat(f *DNSFilter) *kuyrukTuru {
	return kuyrukBaslatIs(func() { kurallariYukle(f) })
}

// kuyrukBaslatIs, kuyrukBaslat'in kurallariYukle'den BAGIMSIZ hali --
// testlerin coalescing davranisini gercek (ve yavas olabilecek) bir
// veritabani okumasina baglanmadan dogrulamasi icin (bkz. testler_test.go).
func kuyrukBaslatIs(is func()) *kuyrukTuru {
	k := &kuyrukTuru{
		tetik: make(chan struct{}, 1),
		bitti: make(chan struct{}),
	}
	go func() {
		defer close(k.bitti)
		for range k.tetik {
			is()
		}
	}()
	return k
}

// tetikle, DNSFilter'in donen kaydi araciligiyla state.KurallariYenile
// tarafindan cagrilir (bkz. setup, KuralYenileyiciAyarla). Asla
// bloklamaz -- panel isteginin yanit suresi bir onceki yuklemenin
// bitmesini beklemez.
func (k *kuyrukTuru) tetikle() {
	select {
	case k.tetik <- struct{}{}:
	default:
	}
}

// durdur, worker'i kapatir ve surmekte olan (varsa) son yuklemenin
// bitmesini bekler. c.OnShutdown'dan cagrilir -- kapanan instance'in
// goroutine'i sizdirmamasi icin.
func (k *kuyrukTuru) durdur() {
	close(k.tetik)
	<-k.bitti
}

// kurallariYukle, kurallari VE siniflandirmalari veritabanindan okuyup
// YENI bir anlik goruntu insa eder, sonra atomik olarak devreye alir.
//
// Hata durumunda MEVCUT kume dokunulmadan kalir: yarim ya da bos bir
// kume devreye almak, ya herkesi engellemek ya da tum engelleri kaldirmak
// olurdu. Dis kaynak senkronundaki (GeoIP) ayni kural.
//
// Kurallar ve siniflandirmalar BIRLIKTE yukleniyor ve BIRLIKTE takas
// ediliyor: ayri ayri yapilsaydi bir sorgu yeni kategori kuralini eski
// siniflandirmayla eslestirip gecici olarak yanlis karar verebilirdi.
func kurallariYukle(f *DNSFilter) {
	basla := time.Now()

	store := state.Store()
	if store == nil {
		log.Warning("kural veritabani hazir degil; kurallar yuklenmedi")
		return
	}

	kurallar, err := store.Kurallar()
	if err != nil {
		log.Errorf("kurallar okunamadi, mevcut kume kullanilmaya devam ediyor: %v", err)
		return
	}
	girdiler, _, err := store.KategoriGirdileri(0, 0)
	if err != nil {
		log.Errorf("siniflandirmalar okunamadi, mevcut kume kullanilmaya devam ediyor: %v", err)
		return
	}
	cihazGruplari, err := store.CihazGruplari()
	if err != nil {
		log.Errorf("cihaz gruplari okunamadi, mevcut kume kullanilmaya devam ediyor: %v", err)
		return
	}
	zamanPlanlari, err := store.ZamanPlanlariHaritasi()
	if err != nil {
		log.Errorf("zaman planlari okunamadi, mevcut kume kullanilmaya devam ediyor: %v", err)
		return
	}

	d := bosGlobalDurum()
	d.CihazGruplari = cihazGruplari
	d.ZamanPlanlari = zamanPlanlari

	for _, g := range girdiler {
		d.Siniflandirmalar.Ekle(g.Domain, Siniflandirma{
			Kategori: g.Kategori,
			ServisID: g.ServisID,
		})
	}

	// servisAlanAdlari, "benzeri" kurallarindaki BILINEN MARKA kisayolu
	// icin: servis kimligi -> o servise ait TUM alan adlari. GLOBAL
	// (kapsamdan bagimsiz) -- "instagram.com hangi servise ait" bir
	// siniflandirma gercegi, hangi cihazin sordugundan etkilenmez.
	// girdiler'DEN turetiliyor (ayri bir sorgu degil): bir servis burada
	// EN AZ BIR alan adiyla gorunmuyorsa "bilinen" sayilmaz -- aksi
	// halde alt dize aramasi ATLANIR ama genisletilecek hicbir alan adi
	// olmaz, token FIILEN hicbir seyi engellemez hale gelirdi.
	servisAlanAdlari := map[string][]string{}
	for _, g := range girdiler {
		if g.ServisID == "" {
			continue
		}
		servisAlanAdlari[g.ServisID] = append(servisAlanAdlari[g.ServisID], g.Domain)
	}

	for _, k := range kurallar {
		kapsam := kapsamGlobal
		if k.KapsamTipi != "" && k.KapsamTipi != "global" {
			kapsam = k.KapsamTipi + ":" + k.Kapsam
		}
		if d.Kurallar[kapsam] == nil {
			d.Kurallar[kapsam] = domainmatch.Yeni[storage.Kural]()
		}
		if d.ServisKurallari[kapsam] == nil {
			d.ServisKurallari[kapsam] = map[string]storage.Kural{}
		}
		if d.KategoriKurallari[kapsam] == nil {
			d.KategoriKurallari[kapsam] = map[string]storage.Kural{}
		}
		if d.BenzeriOtomatlari[kapsam] == nil {
			d.BenzeriOtomatlari[kapsam] = domainmatch.YeniOtomat[storage.Kural]()
		}
		if d.BenzeriBilinenDomainleri[kapsam] == nil {
			d.BenzeriBilinenDomainleri[kapsam] = domainmatch.Yeni[storage.Kural]()
		}

		switch {
		case k.HedefTipi == "servis":
			d.ServisKurallari[kapsam][k.Hedef] = k
		case k.HedefTipi == "kategori":
			d.KategoriKurallari[kapsam][k.Hedef] = k
		case k.HedefTipi == "domain" && k.Esleme == "benzeri":
			// BILINEN MARKA GENISLEMESI: token bir servis kimligiyle
			// BIREBIR ayniysa servisin KENDI alan adlari (sonek
			// eslesmesiyle) DE AYRI bir trie'ye eklenir -- bilinen
			// domainler icin daha ozgul/hizli bir eslesme yolu. d.Kurallar
			// DEGIL BenzeriBilinenDomainleri: ayni trie'ye yazilsaydi
			// kullanicinin BU ALAN ADI icin yazdigi GERCEK bir kuralla
			// (farkli DB satiri, ayni trie anahtari) carpisir, "son
			// yuklenen kazanir" olurdu (bkz. BenzeriBilinenDomainleri
			// yorumu, filter.go).
			alanlar, biliniyor := servisAlanAdlari[k.Hedef]
			if biliniyor {
				for _, alan := range alanlar {
					d.BenzeriBilinenDomainleri[kapsam].Ekle(alan, k)
				}
			}
			// ALT DIZE ARAMASI HER ZAMAN EKLENIR -- servis biliniyor
			// olsun ya da olmasin. ONCEDEN yalnizca BILINMEYEN markalar
			// icin ekleniyordu ve bu, RAHATSIZ EDICI bir kararsizliga
			// yol aciyordu: kullanici "zzmarka" icin bir kural koydugunda
			// marka HENUZ katalogda yoktu, alt dize aramasi TUM
			// varyantlari ("zzmarka-giris.tk" gibi) yakaliyordu. Marka
			// SONRADAN (katalog guncellemesi ile)
			// "bilinen" hale gelince alt dize aramasi SESSIZCE devreden
			// cikiyordu -- yani ARKA PLANDA calisan bir liste guncellemesi,
			// kullanicinin koydugu engelin bir kismini SESSIZCE kaldirmis
			// oluyordu. Artik kapsam yalnizca BUYUYEBILIR, kucule­mez.
			//
			// KISA TOKEN ISTISNASI: domainmatch.AsgariMarkaTokenUzunlugu'ndan
			// kisa token'lar (orn. "x") alt dize aramasina EKLENMEZ --
			// PSL kimlik etiketi ("example" gibi, bkz. cozumleKapsamda)
			// icinde bile alakasiz sekilde ALT DIZE olarak gecebilirler.
			if len(k.Hedef) >= domainmatch.AsgariMarkaTokenUzunlugu {
				d.BenzeriOtomatlari[kapsam].Ekle(k.Hedef, k)
			} else if !biliniyor {
				// HAYALET KURAL (kanit tabanli denetimde bulundu, bkz.
				// TestHakemKisaKatalogluTokenKatalogSilininceHayaletOlurMu):
				// kural OLUSTURULURKEN kisa+katalogsuz token'lar zaten
				// reddediliyor (bkz. storage.benzeriTokenEtkisizMi), ama bu
				// kural o zaman kisa+KATALOGLU idi ve SONRADAN katalog
				// satiri silinmis (USOM/katalog guncellemesi, elle silme) olabilir
				// -- boyle bir kural artik NE otomatta (kisa) NE bilinen-domain
				// trie'sinde (katalog yok) bulunur, panelde aktif gorunmeye
				// devam eder ama fiilen hicbir seyi eslestirmez. Ustune
				// yazilamaz (kural bu yuklemede degil, gecmiste olusturuldu) --
				// tek yapilabilecek GORUNUR KILMAK, yoneticinin kurali elle
				// duzeltmesi/silmesi icin.
				log.Warningf("plugin/dnsfilter: kural id=%d (benzeri: %q) etkisiz -- "+
					"token asgari uzunluktan kisa ve artik hicbir servis katalogunda kayitli degil; "+
					"kural panelde aktif gorunuyor ama hicbir sorguyu eslestirmiyor, elle duzeltin/silin",
					k.ID, k.Hedef)
			}
		default:
			d.Kurallar[kapsam].Ekle(k.Hedef, k)
		}
	}

	// Otomatlar Ekle bittikten SONRA, TEK SEFERDE kuruluyor (Kur() Ekle
	// ile aralanmis cagirilamaz, bkz. domainmatch/otomat.go).
	for _, otomat := range d.BenzeriOtomatlari {
		otomat.Kur()
	}

	// Sayimlar anlik goruntuyle BIRLIKTE tasiniyor (bkz. OlcumuHesapla):
	// hem asagidaki log satiri hem panelin /api/health ucu ayni kaynaktan
	// okuyor, ikisi ayrisamiyor. DurumuAyarla'dan ONCE cagriliyor ki
	// devreye alinan goruntu olcumunu ZATEN tasiyor olsun -- sonra
	// yazsaydik, takas ile olcum arasinda okuyan bir /api/health istegi
	// sifir gorurdu.
	d.OlcumuHesapla(time.Since(basla))
	f.DurumuAyarla(d)

	o := d.Olcum
	log.Infof("kurallar yuklendi: %d alan adi, %d servis, %d kategori, %d benzeri (marka) kurali "+
		"(tum kapsamlar); %d siniflandirma; %d trie dugumu; %d cihaz grup uyeligi; %.1f ms",
		o.AlanAdiKurali, o.ServisKurali, o.KategoriKurali, o.BenzeriKurali,
		o.Siniflandirma, o.TrieDugum, len(cihazGruplari), o.SonYuklemeMS)
}

func parse(c *caddy.Controller) (config, error) {
	// ipucuSiyir/echSiyir VARSAYILAN ACIK (bkz. DNSFilter.IpucuSiyir/
	// EchSiyir yorumu, filter.go): kullanicinin bunlari Corefile'a hic
	// yazmasi gerekmez, yalnizca "off" ile bilincli olarak kapatabilir.
	cfg := config{ipucuSiyir: true, echSiyir: true}

	for c.Next() { // "dnsfilter"
		// Kisa bicim: dnsfilter 192.168.1.10
		//
		// YALNIZCA IPv4: kisayol cfg.uyariIP'yi (UyariIP) dolduruyor ve
		// yonlendir() bunu YALNIZCA A sorgularinda To4() ile kullaniyor --
		// bir IPv6 adresi burada To4()==nil doner, uyari sayfasi HICBIR
		// ZAMAN gosterilmeden A sorgusu icin BOS NOERROR donerdi ("deny"
		// aksiyonu fiilen etkisiz olurdu, bkz.
		// TestDenetimKisaBicimIPv6Dogrulamasi). Uzun bicimdeki uyari_ip
		// ayari zaten AYNI kisitla dogrulaniyor (asagida); kisayol da ayni
		// kurala tabi olmali -- IPv6 icin uyari_ipv6 blok bicimi kullanilir.
		if c.NextArg() && c.Val() != "{" {
			ip := net.ParseIP(c.Val())
			if ip == nil || ip.To4() == nil {
				return cfg, c.Errf("gecersiz uyari adresi (IPv4 olmali): %q", c.Val())
			}
			cfg.uyariIP = ip
			continue
		}

		// Blok yoksa varsayilanlarla devam.
		if c.Val() != "{" {
			continue
		}

		// NextBlock KULLANILMIYOR: caddy dispenser'i tek bir nesting
		// sayaci tutuyor ve ic ice bloklarda dis blogu erken kapatiyor
		// (gerekce querylog/openobserve.go:parseOpenObserve'da ayrintili).
		// Burada tek seviye blok var ama ayni elle gezinme yontemi
		// kullaniliyor ki desen paketler arasi tutarli kalsin.
		for {
			if !c.Next() {
				return cfg, c.ArgErr() // "}" gelmeden girdi bitti
			}
			if c.Val() == "}" {
				break
			}
			switch c.Val() {
			case "uyari_ip":
				if !c.NextArg() {
					return cfg, c.ArgErr()
				}
				ip := net.ParseIP(c.Val())
				if ip == nil || ip.To4() == nil {
					return cfg, c.Errf("uyari_ip gecerli bir IPv4 adresi olmali: %q", c.Val())
				}
				cfg.uyariIP = ip
			case "uyari_ipv6":
				if !c.NextArg() {
					return cfg, c.ArgErr()
				}
				ip := net.ParseIP(c.Val())
				if ip == nil || ip.To4() != nil {
					return cfg, c.Errf("uyari_ipv6 gecerli bir IPv6 adresi olmali: %q", c.Val())
				}
				cfg.uyariIPv6 = ip
			case "ipucu_siyir":
				if !c.NextArg() {
					return cfg, c.ArgErr()
				}
				switch c.Val() {
				case "on":
					cfg.ipucuSiyir = true
				case "off":
					cfg.ipucuSiyir = false
				default:
					return cfg, c.Errf("ipucu_siyir 'on' ya da 'off' olmali: %q", c.Val())
				}
			case "ech_siyir":
				if !c.NextArg() {
					return cfg, c.ArgErr()
				}
				switch c.Val() {
				case "on":
					cfg.echSiyir = true
				case "off":
					cfg.echSiyir = false
				default:
					return cfg, c.Errf("ech_siyir 'on' ya da 'off' olmali: %q", c.Val())
				}
			default:
				return cfg, c.Errf("bilinmeyen dnsfilter ayari %q", c.Val())
			}
		}
	}
	return cfg, nil
}

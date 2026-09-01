package dnsfilter

import (
	"net"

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
	uyariIP   net.IP
	uyariIPv6 net.IP
}

// setup, Corefile'da "dnsfilter" satiri gorulunce cagrilir.
//
// Corefile sozdizimi:
//
//	dnsfilter {
//	    uyari_ip   192.168.1.10
//	    uyari_ipv6 fd00::1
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

	f := &DNSFilter{UyariIP: cfg.uyariIP, UyariIPv6: cfg.uyariIPv6}

	// Bos bir kume ile basliyoruz: kurallar yuklenene kadar hicbir sey
	// engellenmez. Bu, "varsayilan izin" ilkesinin acilis anindaki
	// karsiligi -- veritabani gec acilirsa internet kesilmemeli.
	f.DurumuAyarla(bosGlobalDurum())

	// Panel bir kural yazdiginda dnsfilter'i uyandiran kopru. Yoklama
	// degil dogrudan bildirim: kullanici "engelle" dedikten sonra etkiyi
	// hemen gormeli.
	kaydiKaldir := state.KuralYenileyiciAyarla(func() { kurallariYukle(f) })

	c.OnStartup(func() error {
		// Gomulu curated siniflandirma listesini tohumla. IDEMPOTENT ve
		// en dusuk oncelikli: kullanicinin elle duzeltmelerini ve
		// katalogdan gelenleri EZMEZ (bkz. storage/tohum.go).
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
		uyariKapat()
		return nil
	})

	dnsserver.GetConfig(c).AddPlugin(func(next plugin.Handler) plugin.Handler {
		f.Next = next
		return f
	})
	return nil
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

	d := bosGlobalDurum()
	d.CihazGruplari = cihazGruplari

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

		switch {
		case k.HedefTipi == "servis":
			d.ServisKurallari[kapsam][k.Hedef] = k
		case k.HedefTipi == "kategori":
			d.KategoriKurallari[kapsam][k.Hedef] = k
		case k.HedefTipi == "domain" && k.Esleme == "benzeri":
			if alanlar, biliniyor := servisAlanAdlari[k.Hedef]; biliniyor {
				// BILINEN MARKA KISAYOLU: token bir servis kimligiyle
				// BIREBIR ayniysa alt dize aramasi HIC KULLANILMAZ --
				// servisin KENDI alan adlari (sonek eslesmesiyle) trie'ye
				// eklenir. "x" gibi kisa bir token boylece rastgele
				// alan adlarini degil, YALNIZCA bilinen X alan adlarini
				// kapsar.
				for _, alan := range alanlar {
					d.Kurallar[kapsam].Ekle(alan, k)
				}
			} else {
				// BILINMEYEN/OZEL MARKA: alt dize aramasina Aho-Corasick
				// ile eklenir -- "twitch.qgl" gibi henuz katalogda
				// olmayan TLD varyantlarini da yakalar (bkz. PSL kimlik
				// etiketi daraltmasi, cozumleKapsamda).
				d.BenzeriOtomatlari[kapsam].Ekle(k.Hedef, k)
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

	f.DurumuAyarla(d)

	toplamAlanAdi, toplamServis, toplamKategori, toplamBenzeri := 0, 0, 0, 0
	for _, t := range d.Kurallar {
		toplamAlanAdi += t.Sayi()
	}
	for _, m := range d.ServisKurallari {
		toplamServis += len(m)
	}
	for _, m := range d.KategoriKurallari {
		toplamKategori += len(m)
	}
	for _, o := range d.BenzeriOtomatlari {
		toplamBenzeri += o.Sayi()
	}
	log.Infof("kurallar yuklendi: %d alan adi, %d servis, %d kategori, %d benzeri (marka) kurali "+
		"(tum kapsamlar); %d siniflandirma; %d cihaz grup uyeligi",
		toplamAlanAdi, toplamServis, toplamKategori, toplamBenzeri, d.Siniflandirmalar.Sayi(),
		len(cihazGruplari))
}

func parse(c *caddy.Controller) (config, error) {
	var cfg config

	for c.Next() { // "dnsfilter"
		// Kisa bicim: dnsfilter 192.168.1.10
		if c.NextArg() && c.Val() != "{" {
			ip := net.ParseIP(c.Val())
			if ip == nil {
				return cfg, c.Errf("gecersiz uyari adresi: %q", c.Val())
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
			default:
				return cfg, c.Errf("bilinmeyen dnsfilter ayari %q", c.Val())
			}
		}
	}
	return cfg, nil
}

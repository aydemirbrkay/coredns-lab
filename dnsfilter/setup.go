package dnsfilter

import (
	"net"
	"strconv"

	"github.com/coredns/caddy"
	"github.com/coredns/coredns/core/dnsserver"
	"github.com/coredns/coredns/plugin"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

func init() { plugin.Register("dnsfilter", setup) }

// config, Corefile'daki "dnsfilter" ayarlari.
type config struct {
	uyariIP   net.IP
	uyariIPv6 net.IP
	uyariPort int
}

// setup, Corefile'da "dnsfilter" satiri gorulunce cagrilir.
//
// Corefile sozdizimi:
//
//	dnsfilter {
//	    uyari_ip   192.168.1.10
//	    uyari_ipv6 fd00::1
//	    uyari_port 80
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
	f.DurumuAyarla(&FiltreDurumu{
		Kurallar:          domainmatch.Yeni[storage.Kural](),
		Siniflandirmalar:  domainmatch.Yeni[Siniflandirma](),
		ServisKurallari:   map[string]storage.Kural{},
		KategoriKurallari: map[string]storage.Kural{},
	})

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
		kapat, err := uyariSunucusuBaslat(cfg.uyariIP, cfg.uyariPort)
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
// olurdu. Dis kaynak senkronundaki (GeoIP, USOM) ayni kural.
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
	girdiler, err := store.KategoriGirdileri()
	if err != nil {
		log.Errorf("siniflandirmalar okunamadi, mevcut kume kullanilmaya devam ediyor: %v", err)
		return
	}

	d := &FiltreDurumu{
		Kurallar:          domainmatch.Yeni[storage.Kural](),
		Siniflandirmalar:  domainmatch.Yeni[Siniflandirma](),
		ServisKurallari:   make(map[string]storage.Kural),
		KategoriKurallari: make(map[string]storage.Kural),
	}

	for _, g := range girdiler {
		d.Siniflandirmalar.Ekle(g.Domain, Siniflandirma{
			Kategori: g.Kategori,
			ServisID: g.ServisID,
		})
	}

	var atlanan int
	for _, k := range kurallar {
		// Cihaz/grup kapsami Dilim 4'te devreye girecek. Atlanan her
		// kural LOGLANIYOR: panelde gorunup etkisiz kalan bir kural
		// kafa karistirir.
		if k.KapsamTipi != "global" {
			atlanan++
			continue
		}
		switch k.HedefTipi {
		case "servis":
			d.ServisKurallari[k.Hedef] = k
		case "kategori":
			d.KategoriKurallari[k.Hedef] = k
		default:
			d.Kurallar.Ekle(k.Hedef, k)
		}
	}
	if atlanan > 0 {
		log.Infof("%d kural atlandi (cihaz/grup kapsami henuz uygulanmiyor)", atlanan)
	}

	f.DurumuAyarla(d)
	log.Infof("kurallar yuklendi: %d alan adi, %d servis, %d kategori kurali; %d siniflandirma",
		d.Kurallar.Sayi(), len(d.ServisKurallari), len(d.KategoriKurallari),
		d.Siniflandirmalar.Sayi())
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
			case "uyari_port":
				if !c.NextArg() {
					return cfg, c.ArgErr()
				}
				port, err := strconv.Atoi(c.Val())
				if err != nil || port < 1 || port > 65535 {
					return cfg, c.Errf("uyari_port 1-65535 arasi olmali: %q", c.Val())
				}
				cfg.uyariPort = port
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

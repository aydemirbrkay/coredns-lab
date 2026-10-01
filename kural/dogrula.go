package kural

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"time"

	"github.com/miekg/dns"
)

// Depo, profilin HAM JSON'unu tasir. Tipler (Profil vb.) DEGIL --
// redis paketinin bu tipleri TANIMASINI gerektirmemek icin (import
// dongusu onlemi, spec S9). *redis.Client bu arayuzu YAPISAL olarak
// (duck typing) karsilar.
type Depo interface {
	ProfilJSON(ctx context.Context) ([]byte, bool)
	ProfilJSONYaz(ctx context.Context, veri []byte) error
}

// profilGoruldu, Redis'te bir profilin (acilista, ProfilBekle'de ya da
// panel kaydinda) en az bir kez goruldugunu soyler. ProfilBekle'nin
// durma kosulu: gorulen profil gecersiz olsa bile beklemek anlamsiz,
// duzeltme panelden gelir.
var profilGoruldu atomic.Bool

// YuklePolitika, CoreDNS acilisinda (setup.go) cagrilir. Redis'e
// erisilemezse ya da hic profil yoksa BOS bir profil devreye girer --
// "hicbir sey engelli degil" varsayilan ilkesi (spec S1).
func YuklePolitika(ctx context.Context, dep Depo) error {
	ham, varMi := dep.ProfilJSON(ctx)
	if !varMi {
		Takas(&Profil{Ad: "varsayilan"})
		return nil
	}
	profilGoruldu.Store(true)
	pol, err := ayristirVeDogrula(ham)
	if err != nil {
		return fmt.Errorf("profil yuklenemedi: %w", err)
	}
	Takas(pol)
	return nil
}

// ProfilBekle, acilista Redis'te profil BULUNAMADIYSA arka planda aralik
// arayla yeniden bakar; ilk bulunan profili yukler ve durur. CoreDNS
// Redis'ten once acildiginda (Windows acilisinda servis sirasi) kayitli
// kurallar aksi halde panelden kaydedilene kadar hic uygulanmazdi --
// panel ise onlari Redis'ten okuyup etkinmis gibi gosteriyor. Panel
// kaydi once gelirse (profilGoruldu) hicbir sey yuklemeden durur.
func ProfilBekle(ctx context.Context, dep Depo, aralik time.Duration) {
	tik := time.NewTicker(aralik)
	defer tik.Stop()
	for {
		if profilGoruldu.Load() {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-tik.C:
		}
		ham, varMi := dep.ProfilJSON(ctx)
		if !varMi || profilGoruldu.Swap(true) {
			continue
		}
		pol, err := ayristirVeDogrula(ham)
		if err != nil {
			log.Errorf("profil yuklenemedi: %v -- kurallar UYGULANMIYOR, panelden duzeltilip kaydedilene kadar her sey izinli", err)
			return
		}
		Takas(pol)
		log.Infof("kayitli profil yuklendi (acilista Redis'te bulunamamisti)")
		return
	}
}

// ProfilKaydet, panelden gelen POST govdesini dogrular, basariliysa
// Redis'e yazar ve RAM'e atomik takas eder. Dogrulama basarisizsa NE
// Redis'e NE RAM'e hicbir sey yazilmaz (spec S12.2 "ya hepsi ya hicbiri").
func ProfilKaydet(ctx context.Context, dep Depo, ham []byte) error {
	pol, err := ayristirVeDogrula(ham)
	if err != nil {
		return err
	}

	// Yonlendirmeler FILTRELENMIS (ayristirVeDogrula icinde, spec S3.4)
	// -- Redis'e admin'in gonderdigi HAM govde degil, temizlenmis govde
	// yazilir.
	temizHam, err := json.Marshal(pol)
	if err != nil {
		return fmt.Errorf("profil serilestirilemedi: %w", err)
	}
	if err := dep.ProfilJSONYaz(ctx, temizHam); err != nil {
		return fmt.Errorf("redis'e yazilamadi: %w", err)
	}

	profilGoruldu.Store(true)
	Takas(pol)
	return nil
}

// ayristirVeDogrula, HAM JSON'u coker, derler ve spec S12.2'nin TAM
// listesini uygular. Basarili donerse pol TAMAMEN derlenmis ve
// Takas'a hazirdir.
func ayristirVeDogrula(ham []byte) (*Profil, error) {
	var p Profil
	if err := json.Unmarshal(ham, &p); err != nil {
		return nil, fmt.Errorf("profil JSON gecersiz: %w", err)
	}

	yonMap := map[int]*Yonlendirme{}
	for i := range p.Yonlendirmeler {
		y := &p.Yonlendirmeler[i]
		if strings.TrimSpace(y.Hedef) == "" {
			return nil, fmt.Errorf("yonlendirme %q: hedef bos olamaz", y.Ad)
		}
		y.IP = net.ParseIP(y.Hedef)
		if y.IP == nil {
			// NOT: dns.IsDomainName tel-format (wire format) uzunluk
			// kontrolu yapar, "gercek bir alan adina benziyor mu" kontrolu
			// DEGIL -- "kotu-cidr", "not a domain!!!" gibi cogu kisa
			// gorultu metni bile buradan GECER. Yalnizca cift-bos etiket
			// ("foo..bar") veya asiri uzun etiket gibi bicimsel bozukluklar
			// reddedilir.
			if _, gecerli := dns.IsDomainName(y.Hedef); !gecerli {
				return nil, fmt.Errorf("yonlendirme %q: %q ne gecerli IP ne gecerli alan adi", y.Ad, y.Hedef)
			}
		}
		yonMap[y.ID] = y
	}

	kullanilanHedefler := map[int]bool{}
	for i := range p.Kurallar {
		k := &p.Kurallar[i]
		if err := kuralDogrula(k, yonMap); err != nil {
			return nil, fmt.Errorf("kural %q: %w", k.Ad, err)
		}
		if k.Aksiyon == Yonlendir {
			kullanilanHedefler[k.HedefID] = true
		}
		if err := k.Kosul.Bagla(); err != nil {
			return nil, fmt.Errorf("kural %q kosulu: %w", k.Ad, err)
		}
		if err := k.Kosul.ulkeNotKontrol(false); err != nil {
			return nil, fmt.Errorf("kural %q kosulu: %w", k.Ad, err)
		}
		k.cevapGerekli = k.Kosul.CevapGerektirir()
	}

	// Kullanilmayan adresleri ele (spec S3.4): POST sirasinda hicbir
	// kuralin isaret etmedigi girdi Redis'e hic girmez.
	kalan := make([]Yonlendirme, 0, len(kullanilanHedefler))
	for _, y := range p.Yonlendirmeler {
		if kullanilanHedefler[y.ID] {
			kalan = append(kalan, y)
		}
	}
	p.Yonlendirmeler = kalan

	return &p, nil
}

func kuralDogrula(k *Kural, yonMap map[int]*Yonlendirme) error {
	if strings.TrimSpace(k.Ad) == "" {
		return fmt.Errorf("kural adi bos olamaz")
	}
	switch k.Aksiyon {
	case Allow:
	case Block:
		if k.BlockBicimi != "ZERO_IP" && k.BlockBicimi != "NXDOMAIN" {
			return fmt.Errorf("gecersiz block_bicimi: %q", k.BlockBicimi)
		}
	case Yonlendir:
		if _, varMi := yonMap[k.HedefID]; !varMi {
			return fmt.Errorf("hedef_id %d yonlendirmeler defterinde yok", k.HedefID)
		}
	default:
		return fmt.Errorf("gecersiz aksiyon: %q", k.Aksiyon)
	}
	return nil
}

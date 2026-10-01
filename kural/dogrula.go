package kural

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/miekg/dns"
)

// Depo, politikanin uc parcasinin (profil, gruplar, planlar) HAM JSON'unu
// tasir. Tipler (Profil vb.) DEGIL -- redis paketinin bu tipleri
// TANIMASINI gerektirmemek icin (import dongusu onlemi, spec S9).
// *redis.Client bu arayuzu YAPISAL olarak karsilar. Gruplar ve planlar
// birer JSON DIZISI olarak gidip gelir.
type Depo interface {
	ProfilJSON(ctx context.Context) ([]byte, bool)
	ProfilJSONYaz(ctx context.Context, veri []byte) error
	GruplarJSON(ctx context.Context) ([]byte, bool)
	GruplarJSONYaz(ctx context.Context, veri []byte) error
	PlanlarJSON(ctx context.Context) ([]byte, bool)
	PlanlarJSONYaz(ctx context.Context, veri []byte) error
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
	return politikayiYukle(ctx, dep, ham)
}

// politikayiYukle, kayitli profili Redis'teki gruplar ve planlarla
// BIRLIKTE derleyip takas eder; gecersizse eskisi kalir (spec S10).
func politikayiYukle(ctx context.Context, dep Depo, profilHam []byte) error {
	gruplarHam, _ := dep.GruplarJSON(ctx)
	planlarHam, _ := dep.PlanlarJSON(ctx)
	pol, _, _, err := derle(profilHam, gruplarHam, planlarHam)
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
		if err := politikayiYukle(ctx, dep, ham); err != nil {
			log.Errorf("%v -- kurallar UYGULANMIYOR, panelden duzeltilip kaydedilene kadar her sey izinli", err)
			return
		}
		log.Infof("kayitli profil yuklendi (acilista Redis'te bulunamamisti)")
		return
	}
}

// Parca, politikanin panelden AYRI AYRI kaydedilen uc parcasi.
type Parca int

const (
	ParcaProfil Parca = iota
	ParcaGruplar
	ParcaPlanlar
)

// kaydetKilit, kayitlari SIRALAR: iki eszamanli kayit (orn. grup silme +
// o gruba bakan kural ekleme) birbirinin ESKI halini okuyup birlikte
// gecersiz bir duruma yazmasin.
var kaydetKilit sync.Mutex

// ProfilKaydet, GruplarKaydet, PlanlarKaydet: panelin uc POST'u. Dogrulama
// basarisizsa NE Redis'e NE RAM'e hicbir sey yazilmaz (spec S12.2).
func ProfilKaydet(ctx context.Context, dep Depo, ham []byte) error {
	return kaydet(ctx, dep, ParcaProfil, ham)
}

func GruplarKaydet(ctx context.Context, dep Depo, ham []byte) error {
	return kaydet(ctx, dep, ParcaGruplar, ham)
}

func PlanlarKaydet(ctx context.Context, dep Depo, ham []byte) error {
	return kaydet(ctx, dep, ParcaPlanlar, ham)
}

// kaydet, degisen parcayi digerlerinin Redis'teki MEVCUT halleriyle
// BIRLIKTE derler (bir grup silinince ona bakan kural da yakalanir).
// Gecerliyse YALNIZCA degisen parca -- normallestirilmis haliyle --
// yazilir ve politika tek isaretcide takas edilir (spec S9.2).
func kaydet(ctx context.Context, dep Depo, parca Parca, ham []byte) error {
	kaydetKilit.Lock()
	defer kaydetKilit.Unlock()

	profilHam, _ := dep.ProfilJSON(ctx)
	gruplarHam, _ := dep.GruplarJSON(ctx)
	planlarHam, _ := dep.PlanlarJSON(ctx)
	switch parca {
	case ParcaProfil:
		profilHam = ham
	case ParcaGruplar:
		gruplarHam = ham
	case ParcaPlanlar:
		planlarHam = ham
	}

	pol, gruplar, planlar, err := derle(profilHam, gruplarHam, planlarHam)
	if err != nil {
		// Grup/plan kaydinda dusen hata KURALLARDAN geliyorsa (silinen
		// gruba bakan kural ya da eski panelin gecersiz kurali) kullanici
		// Gruplar/Zaman planlari sekmesinde; sorunun nerede oldugunu soyle.
		var ph *profilHatasi
		if parca != ParcaProfil && errors.As(err, &ph) {
			return fmt.Errorf("kayitli DNS sorgu kurallari bu degisiklikle derlenemiyor "+
				"(once 'DNS sorgu kurallari' sekmesinde duzeltin): %w", err)
		}
		return err
	}

	// Yonlendirmeler FILTRELENMIS, uyeler/adlar KIRPILMIS: Redis'e
	// admin'in gonderdigi HAM govde degil, temizlenmis govde yazilir.
	var veri []byte
	switch parca {
	case ParcaProfil:
		veri, err = json.Marshal(pol)
	case ParcaGruplar:
		veri, err = json.Marshal(gruplar)
	case ParcaPlanlar:
		veri, err = json.Marshal(planlar)
	}
	if err != nil {
		return fmt.Errorf("serilestirilemedi: %w", err)
	}
	switch parca {
	case ParcaProfil:
		err = dep.ProfilJSONYaz(ctx, veri)
	case ParcaGruplar:
		err = dep.GruplarJSONYaz(ctx, veri)
	case ParcaPlanlar:
		err = dep.PlanlarJSONYaz(ctx, veri)
	}
	if err != nil {
		return fmt.Errorf("redis'e yazilamadi: %w", err)
	}

	if parca == ParcaProfil {
		profilGoruldu.Store(true)
	}
	Takas(pol)
	return nil
}

// derle, uc parcayi BIRLIKTE derler: once gruplar ve planlar, sonra
// profilin agaci onlara baglanir. Bos parca bos sayilir. Herhangi biri
// gecersizse ya da profil olmayan bir grup/plana bakiyorsa HATA (S10).
func derle(profilHam, gruplarHam, planlarHam []byte) (*Profil, []Grup, []ZamanPlani, error) {
	gruplarListe := []Grup{}
	if len(gruplarHam) > 0 {
		if err := json.Unmarshal(gruplarHam, &gruplarListe); err != nil {
			return nil, nil, nil, fmt.Errorf("gruplar JSON gecersiz: %w", err)
		}
	}
	if gruplarListe == nil {
		gruplarListe = []Grup{}
	}
	gruplar, err := gruplariDerle(gruplarListe)
	if err != nil {
		return nil, nil, nil, err
	}

	planlarListe := []ZamanPlani{}
	if len(planlarHam) > 0 {
		if err := json.Unmarshal(planlarHam, &planlarListe); err != nil {
			return nil, nil, nil, fmt.Errorf("planlar JSON gecersiz: %w", err)
		}
	}
	if planlarListe == nil {
		planlarListe = []ZamanPlani{}
	}
	planlar, err := planlariDerle(planlarListe)
	if err != nil {
		return nil, nil, nil, err
	}

	if len(profilHam) == 0 {
		profilHam = []byte(`{"ad":"varsayilan","yonlendirmeler":[],"kurallar":[]}`)
	}
	pol, err := profiliDerle(profilHam, gruplar, planlar)
	if err != nil {
		return nil, nil, nil, &profilHatasi{err}
	}
	return pol, gruplarListe, planlarListe, nil
}

// profilHatasi, derle'de PROFIL asamasinda dusen hata; mesaji aynen
// tasir. kaydet bunu grup/plan kaydinda baglamlandirmak icin ayirt eder.
type profilHatasi struct{ err error }

func (h *profilHatasi) Error() string { return h.err.Error() }
func (h *profilHatasi) Unwrap() error { return h.err }

// ayristirVeDogrula, profili grup/plan tablosu OLMADAN derler (grup/zaman
// yapragi varsa hata). Yalnizca profil-icin testler kullanir.
func ayristirVeDogrula(ham []byte) (*Profil, error) {
	return profiliDerle(ham, nil, nil)
}

// profiliDerle, HAM profil JSON'unu coker, verilen grup/plan tablolarina
// baglayarak derler ve spec S12.2'nin TAM listesini uygular. Basarili
// donerse pol TAMAMEN derlenmis ve Takas'a hazirdir.
func profiliDerle(ham []byte, gruplar map[int]*Grup, planlar map[int]*ZamanPlani) (*Profil, error) {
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
		if err := k.Kosul.baglaIle(gruplar, planlar); err != nil {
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

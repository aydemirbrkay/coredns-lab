package kural

import (
	"bytes"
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
//
// Okuma metotlari UC deger doner: (veri, varMi, err). err != nil SADECE
// Redis'e erisilemediginde/zaman asiminda olusur -- "anahtar hic
// yazilmamis" (varMi=false, err=nil) ile "Redis'e simdi erisilemiyor"
// (err!=nil) KARISTIRILMAMALI (inceleme bulgusu: ikisi ayni (nil,false)
// ile donunce grup/plan kaydi gecici bir Redis hatasinda BOS profili
// kalici olarak yaziyordu). Uygulama redis.Client: redis.Nil ->
// (nil,false,nil); baska her hata -> err.
type Depo interface {
	ProfilJSON(ctx context.Context) ([]byte, bool, error)
	ProfilJSONYaz(ctx context.Context, veri []byte) error
	GruplarJSON(ctx context.Context) ([]byte, bool, error)
	GruplarJSONYaz(ctx context.Context, veri []byte) error
	PlanlarJSON(ctx context.Context) ([]byte, bool, error)
	PlanlarJSONYaz(ctx context.Context, veri []byte) error
}

// ErrDepoOkunamadi, kaydet'in VEYA politikayiYukle'nin profil/gruplar/
// planlar UCUNDEN birini OKUYAMADIGINDA (Redis hatasi ya da zaman asimi)
// dondurdugu sentinel hata -- kullanicinin govdesiyle ilgisi yok, gecici
// bir ortam sorunu. webpanel bunu 503'e cevirir (Gorev 7); ProfilBekle
// bunu GECICI sayip denemeye devam eder (final inceleme bulgusu --
// eskiden politikayiYukle'nin TUM hatalari bu sentinel'e SARILMIYORDU,
// bu da ProfilBekle'nin "Redis gecici erisilemez" ile "profil gecersiz"
// durumlarini AYIRT EDEMEMESINE yol aciyordu); burada sadece tanimlanir.
var ErrDepoOkunamadi = errors.New("depo okunamadi, az sonra tekrar deneyin")

// ErrDepoYazilamadi, kaydet'in dogrulanmis govdeyi Redis'e YAZARKEN
// (HSet/pipeline) karsilastigi hata icin sentinel -- ErrDepoOkunamadi
// ile AYNI nedenle (gecici altyapi sorunu, kullanicinin girdisiyle
// ilgisi yok) webpanel bunu da 503'e cevirir (Gorev 7).
var ErrDepoYazilamadi = errors.New("depo yazilamadi, az sonra tekrar deneyin")

// profilGoruldu, Redis'te bir profilin (acilista, ProfilBekle'de ya da
// panel kaydinda) en az bir kez goruldugunu soyler. ProfilBekle'nin
// durma kosulu: gorulen profil gecersiz olsa bile beklemek anlamsiz,
// duzeltme panelden gelir.
var profilGoruldu atomic.Bool

// YuklePolitika, CoreDNS acilisinda (setup.go) cagrilir. Redis'e
// erisilemezse ya da hic profil yoksa BOS bir profil devreye girer --
// "hicbir sey engelli degil" varsayilan ilkesi (spec S1). Redis'e
// GECICI olarak erisilemezse (inceleme bulgusu Ö1/1a-2/1c-1/2a-1) ESKI
// politika varsa ONA DOKUNULMAZ -- boylece ayni sureçte ikinci bir
// sunucu blogunun setup'i, birincinin zaten yukledigi politikayi bos
// profille ezemez (bulgu 1c-5).
func YuklePolitika(ctx context.Context, dep Depo) error {
	_, err := politikayiYukle(ctx, dep)
	return err
}

// politikayiYukle, Redis'teki profili, gruplari ve planlari BIRLIKTE
// okuyup derler ve basariliysa TEK SEFERDE takas eder. Okuma hatasinda
// (err!=nil) Takas HIC CAGRILMAZ -- mevcut politika oldugu gibi kalir.
// Profil hic yoksa (varMi=false, err=nil) bos varsayilan profille
// takas edilir (spec S1) ve (false,nil) donulur: cagiran (ProfilBekle)
// bunu "henuz profil yok, beklemeye devam" olarak okur.
//
// kaydetKilit'i ALIR: okuma ile takas arasina baska bir kaydet() ya da
// politikayiYukle cagirisi GIREMEZ. Bu, ProfilBekle'nin ESKI bir
// profili okuyup panelin TAM O ARADA kaydettigi YENI profilin UZERINE
// yazmasini (bulgu 1a-4/1c-4) yapisal olarak onler: ikisi de ayni
// kilidi aldigi icin biri digerini TAMAMEN bekler, "once okuyan, sonra
// yazan kazanir" degil "once kilidi alan, TAMAMEN biten kazanir" olur.
func politikayiYukle(ctx context.Context, dep Depo) (varMi bool, err error) {
	kaydetKilit.Lock()
	defer kaydetKilit.Unlock()

	profilHam, varMi, err := dep.ProfilJSON(ctx)
	if err != nil {
		return false, fmt.Errorf("%w: profil okunamadi: %v", ErrDepoOkunamadi, err)
	}
	if varMi {
		profilGoruldu.Store(true)
	}

	gruplarHam, _, err := dep.GruplarJSON(ctx)
	if err != nil {
		return varMi, fmt.Errorf("%w: gruplar okunamadi: %v", ErrDepoOkunamadi, err)
	}
	planlarHam, _, err := dep.PlanlarJSON(ctx)
	if err != nil {
		return varMi, fmt.Errorf("%w: planlar okunamadi: %v", ErrDepoOkunamadi, err)
	}

	pol, _, _, err := derle(profilHam, gruplarHam, planlarHam)
	if err != nil {
		return varMi, fmt.Errorf("profil yuklenemedi: %w", err)
	}
	Takas(pol)
	return varMi, nil
}

// ProfilBekle, acilista Redis'te profil BULUNAMADIYSA arka planda aralik
// arayla yeniden bakar; ilk bulunan profili yukler ve durur. CoreDNS
// Redis'ten once acildiginda (Windows acilisinda servis sirasi) kayitli
// kurallar aksi halde panelden kaydedilene kadar hic uygulanmazdi --
// panel ise onlari Redis'ten okuyup etkinmis gibi gosteriyor. Panel
// kaydi once gelirse (profilGoruldu) hicbir sey yuklemeden durur.
//
// Redis'e GECICI erisilemezse (ErrDepoOkunamadi) PES ETMEZ, denemeye
// devam eder -- bu fonksiyonun VAROLUS nedeni tam olarak bu senaryo
// (Redis CoreDNS'ten SONRA ayaga kalkarsa), bu yuzden ilk birkac turda
// bu hatayi almak BEKLENEN bir durum. Sadece GERCEK bir yukleme hatasi
// (gecersiz profil JSON'u -- ErrDepoOkunamadi DEGIL) kalici olarak
// vazgecirir: boyle bir hata panelden elle duzeltilmeden kendiliginden
// gecmez (final inceleme bulgusu -- eskiden HER hata turu ayni sekilde
// ele alinip CoreDNS Redis'ten once acilirsa kurallar SONSUZA KADAR hic
// yuklenmiyordu).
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
		varMi, err := politikayiYukle(ctx, dep)
		if err != nil {
			if errors.Is(err, ErrDepoOkunamadi) {
				log.Warningf("%v -- yeniden denenecek", err)
				continue
			}
			log.Errorf("%v -- kurallar UYGULANMIYOR, panelden duzeltilip kaydedilene kadar her sey izinli", err)
			return
		}
		if varMi {
			log.Infof("kayitli profil yuklendi (acilista Redis'te bulunamamisti)")
			return
		}
		// varMi=false: profil hala yok, bir sonraki tikte tekrar bak.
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
	// Bos govde ya da literal "null" (Content-Type json olsa bile)
	// ESKIDEN sessizce "bos profil/liste" sayilip basariyla yaziliyordu
	// -- profil icin bu, Profil.Kurallar'in Go nil sliceına, dolayisiyla
	// bir sonraki GET'te "kurallar":null'a yol aciyordu (bulgu 3a, API
	// sozlesmesindeki "[]" garantisiyle celisiyordu). Silme ARTIK acik
	// bir "[]" ya da {"kurallar":[]} gonderimiyle yapilmali.
	if bosGovdeMi(ham) {
		return fmt.Errorf(`bos govde: silmek icin acik bir "[]" (gruplar/planlar) ` +
			`ya da {"kurallar":[]} (profil) gonderin`)
	}

	kaydetKilit.Lock()
	defer kaydetKilit.Unlock()

	// Ucunden biri OKUNAMAZSA (Redis hatasi/zaman asimi) burada DURULUR:
	// ne yazilir ne takas edilir. Eskiden bu hata "anahtar yok" ile ayni
	// sayilip BOS profil derlenip Redis'e YAZILIYORDU -- gecici bir
	// baglanti sorununda kullanilan bir grup/plan sessizce silinebiliyor,
	// kurallar RAM'de kapanip yeniden acilista hic yuklenemiyordu
	// (bulgu Ö1/1a-2/1c-1/2a-1).
	profilHam, _, err := dep.ProfilJSON(ctx)
	if err != nil {
		return fmt.Errorf("%w: profil okunamadi: %v", ErrDepoOkunamadi, err)
	}
	gruplarHam, _, err := dep.GruplarJSON(ctx)
	if err != nil {
		return fmt.Errorf("%w: gruplar okunamadi: %v", ErrDepoOkunamadi, err)
	}
	planlarHam, _, err := dep.PlanlarJSON(ctx)
	if err != nil {
		return fmt.Errorf("%w: planlar okunamadi: %v", ErrDepoOkunamadi, err)
	}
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
		return fmt.Errorf("%w: redis'e yazilamadi: %v", ErrDepoYazilamadi, err)
	}

	if parca == ParcaProfil {
		profilGoruldu.Store(true)
	}
	Takas(pol)
	return nil
}

// bosGovdeMi, ham POST govdesinin (bosluktan kirpilince) bos ya da
// literal JSON "null" olup olmadigini soyler.
func bosGovdeMi(ham []byte) bool {
	t := bytes.TrimSpace(ham)
	return len(t) == 0 || string(t) == "null"
}

// Dogrula, verilen uc ham JSON parcasinin BIRLIKTE derlenip
// derlenemeyecegini soyler -- hicbir sey YAZMAZ, hicbir sey TAKAS
// ETMEZ. tools/redis-profil-dogrula gibi SALT-OKUNUR tanilama
// araclarinin kullanmasi icin (final inceleme bulgusu Önemli#3):
// bu motorun dogrulama kurallari zamanla SIKILASTIRILDIGINDA (orn.
// sifir uyeli grup, bos olmayan ama taninmayan alan iceren kosul),
// Redis'teki ESKI bir profil/grup/plan artik derlenemeyebilir --
// boyle bir durumda kaydet() uc parcayi BIRLIKTE derledigi icin
// (spec S9.2, capraz referans dogrulamasi) TEK bir parcayi duzeltmeye
// calismak bile STOK'taki digerleri BOZUKSA basarisiz olabilir. Bu
// fonksiyon, panelden HICBIR SEY degistirmeden "Redis'teki hangi parca
// bozuk?" sorusunu yanitlamaya yarar.
func Dogrula(profilHam, gruplarHam, planlarHam []byte) error {
	_, _, _, err := derle(profilHam, gruplarHam, planlarHam)
	return err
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
		// Hedef KIRPILIR ve KALICI olarak geri yazilir -- aksi halde
		// " 10.0.0.1" gibi kirpilmamis bir deger ne IP ne gecerli bir
		// alan adi sayilip bozuk bir CNAME uretiyordu (bulgu 1a-9).
		y.Hedef = strings.TrimSpace(y.Hedef)
		if y.Hedef == "" {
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
		} else if y.IP.IsUnspecified() || y.IP.IsLoopback() {
			// 0.0.0.0/::  ve  127.0.0.0/8/::1: bunlar "engelleme" demek,
			// "yonlendirme" degil -- kullaniciyi yanlis aksiyona yonlendirir
			// (bulgu 3c).
			return nil, fmt.Errorf(`yonlendirme %q: %s hedefi kullanilamaz; `+
				`engellemek icin "block" aksiyonunu kullanin`, y.Ad, y.Hedef)
		}
		if _, tekrar := yonMap[y.ID]; tekrar {
			return nil, fmt.Errorf("yonlendirme id %d iki kez kullanilmis", y.ID)
		}
		yonMap[y.ID] = y
	}

	kullanilanHedefler := map[int]bool{}
	kuralIDGorulen := map[int]bool{}
	for i := range p.Kurallar {
		k := &p.Kurallar[i]
		if kuralIDGorulen[k.ID] {
			return nil, fmt.Errorf("kural id %d iki kez kullanilmis", k.ID)
		}
		kuralIDGorulen[k.ID] = true
		if err := kuralDogrula(k, yonMap); err != nil {
			return nil, fmt.Errorf("kural %q: %w", k.Ad, err)
		}
		if k.Aksiyon == Yonlendir {
			kullanilanHedefler[k.HedefID] = true
		}
		if err := k.Kosul.baglaIle(gruplar, planlar, true); err != nil {
			return nil, fmt.Errorf("kural %q kosulu: %w", k.Ad, err)
		}
		if err := k.Kosul.ulkeNotKontrol(false); err != nil {
			return nil, fmt.Errorf("kural %q kosulu: %w", k.Ad, err)
		}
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

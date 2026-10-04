package kural

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// esZamanliDepo, sahteDepo'nun kilitli hali: ProfilBekle arka planda
// okurken test ayni anda profili "Redis'e" koyuyor.
type esZamanliDepo struct {
	mu    sync.Mutex
	govde []byte
	varMi bool
	// okuHatasi doluysa ProfilJSON bunu doner (nil,false yerine) --
	// "Redis'e GECICI erisilemiyor" simulasyonu; "henuz profil yok"
	// (varMi=false, err=nil) ile KARISTIRILMAMALI (bulgu: final inceleme).
	okuHatasi error

	gruplar, planlar []byte

	// kanca, dolu ise ProfilJSON'un ILK cagrisinda, s.mu BIRAKILDIKTAN
	// SONRA calisir ve TEK SEFERLIK tuketilir -- s.mu'nun KENDISI
	// yanlislikla bir serilestirme kaynagi OLMASIN diye (esZamanliDepo'nun
	// kendi kilidi, test edilen seyi MASKELEMEMELI). Gercek serilestirme
	// SADECE paket seviyesindeki kaydetKilit'ten gelmeli: politikayiYukle
	// onu okuma+Takas boyunca tutarsa, kanca icinde baska bir goroutine'in
	// baslattigi kaydet() cagirisi o TAMAMEN bitene kadar bekler (bkz.
	// TestProfilBekleKayitlaYarismaz).
	kanca func()
}

func (s *esZamanliDepo) ProfilJSON(ctx context.Context) ([]byte, bool, error) {
	s.mu.Lock()
	govde, varMi, hata := s.govde, s.varMi, s.okuHatasi
	var k func()
	if s.kanca != nil {
		k = s.kanca
		s.kanca = nil
	}
	s.mu.Unlock()
	if k != nil {
		k()
	}
	if hata != nil {
		return nil, false, hata
	}
	return govde, varMi, nil
}
func (s *esZamanliDepo) ProfilJSONYaz(ctx context.Context, veri []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.govde, s.varMi = veri, true
	return nil
}
func (s *esZamanliDepo) GruplarJSON(context.Context) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gruplar, s.gruplar != nil, nil
}
func (s *esZamanliDepo) GruplarJSONYaz(_ context.Context, veri []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gruplar = veri
	return nil
}
func (s *esZamanliDepo) PlanlarJSON(context.Context) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.planlar, s.planlar != nil, nil
}
func (s *esZamanliDepo) PlanlarJSONYaz(_ context.Context, veri []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.planlar = veri
	return nil
}

func (s *esZamanliDepo) koy(govde []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.govde, s.varMi = govde, true
}

// CoreDNS Redis'ten ONCE acilirsa (Windows acilisinda servis sirasi)
// YuklePolitika bos profile duser. Redis gelince kayitli profil
// kendiliginden devreye girmeli -- panel kurallari Redis'ten okuyup
// gosteriyor, kullanici onlari etkin saniyor.
func TestProfilBekleRedisSonradanGelinceProfiliYukler(t *testing.T) {
	depo := &esZamanliDepo{}
	profilGoruldu.Store(false)
	if err := YuklePolitika(context.Background(), depo); err != nil {
		t.Fatalf("YuklePolitika: %v", err)
	}
	if profilGoruldu.Load() {
		t.Fatal("profil yokken profilGoruldu false kalmali")
	}

	ctx, iptal := context.WithTimeout(context.Background(), 2*time.Second)
	defer iptal()
	bitti := make(chan struct{})
	go func() { ProfilBekle(ctx, depo, 5*time.Millisecond); close(bitti) }()

	depo.koy(gecerliProfilJSON())

	select {
	case <-bitti:
	case <-ctx.Done():
		t.Fatal("ProfilBekle, profil Redis'e gelince durmaliydi")
	}
	if len(Aktif().Kurallar) != 3 {
		t.Fatalf("Redis'e sonradan gelen profil yuklenmeliydi; kural sayisi: %d", len(Aktif().Kurallar))
	}
}

// Panelden kayit once gelirse ProfilBekle hicbir sey yuklemeden durur.
func TestProfilBeklePanelKaydiGelinceDurur(t *testing.T) {
	depo := &esZamanliDepo{}
	profilGoruldu.Store(false)
	if err := ProfilKaydet(context.Background(), depo, gecerliProfilJSON()); err != nil {
		t.Fatalf("ProfilKaydet: %v", err)
	}

	ctx, iptal := context.WithTimeout(context.Background(), 2*time.Second)
	defer iptal()
	bitti := make(chan struct{})
	go func() { ProfilBekle(ctx, depo, 5*time.Millisecond); close(bitti) }()

	select {
	case <-bitti:
	case <-ctx.Done():
		t.Fatal("panel kaydindan sonra ProfilBekle hemen durmaliydi")
	}
}

// ProfilBekle, Redis'teki ESKI profili okurken (kaydetKilit zaten
// elinde) panel TAM O ARADA YENI bir profili kaydetmeye calisirsa, panel
// kaydi kaydetKilit'i almak icin ProfilBekle'nin TAMAMEN bitmesini
// bekler -- ikisi de ayni kilidi kullandigi icin "once okuyan, sonra
// yazan kazanir" degil, kilidi alma SIRASI ne olursa olsun SONUNCU
// biten kazanir. Boylece ProfilBekle'nin elindeki ESKI veri, panelin
// YENI kaydinin UZERINE asla yazilmaz (bulgu 1a-4/1c-4).
func TestProfilBekleKayitlaYarismaz(t *testing.T) {
	eskiProfil := []byte(`{"ad":"eski","yonlendirmeler":[],"kurallar":[]}`)
	yeniProfil := []byte(`{"ad":"yeni","yonlendirmeler":[],"kurallar":[]}`)

	depo := &esZamanliDepo{govde: eskiProfil, varMi: true}
	profilGoruldu.Store(false)
	t.Cleanup(func() { Takas(nil); profilGoruldu.Store(false) })

	var panelBaslatildi, panelBitti sync.WaitGroup
	panelBaslatildi.Add(1)
	panelBitti.Add(1)
	depo.kanca = func() {
		go func() {
			defer panelBitti.Done()
			panelBaslatildi.Done()
			if err := ProfilKaydet(context.Background(), depo, yeniProfil); err != nil {
				t.Errorf("ProfilKaydet: %v", err)
			}
		}()
		panelBaslatildi.Wait()
		// Goroutine'in kaydetKilit.Lock() cagrisina FIILEN ulasip
		// bloke olmasini garanti etmek icin kucuk bir pay -- aksi
		// halde panel kaydi, ProfilBekle kilidi birakmadan ONCE hic
		// baslamamis olabilir ve test hicbir sey kanitlamaz.
		time.Sleep(20 * time.Millisecond)
	}

	ctx, iptal := context.WithTimeout(context.Background(), 3*time.Second)
	defer iptal()
	bitti := make(chan struct{})
	go func() { ProfilBekle(ctx, depo, 5*time.Millisecond); close(bitti) }()

	select {
	case <-bitti:
	case <-ctx.Done():
		t.Fatal("ProfilBekle zaman asimina ugradi")
	}
	panelBitti.Wait()

	if Aktif() == nil || Aktif().Ad != "yeni" {
		t.Fatalf("ProfilBekle'nin ESKI okumasi panelin YENI kaydinin uzerine yazmamaliydi; Aktif() = %+v", Aktif())
	}
}

// Redis'e GECICI erisilemiyorsa (baglanti/zaman asimi -- ErrDepoOkunamadi)
// ProfilBekle TEK turda VAZGECMEMELI: bu fonksiyonun VAROLUS nedeni tam
// olarak "Redis CoreDNS'ten sonra ayaga kalkarsa" senaryosu, ve bu
// senaryoda ilk birkac turda hata almak NORMAL. Eskiden (final inceleme
// bulgusu) HERHANGI bir hata (gecici VEYA kalici) ayni sekilde ele alinip
// fonksiyon KALICI OLARAK donuyordu -- yani CoreDNS Redis'ten once
// acilirsa kurallar asla yuklenmiyordu.
func TestProfilBekleGeciciHatadaTekrarDener(t *testing.T) {
	depo := &esZamanliDepo{okuHatasi: errors.New("redis'e baglanti yok")}
	profilGoruldu.Store(false)
	t.Cleanup(func() { Takas(nil); profilGoruldu.Store(false) })

	ctx, iptal := context.WithTimeout(context.Background(), 2*time.Second)
	defer iptal()
	bitti := make(chan struct{})
	go func() { ProfilBekle(ctx, depo, 5*time.Millisecond); close(bitti) }()

	// Birkac tur gecici hata alsin, SONRA Redis "gelsin" (hata kalkar,
	// gecerli profil belirir).
	time.Sleep(30 * time.Millisecond)
	depo.mu.Lock()
	depo.okuHatasi = nil
	depo.govde, depo.varMi = gecerliProfilJSON(), true
	depo.mu.Unlock()

	select {
	case <-bitti:
	case <-ctx.Done():
		t.Fatal("ProfilBekle, gecici hatalardan SONRA Redis gelince durmaliydi, zaman asimina ugradi")
	}
	if Aktif() == nil || len(Aktif().Kurallar) != 3 {
		t.Fatalf("gecici hatalardan sonra gelen profil yuklenmeliydi; Aktif() = %+v", Aktif())
	}
}

// Buna karsilik GECERSIZ bir profil (derleme/dogrulama hatasi --
// ErrDepoOkunamadi DEGIL) ProfilBekle'yi SONSUZA KADAR denemeye
// itmemeli: boyle bir hata panelden elle duzeltilmeden kendiliginden
// gecmez, "yukleme aninda gurultulu" ilkesi (spec S10) burada da gecerli.
func TestProfilBekleGecersizProfildeVazgecer(t *testing.T) {
	depo := &esZamanliDepo{
		govde: []byte(`{"ad":"x","yonlendirmeler":[],"kurallar":[{"id":1,"ad":"k","aksiyon":"GECERSIZ","kosul":{"combinator":"and","rules":[]}}]}`),
		varMi: true,
	}
	profilGoruldu.Store(false)
	t.Cleanup(func() { Takas(nil); profilGoruldu.Store(false) })

	ctx, iptal := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer iptal()
	bitti := make(chan struct{})
	go func() { ProfilBekle(ctx, depo, 5*time.Millisecond); close(bitti) }()

	select {
	case <-bitti:
		// basarili: gecersiz profilde VAZGECTI, zaman asimina UGRAMADAN durdu.
	case <-ctx.Done():
		t.Fatal("ProfilBekle gecersiz bir profilde SONSUZA KADAR denemeye devam etti")
	}
}

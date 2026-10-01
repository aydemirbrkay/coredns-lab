package kural

import (
	"context"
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

	gruplar, planlar []byte
}

func (s *esZamanliDepo) ProfilJSON(ctx context.Context) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.govde, s.varMi
}
func (s *esZamanliDepo) ProfilJSONYaz(ctx context.Context, veri []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.govde, s.varMi = veri, true
	return nil
}
func (s *esZamanliDepo) GruplarJSON(context.Context) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gruplar, s.gruplar != nil
}
func (s *esZamanliDepo) GruplarJSONYaz(_ context.Context, veri []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gruplar = veri
	return nil
}
func (s *esZamanliDepo) PlanlarJSON(context.Context) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.planlar, s.planlar != nil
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

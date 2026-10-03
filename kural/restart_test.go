package kural

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"

	"github.com/alicebob/miniredis/v2"

	"github.com/aydemirbrkay/coredns-lab/redis"
)

// vekil, istemci ile miniredis arasina giren bir TCP ARA KATMANI. kes()
// tum acik baglantilari aninda kapatir -- istemcinin gozunden "Redis
// yeniden basladi" (Windows'ta MaxRetries=-1 ve connCheck'in bos
// uygulamasi yuzunden havuzdaki ESKI baglanti uzerinden gidilen ILK
// komut hata verir, bkz. redis/redisdepo.go).
type vekil struct {
	ln    net.Listener
	mu    sync.Mutex
	conns []net.Conn
}

func yeniVekil(t *testing.T, hedef string) *vekil {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("vekil dinleyicisi acilamadi: %v", err)
	}
	v := &vekil{ln: ln}
	t.Cleanup(func() { ln.Close(); v.kes() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s, err := net.Dial("tcp", hedef)
			if err != nil {
				c.Close()
				continue
			}
			v.mu.Lock()
			v.conns = append(v.conns, c, s)
			v.mu.Unlock()
			go func() { io.Copy(s, c); s.Close() }()
			go func() { io.Copy(c, s); c.Close() }()
		}
	}()
	return v
}

func (v *vekil) adres() string { return v.ln.Addr().String() }

func (v *vekil) kes() {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, c := range v.conns {
		c.Close()
	}
	v.conns = nil
}

// Redis "yeniden basladiktan" sonra havuzdaki ilk komutun hata vermesi
// -- GERCEK bir Redis'e, GERCEK bir baglanti kesintisine karsi --
// kullanilan bir grubun korumasini ASLA atlatmamali. Eskiden bu hata
// "profil yok" sayilip BOS profil derlenip Redis'e YAZILIYORDU (bulgu
// 2a "restart sonrasi ilk komut"). Bu testte grup 1 TUM sure boyunca
// kullanimda kaliyor; dolayisiyla HANGI denemede olursa olsun basarili
// bir silme GORULMEMELI.
func TestRestartSonrasiIlkKomutKaydiBozmaz(t *testing.T) {
	mr := miniredis.RunT(t)
	v := yeniVekil(t, mr.Addr())
	istemci := redis.Yeni(v.adres())

	mr.HSet(redis.ProfilAnahtari, "varsayilan", grupluProfil)
	mr.HSet(redis.GruplarAnahtari, "1", `{"id":1,"ad":"misafir","uyeler":["10.38.0.0/24"]}`)

	// Baglanti sorunsuzken: kullanilan grup normalde silinemez (mevcut
	// koruma, bu testin konusu degil -- sadece baslangic durumu).
	if err := GruplarKaydet(context.Background(), istemci, []byte(`[]`)); err == nil {
		t.Fatal("kullanilan grup, baglanti sorunsuzken de silinmemeliydi")
	}

	v.kes() // "Redis yeniden basladi": havuzdaki eski baglantilar artik olu.

	gorulduHata := false
	for i := 0; i < 10; i++ {
		err := GruplarKaydet(context.Background(), istemci, []byte(`[]`))
		if err != nil {
			gorulduHata = true
			continue
		}
		t.Fatalf("deneme %d: kullanilan grup silinmemeliydi ama GruplarKaydet basarili dondu "+
			"(koruma atlanmis olabilir)", i)
	}
	if !gorulduHata {
		t.Skip("bu calistirmada baglanti kesintisi hicbir komutu etkilemedi (ortam bagimli); " +
			"regresyon yolu tetiklenemedi")
	}

	if hala := mr.HGet(redis.GruplarAnahtari, "1"); hala == "" {
		t.Fatal("kullanilan grup, baglanti hatasi sirasinda Redis'ten SILINMIS olmamaliydi")
	}
}

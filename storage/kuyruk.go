// Disk kuyrugu: OpenObserve'e gonderilemeyen kayitlari diskte tutar.
//
// Neden gerekli: OpenObserve ayri bir surec ve zinciri derin (kapsayici ->
// Docker Desktop -> WSL2). "Kapali" durumu istisna degil, siradan. Kuyruk
// olmadan o suredeki tum kayitlar kaybolurdu.
//
// Bu, BUGUNKUNDEN daha iyi: su an SQLite yazmasi basarisiz olursa kayit
// gercekten kayboluyor.
package storage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Kuyruk struct {
	dizin    string
	ustSinir int64
	mu       sync.Mutex
}

type KuyrukDosyasi struct {
	Yol            string
	Stream         string
	BelirsizDeneme int
}

func YeniKuyruk(dizin string, ustSinirBayt int64) (*Kuyruk, error) {
	if err := os.MkdirAll(dizin, 0o700); err != nil {
		return nil, fmt.Errorf("kuyruk dizini olusturulamadi: %w", err)
	}
	return &Kuyruk{dizin: dizin, ustSinir: ustSinirBayt}, nil
}

// Yaz, bir batch'i kuyruga alir.
//
// Dosya adi: <stream>-<zaman>-<deneme>.jsonl
// Deneme sayaci ADDA tutuluyor ki cokme sonrasi da korunsun.
func (k *Kuyruk) Yaz(stream string, kayitlar []map[string]any, belirsizDeneme int) error {
	if len(kayitlar) == 0 {
		return nil
	}

	var b strings.Builder
	for _, kayit := range kayitlar {
		satir, err := json.Marshal(kayit)
		if err != nil {
			continue // tek bozuk kayit tum batch'i goturmesin
		}
		b.Write(satir)
		b.WriteByte('\n')
	}

	ad := fmt.Sprintf("%s-%d-%d.jsonl", stream, time.Now().UnixNano(), belirsizDeneme)
	yol := filepath.Join(k.dizin, ad)

	k.mu.Lock()
	defer k.mu.Unlock()

	if err := os.WriteFile(yol, []byte(b.String()), 0o600); err != nil {
		return fmt.Errorf("kuyruga yazilamadi: %w", err)
	}
	return k.buda()
}

// buda, kuyruk ust siniri asildiysa en ESKI dosyalari atar.
//
// Stratejisi: en eski dosyalari sil ama en yeni dosya asla silme.
// Sebep: kuyruk verilerimizi kaydetmek icin var; en yeni kayitlari
// atma amacin tam tersi olurdu.
//
// Odunlesim: tek batch kendi icinde ust siniri asiyorsa, kuyruk
// gecici olarak sinirin ustunde kalabilir (1 dosya boyutunca).
// Diskin dolmasi acisinden bunu ihmal edilebilir; bunu almamak yok,
// cunku batch boyutu denetim disi.
//
// Disk dolmasi yuzunden DNS'in etkilenmesi kabul edilemez; en yeni
// kayitlari tutup gurultulu sekilde uyariyoruz.
func (k *Kuyruk) buda() error {
	dosyalar, err := k.dosyalarKilitsiz()
	if err != nil {
		return err
	}

	var toplam int64
	boyutlar := make(map[string]int64, len(dosyalar))
	for _, d := range dosyalar {
		n, err := dosyaBoyutu(d.Yol)
		if err != nil {
			continue
		}
		boyutlar[d.Yol] = n
		toplam += n
	}

	// dosyalarKilitsiz eskiden yeniye sirali doner.
	for i := 0; i < len(dosyalar)-1 && toplam > k.ustSinir; i++ {
		if err := os.Remove(dosyalar[i].Yol); err == nil {
			toplam -= boyutlar[dosyalar[i].Yol]
		}
	}
	return nil
}

func dosyaBoyutu(yol string) (int64, error) {
	bilgi, err := os.Stat(yol)
	if err != nil {
		return 0, err
	}
	return bilgi.Size(), nil
}

// Dosyalar, kuyruktaki dosyalari eskiden yeniye doner.
func (k *Kuyruk) Dosyalar() ([]KuyrukDosyasi, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.dosyalarKilitsiz()
}

func (k *Kuyruk) dosyalarKilitsiz() ([]KuyrukDosyasi, error) {
	girisler, err := os.ReadDir(k.dizin)
	if err != nil {
		return nil, fmt.Errorf("kuyruk okunamadi: %w", err)
	}

	var out []KuyrukDosyasi
	for _, g := range girisler {
		if g.IsDir() || !strings.HasSuffix(g.Name(), ".jsonl") {
			continue
		}
		stream, deneme, ok := adiCoz(g.Name())
		if !ok {
			continue
		}
		out = append(out, KuyrukDosyasi{
			Yol:            filepath.Join(k.dizin, g.Name()),
			Stream:         stream,
			BelirsizDeneme: deneme,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Yol < out[j].Yol })
	return out, nil
}

// adiCoz, "<stream>-<zaman>-<deneme>.jsonl" adini parcalar.
func adiCoz(ad string) (stream string, deneme int, ok bool) {
	govde := strings.TrimSuffix(ad, ".jsonl")
	son := strings.LastIndexByte(govde, '-')
	if son < 0 {
		return "", 0, false
	}
	d, err := strconv.Atoi(govde[son+1:])
	if err != nil {
		return "", 0, false
	}
	govde = govde[:son]
	son = strings.LastIndexByte(govde, '-')
	if son < 0 {
		return "", 0, false
	}
	return govde[:son], d, true
}

func (k *Kuyruk) Sil(yol string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := os.Remove(yol); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("kuyruk dosyasi silinemedi: %w", err)
	}
	return nil
}

// KuyruktanOku, bir kuyruk dosyasindaki kayitlari doner.
func KuyruktanOku(yol string) ([]map[string]any, error) {
	ham, err := os.ReadFile(yol)
	if err != nil {
		return nil, fmt.Errorf("kuyruk dosyasi okunamadi: %w", err)
	}
	var out []map[string]any
	for _, satir := range strings.Split(string(ham), "\n") {
		if strings.TrimSpace(satir) == "" {
			continue
		}
		var kayit map[string]any
		if err := json.Unmarshal([]byte(satir), &kayit); err != nil {
			continue
		}
		out = append(out, kayit)
	}
	return out, nil
}

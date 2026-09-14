package lmdbdepo

import (
	"errors"
	"fmt"

	"github.com/PowerDNS/lmdb-go/lmdb"
)

// txnHavuzu, SABIT boyutlu bir okuma-transaction havuzudur.
//
// NEDEN VAR (olculdu, tasarim belgesi 2.3): gercekci CoreDNS deseninde
// -- her sorgu kendi goroutine'inde -- sorgu basina env.View() cagirmak
// 128.825 sorgu/sn veriyor. Havuzla ayni is 743.655 sorgu/sn.
// 5,8 KAT fark. Sebep: LMDB her okuma transaction'i icin paylasilan
// okuyucu tablosundan kilitli bir yuva aliyor ve bu alim cekirdekler
// arasinda cekisiyor. Reset/Renew ciftiyle yuva BIR KEZ alinip tekrar
// tekrar kullaniliyor.
//
// Yani bu havuz bir optimizasyon DEGIL, 100k QPS hedefinin sartidir.
//
// NEDEN sync.Pool DEGIL (olcum sirasinda bulundu): sync.Pool ogelerini
// GC sirasinda SESSIZCE atar. Atilan bir lmdb.Txn Abort EDILMEMIS olur;
// lmdb-go finalizer'i "aborting unreachable transaction" diye uyarir ve
// o sure boyunca okuyucu yuvasi TUTULU kalir. MaxReaders sinirlidir --
// yeterince sizinti "readers full" hatasina ve SERVIS KESINTISINE
// goturur. Ilk olcum denemesinde cikti tam olarak bu uyarilarla doldu.
//
// Sabit kanal: transaction'lar bir kez acilir, env'in omru boyunca
// yasar, GC'ye hic takilmaz.
type txnHavuzu struct {
	ch chan *lmdb.Txn
}

// ErrHavuzKapali, kapatilmis bir havuzdan transaction istenirse doner.
var ErrHavuzKapali = errors.New("lmdbdepo: okuma havuzu kapali")

func yeniTxnHavuzu(env *lmdb.Env, boyut int) (*txnHavuzu, error) {
	if boyut < 1 {
		boyut = 1
	}
	h := &txnHavuzu{ch: make(chan *lmdb.Txn, boyut)}
	for i := 0; i < boyut; i++ {
		txn, err := env.BeginTxn(nil, lmdb.Readonly)
		if err != nil {
			h.Kapat() // o ana kadar acilanlari birak
			return nil, fmt.Errorf("okuma transaction'i acilamadi (%d/%d): %w", i+1, boyut, err)
		}
		// RawRead: Get, mmap'e DOGRUDAN bakan bir dilim dondurur --
		// kopya yok, ayirma yok. Donen dilimler yalnizca transaction
		// icinde gecerlidir.
		txn.RawRead = true
		// Reset: yuvayi birak ama transaction yapisini koru. Renew ile
		// yeniden kullanilacak.
		txn.Reset()
		h.ch <- txn
	}
	return h, nil
}

// Kullan, havuzdan bir transaction alip Renew/Reset ciftini yoneterek
// is'i calistirir. Cagiran transaction omrunu bilmek zorunda degil.
//
// Havuz bossa BEKLER -- bu kasitli bir geri basinc (backpressure):
// es zamanli okuma sayisi havuz boyutuyla sinirli kalir ve okuyucu
// tablosu asla tasmaz.
func (h *txnHavuzu) Kullan(is func(txn *lmdb.Txn) error) error {
	txn, acik := <-h.ch
	if !acik {
		return ErrHavuzKapali
	}
	if err := txn.Renew(); err != nil {
		// Renew basarisizsa transaction kullanilamaz durumda; havuza
		// geri koymak sonraki cagiranlari da bozardi. Yerine yenisini
		// koymak yerine havuzu bir eksik birakiyoruz -- havuz boyutu
		// GOMAXPROCS*4 oldugu icin bu tolere edilebilir, ve hata
		// cagirana bildiriliyor.
		txn.Abort()
		return fmt.Errorf("lmdbdepo: okuma transaction'i yenilenemedi: %w", err)
	}
	err := is(txn)
	txn.Reset()
	h.ch <- txn
	return err
}

// Kapat, havuzdaki tum transaction'lari sonlandirir ve okuyucu
// yuvalarini birakir. env.Close()'dan ONCE cagrilmali.
func (h *txnHavuzu) Kapat() {
	close(h.ch)
	for txn := range h.ch {
		txn.Abort()
	}
}

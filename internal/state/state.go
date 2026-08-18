// Package state, eklentiler arasinda paylasilan tek ornekli (singleton)
// durumu tutar.
//
// Neden gerekli: querylog (M2), dnsfilter (M4) ve controlpanel (M3) ayni
// veritabanina ve ayni kural setine erisecek. Her biri kendi baglantisini
// acarsa panelden yapilan bir kural degisikligi filtre eklentisine ulasmaz.
// Ilk Init cagrisi kurar, sonraki cagrilar ayni nesneyi alir.
package state

import (
	"sync"

	"github.com/aydemirbrkay/coredns-lab/storage"
)

var (
	once    sync.Once
	initErr error
	store   *storage.Store
	bus     *EventBus
)

// Init, paylasilan durumu bir kez kurar. Birden fazla eklenti setup'i
// cagirabilir; sync.Once sayesinde yalnizca ilki is yapar.
func Init(dsn string) error {
	once.Do(func() {
		store, initErr = storage.Open(dsn)
		if initErr != nil {
			return
		}
		bus = NewEventBus()
	})
	return initErr
}

// Store, paylasilan SQLite katmanini doner. Init cagrilmadiysa nil.
func Store() *storage.Store { return store }

// Bus, olay yayin hattini doner. Init cagrilmadiysa nil.
func Bus() *EventBus { return bus }

// Ready, Init'in basariyla tamamlanip tamamlanmadigini soyler.
func Ready() bool { return store != nil && bus != nil }

// Close, kapanista veritabanini kapatir.
func Close() error {
	if bus != nil {
		bus.Close()
	}
	if store != nil {
		return store.Close()
	}
	return nil
}

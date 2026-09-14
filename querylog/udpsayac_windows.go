package querylog

import (
	"sync"
	"syscall"
	"unsafe"
)

// mibUDPStats, Windows'un MIB_UDPSTATS yapisi (iphlpapi.h). Tum alanlar
// DWORD (uint32) ve yapi PAKETLENMIS degil, dogal hizalamali -- bes
// uint32 art arda, dolgu yok.
//
//	dwInDatagrams  alinan datagram sayisi
//	dwNoPorts      dinleyen soket olmayan porta gelen datagram sayisi
//	dwInErrors     HATA yuzunden ATILAN datagram sayisi  <- bize gereken
//	dwOutDatagrams gonderilen datagram sayisi
//	dwNumAddrs     UDP dinleyici sayisi
type mibUDPStats struct {
	InDatagrams  uint32
	NoPorts      uint32
	InErrors     uint32
	OutDatagrams uint32
	NumAddrs     uint32
}

// LazyDLL: iphlpapi.dll ILK KULLANIMDA yukleniyor. Paket duzeyinde
// hemen yuklemek, bu sayaci hic okumayan bir calistirmada (testler,
// tools/) gereksiz bir DLL yuklemesi demek olurdu.
var (
	iphlpapi             = syscall.NewLazyDLL("iphlpapi.dll")
	procGetUdpStatistics = iphlpapi.NewProc("GetUdpStatistics")

	// udpDestekYok, API bir kez basarisiz olduysa TEKRAR TEKRAR
	// denememek icin. Panel /api/health'i saniyeler arayla cagiriyor;
	// desteklenmeyen bir sistemde her istekte basarisiz bir syscall
	// yapmanin anlami yok.
	udpDestekBir sync.Once
	udpDestekVar bool
)

// udpGirisHatalari, isletim sisteminin UDP giris hatasi sayacini doner.
//
// NEDEN GEREKLI (kanit tabanli denetimde bulundu, bkz.
// docs/mimari-denetim-2026-09-06.md Bulgu 3): UDP alma tamponu
// (SO_RCVBUF, Windows'ta tipik 64 KB) tastiginda paketler CEKIRDEKTE
// dusuyor. Surec o paketleri HIC GORMEDIGI icin projedeki hicbir sayac
// (Sink.dropped, tahliye_dusen, panik, EventBus.dropped) bu kaybi
// yakalayamaz -- "her sorguyu goruyoruz" iddiasinin en SESSIZ kor
// noktasi budur.
//
// NEDEN SOKETIN KENDISINI BUYUTMUYORUZ: CoreDNS UDP soketini
// reuseport.ListenPacket ile KENDI ICINDE aciyor
// (coredns/core/dnsserver/server.go:ListenPacket) ve olusan
// net.PacketConn'a bir eklentiden erisim YOK -- SetReadBuffer
// cagirabilecegimiz bir nokta bulunmuyor. Yani tampon boyutu bu
// depodan degistirilemez; yapilabilecek en iyi sey kaybi GORUNUR
// kilmaktir. (Isletim sistemi tarafinda buyutme yolu icin bkz.
// docs/mimari-denetim-2026-09-06.md bolum 3.2.)
//
// SINIR -- SAYAC SISTEM GENELIDIR: GetUdpStatistics makinedeki TUM UDP
// trafigini kapsar, yalnizca bizim soketimizi degil. Yani mutlak deger
// "kac DNS sorgusu kayboldu" DEGILDIR. Anlamli olan FARKTIR: bir yuk
// testi (tools/yukteknik) sirasinda bu sayac artiyorsa cekirdek paket
// dusuruyor demektir. Panel bunu "kayit kaybi" degil "sistem sinyali"
// olarak sunmali.
//
// Yeni bagimlilik EKLEMIYOR: syscall standart kutuphanede.
func udpGirisHatalari() (uint64, bool) {
	udpDestekBir.Do(func() {
		udpDestekVar = procGetUdpStatistics.Find() == nil
	})
	if !udpDestekVar {
		return 0, false
	}

	var stats mibUDPStats
	// GetUdpStatistics NO_ERROR (0) doner; baska her deger hatadir.
	r, _, _ := procGetUdpStatistics.Call(uintptr(unsafe.Pointer(&stats)))
	if r != 0 {
		return 0, false
	}
	return uint64(stats.InErrors), true
}

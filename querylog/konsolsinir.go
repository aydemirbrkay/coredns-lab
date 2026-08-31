package querylog

import (
	"sync/atomic"
	"time"
)

// varsayilanKonsolAzamiSatirSaniye, "console on" acikken saniyede
// basilacak azami satir sayisi (Grup 7.4).
//
// NEDEN GEREKLI: log.Infof senkron bir stdout/dosya yazmasi -- yuksek
// QPS'te (Grup 7'nin hedefledigi 100.000+ sorgu/sn) her sorguyu konsola
// basmak DNS sicak yolunun KENDISINI yavaslatir. Bu bir varsayimdan
// ibaret degil: mevcut Corefile'daki kendi yorumu bile "console on...
// Uretimde 'off' yap" diyor -- burada BUNU operatorun elle hatirlamasina
// birakmak yerine calisma zamaninda GUVENLI bir tavan koyuyoruz.
//
// 200/sn secildi: ev agindaki tipik DNS trafiginin (birkac cihaz, saniyede
// birkac ilâ birkac on sorgu) CIDDI olarak UZERINDE -- normal kullanimda
// HICBIR satir atlanmaz, yalnizca beklenmeyen bir yuk artisinda
// (kotu amacli tarama, bozuk bir istemci) devreye girer.
const varsayilanKonsolAzamiSatirSaniye = 200

// konsolSinirlayici, "console on" satirlarina bir TAVAN koyar.
//
// TEK BIR ATOMIK ZAMAN DAMGASI: kilit gerektirmez, DNS sicak yolunda
// (ServeDNS icinde) cagirilabilecek kadar ucuz. Coklu goroutine
// izinVer'i AYNI ANDA cagirabilir (paralel sorgular) -- CompareAndSwap
// TAM OLARAK BIR goroutine'in "kazanmasini" garanti eder.
type konsolSinirlayici struct {
	aralik   int64 // nanosaniye
	sonYazim atomic.Int64
	atlanan  atomic.Uint64
}

// yeniKonsolSinirlayici, saniyede en fazla azamiSatirSaniye satira izin
// veren bir sinirlayici kurar. azamiSatirSaniye <= 0 ise SINIRSIZ (nil)
// doner -- "0 = kapali" gibi kafa karistiran bir ozel durum yerine acik
// bir "sinirlama yok" semantigi; izinVer nil alicida guvenlidir.
func yeniKonsolSinirlayici(azamiSatirSaniye int) *konsolSinirlayici {
	if azamiSatirSaniye <= 0 {
		return nil
	}
	return &konsolSinirlayici{aralik: int64(time.Second) / int64(azamiSatirSaniye)}
}

// izinVer, bu satirin BASILIP basilmayacagini soyler. Sinirin asildigi
// her cagri sessizce (Push'un dropped sayaci gibi) atlanan sayacina
// eklenir -- DNS yolunda bunun icin ayrica loglama YAPILMAZ, o da
// sicak yolu yavaslatirdi.
func (l *konsolSinirlayici) izinVer() bool {
	if l == nil {
		return true
	}
	simdi := time.Now().UnixNano()
	son := l.sonYazim.Load()
	if simdi-son < l.aralik {
		l.atlanan.Add(1)
		return false
	}
	if !l.sonYazim.CompareAndSwap(son, simdi) {
		l.atlanan.Add(1)
		return false
	}
	return true
}

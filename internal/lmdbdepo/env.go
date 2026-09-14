package lmdbdepo

import (
	"fmt"
	"os"
	"runtime"
	"sync"

	"github.com/PowerDNS/lmdb-go/lmdb"
)

// VarsayilanHaritaBoyutu, filtre env'i icin ayrilan ust sinir.
//
// DIKKAT (WINDOWS): LMDB harita boyutunu ANINDA GERCEK DISK olarak
// ayiriyor. Olculdu: 8 GB haritali bir env olusturup icine 52 KB veri
// yazildiginda bos disk alani 8,000 GB azaldi; dosya sparse DEGIL
// (fsutil sparse queryflag: "NOT set as sparse"). Yani bu sabit
// "comert tutulabilir bir ust sinir" DEGIL, dogrudan disk maliyeti.
//
// 2 GB hesabi (bkz. tasarim belgesi 2.5): 5M siniflandirma ~300 MB
// (59,8 bayt/kayit olculdu) + 10M tehdit ~450 MB + ters indeksler
// ~225 MB + yonetim verisi <10 MB, hepsi x2 buyume payi.
const VarsayilanHaritaBoyutu = 2 << 30 // 2 GB

// AzamiOkuyucu, es zamanli okuma transaction'i ust siniri.
//
// Havuz boyutu GOMAXPROCS*4 oldugu icin bu deger pratikte hic
// dolmaz; genis tutuluyor cunku dolmasi "readers full" hatasiyla
// SERVIS KESINTISI demek (bkz. havuz.go sync.Pool notu).
const AzamiOkuyucu = 256

// azamiDBI, env icindeki adlandirilmis veritabani (DBI) sayisi ust
// siniri. Tasarimdaki DBI listesi 18 kalem; pay birakiliyor.
const azamiDBI = 32

// Env, bir LMDB ortamini ve ona bagli okuma havuzunu sarmalar.
//
// ES ZAMANLILIK: Oku() es zamanli guvenlidir ve kilitsiz gibi davranir
// (havuzdan transaction alir). Yaz() SERILESTIRILIR -- LMDB env basina
// TEK YAZAR'a izin verir. Bu, tasarimda iki ayri env kullanilmasinin
// sebebi: oturum yazmalari kural yazmalariyla siraya girmesin.
type Env struct {
	env   *lmdb.Env
	havuz *txnHavuzu
	yol   string

	kapatOnce sync.Once
}

// Ac, verilen dizinde bir LMDB ortami acar. Dizin yoksa olusturulur.
//
// saltOkunur=true ise env yazma kabul etmez -- anlik goruntu (snapshot)
// dosyalari boyle aciliyor; yanlislikla yazmaya karsi yapisal koruma.
func Ac(yol string, haritaBoyutu int64, saltOkunur bool) (*Env, error) {
	if haritaBoyutu <= 0 {
		haritaBoyutu = VarsayilanHaritaBoyutu
	}
	if err := os.MkdirAll(yol, 0o755); err != nil {
		return nil, fmt.Errorf("lmdbdepo: dizin olusturulamadi (%s): %w", yol, err)
	}

	env, err := lmdb.NewEnv()
	if err != nil {
		return nil, fmt.Errorf("lmdbdepo: env olusturulamadi: %w", err)
	}
	if err := env.SetMapSize(haritaBoyutu); err != nil {
		return nil, fmt.Errorf("lmdbdepo: harita boyutu ayarlanamadi: %w", err)
	}
	if err := env.SetMaxDBs(azamiDBI); err != nil {
		return nil, fmt.Errorf("lmdbdepo: azami DBI ayarlanamadi: %w", err)
	}
	if err := env.SetMaxReaders(AzamiOkuyucu); err != nil {
		return nil, fmt.Errorf("lmdbdepo: azami okuyucu ayarlanamadi: %w", err)
	}

	// NoTLS GO ICIN ZORUNLU: LMDB varsayilan olarak okuma
	// transaction'larini thread-local depolamaya baglar. Go'da bir
	// goroutine calisma sirasinda thread degistirebildigi icin bu
	// varsayim tutmaz -- her okuma runtime.LockOSThread gerektirir ve
	// es zamanlilik coker. NoTLS ile transaction thread'e degil
	// CAGIRANA bagli olur.
	bayrak := uint(lmdb.NoTLS)
	if saltOkunur {
		bayrak |= lmdb.Readonly
	}
	if err := env.Open(yol, bayrak, 0o644); err != nil {
		env.Close()
		return nil, fmt.Errorf("lmdbdepo: env acilamadi (%s): %w", yol, err)
	}

	// Onceki bir cokusten kalmis olu okuyucu yuvalarini temizle.
	// Yapilmazsa o yuvalar tutulu kalir ve zamanla "readers full"a goturur.
	if _, err := env.ReaderCheck(); err != nil {
		env.Close()
		return nil, fmt.Errorf("lmdbdepo: okuyucu denetimi basarisiz: %w", err)
	}

	d := &Env{env: env, yol: yol}
	havuz, err := yeniTxnHavuzu(env, runtime.GOMAXPROCS(0)*4)
	if err != nil {
		env.Close()
		return nil, fmt.Errorf("lmdbdepo: okuma havuzu kurulamadi: %w", err)
	}
	d.havuz = havuz
	return d, nil
}

// DBIAc, adlandirilmis bir veritabani tanitici dondurur; yoksa olusturur.
// Acilista BIR KEZ cagrilmali -- donen DBI env'in omru boyunca gecerli.
func (d *Env) DBIAc(ad string) (lmdb.DBI, error) {
	var dbi lmdb.DBI
	err := d.env.Update(func(txn *lmdb.Txn) error {
		var e error
		dbi, e = txn.OpenDBI(ad, lmdb.Create)
		return e
	})
	if err != nil {
		return 0, fmt.Errorf("lmdbdepo: DBI acilamadi (%s): %w", ad, err)
	}
	return dbi, nil
}

// DBIAcSaltOkunur, salt-okunur env'de var olan bir DBI'i acar.
func (d *Env) DBIAcSaltOkunur(ad string) (lmdb.DBI, error) {
	var dbi lmdb.DBI
	err := d.env.View(func(txn *lmdb.Txn) error {
		var e error
		dbi, e = txn.OpenDBI(ad, 0)
		return e
	})
	if err != nil {
		return 0, fmt.Errorf("lmdbdepo: DBI acilamadi (%s): %w", ad, err)
	}
	return dbi, nil
}

// Oku, havuzdan bir okuma transaction'i alip is'i calistirir.
//
// SICAK YOL GIRISI BUDUR. txn.RawRead acik: donen degerler dogrudan
// mmap'e bakan dilimlerdir, kopya YOK. Bu yuzden donen dilimler
// YALNIZCA is icinde gecerlidir -- disari tasinacaksa KOPYALANMALI.
func (d *Env) Oku(is func(txn *lmdb.Txn) error) error {
	return d.havuz.Kullan(is)
}

// Yaz, bir yazma transaction'i acar. LMDB env basina TEK YAZAR'a izin
// verdigi icin es zamanli cagrilar SIRAYA GIRER.
func (d *Env) Yaz(is func(txn *lmdb.Txn) error) error {
	return d.env.Update(is)
}

// Sayi, bir DBI'daki kayit sayisini SABIT ZAMANDA doner.
// SQLite'taki COUNT(*) tam taramasinin yerini aliyor.
func (d *Env) Sayi(dbi lmdb.DBI) (uint64, error) {
	var n uint64
	err := d.Oku(func(txn *lmdb.Txn) error {
		st, e := txn.Stat(dbi)
		if e != nil {
			return e
		}
		n = st.Entries
		return nil
	})
	return n, err
}

// KullanilanBayt, env'in GERCEKTEN kullandigi disk alanini doner.
//
// os.Stat(data.mdb) BU AMACLA KULLANILAMAZ: Windows'ta harita
// boyutunun tamamini gosterir (olculdu: 8 GB harita, 52 KB veri,
// os.Stat 8192 MB dedi).
func (d *Env) KullanilanBayt() (int64, error) {
	info, err := d.env.Info()
	if err != nil {
		return 0, err
	}
	st, err := d.env.Stat()
	if err != nil {
		return 0, err
	}
	return int64(info.LastPNO+1) * int64(st.PSize), nil
}

// Yol, env dizinini doner.
func (d *Env) Yol() string { return d.yol }

// Ham, alttaki lmdb.Env'i doner. Yalnizca bu paketin kendi alt
// bilesenleri ve testler icin -- cagiranlar Oku/Yaz kullanmali.
func (d *Env) Ham() *lmdb.Env { return d.env }

// Kapat, havuzdaki transaction'lari sonlandirip env'i kapatir.
// Birden cok kez cagrilabilir (sync.Once).
func (d *Env) Kapat() error {
	var hata error
	d.kapatOnce.Do(func() {
		if d.havuz != nil {
			d.havuz.Kapat()
		}
		hata = d.env.Close()
	})
	return hata
}

package lmdbdepo

import (
	"encoding/binary"
	"errors"
)

// Kaynak, bir siniflandirmanin NEREDEN geldigini soyler.
//
// DIKKAT -- KIMLIK, ONCELIK DEGIL: saklanan bayt kaynagin kimligidir;
// onceligi KaynakOnceligi'nden turetilir. Ikisi ayni sey OLAMAZ cunku
// iki kaynak AYNI onceligi paylasiyor (HaGeZi ve Turk-Adfilter, ikisi
// de 2 -- bkz. storage/kategori.go:kaynakOncelikleri). Onceligi bayta
// gomseydik bu ikisi ayirt edilemezdi ve panelde "bu siniflandirma
// nereden geldi" sorusu cevapsiz kalirdi.
type Kaynak uint8

const (
	KaynakGomulu       Kaynak = 0
	KaynakHaGeZi       Kaynak = 1
	KaynakTurkAdfilter Kaynak = 2
	KaynakV2fly        Kaynak = 3
	KaynakAdGuard      Kaynak = 4
	KaynakElle         Kaynak = 5
	KaynakEskiKatalog  Kaynak = 255 // gecis donemi degeri, YENI YAZIMDA KULLANILMAZ
)

// kaynakOncelikleri, hangi kaynagin hangisini ezebilecegini belirler.
// Dusuk oncelikli bir kaynak yuksegin uzerine YAZAMAZ -- katalog
// yeniden indirildiginde kullanicinin duzeltmeleri korunur.
//
// Siralama gerekcesi storage/kategori.go:57-70'te ayrintili: v2fly
// zenginlestirme amacli oldugu icin AdGuard'in altinda, HaGeZi ve
// Turk-Adfilter dar/odakli listeler oldugu icin esit, elle her zaman
// en ustte.
var kaynakOncelikleri = map[Kaynak]int{
	KaynakGomulu:       0,
	KaynakHaGeZi:       2,
	KaynakTurkAdfilter: 2,
	KaynakV2fly:        3,
	KaynakAdGuard:      4,
	KaynakElle:         5,
}

// Onceligi, kaynagin oncelik degerini doner. Bilinmeyen kaynak -1
// doner: hicbir seyi ezemez (KaynakEskiKatalog dahil -- eski satirlar
// okunabilir kalir ama yeniden yazilamaz).
func (k Kaynak) Onceligi() int {
	if o, ok := kaynakOncelikleri[k]; ok {
		return o
	}
	return -1
}

// Ezebilir, bu kaynagin mevcut bir kaydin uzerine yazip
// yazamayacagini soyler. ESIT oncelikte EZEBILIR: ayni katmandaki iki
// kaynak (HaGeZi/Turk-Adfilter) nadiren cakisir ve ikisi de curated
// oldugu icin son yazan kazanir -- bu zararsiz.
func (k Kaynak) Ezebilir(mevcut Kaynak) bool {
	return k.Onceligi() >= mevcut.Onceligi()
}

// Bayrak degerleri (Siniflandirma.Bayraklar).
const (
	// BayrakJoker, kaydin "*.ornek.com" bicimindeki bir joker
	// kuraldan geldigini soyler.
	BayrakJoker uint8 = 1 << 0
	// BayrakKullaniciKilitli, kullanicinin bu kaydi kilitledigini ve
	// hicbir katalog kaynaginin -- oncelik ne olursa olsun --
	// ezemeyecegini soyler.
	BayrakKullaniciKilitli uint8 = 1 << 1
)

// SiniflandirmaBayt, "s" DBI degerinin SABIT boyutu.
//
// NEDEN SABIT VE NEDEN BU KADAR KUCUK: kategori (15) ve servis (172)
// dusuk kardinaliteli. String saklamak 5M kayitta ~150 MB fazladan
// disk VE her okumada ayirma demek. ID ile deger 8 bayt ve RawRead
// modunda txn.Get dogrudan mmap'e bakan bir dilim donduruyor --
// SIFIR KOPYALAMA, SIFIR AYIRMA.
const SiniflandirmaBayt = 8

// ErrBozukDeger, DBI'dan beklenen boyutta olmayan bir deger okunursa
// doner. Sessizce yanlis yorumlamak, yanlis KARAR demek olurdu.
var ErrBozukDeger = errors.New("lmdbdepo: bozuk deger")

// Siniflandirma, bir alan adinin "s" DBI'daki kaydi.
//
// KategoriID YALNIZCA ServisID == 0 iken anlamlidir. Servis varsa
// kategori SERVISTEN turer (bkz. tasarim belgesi 10.2): kategori
// servisin ozelligi, domain'in degil. Boylece bir platformu baska
// kategoriye tasimak O(domain sayisi) degil O(1) oluyor.
type Siniflandirma struct {
	KategoriID uint16
	ServisID   uint16
	Kaynak     Kaynak
	Bayraklar  uint8
}

// Kodla, Siniflandirma'yi 8 baytlik sabit duzene yazar. Cagiran bir
// tampon verebilir; nil ise yeni ayrilir.
//
//	ofset 0-1  kategoriID  u16 little-endian
//	ofset 2-3  servisID    u16 little-endian
//	ofset 4    kaynak      u8
//	ofset 5    bayraklar   u8
//	ofset 6-7  rezerv      (gelecek: guven skoru)
func (s Siniflandirma) Kodla(tampon []byte) []byte {
	if cap(tampon) < SiniflandirmaBayt {
		tampon = make([]byte, SiniflandirmaBayt)
	}
	tampon = tampon[:SiniflandirmaBayt]
	binary.LittleEndian.PutUint16(tampon[0:2], s.KategoriID)
	binary.LittleEndian.PutUint16(tampon[2:4], s.ServisID)
	tampon[4] = uint8(s.Kaynak)
	tampon[5] = s.Bayraklar
	tampon[6], tampon[7] = 0, 0
	return tampon
}

// SiniflandirmaCoz, 8 baytlik ham degeri okur. Gelen dilim mmap'e
// bakiyor olabilir -- bu fonksiyon KOPYA TUTMAZ, yalnizca sayilari
// okur, dolayisiyla donen yapi transaction bittikten sonra da
// gecerlidir.
func SiniflandirmaCoz(ham []byte) (Siniflandirma, error) {
	if len(ham) < SiniflandirmaBayt {
		return Siniflandirma{}, ErrBozukDeger
	}
	return Siniflandirma{
		KategoriID: binary.LittleEndian.Uint16(ham[0:2]),
		ServisID:   binary.LittleEndian.Uint16(ham[2:4]),
		Kaynak:     Kaynak(ham[4]),
		Bayraklar:  ham[5],
	}, nil
}

// TehditBayt, "t" DBI degerinin sabit boyutu.
const TehditBayt = 6

// Tehdit, bir alan adinin tehdit listesindeki kaydi. Kategori/servis
// YOK -- burasi saf "engelli" bilgisi.
type Tehdit struct {
	Liste     uint8  // hangi besleme (usom=1, ...)
	Bayraklar uint8  // BayrakJoker vb.
	Eklendi   uint32 // Unix GUN -- listeden dusenleri temizlemek icin
}

func (t Tehdit) Kodla(tampon []byte) []byte {
	if cap(tampon) < TehditBayt {
		tampon = make([]byte, TehditBayt)
	}
	tampon = tampon[:TehditBayt]
	tampon[0] = t.Liste
	tampon[1] = t.Bayraklar
	binary.LittleEndian.PutUint32(tampon[2:6], t.Eklendi)
	return tampon
}

func TehditCoz(ham []byte) (Tehdit, error) {
	if len(ham) < TehditBayt {
		return Tehdit{}, ErrBozukDeger
	}
	return Tehdit{
		Liste:     ham[0],
		Bayraklar: ham[1],
		Eklendi:   binary.LittleEndian.Uint32(ham[2:6]),
	}, nil
}

// ServisOneki, "sd" ters indeksinin anahtar onekini uretir.
//
// BIG-ENDIAN: ayni servisin kayitlari bayt siralamasinda BITISIK
// kalsin diye. Little-endian olsaydi servisID=1 ve servisID=256
// ayni ilk bayti paylasir, imlec taramasi yanlis kayitlari da
// getirirdi.
func ServisOneki(servisID uint16, tampon []byte) []byte {
	if cap(tampon) < 2 {
		tampon = make([]byte, 2)
	}
	tampon = tampon[:2]
	binary.BigEndian.PutUint16(tampon, servisID)
	return tampon
}

// ServisDomainAnahtari, "sd" DBI anahtari: servisID(2, BE) + ters_domain.
func ServisDomainAnahtari(servisID uint16, tersDomain []byte, tampon []byte) []byte {
	gerekli := 2 + len(tersDomain)
	if cap(tampon) < gerekli {
		tampon = make([]byte, gerekli)
	}
	tampon = tampon[:gerekli]
	binary.BigEndian.PutUint16(tampon[0:2], servisID)
	copy(tampon[2:], tersDomain)
	return tampon
}

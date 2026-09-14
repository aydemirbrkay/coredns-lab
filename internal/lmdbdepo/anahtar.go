// Package lmdbdepo, projenin LMDB depolama katmanidir.
//
// SQLite'in yerini aliyor (bkz.
// docs/superpowers/specs/2026-09-14-lmdb-gecis-design.md). Iki sebep:
//
//	BELLEK -- siniflandirma bugun RAM'de bir trie'de duruyor ve 1M kayitta
//	876 MB Go heap tutuyor (olculdu). LMDB'de bu SIFIR: veri mmap'te,
//	GC gormuyor, isletim sistemi bellek baskisi altinda geri alabiliyor.
//
//	ANLIK KURAL ETKISI -- bugun tek bir kullanici kurali degisikligi TUM
//	siniflandirmayi yeniden kurduruyor (dnsfilter/setup.go:kurallariYukle).
//	LMDB'de siniflandirma diskte kaldigi icin kural degisikligi ona hic
//	dokunmuyor.
//
// ES ZAMANLILIK: okuma transaction'lari HAVUZDAN alinir (havuz.go). Bu
// bir optimizasyon DEGIL, sartir -- olculdu: sorgu basina env.View()
// 128.825 sorgu/sn, havuzla 743.655 sorgu/sn. LMDB her okuma
// transaction'i icin paylasilan okuyucu tablosundan kilitli bir yuva
// aliyor ve bu cekirdekler arasinda cekisiyor.
package lmdbdepo

import (
	"errors"
	"strings"
)

// AyiracBayt, ters anahtardaki etiket ayiracidir.
//
// NEDEN 0x00, NOKTA DEGIL: 0x00 olasi EN KUCUK bayttir. Bu sayede
// "com\x00instagram" bayt siralamasinda HER ZAMAN
// "com\x00instagram\x00..." dizisinden ONCE gelir -- yani etiket siniri
// siralamada korunur ve "en uzun sonek kazanir" aramasi B+tree'de
// ONEK aramasina donusur.
//
// Nokta ile bu garanti YOK: "instagram2" ile "instagram" arasinda
// "instagram." siralamada araya girer ve sonek yuruyusu bozulurdu.
// Ayrica 0x00 bir DNS etiketinde ASLA gecemez, yani cakisma imkansiz.
//
// Boylece domainmatch/trie.go'nun "notinstagram.com, instagram.com
// kuraliyla eslesmez" garantisi ANAHTAR FORMATININ KENDISINE gomulmus
// olur -- ayri bir sinir kontrolu gerekmiyor.
const AyiracBayt = 0x00

// AzamiAnahtarBayt, LMDB'nin varsayilan anahtar boyutu siniri (511).
// Bir DNS adi en fazla 253 bayt olabildigi icin bu sinira pratikte
// hic yaklasilmaz; yine de savunma amacli kontrol ediliyor.
const AzamiAnahtarBayt = 511

// ErrAnahtarUzun, alan adi ters anahtara cevrildiginde LMDB sinirini
// asarsa doner. Gercek DNS trafiginde olusamaz (253 bayt siniri), ama
// panel/ice aktarma gibi DNS-DISI yollar bu fonksiyona dogrudan veri
// verebiliyor.
var ErrAnahtarUzun = errors.New("lmdbdepo: anahtar cok uzun")

// TersAnahtar, bir alan adini LMDB anahtarina cevirir:
//
//	"cdn.instagram.com"  ->  "com\x00instagram\x00cdn"
//
// Cagiran bir tampon verebilir (tampon[:0] ile yeniden kullanilir);
// nil verilirse yeni ayrilir. SICAK YOLDA tampon VERILMELI -- sorgu
// basina ayirma yapmamak icin.
//
// Girdi ONCEDEN normallestirilmis olmali (domainmatch.Normalize):
// kucuk harf, bosluksuz, sondaki noktalar atilmis. Bu fonksiyon
// normallestirme YAPMAZ -- iki ayri normallestirme uygulamasi zamanla
// birbirinden sapar, tek kaynak domainmatch'te kaliyor.
func TersAnahtar(ad string, tampon []byte) ([]byte, error) {
	if tampon == nil {
		tampon = make([]byte, 0, len(ad))
	}
	tampon = tampon[:0]

	// Sondan basa etiket etiket yuruyoruz. strings.Split KULLANILMIYOR:
	// o, sorgu basina bir dilim ayirir; burada tek bir tampona yaziyoruz.
	son := len(ad)
	for i := len(ad) - 1; i >= 0; i-- {
		if ad[i] != '.' {
			continue
		}
		if son > i+1 { // bos etiketi atla ("a..b" gibi bozuk girdi)
			if len(tampon) > 0 {
				tampon = append(tampon, AyiracBayt)
			}
			tampon = append(tampon, ad[i+1:son]...)
		}
		son = i
	}
	if son > 0 {
		if len(tampon) > 0 {
			tampon = append(tampon, AyiracBayt)
		}
		tampon = append(tampon, ad[:son]...)
	}

	if len(tampon) > AzamiAnahtarBayt {
		return nil, ErrAnahtarUzun
	}
	return tampon, nil
}

// DuzAd, TersAnahtar'in tersidir: "com\x00instagram\x00cdn" ->
// "cdn.instagram.com". Panel gosterimi ve ice aktarma dogrulamasi icin;
// DNS sicak yolunda KULLANILMAZ.
func DuzAd(anahtar []byte) string {
	if len(anahtar) == 0 {
		return ""
	}
	parcalar := strings.Split(string(anahtar), string(rune(AyiracBayt)))
	for i, j := 0, len(parcalar)-1; i < j; i, j = i+1, j-1 {
		parcalar[i], parcalar[j] = parcalar[j], parcalar[i]
	}
	return strings.Join(parcalar, ".")
}

// SonekAdaylari, "en uzun sonek kazanir" aramasinin deneyecegi
// anahtarlari EN UZUNDAN EN KISAYA sirayla uretir ve her biri icin
// is'i cagirir. is true dondururse yuruyus durur (isabet bulundu).
//
// NEDEN EN UZUNDAN BASLIYORUZ: en ozgul kayit kazanmali.
// "cdn.instagram.com" kayitliysa "a.cdn.instagram.com" sorgusu ONU
// almali, daha genel olan "instagram.com" kaydini degil. En uzundan
// baslayip ilk isabette durmak bunu doğal olarak saglar.
//
// Tampon YENIDEN KULLANILIR: sorgu basina ayirma yok.
func SonekAdaylari(ad string, tampon []byte, is func(anahtar []byte) bool) {
	if ad == "" {
		return
	}
	// Etiket baslangic indekslerini bul (sondan basa).
	// En fazla 128 etiket: DNS siniri 127.
	var baslangic [128]int
	sayi := 0
	son := len(ad)
	for i := len(ad) - 1; i >= 0 && sayi < len(baslangic); i-- {
		if ad[i] != '.' {
			continue
		}
		if son > i+1 {
			baslangic[sayi] = i + 1
			sayi++
		}
		son = i
	}
	if son > 0 && sayi < len(baslangic) {
		baslangic[sayi] = 0
		sayi++
	}
	if sayi == 0 {
		return
	}

	// baslangic[0] en SAGDAKI etiket (TLD), baslangic[sayi-1] en soldaki.
	// "kesim" kac etiketin ATLANACAGINI soyler: kesim=0 tam ad,
	// kesim=sayi-1 yalniz TLD.
	uzunluk := func(idx int) int {
		if idx == 0 {
			return len(ad)
		}
		return baslangic[idx-1] - 1
	}

	for kesim := 0; kesim < sayi; kesim++ {
		tampon = tampon[:0]
		for e := 0; e < sayi-kesim; e++ {
			b := baslangic[e]
			s := uzunluk(e)
			if len(tampon) > 0 {
				tampon = append(tampon, AyiracBayt)
			}
			tampon = append(tampon, ad[b:s]...)
		}
		if len(tampon) > AzamiAnahtarBayt {
			continue
		}
		if is(tampon) {
			return
		}
	}
}

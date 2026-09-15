package katalogdepo

import (
	"errors"
	"fmt"
	"net"

	"github.com/PowerDNS/lmdb-go/lmdb"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
	"github.com/aydemirbrkay/coredns-lab/internal/lmdbdepo"
)

// ipKaydiBayt, "alan_ip" DBI degerindeki TEK bir adresin boyutu:
//
//	ofset 0     tip (4 = IPv4, 6 = IPv6)
//	ofset 1-16  adres, her zaman 16 bayt (IPv4 gomulu bicimde)
//
// NEDEN SABIT BOYUT: deger n*17 bayt oldugu icin cozme bir bolme
// islemi; uzunluk oneki, ayirac ya da tarama gerekmiyor. Bozuk bir
// deger de tek kontrolle yakalaniyor (len%17).
const ipKaydiBayt = 17

// NEDEN TIP BAYTI VAR: "::ffff:8.8.8.8" gercek bir IPv6 adresi ama 16
// baytlik gosterimi IPv4'un gomulu haliyle AYNI. Tip bayti olmasa
// cozerken ikisi ayirt edilemez ve IPv6 kaydi IPv4 gibi basilirdi.
const (
	ipTipV4 = 4
	ipTipV6 = 6
)

// ErrBozukIP, "alan_ip" degeri 17'nin kati degilse doner. Sessizce
// kirpmak, ciktida YANLIS adres gostermek olurdu.
var ErrBozukIP = errors.New("katalogdepo: bozuk IP kaydi")

// ipleriKodla, adres listesini DBI degerine cevirir. Cozulemeyen
// (nil) adresler atlanir.
func ipleriKodla(ipler []net.IP) []byte {
	ham := make([]byte, 0, len(ipler)*ipKaydiBayt)
	for _, ip := range ipler {
		on6 := ip.To16()
		if on6 == nil {
			continue
		}
		tip := byte(ipTipV6)
		if ip.To4() != nil {
			tip = ipTipV4
		}
		ham = append(ham, tip)
		ham = append(ham, on6...)
	}
	return ham
}

// ipleriCoz, DBI degerini metin adres listesine cevirir.
//
// Gelen dilim mmap'e bakiyor olabilir; burada yalnizca OKUNUYOR ve
// donen metinler kendi kopyalarini tasiyor, dolayisiyla sonuc
// transaction bittikten sonra da gecerli.
func ipleriCoz(ham []byte) ([]string, error) {
	if len(ham)%ipKaydiBayt != 0 {
		return nil, ErrBozukIP
	}
	adresler := make([]string, 0, len(ham)/ipKaydiBayt)
	for i := 0; i+ipKaydiBayt <= len(ham); i += ipKaydiBayt {
		adres := net.IP(ham[i+1 : i+ipKaydiBayt])
		if ham[i] == ipTipV4 {
			if v4 := adres.To4(); v4 != nil {
				adres = v4
			}
		}
		adresler = append(adresler, adres.String())
	}
	return adresler, nil
}

// IPKaydet, bir alan adinin cozuldugu adresleri "alan_ip" DBI'ina
// yazar. Onceki kayit EZILIR: adresler degisiyor (CDN, cografi
// yonlendirme) ve eskileri biriktirmek "bu alan adi su anda nereye
// cozuluyor" sorusunu cevapsiz birakirdi.
//
// Bos liste kaydi SILER: "artik cozulmuyor" ile "hic bakilmadi"
// arasindaki farki korumak icin bos bir kayit birakilmiyor.
func (d *Depo) IPKaydet(ham string, ipler []net.IP) error {
	ad := domainmatch.Normalize(ham)
	if ad == "" {
		return nil
	}
	anahtar, err := lmdbdepo.TersAnahtar(ad, nil)
	if err != nil {
		return fmt.Errorf("katalogdepo: %q: %w", ham, err)
	}
	deger := ipleriKodla(ipler)

	err = d.env.Yaz(func(txn *lmdb.Txn) error {
		if len(deger) == 0 {
			err := txn.Del(d.alanIP, anahtar, nil)
			if lmdb.IsNotFound(err) {
				return nil
			}
			return err
		}
		return txn.Put(d.alanIP, anahtar, deger, 0)
	})
	if err != nil {
		return fmt.Errorf("katalogdepo: IP kaydedilemedi (%s): %w", ad, err)
	}
	return nil
}

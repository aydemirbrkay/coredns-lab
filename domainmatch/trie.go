// Package domainmatch, alan adlarini sonek olarak eslestiren ORTAK
// bileseni saglar.
//
// TEK BILESEN, UC TUKETICI: "firewall" kural motoru (watch/block/deny),
// kategori motoru ve USOM/SGB tehdit listesi bunu paylasir. Ayri ayri
// eslestirme mantigi yazmak, uc farkli kenar durum davranisi (etiket
// siniri, en uzun sonek, buyuk harf) demek olurdu; birinde duzeltilen bir
// hata digerlerinde yasamaya devam ederdi.
//
// NEDEN TRIE, NEDEN DUZ SONEK KARSILASTIRMASI DEGIL:
// strings.HasSuffix("notinstagram.com", "instagram.com") TRUE doner ve
// alakasiz bir siteyi engellerdi. Trie etiket etiket yurudugu icin sinir
// dogal olarak korunur.
//
// NEDEN LINEER LISTE DEGIL: arama, alan adindaki ETIKET SAYISI kadar adim
// surer (tipik olarak 2-4), kayit sayisindan BAGIMSIZ. Yuz binlerce
// kayitli bir tehdit listesinde bile DNS yolunda olculebilir bir maliyet
// olusturmaz.
package domainmatch

import "strings"

// Trie, ters sonek agaci. Etiketler SAGDAN SOLA yerlestirilir:
// "cdn.instagram.com" -> com -> instagram -> cdn
//
// ES ZAMANLILIK: insa edildikten sonra SALT OKUNUR kabul edilir. Okuma
// (Bul) kilitsizdir ve es zamanli guvenlidir; Ekle DEGILDIR. Guncelleme
// yeni bir trie insa edip isaretciyi atomik olarak takas ederek yapilir
// (GeoIP veritabaninin degistirilmesiyle ayni desen).
type Trie[T any] struct {
	kok   dugum[T]
	sayac int
}

type dugum[T any] struct {
	// cocuklar, bir alt etikete gecis. nil olabilir (yaprak).
	cocuklar map[string]*dugum[T]

	// varMi, bu dugumde BITEN bir kayit olup olmadigi. Ayri bir alan,
	// cunku T'nin sifir degeri gecerli bir deger olabilir (orn. int 0)
	// ve "deger yok" ile ayirt edilemezdi.
	varMi bool
	deger T
}

func Yeni[T any]() *Trie[T] {
	return &Trie[T]{}
}

// Ekle, bir alan adini ve degerini agaca yerlestirir.
//
// Bos ya da yalnizca noktadan olusan girdi SESSIZCE YOK SAYILIR. Bu bir
// kolaylik degil guvenlik onlemi: boyle bir kayit kok dugumu isaretler ve
// HER sorguyu eslestirirdi -- bozuk tek bir liste satiri tum internetin
// engellenmesi anlamina gelirdi.
func (t *Trie[T]) Ekle(domain string, deger T) {
	if t == nil {
		return
	}
	etiketler := etiketlere(domain)
	if len(etiketler) == 0 {
		return
	}

	dgm := &t.kok
	// Sagdan sola: once en ust seviye alan adi ("com").
	for i := len(etiketler) - 1; i >= 0; i-- {
		if dgm.cocuklar == nil {
			dgm.cocuklar = make(map[string]*dugum[T], 1)
		}
		sonraki := dgm.cocuklar[etiketler[i]]
		if sonraki == nil {
			sonraki = &dugum[T]{}
			dgm.cocuklar[etiketler[i]] = sonraki
		}
		dgm = sonraki
	}

	if !dgm.varMi {
		t.sayac++
	}
	dgm.varMi = true
	dgm.deger = deger
}

// Bul, alan adiyla eslesen EN OZGUL (en uzun sonek) kaydin degerini doner.
//
// "instagram.com" ve "cdn.instagram.com" ikisi de kayitliysa,
// "a.cdn.instagram.com" sorgusu ikincisini alir. Istisna mekanizmasi
// (kategori genelinde engel varken tekil alt alan adina izin) bu davranis
// uzerine kuruluyor.
//
// nil alici guvenli: dnsfilter kurallari yuklemeden once sorgu alabilir.
func (t *Trie[T]) Bul(qname string) (T, bool) {
	var sifir T
	if t == nil {
		return sifir, false
	}
	// AYIRMA YOK: etiketlere() gibi dilim uretmek yerine metinde sagdan
	// sola yuruyoruz. Bul her DNS sorgusunda bir kez cagriliyor; 100k
	// QPS'te sorgu basina iki ayirma saniyede 200 bin ayirma ve buna
	// karsilik gelen GC baskisi demekti.
	//
	// strings.ToLower ASCII girdide zaten AYIRMA YAPMAZ (buyuk harf yoksa
	// ayni dizeyi doner), bu yuzden normallestirme burada kalabiliyor.
	ad := strings.ToLower(strings.TrimSpace(qname))
	ad = strings.TrimSuffix(ad, ".")
	if ad == "" {
		return sifir, false
	}

	dgm := &t.kok
	bulunan, bulunduMu := sifir, false

	son := len(ad) // isledigimiz etiketin bitis siniri (haric)
	for son > 0 {
		bas := strings.LastIndexByte(ad[:son], '.') + 1
		etiket := ad[bas:son]

		// Bos etiket ("a..b" ya da bastaki nokta): gecersiz girdi,
		// eslestirmeyi bozmadan atla.
		if etiket == "" {
			son = bas - 1
			continue
		}

		if dgm.cocuklar == nil {
			break
		}
		sonraki := dgm.cocuklar[etiket]
		if sonraki == nil {
			break
		}
		dgm = sonraki
		// Daha derine inebildigimiz her kayit, oncekinden DAHA OZGUL.
		// Sonuncuyu tutuyoruz; dongu bittiginde elimizde en uzun sonek olur.
		if dgm.varMi {
			bulunan, bulunduMu = dgm.deger, true
		}

		son = bas - 1
	}

	return bulunan, bulunduMu
}

// Sayi, agactaki benzersiz alan adi sayisi. Panelde "kural sayisi" /
// "tehdit listesi: N kayit" gostergeleri icin.
func (t *Trie[T]) Sayi() int {
	if t == nil {
		return 0
	}
	return t.sayac
}

// DugumSayisi, agactaki TOPLAM dugum sayisi (kok dahil). Sayi()'den farkli:
// Sayi() yalnizca eklenen alan adi sayisini (yapraklari) sayar, bu ise
// ETIKET PAYLASIMINDAN dogan ara dugumleri de sayar -- ornegin
// "a.ornek.com" ve "b.ornek.com" 2 alan adi ama 3 dugumdur (com, ornek,
// ve iki ayri yaprak). Trie'nin gercek bellek/dallanma boyutunu (bir
// "kac dala cikti" sorusunu) yalnizca alan adi sayisi degil dugum sayisi
// yanitlar -- iki katalog ayni sayida alan adiyla cok farkli dugum
// sayisina sahip olabilir (paylasilan sonekler ne kadar cazsa dugum o
// kadar az).
func (t *Trie[T]) DugumSayisi() int {
	if t == nil {
		return 0
	}
	return dugumSayisi(&t.kok)
}

func dugumSayisi[T any](d *dugum[T]) int {
	n := 1
	for _, c := range d.cocuklar {
		n += dugumSayisi(c)
	}
	return n
}

// etiketlere, alan adini normallestirip etiketlerine ayirir.
//
// Normallestirme: bosluk kirpma, kucuk harfe cevirme, sondaki FQDN
// noktasinin atilmasi. Bos etiketler ("a..b" ya da yalnizca noktalar)
// atlanir -- boyle bir girdi gecersizdir ve eslestirmeyi bozmamalidir.
func etiketlere(domain string) []string {
	d := strings.ToLower(strings.TrimSpace(domain))
	d = strings.TrimSuffix(d, ".")
	if d == "" {
		return nil
	}

	ham := strings.Split(d, ".")
	out := make([]string, 0, len(ham))
	for _, e := range ham {
		if e != "" {
			out = append(out, e)
		}
	}
	return out
}

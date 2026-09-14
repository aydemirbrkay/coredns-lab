// Aho-Corasick otomati: "benzeri" kurallarindaki MARKA KELIMELERINI
// (token) bir metinde ALT DIZE olarak arar.
//
// NEDEN GEREKLI, NEDEN DUZ TARAMA DEGIL: "benzeri" kurallari coguldu
// (10, 100, 1000 marka). Her sorguda TUM token listesini strings.Contains
// ile taramak token sayisiyla DOGRUSAL buyur -- olculdu: 1.000 token'da
// 18 mikrosaniye, 10.000'de 175 mikrosaniye. Aho-Corasick TUM
// token'lardan TEK bir durum makinesi kurar; arama SORGUNUN UZUNLUGUNA
// bagli, TOKEN SAYISINDAN NEREDEYSE BAGIMSIZ -- BU implementasyon
// olculdu: 100 token'da 178ns, 1.000.000 token'da 191ns (0 ayirma,
// token sayisi 10.000 KAT artmisken arama suresi neredeyse sabit).
//
// UYARI (BOYUT): Aho-Corasick BELLEKTE Trie'den PAHALIDIR -- ayni 1M
// kayit icin trie ~65MB, otomat ~828MB olculdu (harf-harf agac vs
// etiket-etiket agac farki: her dugum burada otomatSimgeSayisi kadar
// int32 gecis tasir). Bu yuzden USOM gibi MILYONLARCA kaydi TASIYAN
// tehdit listeleri BURAYA DEGIL Trie'ye gider (bkz. trie.go); bu otomat
// yalnizca kullanicinin ELLE yazdigi marka kelimeleri icin -- gercekci
// olarak onlarca, en fazla birkac bin (olculdu: 100 token ~150KB,
// 1.000 token ~1,2MB).
//
// NEDEN GENERIC (Trie[T] ile AYNI DESEN): farkli "benzeri" kurallarinin
// farkli aksiyonlari (block/watch/deny) olabilir -- yalnizca "bir sey
// eslesti mi" (bool) yetmez, HANGI kuralin eslestigini bilmek gerekir.
// Birden fazla token AYNI metinde eslesirse ILK BULUNAN (soldan saga
// tarama sirasiyla) kazanir -- Trie'nin "en uzun sonek kazanir" kadar
// kesin olmasa da, gercekci kullanimda (marka kelimeleri COGUNLUKLA
// birbirini icermez) ayni sonucu verir ve DETERMINISTIKTIR.
//
// ES ZAMANLILIK: Trie ile AYNI sozlesme -- Kur() cagrildiktan sonra
// SALT OKUNUR, Bul() kilitsiz ve es zamanli guvenlidir. Guncelleme yeni
// bir Otomat insa edip isaretciyi atomik olarak takas ederek yapilir.
package domainmatch

import "strings"

// AsgariMarkaTokenUzunlugu, bir "marka kelimesi" token'inin bir otomata
// GUVENLE eklenebilecegi asgari uzunluk.
//
// NEDEN GEREKLI: Bul() token'i ALT DIZE olarak arar. "x" gibi tek
// karakterli bir token, PSL kimlik etiketi ("example" gibi, bkz. psl.go)
// icinde bile rastgele gecebilir ("e-X-ample") ve alakasiz her siteyi
// yakalardi. Bu esik, dnsfilter'in calisma-zamani "benzeri" otomati
// (setup.go) TARAFINDAN kullanilir.
const AsgariMarkaTokenUzunlugu = 3

// otomatSimgeSayisi, alfabedeki simge sayisi: a-z (26) + 0-9 (10) + "-"
// (1) + "gecersiz" kovasi (1) = 38. Aranan token'lar (markaTokenGecerliMi
// ile dogrulanmis) VE aranilan metin (KimlikEtiketi ile cikarilmis,
// zaten kucuk harfli bir DNS etiketi) bu kumenin DISINA HICBIR ZAMAN
// cikmaz -- "gecersiz" kovasi yalniz savunma amacli.
const otomatSimgeSayisi = 38

var otomatHarita [256]uint8

func init() {
	for i := range otomatHarita {
		otomatHarita[i] = otomatSimgeSayisi - 1 // "gecersiz" simge
	}
	for c := byte('a'); c <= 'z'; c++ {
		otomatHarita[c] = c - 'a'
	}
	for c := byte('0'); c <= '9'; c++ {
		otomatHarita[c] = 26 + (c - '0')
	}
	otomatHarita['-'] = 36
}

// otomatDugum, otomatin tek durumu.
//
// git[s] == -1, "bu simge icin HENUZ bir gecis tanimlanmadi" demektir
// (yalnizca Kur() calisana KADAR gecerli bir durum). Kur(), TANIMSIZ
// her gecisi fail baglantisinin karsiligiyla DOLDURUR ("dogrudan
// otomat" insasi) -- bu sayede Bul() arama DONGUSUNDE hicbir zaman -1
// ile karsilasmaz, dallanmasiz sabit-zamanli bir gecis yapar.
//
// varMi/deger, Trie.dugum ile AYNI sebepten AYRI alanlar: T'nin sifir
// degeri gecerli bir deger olabilir (orn. int 0) ve "deger yok" ile
// ayirt edilemezdi.
type otomatDugum[T any] struct {
	git   [otomatSimgeSayisi]int32
	fail  int32
	cikt  bool
	varMi bool
	deger T
}

func yeniOtomatDugum[T any]() otomatDugum[T] {
	var d otomatDugum[T]
	for i := range d.git {
		d.git[i] = -1
	}
	return d
}

// Otomat, Aho-Corasick durum makinesi.
type Otomat[T any] struct {
	dugumler []otomatDugum[T]
	sayac    int
	kuruldu  bool
}

// YeniOtomat, bos bir otomat baslatir (yalniz kok dugumle). Ekle ile
// token eklenir, Kur ile arama icin hazirlanir.
func YeniOtomat[T any]() *Otomat[T] {
	return &Otomat[T]{dugumler: []otomatDugum[T]{yeniOtomatDugum[T]()}}
}

// Ekle, otomata bir marka kelimesi ve degerini yerlestirir. Kucuk harfe
// cevrilir -- kullanicinin "Twitch" ya da "twitch" yazmasi AYNI kural
// olmali.
//
// Kur() cagrilmadan ONCE, istenildigi kadar cagrilabilir. Kur()
// cagrildiktan SONRA Ekle GUVENSIZDIR -- Trie.Ekle ile AYNI "insa
// edildikten sonra salt okunur" sozlesmesi.
func (o *Otomat[T]) Ekle(token string, deger T) {
	if o == nil {
		return
	}
	token = strings.ToLower(token)
	if token == "" {
		return
	}

	cur := int32(0)
	for i := 0; i < len(token); i++ {
		s := otomatHarita[token[i]]
		nxt := o.dugumler[cur].git[s]
		if nxt == -1 {
			o.dugumler = append(o.dugumler, yeniOtomatDugum[T]())
			nxt = int32(len(o.dugumler) - 1)
			o.dugumler[cur].git[s] = nxt
		}
		cur = nxt
	}
	if !o.dugumler[cur].varMi {
		o.sayac++
	}
	o.dugumler[cur].cikt = true
	o.dugumler[cur].varMi = true
	o.dugumler[cur].deger = deger
}

// Kur, basarisizlik baglarini BFS ile hesaplayip TANIMSIZ gecisleri
// fail hedefinin gecisiyle doldurarak "dogrudan otomat" insa eder.
// Bul(), Kur() cagrilmadan YANLIS (hep bulunamadi) sonuc dondurur --
// Ekle sonrasi Kur() cagrilmadigi surece otomat "hicbir sey eslesmiyor"
// guvenli varsayilaninda kalir.
func (o *Otomat[T]) Kur() {
	if o == nil {
		return
	}
	kuyruk := make([]int32, 0, len(o.dugumler))
	kok := &o.dugumler[0]
	for s := 0; s < otomatSimgeSayisi; s++ {
		if kok.git[s] == -1 {
			kok.git[s] = 0 // kok'ta tanimsiz gecis KOK'A doner
			continue
		}
		n := kok.git[s]
		o.dugumler[n].fail = 0
		kuyruk = append(kuyruk, n)
	}
	for i := 0; i < len(kuyruk); i++ {
		cur := kuyruk[i]
		failHedef := o.dugumler[cur].fail
		if o.dugumler[failHedef].cikt && !o.dugumler[cur].varMi {
			// Bu dugumun kendi degeri YOK ama fail zinciri uzerinden
			// ULASILAN daha KISA bir token BURADA da eslesir (Aho-
			// Corasick'in klasik "cikis birlestirme" adimi): "instagram"
			// tokeni varken "gram" da eklenmisse, "instagram" dugumu
			// fail zinciriyle "gram"a ulasir ve onun degerini devralir.
			o.dugumler[cur].cikt = true
			o.dugumler[cur].deger = o.dugumler[failHedef].deger
		}
		for s := 0; s < otomatSimgeSayisi; s++ {
			n := o.dugumler[cur].git[s]
			if n == -1 {
				o.dugumler[cur].git[s] = o.dugumler[failHedef].git[s]
				continue
			}
			o.dugumler[n].fail = o.dugumler[failHedef].git[s]
			kuyruk = append(kuyruk, n)
		}
	}
	o.kuruldu = true
}

// Bul, eklenen token'lardan HERHANGI BIRININ metinde ALT DIZE olarak
// gecip gecmedigini soyler; geciyorsa o token'in degerini doner. Birden
// fazla token eslesirse metinde SOLDAN SAGA ILK BULUNAN kazanir (bkz.
// paket yorumu). nil alici ve Kur() cagrilmamis otomat GUVENLI: ikisi
// de (sifir deger, false) doner.
//
// SIFIR BELLEK AYIRIR: domainmatch.Trie.Bul ile AYNI teknik -- dilim ya
// da yeni dize uretmeden, metnin bayt indeksleriyle TEK GECISTE yurur.
func (o *Otomat[T]) Bul(metin string) (T, bool) {
	var sifir T
	if o == nil || !o.kuruldu {
		return sifir, false
	}
	metin = strings.ToLower(metin)
	cur := int32(0)
	for i := 0; i < len(metin); i++ {
		cur = o.dugumler[cur].git[otomatHarita[metin[i]]]
		if o.dugumler[cur].cikt {
			return o.dugumler[cur].deger, true
		}
	}
	return sifir, false
}

// Sayi, otomata eklenmis BENZERSIZ token sayisi (Trie.Sayi ile ayni
// sozlesme: ayni token iki kez eklenirse bir kez sayilir).
func (o *Otomat[T]) Sayi() int {
	if o == nil {
		return 0
	}
	return o.sayac
}

// Package dnsfilter, politika kurallarini DNS cozumleme yolunda uygular.
//
// ZINCIRDEKI YERI: querylog -> dnsfilter -> cache -> forward
//
//   - querylog ONDE, cunku cache'ten karsilanan sorgulari da gormeli.
//   - dnsfilter cache'ten ONCE, cunku engellenen sorgu cache'e ve
//     forward'a hic gitmemeli.
//
// KARARI YUKARI TASIMA: kayda karari querylog yaziyor ama karari bu paket
// veriyor. Go context'i asagi aktigi icin querylog ctx'e bir isaretci
// koyuyor, buradaki kod onun icine yaziyor (bkz. internal/karar).
//
// ALTIN KURAL KORUNUYOR: bu yolda veritabani sorgusu, ag cagrisi ya da
// kilit YOK. Kurallar bellekte bir tree'de duruyor ve degisiklikte
// atomik olarak takas ediliyor.
//
// # ONCELIK SOZLESMESI (kanit tabanli denetim sonrasi yazildi)
//
// Bir sorgu icin HANGI kuralin uygulanacagini belirleyen TUM kurallar
// burada toplu: dagitilmis yorumlar zamanla sozlesmeden sapabilir, bu
// yuzden "kesin dogru" olan TEK yer burasidir. Kod bu sozlesmeYLE
// CELISIRSE kod hatalidir.
//
//  1. KATMAN SIRASI (cozumleKapsamda), en ozgulden en genele:
//     a. tekil alan adi kurali -- kullanicinin KENDI yazdigi (trie, en
//     uzun sonek kazanir)
//     b. "benzeri" kuralinin BILINEN SERVIS genislemesi (ayri trie,
//     BenzeriBilinenDomainleri -- bkz. o alanin yorumu, (a) ile ASLA
//     ayni anahtara yazilmaz)
//     c. "benzeri" (marka kelimesi) kurali, alt dize aramasi (otomat)
//     d. servis kurali
//     e. kategori kurali
//     Bir ust katmanda eslesme varsa alt katmanlar HIC denenmez.
//
//  2. KAPSAM SIRASI (kapsamSirasi), katman sirasindan BAGIMSIZ, DAHA
//     ONCE uygulanir: cihaza ozel kurallar (kapsam_tipi=cihaz) -> cihazin
//     grubuna ait kurallar (varsa) -> global. Her kapsamin KENDI icinde
//     yukaridaki 4 katman sirasiyla denenir; bir kapsamda HICBIR katmanda
//     eslesme yoksa bir SONRAKI (daha genel) kapsama gecilir.
//
//  3. ESLEME MODU (yalniz domain kurallari, esleme alani):
//     - "tam": sorgu hedefle BIREBIR ayniysa uygulanir. Sorgu bir alt
//     alan adiysa BU KURAL O SORGUYA HIC UYGULANMAZ -- ama trie'deki
//     DAHA GENEL bir kural (varsa) hala denenir (bkz. domainmatch.BulUygun).
//     Yani "ornek.com bloklu, cdn.ornek.com'a tam/allow istisnasi" kurulumunda
//     "a.cdn.ornek.com" istisnanin ALTINDA kalir ve YINE ENGELLIDIR --
//     istisna yalnizca KENDI tam adini acar, altindaki her seyi degil.
//     - "alt_alan_adlari" (varsayilan): hedef VE tum alt alan adlari.
//     - "benzeri": hedef bir ALAN ADI degil bir MARKA KELIMESI'dir; o
//     kelime PSL kimlik etiketinde (kayitli-alan etiketi) GECEN her
//     sorguyu kapsar -- hangi uzantida olursa olsun. Marka BILINEN bir
//     servisse (katalogda kendi domainleri varsa) o domainler AYRICA
//     (ek olarak, YERINE DEGIL) trie'ye eklenir; bu yalnizca bilinen
//     domainler icin daha ozgul/hizli bir yol saglar, alt dize aramasini
//     ASLA DEVRE DISI BIRAKMAZ. Kapsam boylece yalnizca BUYUYEBILIR --
//     bir katalog guncellemesi kullanicinin koydugu bir engeli KISMEN
//     dahi KALDIRAMAZ (bkz. TestBenzeriKuralininKapsamiKatalogGuncellemesiyleKuculmez).
//
//  4. CNAME ZINCIRI (cevabiZincirIleGonder, cname.go): yalnizca SORGUNUN
//     KENDI karari KESIN DEGILKEN devreye girer. "Kesin" = block/deny
//     (ServeDNS zaten bu fonksiyona hic girmeden doner) VEYA kullanicinin
//     BU SORGU icin yazdigi acik bir kuralla varilan "allow" (KuralID
//     dolu) -- boyle bir istisna zincir taramasindan MUAFTIR, aksi halde
//     Allow'un siddeti (0) her zincir eslesmesinden dusuk kalip acik
//     istisnayi ezerdi (bkz. TestCnameZinciriAcikIstisnaAyniServisinCdnindenEtkilenmez).
//     Geriye kalan KARARSIZ durumlarda (kural yok/varsayilan izin, ya da
//     watch) TUM zincir taranir ve EN KISITLAYICI (Block > Deny > Watch >
//     Allow, bkz. internal/karar.Siddet) sonucu bulunur; bu sonuc
//     sorgunun kendi karariNI YALNIZCA DAHA KISITLAYICIYSA degistirir.
//     Aksiyon degisse BILE siniflandirma (kategori/servis) SORGUNUN
//     KENDISINDEN gelmeye devam eder -- sorgu zaten siniflandirilmissa bu
//     bilgi zincir hedefinin (cogu zaman siniflandirilmamis bir ara
//     halka) BOS degeriyle SESSIZCE SILINMEZ; yalnizca sorgu hic
//     siniflandirilmamissa zincir hedefinin siniflandirmasina dusulur
//     (bkz. TestCnameZinciriSiniflandirmayiSadeceKisitlayiciKararEzer).
//
//  5. ONCELIK ALANI (storage.Kural.Oncelik) KARAR MOTORUNU ETKILEMEZ.
//     Panelde surukle-birak yalnizca GORSEL/liste sirasidir. BilinclI
//     bir tercih: (a) ayni (hedef_tipi, hedef, kapsam_tipi, kapsam)
//     ikilisi icin veritabaninda BENZERSIZLIK KISITI var (idx_kural_hedef),
//     yani DOGRUDAN yazilan iki FARKLI kural asla ayni trie anahtarina
//     carpismaz -- bir "eskisi mi yenisi mi kazanir" sorusu hic OLUSMAZ.
//     Bu kisit "benzeri" kuralinin KENDI hedefini (orn. "instagram")
//     kapsar, o kuralin URETTIGI katalog genislemesini (orn.
//     "instagram.com") DEGIL -- o yuzden genisleme AYRI bir trie'de
//     tutulur (bkz. BenzeriBilinenDomainleri yorumu); aksi halde
//     store.Kurallar()'in ORDER BY oncelik siralamasi trie yukleme
//     sirasini degistirir, "son yuklenen kazanir" yoluyla Oncelik'i
//     ARKA KAPIDAN karar motoruna sizdirirdi (bkz.
//     TestBenzeriBilinenServisGenislemesiAcikIstisnayiEzmez -- bu sizinti bulunup
//     KAPATILDI). (b) FARKLI hedefler arasindaki oncelik zaten yukaridaki
//     1-5 numarali kurallarla TAM ve TUTARLI sekilde belirleniyor.
//     Oncelik'i AYRICA bir karar ekseni yapmak sozlesmeyi
//     BASITLESTIRMEK yerine KARMASIKLASTIRIRDI.
package dnsfilter

import (
	"context"
	"net"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/coredns/coredns/plugin"
	clog "github.com/coredns/coredns/plugin/pkg/log"
	"github.com/coredns/coredns/request"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/internal/state"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// simdiIcinde, "su an" icin gosterge -- testler Europe/Istanbul disinda
// sabit bir zamana ihtiyac duydugunda degistirir (bkz.
// dnsfilter/testler_test.go). Uretimde time.Now.
var simdiIcinde = time.Now

var log = clog.NewWithPlugin("dnsfilter")

// pslOrnegi, "benzeri" kurallari icin KIMLIK ETIKETI cikaran tek ornek.
// PAKET DUZEYINDE: PSL verisi gomulu ve statik (acilis yapilandirmasina
// bagli degil), her kurallariYukle cagrisinda yeniden ayristirmaya
// gerek yok -- bkz. domainmatch/psl.go.
var pslOrnegi = domainmatch.YeniPSL()

// engellenenTTL, engelleme cevaplarinin yasam suresi.
//
// KISA (30 sn) BILEREK: kullanici panelden bir kurali kaldirdiginda etki
// hizlica gorunmeli. Uzun bir TTL, istemci onbelleginde dakikalarca
// "site yok" olarak kalirdi ve kullanici kurali kaldirmasina ragmen
// siteye giremezdi -- "panelde sildim ama olmadi" deneyimi.
//
// IKI YERDE de kullaniliyor: deny cevabindaki A/AAAA kaydinin TTL'i ve
// block cevabindaki SOA'nin MINIMUM alani (negatif onbellek suresi,
// RFC 2308). Ikisi ayni olmali ki block ve deny ayni hizda geri donsun.
const engellenenTTL = 30

// DNSFilter, eklentinin kendisi.
type DNSFilter struct {
	Next plugin.Handler

	// UyariIP / UyariIPv6, "deny" aksiyonunun dondurecegi adresler.
	// Bu adreste kucuk bir HTTP sunucusu uyari sayfasini sunar.
	//
	// UyariIP bos ise deny, block gibi davranir (NXDOMAIN): sessizce
	// izin vermek, "engelledim" denen bir kurali fiilen etkisiz
	// birakmak olurdu.
	UyariIP   net.IP
	UyariIPv6 net.IP

	// IpucuSiyir, HTTPS/SVCB (tip 65/64) cevaplarindaki ipv4hint/ipv6hint
	// parametrelerini cevap istemciye gitmeden CIKARIR (bkz. cname.go
	// ipucuSiyir). VARSAYILAN ACIK.
	//
	// NEDEN: bu ipuclari istemcinin (tarayici/isletim sistemi) o alan adi
	// icin AYRI bir A/AAAA sorgusu YAPMADAN dogrudan bir IP'ye
	// baglanmasina izin verir (RFC 9460, tam da bu performans icin
	// tasarlandi). IKI sonucu var: (1) o baglanti bizim
	// gorunurlugumuzun/kurallarimizin DISINDA kalir -- kanit tabanli
	// denetimde bulundu (bkz. docs/denetim-2026-09-02.md §6.0): gercek
	// trafikte sorgularin %41'i HTTPS tipiydi ve bunlarin HICBIRINDE
	// cevap IP'si kayda gecmedi (querylog yalniz A/AAAA topluyor); (2)
	// ipucu siyrilinca istemci GERCEK bir A/AAAA sorgusu yapmak ZORUNDA
	// kalir -- bu sorgu hem kurallarimizdan GECER hem normal sekilde
	// KAYDA GECER, yani ayni degisiklik hem gorunurluk kor noktasini hem
	// bu spesifik atlatma yolunu KAPATIR.
	IpucuSiyir bool

	// EchSiyir, HTTPS/SVCB cevaplarindaki "ech" (Encrypted Client Hello,
	// RFC 9460 SvcParam key=5) parametresini cevap istemciye gitmeden
	// CIKARIR (bkz. cname.go ipucuSiyir). VARSAYILAN ACIK.
	//
	// NEDEN: ECH, TLS 1.3'un SNI'ı (baglanilan sunucu adini) bile
	// SIFRELEYEN bir uzantisi -- yalnizca DNS seviyesinde engelleme
	// atlatmasi degil, gelecekteki M8'in (paket dinleyerek SNI dogrulama)
	// temel varsayimini da kirar: ECH acikken paket dinleyerek "gercekten
	// hangi siteye baglanildi" GORULEMEZ. Bu parametre cevaptan
	// cikarilirsa istemci ECH'i ETKINLESTIREMEZ, TLS ClientHello'daki SNI
	// DUZ METIN kalir -- orijinal proje planinin M7 Adim 3'u tam olarak
	// buydu (bkz. proje-kilavuzu.md), simdiye kadar hic uygulanmamisti.
	EchSiyir bool

	// durum, kurallar ve siniflandirmalarin DEGISMEZ anlik goruntusu.
	// Salt okunur kabul edilir; guncelleme yeni bir kume insa edip
	// isaretciyi takas ederek yapilir. Bu sayede DNS yolu kilit beklemez.
	//
	// Neden hepsi TEK isaretcide: kurallar ile siniflandirmalar birlikte
	// karar uretiyor. Ayri ayri takas edilselerdi bir sorgu YENI kurallari
	// ESKI siniflandirmayla eslestirebilir ve gecici olarak yanlis karar
	// verebilirdi (orn. kategori kurali yazildi ama o kategoriyi tasiyan
	// alan adlari henuz yuklenmedi).
	durum atomic.Pointer[FiltreDurumu]
}

// Siniflandirma, bir alan adinin kategori ve platform bilgisi.
type Siniflandirma struct {
	Kategori string
	ServisID string
}

// kapsamGlobal, dogrudan bir cihaz/gruba baglanmamis kurallarin anahtari.
const kapsamGlobal = "global"

// FiltreDurumu, DNS yolunda karar uretmek icin gereken her seyin
// degismez anlik goruntusu.
//
// Kurallar UC AYRI hedef tipine gore ayrilmis, cunku ozgullukleri farkli
// ve cozumleme sirasi buna dayaniyor:
//
//	tekil alan adi > servis > kategori > izin
//
// Alan adi kurallari trie'de (sonek eslesmesi gerekiyor: instagram.com
// kurali www.instagram.com'u da kapsamali). Servis ve kategori kurallari
// duz map: hedefleri sonek degil, kimlik.
//
// Uc harita da AYRICA kapsama gore anahtarlanmis ("global", "cihaz:<ip>",
// "grup:<ad>"): eslesme cihaz > grup > global sirasiyla denenir, her
// kapsamin kendi icinde yukaridaki ozgulluk sirasi gecerli. Anahtar
// haritada yoksa o kapsamda hic kural yok demektir -- domainmatch.Trie(nil)
// ve nil map okumasi guvenli, ekstra kontrol gerekmez.
type FiltreDurumu struct {
	Kurallar          map[string]*domainmatch.Trie[storage.Kural]
	Siniflandirmalar  *domainmatch.Trie[Siniflandirma]
	ServisKurallari   map[string]map[string]storage.Kural
	KategoriKurallari map[string]map[string]storage.Kural

	// BenzeriOtomatlari, "benzeri" (marka kelimesi) kurallari icin kapsam
	// basina Aho-Corasick otomati -- ALT DIZE aramasi, token BILINEN bir
	// servise karsilik gelsin ya da gelmesin HER ZAMAN buraya girer (bkz.
	// kurallariYukle, TestBenzeriKuralininKapsamiKatalogGuncellemesiyleKuculmez).
	//
	// Aranan metin sorgunun TAMAMI DEGIL, PSL ile cikarilan KIMLIK
	// ETIKETIDIR (bkz. pslOrnegi, cozumleKapsamda) -- "mail.google.com"
	// sorgusunda "mail" tokeni aranmiyor, yalniz "google" aranan alan.
	BenzeriOtomatlari map[string]*domainmatch.Otomat[storage.Kural]

	// BenzeriBilinenDomainleri, "benzeri" token'i BILINEN bir servis
	// kimligiyle BIREBIR ayniysa (orn. "instagram") o servisin KENDI
	// katalog alan adlari icin kapsam basina AYRI bir trie. Yalnizca
	// bilinen domainler icin BenzeriOtomatlari'na ek, daha ozgul/hizli bir
	// eslesme yolu -- otomati ASLA devre disi birakmaz.
	//
	// NEDEN Kurallar TRIE'SINDEN AYRI (kanit tabanli denetimde bulundu,
	// bkz. TestBenzeriBilinenServisGenislemesiAcikIstisnayiEzmez): ayni trie'ye
	// yazilsaydi, kullanicinin AYNI alan adi icin yazdigi GERCEK bir kural
	// (orn. "instagram.com'a acik istisna") ile bu OTOMATIK katalog
	// genislemesi AYNI anahtara carpisir, "son yuklenen kazanir" olurdu --
	// depo (storage.KuralEkle) iki FARKLI DB satirinin ayni hedefe
	// carpismasini engeller (idx_kural_hedef) ama bu ikisi FARKLI DB
	// satirlaridir (biri hedef="instagram" biri hedef="instagram.com"),
	// o kisit burada devreye girmez. Ayri trie bu carpismayi YAPISAL olarak
	// imkansiz kilar: cozumleKapsamda ONCE Kurallar'a (kullanicinin KENDI
	// yazdigi kural) bakar, yalnizca orada eslesme yoksa buraya duser.
	BenzeriBilinenDomainleri map[string]*domainmatch.Trie[storage.Kural]

	// CihazGruplari, client_ip -> grup. Cihazin grubu yoksa (haritada
	// yoksa) eslesme dogrudan global'e duser.
	CihazGruplari map[string]string

	// ZamanPlanlari, zaman planlarinin GLOBAL (kapsamdan bagimsiz)
	// haritasi -- bir plan tanimi hangi kapsamdan sorgulanirsa
	// sorgulansin AYNI. bkz. kuralZamanAktif.
	ZamanPlanlari map[int64]storage.ZamanPlani

	// Olcum, BU anlik goruntunun sayimlari (kac kural, trie kac dugum,
	// yukleme ne kadar surdu) -- OlcumuHesapla ile YUKLEME ANINDA bir
	// kez doldurulur. bkz. o fonksiyonun yorumu.
	Olcum state.KuralMotoruDurumu
}

// OlcumuHesapla, anlik goruntunun sayimlarini hesaplayip Olcum alanina
// yazar. kurallariYukle (setup.go) ve testlerin durumla yardimcisi
// (testler_test.go) IKISI DE bunu cagirir -- sayim mantigi iki yerde
// tekrarlansaydi zamanla ayrisir, testler gercek davranisi kanitlamazdi
// (durumla'nin kendi yorumundaki AYNI uyari).
//
// SAYIM NEDEN BURADA, MotorOlcumu() ICINDE DEGIL: Trie.DugumSayisi()
// agaci bastan sona gezen O(dugum) bir yuruyus. 1M kayitlik bir trie'de
// (olculdu: 1.015.009 dugum, bkz. docs/mimari-denetim-2026-09-06.md
// bolum 3.1) bunu panelin her /api/health istegine baglamak ucu on/yuz
// milisaniyeye cikarirdi. Anlik goruntu ZATEN DEGISMEZ, bu yuzden sayim
// bir kez hesaplanip tasinabilir -- okuma tarafi bedava olur.
func (d *FiltreDurumu) OlcumuHesapla(yukleme time.Duration) {
	if d == nil {
		return
	}
	o := state.KuralMotoruDurumu{
		Siniflandirma: d.Siniflandirmalar.Sayi(),
		TrieDugum:     d.Siniflandirmalar.DugumSayisi(),
		SonYuklemeMS:  float64(yukleme.Microseconds()) / 1000,
	}
	for _, t := range d.Kurallar {
		o.AlanAdiKurali += t.Sayi()
		o.TrieDugum += t.DugumSayisi()
	}
	for _, t := range d.BenzeriBilinenDomainleri {
		// Sayi() BILEREK toplanmiyor: buradaki kayitlar kullanicinin
		// yazdigi kural DEGIL, "benzeri" kuralinin katalog genislemesi
		// (bkz. BenzeriBilinenDomainleri yorumu). Kural olarak sayilsalardi
		// panel bir tek kurali yuzlerce kural gibi gosterirdi. Dugumleri
		// ise sayiliyor: bellekte gercekten yer kapliyorlar.
		o.TrieDugum += t.DugumSayisi()
	}
	for _, m := range d.ServisKurallari {
		o.ServisKurali += len(m)
	}
	for _, m := range d.KategoriKurallari {
		o.KategoriKurali += len(m)
	}
	for _, a := range d.BenzeriOtomatlari {
		o.BenzeriKurali += a.Sayi()
	}
	d.Olcum = o
}

// bosGlobalDurum, yalnizca global kapsamda bos koleksiyonlarla baslayan
// bir FiltreDurumu kurar. Ilk acilis (setup.go) VE testler bunu kullanir.
func bosGlobalDurum() *FiltreDurumu {
	return &FiltreDurumu{
		Kurallar:                 map[string]*domainmatch.Trie[storage.Kural]{kapsamGlobal: domainmatch.Yeni[storage.Kural]()},
		Siniflandirmalar:         domainmatch.Yeni[Siniflandirma](),
		ServisKurallari:          map[string]map[string]storage.Kural{kapsamGlobal: {}},
		KategoriKurallari:        map[string]map[string]storage.Kural{kapsamGlobal: {}},
		BenzeriOtomatlari:        map[string]*domainmatch.Otomat[storage.Kural]{kapsamGlobal: domainmatch.YeniOtomat[storage.Kural]()},
		BenzeriBilinenDomainleri: map[string]*domainmatch.Trie[storage.Kural]{kapsamGlobal: domainmatch.Yeni[storage.Kural]()},
		CihazGruplari:            map[string]string{},
		ZamanPlanlari:            map[int64]storage.ZamanPlani{},
	}
}

func (f *DNSFilter) Name() string { return "dnsfilter" }

// DurumuAyarla, yeni kural + siniflandirma kumesini ATOMIK olarak
// devreye alir.
//
// Devam eden sorgular eski kumeyi kullanmayi surdurur (kendi isaretci
// kopyalariyla) ve guvenle biterler; sonraki sorgular yeni kumeyi gorur.
func (f *DNSFilter) DurumuAyarla(d *FiltreDurumu) {
	if f == nil {
		return
	}
	f.durum.Store(d)
}

// bosDurum, hicbir sey eslestirmeyen anlik goruntu. Durum hic
// ayarlanmadiysa (acilisin ilk anlari, veritabani gec aciliyor) DNS
// calismaya devam etmeli -- "varsayilan izin" ilkesinin karsiligi.
var bosDurum = &FiltreDurumu{}

func (f *DNSFilter) suankiDurum() *FiltreDurumu {
	if f == nil {
		return bosDurum
	}
	if d := f.durum.Load(); d != nil {
		return d
	}
	return bosDurum
}

// MotorOlcumu, o an yuklu anlik goruntunun sayimlarini doner (panelin
// /api/health ucu icin, bkz. state.KuralMotoruDurumu).
//
// BEDAVA OKUMA: sayim yukleme aninda hesaplanip anlik goruntude
// tasindigi icin (bkz. OlcumuHesapla) burada hicbir agac gezilmiyor --
// tek bir atomik isaretci okumasi.
//
// nil alici ve durumu hic ayarlanmamis motor GUVENLI: panel acilisin ilk
// anlarinda (veritabani gec acilirken) bu ucu cagirabilir.
func (f *DNSFilter) MotorOlcumu() state.KuralMotoruDurumu {
	return f.suankiDurum().Olcum
}

// KuralSayisi, o an yuklu GLOBAL kapsamdaki tekil alan adi kurali sayisi
// (log icin -- cihaz/grup kapsamli kurallar dahil degil).
func (f *DNSFilter) KuralSayisi() int {
	t := f.suankiDurum().Kurallar[kapsamGlobal]
	if t == nil {
		return 0
	}
	return t.Sayi()
}

func (f *DNSFilter) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	st := request.Request{W: w, Req: r}
	d := f.suankiDurum()
	qname := st.Name()

	// Siniflandirma kural bulunmasa BILE kayda gecer: panelin kategori
	// dagilimi buna dayaniyor ve kullanicinin engelleme yapmadan once
	// "nerede vakit geciriliyor" gorebilmesi gerekiyor.
	sinif, _ := d.Siniflandirmalar.Bul(qname)

	kural, varMi := d.cozumle(qname, sinif, st.IP())
	if !varMi {
		// Kural yok: varsayilan izin. Projenin acik kurali "hicbir alan
		// adi bastan engelli degil" -- engelleme YALNIZCA kullanici
		// kararidir. Yine de cevaba (CNAME zincirine) bakmadan gecemeyiz --
		// bkz. cevabiZincirIleGonder.
		sorgununKarari := f.karariYaz(ctx, karar.Allow, storage.Kural{}, sinif)
		return f.cevabiZincirIleGonder(ctx, w, r, st, d, sorgununKarari)
	}

	var sorgununKarari karar.Karar
	switch kural.Aksiyon {
	case karar.Block:
		f.karariYaz(ctx, karar.Block, kural, sinif)
		return f.nxdomain(st)

	case karar.Deny:
		f.karariYaz(ctx, karar.Deny, kural, sinif)
		return f.yonlendir(st)

	case karar.Watch:
		// Aksiyon YOK: yalnizca kayitta etiketlenir. Gorunurluk amacli --
		// "bu alan adini izliyorum" demenin sorguyu bozmadan yolu.
		sorgununKarari = f.karariYaz(ctx, karar.Watch, kural, sinif)

	default:
		// "allow" (istisna kurali) ve bilinmeyen degerler. Bilinmeyen bir
		// aksiyonda IZIN VERIYORUZ: depo katmani gecersiz aksiyonu zaten
		// reddediyor, buraya duserse veri bozulmasi demektir ve o durumda
		// interneti kesmek yanlis taraf olurdu.
		if kural.Aksiyon != karar.Allow {
			log.Warningf("bilinmeyen aksiyon %q (kural id=%d, hedef=%q); izin verildi",
				kural.Aksiyon, kural.ID, kural.Hedef)
		}
		sorgununKarari = f.karariYaz(ctx, karar.Allow, kural, sinif)
	}

	// Block/Deny disindaki her yolda (kural yok / watch / allow) cevap
	// bize ulasacak -- CNAME zincirini de kontrol etmeden istemciye
	// gecirmeyelim (bkz. cevabiZincirIleGonder).
	return f.cevabiZincirIleGonder(ctx, w, r, st, d, sorgununKarari)
}

// cozumle, bir sorgu icin gecerli kurali bulur.
//
// KAPSAM SIRASI (Dilim 4): cihaza ozel kural -> cihazin grubuna ait kural
// (cihazin grubu yoksa atlanir) -> global. HER KAPSAMIN KENDI ICINDE en
// ozgul kazanir:
//
//  1. tekil alan adi kurali  (instagram.com -> engelle, "eslittir"/"tumu")
//  2. benzeri (marka) kurali (instagram     -> engelle, bilinmeyen TLD'ler dahil)
//  3. servis kurali          (instagram    -> engelle)
//  4. kategori kurali        (sosyal_medya -> engelle)
//  5. kural yok              -> bir sonraki kapsama gec
//
// Boylece "sosyal medyayi engelle ama Instagram serbest kalsin" ya da
// "Instagram engelli ama cdninstagram.com serbest" gibi istisnalar tek
// bir kural eklenerek kurulabiliyor.
//
// Alan adi kurallari trie'den geliyor ve zaten kendi icinde en uzun
// soneki secmis oluyor (bkz. domainmatch). Trie'nin doner eslesmesi HER
// ZAMAN sonek temelli (alt alan adlari dahil); "tam" esleme secen bir
// kural icin sorgunun hedefle BIREBIR ayni olmasi ayrica dogrulanir --
// degilse (orn. hedef twitch.tv, sorgu www.twitch.tv) bu katmanda "kural
// yok" sayilip bir sonraki katmana (servis/kategori/kapsam) dusulur.
func (d *FiltreDurumu) cozumle(qname string, sinif Siniflandirma, clientIP string) (storage.Kural, bool) {
	for _, kapsam := range d.kapsamSirasi(clientIP) {
		if k, ok := d.cozumleKapsamda(qname, sinif, kapsam); ok {
			return k, true
		}
	}
	return storage.Kural{}, false
}

// kapsamSirasi, bir istemci icin denenecek kapsam anahtarlarini EN
// OZGULDEN baslayarak doner: cihaz -> grup (varsa) -> global.
func (d *FiltreDurumu) kapsamSirasi(clientIP string) []string {
	sira := make([]string, 0, 3)
	if clientIP != "" {
		sira = append(sira, "cihaz:"+clientIP)
		if grup, ok := d.CihazGruplari[clientIP]; ok && grup != "" {
			sira = append(sira, "grup:"+grup)
		}
	}
	sira = append(sira, kapsamGlobal)
	return sira
}

func (d *FiltreDurumu) cozumleKapsamda(qname string, sinif Siniflandirma, kapsam string) (storage.Kural, bool) {
	// BulUygun (Bul DEGIL): "tam" eslemeli bir kural sorguyla birebir
	// tutmuyorsa o kayit ATLANIP daha genel kuralla devam edilmeli.
	// Duz Bul yalnizca en ozgul kaydi donduruyordu; sonucta "ornek.com
	// engelli, cdn.ornek.com istisna (tam)" kurulumunda
	// "a.cdn.ornek.com" hicbir kurala carpmadan SERBEST kaliyordu.
	//
	// Kurallar (kullanicinin KENDI yazdigi) ile BenzeriBilinenDomainleri
	// (benzeri kuralinin katalog genislemesi) AYRI trie'ler (carpisma
	// onlemi, bkz. BenzeriBilinenDomainleri yorumu) -- ama "en uzun sonek
	// kazanir" ilkesi bu ikisi ARASINDA da gecerli olmali, yoksa
	// kullanicinin DAHA GENEL bir kurali (orn. "akamai.net" allow)
	// genislemenin DAHA OZGUL bir kaydini (orn. "instagram-cdn.akamai.net"
	// block) HER ZAMAN ezer, ozgulluk sirasi TERSINE doner (kanit tabanli
	// denetimde bulundu, bkz. TestBenzeriBilinenGenislemeDahaGenelKullaniciKuraliniOzgullukleEzer).
	// Derinlikler ESITSE (ayni TAM alan adi -- DENETIM-1 senaryosu)
	// kullanicinin KENDI kurali kazanir: asagidaki ">" (">=" DEGIL) bunu
	// saglar.
	kOzel, dOzel, okOzel := d.Kurallar[kapsam].BulUygunDerinlik(qname, kuralUygulanabilir)
	if kGenisleme, dGenisleme, okGenisleme := d.BenzeriBilinenDomainleri[kapsam].BulUygunDerinlik(qname, nil); okGenisleme && (!okOzel || dGenisleme > dOzel) {
		kOzel, okOzel = kGenisleme, true
	}
	if okOzel {
		return kOzel, true
	}
	// "benzeri" alt dize katmani: bilinen-domain trie'sinden DAHA GENEL
	// ama servis/kategoriden DAHA OZGUL. Aranan metin sorgunun TAMAMI
	// degil PSL ile cikarilan KIMLIK ETIKETI -- "mail.google.com" icin
	// "google", "video-edge.twitch.qql" icin "twitch". Boylece "mail" gibi
	// bir token yanlislikla her mail.* alt alan adini yakalamaz (bkz.
	// filter.go BenzeriOtomatlari yorumu).
	if otomat := d.BenzeriOtomatlari[kapsam]; otomat != nil {
		if etiket := pslOrnegi.KimlikEtiketi(qname); etiket != "" {
			if k, ok := otomat.Bul(etiket); ok {
				return k, true
			}
		}
	}
	if sinif.ServisID != "" {
		if k, ok := d.ServisKurallari[kapsam][sinif.ServisID]; ok && d.kuralZamanAktif(k) {
			return k, true
		}
	}
	if sinif.Kategori != "" {
		if k, ok := d.KategoriKurallari[kapsam][sinif.Kategori]; ok && d.kuralZamanAktif(k) {
			return k, true
		}
	}
	return storage.Kural{}, false
}

// kuralZamanAktif, verilen kuralin SU AN aktif olup olmadigini soyler.
// ZamanPlaniID nil ise (cogu kural) HER ZAMAN true -- mevcut davranis
// degismedi. Plan cozulemezse (pratikte erisilemez, bkz.
// storage.ZamanPlaniSil'in kullanim kontrolu) fail-safe PASIF sayilir --
// "bilinmeyen zaman plani = kisitlama uygulanamaz" ilkesi.
func (d *FiltreDurumu) kuralZamanAktif(k storage.Kural) bool {
	if k.ZamanPlaniID == nil {
		return true
	}
	plan, ok := d.ZamanPlanlari[*k.ZamanPlaniID]
	if !ok {
		return false
	}
	return plan.AktifMi(simdiIcinde())
}

// kuralUygulanabilir, trie'den gelen bir kaydin bu sorguya GERCEKTEN
// uygulanip uygulanamayacagini soyler ("tam" esleme icin). hedef zaten
// storage.hedefiNormallestir ile normallestirilmis halde saklaniyor
// (kucuk harf, sondaki nokta atilmis). domainmatch.BulUygun'a PAKET
// DUZEYINDE fonksiyon olarak geciliyor (kapanis degil) -- sicak yolda
// ek ayirma olmasin diye.
//
// ad, BulUygun tarafindan zaten domainmatch.Normalize ile normallestirilmis
// qname'dir -- storage.hedefiNormallestir ile AYNI sonucu uretir (bkz.
// domainmatch/trie.go Normalize yorumu), yani burada AYRICA bir karsilastirma
// duzeltmesi gerekmez.
func kuralUygulanabilir(k storage.Kural, ad string) bool {
	return k.Esleme != "tam" || ad == k.Hedef
}

// karariYaz, karari ctx tasiyicisina isler (varsa) VE HER ZAMAN ayni
// degeri DONER -- tasiyici yoksa (querylog zincirde degil) yazma
// sessizce gecer, filtreleme yine calisir, ama DONUS DEGERI degismez.
//
// NEDEN DONUS DEGERI DE VAR (kanit tabanli denetimde bulundu, bkz.
// TestTasiyiciYokkenCalisir): cevabiZincirIleGonder
// sorgunun KENDI kararini bilmesi gerekiyor (acik bir "allow" istisnasi
// zincir taramasindan MUAF, bkz. cname.go). Onceki surum bunu
// karar.Oku(ctx) ile GERI OKUYORDU -- ama ctx'teki tasiyici SADECE
// LOGLAMA icin var olan, OPSIYONEL bir yan kanal (bkz. internal/karar
// paket yorumu: "sifir degeri karar verilmedi demektir"). Sonuc: querylog
// zincirde degilken (ya da dnsfilter tek basina kullanilirken) AYNI kural
// + AYNI sorgu FARKLI bir DNS cevabi doner hale geliyordu -- filtreleme
// KARARI, loglama icin var olan opsiyonel bir mekanizmaya BAGIMLI
// olmustu. Artik ServeDNS bu donus degerini DOGRUDAN (ctx'e gitmeden)
// cevabiZincirIleGonder'e aktariyor; ctx yalniz LOGLAMA icin yaziliyor.
//
// CTX UZERINDEN, w UZERINDEN DEGIL (bkz. internal/karar paket yorumu,
// Grup 7.1): coredns'in kendi plugin.NextOrFailure'i w'yi HER hopta
// kendi pluginWriter'iyla sarmaladigi icin w'ye tur dogrulamasi
// GUVENILMEZ -- yalnizca ctx katmanlardan DEGISMEDEN gecer.
func (f *DNSFilter) karariYaz(ctx context.Context, aksiyon string, kural storage.Kural, sinif Siniflandirma) karar.Karar {
	sonuc := karar.Karar{Aksiyon: aksiyon, Kategori: sinif.Kategori, Servis: sinif.ServisID}
	if kural.ID != 0 {
		sonuc.KuralID = strconv.FormatInt(kural.ID, 10)
	}

	if k := karar.Oku(ctx); k != nil {
		k.Aksiyon = sonuc.Aksiyon
		k.Kategori = sonuc.Kategori
		k.Servis = sonuc.Servis
		k.KuralID = sonuc.KuralID
	}
	return sonuc
}

// nxdomain, "bu alan adi yok" cevabi yazar.
//
// WriteMsg kullaniliyor, ham Write DEGIL: querylog'un recorder'i yalnizca
// WriteMsg'i sarmaliyor; ham yazimda kayit rcode ve cevap alanlari eksik
// kalirdi (bkz. querylog/querylog.go:recorder.Write yorumu -- o yorum tam
// da bu eklentiyi ongorerek yazilmisti).
func (f *DNSFilter) nxdomain(st request.Request) (int, error) {
	r := st.Req
	m := new(dns.Msg)
	m.SetRcode(r, dns.RcodeNameError)
	m.Authoritative = true

	// NEGATIF ONBELLEK SURESI: NXDOMAIN'in ne kadar hatirlanacagi
	// AUTHORITY bolumundeki SOA kaydinin MINIMUM alanindan gelir
	// (RFC 2308). SOA KOYMAZSAK cozumleyici kendi varsayilanini kullanir
	// ve bu dakikalar surebilir -- kullanici kurali panelden kaldirsa
	// bile siteye giremez ve "sildim ama olmadi" der.
	//
	// A/AAAA cevaplarindaki TTL ile ayni kisa sureyi kullaniyoruz ki
	// block ve deny AYNI hizda geri donsun.
	m.Ns = []dns.RR{engellemeSOA(r.Question[0].Name)}

	// EDNS0: istemci OPT kaydi gonderdiyse cevaba da EKLENMELI (RFC 6891) --
	// eklenmezse katı bir cozumleyici cevabimizi "beklenmedik" bulup
	// yanlis islerdi (bkz. CoreDNS'in kendi eklentilerinin AYNI deseni,
	// orn. core/plugin/template). Istemci EDNS0 gondermediyse SizeAndDo
	// hicbir sey yapmadan false doner -- davranis degismez.
	st.SizeAndDo(m)

	if err := st.W.WriteMsg(m); err != nil {
		return dns.RcodeServerFailure, err
	}
	return dns.RcodeNameError, nil
}

// engellemeSOA, negatif onbellek suresini tasiyan bir SOA kaydi uretir.
//
// Sahibi (owner) SORGULANAN AD: bu, cozumleyicinin negatif kaydi hangi
// ada bagladigini belirler. Gercek bir bolge sunucusu daha ust bir
// bolgenin SOA'sini dondurur; burada boyle bir bolge yok ve amac
// yalnizca sureyi bildirmek.
//
// Alanlar (serial disinda) bu baglamda anlamsiz ama gecerli olmali;
// hepsi kisa tutuldu ki hicbir cozumleyici uzun bir deger cikarmasin.
func engellemeSOA(ad string) *dns.SOA {
	return &dns.SOA{
		Hdr: dns.RR_Header{
			Name:   ad,
			Rrtype: dns.TypeSOA,
			Class:  dns.ClassINET,
			Ttl:    engellenenTTL,
		},
		Ns:      "dnsfilter.invalid.",
		Mbox:    "yonetici.dnsfilter.invalid.",
		Serial:  1,
		Refresh: engellenenTTL,
		Retry:   engellenenTTL,
		Expire:  engellenenTTL,
		Minttl:  engellenenTTL, // negatif onbellek suresi BU alandan okunur
	}
}

// yonlendir, uyari sunucusunun adresini doner ("deny").
//
// Sorgu tipi neyse O tip kayit donuyor: AAAA sorgusuna A kaydi koymak
// protokol ihlali olur ve bazi cozumleyicilerde cevap yok sayilir.
// Istenen tip icin adres yapilandirilmamissa BOS NOERROR donuyoruz --
// istemci diger tipi dener, sorgu yine yukari akmaz.
func (f *DNSFilter) yonlendir(st request.Request) (int, error) {
	if f.UyariIP == nil && f.UyariIPv6 == nil {
		// Uyari adresi hic yapilandirilmamis. Sessizce izin vermek,
		// "engelledim" denen bir kurali fiilen etkisiz birakmak olurdu.
		return f.nxdomain(st)
	}
	r := st.Req
	qtype := st.QType()

	m := new(dns.Msg)
	m.SetReply(r)
	m.Authoritative = true

	baslik := func(rrtype uint16) dns.RR_Header {
		return dns.RR_Header{
			Name: r.Question[0].Name, Rrtype: rrtype,
			Class: dns.ClassINET, Ttl: engellenenTTL,
		}
	}

	switch qtype {
	case dns.TypeA:
		if ip4 := f.UyariIP.To4(); ip4 != nil {
			m.Answer = []dns.RR{&dns.A{Hdr: baslik(dns.TypeA), A: ip4}}
		}
	case dns.TypeAAAA:
		if f.UyariIPv6 != nil {
			if ip6 := f.UyariIPv6.To16(); ip6 != nil {
				m.Answer = []dns.RR{&dns.AAAA{Hdr: baslik(dns.TypeAAAA), AAAA: ip6}}
			}
		}
	}
	// Diger tipler (HTTPS/tip-65, TXT, MX...): bos NOERROR. Adres
	// dondurulecek bir tip degil ama sorgu da yukari akmamali.

	// EDNS0: nxdomain ile AYNI gerekce (bkz. o fonksiyonun yorumu).
	st.SizeAndDo(m)

	if err := st.W.WriteMsg(m); err != nil {
		return dns.RcodeServerFailure, err
	}
	return dns.RcodeSuccess, nil
}

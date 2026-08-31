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
package dnsfilter

import (
	"context"
	"net"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/coredns/coredns/plugin"
	clog "github.com/coredns/coredns/plugin/pkg/log"
	"github.com/coredns/coredns/request"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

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
	// basina Aho-Corasick otomati. YALNIZCA token BILINEN BIR SERVISE
	// KARSILIK GELMIYORSA buraya girer (bkz. kurallariYukle) -- bilinen
	// markalar (instagram, twitch, x...) icin servisin KENDI alan adlari
	// dogrudan Kurallar trie'sine eklenir, boylece "x" gibi kisa bir
	// marka rastgele alan adlarini alt dize olarak yakalamaz (bkz.
	// proje raporu, "bilinen marka kisayolu").
	//
	// Aranan metin sorgunun TAMAMI DEGIL, PSL ile cikarilan KIMLIK
	// ETIKETIDIR (bkz. pslOrnegi, cozumleKapsamda) -- "mail.google.com"
	// sorgusunda "mail" tokeni aranmiyor, yalniz "google" aranan alan.
	BenzeriOtomatlari map[string]*domainmatch.Otomat[storage.Kural]

	// CihazGruplari, client_ip -> grup. Cihazin grubu yoksa (haritada
	// yoksa) eslesme dogrudan global'e duser.
	CihazGruplari map[string]string
}

// bosGlobalDurum, yalnizca global kapsamda bos koleksiyonlarla baslayan
// bir FiltreDurumu kurar. Ilk acilis (setup.go) VE testler bunu kullanir.
func bosGlobalDurum() *FiltreDurumu {
	return &FiltreDurumu{
		Kurallar:          map[string]*domainmatch.Trie[storage.Kural]{kapsamGlobal: domainmatch.Yeni[storage.Kural]()},
		Siniflandirmalar:  domainmatch.Yeni[Siniflandirma](),
		ServisKurallari:   map[string]map[string]storage.Kural{kapsamGlobal: {}},
		KategoriKurallari: map[string]map[string]storage.Kural{kapsamGlobal: {}},
		BenzeriOtomatlari: map[string]*domainmatch.Otomat[storage.Kural]{kapsamGlobal: domainmatch.YeniOtomat[storage.Kural]()},
		CihazGruplari:     map[string]string{},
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
		f.karariYaz(ctx, karar.Allow, storage.Kural{}, sinif)
		return f.cevabiZincirIleGonder(ctx, w, r, st, d)
	}

	switch kural.Aksiyon {
	case karar.Block:
		f.karariYaz(ctx, karar.Block, kural, sinif)
		return f.nxdomain(w, r)

	case karar.Deny:
		f.karariYaz(ctx, karar.Deny, kural, sinif)
		return f.yonlendir(w, r, st.QType())

	case karar.Watch:
		// Aksiyon YOK: yalnizca kayitta etiketlenir. Gorunurluk amacli --
		// "bu alan adini izliyorum" demenin sorguyu bozmadan yolu.
		f.karariYaz(ctx, karar.Watch, kural, sinif)

	default:
		// "allow" (istisna kurali) ve bilinmeyen degerler. Bilinmeyen bir
		// aksiyonda IZIN VERIYORUZ: depo katmani gecersiz aksiyonu zaten
		// reddediyor, buraya duserse veri bozulmasi demektir ve o durumda
		// interneti kesmek yanlis taraf olurdu.
		if kural.Aksiyon != karar.Allow {
			log.Warningf("bilinmeyen aksiyon %q (kural id=%d, hedef=%q); izin verildi",
				kural.Aksiyon, kural.ID, kural.Hedef)
		}
		f.karariYaz(ctx, karar.Allow, kural, sinif)
	}

	// Block/Deny disindaki her yolda (kural yok / watch / allow) cevap
	// bize ulasacak -- CNAME zincirini de kontrol etmeden istemciye
	// gecirmeyelim (bkz. cevabiZincirIleGonder).
	return f.cevabiZincirIleGonder(ctx, w, r, st, d)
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
	if trie := d.Kurallar[kapsam]; trie != nil {
		if k, ok := trie.Bul(qname); ok {
			if k.Esleme != "tam" || qnameTamEslesiyor(qname, k.Hedef) {
				return k, true
			}
		}
	}
	// "benzeri" katmani: trie'den DAHA GENEL ama servis/kategoriden DAHA
	// OZGUL. Aranan metin sorgunun TAMAMI degil PSL ile cikarilan KIMLIK
	// ETIKETI -- "mail.google.com" icin "google", "video-edge.twitch.qql"
	// icin "twitch". Boylece "mail" gibi bir token yanlislikla her mail.*
	// alt alan adini yakalamaz (bkz. filter.go BenzeriOtomatlari yorumu).
	if otomat := d.BenzeriOtomatlari[kapsam]; otomat != nil {
		if etiket := pslOrnegi.KimlikEtiketi(qname); etiket != "" {
			if k, ok := otomat.Bul(etiket); ok {
				return k, true
			}
		}
	}
	if sinif.ServisID != "" {
		if k, ok := d.ServisKurallari[kapsam][sinif.ServisID]; ok {
			return k, true
		}
	}
	if sinif.Kategori != "" {
		if k, ok := d.KategoriKurallari[kapsam][sinif.Kategori]; ok {
			return k, true
		}
	}
	return storage.Kural{}, false
}

// qnameTamEslesiyor, normallestirilmis sorgunun kural hedefiyle BIREBIR
// ayni olup olmadigini soyler ("tam" esleme icin). hedef zaten
// storage.hedefiNormallestir ile normallestirilmis halde saklaniyor
// (kucuk harf, sondaki nokta atilmis); sorgu ayni kurallarla burada
// normallestirilip karsilastiriliyor.
func qnameTamEslesiyor(qname, hedef string) bool {
	ad := strings.ToLower(strings.TrimSpace(qname))
	ad = strings.TrimSuffix(ad, ".")
	return ad == hedef
}

// karariYaz, karari ctx tasiyicisina isler. Tasiyici yoksa (querylog
// zincirde degil) sessizce gecer -- filtreleme yine calisir.
//
// CTX UZERINDEN, w UZERINDEN DEGIL (bkz. internal/karar paket yorumu,
// Grup 7.1): coredns'in kendi plugin.NextOrFailure'i w'yi HER hopta
// kendi pluginWriter'iyla sarmaladigi icin w'ye tur dogrulamasi
// GUVENILMEZ -- yalnizca ctx katmanlardan DEGISMEDEN gecer.
func (f *DNSFilter) karariYaz(ctx context.Context, aksiyon string, kural storage.Kural, sinif Siniflandirma) {
	k := karar.Oku(ctx)
	if k == nil {
		return
	}
	k.Aksiyon = aksiyon
	k.Kategori = sinif.Kategori
	k.Servis = sinif.ServisID
	if kural.ID != 0 {
		k.KuralID = strconv.FormatInt(kural.ID, 10)
	}
}

// nxdomain, "bu alan adi yok" cevabi yazar.
//
// WriteMsg kullaniliyor, ham Write DEGIL: querylog'un recorder'i yalnizca
// WriteMsg'i sarmaliyor; ham yazimda kayit rcode ve cevap alanlari eksik
// kalirdi (bkz. querylog/querylog.go:recorder.Write yorumu -- o yorum tam
// da bu eklentiyi ongorerek yazilmisti).
func (f *DNSFilter) nxdomain(w dns.ResponseWriter, r *dns.Msg) (int, error) {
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

	if err := w.WriteMsg(m); err != nil {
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
func (f *DNSFilter) yonlendir(w dns.ResponseWriter, r *dns.Msg, qtype uint16) (int, error) {
	if f.UyariIP == nil && f.UyariIPv6 == nil {
		// Uyari adresi hic yapilandirilmamis. Sessizce izin vermek,
		// "engelledim" denen bir kurali fiilen etkisiz birakmak olurdu.
		return f.nxdomain(w, r)
	}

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

	if err := w.WriteMsg(m); err != nil {
		return dns.RcodeServerFailure, err
	}
	return dns.RcodeSuccess, nil
}

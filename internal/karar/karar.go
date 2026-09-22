// Package karar, politika kararini DNS eklenti zincirinde YUKARI tasir.
//
// SORUN: zincir sirasi querylog -> dnsfilter -> cache -> forward. Karari
// dnsfilter veriyor (asagida) ama kayda yazan querylog (yukarida). Go
// context'i asagi aktigi icin dnsfilter'in olusturdugu yeni bir ctx
// querylog'a hic ulasmaz.
//
// COZUM: querylog, NextOrFailure cagrisindan ONCE ctx'e bir ISARETCI
// koyar. dnsfilter o isaretcinin gosterdigi yapiya yazar. querylog geri
// dondugunde ayni yapiyi okur. Go'da "asagidaki yazsin, yukaridaki
// okusun" icin standart yontem budur.
//
// GRUP 7.1 DENEMESI VE NEDEN VAZGECILDI: baslangicta context.WithValue'yu
// TAMAMEN kaldirip dnsfilter'in kendisine gecirilen dns.ResponseWriter'i
// (w) bir Tasiyici arayuzune TUR DOGRULAMASIYLA sinamasi denendi --
// fikir, querylog'un recorder'inin (zaten sync.Pool'dan geri kazanilan)
// Karar'i KENDI icinde tasimasi, boylece AYRI bir ayirma gerekmemesiydi.
// TESTLER bunun CALISMADIGINI kanitladi: coredns'in kendi
// plugin.NextOrFailure'i HER hopta w'yi kendi pluginWriter'iyla
// sarmaliyor (bkz. coredns/plugin/plugin.go) ve pluginWriter GOMULU BIR
// ARAYUZ ALANI (dns.ResponseWriter) tasidigi icin Go'nun metot
// yukseltmesi yalnizca O ARAYUZUN metotlarini tasir -- KararTasi() gibi
// ek bir metot iki katman asagida GERCEKTEN var olsa bile pluginWriter
// uzerinden GORUNMEZ. Yani dnsfilter'a ulasan w HER ZAMAN bir
// *pluginWriter, hicbir zaman dogrudan recorder degil; tur dogrulamasi
// HER SEFERINDE basarisiz olurdu. Bu coredns'in kendi mimarisinin bir
// kisiti, degistirilemez.
//
// ORTA YOL: context.WithValue KALDI (yalnizca budur w'nin kac katman
// sarmalanmis oldugundan BAGIMSIZ calisan mekanizma), ama AYRI BIR
// *Karar AYIRMA ORTADAN KALKTI -- Ekle artik cagirandan (querylog) VAR
// OLAN bir isaretci ALIR (querylog'un ZATEN sync.Pool'dan geri
// kazandigi recorder'in kendi Karar alaninin adresi). Boylece sorgu
// basina alan tek ayirma context.WithValue'nun kendi kucuk dugumu --
// eskiden buna EK olarak bir de &Karar{} ayriliyordu, o kalkti.
package karar

import "context"

// Aksiyon degerleri. Kayda ve panele bu metinler yaziliyor.
//
// AllowAksiyon ayri bir kural gerektirmez: hicbir kural eslesmediginde
// varsayilan budur. Projenin acik kurali "hicbir alan adi bastan engelli
// degil" -- engelleme YALNIZCA kullanici kararidir.
const (
	Allow = "allow" // kural yok ya da acikca izin
	Watch = "watch" // aksiyon YOK, yalnizca kayitta etiketlenir
	Block = "block" // NXDOMAIN; istemciye "site yok" gorunur
	Deny  = "deny"  // yapilandirilmis uyari IP'sine yonlendirilir
)

// Siddet, bir aksiyonun KISITLAYICILIK derecesini doner: Block en
// kisitlayici, Allow (ya da bos/bilinmeyen) en gevsek.
//
// NEDEN GEREKLI: dnsfilter'in CNAME zinciri kontrolu (bkz.
// dnsfilter/cname.go), sorgunun KENDI karari kesin degilken (block/deny
// disinda bir sey) cevaptaki CNAME hedeflerini de kontrol eder --
// engelleyici atlatmanin bilinen bir yontemini kapatmak icin. O kontrol
// bulduzu HER karari KOSULSUZ uygularsa, sorgunun kendi "watch" etiketi
// ya da kendi siniflandirmasi, hedeflerden birine rastlantisal olarak
// baglanan alakasiz bir "allow" kuraliyla SESSIZCE silinebilir. Siddet
// karsilastirmasi, zincir karari yalnizca sorgunun kendi kararindan DAHA
// KISITLAYICIYSA devreye girsin diye var.
func Siddet(aksiyon string) int {
	switch aksiyon {
	case Block:
		return 3
	case Deny:
		return 2
	case Watch:
		return 1
	default: // Allow ya da bilinmeyen
		return 0
	}
}

// Karar, tek bir sorgu icin verilen politika karari.
//
// Sifir degeri "karar verilmedi" demektir; querylog bunu Allow'a cevirir.
// Alanlar dogrudan storage.Event'e kopyalanir.
type Karar struct {
	Aksiyon  string
	KuralID  string
	Kategori string
	Servis   string
}

// anahtar, ctx anahtari icin ozel tip. Dize kullanilsaydi baska bir
// paketle carpisabilirdi; bos struct hem benzersiz hem sifir baytlik.
type anahtar struct{}

// Ekle, ctx'e VERILEN tasiyicinin (k) isaretcisini koyar.
//
// GRUP 7.1'DEN SONRA k CAGIRANDAN GELIYOR (eskiden bu fonksiyon kendisi
// &Karar{} ayirirdi): querylog zaten sync.Pool'dan geri kazandigi
// recorder'in KENDI Karar alaninin adresini (&rec.k) geciriyor -- boylece
// context.WithValue'nun kendi dugumu DISINDA ek bir ayirma olmuyor.
func Ekle(ctx context.Context, k *Karar) context.Context {
	return context.WithValue(ctx, anahtar{}, k)
}

// Oku, ctx'teki tasiyiciyi doner. Yoksa nil.
//
// nil donmesi HATA DEGIL: querylog zincirde yoksa (ya da dnsfilter tek
// basina test ediliyorsa) tasiyici hic konmamis olur. Cagiran bunu
// "karari kimse okumayacak" olarak ele alip devam eder.
func Oku(ctx context.Context) *Karar {
	if ctx == nil {
		return nil
	}
	k, _ := ctx.Value(anahtar{}).(*Karar)
	return k
}

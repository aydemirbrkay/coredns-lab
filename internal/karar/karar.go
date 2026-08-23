// Package karar, politika kararini DNS eklenti zincirinde YUKARI tasir.
//
// SORUN: zincir sirasi querylog -> dnsfilter -> cache -> forward. Karari
// dnsfilter veriyor (asagida) ama kayda yazan querylog (yukarida). Go
// context'i asagi akar, YUKARI AKMAZ: dnsfilter'in olusturdugu yeni bir
// ctx querylog'a hic ulasmaz.
//
// COZUM: querylog, NextOrFailure cagrisindan ONCE ctx'e bir ISARETCI
// koyar. dnsfilter o isaretcinin gosterdigi yapiya yazar. querylog geri
// dondugunde ayni yapiyi okur. Go'da "asagidaki yazsin, yukaridaki
// okusun" icin standart yontem budur.
//
// NEDEN PAYLASILAN GLOBAL DEGIL: es zamanli sorgular birbirinin kararini
// gorurdu. Tasiyici sorgu basina, ctx omurlu.
//
// NEDEN IKI EKLENTIYI BIRLESTIRMEDIK: querylog'un tek isi kayit tutmak,
// dnsfilter'in tek isi karar vermek. Ayri kaldiklarinda ayri test
// edilebiliyorlar ve biri Corefile'dan cikarildiginda digeri calismaya
// devam ediyor (dnsfilter yoksa karar bos kalir, kayit "allow" yazar).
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

// Karar, tek bir sorgu icin verilen politika karari.
//
// Sifir degeri "karar verilmedi" demektir; querylog bunu Allow'a cevirir.
// Alanlar dogrudan storage.Event'e kopyalanir.
type Karar struct {
	Aksiyon  string
	KuralID  string
	Kategori string
	Servis   string
	Profil   string
}

// anahtar, ctx anahtari icin ozel tip. Dize kullanilsaydi baska bir
// paketle carpisabilirdi; bos struct hem benzersiz hem sifir baytlik.
type anahtar struct{}

// Ekle, ctx'e yeni bir tasiyici koyar ve isaretcisini doner.
//
// querylog, NextOrFailure'dan ONCE cagirir; donen isaretciyi zincir geri
// dondugunde okur.
func Ekle(ctx context.Context) (context.Context, *Karar) {
	k := &Karar{}
	return context.WithValue(ctx, anahtar{}, k), k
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

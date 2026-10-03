// Package sorgubaglam, tek bir DNS sorgusu icin toplanan olgulari
// (alan adi, istemci IP, katalog eslesmesi) zincir asagi tasir.
//
// sorgukaydi bunu YAZAR (ctx'e koyar, NextOrFailure'dan ONCE), kural
// OKUR (ctx'ten alir). internal/karar'in simetrigi: karar KARARI
// YUKARI tasir, sorgubaglam OLGUYU ASAGI tasir.
package sorgubaglam

import (
	"context"
	"net"
	"strings"
	"time"
)

// QueryContext, kural agacinin degerlendirdigi TEK sorgunun bagalimi.
// Sorgu basina BIR KEZ kurulur; sicak yolda (Dugum.Degerlendir) hicbir
// alani tekrar hesaplanmaz.
type QueryContext struct {
	// Domain, NORMALLESTIRILMIS: kucuk harf + sondaki FQDN noktasi atilmis.
	Domain string

	IstemciIP net.IP

	// IstemciIPMetni, IstemciIP.String()'in ONCEDEN hesaplanmis hali --
	// net.IP.String() bir ayirma yapar, sicak yolda tekrarlanmamali.
	IstemciIPMetni string

	// Kategori/Platform, katalogdan (varsa) gelir; katalogda kayit yoksa
	// bos kalir.
	Kategori string
	Platform string

	// IstemciUlke, istemci IP'sinin ulke kodu (KUCUK harf). sorgukaydi
	// NextOrFailure'dan ONCE doldurur; LAN IP'lerinde bos (spec GeoIP S2.4).
	IstemciUlke string

	// CevapUlkeleri, yanittaki IP'lerin ulkeleri (kucuk harf, tekil,
	// sirali). YALNIZCA kural tembel cozumleme yaptiysa dolar.
	CevapUlkeleri []string

	// CevapCozuldu, kural'in tembel cozumleme YAPTIGINI soyler; sorgukaydi
	// bu durumda CevapUlkeleri'ni kayda yazar (engellenen sorguda istemciye
	// giden 0.0.0.0 degil, engeli tetikleyen GERCEK ulke kaydedilsin).
	CevapCozuldu bool

	// CevapCoz, kural.Handler tarafindan doldurulur; cagrildiginda
	// upstream'e EN FAZLA BIR KEZ gidip CevapUlkeleri/CevapCozuldu'yu
	// doldurur (idempotent). cevap_ulke YAPRAGI bunu YALNIZCA KENDISI
	// degerlendirildiginde cagirir -- boylece bir kuralin BASKA bir
	// kosulu (ornegin domain) zaten sonucu belirlemisse (VE'de once
	// yanlis, VEYA'da once dogru) upstream'e HIC gidilmez (bulgu
	// 1b-1/Ana1-4: eskiden kural DUZEYINDE, kosul degerlendirilmeden
	// ONCE kosulsuzca cagriliyordu). nil ise (test/baglamsiz kullanim)
	// cevap_ulke yapragi CevapUlkeleri'nin onceden doldurulmus halini
	// kullanir.
	CevapCoz func()

	// Simdi, sorgunun ani -- SORGU BASINA BIR KEZ (sorgukaydi doldurur).
	// Ayni agacin iki zaman yapragi farkli anlari gormesin (spec S3.7).
	Simdi time.Time
}

// YeniQueryContext, ham qname'den normallestirilmis bir baglam kurar.
// NORMALLESTIRME BURADA yapilir -- cagirana BIRAKILMAZ.
//
// NEDEN: CoreDNS'in request.Request.Name() HER ZAMAN sonda nokta ile
// doner ("instagram.com.") -- DNS tel formati FQDN'dir. Sondaki nokta
// temizlenmezse etiket-siniri karsilastirmalari (subdomainOf,
// strings.HasSuffix) HICBIR ZAMAN eslesmez.
func YeniQueryContext(qname string, istemciIP net.IP, kategori, platform string) QueryContext {
	domain := strings.ToLower(strings.TrimSuffix(qname, "."))
	return QueryContext{
		Domain:         domain,
		IstemciIP:      istemciIP,
		IstemciIPMetni: istemciIP.String(),
		Kategori:       kategori,
		Platform:       platform,
	}
}

// anahtar, ctx anahtari icin ozel tip -- internal/karar ile AYNI desen.
type anahtar struct{}

// Ekle, ctx'e verilen QueryContext isaretcisini koyar.
func Ekle(ctx context.Context, qc *QueryContext) context.Context {
	return context.WithValue(ctx, anahtar{}, qc)
}

// Oku, ctx'teki QueryContext'i doner. Yoksa nil -- kural zincirde
// sorgubaglam'dan ASAGIDA degilse (ya da tek basina test ediliyorsa)
// bunu "baglam yok" olarak ele almali, panik atmamali.
func Oku(ctx context.Context) *QueryContext {
	if ctx == nil {
		return nil
	}
	qc, _ := ctx.Value(anahtar{}).(*QueryContext)
	return qc
}

package dnsfilter

import (
	"context"
	"strings"

	"github.com/coredns/coredns/plugin"
	"github.com/coredns/coredns/request"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/domainmatch"
	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

// cnameYakalayici, zincirin geri kalaninin (cache/forward) yazdigi cevabi
// GERCEK istemciye iletmeden once yakalar -- querylog'un recorder
// deseniyle ayni yontem (bkz. querylog/querylog.go). WriteMsg cagrisini
// gercek yaziciya YONLENDIRMEZ, yalnizca saklar: karar CNAME zincirine
// bakildiktan SONRA verilir.
type cnameYakalayici struct {
	dns.ResponseWriter
	mesaj *dns.Msg
}

func (y *cnameYakalayici) WriteMsg(m *dns.Msg) error {
	y.mesaj = m
	return nil
}

// cevabiZincirIleGonder, sorguyu zincirin geri kalanina iletir ve
// CEVAPTAKI CNAME zincirini de kural motorundan gecirir.
//
// NEDEN GEREKLI: buraya kadarki her karar yalnizca SORUYA bakiyordu. Bir
// izleme/reklam alani, engellenen kendi adini DOGRUDAN sordurmak yerine
// once izin verilen bir isim (orn. bir CDN) sordurup CNAME ile engellenen
// alana yonlendirebilir -- bu, engelleyici atlatmanin bilinen bir
// yontemi. Cevap elimize gecmeden bunu goremeyiz; bu yuzden Next'i GERCEK
// yaziciya degil kendi yakalayicimiza yazdiriyoruz, CNAME hedeflerini
// kontrol edip SONRA gercek yaziciya (ya da engelleme cevabina) karar
// veriyoruz.
//
// Bu fonksiyon YALNIZCA sorunun kendisi icin kesin bir karar (block/deny)
// YOKKEN cagrilir -- kesin karar varsa cevabi sormaya hic gerek yok,
// ServeDNS o durumda Next'e hic dokunmadan doner.
//
// ZINCIR KARARI SORGUNUN KENDI KARARINI YALNIZCA DAHA KISITLAYICIYSA
// EZER (bkz. karar.Siddet). Onceden KOSULSUZ eziyordu: sorgunun kendi
// "watch" etiketi ya da kendi siniflandirmasi, zincirdeki alakasiz bir
// CDN hedefine baglanan gevsek bir "allow" kuraliyla SESSIZCE
// siliniyordu -- "izliyorum" dedigin bir alan adi kayitta "allow"
// gorunuyor, kategori/servis bilgisi kayboluyordu.
//
// ACIK "ALLOW" ISTISNASI ZINCIR TARAMASINDAN MUAFTIR (kanit tabanli
// denetimde bulundu, bkz. TestCnameZinciriAcikIstisnaAyniServisinCdnindenEtkilenmez):
// sorgunun KENDISI icin kullanicinin yazdigi bir kural (KuralID DOLU)
// "allow" sonucuna varmissa, bu Siddet=0 oldugu icin zincirdeki HERHANGI
// bir (watch bile) esleme "daha kisitlayici" sayilip istisnayi ezerdi --
// "instagram.com'a acik istisna koydum" kurulumunda Instagram'in KENDI
// CDN'i (ayni serviste siniflandirilmis) zincirde cikinca istisna
// FIILEN calismiyordu. block/deny zaten ServeDNS'te bu fonksiyona hic
// GELMEDEN kesinlesiyor (bkz. paket yorumu); acik "allow" da ayni
// muameleyi hak ediyor -- kullanicinin BU SORGU icin verdigi acik karar
// nihaidir, CNAME taramasi yalniz KARARSIZ (kural yok/varsayilan izin)
// durumlar icindir.
//
// sorgununKarari DOGRUDAN ServeDNS'ten PARAMETRE olarak gelir, ctx'ten
// GERI OKUNMAZ (kanit tabanli denetimde bulundu, bkz.
// TestTasiyiciYokkenCalisir): ctx'teki tasiyici
// yalnizca LOGLAMA icin var olan opsiyonel bir yan kanal (bkz.
// internal/karar paket yorumu) -- querylog zincirde degilken (ya da
// dnsfilter tek basina kullanilirken) bos donerdi ve "acik allow"
// korumasi ARKA PLANDA SESSIZCE devre disi kalirdi; ayni kural + ayni
// sorgu, SADECE bir LOGLAMA eklentisinin zincirde olup olmamasina gore
// FARKLI bir DNS cevabi donerdi. Filtreleme karari boyle opsiyonel bir
// mekanizmaya asla bagli olmamali.
func (f *DNSFilter) cevabiZincirIleGonder(ctx context.Context, w dns.ResponseWriter, r *dns.Msg, st request.Request, d *FiltreDurumu, sorgununKarari karar.Karar) (int, error) {
	y := &cnameYakalayici{ResponseWriter: w}
	rc, err := plugin.NextOrFailure(f.Name(), f.Next, ctx, y, r)
	if y.mesaj == nil {
		// Next hicbir cevap yazmadi (hata ya da bos gecis) -- gosterecek
		// bir sey yok, oldugu gibi don.
		return rc, err
	}

	mevcutSiddet := karar.Siddet(sorgununKarari.Aksiyon)
	sorguKuralliMi := sorgununKarari.Aksiyon == karar.Allow && sorgununKarari.KuralID != ""
	sorguSinif := Siniflandirma{Kategori: sorgununKarari.Kategori, ServisID: sorgununKarari.Servis}

	// sorguKuralliMi: kullanicinin BU SORGU icin yazdigi acik bir kural
	// zaten "allow"a varmis -- zincir taramasi ATLANIR (yukaridaki yorum).
	if !sorguKuralliMi {
		if kural, zincirSinif, ok := d.cnameZinciriniCozumle(st.Name(), y.mesaj, st.IP()); ok && karar.Siddet(kural.Aksiyon) > mevcutSiddet {
			// Siniflandirma (kategori/servis) SORGUNUN KENDISINDEN gelir,
			// zincir hedefinden DEGIL -- sorgu zaten siniflandirilmisse
			// (orn. "instagram.com") panelde/kayitta bu bilgi kaybolmamali;
			// yalnizca sorgunun KENDI siniflandirmasi BOSSA (bilinmiyorsa)
			// zincir hedefinin siniflandirmasina duseriz (bkz.
			// TestCnameZinciriSiniflandirmayiSadeceKisitlayiciKararEzer).
			sinif := sorguSinif
			if sinif.Kategori == "" && sinif.ServisID == "" {
				sinif = zincirSinif
			}
			switch kural.Aksiyon {
			case karar.Block:
				f.karariYaz(ctx, karar.Block, kural, sinif)
				return f.nxdomain(st)
			case karar.Deny:
				f.karariYaz(ctx, karar.Deny, kural, sinif)
				return f.yonlendir(st)
			case karar.Watch:
				f.karariYaz(ctx, karar.Watch, kural, sinif)
			}
		}
	}

	// IpucuSiyir/EchSiyir: BLOK/DENY DISI her yolda (buraya kadar
	// gelindiyse zaten oyle) cevap istemciye gitmeden HTTPS/SVCB
	// SvcParam'larindan ipv4hint/ipv6hint ve/veya ech CIKARILIR -- bkz.
	// DNSFilter.IpucuSiyir / EchSiyir yorumlari (filter.go). Iki ayar da
	// AYNI mekanizmayi (svcbAnahtarlariCikar) paylasir, BAGIMSIZ acilip
	// kapanabilir (biri digerinden farkli bir soruna cevap veriyor).
	var silinecek []dns.SVCBKey
	if f.IpucuSiyir {
		silinecek = append(silinecek, dns.SVCB_IPV4HINT, dns.SVCB_IPV6HINT)
	}
	if f.EchSiyir {
		silinecek = append(silinecek, dns.SVCB_ECHCONFIG)
	}
	if len(silinecek) > 0 {
		svcbParametreleriCikar(y.mesaj, silinecek)
	}

	if werr := w.WriteMsg(y.mesaj); werr != nil {
		return dns.RcodeServerFailure, werr
	}
	return rc, err
}

// svcbParametreleriCikar, cevaptaki HER HTTPS/SVCB kaydindan verilen
// anahtarlara sahip SvcParam'lari CIKARIR -- bkz. DNSFilter.IpucuSiyir /
// EchSiyir yorumlari (filter.go). Baska hicbir parametreye (alpn, port,
// mandatory...) DOKUNULMAZ.
func svcbParametreleriCikar(m *dns.Msg, anahtarlar []dns.SVCBKey) {
	for _, rr := range m.Answer {
		switch kayit := rr.(type) {
		case *dns.HTTPS:
			kayit.Value = svcbAnahtarlariSuzulmus(kayit.Value, anahtarlar)
		case *dns.SVCB:
			kayit.Value = svcbAnahtarlariSuzulmus(kayit.Value, anahtarlar)
		}
	}
}

// svcbAnahtarlariSuzulmus, verilen SvcParam listesinden belirtilen
// anahtarlara sahip girdileri cikarir. YERINDE (in-place) filtreler --
// deger dilimi genelde kisa (birkac parametre), ayri bir dilim ayirmaya
// gerek yok.
func svcbAnahtarlariSuzulmus(deger []dns.SVCBKeyValue, anahtarlar []dns.SVCBKey) []dns.SVCBKeyValue {
	if len(deger) == 0 {
		return deger
	}
	kalan := deger[:0]
	for _, kv := range deger {
		silinsinMi := false
		for _, a := range anahtarlar {
			if kv.Key() == a {
				silinsinMi = true
				break
			}
		}
		if !silinsinMi {
			kalan = append(kalan, kv)
		}
	}
	return kalan
}

// cnameZinciriniCozumle, cevaptaki HER YONLENDIRME kaydinin HEDEFINI
// (sorunun kendisi degil) ayni kapsam/ozgullluk sirasiyla arar -- qname
// icin kullanilan d.cozumle ile BIREBIR AYNI motor, boylece "zincir
// hedefi de tekil-alan-adi/benzeri/servis/kategori hiyerarsisine tabi"
// garantisi ayrica bakim gerektirmez. Siniflandirma da HEDEFIN
// kendisinden okunuyor (sorunun degil) -- cdninstagram.com'a CNAME
// yapan bir alan, cdninstagram.com'un kategori/servisiyle
// degerlendirilmeli.
//
// UC KAYIT TIPI TARANIR (kanit tabanli denetimde bulundu -- HTTPS/SVCB
// atlatmasi ServeDNS ciktisiyla dogrulandi, DNAME koşullu acikti):
//
//   - CNAME: Target dogrudan hedef.
//   - DNAME: Target, SAHIP alanin ALTINDAKI TUM isimler icin bir
//     onek degistirme kurali (RFC 6672) -- qname (bu fonksiyonun
//     BASINDAN verilen, ZINCIRIN EN BASINDAKI sorgu) DNAME sahibinin
//     altindaysa, sahip onegi Target ile degistirilip hedef HESAPLANIR
//     (bkz. dnameSonucla). NOT: zincirde DNAME'den ONCE bir CNAME hop'u
//     varsa bu hesap teorik olarak yanlis "guncel ad" uzerinden yapilir
//     (qname hala ORIJINAL sorgu) -- gercek dunyada bu kombinasyon
//     nadir, ve yanlis hesaplanan bir hedef en kotu ihtimalle YANLISLIKLA
//     ESLESMEME riski tasir (kural gozden kacar), sahte bir eslesme
//     URETMEZ -- guvenli tarafta bir sinirlama.
//   - HTTPS/SVCB (tip 65/64), yalniz ALIAS KIPINDE (Priority == 0,
//     RFC 9460): Target, CNAME ile ES DEGERDIR. SERVIS KIPI (Priority > 0)
//     bir yonlendirme DEGIL, taranmaz -- Target orada gercek bir alan
//     adi olmayabilir (bkz. filter.go ipucu_siyir notu, ayri bir konu).
//
// TUM zincir taranir ve EN KISITLAYICI (Block > Deny > Watch > Allow)
// karar doner -- yalnizca ILK eslesme degil. Onceden ilk eslesen
// donuyordu: zincirde birden fazla hedef varsa (CDN'lerde yaygin) ve
// ILK hedef hafif bir "watch" kuraliyla eslesirse, zincirde DAHA ILERIDE
// duran GERCEKTEN engelli bir hedef HIC KONTROL EDILMEDEN atlanirdi --
// bu fonksiyonun butun amaci olan engelleme-atlatma onleme boylece
// kendisi bir atlatma deligi acardi.
func (d *FiltreDurumu) cnameZinciriniCozumle(qname string, m *dns.Msg, clientIP string) (storage.Kural, Siniflandirma, bool) {
	var enIyiKural storage.Kural
	var enIyiSinif Siniflandirma
	enIyiSiddet := -1

	degerlendir := func(hedefHam string) {
		hedef := domainmatch.Normalize(hedefHam)
		if hedef == "" {
			return
		}
		sinif, _ := d.Siniflandirmalar.Bul(hedef)
		kural, ok := d.cozumle(hedef, sinif, clientIP)
		if !ok {
			return
		}
		if s := karar.Siddet(kural.Aksiyon); s > enIyiSiddet {
			enIyiSiddet = s
			enIyiKural, enIyiSinif = kural, sinif
		}
	}

	for _, rr := range m.Answer {
		switch kayit := rr.(type) {
		case *dns.CNAME:
			degerlendir(kayit.Target)
		case *dns.DNAME:
			if hedef, ok := dnameSonucla(qname, kayit); ok {
				degerlendir(hedef)
			}
		case *dns.HTTPS:
			if kayit.Priority == 0 {
				degerlendir(kayit.Target)
			}
		case *dns.SVCB:
			if kayit.Priority == 0 {
				degerlendir(kayit.Target)
			}
		}
	}
	return enIyiKural, enIyiSinif, enIyiSiddet >= 0
}

// dnameSonucla, bir DNAME kaydina gore qname'in SUBSTITUTE edilmis
// halini hesaplar (RFC 6672 §3). DNAME sahibi qname'in KENDISI ya da
// bir UST ALANI degilse (bu DNAME baska bir alt agac icindir) ok=false
// doner.
//
// ornek: qname="www.eski.ornek.com", DNAME sahibi="eski.ornek.com",
// Target="yeni.ornek.net" -> "www.yeni.ornek.net".
func dnameSonucla(qname string, kayit *dns.DNAME) (string, bool) {
	ad := domainmatch.Normalize(qname)
	sahip := domainmatch.Normalize(kayit.Hdr.Name)
	hedef := domainmatch.Normalize(kayit.Target)
	if ad == "" || sahip == "" || hedef == "" {
		return "", false
	}

	if ad == sahip {
		return hedef, true
	}
	onek, kesildiMi := strings.CutSuffix(ad, "."+sahip)
	if !kesildiMi || onek == "" {
		return "", false
	}
	return onek + "." + hedef, true
}

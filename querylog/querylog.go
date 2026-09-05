package querylog

import (
	"context"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coredns/coredns/plugin"
	clog "github.com/coredns/coredns/plugin/pkg/log"
	"github.com/coredns/coredns/request"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

var log = clog.NewWithPlugin("querylog")

// varsayilanKarar, dnsfilter zincirde YOKKEN kullanilan karar.
//
// Eklenti Corefile'dan cikarilirsa (ya da hic eklenmediyse) tasiyici bos
// kalir; kayitta "allow" yazmasi dogrudur -- hicbir kural uygulanmamistir.
const varsayilanKarar = karar.Allow

// panikToplam, ServeDNS zincirinin ALT halkalarinda (dnsfilter, cache,
// forward...) meydana gelip buraya kadar YAKALANMAMIS panik sayisinin
// BIRIKIMLI toplami.
//
// Denetim K4: CoreDNS'in kendi ust-seviye kurtarmasi (coredns/core/
// dnsserver/server.go, Server.ServeDNS) boyle bir panigi yakalayip
// SERVFAIL donuyor -- DNS calismaya devam ediyor (dogrulandi, o dosyada
// recover() var). Ama o kurtarma BURADAN (querylog) SONRA, zincirin EN
// TEPESINDE calisiyor: panik yukselirken bu fonksiyonun geri kalani
// (q.Sink.Push dahil) hic calismiyor -- sorgu hicbir sayacta/kayitta
// gorunmeden kayboluyor. ServeDNS'teki defer+recover kaydi YAZAR, bu
// sayaci ARTIRIR, SONRA panigi OLDUGU GIBI YENIDEN FIRLATIR -- CoreDNS'in
// SERVFAIL davranisi DEGISMEZ, yalnizca "bu sorguya ne oldu" gorunur olur.
var panikToplam atomic.Uint64

// panikSayaciEkle, panikToplam'in artirilmasini izole eder -- gercek bir
// panik/recover mekanizmasi kurmadan TEK BASINA sinanabilsin diye.
func panikSayaciEkle() { panikToplam.Add(1) }

// panikSayisi, controlpanel'in /api/health ucunun okudugu kopru
// fonksiyonu (bkz. setup.go'daki state.PanikSayaclariAyarla cagrisi).
func panikSayisi() uint64 { return panikToplam.Load() }

// panikKarari, panik yuzunden kaydi yazilan bir sorgunun "decision"
// alanina yazilan ozel deger. internal/karar.Aksiyon degerlerinden
// (allow/watch/block/deny) BILEREK AYRI: bu bir POLITIKA karari degil,
// ISLETIMSEL bir isaret -- "bu sorgunun sonucu BILINMIYOR, alt zincirde
// panik oldu".
const panikKarari = "panik"

// QueryLog eklentinin kendisi. Next alani zincirdeki bir sonraki halka.
type QueryLog struct {
	Next plugin.Handler

	// Sink, kayitlari arka planda toplu olarak diske yazar. Nil ise sadece
	// konsola log basilir (M1 davranisi).
	Sink *Sink

	// Console, konsola satir basilsin mi. Corefile'da "console off" ile
	// kapatilabilir; telefon bagliyken cikti cok gurultulu olabiliyor.
	Console bool

	// konsolSiniri, Console acikken saniyede basilacak satir sayisina
	// tavan koyar (Grup 7.4) -- nil ise (testlerde, ya da hic
	// kurulmadiysa) SINIRSIZ. setup.go bunu HER ZAMAN kurar; testler
	// genelde bos birakip sinirsiz davranisi kullanir.
	konsolSiniri *konsolSinirlayici
}

func (q QueryLog) Name() string { return "querylog" }

// recorderPool, her sorguda YENI bir *recorder ayirmamak icin (Grup 7.1).
// Get/Put cifti ServeDNS'in basinda/sonunda calisir; recorder'in TUM
// mutable alanlari reset() ile temizlenir, onceki sorgunun verisi bir
// sonrakine SIZMAZ.
var recorderPool = sync.Pool{
	New: func() any { return &recorder{} },
}

func (q QueryLog) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	start := time.Now()
	st := request.Request{W: w, Req: r}
	qname := strings.TrimSuffix(st.Name(), ".")

	// Gercek yaziciyi kendi sarmalayicimizin icine koyuyoruz. forward cevabi
	// yazmaya calistiginda once bizim WriteMsg'imize ugrayacak.
	rec := recorderPool.Get().(*recorder)
	rec.reset(w)
	defer recorderPool.Put(rec)

	// Politika karari tasiyicisi: dnsfilter ZINCIRDE ASAGIDA calisiyor ama
	// karari BURASI kayda yaziyor. Go context'i asagi aktigi icin ctx'e bir
	// ISARETCI koyuyoruz; dnsfilter onun icine yaziyor, biz geri
	// dondugumuzde okuyoruz (bkz. internal/karar).
	//
	// GRUP 7.1: isaretci ARTIK recorder'in KENDI Karar alaninin adresi
	// (&rec.k) -- eskiden karar.Ekle kendisi &Karar{} ayirirdi (context
	// dugumune EK bir ayirma). recorder zaten sync.Pool'dan geri
	// kazanildigi icin bu alani ODUNC vermek AYRI bir ayirmayi ONLUYOR.
	// (dnsfilter'in w'ye DOGRUDAN yazmasi DENENDI ama coredns'in kendi
	// plugin.NextOrFailure'i w'yi her hopta pluginWriter'iyla sarmaladigi
	// icin tur dogrulamasi guvenilmez cikti -- bkz. internal/karar paket
	// yorumu.)
	ctx = karar.Ekle(ctx, &rec.k)

	// K4: bkz. panikToplam yorumu. Next PANIKLERSE asagidaki satirlar hic
	// calismaz; bu defer panik ONCESINDE kaydi yazip sayaci artirir, SONRA
	// panigi yeniden firlatir.
	defer func() {
		p := recover()
		if p == nil {
			return
		}
		panikSayaciEkle()
		log.Errorf("panik yakalandi, kayit %q olarak isaretlendi (qname=%s): %v", panikKarari, qname, p)
		if q.Sink != nil {
			q.Sink.Push(storage.Event{
				TS:        start,
				ClientIP:  st.IP(),
				QName:     qname,
				QType:     st.Type(),
				Rcode:     "SERVFAIL",
				Decision:  panikKarari,
				LatencyMS: float64(time.Since(start).Microseconds()) / 1000,
			})
		}
		panic(p)
	}()

	// Zincirin bir alt halkasini cagir, sarmalayiciyi asagi gonder.
	rcode, err := plugin.NextOrFailure(q.Name(), q.Next, ctx, rec, r)

	// Buraya geldigimizde cevap yazilmis ve rec.msg dolmus durumda.
	latency := float64(time.Since(start).Microseconds()) / 1000

	// GRUP 7.1: cevap adresleri netip.Addr OLARAK toplaniyor -- eskiden
	// her kayit icin net.IP.String() cagrilip (heap ayirma) bir []string
	// olusturuluyor, GeoIP aramasi icin bu STRING'LER netip.ParseAddr ile
	// GERI netip.Addr'a cevriliyordu. Simdi tek yon: ham bayttan dogrudan
	// netip.Addr'a (ayirmasiz), stringlestirme SADECE (ve YALNIZCA) kayit
	// gercekten yazilacaksa (bkz. asagidaki q.Sink != nil blogu).
	var addrs []netip.Addr
	if rec.msg != nil {
		for _, rr := range rec.msg.Answer {
			switch v := rr.(type) {
			case *dns.A:
				if a, ok := netip.AddrFromSlice(v.A.To4()); ok {
					addrs = append(addrs, a)
				}
			case *dns.AAAA:
				if a, ok := netip.AddrFromSlice(v.AAAA.To16()); ok {
					addrs = append(addrs, a)
				}
			}
		}
	}

	// Bazi eklentiler cevabi yazip yine de RcodeSuccess dondurur; gercek
	// sonuc mesajin kendisinde.
	if rec.msg != nil {
		rcode = rec.msg.Rcode
	} else if rec.hamYazildi {
		// Cevap ham bayt olarak yazilmis: rcode ve cevaplar bu kayitta
		// eksik. Sessizce yanlis veri yazmak yerine durumu bildiriyoruz.
		log.Warningf("cevap ham yazildi, kayit eksik olabilir: %s", st.Name())
	}

	rcodeStr := dns.RcodeToString[rcode]

	// GRUP 7.4: konsolSiniri (nil ise sinirsiz) log.Infof'un kendisinin
	// (senkron stdout/dosya yazmasi) yuksek QPS'te DNS sicak yolunu
	// yavaslatmasini onler.
	if q.Console && q.konsolSiniri.izinVer() {
		log.Infof("%-15s %-6s %-38s -> %v  [%s %.1fms]",
			st.IP(), st.Type(), qname, addrs, rcodeStr, latency)
	}

	if q.Sink != nil {
		// Stringlestirme SADECE burada: kayit yazilmayacaksa (sink yok)
		// bu isin anlami yok (ayni felsefe eskiden GeoIP aramasi icin de
		// gecerliydi, bkz. eski yorum). CountryCode BILEREK BOS birakiliyor
		// -- Sink'in arka plan goroutine'i dolduracak (bkz. sink.go).
		var answerStrs []string
		if len(addrs) > 0 {
			answerStrs = make([]string, len(addrs))
			for i, a := range addrs {
				answerStrs[i] = a.String()
			}
		}

		// Push asla bloklamaz: kuyruk doluysa kaydi duserir. DNS yolunda
		// db.Exec CAGIRILMAZ.
		q.Sink.Push(storage.Event{
			TS:        start,
			ClientIP:  st.IP(),
			QName:     qname,
			QType:     st.Type(),
			Rcode:     rcodeStr,
			Answers:   answerStrs,
			Decision:  kararliDeger(rec.k.Aksiyon),
			RuleID:    rec.k.KuralID,
			Category:  rec.k.Kategori,
			Service:   rec.k.Servis,
			Profile:   rec.k.Profil,
			LatencyMS: latency,
		})
	}

	return rcode, err
}

// recorder, gercek ResponseWriter'i sarmalayip yazilan cevabin kopyasini
// tutar. Gomulu alan sayesinde diger tum metotlar otomatik devralinir;
// sadece WriteMsg'i degistiriyoruz.
//
// GRUP 7.1: sync.Pool'dan geri kazanildigi icin ARTIK sorgu basina
// AYRILMIYOR (bkz. recorderPool, reset). k alani (karar.Karar) de
// buraya tasindi -- context.WithValue'ya konan isaretci artik BU ALANIN
// adresi (&rec.k), boylece ayri bir &Karar{} ayirmasi gerekmiyor (bkz.
// ServeDNS'teki karar.Ekle cagrisi).
type recorder struct {
	dns.ResponseWriter
	msg *dns.Msg
	k   karar.Karar

	// hamYazildi, cevabin WriteMsg yerine ham Write ile gonderildigini
	// isaretler. Bkz. Write.
	hamYazildi bool
}

// reset, recorder'i HAVUZDAN geri alinirken temiz bir duruma getirir --
// onceki sorgunun msg/k/hamYazildi degerleri bir SONRAKI sorguya
// SIZMAMALI.
func (rc *recorder) reset(w dns.ResponseWriter) {
	rc.ResponseWriter = w
	rc.msg = nil
	rc.k = karar.Karar{}
	rc.hamYazildi = false
}

func (rc *recorder) WriteMsg(m *dns.Msg) error {
	rc.msg = m
	return rc.ResponseWriter.WriteMsg(m)
}

// Write, cevabi ham bayt olarak yazan eklentileri yakalar.
//
// Mevcut zincirde (forward + cache + template + errors) hicbiri bu yolu
// kullanmiyor. Ama bir engelleme/yonlendirme eklentisi ham yazarsa
// WriteMsg hic cagrilmaz, rc.msg nil kalir ve kayitlar SESSIZCE eksik
// olurdu -- cevap ve gercek rcode goruntuye girmezdi. Baytlari
// ayristirmayi denemiyoruz (maliyetli ve kirilgan), yalnizca durumu
// isaretliyoruz ki eksiklik gorunur olsun.
func (rc *recorder) Write(b []byte) (int, error) {
	rc.hamYazildi = true
	return rc.ResponseWriter.Write(b)
}

// kararliDeger, tasiyici bos kaldiysa varsayilani doner.
//
// Tasiyici, dnsfilter zincirde YOKSA (Corefile'da satir yok ya da
// eklenti hic yuklenmedi) karari HIC yazmaz (recorder.k sifir degerinde
// kalir). Kayda bos bir "decision" gitmesi panelin karar etiketini "-"
// yapardi; hicbir kural uygulanmadiysa dogru deger "allow".
func kararliDeger(aksiyon string) string {
	if aksiyon == "" {
		return varsayilanKarar
	}
	return aksiyon
}

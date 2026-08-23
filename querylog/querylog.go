package querylog

import (
	"context"
	"net/netip"
	"strings"
	"time"

	"github.com/coredns/coredns/plugin"
	clog "github.com/coredns/coredns/plugin/pkg/log"
	"github.com/coredns/coredns/request"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/geoflag"
	"github.com/aydemirbrkay/coredns-lab/internal/karar"
	"github.com/aydemirbrkay/coredns-lab/storage"
)

var log = clog.NewWithPlugin("querylog")

// varsayilanKarar, dnsfilter zincirde YOKKEN kullanilan karar.
//
// Eklenti Corefile'dan cikarilirsa (ya da hic eklenmediyse) tasiyici bos
// kalir; kayitta "allow" yazmasi dogrudur -- hicbir kural uygulanmamistir.
const varsayilanKarar = karar.Allow

// QueryLog eklentinin kendisi. Next alani zincirdeki bir sonraki halka.
type QueryLog struct {
	Next plugin.Handler

	// Sink, kayitlari arka planda toplu olarak diske yazar. Nil ise sadece
	// konsola log basilir (M1 davranisi).
	Sink *Sink

	// Console, konsola satir basilsin mi. Corefile'da "console off" ile
	// kapatilabilir; telefon bagliyken cikti cok gurultulu olabiliyor.
	Console bool

	// Geo, cevap adresinin ulkesini cozer. NIL OLABILIR: Corefile'da
	// geoip blogu yoksa ya da mmdb dosyasi acilamadiysa GeoIP sessizce
	// devre disi kalir. Lookup nil alicida guvenli, ek kontrol gerekmez.
	Geo *geoflag.CountryResolver
}

func (q QueryLog) Name() string { return "querylog" }

func (q QueryLog) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	start := time.Now()
	st := request.Request{W: w, Req: r}

	// Gercek yaziciyi kendi sarmalayicimizin icine koyuyoruz. forward cevabi
	// yazmaya calistiginda once bizim WriteMsg'imize ugrayacak.
	rec := &recorder{ResponseWriter: w}

	// Politika karari tasiyicisi: dnsfilter ZINCIRDE ASAGIDA calisiyor ama
	// karari BURASI kayda yaziyor. Go context'i asagi aktigi icin ctx'e bir
	// ISARETCI koyuyoruz; dnsfilter onun icine yaziyor, biz geri dondugumuzde
	// okuyoruz (bkz. internal/karar).
	ctx, kararTasiyici := karar.Ekle(ctx)

	// Zincirin bir alt halkasini cagir, sarmalayiciyi asagi gonder.
	rcode, err := plugin.NextOrFailure(q.Name(), q.Next, ctx, rec, r)

	// Buraya geldigimizde cevap yazilmis ve rec.msg dolmus durumda.
	latency := float64(time.Since(start).Microseconds()) / 1000

	var answers []string
	if rec.msg != nil {
		for _, rr := range rec.msg.Answer {
			switch v := rr.(type) {
			case *dns.A:
				answers = append(answers, v.A.String())
			case *dns.AAAA:
				answers = append(answers, v.AAAA.String())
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

	qname := strings.TrimSuffix(st.Name(), ".")
	rcodeStr := dns.RcodeToString[rcode]

	if q.Console {
		log.Infof("%-15s %-6s %-38s -> %v  [%s %.1fms]",
			st.IP(), st.Type(), qname, answers, rcodeStr, latency)
	}

	if q.Sink != nil {
		// Ulke, ILK A/AAAA cevabindan aliniyor. Hepsini aramak DNS yolunda
		// gereksiz is olurdu: cok cevapli sorgularda (CDN'ler tipik olarak
		// boyle) adresler nerdeyse her zaman ayni bolgeden gelir.
		//
		// Bu blogun ICINDE: kayit yazilmayacaksa (sink yok) sonucu
		// kullanilmayan bir arama yapmanin anlami yok.
		//
		// Maliyet olculdu: arama basina ~400 ns, 1 ayirma (bkz.
		// geoflag.BenchmarkLookup). 100k QPS'te tek cekirdegin %4'u.
		ulkeKodu := ilkCevabinUlkesi(q.Geo, answers)

		// Push asla bloklamaz: kuyruk doluysa kaydi duserir. DNS yolunda
		// db.Exec CAGIRILMAZ.
		q.Sink.Push(storage.Event{
			TS:          start,
			ClientIP:    st.IP(),
			QName:       qname,
			QType:       st.Type(),
			Rcode:       rcodeStr,
			Answers:     answers,
			CountryCode: ulkeKodu,
			Decision:    kararliDeger(kararTasiyici.Aksiyon),
			RuleID:      kararTasiyici.KuralID,
			Category:    kararTasiyici.Kategori,
			Service:     kararTasiyici.Servis,
			Profile:     kararTasiyici.Profil,
			LatencyMS:   latency,
		})
	}

	return rcode, err
}

// recorder, gercek ResponseWriter'i sarmalayip yazilan cevabin kopyasini
// tutar. Gomulu alan sayesinde diger tum metotlar otomatik devralinir;
// sadece WriteMsg'i degistiriyoruz.
type recorder struct {
	dns.ResponseWriter
	msg *dns.Msg

	// hamYazildi, cevabin WriteMsg yerine ham Write ile gonderildigini
	// isaretler. Bkz. Write.
	hamYazildi bool
}

func (rc *recorder) WriteMsg(m *dns.Msg) error {
	rc.msg = m
	return rc.ResponseWriter.WriteMsg(m)
}

// Write, cevabi ham bayt olarak yazan eklentileri yakalar.
//
// Mevcut zincirde (forward + cache + template + errors) hicbiri bu yolu
// kullanmiyor. Ama M4'te eklenecek bir engelleme/yonlendirme eklentisi ham
// yazarsa WriteMsg hic cagrilmaz, rc.msg nil kalir ve kayitlar SESSIZCE
// eksik olurdu -- cevap ve gercek rcode goruntuye girmezdi. Baytlari
// ayristirmayi denemiyoruz (maliyetli ve kirilgan), yalnizca durumu
// isaretliyoruz ki eksiklik gorunur olsun.
func (rc *recorder) Write(b []byte) (int, error) {
	rc.hamYazildi = true
	return rc.ResponseWriter.Write(b)
}

// ilkCevabinUlkesi, cevap adreslerinden ILKINI ulke koduna cevirir.
//
// Cozumleyici nil ise, cevap yoksa ya da adres ayristirilamiyorsa bos
// doner -- hicbir durumda panik atmaz. GeoIP bir KOLAYLIK; kayit
// tutmadaki bir eksiklik DNS cozumlemesini asla durdurmamali.
func ilkCevabinUlkesi(geo *geoflag.CountryResolver, answers []string) string {
	if geo == nil || len(answers) == 0 {
		return ""
	}
	ip, err := netip.ParseAddr(answers[0])
	if err != nil {
		return ""
	}
	kod, _ := geo.Lookup(ip)
	return kod
}

// kararliDeger, tasiyici bos kaldiysa varsayilani doner.
//
// Tasiyici, dnsfilter zincirde YOKSA (Corefile'da satir yok ya da
// eklenti hic yuklenmedi) hic yazilmaz. Kayda bos bir "decision" gitmesi
// panelin karar etiketini "-" yapardi; hicbir kural uygulanmadiysa dogru
// deger "allow".
func kararliDeger(aksiyon string) string {
	if aksiyon == "" {
		return varsayilanKarar
	}
	return aksiyon
}

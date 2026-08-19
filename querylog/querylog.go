package querylog

import (
	"context"
	"strings"
	"time"

	"github.com/coredns/coredns/plugin"
	clog "github.com/coredns/coredns/plugin/pkg/log"
	"github.com/coredns/coredns/request"
	"github.com/miekg/dns"

	"github.com/aydemirbrkay/coredns-lab/storage"
)

var log = clog.NewWithPlugin("querylog")

// defaultDecision, M4'te dnsfilter devreye girene kadar her sorgunun karari.
const defaultDecision = "allow"

// QueryLog eklentinin kendisi. Next alani zincirdeki bir sonraki halka.
type QueryLog struct {
	Next plugin.Handler

	// Sink, kayitlari arka planda toplu olarak diske yazar. Nil ise sadece
	// konsola log basilir (M1 davranisi).
	Sink *Sink

	// Console, konsola satir basilsin mi. Corefile'da "console off" ile
	// kapatilabilir; telefon bagliyken cikti cok gurultulu olabiliyor.
	Console bool
}

func (q QueryLog) Name() string { return "querylog" }

func (q QueryLog) ServeDNS(ctx context.Context, w dns.ResponseWriter, r *dns.Msg) (int, error) {
	start := time.Now()
	st := request.Request{W: w, Req: r}

	// Gercek yaziciyi kendi sarmalayicimizin icine koyuyoruz. forward cevabi
	// yazmaya calistiginda once bizim WriteMsg'imize ugrayacak.
	rec := &recorder{ResponseWriter: w}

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
		// Push asla bloklamaz: kuyruk doluysa kaydi duserir. DNS yolunda
		// db.Exec CAGIRILMAZ.
		q.Sink.Push(storage.Event{
			TS:        start,
			ClientIP:  st.IP(),
			QName:     qname,
			QType:     st.Type(),
			Rcode:     rcodeStr,
			Answers:   answers,
			Decision:  defaultDecision, // M4'te dnsfilter dolduracak
			LatencyMS: latency,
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

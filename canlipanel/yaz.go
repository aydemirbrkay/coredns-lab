package canlipanel

import (
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// satirYaz, tek bir sorgunun ozetini w'ye basar: saat, cihaz (istemci
// IP'si), alan adi, cozulen adresler ve Redis katalogundan bulunan
// kategori/platform/aksiyon.
//
// kategori/platform/aksiyon bos string ise (Redis'te kayit yoksa ya da
// hic Redis'e ulasilamadiysa) "-" basilir.
func satirYaz(w io.Writer, zaman time.Time, cihaz, alan string, ipler []net.IP, kategori, platform, aksiyon string) {
	adresler := "-"
	if len(ipler) > 0 {
		parcalar := make([]string, len(ipler))
		for i, ip := range ipler {
			parcalar[i] = ip.String()
		}
		adresler = strings.Join(parcalar, ", ")
	}
	fmt.Fprintf(w, "%s  %-15s  %-40s  ips=%-30s  kategori=%-14s platform=%-14s aksiyon=%s\n",
		zaman.Format("15:04:05"), cihaz, alan, adresler,
		tireYerine(kategori), tireYerine(platform), tireYerine(aksiyon))
}

// tireYerine, bos degeri "-" ile degistirir -- terminaldeki bos sutunlar
// yerine gorunur bir isaretci.
func tireYerine(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

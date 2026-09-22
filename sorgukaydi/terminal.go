package sorgukaydi

import (
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// satirYaz, tek bir sorgunun ozetini w'ye basar: saat, cihaz, alan adi,
// cozulen adresler ve katalogdan gelen kategori/platform.
func satirYaz(w io.Writer, zaman time.Time, cihaz, alan string, ipler []net.IP, kategori, platform string) {
	adresler := "-"
	if len(ipler) > 0 {
		parcalar := make([]string, len(ipler))
		for i, ip := range ipler {
			parcalar[i] = ip.String()
		}
		adresler = strings.Join(parcalar, ", ")
	}
	fmt.Fprintf(w, "%s  %-15s  %-40s  ips=%-30s  kategori=%-14s platform=%s\n",
		zaman.Format("15:04:05"), cihaz, alan, adresler,
		tireYerine(kategori), tireYerine(platform))
}

// tireYerine, bos degeri "-" ile degistirir; terminalde bos sutun kalmasin.
func tireYerine(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

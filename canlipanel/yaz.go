package canlipanel

import (
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// satirYaz, tek bir sorgunun ozetini w'ye basar: saat, cihaz (istemci
// IP'si), alan adi ve cozulen adresler. Kategori/platform YOK --
// basit tasarim.
func satirYaz(w io.Writer, zaman time.Time, cihaz, alan string, ipler []net.IP) {
	adresler := "-"
	if len(ipler) > 0 {
		parcalar := make([]string, len(ipler))
		for i, ip := range ipler {
			parcalar[i] = ip.String()
		}
		adresler = strings.Join(parcalar, ", ")
	}
	fmt.Fprintf(w, "%s  %-15s  %-40s  ips=%s\n",
		zaman.Format("15:04:05"), cihaz, alan, adresler)
}

package canlipanel

import (
	"fmt"
	"io"
	"time"
)

// writeSatir, bicimlendirilmis tek satiri yazar.
func writeSatir(w io.Writer, zaman time.Time, cihaz, alan, kategori, platform, adresler string) (int, error) {
	return fmt.Fprintf(w, "%s  %-15s  %-40s  kategori=%-18s platform=%-18s ips=%s\n",
		zaman.Format("15:04:05"), cihaz, alan, kategori, platform, adresler)
}

package webpanel

import (
	"embed"
	"io/fs"
)

// Panelin derlenmis hali. KAYNAK BU DIZINDE DEGIL: elle duzenlenen React
// kodu depo kokundeki ui/ altinda; buradaki web/ dizinini "npm --prefix ui
// run build" uretiyor ve her derlemede bastan yaziyor.
//
// Kaynagin neden ayri agacta oldugu: //go:embed paket dizininin DISINA
// cikamaz -- desende ".." kullanilamaz. Gomulecek dosyalar bu yuzden
// webpanel/ icinde kalmak zorunda.
//
// web/ dizini git'e COMMIT EDILIR. go:embed derleme zamaninda calistigi
// icin dizin bos oldugunda yalnizca "go build" degil, "go vet", "go test"
// ve gopls da kirilir; yani bu paket npm kurulu olmadan var olamaz hale
// gelirdi. Ciktinin commit'li olmasi, depoyu klonlayan birinin Node
// kurmadan derleyebilmesini ve CI'in "saf Go" adimlarinin degismemesini
// sagliyor.
//
//go:embed web
var webFS embed.FS

// panelDosyalari, gomulu agacin web/ altindaki kismini doner. Sunucu
// koke bagladigi icin (mux.Handle("/", ...)) "web" onekinin siyrilmasi
// gerekiyor.
func panelDosyalari() (fs.FS, error) {
	return fs.Sub(webFS, "web")
}

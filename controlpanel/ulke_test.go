package controlpanel

import (
	"testing"

	"github.com/aydemirbrkay/coredns-lab/storage"
)

// Panel satiri ulke kodunu VE bayragi tasimali.
//
// Bayrak sunucuda uretiliyor, istemcide degil: bayrak formulu (harfleri
// Regional Indicator tabanina kaydirma) ve "gecersiz kodda beyaz bayrak"
// kurali tek yerde kalsin. Aksi halde ayni mantik hem geoflag'de hem
// app.js'te durur ve biri degisince digeri sessizce eskir.
func TestNewRowUlkeKoduVeBayragiTasir(t *testing.T) {
	r := newRow(storage.Event{
		QName:       "github.com",
		Answers:     []string{"140.82.121.3"},
		CountryCode: "DE",
	})

	if r.CountryCode != "DE" {
		t.Errorf("country_code = %q, beklenen DE", r.CountryCode)
	}
	if r.CountryFlag != "\U0001F1E9\U0001F1EA" {
		t.Errorf("country_flag = %q (% x)", r.CountryFlag, r.CountryFlag)
	}
}

// Ulke bilinmiyorsa (anycast, ozel adres, cevapsiz sorgu) bayrak alani
// BOS kalmali -- beyaz bayrak DEGIL. Panelde her satira bir sembol
// koymak, gercekten cozulmus ulkelerle bilinmeyenleri gorsel olarak
// birbirine karistirirdi; bos hucre daha durust.
func TestNewRowUlkeYoksaBayrakBosKalir(t *testing.T) {
	r := newRow(storage.Event{QName: "one.one.one.one", Answers: []string{"1.1.1.1"}})

	if r.CountryCode != "" {
		t.Errorf("country_code = %q, bos olmaliydi", r.CountryCode)
	}
	if r.CountryFlag != "" {
		t.Errorf("country_flag = %q, bos olmaliydi", r.CountryFlag)
	}
}

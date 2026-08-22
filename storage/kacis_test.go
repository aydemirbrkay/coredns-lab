package storage

import (
	"strings"
	"testing"
)

// OpenObserve'un _search ucu PARAMETRELI SORGU KABUL ETMIYOR: kullanici
// girdisi dogrudan SQL METNINE gomuluyor (bkz. sorgu.go bas yorumu). Tek
// savunma kacislama, o yuzden kacislamanin tam olmasi sart.
//
// Tek tirnak ikilemek TEK BASINA YETMEZ: alttaki ayristirici (DataFusion /
// sqlparser-rs) tek tirnakli literal icinde ters bolu kacisini
// onurlandiriyorsa, "\'" dizisi literali KAPATIR ve kalan metin SQL'e
// donusur. Girdi "\' OR 1=1 --" ise sonuc "(kapsam AND ulke) OR TRUE",
// yani kapsami daraltilmis bir izleyici herkesin gecmisini gorur.
//
// Lehceye bagli olmasi savunmayi zayiflatmiyor: ters boluyu de ikilemek
// her iki lehcede de dogru sonuc verir ve bedeli yok.
func TestSqlMetinTersBoluyuIkiler(t *testing.T) {
	testler := []struct {
		ad      string
		girdi   string
		beklsen string
	}{
		{"duz metin", "TR", `'TR'`},
		{"tek tirnak ikilenir", "a'b", `'a''b'`},
		{"ters bolu ikilenir", `a\b`, `'a\\b'`},
		{"literal kacisi denemesi", `\' OR 1=1 --`, `'\\'' OR 1=1 --'`},
		{"ikisi birden", `\'`, `'\\'''`},
	}

	for _, tc := range testler {
		t.Run(tc.ad, func(t *testing.T) {
			if got := sqlMetin(tc.girdi); got != tc.beklsen {
				t.Errorf("sqlMetin(%q) = %s, beklenen %s", tc.girdi, got, tc.beklsen)
			}
		})
	}
}

// LIKE kacis karakteri ters bolu OLMAMALI: sqlMetin artik ters boluyu
// ikiledigi icin "\%" dizisi literalde "\%" haline gelir ve % yeniden
// joker olur -- yani kullanicinin aradigi "50%" tum kayitlari getirirdi.
// Kacis karakteri olarak alan adlarinda hic gecmeyen '!' kullaniliyor.
func TestQNameLikeKacisiTersBoluKullanmaz(t *testing.T) {
	q := kayitSorgusu(QueryFilter{QNameLike: "50%_test"})

	if strings.Contains(q, `ESCAPE '\'`) {
		t.Errorf("LIKE hala ters bolu kacisi kullaniyor:\n%s", q)
	}
	if !strings.Contains(q, `ESCAPE '!'`) {
		t.Errorf("ESCAPE '!' cumlesi yok:\n%s", q)
	}
	// Joker anlami tasiyan karakterler kacislanmis olmali.
	if !strings.Contains(q, `!%`) || !strings.Contains(q, `!_`) {
		t.Errorf("%% ve _ kacislanmamis:\n%s", q)
	}
}

// Kacis karakterinin KENDISI de kacislanmali, aksi halde kullanici "!"
// yazdiginda kalip bozulur.
func TestLikeKacisKendiKacisKarakteriniDeKacislar(t *testing.T) {
	got := likeKacis("a!b")
	if got != "a!!b" {
		t.Errorf("likeKacis(%q) = %q, beklenen %q", "a!b", got, "a!!b")
	}
}

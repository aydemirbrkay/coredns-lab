package kural

import (
	"encoding/json"
	"fmt"
	"testing"
)

func bagliYaprak(t *testing.T, alan, op, deger string, gruplar map[int]*Grup, planlar map[int]*ZamanPlani) *Dugum {
	t.Helper()
	var d Dugum
	if err := json.Unmarshal([]byte(fmt.Sprintf(`{"field":%q,"operator":%q,"value":%q}`, alan, op, deger)), &d); err != nil {
		t.Fatal(err)
	}
	if err := d.baglaIle(gruplar, planlar, true); err != nil {
		t.Fatalf("baglaIle: %v", err)
	}
	return &d
}

func TestGrupYapragiUyelik(t *testing.T) {
	gruplar, err := gruplariDerle([]Grup{{ID: 1, Ad: "misafir", Uyeler: []string{"10.38.0.0/24"}}})
	if err != nil {
		t.Fatal(err)
	}
	uye, disari := qcTam("a.com", "10.38.0.5", "", ""), qcTam("a.com", "10.0.0.1", "", "")
	esit := bagliYaprak(t, "grup", "=", "1", gruplar, nil)
	degil := bagliYaprak(t, "grup", "!=", "1", gruplar, nil)
	if !esit.Degerlendir(uye) || esit.Degerlendir(disari) {
		t.Error("'=' uyelik demek")
	}
	if degil.Degerlendir(uye) || !degil.Degerlendir(disari) {
		t.Error("'!=' uye degil demek")
	}
}

func TestZamanYapragiIcindeDisinda(t *testing.T) {
	planlar, err := planlariDerle([]ZamanPlani{{ID: 1, Ad: "mesai", Tur: TekilPlan, Gunler: []string{"pzt"}, Baslangic: "08:00", Bitis: "17:00"}})
	if err != nil {
		t.Fatal(err)
	}
	icinde := bagliYaprak(t, "zaman", "icinde", "1", nil, planlar)
	disinda := bagliYaprak(t, "zaman", "disinda", "1", nil, planlar)
	q := qcTam("a.com", "10.0.0.1", "", "")
	q.Simdi = an(t, "pzt", "09:00")
	if !icinde.Degerlendir(q) || disinda.Degerlendir(q) {
		t.Error("pzt 09:00 mesai icinde")
	}
	q.Simdi = an(t, "pzt", "18:00")
	if icinde.Degerlendir(q) || !disinda.Degerlendir(q) {
		t.Error("pzt 18:00 mesai disinda")
	}
}

func TestBaglaBulunamayanGrupVePlanHataVerir(t *testing.T) {
	for _, ham := range []string{
		`{"field":"grup","operator":"=","value":"9"}`,
		`{"field":"grup","operator":"=","value":"x"}`,
		`{"field":"zaman","operator":"icinde","value":"9"}`,
	} {
		var d Dugum
		if err := json.Unmarshal([]byte(ham), &d); err != nil {
			t.Fatal(err)
		}
		if err := d.Bagla(); err == nil {
			t.Errorf("tablosuz Bagla hata vermeliydi: %s", ham)
		}
	}
}

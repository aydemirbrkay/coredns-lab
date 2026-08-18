package storage

import (
	"path/filepath"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestOpenCreatesSchemaAndEnablesWAL(t *testing.T) {
	s := newTestStore(t)

	var mode string
	if err := s.DB().QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatalf("journal_mode okunamadi: %v", err)
	}
	if mode != "wal" {
		t.Errorf("journal_mode = %q, beklenen wal", mode)
	}

	for _, table := range []string{"dns_queries", "sni_events"} {
		var n int
		q := "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?"
		if err := s.DB().QueryRow(q, table).Scan(&n); err != nil {
			t.Fatalf("sqlite_master: %v", err)
		}
		if n != 1 {
			t.Errorf("%s tablosu olusmamis", table)
		}
	}
}

func TestWriteBatchRoundTrip(t *testing.T) {
	s := newTestStore(t)
	now := time.Now().Truncate(time.Millisecond)

	in := Event{
		TS:        now,
		ClientIP:  "192.168.1.50",
		QName:     "instagram.com",
		QType:     "A",
		Rcode:     "NOERROR",
		Answers:   []string{"157.240.253.174", "157.240.253.175"},
		Decision:  "allow",
		LatencyMS: 42.5,
	}
	if err := s.WriteBatch([]Event{in}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	got, err := s.Query(QueryFilter{})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("%d kayit dondu, 1 bekleniyordu", len(got))
	}

	out := got[0]
	if out.QName != in.QName || out.ClientIP != in.ClientIP || out.Rcode != in.Rcode {
		t.Errorf("alanlar uyusmuyor: %+v", out)
	}
	if len(out.Answers) != 2 || out.Answers[0] != in.Answers[0] {
		t.Errorf("answers = %v, beklenen %v", out.Answers, in.Answers)
	}
	if out.LatencyMS != in.LatencyMS {
		t.Errorf("latency = %v, beklenen %v", out.LatencyMS, in.LatencyMS)
	}
	// Zaman UTC olarak yazilip yerel saate cevrilerek okunuyor; milisaniye
	// hassasiyetinde ayni ani gostermeli.
	if d := out.TS.Sub(now); d > time.Millisecond || d < -time.Millisecond {
		t.Errorf("ts sapmasi %v (yazilan %v, okunan %v)", d, now, out.TS)
	}
}

func TestWriteBatchEmptyIsNoop(t *testing.T) {
	s := newTestStore(t)
	if err := s.WriteBatch(nil); err != nil {
		t.Fatalf("bos batch hata verdi: %v", err)
	}
}

func TestQueryFilters(t *testing.T) {
	s := newTestStore(t)
	base := time.Now().Add(-time.Hour)

	events := []Event{
		{TS: base, ClientIP: "192.168.1.50", QName: "ads.tiktok.com", QType: "A", Rcode: "NXDOMAIN", Decision: "block", RuleID: "bypass"},
		{TS: base.Add(time.Minute), ClientIP: "192.168.1.50", QName: "instagram.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
		{TS: base.Add(2 * time.Minute), ClientIP: "192.168.1.10", QName: "github.com", QType: "A", Rcode: "NOERROR", Decision: "allow"},
	}
	if err := s.WriteBatch(events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	cases := []struct {
		name   string
		filter QueryFilter
		want   int
	}{
		{"filtresiz", QueryFilter{}, 3},
		{"istemciye gore", QueryFilter{ClientIP: "192.168.1.50"}, 2},
		{"karara gore", QueryFilter{Decision: "block"}, 1},
		{"alan adi aramasi", QueryFilter{QNameLike: "tiktok"}, 1},
		{"zaman araligi", QueryFilter{Since: base.Add(90 * time.Second)}, 1},
		{"limit", QueryFilter{Limit: 2}, 2},
		{"offset", QueryFilter{Limit: 10, Offset: 2}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.Query(tc.filter)
			if err != nil {
				t.Fatalf("Query: %v", err)
			}
			if len(got) != tc.want {
				t.Errorf("%d kayit dondu, %d bekleniyordu", len(got), tc.want)
			}
		})
	}

	// En yeni kayit basta olmali.
	got, err := s.Query(QueryFilter{})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if got[0].QName != "github.com" {
		t.Errorf("siralama yanlis, ilk kayit %q", got[0].QName)
	}
}

func TestStatsAndDevices(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()

	events := []Event{
		{TS: now.Add(-30 * time.Minute), ClientIP: "192.168.1.50", QName: "a.com", Decision: "allow"},
		{TS: now.Add(-20 * time.Minute), ClientIP: "192.168.1.50", QName: "b.com", Decision: "block"},
		{TS: now.Add(-10 * time.Minute), ClientIP: "192.168.1.50", QName: "dns.google", Decision: "block", RuleID: "bypass"},
		{TS: now.Add(-5 * time.Minute), ClientIP: "192.168.1.10", QName: "c.com", Decision: "allow"},
		// Pencerenin disinda kalmali.
		{TS: now.Add(-48 * time.Hour), ClientIP: "192.168.1.99", QName: "eski.com", Decision: "allow"},
	}
	if err := s.WriteBatch(events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	st, err := s.Stats(now.Add(-24 * time.Hour))
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if st.Total != 4 {
		t.Errorf("Total = %d, 4 bekleniyordu", st.Total)
	}
	if st.Blocked != 2 {
		t.Errorf("Blocked = %d, 2 bekleniyordu", st.Blocked)
	}
	if st.Bypass != 1 {
		t.Errorf("Bypass = %d, 1 bekleniyordu", st.Bypass)
	}
	if st.Devices != 2 {
		t.Errorf("Devices = %d, 2 bekleniyordu", st.Devices)
	}
	if len(st.Hourly) == 0 {
		t.Error("saatlik dagilim bos")
	}
	if len(st.TopDomains) != 4 {
		t.Errorf("TopDomains = %d, 4 bekleniyordu", len(st.TopDomains))
	}

	devs, err := s.Devices(now.Add(-24 * time.Hour))
	if err != nil {
		t.Fatalf("Devices: %v", err)
	}
	if len(devs) != 2 {
		t.Fatalf("%d cihaz dondu, 2 bekleniyordu", len(devs))
	}
	if devs[0].ClientIP != "192.168.1.50" || devs[0].Queries != 3 {
		t.Errorf("en aktif cihaz yanlis: %+v", devs[0])
	}
}

func TestWithPragmas(t *testing.T) {
	cases := map[string]string{
		"querylog.db":            "querylog.db?_pragma=",
		"C:\\veri\\querylog.db":  "C:\\veri\\querylog.db?_pragma=",
		"querylog.db?_txlock=im": "querylog.db?_txlock=im&_pragma=",
	}
	for in, wantPrefix := range cases {
		got := withPragmas(in)
		if len(got) < len(wantPrefix) || got[:len(wantPrefix)] != wantPrefix {
			t.Errorf("withPragmas(%q) = %q, %q ile baslamaliydi", in, got, wantPrefix)
		}
	}
}

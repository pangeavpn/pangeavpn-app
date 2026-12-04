package intl

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

type fixture struct {
	ICU   string `json:"icu"`
	Cases []struct {
		Locale string `json:"locale"`
		At     [6]int `json:"at"`
		Date   string `json:"date"`
		Time   string `json:"time"`
	} `json:"cases"`
}

// TestFixtures checks every case Node's ICU produced in
// scripts/export-intl-fixtures.mjs.
func TestFixtures(t *testing.T) {
	raw, err := os.ReadFile("testdata/fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range f.Cases {
		a := c.At
		at := time.Date(a[0], time.Month(a[1]), a[2], a[3], a[4], a[5], 0, time.UTC)
		input := at.Format("2006-01-02 15:04:05")
		if got := DateMedium(c.Locale, at); got != c.Date {
			t.Errorf("DateMedium(%q, %s) = %q, want %q (ICU %s)", c.Locale, input, got, c.Date, f.ICU)
		}
		if got := TimeMedium(c.Locale, at); got != c.Time {
			t.Errorf("TimeMedium(%q, %s) = %q, want %q (ICU %s)", c.Locale, input, got, c.Time, f.ICU)
		}
	}
}

func TestUnknownLocaleFallsBackToEnglish(t *testing.T) {
	at := time.Date(2026, time.March, 5, 13, 4, 5, 0, time.UTC)
	for _, code := range []string{"", "de", "en-US", "FA"} {
		if got, want := DateMedium(code, at), "Mar 5, 2026"; got != want {
			t.Errorf("DateMedium(%q) = %q, want %q", code, got, want)
		}
		if got, want := TimeMedium(code, at), "1:04:05 PM"; got != want {
			t.Errorf("TimeMedium(%q) = %q, want %q", code, got, want)
		}
	}
}

// TestLocalZone checks that t is formatted in its own location.
func TestLocalZone(t *testing.T) {
	tehran := time.FixedZone("IRST", 3*3600+1800)
	at := time.Date(2026, time.March, 20, 22, 0, 0, 0, time.UTC).In(tehran) // 01:30 on Nowruz 1405
	if got, want := DateMedium("fa", at), "۱ فروردین ۱۴۰۵"; got != want {
		t.Errorf("DateMedium = %q, want %q", got, want)
	}
	if got, want := TimeMedium("fa", at), "۱:۳۰:۰۰"; got != want {
		t.Errorf("TimeMedium = %q, want %q", got, want)
	}
}

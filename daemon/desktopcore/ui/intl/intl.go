// Package intl reproduces the two Intl calls the Electron renderer makes to
// show dates and times, for its eight UI locales, byte for byte:
//
//	new Date(x).toLocaleDateString(locale, { year: "numeric", month: "short", day: "numeric" })
//	new Date(x).toLocaleTimeString(locale)
//
// The patterns, month names, digits and day periods are hard-coded from ICU
// 78.3 (Node v24.22.3, which like Chrome replaces ICU's U+202F before AM/PM
// with a plain space). testdata/fixtures.json holds the expected strings;
// regenerate it with node scripts/export-intl-fixtures.mjs.
//
// "fa" uses the Persian (Solar Hijri) calendar and Persian digits. "ar" uses
// Latin digits: CLDR's default numbering system for bare "ar" is latn.
package intl

import (
	"strconv"
	"strings"
	"time"
)

type locale struct {
	// date formats the day, month (1-12, Gregorian or Persian) and year
	// with already-localized digits.
	date    func(day, month int, year string, num func(int) string) string
	persian bool   // Solar Hijri calendar
	digits  string // "" for ASCII, else the ten digits 0-9
	padHour bool   // HH rather than H
	// am and pm are set for 12-hour locales: h:mm:ss followed by a space
	// and the day period.
	am, pm string
}

func shortMonth(names [12]string, order func(d, m, y string) string) func(int, int, string, func(int) string) string {
	return func(day, month int, year string, num func(int) string) string {
		return order(num(day), names[month-1], year)
	}
}

func dmy(suffix string) func(d, m, y string) string {
	return func(d, m, y string) string { return d + " " + m + " " + y + suffix }
}

var locales = map[string]locale{
	"en": {
		date: shortMonth([12]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"},
			func(d, m, y string) string { return m + " " + d + ", " + y }),
		am: "AM", pm: "PM",
	},
	"es": {
		date: shortMonth([12]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sept", "oct", "nov", "dic"}, dmy("")),
	},
	"fr": {
		date:    shortMonth([12]string{"janv.", "févr.", "mars", "avr.", "mai", "juin", "juil.", "août", "sept.", "oct.", "nov.", "déc."}, dmy("")),
		padHour: true,
	},
	"ru": {
		date:    shortMonth([12]string{"янв.", "февр.", "мар.", "апр.", "мая", "июн.", "июл.", "авг.", "сент.", "окт.", "нояб.", "дек."}, dmy(" г.")),
		padHour: true,
	},
	"uk": {
		date:    shortMonth([12]string{"січ.", "лют.", "бер.", "квіт.", "трав.", "черв.", "лип.", "серп.", "вер.", "жовт.", "лист.", "груд."}, dmy(" р.")),
		padHour: true,
	},
	"zh": {
		date: func(day, month int, year string, num func(int) string) string {
			return year + "年" + num(month) + "月" + num(day) + "日"
		},
		padHour: true,
	},
	"ar": {
		date: shortMonth([12]string{"يناير", "فبراير", "مارس", "أبريل", "مايو", "يونيو", "يوليو", "أغسطس", "سبتمبر", "أكتوبر", "نوفمبر", "ديسمبر"}, dmy("")),
		am:   "ص",
		pm:   "م",
	},
	"fa": {
		date:    shortMonth([12]string{"فروردین", "اردیبهشت", "خرداد", "تیر", "مرداد", "شهریور", "مهر", "آبان", "آذر", "دی", "بهمن", "اسفند"}, dmy("")),
		persian: true,
		digits:  "۰۱۲۳۴۵۶۷۸۹",
	},
}

func lookup(code string) locale {
	if l, ok := locales[code]; ok {
		return l
	}
	return locales["en"]
}

// num writes n in the locale's digits.
func (l locale) num(n int) string {
	s := strconv.Itoa(n)
	if l.digits == "" {
		return s
	}
	digits := []rune(l.digits)
	var b strings.Builder
	for _, c := range s {
		if c >= '0' && c <= '9' {
			b.WriteRune(digits[c-'0'])
		} else {
			b.WriteRune(c)
		}
	}
	return b.String()
}

func (l locale) num2(n int) string {
	if n < 10 {
		return l.num(0) + l.num(n)
	}
	return l.num(n)
}

// DateMedium is toLocaleDateString(locale, {year: "numeric", month: "short",
// day: "numeric"}) for t in t's own location.
func DateMedium(code string, t time.Time) string {
	l := lookup(code)
	y, m, d := t.Date()
	month := int(m)
	if l.persian {
		y, month, d = toPersian(y, month, d)
	}
	return l.date(d, month, l.num(y), l.num)
}

// TimeMedium is toLocaleTimeString(locale) (hour, minute, second; the
// locale's default hour cycle) for t in t's own location.
func TimeMedium(code string, t time.Time) string {
	l := lookup(code)
	h, m, s := t.Clock()
	rest := ":" + l.num2(m) + ":" + l.num2(s)
	if l.am != "" {
		period := l.am
		if h >= 12 {
			period = l.pm
		}
		if h%12 == 0 {
			h = 12
		} else {
			h %= 12
		}
		return l.num(h) + rest + " " + period
	}
	if l.padHour {
		return l.num2(h) + rest
	}
	return l.num(h) + rest
}

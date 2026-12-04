package i18n

import (
	"math"
	"strconv"
	"strings"
)

// Category is a CLDR plural category.
type Category string

const (
	Zero  Category = "zero"
	One   Category = "one"
	Two   Category = "two"
	Few   Category = "few"
	Many  Category = "many"
	Other Category = "other"
)

// operands are CLDR's plural operands for a formatted number.
type operands struct {
	n float64 // absolute value
	i string  // integer digits
	v int     // visible fraction digits
}

// operandsOf formats n the way Intl.PluralRules does before choosing (at
// most three fraction digits, trailing zeros dropped) and reads the operands
// from that text.
func operandsOf(n float64) (operands, bool) {
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return operands{}, false
	}
	text := strconv.FormatFloat(math.Abs(n), 'f', 3, 64)
	text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	intPart, frac, _ := strings.Cut(text, ".")
	rounded, _ := strconv.ParseFloat(text, 64)
	return operands{n: rounded, i: intPart, v: len(frac)}, true
}

// mod returns the integer digits modulo m (10, 100 or 1000000).
func (o operands) mod(m int) int {
	digits := len(strconv.Itoa(m)) - 1
	tail := o.i
	if len(tail) > digits {
		tail = tail[len(tail)-digits:]
	}
	x, _ := strconv.Atoi(tail)
	return x
}

func (o operands) isInt(x float64) bool { return o.v == 0 && o.n == x }

func (o operands) iIs(x int) bool { return o.i == strconv.Itoa(x) }

// nMod100In reports whether n is an integer whose n % 100 lies in [lo, hi].
func (o operands) nMod100In(lo, hi int) bool {
	if o.v != 0 {
		return false
	}
	r := o.mod(100)
	return r >= lo && r <= hi
}

// millions is CLDR's "e = 0 and i != 0 and i % 1000000 = 0 and v = 0".
func (o operands) millions() bool {
	return o.v == 0 && !o.iIs(0) && o.mod(1000000) == 0
}

// PluralCategory is Intl.PluralRules(locale).select(n), cardinal, for the
// app's eight locales (CLDR rules as Node's ICU ships them).
func PluralCategory(locale Locale, n float64) Category {
	o, ok := operandsOf(n)
	if !ok {
		return Other
	}
	switch locale {
	case "en":
		if o.iIs(1) && o.v == 0 {
			return One
		}
	case "es":
		if o.n == 1 {
			return One
		}
		if o.millions() {
			return Many
		}
	case "fr":
		if o.iIs(0) || o.iIs(1) {
			return One
		}
		if o.millions() {
			return Many
		}
	case "ru", "uk":
		if o.v != 0 {
			return Other
		}
		i10, i100 := o.mod(10), o.mod(100)
		switch {
		case i10 == 1 && i100 != 11:
			return One
		case i10 >= 2 && i10 <= 4 && (i100 < 12 || i100 > 14):
			return Few
		default:
			return Many
		}
	case "ar":
		switch {
		case o.isInt(0):
			return Zero
		case o.isInt(1):
			return One
		case o.isInt(2):
			return Two
		case o.nMod100In(3, 10):
			return Few
		case o.nMod100In(11, 99):
			return Many
		}
	case "fa":
		if o.iIs(0) || o.n == 1 {
			return One
		}
	}
	return Other
}

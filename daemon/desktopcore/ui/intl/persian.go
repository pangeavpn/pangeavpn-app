package intl

import "time"

// Gregorian to Solar Hijri conversion: Borkowski's algorithm as in the
// jalaali-js library, valid for Persian years -61 to 3177. It agrees with
// ICU 78's Persian calendar on every day from 1950 to 2124 (Persian 1501);
// the two first differ on the leap year at the end of 1502.

// jalaaliBreaks are the Persian years that start a new run of the 33-year
// leap cycle.
var jalaaliBreaks = [...]int{
	-61, 9, 38, 199, 426, 686, 756, 818, 1111, 1181, 1210,
	1635, 2060, 2097, 2192, 2262, 2324, 2394, 2456, 3178,
}

// div and mod truncate like JavaScript's ~~(a / b) and a - ~~(a / b) * b.
func div(a, b int) int { return a / b }
func mod(a, b int) int { return a - a/b*b }

// jalCal returns, for Persian year jy, the number of years since the last
// leap year (0 when jy itself is leap) and the March day of the Gregorian
// year jy+621 on which Farvardin 1 of jy falls.
func jalCal(jy int) (leap, march int) {
	gy := jy + 621
	leapJ := -14
	jp := jalaaliBreaks[0]
	jump := 0
	for _, jm := range jalaaliBreaks[1:] {
		jump = jm - jp
		if jy < jm {
			break
		}
		leapJ += div(jump, 33)*8 + div(mod(jump, 33), 4)
		jp = jm
	}
	n := jy - jp
	leapJ += div(n, 33)*8 + div(mod(n, 33)+3, 4)
	if mod(jump, 33) == 4 && jump-n == 4 {
		leapJ++
	}
	leapG := div(gy, 4) - div((div(gy, 100)+1)*3, 4) - 150
	march = 20 + leapJ - leapG
	if jump-n < 6 {
		n = n - jump + div(jump+4, 33)*33
	}
	leap = mod(mod(n+1, 33)-1, 4)
	if leap == -1 {
		leap = 4
	}
	return leap, march
}

// toPersian converts a Gregorian date to the Solar Hijri calendar.
func toPersian(gy, gm, gd int) (jy, jm, jd int) {
	jy = gy - 621
	leap, march := jalCal(jy)
	nowruz := time.Date(gy, time.March, march, 0, 0, 0, 0, time.UTC)
	k := int(time.Date(gy, time.Month(gm), gd, 0, 0, 0, 0, time.UTC).Sub(nowruz) / (24 * time.Hour))
	if k >= 0 {
		if k <= 185 { // Farvardin to Shahrivar have 31 days
			return jy, 1 + k/31, k%31 + 1
		}
		k -= 186
	} else { // before Nowruz: Dey to Esfand of the previous year
		jy--
		k += 179
		if leap == 1 { // the previous year was leap: Esfand has 30 days
			k++
		}
	}
	return jy, 7 + k/30, k%30 + 1
}

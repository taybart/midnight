package lua

import (
	"bufio"
	"errors"
	"math"
	"strconv"
	"strings"
)

// midnight: numbers from strings, the way C's strtod reads them.

var errNotNumber = errors.New("not a number")

const luaSpace = " \t\n\v\f\r"

// parseNumber converts a whole string (maybe with spaces around it) to a number:
// decimal, `0x` (with a fraction and exponent too), or `0b` as in LuaJIT.
func parseNumber(number string) (LNumber, error) {
	number = strings.Trim(number, luaSpace)
	if n := len(number); 0 < n && n <= 15 {
		// only digits, most of the time
		v := 0
		for i := 0; ; i++ {
			if i == n {
				return LNumber(v), nil
			}
			ch := number[i]
			if ch < '0' || '9' < ch {
				break
			}
			v = v*10 + int(ch-'0')
		}
	}
	if strings.IndexByte(number, '_') >= 0 { // (only Go has those)
		return 0, errNotNumber
	}
	digits := strings.TrimLeft(number, "+-")
	if len(digits) >= 2 && digits[0] == '0' {
		switch digits[1] {
		case 'x', 'X':
			if !strings.ContainsAny(digits, "pP") {
				number += "p0"
			}
		case 'b', 'B':
			v, err := strconv.ParseInt(number, 0, 64)
			return LNumber(v), err
		}
	}
	v, err := strconv.ParseFloat(number, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) { // (those are 0 or infinity)
		return 0, err
	}
	return LNumber(v), nil
}

// parseInteger converts a string in a base other than 10, for tonumber.
func parseInteger(str string, base int) (LNumber, bool) {
	str = strings.Trim(str, luaSpace)
	neg := strings.HasPrefix(str, "-")
	if neg || strings.HasPrefix(str, "+") {
		str = str[1:]
	}
	if base == 16 && len(str) > 2 && str[0] == '0' && lowerByte(str[1]) == 'x' {
		str = str[2:]
	}
	if str == "" {
		return 0, false
	}
	v := 0.0
	for i := 0; i < len(str); i++ {
		digit := 0
		switch ch := lowerByte(str[i]); {
		case '0' <= ch && ch <= '9':
			digit = int(ch - '0')
		case 'a' <= ch && ch <= 'z':
			digit = int(ch-'a') + 10
		default:
			return 0, false
		}
		if digit >= base {
			return 0, false
		}
		v = v*float64(base) + float64(digit)
	}
	if neg {
		v = -v
	}
	return LNumber(v), true
}

func lowerByte(ch byte) byte {
	if 'A' <= ch && ch <= 'Z' {
		return ch + 'a' - 'A'
	}
	return ch
}

// numberInt converts a number to an int, without the fraction. What doesn't fit
// (ex. math.huge) is the closest one that does: in Go that depends on the machine.
func numberInt(n LNumber) int {
	switch {
	case n >= math.MaxInt:
		return math.MaxInt
	case n <= math.MinInt:
		return math.MinInt
	case n != n:
		return 0
	}
	return int(n)
}

// formatSpecial returns infinity and NaN as C prints them.
func formatSpecial(v float64) (string, bool) {
	switch {
	case math.IsInf(v, 1):
		return "inf", true
	case math.IsInf(v, -1):
		return "-inf", true
	case v != v:
		return "nan", true
	}
	return "", false
}

// readBufioNumber reads a number, for file:read('*n'). It only reads what can be
// part of one, and ok is false if that isn't a number.
func readBufioNumber(reader *bufio.Reader) (n LNumber, ok bool) {
	next := func() byte { // 0 at the end
		if b, err := reader.Peek(1); err == nil {
			return b[0]
		}
		return 0
	}
	for ch := next(); ch != 0 && strings.IndexByte(luaSpace, ch) >= 0; ch = next() {
		reader.ReadByte()
	}
	buf := []byte{}
	take := func() {
		buf = append(buf, next())
		reader.ReadByte()
	}
	sign := func() {
		if ch := next(); ch == '-' || ch == '+' {
			take()
		}
	}
	digits := func(hex bool) {
		for {
			ch := lowerByte(next())
			if !('0' <= ch && ch <= '9' || hex && 'a' <= ch && ch <= 'f') {
				return
			}
			take()
		}
	}
	sign()
	hex, exp := false, byte('e')
	if next() == '0' {
		take()
		if lowerByte(next()) == 'x' {
			take()
			hex, exp = true, 'p'
		}
	}
	digits(hex)
	if next() == '.' {
		take()
		digits(hex)
	}
	if len(buf) > 0 && lowerByte(next()) == exp {
		take()
		sign()
		digits(false)
	}
	n, err := parseNumber(string(buf))
	return n, err == nil
}

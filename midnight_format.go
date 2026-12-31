package lua

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// midnight: string.format, as C's printf has it. (Go's differs: what it does with
// a wrong argument, the default precision of %g, %x of a negative number, ...)

func strFormat(L *LState) int {
	format := L.CheckString(1)
	buf := make([]byte, 0, len(format)+16)
	arg := 1
	for {
		i := strings.IndexByte(format, '%')
		if i < 0 {
			break
		}
		buf = append(buf, format[:i]...)
		format = format[i+1:]
		if strings.HasPrefix(format, "%") {
			buf = append(buf, '%')
			format = format[1:]
			continue
		}
		spec, n := parseFormatSpec(L, format)
		format = format[n:]
		arg++
		buf = spec.append(L, buf, arg)
	}
	L.Push(LString(append(buf, format...)))
	return 1
}

type formatSpec struct {
	flags       string
	width, prec int // -1 without one
	verb        byte
}

// parseFormatSpec parses what's after a `%`, and returns how long it is.
func parseFormatSpec(L *LState, str string) (formatSpec, int) {
	i := 0
	number := func() int {
		start := i
		for i < len(str) && i < start+2 && '0' <= str[i] && str[i] <= '9' {
			i++
		}
		n, _ := strconv.Atoi(str[start:i])
		return n
	}
	for i < len(str) && strings.IndexByte("-+ #0", str[i]) >= 0 {
		i++
	}
	spec := formatSpec{flags: str[:i], width: -1, prec: -1}
	if n := number(); n > 0 {
		spec.width = n
	}
	if i < len(str) && str[i] == '.' {
		i++
		spec.prec = number()
	}
	if i == len(str) || strings.IndexByte("cdiouxXeEfFgGaAqs", str[i]) < 0 {
		L.RaiseError("invalid option '%%%s' to 'format'", str[:intMin(i+1, len(str))])
	}
	spec.verb = str[i]
	return spec, i + 1
}

func (spec *formatSpec) has(flag byte) bool { return strings.IndexByte(spec.flags, flag) >= 0 }

func (spec *formatSpec) append(L *LState, buf []byte, arg int) []byte {
	if arg > L.GetTop() {
		L.ArgError(arg, "no value")
	}
	plain := spec.flags == "" && spec.width < 0 && spec.prec < 0
	switch spec.verb {
	case 's':
		str := L.ToStringMeta(L.Get(arg)).String()
		if spec.prec >= 0 && spec.prec < len(str) {
			str = str[:spec.prec]
		}
		return spec.pad(buf, str)
	case 'q':
		return appendQuoted(buf, L.CheckString(arg))
	case 'c':
		return spec.pad(buf, string([]byte{byte(L.CheckInt(arg))}))
	case 'd', 'i':
		n := int64(numberInt(L.CheckNumber(arg)))
		if plain {
			return strconv.AppendInt(buf, n, 10)
		}
		return fmt.Appendf(buf, spec.goFormat(spec.flags, 'd'), n)
	case 'o', 'u', 'x', 'X':
		v := L.CheckNumber(arg)
		n := uint64(numberInt(v)) // (a negative one is its two's complement)
		if v >= math.MaxInt64 && v < math.MaxUint64 {
			n = uint64(v)
		}
		flags := strings.NewReplacer("+", "", " ", "").Replace(spec.flags)
		if n == 0 || spec.verb == 'u' {
			flags = strings.ReplaceAll(flags, "#", "")
		}
		verb := spec.verb
		if verb == 'u' {
			verb = 'd'
		}
		return fmt.Appendf(buf, spec.goFormat(flags, verb), n)
	}
	return spec.appendFloat(buf, float64(L.CheckNumber(arg)))
}

func (spec *formatSpec) appendFloat(buf []byte, v float64) []byte {
	sign := ""
	if spec.has('+') {
		sign = "+"
	} else if spec.has(' ') {
		sign = " "
	}
	if str, ok := formatSpecial(v); ok {
		if str[0] != '-' {
			str = sign + str
		}
		if 'A' <= spec.verb && spec.verb <= 'Z' {
			str = strings.ToUpper(str)
		}
		return spec.pad(buf, str)
	}
	if spec.verb == 'a' || spec.verb == 'A' {
		str := strconv.FormatFloat(v, 'x', spec.prec, 64)
		if i := len(str) - 2; str[i] == '0' { // (Go's exponent has two digits)
			str = str[:i] + str[i+1:]
		}
		if str[0] != '-' {
			str = sign + str
		}
		if spec.verb == 'A' {
			str = strings.ToUpper(str)
		}
		return spec.pad(buf, str)
	}
	if spec.prec < 0 {
		with := *spec
		with.prec = 6
		spec = &with
	}
	return fmt.Appendf(buf, spec.goFormat(spec.flags, spec.verb), v)
}

// goFormat returns the format for Go's fmt.
func (spec *formatSpec) goFormat(flags string, verb byte) string {
	str := "%" + flags
	if spec.width >= 0 {
		str += strconv.Itoa(spec.width)
	}
	if spec.prec >= 0 {
		str += "." + strconv.Itoa(spec.prec)
	}
	return str + string(rune(verb))
}

// pad adds a string with spaces up to the width, which is in bytes.
func (spec *formatSpec) pad(buf []byte, str string) []byte {
	n := intMax(spec.width-len(str), 0)
	if spec.has('-') {
		return append(append(buf, str...), strings.Repeat(" ", n)...)
	}
	return append(append(buf, strings.Repeat(" ", n)...), str...)
}

// appendQuoted adds a string as Lua source, for %q.
func appendQuoted(buf []byte, str string) []byte {
	buf = append(buf, '"')
	for i := 0; i < len(str); i++ {
		switch ch := str[i]; ch {
		case '"', '\\', '\n':
			buf = append(buf, '\\', ch)
		case '\r':
			buf = append(buf, `\r`...)
		case 0:
			buf = append(buf, `\000`...)
		default:
			buf = append(buf, ch)
		}
	}
	return append(buf, '"')
}

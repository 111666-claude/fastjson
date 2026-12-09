package fastjson

import (
	"math/big"
	"strings"
)

// Equal reports whether v and x contain the same JSON value semantically.
//
// Unlike comparing the results of MarshalTo, Equal ignores:
//
//   - the order of object fields (objects are compared by decoded key names),
//   - the textual representation of numbers (1 and 1.0 are equal, while
//     numbers are compared by their exact decimal value, without converting
//     them to float64, so big integers keep their precision),
//   - the escaping of strings and object keys.
//
// Array element order is significant. Values of different JSON types are
// never equal; nested objects and arrays are compared recursively.
//
// Neither v nor x is modified by the call, and the comparison does not depend
// on the original byte representation of the values. Both values parsed by
// Parser and values constructed via Arena are supported.
//
// nil values are equal only to nil values.
func (v *Value) Equal(x *Value) bool {
	if v == nil || x == nil {
		return v == x
	}
	if v.t != x.t {
		return false
	}
	switch v.t {
	case TypeObject:
		return equalObject(&v.o, &x.o)
	case TypeArray:
		a, b := v.a, x.a
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if !a[i].Equal(b[i]) {
				return false
			}
		}
		return true
	case TypeString, typeRawString:
		return equalDecodedString(v.s, x.s)
	case TypeNumber:
		return equalNumber(v.s, x.s)
	case TypeTrue, TypeFalse, TypeNull:
		return true
	default:
		return false
	}
}

// equalObject compares two objects by decoded key names, ignoring field order.
//
// Neither object is modified: keys are decoded into local storage instead of
// calling Object.unescapeKeys.
func equalObject(a, b *Object) bool {
	kvsA, kvsB := a.kvs, b.kvs
	if len(kvsA) != len(kvsB) {
		return false
	}
	if len(kvsA) == 0 {
		return true
	}

	keysB := make([]string, len(kvsB))
	used := make([]bool, len(kvsB))
	for i, kv := range kvsB {
		keysB[i] = unescapeStringCopy(kv.k)
	}

	for _, kvA := range kvsA {
		key := unescapeStringCopy(kvA.k)
		j := -1
		for i := range kvsB {
			if !used[i] && keysB[i] == key {
				j = i
				break
			}
		}
		if j < 0 {
			return false
		}
		used[j] = true
		if !kvA.v.Equal(kvsB[j].v) {
			return false
		}
	}
	return true
}

// equalDecodedString reports whether the two raw (possibly escaped) JSON
// string contents decode to the same characters.
func equalDecodedString(a, b string) bool {
	if a == b {
		return true
	}
	return unescapeStringCopy(a) == unescapeStringCopy(b)
}

// unescapeStringCopy is like unescapeStringBestEffort, but it never writes
// through the memory backing s. Strings kept by the parser alias the parser
// buffer, so the in-place unescaping performed by unescapeStringBestEffort
// would mutate the parsed Value; here a fresh allocation is made whenever
// unescaping is actually required.
func unescapeStringCopy(s string) string {
	if strings.IndexByte(s, '\\') < 0 {
		return s
	}
	return unescapeStringBestEffort(string(append([]byte(nil), s...)))
}

// decimalNumber is an exact decimal representation of a JSON number.
//
// A finite value equals sign * digits * 10^exp, where digits has no leading
// zeros except for the single digit 0.
type decimalNumber struct {
	neg    bool
	digits string
	exp    int
	inf    int // +1 for +Inf, -1 for -Inf, 0 for finite numbers
	nan    bool
}

// equalNumber compares two raw JSON number texts by their exact decimal
// value. It never converts the numbers to float64, so integers larger than
// 2^53 are distinguished precisely.
func equalNumber(a, b string) bool {
	da, okA := parseDecimalNumber(a)
	db, okB := parseDecimalNumber(b)
	if !okA || !okB {
		// Unknown number spelling (for example a value produced outside the
		// parser): fall back to comparing the normalized texts directly.
		return normalizeNumberText(a) == normalizeNumberText(b)
	}
	if da.nan || db.nan {
		// NaN is unequal to everything, including another NaN, even when the
		// raw texts are byte-identical.
		return false
	}
	if da.inf != 0 || db.inf != 0 {
		return da.inf == db.inf
	}
	if a == b {
		return true
	}
	if da.digits == "0" || db.digits == "0" {
		// Zero has no sign: 0, -0 and 0.0 are equal.
		return da.digits == "0" && db.digits == "0"
	}
	if da.neg != db.neg {
		return false
	}

	// Compare sign * digitsA * 10^expA and sign * digitsB * 10^expB by
	// shifting both significands onto the smallest (most negative) scale, so
	// every shift is a multiplication and no division is ever needed.
	minExp := da.exp
	if db.exp < minExp {
		minExp = db.exp
	}
	ia, ib := new(big.Int), new(big.Int)
	if _, ok := ia.SetString(da.digits, 10); !ok {
		return normalizeNumberText(a) == normalizeNumberText(b)
	}
	if _, ok := ib.SetString(db.digits, 10); !ok {
		return normalizeNumberText(a) == normalizeNumberText(b)
	}
	multiplyPow10(ia, da.exp-minExp)
	multiplyPow10(ib, db.exp-minExp)
	return ia.Cmp(ib) == 0
}

// multiplyPow10 multiplies x in place by 10^n, where n must be non-negative.
func multiplyPow10(x *big.Int, n int) {
	if n == 0 {
		return
	}
	pow := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n)), nil)
	x.Mul(x, pow)
}

// parseDecimalNumber parses the raw number texts accepted by parseRawNumber,
// including the tolerated forms with elided integer or fraction parts and the
// non-standard inf/nan tokens.
func parseDecimalNumber(s string) (decimalNumber, bool) {
	var d decimalNumber

	if len(s) > 0 && (s[0] == '-' || s[0] == '+') {
		d.neg = s[0] == '-'
		s = s[1:]
	}

	switch {
	case len(s) >= 3 && strings.EqualFold(s[:3], "nan"):
		d.nan = true
		return d, true
	case len(s) >= 3 && strings.EqualFold(s[:3], "inf"):
		if d.neg {
			d.inf = -1
		} else {
			d.inf = 1
		}
		return d, true
	}

	if len(s) == 0 {
		return decimalNumber{}, false
	}

	var digits []byte
	fracLen := 0
	sawDigit := false
	i := 0
	for i < len(s) {
		ch := s[i]
		if ch >= '0' && ch <= '9' {
			digits = append(digits, ch)
			sawDigit = true
			i++
			continue
		}
		if ch != '.' {
			break
		}
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			digits = append(digits, s[i])
			fracLen++
			sawDigit = true
			i++
		}
		break
	}
	if !sawDigit {
		return decimalNumber{}, false
	}

	exp := -fracLen
	if i < len(s) {
		if s[i] != 'e' && s[i] != 'E' {
			return decimalNumber{}, false
		}
		e, ok := parseSignedDigits(s[i+1:])
		if !ok {
			return decimalNumber{}, false
		}
		exp += e
	}

	// Strip leading zeros while keeping a single zero digit.
	trimmed := strings.TrimLeft(string(digits), "0")
	if trimmed == "" {
		trimmed = "0"
	}
	d.digits = trimmed
	d.exp = exp
	if trimmed == "0" {
		d.neg = false
	}
	return d, true
}

// parseSignedDigits parses an optional sign followed by decimal digits.
func parseSignedDigits(s string) (int, bool) {
	if len(s) == 0 {
		return 0, false
	}
	neg := false
	if s[0] == '-' || s[0] == '+' {
		neg = s[0] == '-'
		s = s[1:]
	}
	if len(s) == 0 {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int(s[i]-'0')
	}
	if neg {
		return -n, true
	}
	return n, true
}

// normalizeNumberText is a best-effort textual fallback for number spellings
// not understood by parseDecimalNumber. It only strips insignificant leading
// zeros, so structurally different valid numbers are never reported as equal
// by accident.
func normalizeNumberText(s string) string {
	if strings.ContainsAny(s, ".eE") || len(s) == 0 {
		return s
	}
	neg := false
	if s[0] == '-' || s[0] == '+' {
		neg = s[0] == '-'
		s = s[1:]
	}
	s = strings.TrimLeft(s, "0")
	if s == "" {
		return "0"
	}
	if neg {
		return "-" + s
	}
	return s
}

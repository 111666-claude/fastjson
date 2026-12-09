package fastjson

import (
	"strconv"
	"strings"
	"unicode/utf16"
)

// Equal reports whether v and x are semantically equal JSON values.
//
// Unlike comparing MarshalTo output byte by byte, Equal ignores object
// field order and differences in number spelling (1 and 1.0 are equal),
// since it compares decoded values rather than their raw representation.
//
// The comparison rules are:
//
//   - Values of different types are never equal.
//   - Objects are equal when they contain the same decoded keys, each with
//     an equal value; key order is ignored.
//   - Arrays are equal when they contain the same values in the same order.
//   - Numbers are equal when their exact decimal values are equal.
//     Number strings are compared as decimals instead of being converted
//     to float64, so integers beyond the float64 precision are preserved.
//   - Strings are compared by their decoded contents, so an escaped
//     spelling compares equal to its plain form, e.g. the JSON source
//     "\"A\\nB\"" decodes to the same string as "\"A\nB\"".
//
// Equal doesn't modify v or x and doesn't depend on their raw byte format.
// Both parsed values and values created via Arena are supported.
func (v *Value) Equal(x *Value) bool {
	if v == nil || x == nil {
		return v == x
	}
	t, xt := v.t, x.t
	if t == typeRawString {
		t = TypeString
	}
	if xt == typeRawString {
		xt = TypeString
	}
	if t != xt {
		return false
	}
	switch t {
	case TypeObject:
		return equalObject(&v.o, &x.o)
	case TypeArray:
		if len(v.a) != len(x.a) {
			return false
		}
		for i, vv := range v.a {
			if !vv.Equal(x.a[i]) {
				return false
			}
		}
		return true
	case TypeString:
		return unescapeStringImmutable(v.s) == unescapeStringImmutable(x.s)
	case TypeNumber:
		return equalNumber(v.s, x.s)
	case TypeTrue, TypeFalse, TypeNull:
		return true
	default:
		return false
	}
}

// equalObject reports whether two objects are equal ignoring key order.
//
// Neither object is modified: keys are unescaped into local variables
// instead of calling Object.Get, which would mutate the object's keys.
func equalObject(o1, o2 *Object) bool {
	if len(o1.kvs) != len(o2.kvs) {
		return false
	}
	used := make([]bool, len(o2.kvs))
	for _, kv1 := range o1.kvs {
		key1 := objectKey(kv1.k, o1.keysUnescaped)
		matched := false
		for j, kv2 := range o2.kvs {
			if used[j] {
				continue
			}
			key2 := objectKey(kv2.k, o2.keysUnescaped)
			if key1 == key2 && kv1.v.Equal(kv2.v) {
				used[j] = true
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

// objectKey returns the decoded key of an object item without mutating
// the owning object. Keys stored via Arena are already decoded.
func objectKey(k string, keysUnescaped bool) string {
	if keysUnescaped || strings.IndexByte(k, '\\') < 0 {
		return k
	}
	return unescapeStringImmutable(k)
}

// unescapeStringImmutable is a non-mutating counterpart of
// unescapeStringBestEffort. It always allocates when the input contains
// escape sequences, so the parsed value is left untouched. The best-effort
// handling of invalid escape sequences mirrors unescapeStringBestEffort,
// keeping comparisons consistent with the library's string semantics.
func unescapeStringImmutable(s string) string {
	n := strings.IndexByte(s, '\\')
	if n < 0 {
		// Fast path - nothing to unescape.
		return s
	}

	// Slow path - unescape into a fresh buffer.
	b := make([]byte, n, len(s))
	copy(b, s[:n])
	s = s[n+1:]
	for len(s) > 0 {
		ch := s[0]
		s = s[1:]
		switch ch {
		case '"':
			b = append(b, '"')
		case '\\':
			b = append(b, '\\')
		case '/':
			b = append(b, '/')
		case 'b':
			b = append(b, '\b')
		case 'f':
			b = append(b, '\f')
		case 'n':
			b = append(b, '\n')
		case 'r':
			b = append(b, '\r')
		case 't':
			b = append(b, '\t')
		case 'u':
			if len(s) < 4 {
				// Too short escape sequence. Just store it unchanged.
				b = append(b, "\\u"...)
				break
			}
			xs := s[:4]
			x, err := strconv.ParseUint(xs, 16, 16)
			if err != nil {
				// Invalid escape sequence. Just store it unchanged.
				b = append(b, "\\u"...)
				break
			}
			s = s[4:]
			if !utf16.IsSurrogate(rune(x)) {
				b = append(b, string(rune(x))...)
				break
			}

			// Surrogate.
			// See https://en.wikipedia.org/wiki/Universal_Character_Set_characters#Surrogates
			if len(s) < 6 || s[0] != '\\' || s[1] != 'u' {
				b = append(b, "\\u"...)
				b = append(b, xs...)
				break
			}
			x1, err := strconv.ParseUint(s[2:6], 16, 16)
			if err != nil {
				b = append(b, "\\u"...)
				b = append(b, xs...)
				break
			}
			r := utf16.DecodeRune(rune(x), rune(x1))
			b = append(b, string(r)...)
			s = s[6:]
		default:
			// Unknown escape sequence. Just store it unchanged.
			b = append(b, '\\', ch)
		}
	}
	return string(b)
}

// equalNumber reports whether two raw JSON number strings represent
// the same numeric value. The values are compared as exact decimals,
// so spelling differences such as 1 vs 1.0 and 1e3 vs 1000 are ignored,
// while integers larger than 2^53 stay distinguishable and are never
// rounded through float64.
func equalNumber(s1, s2 string) bool {
	d1, ok1 := parseDecimal(s1)
	d2, ok2 := parseDecimal(s2)
	if !ok1 || !ok2 {
		// Non-finite tokens (NaN, Infinity) or malformed numbers do not
		// represent decimal values; fall back to spelling comparison.
		return s1 == s2
	}
	if d1.neg != d2.neg {
		// Zero may carry either sign, so signed zeros compare equal.
		return d1.isZero() && d2.isZero()
	}
	return compareDecimal(d1, d2) == 0
}

// decimal is a parsed finite JSON number reduced to a sign, the digit
// sequence of its significand with no leading zeros, and the number of
// fractional digits (scale) counted from the right end of the digits.
// A negative scale means trailing zeros implied by a positive exponent.
type decimal struct {
	neg    bool
	digits string
	scale  int
}

func (d decimal) isZero() bool {
	return len(d.digits) == 0
}

// parseDecimal parses a finite JSON number. It returns ok=false for
// the non-numeric tokens accepted by the parser, such as NaN/Infinity.
func parseDecimal(s string) (decimal, bool) {
	if len(s) == 0 {
		return decimal{}, false
	}
	neg := false
	switch s[0] {
	case '-':
		neg = true
		s = s[1:]
	case '+':
		s = s[1:]
	}
	if len(s) == 0 || s[0] < '0' || s[0] > '9' {
		// Reject NaN, Infinity and malformed numbers.
		return decimal{}, false
	}

	// Collect every digit while tracking the decimal point and exponent.
	// At the end scale is the number of digits right of the decimal point
	// after the exponent has been applied.
	digits := make([]byte, 0, len(s))
	scale := 0
	seenPoint := false
	seenExp := false
	for i := 0; i < len(s); {
		ch := s[i]
		switch {
		case ch >= '0' && ch <= '9':
			digits = append(digits, ch)
			if seenPoint && !seenExp {
				scale++
			}
			i++
		case ch == '.':
			if seenPoint || seenExp {
				return decimal{}, false
			}
			seenPoint = true
			i++
		case ch == 'e' || ch == 'E':
			if seenExp {
				return decimal{}, false
			}
			exp, err := parseExponent(s[i+1:])
			if err != nil {
				return decimal{}, false
			}
			seenExp = true
			scale -= exp
			i = len(s)
		default:
			return decimal{}, false
		}
	}

	first := 0
	for first < len(digits) && digits[first] == '0' {
		first++
	}
	digits = digits[first:]
	if len(digits) == 0 {
		// Any spelling of zero (0, -0, 0.0, 0e10, ...) canonicalizes here.
		return decimal{}, true
	}
	return decimal{
		neg:    neg,
		digits: string(digits),
		scale:  scale,
	}, true
}

func parseExponent(s string) (int, error) {
	if len(s) == 0 {
		return 0, strconv.ErrSyntax
	}
	neg := false
	switch s[0] {
	case '-':
		neg = true
		s = s[1:]
	case '+':
		s = s[1:]
	}
	if len(s) == 0 || s[0] < '0' || s[0] > '9' {
		return 0, strconv.ErrSyntax
	}
	exp := 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch < '0' || ch > '9' {
			return 0, strconv.ErrSyntax
		}
		digit := int(ch - '0')
		if exp > (int(^uint(0)>>1)-digit)/10 {
			// Exponent overflows int; reject it so the caller falls back
			// to raw spelling comparison instead of miscomparing magnitudes.
			return 0, strconv.ErrRange
		}
		exp = exp*10 + digit
	}
	if neg {
		exp = -exp
	}
	return exp, nil
}

// compareDecimal compares two finite decimals with the same sign,
// returning -1, 0 or 1.
//
// A value equals integer(digits) * 10^(-scale). Raw digit j occupies
// place len(digits)-1-j-scale, where place 0 is the units digit.
// When leading places match, values are compared place by place over the
// union of occupied places; places without a digit read as zero. No
// padding slices are allocated, so long digit strings cost only the
// comparison, and equal leading places bound the loop to input size.
func compareDecimal(d1, d2 decimal) int {
	if d1.isZero() || d2.isZero() {
		if d1.isZero() && d2.isZero() {
			return 0
		}
		if d1.isZero() {
			return -1
		}
		return 1
	}

	place1 := len(d1.digits) - 1 - d1.scale
	place2 := len(d2.digits) - 1 - d2.scale
	if place1 != place2 {
		if place1 < place2 {
			return signCmp(-1, d1.neg)
		}
		return signCmp(1, d1.neg)
	}

	lo1, lo2 := -d1.scale, -d2.scale
	lo := lo1
	if lo2 < lo {
		lo = lo2
	}
	for place := place1; place >= lo; place-- {
		c1, c2 := byte('0'), byte('0')
		if i := len(d1.digits) - 1 - d1.scale - place; i >= 0 && i < len(d1.digits) {
			c1 = d1.digits[i]
		}
		if i := len(d2.digits) - 1 - d2.scale - place; i >= 0 && i < len(d2.digits) {
			c2 = d2.digits[i]
		}
		if c1 != c2 {
			if c1 < c2 {
				return signCmp(-1, d1.neg)
			}
			return signCmp(1, d1.neg)
		}
	}
	return 0
}

// signCmp flips the comparison result for negative numbers.
func signCmp(cmp int, neg bool) int {
	if neg {
		return -cmp
	}
	return cmp
}

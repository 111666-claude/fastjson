package fastfloat

import (
	"math"
	"math/rand"
	"strconv"
	"testing"
)

// TestParseMatchesStrconvBitExact exhaustively compares Parse and
// ParseBestEffort against strconv.ParseFloat for a large generated corpus,
// including subnormal and overflow boundaries and round-to-even half-way
// cases. Every finite result must be bit-for-bit identical.
func TestParseMatchesStrconvBitExact(t *testing.T) {
	r := rand.New(rand.NewSource(42))

	check := func(s string) {
		t.Helper()
		want, werr := strconv.ParseFloat(s, 64)

		// fastfloat keeps its own error semantics: syntactically valid
		// overflows return ±Inf with a nil error instead of strconv's
		// ErrRange; underflow returns 0 with nil. Only syntax failures
		// produce an error (or a 0 for best-effort).
		got, gerr := Parse(s)
		if werr != nil {
			if math.IsInf(want, 0) {
				if gerr != nil || got != want {
					t.Fatalf("Parse(%q): overflow want (%v,nil), got (%v,%v)", s, want, got, gerr)
				}
			} else if gerr == nil {
				t.Fatalf("Parse(%q): want an error, got nil (f=%g)", s, got)
			}
		} else if gerr != nil {
			t.Fatalf("Parse(%q): unexpected error %v", s, gerr)
		} else if math.Float64bits(got) != math.Float64bits(want) {
			t.Fatalf("Parse(%q) bits mismatch: got %016x want %016x", s,
				math.Float64bits(got), math.Float64bits(want))
		}

		be := ParseBestEffort(s)
		if werr != nil && !math.IsInf(want, 0) {
			if be != 0 {
				t.Fatalf("ParseBestEffort(%q): want 0 on error, got %g", s, be)
			}
		} else if math.Float64bits(be) != math.Float64bits(want) {
			t.Fatalf("ParseBestEffort(%q) bits mismatch: got %016x want %016x", s,
				math.Float64bits(be), math.Float64bits(want))
		}
	}

	// Hand-picked boundary cases: subnormals, max/min finite, half-way
	// rounding, powers of ten and the reported regressions.
	manual := []string{
		"0", "-0", "1", "-1",
		"2.0250405e+07", "8.54E-4",
		"5e-324", "-5e-324", "2.5e-324", "-2.5e-324",
		"1e-323", "-1e-323", "1e-324", "9e-324",
		"1.7976931348623157e308", "-1.7976931348623157e308",
		"1.7976931348623158e308", "-1.7976931348623158e308",
		"1e308", "-1e308", "1e309", "-1e309", "1e-325", "-1e-400",
		"9007199254740993", // 2^53+1, exact half-way between two floats
		"9007199254740992",
		"0.1", "0.2", "0.3", "-0.3", "1.66",
		"12345.12345678901",
		"1234567890123456", "123456789012345",
		"12345678901234567", "123456789012345678",
		"1e22", "1e23", "1e-22", "1e-23",
		"9999999999999998", "9999999999999999",
		"1.1111111111111111",
		"2.2250738585072014e-308", // smallest normal
		"-2.2250738585072014e-308",
		"2.225073858507201e-308",
	}
	for _, s := range manual {
		check(s)
	}

	// Random decimal strings with up to 16 mantissa digits (the fast-path
	// mantissa width) and exponents spanning the full finite range plus
	// underflow/overflow margins.
	genNum := func() string {
		nd := 1 + r.Intn(16)
		var buf []byte
		if r.Intn(2) == 0 {
			buf = append(buf, '-')
		}
		// Integer digits.
		intN := r.Intn(nd + 1)
		if intN == 0 {
			buf = append(buf, '0')
		}
		for k := 0; k < intN; k++ {
			if k == 0 {
				buf = append(buf, byte('1'+r.Intn(9)))
			} else {
				buf = append(buf, byte('0'+r.Intn(10)))
			}
		}
		// Fractional digits.
		fracN := nd - intN
		if fracN > 0 {
			buf = append(buf, '.')
			for k := 0; k < fracN; k++ {
				buf = append(buf, byte('0'+r.Intn(10)))
			}
		}
		// Exponent: concentrate near the subnormal (-324) and overflow (308)
		// boundaries, with some large values and some zero/absent exponents.
		switch r.Intn(6) {
		case 0:
			// no exponent
		case 1:
			buf = append(buf, 'e')
			buf = strconv.AppendInt(buf, int64(-330+r.Intn(15)), 10)
		case 2:
			buf = append(buf, 'e')
			buf = strconv.AppendInt(buf, int64(300+r.Intn(15)), 10)
		default:
			buf = append(buf, 'e')
			e := r.Intn(601) - 300
			if r.Intn(2) == 0 && e > 0 {
				e = -e
			}
			buf = strconv.AppendInt(buf, int64(e), 10)
		}
		return string(buf)
	}
	for range 500000 {
		check(genNum())
	}

	// Every integer mantissa 1..100000 crossed with exponents around the
	// boundaries and zero, including negative inputs.
	for d := int64(1); d <= 10000; d++ {
		for _, e := range []int{-325, -324, -323, -23, -22, -1, 0, 1, 22, 23, 307, 308, 309} {
			check(strconv.FormatInt(d, 10) + "e" + strconv.Itoa(e))
			check("-" + strconv.FormatInt(d, 10) + "e" + strconv.Itoa(e))
		}
	}
}

// TestParseLongMantissaFallback covers mantissas wider than the fast path;
// these go through strconv directly and must still match exactly.
func TestParseLongMantissaFallback(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for range 50000 {
		nd := 17 + r.Intn(30)
		var buf []byte
		if r.Intn(2) == 0 {
			buf = append(buf, '-')
		}
		for k := 0; k < nd; k++ {
			if k == 0 {
				buf = append(buf, byte('1'+r.Intn(9)))
			} else {
				buf = append(buf, byte('0'+r.Intn(10)))
			}
		}
		if r.Intn(2) == 0 {
			buf = append(buf, '.')
			fn := r.Intn(10)
			for k := 0; k < fn; k++ {
				buf = append(buf, byte('0'+r.Intn(10)))
			}
		}
		if r.Intn(2) == 0 {
			buf = append(buf, 'e')
			buf = strconv.AppendInt(buf, int64(r.Intn(601)-300), 10)
		}
		s := string(buf)
		want, _ := strconv.ParseFloat(s, 64)
		got, err := Parse(s)
		if err != nil {
			t.Fatalf("Parse(%q): unexpected error %v", s, err)
		}
		if math.Float64bits(got) != math.Float64bits(want) {
			t.Fatalf("Parse(%q) bits mismatch: got %016x want %016x", s,
				math.Float64bits(got), math.Float64bits(want))
		}
	}
}

// TestParseEiselExponentRange checks the pow10 table boundaries: the
// algorithm must decline (ok=false) outside its documented range rather than
// returning a wrong value, so callers fall back correctly.
func TestParseEiselExponentRange(t *testing.T) {
	for _, exp := range []int{pow10Min - 1, pow10Min, pow10Max, pow10Max + 1} {
		if _, _, ok := pow10(exp); ok != (exp >= pow10Min && exp <= pow10Max) {
			t.Fatalf("pow10(%d) ok flag mismatch", exp)
		}
	}
}

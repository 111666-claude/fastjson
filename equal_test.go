package fastjson

import (
	"testing"
)

func TestValueEqualParsed(t *testing.T) {
	t.Run("equal", func(t *testing.T) {
		cases := []struct {
			a, b string
		}{
			// Field order and number spelling are ignored.
			{`{"a":1,"b":[2,"x"]}`, `{"b":[2,"x"],"a":1.0}`},
			// Nested objects recurse with unordered keys.
			{`{"o":{"a":[1,2],"b":{}},"x":null}`, `{"x":null,"o":{"b":{},"a":[1,2.0]}}`},
			// Empty containers.
			{`{}`, `{}`},
			{`[]`, `[]`},
			// Escaped object keys decode to the same key.
			{`{"a\"b":1}`, `{"a\u0022b":1}`},
			{`{"kA":1}`, `{"k\u0041":1}`},
			{`{"é":1}`, `{"\u00e9":1}`},
			// Escaped string values decode to the same string.
			{`["a\nb"]`, `["a\u000ab"]`},
			{`["AB"]`, `["A\u0042"]`},
			{`["😀"]`, `["\ud83d\ude00"]`},
			// Numbers are compared by exact decimal value.
			{`[1]`, `[1.0]`},
			{`[1000]`, `[1e3]`},
			{`[1.50]`, `[1.5]`},
			{`[0]`, `[-0]`},
			{`[0.00]`, `[0e10]`},
			{`[0.1]`, `[1e-1]`},
			{`[0.0001]`, `[1e-4]`},
			{`[9007199254740993]`, `[9007199254740993]`},
			{`[123456789012345678901234567890]`, `[123456789012345678901234567890]`},
			{`[-1.25e2]`, `[-125]`},
			{`[007]`, `[7]`},
			{`[1.5e3]`, `[1500]`},
			{`[1e21]`, `[1000000000000000000000]`},
			{`[1e-20]`, `[0.00000000000000000001]`},
			// Overflowed exponents keep equal raw spellings comparable.
			{`[1e999999999999999999999999]`, `[1e999999999999999999999999]`},
			// Scalars.
			{`null`, `null`},
			{`true`, `true`},
			{`false`, `false`},
			{`"same"`, `"same"`},
		}
		for _, tc := range cases {
			va := mustParse(t, tc.a)
			vb := mustParse(t, tc.b)
			if !va.Equal(vb) {
				t.Fatalf("expected equal:\n  %s\n  %s", tc.a, tc.b)
			}
			if !vb.Equal(va) {
				t.Fatalf("expected equal (reversed order):\n  %s\n  %s", tc.b, tc.a)
			}
		}
	})

	t.Run("notEqual", func(t *testing.T) {
		cases := []struct {
			a, b string
		}{
			// Array order is significant.
			{`{"a":1,"b":[2,"x"]}`, `{"b":["x",2],"a":1.0}`},
			{`[1,2,3]`, `[1,3,2]`},
			// Integers beyond float64 precision must stay distinguishable.
			{`[9007199254740993]`, `[9007199254740992]`},
			{`9007199254740993`, `9007199254740992`},
			// Different numeric values.
			{`1`, `2`},
			{`1.0`, `1.01`},
			{`-1`, `1`},
			{`100`, `10`},
			{`0.1`, `0.10000000000000001`},
			// Different object key sets.
			{`{"a":1}`, `{"a":1,"b":2}`},
			{`{"a":1}`, `{"b":1}`},
			// Same keys, different values.
			{`{"a":1}`, `{"a":2}`},
			// Escaped key decodes to a different key.
			{`{"a\"b":1}`, `{"ab":1}`},
			// Different strings.
			{`"a"`, `"b"`},
			{`"a\nb"`, `"ab"`},
			// Different types never compare equal.
			{`1`, `"1"`},
			{`{}`, `[]`},
			{`null`, `false`},
			{`true`, `1`},
			{`false`, `0`},
			{`[1]`, `[1,null]`},
			// Non-finite number tokens do not match decimals.
			{`1`, `nan`},
			{`nan`, `inf`},
			// Overflowed exponents fall back to raw spelling comparison.
			{`1e999999999999999999999999`, `2e999999999999999999999999`},
		}
		for _, tc := range cases {
			va := mustParse(t, tc.a)
			vb := mustParse(t, tc.b)
			if va.Equal(vb) {
				t.Fatalf("expected not equal:\n  %s\n  %s", tc.a, tc.b)
			}
			if vb.Equal(va) {
				t.Fatalf("expected not equal (reversed order):\n  %s\n  %s", tc.b, tc.a)
			}
		}
	})
}

func TestValueEqualArena(t *testing.T) {
	var a Arena
	build := func() *Value {
		o := a.NewObject()
		o.Set("a", a.NewNumberString("1.0"))
		arr := a.NewArray()
		arr.SetArrayItem(0, a.NewNumberInt(2))
		arr.SetArrayItem(1, a.NewString("x"))
		o.Set("b", arr)
		return o
	}

	parsed := mustParse(t, `{"a":1,"b":[2,"x"]}`)
	arenaVal := build()
	if !parsed.Equal(arenaVal) {
		t.Fatalf("parsed value and arena value must be equal")
	}
	if !arenaVal.Equal(parsed) {
		t.Fatalf("arena value and parsed value must be equal")
	}

	// Two independently built arena values compare equal as well.
	a.Reset()
	other := build()
	if !arenaVal.Equal(other) {
		t.Fatalf("two arena-built values must be equal")
	}

	// A big integer built from its exact string keeps its precision.
	a.Reset()
	big1 := a.NewNumberString("9007199254740993")
	big2 := a.NewNumberString("9007199254740992")
	if big1.Equal(big2) {
		t.Fatalf("big integers differing by one must not be equal")
	}
	if !big1.Equal(a.NewNumberString("9007199254740993.0")) {
		t.Fatalf("big integer and its decimal spelling must be equal")
	}
}

func TestValueEqualDoesNotMutate(t *testing.T) {
	// Parsed values keep raw, escaped bytes until Type/Get/Visit force
	// unescaping. Equal must leave both values in their original state.
	src := `{"kA":[1,"a\nb"],"n":1.0}`
	v1 := mustParse(t, src)
	v2 := mustParse(t, `{"n":1,"kA":[1.0,"a\nb"]}`)

	before1 := v1.String()
	before2 := v2.String()
	if !v1.Equal(v2) {
		t.Fatalf("values must be equal")
	}
	after1 := v1.String()
	after2 := v2.String()
	if before1 != after1 {
		t.Fatalf("Equal mutated first value:\nbefore %s\nafter  %s", before1, after1)
	}
	if before2 != after2 {
		t.Fatalf("Equal mutated second value:\nbefore %s\nafter  %s", before2, after2)
	}
	if got := v1.String(); got != src {
		t.Fatalf("marshaled output changed; got %s; want %s", got, src)
	}

	// Get still works after Equal and yields consistent results.
	if got := v1.Get("kA").String(); got != `[1,"a\nb"]` {
		t.Fatalf("unexpected Get result after Equal: %s", got)
	}
	if !v1.Equal(v2) {
		t.Fatalf("values must stay equal after Get")
	}
}

func TestValueEqualNil(t *testing.T) {
	v := mustParse(t, `1`)
	if v.Equal(nil) {
		t.Fatalf("value must not equal nil")
	}
	var nilValue *Value
	if !nilValue.Equal(nil) {
		t.Fatalf("two nil values must be equal")
	}
	if nilValue.Equal(v) {
		t.Fatalf("nil value must not equal non-nil value")
	}
}

func TestParseDecimal(t *testing.T) {
	equalPairs := [][2]string{
		{"1", "1.0"},
		{"1", "01"},
		{"007", "7"},
		{"1000", "1e3"},
		{"1000", "1.0e3"},
		{"0.1", "1e-1"},
		{"0.0001", "1e-4"},
		{"125", "1.25e2"},
		{"-125", "-1.25e2"},
		{"0", "-0"},
		{"0.0", "0e10"},
		{"1.5", "1.50"},
		{"9007199254740993", "9007199254740993.0"},
	}
	for _, p := range equalPairs {
		d1, ok1 := parseDecimal(p[0])
		d2, ok2 := parseDecimal(p[1])
		if !ok1 || !ok2 {
			t.Fatalf("parseDecimal rejected valid numbers: %q %q", p[0], p[1])
		}
		if compareDecimal(d1, d2) != 0 {
			t.Fatalf("expected equal decimals: %q %q", p[0], p[1])
		}
	}

	// compareDecimal assumes equal signs; sign handling lives in equalNumber.
	lessPairs := [][2]string{
		{"1", "2"},
		{"9007199254740992", "9007199254740993"},
		{"0.1", "0.10000000000000001"},
		{"1.99", "2"},
		{"1e-3", "1e-2"},
		{"-2", "-1"},
		{"-1.5", "-1.25"},
	}
	for _, p := range lessPairs {
		d1, _ := parseDecimal(p[0])
		d2, _ := parseDecimal(p[1])
		if compareDecimal(d1, d2) >= 0 {
			t.Fatalf("expected %q < %q", p[0], p[1])
		}
		if compareDecimal(d2, d1) <= 0 {
			t.Fatalf("expected %q > %q", p[1], p[0])
		}
	}

	rejected := []string{
		"", "nan", "NaN", "inf", "Infinity", "-Infinity",
		"1..2", "1e", "1e+", "1ee2", "1.2.3",
		// Exponents overflowing int must be rejected, not misparsed.
		"1e999999999999999999999999",
		"1e-999999999999999999999999",
	}
	for _, s := range rejected {
		if _, ok := parseDecimal(s); ok {
			t.Fatalf("parseDecimal unexpectedly accepted %q", s)
		}
	}
}

func mustParse(t testing.TB, s string) *Value {
	t.Helper()
	v, err := Parse(s)
	if err != nil {
		t.Fatalf("unexpected error parsing %q: %s", s, err)
	}
	return v
}

func BenchmarkValueEqual(b *testing.B) {
	cases := []struct {
		name string
		a, b string
	}{
		{"scalars", `1.0`, `1`},
		{"flat_object", `{"a":1,"b":[2,"x"],"c":null}`, `{"c":null,"b":[2,"x"],"a":1.0}`},
		{"big_integers", `9007199254740993`, `9007199254740992`},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			va := mustParse(b, tc.a)
			vb := mustParse(b, tc.b)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if va.Equal(vb) {
					if tc.name == "big_integers" {
						b.Fatal("big integers must not be equal")
					}
				}
			}
		})
	}
}

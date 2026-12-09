package fastjson

import (
	"testing"
)

func TestValueEqual(t *testing.T) {
	t.Run("primitives", func(t *testing.T) {
		equalPairs := [][2]string{
			{`null`, `null`},
			{`true`, `true`},
			{`false`, `false`},
			{`"abc"`, `"abc"`},
			{`0`, `0`},
			{`1`, `1.0`},
			{`1`, `1.000`},
			{`-0`, `0`},
			{`100`, `1e2`},
			{`0.5`, `5e-1`},
			{`12.`, `12`},
			{`.25`, `0.25`},
			{`9007199254740993`, `9007199254740993.0`},
			{`123456789012345678901234567890`, `1.23456789012345678901234567890e29`},
			{`-1.5E3`, `-1500`},
			{`inf`, `INF`},
			{`-inf`, `-INF`},
			{`"line\nbreak"`, `"line\u000abreak"`},
			{`"héllo"`, `"héllo"`},
			{`"emoji😀"`, `"emoji😀"`},
			{`"quote\"and\\slash"`, `"quote\"and\\slash"`},
		}
		for _, pair := range equalPairs {
			a := mustParse(t, pair[0])
			b := mustParse(t, pair[1])
			if !a.Equal(b) {
				t.Fatalf("expected %s == %s", pair[0], pair[1])
			}
			if !b.Equal(a) {
				t.Fatalf("expected %s == %s (reversed)", pair[1], pair[0])
			}
		}

		unequalPairs := [][2]string{
			{`null`, `false`},
			{`true`, `1`},
			{`false`, `0`},
			{`"1"`, `1`},
			{`null`, `[]`},
			{`{}`, `[]`},
			{`"abc"`, `"abd"`},
			{`1`, `-1`},
			{`0.1`, `0.10000000000000001`},
			{`9007199254740993`, `9007199254740992`},
			{`100`, `10`},
			{`1e2`, `1e3`},
			{`inf`, `-inf`},
			{`inf`, `1e999999`},
			{`nan`, `nan`},
			{`nan`, `null`},
		}
		for _, pair := range unequalPairs {
			a := mustParse(t, pair[0])
			b := mustParse(t, pair[1])
			if a.Equal(b) {
				t.Fatalf("expected %s != %s", pair[0], pair[1])
			}
			if b.Equal(a) {
				t.Fatalf("expected %s != %s (reversed)", pair[1], pair[0])
			}
		}
	})

	t.Run("objects_ignore_field_order", func(t *testing.T) {
		a := mustParse(t, `{"a":1,"b":[2,"x"]}`)
		b := mustParse(t, `{"b":[2,"x"],"a":1.0}`)
		if !a.Equal(b) {
			t.Fatalf("expected objects with reordered fields and equivalent numbers to be equal")
		}

		unequal := [][2]string{
			{`{"a":1}`, `{"a":2}`},
			{`{"a":1}`, `{"b":1}`},
			{`{"a":1}`, `{"a":1,"b":2}`},
			{`{"a":1,"b":2}`, `{"a":1,"c":2}`},
			// Duplicate keys matter: the decoded key multiset must match.
			{`{"a":1,"a":2}`, `{"a":1,"b":2}`},
			{`{"a":1,"a":2}`, `{"a":2,"a":1}`},
		}
		for _, pair := range unequal {
			x := mustParse(t, pair[0])
			y := mustParse(t, pair[1])
			if x.Equal(y) {
				t.Fatalf("expected %s != %s", pair[0], pair[1])
			}
		}

		equalDup := [2]string{`{"a":1,"a":2}`, `{"a":1,"a":2}`}
		if !mustParse(t, equalDup[0]).Equal(mustParse(t, equalDup[1])) {
			t.Fatalf("expected duplicate-key objects with same entries to be equal")
		}
	})

	t.Run("arrays_keep_order", func(t *testing.T) {
		if !mustParse(t, `[1,"a",null,{"x":[2,3]}]`).
			Equal(mustParse(t, `[1.0,"a",null,{"x":[2.0,3.0]}]`)) {
			t.Fatalf("expected nested arrays to be equal")
		}
		if mustParse(t, `[1,2,3]`).Equal(mustParse(t, `[3,2,1]`)) {
			t.Fatalf("expected arrays with swapped order to be unequal")
		}
		if mustParse(t, `[1,2]`).Equal(mustParse(t, `[1,2,3]`)) {
			t.Fatalf("expected arrays with different lengths to be unequal")
		}
	})

	t.Run("escaped_keys", func(t *testing.T) {
		a := mustParse(t, `{"key\nwith\tescapes":1,"plain":"x"}`)
		b := mustParse(t, `{"plain":"x","key\u000awith\tescapes":1.0}`)
		if !a.Equal(b) {
			t.Fatalf("expected objects with differently escaped keys to be equal")
		}
		c := mustParse(t, `{"key\nwith escapes":1}`)
		if a.Equal(c) {
			t.Fatalf("expected objects with different decoded keys to be unequal")
		}
	})

	t.Run("arena_values", func(t *testing.T) {
		parsed := mustParse(t, `{"a":1,"b":[2,"x"],"c":{"d":9007199254740993},"s":"q"}`)

		var a Arena
		obj := a.NewObject()
		obj.Set("s", a.NewString("q"))
		obj.Set("a", a.NewNumberInt(1))
		arr := a.NewArray()
		arr.SetArrayItem(0, a.NewNumberInt(2))
		arr.SetArrayItem(1, a.NewString("x"))
		obj.Set("b", arr)
		nested := a.NewObject()
		nested.Set("d", a.NewNumberString("9007199254740993.0"))
		obj.Set("c", nested)

		if !parsed.Equal(obj) {
			t.Fatalf("expected parsed value and arena-built value to be equal:\nparsed: %s\narena:  %s",
				parsed.String(), obj.String())
		}

		nested.Set("d", a.NewNumberString("9007199254740992"))
		if parsed.Equal(obj) {
			t.Fatalf("expected big integer differing by one to be unequal")
		}

		// Arena strings created with escape sequences stay raw until Type()
		// is called; Equal must decode them without touching that state.
		if !a.NewString("line\nbreak").Equal(mustParse(t, `"line\u000abreak"`)) {
			t.Fatalf("expected arena string and parsed escaped string to be equal")
		}
	})

	t.Run("nil_values", func(t *testing.T) {
		var nilValue *Value
		if !nilValue.Equal(nil) {
			t.Fatalf("expected two nil values to be equal")
		}
		if nilValue.Equal(mustParse(t, `null`)) {
			t.Fatalf("expected nil pointer not to equal a null Value")
		}
		if mustParse(t, `null`).Equal(nil) {
			t.Fatalf("expected a null Value not to equal nil pointer")
		}
	})
}

func TestValueEqualDoesNotMutate(t *testing.T) {
	// Strings and object keys parsed from input stay in their raw, escaped
	// form until Type()/Visit()/Get() unescape them in place. Equal must leave
	// that state, and the marshaled output, untouched.
	raw := `{"key\n1":[1,"line\nbreak",{"a":1.0}],"key\n2":"x"}`
	a := mustParse(t, raw)
	b := mustParse(t, `{"key\n2":"x","key\u000a1":[1.0,"line\u000abreak",{"a":1}]}`)

	wantA := a.MarshalTo(nil)
	wantB := b.MarshalTo(nil)
	if !a.Equal(b) {
		t.Fatalf("expected values to be equal")
	}
	if got := a.MarshalTo(nil); string(got) != string(wantA) {
		t.Fatalf("Equal mutated first value:\nbefore: %s\nafter:  %s", wantA, got)
	}
	if got := b.MarshalTo(nil); string(got) != string(wantB) {
		t.Fatalf("Equal mutated second value:\nbefore: %s\nafter:  %s", wantB, got)
	}

	// The raw string state must be preserved (Type would flip it to TypeString).
	str := mustParse(t, `"a\nb"`)
	if str.t != typeRawString {
		t.Fatalf("test setup: expected parsed string to start as typeRawString")
	}
	str.Equal(mustParse(t, `"a\u000ab"`))
	if str.t != typeRawString {
		t.Fatalf("Equal mutated the Value type from typeRawString to %v", str.t)
	}
	if str.s != `a\nb` {
		t.Fatalf("Equal mutated the raw string contents: got %q", str.s)
	}

	obj := mustParse(t, `{"k\\ey":1}`)
	if obj.o.keysUnescaped {
		t.Fatalf("test setup: expected parsed object keys to stay raw")
	}
	obj.Equal(mustParse(t, `{"k\\ey":1.0}`))
	if obj.o.keysUnescaped {
		t.Fatalf("Equal unescaped object keys in place")
	}

	// Get and MarshalTo behavior is unchanged after Equal.
	got, err := a.Get("key\n1").Get("1").StringBytes()
	if err != nil || string(got) != "line\nbreak" {
		t.Fatalf("Get/StringBytes behavior changed after Equal; got %q, err: %v", got, err)
	}
	if got := a.MarshalTo(nil); string(got) != raw {
		t.Fatalf("MarshalTo output changed after Equal:\nwant: %s\ngot:  %s", raw, got)
	}
}

func TestParseDecimalNumber(t *testing.T) {
	type expected struct {
		neg    bool
		digits string
		exp    int
		inf    int
		nan    bool
		ok     bool
	}
	cases := []struct {
		s    string
		want expected
	}{
		{`0`, expected{digits: "0", exp: 0, ok: true}},
		{`-0`, expected{digits: "0", exp: 0, ok: true}},
		{`1`, expected{digits: "1", ok: true}},
		{`1.0`, expected{digits: "10", exp: -1, ok: true}},
		{`00120`, expected{digits: "120", ok: true}},
		{`12.`, expected{digits: "12", ok: true}},
		{`.25`, expected{digits: "25", exp: -2, ok: true}},
		{`-.25`, expected{neg: true, digits: "25", exp: -2, ok: true}},
		{`1.5e3`, expected{digits: "15", exp: 2, ok: true}},
		{`1.5E-3`, expected{digits: "15", exp: -4, ok: true}},
		{`9007199254740993`, expected{digits: "9007199254740993", ok: true}},
		{`inf`, expected{inf: 1, ok: true}},
		{`-INF`, expected{neg: true, inf: -1, ok: true}},
		{`NaN`, expected{nan: true, ok: true}},
		{`-`, expected{ok: false}},
		{`12a`, expected{ok: false}},
		{`1e`, expected{ok: false}},
	}
	for _, tc := range cases {
		got, ok := parseDecimalNumber(tc.s)
		if ok != tc.want.ok {
			t.Fatalf("parseDecimalNumber(%q): ok=%v, want %v", tc.s, ok, tc.want.ok)
		}
		if !ok {
			continue
		}
		if got.neg != tc.want.neg || got.digits != tc.want.digits ||
			got.exp != tc.want.exp || got.inf != tc.want.inf || got.nan != tc.want.nan {
			t.Fatalf("parseDecimalNumber(%q) = %+v, want %+v", tc.s, got, tc.want)
		}
	}
}

func mustParse(t *testing.T, s string) *Value {
	t.Helper()
	v, err := Parse(s)
	if err != nil {
		t.Fatalf("unexpected error parsing %q: %s", s, err)
	}
	return v
}

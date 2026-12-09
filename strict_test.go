package fastjson

import (
	"strings"
	"testing"
)

func TestValidateStrict(t *testing.T) {
	// Valid JSON must pass strict validation.
	valid := []string{
		`"foobar"`,
		`""`,
		`"é"`,
		`"😀"`,
		`"Дԫؼ�hongꣴ"`,
		`"a\nb\tc\"d\\e\/f\bg\fh\ri"`,
		`"Aé😀"`,
		`"😀"`,
		`"\\uD800"`,
		`{"key":"value"}`,
		`{"é":"😀"}`,
		`{"a":[1,"x",{"b":"é"},["😀",null,true]]}`,
		`["é","😀",{"k":"v"}]`,
		`123`,
		`-12.34e+5`,
		`true`,
		`false`,
		`null`,
	}
	for _, s := range valid {
		if err := ValidateStrict(s); err != nil {
			t.Fatalf("unexpected error for valid JSON %q: %s", s, err)
		}
		if err := ValidateBytesStrict([]byte(s)); err != nil {
			t.Fatalf("unexpected error for valid JSON bytes %q: %s", s, err)
		}
	}

	// Invalid Unicode must be rejected by strict validation.
	invalid := []string{
		// Invalid UTF-8 bytes.
		"\"\xff\"",
		"\"\xc0\x80\"",     // overlong encoding of NUL
		"\"\xe0\x80\x80\"", // overlong encoding
		"\"\xc3\"",         // truncated multi-byte sequence
		"\"\xc3\x28\"",     // invalid continuation byte
		"\"\xed\xa0\x80\"", // UTF-8 encoded high surrogate (CESU-8)
		"\"\xed\xb0\x80\"", // UTF-8 encoded low surrogate (CESU-8)
		"\"a\xffb\"",
		// Unpaired surrogates in \uXXXX escape sequences.
		`"\uD800"`,
		`"\uDBFF"`,
		`"\uDC00"`,
		`"\uDFFF"`,
		`"a\uD800b"`,
		`"\uD800\uD800"`, // high surrogate followed by high surrogate
		`"\uD800A"`,      // high surrogate followed by non-surrogate escape
		`"\uDC00\uD800"`, // low surrogate followed by high surrogate
		`"\uD83DA"`,      // high surrogate followed by non-surrogate
		// Invalid Unicode in object keys.
		"{\"\xff\":1}",
		`{"\uD800":1}`,
		`{"\uDC00":1}`,
		// Invalid Unicode nested inside arrays and objects.
		`["\xff"]`,
		`["\uD800"]`,
		`{"a":"\xff"}`,
		`{"a":"\uD800"}`,
		`{"a":[{"b":"\uDC00"}]}`,
		`[1,["ok",{"k":["\xff"]}]]`,
	}
	for _, s := range invalid {
		if err := ValidateStrict(s); err == nil {
			t.Fatalf("expecting error for invalid JSON %q", s)
		}
		if err := ValidateBytesStrict([]byte(s)); err == nil {
			t.Fatalf("expecting error for invalid JSON bytes %q", s)
		}
	}

	// The default lenient validation must keep accepting invalid Unicode.
	lenient := []string{
		"\"\xff\"",
		`"\uD800"`,
		`"\uDC00"`,
		"{\"\xff\":1}",
		`{"\uD800":"\uDC00"}`,
	}
	for _, s := range lenient {
		if err := Validate(s); err != nil {
			t.Fatalf("unexpected error from lenient Validate for %q: %s", s, err)
		}
		if err := ValidateBytes([]byte(s)); err != nil {
			t.Fatalf("unexpected error from lenient ValidateBytes for %q: %s", s, err)
		}
	}
}

func TestParseStrict(t *testing.T) {
	// Valid JSON must be parsed identically by Parse and ParseStrict.
	valid := []string{
		`"foobar"`,
		`"é"`,
		`"😀"`,
		`"a\nb\tAé😀"`,
		`"\\uD800"`,
		`{"key":"value","n":123,"a":[1,"x",{"b":"é"},["😀",null,true,false]]}`,
		`["é","😀",{"k":"v"}]`,
		`123`,
		`-12.34e+5`,
		`true`,
		`false`,
		`null`,
	}
	var p, ps Parser
	for _, s := range valid {
		v, err := p.Parse(s)
		if err != nil {
			t.Fatalf("unexpected error from Parse for %q: %s", s, err)
		}
		vs, err := ps.ParseStrict(s)
		if err != nil {
			t.Fatalf("unexpected error from ParseStrict for %q: %s", s, err)
		}
		if v.String() != vs.String() {
			t.Fatalf("ParseStrict result mismatch for %q: got %q; want %q", s, vs.String(), v.String())
		}
		vb, err := ps.ParseBytesStrict([]byte(s))
		if err != nil {
			t.Fatalf("unexpected error from ParseBytesStrict for %q: %s", s, err)
		}
		if v.String() != vb.String() {
			t.Fatalf("ParseBytesStrict result mismatch for %q: got %q; want %q", s, vb.String(), v.String())
		}
	}

	// The unescaped string contents must match between Parse and ParseStrict.
	v, err := p.Parse(`"😀é"`)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	vs, err := ps.ParseStrict(`"😀é"`)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if string(vs.GetStringBytes()) != string(v.GetStringBytes()) {
		t.Fatalf("unexpected unescaped string: got %q; want %q", vs.GetStringBytes(), v.GetStringBytes())
	}
	if got := string(vs.GetStringBytes()); got != "😀é" {
		t.Fatalf("unexpected unescaped string: got %q; want %q", got, "😀é")
	}

	// Invalid Unicode must be rejected by strict parsing.
	invalid := []string{
		"\"\xff\"",
		"\"\xc0\x80\"",
		"\"\xc3\"",
		"\"\xed\xa0\x80\"",
		`"\uD800"`,
		`"\uDC00"`,
		`"\uD800\uD800"`,
		`"\uD83DA"`,
		"{\"\xff\":1}",
		`{"\uD800":1}`,
		`["\uD800"]`,
		"{\"a\":[\"\xff\"]}",
		`{"a":{"b":"\uDC00"}}`,
	}
	for _, s := range invalid {
		if _, err := ps.ParseStrict(s); err == nil {
			t.Fatalf("expecting error from ParseStrict for %q", s)
		}
		if _, err := ps.ParseBytesStrict([]byte(s)); err == nil {
			t.Fatalf("expecting error from ParseBytesStrict for %q", s)
		}
		if _, err := ParseStrict(s); err == nil {
			t.Fatalf("expecting error from package-level ParseStrict for %q", s)
		}
		if _, err := ParseBytesStrict([]byte(s)); err == nil {
			t.Fatalf("expecting error from package-level ParseBytesStrict for %q", s)
		}
	}

	// The default lenient parsing must keep accepting invalid Unicode.
	lenient := []string{
		"\"\xff\"",
		`"\uD800"`,
		`"\uDC00"`,
		"{\"\xff\":1}",
		`{"\uD800":"\uDC00"}`,
	}
	for _, s := range lenient {
		if _, err := p.Parse(s); err != nil {
			t.Fatalf("unexpected error from lenient Parse for %q: %s", s, err)
		}
		if _, err := p.ParseBytes([]byte(s)); err != nil {
			t.Fatalf("unexpected error from lenient ParseBytes for %q: %s", s, err)
		}
	}
}

func TestParseStrictRawBytes(t *testing.T) {
	// Fixed bytes 22 ff 22: accepted by the lenient entries,
	// rejected by the strict ones.
	b := []byte{0x22, 0xff, 0x22}
	if err := ValidateBytes(b); err != nil {
		t.Fatalf("unexpected error from lenient ValidateBytes: %s", err)
	}
	if err := ValidateBytesStrict(b); err == nil {
		t.Fatalf("expecting error from ValidateBytesStrict for %q", b)
	}
	var p Parser
	if _, err := p.ParseBytes(b); err != nil {
		t.Fatalf("unexpected error from lenient ParseBytes: %s", err)
	}
	if _, err := p.ParseBytesStrict(b); err == nil {
		t.Fatalf("expecting error from ParseBytesStrict for %q", b)
	}

	// Strict errors must be deterministic and must not panic.
	err1 := ValidateBytesStrict(b)
	err2 := ValidateBytesStrict(b)
	if err1 == nil || err2 == nil || err1.Error() != err2.Error() {
		t.Fatalf("non-deterministic strict validation errors: %v vs %v", err1, err2)
	}
	if !strings.Contains(err1.Error(), "invalid UTF-8") {
		t.Fatalf("unexpected strict validation error: %s", err1)
	}
}

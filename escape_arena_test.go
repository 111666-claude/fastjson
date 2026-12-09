package fastjson

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"testing"
)

// allC0Controls contains every U+0000..U+001F control character.
const allC0Controls = "\x00\x01\x02\x03\x04\x05\x06\x07\x08\x09\x0a\x0b\x0c\x0d\x0e\x0f" +
	"\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f"

// wantAllC0Escapes is the canonical JSON encoding of allC0Controls.
var wantAllC0Escapes = `"` +
	`\u0000\u0001\u0002\u0003\u0004\u0005\u0006\u0007` + // 0x00..0x07
	`\b\t\n` + // 0x08 backspace, 0x09 tab, 0x0A line feed
	`\u000b\f\r` + // 0x0B vertical tab, 0x0C form feed, 0x0D carriage return
	`\u000e\u000f\u0010\u0011\u0012\u0013\u0014\u0015\u0016\u0017` +
	`\u0018\u0019\u001a\u001b\u001c\u001d\u001e\u001f` +
	`"`

// assertStringRoundTrip checks that out is legal JSON accepted by both
// fastjson.ValidateBytes and encoding/json, and that decoding it with the
// standard library and with the library parser restores want exactly.
func assertStringRoundTrip(t *testing.T, out []byte, want string) {
	t.Helper()
	if err := ValidateBytes(out); err != nil {
		t.Fatalf("ValidateBytes rejected %q: %v", out, err)
	}
	if !json.Valid(out) {
		t.Fatalf("encoding/json.Valid rejected %q", out)
	}

	var stdGot string
	if err := json.Unmarshal(out, &stdGot); err != nil {
		t.Fatalf("encoding/json.Unmarshal(%q) failed: %v", out, err)
	}
	if stdGot != want {
		t.Fatalf("encoding/json round trip = %q, want %q", stdGot, want)
	}

	pv, err := ParseBytes(out)
	if err != nil {
		t.Fatalf("ParseBytes(%q) failed: %v", out, err)
	}
	// Marshal the freshly parsed value before lazy decoding mutates it;
	// the raw parse -> marshal path must reproduce the same bytes.
	if again := pv.MarshalTo(nil); string(again) != string(out) {
		t.Fatalf("parsed value re-marshals differently:\nfirst:  %q\nsecond: %q", out, again)
	}
	if fjGot := string(pv.GetStringBytes()); fjGot != want {
		t.Fatalf("fastjson round trip = %q, want %q", fjGot, want)
	}
}

// TestEscapeStringJSONFormat locks the exact JSON escaping emitted by
// escapeString, including the full U+0000..U+001F control table, quotes,
// backslashes and raw UTF-8 for non-ASCII characters.
func TestEscapeStringJSONFormat(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string // full quoted JSON string
	}{
		{name: "plain", in: "plain", want: `"plain"`},
		{name: "empty", in: "", want: `""`},
		{name: "quote", in: `"`, want: `"\""`},
		{name: "backslash", in: `\`, want: `"\\"`},
		{name: "quote and backslash", in: "quote \" slash \\", want: `"quote \" slash \\"`},
		{name: "U+0014 headline", in: "a\x14b", want: `"a\u0014b"`},
		{name: "named control escapes", in: "\b\f\n\r\t", want: `"\b\f\n\r\t"`},
		{name: "all C0 controls", in: allC0Controls, want: wantAllC0Escapes},
		{name: "unicode raw UTF-8", in: "привет 😀", want: `"привет 😀"`},
		{name: "del and C1 control raw", in: "a\x7f\u0085b", want: "\"a\x7f\xc2\x85b\""},
		{name: "html meta chars stay raw", in: "<>&", want: `"<>&"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := string(escapeString(nil, tc.in))
			if got != tc.want {
				t.Fatalf("escapeString(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if !json.Valid([]byte(got)) {
				t.Fatalf("escapeString(%q) produced invalid JSON: %q", tc.in, got)
			}
		})
	}
}

// TestEscapeStringControlTable checks every control byte individually and
// verifies byte-for-byte compatibility with encoding/json for ASCII input.
func TestEscapeStringControlTableAndStdlibCompat(t *testing.T) {
	named := map[byte]string{
		0x08: `\b`,
		0x09: `\t`,
		0x0a: `\n`,
		0x0c: `\f`,
		0x0d: `\r`,
	}
	for c := byte(0); c < 0x20; c++ {
		s := "x" + string(c) + "y"
		got := string(escapeString(nil, s))

		var escape string
		if e, ok := named[c]; ok {
			escape = e
		} else {
			escape = fmt.Sprintf(`\u00%02x`, c)
		}
		if want := `"x` + escape + `y"`; got != want {
			t.Fatalf("control U+%04X: escapeString = %q, want %q", c, got, want)
		}
		assertStringRoundTrip(t, []byte(got), s)

		// The reference output format matches encoding/json exactly for
		// ASCII strings (lowercase \u00XX hex, same short escapes).
		std, err := json.Marshal(s)
		if err != nil {
			t.Fatalf("json.Marshal(%q): %v", s, err)
		}
		if got != string(std) {
			t.Fatalf("control U+%04X mismatch with encoding/json:\nfastjson=%s\nstdjson =%s", c, got, std)
		}
	}

	// A broad ASCII corpus (without <, >, &, which encoding/json HTML-escapes
	// while fastjson intentionally leaves raw) must match stdlib output too.
	corpus := "abc012 \t\n\r\b\f\"\\\x00\x07\x0b\x14\x1f ~!@#$%^*()_+-=[]{}|;:,.?/"
	std, err := json.Marshal(corpus)
	if err != nil {
		t.Fatalf("json.Marshal(corpus): %v", err)
	}
	if got := string(escapeString(nil, corpus)); got != string(std) {
		t.Fatalf("corpus mismatch with encoding/json:\nfastjson=%s\nstdjson =%s", got, std)
	}
	assertStringRoundTrip(t, escapeString(nil, corpus), corpus)
}

// TestArenaNewStringControlU0014 is the fixed regression from the report:
// Arena.NewString("a\x14b") used to marshal as the Go-style "a\x14b",
// which ValidateBytes and encoding/json both reject.
func TestArenaNewStringControlU0014(t *testing.T) {
	var a Arena
	v := a.NewString("a\x14b")

	out := v.MarshalTo(nil)
	if got, want := string(out), `"a\u0014b"`; got != want {
		t.Fatalf("Arena.NewString(\"a\\x14b\").MarshalTo = %q, want %q", got, want)
	}
	assertStringRoundTrip(t, out, "a\x14b")

	// Lazy decoding via Type()/GetStringBytes() must restore the exact
	// content, and re-marshaling the decoded TypeString must stay valid.
	if vt := v.Type(); vt != TypeString {
		t.Fatalf("Type() = %v, want TypeString", vt)
	}
	if got := string(v.GetStringBytes()); got != "a\x14b" {
		t.Fatalf("GetStringBytes = %q, want %q", got, "a\x14b")
	}
	if out2 := v.MarshalTo(nil); string(out2) != `"a\u0014b"` {
		t.Fatalf("re-marshal after lazy decode = %q, want %q", out2, `"a\u0014b"`)
	}

	// NewStringBytes must behave identically.
	vb := a.NewStringBytes([]byte("a\x14b"))
	if got := string(vb.MarshalTo(nil)); got != `"a\u0014b"` {
		t.Fatalf("NewStringBytes marshal = %q, want %q", got, `"a\u0014b"`)
	}
	assertStringRoundTrip(t, vb.MarshalTo(nil), "a\x14b")
}

// TestArenaControlCharsInValues exercises the whole control table through
// Arena string values (both NewString and NewStringBytes), including
// values embedded in arrays and objects.
func TestArenaControlCharsInValues(t *testing.T) {
	var a Arena
	for c := byte(0); c < 0x20; c++ {
		s := "ctrl-" + string(c) + "-end"

		v := a.NewString(s)
		assertStringRoundTrip(t, v.MarshalTo(nil), s)

		vb := a.NewStringBytes([]byte(s))
		assertStringRoundTrip(t, vb.MarshalTo(nil), s)

		arr := a.NewArray()
		arr.SetArrayItem(0, v)
		arrOut := arr.MarshalTo(nil)
		if err := ValidateBytes(arrOut); err != nil {
			t.Fatalf("control U+%04X array output invalid: %v: %s", c, err, arrOut)
		}
		var got []string
		if err := json.Unmarshal(arrOut, &got); err != nil {
			t.Fatalf("control U+%04X array json.Unmarshal failed: %v: %s", c, err, arrOut)
		}
		if len(got) != 1 || got[0] != s {
			t.Fatalf("control U+%04X array round trip = %#v, want [%q]", c, got, s)
		}

		obj := a.NewObject()
		obj.Set("k", vb)
		objOut := obj.MarshalTo(nil)
		var m map[string]string
		if err := json.Unmarshal(objOut, &m); err != nil {
			t.Fatalf("control U+%04X object json.Unmarshal failed: %v: %s", c, err, objOut)
		}
		if m["k"] != s {
			t.Fatalf("control U+%04X object round trip = %q, want %q", c, m["k"], s)
		}
	}

	// The combined table as a single value.
	combined := a.NewString(allC0Controls)
	assertStringRoundTrip(t, combined.MarshalTo(nil), allC0Controls)
}

// visitStringValues decodes one object level via Visit and returns the
// decoded string-valued entries keyed by their decoded keys.
func visitStringValues(t *testing.T, v *Value) map[string]string {
	t.Helper()
	o, err := v.Object()
	if err != nil {
		t.Fatalf("expected object value: %v", err)
	}
	m := make(map[string]string)
	o.Visit(func(k []byte, vv *Value) {
		if vv.Type() == TypeString {
			m[string(k)] = string(vv.GetStringBytes())
		}
	})
	return m
}

// TestArenaObjectKeysUnicodeAndNesting builds a deeply nested Arena document
// with control/quote/backslash/Unicode keys and values, reuses the same
// string and array values in several places, and checks the output with
// ValidateBytes, encoding/json and the library parser.
func TestArenaObjectKeysUnicodeAndNesting(t *testing.T) {
	var a Arena
	root := a.NewObject()

	root.Set(a.CloneString("k\x00\x14"), a.NewString("v\x01\x1f"))
	root.Set(`quote" and \slash`, a.NewString(`a"b\c`))
	root.Set("unicode-é-😀", a.NewString("привет,\tмир!\x14"))
	root.Set("empty-control-key\x00", a.NewString(""))

	shared := a.NewString("shared\x14value")
	arr := a.NewArray()
	arr.SetArrayItem(0, shared)
	arr.SetArrayItem(1, a.NewString("line\nbreak\ttab"))
	arr.SetArrayItem(2, a.NewNumberInt(42))

	nested := a.NewObject()
	nested.Set("inner\x14key", shared)
	nested.Set("arr", arr)
	root.Set("nested", nested)
	root.Set("arr", arr) // reuse the same array value under two paths

	out := root.MarshalTo(nil)
	if err := ValidateBytes(out); err != nil {
		t.Fatalf("nested Arena output failed ValidateBytes: %v\noutput: %s", err, out)
	}
	if !json.Valid(out) {
		t.Fatalf("nested Arena output is not valid JSON:\n%s", out)
	}

	// Standard-library decode and content checks.
	var stdRoot map[string]any
	if err := json.Unmarshal(out, &stdRoot); err != nil {
		t.Fatalf("json.Unmarshal nested output: %v\noutput: %s", err, out)
	}
	wantRootStrings := map[string]string{
		"k\x00\x14":             "v\x01\x1f",
		`quote" and \slash`:     `a"b\c`,
		"unicode-é-😀":           "привет,\tмир!\x14",
		"empty-control-key\x00": "",
	}
	for key, want := range wantRootStrings {
		got, ok := stdRoot[key].(string)
		if !ok {
			t.Fatalf("root key %q missing or not a string: %#v", key, stdRoot[key])
		}
		if got != want {
			t.Fatalf("root key %q = %q, want %q", key, got, want)
		}
	}

	stdNested, ok := stdRoot["nested"].(map[string]any)
	if !ok {
		t.Fatalf("nested object missing: %#v", stdRoot["nested"])
	}
	if stdNested["inner\x14key"] != "shared\x14value" {
		t.Fatalf("nested control key = %#v, want %q", stdNested["inner\x14key"], "shared\x14value")
	}
	stdNestedArr, ok := stdNested["arr"].([]any)
	if !ok || len(stdNestedArr) != 3 {
		t.Fatalf("nested arr = %#v", stdNested["arr"])
	}
	if stdNestedArr[0] != "shared\x14value" || stdNestedArr[1] != "line\nbreak\ttab" || stdNestedArr[2] != float64(42) {
		t.Fatalf("nested arr contents mismatch: %#v", stdNestedArr)
	}
	stdRootArr, ok := stdRoot["arr"].([]any)
	if !ok || stdRootArr[0] != "shared\x14value" {
		t.Fatalf("root reused arr = %#v", stdRoot["arr"])
	}

	// Library decoder sees the same content, including decoded control keys.
	pv, err := ParseBytes(out)
	if err != nil {
		t.Fatalf("ParseBytes nested output: %v", err)
	}
	decodedRoot := visitStringValues(t, pv)
	for key, want := range wantRootStrings {
		if got := decodedRoot[key]; got != want {
			t.Fatalf("fastjson root key %q = %q, want %q", key, got, want)
		}
	}
	decodedNested := visitStringValues(t, pv.Get("nested"))
	if decodedNested["inner\x14key"] != "shared\x14value" {
		t.Fatalf("fastjson nested key = %q, want %q", decodedNested["inner\x14key"], "shared\x14value")
	}
	fjArr, err := pv.Get("arr").Array()
	if err != nil {
		t.Fatalf("pv.Get(\"arr\").Array(): %v", err)
	}
	if got := string(fjArr[0].GetStringBytes()); got != "shared\x14value" {
		t.Fatalf("fastjson arr[0] = %q", got)
	}
	if got := string(fjArr[1].GetStringBytes()); got != "line\nbreak\ttab" {
		t.Fatalf("fastjson arr[1] = %q", got)
	}
	if n := fjArr[2].GetInt(); n != 42 {
		t.Fatalf("fastjson arr[2] = %d, want 42", n)
	}

	// After lazy unescaping of keys and strings, re-marshaling must produce
	// the same canonical output.
	if again := pv.MarshalTo(nil); string(again) != string(out) {
		t.Fatalf("re-marshal after decoding differs:\nfirst:  %s\nsecond: %s", out, again)
	}
}

// TestArenaEscapeReuseAcrossReset verifies that control-character escaping
// stays correct and independent across Arena.Reset cycles and via ArenaPool.
func TestArenaEscapeReuseAcrossReset(t *testing.T) {
	var a Arena
	for i := 0; i < 25; i++ {
		s := fmt.Sprintf("cycle-%d-\x14-\x00", i)
		v := a.NewString(s)
		out := v.MarshalTo(nil)
		if want := fmt.Sprintf(`"cycle-%d-\u0014-\u0000"`, i); string(out) != want {
			t.Fatalf("cycle %d marshal = %q, want %q", i, out, want)
		}
		assertStringRoundTrip(t, out, s)

		o := a.NewObject()
		o.Set(fmt.Sprintf("key-%d\x14", i), v)
		objOut := o.MarshalTo(nil)
		if err := ValidateBytes(objOut); err != nil {
			t.Fatalf("cycle %d object invalid: %v: %s", i, err, objOut)
		}
		var m map[string]string
		if err := json.Unmarshal(objOut, &m); err != nil {
			t.Fatalf("cycle %d object decode: %v: %s", i, err, objOut)
		}
		if m[fmt.Sprintf("key-%d\x14", i)] != s {
			t.Fatalf("cycle %d round trip = %q, want %q", i, m[fmt.Sprintf("key-%d\x14", i)], s)
		}
		a.Reset()
	}

	var ap ArenaPool
	for i := 0; i < 5; i++ {
		pa := ap.Get()
		s := "pool-\x1f"
		o := pa.NewObject()
		o.Set("k\x07", pa.NewString(s))
		out := o.MarshalTo(nil)
		if err := ValidateBytes(out); err != nil {
			t.Fatalf("pool cycle %d output invalid: %v: %s", i, err, out)
		}
		var m map[string]string
		if err := json.Unmarshal(out, &m); err != nil {
			t.Fatalf("pool cycle %d decode: %v: %s", i, err, out)
		}
		if m["k\x07"] != s {
			t.Fatalf("pool cycle %d round trip = %q, want %q", i, m["k\x07"], s)
		}
		ap.Put(pa)
	}
}

// TestParsedLegalJSONReserializePreserved guarantees that legal raw JSON
// values keep their existing parse -> MarshalTo byte-for-byte behavior and
// retain their content when re-decoded by the standard library.
func TestParsedLegalJSONReserializePreserved(t *testing.T) {
	docs := []string{
		`"a\u0014b"`,
		`"\u0000\u001f\b\f\n\r\t\"\\\/"`,
		`{"k\u0014":"v\u0000","u":"é😀","surrogate":"\ud83e\udd2d"}`,
		`[1,"two\n",{"a":"b\"c","d":"e\\f"}]`,
		`{"plain":123,"float":1.23,"bool":true,"null":null,"arr":[],"obj":{}}`,
		`{"unicode-key-тест":"значение"}`,
	}
	for i, doc := range docs {
		if err := Validate(doc); err != nil {
			t.Fatalf("doc #%d is not valid according to Validate: %v", i, err)
		}
		if !json.Valid([]byte(doc)) {
			t.Fatalf("doc #%d is not valid according to encoding/json", i)
		}

		var p Parser
		v, err := p.Parse(doc)
		if err != nil {
			t.Fatalf("doc #%d parse: %v", i, err)
		}
		out := v.MarshalTo(nil)
		if string(out) != doc {
			t.Fatalf("doc #%d parse+marshal changed serialization:\ninput:  %s\noutput: %s", i, doc, out)
		}

		var wantAny, gotAny any
		if err := json.Unmarshal([]byte(doc), &wantAny); err != nil {
			t.Fatalf("doc #%d std unmarshal original: %v", i, err)
		}
		if err := json.Unmarshal(out, &gotAny); err != nil {
			t.Fatalf("doc #%d std unmarshal output: %v", i, err)
		}
		if !reflect.DeepEqual(wantAny, gotAny) {
			t.Fatalf("doc #%d content lost or changed:\noriginal: %#v\nrebuilt:  %#v", i, wantAny, gotAny)
		}
	}
}

// TestParsedJSONObjectSetReescape covers a parsed legal document whose keys
// are lazily unescaped by Object.Set: the re-serialized output must stay
// valid JSON and preserve all original and newly added content.
func TestParsedJSONObjectSetReescape(t *testing.T) {
	var p Parser
	v, err := p.Parse(`{"k\u0014":"v\u0000","keep":1}`)
	if err != nil {
		t.Fatal(err)
	}
	o, err := v.Object()
	if err != nil {
		t.Fatal(err)
	}

	var a Arena
	// Substitute the existing control-character key using its decoded form.
	o.Set("k\x14", a.NewString("replaced\x14"))
	// Add a new key with a control character and a Unicode value.
	o.Set("new-key\x00", a.NewString("新しい\n値"))

	out := v.MarshalTo(nil)
	if err := ValidateBytes(out); err != nil {
		t.Fatalf("mutated parsed object output invalid: %v\noutput: %s", err, out)
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("mutated parsed object decode failed: %v\noutput: %s", err, out)
	}
	if m["k\x14"] != "replaced\x14" {
		t.Fatalf("substituted key = %#v", m["k\x14"])
	}
	if m["new-key\x00"] != "新しい\n値" {
		t.Fatalf("new key = %#v", m["new-key\x00"])
	}
	if m["keep"] != float64(1) {
		t.Fatalf("original entry keep = %#v, want 1", m["keep"])
	}

	// The library parser must agree on the restored content.
	pv, err := ParseBytes(out)
	if err != nil {
		t.Fatal(err)
	}
	decoded := visitStringValues(t, pv)
	if decoded["k\x14"] != "replaced\x14" {
		t.Fatalf("fastjson substituted key = %q", decoded["k\x14"])
	}
	if decoded["new-key\x00"] != "新しい\n値" {
		t.Fatalf("fastjson new key = %q", decoded["new-key\x00"])
	}
}

// TestEscapeStringRandomRoundTrip runs a deterministic randomized corpus of
// special and Unicode strings through escapeString and the Arena path.
func TestEscapeStringRandomRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(167))
	alphabet := []rune{
		0x00, 0x01, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x14, 0x1f, 0x20,
		'"', '\\', '/', 'a', 'z', '0', '9', '~', '<', '>', '&',
		0x7f, 0x85, 0xe9, 0x043f, 0x0440, 0x1234, 0x1f600,
	}
	var a Arena
	for iter := 0; iter < 500; iter++ {
		n := rng.Intn(24)
		runes := make([]rune, n)
		for i := range runes {
			runes[i] = alphabet[rng.Intn(len(alphabet))]
		}
		s := string(runes)

		out := escapeString(nil, s)
		if err := ValidateBytes(out); err != nil {
			t.Fatalf("iter %d ValidateBytes failed for %q: %v: %s", iter, s, err, out)
		}
		if !json.Valid(out) {
			t.Fatalf("iter %d json.Valid failed for %q: %s", iter, s, out)
		}
		var got string
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatalf("iter %d json.Unmarshal failed for %q: %v: %s", iter, s, err, out)
		}
		if got != s {
			t.Fatalf("iter %d round trip mismatch:\ninput:  %q\noutput: %s\ngot:    %q", iter, s, out, got)
		}

		arenaOut := a.NewString(s).MarshalTo(nil)
		if string(arenaOut) != string(out) {
			t.Fatalf("iter %d Arena output differs from escapeString:\narena: %s\nesc:   %s", iter, arenaOut, out)
		}
		if iter%50 == 49 {
			a.Reset()
		}
	}
}

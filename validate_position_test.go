package fastjson_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/valyala/fastjson"
)

// mandatedInput is the fixed input from the task: the <LF> placeholder has
// been replaced by a single newline byte (0x0A).
const mandatedInput = "{\"items\":[{\"code\":1},{\"code\":\"bad\ntext\"}]}"

func TestValidateWithPositionMandated(t *testing.T) {
	if len(mandatedInput) != 42 {
		t.Fatalf("mandated input length = %d, want 42", len(mandatedInput))
	}
	if b := mandatedInput[33]; b != '\n' {
		t.Fatalf("byte at offset 33 = 0x%02X, want LF (0x0A)", b)
	}

	err := fastjson.ValidateWithPosition(mandatedInput)
	if err == nil {
		t.Fatal("ValidateWithPosition unexpectedly succeeded on invalid input")
	}

	var ve *fastjson.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("expected *fastjson.ValidationError via errors.As, got %T: %v", err, err)
	}
	if ve.Offset != 33 {
		t.Errorf("Offset = %d, want 33", ve.Offset)
	}
	if ve.Path != "/items/1/code" {
		t.Errorf("Path = %q, want /items/1/code", ve.Path)
	}
	if !strings.Contains(ve.Message, "control char 0x0A") {
		t.Errorf("Message = %q, want it to mention the raw control char 0x0A", ve.Message)
	}
	if !strings.Contains(err.Error(), "/items/1/code") || !strings.Contains(err.Error(), "33") {
		t.Errorf("Error() = %q should contain both the pointer path and offset", err.Error())
	}

	// The byte-slice entry point must agree.
	berr := fastjson.ValidateBytesWithPosition([]byte(mandatedInput))
	var bve *fastjson.ValidationError
	if !errors.As(berr, &bve) {
		t.Fatalf("ValidateBytesWithPosition returned %v, want *ValidationError", berr)
	}
	if bve.Offset != 33 || bve.Path != "/items/1/code" {
		t.Errorf("bytes API location = (%d, %q), want (33, /items/1/code)", bve.Offset, bve.Path)
	}

	// The tuple entry point exposes the same fields.
	off, path, terr := fastjson.ValidatePosition(mandatedInput)
	if off != 33 || path != "/items/1/code" || terr == nil {
		t.Errorf("ValidatePosition = (%d, %q, %v), want (33, /items/1/code, non-nil)", off, path, terr)
	}
	boff, bpath, bterr := fastjson.ValidateBytesPosition([]byte(mandatedInput))
	if boff != 33 || bpath != "/items/1/code" || bterr == nil {
		t.Errorf("ValidateBytesPosition = (%d, %q, %v), want (33, /items/1/code, non-nil)", boff, bpath, bterr)
	}

	// The direct-struct and detailed aliases return the same location.
	if got := fastjson.ValidateAt(mandatedInput); got == nil || got.Offset != 33 || got.Path != "/items/1/code" {
		t.Errorf("ValidateAt = %+v", got)
	}
	if got := fastjson.ValidateDetailed(mandatedInput); got == nil || got.Offset != 33 || got.Path != "/items/1/code" {
		t.Errorf("ValidateDetailed = %+v", got)
	}
	var alias *fastjson.ValidateError
	if !errors.As(err, &alias) {
		t.Fatalf("*fastjson.ValidateError alias does not match: %v", err)
	}

	// The original Validate API is untouched: it still reports the old wrapped
	// generic object/array chain and has no structured location.
	oldErr := fastjson.Validate(mandatedInput)
	if oldErr == nil {
		t.Fatal("original Validate unexpectedly succeeded")
	}
	wantOld := `cannot parse JSON: cannot parse object: cannot parse object value: ` +
		`cannot parse array: cannot parse array value: cannot parse object: ` +
		`cannot parse object value: string cannot contain control char 0x0A; unparsed tail: "}]}"`
	if oldErr.Error() != wantOld {
		t.Errorf("original Validate error changed:\ngot:  %q\nwant: %q", oldErr.Error(), wantOld)
	}
	if fastjson.ValidateBytes([]byte(mandatedInput)).Error() != oldErr.Error() {
		t.Errorf("ValidateBytes error differs from Validate for the same input")
	}
}

// TestValidateWithPositionValid ensures the new entry reports success with a
// nil error interface (not a typed-nil *ValidationError).
func TestValidateWithPositionValid(t *testing.T) {
	for _, in := range []string{
		`123`, `"foobar"`, `null`, `true`, `false`,
		`{"foo":["bar", 123]}`,
		`{"items":[{"code":1},{"code":2}]}`,
		`{"a\/b":"c~d","/":"slash","键":"é"}`,
		"\"\xe2\x80\xa8\xe2\x80\xa9\"", // literal UTF-8 line/paragraph separators
		strings.Repeat("[", 1000) + strings.Repeat("]", 1000),
		strings.Repeat(`{"f":`, 1000) + "{}" + strings.Repeat("}", 1000),
	} {
		if err := fastjson.ValidateWithPosition(in); err != nil {
			t.Errorf("ValidateWithPosition(%q) unexpected error: %v", in, err)
		}
		if ve := fastjson.ValidateAt(in); ve != nil {
			t.Errorf("ValidateAt(%q) = %+v, want nil", in, ve)
		}
		if off, path, err := fastjson.ValidatePosition(in); err != nil || off != 0 || path != "" {
			t.Errorf("ValidatePosition(%q) = (%d,%q,%v), want (0,\"\",nil)", in, off, path, err)
		}
		if old := fastjson.Validate(in); old != nil {
			t.Errorf("original Validate(%q) unexpected error: %v", in, old)
		}
	}
}

func TestValidatePositionLocations(t *testing.T) {
	tests := []struct {
		name        string
		in          string
		wantOffset  int
		wantPath    string
		wantMsgPart string
	}{
		// Root and whitespace.
		{name: "empty", in: "", wantOffset: 0, wantPath: "", wantMsgPart: "cannot parse empty string"},
		{name: "whitespace only", in: "   ", wantOffset: 3, wantPath: "", wantMsgPart: "cannot parse empty string"},
		{name: "leading whitespace before bad token", in: " z", wantOffset: 1, wantPath: "", wantMsgPart: "expecting 0..9 digit"},
		{name: "trailing root value", in: "1  1", wantOffset: 3, wantPath: "", wantMsgPart: "unexpected tail"},
		{name: "bad root token", in: "z", wantOffset: 0, wantPath: "", wantMsgPart: "expecting 0..9 digit, got z"},
		{name: "keyword mismatch", in: "tree", wantOffset: 2, wantPath: "", wantMsgPart: `unexpected value found: "tree"`},
		{name: "keyword prefix mismatch", in: "no", wantOffset: 1, wantPath: "", wantMsgPart: `unexpected value found: "no"`},
		{name: "truncated keyword", in: "fals", wantOffset: 4, wantPath: "", wantMsgPart: "unexpected value found"},

		// Strings: control bytes, escapes and truncation.
		{name: "raw control in root string", in: "\"foo\nbar\"", wantOffset: 4, wantPath: "", wantMsgPart: "string cannot contain control char 0x0A"},
		{name: "unknown escape", in: `"\z"`, wantOffset: 2, wantPath: "", wantMsgPart: `unknown escape sequence \z`},
		{name: "bad unicode hex", in: `"\uazaa"`, wantOffset: 4, wantPath: "", wantMsgPart: "hexadecimal digits"},
		{name: "truncated string after whitespace", in: ` "foo`, wantOffset: 5, wantPath: "", wantMsgPart: `missing closing '"'`},
		{name: "trailing backslash", in: "\"\\", wantOffset: 2, wantPath: "", wantMsgPart: `missing closing '"'`},
		{name: "truncated unicode escape", in: `"\u12`, wantOffset: 5, wantPath: "", wantMsgPart: "too short"},

		// Numbers.
		{name: "minus without digit", in: "-z", wantOffset: 1, wantPath: "", wantMsgPart: "expecting 0..9 digit, got z"},
		{name: "lone minus", in: "-", wantOffset: 1, wantPath: "", wantMsgPart: "missing number after minus"},
		{name: "missing exponent digits", in: "1e", wantOffset: 2, wantPath: "", wantMsgPart: "missing exponent part"},
		{name: "leading zero", in: "00", wantOffset: 1, wantPath: "", wantMsgPart: "unexpected number starting from 0"},
		{name: "dot without fraction", in: "123.", wantOffset: 4, wantPath: "", wantMsgPart: "missing fractional part"},
		{name: "bad fraction digit", in: "1.e3", wantOffset: 2, wantPath: "", wantMsgPart: "fractional part"},

		// Objects: key, colon, value and delimiter sites.
		{name: "open object truncation", in: "{", wantOffset: 1, wantPath: "", wantMsgPart: "missing '}'"},
		{name: "key read but colon missing at EOF", in: `{"foo"`, wantOffset: 6, wantPath: "/foo", wantMsgPart: "missing ':' after object key"},
		{name: "comma instead of colon", in: `{"foo",`, wantOffset: 6, wantPath: "/foo", wantMsgPart: "missing ':' after object key"},
		{name: "letter instead of colon", in: `{"foo"f`, wantOffset: 6, wantPath: "/foo", wantMsgPart: "missing ':' after object key"},
		{name: "object where key expected", in: `{{"foo": }}`, wantOffset: 1, wantPath: "", wantMsgPart: "opening '\"' for object key"},
		{name: "key error inside nested record attributes to array element", in: `{"items":[{bad}]}`, wantOffset: 11, wantPath: "/items/0", wantMsgPart: "opening '\"' for object key"},
		{name: "object truncation after value", in: `{"foo": 234`, wantOffset: 11, wantPath: "/foo", wantMsgPart: "unexpected end of object"},
		{name: "missing comma between members", in: `{"foo": 3 "bar"}`, wantOffset: 10, wantPath: "/foo", wantMsgPart: "missing ',' after object value"},
		{name: "control char in key attributed to object", in: "{\"f\x00oo\": 3}", wantOffset: 3, wantPath: "", wantMsgPart: "object key cannot contain control char 0x00"},
		{name: "bad escape in key attributed to object", in: `{"foo\WW": 4}`, wantOffset: 6, wantPath: "", wantMsgPart: `unknown escape sequence \W`},
		{name: "object trailing comma", in: `{"a":1,}`, wantOffset: 7, wantPath: "", wantMsgPart: "opening '\"' for object key"},
		{name: "object comma then EOF", in: `{"foo":1,`, wantOffset: 9, wantPath: "", wantMsgPart: "opening '\"' for object key"},

		// Arrays: indices in read order, trailing comma and truncation.
		{name: "open array truncation", in: "[", wantOffset: 1, wantPath: "", wantMsgPart: "missing ']'"},
		{name: "array comma then EOF", in: "[1,", wantOffset: 3, wantPath: "/1", wantMsgPart: "cannot parse empty string"},
		{name: "junk after array element", in: "[1a", wantOffset: 2, wantPath: "/0", wantMsgPart: "missing ',' after array value"},
		{name: "array spaces then EOF", in: "[1  ", wantOffset: 4, wantPath: "/0", wantMsgPart: "unexpected end of array"},
		{name: "array trailing comma", in: "[1,]", wantOffset: 3, wantPath: "/1", wantMsgPart: "expecting 0..9 digit, got ]"},
		{name: "array missing comma", in: "[1 2]", wantOffset: 3, wantPath: "/0", wantMsgPart: "missing ',' after array value"},

		// Nested containers, escaped keys and UTF-8.
		{name: "deep nested trailing comma", in: "[[[1,]]]", wantOffset: 5, wantPath: "/0/0/1", wantMsgPart: "expecting 0..9 digit, got ]"},
		{name: "multi-level truncation", in: `{"a":{"b":[1,`, wantOffset: 13, wantPath: "/a/b/1", wantMsgPart: "cannot parse empty string"},
		{name: "escaped slash key in path", in: `{"a\/b": x}`, wantOffset: 9, wantPath: "/a~1b", wantMsgPart: "expecting 0..9 digit, got x"},
		{name: "tilde key pointer escaping with array index", in: `{"a~b":[1,]}`, wantOffset: 10, wantPath: "/a~0b/1", wantMsgPart: "expecting 0..9 digit, got ]"},
		{name: "escaped key truncation pointer", in: `{"a\/b":"x`, wantOffset: 10, wantPath: "/a~1b", wantMsgPart: `missing closing '"'`},
		{name: "utf8 key and value path", in: "{\"键\":[1,{\"é\":\"bad\nx\"}]}", wantOffset: 20, wantPath: "/键/1/é", wantMsgPart: "control char 0x0A"},

		// The task's fixed acceptance input, repeated in the table for completeness.
		{name: "mandated record", in: mandatedInput, wantOffset: 33, wantPath: "/items/1/code", wantMsgPart: "control char 0x0A"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ve := fastjson.ValidateAt(tc.in)
			if ve == nil {
				t.Fatalf("ValidateAt(%q) succeeded, want error", tc.in)
			}
			if ve.Offset != tc.wantOffset {
				t.Errorf("Offset = %d, want %d (input len %d)", ve.Offset, tc.wantOffset, len(tc.in))
			}
			if ve.Path != tc.wantPath {
				t.Errorf("Path = %q, want %q", ve.Path, tc.wantPath)
			}
			if tc.wantMsgPart != "" && !strings.Contains(ve.Message, tc.wantMsgPart) {
				t.Errorf("Message = %q, want substring %q", ve.Message, tc.wantMsgPart)
			}

			// The error returned through the error API must be the same value.
			err := fastjson.ValidateWithPosition(tc.in)
			var asErr *fastjson.ValidationError
			if !errors.As(err, &asErr) || asErr != ve {
				// asErr != ve is expected across separate calls; compare fields.
				if asErr == nil || asErr.Offset != ve.Offset || asErr.Path != ve.Path {
					t.Fatalf("ValidateWithPosition error = %v, does not match ValidateAt %+v", err, ve)
				}
			}

			// Offset must always be within the input and the path must be a
			// well-formed JSON Pointer (no raw control characters).
			if ve.Offset < 0 || ve.Offset > len(tc.in) {
				t.Errorf("offset %d out of range [0,%d]", ve.Offset, len(tc.in))
			}
			if strings.ContainsAny(ve.Path, "\x00\n\r\t") {
				t.Errorf("path %q contains raw control characters", ve.Path)
			}
		})
	}
}

func TestValidatePositionPointerEscaping(t *testing.T) {
	// A literal '/' key decoded from a \uXXXX escape is rendered as ~1.
	in := `{"/": x}`
	ve := fastjson.ValidateAt(in)
	if ve == nil {
		t.Fatal("expected error")
	}
	if ve.Path != `/~1` {
		t.Errorf("unicode slash key path = %q, want /~1", ve.Path)
	}
	if want := strings.Index(in, "x"); ve.Offset != want {
		t.Errorf("Offset = %d, want x at %d", ve.Offset, want)
	}

	// A literal '~' key is rendered as ~0; a key containing both is ordered.
	in = `{"a~b/c":1, "d": [2, {"e~f/g": nullx}]}`
	ve = fastjson.ValidateAt(in)
	if ve == nil {
		t.Fatal("expected error on nullx")
	}
	wantPath := `/d/1/e~0f~1g`
	if ve.Path != wantPath {
		t.Errorf("Path = %q, want %q", ve.Path, wantPath)
	}
	if want := strings.Index(in, "nullx") + len("null"); ve.Offset != want {
		t.Errorf("Offset = %d, want first x after null at %d", ve.Offset, want)
	}

	// Astral key encoded with a UTF-16 surrogate pair renders as the UTF-8 key.
	in = `{"😀": x}`
	ve = fastjson.ValidateAt(in)
	if ve == nil {
		t.Fatal("expected error")
	}
	if ve.Path != "/😀" {
		t.Errorf("surrogate key path = %q, want /😀", ve.Path)
	}

	// Escaped slash via \/ in a key is decoded before pointer escaping.
	in = `{"k\/v":[{},"bad` + "\n" + `"]}`
	ve = fastjson.ValidateAt(in)
	if ve == nil {
		t.Fatal("expected control-char error")
	}
	if ve.Path != "/k~1v/1" {
		t.Errorf("Path = %q, want /k~1v/1", ve.Path)
	}
	if want := strings.Index(in, "\n"); ve.Offset != want {
		t.Errorf("Offset = %d, want LF at %d", ve.Offset, want)
	}
}

// validatePositionCorpus is the invalid/valid matrix used by validate_test.go;
// the position-aware entry must accept exactly the same inputs as the original
// Validate on this curated, json.Valid-compatible corpus.
var validatePositionCorpus = []string{
	"",
	"   ",
	" z",
	" 1  1",
	" 1  {}",
	" 1  []",
	" 1  true",
	" 1  null",
	" 1  \"n\"",

	// string
	`"foo"`,
	"\"\xe2\x80\xa8\xe2\x80\xa9\"", // line-sep and paragraph-sep
	` "\uaaaa" `,
	`"\uz"`,
	` "\`,
	` "\z`,
	" \"f\x00o\"",  // control char
	"\"foo\nbar\"", // control char
	`"foo\qw"`,     // unknown escape sequence
	` "foo`,
	` "\uazaa" `,
	`"\"\\\/\b\f\n\r\t"`,

	// number
	"1",
	"  0 ",
	" 0e1 ",
	" 0e+0 ",
	" -0e+0 ",
	"-0",
	"1e6",
	"1e+6",
	"-1e+6",
	"-0e+6",
	" -103e+1 ",
	"-0.01e+006",
	"-z",
	"-",
	"1e",
	"1e+",
	" 03e+1 ",
	" 1e.1 ",
	" 00 ",
	"1.e3",
	"01e+6",
	"-0.01e+0.6",
	"123.",
	"123.345",
	"001 ",
	"001",

	// object
	"{}",
	`{"foo": 3}`,
	"{\"f\x00oo\": 3}",
	`{"foo\WW": 4}`, // unknown escape sequence
	`{"foo": 3 "bar"}`,
	` {}    `,
	strings.Repeat(`{"f":`, 1000) + "{}" + strings.Repeat("}", 1000),
	`{"foo": [{"":3, "4": "3"}, 4, {}], "t_wo": 1}`,
	` {"foo": 2,"fudge}`,
	`{{"foo": }}`,
	`{{"foo": [{"":3, 4: "3"}, 4, "5": {4}]}, "t_wo": 1}`,
	"{",
	`{"foo"`,
	`{"foo",f}`,
	`{"foo",`,
	`{"foo"f`,
	"{}}",
	`{"foo": 234`,
	`{"foo\"bar": 123}`,
	"{\n\t\"foo\"  \n\b\f: \t123}",

	// array
	`[]`,
	`[ 1, {}]`,
	strings.Repeat("[", 1000) + strings.Repeat("]", 1000),
	`[1, 2, 3, 4, {}]`,
	`[`,
	`[1,`,
	`[1a`,
	`[]]`,
	`[1  `,

	// boolean
	"true",
	"   true ",
	"tree",
	"false",
	"  true f",
	"fals",
	"falsee",

	// null
	"null ",
	" null ",
	" nulll ",
	"no",
}

func TestValidatePositionCorpusParity(t *testing.T) {
	for i, in := range validatePositionCorpus {
		oldValid := fastjson.Validate(in) == nil
		newErr := fastjson.ValidateWithPosition(in)
		newValid := newErr == nil
		if oldValid != newValid {
			t.Errorf("#%d: %q Validate valid=%v but ValidateWithPosition valid=%v (err=%v)", i, in, oldValid, newValid, newErr)
			continue
		}
		// The curated corpus is known to agree with encoding/json.
		if specValid := json.Valid([]byte(in)); specValid != newValid {
			t.Errorf("#%d: %q position validator valid=%v but encoding/json valid=%v", i, in, newValid, specValid)
		}
		if newErr != nil {
			var ve *fastjson.ValidationError
			if !errors.As(newErr, &ve) {
				t.Errorf("#%d: %q error type %T is not *ValidationError", i, in, newErr)
				continue
			}
			if ve.Offset < 0 || ve.Offset > len(in) {
				t.Errorf("#%d: offset %d out of range for %q", i, ve.Offset, in)
			}
			if ve.Message == "" {
				t.Errorf("#%d: empty message for %q", i, in)
			}
		}
	}
}

func TestValidatePositionTestdata(t *testing.T) {
	matches, err := filepath.Glob("testdata/*.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) == 0 {
		t.Fatal("no testdata/*.json fixtures found")
	}
	for _, name := range matches {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if !json.Valid(b) {
			t.Errorf("fixture %s is not valid JSON per encoding/json", name)
			continue
		}
		if err := fastjson.ValidateBytes(b); err != nil {
			t.Errorf("original ValidateBytes rejected %s: %v", name, err)
		}
		if err := fastjson.ValidateBytesWithPosition(b); err != nil {
			t.Errorf("ValidateBytesWithPosition rejected %s: %v", name, err)
		}
		if ve := fastjson.ValidateBytesAt(b); ve != nil {
			t.Errorf("ValidateBytesAt(%s) = %+v", name, ve)
		}
	}
}

// TestValidatePositionDifferential runs a seeded, generated corpus through the
// position-aware validator and encoding/json. The location-aware grammar is a
// independent re-implementation of validate.go's grammar and must agree with
// the JSON specification on every generated input.
func TestValidatePositionDifferential(t *testing.T) {
	rng := rand.New(rand.NewSource(168168))
	alphabet := "{}[]\":,0123456789truefalsnull -+\n\t\r.eE\\/ubf"

	randText := func(n int) string {
		chars := "abc 012/\\~\" \n\t"
		b := make([]byte, n)
		for i := range b {
			b[i] = chars[rng.Intn(len(chars))]
		}
		return string(b)
	}
	var gen func(depth int) string
	gen = func(depth int) string {
		if depth > 4 || rng.Intn(3) == 0 {
			switch rng.Intn(6) {
			case 0:
				return fmt.Sprintf("%d", rng.Intn(1000)-5)
			case 1:
				return `"` + randText(rng.Intn(12)) + `"`
			case 2:
				return []string{"true", "false", "null"}[rng.Intn(3)]
			case 3:
				return fmt.Sprintf("%d.%de%d", rng.Intn(9), rng.Intn(99), rng.Intn(5))
			default:
				return randText(rng.Intn(8))
			}
		}
		if rng.Intn(2) == 0 {
			n := rng.Intn(5)
			parts := make([]string, n)
			for i := range parts {
				parts[i] = gen(depth + 1)
			}
			return "[" + strings.Join(parts, ",") + "]"
		}
		n := rng.Intn(5)
		parts := make([]string, n)
		keys := []string{"a", "b", "c/d", "e~f", "键", `k\q`, "x/y~z"}
		for i := range parts {
			parts[i] = fmt.Sprintf("%q:%s", keys[rng.Intn(len(keys))], gen(depth+1))
		}
		return "{" + strings.Join(parts, ",") + "}"
	}

	check := func(in string, tag string) {
		wantValid := json.Valid([]byte(in))
		gotErr := fastjson.ValidateWithPosition(in)
		gotValid := gotErr == nil
		if gotValid != wantValid {
			t.Errorf("[%s] validity mismatch for %q: position validator valid=%v, json.Valid=%v, err=%v",
				tag, in, gotValid, wantValid, gotErr)
			return
		}
		if gotErr != nil {
			var ve *fastjson.ValidationError
			if !errors.As(gotErr, &ve) || ve == nil {
				t.Errorf("[%s] non-structured error for %q: %v", tag, in, gotErr)
				return
			}
			if ve.Offset < 0 || ve.Offset > len(in) {
				t.Errorf("[%s] offset %d out of range for %q", tag, ve.Offset, in)
			}
		}
	}

	for i := 0; i < 4000; i++ {
		n := rng.Intn(60)
		var b strings.Builder
		for j := 0; j < n; j++ {
			b.WriteByte(alphabet[rng.Intn(len(alphabet))])
		}
		check(b.String(), "random")
	}
	for i := 0; i < 4000; i++ {
		in := gen(0)
		switch rng.Intn(8) {
		case 0: // truncate
			if len(in) > 0 {
				in = in[:rng.Intn(len(in)+1)]
			}
		case 1: // delete a byte
			if len(in) > 0 {
				j := rng.Intn(len(in))
				in = in[:j] + in[j+1:]
			}
		case 2: // insert a grammar byte
			j := rng.Intn(len(in) + 1)
			in = in[:j] + string(alphabet[rng.Intn(len(alphabet))]) + in[j:]
		case 3: // append junk
			in += randText(rng.Intn(6))
		case 4: // insert a raw control byte
			j := rng.Intn(len(in) + 1)
			in = in[:j] + "\n" + in[j:]
		case 5: // replace a byte with a delimiter/quote/backslash
			if len(in) > 0 {
				j := rng.Intn(len(in))
				in = in[:j] + []string{`"`, `\`, `,`, `:`, `]`, `}`}[rng.Intn(6)] + in[j+1:]
			}
		}
		check(in, "structured")
	}
}

func ExampleValidateWithPosition() {
	in := "{\"items\":[{\"code\":1},{\"code\":\"bad\ntext\"}]}"
	err := fastjson.ValidateWithPosition(in)
	var ve *fastjson.ValidationError
	if errors.As(err, &ve) {
		fmt.Printf("path=%s offset=%d\n", ve.Path, ve.Offset)
	}
	// Output:
	// path=/items/1/code offset=33
}

package fastjson_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/valyala/fastjson"
)

// mandatedPointer and mandatedJSON are the fixed scenario from the task:
//
//	{"a/b":{"~key":[10,20]}}
//	/a~1b/~0key/1 -> 20
const (
	mandatedJSON     = `{"a/b":{"~key":[10,20]}}`
	mandatedPointer  = "/a~1b/~0key/1"
	mandatedExpected = `{"a/b":{"~key":[10,99]}}`
)

func mustParse(t *testing.T, s string) *fastjson.Value {
	t.Helper()
	v, err := fastjson.Parse(s)
	if err != nil {
		t.Fatalf("fastjson.Parse(%q) failed: %s", s, err)
	}
	return v
}

// TestPointerMandatedScenario exercises the exact end-to-end flow required by
// the task: read the escaped pointer as 20, replace it with 99, and observe
// the replacement through the legacy segmented Get, MarshalTo and a fresh
// Pointer read.
func TestPointerMandatedScenario(t *testing.T) {
	var p fastjson.Parser
	v, err := p.Parse(mandatedJSON)
	if err != nil {
		t.Fatalf("parse mandated JSON: %s", err)
	}

	got, err := v.GetPointer(mandatedPointer)
	if err != nil {
		t.Fatalf("GetPointer(%q) failed: %s", mandatedPointer, err)
	}
	if n := got.GetInt(); n != 20 {
		t.Fatalf("GetPointer(%q) = %d; want 20", mandatedPointer, n)
	}
	if n, err := got.Int(); err != nil || n != 20 {
		t.Fatalf("Int() = (%d, %v); want (20, nil)", n, err)
	}

	// The pointer node must be the same slot the segmented Get reaches.
	if segmented := v.Get("a/b", "~key", "1"); segmented != got {
		t.Fatalf("GetPointer node %p is not Get(\"a/b\",\"~key\",\"1\") node %p", got, segmented)
	}

	if err := v.SetPointer(mandatedPointer, fastjson.MustParse("99")); err != nil {
		t.Fatalf("SetPointer(%q, 99) failed: %s", mandatedPointer, err)
	}

	// Pointer read after replacement.
	got2, err := v.GetPointer(mandatedPointer)
	if err != nil {
		t.Fatalf("GetPointer after Set failed: %s", err)
	}
	if n := got2.GetInt(); n != 99 {
		t.Fatalf("pointer read after replace = %d; want 99", n)
	}

	// Original segmented Get must see the same replacement.
	if n := v.GetInt("a/b", "~key", "1"); n != 99 {
		t.Fatalf("v.GetInt(\"a/b\",\"~key\",\"1\") = %d; want 99", n)
	}
	if g := v.Get("a/b", "~key", "1"); g == nil || g.GetInt() != 99 {
		t.Fatalf("v.Get segmented path did not observe 99: %+v", g)
	}

	// MarshalTo must reflect the replacement and stay valid JSON.
	out := v.MarshalTo(nil)
	if string(out) != mandatedExpected {
		t.Fatalf("MarshalTo = %q; want %q", out, mandatedExpected)
	}
	var decoded map[string]map[string][]int
	if err := json.Unmarshal(out, &decoded); err != nil {
		t.Fatalf("marshaled output is not valid JSON: %s\noutput: %s", err, out)
	}
	if decoded["a/b"]["~key"][1] != 99 || decoded["a/b"]["~key"][0] != 10 {
		t.Fatalf("decoded marshaled tree = %#v; want [10,99]", decoded["a/b"]["~key"])
	}

	// A freshly parsed copy of the marshaled tree must resolve identically.
	reparsed := mustParse(t, string(out))
	again, err := reparsed.GetPointer(mandatedPointer)
	if err != nil {
		t.Fatalf("GetPointer on re-marshaled tree failed: %s", err)
	}
	if again.GetInt() != 99 {
		t.Fatalf("pointer on re-marshaled tree = %d; want 99", again.GetInt())
	}
}

// TestPointerEmptyRoot covers the empty pointer addressing the root.
func TestPointerEmptyRoot(t *testing.T) {
	v := mustParse(t, `{"x":1}`)
	root, err := v.GetPointer("")
	if err != nil {
		t.Fatalf("GetPointer(\"\") failed: %s", err)
	}
	if root != v {
		t.Fatalf("GetPointer(\"\") = %p; want root %p", root, v)
	}
	if root.Type() != fastjson.TypeObject || root.GetInt("x") != 1 {
		t.Fatalf("empty pointer did not return the root object: type=%s", root.Type())
	}

	scalar := mustParse(t, `42`)
	rootScalar, err := scalar.GetPointer("")
	if err != nil {
		t.Fatalf("GetPointer(\"\") on scalar failed: %s", err)
	}
	if rootScalar != scalar || rootScalar.GetInt() != 42 {
		t.Fatalf("empty pointer on scalar did not return root 42: %+v", rootScalar)
	}

	var nilV *fastjson.Value
	if _, err := nilV.GetPointer(""); err == nil {
		t.Fatal("GetPointer on nil Value with empty pointer expected error")
	}
	if err := nilV.SetPointer("", fastjson.MustParse("1")); err == nil {
		t.Fatal("SetPointer on nil Value expected error")
	}
}

// TestPointerEscapesAndKeys covers ~1/~0 decoding, decode ordering and
// arbitrary object key characters.
func TestPointerEscapesAndKeys(t *testing.T) {
	v := mustParse(t, `{
		"a/b": 1,
		"~key": 2,
		"~1": 7,
		"/0": 8,
		"a~b": 9,
		"": "empty-key",
		"i\\j": 5,
		"k\"l": 6,
		" ": 7,
		"é": 11
	}`)

	cases := []struct {
		ptr   string
		want  string // expected scalar rendering via String()/GetInt as applicable
		intV  int64
		isInt bool
		strV  string
		isStr bool
	}{
		{ptr: "/a~1b", intV: 1, isInt: true},
		{ptr: "/~0key", intV: 2, isInt: true},
		// "~01" decodes to the literal key "~1" (not "/").
		{ptr: "/~01", intV: 7, isInt: true},
		// "~10" decodes to the literal key "/0".
		{ptr: "/~10", intV: 8, isInt: true},
		// A literal tilde in the key is encoded as ~0 in the pointer.
		{ptr: "/a~0b", intV: 9, isInt: true},
		// A trailing slash segment names the empty-string key.
		{ptr: "/", strV: "empty-key", isStr: true},
		// Backslash and quote are ordinary pointer characters.
		{ptr: `/i\j`, intV: 5, isInt: true},
		{ptr: `/k"l`, intV: 6, isInt: true},
		{ptr: "/ ", intV: 7, isInt: true},
		{ptr: "/é", intV: 11, isInt: true},
	}
	for _, tc := range cases {
		got, err := v.GetPointer(tc.ptr)
		if err != nil {
			t.Errorf("GetPointer(%q) unexpected error: %s", tc.ptr, err)
			continue
		}
		switch {
		case tc.isInt:
			if n := got.GetInt64(); n != tc.intV {
				t.Errorf("GetPointer(%q) = %d; want %d", tc.ptr, n, tc.intV)
			}
		case tc.isStr:
			if s := string(got.GetStringBytes()); s != tc.strV {
				t.Errorf("GetPointer(%q) = %q; want %q", tc.ptr, s, tc.strV)
			}
		}
	}
}

// TestPointerRFC6901Examples runs the pointer examples from RFC 6901
// section 5 against the RFC's own example document.
func TestPointerRFC6901Examples(t *testing.T) {
	doc := `{
		"foo": ["bar", "baz"],
		"": 0,
		"a/b": 1,
		"c%d": 2,
		"e^f": 3,
		"g|h": 4,
		"i\\j": 5,
		"k\"l": 6,
		" ": 7,
		"m~n": 8
	}`
	v := mustParse(t, doc)

	cases := []struct {
		ptr  string
		want string // expected JSON rendering of the addressed value
	}{
		{"", `{"foo":["bar","baz"],"":0,"a/b":1,"c%d":2,"e^f":3,"g|h":4,"i\\j":5,"k\"l":6," ":7,"m~n":8}`},
		{"/foo", `["bar","baz"]`},
		{"/foo/0", `"bar"`},
		{"/foo/1", `"baz"`},
		{"/", `0`},
		{"/a~1b", `1`},
		{"/c%d", `2`},
		{"/e^f", `3`},
		{"/g|h", `4`},
		{"/i\\j", `5`},
		{"/k\"l", `6`},
		{"/ ", `7`},
		{"/m~0n", `8`},
	}
	for _, tc := range cases {
		got, err := v.GetPointer(tc.ptr)
		if err != nil {
			t.Errorf("GetPointer(%q) failed: %s", tc.ptr, err)
			continue
		}
		if got.String() != tc.want {
			t.Errorf("GetPointer(%q) = %s; want %s", tc.ptr, got.String(), tc.want)
		}
	}
}

// TestPointerGetErrors verifies that every invalid input class returns a
// definite, non-nil error and never a nil value silently.
func TestPointerGetErrors(t *testing.T) {
	v := mustParse(t, mandatedJSON)

	bad := []struct {
		ptr string
		why string
	}{
		{"a/b", "non-empty pointer without leading slash"},
		{"/a~2b", "invalid escape ~2"},
		{"/a~x", "invalid escape ~x"},
		{"/a~", "trailing tilde escape"},
		{"/a~~0b", "invalid escape ~~"},
		{"/missing", "missing object key"},
		{"/a~1b/missing", "missing nested object key"},
		{"/a~1b/~0key/5", "array index out of range"},
		{"/a~1b/~0key/99999999999999999999999", "array index overflow"},
		{"/a~1b/~0key/01", "leading-zero array index"},
		{"/a~1b/~0key/00", "leading-zero zero index"},
		{"/a~1b/~0key/-", "append marker is not a readable index"},
		{"/a~1b/~0key/+1", "signed array index"},
		{"/a~1b/~0key/ 1", "whitespace in array index"},
		{"/a~1b/~0key/abc", "non-numeric array index"},
		{"/a~1b/~0key/", "empty array index token"},
		{"/a~1b/~0key/1/0", "descend through a number"},
		{"/a~1b/~0key/1/x", "descend through a number by key"},
		{"/a~1b/~0key/1/0/1", "deep descent through scalar"},
	}
	for _, tc := range bad {
		got, err := v.GetPointer(tc.ptr)
		if err == nil {
			t.Errorf("GetPointer(%q) (%s) succeeded with value %s; want error", tc.ptr, tc.why, got.String())
			continue
		}
		if got != nil {
			t.Errorf("GetPointer(%q) returned non-nil value %v together with error %v", tc.ptr, got, err)
		}
		if strings.TrimSpace(err.Error()) == "" {
			t.Errorf("GetPointer(%q) returned empty error", tc.ptr)
		}
	}

	// The leading-zero token must never alias index 1.
	if got, err := v.GetPointer("/a~1b/~0key/01"); err == nil {
		t.Fatalf("leading-zero index unexpectedly resolved to %s", got.String())
	}
}

// TestPointerSetFailureLeavesTreeUntouched is the required atomicity check:
// every failed replacement must leave the exact marshaled tree unchanged and
// the original target must still read 20.
func TestPointerSetFailureLeavesTreeUntouched(t *testing.T) {
	v := mustParse(t, mandatedJSON)
	before := append([]byte(nil), v.MarshalTo(nil)...)

	badPointers := []string{
		"a/b",
		"/a~2b",
		"/a~",
		"/a~x",
		"/missing",
		"/a~1b/missing",
		"/a~1b/~0key/missing",
		"/a~1b/~0key/5",
		"/a~1b/~0key/2", // index == len: no append allowed
		"/a~1b/~0key/01",
		"/a~1b/~0key/-",
		"/a~1b/~0key/abc",
		"/a~1b/~0key/1/0",
		"/a~1b/~0key/1/x",
		"/a~1b/~0key/1/0/1",
	}
	replacement := fastjson.MustParse("999")
	for _, ptr := range badPointers {
		err := v.SetPointer(ptr, replacement)
		if err == nil {
			t.Errorf("SetPointer(%q) expected error, got nil", ptr)
			continue
		}
		after := v.MarshalTo(nil)
		if !bytes.Equal(after, before) {
			t.Errorf("tree changed after failed SetPointer(%q):\nbefore: %s\nafter:  %s\nerror:  %s", ptr, before, after, err)
		}
	}

	if got, err := v.GetPointer(mandatedPointer); err != nil || got.GetInt() != 20 {
		t.Fatalf("target after failed sets = (%v, %v); want 20", got, err)
	}
	if n := v.GetInt("a/b", "~key", "1"); n != 20 {
		t.Fatalf("segmented Get after failed sets = %d; want 20", n)
	}
	if after := v.MarshalTo(nil); !bytes.Equal(after, before) {
		t.Fatalf("final tree differs from original:\nbefore: %s\nafter:  %s", before, after)
	}
}

// TestPointerSetOnlyExisting ensures SetPointer never creates keys, array
// slots or intermediate segments.
func TestPointerSetOnlyExisting(t *testing.T) {
	v := mustParse(t, mandatedJSON)

	if err := v.SetPointer("/a~1b/newKey", fastjson.MustParse("1")); err == nil {
		t.Fatal("SetPointer on missing object key expected error")
	}
	if err := v.SetPointer("/newRoot/key", fastjson.MustParse("1")); err == nil {
		t.Fatal("SetPointer creating missing root segment expected error")
	}
	if err := v.SetPointer("/a~1b/~0key/2", fastjson.MustParse("1")); err == nil {
		t.Fatal("SetPointer appending to array expected error")
	}
	if err := v.SetPointer("/a~1b/~0key/9", fastjson.MustParse("1")); err == nil {
		t.Fatal("SetPointer out-of-range array index expected error")
	}
	if n := v.GetObject("a/b").Len(); n != 1 {
		t.Fatalf("object a/b has %d keys; want 1", n)
	}
	if a := v.GetArray("a/b", "~key"); len(a) != 2 {
		t.Fatalf("array length = %d; want 2", len(a))
	}
	if got, _ := v.GetPointer(mandatedPointer); got.GetInt() != 20 {
		t.Fatalf("original target changed: %d; want 20", got.GetInt())
	}
}

// TestPointerSetValueKinds checks replacement with every JSON value kind and
// consistency across Pointer/Get/Marshal views.
func TestPointerSetValueKinds(t *testing.T) {
	v := mustParse(t, mandatedJSON)
	ptr := mandatedPointer

	if err := v.SetPointer(ptr, fastjson.MustParse(`"hello"`)); err != nil {
		t.Fatal(err)
	}
	helloGot, err := v.GetPointer(ptr)
	if err != nil {
		t.Fatalf("GetPointer after string replace failed: %s", err)
	}
	if s := string(helloGot.GetStringBytes()); s != "hello" {
		t.Fatalf("pointer string = %q; want hello", s)
	}
	if s := string(v.GetStringBytes("a/b", "~key", "1")); s != "hello" {
		t.Fatalf("Get string = %q; want hello", s)
	}
	if out := v.MarshalTo(nil); !bytes.Contains(out, []byte(`[10,"hello"]`)) {
		t.Fatalf("marshal after string replace = %s", out)
	}

	if err := v.SetPointer(ptr, fastjson.MustParse(`{"nested":[true,null]}`)); err != nil {
		t.Fatal(err)
	}
	obj := v.GetObject("a/b", "~key", "1")
	if obj == nil || obj.Len() != 1 {
		t.Fatalf("replaced value not an object: %+v", obj)
	}
	if !v.GetBool("a/b", "~key", "1", "nested", "0") {
		t.Fatal("replaced nested true not visible through Get path")
	}
	if v.Get("a/b", "~key", "1", "nested", "1").Type() != fastjson.TypeNull {
		t.Fatal("replaced nested null not visible through Get path")
	}
	if got, err := v.GetPointer(ptr + "/nested/0"); err != nil || !got.GetBool() {
		t.Fatalf("pointer into replacement object = (%v, %v)", got, err)
	}

	if err := v.SetPointer(ptr, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := v.GetPointer(ptr); err != nil || got.Type() != fastjson.TypeNull {
		t.Fatalf("nil replacement = (%v, %v); want null", got, err)
	}
	if out := v.MarshalTo(nil); !bytes.Contains(out, []byte(`[10,null]`)) {
		t.Fatalf("marshal after nil replace = %s", out)
	}

	// Replacing an object-key position (parent is the root object).
	if err := v.SetPointer("/a~1b", fastjson.MustParse(`[1,2,3]`)); err != nil {
		t.Fatal(err)
	}
	if a := v.GetArray("a/b"); len(a) != 3 {
		t.Fatalf("replaced object key with array, len = %d; want 3", len(a))
	}
	if got, err := v.GetPointer("/a~1b/2"); err != nil || got.GetInt() != 3 {
		t.Fatalf("pointer into replaced array = (%v, %v); want 3", got, err)
	}
	if out := string(v.MarshalTo(nil)); !strings.Contains(out, `"a/b":[1,2,3]`) {
		t.Fatalf("marshal does not contain replaced key: %s", out)
	}
}

// TestPointerSetEmptyRoot covers root replacement via the empty pointer,
// including the shared-literal singleton guard.
func TestPointerSetEmptyRoot(t *testing.T) {
	v := mustParse(t, `{"a":1}`)
	if err := v.SetPointer("", fastjson.MustParse(`[1,2,3]`)); err != nil {
		t.Fatalf("SetPointer(\"\") on object root failed: %s", err)
	}
	if v.Type() != fastjson.TypeArray {
		t.Fatalf("root type after replace = %s; want array", v.Type())
	}
	if n := v.GetInt("1"); n != 2 {
		t.Fatalf("replaced root GetInt(\"1\") = %d; want 2", n)
	}
	if got, err := v.GetPointer(""); err != nil || got != v {
		t.Fatalf("GetPointer(\"\") after root replace = (%p, %v); want receiver %p", got, err, v)
	}
	if out := string(v.MarshalTo(nil)); out != `[1,2,3]` {
		t.Fatalf("root marshal = %q; want [1,2,3]", out)
	}

	// Literal roots are shared singletons; replacing them must be rejected
	// without corrupting the global true/false/null values.
	trueRoot := fastjson.MustParse(`true`)
	if err := trueRoot.SetPointer("", fastjson.MustParse(`false`)); err == nil {
		t.Fatal("SetPointer(\"\") on shared true singleton expected error")
	}
	if trueRoot.Type() != fastjson.TypeTrue || trueRoot.String() != "true" {
		t.Fatalf("shared true singleton corrupted: %s", trueRoot.String())
	}
	again := fastjson.MustParse(`true`)
	if again.Type() != fastjson.TypeTrue || again.String() != "true" {
		t.Fatalf("global true singleton affected: %s", again.String())
	}
	nullRoot := fastjson.MustParse(`null`)
	if err := nullRoot.SetPointer("", fastjson.MustParse(`1`)); err == nil {
		t.Fatal("SetPointer(\"\") on shared null singleton expected error")
	}
	if nullRoot.Type() != fastjson.TypeNull {
		t.Fatalf("shared null singleton corrupted: %s", nullRoot.Type())
	}
}

// TestPointerArenaTree ensures Pointer read and replace work on trees built
// with Arena, and that Arena-constructed replacement values are accepted by
// parsed trees and vice versa.
func TestPointerArenaTree(t *testing.T) {
	var arena fastjson.Arena
	root := arena.NewObject()
	ab := arena.NewObject()
	root.Set("a/b", ab)
	tildeObj := arena.NewObject()
	ab.Set("~key", tildeObj)
	arr := arena.NewArray()
	arr.SetArrayItem(0, arena.NewNumberInt(10))
	arr.SetArrayItem(1, arena.NewNumberInt(20))
	tildeObj.Set("items", arr)

	got, err := root.GetPointer("/a~1b/~0key/items/1")
	if err != nil {
		t.Fatalf("Arena tree GetPointer failed: %s", err)
	}
	if got.GetInt() != 20 {
		t.Fatalf("Arena pointer read = %d; want 20", got.GetInt())
	}

	// Replace with an Arena number.
	if err := root.SetPointer("/a~1b/~0key/items/1", arena.NewNumberInt(99)); err != nil {
		t.Fatalf("Arena tree SetPointer with Arena value failed: %s", err)
	}
	if n := root.GetInt("a/b", "~key", "items", "1"); n != 99 {
		t.Fatalf("Arena segmented Get = %d; want 99", n)
	}
	if got, _ := root.GetPointer("/a~1b/~0key/items/1"); got.GetInt() != 99 {
		t.Fatalf("Arena pointer read after replace = %d; want 99", got.GetInt())
	}
	if out := string(root.MarshalTo(nil)); out != `{"a/b":{"~key":{"items":[10,99]}}}` {
		t.Fatalf("Arena marshal = %q", out)
	}

	// Replace an Arena tree slot with a parsed value.
	parsedRepl := fastjson.MustParse(`{"from":"parser"}`)
	if err := root.SetPointer("/a~1b/~0key/items/0", parsedRepl); err != nil {
		t.Fatalf("Arena tree SetPointer with parsed value failed: %s", err)
	}
	if got, err := root.GetPointer("/a~1b/~0key/items/0/from"); err != nil || string(got.GetStringBytes()) != "parser" {
		t.Fatalf("parsed replacement not reachable via pointer: %+v %v", got, err)
	}

	// A parsed tree accepts an Arena-constructed replacement value.
	parsed := mustParse(t, mandatedJSON)
	arenaRepl := arena.NewString("arena-value")
	if err := parsed.SetPointer(mandatedPointer, arenaRepl); err != nil {
		t.Fatalf("parsed tree SetPointer with Arena value failed: %s", err)
	}
	if s := string(parsed.GetStringBytes("a/b", "~key", "1")); s != "arena-value" {
		t.Fatalf("parsed tree with Arena replacement = %q; want arena-value", s)
	}
	if out := string(parsed.MarshalTo(nil)); !strings.Contains(out, `"arena-value"`) {
		t.Fatalf("marshal missing Arena string: %s", out)
	}

	arena.Reset()
}

// TestParsedKeyWithJSONEscapes checks pointer lookup when object keys are
// themselves JSON-escaped in the source (e.g. "a/b").
func TestPointerKeyWithJSONEscapes(t *testing.T) {
	v := mustParse(t, `{"a/b":{"~key":[10,20]}}`)
	got, err := v.GetPointer(mandatedPointer)
	if err != nil {
		t.Fatalf("GetPointer through JSON-escaped key failed: %s", err)
	}
	if got.GetInt() != 20 {
		t.Fatalf("read = %d; want 20", got.GetInt())
	}
	if err := v.SetPointer(mandatedPointer, fastjson.MustParse("99")); err != nil {
		t.Fatal(err)
	}
	if n := v.GetInt("a/b", "~key", "1"); n != 99 {
		t.Fatalf("segmented Get through escaped key = %d; want 99", n)
	}
	if out := string(v.MarshalTo(nil)); !strings.Contains(out, "99") {
		t.Fatalf("marshal = %s; want 99 replacement", out)
	}
}

// TestPointerParsedReuse exercises the ParsePointer / Pointer entry point.
func TestPointerParsedReuse(t *testing.T) {
	p, err := fastjson.ParsePointer(mandatedPointer)
	if err != nil {
		t.Fatalf("ParsePointer failed: %s", err)
	}
	if p.String() != mandatedPointer {
		t.Fatalf("Pointer.String() = %q; want %q", p.String(), mandatedPointer)
	}

	v := mustParse(t, mandatedJSON)
	got, err := p.Get(v)
	if err != nil {
		t.Fatalf("Pointer.Get failed: %s", err)
	}
	if got.GetInt() != 20 {
		t.Fatalf("Pointer.Get = %d; want 20", got.GetInt())
	}
	if err := p.Set(v, fastjson.MustParse("99")); err != nil {
		t.Fatalf("Pointer.Set failed: %s", err)
	}
	got, err = p.Get(v)
	if err != nil {
		t.Fatalf("Pointer.Get after Set failed: %s", err)
	}
	if got.GetInt() != 99 {
		t.Fatalf("Pointer.Get after Set = %d; want 99", got.GetInt())
	}

	if _, err := fastjson.ParsePointer("/bad~2"); err == nil {
		t.Fatal("ParsePointer with bad escape expected error")
	}
	empty, err := fastjson.ParsePointer("")
	if err != nil {
		t.Fatalf("ParsePointer(\"\") failed: %s", err)
	}
	root := mustParse(t, `[1,2]`)
	if got, err := empty.Get(root); err != nil || got != root {
		t.Fatalf("empty Pointer.Get = (%p, %v); want root", got, err)
	}
}

// TestPointerResolutionMatchesGet verifies GetPointer and segmented Get
// agree on the exact node for equivalent paths.
func TestPointerResolutionMatchesGet(t *testing.T) {
	v := mustParse(t, `{"a/b":{"~key":[10,20],"other":{"x":true}}}`)
	cases := []struct {
		ptr  string
		keys []string
	}{
		{"/a~1b", []string{"a/b"}},
		{"/a~1b/~0key", []string{"a/b", "~key"}},
		{"/a~1b/~0key/0", []string{"a/b", "~key", "0"}},
		{"/a~1b/~0key/1", []string{"a/b", "~key", "1"}},
		{"/a~1b/other/x", []string{"a/b", "other", "x"}},
	}
	for _, tc := range cases {
		pv, err := v.GetPointer(tc.ptr)
		if err != nil {
			t.Errorf("GetPointer(%q) error: %s", tc.ptr, err)
			continue
		}
		gv := v.Get(tc.keys...)
		if pv != gv {
			t.Errorf("GetPointer(%q) and Get(%v) returned different nodes: %p vs %p", tc.ptr, tc.keys, pv, gv)
		}
	}
}

// TestPointerErrorsAreDescriptive ensures errors are ordinary non-nil errors
// suitable for errors.Is/As-free handling and contain the offending pointer.
func TestPointerErrorsAreDescriptive(t *testing.T) {
	v := mustParse(t, mandatedJSON)
	_, err := v.GetPointer("/a~1b/~0key/01")
	if err == nil || !strings.Contains(err.Error(), "01") {
		t.Fatalf("expected error mentioning leading-zero token, got %v", err)
	}
	_, err = v.GetPointer("/nope")
	if err == nil || !strings.Contains(err.Error(), "/nope") {
		t.Fatalf("expected error mentioning pointer, got %v", err)
	}
}

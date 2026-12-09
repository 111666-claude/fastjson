package fastjson

import (
	"strings"
	"testing"
)

func TestValuePointerGet(t *testing.T) {
	var p Parser
	v, err := p.Parse(`{"a/b":{"~key":[10,20]},"n":null}`)
	if err != nil {
		t.Fatalf("unexpected error during parse: %s", err)
	}

	// Empty pointer refers to the root value.
	root, err := v.PointerGet("")
	if err != nil {
		t.Fatalf("unexpected error for empty pointer: %s", err)
	}
	if root != v {
		t.Fatalf("empty pointer must return the root value")
	}

	// ~1 -> '/', ~0 -> '~', plus array index.
	got, err := v.PointerGet("/a~1b/~0key/1")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if n := got.GetInt(); n != 20 {
		t.Fatalf("unexpected value; got %d; want 20", n)
	}

	// Every intermediate value is reachable as well.
	cases := []struct {
		pointer string
		want    string
	}{
		{"/a~1b", `{"~key":[10,20]}`},
		{"/a~1b/~0key", `[10,20]`},
		{"/a~1b/~0key/0", `10`},
		{"/n", `null`},
	}
	for _, tc := range cases {
		got, err := v.PointerGet(tc.pointer)
		if err != nil {
			t.Fatalf("unexpected error for %q: %s", tc.pointer, err)
		}
		if s := got.String(); s != tc.want {
			t.Fatalf("unexpected value for %q; got %s; want %s", tc.pointer, s, tc.want)
		}
	}
}

func TestValuePointerGetErrors(t *testing.T) {
	var p Parser
	v, err := p.Parse(`{"a/b":{"~key":[10,20]},"num":42}`)
	if err != nil {
		t.Fatalf("unexpected error during parse: %s", err)
	}

	cases := []struct {
		pointer string
	}{
		{"a/b"},            // missing leading slash
		{"/a~2b"},          // invalid escape sequence
		{"/a/b~"},          // trailing tilde
		{"/missing"},       // missing object key
		{"/num/0"},         // type mismatch: number is not a container
		{"/a~1b/~0key/2"},  // array index out of range
		{"/a~1b/~0key/-"},  // '-' never addresses an existing element
		{"/a~1b/~0key/01"}, // leading zero is not the same as "1"
		{"/a~1b/~0key/1x"}, // non-numeric index
		{"/a~1b/~0key/"},   // empty token is not an array index
	}
	for _, tc := range cases {
		if got, err := v.PointerGet(tc.pointer); err == nil {
			t.Fatalf("expected error for pointer %q; got value %s", tc.pointer, got)
		}
	}

	// Failed resolution must not mutate the object's internal key state.
	obj := v.GetObject("a/b")
	if obj.keysUnescaped {
		t.Fatalf("failed PointerGet must not unescape object keys")
	}

	// nil values cannot be resolved.
	var nilValue *Value
	if _, err := nilValue.PointerGet(""); err == nil {
		t.Fatalf("expected error on nil value")
	}
}

func TestValuePointerSet(t *testing.T) {
	var p Parser
	v, err := p.Parse(`{"a/b":{"~key":[10,20]}}`)
	if err != nil {
		t.Fatalf("unexpected error during parse: %s", err)
	}

	// Replace the second array element.
	newValue := MustParse(`99`)
	if err := v.PointerSet("/a~1b/~0key/1", newValue); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	// Pointer read, segmented Get and marshaling must all agree.
	got, err := v.PointerGet("/a~1b/~0key/1")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if n := got.GetInt(); n != 99 {
		t.Fatalf("unexpected value via PointerGet; got %d; want 99", n)
	}
	if n := v.GetInt("a/b", "~key", "1"); n != 99 {
		t.Fatalf("unexpected value via Get; got %d; want 99", n)
	}
	wantMarshal := `{"a/b":{"~key":[10,99]}}`
	if s := string(v.MarshalTo(nil)); s != wantMarshal {
		t.Fatalf("unexpected marshaled tree; got %s; want %s", s, wantMarshal)
	}

	// Replacing an object entry keeps the original key in place.
	if err := v.PointerSet("/a~1b/~0key", MustParse(`["x"]`)); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if s := v.Get("a/b", "~key").String(); s != `["x"]` {
		t.Fatalf("unexpected replaced object entry: %s", s)
	}

	// nil replacement values become JSON null.
	if err := v.PointerSet("/a~1b/~0key", nil); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if v.Get("a/b", "~key").Type() != TypeNull {
		t.Fatalf("expected null replacement")
	}

	// Empty pointer replaces the whole value in place.
	root := v
	if err := root.PointerSet("", MustParse(`{"ok":true}`)); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if root != v {
		t.Fatalf("root replacement must preserve the *Value address")
	}
	if !root.GetBool("ok") {
		t.Fatalf("root content was not replaced: %s", root.String())
	}
}

func TestValuePointerSetFailuresDoNotMutate(t *testing.T) {
	var p Parser
	original := `{"a/b":{"~key":[10,20]},"num":42}`
	v, err := p.Parse(original)
	if err != nil {
		t.Fatalf("unexpected error during parse: %s", err)
	}

	// Capture a deep-independent snapshot of the tree.
	snapshot := string(v.MarshalTo(nil))

	badPointers := []string{
		"a/b",            // missing leading slash
		"/a~2b",          // invalid escape sequence
		"/missing",       // missing object key: no key is created
		"/num/x",         // type mismatch
		"/a~1b/~0key/2",  // array index out of range: no item is appended
		"/a~1b/~0key/01", // leading zero
	}
	for _, pointer := range badPointers {
		if err := v.PointerSet(pointer, MustParse(`1`)); err == nil {
			t.Fatalf("expected error for pointer %q", pointer)
		}
		if s := string(v.MarshalTo(nil)); s != snapshot {
			t.Fatalf("tree changed after failed PointerSet(%q); got %s; want %s", pointer, s, snapshot)
		}
	}

	// The object must keep its lazy unescape state untouched as well.
	if v.GetObject("a/b").keysUnescaped {
		t.Fatalf("failed PointerSet must not unescape object keys")
	}

	var nilValue *Value
	if err := nilValue.PointerSet("", MustParse(`1`)); err == nil {
		t.Fatalf("expected error on nil value")
	}
}

func TestValuePointerOnArenaValue(t *testing.T) {
	var a Arena
	root := a.NewObject()
	child := a.NewObject()
	arr := a.NewArray()
	arr.SetArrayItem(0, a.NewNumberInt(10))
	arr.SetArrayItem(1, a.NewNumberInt(20))
	child.Set("~key", arr)
	root.Set("a/b", child)

	got, err := root.PointerGet("/a~1b/~0key/1")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if n := got.GetInt(); n != 20 {
		t.Fatalf("unexpected arena value; got %d; want 20", n)
	}

	if err := root.PointerSet("/a~1b/~0key/1", a.NewNumberInt(99)); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	want := `{"a/b":{"~key":[10,99]}}`
	if s := string(root.MarshalTo(nil)); s != want {
		t.Fatalf("unexpected arena tree; got %s; want %s", s, want)
	}
	if n := root.GetInt("a/b", "~key", "1"); n != 99 {
		t.Fatalf("unexpected value via Get on arena tree; got %d; want 99", n)
	}
}

func TestValuePointerDoesNotChangeGetSet(t *testing.T) {
	var p Parser
	v, err := p.Parse(`{"foo":{"bar":[1,2,3]},"01":"literal"}`)
	if err != nil {
		t.Fatalf("unexpected error during parse: %s", err)
	}

	// Segmented Get still treats decimal indexes loosely ("01" -> 1)
	// and never interprets '~0'/'~1' escapes.
	if n := v.GetInt("foo", "bar", "01"); n != 2 {
		t.Fatalf("Get must keep accepting %q as index 1; got %d", "01", n)
	}
	if got := v.Get("~01"); got != nil {
		t.Fatalf("Get must not decode pointer escapes; got %s", got)
	}
	if s := string(v.GetStringBytes("01")); s != "literal" {
		t.Fatalf("unexpected literal key value: %q", s)
	}

	// Set still creates missing entries and grows arrays.
	v.Set("new", MustParse(`true`))
	if !v.GetBool("new") {
		t.Fatalf("Set behavior changed: missing key was not added")
	}
	v.Get("foo", "bar").Set("5", MustParse(`6`))
	if s := v.Get("foo", "bar").String(); s != `[1,2,3,null,null,6]` {
		t.Fatalf("Set behavior changed for array growth: %s", s)
	}

	// PointerSet on the same tree refuses to create anything.
	err = v.PointerSet("/foo/bar/9", MustParse(`7`))
	if err == nil {
		t.Fatalf("PointerSet must not create out-of-range array items")
	}
	if !strings.Contains(err.Error(), "out of range") {
		t.Fatalf("unexpected error message: %s", err)
	}
}

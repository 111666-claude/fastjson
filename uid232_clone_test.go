package fastjson

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"unsafe"
)

// uid232Fixture is the subtree that must survive the next Parser.Parse.
const uid232Fixture = `{"a":[1,{"b":"x\ny"}],"z":null}`

// uid232JSONEqual reports whether two JSON texts are semantically equal
// (whitespace and escape style ignored).
func uid232JSONEqual(t *testing.T, got, want string) bool {
	t.Helper()
	var g, w interface{}
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("cannot unmarshal got JSON %q: %s", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("cannot unmarshal want JSON %q: %s", want, err)
	}
	return reflect.DeepEqual(g, w)
}

// TestUID232ArenaCloneScenario exercises the exact batch scenario from the
// task: clone a parsed subtree, re-parse with the same Parser so the
// Parser's current Value/buffers are reused and overwritten, and keep
// serializing the clone to the synonymous JSON.
func TestUID232ArenaCloneScenario(t *testing.T) {
	var p Parser
	root, err := p.Parse(uid232Fixture)
	if err != nil {
		t.Fatal(err)
	}
	if got := root.String(); got != uid232Fixture {
		t.Fatalf("unexpected source json\ngot\n%s\nwant\n%s", got, uid232Fixture)
	}

	var dst Arena
	clone := dst.CloneValue(root)
	if clone == nil {
		t.Fatal("CloneValue returned nil for a non-nil value")
	}
	defer dst.Reset()

	if got := clone.String(); got != uid232Fixture {
		t.Fatalf("clone must preserve the exact JSON representation\ngot\n%s\nwant\n%s", got, uid232Fixture)
	}
	if !uid232JSONEqual(t, clone.String(), uid232Fixture) {
		t.Fatalf("clone is not semantically equal to the source")
	}

	// The next Parse reuses p.b and p.c and overwrites the Parser's current
	// Value. The previously returned root is invalid by contract after this
	// call; the newly returned value reflects the new JSON.
	nextJSON := `{"a":[2,{"b":"new"}],"z":true}`
	current, err := p.Parse(nextJSON)
	if err != nil {
		t.Fatal(err)
	}
	if got := current.String(); got != nextJSON {
		t.Fatalf("the Parser Value was not overwritten by the next Parse\ngot\n%s\nwant\n%s", got, nextJSON)
	}
	if got := clone.String(); got != uid232Fixture {
		t.Fatalf("the clone changed after the next Parse\ngot\n%s\nwant\n%s", got, uid232Fixture)
	}
	if n := clone.GetInt("a", "0"); n != 1 {
		t.Fatalf("unexpected clone.a[0] = %d; want 1", n)
	}
	if s := clone.GetStringBytes("a", "1", "b"); string(s) != "x\ny" {
		t.Fatalf("unexpected clone.a[1].b = %q; want %q", s, "x\ny")
	}
	if clone.Get("z").Type() != TypeNull {
		t.Fatal("clone.z must remain null")
	}
}

// TestUID232ArenaCloneTypes copies every JSON kind and preserves raw number
// text and raw escape sequences byte-for-byte.
func TestUID232ArenaCloneTypes(t *testing.T) {
	cases := []struct {
		name string
		json string
	}{
		{"object", `{"a":1,"b":[true,false,null,"s"]}`},
		{"empty-object", `{}`},
		{"array", `[1,2.5,-3,1e10]`},
		{"empty-array", `[]`},
		{"number-int", `123`},
		{"number-negative", `-42`},
		{"number-float-trailing-zero", `1.2300`},
		{"number-exponent", `1e10`},
		{"number-big-int", `123456789012345678901234567890`},
		{"string-escapes", `"a\"b\\c\nd\re\tfé\/"`},
		{"string-unicode", `"héllo 😀"`},
		{"string-plain-utf8", `"héllo 🙂"`},
		{"true", `true`},
		{"false", `false`},
		{"null", `null`},
		{"deeply-nested", `{"a":[1,{"b":[2,{"c":"x\ny"}]}]}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p Parser
			src, err := p.Parse(tc.json)
			if err != nil {
				t.Fatalf("parse %q: %s", tc.json, err)
			}

			var a Arena
			defer a.Reset()
			clone := a.CloneValue(src)
			if clone == nil {
				t.Fatal("CloneValue returned nil")
			}

			// Verbatim preservation: parsed raw tokens must round-trip.
			if got := clone.String(); got != tc.json {
				t.Fatalf("exact round-trip mismatch\ngot  %s\nwant %s", got, tc.json)
			}

			// The clone must stay semantically equal after the source parser
			// is reused and after the clone's own strings are lazily
			// unescaped through Type()/StringBytes().
			if _, err := p.Parse(`{"unrelated":true}`); err != nil {
				t.Fatal(err)
			}
			_ = clone.Type()
			if got := clone.String(); !uid232JSONEqual(t, got, tc.json) {
				t.Fatalf("semantic mismatch after parser reuse and Type()\ngot  %s\nwant %s", got, tc.json)
			}
		})
	}
}

// TestUID232ArenaCloneSourceMutation verifies that Set/Del on the source
// object tree never reach the clone.
func TestUID232ArenaCloneSourceMutation(t *testing.T) {
	var p Parser
	src, err := p.Parse(uid232Fixture)
	if err != nil {
		t.Fatal(err)
	}

	var dst Arena
	defer dst.Reset()
	clone := dst.CloneValue(src)

	// Mutate the parsed source through the public update API.
	nested, err := src.Get("a", "1").Object()
	if err != nil {
		t.Fatal(err)
	}
	nested.Set("b", &Value{t: TypeString, s: "source-changed"})
	src.Set("z", &Value{t: TypeNumber, s: "9"})
	src.Del("a")

	wantSrc := `{"z":9}`
	if got := src.String(); got != wantSrc {
		t.Fatalf("source mutation not applied as expected\ngot\n%s\nwant\n%s", got, wantSrc)
	}
	if got := clone.String(); got != uid232Fixture {
		t.Fatalf("clone observed source Set/Del\ngot\n%s\nwant\n%s", got, uid232Fixture)
	}

	// Deleting from a source array must not affect the clone either.
	src2, err := p.Parse(`[1,2,3]`)
	if err != nil {
		t.Fatal(err)
	}
	clone2 := dst.CloneValue(src2)
	src2.Del("1")
	if got := src2.String(); got != `[1,3]` {
		t.Fatalf("source array Del failed: %s", got)
	}
	if got := clone2.String(); got != `[1,2,3]` {
		t.Fatalf("clone observed source array Del\ngot\n%s\nwant\n%s", got, `[1,2,3]`)
	}
}

// TestUID232ArenaCloneArenaSourceReset builds the source tree in a source
// Arena and proves the clone survives source Set/Del and source Reset.
func TestUID232ArenaCloneArenaSourceReset(t *testing.T) {
	var src Arena
	var dst Arena
	defer dst.Reset()

	obj := src.NewObject()
	arr := src.NewArray()
	arr.SetArrayItem(0, src.NewNumberInt(1))
	nested := src.NewObject()
	nested.Set("b", src.NewString("x\ny"))
	arr.SetArrayItem(1, nested)
	obj.Set("a", arr)
	obj.Set("z", src.NewNull())

	want := uid232Fixture
	if got := obj.String(); got != want {
		t.Fatalf("unexpected source json\ngot\n%s\nwant\n%s", got, want)
	}

	clone := dst.CloneValue(obj)
	if got := clone.String(); got != want {
		t.Fatalf("unexpected clone json\ngot\n%s\nwant\n%s", got, want)
	}

	// Mutate the source tree, then reset the source arena.
	nested.Set("b", src.NewString("changed"))
	obj.Del("z")
	src.Reset()

	if got := clone.String(); got != want {
		t.Fatalf("clone changed after source mutation and Reset\ngot\n%s\nwant\n%s", got, want)
	}

	// The clone remains fully usable in the target arena.
	clone.Set("a0", dst.NewString("extra"))
	wantAfter := `{"a":[1,{"b":"x\ny"}],"z":null,"a0":"extra"}`
	if got := clone.String(); got != wantAfter {
		t.Fatalf("unexpected clone json after independent modification\ngot\n%s\nwant\n%s", got, wantAfter)
	}
}

// TestUID232ArenaCloneCloneMutation modifies the clone deeply and checks
// the source tree stays intact.
func TestUID232ArenaCloneCloneMutation(t *testing.T) {
	var p Parser
	src, err := p.Parse(uid232Fixture)
	if err != nil {
		t.Fatal(err)
	}
	var a Arena
	defer a.Reset()
	clone := a.CloneValue(src)

	nested, err := clone.Get("a", "1").Object()
	if err != nil {
		t.Fatal(err)
	}
	nested.Set("b", a.NewString("changed"))
	clone.Set("z", a.NewNumberInt(7))
	clone.SetArrayItem(0, a.NewFalse())
	arr, err := clone.Get("a").Array()
	if err != nil {
		t.Fatal(err)
	}
	arr[0] = a.NewString("first")
	clone.Del("z")
	clone.Set("k", a.NewStringBytes([]byte("v\n")))

	if got := src.String(); got != uid232Fixture {
		t.Fatalf("source was modified through the clone\ngot\n%s\nwant\n%s", got, uid232Fixture)
	}
	wantClone := `{"a":["first",{"b":"changed"}],"k":"v\n"}`
	if got := clone.String(); got != wantClone {
		t.Fatalf("unexpected mutated clone json\ngot\n%s\nwant\n%s", got, wantClone)
	}

	// The mutated clone still marshals to valid, semantically expected JSON.
	if !uid232JSONEqual(t, clone.String(), wantClone) {
		t.Fatalf("mutated clone is not valid JSON semantics\n%s", clone.String())
	}
}

// TestUID232ArenaCloneNoSharedNodes walks both trees and asserts the clone
// reuses no source Value node. Shared subtrees in the source (DAG) are
// duplicated as well.
func TestUID232ArenaCloneNoSharedNodes(t *testing.T) {
	var p Parser
	src, err := p.Parse(uid232Fixture)
	if err != nil {
		t.Fatal(err)
	}
	var a Arena
	defer a.Reset()
	clone := a.CloneValue(src)

	srcNodes := map[*Value]struct{}{}
	var walkSrc func(*Value)
	walkSrc = func(v *Value) {
		if v == nil {
			return
		}
		srcNodes[v] = struct{}{}
		switch v.t {
		case TypeArray:
			for _, it := range v.a {
				walkSrc(it)
			}
		case TypeObject:
			for i := range v.o.kvs {
				walkSrc(v.o.kvs[i].v)
			}
		}
	}
	walkSrc(src)

	shared := 0
	var walkClone func(*Value)
	walkClone = func(v *Value) {
		if v == nil {
			return
		}
		if _, ok := srcNodes[v]; ok {
			shared++
		}
		switch v.t {
		case TypeArray:
			for _, it := range v.a {
				walkClone(it)
			}
		case TypeObject:
			for i := range v.o.kvs {
				walkClone(v.o.kvs[i].v)
			}
		}
	}
	walkClone(clone)
	if shared != 0 {
		t.Fatalf("clone shares %d Value node(s) with the source", shared)
	}

	// Every cloned node is allocated from the target Arena's value cache
	// (the fixture has six Value nodes: object, array, number, object,
	// string and null; CloneValue allocates a slot for each of them).
	if got := len(a.c.vs); got != 6 {
		t.Fatalf("target arena cache holds %d value slots; want 6", got)
	}

	// The clone's string/key/number bytes must not alias the parser's
	// working buffer, whose backing array is reused by the next Parse.
	pBuf := p.b
	if len(pBuf) == 0 {
		t.Fatal("parser buffer is empty")
	}
	pStart := uintptr(unsafe.Pointer(&pBuf[0]))
	pEnd := pStart + uintptr(len(pBuf))
	overlapsParser := func(s string) bool {
		if len(s) == 0 {
			return false
		}
		b := s2b(s)
		ptr := uintptr(unsafe.Pointer(&b[0]))
		return ptr < pEnd && ptr+uintptr(len(b)) > pStart
	}
	var checkBytes func(*Value)
	checkBytes = func(v *Value) {
		switch v.t {
		case TypeNumber, typeRawString, TypeString:
			if overlapsParser(v.s) {
				t.Fatalf("cloned %v string aliases parser buffer: %q", v.t, v.s)
			}
		case TypeArray:
			for _, it := range v.a {
				checkBytes(it)
			}
		case TypeObject:
			for i := range v.o.kvs {
				kv := &v.o.kvs[i]
				if overlapsParser(kv.k) {
					t.Fatalf("cloned key %q aliases parser buffer", kv.k)
				}
				checkBytes(kv.v)
			}
		}
	}
	checkBytes(clone)
}

// TestUID232ArenaCloneNil covers the nil entry and the explicit JSON null.
func TestUID232ArenaCloneNil(t *testing.T) {
	var a Arena
	defer a.Reset()
	if v := a.CloneValue(nil); v != nil {
		t.Fatalf("CloneValue(nil) = %v; want nil", v)
	}
	for _, src := range []*Value{valueNull, &Value{t: TypeNull}} {
		c := a.CloneValue(src)
		if c == nil || c.Type() != TypeNull {
			t.Fatalf("clone of null = %v (%v); want non-nil TypeNull", c, c)
		}
		if c.String() != "null" {
			t.Fatalf("unexpected null clone json: %s", c.String())
		}
	}
}

// TestUID232ArenaCloneResetCycle clones across repeated Arena.Reset calls.
func TestUID232ArenaCloneResetCycle(t *testing.T) {
	var p Parser
	var a Arena
	for i := 0; i < 10; i++ {
		src, err := p.Parse(uid232Fixture)
		if err != nil {
			t.Fatal(err)
		}
		clone := a.CloneValue(src)
		if got := clone.String(); got != uid232Fixture {
			t.Fatalf("iteration %d: unexpected clone json: %s", i, got)
		}
		a.Reset()
	}
}

// TestUID232ArenaCloneConcurrent runs independent Parser/Arena pairs in
// parallel so `go test -race` exercises the documented per-goroutine use.
func TestUID232ArenaCloneConcurrent(t *testing.T) {
	const workers = 8
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var p Parser
			var a Arena
			defer a.Reset()
			for i := 0; i < 20; i++ {
				src, err := p.Parse(uid232Fixture)
				if err != nil {
					errCh <- err
					return
				}
				clone := a.CloneValue(src)
				if got := clone.String(); got != uid232Fixture {
					errCh <- fmt.Errorf("unexpected clone json: %s", got)
					return
				}
				a.Reset()
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestUID232ArenaCloneEscapedKeys ensures keys that were lazily unescaped
// on the source are copied with their decoded form and re-escaped on
// MarshalTo/lookup.
func TestUID232ArenaCloneEscapedKeys(t *testing.T) {
	// Raw Go literal: \n and \" and \\ below are JSON escape sequences.
	const jsonText = `{"a\nb":"x","c\"d":{"e\\f":1}}`
	var p Parser
	src, err := p.Parse(jsonText)
	if err != nil {
		t.Fatal(err)
	}
	// Force source key unescaping (as a lookup with a decoded key does).
	if v := src.Get("a\nb"); v == nil { // "a\nb" is a real newline here
		t.Fatal("decoded key lookup failed on source")
	}
	if !src.o.keysUnescaped {
		t.Fatal("source keys were not unescaped")
	}

	var a Arena
	defer a.Reset()
	clone := a.CloneValue(src)

	if s := clone.GetStringBytes("a\nb"); string(s) != "x" {
		t.Fatalf("unexpected cloned escaped key value: %q", s)
	}
	if n := clone.GetInt("c\"d", "e\\f"); n != 1 {
		t.Fatalf("unexpected nested escaped-key value: %d", n)
	}
	if got, want := clone.String(), jsonText; got != want {
		t.Fatalf("escaped-key round-trip mismatch\ngot\n%s\nwant\n%s", got, want)
	}
}

// TestUID232ArenaCloneIntoPooledArena exercises the ArenaPool lifecycle
// (Get/Put calls Reset) around cloning.
func TestUID232ArenaCloneIntoPooledArena(t *testing.T) {
	var p Parser
	src, err := p.Parse(uid232Fixture)
	if err != nil {
		t.Fatal(err)
	}
	var ap ArenaPool
	a := ap.Get()
	clone := a.CloneValue(src)
	if got := clone.String(); got != uid232Fixture {
		t.Fatalf("unexpected pooled-arena clone: %s", got)
	}
	// Put resets the arena; the clone must follow the arena lifecycle.
	ap.Put(a)

	a2 := ap.Get()
	defer ap.Put(a2)
	// The pooled arena is reusable and the new clone is correct.
	clone2 := a2.CloneValue(src)
	if got := clone2.String(); got != uid232Fixture {
		t.Fatalf("unexpected clone after pool reuse: %s", got)
	}
}

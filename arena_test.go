package fastjson

import (
	"fmt"
	"testing"
	"time"
)

func TestArena(t *testing.T) {
	t.Run("serial", func(t *testing.T) {
		var a Arena
		for i := 0; i < 10; i++ {
			if err := testArena(&a); err != nil {
				t.Fatal(err)
			}
			a.Reset()
		}
	})
	t.Run("concurrent", func(t *testing.T) {
		var ap ArenaPool
		workers := 4
		ch := make(chan error, workers)
		for i := 0; i < workers; i++ {
			go func() {
				a := ap.Get()
				defer ap.Put(a)
				var err error
				for i := 0; i < 10; i++ {
					if err = testArena(a); err != nil {
						break
					}
				}
				ch <- err
			}()
		}
		for i := 0; i < workers; i++ {
			select {
			case err := <-ch:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatalf("timeout")
			}
		}
	})
}

func TestArenaCloneValue(t *testing.T) {
	t.Run("parser-reuse", testArenaCloneValueParserReuse)
	t.Run("nested-modification", testArenaCloneValueNestedModification)
	t.Run("arena-source-reset", testArenaCloneValueArenaSourceReset)
	t.Run("types", testArenaCloneValueTypes)
	t.Run("escaped-keys", testArenaCloneValueEscapedKeys)
	t.Run("nil", testArenaCloneValueNil)
}

func testArenaCloneValueParserReuse(t *testing.T) {
	var p Parser
	var a Arena
	defer a.Reset()

	v, err := p.Parse(`{"a":[1,{"b":"x\ny"}],"z":null}`)
	if err != nil {
		t.Fatal(err)
	}
	str := v.String()
	if str != `{"a":[1,{"b":"x\ny"}],"z":null}` {
		t.Fatalf("unexpected json\ngot\n%s\nwant\n%s", str, `{"a":[1,{"b":"x\ny"}],"z":null}`)
	}
	clone := a.CloneValue(v)
	if clone == nil {
		t.Fatal("cannot clone the parsed value")
	}
	want := `{"a":[1,{"b":"x\ny"}],"z":null}`
	if str := clone.String(); str != want {
		t.Fatalf("unexpected json for the clone\ngot\n%s\nwant\n%s", str, want)
	}

	// The next Parse call must overwrite v, but not clone.
	v, err = p.Parse(`{"a":[2,{"b":"xx"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if str := v.String(); str != `{"a":[2,{"b":"xx"}]}` {
		t.Fatalf("unexpected json after the repeated Parse\ngot\n%s\nwant\n%s", str, `{"a":[2,{"b":"xx"}]}`)
	}
	if str := clone.String(); str != `{"a":[1,{"b":"x\ny"}],"z":null}` {
		t.Fatalf("the clone was modified after the repeated Parse\ngot\n%s\nwant\n%s", str, `{"a":[1,{"b":"x\ny"}],"z":null}`)
	}
	if n := clone.GetInt("a", "0"); n != 1 {
		t.Fatalf("unexpected clone.a[0]; got %d; want 1", n)
	}
}

func testArenaCloneValueNestedModification(t *testing.T) {
	var p Parser
	var a Arena
	defer a.Reset()

	v, err := p.Parse(`{"a":[1,{"b":"x\ny"}],"z":null}`)
	if err != nil {
		t.Fatal(err)
	}
	clone := a.CloneValue(v)

	// Modify the clone deeply; the original and its nested nodes must stay intact.
	kk, err := clone.Get("a", "1").Object()
	if err != nil {
		t.Fatal(err)
	}
	kk.Set("b", a.NewString("changed"))
	clone.Set("z", a.NewNumberInt(7))
	clone.SetArrayItem(0, a.NewFalse())
	aa, err := clone.Get("a").Array()
	if err != nil {
		t.Fatal(err)
	}
	aa[0] = a.NewString("first")

	strOrig := v.String()
	if strOrig != `{"a":[1,{"b":"x\ny"}],"z":null}` {
		t.Fatalf("the original was modified via the clone\ngot\n%s\nwant\n%s", strOrig, `{"a":[1,{"b":"x\ny"}],"z":null}`)
	}
	strWant := `{"a":["first",{"b":"changed"}],"z":7}`
	if str := clone.String(); str != strWant {
		t.Fatalf("unexpected clone json\ngot\n%s\nwant\n%s", str, strWant)
	}
}

func testArenaCloneValueArenaSourceReset(t *testing.T) {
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

	want := `{"a":[1,{"b":"x\ny"}],"z":null}`
	if str := obj.String(); str != want {
		t.Fatalf("unexpected source json\ngot\n%s\nwant\n%s", str, want)
	}
	clone := dst.CloneValue(obj)
	if str := clone.String(); str != want {
		t.Fatalf("unexpected clone json\ngot\n%s\nwant\n%s", str, want)
	}

	// Modifying the source tree must not affect the clone.
	nested.Set("b", src.NewString("changed"))
	obj.Del("z")

	// Resetting the source Arena must not affect the clone either.
	src.Reset()
	if str := clone.String(); str != want {
		t.Fatalf("the clone was modified after source changes and Arena.Reset\ngot\n%s\nwant\n%s", str, want)
	}

	// The clone remains usable: it may be modified and serialized independently.
	clone.Set("a0", dst.NewString("extra"))
	if str := clone.String(); str != `{"a":[1,{"b":"x\ny"}],"z":null,"a0":"extra"}` {
		t.Fatalf("unexpected clone json after modification\ngot\n%s\nwant\n%s", str, `{"a":[1,{"b":"x\ny"}],"z":null,"a0":"extra"}`)
	}
}

func testArenaCloneValueTypes(t *testing.T) {
	var p Parser
	var a Arena
	defer a.Reset()

	sv := `{"s":"a\"b\\c\nd","u":"é","n":[0,-1,1.5,1e10,12345678901234567890],"t":true,"f":false,"z":null,"e":{},"ea":[]}`
	v, err := p.Parse(sv)
	if err != nil {
		t.Fatal(err)
	}
	clone := a.CloneValue(v)

	// Force string unescaping in both trees and compare the decoded strings.
	if s, err := clone.Get("s").StringBytes(); err != nil || string(s) != "a\"b\\c\nd" {
		t.Fatalf("unexpected clone.s; got %q, err %v", s, err)
	}
	if s := clone.GetStringBytes("u"); string(s) != "é" {
		t.Fatalf("unexpected clone.u; got %q", s)
	}
	if n := clone.GetUint64("n", "4"); n != 12345678901234567890 {
		t.Fatalf("unexpected clone.n[4]; got %d", n)
	}
	if _, err := clone.Get("n", "3").Float64(); err != nil {
		t.Fatalf("cannot parse clone.n[3]: %s", err)
	}
	if b := clone.GetBool("t"); !b {
		t.Fatal("unexpected clone.t")
	}
	if b := clone.GetBool("f"); b {
		t.Fatal("unexpected clone.f")
	}
	if clone.Get("z").Type() != TypeNull {
		t.Fatal("unexpected clone.z type")
	}
	if clone.Get("e").Type() != TypeObject || clone.Get("e").GetObject().Len() != 0 {
		t.Fatal("unexpected clone.e")
	}
	if clone.Get("ea").Type() != TypeArray || len(clone.GetArray("ea")) != 0 {
		t.Fatal("unexpected clone.ea")
	}

	// The clone must be serializable to the same JSON, including raw number text.
	if str, want := clone.String(), sv; str != want {
		t.Fatalf("unexpected clone json\ngot\n%s\nwant\n%s", str, want)
	}

	// Modifying the clone's string must not affect the original.
	clone.Set("s", a.NewString("replaced"))
	if str, want := v.String(), sv; str != want {
		t.Fatalf("the original was modified via the clone\ngot\n%s\nwant\n%s", str, want)
	}
}

func testArenaCloneValueEscapedKeys(t *testing.T) {
	var p Parser
	var a Arena
	defer a.Reset()

	v, err := p.Parse(`{"a\nb":"x","c\"d":{"e\\f":1}}`)
	if err != nil {
		t.Fatal(err)
	}
	clone := a.CloneValue(v)
	if str, want := clone.String(), `{"a\nb":"x","c\"d":{"e\\f":1}}`; str != want {
		t.Fatalf("unexpected clone json\ngot\n%s\nwant\n%s", str, want)
	}

	// Keys must be cloned as well, so they work after the source is overwritten.
	v, err = p.Parse(`{}`)
	if err != nil {
		t.Fatal(err)
	}
	if s := clone.GetStringBytes("a\nb"); string(s) != "x" {
		t.Fatalf("cannot find the escaped key in the clone; got %q", s)
	}
	if n := clone.GetInt("c\"d", "e\\f"); n != 1 {
		t.Fatalf("unexpected nested value for escaped keys; got %d", n)
	}
	if str, want := clone.String(), `{"a\nb":"x","c\"d":{"e\\f":1}}`; str != want {
		t.Fatalf("unexpected clone json after escaped key lookup\ngot\n%s\nwant\n%s", str, want)
	}
}

func testArenaCloneValueNil(t *testing.T) {
	var a Arena
	defer a.Reset()
	if v := a.CloneValue(nil); v != nil {
		t.Fatalf("unexpected non-nil value for nil input: %s", v)
	}
}

func testArena(a *Arena) error {
	o := a.NewObject()
	o.Set("nil1", a.NewNull())
	o.Set("nil2", nil)
	o.Set("false", a.NewFalse())
	o.Set("true", a.NewTrue())
	ni := a.NewNumberInt(123)
	o.Set("ni", ni)
	o.Set("nf", a.NewNumberFloat64(1.23))
	o.Set("ns", a.NewNumberString("34.43"))
	s := a.NewString("foo")
	o.Set("str1", s)
	o.Set("str2", a.NewStringBytes([]byte("xx")))

	aa := a.NewArray()
	aa.SetArrayItem(0, s)
	aa.Set("1", ni)
	aa.SetArrayItem(2, nil)
	aa.SetArrayItem(3, a.NewNull())
	o.Set("a", aa)
	obj := a.NewObject()
	obj.Set("s", s)
	o.Set("obj", obj)

	str := o.String()
	strExpected := `{"nil1":null,"nil2":null,"false":false,"true":true,"ni":123,"nf":1.23,"ns":34.43,"str1":"foo","str2":"xx","a":["foo",123,null,null],"obj":{"s":"foo"}}`
	if str != strExpected {
		return fmt.Errorf("unexpected json\ngot\n%s\nwant\n%s", str, strExpected)
	}
	return nil
}

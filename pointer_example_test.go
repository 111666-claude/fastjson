package fastjson_test

import (
	"fmt"

	"github.com/valyala/fastjson"
)

// ExampleValue_GetPointer shows RFC 6901 JSON Pointer lookup and replacement
// on a parsed Value. '~1' escapes '/' and '~0' escapes '~'.
func ExampleValue_GetPointer() {
	v, err := fastjson.Parse(`{"a/b":{"~key":[10,20]}}`)
	if err != nil {
		panic(err)
	}

	got, err := v.GetPointer("/a~1b/~0key/1")
	if err != nil {
		panic(err)
	}
	fmt.Println("pointer read:", got.GetInt())

	if err := v.SetPointer("/a~1b/~0key/1", fastjson.MustParse("99")); err != nil {
		panic(err)
	}

	got, err = v.GetPointer("/a~1b/~0key/1")
	if err != nil {
		panic(err)
	}
	fmt.Println("pointer after replace:", got.GetInt())
	fmt.Println("legacy Get:", v.GetInt("a/b", "~key", "1"))
	fmt.Println("marshaled:", v.String())

	// Output:
	// pointer read: 20
	// pointer after replace: 99
	// legacy Get: 99
	// marshaled: {"a/b":{"~key":[10,99]}}
}

// ExampleParsePointer shows parsing a pointer once and reusing it.
func ExampleParsePointer() {
	p, err := fastjson.ParsePointer("/a~1b/~0key/1")
	if err != nil {
		panic(err)
	}
	v := fastjson.MustParse(`{"a/b":{"~key":[10,20]}}`)

	got, err := p.Get(v)
	if err != nil {
		panic(err)
	}
	fmt.Println(got.GetInt())

	if err := p.Set(v, fastjson.MustParse("99")); err != nil {
		panic(err)
	}
	got, err = p.Get(v)
	if err != nil {
		panic(err)
	}
	fmt.Println(got.GetInt())

	// Output:
	// 20
	// 99
}

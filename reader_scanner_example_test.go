package fastjson_test

import (
	"fmt"
	"log"
	"strings"

	"github.com/valyala/fastjson"
)

func ExampleReaderScanner() {
	// A log gateway feeds JSON values through an io.Reader in chunks of
	// arbitrary size; ReaderScanner emits each complete value as soon as
	// its end is known.
	r := strings.NewReader("{\"id\": 1}\n[2, 3]\n\"done\"\n")

	var sc fastjson.ReaderScanner
	sc.Init(r)

	for sc.Next() {
		fmt.Printf("%s\n", sc.Value())
	}
	if err := sc.Error(); err != nil {
		log.Fatalf("scan failed at offset: %v", err)
	}

	// Output:
	// {"id":1}
	// [2,3]
	// "done"
}

func ExampleScanner_InitReader() {
	// The existing Scanner gains the same streaming entry point via
	// InitReader; Next/Value/Error work exactly as with Init.
	var sc fastjson.Scanner
	sc.SetMaxValueSize(1 << 20)
	sc.InitReader(strings.NewReader(`{"foo":"bar"} 123`))

	for sc.Next() {
		fmt.Printf("%s,", sc.Value())
	}
	if err := sc.Error(); err != nil {
		log.Fatalf("unexpected error: %s", err)
	}
	fmt.Println()

	// Output:
	// {"foo":"bar"},123,
}

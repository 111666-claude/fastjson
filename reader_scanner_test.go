package fastjson

import (
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// readerScanChunkReader serves data in fixed-size chunks. A chunk size of 1 emulates a
// byte-at-a-time reader; larger sizes emulate short reads.
type readerScanChunkReader struct {
	data  []byte
	pos   int
	chunk int
}

func (r *readerScanChunkReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	n := r.chunk
	if n <= 0 {
		n = 1
	}
	if n > len(p) {
		n = len(p)
	}
	if remain := len(r.data) - r.pos; n > remain {
		n = remain
	}
	copy(p, r.data[r.pos:r.pos+n])
	r.pos += n
	return n, nil
}

// readerScanRandomChunkReader serves data in random-sized chunks from a seeded source.
type readerScanRandomChunkReader struct {
	data []byte
	pos  int
	rng  *rand.Rand
	max  int
}

func (r *readerScanRandomChunkReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	n := 1 + r.rng.Intn(r.max)
	if n > len(p) {
		n = len(p)
	}
	if remain := len(r.data) - r.pos; n > remain {
		n = remain
	}
	copy(p, r.data[r.pos:r.pos+n])
	r.pos += n
	return n, nil
}

// readerScanDataErrReader returns its remaining data together with err on the final
// Read, exercising the "n>0 and error" Reader contract.
type readerScanDataErrReader struct {
	data []byte
	err  error
}

func (r *readerScanDataErrReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, r.err
	}
	n := len(r.data)
	if n > len(p) {
		n = len(p)
	}
	copy(p, r.data[:n])
	r.data = r.data[n:]
	if len(r.data) == 0 {
		return n, r.err
	}
	return n, nil
}

// readerScanCollectValues runs rs to completion and returns the compact
// re-marshaled rendering of every value plus the final Error.
func readerScanCollectValues(t *testing.T, rs *ReaderScanner) ([]string, error) {
	t.Helper()
	var got []string
	for rs.Next() {
		if rs.Value() == nil {
			t.Fatalf("Next returned true but Value is nil")
		}
		got = append(got, rs.Value().String())
	}
	return got, rs.Error()
}

func readerScanCollectScanner(t *testing.T, in string) ([]string, error) {
	t.Helper()
	var sc Scanner
	sc.Init(in)
	var got []string
	for sc.Next() {
		got = append(got, sc.Value().String())
	}
	return got, sc.Error()
}

// assertSameAsScanner runs in through ReaderScanner with several chunk sizes
// (and a random chunker) and requires the produced value renderings to match
// Scanner on the complete input exactly.
func readerScanAssertMatchesScanner(t *testing.T, in string, chunkSizes ...int) {
	t.Helper()
	want, wantErr := readerScanCollectScanner(t, in)

	sizes := chunkSizes
	if len(sizes) == 0 {
		sizes = []int{1, 2, 3, 5, 16, 64}
	}
	for _, ch := range sizes {
		var rs ReaderScanner
		rs.Init(&readerScanChunkReader{data: []byte(in), chunk: ch})
		got, gotErr := readerScanCollectValues(t, &rs)
		if !readerScanEqualStrings(got, want) {
			t.Fatalf("chunk=%d values mismatch for input %q:\nreader: %#v\nscanner: %#v", ch, readerScanTruncateForLog(in), got, want)
		}
		if (gotErr == nil) != (wantErr == nil) {
			t.Fatalf("chunk=%d error presence mismatch for input %q: reader err=%v scanner err=%v", ch, readerScanTruncateForLog(in), gotErr, wantErr)
		}
		if wantErr != nil && gotErr != nil && !strings.Contains(gotErr.Error(), wantErr.Error()) {
			t.Fatalf("chunk=%d reader error %q does not contain scanner error %q for input %q", ch, gotErr.Error(), wantErr.Error(), readerScanTruncateForLog(in))
		}
	}

	var rs ReaderScanner
	rs.Init(&readerScanRandomChunkReader{data: []byte(in), rng: rand.New(rand.NewSource(int64(len(in)) + 136)), max: 37})
	got, gotErr := readerScanCollectValues(t, &rs)
	if !readerScanEqualStrings(got, want) {
		t.Fatalf("random chunks values mismatch for input %q:\nreader: %#v\nscanner: %#v", readerScanTruncateForLog(in), got, want)
	}
	if (gotErr == nil) != (wantErr == nil) {
		t.Fatalf("random chunks error presence mismatch for input %q: reader err=%v scanner err=%v", readerScanTruncateForLog(in), gotErr, wantErr)
	}
}

func readerScanEqualStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func readerScanTruncateForLog(s string) string {
	if len(s) <= 120 {
		return s
	}
	return s[:60] + "..." + s[len(s)-60:]
}

// TestReaderScannerFixedSamples locks the three samples required by the task:
// two consecutive values, a truncated object and an over-limit long string.
// Each is cross-checked against the existing Parser and Scanner.
func TestReaderScannerFixedSamples(t *testing.T) {
	t.Run("two consecutive values", func(t *testing.T) {
		const first = `{"id":1,"name":"gateway"}`
		const second = `[1, 2, "three", {"ok":true}]`
		in := first + "\n" + second + "\n"

		// Oracle 1: the existing Scanner on the complete input.
		wantScanner, err := readerScanCollectScanner(t, in)
		if err != nil {
			t.Fatalf("Scanner unexpected error: %v", err)
		}
		want := []string{
			(&Parser{}).readerScanMustParseRender(t, first),
			(&Parser{}).readerScanMustParseRender(t, second),
		}
		if !readerScanEqualStrings(wantScanner, want) {
			t.Fatalf("Scanner sequence %#v does not match per-value Parser renders %#v", wantScanner, want)
		}

		// Oracle 2: the new ReaderScanner, including byte-at-a-time reads.
		for _, ch := range []int{1, 2, 3, 7, 4096} {
			var rs ReaderScanner
			rs.Init(&readerScanChunkReader{data: []byte(in), chunk: ch})
			got, err := readerScanCollectValues(t, &rs)
			if err != nil {
				t.Fatalf("chunk=%d unexpected error: %v", ch, err)
			}
			if !readerScanEqualStrings(got, want) {
				t.Fatalf("chunk=%d got %#v want %#v", ch, got, want)
			}
			if rs.Offset() != int64(len(in)) {
				t.Fatalf("chunk=%d offset=%d want %d", ch, rs.Offset(), len(in))
			}
		}

		// The Values must be usable through the public Value API and equal
		// the Parser results field by field.
		var rs ReaderScanner
		rs.Init(strings.NewReader(in))
		if !rs.Next() {
			t.Fatalf("first Next failed: %v", rs.Error())
		}
		v1 := rs.Value()
		if v1.GetInt("id") != 1 || v1.GetStringBytes("name") == nil || string(v1.GetStringBytes("name")) != "gateway" {
			t.Fatalf("unexpected first value: %s", v1)
		}
		if !rs.Next() {
			t.Fatalf("second Next failed: %v", rs.Error())
		}
		v2 := rs.Value()
		if arr, err := v2.Array(); err != nil || len(arr) != 4 {
			t.Fatalf("unexpected second value: %v err=%v", v2, err)
		}
		if rs.Next() {
			t.Fatalf("third Next must be false")
		}
		if err := rs.Error(); err != nil {
			t.Fatalf("clean end must report nil error, got %v", err)
		}
	})

	t.Run("truncated object", func(t *testing.T) {
		const truncated = `{"foo": "bar", "baz":`

		// The existing Scanner must reject the same complete bytes.
		var sc Scanner
		sc.Init(truncated)
		for sc.Next() {
		}
		if sc.Error() == nil {
			t.Fatalf("Scanner must reject truncated object")
		}

		for _, ch := range []int{1, 4, 100} {
			var rs ReaderScanner
			rs.Init(&readerScanChunkReader{data: []byte(truncated), chunk: ch})
			if rs.Next() {
				t.Fatalf("chunk=%d truncated object must not produce a value", ch)
			}
			err := rs.Error()
			if err == nil {
				t.Fatalf("chunk=%d expecting truncation error", ch)
			}
			var se *ScanError
			if !errors.As(err, &se) {
				t.Fatalf("chunk=%d error %T is not *ScanError: %v", ch, err, err)
			}
			if !se.Truncated {
				t.Fatalf("chunk=%d expected Truncated flag, got %+v", ch, se)
			}
			if !errors.Is(err, ErrTruncated) || !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("chunk=%d error must wrap ErrTruncated/io.ErrUnexpectedEOF: %v", ch, err)
			}
			if se.Offset != int64(len(truncated)) {
				t.Fatalf("chunk=%d offset=%d want %d", ch, se.Offset, len(truncated))
			}
			if rs.Offset() != int64(len(truncated)) {
				t.Fatalf("chunk=%d reader offset=%d want %d", ch, rs.Offset(), len(truncated))
			}
			// Sticky: further Next calls keep returning false.
			if rs.Next() {
				t.Fatalf("chunk=%d Next after error must stay false", ch)
			}
		}

		// A complete value followed by a truncated object: the first value
		// is visible, and the truncation offset is cumulative over the whole
		// stream.
		prefix := `123 `
		in := prefix + truncated
		var rs ReaderScanner
		rs.Init(strings.NewReader(in))
		if !rs.Next() || rs.Value().String() != "123" {
			t.Fatalf("expected the leading complete value, got next=%v err=%v", rs.Next(), rs.Error())
		}
		if rs.Next() {
			t.Fatalf("truncated tail must not produce a second value")
		}
		var se *ScanError
		if !errors.As(rs.Error(), &se) || !se.Truncated {
			t.Fatalf("expected cumulative truncation error, got %v", rs.Error())
		}
		if se.Offset != int64(len(in)) {
			t.Fatalf("cumulative offset=%d want %d", se.Offset, len(in))
		}
	})

	t.Run("oversized long string", func(t *testing.T) {
		longString := `"` + strings.Repeat("A", 4096) + `"`
		in := `{"payload":` + longString + `}`
		const limit = 256

		// Without a cap the same input parses exactly like Scanner/Parser.
		var rsOK ReaderScanner
		rsOK.Init(strings.NewReader(in))
		got, err := readerScanCollectValues(t, &rsOK)
		if err != nil {
			t.Fatalf("unlimited scanner error: %v", err)
		}
		want, scErr := readerScanCollectScanner(t, in)
		if scErr != nil {
			t.Fatalf("Scanner error: %v", scErr)
		}
		if !readerScanEqualStrings(got, want) {
			t.Fatalf("unlimited render mismatch: %#v vs %#v", got, want)
		}
		v, perr := (&Parser{}).Parse(in)
		if perr != nil {
			t.Fatalf("Parser error: %v", perr)
		}
		if sb := v.GetStringBytes("payload"); len(sb) != 4096 || strings.TrimSpace(string(sb)) != strings.Repeat("A", 4096) {
			t.Fatalf("payload length/content wrong: len=%d", len(sb))
		}

		// With the cap below the value size the error is deterministic and
		// independent of chunking.
		for _, ch := range []int{1, 7, 64, 4096} {
			var rs ReaderScanner
			rs.MaxValueSize = limit
			rs.Init(&readerScanChunkReader{data: []byte(in), chunk: ch})
			if rs.Next() {
				t.Fatalf("chunk=%d oversized value must not be emitted", ch)
			}
			err := rs.Error()
			if !errors.Is(err, ErrValueTooLarge) {
				t.Fatalf("chunk=%d expected ErrValueTooLarge, got %v", ch, err)
			}
			var se *ScanError
			if !errors.As(err, &se) {
				t.Fatalf("chunk=%d expected *ScanError, got %T", ch, err)
			}
			if se.Offset != limit {
				t.Fatalf("chunk=%d cap error offset=%d want %d", ch, se.Offset, limit)
			}
		}

		// Boundary: a value exactly at the limit is accepted; one byte over
		// is rejected. The cap counts the full JSON token including quotes.
		exact := `"` + strings.Repeat("B", limit-2) + `"` // total length == limit
		var rsExact ReaderScanner
		rsExact.MaxValueSize = limit
		rsExact.Init(strings.NewReader(exact))
		if !rsExact.Next() || rsExact.Error() != nil {
			t.Fatalf("value at exact limit must parse: next err=%v", rsExact.Error())
		}

		over := `"` + strings.Repeat("B", limit-1) + `"` // total length == limit+1
		var rsOver ReaderScanner
		rsOver.SetMaxValueSize(limit)
		rsOver.Init(strings.NewReader(over))
		if rsOver.Next() {
			t.Fatalf("value one byte over limit must fail")
		}
		if !errors.Is(rsOver.Error(), ErrValueTooLarge) {
			t.Fatalf("expected ErrValueTooLarge, got %v", rsOver.Error())
		}

		// The cap is per value: several small values flow through the same
		// capped scanner.
		var rsMany ReaderScanner
		rsMany.MaxValueSize = 16
		rsMany.Init(strings.NewReader(`"a" "bb" [1] {"k":2}`))
		var n int
		for rsMany.Next() {
			n++
		}
		if err := rsMany.Error(); err != nil {
			t.Fatalf("small values under cap must succeed: %v", err)
		}
		if n != 4 {
			t.Fatalf("expected 4 values, got %d", n)
		}
	})
}

func (p *Parser) readerScanMustParseRender(t *testing.T, s string) string {
	t.Helper()
	v, err := p.Parse(s)
	if err != nil {
		t.Fatalf("Parser.Parse(%q) error: %v", s, err)
	}
	return v.String()
}

// TestReaderScannerChunkEquivalence runs a broad corpus through the reader
// scanner at every relevant chunk size and compares with Scanner.
func TestReaderScannerChunkEquivalence(t *testing.T) {
	inputs := []string{
		`[] {} "" 123`,
		`   {"foo":  "bar"  }[  ]
			12345"xyz" true false null    `,
		`{"id":1,"name":"gateway"}
[1, 2, "three", {"ok":true}]
`,
		// UTF-8 multibyte content and escapes split across chunks.
		`"héllo🙂"`,
		`{"greeting":"héllo wörld 😀","n":42}`,
		`"x\uD83D\uDE00y"`,
		`{"k":"v\u00e9\u0041"}`,
		`"a\\b\"c\nd\t\/"`,
		`["a\\b", "c\"d", "\n\t\r", ""]`,
		// Numbers, literals and adjacent-token quirks matching Scanner.
		`123 456 789`,
		`-12.5e3 0.001 1E+10 -0`,
		`true false null`,
		`truefalse`,
		`null123`,
		`nan NaN Inf -inf`,
		`[1,2,3,{"a":[true,false,null]}]`,
		`{"a":{"b":{"c":[1,2,{"d":"e"}]}}}`,
		// Whitespace variants.
		" \t\r\n  [ 1 , 2 ] \n\t { \"x\" : \"y\" } \r\n ",
		// Truncated / invalid inputs must be classified the same way by
		// presence of an error (detailed classification is tested below).
		`{"foo": "bar", "baz":`,
		`[1,2,`,
		`"unterminated`,
		`{"a":1} {"b":`,
		`[] sdfdsfdf`,
		`{x}`,
		`[1,]`,
		`"bad escape \x"`,
		``,
		`   `,
	}

	for _, in := range inputs {
		readerScanAssertMatchesScanner(t, in, 1, 2, 3, 7, 31, 128)
	}

	// Real-world JSON fixtures, chunked coarsely and randomly.
	for _, name := range []string{"small.json", "medium.json"} {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		in := string(b)
		readerScanAssertMatchesScanner(t, in, 2, 5, 64, 256, 1024)
	}
}

// TestReaderScannerRandomChunks is a seeded differential fuzz over small
// JSON-ish fragments and random chunk boundaries.
func TestReaderScannerRandomChunks(t *testing.T) {
	pool := []string{
		`{"a":1}`, `[1,2,3]`, `"hello"`, `12345`, `true`, `false`, `null`,
		`{"k":"v"}`, `["x",1,true,null]`, `{"a":"b","c":[1,2]}`,
		`"escaped \"quote\" and \\ slash"`, `"u\u00e9 and \uD83D\uDE00"`,
		`  [ 1 , 2 ]  `, `{"x":{}}`, `[[[]]]`, `1.23e-4`, `-0.5`,
		`{"a":1`, `[1,2`, `"abc`, `{"k":`, `tru`, `nul`,
		`garbage`, `{`, `[`, `"`,
	}
	rng := rand.New(rand.NewSource(136136))
	for iter := 0; iter < 300; iter++ {
		in := pool[rng.Intn(len(pool))]
		maxChunk := 1 + rng.Intn(24)
		var rs ReaderScanner
		rs.Init(&readerScanRandomChunkReader{data: []byte(in), rng: rng, max: maxChunk})
		got, gotErr := readerScanCollectValues(t, &rs)

		want, wantErr := readerScanCollectScanner(t, in)
		if !readerScanEqualStrings(got, want) {
			t.Fatalf("iter=%d chunkMax=%d input=%q\nreader=%#v\nscanner=%#v", iter, maxChunk, in, got, want)
		}
		if (gotErr == nil) != (wantErr == nil) {
			t.Fatalf("iter=%d input=%q error mismatch reader=%v scanner=%v", iter, in, gotErr, wantErr)
		}
		if wantErr != nil && gotErr != nil && !strings.Contains(gotErr.Error(), wantErr.Error()) {
			t.Fatalf("iter=%d input=%q reader error %q missing scanner error %q", iter, in, gotErr.Error(), wantErr.Error())
		}
	}
}

// TestReaderScannerUTF8AndEscapesAcrossChunks verifies decoded content when
// multibyte UTF-8 and escape sequences are split at every possible boundary.
func TestReaderScannerUTF8AndEscapesAcrossChunks(t *testing.T) {
	cases := []struct {
		json string
		want string
	}{
		{`"héllo🙂"`, "héllo🙂"},
		{`"x\uD83D\uDE00y"`, "x😀y"},
		{`"café\u00e9"`, "caféé"},
		{`"a\\b\"c"`, `a\b"c`},
		{`"\n\r\t"`, "\n\r\t"},
	}
	for _, tc := range cases {
		for split := 1; split < len(tc.json); split++ {
			// Two readers joined at a single split is unnecessary; the
			// byte-at-a-time chunker already splits every boundary. Use it
			// plus a chunker whose size varies around the escape sequences.
			for _, chunk := range []int{1, 2, 3, 4, 5} {
				var rs ReaderScanner
				rs.Init(&readerScanChunkReader{data: []byte(tc.json), chunk: chunk})
				if !rs.Next() {
					t.Fatalf("json=%q chunk=%d split=%d: unexpected end: %v", tc.json, chunk, split, rs.Error())
				}
				v := rs.Value()
				sb, err := v.StringBytes()
				if err != nil {
					t.Fatalf("json=%q chunk=%d: StringBytes error: %v", tc.json, chunk, err)
				}
				if string(sb) != tc.want {
					t.Fatalf("json=%q chunk=%d: decoded=%q want %q", tc.json, chunk, sb, tc.want)
				}
				if rs.Next() {
					t.Fatalf("json=%q chunk=%d: expected exactly one value", tc.json, chunk)
				}
				if err := rs.Error(); err != nil {
					t.Fatalf("json=%q chunk=%d: clean end error: %v", tc.json, chunk, err)
				}
			}
		}
	}
}

// TestReaderScannerErrorClassification checks the three required outcomes:
// clean EOF, truncation and invalid JSON, each with cumulative offsets.
func TestReaderScannerErrorClassification(t *testing.T) {
	t.Run("clean eof", func(t *testing.T) {
		for _, in := range []string{"", "   ", "\n\r\t", "  \n\t "} {
			var rs ReaderScanner
			rs.Init(strings.NewReader(in))
			if rs.Next() {
				t.Fatalf("input=%q must not yield a value", in)
			}
			if err := rs.Error(); err != nil {
				t.Fatalf("input=%q must be clean EOF, got %v", in, err)
			}
		}
	})

	t.Run("truncation offsets", func(t *testing.T) {
		cases := []struct {
			in     string
			offset int64
		}{
			{`{"a":1`, int64(len(`{"a":1`))},
			{`[1,2,`, int64(len(`[1,2,`))},
			{`"abc`, int64(len(`"abc`))},
			{`{"k":"\uD83D`, int64(len(`{"k":"\uD83D`))},
			{`{"a":"x`, int64(len(`{"a":"x`))},
			{`[`, 1},
			{`{`, 1},
		}
		for _, tc := range cases {
			for _, ch := range []int{1, 3, 64} {
				var rs ReaderScanner
				rs.Init(&readerScanChunkReader{data: []byte(tc.in), chunk: ch})
				if rs.Next() {
					t.Fatalf("input=%q chunk=%d must fail", tc.in, ch)
				}
				err := rs.Error()
				var se *ScanError
				if !errors.As(err, &se) || !se.Truncated {
					t.Fatalf("input=%q chunk=%d expected truncation ScanError, got %v", tc.in, ch, err)
				}
				if se.Offset != tc.offset {
					t.Fatalf("input=%q chunk=%d offset=%d want %d", tc.in, ch, se.Offset, tc.offset)
				}
			}
		}
	})

	t.Run("invalid json offsets", func(t *testing.T) {
		cases := []struct {
			in       string
			offset   int64
			contains string
		}{
			// The leading "[]" is a valid first value; the failure is at the
			// 's' of "sdfdsf" at stream index 3.
			{`[] sdfdsf`, 3, `unexpected char`},
			{`{x}`, 1, `object key`},
			{`{"a" 1}`, 5, `missing ':'`}, // the '1' at index 5
			{`[1,]`, 3, `unexpected char`},
			{`trux`, 3, `unexpected value`},
		}
		for _, tc := range cases {
			var rs ReaderScanner
			rs.Init(strings.NewReader(tc.in))
			var values []string
			for rs.Next() {
				values = append(values, rs.Value().String())
			}
			err := rs.Error()
			if err == nil {
				t.Fatalf("input=%q must fail (values=%v)", tc.in, values)
			}
			var se *ScanError
			if !errors.As(err, &se) {
				t.Fatalf("input=%q expected *ScanError, got %T", tc.in, err)
			}
			if se.Truncated {
				t.Fatalf("input=%q must be invalid rather than truncated: %v", tc.in, err)
			}
			if se.Offset != tc.offset {
				t.Fatalf("input=%q offset=%d want %d (err=%v, values=%v)", tc.in, se.Offset, tc.offset, err, values)
			}
			if !strings.Contains(err.Error(), tc.contains) {
				t.Fatalf("input=%q error %q must contain %q", tc.in, err.Error(), tc.contains)
			}
			// The canonical Scanner error must be embedded, and the same
			// leading values must be produced before the failure.
			var sc Scanner
			sc.Init(tc.in)
			var scValues []string
			for sc.Next() {
				scValues = append(scValues, sc.Value().String())
			}
			scErr := sc.Error()
			if scErr == nil {
				t.Fatalf("Scanner must reject input=%q", tc.in)
			}
			if !readerScanEqualStrings(values, scValues) {
				t.Fatalf("input=%q reader values %#v != scanner values %#v", tc.in, values, scValues)
			}
			if !strings.Contains(err.Error(), scErr.Error()) {
				t.Fatalf("reader error %q must embed scanner error %q", err.Error(), scErr.Error())
			}
		}
	})
}

// TestReaderScannerReaderErrorWithData verifies the io.Reader contract: when a
// Read returns n>0 together with an error, the n valid bytes are consumed and
// a complete value among them is still emitted before the reader error is
// reported.
func TestReaderScannerReaderErrorWithData(t *testing.T) {
	boom := errors.New("simulated reader failure")

	t.Run("data and terminal error", func(t *testing.T) {
		r := &readerScanDataErrReader{data: []byte(`{"a":1} `), err: boom}
		var rs ReaderScanner
		rs.Init(r)

		if !rs.Next() {
			t.Fatalf("complete value from data+error read must be emitted: %v", rs.Error())
		}
		if got := rs.Value().String(); got != `{"a":1}` {
			t.Fatalf("unexpected value %q", got)
		}
		if rs.Next() {
			t.Fatalf("Next after the buffered value must report the reader error")
		}
		err := rs.Error()
		if !errors.Is(err, boom) {
			t.Fatalf("error %v must wrap reader failure %v", err, boom)
		}
		var se *ScanError
		if !errors.As(err, &se) {
			t.Fatalf("expected *ScanError, got %T", err)
		}
		if se.Offset != int64(len(`{"a":1} `)) {
			t.Fatalf("offset=%d want %d", se.Offset, len(`{"a":1} `))
		}
	})

	t.Run("data and EOF is normal end", func(t *testing.T) {
		r := &readerScanDataErrReader{data: []byte(`[42]`), err: io.EOF}
		var rs ReaderScanner
		rs.Init(r)
		if !rs.Next() || rs.Value().String() != `[42]` {
			t.Fatalf("value must be emitted from final data+EOF read")
		}
		if rs.Next() {
			t.Fatalf("expected clean end")
		}
		if err := rs.Error(); err != nil {
			t.Fatalf("data+EOF must be clean end, got %v", err)
		}
	})

	t.Run("error mid truncated value", func(t *testing.T) {
		r := &readerScanDataErrReader{data: []byte(`{"a":`), err: boom}
		var rs ReaderScanner
		rs.Init(r)
		if rs.Next() {
			t.Fatalf("incomplete value must not be emitted")
		}
		err := rs.Error()
		if !errors.Is(err, ErrTruncated) {
			t.Fatalf("expected truncation, got %v", err)
		}
		if !errors.Is(err, boom) {
			t.Fatalf("error must also wrap the reader failure, got %v", err)
		}
	})

	t.Run("immediate reader error without data", func(t *testing.T) {
		r := &readerScanDataErrReader{data: nil, err: boom}
		var rs ReaderScanner
		rs.Init(r)
		if rs.Next() {
			t.Fatalf("no value expected")
		}
		if !errors.Is(rs.Error(), boom) {
			t.Fatalf("reader error must be surfaced, got %v", rs.Error())
		}
	})

	t.Run("reader error after whitespace only", func(t *testing.T) {
		r := &readerScanDataErrReader{data: []byte("  \n "), err: boom}
		var rs ReaderScanner
		rs.Init(r)
		if rs.Next() {
			t.Fatalf("no value expected")
		}
		if !errors.Is(rs.Error(), boom) {
			t.Fatalf("reader error after whitespace must be surfaced, got %v", rs.Error())
		}
	})
}

// TestReaderScannerResetAndReuse ensures Reset/Init clear old errors and
// buffers and that the same scanner serves multiple streams.
func TestReaderScannerResetAndReuse(t *testing.T) {
	var rs ReaderScanner
	rs.MaxValueSize = 32

	// First stream violates the cap and leaves a sticky error + buffer.
	rs.Init(strings.NewReader(`{"payload":"` + strings.Repeat("X", 100) + `"}`))
	if rs.Next() || !errors.Is(rs.Error(), ErrValueTooLarge) {
		t.Fatalf("expected cap error on first stream, got next=%v err=%v", rs.Next(), rs.Error())
	}
	if rs.Offset() == 0 {
		t.Fatalf("offset should advance on the failed stream")
	}

	// Reset clears error, buffer and offsets; the cap setting survives.
	rs.Reset()
	if rs.Error() != nil {
		t.Fatalf("Reset must clear the error, got %v", rs.Error())
	}
	if rs.Offset() != 0 {
		t.Fatalf("Reset must clear offset, got %d", rs.Offset())
	}
	if rs.MaxValueSize != 32 {
		t.Fatalf("Reset must preserve MaxValueSize, got %d", rs.MaxValueSize)
	}

	rs.Init(strings.NewReader(`[1,2] "ok" true`))
	got, err := readerScanCollectValues(t, &rs)
	if err != nil {
		t.Fatalf("new stream after Reset failed: %v", err)
	}
	want := []string{`[1,2]`, `"ok"`, `true`}
	if !readerScanEqualStrings(got, want) {
		t.Fatalf("after Reset got %#v want %#v", got, want)
	}
	if rs.Offset() != int64(len(`[1,2] "ok" true`)) {
		t.Fatalf("offset after new stream=%d", rs.Offset())
	}

	// Init alone (without Reset) also starts a fresh stream.
	rs.Init(strings.NewReader(`1 2 3`))
	got = nil
	for rs.Next() {
		got = append(got, rs.Value().String())
	}
	if err := rs.Error(); err != nil {
		t.Fatalf("re-Init error: %v", err)
	}
	if !readerScanEqualStrings(got, []string{"1", "2", "3"}) {
		t.Fatalf("re-Init values=%#v", got)
	}
}

// TestReaderScannerValueLifetime mirrors the Scanner contract: the Value is
// valid until the next Next call.
func TestReaderScannerValueLifetime(t *testing.T) {
	var rs ReaderScanner
	rs.Init(strings.NewReader(`{"a":1} [2]`))

	if !rs.Next() {
		t.Fatalf("first Next: %v", rs.Error())
	}
	v1 := rs.Value()
	if v1 == nil || v1.String() != `{"a":1}` {
		t.Fatalf("bad first value: %v", v1)
	}

	if !rs.Next() {
		t.Fatalf("second Next: %v", rs.Error())
	}
	v2 := rs.Value()
	if v2 == nil || v2.String() != `[2]` {
		t.Fatalf("bad second value: %v", v2)
	}
	if v2.GetInt("0") != 2 {
		t.Fatalf("second value contents wrong: %v", v2)
	}

	if rs.Next() {
		t.Fatalf("third Next must be false")
	}
	if err := rs.Error(); err != nil {
		t.Fatalf("clean end: %v", err)
	}
}

// TestScannerInitReader checks the Scanner-level Reader entry point and its
// interaction with the existing string-based API.
func TestScannerInitReader(t *testing.T) {
	in := `{"a":1}
[2, "x"]`

	var sc Scanner
	sc.MaxValueSize = 1 << 20
	sc.InitReader(strings.NewReader(in))
	got, err := func() ([]string, error) {
		var out []string
		for sc.Next() {
			out = append(out, sc.Value().String())
		}
		return out, sc.Error()
	}()
	if err != nil {
		t.Fatalf("Scanner.InitReader error: %v", err)
	}
	want, wantErr := readerScanCollectScanner(t, in)
	if wantErr != nil {
		t.Fatalf("Scanner string error: %v", wantErr)
	}
	if !readerScanEqualStrings(got, want) {
		t.Fatalf("InitReader values %#v != Init values %#v", got, want)
	}
	if sc.Offset() != int64(len(in)) {
		t.Fatalf("Scanner.Offset=%d want %d", sc.Offset(), len(in))
	}

	// SetMaxValueSize after Init reaches the active reader scanner.
	var sc2 Scanner
	sc2.InitReader(strings.NewReader(`{"long":"` + strings.Repeat("z", 100) + `"}`))
	sc2.SetMaxValueSize(16)
	if sc2.Next() || !errors.Is(sc2.Error(), ErrValueTooLarge) {
		t.Fatalf("post-init cap should apply, got next=%v err=%v", sc2.Next(), sc2.Error())
	}

	// Switching back to string mode via Init works and drops reader state.
	sc.Init(`[9]`)
	if !sc.Next() || sc.Value().String() != `[9]` {
		t.Fatalf("string mode after InitReader broken")
	}
	if sc.Next() || sc.Error() != nil {
		t.Fatalf("string mode end mismatch: next=%v err=%v", sc.Next(), sc.Error())
	}
	if sc.Offset() != 0 {
		t.Fatalf("Offset must be zero in string mode, got %d", sc.Offset())
	}

	// Reset returns to zero state and InitReader works again.
	sc.Reset()
	sc.InitReader(strings.NewReader(`"after reset"`))
	if !sc.Next() || sc.Value().String() != `"after reset"` {
		t.Fatalf("InitReader after Reset broken: %v", sc.Error())
	}
	if sc.Next() || sc.Error() != nil {
		t.Fatalf("end after reset stream: %v", sc.Error())
	}
}

// TestNewReaderScannerConstructor exercises the convenience constructor and
// the OffsetError alias / ScanError type assertions used by external callers.
func TestNewReaderScannerConstructor(t *testing.T) {
	rs := NewReaderScanner(strings.NewReader(`true null`))
	if rs == nil {
		t.Fatalf("nil scanner")
	}
	var out []string
	for rs.Next() {
		out = append(out, rs.Value().String())
	}
	if err := rs.Error(); err != nil {
		t.Fatalf("error: %v", err)
	}
	if !readerScanEqualStrings(out, []string{"true", "null"}) {
		t.Fatalf("out=%#v", out)
	}

	rs2 := NewReaderScanner(strings.NewReader(`{`))
	rs2.SetMaxValueSize(10)
	_ = rs2.Next()
	var oe *OffsetError
	if !errors.As(rs2.Error(), &oe) {
		t.Fatalf("expected *OffsetError alias, got %T", rs2.Error())
	}
	if oe.Offset != 1 {
		t.Fatalf("alias offset=%d want 1", oe.Offset)
	}

	// Ensure ScanError implements the expected error formatting contract.
	se := &ScanError{Offset: 42, Err: fmt.Errorf("boom")}
	if !strings.Contains(se.Error(), "42") || !strings.Contains(se.Error(), "boom") {
		t.Fatalf("ScanError.Error() missing offset/cause: %q", se.Error())
	}
}

// TestScannerMaxValueSizeFieldAfterInit verifies that assigning
// Scanner.MaxValueSize directly after InitReader takes effect on the next
// Next call.
func TestScannerMaxValueSizeFieldAfterInit(t *testing.T) {
	var sc Scanner
	sc.InitReader(strings.NewReader(`{"payload":"` + strings.Repeat("q", 200) + `"}`))
	sc.MaxValueSize = 32
	if sc.Next() {
		t.Fatalf("direct field cap must reject the oversized value")
	}
	if !errors.Is(sc.Error(), ErrValueTooLarge) {
		t.Fatalf("expected ErrValueTooLarge, got %v", sc.Error())
	}
}

// TestReaderScannerNextAfterResetWithoutInit documents the safe zero-ish
// behavior: Reset detaches the reader; a subsequent Next reports a clean end.
func TestReaderScannerNextAfterResetWithoutInit(t *testing.T) {
	var rs ReaderScanner
	rs.Init(strings.NewReader(`1 2`))
	for rs.Next() {
	}
	if err := rs.Error(); err != nil {
		t.Fatalf("drain error: %v", err)
	}
	rs.Reset()
	if rs.Next() {
		t.Fatalf("Next after Reset without Init must return false")
	}
	if err := rs.Error(); err != nil {
		t.Fatalf("Next after Reset without Init must be clean EOF, got %v", err)
	}
}

package fastjson

import (
	"errors"
	"io"
)

// Scanner scans a series of JSON values. Values may be delimited by whitespace.
//
// Scanner may parse JSON lines ( http://jsonlines.org/ ).
//
// Scanner may be re-used for subsequent parsing.
//
// Scanner cannot be used from concurrent goroutines.
//
// Use Parser for parsing only a single JSON value.
//
// Use InitReader for streaming values from an io.Reader without buffering
// the whole input first; the Next/Value/Error/Reset API is the same as for
// string-based scanning.
type Scanner struct {
	// b contains a working copy of json value passed to Init.
	b []byte

	// s points to the next JSON value to parse.
	s string

	// err contains the last error.
	err error

	// v contains the last parsed JSON value.
	v *Value

	// c is used for caching JSON values.
	c cache

	// MaxValueSize optionally limits the number of bytes buffered for a
	// single value when scanning via InitReader. Zero means no limit.
	// It is ignored by Init/InitBytes.
	MaxValueSize int

	// rs backs InitReader. When non-nil, Next/Value/Error/Offset delegate
	// to the streaming reader scanner.
	rs *ReaderScanner
}

// Init initializes sc with the given s.
//
// s may contain multiple JSON values, which may be delimited by whitespace.
func (sc *Scanner) Init(s string) {
	sc.rs = nil
	sc.b = append(sc.b[:0], s...)
	sc.s = b2s(sc.b)
	sc.err = nil
	sc.v = nil
}

// InitBytes initializes sc with the given b.
//
// b may contain multiple JSON values, which may be delimited by whitespace.
func (sc *Scanner) InitBytes(b []byte) {
	sc.Init(b2s(b))
}

// InitReader initializes sc to scan a stream of JSON values from r.
//
// Values are produced one by one by Next exactly as with Init. The reader is
// consumed in arbitrary-sized chunks; values split across reads are handled
// transparently. The MaxValueSize field (or SetMaxValueSize) caps the buffer
// used for a single value.
//
// Calling Init (or InitBytes) afterwards switches sc back to string-based
// scanning.
func (sc *Scanner) InitReader(r io.Reader) {
	if sc.rs == nil {
		sc.rs = &ReaderScanner{}
	}
	sc.rs.MaxValueSize = sc.MaxValueSize
	sc.rs.Init(r)
	sc.err = nil
	sc.v = nil
}

// SetMaxValueSize sets the per-value buffer limit used by InitReader. A
// non-positive n disables the limit.
func (sc *Scanner) SetMaxValueSize(n int) {
	if n < 0 {
		n = 0
	}
	sc.MaxValueSize = n
	if sc.rs != nil {
		sc.rs.SetMaxValueSize(n)
	}
}

// Offset returns the cumulative number of bytes consumed from the reader by
// InitReader. It returns zero for string-based scanning.
func (sc *Scanner) Offset() int64 {
	if sc.rs != nil {
		return sc.rs.Offset()
	}
	return 0
}

// Reset clears all scanning state.
//
// After Reset the Scanner is equivalent to a zero-value Scanner and may be
// initialized again with Init, InitBytes or InitReader. The MaxValueSize
// setting is preserved.
func (sc *Scanner) Reset() {
	sc.b = sc.b[:0]
	sc.s = ""
	sc.err = nil
	sc.v = nil
	sc.c.reset()
	sc.rs = nil
}

// Next parses the next JSON value from s passed to Init.
//
// Returns true on success. The parsed value is available via Value call.
//
// Returns false either on error or on the end of s.
// Call Error in order to determine the cause of the returned false.
func (sc *Scanner) Next() bool {
	if sc.rs != nil {
		// Honor a MaxValueSize assigned directly to the Scanner field after
		// InitReader as well as changes made through SetMaxValueSize.
		sc.rs.MaxValueSize = sc.MaxValueSize
		return sc.rs.Next()
	}
	if sc.err != nil {
		return false
	}

	sc.s = skipWS(sc.s)
	if len(sc.s) == 0 {
		sc.err = errEOF
		return false
	}

	sc.c.reset()
	v, tail, err := sc.c.parseValue(sc.s, 0)
	if err != nil {
		sc.err = err
		return false
	}

	sc.s = tail
	sc.v = v
	return true
}

// Error returns the last error.
func (sc *Scanner) Error() error {
	if sc.rs != nil {
		return sc.rs.Error()
	}
	if sc.err == errEOF {
		return nil
	}
	return sc.err
}

// Value returns the last parsed value.
//
// The value is valid until the Next call.
func (sc *Scanner) Value() *Value {
	if sc.rs != nil {
		return sc.rs.Value()
	}
	return sc.v
}

var errEOF = errors.New("end of s")

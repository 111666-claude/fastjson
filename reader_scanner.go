package fastjson

import (
	"errors"
	"fmt"
	"io"
)

// ReaderScanner scans a series of JSON values read from an io.Reader.
//
// It is the streaming counterpart of Scanner: unlike Scanner, which needs the
// whole input as a string beforehand, ReaderScanner pulls bytes from r in
// arbitrary-sized chunks and emits each complete JSON value as soon as its
// end is known. Whitespace and newlines between values are allowed, and the
// parsed values are identical to those produced by Scanner on the same
// complete input.
//
// ReaderScanner handles reads that return fewer bytes than requested,
// byte-at-a-time readers, UTF-8 multibyte sequences and JSON escapes
// (including "\\u" surrogate pairs) split across chunk boundaries: bytes are
// accumulated until the current value is complete, so no byte is lost or
// duplicated.
//
// A value returned by Value is valid until the next Next call, exactly like
// for Scanner.
//
// ReaderScanner may be re-used: call Init with a new reader (or Reset followed
// by Init) to scan another stream. The MaxValueSize configuration is kept
// across Init/Reset calls.
//
// ReaderScanner cannot be used from concurrent goroutines.
type ReaderScanner struct {
	// MaxValueSize is the maximum number of bytes that may belong to a
	// single JSON value while it is being buffered (leading whitespace is
	// not counted). When a value exceeds this limit Next returns an error
	// wrapping ErrValueTooLarge.
	//
	// Zero means no limit. The field may be set directly before Init or
	// changed at any time via SetMaxValueSize.
	MaxValueSize int

	r io.Reader

	// b is the rolling buffer holding the unparsed tail of the stream.
	// The bytes backing the value returned by the last successful Next
	// stay in b until the next Next call compacts the buffer.
	b []byte

	// pos is the offset in b where the unparsed tail after the last
	// committed value starts.
	pos int

	// b0 is the cumulative stream offset of b[0].
	b0 int64

	// readOff is the cumulative number of bytes successfully read from r.
	readOff int64

	// eof is set once a Read returned io.EOF (possibly together with data).
	eof bool

	// readErr holds a non-EOF error returned by the reader.
	readErr error

	// err contains the terminal scanning error. errEOF marks a clean end
	// of stream and is reported as nil by Error.
	err error

	// v contains the last parsed JSON value.
	v *Value

	// c is used for caching JSON values, exactly as in Scanner.
	c cache
}

// NewReaderScanner creates a ReaderScanner reading from r.
//
// The returned scanner is ready for Next calls. Use SetMaxValueSize (or set
// MaxValueSize) to cap the size of a single buffered value.
func NewReaderScanner(r io.Reader) *ReaderScanner {
	var sc ReaderScanner
	sc.Init(r)
	return &sc
}

// Init initializes sc to read a new stream from r.
//
// Any error, buffered bytes and parsed value left by a previous stream are
// discarded. The MaxValueSize setting is preserved.
func (sc *ReaderScanner) Init(r io.Reader) {
	sc.resetStream()
	sc.r = r
}

// Reset clears all per-stream state: buffered bytes, the last value, the
// offset counters and the last error. The reader is detached; call Init with
// a new reader before scanning again.
//
// The MaxValueSize setting is preserved.
func (sc *ReaderScanner) Reset() {
	sc.resetStream()
	sc.r = nil
}

// SetMaxValueSize sets the maximum number of bytes allowed for a single JSON
// value. A non-positive n disables the limit.
func (sc *ReaderScanner) SetMaxValueSize(n int) {
	if n < 0 {
		n = 0
	}
	sc.MaxValueSize = n
}

func (sc *ReaderScanner) resetStream() {
	// Keep the backing array for reuse; the length is zeroed so stale bytes
	// are never visible through the slice.
	sc.b = sc.b[:0]
	sc.pos = 0
	sc.b0 = 0
	sc.readOff = 0
	sc.eof = false
	sc.readErr = nil
	sc.err = nil
	sc.v = nil
	sc.c.reset()
}

// Offset returns the cumulative number of bytes consumed from the underlying
// reader since Init (or Reset). It counts every read byte, including bytes
// belonging to already emitted values and skipped whitespace.
func (sc *ReaderScanner) Offset() int64 {
	return sc.readOff
}

// Next parses the next JSON value from the reader passed to Init.
//
// Returns true on success; the parsed value is available via Value.
//
// Returns false at a clean end of stream (call Error returns nil), on
// truncation, on invalid JSON, on a reader error or when the configured
// MaxValueSize is exceeded. Call Error for the cause; errors are *ScanError
// values carrying the cumulative byte offset.
func (sc *ReaderScanner) Next() bool {
	if sc.err != nil {
		return false
	}
	if sc.r == nil {
		// Reset was called without a subsequent Init.
		sc.err = errEOF
		return false
	}

	// Invalidate the previous value's cached Values before compacting the
	// buffer, matching Scanner's Value lifetime rules.
	sc.c.reset()

	// Compact the unparsed tail to the front of b and drop the bytes that
	// backed the previous value. The previous Value is invalid from this
	// call on, matching Scanner's lifetime rules.
	if sc.pos > 0 {
		tail := sc.b[sc.pos:]
		if len(tail) == 0 {
			sc.b = sc.b[:0]
		} else {
			n := copy(sc.b, tail) // overlapping copy is handled by copy/memmove
			sc.b = sc.b[:n]
		}
		sc.b0 += int64(sc.pos)
		sc.pos = 0
	}

	for {
		fr := frameFirstValue(sc.b)

		if sc.MaxValueSize > 0 {
			// The cap applies to the bytes of the first value itself, not to
			// extra bytes an oversized Read may have fetched for following
			// values.
			span := len(sc.b) - fr.ws
			if fr.status == frameComplete {
				span = fr.end - fr.ws
			}
			if span > sc.MaxValueSize {
				off := sc.b0 + int64(fr.ws+sc.MaxValueSize)
				sc.err = &ScanError{
					Offset: off,
					Err: fmt.Errorf("%w: value needs %d bytes, limit is %d",
						ErrValueTooLarge, span, sc.MaxValueSize),
				}
				return false
			}
		}

		terminal := sc.eof || sc.readErr != nil

		// While the first value is still an open prefix and the reader may
		// still produce more bytes, fetch another chunk instead of parsing a
		// possibly incomplete construct.
		if fr.status == framePartial && !terminal {
			sc.fill()
			continue
		}

		// The framer has a boundary, the reader is exhausted or the framer
		// spotted a definite lexical problem. The shared parser remains the
		// single authority for building Values and for the canonical errors;
		// the framer only drives when more reads are needed.
		sc.c.reset()
		s := skipWS(b2s(sc.b))
		ws := len(sc.b) - len(s)
		v, tail, perr := sc.c.parseValue(s, 0)
		if perr == nil {
			tailStart := ws + (len(s) - len(tail))
			if len(tail) == 0 && v.t == TypeNumber && !terminal {
				// A number has no closing delimiter. When the parser consumed
				// the whole buffered window the token may continue in the
				// next chunk (e.g. "12" followed by "34"); fetch more and
				// re-parse the accumulated bytes.
				sc.fill()
				continue
			}

			sc.pos = tailStart
			sc.v = v
			if sc.readErr != nil {
				// The reader failed after delivering the bytes of this
				// complete value. Emit the value now; the I/O error becomes
				// sticky and is reported by the next Next call.
				sc.err = &ScanError{Offset: sc.readOff, Err: sc.readErr}
			}
			return true
		}

		// Parsing failed.
		if terminal && len(s) == 0 {
			if sc.readErr != nil {
				// The reader failed before delivering any value bytes.
				sc.err = &ScanError{Offset: sc.readOff, Err: sc.readErr}
				return false
			}
			// End of stream after only whitespace (or with no bytes at all):
			// this is the normal end, not an error.
			sc.err = errEOF
			return false
		}

		if terminal && fr.status == framePartial {
			// The reader ended while the first value was still open: the
			// stream is truncated.
			off := sc.b0 + int64(len(sc.b))
			cause := fmt.Errorf("%w: %s", ErrTruncated, perr)
			if sc.readErr != nil {
				cause = errors.Join(cause, sc.readErr)
			}
			sc.err = &ScanError{Offset: off, Truncated: true, Err: cause}
			return false
		}

		// Definite invalid JSON (or a parser/framer disagreement on a
		// complete frame): report the parser error with the best offset.
		off := sc.errorOffset(fr, ws, s, tail)
		cause := error(perr)
		if sc.readErr != nil {
			cause = errors.Join(perr, sc.readErr)
		}
		sc.err = &ScanError{Offset: off, Err: cause}
		return false
	}
}

// Value returns the last parsed value.
//
// The value is valid until the next Next call.
func (sc *ReaderScanner) Value() *Value {
	return sc.v
}

// Error returns the last error.
//
// It returns nil after a clean end of stream (the false return from Next
// that follows the last value).
func (sc *ReaderScanner) Error() error {
	if sc.err == errEOF {
		return nil
	}
	return sc.err
}

// errorOffset estimates the cumulative stream offset of the parse failure.
func (sc *ReaderScanner) errorOffset(fr frameResult, ws int, s string, tail string) int64 {
	if fr.status == frameInvalid {
		return sc.b0 + int64(fr.pos)
	}
	errIdx := len(s) - len(tail)
	if errIdx < 0 {
		errIdx = 0
	}
	if errIdx > len(s) {
		errIdx = len(s)
	}
	return sc.b0 + int64(ws+errIdx)
}

// fill reads one chunk from the underlying reader into the end of b.
//
// Any bytes returned together with an error are appended first, so valid
// bytes from a (n>0, err) Read result are never discarded.
func (sc *ReaderScanner) fill() {
	const maxReadChunk = 4096

	if cap(sc.b)-len(sc.b) < maxReadChunk {
		nb := make([]byte, len(sc.b), len(sc.b)+maxReadChunk)
		copy(nb, sc.b)
		sc.b = nb
	}

	dst := sc.b[len(sc.b):cap(sc.b)]
	if len(dst) > maxReadChunk {
		dst = dst[:maxReadChunk]
	}

	for {
		n, err := sc.r.Read(dst)
		if n > 0 {
			sc.b = sc.b[:len(sc.b)+n]
			sc.readOff += int64(n)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				sc.eof = true
			} else {
				sc.readErr = err
			}
			return
		}
		if n > 0 {
			return
		}
		// A reader may return (0, nil); retry with the same buffer.
	}
}

// ScanError describes a ReaderScanner failure together with the cumulative
// byte offset in the input stream at which the failure was detected.
type ScanError struct {
	// Offset is the cumulative byte offset (number of bytes consumed from
	// the reader) associated with the failure.
	Offset int64

	// Truncated is true when the reader ended before the current JSON value
	// was complete. The wrapped error satisfies errors.Is(err, ErrTruncated)
	// (and errors.Is(err, io.ErrUnexpectedEOF)).
	Truncated bool

	// Err is the underlying error: the parser error for invalid JSON,
	// ErrTruncated (wrapping the parser error) for truncation,
	// ErrValueTooLarge for a cap violation, or the reader's own error.
	Err error
}

// Error implements error.
func (e *ScanError) Error() string {
	switch {
	case e.Truncated:
		return fmt.Sprintf("fastjson: truncated JSON value at byte offset %d: %v", e.Offset, e.Err)
	case errors.Is(e.Err, ErrValueTooLarge):
		return fmt.Sprintf("fastjson: value buffer limit exceeded at byte offset %d: %v", e.Offset, e.Err)
	default:
		return fmt.Sprintf("fastjson: invalid JSON at byte offset %d: %v", e.Offset, e.Err)
	}
}

// Unwrap returns the wrapped error.
func (e *ScanError) Unwrap() error {
	return e.Err
}

// OffsetError is an alias for ScanError, provided for callers that prefer the
// offset-focused name.
type OffsetError = ScanError

var (
	// ErrTruncated is returned (wrapped by *ScanError with Truncated set)
	// when the stream ends in the middle of a JSON value. It is the same
	// sentinel as io.ErrUnexpectedEOF.
	ErrTruncated = io.ErrUnexpectedEOF

	// ErrValueTooLarge is returned when a single JSON value needs more bytes
	// than ReaderScanner.MaxValueSize allows.
	ErrValueTooLarge = errors.New("fastjson: JSON value exceeds the configured per-value buffer limit")
)

// frameStatus describes how much of the first JSON value is present in a
// buffered byte window.
type frameStatus int

const (
	// framePartial means the window contains only a prefix of the first
	// value; more bytes may complete it.
	framePartial frameStatus = iota

	// frameComplete means a full first value ends at frameResult.end.
	frameComplete

	// frameInvalid means a definite lexical error was found at
	// frameResult.pos.
	frameInvalid
)

// frameResult is the outcome of frameFirstValue. All indices are relative to
// the scanned byte slice.
type frameResult struct {
	status frameStatus
	// ws is the number of leading JSON whitespace bytes.
	ws int
	// end is the exclusive index of the end of the first value (complete).
	end int
	// pos is the index of the offending byte (invalid).
	pos int
}

// isJSONWhitespace reports whether c is a JSON whitespace byte
// (space, tab, line feed or carriage return).
func isJSONWhitespace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// isNumberTokenChar reports whether c may appear inside a raw JSON number
// as accepted by parseRawNumber (which is deliberately permissive).
func isNumberTokenChar(c byte) bool {
	return (c >= '0' && c <= '9') || c == '.' || c == '-' || c == '+' || c == 'e' || c == 'E'
}

// asciiFoldEqual3 compares three bytes case-insensitively for ASCII letters.
func asciiFoldEqual3(b []byte, lit string) bool {
	if len(b) < 3 || len(lit) != 3 {
		return false
	}
	for i := range 3 {
		c := b[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lit[i] {
			return false
		}
	}
	return true
}

// asciiPrefixFold reports whether b is a case-insensitive ASCII prefix of
// lit (b may be shorter than lit).
func asciiPrefixFold(b []byte, lit string) bool {
	if len(b) > len(lit) {
		return false
	}
	for i := range len(b) {
		c := b[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lit[i] {
			return false
		}
	}
	return true
}

// frameFirstValue locates the extent of the first JSON value in data.
//
// It is a lightweight, allocation-free lexical scan used solely to decide
// whether more input bytes are needed. The actual parsing and Value
// construction are always performed by cache.parseValue, so the streaming
// scanner stays byte-for-byte consistent with Scanner on the complete input.
// Structural characters are ASCII; UTF-8 continuation bytes (>= 0x80) are
// treated as opaque content, which keeps multibyte sequences and escapes
// split across chunks safe.
func frameFirstValue(data []byte) frameResult {
	n := len(data)
	i := 0
	for i < n && isJSONWhitespace(data[i]) {
		i++
	}
	ws := i
	if i == n {
		return frameResult{status: framePartial, ws: ws}
	}
	start := i

	switch data[i] {
	case '{', '[':
		depth := 0
		inString := false
		escaped := false
		for ; i < n; i++ {
			c := data[i]
			if inString {
				if escaped {
					escaped = false
					continue
				}
				switch c {
				case '\\':
					escaped = true
				case '"':
					inString = false
				}
				continue
			}
			if c == '"' {
				inString = true
				continue
			}
			if c == '{' || c == '[' {
				depth++
			} else if c == '}' || c == ']' {
				depth--
				if depth == 0 {
					return frameResult{status: frameComplete, ws: ws, end: i + 1}
				}
			}
		}
		return frameResult{status: framePartial, ws: ws, pos: start}

	case '"':
		escaped := false
		for i = start + 1; i < n; i++ {
			c := data[i]
			if escaped {
				escaped = false
				continue
			}
			switch c {
			case '\\':
				escaped = true
			case '"':
				return frameResult{status: frameComplete, ws: ws, end: i + 1}
			}
		}
		return frameResult{status: framePartial, ws: ws, pos: start}

	case 't':
		return frameLiteral(data, start, "true", ws)
	case 'f':
		return frameLiteral(data, start, "false", ws)
	case 'n':
		return frameNullOrNaN(data, start, ws)

	default:
		// Number character run, plus the permissive case-insensitive
		// "inf"/"nan" tokens accepted by parseRawNumber (optionally after
		// a single leading '+'/'-'). The lowercase 'n' "nan"/"null" forms
		// are handled by frameNullOrNaN above.
		j := start
		for j < n && isNumberTokenChar(data[j]) {
			j++
		}
		run := j - start

		// Special token candidate starts right after a lone leading sign
		// (the number run consumed exactly that sign).
		specialStart := j
		if run == 1 && (data[start] == '-' || data[start] == '+') {
			specialStart = j
		} else if run != 0 {
			if j == n {
				// The window ends inside the number character run.
				return frameResult{status: framePartial, ws: ws, pos: start}
			}
			// A normal number stopped at a delimiter.
			return frameResult{status: frameComplete, ws: ws, end: j}
		}

		prefix := data[specialStart:]
		if asciiPrefixFold(prefix, "inf") || asciiPrefixFold(prefix, "nan") {
			if len(prefix) >= 3 {
				return frameResult{status: frameComplete, ws: ws, end: specialStart + 3}
			}
			return frameResult{status: framePartial, ws: ws, pos: start}
		}
		return frameResult{status: frameInvalid, ws: ws, pos: specialStart}
	}
}

// frameLiteral frames a fixed-length literal (true/false).
func frameLiteral(data []byte, start int, lit string, ws int) frameResult {
	n := len(data)
	k := 0
	for k < len(lit) && start+k < n {
		c := data[start+k]
		if c != lit[k] {
			return frameResult{status: frameInvalid, ws: ws, pos: start + k}
		}
		k++
	}
	if k == len(lit) {
		return frameResult{status: frameComplete, ws: ws, end: start + len(lit)}
	}
	return frameResult{status: framePartial, ws: ws, pos: start}
}

// frameNullOrNaN frames the "null" literal and the parser's case-insensitive
// "nan" extension for tokens starting with 'n'.
func frameNullOrNaN(data []byte, start, ws int) frameResult {
	n := len(data)
	avail := n - start

	if avail >= 4 {
		if data[start] == 'n' && data[start+1] == 'u' &&
			data[start+2] == 'l' && data[start+3] == 'l' {
			return frameResult{status: frameComplete, ws: ws, end: start + 4}
		}
		if asciiFoldEqual3(data[start:start+3], "nan") {
			return frameResult{status: frameComplete, ws: ws, end: start + 3}
		}
		return frameResult{status: frameInvalid, ws: ws, pos: start}
	}

	// Fewer than four bytes: the prefix may still grow into "null" or
	// "nan". A mismatch against both is a definite error.
	prefix := data[start:]
	if asciiPrefixFold(prefix, "null") || asciiPrefixFold(prefix, "nan") {
		return frameResult{status: framePartial, ws: ws, pos: start}
	}
	return frameResult{status: frameInvalid, ws: ws, pos: start}
}

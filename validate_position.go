package fastjson

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
)

// ValidationError describes the first syntax error encountered while validating
// JSON with ValidateWithPosition or ValidateBytesWithPosition.
//
// Unlike Validate, which only returns a wrapped parser message, ValidationError
// pinpoints the failure with a zero-based byte offset in the original input and
// an RFC 6901 JSON Pointer path from the root to the container or member that
// was being parsed when the error was detected.
//
// Offset points at the byte that violates the grammar (the invalid escape
// character, the bad hex digit, the raw control byte or the unexpected
// delimiter). For a truncated input it equals len(input).
//
// Path uses JSON Pointer escaping for object keys: '~' is encoded as "~0" and
// '/' as "~1"; array segments are zero-based indices in read order. Path is ""
// for an error at the root value. Errors while reading an object key itself
// are attributed to the enclosing object, because the key name is not yet a
// determinable member; once a key has been read successfully, errors in its
// colon, value or following delimiter carry that key in the path.
type ValidationError struct {
	// Offset is the zero-based byte offset of the first syntax error.
	Offset int

	// Path is the RFC 6901 JSON Pointer to the nearest determinable
	// container or member associated with the error. It is "" at the root.
	Path string

	// Message is the human-readable description of the syntax error.
	Message string
}

// Error implements the error interface. It includes both the pointer path and
// the byte offset so that the location is visible in logs and error strings.
func (e *ValidationError) Error() string {
	if e.Path == "" {
		return fmt.Sprintf("cannot validate JSON at byte offset %d: %s", e.Offset, e.Message)
	}
	return fmt.Sprintf("cannot validate JSON at %s (byte offset %d): %s", e.Path, e.Offset, e.Message)
}

// ValidateError is an alias for ValidationError.
type ValidateError = ValidationError

// ValidateWithPosition validates s and returns nil when s is valid JSON.
//
// On the first syntax error it returns a *ValidationError carrying the byte
// offset and the JSON Pointer path to the failing location. The original
// Validate API is unchanged and keeps its original error messages and
// behavior; this entry point performs an independent, position-aware scan
// with the same JSON grammar rules.
func ValidateWithPosition(s string) error {
	if e := validateJSONPosition(s); e != nil {
		return e
	}
	return nil
}

// ValidateBytesWithPosition validates b and returns nil when b is valid JSON.
//
// See ValidateWithPosition for the returned *ValidationError details.
func ValidateBytesWithPosition(b []byte) error {
	if e := validateJSONPosition(b2s(b)); e != nil {
		return e
	}
	return nil
}

// ValidateAt validates s and returns the *ValidationError describing the first
// syntax error, or nil when s is valid JSON.
func ValidateAt(s string) *ValidationError {
	return validateJSONPosition(s)
}

// ValidateBytesAt validates b and returns the *ValidationError describing the
// first syntax error, or nil when b is valid JSON.
func ValidateBytesAt(b []byte) *ValidationError {
	return validateJSONPosition(b2s(b))
}

// ValidateDetailed is an alias for ValidateAt.
func ValidateDetailed(s string) *ValidationError {
	return ValidateAt(s)
}

// ValidateBytesDetailed is an alias for ValidateBytesAt.
func ValidateBytesDetailed(b []byte) *ValidationError {
	return ValidateBytesAt(b)
}

// ValidatePosition validates s and reports the first syntax error as the
// zero-based byte offset and the RFC 6901 JSON Pointer path.
//
// It returns (0, "", nil) when s is valid. On error the returned error is the
// same *ValidationError that ValidateWithPosition returns.
func ValidatePosition(s string) (offset int, path string, err error) {
	e := validateJSONPosition(s)
	if e == nil {
		return 0, "", nil
	}
	return e.Offset, e.Path, e
}

// ValidateBytesPosition is the byte-slice variant of ValidatePosition.
func ValidateBytesPosition(b []byte) (offset int, path string, err error) {
	e := validateJSONPosition(b2s(b))
	if e == nil {
		return 0, "", nil
	}
	return e.Offset, e.Path, e
}

// positionValidator is a recursive-descent validator that tracks the absolute
// cursor position and a stack of decoded JSON Pointer tokens. It mirrors the
// grammar and acceptance rules of validate.go while recording locations.
type positionValidator struct {
	// src is the complete input. All offsets are absolute indices into src.
	src string

	// pos is the index of the next unconsumed byte in src.
	pos int

	// path holds decoded object keys and decimal array indices for the
	// currently open value chain. It is rendered with JSON Pointer escaping
	// only when an error is reported.
	path []string
}

func validateJSONPosition(s string) *ValidationError {
	v := &positionValidator{src: s}
	v.skipWS()
	if v.pos >= len(v.src) {
		return v.fail(v.pos, "cannot parse empty string")
	}
	if e := v.parseValue(); e != nil {
		return e
	}
	v.skipWS()
	if v.pos < len(v.src) {
		return v.fail(v.pos, "unexpected tail: %q", startEndString(v.src[v.pos:]))
	}
	return nil
}

// fail builds a ValidationError at the given absolute offset with the current
// pointer path.
func (v *positionValidator) fail(offset int, format string, args ...any) *ValidationError {
	return &ValidationError{
		Offset:  offset,
		Path:    renderJSONPointer(v.path),
		Message: fmt.Sprintf(format, args...),
	}
}

// pushToken appends a decoded pointer token (an object key or array index).
func (v *positionValidator) pushToken(token string) {
	v.path = append(v.path, token)
}

// popToken removes the most recently pushed pointer token.
func (v *positionValidator) popToken() {
	v.path = v.path[:len(v.path)-1]
}

// skipWS consumes JSON whitespace (space, tab, line feed and carriage return).
// It matches skipWS in validate.go.
func (v *positionValidator) skipWS() {
	for v.pos < len(v.src) {
		switch v.src[v.pos] {
		case ' ', '\t', '\n', '\r':
			v.pos++
		default:
			return
		}
	}
}

func (v *positionValidator) parseValue() *ValidationError {
	if v.pos >= len(v.src) {
		return v.fail(v.pos, "cannot parse empty string")
	}
	switch c := v.src[v.pos]; c {
	case '{':
		v.pos++
		return v.parseObject()
	case '[':
		v.pos++
		return v.parseArray()
	case '"':
		v.pos++
		return v.scanStringValue()
	case 't':
		return v.parseLiteral("true")
	case 'f':
		return v.parseLiteral("false")
	case 'n':
		return v.parseLiteral("null")
	default:
		return v.parseNumber()
	}
}

// parseLiteral validates a true/false/null keyword. A mismatch is reported at
// the first byte that diverges from the expected keyword (or at EOF when the
// input is a prefix of the keyword).
func (v *positionValidator) parseLiteral(want string) *ValidationError {
	start := v.pos
	available := len(v.src) - v.pos
	n := len(want)
	compare := n
	if available < compare {
		compare = available
	}
	k := 0
	for k < compare && v.src[v.pos+k] == want[k] {
		k++
	}
	if k < n {
		// Either a mismatching byte was found at k, or the input ended before
		// the whole keyword was available.
		return v.fail(v.pos+k, "unexpected value found: %q", startEndString(v.src[start:]))
	}
	v.pos += n
	return nil
}

// parseNumber mirrors validateNumber, consuming the longest valid number
// prefix and stopping at the first byte that is not part of the number.
func (v *positionValidator) parseNumber() *ValidationError {
	if v.src[v.pos] == '-' {
		v.pos++
		if v.pos >= len(v.src) {
			return v.fail(v.pos, "missing number after minus")
		}
	}

	intStart := v.pos
	for v.pos < len(v.src) && isASCIIDigit(v.src[v.pos]) {
		v.pos++
	}
	intDigits := v.pos - intStart
	if intDigits <= 0 {
		return v.fail(intStart, "expecting 0..9 digit, got %c", v.src[intStart])
	}
	if v.src[intStart] == '0' && intDigits != 1 {
		return v.fail(intStart+1, "unexpected number starting from 0")
	}
	if v.pos >= len(v.src) {
		return nil
	}

	if v.src[v.pos] == '.' {
		v.pos++
		fracStart := v.pos
		if v.pos >= len(v.src) {
			return v.fail(v.pos, "missing fractional part")
		}
		for v.pos < len(v.src) && isASCIIDigit(v.src[v.pos]) {
			v.pos++
		}
		if v.pos-fracStart == 0 {
			return v.fail(fracStart, "expecting 0..9 digit in fractional part, got %c", v.src[fracStart])
		}
		if v.pos >= len(v.src) {
			return nil
		}
	}

	if c := v.src[v.pos]; c == 'e' || c == 'E' {
		v.pos++
		if v.pos >= len(v.src) {
			return v.fail(v.pos, "missing exponent part")
		}
		if v.src[v.pos] == '-' || v.src[v.pos] == '+' {
			v.pos++
			if v.pos >= len(v.src) {
				return v.fail(v.pos, "missing exponent part")
			}
		}
		expStart := v.pos
		for v.pos < len(v.src) && isASCIIDigit(v.src[v.pos]) {
			v.pos++
		}
		if v.pos-expStart == 0 {
			return v.fail(expStart, "expecting 0..9 digit in exponent part, got %c", v.src[expStart])
		}
	}
	return nil
}

// parseArray parses the contents of an array after its opening '[' has been
// consumed. The index token of the element currently being read stays on the
// path until the element's delimiter or closing bracket is processed, so
// value, delimiter and truncation errors are attributed to that index.
func (v *positionValidator) parseArray() *ValidationError {
	v.skipWS()
	if v.pos >= len(v.src) {
		return v.fail(v.pos, "missing ']'")
	}
	if v.src[v.pos] == ']' {
		v.pos++
		return nil
	}

	index := 0
	for {
		v.skipWS()
		v.pushToken(strconv.Itoa(index))

		if v.pos >= len(v.src) {
			// Mirrors validateValue("") reached after a trailing comma.
			return v.fail(v.pos, "cannot parse empty string")
		}
		if e := v.parseValue(); e != nil {
			return e
		}

		v.skipWS()
		if v.pos >= len(v.src) {
			return v.fail(v.pos, "unexpected end of array")
		}
		switch v.src[v.pos] {
		case ',':
			v.pos++
			v.popToken()
			index++
		case ']':
			v.pos++
			v.popToken()
			return nil
		default:
			return v.fail(v.pos, "missing ',' after array value")
		}
	}
}

// parseObject parses the contents of an object after its opening '{' has been
// consumed. A key is pushed onto the path only after it has been read and
// validated successfully; key lexical errors are therefore attributed to the
// enclosing object.
func (v *positionValidator) parseObject() *ValidationError {
	v.skipWS()
	if v.pos >= len(v.src) {
		return v.fail(v.pos, "missing '}'")
	}
	if v.src[v.pos] == '}' {
		v.pos++
		return nil
	}

	for {
		v.skipWS()
		if v.pos >= len(v.src) || v.src[v.pos] != '"' {
			return v.fail(v.pos, `cannot find opening '"' for object key`)
		}
		v.pos++ // consume the opening quote

		key, e := v.scanObjectKey()
		if e != nil {
			return e
		}

		v.pushToken(key)

		v.skipWS()
		if v.pos >= len(v.src) || v.src[v.pos] != ':' {
			return v.fail(v.pos, "missing ':' after object key")
		}
		v.pos++ // consume ':'

		v.skipWS()
		if e := v.parseValue(); e != nil {
			return e
		}

		v.skipWS()
		if v.pos >= len(v.src) {
			return v.fail(v.pos, "unexpected end of object")
		}
		switch v.src[v.pos] {
		case ',':
			v.pos++
			v.popToken()
		case '}':
			v.pos++
			v.popToken()
			return nil
		default:
			return v.fail(v.pos, "missing ',' after object value")
		}
	}
}

// scanStringValue scans a JSON string value body after the opening quote. It
// validates escapes and rejects raw control bytes exactly like
// validateString plus the control-char scan in validateValue, but records the
// absolute offset of the offending byte.
func (v *positionValidator) scanStringValue() *ValidationError {
	p := v.pos
	for p < len(v.src) {
		c := v.src[p]
		if c == '"' {
			v.pos = p + 1
			return nil
		}
		if c < 0x20 {
			return v.fail(p, "string cannot contain control char 0x%02X", c)
		}
		if c == '\\' {
			next, _, e := v.decodeEscape(p)
			if e != nil {
				return e
			}
			p = next
			continue
		}
		p++
	}
	return v.fail(len(v.src), `missing closing '"'`)
}

// scanObjectKey scans an object key body after the opening quote and returns
// the decoded key value (with escapes resolved), which is used as the JSON
// Pointer token. Raw control bytes and invalid escapes are reported at their
// precise offsets.
func (v *positionValidator) scanObjectKey() (string, *ValidationError) {
	bodyStart := v.pos
	p := v.pos

	// Fast path: no escape sequence and no control byte before the closing
	// quote, so the raw substring is already the decoded key.
	for p < len(v.src) {
		c := v.src[p]
		if c == '"' {
			v.pos = p + 1
			return v.src[bodyStart:p], nil
		}
		if c < 0x20 {
			return "", v.fail(p, "object key cannot contain control char 0x%02X", c)
		}
		if c == '\\' {
			break
		}
		p++
	}
	if p >= len(v.src) {
		return "", v.fail(len(v.src), `missing closing '"'`)
	}

	// Slow path: decode escape sequences into a builder.
	var decoded strings.Builder
	decoded.WriteString(v.src[bodyStart:p])
	for p < len(v.src) {
		c := v.src[p]
		if c == '"' {
			v.pos = p + 1
			return decoded.String(), nil
		}
		if c < 0x20 {
			return "", v.fail(p, "object key cannot contain control char 0x%02X", c)
		}
		if c != '\\' {
			decoded.WriteByte(c)
			p++
			continue
		}

		next, r, e := v.decodeEscape(p)
		if e != nil {
			return "", e
		}
		// Combine a UTF-16 high surrogate with a following low surrogate so
		// that escaped keys containing astral characters render correctly.
		if r >= 0xD800 && r <= 0xDBFF {
			if r2, ok := v.peekLowSurrogate(next); ok {
				decoded.WriteRune(utf16.DecodeRune(r, r2))
				next += 6 // skip the second "\uXXXX" escape
				p = next
				continue
			}
		}
		decoded.WriteRune(r)
		p = next
	}
	return "", v.fail(len(v.src), `missing closing '"'`)
}

// decodeEscape validates the escape sequence at p (the position of the
// backslash) and returns the next cursor position and the decoded rune.
func (v *positionValidator) decodeEscape(p int) (int, rune, *ValidationError) {
	if p+1 >= len(v.src) {
		return p, 0, v.fail(len(v.src), `missing closing '"'`)
	}
	esc := v.src[p+1]
	switch esc {
	case '"':
		return p + 2, '"', nil
	case '\\':
		return p + 2, '\\', nil
	case '/':
		return p + 2, '/', nil
	case 'b':
		return p + 2, '\b', nil
	case 'f':
		return p + 2, '\f', nil
	case 'n':
		return p + 2, '\n', nil
	case 'r':
		return p + 2, '\r', nil
	case 't':
		return p + 2, '\t', nil
	case 'u':
		r, e := v.decodeUnicodeEscape(p)
		if e != nil {
			return p, 0, e
		}
		return p + 6, r, nil
	default:
		return p, 0, v.fail(p+1, `unknown escape sequence \%c`, esc)
	}
}

// decodeUnicodeEscape validates and decodes the four hex digits following the
// "\u" introduced at p (p points at the backslash).
func (v *positionValidator) decodeUnicodeEscape(p int) (rune, *ValidationError) {
	var r rune
	for k := 0; k < 4; k++ {
		idx := p + 2 + k
		if idx >= len(v.src) {
			return 0, v.fail(len(v.src), `too short escape sequence \u`)
		}
		hv, ok := hexDigitValue(v.src[idx])
		if !ok {
			return 0, v.fail(idx, `invalid escape sequence \u: expected 4 hexadecimal digits`)
		}
		r = r<<4 | rune(hv)
	}
	return r, nil
}

// peekLowSurrogate reports whether a "\uXXXX" low-surrogate escape starts at
// pos and returns its value. It is used only for rendering decoded key paths.
func (v *positionValidator) peekLowSurrogate(pos int) (rune, bool) {
	if pos+6 > len(v.src) || v.src[pos] != '\\' || v.src[pos+1] != 'u' {
		return 0, false
	}
	var r rune
	for k := 0; k < 4; k++ {
		hv, ok := hexDigitValue(v.src[pos+2+k])
		if !ok {
			return 0, false
		}
		r = r<<4 | rune(hv)
	}
	if r < 0xDC00 || r > 0xDFFF {
		return 0, false
	}
	return r, true
}

func isASCIIDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func hexDigitValue(c byte) (int, bool) {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0'), true
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10, true
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10, true
	default:
		return 0, false
	}
}

// renderJSONPointer renders tokens as an RFC 6901 JSON Pointer. The empty
// stack renders as "" (the root pointer). '~' must be escaped before '/'.
func renderJSONPointer(tokens []string) string {
	if len(tokens) == 0 {
		return ""
	}
	var b strings.Builder
	for _, token := range tokens {
		b.WriteByte('/')
		for i := 0; i < len(token); i++ {
			switch token[i] {
			case '~':
				b.WriteString("~0")
			case '/':
				b.WriteString("~1")
			default:
				b.WriteByte(token[i])
			}
		}
	}
	return b.String()
}

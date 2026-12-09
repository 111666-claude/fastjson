package fastjson

import (
	"fmt"
	"strings"
)

// PointerGet returns the value identified by the RFC 6901 JSON Pointer pointer.
//
// The empty pointer "" refers to the whole value v.
//
// Reference tokens are separated with '/'. The '~1' escape is decoded to '/'
// and '~0' is decoded to '~'; any other '~' sequence is an invalid pointer.
// Object keys are matched literally, while array values may be addressed with
// zero-based decimal indexes without a leading zero (so "01" is not treated
// as "1").
//
// An error is returned for invalid pointers, out-of-range array indexes,
// missing object keys or type mismatches along the path.
func (v *Value) PointerGet(pointer string) (*Value, error) {
	if v == nil {
		return nil, fmt.Errorf("cannot resolve JSON Pointer %q on nil value", pointer)
	}
	tokens, err := parseJSONPointer(pointer)
	if err != nil {
		return nil, err
	}
	cur := v
	for _, token := range tokens {
		cur, err = pointerStep(cur, token)
		if err != nil {
			return nil, err
		}
	}
	return cur, nil
}

// PointerSet replaces the value identified by the RFC 6901 JSON Pointer pointer
// with value.
//
// Only already existing locations may be replaced: no object keys or array
// items are created. The empty pointer "" replaces the whole value v in place,
// so the original *Value keeps its identity and still holds the new content.
//
// The whole tree remains unchanged if the pointer cannot be resolved: invalid
// escape sequences, out-of-range array indexes, missing object keys and type
// mismatches result in an error without touching v.
//
// The value must be unchanged during v lifetime.
func (v *Value) PointerSet(pointer string, value *Value) error {
	if v == nil {
		return fmt.Errorf("cannot set JSON Pointer %q on nil value", pointer)
	}
	if value == nil {
		value = valueNull
	}
	tokens, err := parseJSONPointer(pointer)
	if err != nil {
		return err
	}

	// Validate the whole path before mutating anything, so a failed call
	// leaves the original tree completely unchanged.
	cur := v
	for _, token := range tokens {
		cur, err = pointerStep(cur, token)
		if err != nil {
			return err
		}
	}

	if len(tokens) == 0 {
		// Replace the root value in place while preserving the *Value address.
		*v = *value
		return nil
	}

	parent := v
	for _, token := range tokens[:len(tokens)-1] {
		parent, err = pointerStep(parent, token)
		if err != nil {
			return err
		}
	}
	last := tokens[len(tokens)-1]
	switch parent.t {
	case TypeObject:
		i := objectKeyIndex(&parent.o, last)
		if i < 0 {
			return fmt.Errorf("object has no key %q", last)
		}
		parent.o.kvs[i].v = value
	case TypeArray:
		idx, err := parsePointerArrayIndex(last, len(parent.a))
		if err != nil {
			return err
		}
		parent.a[idx] = value
	default:
		return fmt.Errorf("cannot resolve token %q on %s value", last, valueTypeName(parent))
	}
	return nil
}

// pointerStep resolves a single JSON Pointer reference token on v.
func pointerStep(v *Value, token string) (*Value, error) {
	switch v.t {
	case TypeObject:
		if child := objectGetKey(&v.o, token); child != nil {
			return child, nil
		}
		return nil, fmt.Errorf("object has no key %q", token)
	case TypeArray:
		idx, err := parsePointerArrayIndex(token, len(v.a))
		if err != nil {
			return nil, err
		}
		return v.a[idx], nil
	default:
		return nil, fmt.Errorf("cannot resolve token %q on %s value", token, valueTypeName(v))
	}
}

// parseJSONPointer splits pointer into RFC 6901 reference tokens.
//
// The empty pointer yields no tokens and refers to the root value.
func parseJSONPointer(pointer string) ([]string, error) {
	if pointer == "" {
		return nil, nil
	}
	if pointer[0] != '/' {
		return nil, fmt.Errorf("invalid JSON Pointer %q: must be empty or start with '/'", pointer)
	}
	rawTokens := strings.Split(pointer[1:], "/")
	tokens := make([]string, 0, len(rawTokens))
	for _, raw := range rawTokens {
		token, err := unescapePointerToken(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid JSON Pointer %q: %s", pointer, err)
		}
		tokens = append(tokens, token)
	}
	return tokens, nil
}

// unescapePointerToken decodes the '~1' and '~0' escapes of a reference token.
func unescapePointerToken(token string) (string, error) {
	if strings.IndexByte(token, '~') < 0 {
		// Fast path - nothing to unescape.
		return token, nil
	}
	var b []byte
	for i := 0; i < len(token); i++ {
		if token[i] != '~' {
			b = append(b, token[i])
			continue
		}
		i++
		if i >= len(token) {
			return "", fmt.Errorf("unexpected end of escape sequence in token %q", token)
		}
		switch token[i] {
		case '0':
			b = append(b, '~')
		case '1':
			b = append(b, '/')
		default:
			return "", fmt.Errorf("invalid escape sequence %q in token %q", token[i-1:i+1], token)
		}
	}
	return string(b), nil
}

// parsePointerArrayIndex parses an RFC 6901 array index token and checks it
// against the array length.
func parsePointerArrayIndex(token string, arrayLen int) (int, error) {
	if token == "-" {
		return 0, fmt.Errorf("array index %q is out of range [0, %d)", token, arrayLen)
	}
	if token == "" {
		return 0, fmt.Errorf("invalid array index %q", token)
	}
	// Leading zeros are forbidden, so "01" must not be treated as "1".
	if len(token) > 1 && token[0] == '0' {
		return 0, fmt.Errorf("array index %q has a leading zero", token)
	}
	idx := 0
	for i := 0; i < len(token); i++ {
		ch := token[i]
		if ch < '0' || ch > '9' {
			return 0, fmt.Errorf("invalid array index %q", token)
		}
		digit := int(ch - '0')
		if idx > (int(^uint(0)>>1)-digit)/10 {
			return 0, fmt.Errorf("array index %q overflows int", token)
		}
		idx = idx*10 + digit
	}
	if idx >= arrayLen {
		return 0, fmt.Errorf("array index %d is out of range [0, %d)", idx, arrayLen)
	}
	return idx, nil
}

// objectGetKey returns the value stored under key without mutating the object.
//
// It mirrors Object.Get semantics, including best-effort unescaping of the
// stored JSON keys, but keeps o.keysUnescaped untouched so failed pointer
// resolution cannot modify the original tree.
func objectGetKey(o *Object, key string) *Value {
	if !o.keysUnescaped && strings.IndexByte(key, '\\') < 0 {
		// Fast path - try searching for the key without object keys unescaping.
		for _, kv := range o.kvs {
			if kv.k == key {
				return kv.v
			}
		}
	}

	for _, kv := range o.kvs {
		if unescapeStringBestEffort(kv.k) == key {
			return kv.v
		}
	}
	return nil
}

// objectKeyIndex returns the index of the entry stored under key in o, or -1.
//
// Like objectGetKey it never mutates the object.
func objectKeyIndex(o *Object, key string) int {
	if !o.keysUnescaped && strings.IndexByte(key, '\\') < 0 {
		// Fast path - try searching for the key without object keys unescaping.
		for i, kv := range o.kvs {
			if kv.k == key {
				return i
			}
		}
	}

	for i, kv := range o.kvs {
		if unescapeStringBestEffort(kv.k) == key {
			return i
		}
	}
	return -1
}

// valueTypeName returns the public type name of v for error messages.
func valueTypeName(v *Value) string {
	switch v.t {
	case typeRawString:
		return "string"
	default:
		return v.t.String()
	}
}

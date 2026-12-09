package fastjson

import (
	"fmt"
	"strconv"
	"strings"
)

// This file implements RFC 6901 JSON Pointer (https://datatracker.ietf.org/doc/rfc6901/)
// resolution and replacement over parsed and Arena-constructed Value trees.
//
// A JSON Pointer is a sequence of '/' separated reference tokens. The empty
// pointer "" addresses the root value. Within a token "~1" escapes '/' and
// "~0" escapes '~'; the substitutions are performed in a single pass so
// that "~01" decodes to "~1" (not "/"). Every other use of '~' is an invalid
// escape. Array reference tokens must be canonical decimal indexes: digits
// only, with no leading zeroes except for the single token "0".

// GetPointer returns the value addressed by the RFC 6901 JSON Pointer ptr.
//
// The empty pointer "" returns v itself. The returned value is the same node
// that Value.Get reaches when the decoded reference tokens are passed as
// segment keys.
//
// A non-nil error is returned for:
//
//   - a pointer that is non-empty and does not start with '/';
//   - an invalid '~' escape in a reference token;
//   - an object key that does not exist;
//   - an array token that is not a canonical decimal index, or an index
//     outside the array bounds;
//   - a path that tries to descend through a scalar (string, number, bool
//     or null) value.
//
// The returned value is valid until Parse is called on the Parser that
// produced v, or until the Arena owning v is Reset.
func (v *Value) GetPointer(ptr string) (*Value, error) {
	if v == nil {
		return nil, fmt.Errorf("fastjson: cannot resolve JSON Pointer %q on nil Value", ptr)
	}
	tokens, err := parsePointerTokens(ptr)
	if err != nil {
		return nil, err
	}
	return pointerResolve(v, tokens, ptr)
}

// SetPointer replaces the value addressed by the RFC 6901 JSON Pointer ptr
// with value.
//
// The pointer must address an already existing location. Unlike Value.Set,
// SetPointer never creates missing object keys and never extends arrays:
// every reference token must resolve to an existing object key or array
// index, and the final token must name a present slot. All pointer parsing
// and path resolution happens before the single final assignment, so on
// failure the tree is left completely unchanged. On success the replacement
// is visible through Value.Get, Value.MarshalTo and Value.GetPointer.
//
// A nil value is treated as JSON null, matching Value.Set.
//
// The empty pointer "" addresses v itself and replaces the receiver's
// contents in place. It returns an error when v is one of the shared
// true/false/null singleton values returned for literal root values, since
// overwriting those would corrupt every parsed literal of the same type.
//
// The replacement value must remain unchanged for the lifetime of v, just
// as with Value.Set.
func (v *Value) SetPointer(ptr string, value *Value) error {
	if v == nil {
		return fmt.Errorf("fastjson: cannot set JSON Pointer %q on nil Value", ptr)
	}
	tokens, err := parsePointerTokens(ptr)
	if err != nil {
		return err
	}
	if value == nil {
		value = valueNull
	}
	if len(tokens) == 0 {
		return pointerReplaceRoot(v, value, ptr)
	}

	parent, err := pointerResolveParent(v, tokens, ptr)
	if err != nil {
		return err
	}
	return pointerReplaceSlot(parent, tokens[len(tokens)-1], value, ptr)
}

// Pointer is a parsed RFC 6901 JSON Pointer.
//
// Parse a pointer once with ParsePointer and reuse the resulting Pointer to
// resolve the same path against multiple values or repeatedly against one
// tree. A Pointer itself is immutable. Like Value trees, Pointer resolution
// is not safe for concurrent use against the same Value tree.
type Pointer struct {
	raw    string
	tokens []string
}

// ParsePointer parses ptr as an RFC 6901 JSON Pointer.
//
// The empty string is a valid pointer addressing the root value. The
// returned Pointer can be used with Pointer.Get and Pointer.Set.
func ParsePointer(ptr string) (Pointer, error) {
	tokens, err := parsePointerTokens(ptr)
	if err != nil {
		return Pointer{}, err
	}
	return Pointer{raw: ptr, tokens: tokens}, nil
}

// String returns the original pointer text the Pointer was parsed from.
func (p Pointer) String() string {
	return p.raw
}

// Get resolves p against v and returns the addressed value.
//
// It returns the same errors as Value.GetPointer.
func (p Pointer) Get(v *Value) (*Value, error) {
	if v == nil {
		return nil, fmt.Errorf("fastjson: cannot resolve JSON Pointer %q on nil Value", p.raw)
	}
	return pointerResolve(v, p.tokens, p.raw)
}

// Set replaces the existing value addressed by p in v with value.
//
// It has the same semantics and atomicity guarantees as Value.SetPointer.
func (p Pointer) Set(v *Value, value *Value) error {
	if v == nil {
		return fmt.Errorf("fastjson: cannot set JSON Pointer %q on nil Value", p.raw)
	}
	if value == nil {
		value = valueNull
	}
	if len(p.tokens) == 0 {
		return pointerReplaceRoot(v, value, p.raw)
	}
	parent, err := pointerResolveParent(v, p.tokens, p.raw)
	if err != nil {
		return err
	}
	return pointerReplaceSlot(parent, p.tokens[len(p.tokens)-1], value, p.raw)
}

// parsePointerTokens splits ptr into decoded reference tokens.
//
// The empty pointer yields a nil token slice and no error. A non-empty
// pointer must start with '/'. Escape decoding and validation is performed
// for every token up front, so a malformed escape is reported before any
// tree navigation takes place.
func parsePointerTokens(ptr string) ([]string, error) {
	if ptr == "" {
		return nil, nil
	}
	if ptr[0] != '/' {
		return nil, fmt.Errorf("fastjson: invalid JSON Pointer %q: pointer must be empty or begin with '/'", ptr)
	}

	tokens := make([]string, 0, strings.Count(ptr, "/"))
	segmentStart := 1
	for i := 1; i <= len(ptr); i++ {
		if i < len(ptr) && ptr[i] != '/' {
			continue
		}
		rawToken := ptr[segmentStart:i]
		token, err := decodePointerToken(rawToken)
		if err != nil {
			return nil, fmt.Errorf("fastjson: invalid JSON Pointer %q: %s", ptr, err.Error())
		}
		tokens = append(tokens, token)
		segmentStart = i + 1
	}
	return tokens, nil
}

// decodePointerToken decodes the '~0'/'~1' escapes in a single reference
// token and rejects any other tilde sequence.
func decodePointerToken(token string) (string, error) {
	if strings.IndexByte(token, '~') < 0 {
		// Fast path - the token contains no escape sequences.
		return token, nil
	}

	b := make([]byte, 0, len(token))
	for i := 0; i < len(token); i++ {
		if token[i] != '~' {
			b = append(b, token[i])
			continue
		}
		if i+1 >= len(token) {
			return "", fmt.Errorf("invalid escape '~' at end of reference token %q: '~' must be followed by '0' or '1'", token)
		}
		switch token[i+1] {
		case '0':
			// '~0' decodes to '~'.
			b = append(b, '~')
		case '1':
			// '~1' decodes to '/'.
			b = append(b, '/')
		default:
			return "", fmt.Errorf("invalid escape '~%c' in reference token %q: only '~0' (tilde) and '~1' (slash) are allowed", token[i+1], token)
		}
		i++ // consume the escape's second character.
	}
	return b2s(b), nil
}

// parsePointerArrayIndex validates an RFC 6901 array reference token and
// returns its index.
//
// The token must consist only of ASCII digits; a multi-digit token with a
// leading zero (such as "01") is rejected even though strconv.Atoi would
// accept it.
func parsePointerArrayIndex(token string) (int, error) {
	if len(token) == 0 {
		return -1, fmt.Errorf("array index must be a non-empty decimal integer")
	}
	for i := 0; i < len(token); i++ {
		if token[i] < '0' || token[i] > '9' {
			return -1, fmt.Errorf("array index %q is not a decimal integer", token)
		}
	}
	if len(token) > 1 && token[0] == '0' {
		return -1, fmt.Errorf("array index %q has a leading zero; RFC 6901 requires the canonical decimal representation", token)
	}
	idx, err := strconv.Atoi(token)
	if err != nil {
		return -1, fmt.Errorf("array index %q does not fit into an int: %s", token, err.Error())
	}
	return idx, nil
}

// pointerResolve walks all tokens from root and returns the addressed value.
func pointerResolve(root *Value, tokens []string, rawPtr string) (*Value, error) {
	cur := root
	for _, token := range tokens {
		next, err := pointerStep(cur, token, rawPtr)
		if err != nil {
			return nil, err
		}
		cur = next
	}
	return cur, nil
}

// pointerResolveParent walks every token except the last one and returns the
// container that holds the final slot to replace. tokens must be non-empty.
func pointerResolveParent(root *Value, tokens []string, rawPtr string) (*Value, error) {
	cur := root
	for _, token := range tokens[:len(tokens)-1] {
		next, err := pointerStep(cur, token, rawPtr)
		if err != nil {
			return nil, err
		}
		cur = next
	}
	return cur, nil
}

// pointerStep descends one decoded reference token from cur.
func pointerStep(cur *Value, token string, rawPtr string) (*Value, error) {
	if cur == nil {
		return nil, fmt.Errorf("fastjson: cannot resolve JSON Pointer %q: cannot descend through a nil value at token %q", rawPtr, token)
	}

	switch cur.t {
	case TypeObject:
		if _, v := objectFindPointerKey(&cur.o, token); v != nil {
			return v, nil
		}
		return nil, fmt.Errorf("fastjson: cannot resolve JSON Pointer %q: object key %q does not exist", rawPtr, token)
	case TypeArray:
		idx, err := parsePointerArrayIndex(token)
		if err != nil {
			return nil, fmt.Errorf("fastjson: cannot resolve JSON Pointer %q: %s", rawPtr, err.Error())
		}
		if idx >= len(cur.a) {
			return nil, fmt.Errorf("fastjson: cannot resolve JSON Pointer %q: array index %d is out of range (array length %d)", rawPtr, idx, len(cur.a))
		}
		return cur.a[idx], nil
	default:
		return nil, fmt.Errorf("fastjson: cannot resolve JSON Pointer %q: cannot descend into %s value at token %q", rawPtr, pointerTypeName(cur), token)
	}
}

// pointerReplaceSlot writes value into the existing final slot named by
// token in container. All validation is performed before the assignment.
func pointerReplaceSlot(container *Value, token string, value *Value, rawPtr string) error {
	switch container.t {
	case TypeObject:
		idx, _ := objectFindPointerKey(&container.o, token)
		if idx < 0 {
			return fmt.Errorf("fastjson: cannot set JSON Pointer %q: object key %q does not exist; SetPointer only replaces existing entries", rawPtr, token)
		}
		container.o.kvs[idx].v = value
		return nil
	case TypeArray:
		idx, err := parsePointerArrayIndex(token)
		if err != nil {
			return fmt.Errorf("fastjson: cannot set JSON Pointer %q: %s", rawPtr, err.Error())
		}
		if idx >= len(container.a) {
			return fmt.Errorf("fastjson: cannot set JSON Pointer %q: array index %d is out of range (array length %d); SetPointer only replaces existing items", rawPtr, idx, len(container.a))
		}
		container.a[idx] = value
		return nil
	default:
		return fmt.Errorf("fastjson: cannot set JSON Pointer %q: cannot replace token %q in %s value", rawPtr, token, pointerTypeName(container))
	}
}

// pointerReplaceRoot replaces the root Value v in place with value for the
// empty pointer. Shared literal singletons must not be overwritten.
func pointerReplaceRoot(v, value *Value, rawPtr string) error {
	switch v {
	case valueTrue, valueFalse, valueNull:
		return fmt.Errorf("fastjson: cannot set JSON Pointer %q: root is a shared %s literal and cannot be replaced in place", rawPtr, pointerTypeName(v))
	}
	*v = *value
	return nil
}

// objectFindPointerKey looks up key in o without touching the
// keysUnescaped cache. Its matching order mirrors Object.Get: raw keys are
// compared first (the fast path), then best-effort unescaped keys. Returned
// index is -1 when the key is absent.
func objectFindPointerKey(o *Object, key string) (int, *Value) {
	for i := range o.kvs {
		kv := &o.kvs[i]
		if kv.k == key {
			return i, kv.v
		}
	}
	for i := range o.kvs {
		kv := &o.kvs[i]
		if strings.IndexByte(kv.k, '\\') >= 0 && unescapeStringBestEffort(kv.k) == key {
			return i, kv.v
		}
	}
	return -1, nil
}

// pointerTypeName returns the user-visible type name for v without lazily
// unescaping a typeRawString value (which would mutate v).
func pointerTypeName(v *Value) string {
	if v == nil {
		return "nil"
	}
	switch v.t {
	case TypeObject:
		return "object"
	case TypeArray:
		return "array"
	case TypeString, typeRawString:
		return "string"
	case TypeNumber:
		return "number"
	case TypeTrue:
		return "true"
	case TypeFalse:
		return "false"
	case TypeNull:
		return "null"
	default:
		return fmt.Sprintf("unknown(%d)", int(v.t))
	}
}

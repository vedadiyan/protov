package compiler

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"unicode"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// optionFuncs are the functions with which templates write options as Go code.
var optionFuncs = template.FuncMap{
	"optionsType":  func(values ...map[string]any) string { return toGoType(mergeAll(values)) },
	"optionsValue": func(shape map[string]any, value map[string]any) string { return toGoValue(shape, value) },
	"rpcOptions":   rpcOptions,
}

// rpcOptions returns an option set with the options of all methods, from which
// their common type is made.
func rpcOptions(rpcs []*Rpc) map[string]any {
	values := make([]map[string]any, 0, len(rpcs))
	for _, rpc := range rpcs {
		values = append(values, rpc.Options)
	}
	return mergeAll(values)
}

// mergeAll merges several option sets.
func mergeAll(values []map[string]any) map[string]any {
	out := any(map[string]any{})
	for _, value := range values {
		out = mergeOptions(out, value)
	}
	return out.(map[string]any)
}

// mergeOptions returns a value whose type has room for a and b. Lists and maps are
// reduced to one item that has room for all of theirs. Single values are only
// examples of their type.
func mergeOptions(a any, b any) any {
	switch b := b.(type) {
	case map[string]any:
		{
			out := make(map[string]any)
			if a, ok := a.(map[string]any); ok {
				maps.Copy(out, a)
			}
			for key, value := range b {
				out[key] = mergeOptions(out[key], value)
			}
			return out
		}
	case []any:
		{
			var item any
			if a, ok := a.([]any); ok && len(a) != 0 {
				item = a[0]
			}
			for _, value := range b {
				item = mergeOptions(item, value)
			}
			return []any{item}
		}
	case map[any]any:
		{
			var itemKey, item any
			if a, ok := a.(map[any]any); ok {
				for key, value := range a {
					itemKey, item = key, value
				}
			}
			for key, value := range b {
				itemKey, item = key, mergeOptions(item, value)
			}
			return map[any]any{itemKey: item}
		}
	}
	return b
}

// toGoType returns the Go type for a merged value.
func toGoType(shape any) string {
	switch shape := shape.(type) {
	case map[string]any:
		{
			var out strings.Builder
			out.WriteString("struct {\n")
			for _, key := range slices.Sorted(maps.Keys(shape)) {
				fmt.Fprintf(&out, "%s %s\n", toOptionName(key), toGoType(shape[key]))
			}
			out.WriteString("}")
			return out.String()
		}
	case []any:
		{
			return "[]" + toGoType(shape[0])
		}
	case map[any]any:
		{
			for key, value := range shape {
				return fmt.Sprintf("map[%s]%s", toGoType(key), toGoType(value))
			}
		}
	case ByteString:
		{
			return "string"
		}
	case protoreflect.EnumNumber:
		{
			return "int32"
		}
	}
	return fmt.Sprintf("%T", shape)
}

// toGoValue returns Go code for a value. The shape gives the type of structs, lists
// and maps, so that fields which only other values have are zero.
func toGoValue(shape any, value any) string {
	var out strings.Builder
	switch value := value.(type) {
	case map[string]any:
		{
			fields := shape.(map[string]any)
			fmt.Fprintf(&out, "%s{\n", toGoType(shape))
			for _, key := range slices.Sorted(maps.Keys(value)) {
				fmt.Fprintf(&out, "%s: %s,\n", toOptionName(key), toGoValue(fields[key], value[key]))
			}
		}
	case []any:
		{
			fmt.Fprintf(&out, "%s{\n", toGoType(shape))
			for _, item := range value {
				fmt.Fprintf(&out, "%s,\n", toGoValue(shape.([]any)[0], item))
			}
		}
	case map[any]any:
		{
			fmt.Fprintf(&out, "%s{\n", toGoType(shape))
			for _, itemShape := range shape.(map[any]any) {
				items := make([]string, 0, len(value))
				for key, item := range value {
					items = append(items, fmt.Sprintf("%s: %s,\n", toGoValue(key, key), toGoValue(itemShape, item)))
				}
				// Go has no order for maps, but the generated code must not change.
				slices.Sort(items)
				for _, item := range items {
					out.WriteString(item)
				}
			}
		}
	case ByteString:
		{
			return fmt.Sprintf("string(%s)", string(value))
		}
	case string:
		{
			return strconv.Quote(value)
		}
	case float32:
		{
			return fmt.Sprintf("float32(%s)", toGoFloat(float64(value), 32))
		}
	case float64:
		{
			return toGoFloat(value, 64)
		}
	default:
		{
			return fmt.Sprintf("%#v", value)
		}
	}
	out.WriteString("}")
	return out.String()
}

// toGoFloat returns Go code for a number, which can be infinite or not a number.
func toGoFloat(value float64, bits int) string {
	switch {
	case math.IsInf(value, 1):
		{
			return "math.Inf(1)"
		}
	case math.IsInf(value, -1):
		{
			return "math.Inf(-1)"
		}
	case math.IsNaN(value):
		{
			return "math.NaN()"
		}
	}
	return strconv.FormatFloat(value, 'g', -1, bits)
}

// toOptionName returns the name of an option or a comment such as @pattern as a
// field in Go.
func toOptionName(s string) string {
	out := toGoName(strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return '_'
	}, s))
	if out == "" || !unicode.IsUpper([]rune(out)[0]) {
		return "X" + out
	}
	return out
}

package compiler

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// Param is a field of a request that comes from the address, as used by the
// templates.
type Param struct {
	// Func is the function of the package params of vRPC that copies the value.
	Func string
	// Name is the name in the address.
	Name string
	// Field is the name of the field in Go.
	Field string
	// Kind is the function of the package params of vRPC that reads the value.
	Kind string
	// Default is the default value as Go code, or empty if there is none.
	Default string
}

// Params returns the fields of the request that come from the address: the
// parameters of the pattern, and the names of the @query comments. It returns an
// error if there is no such field, or if its type has no form in an address.
func (rpc *Rpc) Params() ([]*Param, error) {
	pattern, _ := rpc.Options["@pattern"].(string)
	if strings.Contains(pattern, "?") {
		return nil, fmt.Errorf("@pattern %s: names of the query string belong in %s", pattern, queryComment)
	}
	names := getPathNames(pattern)

	out := make([]*Param, 0, len(names)+len(rpc.Queries))
	fields := make(map[protoreflect.FieldNumber]string)
	for i, name := range slices.Concat(names, rpc.Queries) {
		isQuery := i >= len(names)
		fd := findField(rpc.input, name)
		if fd == nil {
			return nil, fmt.Errorf("%s has no field %q for the address", rpc.input.Name(), name)
		}
		if other, ok := fields[fd.Number()]; ok {
			return nil, fmt.Errorf("the field %q is in the address twice, as %q and %q", fd.Name(), other, name)
		}
		fields[fd.Number()] = name

		param, err := getParam(fd, name, isQuery)
		if err != nil {
			return nil, fmt.Errorf("the field %q cannot be in the address: %w", name, err)
		}
		out = append(out, param)
	}
	return out, nil
}

// getQueries returns the names in the @query comments.
func getQueries(comments [][2]string) ([]string, error) {
	var out []string
	for _, comment := range comments {
		if comment[0] != queryComment {
			continue
		}
		for _, name := range strings.Fields(comment[1]) {
			if !protoreflect.Name(name).IsValid() {
				return nil, fmt.Errorf("%s %s: %q is not the name of a field", queryComment, comment[1], name)
			}
			if slices.Contains(out, name) {
				return nil, fmt.Errorf("%s %s: %q is used twice", queryComment, comment[1], name)
			}
			out = append(out, name)
		}
	}
	return out, nil
}

// getPathNames returns the names of the parameters of a pattern, which is split in
// the same way as by Vapor.
func getPathNames(pattern string) []string {
	path := strings.TrimSpace(pattern)
	if i := strings.IndexAny(path, " \t"); i != -1 {
		path = strings.TrimSpace(path[i:])
	}
	separator := "."
	if strings.Contains(path, "/") {
		separator = "/"
	}

	var out []string
	for segment := range strings.SplitSeq(path, separator) {
		if name, ok := strings.CutPrefix(segment, ":"); ok {
			out = append(out, name)
		}
	}
	return out
}

// findField returns the field with a name in the protobuf file or in JSON, or nil.
func findField(message protoreflect.MessageDescriptor, name string) protoreflect.FieldDescriptor {
	if fd := message.Fields().ByName(protoreflect.Name(name)); fd != nil {
		return fd
	}
	return message.Fields().ByJSONName(name)
}

// getParam returns how a field is read from the address.
func getParam(fd protoreflect.FieldDescriptor, name string, isQuery bool) (*Param, error) {
	kind, err := getParamKind(fd)
	if err != nil {
		return nil, err
	}

	out := &Param{Func: "Path", Name: name, Field: toFieldName(string(fd.Name())), Kind: kind}
	if isQuery {
		out.Func = "Query"
	}
	switch {
	case fd.IsList() && !isQuery:
		{
			return nil, errors.New("a path has no lists")
		}
	case fd.IsList():
		{
			out.Func = "List"
			return out, nil
		}
	case fd.HasOptionalKeyword() && !isBytes(fd):
		{
			out.Func = "Optional" + out.Func
		}
	}

	if fd.HasDefault() {
		if fd.Kind() == protoreflect.EnumKind {
			// The enum can be in a package that is not imported.
			out.Default = strconv.Itoa(int(fd.DefaultEnumValue().Number()))
		} else {
			out.Default = fmt.Sprintf("%s(%s)", getBaseType(fd), toDefault(fd))
		}
	}
	return out, nil
}

// getParamKind returns the function of the package params of vRPC that reads a
// value of a field.
func getParamKind(fd protoreflect.FieldDescriptor) (string, error) {
	if oneof := fd.ContainingOneof(); oneof != nil && !oneof.IsSynthetic() {
		return "", errors.New("it belongs to a oneof")
	}
	if fd.IsMap() {
		return "", errors.New("it is a map")
	}

	switch fd.Kind() {
	case protoreflect.StringKind:
		{
			return "String", nil
		}
	case protoreflect.BytesKind:
		{
			return "Bytes", nil
		}
	case protoreflect.BoolKind:
		{
			return "Bool", nil
		}
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind, protoreflect.Fixed32Kind:
		{
			return "Int32", nil
		}
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind, protoreflect.Fixed64Kind:
		{
			return "Int64", nil
		}
	case protoreflect.Uint32Kind:
		{
			return "Uint32", nil
		}
	case protoreflect.Uint64Kind:
		{
			return "Uint64", nil
		}
	case protoreflect.FloatKind:
		{
			return "Float32", nil
		}
	case protoreflect.DoubleKind:
		{
			return "Float64", nil
		}
	case protoreflect.EnumKind:
		{
			// The type of the enum in Go depends on this too.
			for i := range fd.Enum().Values().Len() {
				if fd.Enum().Values().Get(i).Number() < 0 {
					return "Int32", nil
				}
			}
			return "Uint32", nil
		}
	default:
		{
			return "", errors.New("it is a message")
		}
	}
}

// toDefault returns the default value of a field, which is not an enum, as Go code.
func toDefault(fd protoreflect.FieldDescriptor) string {
	switch fd.Kind() {
	case protoreflect.StringKind:
		{
			return strconv.Quote(fd.Default().String())
		}
	case protoreflect.BytesKind:
		{
			return fmt.Sprintf("%#v", fd.Default().Bytes())
		}
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		{
			return toGoFloat(fd.Default().Float(), 64)
		}
	default:
		{
			return fmt.Sprintf("%v", fd.Default().Interface())
		}
	}
}

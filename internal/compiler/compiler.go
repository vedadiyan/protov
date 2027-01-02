package compiler

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"fmt"
	"maps"
	"math"
	"os"
	"path"
	"reflect"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"unicode"

	"github.com/bufbuild/protocompile"
	"github.com/bufbuild/protocompile/linker"
	"github.com/bufbuild/protocompile/protoutil"
	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
)

var (
	//go:embed templates/decode.go.tmpl
	_decodeTemplate string
	//go:embed templates/decodemap.go.tmpl
	_decodeMapTemplate string
	//go:embed templates/decoderepeated.go.tmpl
	_decodeRepeatedTemplate string
	//go:embed templates/encode.go.tmpl
	_encodeTemplate string
	//go:embed templates/encodemap.go.tmpl
	_encodeMapTemplate string
	//go:embed templates/encoderepeated.go.tmpl
	_encodeRepeatedTemplate string
	//go:embed templates/enum.go.tmpl
	_enumTemplate string
	//go:embed templates/iszero.go.tmpl
	_isZeroTemplate string
	//go:embed templates/main.go.tmpl
	_mainTemplate string
	//go:embed templates/message.go.tmpl
	_messageTemplate string
	//go:embed templates/pluginmain.go.tmpl
	_pluginMainTemplate string
	//go:embed templates/vrpc.go.tmpl
	_serviceTemplate string
	//go:embed templates/service.imports.go.tmpl
	_serviceImportsTemplate string
)

type (
	// Field is a field of a message, as used by the templates.
	Field struct {
		// Name is the name in Go.
		Name string
		// Type is the type in Go.
		Type string
		// BaseType is the type of a single value in Go, without a pointer.
		BaseType string
		// KeyBaseType is the type of the keys of a map.
		KeyBaseType string
		// IndexBaseType is the type of the items of a list, or of the values of a
		// map, without a pointer.
		IndexBaseType string
		// Options holds the custom options.
		Options map[string]any
		// Optional is set if the field has the keyword optional. Its type is then a
		// pointer, except for bytes.
		Optional bool
		// MarshalledTag holds the struct tags.
		MarshalledTag string
		// Kind is the kind of the field. It is reflect.Array for lists and bytes.
		Kind reflect.Kind
		// Index is the kind of the items of a list, or of the values of a map. It is
		// reflect.Uint8 if the field itself is of type bytes.
		Index reflect.Kind
		// Key is the kind of the keys of a map.
		Key reflect.Kind
		// FieldNum is the number of the field.
		FieldNum int
		// Default is the default value as Go code.
		Default string
		// HasDefault is set if there is a default value. The field is then always
		// encoded, unless it is optional and nil.
		HasDefault bool
		// Size is the encoded length of an item of a list, or 0 if it depends on the
		// item.
		Size int
	}

	// Value is a single value: a field, an item of a list, or the key or the value of
	// an entry in a map.
	Value struct {
		// Name is the Go code that gives the value when it is encoded.
		Name string
		// Type is the type in Go, without a pointer.
		Type string
		// Kind is the kind of the value. It is reflect.Array for bytes.
		Kind reflect.Kind
		// WireType is the Go code that gives the wire type.
		WireType string
	}

	// EnumValue is a value of an enum.
	EnumValue struct {
		// Name is the name of the value.
		Name string
		// Number is the number of the value.
		Number int
	}

	// Enum is an enum, as used by the templates.
	Enum struct {
		// Name is the name in Go.
		Name string
		// Type is the underlying type in Go: int if there are negative numbers, and
		// uint otherwise.
		Type string
		// Values lists the values.
		Values []*EnumValue
		// Options holds the custom options.
		Options map[string]any
		// File is the file with the enum.
		File *File
	}

	// Message is a message, as used by the templates.
	Message struct {
		// Name is the name in Go.
		Name string
		// Fields lists the fields.
		Fields []*Field
		// Ignorables holds the names of nested messages that only describe the
		// entries of maps.
		Ignorables Ignorables
		// Options holds the custom options.
		Options map[string]any
		// Descriptor is the descriptor as JSON in base64.
		Descriptor string
		// TypeName is the full name of the message in protobuf.
		TypeName string
		// File is the file with the message.
		File *File
	}

	// Service is a service, as used by the templates.
	Service struct {
		// Name is the name of the service.
		Name string
		// GoName is the name in Go, which starts with an upper-case letter.
		GoName string
		// Options holds the custom options.
		Options map[string]any
		// Descriptor is the descriptor as JSON in base64.
		Descriptor string
		// Rpcs lists the methods.
		Rpcs []*Rpc
		// RpcOptions holds the names and the types of the custom options of all
		// methods.
		RpcOptions map[string]any
		// CodeGeneration lists the templates given by @generate comments.
		CodeGeneration []string
		// Explicit is set by the comment "@register explicit". The generated code then has
		// a function that registers the handlers, instead of doing it when the package is
		// initialized.
		Explicit bool
		// File is the file with the service.
		File *File
	}

	// Rpc is a method of a service, as used by the templates.
	Rpc struct {
		// Name is the name of the method.
		Name string
		// Options holds the custom options and the comments that start with an at
		// sign.
		Options map[string]any
		// Descriptor is not used yet.
		Descriptor string
		// Input is the type of the request in Go.
		Input string
		// Output is the type of the response in Go.
		Output string
		// ServiceName is the name of the service.
		ServiceName string
		// ClientStreaming is set if the client sends a stream.
		ClientStreaming bool
		// ServerStreaming is set if the server sends a stream.
		ServerStreaming bool
		// Errors lists the errors given by @error comments of the service and the
		// method.
		Errors []*RpcError
	}

	// Package is a generated package, as used by the main program of a module with
	// plugins.
	Package struct {
		// Alias is the name in the program, or an underscore if it has no services.
		Alias string
		// Path is the import path.
		Path string
		// Services lists the Go names of the services with methods.
		Services []string
	}

	// RpcError is an error of a method, as used by the templates.
	RpcError struct {
		// Pattern identifies the error.
		Pattern string
		// Status is the status of the response.
		Status int
	}

	// File is a protobuf file, as used by the templates.
	File struct {
		// Dir is the directory with the file.
		Dir string
		// PackageName is the name of the Go package.
		PackageName string
		// FilePath is the import path of the Go package.
		FilePath string
		// Source is the name of the file.
		Source string
		// Options holds the custom options.
		Options map[string]any
		// Messages lists the messages, including nested ones.
		Messages []*Message
		// Imports maps the import paths of other Go packages to a file of each.
		Imports map[string]*File
		// Services lists the services.
		Services []*Service
		// Enums lists the enums, including those in messages.
		Enums []*Enum
		// Comments maps the paths of declarations to the comments in front of them.
		Comments map[string]string
		// FileName is the name of the file without its extension, in lower case.
		FileName string
		// Externals maps the paths of all used protobuf files in other Go packages to
		// the files.
		Externals map[string]*File
	}

	// AST holds the files that were parsed.
	AST struct {
		// Files lists the files.
		Files []*File
	}
)

const (
	// modulePath is the path of the Go module of Protov.
	modulePath = "github.com/vedadiyan/protov"

	// PluginDirectory is the directory of the plugins, next to the program.
	PluginDirectory = "lib"

	// errorComment is the comment that sets the status of an error.
	errorComment = "@error"
	// registerComment is the comment that sets how handlers are registered.
	registerComment = "@register"
	// registerExplicit is the only value of registerComment.
	registerExplicit = "explicit"
)

// version is the version of a release. The build sets it.
var version string

// Version returns the version of Protov for the templates: the one of the release, or
// the one that Go knows.
func (file *File) Version() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Path == modulePath && info.Main.Version != "" {
		return info.Main.Version
	}
	return "(devel)"
}

// CompilePluginMain returns the main program of a module with plugins. It gets the name
// of the module, the names of the plugins and the generated packages.
func CompilePluginMain(name string, names []string, packages []*Package) ([]byte, error) {
	tmpl, err := template.New("PluginMain").Parse(_pluginMainTemplate)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	err = tmpl.ExecuteTemplate(&out, "PluginMain", struct {
		Directory string
		Name      string
		Names     []string
		Packages  []*Package
	}{PluginDirectory, name, names, packages})
	return out.Bytes(), err
}

// Compile returns the generated code of a file. It is not formatted, and can
// have unused imports.
func Compile(file *File) ([]byte, error) {
	allTemplates := []string{
		_decodeTemplate,
		_decodeMapTemplate,
		_decodeRepeatedTemplate,
		_encodeTemplate,
		_encodeMapTemplate,
		_encodeRepeatedTemplate,
		_enumTemplate,
		_isZeroTemplate,
		_mainTemplate,
		_messageTemplate,
		_serviceTemplate,
		_serviceImportsTemplate,
	}
	template := template.New("temp")
	templates, err := parseTemplates(template, allTemplates...)
	if err != nil {
		return nil, err
	}
	out := bytes.NewBuffer([]byte{})
	if err := templates.ExecuteTemplate(out, "Main", file); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Parse parses a protobuf file.
func Parse(file string) (*AST, error) {
	normalizedFile := strings.ReplaceAll(file, "\\", "/")
	dir := path.Dir(normalizedFile) + "/"

	var report report
	var symbols linker.Symbols

	resolver := NewResolver(dir)
	resolver.File = file

	compiler := protocompile.Compiler{
		SourceInfoMode: protocompile.SourceInfoExtraOptionLocations | protocompile.SourceInfoExtraComments,
		Resolver:       protocompile.WithStandardImports(resolver),
		Symbols:        &symbols,
		Reporter:       &report,
	}

	linkedFiles, err := compiler.Compile(context.TODO(), file)
	if err != nil {
		return nil, fmt.Errorf("compilation failed: %w", err)
	}

	ast := &AST{
		Files: make([]*File, len(linkedFiles)),
	}

	for i, linkedFile := range linkedFiles {
		fileAST, err := GetFile(dir, normalizedFile, linkedFile)
		if err != nil {
			return nil, fmt.Errorf("failed to process file %d: %w", i, err)
		}
		ast.Files[i] = fileAST
	}

	return ast, nil
}

// GetFile converts a file that was compiled.
func GetFile(dir string, filePath string, file linker.File) (*File, error) {
	out := &File{
		Options:   make(map[string]any),
		Imports:   make(map[string]*File),
		Externals: make(map[string]*File),
	}
	out.Dir = dir
	_, out.Source = path.Split(filePath)
	out.FileName = strings.ReplaceAll(strings.ToLower(out.Source), ".proto", "")
	protodesc := protodesc.ToFileDescriptorProto(file)
	out.Comments = GetComments(protodesc, file)

	if opts, ok := file.Options().(*descriptorpb.FileOptions); ok {
		out.FilePath, out.PackageName = splitGoPackage(opts.GetGoPackage())
		proto.RangeExtensions(opts, func(et protoreflect.ExtensionType, a any) bool {
			key := fmt.Sprintf("%s.%s",
				et.TypeDescriptor().Parent().FullName().Name(),
				et.TypeDescriptor().FullName().Name())
			out.Options[key] = out.getInnerOptions("", a)
			return true
		})
	}

	messages, err := out.GetMessages(file.Messages(), nil)
	if err != nil {
		return nil, fmt.Errorf("failed to get messages: %w", err)
	}
	out.Messages = messages

	services, err := out.GetServices(file.Services())
	if err != nil {
		return nil, fmt.Errorf("failed to get messages: %w", err)
	}
	out.Services = services

	enums, err := out.getAllEnums(file)
	if err != nil {
		return nil, fmt.Errorf("failed to get enums: %w", err)
	}
	out.Enums = enums

	return out, nil
}

// getExternalFile returns the messages and enums of a file that belongs to
// another Go package.
func (file *File) getExternalFile(fd protoreflect.FileDescriptor) (*File, error) {
	out := &File{
		Dir:       file.Dir,
		Options:   make(map[string]any),
		Imports:   make(map[string]*File),
		Externals: make(map[string]*File),
	}
	out.FilePath, out.PackageName = getGoPackage(fd)
	_, out.Source = path.Split(fd.Path())
	out.FileName = strings.ReplaceAll(strings.ToLower(out.Source), ".proto", "")

	messages, err := out.GetMessages(fd.Messages(), nil)
	if err != nil {
		return nil, fmt.Errorf("failed to get messages: %w", err)
	}
	out.Messages = messages

	enums, err := out.getAllEnums(fd)
	if err != nil {
		return nil, fmt.Errorf("failed to get enums: %w", err)
	}
	out.Enums = enums

	return out, nil
}

// addImport adds the Go package of a message or an enum to the imports, unless it
// is the package of the descriptor that refers to it.
func (file *File) addImport(from protoreflect.Descriptor, to protoreflect.Descriptor) error {
	if !isExternal(from, to) {
		return nil
	}
	parent := to.ParentFile()
	if _, ok := file.Externals[parent.Path()]; ok {
		return nil
	}

	external, err := file.getExternalFile(parent)
	if err != nil {
		return err
	}
	file.Externals[parent.Path()] = external
	if _, ok := file.Imports[external.FilePath]; !ok {
		file.Imports[external.FilePath] = external
	}
	return nil
}

// addFieldImports adds the Go packages of the type of a field to the imports.
func (file *File) addFieldImports(fd protoreflect.FieldDescriptor) error {
	switch {
	case fd.IsMap():
		{
			return file.addFieldImports(fd.MapValue())
		}
	case fd.Message() != nil:
		{
			return file.addImport(fd, fd.Message())
		}
	case fd.Enum() != nil:
		{
			return file.addImport(fd, fd.Enum())
		}
	}
	return nil
}

// GetMessages converts messages and the messages in them, except for the ones
// in ignoreList.
func (file *File) GetMessages(md protoreflect.MessageDescriptors, ignoreList Ignorables) ([]*Message, error) {
	l := md.Len()
	if l == 0 {
		return nil, nil
	}

	out := make([]*Message, 0, l)

	for i := 0; i < l; i++ {
		messageDescriptor := md.Get(i)
		name := messageDescriptor.Name()

		if ignoreList.Contains(string(name)) {
			continue
		}

		message, err := file.GetMessage(messageDescriptor)
		if err != nil {
			return nil, fmt.Errorf("failed to get message %s: %w", name, err)
		}

		protoDescriptor := protoutil.ProtoFromMessageDescriptor(messageDescriptor)
		jsonData, err := protojson.Marshal(protoDescriptor)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal descriptor for %s: %w", name, err)
		}
		message.Descriptor = base64.StdEncoding.EncodeToString(jsonData)

		out = append(out, message)

		if nestedMsgLen := messageDescriptor.Messages().Len(); nestedMsgLen != 0 {
			nestedMessages, err := file.GetMessages(messageDescriptor.Messages(), message.Ignorables)
			if err != nil {
				return nil, fmt.Errorf("failed to get nested messages in %s: %w", name, err)
			}
			out = append(out, nestedMessages...)
		}
	}

	return out, nil
}

// GetMessage converts a message.
func (file *File) GetMessage(message protoreflect.MessageDescriptor) (*Message, error) {
	name := message.Name()
	fullName := message.FullName()

	fields := message.Fields()

	l := fields.Len()

	out := &Message{
		Name:       string(name),
		TypeName:   string(fullName),
		Fields:     make([]*Field, 0, l),
		Ignorables: NewIgnorables(),
		Options:    make(map[string]any),
		File:       file,
	}

	if opts, ok := message.Options().(*descriptorpb.MessageOptions); ok {
		proto.RangeExtensions(opts, func(et protoreflect.ExtensionType, a any) bool {
			key := fmt.Sprintf("%s.%s",
				et.TypeDescriptor().Parent().FullName().Name(),
				et.TypeDescriptor().FullName().Name())
			key = toGoName(key)
			out.Options[key] = file.getInnerOptions("", a)
			return true
		})
	}

	if l == 0 {
		return out, nil
	}

	for i := 0; i < l; i++ {
		fieldDescriptor := fields.Get(i)

		field, err := file.GetField(fieldDescriptor)
		if err != nil {
			return nil, fmt.Errorf("failed to get field %s: %w", fieldDescriptor.Name(), err)
		}
		out.Fields = append(out.Fields, field)

		if ok, value := canBeIgnored(fieldDescriptor); ok {
			out.Ignorables.Add(value)
		}
	}

	return out, nil
}

// GetField converts a field.
func (file *File) GetField(fd protoreflect.FieldDescriptor) (*Field, error) {
	fieldType := getKind(fd)

	out := &Field{
		Name:          toFieldName(string(fd.Name())),
		Type:          fieldType,
		BaseType:      getBaseType(fd),
		FieldNum:      int(fd.Number()),
		Options:       make(map[string]any),
		Optional:      fd.HasOptionalKeyword(),
		MarshalledTag: marshalTags(fd),
		HasDefault:    fd.HasDefault(),
	}

	if fd.HasDefault() {
		switch fd.Kind() {
		case protoreflect.StringKind:
			{
				out.Default = strconv.Quote(fd.Default().String())
			}
		case protoreflect.BytesKind:
			{
				out.Default = fmt.Sprintf("%#v", fd.Default().Bytes())
			}
		case protoreflect.EnumKind:
			{
				out.Default = fmt.Sprintf("%s_%s", out.BaseType, fd.DefaultEnumValue().Name())
			}
		case protoreflect.FloatKind, protoreflect.DoubleKind:
			{
				f := fd.Default().Float()
				switch {
				case math.IsInf(f, 1):
					out.Default = "math.Inf(1)"
				case math.IsInf(f, -1):
					out.Default = "math.Inf(-1)"
				case math.IsNaN(f):
					out.Default = "math.NaN()"
				default:
					out.Default = fmt.Sprintf("%v", f)
				}
			}
		default:
			{
				out.Default = fmt.Sprintf("%v", fd.Default().Interface())
			}
		}

	}

	if err := file.addFieldImports(fd); err != nil {
		return nil, err
	}

	if opts, ok := fd.Options().(*descriptorpb.FieldOptions); ok {
		proto.RangeExtensions(opts, func(et protoreflect.ExtensionType, a any) bool {
			key := fmt.Sprintf("%s.%s",
				et.TypeDescriptor().Parent().FullName().Name(),
				et.TypeDescriptor().FullName().Name())
			out.Options[key] = a
			return true
		})
	}

	switch {
	case fd.IsMap():
		{
			out.Kind = reflect.Map
			out.Key = getReflectedKind(fd.MapKey().Kind())
			out.Index = getReflectedKind(fd.MapValue().Kind())
			out.KeyBaseType = getBaseType(fd.MapKey())
			out.IndexBaseType = getBaseType(fd.MapValue())
		}
	case fd.IsList():
		{
			out.Kind = reflect.Array
			out.Index = getReflectedKind(fd.Kind())
			out.IndexBaseType = getBaseType(fd)
			out.Size = getSize(fd.Kind())
		}
	case isBytes(fd):
		{
			out.Kind = reflect.Array
			out.Index = reflect.Uint8
		}
	default:
		{
			out.Kind = getReflectedKind(fd.Kind())
		}
	}

	return out, nil
}

// Value returns the value of a field that is neither a list nor a map.
func (f *Field) Value() Value {
	out := Value{Name: "x." + f.Name, Type: f.BaseType, Kind: f.Kind, WireType: "field.Tags.Protobuf.WireType"}
	if f.Optional && f.Kind != reflect.Array && f.Kind != reflect.Struct {
		out.Name = "*" + out.Name
	}
	return out
}

// Item returns the items of a list.
func (f *Field) Item() Value {
	return Value{Name: "value", Type: f.BaseType, Kind: f.Index, WireType: "field.Tags.Protobuf.WireType"}
}

// MapKey returns the keys of a map.
func (f *Field) MapKey() Value {
	return Value{Name: "key", Type: f.KeyBaseType, Kind: f.Key, WireType: "field.Tags.MapKey"}
}

// MapValue returns the values of a map.
func (f *Field) MapValue() Value {
	return Value{Name: "value", Type: f.IndexBaseType, Kind: f.Index, WireType: "field.Tags.MapValue"}
}

// getAllEnums returns the enums of a file, including those that are declared in
// messages.
func (file *File) getAllEnums(fd protoreflect.FileDescriptor) ([]*Enum, error) {
	out, err := file.GetEnums(fd.Enums())
	if err != nil {
		return nil, err
	}
	nested, err := file.getNestedEnums(fd.Messages())
	if err != nil {
		return nil, err
	}
	return append(out, nested...), nil
}

// getNestedEnums returns the enums that are declared in messages.
func (file *File) getNestedEnums(md protoreflect.MessageDescriptors) ([]*Enum, error) {
	var out []*Enum
	for i := range md.Len() {
		enums, err := file.GetEnums(md.Get(i).Enums())
		if err != nil {
			return nil, err
		}
		nested, err := file.getNestedEnums(md.Get(i).Messages())
		if err != nil {
			return nil, err
		}
		out = append(append(out, enums...), nested...)
	}
	return out, nil
}

// GetEnums converts enums.
func (file *File) GetEnums(md protoreflect.EnumDescriptors) ([]*Enum, error) {
	l := md.Len()
	if l == 0 {
		return nil, nil
	}

	out := make([]*Enum, 0, l)

	for i := 0; i < l; i++ {
		enumDescriptor := md.Get(i)
		enum, err := file.getEnum(enumDescriptor)
		if err != nil {
			return nil, fmt.Errorf("failed to get enum %s: %w", enumDescriptor.Name(), err)
		}
		out = append(out, enum)
	}

	return out, nil
}

// getEnum converts an enum. It returns nil if the enum has no values.
func (file *File) getEnum(enum protoreflect.EnumDescriptor) (*Enum, error) {
	name := enum.Name()
	ed := enum.Values()
	l := ed.Len()
	if l == 0 {
		return nil, nil
	}

	out := &Enum{
		Name:    string(name),
		Type:    "uint",
		Values:  make([]*EnumValue, 0, l),
		Options: make(map[string]any),
		File:    file,
	}

	if opts, ok := enum.Options().(*descriptorpb.EnumOptions); ok {
		proto.RangeExtensions(opts, func(et protoreflect.ExtensionType, a any) bool {
			key := fmt.Sprintf("%s.%s",
				et.TypeDescriptor().Parent().FullName().Name(),
				et.TypeDescriptor().FullName().Name())
			out.Options[key] = file.getInnerOptions("", a)
			return true
		})
	}

	for i := 0; i < l; i++ {
		evd := ed.Get(i)
		if evd.Number() < 0 {
			out.Type = "int"
		}
		out.Values = append(out.Values, &EnumValue{
			Name:   string(evd.Name()),
			Number: int(evd.Number()),
		})
	}

	return out, nil
}

// GetServices converts services.
func (file *File) GetServices(md protoreflect.ServiceDescriptors) ([]*Service, error) {
	l := md.Len()
	if l == 0 {
		return nil, nil
	}

	out := make([]*Service, 0, l)

	for i := 0; i < l; i++ {
		serviceDescriptor := md.Get(i)
		name := serviceDescriptor.Name()

		service, err := file.GetService(i, serviceDescriptor)
		if err != nil {
			return nil, fmt.Errorf("failed to get message %s: %w", name, err)
		}

		// Encode descriptor as base64 JSON
		protoDescriptor := protoutil.ProtoFromServiceDescriptor(serviceDescriptor)
		jsonData, err := protojson.Marshal(protoDescriptor)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal descriptor for %s: %w", name, err)
		}
		service.Descriptor = base64.StdEncoding.EncodeToString(jsonData)

		out = append(out, service)
	}

	return out, nil
}

// GetService converts a service. The index of the service leads to its
// comments.
func (file *File) GetService(serviceIndex int, service protoreflect.ServiceDescriptor) (*Service, error) {
	methods := service.Methods()

	codeGeneration := make([]string, 0)
	var serviceErrors []*RpcError
	var explicit bool
	if value, ok := file.Comments[fmt.Sprintf(".service[%d]", serviceIndex)]; ok {
		comments := ExpandComments(value)
		for _, comment := range comments {
			switch comment[0] {
			case "@generate":
				{
					codeGeneration = append(codeGeneration, comment[1])
				}
			case registerComment:
				{
					if comment[1] != registerExplicit {
						return nil, fmt.Errorf("%s %s: expected %s", registerComment, comment[1], registerExplicit)
					}
					explicit = true
				}
			}
		}

		var err error
		if serviceErrors, err = getRpcErrors(comments); err != nil {
			return nil, err
		}
	}

	l := methods.Len()

	out := &Service{
		Name:           string(service.Name()),
		GoName:         toGoName(string(service.Name())),
		Rpcs:           make([]*Rpc, 0, l),
		Options:        make(map[string]any),
		CodeGeneration: codeGeneration,
		Explicit:       explicit,
		File:           file,
	}

	if opts, ok := service.Options().(*descriptorpb.ServiceOptions); ok {
		proto.RangeExtensions(opts, func(et protoreflect.ExtensionType, a any) bool {
			key := fmt.Sprintf("%s.%s",
				et.TypeDescriptor().Parent().FullName().Name(),
				et.TypeDescriptor().FullName().Name())
			key = toGoName(key)
			if v, ok := a.(*dynamicpb.Message); ok {
				data := make(map[string]any)
				v.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
					data[toGoName(string(fd.Name()))] = file.getInnerOptions("", v.Interface())
					return true
				})
				out.Options[key] = data
				return true
			}
			out.Options[key] = a
			return true
		})
	}

	if l == 0 {
		return out, nil
	}

	for i := range l {
		methodDescriptor := methods.Get(i)

		rpc, err := file.GetRpc(serviceIndex, i, fmt.Sprintf(".service[%d].method[%d].options", serviceIndex, i), string(service.Name()), methodDescriptor)
		if err != nil {
			return nil, fmt.Errorf("failed to get field %s: %w", methodDescriptor.Name(), err)
		}
		rpc.Errors = mergeRpcErrors(serviceErrors, rpc.Errors)
		out.Rpcs = append(out.Rpcs, rpc)
	}

	out.RpcOptions = make(map[string]any)
	for _, rpc := range out.Rpcs {
		ConcatOptions(out.RpcOptions, rpc.Options)
		tmpMap := make(map[string]any)
		ConcatOptionValues(tmpMap, rpc.Options)
		rpc.Options = tmpMap
	}

	return out, nil
}

// GetRpc converts a method. The indexes and the path lead to its comments.
func (file *File) GetRpc(serviceIndex int, rpcIndex int, path string, serviceName string, fd protoreflect.MethodDescriptor) (*Rpc, error) {
	if err := file.addImport(fd, fd.Input()); err != nil {
		return nil, err
	}
	if err := file.addImport(fd, fd.Output()); err != nil {
		return nil, err
	}

	out := &Rpc{
		Name:            string(fd.Name()),
		Input:           getTypeName(fd, fd.Input()),
		Output:          getTypeName(fd, fd.Output()),
		ServiceName:     serviceName,
		ClientStreaming: fd.IsStreamingClient(),
		ServerStreaming: fd.IsStreamingServer(),
	}

	options := make(map[string]any)
	if value, ok := file.Comments[fmt.Sprintf(".service[%d].method[%d]", serviceIndex, rpcIndex)]; ok {
		comments := ExpandComments(value)
		for _, comment := range comments {
			if comment[0] != errorComment {
				options[comment[0]] = comment[1]
			}
		}

		var err error
		if out.Errors, err = getRpcErrors(comments); err != nil {
			return nil, err
		}
	}

	out.Options = options

	if opts, ok := fd.Options().(*descriptorpb.MethodOptions); ok {
		proto.RangeExtensions(opts, func(et protoreflect.ExtensionType, a any) bool {
			fieldDescriptor := protodesc.ToFieldDescriptorProto(et.TypeDescriptor().Descriptor())
			n1 := -1
			if fieldDescriptor.Number != nil {
				n1 = int(*fieldDescriptor.Number)
			}
			key := fmt.Sprintf("%s.%s",
				et.TypeDescriptor().Parent().FullName().Name(),
				et.TypeDescriptor().FullName().Name())
			key = toGoName(key)
			out.Options[key] = file.getInnerOptions(fmt.Sprintf("%s.%d", path, n1), a)
			return true
		})
	}

	return out, nil
}

// Helper functions

// getRpcErrors returns the errors in the @error comments, each of which consists
// of a pattern and a status.
func getRpcErrors(comments [][2]string) ([]*RpcError, error) {
	var out []*RpcError
	for _, comment := range comments {
		if comment[0] != errorComment {
			continue
		}

		segments := strings.Fields(comment[1])
		if len(segments) != 2 {
			return nil, fmt.Errorf("%s %s: expected a pattern and a status, such as not_found 404", errorComment, comment[1])
		}
		status, err := strconv.Atoi(segments[1])
		if err != nil || status < 400 || status > 599 {
			return nil, fmt.Errorf("%s %s: the status must be from 400 to 599", errorComment, comment[1])
		}
		if hasRpcError(out, segments[0]) {
			return nil, fmt.Errorf("%s %s: the pattern is used twice", errorComment, comment[1])
		}
		out = append(out, &RpcError{Pattern: segments[0], Status: status})
	}
	return out, nil
}

// mergeRpcErrors returns the errors of a method, followed by those of its
// service that the method does not replace.
func mergeRpcErrors(serviceErrors []*RpcError, rpcErrors []*RpcError) []*RpcError {
	out := rpcErrors
	for _, value := range serviceErrors {
		if !hasRpcError(rpcErrors, value.Pattern) {
			out = append(out, value)
		}
	}
	return out
}

// hasRpcError returns whether there is an error with the given pattern.
func hasRpcError(errors []*RpcError, pattern string) bool {
	return slices.ContainsFunc(errors, func(value *RpcError) bool {
		return value.Pattern == pattern
	})
}

// ConcatOptions adds the options in src to dest, with the names of their types
// in place of the values.
func ConcatOptions(dest map[string]any, src map[string]any) {
	for key, value := range src {
		if value, ok := value.(map[string]any); ok {
			v := make(map[string]any)
			dest[key] = v
			ConcatOptions(v, value)
			continue
		}
		if value, ok := value.([]any); ok {
			v := make(map[string]any)
			dest[key] = []any{v}
			for _, val := range value {
				if value, ok := val.(map[string]any); ok {
					ConcatOptions(v, value)
					continue
				}
			}
			continue
		}
		dest[key] = fmt.Sprintf("%T", value)
	}
}

// ConcatOptionValues adds the options in src to dest. Items of a list that lack
// an option of another item get its zero value.
func ConcatOptionValues(dest map[string]any, src map[string]any) {
	for key, value := range src {
		if value, ok := value.(map[string]any); ok {
			v := make(map[string]any)
			dest[key] = v
			ConcatOptionValues(v, value)
			continue
		}
		if value, ok := value.([]any); ok {
			allKeys := make(map[string]any)
			for _, val := range value {
				if value, ok := val.(map[string]any); ok {
					v := make(map[string]any)
					ConcatOptionValues(v, value)
					maps.Copy(allKeys, v)
					continue
				}
			}
			for _, val := range value {
				if value, ok := val.(map[string]any); ok {
					for k, val := range allKeys {
						if _, ok := value[k]; !ok {
							value[k] = reflect.Zero(reflect.TypeOf(val)).Interface()
						}
					}
				}
			}
		}
		dest[key] = value
	}
}

// getInnerOptions converts the value of an option. With an @embed comment, the
// value is a path and is replaced by the content of the file.
func (file *File) getInnerOptions(optionPath string, v any) any {
	if v, ok := v.(*dynamicpb.Message); ok {
		out := make(map[string]any)
		v.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
			fieldDescriptor := protodesc.ToFieldDescriptorProto(fd)
			n := -1
			if fieldDescriptor.Number != nil {
				n = int(*fieldDescriptor.Number)
			}
			out[toGoName(string(fd.Name()))] = file.getInnerOptions(fmt.Sprintf("%s.%d", optionPath, n), v.Interface())
			return true
		})
		return out
	}
	if list, ok := v.(protoreflect.List); ok {
		out := make([]any, list.Len())
		for i := 0; i < list.Len(); i++ {
			out[i] = file.getInnerOptions(fmt.Sprintf("%s.%d", optionPath, i), list.Get(i).Interface())
		}
		return out
	}
	if value, ok := file.Comments[optionPath]; ok {
		comments := ExpandComments(value)
		for _, comment := range comments {
			switch comment[0] {
			case "@embed":
				{
					data, err := os.ReadFile(path.Join(file.Dir, v.(string)))
					if err != nil {
						panic(err)
					}

					return ByteString(StringToGoByteArray(string(data)))
				}
			}
		}
	}
	return v
}

// canBeIgnored returns whether a field is a map, and the name of the message
// that describes its entries.
func canBeIgnored(fd protoreflect.FieldDescriptor) (bool, string) {
	if fd.IsMap() {
		return true, string(fd.Message().Name())
	}
	return false, ""
}

// isBytes returns whether the values of a field are of type bytes.
func isBytes(fd protoreflect.FieldDescriptor) bool {
	return fd.Kind() == protoreflect.BytesKind
}

// splitGoPackage returns the import path and the name of a Go package from the
// go_package option, in which a semicolon can be in front of the name.
func splitGoPackage(goPackage string) (string, string) {
	importPath, name, ok := strings.Cut(goPackage, ";")
	if !ok {
		_, name = path.Split(importPath)
	}
	name = strings.Map(func(r rune) rune {
		if r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return '_'
	}, name)
	return importPath, name
}

// getGoPackage returns the import path and the name of the Go package of a file.
func getGoPackage(fd protoreflect.FileDescriptor) (string, string) {
	if opts, ok := fd.Options().(*descriptorpb.FileOptions); ok {
		return splitGoPackage(opts.GetGoPackage())
	}
	return "", ""
}

// isExternal returns whether to is in another Go package than from.
func isExternal(from protoreflect.Descriptor, to protoreflect.Descriptor) bool {
	fromPath, _ := getGoPackage(from.ParentFile())
	toPath, _ := getGoPackage(to.ParentFile())
	return fromPath != toPath
}

// getTypeName returns the name of a message or an enum in Go, as used in the
// package of from.
func getTypeName(from protoreflect.Descriptor, to protoreflect.Descriptor) string {
	if !isExternal(from, to) {
		return string(to.Name())
	}
	_, name := getGoPackage(to.ParentFile())
	return fmt.Sprintf("%s.%s", name, to.Name())
}

// getKind returns the Go type of a field.
func getKind(fd protoreflect.FieldDescriptor) string {
	if fd.IsMap() {
		return fmt.Sprintf("map[%s]%s", getKind(fd.MapKey()), getKind(fd.MapValue()))
	}

	baseType := getBaseType(fd)
	switch {
	case fd.IsList():
		{
			return "[]" + baseType
		}
	case fd.Kind() == protoreflect.BytesKind || fd.Kind() == protoreflect.GroupKind:
		{
			return baseType
		}
	case fd.HasOptionalKeyword() || fd.Kind() == protoreflect.MessageKind:
		{
			return "*" + baseType
		}
	}
	return baseType
}

// getBaseType returns the Go type of a single value of a field, without a pointer
// in front of it.
func getBaseType(fd protoreflect.FieldDescriptor) string {
	switch fd.Kind() {
	case protoreflect.BoolKind:
		{
			return "bool"
		}
	case protoreflect.EnumKind:
		{
			return getTypeName(fd, fd.Enum())
		}
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind, protoreflect.Fixed32Kind:
		{
			return "int"
		}
	case protoreflect.Uint32Kind:
		{
			return "uint"
		}
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind, protoreflect.Fixed64Kind:
		{
			return "int64"
		}
	case protoreflect.Uint64Kind:
		{
			return "uint64"
		}
	case protoreflect.FloatKind:
		{
			return "float32"
		}
	case protoreflect.DoubleKind:
		{
			return "float64"
		}
	case protoreflect.StringKind:
		{
			return "string"
		}
	case protoreflect.BytesKind:
		{
			return "[]byte"
		}
	case protoreflect.MessageKind:
		{
			return getTypeName(fd, fd.Message())
		}
	default:
		{
			return "interface{}"
		}
	}
}

// getSize returns the encoded length of a value of kind k, or 0 if it depends on
// the value.
func getSize(k protoreflect.Kind) int {
	switch k {
	case protoreflect.BoolKind:
		{
			return 1
		}
	case protoreflect.Fixed32Kind, protoreflect.Sfixed32Kind, protoreflect.FloatKind:
		{
			return 4
		}
	case protoreflect.Fixed64Kind, protoreflect.Sfixed64Kind, protoreflect.DoubleKind:
		{
			return 8
		}
	}
	return 0
}

// getReflectedKind returns the kind of the Go type for a protobuf type.
func getReflectedKind(k protoreflect.Kind) reflect.Kind {
	switch k {
	case protoreflect.BoolKind:
		return reflect.Bool
	case protoreflect.EnumKind, protoreflect.Int32Kind, protoreflect.Sint32Kind,
		protoreflect.Sfixed32Kind, protoreflect.Fixed32Kind:
		return reflect.Int
	case protoreflect.Uint32Kind:
		return reflect.Uint
	case protoreflect.Int64Kind, protoreflect.Sint64Kind,
		protoreflect.Sfixed64Kind, protoreflect.Fixed64Kind:
		return reflect.Int64
	case protoreflect.Uint64Kind:
		return reflect.Uint64
	case protoreflect.FloatKind:
		return reflect.Float32
	case protoreflect.DoubleKind:
		return reflect.Float64
	case protoreflect.StringKind:
		return reflect.String
	case protoreflect.BytesKind:
		return reflect.Array
	case protoreflect.MessageKind:
		return reflect.Struct
	default:
		return reflect.Invalid
	}
}

// toGoName returns a name with an upper-case letter in place of every
// underscore or dot.
func toGoName(s string) string {
	if s == "" {
		return ""
	}

	segments := strings.FieldsFunc(s, func(r rune) bool {
		return r == '_' || r == '.'
	})
	for i, segment := range segments {
		if segment == "" {
			continue
		}
		runes := []rune(segment)
		runes[0] = unicode.ToUpper(runes[0])
		segments[i] = string(runes)
	}
	return strings.Join(segments, "")
}

// toFieldName returns the name of a field in Go. Names of generated methods get an
// underscore at the end.
func toFieldName(s string) string {
	name := toGoName(s)
	switch name {
	case "Encode", "Decode", "Init", "Type", "IsZero":
		{
			return name + "_"
		}
	}
	return name
}

// StringToGoByteArray returns Go code for a slice with the bytes of str.
func StringToGoByteArray(str string) string {
	buffer := bytes.NewBufferString("[]byte {")
	line := bytes.NewBufferString("")
	for i := 0; i < len(str); i++ {
		if i != 0 && i%16 == 0 {
			buffer.WriteString("\r\n")
			buffer.WriteString("\t")
			buffer.Write(line.Bytes())
			line.Reset()
		}
		line.WriteString(fmt.Sprintf("0x%02x, ", str[i]))
	}
	buffer.WriteString("\r\n")
	buffer.WriteString("\t")
	buffer.Write(line.Bytes())
	buffer.WriteString("\r\n")
	buffer.WriteString("}")
	return buffer.String()
}

// parseTemplates adds templates to t, or to a new template if t is nil.
func parseTemplates(t *template.Template, templates ...string) (*template.Template, error) {
	if len(templates) == 0 {
		return nil, fmt.Errorf("template: no files named in call to ParseFiles")
	}
	for _, i := range templates {
		name := uuid.New().String()
		var tmpl *template.Template
		if t == nil {
			t = template.New(name)
		}
		tmpl = t.New(name)

		_, err := tmpl.Parse(i)
		if err != nil {
			return nil, err
		}
	}
	return t, nil
}

// ExpandComments returns the names and values in the lines of a comment that
// start with an at sign.
func ExpandComments(comment string) [][2]string {
	lines := strings.FieldsFunc(comment, func(r rune) bool {
		return r == '\r' || r == '\n'
	})

	out := make([][2]string, 0)

	for _, line := range lines {
		str := Trim(line)
		segments := strings.Split(str, " ")
		if len(segments) <= 1 {
			continue
		}
		if strings.HasPrefix(segments[0], "@") {
			out = append(out, [2]string{segments[0], strings.TrimRight(strings.TrimLeft(strings.Join(segments[1:], " "), " "), " ")})
		}
	}
	return out
}

// Trim removes spaces around str.
func Trim(str string) string {
	out := strings.TrimRightFunc(str, func(r rune) bool {
		return r == ' ' || r == '\r'
	})
	out = strings.TrimLeft(out, " ")

	return out
}

// GetComments returns the comments in front of the declarations of a file, by
// the path of the declaration.
func GetComments(protodesc *descriptorpb.FileDescriptorProto, file linker.File) map[string]string {
	out := make(map[string]string)
	for _, i := range protodesc.SourceCodeInfo.Location {
		if i.LeadingComments != nil {
			path := file.SourceLocations().ByPath(i.Path).Path.String()
			value := strings.TrimRight(*i.LeadingComments, "\r\n")
			value = strings.TrimRight(value, " ")
			value = strings.TrimLeft(value, " ")
			out[path] = value
		}
	}
	return out
}

package compiler

import (
	"bytes"
	"fmt"
	"go/format"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// generate returns the generated code of a protobuf file.
func generate(t *testing.T, file string) (*File, string) {
	t.Helper()
	return generateWith(t, file, "")
}

// generateWith returns the generated code of a protobuf file.
func generateWith(t *testing.T, file string, rpc RPC) (*File, string) {
	t.Helper()
	ast, err := Parse(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(ast.Files) != 1 {
		t.Fatalf("got %d files, want 1", len(ast.Files))
	}
	ast.Files[0].RPC = rpc
	code, err := Compile(ast.Files[0])
	if err != nil {
		t.Fatal(err)
	}
	formatted, err := format.Source(code)
	if err != nil {
		t.Fatalf("generated code is invalid: %v\n%s", err, code)
	}
	return ast.Files[0], string(formatted)
}

// write creates a file in a new directory and returns its path.
func write(t *testing.T, name string, content string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(file, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestCompile(t *testing.T) {
	file, code := generate(t, "./proto_test.proto")
	if file.PackageName != "compiler" || len(file.Services) != 1 {
		t.Fatalf("got package %q and %d services", file.PackageName, len(file.Services))
	}
	for _, want := range []string{
		`x.Name = []byte([]byte{0x6f, 0x6b})`,
		`x.X = float64(math.Inf(1))`,
		`x.Status = Status(Status_STATUS_FAIL)`,
		`vrpc.RegisterHandler[MessageName, MessageName]("TestService.TestRPC", "/Test/:name", vrpc.WithMethod("GET"), vrpc.WithSuccessCode(200), vrpc.WithParams(`,
		`params.Path(values, "name", &in.Name, params.Bytes, []byte([]byte{0x6f, 0x6b})),`,
	} {
		if !strings.Contains(code, want) {
			t.Errorf("generated code does not contain %s\n%s", want, code)
		}
	}
}

func TestCompileFieldTypes(t *testing.T) {
	types := map[string]string{
		"bool": "bool", "int32": "int", "sint32": "int", "uint32": "uint", "int64": "int64", "sint64": "int64",
		"uint64": "uint64", "fixed32": "int", "fixed64": "int64", "sfixed32": "int", "sfixed64": "int64",
		"float": "float32", "double": "float64", "string": "string", "bytes": "[]byte", "Status": "Status", "Item": "Item",
	}
	forms := []struct {
		name  string
		proto string
		want  func(string) string
	}{
		{"single", "%s", func(s string) string {
			if s == "Item" {
				return "*Item"
			}
			return s
		}},
		{"optional", "optional %s", func(s string) string {
			if s == "[]byte" {
				return s
			}
			return "*" + s
		}},
		{"repeated", "repeated %s", func(s string) string { return "[]" + s }},
		{"map", "map<string, %s>", func(s string) string {
			if s == "Item" {
				return "map[string]*Item"
			}
			return "map[string]" + s
		}},
	}
	for name, goType := range types {
		for _, form := range forms {
			t.Run(form.name+"/"+name, func(t *testing.T) {
				file := write(t, "a.proto", fmt.Sprintf(`syntax = "proto3";
option go_package = "gen/a";
enum Status { NONE = 0; }
message Item { int32 id = 1; }
message T { %s value = 1; }`, fmt.Sprintf(form.proto, name)))
				ast, code := generate(t, file)
				if got := ast.Messages[1].Fields[0].Type; got != form.want(goType) {
					t.Errorf("type = %s, want %s", got, form.want(goType))
				}
				if strings.Contains(code, "unsupported") {
					t.Errorf("type is not supported\n%s", code)
				}
			})
		}
	}
}

func TestImports(t *testing.T) {
	file, code := generate(t, "testdata/defs.proto")
	if len(file.Imports) != 1 || len(file.Externals) != 1 {
		t.Fatalf("got %d imports and %d files", len(file.Imports), len(file.Externals))
	}
	external := file.Externals["common.proto"]
	if external == nil || external.PackageName != "common" || len(external.Messages) != 2 || len(external.Enums) != 1 {
		t.Fatalf("got %+v", external)
	}
	if !strings.Contains(code, `common "gen/my-common"`) || !strings.Contains(code, "map[string]*common.Shared") {
		t.Errorf("package is not imported\n%s", code)
	}
}

func TestSplitGoPackage(t *testing.T) {
	tests := []struct{ in, path, name string }{
		{"gen/users", "gen/users", "users"},
		{"users", "users", "users"},
		{"gen/my-users", "gen/my-users", "my_users"},
		{"gen/users/v1;usersv1", "gen/users/v1", "usersv1"},
	}
	for _, tt := range tests {
		if path, name := splitGoPackage(tt.in); path != tt.path || name != tt.name {
			t.Errorf("splitGoPackage(%q) = %q, %q", tt.in, path, name)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for name, content := range map[string]string{
		"syntax":          `syntax = "proto3"; message {`,
		"missing import":  `syntax = "proto3"; import "missing.proto";`,
		"undefined field": `syntax = "proto3"; message A { Missing a = 1; }`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse(write(t, "a.proto", content)); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

// Imports are relative to the directory of the file, or to the closest one above
// it with a file named .root.
func TestResolver(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(sub, 0755); err != nil {
		t.Fatal(err)
	}
	other := `syntax = "proto3"; option go_package = "gen/x"; message Other { int32 id = 1; }`
	for file, content := range map[string]string{
		filepath.Join(sub, "near.proto"):  other,
		filepath.Join(root, "far.proto"):  other,
		filepath.Join(sub, "one.proto"):   `syntax = "proto3"; option go_package = "gen/x"; import "near.proto"; message M { Other o = 1; }`,
		filepath.Join(sub, "two.proto"):   `syntax = "proto3"; option go_package = "gen/x"; import "far.proto"; message M { Other o = 1; }`,
		filepath.Join(sub, "three.proto"): `syntax = "proto3"; option go_package = "gen/x"; import "a/b/near.proto"; message M { Other o = 1; }`,
	} {
		if err := os.WriteFile(file, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	generate(t, filepath.Join(sub, "one.proto"))

	workDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(filepath.Join(root, "a")); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(workDir)
	generate(t, "b/one.proto")
	generate(t, "../a/b/one.proto")

	if err := os.WriteFile(filepath.Join(root, ".root"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	generate(t, filepath.Join(sub, "two.proto"))
	generate(t, filepath.Join(sub, "three.proto"))
	generate(t, "../a/b/two.proto")
}

func TestOptions(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"descriptor.txt": "embedded",
		"a.proto": `edition = "2023";
package a;
option go_package = "gen/a";
message Info { string name = 1; repeated Info list = 2; string text = 3; }
message Users {
  message Inner { string s = 1; }
  Inner inner = 1;
}
// @generate service.go.tmpl
service Svc {
  // @pattern /a
  rpc Get(Users) returns (Users);
  rpc Watch(stream Users) returns (stream Users);
}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	file, code := generate(t, filepath.Join(dir, "a.proto"))
	service := file.Services[0]
	if len(service.CodeGeneration) != 1 || service.CodeGeneration[0] != "service.go.tmpl" {
		t.Errorf("CodeGeneration = %q", service.CodeGeneration)
	}
	if len(service.Rpcs) != 2 || !service.Rpcs[1].ClientStreaming || !service.Rpcs[1].ServerStreaming {
		t.Errorf("got %+v", service.Rpcs)
	}
	if !strings.Contains(code, "type Inner struct") {
		t.Error("nested message is missing")
	}
}

func TestMarshalTag(t *testing.T) {
	if got, want := marshalTag("a", "b\"c`d"), `a:"b\"c\x60d"`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// protolizerVersion is the version that generated code is tested with, unless
// protolizer is in the workspace.
const protolizerVersion = "v1.3.0"

// vrpcVersion is the version that generated services are tested with.
const vrpcVersion = "v1.1.0-alpha.1"

// vrpcDirectory is the environment variable with a directory of vRPC, which is used
// instead of a version.
const vrpcDirectory = "PROTOV_TEST_VRPC"

// TestGeneratedCode compiles generated code and runs the tests in testdata with it.
func TestGeneratedCode(t *testing.T) {
	if testing.Short() {
		t.Skip("may download protolizer")
	}
	mod := "module gen\n\ngo 1.27.0\n\nrequire (\n\tgithub.com/vedadiyan/protolizer " + protolizerVersion +
		"\n\tgithub.com/vedadiyan/vrpc " + vrpcVersion + "\n)\n"
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/vedadiyan/protolizer").Output()
	if protolizer := strings.TrimSpace(string(out)); err == nil && protolizer != "" {
		mod += "\nreplace github.com/vedadiyan/protolizer => " + filepath.ToSlash(protolizer) + "\n"
	}

	if vrpc := os.Getenv(vrpcDirectory); vrpc != "" {
		mod += "\nreplace github.com/vedadiyan/vrpc => " + filepath.ToSlash(vrpc) + "\n"
	}

	dir := t.TempDir()
	for _, name := range []string{"all", "defs", "common", "p2", "service", "transport"} {
		rpc := RPCVRPC
		if name == "transport" {
			rpc = RPCNone
		}
		file, code := generateWith(t, "testdata/"+name+".proto", rpc)
		target := filepath.Join(dir, strings.TrimPrefix(file.FilePath, "gen/"))
		if err := os.MkdirAll(target, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, name+".pb.go"), removeUnusedImports(code), 0644); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string][]byte{"go.mod": []byte(mod)}
	for _, name := range []string{"generated_test.go", "service_test.go", "transport_test.go"} {
		content, err := os.ReadFile("testdata/" + name + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		files[name] = content
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0644); err != nil {
			t.Fatal(err)
		}
	}

	cmd := exec.Command("go", "test", "-mod=mod", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// removeUnusedImports does what goimports does for the packages in the template.
func removeUnusedImports(code string) []byte {
	var out bytes.Buffer
	imports := true
	for _, line := range strings.SplitAfter(code, "\n") {
		imports = imports && line != ")\n"
		importPath := strings.Trim(strings.TrimSpace(line), `"`)
		name := importPath[strings.LastIndex(importPath, "/")+1:]
		if imports && strings.HasPrefix(strings.TrimSpace(line), `"`) && !strings.Contains(code, name+".") {
			continue
		}
		out.WriteString(line)
	}
	return out.Bytes()
}

// Declarations that are unusual but valid.
func TestUnusualFiles(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"other.proto": `syntax = "proto3"; option go_package = "gen/other"; message Unused { int32 id = 1; }`,
		"empty.proto": `syntax = "proto3"; option go_package = "gen/empty";`,
		"a.proto": `syntax = "proto2";
option go_package = "gen/a";
import "other.proto";
message Empty {}
message M {
  optional string type = 1 [json_name = "kind"];
  optional group Part = 2 { optional int32 id = 3; }
  enum Sign { PLUS = 1; MINUS = -1; }
  optional Sign sign = 4;
}
service Nothing {}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	generate(t, filepath.Join(dir, "empty.proto"))
	file, code := generate(t, filepath.Join(dir, "a.proto"))
	if len(file.Imports) != 0 || len(file.Services) != 1 || len(file.Services[0].Rpcs) != 0 {
		t.Errorf("got %d imports and services %+v", len(file.Imports), file.Services)
	}
	for _, want := range []string{"Type_ *string", "json=kind", "type Sign int\n", "Sign_MINUS Sign = -1"} {
		if !strings.Contains(code, want) {
			t.Errorf("generated code does not contain %q\n%s", want, code)
		}
	}
	if got := toGoName(""); got != "" {
		t.Errorf("toGoName() = %q", got)
	}
	if _, err := parseTemplates(nil); err == nil {
		t.Error("expected an error without templates")
	}
	if _, err := parseTemplates(nil, "{{"); err == nil {
		t.Error("expected an error for an invalid template")
	}
}

func TestExpandComments_Spaces(t *testing.T) {
	got := ExpandComments("text\n@single\nno option\n @name  a value \r\n\t@tab\tb\t")
	if want := [][2]string{{"@name", "a value"}, {"@tab", "b"}}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Without @register, the handlers are registered when the package is initialized.
func TestCompile_RegistersServices(t *testing.T) {
	for name, tt := range map[string]struct {
		service string
		want    []string
		not     string
	}{
		"init": {
			"// @error conflict 409\nservice S {\n  // @pattern GET /a\n  // @error x 400\n  rpc Get(M) returns (M);\n}",
			[]string{"func init() {\n\tif err := vrpc.RegisterHandler[M, M](\"S.Get\", \"GET /a\", vrpc.WithErrorCode(\"x\", 400), vrpc.WithErrorCode(\"conflict\", 409)); err != nil {\n\t\tpanic(err)"},
			"RegisterS",
		},
		"explicit": {
			"// @register explicit\nservice s_t {\n  rpc get_a(M) returns (M);\n}",
			[]string{"func RegisterST() error {\n\tif err := vrpc.RegisterHandler[M, M](\"s_t.get_a\", \"\"); err != nil {\n\t\treturn err"},
			"panic(err)",
		},
		"no methods": {"// @register explicit\nservice S {}", nil, "RegisterS"},
	} {
		t.Run(name, func(t *testing.T) {
			_, code := generate(t, write(t, "a.proto", "syntax = \"proto3\"; option go_package = \"gen/a\"; message M {}\n"+tt.service))
			for _, want := range tt.want {
				if !strings.Contains(code, want) {
					t.Errorf("generated code does not contain %s\n%s", want, code)
				}
			}
			if strings.Contains(code, tt.not) {
				t.Errorf("generated code contains %s\n%s", tt.not, code)
			}
			// vRPC finds the services itself.
			if strings.Contains(code, "vedio.") {
				t.Errorf("generated code uses vedio\n%s", code)
			}
		})
	}
}

func TestCompile_RPCNone(t *testing.T) {
	file, code := generateWith(t, "testdata/transport.proto", RPCNone)
	if strings.Contains(code, "vrpc") || strings.Contains(code, "vedio.") {
		t.Errorf("generated code uses vRPC\n%s", code)
	}
	for range 10 {
		again, err := Compile(file)
		if err != nil {
			t.Fatal(err)
		}
		if formatted, err := format.Source(again); err != nil || string(formatted) != code {
			t.Fatalf("generated code changes: %v", err)
		}
	}

	ast, err := Parse(write(t, "a.proto", `syntax = "proto3"; option go_package = "gen/a"; message M {} service S { rpc Watch(M) returns (stream M); }`))
	if err != nil {
		t.Fatal(err)
	}
	ast.Files[0].RPC = RPCNone
	if _, err := Compile(ast.Files[0]); err == nil {
		t.Error("stream: expected an error")
	}
	ast.Files[0].RPC = "grpc"
	if _, err := Compile(ast.Files[0]); err == nil {
		t.Error("unknown value: expected an error")
	}
}

func TestToGoFloat(t *testing.T) {
	for want, value := range map[string]float64{"math.Inf(1)": math.Inf(1), "math.Inf(-1)": math.Inf(-1), "math.NaN()": math.NaN(), "0.1": 0.1, "1e+100": 1e100} {
		if got := toGoFloat(value, 64); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestToOptionName(t *testing.T) {
	for in, want := range map[string]string{"@pattern": "Pattern", "@open-api": "OpenApi", "@": "X", "@1st": "X1st", "AUrl": "AUrl"} {
		if got := toOptionName(in); got != want {
			t.Errorf("toOptionName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParams(t *testing.T) {
	const header = `edition = "2023";
option go_package = "gen/a";
enum Sign { ZERO = 0; MINUS = -1; TWO = 2; }
message M {
  int32 a = 1 [default = 5];
  float b = 2 [default = inf];
  Sign c = 3 [default = TWO];
  string d = 4 [default = "q\"x"];
  repeated uint64 e = 5;
  uint32 user_id = 6;
  map<string, string> labels = 7;
  M child = 8;
  oneof choice { string f = 9; }
  repeated bytes type = 10;
}
service S {
`
	for name, tt := range map[string]struct {
		comments string
		want     []Param
		wantErr  string
	}{
		"none":        {"// @pattern POST /a", nil, ""},
		"no pattern":  {"", nil, ""},
		"path":        {"// @pattern GET  /x/:a/:b/", []Param{{"Path", "a", "A", "Int32", "int(5)"}, {"Path", "b", "B", "Float32", "float32(math.Inf(1))"}}, ""},
		"dots":        {"// @pattern x.:a.y", []Param{{"Path", "a", "A", "Int32", "int(5)"}}, ""},
		"names":       {"// @pattern /:user_id\n// @query c d", []Param{{"Path", "user_id", "UserId", "Uint32", ""}, {"Query", "c", "C", "Int32", "2"}, {"Query", "d", "D", "String", `string("q\"x")`}}, ""},
		"JSON name":   {"// @query userId", []Param{{"Query", "userId", "UserId", "Uint32", ""}}, ""},
		"lists":       {"// @query e\n// @query type", []Param{{"List", "e", "E", "Uint64", ""}, {"List", "type", "Type_", "Bytes", ""}}, ""},
		"unknown":     {"// @pattern /:x", nil, `M has no field "x"`},
		"unknown 2":   {"// @query x", nil, `M has no field "x"`},
		"twice":       {"// @pattern /:a\n// @query a", nil, "twice"},
		"both names":  {"// @query user_id userId", nil, "twice"},
		"map":         {"// @query labels", nil, "it is a map"},
		"message":     {"// @query child", nil, "it is a message"},
		"oneof":       {"// @query f", nil, "it belongs to a oneof"},
		"list":        {"// @pattern /:e", nil, "a path has no lists"},
		"empty":       {"// @pattern /:", nil, `no field ""`},
		"query there": {"// @pattern /x?a", nil, "@query"},
	} {
		t.Run(name, func(t *testing.T) {
			ast, err := Parse(write(t, "a.proto", header+tt.comments+"\nrpc Get(M) returns (M);\n}"))
			if err != nil {
				t.Fatal(err)
			}
			got, err := ast.Files[0].Services[0].Rpcs[0].Params()
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("got %v, want %s", err, tt.wantErr)
				}
				if _, err := Compile(ast.Files[0]); err == nil || !strings.Contains(err.Error(), "S.Get: ") {
					t.Errorf("Compile() = %v", err)
				}
				return
			}
			if err != nil || len(got) != len(tt.want) {
				t.Fatalf("got %d, %v, want %d", len(got), err, len(tt.want))
			}
			for i := range got {
				if *got[i] != tt.want[i] {
					t.Errorf("got %+v, want %+v", *got[i], tt.want[i])
				}
			}
			code, err := Compile(ast.Files[0])
			if err != nil {
				t.Fatal(err)
			}
			if _, err := format.Source(code); err != nil {
				t.Error(err)
			}
			if strings.Contains(string(code), "WithParams") != (len(tt.want) != 0) {
				t.Errorf("unexpected code\n%s", code)
			}
		})
	}
}

func TestParse_InvalidQueries(t *testing.T) {
	for name, service := range map[string]string{
		"service": "// @query a\nservice S { rpc Get(M) returns (M); }",
		"twice":   "service S {\n// @query a\n// @query a\nrpc Get(M) returns (M); }",
		"commas":  "service S {\n// @query a,b\nrpc Get(M) returns (M); }",
	} {
		content := "syntax = \"proto3\"; option go_package = \"gen/a\"; message M { string a = 1; string b = 2; }\n" + service
		if _, err := Parse(write(t, "a.proto", content)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestParse_InvalidServiceComments(t *testing.T) {
	for _, comment := range []string{
		"@error conflict", "@error conflict 409 x", "@error conflict many", "@error conflict 200", "@error conflict 600",
		"@error a 400\n  // @error a 404", "@register later",
	} {
		content := "syntax = \"proto3\"; option go_package = \"gen/a\"; message M {}\n"
		if _, err := Parse(write(t, "service.proto", content+"// "+comment+"\nservice S { rpc Get(M) returns (M); }")); err == nil {
			t.Errorf("%q for a service: expected an error", comment)
		}
		if strings.HasPrefix(comment, "@register") {
			continue
		}
		if _, err := Parse(write(t, "method.proto", content+"service S {\n  // "+comment+"\n  rpc Get(M) returns (M);\n}")); err == nil {
			t.Errorf("%q for a method: expected an error", comment)
		}
	}
}

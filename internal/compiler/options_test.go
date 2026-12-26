package compiler

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
)

const optionsProto = `syntax = "proto2";
package a;
option go_package = "gen/a";
import "google/protobuf/descriptor.proto";

message Info {
  optional string name = 1;
  repeated Info list = 2;
  optional string text = 3;
  repeated int32 numbers = 4;
  optional Info next = 5;
}

extend google.protobuf.FileOptions { optional string file_info = 50000; }
extend google.protobuf.MessageOptions { optional Info message_info = 50000; }
extend google.protobuf.FieldOptions { optional string field_info = 50000; }
extend google.protobuf.EnumOptions { optional string enum_info = 50000; }
extend google.protobuf.ServiceOptions { optional Info service_info = 50000; optional string prefix = 50001; }
extend google.protobuf.MethodOptions { optional Info method_info = 50000; optional string file = 50001; }

option (file_info) = "file";

enum Color {
  option (enum_info) = "enum";
  RED = 0;
}

message Users {
  option (message_info) = { name: "message" };
  optional string name = 1 [(field_info) = "field"];
}

service Svc {
  option (service_info) = { name: "service" };
  option (prefix) = "p";
  rpc Get(Users) returns (Users) {
    option (method_info) = { name: "method" list: { name: "first" } list: { text: "second" } next: { name: "n" } };
    // @embed query.txt
    option (file) = "query.txt";
  }
  rpc Set(Users) returns (Users);
}
`

func TestCustomOptions(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{"query.txt": "a query with more than 16 bytes", "a.proto": optionsProto} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	file, _ := generate(t, filepath.Join(dir, "a.proto"))

	if got := file.Options["a.file_info"]; got != "file" {
		t.Errorf("file options = %v", file.Options)
	}
	if got := file.Enums[0].Options["a.enum_info"]; got != "enum" {
		t.Errorf("enum options = %v", file.Enums[0].Options)
	}
	users := file.Messages[1]
	if got := users.Options["AMessageInfo"]; !reflect.DeepEqual(got, map[string]any{"Name": "message"}) {
		t.Errorf("message options = %v", users.Options)
	}
	if got := users.Fields[0].Options["a.field_info"]; got != "field" {
		t.Errorf("field options = %v", users.Fields[0].Options)
	}

	service := file.Services[0]
	if !reflect.DeepEqual(service.Options, map[string]any{"AServiceInfo": map[string]any{"Name": "service"}, "APrefix": "p"}) {
		t.Errorf("service options = %v", service.Options)
	}
	info, ok := service.Rpcs[0].Options["AMethodInfo"].(map[string]any)
	if !ok {
		t.Fatalf("method options = %v", service.Rpcs[0].Options)
	}
	want := map[string]any{
		"Name": "method",
		"List": []any{map[string]any{"Name": "first", "Text": ""}, map[string]any{"Name": "", "Text": "second"}},
		"Next": map[string]any{"Name": "n"},
	}
	if !reflect.DeepEqual(info, want) {
		t.Errorf("method options = %v, want %v", info, want)
	}
	if got, ok := service.Rpcs[0].Options["AFile"].(ByteString); !ok || !strings.HasPrefix(string(got), "[]byte {") {
		t.Errorf("embedded file = %v", service.Rpcs[0].Options["AFile"])
	}
}

func TestDefaultValues(t *testing.T) {
	file, _ := generate(t, write(t, "a.proto", `syntax = "proto2";
option go_package = "gen/a";
enum Color { RED = 0; BLUE = 1; }
message M {
  optional bool a = 1 [default = true];
  optional bool b = 2 [default = false];
  optional Color c = 3 [default = BLUE];
  optional sint32 d = 4 [default = -5];
  optional fixed64 e = 5 [default = 6];
  optional double f = 6 [default = -inf];
  optional double g = 7 [default = nan];
  optional float h = 8 [default = 1.5];
  optional float i = 9 [default = inf];
  optional string j = 10 [default = "a\"b"];
  optional bytes k = 11 [default = "\n\r\t\"'\\x\001"];
  required string l = 12;
}`))
	want := []struct{ tag, code string }{
		{"1", "true"}, {"0", "false"}, {"1", "Color_BLUE"}, {"-5", "-5"}, {"6", "6"},
		{"-inf", "math.Inf(-1)"}, {"nan", "math.NaN()"}, {"1.5", "1.5"}, {"inf", "math.Inf(1)"}, {`a\"b`, `"a\"b"`},
		{`\\n\\r\\t\\\"\\'\\\\x\\001`, `[]byte{0xa, 0xd, 0x9, 0x22, 0x27, 0x5c, 0x78, 0x1}`},
	}
	for i, w := range want {
		field := file.Messages[0].Fields[i]
		if !strings.Contains(field.MarshalledTag, ",def="+w.tag+`"`) {
			t.Errorf("%s: tag = %s, want default %s", field.Name, field.MarshalledTag, w.tag)
		}
		if field.Default != w.code {
			t.Errorf("%s: default = %s, want %s", field.Name, field.Default, w.code)
		}
	}
	if last := file.Messages[0].Fields[len(want)]; last.HasDefault || !strings.Contains(last.MarshalledTag, ",req,") {
		t.Errorf("got %+v", last)
	}

	for kind, want := range map[protoreflect.Kind]string{protoreflect.BoolKind: "true"} {
		if got, err := marshalDefaultValue(protoreflect.ValueOfBool(true), nil, kind, Descriptor); err != nil || got != want {
			t.Errorf("got %q, %v", got, err)
		}
	}
	if _, err := marshalDefaultValue(protoreflect.Value{}, nil, protoreflect.MessageKind, GoTag); err == nil {
		t.Error("expected an error for a message")
	}
}

// Files that are not used are reported as a warning, which does not stop the
// compiler.
func TestUnusedImport(t *testing.T) {
	generate(t, write(t, "a.proto", `import "google/protobuf/descriptor.proto";
option go_package = "gen/a";
message M { optional int32 a = 1; }`))
}

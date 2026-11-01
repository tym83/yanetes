package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

func TestProtoName(t *testing.T) {
	for _, tc := range []struct{ field, want string }{
		{"EphemeralContainerCommon `json:\"\" protobuf:\"bytes,1,req\"`", "ephemeralContainerCommon"},
		{"*pkg.Embedded `json:\"\" protobuf:\"bytes,2,opt\"`", "embedded"},
		{"Field string `json:\"field\" protobuf:\"bytes,3,opt\"`", "field"},
		{"Field string `json:\"field\" protobuf:\"bytes,3,opt,name=wireName\"`", "wireName"},
		{"TypeMeta `json:\",inline\"`", ""},
		{"Ignored string `protobuf:\"-\"`", ""},
	} {
		t.Run(tc.field, func(t *testing.T) {
			f, err := parser.ParseFile(token.NewFileSet(), "types.go", "package p; type T struct { "+tc.field+" }", 0)
			if err != nil {
				t.Fatal(err)
			}
			decl := f.Decls[0].(*ast.GenDecl).Specs[0].(*ast.TypeSpec).Type.(*ast.StructType)
			if got := protoName(decl.Fields.List[0]); got != tc.want {
				t.Errorf("protoName = %q, want %q", got, tc.want)
			}
		})
	}
}

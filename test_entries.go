package bubblelint

import (
	"go/ast"
	"go/doc"
	"go/types"
	"strings"
	"unicode"
)

type testEntry struct {
	function function
	kind     byte // T/B/F/M, or E for executable examples
}

// testingEntry follows cmd/go's discovery rules. Reuse go/doc for executable
// examples, including empty Output comments; documentation-only examples are
// not test roots. Migration proofs continue to use ordinary Test(*testing.T).
func (c *checker) testingEntry(fn *ast.FuncDecl, file *ast.File) byte {
	if fn.Recv != nil || !strings.HasSuffix(c.pass.Fset.Position(file.Pos()).Filename, "_test.go") {
		return 0
	}
	obj, _ := c.pass.TypesInfo.Defs[fn.Name].(*types.Func)
	if obj == nil {
		return 0
	}
	sig := obj.Type().(*types.Signature)
	if sig.Variadic() || sig.Results().Len() != 0 {
		return 0
	}
	if sig.Params().Len() == 0 && entryName(fn.Name.Name, "Example") {
		for _, example := range doc.Examples(file) {
			if "Example"+example.Name == fn.Name.Name && (example.Output != "" || example.EmptyOutput) {
				return 'E'
			}
		}
	}
	if sig.Params().Len() != 1 {
		return 0
	}
	kind := testingType(sig.Params().At(0).Type())
	for _, entry := range []struct {
		prefix string
		kind   byte
	}{{"Test", 'T'}, {"Benchmark", 'B'}, {"Fuzz", 'F'}} {
		if kind == entry.kind && entryName(fn.Name.Name, entry.prefix) {
			return kind
		}
	}
	if fn.Name.Name == "TestMain" && kind == 'M' {
		return kind
	}
	return 0
}

func entryName(name, prefix string) bool {
	if !strings.HasPrefix(name, prefix) {
		return false
	}
	for _, r := range strings.TrimPrefix(name, prefix) {
		return !unicode.IsLower(r)
	}
	return true
}

func testingType(t types.Type) byte {
	pointer, ok := types.Unalias(t).(*types.Pointer)
	if !ok {
		return 0
	}
	named, ok := types.Unalias(pointer.Elem()).(*types.Named)
	if !ok || named.Obj().Pkg() == nil || named.Obj().Pkg().Path() != "testing" {
		return 0
	}
	switch named.Obj().Name() {
	case "T", "B", "F", "M":
		return named.Obj().Name()[0]
	}
	return 0
}

func isTestingT(t types.Type) bool { return testingType(t) == 'T' }

func isTestingOwner(t types.Type) bool {
	kind := testingType(t)
	return kind == 'T' || kind == 'B' || kind == 'F'
}

// testingCallback is the shared lifecycle protocol for direct and fact calls.
// Run/Fuzz create a new testing owner; Cleanup belongs to the receiver's owner.
func testingCallback(name string) (index int, newOwner bool) {
	switch name {
	case "Run":
		return 1, true
	case "Fuzz":
		return 0, true
	case "Cleanup":
		return 0, false
	}
	return -1, false
}

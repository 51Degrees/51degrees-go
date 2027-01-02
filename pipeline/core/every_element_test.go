/* *********************************************************************
 * This Original Work is copyright of 51 Degrees Mobile Experts Limited.
 * Copyright 2027 51 Degrees Mobile Experts Limited, Davidson House,
 * Forbury Square, Reading, Berkshire, United Kingdom RG1 3EU.
 *
 * This Original Work is licensed under the European Union Public Licence
 * (EUPL) v.1.2 and is subject to its terms as set out below.
 *
 * If a copy of the EUPL was not distributed with this file, You can obtain
 * one at https://opensource.org/licenses/EUPL-1.2.
 *
 * The 'Compatible Licences' set out in the Appendix to the EUPL (as may be
 * amended by the European Commission) shall be deemed incompatible for
 * the purposes of the Work and the provisions of the compatibility
 * clause in Article 5 of the EUPL shall not apply.
 *
 * If using the Work as, or as part of, a network application, by
 * including the attribution notice(s) required under Article 5 of the EUPL
 * in the end user terms of the application under an appropriate heading,
 * such notice(s) shall fulfill the requirements of that article.
 * ********************************************************************* */

package core

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// Every Flow Element in the repository has a test, in its own folder, named
// Test<Type>DataWrittenLate, that processes it and writes to its Element
// Data afterwards. It expects a warning and the value stored, or a panic
// for Element Data that calls WriteGuard.CheckWrite. A Flow Element is a
// type with a method Process(FlowData) error.
// See https://github.com/51Degrees/specifications/blob/a90ba516a3bfadc58dd7a51535d83af6bdaed291/pipeline-specification/features/thread-safety.md?plain=1#L156-L158
func TestEveryFlowElementHasALateWriteTest(t *testing.T) {
	elements := map[string][]string{} // folder to Flow Element types
	tests := map[string]bool{}        // folder and test name
	eachGoFile(t, func(dir, name string, f *ast.File) {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if strings.HasSuffix(name, "_test.go") {
				if fn.Recv == nil {
					tests[dir+" "+fn.Name.Name] = true
				}
				continue
			}
			if typ := flowElementType(fn); typ != "" {
				elements[dir] = append(elements[dir], typ)
			}
		}
	})
	if len(elements) == 0 {
		t.Fatal("no Flow Element was found in the repository")
	}
	for dir, types := range elements {
		for _, typ := range types {
			want := "Test" + strings.ToUpper(typ[:1]) + typ[1:] +
				"DataWrittenLate"
			if !tests[dir+" "+want] {
				t.Errorf("%s.%s is a Flow Element with no %s in %s",
					dir, typ, want, dir)
			}
		}
	}
}

// Every Flow Element in a module this repository publishes has PackageName
// and PackageVersion, and each gives what ModulePath and ModuleVersion give
// for the element itself. The examples are not published, so their Flow
// Elements have neither.
// See https://github.com/51Degrees/specifications/blob/ab2583952447b325b29af1ebd6a87645e31e2e37/pipeline-specification/conceptual-overview.md?plain=1#L85-L121
func TestEveryPublishedFlowElementHasItsPackage(t *testing.T) {
	elements := map[string]bool{} // folder and Flow Element type
	gives := map[string]string{}  // folder, type and method to what it calls
	eachGoFile(t, func(dir, name string, f *ast.File) {
		if strings.HasSuffix(name, "_test.go") ||
			strings.HasPrefix(dir, "examples/") {
			return
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil {
				continue
			}
			if typ := flowElementType(fn); typ != "" {
				elements[dir+" "+typ] = true
			}
			gives[dir+" "+receiverType(fn)+" "+fn.Name.Name] =
				calledWithReceiver(fn)
		}
	})
	if len(elements) == 0 {
		t.Fatal("no Flow Element was found in the repository")
	}
	for element := range elements {
		for method, want := range map[string]string{
			"PackageName":    "ModulePath",
			"PackageVersion": "ModuleVersion",
		} {
			if got := gives[element+" "+method]; got != want {
				t.Errorf("%s: %s does not return core.%s of the element",
					element, method, want)
			}
		}
	}
}

// eachGoFile calls visit with each Go file in the repository, its name, and
// its folder from the root.
func eachGoFile(t *testing.T, visit func(dir, name string, f *ast.File)) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (strings.HasPrefix(name, ".") ||
				name == "testdata" || name == "vendor" ||
				name == "javascript-templates") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		dir, _ := filepath.Rel(root, filepath.Dir(path))
		visit(filepath.ToSlash(dir), name, f)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// calledWithReceiver gives the name of the function that fn calls with its
// receiver alone, where returning the result is all that fn does, or nothing.
func calledWithReceiver(fn *ast.FuncDecl) string {
	if fn.Body == nil || len(fn.Body.List) != 1 ||
		len(fn.Recv.List[0].Names) != 1 {
		return ""
	}
	ret, ok := fn.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return ""
	}
	call, ok := ret.Results[0].(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return ""
	}
	arg, ok := call.Args[0].(*ast.Ident)
	if !ok || arg.Name != fn.Recv.List[0].Names[0].Name {
		return ""
	}
	switch called := call.Fun.(type) {
	case *ast.Ident:
		return called.Name
	case *ast.SelectorExpr:
		return called.Sel.Name
	}
	return ""
}

// flowElementType gives the type fn is the Process(FlowData) error method
// of, or nothing.
func flowElementType(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) != 1 || fn.Name.Name != "Process" {
		return ""
	}
	params, results := fn.Type.Params.List, fn.Type.Results
	if len(params) != 1 || len(params[0].Names) > 1 || results == nil ||
		len(results.List) != 1 {
		return ""
	}
	if id, ok := results.List[0].Type.(*ast.Ident); !ok || id.Name != "error" {
		return ""
	}
	switch p := params[0].Type.(type) {
	case *ast.Ident:
		if p.Name != "FlowData" {
			return ""
		}
	case *ast.SelectorExpr:
		if p.Sel.Name != "FlowData" {
			return ""
		}
	default:
		return ""
	}
	return receiverType(fn)
}

// receiverType gives the name of the type fn is a method of, or nothing.
func receiverType(fn *ast.FuncDecl) string {
	recv := fn.Recv.List[0].Type
	if star, ok := recv.(*ast.StarExpr); ok {
		recv = star.X
	}
	if id, ok := recv.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

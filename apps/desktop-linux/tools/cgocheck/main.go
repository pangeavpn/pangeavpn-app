// Command cgocheck type-checks Linux cgo packages (the GTK shell) on a
// machine without a C toolchain or GTK headers: it loads the package graph
// for GOOS=linux with go list, and type-checks it with go/types'
// FakeImportC, so every C.* reference is tolerated while the Go API of
// gotk4 and the shell's own code are checked in full. Dependencies are
// checked for their declarations only.
//
//	cd apps/desktop-linux && go run ./tools/cgocheck ./...
//
// It catches wrong method names, argument counts and Go types in calls to
// gotk4; it cannot check the C code itself (CI's go build does).
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type pkg struct {
	ImportPath string
	Dir        string
	Standard   bool
	DepOnly    bool
	GoFiles    []string
	CgoFiles   []string
	ImportMap  map[string]string
	Error      *struct{ Err string }
}

func main() {
	args := append([]string{"list", "-deps", "-json"}, os.Args[1:]...)
	cmd := exec.Command("go", args...)
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=1")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "go list:", err)
		os.Exit(2)
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	var pkgs []*pkg
	for {
		p := new(pkg)
		if err := dec.Decode(p); err == io.EOF {
			break
		} else if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		pkgs = append(pkgs, p)
	}

	fset := token.NewFileSet()
	done := map[string]*types.Package{"unsafe": types.Unsafe}
	failed := false
	for _, p := range pkgs {
		if p.ImportPath == "unsafe" {
			continue
		}
		target := !p.DepOnly
		var files []*ast.File
		for _, name := range append(append([]string{}, p.GoFiles...), p.CgoFiles...) {
			mode := parser.SkipObjectResolution
			if target {
				mode |= parser.ParseComments
			}
			f, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, mode)
			if err != nil {
				if target {
					fmt.Println(err)
					failed = true
				}
				continue
			}
			files = append(files, f)
		}
		var errs []string
		conf := types.Config{
			FakeImportC:      true,
			IgnoreFuncBodies: !target,
			Importer: importerFunc(func(path string) (*types.Package, error) {
				if m, ok := p.ImportMap[path]; ok {
					path = m
				}
				if tp, ok := done[path]; ok {
					return tp, nil
				}
				return nil, fmt.Errorf("%s not loaded", path)
			}),
			Error: func(err error) {
				if target {
					errs = append(errs, err.Error())
				}
			},
			Sizes: types.SizesFor("gc", "amd64"),
		}
		tp, _ := conf.Check(p.ImportPath, fset, files, nil)
		done[p.ImportPath] = tp
		if target {
			// Errors that only say a C name is unknown are FakeImportC's, as
			// are uses of a dependency's constants defined from C values
			// (gtk.AlignCenter = C.GTK_ALIGN_CENTER has no known value).
			var real []string
			for _, e := range errs {
				if !strings.Contains(e, "C.") && !strings.Contains(e, "_Ctype_") && !strings.Contains(e, "constant unknown with invalid type") {
					real = append(real, e)
				}
			}
			status := "ok"
			if len(real) > 0 {
				status = "FAIL"
				failed = true
			}
			fmt.Printf("%-4s %s\n", status, p.ImportPath)
			for _, e := range real {
				fmt.Println("     " + e)
			}
		}
		if !target {
			// Drop the syntax trees of dependencies as we go.
			files = nil
			runtime.GC()
		}
	}
	if failed {
		os.Exit(1)
	}
}

type importerFunc func(path string) (*types.Package, error)

func (f importerFunc) Import(path string) (*types.Package, error) { return f(path) }

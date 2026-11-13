// Copyright 2015 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// This file contains the code to process sources, to be able to deduct the
// original types.

package stack

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Private stuff.

// cacheAST is a cache of parsed Go sources.
type cacheAST struct {
	files  map[string][]byte
	parsed map[string]*parsedFile
}

// augmentGoroutine processes source files to improve call to be more
// descriptive.
//
// It modifies the routine.
func (c *cacheAST) augmentGoroutine(g *Goroutine) error {
	var err error
	for i := range g.Stack.Calls {
		call := &g.Stack.Calls[i]
		// Only load the AST if there's an argument to process.
		if len(call.Args.Values) == 0 {
			continue
		}
		if err1 := c.loadFile(call.LocalSrcPath); err1 != nil {
			err = err1
		}
		if p := c.parsed[call.LocalSrcPath]; p != nil {
			f, err1 := p.getFuncAST(call.Func.Name, call.Line)
			if err1 != nil {
				err = err1
				continue
			}
			if f != nil {
				augmentCall(call, f)
			}
		}
	}
	return err
}

// loadFile loads a Go source file and parses the AST tree.
func (c *cacheAST) loadFile(fileName string) error {
	if fileName == "" {
		return nil
	}
	if _, ok := c.parsed[fileName]; ok {
		return nil
	}
	// Do not attempt to parse the same file twice.
	c.parsed[fileName] = nil

	if !strings.HasSuffix(fileName, ".go") {
		// Ignore C and assembly.
		return fmt.Errorf("cannot load non-go file %q", fileName)
	}
	/* #nosec G304 */
	src, err := os.ReadFile(fileName)
	if err != nil {
		return err
	}
	c.files[fileName] = src
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, fileName, src, 0)
	if err != nil {
		return fmt.Errorf("failed to parse %w", err)
	}
	c.parsed[fileName] = &parsedFile{
		lineToByteOffset: lineToByteOffsets(src),
		parsed:           parsed,
	}
	return nil
}

// lineToByteOffsets extract the line number into raw file offset.
//
// Inserts a dummy 0 at offset 0 so line offsets can be 1 based.
func lineToByteOffsets(src []byte) []int {
	offsets := []int{0, 0}
	for offset := 0; offset < len(src); {
		n := bytes.IndexByte(src[offset:], '\n')
		if n == -1 {
			break
		}
		offset += n + 1
		offsets = append(offsets, offset)
	}
	return offsets
}

// parsedFile is a processed Go source file.
type parsedFile struct {
	lineToByteOffset []int
	parsed           *ast.File
}

// getFuncAST gets the callee site function AST representation for the code
// inside the function f at line l.
func (p *parsedFile) getFuncAST(_ string, l int) (d *ast.FuncDecl, err error) {
	if len(p.lineToByteOffset) <= l {
		// The line number in the stack trace line does not exist in the file. That
		// can only mean that the sources on disk do not match the sources used to
		// build the binary.
		return nil, fmt.Errorf("line %d is over line count of %d", l, len(p.lineToByteOffset)-1)
	}

	// Walk the AST to find the lineToByteOffset that fits the line number.
	var lastFunc *ast.FuncDecl
	// Inspect() goes depth first. This means for example that a function like:
	// func a() {
	//   b := func() {}
	//   c()
	// }
	//
	// Were we are looking at the c() call can return confused values. It is
	// important to look at the actual ast.Node hierarchy.
	ast.Inspect(p.parsed, func(n ast.Node) bool {
		if d != nil {
			return false
		}
		if n == nil {
			return true
		}
		if int(n.Pos()) >= p.lineToByteOffset[l] {
			// We are expecting a ast.CallExpr node. It can be harder to figure out
			// when there are multiple calls on a single line, as the stack trace
			// doesn't have file byte offset information, only line based.
			// gofmt will always format to one function call per line but there can
			// be edge cases, like:
			//   a = A{Foo(), Bar()}
			d = lastFunc
			return false
		} else if f, ok := n.(*ast.FuncDecl); ok {
			lastFunc = f
		}
		return true
	})
	return d, err
}

// name returns the name of a type.
func name(n ast.Node) string {
	switch t := n.(type) {
	case *ast.InterfaceType:
		return "interface{}"
	case *ast.Ident:
		return t.Name
	case *ast.SelectorExpr:
		return t.Sel.Name
	case *ast.StarExpr:
		return "*" + name(t.X)
	case *ast.BasicLit:
		return t.Value
	case *ast.FuncType:
		// Do not print the function signature to not overload the trace.
		return "func"
	case *ast.StructType:
		if len(t.Fields.List) == 0 {
			return "struct{}"
		}
	}
	// TODO(maruel): Implement anything missing.
	return "<unknown>"
}

// fieldToType returns the name of the type of a receiver or parameter.
func fieldToType(f *ast.Field) string {
	switch arg := f.Type.(type) {
	case *ast.ArrayType:
		if arg.Len != nil {
			// Array.
			return "[" + name(arg.Len) + "]" + name(arg.Elt)
		}
		// Slice.
		return "[]" + name(arg.Elt)
	case *ast.Ellipsis:
		// A variadic argument is a slice.
		return "[]" + name(arg.Elt)
	case *ast.MapType:
		return fmt.Sprintf("map[%s]%s", name(arg.Key), name(arg.Value))
	case *ast.ChanType:
		return "chan " + name(arg.Value)
	default:
		return name(f.Type)
	}
}

// extractArgumentsType returns the name of the type of each input argument,
// starting with the receiver.
func extractArgumentsType(f *ast.FuncDecl) []string {
	var fields []*ast.Field
	if f.Recv != nil {
		// The receiver is the first value in the stack trace.
		fields = f.Recv.List
	}
	var types []string
	for _, arg := range append(fields, f.Type.Params.List...) {
		t := fieldToType(arg)
		mult := len(arg.Names)
		if mult == 0 {
			mult = 1
		}
		for range mult {
			types = append(types, t)
		}
	}
	return types
}

// augmentCall walks the function and populate call accordingly.
func augmentCall(call *Call, f *ast.FuncDecl) {
	// vals is the top-level values not yet consumed.
	vals := call.Args.Values
	pop := func() *Arg {
		// A word is expected. Replace a leading aggregate by its fields; an empty
		// one holds no word.
		for len(vals) != 0 && vals[0].IsAggregate {
			vals = slices.Concat(vals[0].Fields.Values, vals[1:])
		}
		if len(vals) == 0 {
			return nil
		}
		a := &vals[0]
		vals = vals[1:]
		return a
	}
	popFmt := func(fmtFn func(v uint64) string) string {
		a := pop()
		if a == nil {
			return "<nil>"
		}
		if a.IsOffsetTooLarge {
			return "_"
		}
		return fmtFn(a.Value)
	}
	popName := func() string {
		a := pop()
		if a == nil {
			return "<nil>"
		}
		return a.wordName()
	}

	types := extractArgumentsType(f)
	for i := 0; len(vals) != 0; i++ {
		if i >= len(types) {
			// These are unexpected values! Print them raw.
			if vals[0].IsAggregate {
				call.Args.Processed = append(call.Args.Processed, vals[0].String())
				vals = vals[1:]
			} else {
				call.Args.Processed = append(call.Args.Processed, popName())
			}
			continue
		}
		t := types[i]
		var str string
		switch t {
		case "float32":
			str = popFmt(func(v uint64) string {
				f := float64(math.Float32frombits(uint32(v & math.MaxUint32)))
				return strconv.FormatFloat(f, 'g', -1, 32)
			})
		case "float64":
			str = popFmt(func(v uint64) string {
				f := math.Float64frombits(v)
				return strconv.FormatFloat(f, 'g', -1, 64)
			})
		case "int":
			str = popFmt(func(v uint64) string {
				return strconv.FormatInt(signedWord(v<<(64-strconv.IntSize))>>(64-strconv.IntSize), 10)
			})
		case "int8":
			str = popFmt(func(v uint64) string {
				return strconv.FormatInt(signedWord(v<<56)>>56, 10)
			})
		case "int16":
			str = popFmt(func(v uint64) string {
				return strconv.FormatInt(signedWord(v<<48)>>48, 10)
			})
		case "int32", "rune":
			str = popFmt(func(v uint64) string {
				return strconv.FormatInt(signedWord(v<<32)>>32, 10)
			})
		case "int64":
			str = popFmt(func(v uint64) string {
				return strconv.FormatInt(signedWord(v), 10)
			})
		case "byte", "uint", "uint8", "uint16", "uint32", "uint64", "uintptr":
			str = popFmt(func(v uint64) string {
				return strconv.FormatUint(v, 10)
			})
		case "bool":
			str = popFmt(func(v uint64) string {
				if v == 0 {
					return "false"
				}
				return "true"
			})
		case "string":
			name := popName()
			lenStr := popFmt(func(v uint64) string {
				return strconv.FormatUint(v, 10)
			})
			str = fmt.Sprintf("%s(%s, len=%s)", t, name, lenStr)
		default:
			switch {
			case strings.HasPrefix(t, "*"), strings.HasPrefix(t, "chan "), strings.HasPrefix(t, "map["), t == "func",
				i == 0 && f.Recv != nil && !vals[0].IsAggregate:
				// These are one word. A receiver is never an interface.
				str = fmt.Sprintf("%s(%s)", t, popName())
			case strings.HasPrefix(t, "[]"):
				name := popName()
				lenStr := popFmt(func(v uint64) string {
					return strconv.FormatUint(v, 10)
				})
				capStr := popFmt(func(v uint64) string {
					return strconv.FormatUint(v, 10)
				})
				str = fmt.Sprintf("%s(%s len=%s cap=%s)", t, name, lenStr, capStr)
			case vals[0].IsAggregate:
				// The argument is an aggregate; include each of its words. An
				// empty struct or array has none.
				v := &vals[0].Fields
				vals = vals[1:]
				var fields []string
				v.walk(func(a *Arg) {
					fields = append(fields, a.wordName())
				})
				if v.elided() {
					fields = append(fields, "...")
				}
				str = fmt.Sprintf("%s{%s}", t, strings.Join(fields, ", "))
			case t == "struct{}":
				// Up to Go 1.16, the trace is a flat list of words and an empty
				// struct has none.
				str = "struct{}{}"
			default:
				// Assumes it's an interface. For now, discard the object
				// value, which is probably not a good idea.
				str = fmt.Sprintf("%s(%s)", t, popName())
				pop()
			}
		}
		call.Args.Processed = append(call.Args.Processed, str)
	}
}

// signedWord decodes a two's-complement stack word without overflowing a conversion.
func signedWord(v uint64) int64 {
	n := int64(v & math.MaxInt64)
	if v > math.MaxInt64 {
		n += math.MinInt64
	}
	return n
}

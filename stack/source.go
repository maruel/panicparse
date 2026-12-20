// Copyright 2015 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// This file contains the code to process sources, to be able to deduct the
// original types.

package stack

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Private stuff.

// cacheAST is a cache of parsed Go sources.
type cacheAST struct {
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
			fields, err1 := p.funcFields(&call.Func, call.Line)
			if err1 != nil {
				err = err1
				continue
			}
			if len(fields) != 0 {
				call.augment(fields)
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
		// Ignore assembly.
		return fmt.Errorf("cannot load non-go file %q", fileName)
	}
	/* #nosec G304 */
	src, err := os.ReadFile(fileName)
	if err != nil {
		return err
	}
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, fileName, src, parser.ParseComments)
	if err != nil {
		return fmt.Errorf("failed to parse %w", err)
	}
	c.parsed[fileName] = newParsedFile(fset, parsed)
	return nil
}

// parsedFile is a processed Go source file.
type parsedFile struct {
	file   *token.File
	parsed *ast.File
	// linknames maps the name the runtime prints, "pkg.name", to the local
	// name of a function declared under a "//go:linkname local pkg.name"
	// directive, e.g. "time.Sleep" to "timeSleep" in package runtime.
	linknames map[string]string
	// types holds the type names declared in the file, to tell a method from
	// an inlining chain element.
	types map[string]struct{}
	// aliases maps each alias declared in the file to its target, to match a
	// method declared on an alias with the aliased type the runtime prints.
	aliases map[string]typeRef
}

// newParsedFile returns the parsedFile of f, parsed with comments into fset.
func newParsedFile(fset *token.FileSet, f *ast.File) *parsedFile {
	p := &parsedFile{
		file:    fset.File(f.Pos()),
		parsed:  f,
		types:   map[string]struct{}{},
		aliases: map[string]typeRef{},
	}
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.TYPE {
			continue
		}
		for _, spec := range g.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			p.types[ts.Name.Name] = struct{}{}
			if ts.Assign.IsValid() {
				// Only a type name of the package can be a receiver.
				e, ptr := baseType(ts.Type)
				if id, ok := e.(*ast.Ident); ok {
					p.aliases[ts.Name.Name] = typeRef{name: id.Name, ptr: ptr}
				}
			}
		}
	}
	for _, g := range f.Comments {
		for _, c := range g.List {
			args, ok := strings.CutPrefix(c.Text, "//go:linkname ")
			if !ok {
				continue
			}
			if v := strings.Fields(args); len(v) == 2 {
				if p.linknames == nil {
					p.linknames = map[string]string{}
				}
				p.linknames[v[1]] = v[0]
			}
		}
	}
	return p
}

// funcFields returns the receiver and parameters of the function f executing
// line l, in the order the runtime prints them.
//
// [Func.Name] is "f", "T.m", "(*T).m", "G[...].m" or "init.0", followed by the
// closure path of a function literal. The declaration must have that name, or
// be the local name of a linkname target, and span l; a literal must be the
// only one at its nesting depth spanning l. It returns nil otherwise, so that
// a source that does not match the binary is not decoded.
//
// A method receiver type must be the printed type or an alias of it declared
// in this file: the runtime prints the aliased type, with "(*T)" for an alias
// of a pointer type. A method whose receiver is an alias declared in another
// file of the package is therefore not decoded, since its name is
// indistinguishable from a defined type of that file and a wrong signature is
// worse than none.
//
// Go 1.24 prefixes the name of a closure of an inlined function with the
// inlining chain, e.g. "main.func1.small.1" for a literal in small, so a
// declaration may follow a '.' when a closure path ends the name. It may not
// follow a method receiver, "(*T).f.func1", nor a type name the file declares,
// "T.f.func1", and a declaration named like a closure, "func1", never follows
// a chain. A type T declared in another file is indistinguishable from a
// function T that inlined f, so a closure of method T.f whose line now falls
// in a function f is decoded with the literal of f.
func (p *parsedFile) funcFields(f *Func, l int) ([]*ast.Field, error) {
	if n := p.file.LineCount(); l > n {
		// The sources on disk do not match the sources used to build the binary.
		return nil, fmt.Errorf("line %d is over line count of %d", l, n)
	}
	name := f.Name
	if local, ok := p.linknames[f.Complete]; ok {
		name = local
	}
	name = strings.ReplaceAll(name, "[...]", "")
	var scope ast.Decl
	depth := 0
	for _, d := range p.parsed.Decls {
		if !p.spans(d, l) {
			continue
		}
		var n int
		var ok bool
		switch d := d.(type) {
		case *ast.FuncDecl:
			n, ok = p.declDepth(d, name)
		case *ast.GenDecl:
			// Function literals in package-level variable initializers belong to
			// the package initialization function: "init.func1".
			if path, ok2 := strings.CutPrefix(name, "init"); ok2 && strings.HasPrefix(path, ".func") {
				n, ok = closureDepth(path)
			}
		}
		if !ok {
			continue
		}
		if scope != nil {
			// Several declarations match.
			return nil, nil
		}
		scope = d
		depth = n
	}
	if scope == nil {
		return nil, nil
	}
	if d, ok := scope.(*ast.FuncDecl); ok && depth == 0 {
		return declFields(d), nil
	}
	lits := p.funcLits(scope, depth, l)
	if len(lits) != 1 {
		return nil, nil
	}
	return lits[0].Type.Params.List, nil
}

// funcLits returns the function literals in n spanning line l and nested depth
// levels deep.
func (p *parsedFile) funcLits(n ast.Node, depth, l int) []*ast.FuncLit {
	var out []*ast.FuncLit
	ast.Inspect(n, func(c ast.Node) bool {
		if c == nil || !p.spans(c, l) {
			return false
		}
		lit, ok := c.(*ast.FuncLit)
		if !ok {
			return true
		}
		if depth == 1 {
			out = append(out, lit)
		} else {
			out = append(out, p.funcLits(lit.Body, depth-1, l)...)
		}
		return false
	})
	return out
}

// spans returns true if node n starts at or before line l and ends at or after
// it.
func (p *parsedFile) spans(n ast.Node, l int) bool {
	return p.file.Line(n.Pos()) <= l && l <= p.file.Line(n.End())
}

// declFields returns the receiver and parameters of d.
func declFields(d *ast.FuncDecl) []*ast.Field {
	var fields []*ast.Field
	if d.Recv != nil {
		fields = d.Recv.List
	}
	return slices.Concat(fields, d.Type.Params.List)
}

// declDepth returns the number of function literal levels in the closure path
// that follows the name of d in name, a function name as the runtime prints
// it, at the start of name or after an inlining chain.
//
// It returns false if no or several positions in name match.
func (p *parsedFile) declDepth(d *ast.FuncDecl, name string) (int, bool) {
	depth := 0
	found := false
	for i := range len(name) {
		if i != 0 && !p.isChain(name[:i], d.Name.Name) {
			continue
		}
		rest, ok := p.cutDeclName(d, name[i:])
		if !ok || (i != 0 && rest == "") {
			continue
		}
		n, ok := closureDepth(rest)
		if !ok {
			continue
		}
		if found {
			return 0, false
		}
		found = true
		depth = n
	}
	return depth, found
}

// isChain returns true if chain, which precedes the declaration named decl in
// a function name, can be an inlining chain.
func (p *parsedFile) isChain(chain, decl string) bool {
	prev, ok := strings.CutSuffix(chain, ".")
	if !ok || strings.HasSuffix(prev, ")") {
		return false
	}
	if isCounter(strings.TrimPrefix(decl, "func")) {
		return false
	}
	_, isType := p.types[prev[strings.LastIndexByte(prev, '.')+1:]]
	return !isType
}

// cutDeclName returns s without the leading name of d.
func (p *parsedFile) cutDeclName(d *ast.FuncDecl, s string) (string, bool) {
	if d.Recv == nil {
		rest, ok := strings.CutPrefix(s, d.Name.Name)
		if ok && d.Name.Name == "init" {
			// The compiler numbers the init functions of a package: "init.0".
			sep, elem, after := cutElem(rest)
			return after, sep == '.' && isCounter(elem)
		}
		return rest, ok
	}
	if len(d.Recv.List) != 1 {
		return "", false
	}
	e, ptr := baseType(d.Recv.List[0].Type)
	id, ok := e.(*ast.Ident)
	if !ok {
		return "", false
	}
	t, ok := p.resolve(typeRef{name: id.Name, ptr: ptr})
	if !ok {
		return "", false
	}
	recv := t.name
	if t.ptr {
		recv = "(*" + recv + ")"
	}
	return strings.CutPrefix(s, recv+"."+d.Name.Name)
}

// resolve returns t resolved through the aliases declared in the file.
//
// It returns false for an alias cycle.
func (p *parsedFile) resolve(t typeRef) (typeRef, bool) {
	// Each step follows one alias; more steps than aliases is a cycle.
	for range len(p.aliases) + 1 {
		a, ok := p.aliases[t.name]
		if !ok {
			return t, true
		}
		t = typeRef{name: a.name, ptr: t.ptr || a.ptr}
	}
	return typeRef{}, false
}

// typeRef is a type name or a pointer to it: an alias target or a receiver.
type typeRef struct {
	// name is the type name.
	name string
	// ptr is true for a pointer: "type P = *T", "func (t *T) m()".
	ptr bool
}

// baseType returns the type name of a receiver or alias target expression,
// without parentheses and type arguments, and whether it is a pointer.
func baseType(e ast.Expr) (ast.Expr, bool) {
	e = ast.Unparen(e)
	s, ptr := e.(*ast.StarExpr)
	if ptr {
		e = ast.Unparen(s.X)
	}
	switch x := e.(type) {
	case *ast.IndexExpr:
		return x.X, ptr
	case *ast.IndexListExpr:
		return x.X, ptr
	}
	return e, ptr
}

// closureDepth returns the number of function literal levels in a closure
// path that the compiler appends to a function name: ".funcN" or ".N" for a
// function literal, "-rangeN" for a range-over-func loop body.
//
// It returns false for a path that is not a closure path or that ends with a
// range-over-func loop body, whose parameters are synthesized.
func closureDepth(path string) (int, bool) {
	depth := 0
	isLit := true
	for path != "" {
		var sep byte
		var elem string
		sep, elem, path = cutElem(path)
		if sep == '.' && isCounter(strings.TrimPrefix(elem, "func")) {
			depth++
			isLit = true
		} else if n, ok := strings.CutPrefix(elem, "range"); sep == '-' && ok && isCounter(n) {
			isLit = false
		} else {
			return 0, false
		}
	}
	return depth, isLit
}

// cutElem splits path, which starts with a separator, after its first element.
func cutElem(path string) (sep byte, elem, rest string) {
	if path == "" {
		return 0, "", ""
	}
	i := strings.IndexAny(path[1:], ".-") + 1
	if i == 0 {
		i = len(path)
	}
	return path[0], path[1:i], path[i:]
}

// isCounter returns true if s is a decimal number.
func isCounter(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// typeName returns the name of type expression e as written in the source,
// shortened to keep a trace readable:
//   - a qualified name drops its package: "pkg.T" is "T";
//   - a function type is "func", without its signature;
//   - a struct or interface type with fields or methods is "struct{...}" or
//     "interface{...}";
//   - a variadic "...T" is the slice "[]T" that the function receives;
//   - parentheses are dropped, except around a receive-only channel element
//     of a bidirectional channel: "chan (<-chan T)";
//   - type arguments are separated by "," as reflect prints them:
//     "Map[string,[]T]".
//   - an array length is printed by [types.ExprString]: "[2 * N]int".
//
// It returns "<unknown>" for an expression that is not a type.
func typeName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.SelectorExpr:
		return t.Sel.Name
	case *ast.ParenExpr:
		return typeName(t.X)
	case *ast.StarExpr:
		return "*" + typeName(t.X)
	case *ast.ArrayType:
		if t.Len == nil {
			return "[]" + typeName(t.Elt)
		}
		return "[" + types.ExprString(t.Len) + "]" + typeName(t.Elt)
	case *ast.Ellipsis:
		return "[]" + typeName(t.Elt)
	case *ast.MapType:
		return "map[" + typeName(t.Key) + "]" + typeName(t.Value)
	case *ast.ChanType:
		v := typeName(t.Value)
		switch t.Dir {
		case ast.SEND:
			return "chan<- " + v
		case ast.RECV:
			return "<-chan " + v
		}
		if c, ok := ast.Unparen(t.Value).(*ast.ChanType); ok && c.Dir == ast.RECV {
			// "chan <-chan T" would be "chan<- (chan T)".
			v = "(" + v + ")"
		}
		return "chan " + v
	case *ast.FuncType:
		return "func"
	case *ast.StructType:
		if len(t.Fields.List) == 0 {
			return "struct{}"
		}
		return "struct{...}"
	case *ast.InterfaceType:
		if len(t.Methods.List) == 0 {
			return "interface{}"
		}
		return "interface{...}"
	case *ast.IndexExpr:
		return typeName(t.X) + "[" + typeName(t.Index) + "]"
	case *ast.IndexListExpr:
		args := make([]string, 0, len(t.Indices))
		for _, i := range t.Indices {
			args = append(args, typeName(i))
		}
		return typeName(t.X) + "[" + strings.Join(args, ",") + "]"
	}
	return "<unknown>"
}

// extractArgumentsType returns the name of the type of each value declared by
// fields.
func extractArgumentsType(fields []*ast.Field) []string {
	var names []string
	for _, arg := range fields {
		t := typeName(arg.Type)
		mult := len(arg.Names)
		if mult == 0 {
			mult = 1
		}
		for range mult {
			names = append(names, t)
		}
	}
	return names
}

// decodeWord decodes a stack word as predeclared type t. It returns false for
// any other type.
func decodeWord(t string, v uint64) (string, bool) {
	switch t {
	case "float32":
		return strconv.FormatFloat(float64(math.Float32frombits(uint32(v&math.MaxUint32))), 'g', -1, 32), true
	case "float64":
		return strconv.FormatFloat(math.Float64frombits(v), 'g', -1, 64), true
	case "int":
		return strconv.FormatInt(signedWord(v<<(64-strconv.IntSize))>>(64-strconv.IntSize), 10), true
	case "int8":
		return strconv.FormatInt(signedWord(v<<56)>>56, 10), true
	case "int16":
		return strconv.FormatInt(signedWord(v<<48)>>48, 10), true
	case "int32", "rune":
		return strconv.FormatInt(signedWord(v<<32)>>32, 10), true
	case "int64":
		return strconv.FormatInt(signedWord(v), 10), true
	case "byte", "uint", "uint8", "uint16", "uint32", "uint64", "uintptr":
		return strconv.FormatUint(v, 10), true
	case "bool":
		return strconv.FormatBool(v != 0), true
	default:
		return "", false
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

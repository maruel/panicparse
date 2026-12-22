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
	"go/build"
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

// cacheAST is a cache of parsed Go sources and of the type declarations of
// their packages.
type cacheAST struct {
	parsed map[string]*parsedFile
	// index maps a directory to the names of its Go files, except tests, that
	// may declare each name. Every package-level type name of a valid file is
	// listed; a file can also be listed for a name it does not declare.
	index map[string]map[string][]string
	// decls maps a package-level type to the file declaring it, nil when no or
	// several files that the local build context selects declare it.
	decls map[typeKey]*parsedFile
	// goroot is the local GOROOT, to locate a standard library package.
	goroot string
	// gomods maps a local module root to its module path.
	gomods map[string]string
	// dirs maps an import path to the local directory of a package that the
	// dump executes, or "" when several directories have that import path.
	dirs map[string]string
}

// newCacheAST returns a cache that locates imported packages in the local
// GOROOT goroot, the modules gomods and the directories dirs.
func newCacheAST(goroot string, gomods, dirs map[string]string) *cacheAST {
	return &cacheAST{
		parsed: map[string]*parsedFile{},
		index:  map[string]map[string][]string{},
		decls:  map[typeKey]*parsedFile{},
		goroot: goroot,
		gomods: gomods,
		dirs:   dirs,
	}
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
			sig, err1 := p.funcSignature(&call.Func, call.Line)
			if err1 != nil {
				err = err1
				continue
			}
			if len(sig.fields) != 0 {
				call.augment(c, &sig)
			}
		}
	}
	return err
}

// typeKey identifies a package-level type by the directory and the name of
// its package and its name.
type typeKey struct {
	dir string
	// pkg is the package name, or "" to accept the package of any file of dir.
	pkg  string
	name string
}

// declaration returns the declaration of type k and the file declaring it,
// among the Go files of the directory that the local build context selects,
// except tests. It reads and indexes the files of a directory once, and
// parses only the files that the index lists for the name.
func (c *cacheAST) declaration(k typeKey) (*parsedFile, *ast.TypeSpec) {
	p, ok := c.decls[k]
	if !ok {
		idx, ok := c.index[k.dir]
		if !ok {
			idx = map[string][]string{}
			entries, _ := os.ReadDir(k.dir)
			for _, e := range entries {
				n := e.Name()
				if e.IsDir() || !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
					continue
				}
				/* #nosec G304 */
				if src, err := os.ReadFile(k.dir + "/" + n); err == nil {
					for _, t := range declaredTypes(src) {
						idx[t] = append(idx[t], n)
					}
				}
			}
			c.index[k.dir] = idx
		}
		n := 0
		for _, f := range idx[k.name] {
			if ok, err := build.Default.MatchFile(k.dir, f); err != nil || !ok {
				continue
			}
			f = k.dir + "/" + f
			_ = c.loadFile(f)
			if q := c.parsed[f]; q != nil && (k.pkg == "" || q.parsed.Name.Name == k.pkg) && q.types[k.name] != nil {
				p = q
				n++
			}
		}
		if n != 1 {
			p = nil
		}
		c.decls[k] = p
	}
	if p == nil {
		return nil, nil
	}
	return p, p.types[k.name]
}

// declaredTypes returns a superset of the names of the types that Go source
// src declares at package level: every name of a valid file, possibly with
// other identifiers. It skips comments and literals and tracks nesting,
// without allocating per token. The keyword "type" carries across newlines
// and comments, since Go inserts no semicolon after it. Inside "type (", it
// takes the first identifier after "(", ";" or a line break as a name, which
// includes the continuation line of a specification split across lines.
func declaredTypes(src []byte) []string {
	var names []string
	// depth is the nesting of parentheses, brackets and braces.
	depth := 0
	// group is true inside "type (".
	group := false
	// spec is true when the next identifier starts a type specification;
	// typ is true right after the keyword "type" at package level.
	spec, typ := false, false
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			continue
		case c == '\n' || c == ';':
			spec = group && depth == 1
			typ = typ && c == '\n'
			continue
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			n := bytes.IndexByte(src[i:], '\n')
			if n < 0 {
				return names
			}
			i += n - 1
			continue
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			n := bytes.Index(src[i+2:], []byte("*/"))
			if n < 0 {
				return names
			}
			if bytes.IndexByte(src[i+2:i+2+n], '\n') >= 0 {
				spec = group && depth == 1
			}
			i += n + 3
			continue
		case c == '"' || c == '\'' || c == '`':
			for i++; i < len(src) && src[i] != c; i++ {
				if src[i] == '\\' && c != '`' {
					i++
				}
			}
		case c == '(' && typ:
			group = true
			depth++
			spec, typ = true, false
			continue
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			depth--
			group = group && depth != 0
		case c == '_' || c >= 0x80 || ('a' <= c|0x20 && c|0x20 <= 'z'):
			j := i
			for j < len(src) && (src[j] == '_' || src[j] >= 0x80 || ('a' <= src[j]|0x20 && src[j]|0x20 <= 'z') || ('0' <= src[j] && src[j] <= '9')) {
				j++
			}
			id := src[i:j]
			i = j - 1
			if spec || typ {
				names = append(names, string(id))
				spec, typ = false, false
				continue
			}
			typ = depth == 0 && string(id) == "type"
			continue
		}
		spec, typ = false, false
	}
	return names
}

// importDir returns the local directory of the package with import path p, or
// "" when it cannot be located: a directory of the dump, then a module, then
// the standard library.
func (c *cacheAST) importDir(p string) string {
	if d, ok := c.dirs[p]; ok {
		return d
	}
	dir := ""
	best := -1
	for root, mod := range c.gomods {
		rest, ok := strings.CutPrefix(p, mod)
		if !ok || (rest != "" && rest[0] != '/') || len(mod) < best {
			continue
		}
		if len(mod) == best {
			// Two modules have this path.
			dir = ""
			continue
		}
		best = len(mod)
		dir = root + rest
	}
	if best != -1 {
		return dir
	}
	if first, _, _ := strings.Cut(p, "/"); c.goroot != "" && !strings.Contains(first, ".") {
		return c.goroot + "/src/" + p
	}
	return ""
}

// lookup returns the declaration of type name in the package of file f: in f,
// else in another file of its directory.
func (c *cacheAST) lookup(f *parsedFile, name string) (*parsedFile, *ast.TypeSpec) {
	if s := f.types[name]; s != nil {
		return f, s
	}
	n := f.file.Name()
	return c.declaration(typeKey{dir: n[:max(strings.LastIndexByte(n, '/'), 0)], pkg: f.parsed.Name.Name, name: name})
}

// imported returns the declaration of exported type name of the package that
// file f imports as pkg.
func (c *cacheAST) imported(f *parsedFile, pkg, name string) (*parsedFile, *ast.TypeSpec) {
	p, n := f.importOf(pkg)
	if p == "" {
		return nil, nil
	}
	dir := c.importDir(p)
	if dir == "" {
		return nil, nil
	}
	return c.declaration(typeKey{dir: dir, pkg: n, name: name})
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
	parsed, err := parser.ParseFile(fset, fileName, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return fmt.Errorf("failed to parse %w", err)
	}
	c.parsed[fileName] = newParsedFile(fset, parsed)
	return nil
}

// value returns a decoded as a value of type e declared in env.
//
// A value prints as Go source would convert it: "7" for an int, "I(7)" for a
// named integer type I, "*T(0xc000010000)" for a pointer. A string or slice
// prints its pointer and length, an interface its two words or "error(nil)".
// A struct or an array prints its fields or elements positionally, each
// decoded by its own type: "T{42, true, string(0x4a1c0b, len=3), 1.5}".
//
// A word that the runtime did not print is "_". A word that it marked stale is
// not decoded: it is its name or hexadecimal value followed by "?", e.g.
// "string(0x4830f5, len=0x0?)". A complex number with such a half prints both
// halves as words, e.g. "complex128{0x3ff0000000000000, 0x0?}". It returns
// false when e cannot be resolved or a does not have the layout of e.
func (c *cacheAST) value(env typeEnv, e ast.Expr, a *Arg) (string, bool) {
	name := typeName(e)
	env, u, ok := c.underlying(env, e)
	if !ok {
		return "", false
	}
	switch t := u.(type) {
	case *ast.Ident:
		switch t.Name {
		case "any", "error":
			return a.iface(name)
		case "string":
			if w, ok := a.words(2); ok {
				return fmt.Sprintf("%s(%s, len=%s)", name, w[0].wordName(), w[1].count()), true
			}
			return "", false
		case "complex64", "complex128":
			w, ok := a.words(2)
			switch {
			case !ok:
				return "", false
			case !w[0].known() || !w[1].known():
				return a.raw(name), true
			case t.Name == "complex64":
				v := complex(math.Float32frombits(uint32(w[0].Value&math.MaxUint32)), math.Float32frombits(uint32(w[1].Value&math.MaxUint32)))
				return name + strconv.FormatComplex(complex128(v), 'g', -1, 64), true
			default:
				v := complex(math.Float64frombits(w[0].Value), math.Float64frombits(w[1].Value))
				return name + strconv.FormatComplex(v, 'g', -1, 128), true
			}
		}
		if a.IsAggregate {
			return "", false
		}
		s, ok := decodeWord(t.Name, a.Value)
		if !a.known() {
			s = a.wordName()
		}
		if !ok || name == t.Name {
			return s, ok
		}
		return name + "(" + s + ")", true
	case *ast.InterfaceType:
		return a.iface(name)
	case *ast.Ellipsis:
		return a.slice(name)
	case *ast.ArrayType:
		if t.Len == nil {
			return a.slice(name)
		}
		if !a.IsAggregate || a.Fields.Elided {
			return "", false
		}
		if l, ok := t.Len.(*ast.BasicLit); ok {
			if n, err := strconv.ParseInt(l.Value, 0, 64); err == nil && n != int64(len(a.Fields.Values)) {
				return "", false
			}
		}
		elems := make([]string, len(a.Fields.Values))
		for i := range a.Fields.Values {
			if elems[i], ok = c.value(env, t.Elt, &a.Fields.Values[i]); !ok {
				return "", false
			}
		}
		return name + "{" + strings.Join(elems, ", ") + "}", true
	case *ast.StructType:
		if !a.IsAggregate || a.Fields.Elided {
			return "", false
		}
		v := a.Fields.Values
		fields := make([]string, 0, len(v))
		for _, f := range t.Fields.List {
			for range max(len(f.Names), 1) {
				i := len(fields)
				if i == len(v) {
					return "", false
				}
				s, ok := c.value(env, f.Type, &v[i])
				if !ok {
					return "", false
				}
				fields = append(fields, s)
			}
		}
		if len(fields) != len(v) {
			return "", false
		}
		return name + "{" + strings.Join(fields, ", ") + "}", true
	case *ast.StarExpr, *ast.MapType, *ast.ChanType, *ast.FuncType, *ast.SelectorExpr:
		if a.IsAggregate {
			return "", false
		}
		return name + "(" + a.wordName() + ")", true
	}
	return "", false
}

// maxHops bounds the declarations followed from a type name to its
// underlying type, against a cycle in sources that do not compile.
const maxHops = 16

// underlying returns the type literal, predeclared type name or
// "unsafe.Pointer" that e denotes in env, and the scope of that expression.
//
// It follows type names declared in the package of env and in the packages it
// imports, without substituting type arguments. It returns false for a type
// parameter, a type declared in a function body or a name it cannot locate.
//
// A predeclared type name is shadowed only by a declaration in the same file.
func (c *cacheAST) underlying(env typeEnv, e ast.Expr) (typeEnv, ast.Expr, bool) {
	for range maxHops {
		var f *parsedFile
		var s *ast.TypeSpec
		switch t := ast.Unparen(e).(type) {
		case *ast.Ident:
			if slices.Contains(env.opaque, t.Name) {
				return env, nil, false
			}
			if _, ok := env.file.types[t.Name]; !ok {
				if _, ok := types.Universe.Lookup(t.Name).(*types.TypeName); ok {
					return env, t, true
				}
			}
			f, s = c.lookup(env.file, t.Name)
		case *ast.SelectorExpr:
			x, ok := t.X.(*ast.Ident)
			if !ok {
				return env, nil, false
			}
			if p, _ := env.file.importOf(x.Name); p == "unsafe" && t.Sel.Name == "Pointer" {
				return env, t, true
			}
			f, s = c.imported(env.file, x.Name, t.Sel.Name)
		case *ast.IndexExpr:
			e = t.X
			continue
		case *ast.IndexListExpr:
			e = t.X
			continue
		default:
			return env, t, true
		}
		if s == nil {
			return env, nil, false
		}
		env = typeEnv{file: f, opaque: fieldNames(s.TypeParams)}
		e = s.Type
	}
	return env, nil, false
}

// parsedFile is a processed Go source file.
type parsedFile struct {
	file   *token.File
	parsed *ast.File
	// linknames maps the name the runtime prints, "pkg.name", to the local
	// name of a function declared under a "//go:linkname local pkg.name"
	// directive, e.g. "time.Sleep" to "timeSleep" in package runtime.
	linknames map[string]string
	// types maps the type names declared at package level in the file to
	// their declaration.
	types map[string]*ast.TypeSpec
	// aliases maps each alias declared in the file to its target, to match a
	// method declared on an alias with the aliased type the runtime prints.
	aliases map[string]typeRef
}

// newParsedFile returns the parsedFile of f, parsed with comments into fset.
func newParsedFile(fset *token.FileSet, f *ast.File) *parsedFile {
	p := &parsedFile{
		file:    fset.File(f.Pos()),
		parsed:  f,
		types:   map[string]*ast.TypeSpec{},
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
			p.types[ts.Name.Name] = ts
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

// funcSignature returns the declaration of the function f executing line l,
// or a signature without fields when none matches.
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
func (p *parsedFile) funcSignature(f *Func, l int) (signature, error) {
	if n := p.file.LineCount(); l > n {
		// The sources on disk do not match the sources used to build the binary.
		return signature{}, fmt.Errorf("line %d is over line count of %d", l, n)
	}
	name := f.Name
	if local, ok := p.linknames[f.Complete]; ok {
		name = local
	}
	name = cutTypeArgs(name)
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
			return signature{}, nil
		}
		scope = d
		depth = n
	}
	if scope == nil {
		return signature{}, nil
	}
	if d, ok := scope.(*ast.FuncDecl); ok && depth == 0 {
		return p.declSignature(d), nil
	}
	lits := p.funcLits(scope, depth, l)
	if len(lits) != 1 {
		return signature{}, nil
	}
	return signature{fields: lits[0].Type.Params.List, env: typeEnv{file: p, opaque: opaqueNames(scope)}}, nil
}

// declSignature returns the signature of d.
func (p *parsedFile) declSignature(d *ast.FuncDecl) signature {
	s := signature{fields: d.Type.Params.List, env: typeEnv{file: p, opaque: opaqueNames(d)}}
	if d.Recv != nil {
		s.fields = slices.Concat(d.Recv.List, s.fields)
		s.dict = d.Type.TypeParams != nil || len(recvTypeParams(d)) != 0
	}
	return s
}

// importOf returns the import path of the package that p imports as pkg and
// its package name, or "" when no or several imports match.
//
// The package name of an import without an alias is its last path element, or
// the element before a major version suffix "/v2". It is "" for an import with
// an alias, which identifies the package alone.
func (p *parsedFile) importOf(pkg string) (imp, name string) {
	for _, s := range p.parsed.Imports {
		v, err := strconv.Unquote(s.Path.Value)
		if err != nil {
			continue
		}
		elems := strings.Split(v, "/")
		n := elems[len(elems)-1]
		if len(elems) > 1 && len(n) > 1 && n[0] == 'v' && isCounter(n[1:]) {
			n = elems[len(elems)-2]
		}
		local := n
		if s.Name != nil {
			local = s.Name.Name
			n = ""
		}
		if local != pkg {
			continue
		}
		if imp != "" {
			return "", ""
		}
		imp = v
		name = n
	}
	return imp, name
}

// signature is the declaration of the function that a call executes.
type signature struct {
	// fields are the receiver then the parameters, in the order the runtime
	// prints them.
	fields []*ast.Field
	// env is the scope of the field types.
	env typeEnv
	// dict is true when the runtime prints the instantiation dictionary in the
	// receiver slot: a method of a generic type or a generic method.
	dict bool
}

// typeEnv is the scope of a type expression.
type typeEnv struct {
	// file declares the expression.
	file *parsedFile
	// opaque are the names that do not denote a package-level type: type
	// parameters and types declared in a function body.
	opaque []string
}

// opaqueNames returns the type parameters of declaration d and of its
// receiver, and the names of the types declared in its body.
func opaqueNames(d ast.Decl) []string {
	var names []string
	if f, ok := d.(*ast.FuncDecl); ok {
		names = fieldNames(f.Type.TypeParams)
		for _, e := range recvTypeParams(f) {
			if id, ok := e.(*ast.Ident); ok {
				names = append(names, id.Name)
			}
		}
	}
	ast.Inspect(d, func(n ast.Node) bool {
		if s, ok := n.(*ast.TypeSpec); ok {
			names = append(names, s.Name.Name)
		}
		return true
	})
	return names
}

// fieldNames returns the names that l declares.
func fieldNames(l *ast.FieldList) []string {
	if l == nil {
		return nil
	}
	var names []string
	for _, f := range l.List {
		for _, n := range f.Names {
			names = append(names, n.Name)
		}
	}
	return names
}

// recvTypeParams returns the type parameters of the receiver of d: "E" in
// "func (g *G[E]) f()".
func recvTypeParams(d *ast.FuncDecl) []ast.Expr {
	if d.Recv == nil || len(d.Recv.List) != 1 {
		return nil
	}
	e := ast.Unparen(d.Recv.List[0].Type)
	if s, ok := e.(*ast.StarExpr); ok {
		e = ast.Unparen(s.X)
	}
	switch x := e.(type) {
	case *ast.IndexExpr:
		return []ast.Expr{x.Index}
	case *ast.IndexListExpr:
		return x.Indices
	}
	return nil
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

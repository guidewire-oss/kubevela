/*
Copyright 2026 The KubeVela Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package clusterinfo

import (
	"fmt"
	"sort"
	"strings"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/format"
	"cuelang.org/go/cue/parser"
	"cuelang.org/go/cue/token"
)

// Fields returns the regular fields a template.parameter value declares,
// optional ones included, sorted.
func Fields(param cue.Value) ([]string, error) {
	if !param.Exists() {
		return nil, nil
	}
	it, err := param.Fields(cue.Optional(true))
	if err != nil {
		return nil, fmt.Errorf("template.parameter must be a struct: %w", err)
	}
	var out []string
	for it.Next() {
		sel := it.Selector()
		if sel.LabelType() != cue.StringLabel {
			continue
		}
		out = append(out, sel.Unquoted())
	}
	sort.Strings(out)
	return out, nil
}

// Redeclared returns the fields ext, an extension's template.parameter,
// declares that base, the cluster-info template's, declares too. An extension
// only adds fields: the base's belong to the base.
func Redeclared(base, ext cue.Value) ([]string, error) {
	baseFields, err := Fields(base)
	if err != nil {
		return nil, err
	}
	extFields, err := Fields(ext)
	if err != nil {
		return nil, err
	}
	declared := map[string]bool{}
	for _, f := range baseFields {
		declared[f] = true
	}
	var out []string
	for _, f := range extFields {
		if declared[f] {
			out = append(out, f)
		}
	}
	return out, nil
}

// RedeclaredError is the refusal of an extension that redeclares base fields.
func RedeclaredError(extension string, fields []string) error {
	return fmt.Errorf("config template %s/%s extends %s/%s and may only add fields; it redeclares %s, which the base declares",
		Namespace(), extension, Namespace(), Name, strings.Join(fields, ", "))
}

// Combine returns base, the cluster-info template's CUE, with ext, the
// extension's template.parameter, unified into its template.parameter, and the
// parameter closed to the fields the two declare, so a property neither
// declares is refused. baseParam is base's template.parameter. ext may not
// exist, which closes the base to its own fields.
func Combine(base string, baseParam, ext cue.Value, extension string) (string, error) {
	if redeclared, err := Redeclared(baseParam, ext); err != nil {
		return "", err
	} else if len(redeclared) > 0 {
		return "", RedeclaredError(extension, redeclared)
	}
	file, err := parser.ParseFile(Name+".cue", base, parser.ParseComments)
	if err != nil {
		return "", fmt.Errorf("parse config template %s/%s: %w", Namespace(), Name, err)
	}
	allowed, err := Fields(baseParam)
	if err != nil {
		return "", err
	}
	if ext.Exists() {
		imports, expr, err := syntaxOf(ext)
		if err != nil {
			return "", fmt.Errorf("config template %s/%s: %w", Namespace(), extension, err)
		}
		addImports(file, imports)
		file.Decls = append(file.Decls, parameterField(expr))
		extFields, err := Fields(ext)
		if err != nil {
			return "", err
		}
		allowed = append(allowed, extFields...)
		sort.Strings(allowed)
	}
	file.Decls = append(file.Decls, parameterField(closedTo(allowed)))
	out, err := format.Node(file)
	if err != nil {
		return "", fmt.Errorf("format config template %s/%s: %w", Namespace(), Name, err)
	}
	return string(out), nil
}

// syntaxOf returns v as an expression, with its references resolved, and the
// imports it still needs.
func syntaxOf(v cue.Value) ([]*ast.ImportSpec, ast.Expr, error) {
	switch n := v.Syntax(cue.ResolveReferences(true), cue.Optional(true), cue.Docs(true)).(type) {
	case ast.Expr:
		return nil, n, nil
	case *ast.File:
		var imports []*ast.ImportSpec
		var elts []ast.Decl
		for _, d := range n.Decls {
			switch d := d.(type) {
			case *ast.ImportDecl:
				imports = append(imports, d.Specs...)
			case *ast.Package:
			default:
				elts = append(elts, d)
			}
		}
		return imports, &ast.StructLit{Elts: elts}, nil
	default:
		return nil, nil, fmt.Errorf("template.parameter has no CUE syntax")
	}
}

// addImports adds the imports file does not have yet after its own.
func addImports(file *ast.File, specs []*ast.ImportSpec) {
	have := map[string]bool{}
	at := 0
	for i, d := range file.Decls {
		switch d := d.(type) {
		case *ast.Package:
			at = i + 1
		case *ast.ImportDecl:
			for _, s := range d.Specs {
				have[s.Path.Value] = true
			}
			at = i + 1
		}
	}
	var add []*ast.ImportSpec
	for _, s := range specs {
		if !have[s.Path.Value] {
			have[s.Path.Value] = true
			add = append(add, s)
		}
	}
	if len(add) == 0 {
		return
	}
	decls := append([]ast.Decl{}, file.Decls[:at]...)
	decls = append(decls, &ast.ImportDecl{Specs: add})
	file.Decls = append(decls, file.Decls[at:]...)
}

// parameterField is template: parameter: v.
func parameterField(v ast.Expr) ast.Decl {
	return &ast.Field{
		Label: ast.NewIdent("template"),
		Value: ast.NewStruct(&ast.Field{Label: ast.NewIdent("parameter"), Value: v}),
	}
}

// closedTo is close({"f"?: _, ...}) over fields: unified with the parameter, it
// allows those fields and refuses every other.
func closedTo(fields []string) ast.Expr {
	elts := make([]interface{}, 0, len(fields))
	for _, f := range fields {
		elts = append(elts, &ast.Field{Label: ast.NewString(f), Constraint: token.OPTION, Value: ast.NewIdent("_")})
	}
	return ast.NewCall(ast.NewIdent("close"), ast.NewStruct(elts...))
}

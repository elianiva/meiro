package playerjs

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/dop251/goja"
	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/parser"
)

const (
	trimmedSuffix = ".trimmed.js"
	stub          = "throw _meiro()"
)

func trimmedName(hash string, sts int) string {
	return fmt.Sprintf("%s-%d%s", hash, sts, trimmedSuffix)
}

// trim returns script without the bodies of the functions that solving sample
// challenges never calls. A stub in their place reports when another challenge
// does call one, and then the whole player answers instead, so a trimmed player
// gives the same answers.
func trim(hash string, sts int, script string) (string, error) {
	bodies, err := functionBodies(script)
	if err != nil {
		return "", fmt.Errorf("playerjs: trim player %s: %w", hash, err)
	}
	var marked strings.Builder
	at := 0
	byStart := slices.Clone(bodies)
	slices.SortFunc(byStart, func(a, b *body) int { return cmp.Compare(a.start, b.start) })
	for i, b := range byStart {
		marked.WriteString(script[at:b.start])
		fmt.Fprintf(&marked, ";_meiro(%d);", i)
		at = b.start
	}
	marked.WriteString(script[at:])
	whole, err := compile(hash, sts, marked.String(), func(call goja.FunctionCall) goja.Value {
		byStart[call.Argument(0).ToInteger()].ran = true
		return goja.Undefined()
	})
	if err != nil {
		return "", err
	}
	want := sampleAnswers(whole)

	var kept strings.Builder
	at = 0
	for _, b := range bodies {
		if b.ran || b.open < at || b.end-b.open <= len(stub) {
			continue
		}
		kept.WriteString(script[at:b.open])
		kept.WriteString(stub)
		at = b.end
	}
	kept.WriteString(script[at:])
	trimmed, err := compileTrimmed(hash, sts, kept.String())
	if err != nil {
		return "", err
	}
	if got := sampleAnswers(trimmed); trimmed.cut || !slices.Equal(got, want) {
		return "", fmt.Errorf("playerjs: the trimmed player %s answers differently", hash)
	}
	return kept.String(), nil
}

func compileTrimmed(hash string, sts int, script string) (*Player, error) {
	cut := false
	report := func() { cut = true }
	player, err := compile(hash, sts, script, func(goja.FunctionCall) goja.Value {
		report()
		return goja.Undefined()
	})
	if err != nil {
		return nil, err
	}
	if cut {
		return nil, fmt.Errorf("playerjs: player %s starts with a function its trimmed copy lacks", hash)
	}
	report = func() { player.cut = true }
	return player, nil
}

// loadTrimmed compiles the saved trimmed copy of a player.
func loadTrimmed(dir, hash string) (*Player, error) {
	path, sts, ok := savedPath(dir, hash)
	if !ok {
		return nil, os.ErrNotExist
	}
	script, err := os.ReadFile(strings.TrimSuffix(path, ".js") + trimmedSuffix)
	if err != nil {
		return nil, err
	}
	player, err := compileTrimmed(hash, sts, string(script))
	if err != nil {
		return nil, err
	}
	player.full = func() (*Player, error) {
		script, sts, ok := loadSaved(dir, hash)
		if !ok {
			return nil, errors.New("playerjs: the saved player " + hash + " is gone")
		}
		return compile(hash, sts, script, nil)
	}
	return player, nil
}

// loadNewest returns the most recently used player that is ready to load, or nil.
func loadNewest(dir string) *Player {
	if dir == "" {
		return nil
	}
	for _, path := range savedPlayers(dir) {
		hash, _, _ := strings.Cut(filepath.Base(path), "-")
		if player, err := loadTrimmed(dir, hash); err == nil {
			return player
		}
	}
	return nil
}

// prepareTrimmed trims script, saves the result and loads it.
func prepareTrimmed(dir, hash string, sts int, script string) (player *Player, err error) {
	defer func() {
		if r := recover(); r != nil {
			player, err = nil, fmt.Errorf("playerjs: trim player %s: %v", hash, r)
		}
	}()
	trimmed, err := trim(hash, sts, script)
	if err != nil {
		return nil, err
	}
	if err := save(dir, trimmedName(hash, sts), trimmed); err != nil {
		return nil, err
	}
	return loadTrimmed(dir, hash)
}

// sampleAnswers solves challenges of the lengths YouTube uses, about 16
// characters for n and 100 for a signature.
func sampleAnswers(p *Player) []string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	var answers []string
	for i := range 8 {
		start := i * 6
		n, _ := p.run("n", alphabet[start:start+12+i])
		sig, _ := p.run("sig", alphabet[start:]+alphabet[:36+i])
		answers = append(answers, n, sig)
	}
	return answers
}

// body is where a function's braces enclose script[open:end], and where its
// statements start after directives such as "use strict".
type body struct {
	open, start, end int
	ran              bool
}

var astPackage = reflect.TypeFor[ast.Program]().PkgPath()

// functionBodies lists every function body in script, outer ones first. The
// parser has no walker, so this visits its tree by reflection.
func functionBodies(script string) ([]*body, error) {
	program, err := parser.ParseFile(nil, "", script, 0, parser.WithDisableSourceMaps)
	if err != nil {
		return nil, err
	}
	var bodies []*body
	add := func(block *ast.BlockStatement) {
		b := &body{open: int(block.LeftBrace), start: int(block.LeftBrace), end: int(block.RightBrace) - 1}
		for _, statement := range block.List {
			expression, ok := statement.(*ast.ExpressionStatement)
			if !ok {
				break
			}
			if _, ok := expression.Expression.(*ast.StringLiteral); !ok {
				break
			}
			b.start = int(statement.Idx1()) - 1
		}
		bodies = append(bodies, b)
	}
	seen := make(map[any]bool)
	var visit func(reflect.Value)
	visit = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Interface:
			visit(v.Elem())
		case reflect.Pointer:
			if v.IsNil() || seen[v.Interface()] || v.Type().Elem().PkgPath() != astPackage {
				return
			}
			seen[v.Interface()] = true
			switch node := v.Interface().(type) {
			case *ast.FunctionLiteral:
				add(node.Body)
			case *ast.ArrowFunctionLiteral:
				if block, ok := node.Body.(*ast.BlockStatement); ok {
					add(block)
				}
			}
			visit(v.Elem())
		case reflect.Slice:
			for i := range v.Len() {
				visit(v.Index(i))
			}
		case reflect.Struct:
			for i := range v.NumField() {
				if v.Type().Field(i).IsExported() {
					visit(v.Field(i))
				}
			}
		}
	}
	visit(reflect.ValueOf(program.Body))
	slices.SortFunc(bodies, func(a, b *body) int { return cmp.Compare(a.open, b.open) })
	return bodies, nil
}

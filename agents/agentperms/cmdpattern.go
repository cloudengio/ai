// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentperms

import (
	"fmt"
	"regexp"
	"regexp/syntax"
	"strings"

	"cloudeng.io/cmdutil/permissions"
)

// PatternWord is one token of a command pattern.
type PatternWord struct {
	Lit   string // the literal token, if IsLit.
	RE    string // a regular expression for the whole token.
	IsLit bool
	node  *syntax.Regexp
}

// Node returns the parsed syntax tree for this token.
func (w PatternWord) Node() *syntax.Regexp {
	return w.node
}

// CommandPattern is a command match expressed as a sequence of leading tokens.
type CommandPattern struct {
	Words []PatternWord
	// Exact is true if no further tokens are allowed.
	Exact bool
	// Partial is true if the last word need only match the start of a token.
	Partial bool
}

// ParseActionMatch parses an ActionMatch into a CommandPattern.
func ParseActionMatch(m permissions.ActionMatch) (CommandPattern, error) {
	if m.Program != "" || m.Args != nil {
		return parseCommandTokens(m)
	}
	return parseCommandRegex(m.Command)
}

// parseCommandTokens parses a program and per-token argument match.
func parseCommandTokens(m permissions.ActionMatch) (CommandPattern, error) {
	cmd := CommandPattern{Exact: m.Args != nil}
	for _, t := range append([]string{m.Program}, m.Args...) {
		re, err := syntax.Parse(t, syntax.Perl)
		if err != nil {
			return cmd, err
		}
		subs := concatSubs(re.Simplify())
		if len(subs) > 0 && subs[0].Op == syntax.OpBeginText {
			subs = subs[1:]
		}
		if len(subs) > 0 && subs[len(subs)-1].Op == syntax.OpEndText {
			subs = subs[:len(subs)-1]
		}
		if len(subs) == 0 {
			return cmd, fmt.Errorf("empty token regex %q", t)
		}
		cmd.Words = append(cmd.Words, newPatternWord(subs))
	}
	return cmd, nil
}

// parseCommandRegex parses a regular expression for the whole command line.
// It must be anchored at the start and consist of tokens separated by
// whitespace, optionally followed by $, \b or .* to indicate whether further
// tokens are allowed.
func parseCommandRegex(expr string) (CommandPattern, error) {
	re, err := syntax.Parse(strings.TrimSpace(expr), syntax.Perl)
	if err != nil {
		return CommandPattern{}, err
	}
	subs := concatSubs(re.Simplify())
	if len(subs) == 0 || subs[0].Op != syntax.OpBeginText {
		return CommandPattern{}, fmt.Errorf("regex %q must start with ^, and not be an alternation, since rules match from the start of a command", expr)
	}
	subs = splitLiterals(subs[1:])
	p := &commandRegexParser{expr: expr}
	for i, n := range subs {
		done, err := p.next(n, subs[i+1:])
		if err != nil {
			return p.cmd, err
		}
		if done {
			return p.cmd, p.finish()
		}
	}
	// No terminator: the last word need only match the start of a token,
	// unless it was ended by whitespace or \b.
	p.cmd.Partial = !p.ended
	return p.cmd, p.finish()
}

// commandRegexParser splits the nodes of a command regex into words.
type commandRegexParser struct {
	expr  string
	cmd   CommandPattern
	word  []*syntax.Regexp // the nodes of the current word.
	ended bool             // a separator or \b has ended the current word.
}

// next processes node n, which is followed by rest, and reports whether n
// ends the regex.
func (p *commandRegexParser) next(n *syntax.Regexp, rest []*syntax.Regexp) (bool, error) {
	switch {
	case isSeparator(n):
		p.ended = true
		return false, p.endWord()
	case n.Op == syntax.OpWordBoundary && len(p.word) > 0:
		if !canEndWord(rest) {
			return false, fmt.Errorf("regex %q: \\b must be followed by whitespace, .* or the end of the regex", p.expr)
		}
		p.ended = true
		return false, p.endWord()
	case isAnyRest(n) || isOptionalArgs(n):
		// .* or (\s+.*)?, optionally followed by $, must end the regex.
		if len(rest) > 1 || len(rest) == 1 && rest[0].Op != syntax.OpEndText {
			return false, fmt.Errorf("regex %q: .* is only supported at the end", p.expr)
		}
		p.cmd.Partial = isAnyRest(n) && !p.ended
		return true, nil
	case n.Op == syntax.OpEndText && len(rest) == 0:
		p.cmd.Exact = true
		return true, nil
	}
	p.ended = false
	p.word = append(p.word, n)
	return false, nil
}

// canEndWord reports whether rest may follow \b at the end of a word.
func canEndWord(rest []*syntax.Regexp) bool {
	if len(rest) == 0 {
		return true
	}
	n := rest[0]
	return isSeparator(n) || isAnyRest(n) || isOptionalArgs(n) || n.Op == syntax.OpEndText
}

func (p *commandRegexParser) endWord() error {
	if len(p.word) == 0 {
		return nil
	}
	w := newPatternWord(p.word)
	p.word = nil
	if CanMatch(w.node, " \t\n") {
		return fmt.Errorf("regex %q: %q may match whitespace, which cannot be expressed since rules match whole tokens", p.expr, w.RE)
	}
	if hasZeroWidth(w.node) {
		return fmt.Errorf("regex %q: %q contains an anchor or \\b that cannot be expressed", p.expr, w.RE)
	}
	p.cmd.Words = append(p.cmd.Words, w)
	return nil
}

func (p *commandRegexParser) finish() error {
	if err := p.endWord(); err != nil {
		return err
	}
	if len(p.cmd.Words) == 0 {
		return fmt.Errorf("regex %q does not match a command", p.expr)
	}
	return nil
}

// splitLiterals splits literals that contain spaces into separate literals
// for the words and the spaces between them.
func splitLiterals(subs []*syntax.Regexp) []*syntax.Regexp {
	var out []*syntax.Regexp
	for _, n := range subs {
		if n.Op != syntax.OpLiteral || !strings.ContainsAny(string(n.Rune), " \t") {
			out = append(out, n)
			continue
		}
		var run []rune
		flush := func() {
			if len(run) > 0 {
				out = append(out, &syntax.Regexp{Op: syntax.OpLiteral, Flags: n.Flags, Rune: run})
				run = nil
			}
		}
		for _, r := range n.Rune {
			if r == ' ' || r == '\t' {
				flush()
				out = append(out, &syntax.Regexp{Op: syntax.OpLiteral, Rune: []rune{r}})
				continue
			}
			run = append(run, r)
		}
		flush()
	}
	return out
}

func newPatternWord(nodes []*syntax.Regexp) PatternWord {
	var node *syntax.Regexp
	if len(nodes) == 1 {
		node = nodes[0]
	} else {
		node = &syntax.Regexp{Op: syntax.OpConcat, Sub: nodes}
	}
	w := PatternWord{node: node, RE: node.String()}
	if lit, ok := literalOf(node); ok {
		w.Lit, w.IsLit = lit, true
		w.RE = regexp.QuoteMeta(lit)
	}
	return w
}

func concatSubs(re *syntax.Regexp) []*syntax.Regexp {
	re = uncapture(re)
	switch re.Op {
	case syntax.OpConcat:
		return re.Sub
	case syntax.OpEmptyMatch:
		return nil
	}
	return []*syntax.Regexp{re}
}

func uncapture(re *syntax.Regexp) *syntax.Regexp {
	for re.Op == syntax.OpCapture {
		re = re.Sub[0]
	}
	return re
}

// isSeparator reports whether re matches one or more whitespace characters
// and nothing else.
func isSeparator(re *syntax.Regexp) bool {
	re = uncapture(re)
	switch re.Op {
	case syntax.OpPlus:
		return isWhitespaceChar(re.Sub[0])
	case syntax.OpLiteral:
		return re.Flags&syntax.FoldCase == 0 && strings.TrimSpace(string(re.Rune)) == ""
	}
	return isWhitespaceChar(re)
}

func isWhitespaceChar(re *syntax.Regexp) bool {
	re = uncapture(re)
	switch re.Op {
	case syntax.OpLiteral:
		return len(re.Rune) == 1 && strings.ContainsRune(" \t", re.Rune[0])
	case syntax.OpCharClass:
		for i := 0; i < len(re.Rune); i += 2 {
			for r := re.Rune[i]; r <= re.Rune[i+1]; r++ {
				if !strings.ContainsRune(" \t\n\v\f\r", r) {
					return false
				}
			}
		}
		return true
	}
	return false
}

// isAnyRest reports whether re is .*
func isAnyRest(re *syntax.Regexp) bool {
	re = uncapture(re)
	return re.Op == syntax.OpStar &&
		(re.Sub[0].Op == syntax.OpAnyChar || re.Sub[0].Op == syntax.OpAnyCharNotNL)
}

// isOptionalArgs reports whether re is (\s+.*)? or (\s.*)?
func isOptionalArgs(re *syntax.Regexp) bool {
	re = uncapture(re)
	if re.Op != syntax.OpQuest {
		return false
	}
	subs := concatSubs(re.Sub[0])
	return len(subs) == 2 && isSeparator(subs[0]) && isAnyRest(subs[1])
}

// literalOf returns the string matched by re if it matches exactly one.
func literalOf(re *syntax.Regexp) (string, bool) {
	re = uncapture(re)
	switch re.Op {
	case syntax.OpLiteral:
		return string(re.Rune), re.Flags&syntax.FoldCase == 0
	case syntax.OpConcat:
		var b strings.Builder
		for _, s := range re.Sub {
			lit, ok := literalOf(s)
			if !ok {
				return "", false
			}
			b.WriteString(lit)
		}
		return b.String(), true
	}
	return "", false
}

// CanMatch reports whether re can match any of the characters in chars.
func CanMatch(re *syntax.Regexp, chars string) bool {
	switch re.Op {
	case syntax.OpAnyChar:
		return true
	case syntax.OpAnyCharNotNL:
		return strings.ContainsFunc(chars, func(r rune) bool { return r != '\n' })
	case syntax.OpLiteral:
		for _, r := range re.Rune {
			if re.Flags&syntax.FoldCase != 0 {
				if strings.ContainsFunc(chars, func(c rune) bool { return strings.EqualFold(string(c), string(r)) }) {
					return true
				}
			} else if strings.ContainsRune(chars, r) {
				return true
			}
		}
		return false
	case syntax.OpCharClass:
		for _, c := range chars {
			for i := 0; i < len(re.Rune); i += 2 {
				if c >= re.Rune[i] && c <= re.Rune[i+1] {
					return true
				}
			}
		}
		return false
	}
	for _, s := range re.Sub {
		if CanMatch(s, chars) {
			return true
		}
	}
	return false
}

func hasZeroWidth(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText,
		syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return true
	}
	for _, s := range re.Sub {
		if hasZeroWidth(s) {
			return true
		}
	}
	return false
}

// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package perms

import (
	"fmt"
	"regexp"
	"regexp/syntax"
	"strings"

	"cloudeng.io/cmdutil/permissions"
)

// agy matches command rules as follows (determined by testing agy 1.6.1):
//
//   - The command line is split into simple commands (at &&, ;, | etc) and
//     each simple command is split into tokens using shell quoting rules.
//   - command(a b) matches a simple command whose leading tokens are a and b.
//   - command(regex:r1 r2) splits the target in the same way, removing unquoted
//     backslashes, and matches a simple command whose leading tokens match the
//     anchored regular expressions r1 and r2. Quoting a token, as in 'a\s',
//     preserves its backslashes.
//   - In addition, an allow rule whose target is a regular expression is also
//     matched, with its backslashes, against the whole of the command line.
//   - A command line is allowed only if every simple command in it is allowed,
//     and denied if any one of them is denied.
//
// Thus deny and ask rules can only match leading tokens and a rule that is to
// match exactly, with no further arguments, can only be expressed as an allow
// rule using a regular expression for the whole command line. Since such a
// rule is also matched against the whole line, which includes any && or ;, its
// tokens must not be able to match shell metacharacters.

// patternWord is one token of a command pattern.
type patternWord struct {
	lit   string // the literal token, if isLit.
	re    string // a regular expression for the whole token.
	isLit bool
	node  *syntax.Regexp
}

// commandPattern is a command match expressed as a sequence of leading tokens.
type commandPattern struct {
	words []patternWord
	// exact is true if no further tokens are allowed.
	exact bool
	// partial is true if the last word need only match the start of a token.
	partial bool
}

// plainWord matches literal tokens that need no quoting in a shell.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./:=@%+,^-]+$`)

// shellMeta are the characters that an exactly matched allow rule must not
// match since they can be used to run a further command.
const shellMeta = " \t\n\r\f\v;&|<>()$`\\\"'*?[]{}~#!"

func parseActionMatch(m permissions.ActionMatch) (commandPattern, error) {
	if m.Program != "" || m.Args != nil {
		return parseCommandTokens(m)
	}
	return parseCommandRegex(m.Command)
}

func matchToAgyCommand(m permissions.ActionMatch, mode RuleMode) (string, error) {
	cmd, err := parseActionMatch(m)
	if err != nil {
		return "", err
	}
	if mode == ModeAllow {
		return cmd.allowRule()
	}
	return cmd.denyRule(), nil
}

// parseCommandTokens parses a program and per-token argument match.
func parseCommandTokens(m permissions.ActionMatch) (commandPattern, error) {
	cmd := commandPattern{exact: m.Args != nil}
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
		cmd.words = append(cmd.words, newPatternWord(subs))
	}
	return cmd, nil
}

// parseCommandRegex parses a regular expression for the whole command line.
// It must be anchored at the start and consist of tokens separated by
// whitespace, optionally followed by $, \b or .* to indicate whether further
// tokens are allowed.
func parseCommandRegex(expr string) (commandPattern, error) {
	re, err := syntax.Parse(strings.TrimSpace(expr), syntax.Perl)
	if err != nil {
		return commandPattern{}, err
	}
	subs := concatSubs(re.Simplify())
	if len(subs) == 0 || subs[0].Op != syntax.OpBeginText {
		return commandPattern{}, fmt.Errorf("regex %q must start with ^, and not be an alternation, since rules match from the start of a command", expr)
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
	p.cmd.partial = !p.ended
	return p.cmd, p.finish()
}

// commandRegexParser splits the nodes of a command regex into words.
type commandRegexParser struct {
	expr  string
	cmd   commandPattern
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
		p.cmd.partial = isAnyRest(n) && !p.ended
		return true, nil
	case n.Op == syntax.OpEndText && len(rest) == 0:
		p.cmd.exact = true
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
	if canMatch(w.node, " \t\n") {
		return fmt.Errorf("regex %q: %q may match whitespace, which cannot be expressed since rules match whole tokens", p.expr, w.re)
	}
	if hasZeroWidth(w.node) {
		return fmt.Errorf("regex %q: %q contains an anchor or \\b that cannot be expressed", p.expr, w.re)
	}
	p.cmd.words = append(p.cmd.words, w)
	return nil
}

func (p *commandRegexParser) finish() error {
	if err := p.endWord(); err != nil {
		return err
	}
	if len(p.cmd.words) == 0 {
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

func newPatternWord(nodes []*syntax.Regexp) patternWord {
	var node *syntax.Regexp
	if len(nodes) == 1 {
		node = nodes[0]
	} else {
		node = &syntax.Regexp{Op: syntax.OpConcat, Sub: nodes}
	}
	w := patternWord{node: node, re: node.String()}
	if lit, ok := literalOf(node); ok {
		w.lit, w.isLit = lit, true
		w.re = regexp.QuoteMeta(lit)
	}
	return w
}

// denyRule returns a rule for deny or ask. Such rules always allow further
// tokens and hence a rule that is meant to be exact will match more commands
// than intended; this is the safe direction for deny and ask.
func (c commandPattern) denyRule() string {
	if !c.partial && c.allPlain() {
		return fmt.Sprintf("command(%s)", strings.Join(c.literals(), " "))
	}
	res := make([]string, len(c.words))
	for i, w := range c.words {
		res[i] = w.re
		if c.partial && i == len(c.words)-1 {
			res[i] = "(?:" + w.re + ").*"
		}
	}
	return "command(regex:" + quoteAgyTokens(res) + ")"
}

// allowRule returns a rule for allow. The last word of a partial rule is
// treated as a complete token, which allows fewer commands than intended.
func (c commandPattern) allowRule() (string, error) {
	if c.exact {
		res := make([]string, len(c.words))
		for i, w := range c.words {
			if canMatch(w.node, shellMeta) {
				return "", fmt.Errorf("agy cannot express an exact match for %q since it may match shell metacharacters", w.re)
			}
			res[i] = w.re
		}
		// The \s+ separators and the trailing \z ensure that this rule only
		// matches the whole command line, since with its backslashes removed,
		// as is done when it is matched against tokens, it would only match a
		// single unlikely token such as gits+statusz.
		return "command(regex:" + strings.Join(res, `\s+`) + `\z)`, nil
	}
	if c.allPlain() {
		return fmt.Sprintf("command(%s)", strings.Join(c.literals(), " ")), nil
	}
	res := make([]string, len(c.words))
	for i, w := range c.words {
		// Each token is quoted and since this rule is also matched against
		// the whole command line, a token that could match a quote or
		// whitespace could also match another command.
		if canMatch(w.node, " \t\n'") {
			return "", fmt.Errorf("agy cannot express an allow rule for %q since it may match whitespace or a quote", w.re)
		}
		res[i] = w.re
	}
	return "command(regex:" + quoteAgyTokens(res) + ")", nil
}

func (c commandPattern) allPlain() bool {
	for _, w := range c.words {
		if !w.isLit || !plainWord.MatchString(w.lit) {
			return false
		}
	}
	return true
}

func (c commandPattern) literals() []string {
	lits := make([]string, len(c.words))
	for i, w := range c.words {
		lits[i] = w.lit
	}
	return lits
}

// quoteAgyTokens single quotes each regular expression so that agy keeps its
// backslashes.
func quoteAgyTokens(res []string) string {
	quoted := make([]string, len(res))
	for i, re := range res {
		quoted[i] = "'" + strings.ReplaceAll(re, "'", `\x27`) + "'"
	}
	return strings.Join(quoted, " ")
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

// canMatch reports whether re can match any of the characters in chars.
func canMatch(re *syntax.Regexp, chars string) bool {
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
		if canMatch(s, chars) {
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

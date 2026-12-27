// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agy

import (
	"fmt"
	"regexp"
	"strings"

	"cloudeng.io/ai/agents/agentperms"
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

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./:=@%+,^-]+$`)

// shellMeta are the characters that an exactly matched allow rule must not
// match since they can be used to run a further command.
const shellMeta = " \t\n\r\f\v;&|<>()$`\\\"'*?[]{}~#!"

func matchToCommand(m permissions.ActionMatch, mode agentperms.RuleMode) (string, error) {
	cmd, err := agentperms.ParseActionMatch(m)
	if err != nil {
		return "", err
	}
	if mode == agentperms.ModeAllow {
		return allowRule(cmd)
	}
	return denyRule(cmd), nil
}

func denyRule(c agentperms.CommandPattern) string {
	if !c.Partial && allPlain(c) {
		return fmt.Sprintf("command(%s)", strings.Join(literals(c), " "))
	}
	res := make([]string, len(c.Words))
	for i, w := range c.Words {
		res[i] = w.RE
		if c.Partial && i == len(c.Words)-1 {
			res[i] = "(?:" + w.RE + ").*"
		}
	}
	return "command(regex:" + quoteTokens(res) + ")"
}

func allowRule(c agentperms.CommandPattern) (string, error) {
	if c.Exact {
		res := make([]string, len(c.Words))
		for i, w := range c.Words {
			if agentperms.CanMatch(w.Node(), shellMeta) {
				return "", fmt.Errorf("agy cannot express an exact match for %q since it may match shell metacharacters", w.RE)
			}
			res[i] = w.RE
		}
		return "command(regex:" + strings.Join(res, `\s+`) + `\z)`, nil
	}
	if allPlain(c) {
		return fmt.Sprintf("command(%s)", strings.Join(literals(c), " ")), nil
	}
	res := make([]string, len(c.Words))
	for i, w := range c.Words {
		if agentperms.CanMatch(w.Node(), " \t\n'") {
			return "", fmt.Errorf("agy cannot express an allow rule for %q since it may match whitespace or a quote", w.RE)
		}
		res[i] = w.RE
	}
	return "command(regex:" + quoteTokens(res) + ")", nil
}

func allPlain(c agentperms.CommandPattern) bool {
	for _, w := range c.Words {
		if !w.IsLit || !plainWord.MatchString(w.Lit) {
			return false
		}
	}
	return true
}

func literals(c agentperms.CommandPattern) []string {
	lits := make([]string, len(c.Words))
	for i, w := range c.Words {
		lits[i] = w.Lit
	}
	return lits
}

func quoteTokens(res []string) string {
	quoted := make([]string, len(res))
	for i, re := range res {
		quoted[i] = "'" + strings.ReplaceAll(re, "'", `\x27`) + "'"
	}
	return strings.Join(quoted, " ")
}

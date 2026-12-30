// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package dashboard

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"golang.org/x/sys/unix"
)

// RenderJSON writes snap as indented JSON to w.
func RenderJSON(w io.Writer, snap Snapshot) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(snap)
}

// RenderText writes snap as a formatted table to w, shortening homeDir to ~
// and truncating prompts to width (0 = terminal width, or no truncation if
// stdout is not a terminal).
func RenderText(w io.Writer, snap Snapshot, homeDir string, width int) error {
	if width == 0 {
		width = terminalWidth(w)
	}
	if len(snap.Sessions) == 0 {
		if _, err := fmt.Fprintln(w, "no sessions found"); err != nil {
			return err
		}
		return writeErrorsFooter(w, snap.Errors)
	}

	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "AGENT\tSURFACE\tSTATE\tTIME\tDIRECTORY\tPROMPT"); err != nil {
		return err
	}
	for _, s := range snap.Sessions {
		agent, _, _, surface, _ := s.Agent()
		state, _, _, _ := s.State()
		rawPrompt, rawDir, promptTime := s.Prompt()

		ts := "-"
		if !promptTime.IsZero() {
			ts = promptTime.Local().Format("2006-01-02 15:04:05")
		}
		dir := shortenHome(rawDir, homeDir)
		if dir == "" {
			dir = "-"
		}
		prompt := singleLine(rawPrompt)
		if width > 0 {
			// Reserve approximate width for fixed columns (~68 chars) when truncating.
			maxPrompt := max(width-len(dir)-52, 20)
			prompt = truncateRunes(prompt, maxPrompt)
		}
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
			agent, surface, state, ts, dir, prompt); err != nil {
			return err
		}
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	return writeErrorsFooter(w, snap.Errors)
}

func writeErrorsFooter(w io.Writer, errs []SourceError) error {
	if len(errs) == 0 {
		return nil
	}
	if _, err := fmt.Fprintln(w, "\nerrors:"); err != nil {
		return err
	}
	for _, e := range errs {
		if _, err := fmt.Fprintf(w, "  %s: %s\n", e.Source, e.Err); err != nil {
			return err
		}
	}
	return nil
}

func terminalWidth(w io.Writer) int {
	f, ok := w.(*os.File)
	if !ok {
		return 0
	}
	ws, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ) //#nosec G115 -- fd fits in int
	if err != nil || ws == nil || ws.Col == 0 {
		return 0
	}
	return int(ws.Col)
}

func shortenHome(p, home string) string {
	if p == "" || home == "" {
		return p
	}
	if p == home {
		return "~"
	}
	if strings.HasPrefix(p, home+"/") {
		return "~" + p[len(home):]
	}
	return p
}

func singleLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncateRunes(s string, maxLen int) string {
	if maxLen <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	if maxLen <= 1 {
		return "…"
	}
	return string(r[:maxLen-1]) + "…"
}

// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package svcctl

import (
	"flag"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// Command is a site-specific subcommand added to a .ctl tool.
type Command struct {
	Name  string
	Usage string
	Run   func(ctx CommandContext, args []string) int
}

// CommandContext carries resolved .ctl runtime state to a site Command.
type CommandContext struct {
	BBSHome string
	Socket  string
	DataDir string
	Out     *Output
}

// Output encodes UTF-8 text for the terminal and decodes terminal input.
// Nil Encode/Decode pass UTF-8 through unchanged.
type Output struct {
	Encode func(string) []byte
	Decode func([]byte) string
}

// Bytes encodes s for stdout.
func (o *Output) Bytes(s string) []byte {
	if o != nil && o.Encode != nil {
		return o.Encode(s)
	}
	return []byte(s)
}

// Text decodes terminal input b into UTF-8.
func (o *Output) Text(b []byte) string {
	if o != nil && o.Decode != nil {
		return o.Decode(b)
	}
	return string(b)
}

// Write encodes s and writes it to w.
func (o *Output) Write(w io.Writer, s string) (int, error) {
	return w.Write(o.Bytes(s))
}

// Args decodes the arguments typed at the terminal.
func (o *Output) Args(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = o.Text([]byte(a))
	}
	return out
}

// Writer is w for UTF-8 text, which it encodes for the terminal. A character
// cut by the end of a Write waits for the rest of it.
func (o *Output) Writer(w io.Writer) io.Writer {
	if o == nil || o.Encode == nil {
		return w
	}
	return &encodingWriter{o: o, w: w}
}

type encodingWriter struct {
	o    *Output
	w    io.Writer
	rest []byte
}

func (e *encodingWriter) Write(p []byte) (int, error) {
	b := append(e.rest, p...)
	n := len(b)
	for i := n - 1; i >= 0 && i >= n-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if !utf8.FullRune(b[i:]) {
				n = i
			}
			break
		}
	}
	e.rest = append([]byte(nil), b[n:]...)
	if _, err := e.w.Write(e.o.Bytes(string(b[:n]))); err != nil {
		return 0, err
	}
	return len(p), nil
}

// OutputHook adds terminal encoding (-encoding) to a .ctl tool.
type OutputHook struct {
	FlagUsage  string
	UsageFlags string
	UsageNote  string
	Prepare    func(encoding string) (*Output, error)
}

// RegisterFlag registers -encoding on fs when h is non-nil.
func (h *OutputHook) RegisterFlag(fs *flag.FlagSet) *string {
	if h == nil {
		return nil
	}
	return fs.String("encoding", "auto", h.FlagUsage)
}

// Open resolves the Output after flags are parsed.
func (h *OutputHook) Open(enc *string) (*Output, error) {
	if h == nil || h.Prepare == nil {
		return &Output{}, nil
	}
	v := "auto"
	if enc != nil {
		v = *enc
	}
	out, err := h.Prepare(v)
	if err != nil {
		return nil, err
	}
	if out == nil {
		return &Output{}, nil
	}
	return out, nil
}

// CheckCommands rejects empty, duplicate, or built-in-colliding site commands.
func CheckCommands(builtin []string, extra []Command) error {
	seen := make(map[string]bool, len(builtin)+len(extra))
	for _, name := range builtin {
		seen[name] = true
	}
	for _, c := range extra {
		if c.Name == "" || c.Run == nil {
			return fmt.Errorf("invalid site command %q", c.Name)
		}
		if seen[c.Name] {
			return fmt.Errorf("site command %q collides with an existing command", c.Name)
		}
		seen[c.Name] = true
	}
	return nil
}

// FindCommand returns the registered site command named name.
func FindCommand(extra []Command, name string) (Command, bool) {
	for _, c := range extra {
		if c.Name == name {
			return c, true
		}
	}
	return Command{}, false
}

// CommandNames joins extra command names with "|", prefixed with "|" if non-empty.
func CommandNames(extra []Command) string {
	if len(extra) == 0 {
		return ""
	}
	names := make([]string, len(extra))
	for i, c := range extra {
		names[i] = c.Name
	}
	return "|" + strings.Join(names, "|")
}

// CommandsUsage concatenates the Usage blocks of extra commands.
func CommandsUsage(extra []Command) string {
	var b strings.Builder
	for _, c := range extra {
		if c.Usage == "" {
			continue
		}
		b.WriteString(c.Usage)
		if !strings.HasSuffix(c.Usage, "\n") {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

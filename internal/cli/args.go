package cli

import (
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
)

// stringList is a repeatable string flag.
type stringList []string

func (l *stringList) String() string { return strings.Join(*l, ", ") }

func (l *stringList) Set(v string) error {
	*l = append(*l, v)
	return nil
}

// globals are the flags every command accepts, before or after the
// command name.
type globals struct {
	json       bool
	table      bool
	context    string
	url        string
	actor      string
	user       string
	sessionID  string
	clientHost string
	config     string
	fields     string
	text       bool
}

func (g *globals) addTo(fs *flag.FlagSet) {
	g.addToExcept(fs)
}

func (g *globals) addToExcept(fs *flag.FlagSet, skip ...string) {
	for _, f := range []struct {
		name string
		ptr  *bool
	}{
		{"json", &g.json},
		{"table", &g.table},
		{"text", &g.text},
	} {
		if !slices.Contains(skip, f.name) {
			fs.BoolVar(f.ptr, f.name, *f.ptr, "")
		}
	}
	for _, f := range []struct {
		name string
		ptr  *string
	}{
		{"context", &g.context},
		{"url", &g.url},
		{"actor", &g.actor},
		{"user", &g.user},
		{"session-id", &g.sessionID},
		{"client-host", &g.clientHost},
		{"config", &g.config},
		{"fields", &g.fields},
	} {
		if !slices.Contains(skip, f.name) {
			fs.StringVar(f.ptr, f.name, *f.ptr, "")
		}
	}
}

// newFlagSet builds a silent flag set; usage and errors are reported by
// the caller.
func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	return fs
}

// parseArgs parses flags that may be interleaved with positional
// arguments. "--" ends flag parsing. It returns the positionals.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for i, a := range args {
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			args = args[:i]
			break
		}
	}
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			if err == flag.ErrHelp {
				return nil, err
			}
			return nil, usageErrorf("%v", err)
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
	if err := checkTextFlag(fs); err != nil {
		return nil, err
	}
	return pos, nil
}

// checkTextFlag rejects --text without --fields, and a --fields that names
// nothing, before the command does any work.
func checkTextFlag(fs *flag.FlagSet) error {
	text, fields := fs.Lookup("text"), fs.Lookup("fields")
	if text == nil || fields == nil {
		return nil
	}
	if v := fields.Value.String(); v != "" && len(parsePaths(v)) == 0 {
		return usageErrorf("--fields 에 필드 이름이 없습니다. 예: --fields key,title")
	}
	if text.Value.String() != "true" || fields.Value.String() != "" {
		return nil
	}
	return usageErrorf("--text 는 --fields 와 함께 씁니다. 예: --fields key,title --text")
}

// usageError is a mistake in the command line or the configuration. It
// ends the process with exit code 2. help, when set, is printed after the
// message.
type usageError struct {
	msg  string
	help string
}

func (e *usageError) Error() string { return e.msg }

func usageErrorf(format string, args ...any) error {
	return &usageError{msg: fmt.Sprintf(format, args...)}
}

// isSet reports whether a flag was given on the command line.
func isSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}

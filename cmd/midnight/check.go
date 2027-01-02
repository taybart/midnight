package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/taybart/midnight/lsp"
	"github.com/taybart/midnight/parse"
)

const checkUsage = `Usage: midnight check [options] [paths]
Checks the types in Midnight files (or all of them under directories), along
with everything 'midnight lint' does. Paths default to the current directory.
Prints 'path:line:column: message (rule)', and exits 1 if there are any problems.

Only what's certainly wrong is reported: nothing is known about a value without
a type ('any'), or one that comes from somewhere without them.

Rules:
  arguments      too many or too few in a call, or '.' and ':' mixed up
  type           a value of the wrong type
  nil            using a value that can be nil without checking it
  unknown-field  a field that doesn't exist
  missing-field  a table without a field that its type needs
  unknown-type   the name of a type that doesn't exist
  return         a function that returns more or fewer values than it says
  match          a match on one of a few values that doesn't have all of them
  conversion     arithmetic with a string, which is converted every time
  (and the ones in 'midnight lint -h')

Add 'midnight-lint: ignore' in a comment to ignore a line, or
'---@diagnostic disable-line: nil' for only some rules.

What the program running the code gives it is declared in definition files, from
'types.lib' in midnight.json or 'workspace.library' in .luarc.json.

Available options are:
  -g list    additional globals, comma separated
  -lib list  additional definition files or directories, comma separated
  -markup-factory name
             function markup elements call (default: h, see docs/MARKUP.md)`

// checkCommand implements `midnight check`.
func checkCommand(args []string) int {
	var globals, libraries string
	var midnightOpts parse.MidnightOptions
	flags := flag.NewFlagSet("check", flag.ContinueOnError)
	flags.StringVar(&globals, "g", "", "")
	flags.StringVar(&libraries, "lib", "", "")
	flags.Var(markupFactoryFlag{&midnightOpts}, "markup-factory", "")
	flags.SetOutput(io.Discard)
	flags.Usage = func() {}
	paths, err := parseInterspersed(flags, args)
	if err == flag.ErrHelp {
		fmt.Println(checkUsage)
		return 0
	} else if err != nil {
		fmt.Println(err.Error())
		return 1
	}
	if len(paths) == 0 {
		paths = []string{"."}
	}

	list := func(s string) (items []string) {
		for item := range strings.SplitSeq(s, ",") {
			if item = strings.TrimSpace(item); item != "" {
				items = append(items, item)
			}
		}
		return items
	}
	checker := lsp.NewChecker(list(globals), list(libraries), midnightOpts)
	problems := 0
	for _, root := range paths {
		if _, err := os.Stat(root); err != nil {
			fmt.Println(err.Error())
			return 1
		}
		files, err := compileTargets(root)
		if err != nil {
			fmt.Println(err.Error())
			return 1
		}
		for _, path := range files {
			findings, err := checker.Check(path)
			if err != nil {
				fmt.Println(err.Error())
				return 1
			}
			for _, f := range findings {
				fmt.Printf("%s:%d:%d: %s (%s)\n", path, f.Line, f.Column, f.Message, f.Rule)
			}
			problems += len(findings)
		}
	}
	if problems > 0 {
		return 1
	}
	return 0
}

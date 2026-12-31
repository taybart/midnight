package main

import (
	"fmt"
	"os"

	"github.com/taybart/midnight/lsp"
)

const lspUsage = `Usage: midnight lsp
Runs the language server on stdin / stdout (started by an editor). Supports
diagnostics ('midnight check'), formatting ('midnight fmt'), go to definition
(in a file, through require('...'), and to 'global's in the workspace),
references, document highlights, completion, hover, and
code actions (ignore a problem, or add 'as T').

Initialization options (all optional):
  markupFactory  function markup elements call (see 'midnight lint -h')
  globals        extra globals for lint, ex. ["vim"]

Per document globals can also come from workspace/configuration (section
'midnight', ex. { "globals": ["vim"] }), and from the nearest .luarc.json.`

// lspCommand implements `midnight lsp`.
func lspCommand(args []string) int {
	for _, arg := range args {
		switch arg {
		case "-h", "-help", "--help":
			fmt.Println(lspUsage)
			return 0
		case "--stdio": // (what some clients pass)
		default:
			fmt.Fprintln(os.Stderr, lspUsage)
			return 1
		}
	}
	if err := lsp.Serve(os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "midnight lsp:", err)
		return 1
	}
	return 0
}

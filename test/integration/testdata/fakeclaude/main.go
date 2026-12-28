// Command fakeclaude stands in for Claude Code in the integration tests.
//
// The tests build it as a program named claude, so that rexide detects it as
// Claude Code. It reads its input and does nothing with it. The terminal
// echoes the input, which lets the tests see what was typed.
package main

import (
	"io"
	"os"
)

func main() { io.Copy(io.Discard, os.Stdin) }

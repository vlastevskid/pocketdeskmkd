package main

import (
	"fmt"
	"io"

	"github.com/charmbracelet/x/vt"
)

func try(name, s string) {
	e := vt.NewEmulator(40, 3)
	go io.Copy(io.Discard, e)
	e.Write([]byte(s))
	fmt.Printf("%-22s %q\n", name, e.String())
}

func main() {
	try("osc0 bel ascii", "AB\x1b]0;hello\x07CD")
	try("osc0 bel utf8", "AB\x1b]0;\xe2\x9c\xb3 hello\x07CD")
	try("osc0 st utf8", "AB\x1b]0;\xe2\x9c\xb3 hello\x1b\\CD")
	try("osc0 utf8 split", "AB\x1b]0;\xe2\x9c\xb3 hello\x07CD")
}

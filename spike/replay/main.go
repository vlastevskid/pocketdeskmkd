// Replay raw PTY bytes into both emulators and print their screens.
package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/charmbracelet/x/vt"
	"github.com/hinshun/vt10x"
)

func main() {
	data, _ := os.ReadFile(os.Args[1])
	n := len(data)
	if len(os.Args) > 2 {
		fmt.Sscan(os.Args[2], &n)
	}
	data = data[:n]
	e := vt.NewEmulator(80, 40)
	go io.Copy(io.Discard, e)
	e.Write(data)
	fmt.Println("===== charmbracelet/x/vt")
	for y := 0; y < 40; y++ {
		var b strings.Builder
		for x := 0; x < 80; x++ {
			c := e.CellAt(x, y)
			if c == nil || c.Content == "" {
				if c != nil && c.Width == 0 {
					continue
				}
				b.WriteByte(' ')
			} else {
				b.WriteString(c.Content)
			}
		}
		fmt.Printf("%2d|%s\n", y, strings.TrimRight(b.String(), " "))
	}
	t := vt10x.New(vt10x.WithSize(80, 40))
	t.Write(data)
	fmt.Println("===== hinshun/vt10x")
	for y := 0; y < 40; y++ {
		var b strings.Builder
		for x := 0; x < 80; x++ {
			b.WriteRune(t.Cell(x, y).Char)
		}
		fmt.Printf("%2d|%s\n", y, strings.TrimRight(b.String(), " \x00"))
	}
}

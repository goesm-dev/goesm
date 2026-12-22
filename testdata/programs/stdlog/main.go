// Command stdlog uses package log's standard logger, which goesm's patch
// writes to standard error without os.Stderr, and fmt's Fprint functions with
// os.Stdout and os.Stderr, which goesm lowers to writes to the host.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
)

func main() {
	log.SetFlags(log.Lmsgprefix)
	log.SetPrefix("stdlog: ")
	log.Print("to standard error")
	log.Printf("%d %q é", 42, "ü")

	// Writer returns os.Stderr, and a logger with it writes there too.
	stderr := os.Stderr
	fmt.Println(log.Writer() == stderr, log.Default().Writer() == io.Writer(stderr))
	f, ok := log.Writer().(*os.File)
	fmt.Println(ok, f.Name(), f.Fd())
	log.New(log.Writer(), "new: ", 0).Println("the same file")

	// The logger keeps the file it had when the program changes os.Stderr.
	os.Stderr = os.Stdout
	log.Print("still to standard error")
	fmt.Fprintln(os.Stderr, "to standard output")
	fmt.Println(log.Writer() == stderr, log.Writer() == os.Stderr)
	os.Stderr = stderr

	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	log.Print("to a buffer")
	fmt.Printf("%q %v\n", buf.String(), log.Writer() == io.Writer(&buf))
	log.SetOutput(old)
	log.Print("back to standard error")
	fmt.Println(log.Output(1, "through Output"))

	log.SetFlags(0)
	log.SetPrefix("")
	slog.Info("the default handler", "n", 1)
	log.SetOutput(io.Discard)
	log.Print("nowhere")
	log.SetOutput(stderr)

	n, err := fmt.Fprintf(os.Stdout, "%s has %d items: %v\n", "list", 3, errors.New("none"))
	fmt.Fprintln(os.Stdout, n, err)
	n, err = fmt.Fprint(os.Stdout, "a", 1, 2, "b", "c", 3.5, "\n")
	fmt.Fprintln(os.Stdout, n, err)
	defer fmt.Println("not printed")
	log.Fatalf("exit %d", 1)
}

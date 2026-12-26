// Command sifruno-mailcopy adds the mail of a cPanel mailbox to a mailbox
// here (internal/mailcopy). The account broker runs it as a throwaway user,
// in a transient unit that sees one read-only folder, its working
// directory, and the mail server on 127.0.0.1. What it is to do, and the
// key for the mailbox, come on stdin. It takes no arguments and refuses to
// run as root: it reads what strangers wrote.
package main

import (
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"sifruno/internal/mailcopy"
)

func main() {
	if os.Getuid() == 0 || os.Geteuid() == 0 || len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "sifruno-mailcopy runs only as a throwaway user, started by the account broker")
		os.Exit(2)
	}
	// A crash must not write the key into a core file, and nobody else of
	// this user may read it out of the memory.
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		fmt.Fprintln(os.Stderr, "sifruno-mailcopy: the memory could not be protected")
		os.Exit(1)
	}
	debug.SetMemoryLimit(384 << 20)
	folder, err := os.OpenFile(".", os.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sifruno-mailcopy: the folder with the mail could not be opened")
		os.Exit(1)
	}
	if err := mailcopy.Run(folder, &watched{r: os.Stdin}, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "sifruno-mailcopy:", err)
		os.Exit(1)
	}
}

// watched is stdin. When it ends, the broker is gone, and the program ends
// a moment later even if something in it still waits.
type watched struct{ r io.Reader }

func (w *watched) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	if err != nil {
		time.AfterFunc(2*time.Second, func() { os.Exit(1) })
	}
	return n, err
}

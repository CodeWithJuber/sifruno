//go:build !linux

package mailcopy

import (
	"errors"
	"os"
)

// openIn needs Linux's *at system calls; elsewhere nothing is copied.
func openIn(*os.File, string) (*os.File, error) {
	return nil, errors.New("mail is copied only on Linux")
}

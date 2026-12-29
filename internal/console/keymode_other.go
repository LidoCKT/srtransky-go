//go:build !linux && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd

package console

import "golang.org/x/term"

func makeKeyMode(fd int) (func(), error) {
	old, err := term.MakeRaw(fd)
	if err != nil {
		return nil, err
	}
	return func() {
		_ = term.Restore(fd, old)
	}, nil
}

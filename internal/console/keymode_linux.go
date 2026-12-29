//go:build linux

package console

import "golang.org/x/sys/unix"

// makeKeyMode disables canonical line buffering and echo while preserving output
// processing (OPOST / \n -> \r\n) and signal generation (ISIG).
func makeKeyMode(fd int) (func(), error) {
	termios, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return nil, err
	}
	old := *termios
	termios.Lflag &^= unix.ICANON | unix.ECHO
	termios.Cc[unix.VMIN] = 1
	termios.Cc[unix.VTIME] = 0
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, termios); err != nil {
		return nil, err
	}
	return func() {
		_ = unix.IoctlSetTermios(fd, unix.TCSETS, &old)
	}, nil
}

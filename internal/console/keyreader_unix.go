//go:build linux || darwin || dragonfly || freebsd || netbsd || openbsd

package console

import "golang.org/x/sys/unix"

// startKeyReader polls fd for incoming bytes until onByte returns false or the
// returned stop function is called. Waiting for the goroutine to exit before
// stop returns prevents it from consuming subsequent stdin reads (such as
// console.Ask after recording ends).
func startKeyReader(fd int, onByte func(byte) bool) (func(), error) {
	var p [2]int
	if err := unix.Pipe(p[:]); err != nil {
		return nil, err
	}
	unix.CloseOnExec(p[0])
	unix.CloseOnExec(p[1])

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer unix.Close(p[0])

		fds := []unix.PollFd{
			{Fd: int32(fd), Events: unix.POLLIN},
			{Fd: int32(p[0]), Events: unix.POLLIN},
		}
		buf := make([]byte, 16)
		for {
			_, err := unix.Poll(fds, -1)
			if err == unix.EINTR {
				continue
			}
			if err != nil {
				return
			}
			if fds[1].Revents != 0 {
				return
			}
			if fds[0].Revents&unix.POLLIN != 0 {
				n, err := unix.Read(fd, buf)
				if err == unix.EINTR || err == unix.EAGAIN || err == unix.EWOULDBLOCK {
					continue
				}
				if err != nil || n == 0 {
					return
				}
				for i := 0; i < n; i++ {
					if !onByte(buf[i]) {
						return
					}
				}
				continue
			}
			if fds[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
				return
			}
		}
	}()

	stop := func() {
		_, _ = unix.Write(p[1], []byte{0})
		_ = unix.Close(p[1])
		<-done
	}
	return stop, nil
}

//go:build !linux && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd

package console

import "os"

func startKeyReader(_ int, onByte func(byte) bool) (func(), error) {
	go func() {
		buf := make([]byte, 16)
		for {
			n, err := os.Stdin.Read(buf)
			if err != nil || n == 0 {
				return
			}
			for i := 0; i < n; i++ {
				if !onByte(buf[i]) {
					return
				}
			}
		}
	}()
	return func() {}, nil
}

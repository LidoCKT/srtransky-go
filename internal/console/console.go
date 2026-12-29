package console

import (
	"bufio"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/term"
)

func EnableUTF8() {
	enableUTF8()
}

func IsTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd()))
}

// IsStdoutTerminal reports whether stdout is an interactive terminal, i.e. whether
// carriage-return progress lines make sense.
func IsStdoutTerminal() bool {
	return term.IsTerminal(int(os.Stdout.Fd()))
}

func Ask(question string) string {
	fmt.Print(question)
	reader := bufio.NewReader(os.Stdin)
	line, _ := reader.ReadString('\n')
	return strings.TrimSpace(line)
}

// Stopper handles Q and Ctrl+C during recording.
type Stopper struct {
	stopped atomic.Bool
	cancel  func()
	once    sync.Once
	restore func()
	log     func(string)
}

func NewStopper(cancel func(), log func(string)) *Stopper {
	if log == nil {
		log = func(string) {}
	}
	s := &Stopper{cancel: cancel, log: log}
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt)
	go func() {
		for range sigCh {
			if s.stopped.Load() {
				os.Exit(130)
			}
			s.Trigger("\n[*] 收到 Ctrl+C，正在停止…（再按一次强制退出）")
		}
	}()

	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		if old, err := term.MakeRaw(fd); err == nil {
			s.restore = func() { _ = term.Restore(fd, old) }
			go s.readKeys(fd)
		}
	}
	return s
}

func (s *Stopper) readKeys(fd int) {
	buf := make([]byte, 16)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil || n == 0 {
			return
		}
		for i := 0; i < n; i++ {
			b := buf[i]
			if b == 3 { // Ctrl+C in raw mode
				if s.stopped.Load() {
					os.Exit(130)
				}
				s.Trigger("\n[*] 收到 Ctrl+C，正在停止…（再按一次强制退出）")
				continue
			}
			if b == 'q' || b == 'Q' {
				if s.stopped.Load() {
					continue
				}
				s.Trigger("\n[*] 已按 Q，准备停止…")
			}
		}
	}
}

func (s *Stopper) Trigger(msg string) {
	s.stopped.Store(true)
	if s.cancel != nil {
		s.cancel()
	}
	if msg != "" {
		s.log(msg)
	}
}

func (s *Stopper) Stopped() bool { return s.stopped.Load() }

func (s *Stopper) Dispose() {
	s.once.Do(func() {
		if s.restore != nil {
			s.restore()
			s.restore = nil
		}
	})
}

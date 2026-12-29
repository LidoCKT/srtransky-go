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
	stopped  atomic.Bool
	cancel   func()
	once     sync.Once
	restore  func()
	stopKeys func()
	sigCh    chan os.Signal
	sigDone  chan struct{}
	log      func(string)
}

func NewStopper(cancel func(), log func(string)) *Stopper {
	if log == nil {
		log = func(string) {}
	}
	sigCh := make(chan os.Signal, 2)
	sigDone := make(chan struct{})
	s := &Stopper{
		cancel:  cancel,
		sigCh:   sigCh,
		sigDone: sigDone,
		log:     log,
	}
	signal.Notify(sigCh, os.Interrupt)
	go func() {
		for {
			select {
			case <-sigDone:
				return
			case <-sigCh:
				if s.stopped.Load() {
					os.Exit(130)
				}
				s.Trigger("\n[*] 收到 Ctrl+C，正在停止…（再按一次强制退出）")
			}
		}
	}()

	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		if restore, err := makeKeyMode(fd); err == nil {
			if stopKeys, err := startKeyReader(fd, s.handleKey); err == nil {
				s.restore = restore
				s.stopKeys = stopKeys
			} else {
				restore()
			}
		}
	}
	return s
}

func (s *Stopper) handleKey(b byte) bool {
	if b == 3 { // Ctrl+C in raw mode
		if s.stopped.Load() {
			os.Exit(130)
		}
		s.Trigger("\n[*] 收到 Ctrl+C，正在停止…（再按一次强制退出）")
		return true
	}
	if b == 'q' || b == 'Q' {
		if s.stopped.Load() {
			return false
		}
		s.Trigger("\n[*] 已按 Q，准备停止…")
		return false
	}
	return true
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
		if s.sigCh != nil {
			signal.Stop(s.sigCh)
			s.sigCh = nil
		}
		if s.sigDone != nil {
			close(s.sigDone)
			s.sigDone = nil
		}
		if s.stopKeys != nil {
			s.stopKeys()
			s.stopKeys = nil
		}
		if s.restore != nil {
			s.restore()
			s.restore = nil
		}
	})
}

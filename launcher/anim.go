package main

// Console animations: spinner while waiting, progress bars while copying.
// Everything is a no-op when stdout/stdin is not a real terminal (pipes,
// redirects, scripts), so automated runs stay clean and deterministic.

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

func stdoutIsTTY() bool {
	st, err := os.Stdout.Stat()
	return err == nil && (st.Mode()&os.ModeCharDevice) != 0
}

func stdinIsTTY() bool {
	st, err := os.Stdin.Stat()
	return err == nil && (st.Mode()&os.ModeCharDevice) != 0
}

// --- spinner ---------------------------------------------------------------

type spinner struct {
	stopCh chan struct{}
	done   chan struct{}
	once   sync.Once
	active bool
}

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func startSpinner(text string) *spinner {
	s := &spinner{stopCh: make(chan struct{}), done: make(chan struct{})}
	if !stdoutIsTTY() {
		close(s.done)
		return s
	}
	s.active = true
	go func() {
		defer close(s.done)
		i := 0
		t := time.NewTicker(85 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-s.stopCh:
				return
			case <-t.C:
				fmt.Printf("\r%s %s   ", spinnerFrames[i%len(spinnerFrames)], text)
				i++
			}
		}
	}()
	return s
}

func (s *spinner) stop(msg string) {
	if s == nil {
		return
	}
	s.once.Do(func() {
		if s.active {
			close(s.stopCh)
			<-s.done
			fmt.Printf("\r%-70s\r", "")
		}
	})
	if msg != "" {
		fmt.Println(msg)
	}
}

// --- progress bar ----------------------------------------------------------

func progressBar(frac float64, text string) {
	if !stdoutIsTTY() {
		return
	}
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	const width = 32
	filled := int(frac * width)
	bar := strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
	fmt.Printf("\r%s %s %.0f%%", text, bar, frac*100)
}

func finishProgress(text string) {
	if !stdoutIsTTY() {
		return
	}
	fmt.Printf("\r%s %s\n", text, "готово ✓")
}

// typeLine prints text rune by rune, like a terminal typing. tty only.
func typeLine(text string) {
	if !stdoutIsTTY() {
		fmt.Println(text)
		return
	}
	for _, r := range text {
		fmt.Print(string(r))
		time.Sleep(9 * time.Millisecond)
	}
	fmt.Println()
}

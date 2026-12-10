//go:build !windows

package tui

import (
	"os"
	"os/signal"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/sys/unix"
)

// onContinue takes the terminal back after something else stopped the program
// and the shell reset it. Resumed in the background, it leaves the terminal alone.
func onContinue(p *tea.Program) func() {
	ch := make(chan os.Signal, 1)
	done := make(chan struct{})
	signal.Notify(ch, syscall.SIGCONT)

	go func() {
		for {
			select {
			case <-done:
				return
			case <-ch:
			}

			front, err := unix.IoctlGetInt(int(os.Stdin.Fd()), unix.TIOCGPGRP)
			if err != nil || front != unix.Getpgrp() {
				continue
			}

			if p.ReleaseTerminal() == nil && p.RestoreTerminal() == nil {
				p.Send(tea.ClearScreen())
			}
		}
	}()

	return func() {
		signal.Stop(ch)
		close(done)
	}
}

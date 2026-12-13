package main

import (
	"golang.org/x/sys/windows"
	"os"
)

const termination = windows.SIGTERM

func enableOutput() (func(), error) {
	h := windows.Handle(os.Stdout.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(h, &mode); err != nil {
		return nil, err
	}
	return func() { windows.SetConsoleMode(h, mode) }, windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
}

//go:build !windows

package main

import "syscall"

const termination = syscall.SIGTERM

func enableOutput() (func(), error) { return func() {}, nil }

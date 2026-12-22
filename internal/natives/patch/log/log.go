//go:build goesm

// Copyright 2009 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// goesm's patch of package log: the standard logger writes to the host's
// standard error directly instead of through os.Stderr, an *os.File with
// internal/poll's FD and syscall's file table behind it, which every program
// kept that calls log.Printf or uses a package that does, as net/http does.
package log

import (
	"errors"
	"io"
	"os"
)

// std is the standard logger.
var std = New(stderr{}, "", LstdFlags)

// stderr is the standard logger's destination until SetOutput changes it.
type stderr struct{}

// osStderr is os.Stderr as package log finds it when it is initialized,
// which Writer returns for stderr.
var osStderr = os.Stderr

// Write writes p to standard error.
func (stderr) Write(p []byte) (n int, err error) {
	if msg := writeStderr(p); msg != "" {
		return 0, errors.New("write /dev/stderr: " + msg)
	}
	return len(p), nil
}

// writeStderr writes p to the host's standard error, or returns the error.
func writeStderr(p []byte) string

// Writer returns the output destination for the logger.
func (l *Logger) Writer() io.Writer {
	l.outMu.Lock()
	defer l.outMu.Unlock()
	if _, ok := l.out.(stderr); ok {
		return osStderr
	}
	return l.out
}

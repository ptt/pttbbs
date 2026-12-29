// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package textfix

// Package textfix repairs texts: a filter program of the operator's, and
// the NUL bytes of disk damage. Used by gem.ctl convert and nest.ctl
// repair.
//
// An external filter is one process for all the texts (a fork each would
// take days), asked one text at a time on its stdin, answering on its
// stdout. Big-endian lengths:
//
//	request:  u32 length, content
//	response: u8 0 (keep it), or u8 1, u32 length, new content
//
// It gets GEM_ENCODING (big5 or utf8: the encoding of the texts) and
// exits at the end of its stdin.

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"unicode/utf8"

	"bof-site/big5uao"
)

// Filter is a running external filter.
type Filter struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	w     *bufio.Writer
	r     *bufio.Reader
}

// StartFilter runs cmdline with sh -c.
func StartFilter(cmdline, encoding string) (*Filter, error) {
	cmd := exec.Command("/bin/sh", "-c", cmdline)
	cmd.Env = append(os.Environ(), "GEM_ENCODING="+encoding)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("filter %q: %w", cmdline, err)
	}
	return &Filter{cmd: cmd, stdin: stdin, w: bufio.NewWriterSize(stdin, 1<<20), r: bufio.NewReaderSize(stdout, 1<<20)}, nil
}

// Call asks the filter about data.
func (f *Filter) Call(data []byte) ([]byte, bool, error) {
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(data)))
	f.w.Write(n[:])
	f.w.Write(data)
	if err := f.w.Flush(); err != nil {
		return nil, false, fmt.Errorf("filter: %w", err)
	}
	status, err := f.r.ReadByte()
	if err != nil {
		return nil, false, fmt.Errorf("filter: no answer: %w", err)
	}
	switch status {
	case 0:
		return data, false, nil
	case 1:
		if _, err := io.ReadFull(f.r, n[:]); err != nil {
			return nil, false, fmt.Errorf("filter: %w", err)
		}
		out := make([]byte, binary.BigEndian.Uint32(n[:]))
		if _, err := io.ReadFull(f.r, out); err != nil {
			return nil, false, fmt.Errorf("filter: %w", err)
		}
		return out, true, nil
	}
	return nil, false, fmt.Errorf("filter: bad answer %d", status)
}

// Close ends the filter (EOF on its stdin) and waits for it.
func (f *Filter) Close() error {
	f.stdin.Close()
	return f.cmd.Wait()
}

// StripNUL drops the NUL bytes of data if it is text without them (valid
// UTF-8 or Big5-UAO), as old disk damage left in some files.
func StripNUL(data []byte) ([]byte, bool) {
	if bytes.IndexByte(data, 0) < 0 {
		return data, false
	}
	out := bytes.ReplaceAll(data, []byte{0}, nil)
	if !utf8.Valid(out) && !big5uao.IsBig5UAO(out) {
		return data, false
	}
	return out, true
}

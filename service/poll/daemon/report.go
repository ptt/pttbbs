// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"log"
	"os/exec"
	"strings"
	"time"
)

const (
	// reportTimeout bounds a run of the report command.
	reportTimeout = 10 * time.Minute
	// reportRetry is how soon reports left due (e.g. a post failed) are
	// tried again.
	reportRetry = 10 * time.Minute
)

// Report runs ReportCmd (util/pollreport, which posts the reports through
// bof, as a Go service cannot) when polls close, one run at a time, and
// again while reports are left due, until Stop.
func (s *Server) Report() {
	if s.ReportCmd == "" {
		return
	}
	retry := time.NewTimer(0) // reports left from before
	defer retry.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-s.report:
		case <-retry.C:
		}
		s.runReport()
		if ids, err := s.store.DueReports(); err == nil && len(ids) > 0 {
			retry.Reset(reportRetry)
		}
	}
}

// requestReport asks Report for a run.
func (s *Server) requestReport() {
	select {
	case s.report <- struct{}{}:
	default:
	}
}

func (s *Server) runReport() {
	ids, err := s.store.DueReports()
	if err != nil || len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), reportTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.ReportCmd)
	cmd.Dir = s.ReportDir
	out, err := cmd.CombinedOutput()
	if msg := strings.TrimSpace(string(out)); msg != "" {
		log.Printf("[poll.svc] %s: %s", s.ReportCmd, msg)
	}
	if err != nil {
		log.Printf("[poll.svc] %s: %v", s.ReportCmd, err)
	}
}

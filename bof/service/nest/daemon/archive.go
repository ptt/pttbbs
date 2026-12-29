// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import "bof/lib/svcmsg"

// Archived posts (storage/archive.go).

func (s *Server) communityHere(q *request) (int64, error) {
	name := q.Text("community_name")
	id, ok := s.storage.Communities().Lookup(name)
	if !ok {
		return 0, fail(errCommun, "%s", name)
	}
	return id, nil
}

// archivePosts archives the oldest posts of a community beyond the newest
// bbs_keep, then moves the archived ones out of its .DIR; the latter even if
// none is new, in case a run before did not get there.
func (s *Server) archivePosts(q *request) (svcmsg.Msg, error) {
	id, err := s.communityHere(q)
	if err != nil {
		return nil, err
	}
	dry := q.Bool("dry")
	n, err := s.storage.ArchivePosts(id, int(q.Int("bbs_keep")), dry)
	if err != nil {
		return nil, invalid("%v (%d archived)", err, n)
	}
	dropped := 0
	if !dry {
		if dropped, err = s.cfg.Legacy.MoveArchived(s.storage, q.Text("community_name")); err != nil {
			return nil, invalid("%v (%d archived)", err, n)
		}
	}
	return fields(nil, "count", n, "bbs_dropped", dropped)
}

// getArchivedYears is for the web; mbbsd looks at the files.
func (s *Server) getArchivedYears(q *request) (m svcmsg.Msg, _ error) {
	id, err := s.communityHere(q)
	if err != nil {
		return nil, err
	}
	years, err := s.storage.ArchivedYears(id)
	for _, y := range years {
		m.AddInt("bbs_year", int64(y.Year))
		m.AddInt("count", int64(y.Count))
	}
	return m, err
}

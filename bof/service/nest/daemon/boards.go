// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"cmp"
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/wire"
	"bof/service/nest/config"
	"bof/service/nest/model"
	"bof/service/nest/protocol"
	"bof/service/nest/storage"
)

// The communities follow the board headers in $BBSHOME/.BRD, which stays
// the source of truth. Everything that writes .BRD (mbbsd and the
// utilities) does it through BoF, which tells nest.svc the slot it wrote
// (BBS_SYNC_BOARD): only that record is read. What changed while nest.svc
// was down (BoF could not tell it) is caught when it starts: all of .BRD is
// read once, and only the boards that changed are written. What the board
// header cannot say (removing, renaming and merging boards) comes as
// commands, through BoF too.

// SyncBoards mirrors all of $BBSHOME/.BRD into the communities. Boards that
// cannot be mirrored (e.g. a board renamed in .BRD but not in nest.svc)
// are logged and skipped.
func (s *Server) SyncBoards() (*CommunitiesStats, error) {
	stats, err := s.cfg.Legacy.ImportCommunities(s.storage, s.users, false)
	if err != nil {
		return nil, err
	}
	for _, e := range stats.Errors {
		log.Printf("[nest.svc] Cannot mirror board %s", e)
	}
	return stats, nil
}

// syncBoards is SyncBoards by a command; a problem for each that failed.
func (s *Server) syncBoards(q *request) (svcmsg.Msg, error) {
	st, err := s.cfg.Legacy.ImportCommunities(s.storage, s.users, q.Bool("dry"))
	if err != nil {
		return nil, err
	}
	return fields(nil, "records", st.Records, "upserted", st.Upserted, "skipped", st.Skipped, "failed", st.Failed,
		"problem", st.Errors)
}

// syncBoard mirrors a slot of .BRD, as BoF asks once it has written it;
// community_id is 0 for an empty slot or a link.
func (s *Server) syncBoard(q *request) (svcmsg.Msg, error) {
	bid := q.ID("bbs_board_id", 31)
	if err := q.Err(); err != nil {
		return nil, err
	}
	id, err := s.cfg.Legacy.ImportCommunity(s.storage, s.users, int(bid))
	return fields(err, "community_id", id)
}

// syncBoardLinks mirrors $BBSHOME/.BRD.links.
func (s *Server) syncBoardLinks(*request) (svcmsg.Msg, error) {
	n, err := s.cfg.Legacy.ImportCommunityLinks(s.storage)
	return fields(err, "count", n)
}

// setCommunity mirrors a board header given as text
// (model.EncodeRFC822Community, UTF-8 or as before), for tools: it registers the
// community if needed, and replaces its moderators, whose names are looked
// up if they are still the same accounts.
func (s *Server) setCommunity(q *request) (svcmsg.Msg, error) {
	name := q.Text("community_name")
	// The text may leave the name out.
	c, err := model.DecodeRFC822Community([]byte("Name: "+name+"\n"+q.Raw("text")), s.decodeText)
	if err != nil {
		return nil, err
	}
	c.Name = name
	if s.users != nil {
		for i, m := range c.Moderators {
			if userid, ok := model.PersonName(s.users, m.PersonID); ok {
				c.Moderators[i].PersonName = userid
			}
		}
	}
	id, err := s.storage.Communities().Upsert(c)
	return fields(err, "community_id", id)
}

func (s *Server) listCommunities(*request) (m svcmsg.Msg, _ error) {
	for _, c := range s.storage.Communities().List() {
		var mods []string
		for _, p := range c.Moderators {
			mods = append(mods, cmp.Or(p.PersonName, p.PersonID.String()))
		}
		wire.Add(&m, protocol.Community{
			ID: c.ID, Name: c.Name, PublishedAt: c.Published, DeletedAt: c.DeletedAt, Attr: uint32(c.Flags),
			Category: c.Category, Title: c.Title, Moderators: strings.Join(mods, ","),
		})
	}
	return m, nil
}

// getCommunity gives the community as text (model.EncodeRFC822Community).
func (s *Server) getCommunity(q *request) (svcmsg.Msg, error) {
	id, err := s.resolveCommunityRef(q.Text("community_name"))
	if err != nil {
		return nil, err
	}
	c, _ := s.storage.Communities().Get(id)
	return fields(nil, "community_id", id, "text", model.EncodeRFC822Community(&c))
}

// removeCommunity is Lemmy's RemoveCommunity: the site (person_id: 0 is the
// system) takes the community down, as when a board is deleted. Its posts are
// kept until PURGE_COMMUNITY, and its name is free. community_id is 0 if
// there is none.
func (s *Server) removeCommunity(q *request) (svcmsg.Msg, error) {
	_, mod := q.actor()
	id, err := s.storage.RemoveCommunity(q.Text("community_name"), mod, s.reason(q))
	if errors.Is(err, storage.ErrCommunityNotFound) {
		id, err = 0, nil
	}
	return fields(err, "community_id", id)
}

// purgeCommunity removes a community (one taken down by "#<id>") and all that
// is in it.
func (s *Server) purgeCommunity(q *request) (svcmsg.Msg, error) {
	id, err := s.resolveCommunityRef(q.Text("community_name"))
	if err != nil {
		return nil, err
	}
	posts, comments, err := s.storage.PurgeCommunity(id)
	return fields(err, "community_id", id, "posts", posts, "comments", comments)
}

// renameCommunity gives community_id 0 if there is none.
func (s *Server) renameCommunity(q *request) (svcmsg.Msg, error) {
	id, err := s.storage.RenameCommunity(q.Text("community_name"), q.Text("new_community_name"))
	if errors.Is(err, storage.ErrCommunityNotFound) {
		id, err = 0, nil
	}
	return fields(err, "community_id", id)
}

// mergeCommunity moves the posts of a community to another, except those
// whose files the other has (collisions).
func (s *Server) mergeCommunity(q *request) (svcmsg.Msg, error) {
	moved, collisions, err := s.storage.MergeCommunity(q.Text("community_name"), q.Text("to_community_name"))
	return fields(err, "moved", moved, "collisions", collisions)
}

// moveCommunity moves a community, with its posts, to another engine.
func (s *Server) moveCommunity(q *request) (svcmsg.Msg, error) {
	shard := q.Int("shard")
	if err := q.Err(); err != nil {
		return nil, err
	}
	moved, err := s.storage.MoveCommunity(q.Text("community_name"), int(shard))
	return fields(err, "moved", moved)
}

// importing marks a board as being imported or restored, until done is
// called; one at a time.
func (s *Server) importing(board string) (done func(), err error) {
	board = strings.ToLower(strings.TrimSpace(board))
	s.activeImportsMu.Lock()
	defer s.activeImportsMu.Unlock()
	if s.activeImports[board] {
		return nil, invalid("board '%s' is already being imported or restored", board)
	}
	s.activeImports[board] = true
	return func() {
		s.activeImportsMu.Lock()
		delete(s.activeImports, board)
		s.activeImportsMu.Unlock()
	}, nil
}

// importBoard imports the legacy posts of a board (LegacyFiles.ImportPosts).
func (s *Server) importBoard(ctx context.Context, q *request, progress func(current, total int)) (svcmsg.Msg, error) {
	q.Need("community_name")
	opts := ImportOptions{
		Ctx:          ctx,
		Workers:      int(q.Int("workers")),
		Community:    q.Text("community_name"),
		RenderTarget: q.Raw("dir"),
		Overwrite:    q.Bool("overwrite"),
		Limit:        int(q.Int("limit")),
		Offset:       int(q.Int("offset")),
		NoMerge:      q.Bool("no_merge"),
		CommentdDB:   q.Raw("commentd_db"),
		LegacyFormat: q.Bool("legacy"),
		DryRun:       q.Bool("dry"),
		ProgressFn:   progress,
	}
	if err := q.Err(); err != nil {
		return nil, err
	}
	if opts.Workers <= 0 {
		opts.Workers = s.cfg.ImportWorkers
	}
	done, err := s.importing(opts.Community)
	if err != nil {
		return nil, err
	}
	defer done()
	st, err := s.cfg.Legacy.ImportPosts(s.storage, s.users, opts)
	if err == nil && !opts.DryRun {
		err = s.storage.Sync()
	}
	if err != nil {
		return nil, err
	}
	return fields(nil, "posts", st.PostsImported, "comments", st.CommentsImported, "crossposts", st.CrosspostsLogged,
		"deleted", st.DeletedImported, "deleted_marked", st.DeletedMarked, "missing_files", st.MissingFiles,
		"errors", st.Errors, "problem", st.ErrorDetails, "ms", st.Elapsed.Milliseconds())
}

// renderCommunity writes the posts of a community as files into dir;
// config.BoardFiles is the directory that the site reads.
func (s *Server) renderCommunity(_ context.Context, q *request, progress func(current, total int)) (svcmsg.Msg, error) {
	q.Need("community_name", "dir")
	dir, legacy := q.Raw("dir"), q.Bool("legacy")
	if err := q.Err(); err != nil {
		return nil, err
	}
	start := time.Now()
	n, err := s.storage.RenderCommunity(storage.RenderCommunityOptions{
		Community:    q.Text("community_name"),
		TargetDir:    dir,
		BoardFiles:   dir == config.BoardFiles,
		LegacyFormat: legacy,
		NumWorkers:   32,
		ProgressFn:   progress,
	})
	return fields(err, "posts", n, "ms", time.Since(start).Milliseconds())
}

// syncDir writes .DIR from the posts (LegacyFiles.SyncRecords). rebuild makes it
// purely of them, and the article files not there: it first imports the posts
// of the old records that nest.svc does not have, and keeps the records it
// cannot import. The records that prune_missing removed come as a list.
func (s *Server) syncDir(q *request) (svcmsg.Msg, error) {
	opts := SyncOptions{
		Community:    q.Text("community_name"),
		DryRun:       q.Bool("dry"),
		Full:         q.Bool("full"),
		Prune:        q.Bool("prune"),
		PruneMissing: q.Bool("prune_missing"),
		AddMissing:   q.Bool("add_missing"),
		Rebuild:      q.Bool("rebuild"),
	}
	if err := q.Err(); err != nil {
		return nil, err
	}
	st, err := s.cfg.Legacy.SyncRecords(s.storage, s.users, opts)
	if err == nil && !opts.DryRun {
		err = s.storage.Sync()
	}
	if err != nil {
		return nil, err
	}
	m := svcmsg.Fields("records", st.Records, "matched", st.Matched, "updated", st.Updated, "pruned", st.Pruned,
		"added", st.Added, "added_no_file", st.AddedNoFile, "rendered", st.Rendered, "imported", st.Imported,
		"kept", st.Kept)
	for _, r := range st.PrunedMissing {
		wire.Add(&m, protocol.DirRecord{File: r.File, Creator: r.Owner, Name: r.Title})
	}
	return m, nil
}

func (s *Server) splitSiteSig(q *request) (svcmsg.Msg, error) {
	st, err := s.storage.SplitSiteSigs(q.Text("community_name"), q.Bool("dry"))
	return fields(err, "posts", st.Posts, "split", st.Split, "rendered", st.Rendered)
}

// linkCrossposts adds the crosspost records of the imported copies whose
// sources are there now.
func (s *Server) linkCrossposts(*request) (svcmsg.Msg, error) {
	st, err := s.storage.LinkCrossposts()
	return fields(err, "origins", st.Origins, "added", st.Added, "merged", st.Merged, "linked", st.Linked,
		"pending", st.Pending)
}

// fixCommunityPublished moves the creation time of the communities (all if
// none is sent) back to their oldest post.
func (s *Server) fixCommunityPublished(q *request) (svcmsg.Msg, error) {
	checked, fixed, err := storage.FixCommunityPublished(s.storage, q.Texts("community_name")...)
	return fields(err, "checked", checked, "fixed", fixed)
}

// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bof/lib/mdansi"
	"bof/lib/posthead"
	"bof/lib/svcmsg"
	"bof/lib/wire"
	"bof/service/nest/model"
	"bof/service/nest/protocol"
	"bof/service/nest/storage"
	notifystore "bof/service/notify/store"
)

// createPost adds a post named by its community and file. Without a body, it
// is that of its file in the board (one that mbbsd has written).
func (s *Server) createPost(q *request) (svcmsg.Msg, error) {
	t, err := q.texts("name", "body", "bbs_from", "bbs_nickname", "bbs_url")
	if err != nil {
		return nil, err
	}
	format, err := model.ParseBodyFormat(q.Text("bbs_body_format"))
	if err != nil {
		return nil, err
	}
	creator, creatorID := q.person("creator_name", "creator_id")
	p := &model.Post{
		ParentID:    q.Uint("bbs_parent_id", 64),
		Community:   q.Text("community_name"),
		PostFile:    q.Text("bbs_post_file"),
		Title:       t[0],
		CreatorName: creator,
		CreatorID:   creatorID,
		Filemode:    int(q.Int("bbs_modes")),
		Money:       int(q.Int("bbs_money")),
		CreatedAt:   q.publishedAt(),
		Content:     t[1],
		BodyFormat:  format,
		BBSOrigin:   model.BBSOrigin{BBSFrom: t[2], BBSURL: t[4]},
		IsNewID:     q.Bool("bbs_new_id"),
		// Else as the text tells (TakeHeader).
		BBSHeader: model.BBSHeader{RenderHeaders: q.Bool("bbs_render_headers"),
			HeaderNickname: model.HeaderValue(t[3])},
	}
	if err := q.Err(); err != nil {
		return nil, err
	}
	if !q.has("body") {
		raw := s.readDiskPostFileWithRetry(p.Community, p.PostFile, 5)
		if len(raw) == 0 {
			return nil, noPost("no file of it: %s/%s", p.Community, p.PostFile)
		}
		// Bytes that are not text (ANSI art cut in a character) become
		// escapes, written back as they were.
		content, escaped := s.cfg.Codec.EscapeContent(raw)
		if escaped {
			q.logEscaped("body")
		}
		p.Content = string(content)
		if p.Title == "" {
			p.Title = s.cfg.Legacy.PostTitle(raw)
		}
	}
	created, err := s.storage.CreatePost(p)
	if err != nil {
		return nil, err
	}
	if !created.DemotedToComment {
		s.notifyPostAsync(created)
	}
	return fields(nil, "post_id", created.ID)
}

// editPost changes the title, and the body if one is sent, unless the post
// was modified after bbs_expected_updated_at (if sent). With bbs_body_only,
// the body is without the header lines of a BBS post, which stay.
// bbs_edit_mark is the line of the edit (model.Post.BBSEditMark), in place of
// those before.
func (s *Server) editPost(q *request) (svcmsg.Msg, error) {
	t, err := q.texts("name", "body", "bbs_edit_mark")
	if err != nil {
		return nil, err
	}
	name, body, mark := t[0], t[1], t[2]
	editor, editorID := q.actor()
	expected := q.Int("bbs_expected_updated_at")
	var format *model.BodyFormat // nil: keep it
	if q.has("bbs_body_format") {
		f, err := model.ParseBodyFormat(q.Text("bbs_body_format"))
		if err != nil {
			return nil, err
		}
		format = &f
	}
	if err := q.Err(); err != nil {
		return nil, err
	}
	p, err := s.postMeta(q)
	if err != nil {
		return nil, err
	}
	if !q.has("body") {
		rev, err := s.storage.UpdatePostTitle(p.ID, name, editor, editorID)
		return fields(err, "bbs_revision", rev)
	}
	if q.has("post_id") {
		body = lineBreaks(body)
	}
	var rev uint32
	var updated int64
	switch {
	case q.Bool("bbs_body_only"):
		rev, updated, err = s.storage.UpdatePostBody(p.ID, name, body, format, editor, editorID, expected)
	case format != nil:
		rev, updated, err = s.storage.UpdatePostFormat(p.ID, name, body, *format, editor, editorID, expected)
	default:
		rev, updated, err = s.storage.UpdatePost(p.ID, name, body, editor, editorID, expected)
	}
	if err == nil && rev != 0 && mark != "" {
		_ = s.storage.SetPostEditMarkByCommunityFile(p.Community, p.PostFile, mark)
	}
	return fields(err, "bbs_revision", rev, "updated_at", updated)
}

func lineBreaks(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// deletePost is Lemmy's DeletePost: only its creator deletes a post;
// moderators use REMOVE_POST.
func (s *Server) deletePost(q *request) (svcmsg.Msg, error) {
	p, err := s.postMeta(q)
	if err != nil {
		return nil, err
	}
	name, id := q.actor()
	id, isCreator := s.postCreator(p, name, id)
	if !isCreator {
		return nil, fail("no_post_edit_allowed", "")
	}
	rev, err := s.storage.DeletePost(p.ID, name, id, "")
	if err == nil {
		s.notifyTargetDeletedAsync(notifystore.TargetPost, p.ID, true)
	}
	return fields(err, "bbs_revision", rev)
}

// removePost is Lemmy's RemovePost: a moderator (or the system) takes the
// post down for reason.
func (s *Server) removePost(q *request) (svcmsg.Msg, error) {
	p, err := s.postMeta(q)
	if err != nil {
		return nil, err
	}
	name, id := q.actor()
	rev, err := s.storage.RemovePost(p.ID, name, id, s.reason(q))
	if err == nil {
		s.notifyTargetDeletedAsync(notifystore.TargetPost, p.ID, true)
	}
	return fields(err, "bbs_revision", rev)
}

// restorePost brings back a post taken down.
func (s *Server) restorePost(q *request) (svcmsg.Msg, error) {
	p := s.metaHere(q)
	if p == nil && q.has("post_id") {
		return nil, noPost("")
	}
	if p == nil {
		// A post deleted before the switch to nest.svc is not in it:
		// import it from its article, which mbbsd has put back first.
		community, file := q.Text("community_name"), q.Text("bbs_post_file")
		s.importMu.Lock()
		_, err := s.cfg.Legacy.ImportPost(s.storage, s.users, community, file, true)
		s.importMu.Unlock()
		if err != nil {
			return nil, noPost("%s/%s", community, file)
		}
		if p = s.metaHere(q); p == nil {
			return nil, noPost("%s/%s", community, file)
		}
	}
	return done(s.storage.UndeletePost(p.ID))
}

func (s *Server) purgePost(q *request) (svcmsg.Msg, error) {
	if q.has("post_id") {
		return done(s.storage.PurgePost(q.Uint("post_id", 64)))
	}
	return done(s.storage.PurgePostByCommunityFile(q.Text("community_name"), q.Text("bbs_post_file")))
}

func (s *Server) createPostLike(q *request) (svcmsg.Msg, error) {
	p, err := s.postMeta(q)
	if err != nil {
		return nil, err
	}
	name, id := q.person("creator_name", "creator_id")
	up, down, err := s.storage.VotePost(p.ID, name, id, model.VoteType(q.Int("score")), q.publishedAt(), q.Text("bbs_ip"))
	return fields(err, "bbs_upvotes_change", up, "bbs_downvotes_change", down)
}

func (s *Server) listPostLikes(q *request) (m svcmsg.Msg, _ error) {
	p, err := s.postMeta(q)
	if err != nil {
		return nil, err
	}
	votes, err := s.storage.GetVotes(p.ID)
	if err != nil {
		return nil, err
	}
	for _, v := range votes {
		wire.Add(&m, protocol.PostLike{Person: v.PersonName, PersonID: uint64(v.PersonID), Score: int(v.Vote),
			PublishedAt: v.CreatedAt, IP: v.IP})
	}
	return m, nil
}

func (s *Server) resetPostScore(q *request) (svcmsg.Msg, error) {
	p, err := s.postMeta(q)
	if err != nil {
		return nil, err
	}
	return done(s.storage.ResetVotes(p.ID))
}

// hidePost hides a post (what PTT calls locking it) or shows it again; the
// moderator is the editor of the revision kept.
func (s *Server) hidePost(q *request) (svcmsg.Msg, error) {
	p, err := s.postMeta(q)
	if err != nil {
		return nil, err
	}
	name, id := q.actor()
	return done(s.storage.HidePost(p.ID, q.Bool("hidden"), name, id))
}

func (s *Server) setPostMeta(q *request) (svcmsg.Msg, error) {
	p, err := s.postMeta(q)
	if err != nil {
		return nil, err
	}
	modes, money := int(q.Int("bbs_modes")), int(q.Int("bbs_money"))
	if err := q.Err(); err != nil {
		return nil, err
	}
	return done(s.storage.SetPostMeta(p.Community, p.PostFile, modes, money))
}

// setPostBody replaces the body as is, for admins (nest.ctl
// overwrite-content): no revision, edit mark or modlog. With touch, it is
// modified now, in the .DIR record too.
func (s *Server) setPostBody(q *request) (svcmsg.Msg, error) {
	body, err := q.text("body")
	if err != nil {
		return nil, err
	}
	p, err := s.postMeta(q)
	if err != nil {
		return nil, err
	}
	touch := q.Bool("touch")
	if p, err = s.storage.OverwritePostContent(p.ID, body, touch); err != nil {
		return nil, err
	}
	if touch {
		if err := s.cfg.Legacy.TouchRecord(p.Community, p.PostFile, p.Modified); err != nil {
			log.Printf("[nest.svc] %s %d: %v", q.cmd, p.ID, err)
		}
	}
	return fields(nil, "updated_at", p.Modified)
}

func postRecord(p *model.Post) protocol.Post {
	r := protocol.Post{
		ID: p.ID, ParentID: p.ParentID, Community: p.Community, File: p.PostFile,
		Creator: p.CreatorName, CreatorID: uint64(p.CreatorID), PublishedAt: p.CreatedAt,
		Modes: p.Filemode, Money: p.Money, Upvotes: p.Upvotes, Downvotes: p.Downvotes, Comments: p.NumComments,
		Name: p.Title, Removed: p.Removed, Deleted: p.Deleted, DeletedAt: p.DeletedAt,
	}
	if p.Archived() {
		r.ArchivedAt = p.ArchivedAt
	}
	switch {
	case p.Removed:
		r.DeletedBy = p.ModPersonName
	case p.Deleted:
		r.DeletedBy = p.CreatorName
	}
	return r
}

// getPostRecord gives a post as it is kept, with its body if with_body.
func (s *Server) getPostRecord(q *request) (m svcmsg.Msg, _ error) {
	get := s.postMeta
	if q.Bool("with_body") {
		get = s.post
	}
	p, err := get(q)
	if err != nil {
		return nil, err
	}
	wire.Add(&m, postRecord(p))
	if q.Bool("with_body") {
		m.Add("body", p.ShownContent())
	}
	return m, nil
}

// getPostRecords lists the posts of a community, the newest first; those
// deleted if asked.
func (s *Server) getPostRecords(q *request) (m svcmsg.Msg, _ error) {
	community := q.Text("community_name")
	limit, offset := int(q.Int("limit")), max(int(q.Int("offset")), 0)
	if limit <= 0 {
		limit = 20
	}
	list := s.storage.ListPosts
	if q.Bool("deleted") {
		list = s.storage.ListDeletedPosts
	}
	posts, err := list(community, limit, offset)
	if err != nil {
		return nil, err
	}
	total, _ := s.storage.CountPosts(community)
	m.AddInt("total", int64(total))
	for _, p := range posts {
		wire.Add(&m, postRecord(p))
	}
	return m, nil
}

// getDeletedPosts is the recycle bin of the community (bof's
// list_archived_posts), the first taken down first.
func (s *Server) getDeletedPosts(q *request) (m svcmsg.Msg, _ error) {
	offset, limit := int(q.Int("offset")), int(q.Int("limit"))
	if offset < 0 || limit < 0 {
		return nil, invalid("offset %d, limit %d", offset, limit)
	}
	posts, total, err := s.storage.ListTakenDownPosts(q.Text("community_name"), limit, offset)
	if err != nil {
		return nil, err
	}
	m.AddInt("total", int64(total))
	for _, p := range posts {
		wire.Add(&m, postRecord(p))
	}
	return m, nil
}

// archiveDeletedPosts marks posts taken down more than days ago as
// archived out of the recycle bin, keeping their data in storage.
func (s *Server) archiveDeletedPosts(q *request) (svcmsg.Msg, error) {
	days := q.Int("days")
	if days <= 0 {
		return nil, invalid("days %d", days)
	}
	n, err := s.storage.ArchiveTakenDownPosts(time.Duration(days) * 24 * time.Hour)
	if err != nil {
		return nil, invalid("%v (%d archived)", err, n)
	}
	return fields(nil, "count", n)
}

// purgeDeletedPosts removes for good the posts taken down more than days ago
// (including archived ones).
func (s *Server) purgeDeletedPosts(q *request) (svcmsg.Msg, error) {
	days := q.Int("days")
	if days <= 0 {
		return nil, invalid("days %d", days)
	}
	n, err := s.storage.PurgeTakenDownPosts(time.Duration(days) * 24 * time.Hour)
	if err != nil {
		return nil, invalid("%v (%d purged)", err, n)
	}
	return fields(nil, "count", n)
}

func (q *request) maxAge() time.Duration {
	days := q.Int("days")
	if days <= 0 {
		days = 7
	}
	return time.Duration(days) * 24 * time.Hour
}

func (s *Server) removePersonTarget(q *request) (string, model.PersonID) {
	name, id := q.person("creator_name", "creator_id")
	if id == 0 && s.users != nil && name != "" {
		if uid, _, ok := s.users.LookupUserid(name); ok && uid != 0 {
			id = model.PersonOf(uid)
		}
	}
	return name, id
}

func (s *Server) removePersonPosts(q *request) (svcmsg.Msg, error) {
	name, id := s.removePersonTarget(q)
	n, err := s.storage.RemoveUserPosts(name, id, q.maxAge())
	return fields(err, "count", n)
}

func (s *Server) removePersonComments(q *request) (svcmsg.Msg, error) {
	name, id := s.removePersonTarget(q)
	n, err := s.storage.RemoveUserComments(name, id, q.maxAge())
	return fields(err, "count", n)
}

// fetchPost writes the body of a post to path, a file under BBSHOME (or, if
// none is sent, only tells its version). A post that nest.svc does not have
// is made from the file source_path if given, before it is looked for in its
// board.
func (s *Server) fetchPost(q *request) (svcmsg.Msg, error) {
	path, source := q.Raw("path"), q.Raw("source_path")
	inHome := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(s.cfg.BBSHome, p)
	}
	if path != "" {
		path = inHome(path)
		if err := s.checkOutputPath(path, true); err != nil {
			return nil, err
		}
	}
	if source != "" && s.metaHere(q) == nil {
		if raw, err := os.ReadFile(inHome(source)); err == nil && len(raw) > 0 {
			title := s.cfg.Legacy.PostTitle(raw)
			s.storage.CreatePost(&model.Post{
				Community: q.Text("community_name"),
				PostFile:  q.Text("bbs_post_file"),
				Title:     title,
				Content:   string(s.cfg.Codec.ImportContent(raw)),
			})
		}
	}
	p, err := s.post(q)
	if err != nil {
		return nil, err
	}
	if path != "" {
		content := p.ShownContent()
		if content == "" {
			if raw := s.readDiskPostFile(p.Community, p.PostFile); len(raw) > 0 {
				content = string(s.cfg.Codec.ImportContent(raw))
				_ = s.storage.SetPostContent(p.ID, content)
			}
		}
		if err := writeFile(path, s.cfg.Codec.EncodeContent([]byte(content))); err != nil {
			return nil, err
		}
	}
	updated := p.Modified
	if updated == 0 {
		updated = p.CreatedAt
	}
	if updated == 0 {
		updated = time.Now().Unix()
	}
	return fields(nil, "updated_at", updated, "name", p.Title, "bbs_body_format", p.BodyFormat.Name())
}

// renderPost writes a post with its comments, as the file of the BBS, to path
// (a file, or a directory for a file of its name), or replies it.
func (s *Server) renderPost(q *request) (svcmsg.Msg, error) {
	p, err := s.postMeta(q)
	if err != nil {
		return nil, err
	}
	render := s.storage.RenderFullPostText
	if q.Bool("legacy") {
		render = s.storage.RenderLegacyPostText
	}
	data, err := render(p.ID, s.cfg.Codec)
	if err != nil {
		return nil, err
	}
	path := q.Raw("path")
	if path == "" {
		return fields(nil, "content", data)
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(s.cfg.BBSHome, path)
	}
	if fi, err := os.Stat(path); err == nil && fi.IsDir() {
		path = filepath.Join(path, p.PostFile)
	}
	if err := s.checkOutputPath(path, false); err != nil {
		return nil, err
	}
	return fields(writeFile(path, data), "bbs_bytes", len(data))
}

// renderMarkdown is a body as the BBS shows a Markdown post (mdansi), for
// previews in the editor.
func (s *Server) renderMarkdown(q *request) (svcmsg.Msg, error) {
	src, err := q.text("body")
	if err != nil {
		return nil, err
	}
	width := mdansi.Width
	if w := q.Int("width"); w >= 20 && w <= 400 {
		width = int(w)
	}
	return fields(nil, "content", mdansi.RenderWidth(posthead.Strip(src), width))
}

// getPostRevisions lists what a post was before its edits, the oldest first.
func (s *Server) getPostRevisions(q *request) (m svcmsg.Msg, _ error) {
	p, err := s.post(q)
	if err != nil {
		return nil, err
	}
	revs, err := s.storage.ListPostHistory(p.ID)
	if err != nil {
		return nil, err
	}
	for i, r := range revs {
		var added, removed int
		if !r.MetaOnly {
			next := p.Text()
			for j := i + 1; j < len(revs); j++ {
				if !revs[j].MetaOnly {
					next = revs[j].Text()
					break
				}
			}
			added, removed = revisionLineDelta(r.Text(), next)
		}
		wire.Add(&m, protocol.PostRevision{Revision: r.Revision, EditedAt: r.EditedAt, Editor: r.EditorName,
			Name: r.Title, LinesAdded: added, LinesRemoved: removed})
	}
	return m, nil
}

// getPostRevision is what a post was, with its text: to path (a file) as the
// BBS shows it, or in the reply, so if as_bbs.
func (s *Server) getPostRevision(q *request) (m svcmsg.Msg, _ error) {
	p, err := s.postMeta(q)
	if err != nil {
		return nil, err
	}
	r, err := s.storage.GetPostHistory(p.ID, uint32(q.Uint("bbs_revision", 32)))
	if err != nil {
		return nil, noPost("%v", err)
	}
	wire.Add(&m, protocol.PostRevision{Revision: r.Revision, EditedAt: r.EditedAt, Editor: r.EditorName, Name: r.Title})
	path := q.Raw("path")
	switch {
	case path != "":
		return m, writeFile(path, s.cfg.Codec.EncodeContent([]byte(r.BBSContent())))
	case q.Bool("as_bbs"):
		m.Add("body", r.BBSContent())
	default:
		m.Add("body", r.Text())
	}
	return m, nil
}

// checkCrosspost tells whether a post may be copied to a community; the
// message of an error about a limit is the limit (storage.CheckCrosspost).
func (s *Server) checkCrosspost(q *request) (svcmsg.Msg, error) {
	p, err := s.postMeta(q)
	if err != nil {
		return nil, err
	}
	name, id := q.person("creator_name", "creator_id")
	return done(s.storage.CheckCrosspost(storage.CrosspostCheck{
		SourceCommunity: p.Community,
		SourcePostFile:  p.PostFile,
		TargetCommunity: q.Text("to_community_name"),
		CreatorName:     name,
		CreatorID:       id,
		Exempt:          q.Bool("bbs_exempt"),
	}, s.cfg.Crosspost))
}

// createCrosspost records a copy with the original of the source, whatever
// the limits: the copy is made already.
func (s *Server) createCrosspost(q *request) (svcmsg.Msg, error) {
	p, err := s.postMeta(q)
	if err != nil {
		return nil, err
	}
	name, id := q.person("creator_name", "creator_id")
	exempt := q.Bool("bbs_exempt")
	if !exempt {
		if root, _, err := s.storage.CrosspostRoot(p.Community, p.PostFile); err == nil {
			exempt = s.cfg.Crosspost.ExemptBoard(root)
		}
	}
	rec, count, err := s.storage.AddCrosspost(p.Community, p.PostFile, q.Text("to_community_name"), q.Text("to_bbs_post_file"),
		name, id, q.Int("published_at"), exempt)
	if err != nil {
		return nil, err
	}
	return fields(nil, "id", rec.ID, "count", count)
}

// postName is the board and the file of a post, which nest.svc needs not have
// if they are what is sent.
func (s *Server) postName(q *request) (community, file string, err error) {
	if p := s.metaHere(q); p != nil {
		return p.Community, p.PostFile, nil
	}
	if q.has("post_id") {
		return "", "", noPost("")
	}
	return q.Text("community_name"), q.Text("bbs_post_file"), nil
}

func (s *Server) getCrossposts(q *request) (m svcmsg.Msg, _ error) {
	community, file, err := s.postName(q)
	if err != nil {
		return nil, err
	}
	records, err := s.storage.GetCrossposts(community, file)
	if err != nil {
		return nil, err
	}
	for _, r := range records {
		wire.Add(&m, protocol.Crosspost{Community: r.TargetCommunity, File: r.TargetPostFile, Creator: r.CreatorName, PublishedAt: r.CreatedAt})
	}
	return m, nil
}

// getCrosspostParent is the post that a copy was made of, and who copied it.
func (s *Server) getCrosspostParent(q *request) (m svcmsg.Msg, _ error) {
	community, file, err := s.postName(q)
	if err != nil {
		return nil, err
	}
	src, r, err := s.storage.GetOriginPost(community, file)
	if err != nil {
		return nil, err
	}
	if src == nil {
		return nil, noPost("not a crosspost")
	}
	wire.Add(&m, postRecord(src))
	m.Add("bbs_crossposted_by", r.CreatorName)
	m.AddInt("bbs_crossposted_at", r.CreatedAt)
	return m, nil
}

// createComment adds a comment; one merged into the last one (bbs_merged) has
// the ID and the floor of that.
func (s *Server) createComment(q *request) (svcmsg.Msg, error) {
	content, err := q.text("content")
	if err != nil {
		return nil, err
	}
	p, err := s.post(q)
	if err != nil {
		return nil, err
	}
	if content = lineBreaks(content); model.NormalizeComment(content) == "" {
		return nil, invalid("nothing in the comment")
	}
	kind := uint8(model.LegacyTypeArrow)
	if q.has("bbs_type") {
		kind = uint8(q.Uint("bbs_type", 8))
	}
	name, id := q.person("creator_name", "creator_id")
	c := &model.Comment{
		PostID:      p.ID,
		CreatorName: name,
		CreatorID:   id,
		IP:          q.Text("bbs_ip"),
		Content:     content,
		CreatedAt:   q.publishedAt(),
		LegacyType:  kind,
	}
	if err := q.Err(); err != nil {
		return nil, err
	}
	added, err := s.storage.AddComment(c)
	if err != nil {
		return nil, err
	}
	s.notifyCommentAsync(p, added, content)
	return fields(nil, "comment_id", added.ID, "bbs_floor", added.Sequence, "published_at", c.CreatedAt,
		"bbs_merged", added.IsMerged)
}

func (s *Server) editComment(q *request) (svcmsg.Msg, error) {
	content, err := q.text("content")
	if err != nil {
		return nil, err
	}
	c, err := s.comment(q)
	if err != nil {
		return nil, err
	}
	// A comment is taken down, not emptied.
	if model.NormalizeComment(content) == "" {
		return nil, invalid("nothing in the comment")
	}
	name, id := q.actor()
	rev, err := s.storage.UpdateComment(c.PostID, c.Sequence, content, name, id)
	return fields(err, "bbs_revision", rev)
}

// deleteComment is Lemmy's DeleteComment: only its creator deletes a comment;
// moderators use REMOVE_COMMENT.
func (s *Server) deleteComment(q *request) (svcmsg.Msg, error) {
	c, err := s.comment(q)
	if err != nil {
		return nil, err
	}
	name, id := q.actor()
	if !model.IsCreator(c.CreatorName, c.CreatorID, name, id) {
		return nil, fail("no_comment_edit_allowed", "")
	}
	rev, err := s.storage.DeleteComment(c.PostID, c.Sequence, name, id, "")
	if err == nil {
		s.notifyTargetDeletedAsync(notifystore.TargetComment, c.ID, true)
	}
	return fields(err, "bbs_revision", rev)
}

// removeComment is Lemmy's RemoveComment: a moderator takes the comment down
// for reason.
func (s *Server) removeComment(q *request) (svcmsg.Msg, error) {
	c, err := s.comment(q)
	if err != nil {
		return nil, err
	}
	name, id := q.actor()
	rev, err := s.storage.RemoveComment(c.PostID, c.Sequence, name, id, s.reason(q))
	if err == nil {
		s.notifyTargetDeletedAsync(notifystore.TargetComment, c.ID, true)
	}
	return fields(err, "bbs_revision", rev)
}

// removeComments is removeComment for many comments of a post at once; those
// gone already are left out of removed.
func (s *Server) removeComments(q *request) (svcmsg.Msg, error) {
	floors := q.floors()
	if err := q.Err(); err != nil {
		return nil, err
	}
	p, err := s.postMeta(q)
	if err != nil {
		return nil, err
	}
	name, id := q.actor()
	removed, err := s.storage.RemoveComments(p.ID, floors, name, id, s.reason(q))
	s.notifyCommentsDeletedAsync(p.ID, removed)
	return fields(err, "removed", len(removed))
}

// restoreComment brings a comment taken down back. Without a person
// (operators) any; by one (Lemmy's RemoveComment, removed: false), only one a
// moderator removed, not one its creator deleted, noted in its history
// (Lemmy's mod_remove_comment).
func (s *Server) restoreComment(q *request) (svcmsg.Msg, error) {
	c, err := s.comment(q)
	if err != nil {
		return nil, err
	}
	if !q.has("person_name") {
		return done(s.storage.UndeleteComment(c.PostID, c.Sequence))
	}
	name, id := q.actor()
	rev, err := s.storage.RestoreComment(c.PostID, c.Sequence, name, id, s.reason(q))
	return fields(err, "bbs_revision", rev)
}

func (s *Server) commentRecord(c *model.Comment) protocol.Comment {
	return protocol.Comment{
		ID: c.ID, PostID: c.PostID, Floor: c.Sequence, Creator: c.CreatorName, IP: c.IP,
		PublishedAt: c.CreatedAt, UpdatedAt: c.ModifiedAt, Type: int(c.LegacyType),
		Removed: c.Removed, Deleted: c.Deleted, Reason: s.storedText(c.Reason),
		Content: model.NormalizeComment(c.Content),
	}
}

func (s *Server) getCommentRecord(q *request) (m svcmsg.Msg, _ error) {
	c, err := s.comment(q)
	if err != nil {
		return nil, err
	}
	wire.Add(&m, s.commentRecord(c))
	return m, nil
}

// getCommentRecords lists the comments of a post from floor start; with
// creator_name, those of a person, counted from the first.
func (s *Server) getCommentRecords(q *request) (m svcmsg.Msg, _ error) {
	start, limit := uint32(q.Uint("bbs_start", 32)), uint32(q.Uint("limit", 32))
	name, id := q.person("creator_name", "creator_id")
	if err := q.Err(); err != nil {
		return nil, err
	}
	p, err := s.postMeta(q)
	if err != nil {
		return nil, err
	}
	if limit == 0 {
		limit = 1000
	}
	comments, err := s.storage.GetCommentsFiltered(p.ID, max(start, 1), limit, name, id)
	if err != nil {
		return nil, err
	}
	total := len(comments)
	if name == "" {
		total, _ = s.storage.GetCommentCount(p.ID)
	}
	m.AddInt("total", int64(total))
	for _, c := range comments {
		wire.Add(&m, s.commentRecord(c))
	}
	return m, nil
}

func (s *Server) getCommentCount(q *request) (svcmsg.Msg, error) {
	p := s.metaHere(q)
	if p == nil {
		return nil, noPost("")
	}
	n, err := s.storage.GetCommentCount(p.ID)
	return fields(err, "count", n)
}

func (s *Server) commentRevision(r *model.CommentRevision) protocol.CommentRevision {
	action := r.Action
	if action == "" {
		action = "edit"
	}
	return protocol.CommentRevision{Revision: r.Revision, EditedAt: r.EditedAt, Editor: r.EditorName,
		Action: action, Reason: s.storedText(r.Reason), Content: model.NormalizeComment(r.Content)}
}

// getCommentRevisions lists what a comment was before its changes, the
// oldest first.
func (s *Server) getCommentRevisions(q *request) (m svcmsg.Msg, _ error) {
	c, err := s.comment(q)
	if err != nil {
		return nil, err
	}
	revs, err := s.storage.ListCommentHistory(c.PostID, c.Sequence)
	if err != nil {
		return nil, err
	}
	for _, r := range revs {
		wire.Add(&m, s.commentRevision(r))
	}
	return m, nil
}

func (s *Server) getCommentRevision(q *request) (m svcmsg.Msg, _ error) {
	c, err := s.comment(q)
	if err != nil {
		return nil, err
	}
	r, err := s.storage.GetCommentHistory(c.PostID, c.Sequence, uint32(q.Uint("bbs_revision", 32)))
	if err != nil {
		return nil, fail(errComment, "%v", err)
	}
	wire.Add(&m, s.commentRevision(r))
	return m, nil
}

// revisionLineDelta counts lines added and removed from oldText to newText.
func revisionLineDelta(oldText, newText string) (added, removed int) {
	oldLines := splitDeltaLines(oldText)
	newLines := splitDeltaLines(newText)
	counts := make(map[string]int, len(oldLines))
	for _, l := range oldLines {
		counts[l]++
	}
	for _, l := range newLines {
		if counts[l] > 0 {
			counts[l]--
		} else {
			added++
		}
	}
	for _, n := range counts {
		removed += n
	}
	return added, removed
}

func splitDeltaLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

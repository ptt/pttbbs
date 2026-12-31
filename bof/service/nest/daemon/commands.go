// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"log"
	"maps"
	"path/filepath"
	"strings"
	"time"

	"bof/lib/svcmsg"
	"bof/service/nest/protocol"
	"bof/service/nest/storage"
)

type command struct {
	do func(s *Server, q *request) (svcmsg.Msg, error)
	// need is the fields it cannot do without.
	need []string
	// writes is the fields with a community that a lock refuses it in (that of
	// post_id or comment_id too); nil if a lock does not matter.
	writes []string
	// hiddenRefuses: a hidden post (PTT: locked) refuses it.
	hiddenRefuses bool
	// archivedRefuses: an archived post refuses it.
	archivedRefuses bool
}

var here = []string{"community_name"}

func read(do func(s *Server, q *request) (svcmsg.Msg, error), need ...string) command {
	return command{do: do, need: need}
}

func write(do func(s *Server, q *request) (svcmsg.Msg, error), need ...string) command {
	return command{do: do, need: need, writes: here}
}

// change is a write that a hidden post refuses.
func change(do func(s *Server, q *request) (svcmsg.Msg, error), need ...string) command {
	return command{do: do, need: need, writes: here, hiddenRefuses: true}
}

// react is a change that an archived post refuses too: a comment, a vote or
// an edit. It can still be deleted or removed, and its comments too.
func react(do func(s *Server, q *request) (svcmsg.Msg, error), need ...string) command {
	c := change(do, need...)
	c.archivedRefuses = true
	return c
}

// fields replies with the fields kv; done with none.
func fields(err error, kv ...any) (svcmsg.Msg, error) {
	if err != nil {
		return nil, err
	}
	return svcmsg.Fields(kv...), nil
}

func done(err error) (svcmsg.Msg, error) { return nil, err }

var commands map[string]command

func init() {
	commands = map[string]command{
		// Posts
		protocol.CmdCreatePost:              write((*Server).createPost, "community_name", "bbs_post_file"),
		protocol.CmdEditPost:                react((*Server).editPost),
		protocol.CmdDeletePost:              write((*Server).deletePost),
		protocol.CmdRemovePost:              write((*Server).removePost),
		protocol.CmdPurgePost:               change((*Server).purgePost),
		protocol.CmdCreatePostLike:          react((*Server).createPostLike, "score"),
		protocol.CmdListPostLikes:           read((*Server).listPostLikes),
		protocol.CmdBBSResetPostScore:       write((*Server).resetPostScore),
		protocol.CmdBBSHidePost:             write((*Server).hidePost, "hidden"),
		protocol.CmdBBSRestorePost:          write((*Server).restorePost),
		protocol.CmdBBSSetPostMeta:          write((*Server).setPostMeta, "bbs_modes", "bbs_money"),
		protocol.CmdBBSSetPostBody:          change((*Server).setPostBody, "body"),
		protocol.CmdBBSGetPostRecord:        read((*Server).getPostRecord),
		protocol.CmdBBSGetPostRecords:       read((*Server).getPostRecords, "community_name"),
		protocol.CmdBBSGetDeletedPosts:      read((*Server).getDeletedPosts, "community_name"),
		protocol.CmdBBSArchiveDeletedPosts:  read((*Server).archiveDeletedPosts, "days"),
		protocol.CmdBBSArchivePosts:         write((*Server).archivePosts, "community_name", "bbs_keep"),
		protocol.CmdBBSGetArchivedYears:     read((*Server).getArchivedYears, "community_name"),
		protocol.CmdBBSPurgeDeletedPosts:    read((*Server).purgeDeletedPosts, "days"),
		protocol.CmdBBSRemovePersonPosts:    read((*Server).removePersonPosts, "creator_name"),
		protocol.CmdBBSRemovePersonComments: read((*Server).removePersonComments, "creator_name"),
		protocol.CmdBBSFetchPost:            read((*Server).fetchPost),
		protocol.CmdBBSRenderPost:           read((*Server).renderPost),
		protocol.CmdBBSRenderMarkdown:       read((*Server).renderMarkdown, "body"),
		protocol.CmdBBSGetPostRevisions:     read((*Server).getPostRevisions),
		protocol.CmdBBSGetPostRevision:      read((*Server).getPostRevision, "bbs_revision"),
		protocol.CmdBBSCheckCrosspost:       {do: (*Server).checkCrosspost, need: []string{"to_community_name"}, writes: []string{"to_community_name"}},
		protocol.CmdBBSCreateCrosspost: {do: (*Server).createCrosspost, need: []string{"to_community_name", "to_bbs_post_file"},
			writes: []string{"community_name", "to_community_name"}},
		protocol.CmdBBSGetCrossposts:      read((*Server).getCrossposts),
		protocol.CmdBBSGetCrosspostParent: read((*Server).getCrosspostParent),

		// Comments
		protocol.CmdCreateComment:          react((*Server).createComment, "content"),
		protocol.CmdEditComment:            react((*Server).editComment, "content"),
		protocol.CmdDeleteComment:          write((*Server).deleteComment),
		protocol.CmdRemoveComment:          write((*Server).removeComment),
		protocol.CmdBBSRemoveComments:      write((*Server).removeComments, "bbs_floor"),
		protocol.CmdBBSRestoreComment:      write((*Server).restoreComment),
		protocol.CmdBBSGetCommentRecord:    read((*Server).getCommentRecord),
		protocol.CmdBBSGetCommentRecords:   read((*Server).getCommentRecords),
		protocol.CmdBBSGetCommentCount:     read((*Server).getCommentCount),
		protocol.CmdBBSGetCommentRevisions: read((*Server).getCommentRevisions),
		protocol.CmdBBSGetCommentRevision:  read((*Server).getCommentRevision, "bbs_revision"),

		// Communities
		protocol.CmdListCommunities:          read((*Server).listCommunities),
		protocol.CmdGetCommunity:             read((*Server).getCommunity),
		protocol.CmdRemoveCommunity:          read((*Server).removeCommunity, "community_name"),
		protocol.CmdPurgeCommunity:           read((*Server).purgeCommunity),
		protocol.CmdBBSRenameCommunity:       read((*Server).renameCommunity, "community_name", "new_community_name"),
		protocol.CmdBBSMergeCommunity:        read((*Server).mergeCommunity, "community_name", "to_community_name"),
		protocol.CmdBBSMoveCommunity:         read((*Server).moveCommunity, "community_name", "shard"),
		protocol.CmdBBSRestoreCommunity:      read((*Server).restoreCommunity, "community_name", "dir"),
		protocol.CmdBBSLockCommunity:         read((*Server).lockCommunity, "community_name", "locked_by"),
		protocol.CmdBBSUnlockCommunity:       read((*Server).unlockCommunity, "community_name"),
		protocol.CmdBBSListCommunityLocks:    read((*Server).listCommunityLocks),
		protocol.CmdBBSSyncBoard:             read((*Server).syncBoard, "bbs_board_id"),
		protocol.CmdBBSSyncBoards:            read((*Server).syncBoards),
		protocol.CmdBBSSyncBoardLinks:        read((*Server).syncBoardLinks),
		protocol.CmdBBSSetCommunity:          read((*Server).setCommunity, "community_name", "text"),
		protocol.CmdBBSSyncDIR:               read((*Server).syncDir, "community_name"),
		protocol.CmdBBSSplitSiteSig:          read((*Server).splitSiteSig, "community_name"),
		protocol.CmdBBSLinkCrossposts:        read((*Server).linkCrossposts),
		protocol.CmdBBSFixCommunityPublished: read((*Server).fixCommunityPublished),

		// The modlog, the reports and the bans
		protocol.CmdGetModlog:             read((*Server).getModlog),
		protocol.CmdBBSCreateModlog:       read((*Server).createModlog, "community_name"),
		protocol.CmdBBSRenderModlog:       read((*Server).renderModlog, "community_name"),
		protocol.CmdCreatePostReport:      write((*Server).createReport, "community_name", "bbs_post_file"),
		protocol.CmdCreateCommentReport:   write((*Server).createReport, "community_name", "bbs_post_file", "bbs_floor"),
		protocol.CmdResolvePostReport:     write((*Server).resolveReport, "community_name", "report_id", "resolved"),
		protocol.CmdResolveCommentReport:  write((*Server).resolveReport, "community_name", "report_id", "resolved"),
		protocol.CmdBBSResolveItemReports: write((*Server).resolveItemReports, "community_name", "bbs_post_file", "resolved"),
		protocol.CmdBBSListReports:        read((*Server).listReports),
		protocol.CmdBanFromCommunity:      write((*Server).banFromCommunity, "community_name", "person_name", "ban"),
		protocol.CmdBBSListCommunityBans:  read((*Server).listCommunityBans),
		protocol.CmdBBSImportModeration:   read((*Server).importModeration, "community_name"),
		protocol.CmdBBSImportBans:         read((*Server).importBans),
		protocol.CmdBBSRenderBans:         read((*Server).renderBans),

		// For operators
		protocol.CmdBBSSearchPosts:        read((*Server).searchPosts),
		protocol.CmdBBSSearchComments:     read((*Server).searchComments),
		protocol.CmdBBSReindexComments:    read((*Server).reindexComments),
		protocol.CmdBBSConvertHiddenPosts: read((*Server).convertHidden, "do"),
		protocol.CmdBBSConvertPersons:     read((*Server).convertPersons, "do"),
		protocol.CmdQuerySQL:              read((*Server).querySQL, "query"),
		protocol.CmdRepair: read(func(s *Server, q *request) (svcmsg.Msg, error) {
			var spec protocol.Repair
			q.Into(&spec)
			if err := q.Err(); err != nil {
				return nil, err
			}
			st, err := s.repair(spec, q.Texts("community_name"))
			return fields(err, "text", st.String())
		}),
		protocol.CmdRepairNames: read(func(s *Server, q *request) (svcmsg.Msg, error) {
			st, err := s.storage.RepairNames(storage.RepairNamesOptions{
				DryRun: q.Bool("dry"), Comments: q.Bool("comments"), Ctx: s.ctx,
				Progress: func(msg string) { log.Printf("[nest.svc] repair-names: %s", msg) },
			})
			if err != nil {
				return nil, invalid("%v (%s)", err, st)
			}
			return fields(nil, "text", st.String())
		}),
		protocol.CmdBackup: read((*Server).backup),
	}
	maps.Copy(commands, views)
}

// backup writes a checkpoint: name is one, for each engine in
// <DataDir>/backup/<name> on its own disk (default: the time), or an absolute
// path (<path>/shard-<N> with multiple engines).
func (s *Server) backup(q *request) (svcmsg.Msg, error) {
	dest := q.Raw("name")
	if dest == "" {
		dest = time.Now().Format("20060102-150405")
	}
	if !filepath.IsAbs(dest) && !storage.IsValidBackupName(dest) {
		return nil, invalid("BACKUP destination must be a name ([A-Za-z0-9._-]) or an absolute path")
	}
	start := time.Now()
	dirs, err := s.storage.Backup(dest)
	if err != nil {
		log.Printf("[nest.svc] Backup %s failed: %v", dest, err)
		return nil, err
	}
	elapsed := time.Since(start)
	log.Printf("[nest.svc] Backup %s written in %v: %s", dest, elapsed, strings.Join(dirs, ", "))
	return fields(nil, "ms", elapsed.Milliseconds(), "path", dirs)
}

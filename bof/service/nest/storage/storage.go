// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"time"

	"bof/service/nest/model"
	"bof/siteapi"
)

// Storage defines the uniform interface for single-engine and multi-engine post storage
type Storage interface {
	CreatePost(p *model.Post) (*model.Post, error)
	GetPost(postID uint64) (*model.Post, error)
	GetPostByCommunityFile(community, postFile string) (*model.Post, error)
	// GetPostMeta* are GetPost* without the content (see Engine.GetPostMeta).
	GetPostMeta(postID uint64) (*model.Post, error)
	GetPostMetaByCommunityFile(community, postFile string) (*model.Post, error)
	// HidePost hides a post (what PTT calls locking it) or shows it again.
	HidePost(postID uint64, hidden bool, editorName string, editorID model.PersonID) error
	HidePostByCommunityFile(community, postFile string, hidden bool, editorName string, editorID model.PersonID) error
	// ConvertHiddenPosts converts posts hidden before dbe073bd7, online.
	ConvertHiddenPosts(ctx context.Context, dryRun bool, step func(ConvertHiddenStep)) error
	CountPosts(community string) (int, error)
	ListPostMeta(community string) ([]*model.Post, error)
	SetPostMeta(community, postFile string, filemode, money int) error
	ListPosts(community string, limit, offset int) ([]*model.Post, error)
	// QueryPosts lists posts as Lemmy's GetPosts does.
	QueryPosts(q PostQuery) ([]*model.Post, error)
	CountPostsQuery(q PostQuery) (int, error)
	// SearchPosts lists posts as Lemmy's Search does (type_ Posts).
	SearchPosts(q PostSearch) ([]*model.Post, error)
	// SearchComments lists comments as Lemmy's Search does (type_ Comments).
	SearchComments(q CommentSearch) ([]*CommentSearchHit, error)
	CountCommentsQuery(q CommentSearch) (int, error)
	// ReindexComments backfills the 't' time index in comments.pebble.
	ReindexComments(since int64) (scanned, indexed int, err error)
	// QuerySQL runs a read-only query on meta.sqlite3 (for admins).
	QuerySQL(ctx context.Context, query string, limit int) (*SQLResult, error)
	ListDeletedPosts(community string, limit, offset int) ([]*model.Post, error)
	// ListTakenDownPosts lists the recycle bin of a community, the first
	// taken down first, and how many it has.
	ListTakenDownPosts(community string, limit, offset int) ([]*model.Post, int, error)
	// ArchiveTakenDownPosts marks posts taken down more than maxAge ago as
	// archived out of the recycle bin (bbs_archived_at), keeping their data.
	ArchiveTakenDownPosts(maxAge time.Duration) (int, error)
	// PurgeTakenDownPosts removes for good the posts taken down more than
	// maxAge ago (including archived ones).
	PurgeTakenDownPosts(maxAge time.Duration) (int, error)
	// ArchivePosts, and what is archived (see archive.go).
	ArchivePosts(communityID int64, keep int, dryRun bool) (int, error)
	ArchivedFiles(communityID int64) (map[string]bool, error)
	ArchivedYears(communityID int64) ([]ArchivedYear, error)
	GetReplies(parentID uint64, limit, offset int) ([]*model.Post, error)
	GetThread(rootID uint64) ([]*model.Post, error)
	// AddCrosspost records a crosspost with the original of the source;
	// exempt ones are not counted by CheckCrosspost.
	AddCrosspost(srcCommunity, srcPostFile, targetCommunity, targetPostFile, creatorName string, creatorID model.PersonID, createdAt int64, exempt bool) (*model.CrosspostRecord, int, error)
	// CheckCrosspost returns a *CrosspostLimitError if the crosspost may
	// not be made.
	CheckCrosspost(req CrosspostCheck, lim CrosspostLimits) error
	// CrosspostRoot returns the original of a post (itself if none).
	CrosspostRoot(community, postFile string) (string, string, error)
	GetCrossposts(community, postFile string) ([]*model.CrosspostRecord, error)
	GetOriginPost(targetCommunity, targetPostFile string) (*model.Post, *model.CrosspostRecord, error)
	AddComment(c *model.Comment) (*model.Comment, error)
	// GetComment returns the comment with the given (global) comment ID.
	GetComment(commentID uint64) (*model.Comment, error)
	GetComments(postID uint64, startFloor, limit uint32) ([]*model.Comment, error)
	GetCommentsFiltered(postID uint64, startFloor, limit uint32, creatorName string, creatorID model.PersonID) ([]*model.Comment, error)
	GetCommentCount(postID uint64) (int, error)
	GetCommentCountByCommunityFile(community, postFile string) (int, error)
	GetCommentsByCommunityFile(community, postFile string, startFloor, limit uint32) ([]*model.Comment, error)
	GetCommentsByCommunityFileFiltered(community, postFile string, startFloor, limit uint32, creatorName string, creatorID model.PersonID) ([]*model.Comment, error)
	RemoveUserComments(author string, creatorID model.PersonID, maxAge time.Duration) (int, error)
	RemoveUserPosts(author string, creatorID model.PersonID, maxAge time.Duration) (int, error)
	// ClearCommunity removes all posts of a community, which stays registered.
	ClearCommunity(community string) (int, int, error)
	// RenameCommunity changes the name of a community and returns its ID.
	RenameCommunity(oldName, newName string) (int64, error)
	// RemoveCommunity takes a community down as the site does (Lemmy's
	// RemoveCommunity, by mod for reason), keeping its posts under its ID,
	// and returns its ID; the name becomes free.
	RemoveCommunity(name string, mod model.PersonID, reason string) (int64, error)
	// PurgeCommunity removes all posts of the community id and unregisters it.
	PurgeCommunity(id int64) (int, int, error)
	// MergeCommunity moves the posts of community from to community to,
	// except for those whose post file to already has, and returns the
	// numbers of posts moved and left behind.
	MergeCommunity(from, to string) (int, int, error)
	// MoveCommunity moves community name (with its posts, which keep their
	// IDs) to engine shard and returns the number of posts moved.
	MoveCommunity(name string, shard int) (int, error)
	// RestoreCommunity makes the posts of a community what a backup has.
	RestoreCommunity(opts RestoreCommunityOptions) (*RestoreCommunityResult, error)
	// Communities returns the community registry.
	Communities() *CommunityRegistry
	PurgePost(postID uint64) error
	PurgePostByCommunityFile(community, postFile string) error
	VotePost(postID uint64, personName string, personID model.PersonID, newVote model.VoteType, createdAt int64, ip string) (int, int, error)
	VoteComment(commentID uint64, personID model.PersonID, newVote model.VoteType, createdAt int64) (int, int, error)
	GetCommentVotes(commentIDs []uint64, viewerID model.PersonID) (map[uint64]model.CommentVoteCounts, error)
	GetVotes(postID uint64) ([]*model.VoteRecord, error)
	GetVotesByCommunityFile(community, postFile string) ([]*model.VoteRecord, error)
	ResetVotes(postID uint64) error
	ResetVotesByCommunityFile(community, postFile string) error
	SetPostContent(postID uint64, content string) error
	OverwritePostContent(postID uint64, content string, touch bool) (*model.Post, error)
	Repair(o RepairOptions) (RepairStats, error)
	// RepairNames fixes creator names that are not UTF-8 (repairnames.go).
	RepairNames(o RepairNamesOptions) (RepairNamesStats, error)
	RenderFullPostText(postID uint64, c siteapi.Codec) ([]byte, error)
	RenderLegacyPostText(postID uint64, c siteapi.Codec) ([]byte, error)
	RenderCommunity(opts RenderCommunityOptions) (int, error)
	UpdatePost(postID uint64, newTitle, newContent, editorName string, editorID model.PersonID, expectedModified int64) (uint32, int64, error)
	UpdatePostByCommunityFile(community, postFile, newTitle, newContent, editorName string, editorID model.PersonID, expectedModified int64) (uint32, int64, error)
	// UpdatePostBody is UpdatePost without the header lines of a BBS post,
	// which it keeps.
	UpdatePostBody(postID uint64, newTitle, newBody string, format *model.BodyFormat, editorName string, editorID model.PersonID, expectedModified int64) (uint32, int64, error)
	// UpdatePostFormat is UpdatePost that also sets the format of the body.
	UpdatePostFormat(postID uint64, newTitle, newContent string, format model.BodyFormat, editorName string, editorID model.PersonID, expectedModified int64) (uint32, int64, error)
	// SetPostEditMarkByCommunityFile sets the line of the last edit of a
	// post, in place of those before.
	SetPostEditMarkByCommunityFile(community, postFile, mark string) error
	// SplitSiteSigs takes the site signatures out of the bodies of the
	// posts of a community that still have them (see SplitSiteSig).
	SplitSiteSigs(community string, dryRun bool) (SiteSigStats, error)
	UpdatePostTitle(postID uint64, newTitle, editorName string, editorID model.PersonID) (uint32, error)
	UpdatePostTitleByCommunityFile(community, postFile, newTitle, editorName string, editorID model.PersonID) (uint32, error)
	DeletePost(postID uint64, deleterName string, deleterID model.PersonID, reason string) (uint32, error)
	DeletePostByCommunityFile(community, postFile, deleterName string, deleterID model.PersonID, reason string) (uint32, error)
	// RemovePost takes a post down as removed by a moderator (Lemmy's
	// RemovePost), even if the moderator created it.
	RemovePost(postID uint64, modName string, modID model.PersonID, reason string) (uint32, error)
	UndeletePost(postID uint64) error
	UndeletePostByCommunityFile(community, postFile string) error
	UpdateComment(postID uint64, seq uint32, newContent, editorName string, editorID model.PersonID) (uint32, error)
	UpdateCommentByCommunityFile(community, postFile string, seq uint32, newContent, editorName string, editorID model.PersonID) (uint32, error)
	DeleteComment(postID uint64, seq uint32, deleterName string, deleterID model.PersonID, reason string) (uint32, error)
	DeleteCommentByCommunityFile(community, postFile string, seq uint32, deleterName string, deleterID model.PersonID, reason string) (uint32, error)
	// RemoveComment takes a comment down as removed by a moderator (Lemmy's
	// RemoveComment), even if the moderator created it.
	RemoveComment(postID uint64, seq uint32, modName string, modID model.PersonID, reason string) (uint32, error)
	// RemoveComments is RemoveComment for many comments of a post, rendered
	// once. It gives those it removed: not the missing, nor those removed
	// already.
	RemoveComments(postID uint64, seqs []uint32, modName string, modID model.PersonID, reason string) ([]uint32, error)
	UndeleteComment(postID uint64, seq uint32) error
	// RestoreComment brings back a comment a moderator removed (Lemmy's
	// RemoveComment, removed: false), noting it in its history.
	RestoreComment(postID uint64, seq uint32, modName string, modID model.PersonID, reason string) (uint32, error)
	UndeleteCommentByCommunityFile(community, postFile string, seq uint32) error
	GetPostHistory(postID uint64, rev uint32) (*model.PostRevision, error)
	ListPostHistory(postID uint64) ([]*model.PostRevision, error)
	GetCommentHistory(postID uint64, seq uint32, rev uint32) (*model.CommentRevision, error)
	ListCommentHistory(postID uint64, seq uint32) ([]*model.CommentRevision, error)
	ImportPostBatch(batch []*ImportedPostData, renderTarget string, legacyFormat ...bool) error
	// LinkCrossposts adds the crosspost records of the copies whose
	// sources are there now (see crosspost.go).
	LinkCrossposts() (LinkStats, error)
	RebuildSQLiteFromPebble() (int, int, error)
	// RecountPosts corrects the post counters from the comments and votes.
	RecountPosts() (int, error)
	// ConvertPersons rewrites the persons kept before person IDs, online
	// (see convertpersons.go), until done or ctx ends.
	ConvertPersons(ctx context.Context, o ConvertOptions) (ConvertStatus, error)
	// RestoreZeroedPersons reverses zeroed records from ConvertPersons logs.
	RestoreZeroedPersons(ctx context.Context, paths []string) (int64, error)
	// CountPersons counts person ID formats across all stores read-only.
	CountPersons(ctx context.Context, progress func(PersonCountProgress)) ([]PersonCountRow, error)
	Backup(dest string) ([]string, error)
	// Sync makes the writes so far durable (they are committed without
	// sync); nest.svc also does it every FlushSeconds.
	Sync() error
	Close() error
}

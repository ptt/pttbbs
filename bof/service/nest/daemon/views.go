// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bof/lib/svcmsg"
	"bof/lib/wire"
	"bof/service/nest/lemmy"
	"bof/service/nest/protocol"
)

// view is a command of package lemmy, whose request is the fields of T.
func view[T any](do func(l *lemmy.Service, r T) (svcmsg.Msg, error), need ...string) command {
	return command{need: need, do: func(s *Server, q *request) (svcmsg.Msg, error) {
		var r T
		q.Into(&r)
		if err := q.Err(); err != nil {
			return nil, err
		}
		return do(&lemmy.Service{Storage: s.storage}, r)
	}}
}

// one is a reply of an item.
func one[T any](v T, err error) (svcmsg.Msg, error) {
	if err != nil {
		return nil, err
	}
	return wire.Msg(v), nil
}

// many is a reply of a list.
func many[T any](items []T, err error) (m svcmsg.Msg, _ error) {
	for i := range items {
		wire.Add(&m, &items[i])
	}
	return m, err
}

// getComments gives the comments, then their posts if they are of a person.
func getComments(l *lemmy.Service, r protocol.GetComments) (svcmsg.Msg, error) {
	comments, posts, err := l.GetComments(r)
	if err != nil {
		return nil, err
	}
	m, _ := many(comments, nil)
	p, _ := many(posts, nil)
	return append(m, p...), nil
}

var views = map[string]command{
	protocol.CmdGetPosts:    view(func(l *lemmy.Service, r protocol.GetPosts) (svcmsg.Msg, error) { return many(l.GetPosts(r)) }),
	protocol.CmdGetPost:     view(func(l *lemmy.Service, r protocol.GetPost) (svcmsg.Msg, error) { return one(l.GetPost(r)) }),
	protocol.CmdGetComments: view(getComments),
	protocol.CmdGetComment:  view(func(l *lemmy.Service, r protocol.GetComment) (svcmsg.Msg, error) { return one(l.GetComment(r)) }),
	protocol.CmdCreateCommentLike: view(func(l *lemmy.Service, r protocol.CreateCommentLike) (svcmsg.Msg, error) {
		return one(l.CreateCommentLike(r))
	}),
	protocol.CmdFollowCommunity: view(func(l *lemmy.Service, r protocol.FollowCommunity) (svcmsg.Msg, error) {
		return one(l.FollowCommunity(r))
	}),
	protocol.CmdGetFollowedCommunities: read(func(s *Server, q *request) (svcmsg.Msg, error) {
		return many(s.lemmy().GetFollowedCommunities(q.Int("person_id"), q.Bool("bbs_all")))
	}),
	protocol.CmdBBSGetPostsByID: read(func(s *Server, q *request) (svcmsg.Msg, error) {
		return many(s.lemmy().BBSGetPosts(q.Ints("post_id"), q.Bool("bbs_all")), nil)
	}),
	protocol.CmdBBSGetPersonCounts: read(func(s *Server, q *request) (svcmsg.Msg, error) {
		posts, comments, err := s.lemmy().GetPersonCounts(q.Text("creator_name"), q.Int("bbs_since"))
		return fields(err, "post_count", posts, "comment_count", comments)
	}, "creator_name"),
	protocol.CmdBBSGetCommunityIds: read(func(s *Server, q *request) (svcmsg.Msg, error) {
		return many(s.lemmy().BBSGetCommunityIDs(), nil)
	}),
	protocol.CmdBBSGetReportCounts: read(func(s *Server, q *request) (svcmsg.Msg, error) {
		return many(s.lemmy().BBSGetReportCounts())
	}),
	protocol.CmdBBSGetPostAuthor: read(func(s *Server, q *request) (svcmsg.Msg, error) {
		return one(s.lemmy().BBSGetPostAuthor(q.Int("post_id")))
	}),
	protocol.CmdBBSGetCommentAuthor: read(func(s *Server, q *request) (svcmsg.Msg, error) {
		return one(s.lemmy().BBSGetCommentAuthor(q.Int("comment_id")))
	}),
}

func (s *Server) lemmy() *lemmy.Service { return &lemmy.Service{Storage: s.storage} }

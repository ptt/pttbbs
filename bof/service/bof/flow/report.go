// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package flow

type reportBBS interface {
	CreateReport(a Actor, post int32, floor int, comment, reason string) (Report, error)
	ResolveReport(a Actor, board string, typ int, id int32, resolved bool) (Report, error)
	FeaturePost(a Actor, post int32, featured bool) error
	LockPost(a Actor, post int32, locked bool) error
	HidePost(a Actor, post int32, hidden bool, reason string) error
	SetPostModes(a Actor, post int32, enable, disable []string) error
}

// Report is of a post (Type 1), or of the comment at Floor (2).
type Report struct {
	ID                                       int32
	Type, Floor                              int
	Published, Updated                       int64
	Resolved                                 bool
	Creator, Resolver, Board, File, PostName string
	Comment, Reason                          string
}

func (f *Flows) ResolveReport(a Actor, board string, typ int, id int32, resolved bool) (Report, error) {
	if typ != 1 && typ != 2 {
		return Report{}, &Error{ErrInvalid.Name, "type"}
	}
	return f.BBS.ResolveReport(a, board, typ, id, resolved)
}

func (f *Flows) SetPostModes(a Actor, post int32, enable, disable []string) error {
	if len(enable)+len(disable) == 0 {
		return &Error{ErrInvalid.Name, "enable"}
	}
	return f.BBS.SetPostModes(a, post, enable, disable)
}

func (f *Flows) HidePost(a Actor, post int32, hidden bool, reason string) error {
	reason = oneLine(reason)
	if hidden && reason == "" {
		return &Error{ErrInvalid.Name, "reason"}
	}
	return f.BBS.HidePost(a, post, hidden, reason)
}

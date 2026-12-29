// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package importer

import (
	"bof/service/nest/model"
)

// ConvertParsedComments turns the comments parsed from a legacy article into
// comments and votes (the last 推 or 噓 of each user counts, with where it
// came from), resolving the person IDs of their authors as of the time of
// each comment.
func ConvertParsedComments(parsed []*ParsedComment, users model.UserResolver) (comments []*model.Comment, votes []*model.VoteRecord, upvotes, downvotes int) {
	// Keyed like model.EncodeVoteKey, so that a user who changed the case
	// of the ID has one vote, as in votes.pebble.
	voteOf := make(map[string]*model.VoteRecord)
	for _, pc := range parsed {
		personID := model.ResolvePersonID(users, pc.CreatorName, 0, pc.CTime)
		vote := model.VoteNeutral
		if pc.CommentType == "推" || pc.LegacyType == model.LegacyTypePush {
			vote = model.VoteUp
		} else if pc.CommentType == "噓" || pc.LegacyType == model.LegacyTypeBoo {
			vote = model.VoteDown
		}
		if vote != model.VoteNeutral {
			key := string(model.EncodeVoteKey(0, personID, pc.CreatorName))
			if v, ok := voteOf[key]; ok {
				v.Vote, v.PersonName, v.CreatedAt, v.IP = vote, pc.CreatorName, pc.CTime, pc.IP
			} else {
				v = &model.VoteRecord{PersonName: pc.CreatorName, PersonID: personID, Vote: vote, CreatedAt: pc.CTime, IP: pc.IP}
				voteOf[key] = v
				votes = append(votes, v)
			}
		}
		c := &model.Comment{
			CreatorName:   pc.CreatorName,
			CreatorID:     personID,
			Content:       pc.Content,
			IP:            pc.IP,
			CreatedAt:     pc.CTime,
			LastCommentAt: pc.LastCTime,
			LegacyType:    pc.LegacyType,
		}
		// A floor nest.svc wrote keeps what it said of itself; when it was
		// edited or taken down is not in the article, so its time is used.
		if pc.Edited {
			c.ModifiedAt = pc.CTime
		}
		if pc.Deleted || pc.Removed {
			c.Deleted, c.Removed, c.Reason, c.DeletedAt = pc.Deleted, pc.Removed, pc.Reason, pc.CTime
		}
		comments = append(comments, c)
	}
	for _, v := range votes {
		if v.Vote == model.VoteUp {
			upvotes++
		} else {
			downvotes++
		}
	}
	return comments, votes, upvotes, downvotes
}

// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package storage

import (
	"fmt"

	"bof/service/nest/model"
)

// takeSiteSig moves the site signature at the end of the body of p into
// BBSSiteSig (model.SplitSiteSig), unless kept apart already, and the edit
// lines in it out: the last one into BBSEditMark, unless that has a newer
// one already. What it tells is kept as such (TakeOrigin) if it can be.
// Reports whether p changed.
func takeSiteSig(p *model.Post) bool {
	if p.BodyFormat == model.BodyFormatMarkdown {
		return p.TakeOrigin() // kept apart from the start
	}
	changed := false
	if p.SiteSig() == "" {
		body, sig, ok := model.SplitSiteSig(p.Content)
		if !ok {
			return false
		}
		p.Content, p.BBSSiteSig, changed = body, sig, true
	}
	if rest, last := model.TakeEditMarks(p.BBSSiteSig); last != "" {
		p.BBSSiteSig, changed = rest, true
		if p.BBSEditMark == "" {
			p.BBSEditMark = last
		}
	}
	return p.TakeOrigin() || changed
}

// SiteSigStats tells what SplitSiteSigs did.
type SiteSigStats struct {
	Posts    int // posts read
	Split    int // site signatures taken out of the body, or of their text
	Rendered int // posts rendered again (or to be), as their lines look different
}

// SplitSiteSigs takes the site signatures out of the bodies of the posts
// of community (deleted ones too) that still have them, and makes those
// kept as text into what they tell. Bodies whose end
// is not one (e.g. copies, which end with who copied them) stay as they
// are. Neither a revision nor the modified time is made.
func (e *Engine) SplitSiteSigs(community string, dryRun bool) (SiteSigStats, error) {
	var st SiteSigStats
	cid, ok := e.reg.Lookup(community)
	if !ok {
		return st, fmt.Errorf("community not found: %s", community)
	}
	rows, err := e.metaDB.Query("SELECT id FROM posts WHERE community_id = ? ORDER BY id", cid)
	if err != nil {
		return st, err
	}
	var ids []uint64
	for rows.Next() {
		var id uint64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return st, err
	}
	for _, id := range ids {
		p, err := e.GetPost(id)
		if err != nil {
			continue // Purged meanwhile.
		}
		st.Posts++
		shown := p.Text()
		if !takeSiteSig(p) {
			continue
		}
		st.Split++
		changed := !p.DeletedOrRemoved() && shown != p.Text()
		if dryRun {
			if changed {
				st.Rendered++
			}
			continue
		}
		if err := putPost(e.postsDB, p); err != nil {
			return st, fmt.Errorf("write post %d: %w", id, err)
		}
		if changed && e.RenderAndSave(p) == nil {
			st.Rendered++
		}
	}
	return st, nil
}

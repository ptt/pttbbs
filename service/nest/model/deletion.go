// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package model

import (
	"fmt"
	"strconv"
	"strings"
)

// Deletion is how a post or comment was taken down, as in Lemmy: deleted
// by its creator, removed by a moderator (or the system), who may give a
// reason, or both; each is undone on its own.
type Deletion struct {
	Deleted       bool     `json:"deleted,omitempty"`         // deleted by its creator
	Removed       bool     `json:"removed,omitempty"`         // removed by a moderator or the system
	DeletedAt     int64    `json:"deleted_at,omitempty"`      // when it was deleted or removed (Lemmy keeps it in the modlog)
	ModPersonName string   `json:"mod_person_name,omitempty"` // who removed it
	ModPersonID   PersonID `json:"mod_person_id,omitempty"`
	Reason        string   `json:"reason,omitempty"` // why it was removed
}

// DeletedOrRemoved reports whether it has been taken down at all.
func (d *Deletion) DeletedOrRemoved() bool {
	return d.Deleted || d.Removed
}

// IsCreator reports whether byName / byID is the creator creatorName /
// creatorID (by ID when both are known, else by name, ignoring case as BBS
// user IDs do).
func IsCreator(creatorName string, creatorID PersonID, byName string, byID PersonID) bool {
	if byID != 0 && creatorID != 0 {
		return byID == creatorID
	}
	return strings.EqualFold(byName, creatorName)
}

// Delete takes it down at time at, on behalf of byName / byID: as deleted
// if that is its creator, and as removed (for reason) otherwise.
func (d *Deletion) Delete(creatorName string, creatorID PersonID, byName string, byID PersonID, reason string, at int64) {
	if IsCreator(creatorName, creatorID, byName, byID) {
		d.Deleted, d.DeletedAt = true, at
		return
	}
	d.Remove(byName, byID, reason, at)
}

// Remove takes it down at time at as removed by a moderator (or the
// system) byName / byID, for reason, even if that is its creator (Lemmy's
// RemovePost and RemoveComment).
func (d *Deletion) Remove(byName string, byID PersonID, reason string, at int64) {
	d.Removed, d.DeletedAt = true, at
	d.ModPersonName, d.ModPersonID, d.Reason = HeaderValue(byName), byID, HeaderValue(reason)
}

// Unremove undoes Remove (Lemmy's removed: false); a delete by its creator
// stays.
func (d *Deletion) Unremove() {
	d.Removed, d.ModPersonName, d.ModPersonID, d.Reason = false, "", 0, ""
	if !d.Deleted {
		d.DeletedAt = 0
	}
}

// Restore undoes both Delete and Remove.
func (d *Deletion) Restore() {
	*d = Deletion{}
}

func (d *Deletion) writeRFC822(b *strings.Builder) {
	if d.Deleted {
		b.WriteString("Deleted: true\n")
	}
	if d.Removed {
		b.WriteString("Removed: true\n")
	}
	if d.DeletedAt > 0 {
		fmt.Fprintf(b, "DeletedAt: %d\n", d.DeletedAt)
	}
	if d.ModPersonName != "" {
		fmt.Fprintf(b, "ModPersonName: %s\n", HeaderValue(d.ModPersonName))
	}
	if d.ModPersonID != 0 {
		fmt.Fprintf(b, "ModPersonID: %d\n", d.ModPersonID)
	}
	if d.Reason != "" {
		fmt.Fprintf(b, "Reason: %s\n", HeaderValue(d.Reason))
	}
}

// DeletionFromRFC822 reads the headers written for a post or comment.
func DeletionFromRFC822(meta map[string]string) Deletion {
	d := Deletion{
		Deleted:       meta["Deleted"] == "true",
		Removed:       meta["Removed"] == "true",
		ModPersonName: meta["ModPersonName"],
		ModPersonID:   ParsePersonID(meta["ModPersonID"]),
		Reason:        meta["Reason"],
	}
	d.DeletedAt, _ = strconv.ParseInt(meta["DeletedAt"], 10, 64)
	return d
}

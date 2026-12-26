// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/memberdata"
)

// The admin's App data screens (internal/admin/memberrecords.go),
// over what `quilzo memberdata` does: the same permission, the same rules
// and the same line in the audit log for each read, asked of the session.

func memberRecordsHooks(root string) *admin.MemberRecordsAdmin {
	return &admin.MemberRecordsAdmin{
		Collections: func(by admin.Actor) ([]admin.MemberCollection, error) {
			set, err := memberdata.Load(root)
			if err != nil {
				return nil, err
			}
			st, err := heldMemberData(root)
			if err != nil {
				return nil, err
			}
			var out []admin.MemberCollection
			for i := range set.Collections {
				c := &set.Collections[i]
				// Only those this session works on: another's name and how
				// many it holds are not theirs to see.
				if authorise(root, sessionCaller(by), auth.ActEditDraft, auth.DataResource(c.Name)) != nil {
					continue
				}
				v := memberCollectionView(c)
				if st != nil {
					all, bad, err := memberUnread(st.All(c.Name))
					if err != nil {
						return nil, err
					}
					v.Held, v.Unreadable, v.Waiting = len(all)+len(bad), len(bad), len(waitingRecords(all))
				}
				out = append(out, v)
			}
			return out, nil
		},
		Records: func(name, owner string, by admin.Actor) (admin.MemberCollection, []admin.MemberRecord,
			[]memberdata.Unreadable, error) {
			c, recs, bad, err := listMembersRecords(root, name, owner, sessionCaller(by))
			if err != nil {
				return admin.MemberCollection{}, nil, nil, err
			}
			called := memberNames(root)
			reads := c.FieldsFor(memberdata.Who{Kind: memberdata.Staff}, memberdata.Read)
			var out []admin.MemberRecord
			for _, r := range recs {
				out = append(out, memberRecordView(c, r, called(r.Owner), reads, nil))
			}
			return memberCollectionView(c), out, bad, nil
		},
		Record: func(name, id string, by admin.Actor) (admin.MemberCollection, admin.MemberRecord, error) {
			c, r, reads, err := readMembersRecord(root, name, id, sessionCaller(by))
			if err != nil {
				return admin.MemberCollection{}, admin.MemberRecord{}, notThere(err)
			}
			return memberCollectionView(c), memberRecordView(c, r, memberNames(root)(r.Owner), reads,
				c.FieldsFor(memberdata.Who{Kind: memberdata.Staff}, memberdata.Change)), nil
		},
		Decide: func(name, id string, values map[string]string, by admin.Actor) ([]string, error) {
			// Only what is different: the form sends every field staff may
			// change, and a log that says each was set, when one was, does
			// not say what was decided. Compared as it would be kept, since
			// a browser sends a line break as two characters; and only a
			// field staff may change, since "nothing was different" said of
			// another would tell whoever guessed what it holds.
			_, c, err := memberCollection(root, name)
			if err != nil {
				return nil, err
			}
			st, err := openMemberData(root)
			if err != nil {
				return nil, err
			}
			if r, err := st.Get(c.Name, id); err == nil {
				may := c.FieldsFor(memberdata.Who{Kind: memberdata.Staff}, memberdata.Change)
				for k, v := range values {
					if !slices.Contains(may, k) {
						continue
					}
					if _, kept, err := c.Decide([]string{k}, map[string]string{k: v}); err == nil && kept[k] == r.Values[k] {
						delete(values, k)
					}
				}
				if len(values) == 0 {
					return nil, authorise(root, sessionCaller(by), auth.ActEditDraft, auth.DataResource(c.Name))
				}
			}
			_, named, err := decideMembersRecord(root, name, id, values, sessionCaller(by))
			return named, notThere(err)
		},
		Let: func(name, id string, let bool, by admin.Actor) error {
			_, err := letMembersRecord(root, name, id, let, sessionCaller(by))
			return notThere(err)
		},
		Erase: func(name, id string, by admin.Actor) error {
			caller := sessionCaller(by)
			_, c, err := memberCollection(root, name)
			if err != nil {
				return err
			}
			if err := mayEraseMembersRecords(root, c.Name, caller); err != nil {
				return err
			}
			st, err := openMemberData(root)
			if err != nil {
				return err
			}
			found, bad, err := findMembersRecords(st, c.Name, []string{id})
			if err != nil {
				return notThere(err)
			}
			_, err = eraseMemberRecords(root, st, append(found, placed(bad)...), caller)
			return err
		},
	}
}

// notThere is a record that is not there as the admin tells it apart.
func notThere(err error) error {
	var nf errNotFound
	if errors.As(err, &nf) {
		return fmt.Errorf("%w: %w", memberdata.ErrNotFound, err)
	}
	return err
}

// memberNames answers the name on an account, or "" for one that is gone.
func memberNames(root string) func(id string) string {
	none := func(string) string { return "" }
	if _, err := os.Stat(membersDir(root)); err != nil {
		return none
	}
	members, err := openMembers(root)
	if err != nil {
		return none
	}
	seen := map[string]string{}
	return func(id string) string {
		if n, ok := seen[id]; ok {
			return n
		}
		if m, err := members.Get(id); err == nil {
			seen[id] = m.Name
		} else {
			seen[id] = ""
		}
		return seen[id]
	}
}

func memberCollectionView(c *memberdata.Collection) admin.MemberCollection {
	return admin.MemberCollection{Name: c.Name, Title: c.Title, Purpose: c.Purpose, Basis: c.Basis,
		Kept: c.Kept(), SeenBy: c.ShownTo(), Rules: c.Rules, Shared: len(c.Shared(true)) > 0,
		Reads: c.Allows(memberdata.Who{Kind: memberdata.Staff}, memberdata.Read)}
}

func memberRecordView(c *memberdata.Collection, r memberdata.Record, called string, reads, changes []string) admin.MemberRecord {
	fields := func(names []string, written bool) []admin.MemberField {
		var out []admin.MemberField
		for _, n := range names {
			if f, ok := c.Field(n); ok {
				says := r.Values[n]
				if written {
					says = memberdata.Written(f, says, "en")
				}
				out = append(out, admin.MemberField{Name: f.Name, Label: f.Label, Kind: string(f.Kind), Value: says,
					Help: f.Help, Required: f.Required, Choices: f.Choices})
			}
		}
		return out
	}
	// Anybody but its owner with an account sees most of what others see.
	seen := c.Reads(r, "another")
	return admin.MemberRecord{ID: r.ID, Owner: r.Owner, OwnerName: called, Created: r.Created, Updated: r.Updated,
		Waiting: r.Held, Seen: len(seen) > 0, Shown: fields(reads, true), Ask: fields(changes, false)}
}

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
	"github.com/quilzo/quilzo/internal/form"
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
			called, links := memberNames(root), &memberLinks{root: root, by: sessionCaller(by)}
			reads := c.FieldsFor(memberdata.Who{Kind: memberdata.Staff}, memberdata.Read)
			var out []admin.MemberRecord
			for _, r := range recs {
				out = append(out, memberRecordView(c, r, called(r.Owner), reads, nil, links))
			}
			v := memberCollectionView(c)
			if owner == "" {
				v.Last.ID, v.Last.When, v.Last.Left = memberdata.LastBrought(recs)
			}
			return v, out, bad, nil
		},
		Record: func(name, id string, by admin.Actor) (admin.MemberCollection, admin.MemberRecord, error) {
			c, r, reads, err := readMembersRecord(root, name, id, sessionCaller(by))
			if err != nil {
				return admin.MemberCollection{}, admin.MemberRecord{}, notThere(err)
			}
			called, links := memberNames(root), &memberLinks{root: root, by: sessionCaller(by)}
			v := memberRecordView(c, r, called(r.Owner), reads, c.FieldsFor(memberdata.Who{Kind: memberdata.Staff}, memberdata.Change), links)
			v.Past = links.past(c, r, reads, called)
			return memberCollectionView(c), v, nil
		},
		File: func(name, id, field string, small bool, by admin.Actor) (memberdata.Kept, []byte, error) {
			k, data, err := readMembersFile(root, name, id, field, small, sessionCaller(by))
			return k, data, notThere(err)
		},
		Bring: func(name, file string, body []byte, opts admin.MemberBring, by admin.Actor) (*admin.MemberBrought, error) {
			b, err := importMembersRecords(root, name, file, body, importOptions{owner: opts.Owner, mapping: opts.Map,
				dates: opts.Dates, skipBad: opts.SkipBad, dryRun: opts.DryRun}, sessionCaller(by))
			return broughtView(root, b), err
		},
		UndoBring: func(name, id string, by admin.Actor) error {
			_, _, err := undoMembersImport(root, name, id, sessionCaller(by))
			return err
		},
		People: func(name string, by admin.Actor) (admin.MemberCollection, []string, error) {
			none := admin.MemberCollection{}
			// Who there is to bring records in for, asked as bringing them
			// in is.
			_, c, err := memberCollection(root, name)
			if err != nil {
				return none, nil, err
			}
			if err := memberDataStaff(root, sessionCaller(by), auth.ActGrant, auth.DataResource(c.Name)); err != nil {
				return none, nil, err
			}
			members, err := openMembers(root)
			if err != nil {
				return none, nil, err
			}
			list, err := members.List()
			var names []string
			for _, m := range list {
				if m.Name != "" && !slices.Contains(names, m.Name) && len(names) < peopleOffered {
					names = append(names, m.Name)
				}
			}
			slices.Sort(names)
			return memberCollectionView(c), names, err
		},
		Decide: func(name, id string, sent memberdata.Sent, by admin.Actor) ([]string, error) {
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
				for k, v := range sent.Values {
					if !slices.Contains(may, k) {
						continue
					}
					if _, kept, err := c.Decide([]string{k}, map[string]string{k: v}); err == nil && kept[k] == r.Values[k] {
						delete(sent.Values, k)
					}
				}
				if len(sent.Values) == 0 && len(sent.Files) == 0 {
					return nil, authorise(root, sessionCaller(by), auth.ActEditDraft, auth.DataResource(c.Name))
				}
			}
			_, named, err := decideMembersRecord(root, name, id, sent, sessionCaller(by))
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

// peopleOffered is how many names the screen that brings records in
// suggests. Any other is typed whole.
const peopleOffered = 500

// broughtView is what bringing a spreadsheet in did, or would do, as the
// screen shows it.
func broughtView(root string, b *importedRecords) *admin.MemberBrought {
	if b == nil {
		return nil
	}
	v := &admin.MemberBrought{New: b.New, There: b.There, People: b.People, Rows: b.Rows, Notes: b.Notes, SeenBy: b.coll.ShownTo()}
	for _, c := range b.Columns {
		v.Columns = append(v.Columns, admin.MemberColumn{Heading: c.Header, Field: c.Field, Note: c.Note})
	}
	for _, p := range b.Problems {
		v.Problems = append(v.Problems, p.String())
	}
	may := b.coll.Brings()
	for _, n := range may {
		fl, _ := b.coll.Field(n)
		v.Fields = append(v.Fields, admin.MemberField{Name: fl.Name, Label: fl.Label, Kind: string(fl.Kind), Required: fl.Required})
	}
	called := memberNames(root)
	for _, r := range b.first {
		row := admin.MemberRecord{ID: fmt.Sprint(r.line), Owner: r.who, OwnerName: called(r.who)}
		for _, f := range v.Fields {
			f.Value = r.values[f.Name]
			row.Shown = append(row.Shown, f)
		}
		v.First = append(v.First, row)
	}
	return v
}

func memberCollectionView(c *memberdata.Collection) admin.MemberCollection {
	return admin.MemberCollection{Name: c.Name, Title: c.Title, Purpose: c.Purpose, Basis: c.Basis,
		Kept: c.Kept(), SeenBy: c.ShownTo(), Rules: c.Rules, Shared: len(c.Others()) > 0,
		Reads: c.Allows(memberdata.Who{Kind: memberdata.Staff}, memberdata.Read)}
}

func memberRecordView(c *memberdata.Collection, r memberdata.Record, called string, reads, changes []string, links *memberLinks) admin.MemberRecord {
	fields := func(names []string, written bool) []admin.MemberField {
		var out []admin.MemberField
		for _, n := range names {
			if f, ok := c.Field(n); ok {
				v := admin.MemberField{Name: f.Name, Label: f.Label, Kind: string(f.Kind), Value: r.Values[n],
					Help: f.Help, Required: f.Required, Choices: f.Choices}
				if written {
					v.Value = links.word(f, v.Value)
				} else if f.Kind == form.Record {
					v.Options = links.offered(f.In, v.Value)
				}
				if f.Kind == form.File {
					v.Accept, v.Takes = f.AcceptTypes(), f.Takes()
					if k, ok := r.FileIn(n); ok && slices.Contains(reads, n) {
						v.File = &k
					}
				}
				out = append(out, v)
			}
		}
		return out
	}
	// Anybody but its owner, with an account and every role a rule names,
	// sees whatever others see.
	seen := c.Reads(r, memberdata.Reader{ID: "another", Roles: c.Roles()})
	return admin.MemberRecord{ID: r.ID, Owner: r.Owner, OwnerName: called, Created: r.Created, Updated: r.Updated,
		Waiting: r.Held, Seen: len(seen) > 0, Shown: fields(reads, true), Ask: fields(changes, false)}
}

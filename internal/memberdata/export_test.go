// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

// Change is a change of a record asked for by its place alone.
func (s *Store) Change(coll, owner, id string, fields []string, values map[string]string) (Record, error) {
	return s.change(&Collection{Name: coll}, owner, id, takes(fields, values), nil, "", nil)
}

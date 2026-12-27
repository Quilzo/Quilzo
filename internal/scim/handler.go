// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package scim

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/quilzo/quilzo/internal/clientip"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/throttle"
)

// Handler serves /scim/v2 for an identity provider.
type Handler struct {
	Store *Store
	// Authenticate reports whether a bearer token is this install's
	// provisioning token. Nil refuses everybody.
	Authenticate func(token string) bool
	// Sync makes a person's access here match what provisioning says.
	// grants is what they should hold. suspended says the provider
	// deactivated or deleted them: they have left, and hold nothing here at
	// all, whatever was granted by hand. Called after every change, for
	// every user it touched; a renamed person's old name is synced with no
	// grants and not suspended, because that name is simply no longer them.
	Sync func(userName string, grants []string, suspended bool) error
	// Audit records each change, by user name and action, never content.
	Audit func(action, subject string, ok bool)
	// Limit bounds refused attempts per address.
	Limit *throttle.Limiter
	// Prefix is where it is mounted, "/scim/v2" by default.
	Prefix string
}

const contentType = "application/scim+json"

func (h *Handler) prefix() string {
	if h.Prefix != "" {
		return strings.TrimRight(h.Prefix, "/")
	}
	return "/scim/v2"
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func fail(w http.ResponseWriter, code int, scimType, detail string) {
	body := map[string]any{"schemas": []string{SchemaError}, "status": strconv.Itoa(code), "detail": detail}
	if scimType != "" {
		body["scimType"] = scimType
	}
	reply(w, code, body)
}

// read reads the state for a request, and answers it when it cannot.
//
// The error was dropped, and a state that could not be read was taken for
// an empty one: the provider deleted somebody, was told there is no such
// user, counted them as gone, and never asked again. They kept their access.
func (h *Handler) read(w http.ResponseWriter, fn func(*State)) bool {
	if err := h.Store.Read(fn); err != nil {
		fail(w, http.StatusInternalServerError, "", "who is provisioned here could not be read; send it again")
		return false
	}
	return true
}

func source(r *http.Request) string { return clientip.SourceFrom(r) }

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	subj := throttle.Subject{Source: source(r)}
	if h.Limit != nil {
		if d := h.Limit.Check(subj); !d.Allowed {
			fail(w, http.StatusTooManyRequests, "", "too many refused requests from here")
			return
		}
	}
	token, scheme := auth.Presented(r.Header.Get("Authorization"))
	if scheme != "Bearer" || h.Authenticate == nil || !h.Authenticate(token) {
		if h.Limit != nil {
			h.Limit.Spend(subj)
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="scim"`)
		fail(w, http.StatusUnauthorized, "", "a provisioning token is required")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		// Read whole before the lock is taken, so a slow sender holds up
		// nobody else's provisioning.
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			fail(w, http.StatusBadRequest, "invalidSyntax", "the body is not the JSON this expects")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		mu := h.applying()
		mu.Lock()
		defer mu.Unlock()
	}
	path := strings.TrimPrefix(r.URL.Path, h.prefix())
	resource, id, _ := strings.Cut(strings.Trim(path, "/"), "/")
	switch resource {
	case "ServiceProviderConfig":
		reply(w, http.StatusOK, serviceProviderConfig)
	case "ResourceTypes":
		reply(w, http.StatusOK, resourceTypes(h.prefix()))
	case "Schemas":
		reply(w, http.StatusOK, map[string]any{"schemas": []string{SchemaList}, "totalResults": 0, "Resources": []any{}})
	case "Users":
		h.users(w, r, id)
	case "Groups":
		h.groups(w, r, id)
	default:
		fail(w, http.StatusNotFound, "", "no such endpoint")
	}
}

var serviceProviderConfig = map[string]any{
	"schemas":        []string{SchemaSPConfig},
	"patch":          map[string]bool{"supported": true},
	"bulk":           map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
	"filter":         map[string]any{"supported": true, "maxResults": 200},
	"changePassword": map[string]bool{"supported": false},
	"sort":           map[string]bool{"supported": false},
	"etag":           map[string]bool{"supported": false},
	"authenticationSchemes": []map[string]any{{"type": "oauthbearertoken", "name": "Bearer token",
		"description": "The provisioning token made with quilzo scim token"}},
}

func resourceTypes(prefix string) map[string]any {
	return map[string]any{"schemas": []string{SchemaList}, "totalResults": 2, "Resources": []map[string]any{
		{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:ResourceType"}, "id": "User", "name": "User",
			"endpoint": "/Users", "schema": SchemaUser},
		{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:ResourceType"}, "id": "Group", "name": "Group",
			"endpoint": "/Groups", "schema": SchemaGroup},
	}}
}

func (h *Handler) userJSON(u User) map[string]any {
	return map[string]any{"schemas": []string{SchemaUser}, "id": u.ID, "userName": u.UserName,
		"externalId": u.ExternalID, "active": u.Active,
		"meta": map[string]any{"resourceType": "User", "created": u.Created, "lastModified": u.Modified,
			"location": h.prefix() + "/Users/" + u.ID}}
}

func (h *Handler) groupJSON(g Group, st *State) map[string]any {
	members := []map[string]string{}
	for _, m := range g.Members {
		row := map[string]string{"value": m}
		if u, ok := st.User(m); ok {
			row["display"] = u.UserName
		}
		members = append(members, row)
	}
	return map[string]any{"schemas": []string{SchemaGroup}, "id": g.ID, "displayName": g.DisplayName,
		"externalId": g.ExternalID, "members": members,
		"meta": map[string]any{"resourceType": "Group", "created": g.Created, "lastModified": g.Modified,
			"location": h.prefix() + "/Groups/" + g.ID}}
}

// reFilter is the one filter offered, `attribute eq "value"`, with the
// attribute's name and the operator in any case: RFC 7644 section
// 3.4.2.2 makes both case-insensitive, as attribute names are everywhere
// (RFC 7643 section 2.1, and attr for PATCH). Matched exactly, a provider
// that writes `UserName eq` or `userName EQ` to look somebody up before
// creating them was told the filter is not supported, and gave up.
var reFilter = lazyre.New(`^\s*(?i:(userName|externalId|displayName)\s+eq)\s+"([^"]*)"\s*$`)

// list answers a GET on a collection: a filter by one attribute, and
// startIndex and count as RFC 7644 §3.4.2.4 has them.
func list(w http.ResponseWriter, r *http.Request, all []map[string]any, keys map[string]func(map[string]any) string) {
	q := r.URL.Query()
	items := all
	if f := q.Get("filter"); f != "" {
		m := reFilter.FindStringSubmatch(f)
		var key func(map[string]any) string
		for name, k := range keys {
			if m != nil && strings.EqualFold(name, m[1]) {
				key = k
			}
		}
		if key == nil {
			fail(w, http.StatusBadRequest, "invalidFilter", "only `attribute eq \"value\"` on userName, externalId or displayName is supported")
			return
		}
		items = nil
		for _, it := range all {
			if strings.EqualFold(key(it), m[2]) {
				items = append(items, it)
			}
		}
	}
	start, _ := strconv.Atoi(q.Get("startIndex"))
	if start < 1 {
		start = 1
	}
	count, err := strconv.Atoi(q.Get("count"))
	if err != nil || count < 0 || count > 200 {
		count = 200
	}
	page := []map[string]any{}
	for i := start - 1; i < len(items) && len(page) < count; i++ {
		page = append(page, items[i])
	}
	reply(w, http.StatusOK, map[string]any{"schemas": []string{SchemaList}, "totalResults": len(items),
		"startIndex": start, "itemsPerPage": len(page), "Resources": page})
}

func field(name string) func(map[string]any) string {
	return func(m map[string]any) string { s, _ := m[name].(string); return s }
}

func readBody(w http.ResponseWriter, r *http.Request, into any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		fail(w, http.StatusBadRequest, "invalidSyntax", "the body is not the JSON this expects")
		return false
	}
	return true
}

// boolOf reads a SCIM boolean, which Entra sends as the string "False".
func boolOf(v any) (bool, bool) {
	switch t := v.(type) {
	case bool:
		return t, true
	case string:
		b, err := strconv.ParseBool(strings.ToLower(strings.TrimSpace(t)))
		return b, err == nil
	}
	return false, false
}

type userIn struct {
	UserName   string `json:"userName"`
	ExternalID string `json:"externalId"`
	Active     *bool  `json:"active"`
}

func validUserName(n string) bool {
	n = strings.TrimSpace(n)
	return n != "" && len(n) <= 256 && !strings.ContainsAny(n, "\x00\r\n\t ")
}

func (h *Handler) users(w http.ResponseWriter, r *http.Request, id string) {
	switch {
	case id == "" && r.Method == http.MethodGet:
		var rows []map[string]any
		if !h.read(w, func(st *State) {
			for _, u := range st.Users {
				rows = append(rows, h.userJSON(u))
			}
		}) {
			return
		}
		list(w, r, rows, map[string]func(map[string]any) string{"userName": field("userName"), "externalId": field("externalId")})
	case id == "" && r.Method == http.MethodPost:
		var in userIn
		if !readBody(w, r, &in) {
			return
		}
		if !validUserName(in.UserName) {
			fail(w, http.StatusBadRequest, "invalidValue", "userName is required, without spaces")
			return
		}
		var made User
		err := h.Store.Update(func(st *State) error {
			if _, taken := st.UserNamed(in.UserName); taken {
				return ErrConflict
			}
			now := h.Store.now()
			made = User{ID: newID(), UserName: strings.TrimSpace(in.UserName), ExternalID: in.ExternalID,
				Active: in.Active == nil || *in.Active, Created: now, Modified: now}
			st.Users = append(st.Users, made)
			return nil
		})
		if err == ErrConflict {
			fail(w, http.StatusConflict, "uniqueness", "a user with that userName exists")
			return
		}
		if err != nil {
			fail(w, http.StatusInternalServerError, "", "that user could not be stored")
			return
		}
		h.audit("scim.user-created", made.UserName, true)
		// What a new user is given failing to apply leaves them with less,
		// so it is recorded and the creation stands.
		_ = h.sync(made.ID)
		reply(w, http.StatusCreated, h.userJSON(made))
	case id != "":
		h.user(w, r, id)
	default:
		fail(w, http.StatusMethodNotAllowed, "", "not on this collection")
	}
}

func (h *Handler) user(w http.ResponseWriter, r *http.Request, id string) {
	var found User
	exists := false
	if !h.read(w, func(st *State) {
		if u, ok := st.User(id); ok {
			found, exists = *u, true
		}
	}) {
		return
	}
	if !exists {
		fail(w, http.StatusNotFound, "", "no such user")
		return
	}
	switch r.Method {
	case http.MethodGet:
		reply(w, http.StatusOK, h.userJSON(found))
	case http.MethodPut, http.MethodPatch:
		var changes map[string]any
		if r.Method == http.MethodPut {
			var in userIn
			if !readBody(w, r, &in) {
				return
			}
			changes = map[string]any{"externalId": in.ExternalID}
			if in.UserName != "" {
				changes["userName"] = in.UserName
			}
			if in.Active != nil {
				changes["active"] = *in.Active
			}
		} else {
			var op patchOp
			if !readBody(w, r, &op) {
				return
			}
			var err error
			if changes, err = op.userChanges(); refused(w, err) {
				return
			}
		}
		// A renamed person's access moves with them, and the old name loses
		// it before the rename is kept: a revocation that cannot be made then
		// fails the request, which the identity provider sends again, rather
		// than leaving the old name holding access nobody can see.
		if v, ok := changes["userName"].(string); ok && validUserName(v) &&
			!strings.EqualFold(strings.TrimSpace(v), found.UserName) && h.Sync != nil {
			if err := h.Sync(found.UserName, nil, false); err != nil {
				h.audit("scim.sync-failed", found.UserName, false)
				fail(w, http.StatusInternalServerError, "", "the old name's access could not be taken away")
				return
			}
		}
		var after User
		err := h.Store.Update(func(st *State) error {
			u, ok := st.User(id)
			if !ok {
				return ErrNotFound
			}
			if v, ok := changes["userName"].(string); ok && validUserName(v) && !strings.EqualFold(v, u.UserName) {
				if _, taken := st.UserNamed(v); taken {
					return ErrConflict
				}
				u.UserName = strings.TrimSpace(v)
			}
			if v, ok := changes["externalId"].(string); ok {
				u.ExternalID = v
			}
			if v, ok := boolOf(changes["active"]); ok {
				u.Active = v
			}
			u.Modified = h.Store.now()
			after = *u
			return nil
		})
		if err != nil {
			// The rename did not happen, so the old name gets back what it
			// holds if it lost it above.
			_ = h.sync(id)
			if err == ErrConflict {
				fail(w, http.StatusConflict, "uniqueness", "a user with that userName exists")
				return
			}
			fail(w, http.StatusInternalServerError, "", "that user could not be changed")
			return
		}
		action := "scim.user-changed"
		if found.Active && !after.Active {
			action = "scim.user-deactivated"
		}
		h.audit(action, after.UserName, true)
		if err := h.sync(id); err != nil {
			fail(w, http.StatusInternalServerError, "", "the change was kept but could not be applied; send it again")
			return
		}
		reply(w, http.StatusOK, h.userJSON(after))
	case http.MethodDelete:
		// Suspended first, and only then forgotten: a deletion whose access
		// could not be taken away fails, and the identity provider sends it
		// again to a user who is still here.
		if h.Sync != nil {
			if err := h.Sync(found.UserName, nil, true); err != nil {
				h.audit("scim.sync-failed", found.UserName, false)
				fail(w, http.StatusInternalServerError, "", "that user's access could not be taken away")
				return
			}
		}
		var gone User
		var groups []string
		err := h.Store.Update(func(st *State) error {
			for i := range st.Users {
				if st.Users[i].ID == id {
					gone = st.Users[i]
					for _, g := range st.Groups {
						if slices.Contains(g.Members, id) {
							groups = append(groups, g.ID)
						}
					}
					st.Users = append(st.Users[:i], st.Users[i+1:]...)
					st.removeMember(id)
					return nil
				}
			}
			return ErrNotFound
		})
		if err != nil && !errors.Is(err, ErrNotFound) {
			fail(w, http.StatusInternalServerError, "", "that user could not be removed; send it again")
			return
		}
		if err != nil {
			fail(w, http.StatusNotFound, "", "no such user")
			return
		}
		// And told again now they are gone, which is what has the host
		// forget them: what agents remember about a person deleted by the
		// identity provider is erased. When that cannot be done they are put
		// back, so the provider's repeat finds them and the erasure happens.
		if h.Sync != nil {
			if err := h.Sync(found.UserName, nil, true); err != nil {
				h.audit("scim.sync-failed", found.UserName, false)
				_ = h.Store.Update(func(st *State) error {
					st.Users = append(st.Users, gone)
					for i := range st.Groups {
						if slices.Contains(groups, st.Groups[i].ID) {
							st.Groups[i].Members = append(st.Groups[i].Members, id)
						}
					}
					return nil
				})
				fail(w, http.StatusInternalServerError, "", "that user could not be forgotten")
				return
			}
		}
		h.audit("scim.user-deleted", found.UserName, true)
		w.WriteHeader(http.StatusNoContent)
	default:
		fail(w, http.StatusMethodNotAllowed, "", "not on a user")
	}
}

type memberRef struct {
	Value string `json:"value"`
}

type groupIn struct {
	DisplayName string      `json:"displayName"`
	ExternalID  string      `json:"externalId"`
	Members     []memberRef `json:"members"`
}

func (h *Handler) groups(w http.ResponseWriter, r *http.Request, id string) {
	switch {
	case id == "" && r.Method == http.MethodGet:
		var rows []map[string]any
		if !h.read(w, func(st *State) {
			for _, g := range st.Groups {
				rows = append(rows, h.groupJSON(g, st))
			}
		}) {
			return
		}
		list(w, r, rows, map[string]func(map[string]any) string{"displayName": field("displayName"), "externalId": field("externalId")})
	case id == "" && r.Method == http.MethodPost:
		var in groupIn
		if !readBody(w, r, &in) {
			return
		}
		name := strings.TrimSpace(in.DisplayName)
		if name == "" || len(name) > 256 {
			fail(w, http.StatusBadRequest, "invalidValue", "displayName is required")
			return
		}
		var made Group
		var touched []string
		err := h.Store.Update(func(st *State) error {
			for _, g := range st.Groups {
				if strings.EqualFold(g.DisplayName, name) {
					return ErrConflict
				}
			}
			now := h.Store.now()
			made = Group{ID: newID(), DisplayName: name, ExternalID: in.ExternalID, Created: now, Modified: now}
			for _, m := range in.Members {
				if _, ok := st.User(m.Value); ok {
					made.Members = append(made.Members, m.Value)
				}
			}
			touched = made.Members
			st.Groups = append(st.Groups, made)
			return nil
		})
		if err == ErrConflict {
			fail(w, http.StatusConflict, "uniqueness", "a group with that displayName exists")
			return
		}
		if err != nil {
			fail(w, http.StatusInternalServerError, "", "that group could not be stored")
			return
		}
		h.audit("scim.group-created", made.DisplayName, true)
		_ = h.sync(touched...)
		var out map[string]any
		_ = h.Store.Read(func(st *State) { out = h.groupJSON(made, st) })
		reply(w, http.StatusCreated, out)
	case id != "":
		h.group(w, r, id)
	default:
		fail(w, http.StatusMethodNotAllowed, "", "not on this collection")
	}
}

func (h *Handler) group(w http.ResponseWriter, r *http.Request, id string) {
	var before Group
	exists := false
	if !h.read(w, func(st *State) {
		if g, ok := st.Group(id); ok {
			before, exists = *g, true
			before.Members = append([]string(nil), g.Members...)
		}
	}) {
		return
	}
	if !exists {
		fail(w, http.StatusNotFound, "", "no such group")
		return
	}
	switch r.Method {
	case http.MethodGet:
		var out map[string]any
		_ = h.Store.Read(func(st *State) { out = h.groupJSON(before, st) })
		reply(w, http.StatusOK, out)
	case http.MethodPut, http.MethodPatch:
		var after Group
		var apply func(*State, *Group) error
		if r.Method == http.MethodPut {
			var in groupIn
			if !readBody(w, r, &in) {
				return
			}
			apply = func(st *State, g *Group) error {
				if n := strings.TrimSpace(in.DisplayName); n != "" {
					g.DisplayName = n
				}
				g.Members = nil
				for _, m := range in.Members {
					if _, ok := st.User(m.Value); ok {
						g.Members = append(g.Members, m.Value)
					}
				}
				return nil
			}
		} else {
			var op patchOp
			if !readBody(w, r, &op) {
				return
			}
			apply = op.applyToGroup
		}
		err := h.Store.Update(func(st *State) error {
			g, ok := st.Group(id)
			if !ok {
				return ErrNotFound
			}
			if err := apply(st, g); err != nil {
				return err
			}
			g.Members = unique(g.Members)
			g.Modified = h.Store.now()
			after = *g
			return nil
		})
		if refused(w, err) {
			return
		}
		if err != nil {
			fail(w, http.StatusInternalServerError, "", "that group could not be changed")
			return
		}
		h.audit("scim.group-changed", after.DisplayName, true)
		// Everybody who was in it or is now: a rename changes what the
		// group means, and membership changes who it means it for.
		if err := h.sync(unique(append(before.Members, after.Members...))...); err != nil {
			fail(w, http.StatusInternalServerError, "", "the change was kept but could not be applied; send it again")
			return
		}
		var out map[string]any
		_ = h.Store.Read(func(st *State) { out = h.groupJSON(after, st) })
		reply(w, http.StatusOK, out)
	case http.MethodDelete:
		err := h.Store.Update(func(st *State) error {
			for i := range st.Groups {
				if st.Groups[i].ID == id {
					st.Groups = append(st.Groups[:i], st.Groups[i+1:]...)
					return nil
				}
			}
			return ErrNotFound
		})
		if err != nil && !errors.Is(err, ErrNotFound) {
			fail(w, http.StatusInternalServerError, "", "that group could not be removed; send it again")
			return
		}
		if err != nil {
			fail(w, http.StatusNotFound, "", "no such group")
			return
		}
		if err := h.sync(before.Members...); err != nil {
			// Put back, so the identity provider's repeat finds the group
			// and its members lose what it gave them then.
			_ = h.Store.Update(func(st *State) error {
				st.Groups = append(st.Groups, before)
				return nil
			})
			fail(w, http.StatusInternalServerError, "", "the group's members could not lose what it gave them")
			return
		}
		h.audit("scim.group-deleted", before.DisplayName, true)
		w.WriteHeader(http.StatusNoContent)
	default:
		fail(w, http.StatusMethodNotAllowed, "", "not on a group")
	}
}

func unique(ids []string) []string {
	seen := map[string]bool{}
	out := ids[:0:0]
	for _, id := range ids {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// applyLocks holds, for each state file, the lock a change to it is made
// and applied under. Identity providers send requests in parallel, and a
// sync once read what somebody should hold, let go, and applied it later:
// an ordinary change that had read "active, in Editors" was applied after
// a concurrent deactivation, lifted the suspension and gave back what the
// group gives, with both requests answered 200. Keyed by the file, not
// kept on the Handler, because the admin and the command line make a
// Handler of their own to sync everybody after a mapping changes.
var applyLocks sync.Map

// applying is the lock every change to this handler's state, and what is
// applied from it, is made under; each request takes it whole, so the
// last sync to run has read the state every earlier change left.
func (h *Handler) applying() *sync.Mutex {
	mu, _ := applyLocks.LoadOrStore(h.Store.Path, new(sync.Mutex))
	return mu.(*sync.Mutex)
}

// sync tells the host what each of these users should now hold, and says
// whether any of it could not be applied. It is called under applying.
//
// A failure is answered, not only recorded, wherever it would leave
// somebody holding access they were meant to lose: the identity provider
// then sends the request again, and a sync works out what each user should
// hold from the state as it stands, so a repeat is safe.
func (h *Handler) sync(ids ...string) error {
	if h.Sync == nil {
		return nil
	}
	type want struct {
		name   string
		grants []string
		active bool
	}
	var wants []want
	first := h.Store.Read(func(st *State) {
		for _, id := range ids {
			if u, ok := st.User(id); ok {
				wants = append(wants, want{u.UserName, st.Grants(id), u.Active})
			}
		}
	})
	for _, x := range wants {
		if err := h.Sync(x.name, x.grants, !x.active); err != nil {
			h.audit("scim.sync-failed", x.name, false)
			if first == nil {
				first = err
			}
		}
	}
	return first
}

func (h *Handler) audit(action, subject string, ok bool) {
	if h.Audit != nil {
		h.Audit(action, subject, ok)
	}
}

// SyncAll re-applies every user's grants: after the mapping changes. What
// could not be applied is answered, since somebody may still hold what the
// mapping no longer gives.
func (h *Handler) SyncAll() error {
	mu := h.applying()
	mu.Lock()
	defer mu.Unlock()
	var ids []string
	if err := h.Store.Read(func(st *State) {
		for _, u := range st.Users {
			ids = append(ids, u.ID)
		}
	}); err != nil {
		return err
	}
	return h.sync(ids...)
}

// SyncRefused re-applies the grants of everybody in a group whose mapping
// CheckEnds now refuses, and nobody else's: for a host as it starts.
//
// A sync runs when the identity provider sends a change, or a group is
// mapped or unmapped, and only then. A group mapped to auditor before a job
// granted only for a time had to be mapped with its day grants nothing now,
// and `scim status` says so, while the people it gave the job to went on
// holding it with no end until the provider next sent a change about them,
// which for somebody whose groups do not change was never. Only they are
// synced, so a host starting changes nothing about anybody else.
func (h *Handler) SyncRefused(now time.Time) error {
	mu := h.applying()
	mu.Lock()
	defer mu.Unlock()
	var ids []string
	if err := h.Store.Read(func(st *State) {
		for _, u := range st.Users {
			if slices.ContainsFunc(st.Grants(u.ID), func(g string) bool { return CheckEnds(g, now) != nil }) {
				ids = append(ids, u.ID)
			}
		}
	}); err != nil {
		return err
	}
	return h.sync(ids...)
}

// -- PATCH ------------------------------------------------------------------

type patchOp struct {
	Operations []struct {
		Op    string          `json:"op"`
		Path  string          `json:"path"`
		Value json.RawMessage `json:"value"`
	} `json:"Operations"`
}

// patchError is an operation refused as written: answered 400 with its
// SCIM error type, so the identity provider shows it and does not count
// as done a change that was never made.
type patchError struct{ scimType, detail string }

func (e *patchError) Error() string { return e.detail }

// refused answers a patchError, and reports whether err was one.
func refused(w http.ResponseWriter, err error) bool {
	var pe *patchError
	if !errors.As(err, &pe) {
		return false
	}
	fail(w, http.StatusBadRequest, pe.scimType, pe.detail)
	return true
}

// check refuses an operation RFC 7644 section 3.5.2 does not allow: an op
// other than add, remove or replace, or a remove that names no target.
// Both were once skipped and answered 200, which an identity provider reads
// as the change having been made.
func (p patchOp) check() error {
	for _, o := range p.Operations {
		switch strings.ToLower(o.Op) {
		case "add", "replace":
		case "remove":
			if strings.TrimSpace(o.Path) == "" {
				return &patchError{"noTarget", "a remove names the attribute it removes in its path"}
			}
		default:
			return &patchError{"invalidSyntax", "op is add, remove or replace, not " + strconv.Quote(o.Op)}
		}
	}
	return nil
}

// attr reads a PATCH path, or a key of a path-less operation's value, as
// the attribute it names: in lower case, because attribute names are
// case-insensitive (RFC 7643 section 2.1), and without the core schema in
// front, because a path may name it (RFC 7644 section 3.10). Matching
// "active" exactly once let a deactivation sent as "Active", or as
// "urn:ietf:params:scim:schemas:core:2.0:User:active", be answered 200 and
// do nothing, and the person kept everything.
func attr(schema, name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	return strings.TrimPrefix(name, strings.ToLower(schema)+":")
}

// userAttrs are the user attributes kept here, by attr's spelling. Any
// other attribute an identity provider sends (Entra sends a name, emails
// and more) is not kept, and is passed over.
var userAttrs = map[string]string{"active": "active", "username": "userName", "externalid": "externalId"}

// userChanges reads the operations a provider sends for a user: a path with
// a value (Entra), or no path and an object of values (Okta).
func (p patchOp) userChanges() (map[string]any, error) {
	if err := p.check(); err != nil {
		return nil, err
	}
	out := map[string]any{}
	for _, o := range p.Operations {
		op := strings.ToLower(o.Op)
		if op != "replace" && op != "add" {
			continue
		}
		var v any
		_ = json.Unmarshal(o.Value, &v)
		if strings.TrimSpace(o.Path) == "" {
			if m, ok := v.(map[string]any); ok {
				for k, x := range m {
					if name, kept := userAttrs[attr(SchemaUser, k)]; kept {
						out[name] = x
					}
				}
			}
		} else if name, kept := userAttrs[attr(SchemaUser, o.Path)]; kept {
			out[name] = v
		}
	}
	// Refused, not passed over: a deactivation that could not be read was
	// answered 200, and the person kept everything they held.
	if v, asked := out["active"]; asked {
		if _, ok := boolOf(v); !ok {
			return nil, &patchError{"invalidValue", "active is true or false"}
		}
	}
	return out, nil
}

// reMemberPath is the filter Entra and Okta remove one member by. Attribute
// names and the eq operator are case-insensitive and the schema may be
// written in front, so Members[Value EQ "..."] is the same filter; the id
// is taken as sent, being this server's own.
var reMemberPath = lazyre.New(`(?i)^(?:` + regexp.QuoteMeta(SchemaGroup) + `:)?members\[\s*value\s+eq\s+"([^"]+)"\s*\]$`)

// applyToGroup applies the membership and name operations providers send.
// A change to members it cannot read is refused rather than passed over: a
// removal dropped that way was answered 200 and left the person in the
// group, holding what it gives.
func (p patchOp) applyToGroup(st *State, g *Group) error {
	if err := p.check(); err != nil {
		return err
	}
	refs := func(raw json.RawMessage) []string {
		var many []memberRef
		if json.Unmarshal(raw, &many) == nil {
			var out []string
			for _, m := range many {
				out = append(out, m.Value)
			}
			return out
		}
		var one memberRef
		if json.Unmarshal(raw, &one) == nil && one.Value != "" {
			return []string{one.Value}
		}
		return nil
	}
	known := func(ids []string) []string {
		var out []string
		for _, id := range ids {
			if _, ok := st.User(id); ok {
				out = append(out, id)
			}
		}
		return out
	}
	without := func(ids []string) {
		drop := map[string]bool{}
		for _, id := range ids {
			drop[id] = true
		}
		kept := g.Members[:0]
		for _, m := range g.Members {
			if !drop[m] {
				kept = append(kept, m)
			}
		}
		g.Members = kept
	}
	for _, o := range p.Operations {
		op, raw := strings.ToLower(o.Op), strings.TrimSpace(o.Path)
		path := attr(SchemaGroup, raw)
		switch {
		case path == "members" && op == "add":
			g.Members = append(g.Members, known(refs(o.Value))...)
		case path == "members" && op == "replace":
			g.Members = known(refs(o.Value))
		case path == "members" && op == "remove":
			if ids := refs(o.Value); len(ids) > 0 {
				without(ids)
			} else {
				g.Members = nil
			}
		case reMemberPath.MatchString(raw) && op == "remove":
			without([]string{reMemberPath.FindStringSubmatch(raw)[1]})
		case path == "members" || strings.HasPrefix(path, "members[") || strings.HasPrefix(path, "members."):
			return &patchError{"invalidPath", "members are changed by the path members, or one is removed by " +
				`members[value eq "id"]; ` + strconv.Quote(raw) + " is not read here"}
		case path == "displayname" && (op == "replace" || op == "add"):
			var name string
			if json.Unmarshal(o.Value, &name) == nil && strings.TrimSpace(name) != "" {
				g.DisplayName = strings.TrimSpace(name)
			}
		case path == "" && (op == "replace" || op == "add"):
			var m map[string]json.RawMessage
			if json.Unmarshal(o.Value, &m) == nil {
				for k, v := range m {
					switch attr(SchemaGroup, k) {
					case "displayname":
						var name string
						if json.Unmarshal(v, &name) == nil && strings.TrimSpace(name) != "" {
							g.DisplayName = strings.TrimSpace(name)
						}
					case "members":
						if op == "replace" {
							g.Members = known(refs(v))
						} else {
							g.Members = append(g.Members, known(refs(v))...)
						}
					}
				}
			}
		}
	}
	return nil
}

// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"errors"
	"io"
	"net/http"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/evidence"
	"github.com/quilzo/quilzo/internal/idempotency"
)

// A POST or a PATCH sent with an Idempotency-Key header is done once for
// that key (internal/idempotency): sent again, because the client did not
// hear the first answer, it gets the first answer and Idempotent-Replayed:
// true, and nothing is done twice. A record POSTed to a collection is made
// once, not once for every retry. The key is the caller's, kept for a day;
// sent with another request it is refused (422); sent while the first is
// still being done, it waits for the first; and one whose server stopped
// part way is answered 409, since it may have been done. An answer saying
// nothing was done (4xx) or that it failed (5xx) is not kept, so the same
// key may be sent again once the request is put right. PUT and DELETE say
// what is to be there, so sending one again does nothing more, and they
// need no key.

// keyedMethods are the methods an Idempotency-Key is taken on.
var keyedMethods = map[string]bool{http.MethodPost: true, http.MethodPatch: true}

// ReplayedHeader says an answer is the first answer to its key, given again.
const ReplayedHeader = "Idempotent-Replayed"

// keyed serves a request sent with an Idempotency-Key.
func (s *Server) keyed(w http.ResponseWriter, r *http.Request, tok *auth.Token, next http.Handler) {
	key := idempotency.HeaderKey(r.Header.Get("Idempotency-Key"))
	if s.Once == nil {
		writeError(w, http.StatusBadRequest, Error{Error: "this server keeps no idempotency keys",
			Detail: "sent here, the request would be done again each time it is sent",
			Fix:    "send it without Idempotency-Key, or to a server that keeps them"})
		return
	}
	if err := idempotency.ValidKey(key); err != nil {
		writeError(w, http.StatusBadRequest, Error{Error: "bad Idempotency-Key", Detail: err.Error()})
		return
	}
	// The whole body, to name the request by: up to the most any route
	// here reads, a file for the sources import being the largest.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(max(s.bodyMax(), evidence.MaxFile))))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, Error{Error: "the body is larger than this server reads",
			Detail: err.Error()})
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	digest := idempotency.Digest([]byte(r.Method), []byte(r.URL.Path), []byte(r.URL.RawQuery),
		[]byte(r.Header.Get("Content-Type")), body)

	var rec *recorded
	a, replayed, err := s.Once.Do("rest:"+tok.Principal, key, digest, func() (idempotency.Answer, bool, error) {
		rec = &recorded{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		return idempotency.Answer{Status: status, Type: w.Header().Get("Content-Type"),
			Location: w.Header().Get("Location"), Body: rec.body.Bytes()}, status < 400, nil
	})
	switch {
	case rec != nil:
		// Done now, and answered as it was done.
		return
	case errors.Is(err, idempotency.ErrOtherRequest):
		writeError(w, http.StatusUnprocessableEntity, Error{Error: "this Idempotency-Key was sent with another request",
			Detail: err.Error(), Fix: "send a new key for a new request"})
	case errors.Is(err, idempotency.ErrUnfinished):
		writeError(w, http.StatusConflict, Error{Error: "the request this Idempotency-Key was first sent with did not finish",
			Detail: err.Error(), Fix: "read what is there; if it was not done, send the request with a new key"})
	case err != nil:
		writeError(w, http.StatusInternalServerError, Error{Error: "the idempotency key could not be kept",
			Detail: err.Error()})
	case replayed:
		if a.Type != "" {
			w.Header().Set("Content-Type", a.Type)
		}
		if a.Location != "" {
			w.Header().Set("Location", a.Location)
		}
		w.Header().Set(ReplayedHeader, "true")
		w.WriteHeader(a.Status)
		w.Write(a.Body)
	}
}

// recorded passes an answer on and keeps a copy of it.
type recorded struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (r *recorded) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorded) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	r.body.Write(b)
	return r.ResponseWriter.Write(b)
}

// Unwrap is for http.ResponseController.
func (r *recorded) Unwrap() http.ResponseWriter { return r.ResponseWriter }

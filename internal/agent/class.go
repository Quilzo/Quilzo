// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import "github.com/quilzo/quilzo/internal/dataclass"

// Data classes, as a run carries them (internal/dataclass).
//
// A run is labelled with the highest class of data it has read: what an
// operation of the agent interface said its answer held (ReadClass). Every
// model call made under the run's context carries that label
// (dataclass.WithFloor, set where the run starts), so the gateway sends it
// only to a route that accepts it, however the call reached a model: the
// run's own decisions, a pipeline's step, a decider, or an operation the
// run asked for that asks a model itself. A delegate starts with its
// supervisor's label (Inherit), and a run continued from its record with
// the one it had (Trace.Class). A label never goes down: nothing a run
// does unreads what it read.

// ReadClass records that the run read data of class c, what naming it.
// What is above internal is private as well, for the exfiltration
// breaker: held under an agreement, or about a person, and not to be sent
// out by a tool without a person deciding.
func (s *Session) ReadClass(c dataclass.Class, what string) {
	if !c.Valid() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.class = dataclass.Max(s.class, c)
	if c.Above(dataclass.Internal) {
		s.notePrivate(what)
	}
}

// ReadTheirs records that the run read what one person sent, in the run
// their sending it started, which reads nobody else's. The label rises as
// for any data of the class, so only a model that accepts it is sent it.
// The breaker is not armed by it: what it guards against is one person's
// words taking what is another's out, and here there is only the one. The
// run is tainted by it all the same, so anything else it holds that is not
// public waits for a person as ever.
func (s *Session) ReadTheirs(c dataclass.Class) {
	if !c.Valid() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.class = dataclass.Max(s.class, c)
}

// Class is the highest class of data the run has read: empty when it has
// read none an operation named, which any model route accepts.
func (s *Session) Class() dataclass.Class {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.class
}

// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package assist

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
)

type onlyPrompts struct{}

func (onlyPrompts) Name() string                                             { return "small" }
func (onlyPrompts) Complete(context.Context, string, string) (string, error) { return "", nil }

type talksToo struct{ onlyPrompts }

func (talksToo) Chat(context.Context, ChatRequest) (ChatReply, error) { return ChatReply{}, nil }

type priced struct{ talksToo }

func (priced) ChatCosted(context.Context, ChatRequest) (ChatReply, int64, error) {
	return ChatReply{Model: "the-one-that-answered"}, 42, nil
}

func TestAConversationGoesToAModelThatTakesOne(t *testing.T) {
	if _, _, err := Conversed(context.Background(), onlyPrompts{}, ChatRequest{}); !errors.Is(err, ErrPromptOnly) || !Unfit(err) || Converses(onlyPrompts{}) {
		t.Errorf("a model that takes prompts only: %v", err)
	}
	if r, cost, err := Conversed(context.Background(), talksToo{}, ChatRequest{}); err != nil || cost != 0 || r.Model != "small" {
		t.Errorf("%+v %d %v", r, cost, err)
	}
	if r, cost, err := Conversed(context.Background(), priced{}, ChatRequest{}); err != nil || cost != 42 || r.Model != "the-one-that-answered" {
		t.Errorf("%+v %d %v", r, cost, err)
	}
}

// What a server says decides what is tried next: another way of asking,
// the same again shortly, or nothing.
func TestAFailureIsToldApart(t *testing.T) {
	for _, c := range []struct {
		err           error
		unfit, passes bool
	}{
		{&StatusError{Code: 400}, true, false}, {&StatusError{Code: 404}, true, false}, {&StatusError{Code: 413}, true, false},
		{&StatusError{Code: 501}, true, false}, {&StatusError{Code: 401}, false, false}, {&StatusError{Code: 402}, false, false},
		{&StatusError{Code: 408}, false, true}, {&StatusError{Code: 429}, false, true}, {&StatusError{Code: 503}, false, true}, {&StatusError{Code: 529}, false, true},
		{&net.OpError{Op: "dial", Err: errors.New("refused")}, false, true}, {io.ErrUnexpectedEOF, false, true},
		{context.Canceled, false, false}, {context.DeadlineExceeded, false, false}, {errors.New("something else"), false, false},
	} {
		err := fmt.Errorf("asking: %w", c.err)
		if Unfit(err) != c.unfit || Passing(err) != c.passes {
			t.Errorf("%v: unfit %v, passing %v", c.err, Unfit(err), Passing(err))
		}
	}
}

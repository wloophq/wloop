package turns

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

type recordingAsker struct{ got []Ask }

func (a *recordingAsker) Ask(_ context.Context, q Ask) (Answer, error) {
	a.got = append(a.got, q)
	return Answer{}, nil
}

type systemAsker struct{ recordingAsker }

func (*systemAsker) ReadsSystem() {}

type readyAsker struct {
	recordingAsker
	ready []Ask
}

func (a *readyAsker) Ready(_ context.Context, q Ask) error {
	a.ready = append(a.ready, q)
	return errors.New("busy")
}

func TestAnAskerWithNoSystemPromptReadsTheSystemPartAtTheHeadOfThePrompt(t *testing.T) {
	plain := &recordingAsker{}
	a := ReadingSystem(plain)
	for _, q := range []Ask{{System: "the rules", Prompt: "the conversation"}, {Prompt: "the conversation"}, {System: "the rules"}} {
		if _, err := a.Ask(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range []Ask{{Prompt: "the rules\n\nthe conversation"}, {Prompt: "the conversation"}, {Prompt: "the rules"}} {
		if !reflect.DeepEqual(plain.got[i], want) {
			t.Errorf("call %d reached the agent as %+v, want %+v", i, plain.got[i], want)
		}
	}
}

func TestAnAskerThatReadsTheSystemPartGetsItApart(t *testing.T) {
	reads := &systemAsker{}
	if ReadingSystem(reads) != Asker(reads) {
		t.Fatal("an asker that reads the system part was wrapped")
	}
}

func TestAWrappedAskerStillTellsWhetherACallCanRun(t *testing.T) {
	inner := &readyAsker{}
	a := ReadingSystem(inner)
	r, ok := a.(interface {
		Ready(context.Context, Ask) error
	})
	if !ok {
		t.Fatal("the wrapped asker lost Ready")
	}
	if err := r.Ready(t.Context(), Ask{System: "s", Prompt: "p"}); err == nil || len(inner.ready) != 1 || inner.ready[0].Prompt != "s\n\np" {
		t.Errorf("Ready = %v, asked %+v", err, inner.ready)
	}
	if err := ReadingSystem(&recordingAsker{}).(interface {
		Ready(context.Context, Ask) error
	}).Ready(context.Background(), Ask{}); err != nil {
		t.Errorf("an asker that cannot tell: %v", err)
	}
}

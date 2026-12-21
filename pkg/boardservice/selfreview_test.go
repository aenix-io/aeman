package boardservice

import (
	"errors"
	"testing"

	"github.com/aenix-io/aeman/pkg/board"
)

// K17 — A REVIEW OF ONE'S OWN WORK IS NO REVIEW. Nobody on the task under
// review may be its reviewer, whichever door names them: send-to-review,
// a reviewer replaced, the backlog's picker on the review nobody has taken,
// Take on it, the owner field of a review card. The rule used to live only in
// the words of the MCP tools, and an agent acting for the task's assignee
// sent the task to review to that very person (2026-12-21). A task nobody is
// on may be reviewed by anyone, and the person asking may name themself when
// the work is not theirs: a lead reviews the work they hand out.

func selfReviewSeed() *fakeBackend {
	today := board.TodayIso()
	return newFake([]board.Card{
		{ItemID: "t", Title: "Invoices", Team: "alpha", Assignees: []string{"ann", "dan"}, Progress: 60,
			SprintStart: today, StartDate: today, Day: today},
		{ItemID: "free", Title: "Nobody's", Team: "alpha", Progress: 60,
			SprintStart: today, StartDate: today, Day: today},
	}, map[string]board.SprintState{"alpha": {Current: today, ItemID: "s1"}})
}

func TestSendingATaskToReviewToItsOwnAssigneeIsRefused(t *testing.T) {
	for _, who := range []string{"ann", "dan", "ANN"} {
		t.Run(who, func(t *testing.T) {
			f := selfReviewSeed()
			_, err := New(f).SendToReview(WithActor(ctx, "ann"), "acme", "t", who, "", "")
			if !errors.Is(err, ErrSelfReview) {
				t.Fatalf("sending ann's and dan's task to %s = %v, want ErrSelfReview", who, err)
			}
			if r := reviewOf(f, "t"); r != nil {
				t.Fatalf("a refused review still made a review card: %+v", r)
			}
			if f.get("t").Stage == board.StageReview {
				t.Fatal("a refused review still put the task on review")
			}
		})
	}
}

func TestAnyoneNotOnTheTaskMayReviewIt(t *testing.T) {
	// The asker naming themself is fine when the work is not theirs.
	f := selfReviewSeed()
	if _, err := New(f).SendToReview(WithActor(ctx, "bob"), "acme", "t", "bob", "", ""); err != nil {
		t.Fatalf("bob reviewing ann's task = %v", err)
	}
	// A task nobody is on has nobody to exclude.
	if _, err := New(f).SendToReview(WithActor(ctx, "ann"), "acme", "free", "ann", "", ""); err != nil {
		t.Fatalf("reviewing a task nobody is on = %v", err)
	}
}

func TestAReviewerIsNotReplacedByTheTasksAssignee(t *testing.T) {
	f := selfReviewSeed()
	svc := New(f)
	if _, err := svc.SendToReview(ctx, "acme", "t", "bob", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SendToReview(ctx, "acme", "t", "ann", "", ""); !errors.Is(err, ErrSelfReview) {
		t.Fatalf("handing bob's review to ann, whose task it is = %v, want ErrSelfReview", err)
	}
	if err := svc.ReassignReviewer(ctx, "acme", "t", "dan", "", ""); !errors.Is(err, ErrSelfReview) {
		t.Fatalf("reassigning the review to dan, whose task it is = %v, want ErrSelfReview", err)
	}
	if r := reviewOf(f, "t"); r == nil || len(r.Assignees) != 1 || r.Assignees[0] != "bob" {
		t.Fatalf("the review stays bob's: %+v", r)
	}
}

func TestTheTasksAssigneeCannotTakeTheReviewNobodyHadTaken(t *testing.T) {
	f := selfReviewSeed()
	svc := New(f)
	if err := svc.SetStage(ctx, "acme", "t", board.StageReview); err != nil {
		t.Fatal(err)
	}
	r := reviewOf(f, "t")
	if r == nil {
		t.Fatal("no review card")
	}
	if err := svc.Take(WithActor(ctx, "ann"), "acme", r.ItemID); !errors.Is(err, ErrSelfReview) {
		t.Fatalf("ann taking the review of her own task = %v, want ErrSelfReview", err)
	}
	if err := svc.Own(ctx, "acme", r.ItemID, "alpha", "dan"); !errors.Is(err, ErrSelfReview) {
		t.Fatalf("the picker naming dan on the review of his task = %v, want ErrSelfReview", err)
	}
	if err := svc.SetAssignee(ctx, "acme", r.ItemID, "ann"); !errors.Is(err, ErrSelfReview) {
		t.Fatalf("the owner field naming ann on the review of her task = %v, want ErrSelfReview", err)
	}
	if got := f.get(r.ItemID); len(got.Assignees) != 0 || !got.Parked {
		t.Fatalf("the refused takes left the review nobody's, in the backlog: %+v", got)
	}
	// Somebody else takes it as before.
	if err := svc.Take(WithActor(ctx, "bob"), "acme", r.ItemID); err != nil {
		t.Fatalf("bob taking it = %v", err)
	}
}

package storage

import (
	"context"
	"testing"

	"github.com/3shu/client-ai/internal/orchestrator"
	"github.com/3shu/client-ai/internal/review"
)

func TestCloseNeedsReview(t *testing.T) {
	bad := []review.Finding{{Role: "reviewer", Severity: review.High, File: "a.go", Line: 1, Text: "t"}}
	minor := []review.Finding{{Role: "reviewer", Severity: review.Low, File: "a.go", Text: "t"}}
	of := func(level review.Level, tree string, l []review.Finding) Review {
		return Review{Level: level, Tree: tree, Findings: l, At: noon}
	}
	partial := of(review.Both, "now", nil)
	partial.Partial = true
	for _, tt := range []struct {
		name     string
		profile  orchestrator.Profile
		minimum  string
		reviews  []Review
		accept   bool
		approved bool
		want     bool
	}{
		{"low", orchestrator.Low, "low", nil, false, false, true},
		{"low, but the policy asks for more", orchestrator.Low, "medium", nil, false, false, false},
		{"medium without review", orchestrator.Medium, "low", nil, false, true, false},
		{"medium", orchestrator.Medium, "low", []Review{of(review.One, "now", nil)}, false, false, true},
		{"minor findings", orchestrator.Medium, "low", []Review{of(review.One, "now", minor)}, false, false, true},
		{"the code changed", orchestrator.Medium, "low", []Review{of(review.One, "old", nil)}, false, false, false},
		{"pending findings", orchestrator.Medium, "low", []Review{of(review.One, "now", bad)}, false, true, false},
		{"accepted findings", orchestrator.Medium, "low", []Review{of(review.One, "now", bad)}, true, false, true},
		{"accepted, but the code changed", orchestrator.Medium, "low", []Review{of(review.One, "old", bad)}, true, false, false},
		{"corrected", orchestrator.Medium, "low", []Review{of(review.One, "old", bad), of(review.One, "now", nil)}, false, false, true},
		{"the last one counts", orchestrator.Medium, "low", []Review{of(review.One, "now", nil), of(review.One, "now", bad)}, false, false, false},
		{"high without review", orchestrator.High, "low", nil, false, true, false},
		{"high with half a review", orchestrator.High, "low", []Review{of(review.One, "now", nil)}, false, true, false},
		{"high without approval", orchestrator.High, "low", []Review{of(review.Both, "now", nil)}, false, false, false},
		{"high", orchestrator.High, "low", []Review{of(review.Both, "now", nil)}, false, true, true},
		{"critical", orchestrator.Critical, "low", nil, false, true, false},
		{"partial", orchestrator.High, "low", []Review{partial}, false, true, false},
		{"partial and accepted", orchestrator.High, "low", []Review{partial}, true, true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, ctx := openMigrated(t), context.Background()
			x, err := s.CreateTask(ctx, "acme", "api", "t", tt.profile, "main", "base", noon, func(func(string) bool) string { return "" })
			if err != nil {
				t.Fatal(err)
			}
			addCheck(t, s, x.ID, passed("now"))
			for i, r := range tt.reviews {
				if r, err = s.AddReview(ctx, "acme", "api", x.ID, r); err != nil || r.Round != i+1 {
					t.Fatalf("%+v, %v", r, err)
				}
				if tt.accept {
					if err := s.AcceptReview(ctx, "acme", "api", x.ID, r.ID, "known", noon); err != nil {
						t.Fatal(err)
					}
				}
			}
			err = s.CloseTask(ctx, "acme", "api", x.ID, noon, Closing{Tree: "now", ReviewMinimum: tt.minimum, Approved: tt.approved})
			got, _ := s.Task(ctx, "acme", "api", x.ID)
			if (err == nil) != tt.want || (got.State == TaskClosed) != tt.want {
				t.Errorf("err = %v, state = %s", err, got.State)
			}
		})
	}
}

func TestReviewIsolation(t *testing.T) {
	s, ctx := openMigrated(t), context.Background()
	x := newTask(t, s, "acme", "api", "t")
	r := Review{Level: review.One, Base: "b", Tree: "now", Findings: []review.Finding{{Role: "reviewer", Severity: review.Medium, File: "a.go", Line: 7, Text: "t", Case: "c"}}, At: noon}
	for _, o := range [][2]string{{"acme", "web"}, {"personal", "api"}} {
		if _, err := s.AddReview(ctx, o[0], o[1], x.ID, r); err == nil {
			t.Errorf("%v adds a review", o)
		}
	}
	first, err := s.AddReview(ctx, "acme", "api", x.ID, r)
	if err != nil {
		t.Fatal(err)
	}
	last, err := s.AddReview(ctx, "acme", "api", x.ID, r)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AcceptReview(ctx, "personal", "api", x.ID, last.ID, "x", noon); err == nil {
		t.Error("another scope accepts it")
	}
	if err := s.AcceptReview(ctx, "acme", "api", x.ID, first.ID, "x", noon); err == nil {
		t.Error("an old review is accepted")
	}
	if err := s.AcceptReview(ctx, "acme", "api", x.ID, last.ID, "", noon); err == nil {
		t.Error("accepted without a reason")
	}
	got, err := s.Task(ctx, "acme", "api", x.ID)
	if err != nil || got.Review == nil || got.Review.Round != 2 || len(got.Review.Findings) != 1 || got.Review.Findings[0] != r.Findings[0] || !got.Review.Pending() {
		t.Errorf("%+v, %v", got.Review, err)
	}
	if got.Base == nil || *got.Base != "base" {
		t.Errorf("base = %v", got.Base)
	}
}

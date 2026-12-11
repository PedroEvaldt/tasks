//go:build integration

package track_test

import (
	"context"
	"errors"
	"testing"

	"github.com/PedroEvaldt/tasks/internal/track"
)

const ckaURL = "https://www.udemy.com/course/certified-kubernetes-administrator-with-practice-tests/"

func ckaInput() track.Input {
	return track.Input{
		Title: "CKA",
		Modules: []track.ModuleInput{
			{Title: "Introduction", Steps: []track.StepInput{
				{Title: "Boas-vindas", Description: "**Aulas na Udemy**\n\n- Course Introduction\n- Certification Preview",
					Resources: []track.ResourceInput{{URL: ckaURL, Kind: "course"}}},
			}},
			{Title: "Core Concepts", Steps: []track.StepInput{
				{Title: "Pods", Description: "**Aulas na Udemy**\n\n- Pods\n- Lab - Pods\n- Lab Solution - Pods (optional)"},
				{Title: "Revisão própria"},
			}},
		},
	}
}

func syncItems(done ...int64) []track.UdemyItem {
	items := []track.UdemyItem{
		{Type: "lecture", ID: 1, Title: "Course Introduction", Section: "Introduction"},
		{Type: "lecture", ID: 2, Title: "Certification Preview", Section: "Introduction"},
		{Type: "lecture", ID: 10, Title: "Pods", Section: "Core Concepts"},
		{Type: "lecture", ID: 11, Title: "Practice Test - Pods", Section: "Core Concepts"},
		{Type: "lecture", ID: 12, Title: "Lab Solution - Pods (optional)", Section: "Core Concepts"},
		{Type: "lecture", ID: 20, Title: "Kustomize vs Helm", Section: "Kustomize Basics (2025 Updates)"},
	}
	for k := range items {
		for _, id := range done {
			if items[k].ID == id {
				items[k].Completed = true
			}
		}
	}
	return items
}

func stepStatus(t *testing.T, svc *track.Service, ref, title string) string {
	t.Helper()
	d, err := svc.GetDetail(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range d.Modules {
		for _, st := range m.Steps {
			if st.Title == title {
				return st.Status
			}
		}
	}
	t.Fatalf("step %q not found", title)
	return ""
}

func TestSyncUdemy(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	created, err := svc.CreateTrack(ctx, ckaInput(), track.SourceMCP)
	if err != nil {
		t.Fatal(err)
	}
	slug := created.Track.Slug
	in := track.UdemySync{CourseID: 2301254, CourseSlug: "certified-kubernetes-administrator-with-practice-tests"}

	// First sync: links by title, adds a step for the unknown lecture.
	in.Items = syncItems(1, 10)
	res, err := svc.SyncUdemy(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if res.TrackSlug != slug || res.Linked != 5 || res.Created != 1 {
		t.Fatalf("first sync = %+v", res)
	}
	if got := stepStatus(t, svc, slug, "Boas-vindas"); got != track.StepDoing {
		t.Errorf("Boas-vindas = %s, want doing", got)
	}
	if got := stepStatus(t, svc, slug, "Kustomize vs Helm"); got != track.StepTodo {
		t.Errorf("new step = %s, want todo", got)
	}

	// The optional lab solution is not needed to finish the step.
	in.Items = syncItems(1, 2, 10, 11)
	res, err = svc.SyncUdemy(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if res.Linked != 0 || res.Created != 0 || len(res.Done) != 2 {
		t.Fatalf("second sync = %+v", res)
	}
	if got := stepStatus(t, svc, slug, "Pods"); got != track.StepDone {
		t.Errorf("Pods = %s, want done", got)
	}

	// Lectures renamed on Udemy stay linked by id; a step finished in
	// Trilhas lists its open lectures for the way back.
	d, _ := svc.GetDetail(ctx, slug)
	for _, m := range d.Modules {
		for _, st := range m.Steps {
			if st.Title == "Kustomize vs Helm" {
				done := track.StepDone
				if _, err := svc.UpdateStep(ctx, st.ID, track.StepPatch{Status: &done}); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	in.Items = syncItems(1, 2, 10, 11)
	in.Items[5].Title = "Kustomize versus Helm (renamed)"
	res, err = svc.SyncUdemy(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if res.Created != 0 || len(res.CompleteOnUdemy) != 1 || res.CompleteOnUdemy[0].ID != 20 {
		t.Fatalf("third sync = %+v", res)
	}

	// A lecture unchecked on Udemy never reopens a finished step.
	in.Items = syncItems()
	if _, err := svc.SyncUdemy(ctx, in); err != nil {
		t.Fatal(err)
	}
	if got := stepStatus(t, svc, slug, "Pods"); got != track.StepDone {
		t.Errorf("Pods reopened to %s", got)
	}
}

func TestSyncUdemyNeedsATrack(t *testing.T) {
	svc, _, _ := newService(t)
	_, err := svc.SyncUdemy(context.Background(), track.UdemySync{
		CourseID: 1, CourseSlug: "other-course", Items: []track.UdemyItem{{Type: "lecture", ID: 1, Title: "Intro"}},
	})
	if !errors.Is(err, track.ErrNoUdemyTrack) {
		t.Fatalf("err = %v", err)
	}
	_, err = svc.SyncUdemy(context.Background(), track.UdemySync{CourseID: 1, CourseSlug: "../x"})
	var ve *track.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v, want validation", err)
	}
}

func TestSyncUdemyRefusesAStrangeTrack(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	if _, err := svc.CreateTrack(ctx, ckaInput(), track.SourceMCP); err != nil {
		t.Fatal(err)
	}
	var items []track.UdemyItem
	for k := int64(1); k <= 12; k++ {
		items = append(items, track.UdemyItem{Type: "lecture", ID: 100 + k, Title: "Outra aula " + string(rune('A'+k)), Section: "Outro"})
	}
	_, err := svc.SyncUdemy(ctx, track.UdemySync{CourseID: 2301254,
		CourseSlug: "certified-kubernetes-administrator-with-practice-tests", Items: items})
	var ve *track.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v, want a refusal", err)
	}
}

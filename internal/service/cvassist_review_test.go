package service

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/core/cvassist"
)

func TestCVAssistCheckReview(t *testing.T) {
	for _, mode := range []string{"draft", "version", "master", "non_owner"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			s, id, doc := aiSvc(t)
			fake := &cvassist.FakeProvider{}
			s.SetCVAssistProvider(fake, "")
			s.SetCVAssistDailyCap(1)
			req := aiPreviewReq(doc)
			if mode == "master" {
				id = 0
				req.Action = "review"
				req.Source = "master"
			}
			p, err := s.CVAssistPreviewFor(ctx, id, req)
			if err != nil {
				t.Fatal(err)
			}
			expect := func(jobID int64, key string, status int) {
				t.Helper()
				err := s.CVAssistCheckReview(ctx, jobID, key)
				if status == 200 && err == nil {
					return
				}
				var ae *AIError
				if !errors.As(err, &ae) || ae.Status != status {
					t.Fatalf("want %d, got %v", status, err)
				}
			}
			expect(id, p.PreviewID, 409)
			out, err := s.CVAssistSuggest(ctx, id, p.PreviewID, true)
			if err != nil {
				t.Fatal(err)
			}
			expect(id, out.ReviewID, 200)
			expect(id, out.ReviewID, 200)
			expect(id+1, out.ReviewID, 409)
			expect(id, "", 409)
			expect(id, "unrecognized", 409)
			if _, err := s.CVAssistSuggest(ctx, id, p.PreviewID, true); err == nil {
				t.Fatal("review permitted replay of consumed preview")
			}
			status := 409
			switch mode {
			case "version":
				_, _, err = s.CommitCVDraft(ctx, id, 0, 1, "after-review")
			case "master":
				_, err = s.SaveMasterCV(ctx, doc, 1)
			case "draft":
				_, err = s.SaveJobCVDraft(ctx, id, doc, 1)
			case "non_owner":
				s.SetHosted(HostedInfo{User: "other", Owner: false})
				status = 403
			}
			if err != nil {
				t.Fatal(err)
			}
			expect(id, out.ReviewID, status)
			if fake.Calls != 1 {
				t.Fatalf("got %d model calls", fake.Calls)
			}
		})
	}
}

func TestCVAssistPreviewMetadataOnly(t *testing.T) {
	s, id, doc := aiSvc(t)
	ctx := t.Context()
	fake := &cvassist.FakeProvider{}
	s.SetCVAssistProvider(fake, "")
	req := aiPreviewReq(doc)
	all, err := s.CVAssistPreviewFor(ctx, id, req)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range all.Items {
		if item.Ref != "J2" {
			req.Selection = append(req.Selection, item.Ref)
		}
	}
	p, err := s.CVAssistPreviewFor(ctx, id, req)
	if err != nil {
		t.Fatal(err)
	}
	// Neither an unused preview nor an explicitly narrowed one should retain raw text.
	for _, preview := range s.cvAI.previews {
		raw := fmt.Sprintf("%+v", *preview)
		for _, secret := range []string{doc.Basics.Name, doc.Basics.Summary, "Experience with n8n", "AWS preferred"} {
			if strings.Contains(raw, secret) {
				t.Fatal("pending preview retains raw CV or job text")
			}
		}
	}
	if _, err = s.CVAssistSuggest(ctx, id, p.PreviewID, true); err != nil {
		t.Fatal(err)
	}
	if fake.Calls != 1 || fake.Last == nil || !reflect.DeepEqual(p.Items, fake.Last.Projection.Items) {
		t.Fatal("dispatched data differs from the approved selection")
	}
	if _, ok := fake.Last.Projection.Evidence.Job["J2"]; ok {
		t.Fatal("removed job evidence was dispatched")
	}
}

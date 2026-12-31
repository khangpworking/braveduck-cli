package service

import (
	"context"
	"errors"
	"testing"
)

// Favorite is a personal shortlist flag: toggling it (twice = back off, the
// idempotent round trip) never touches pin, keep or stage, and none of
// those touch it.
func TestFavoriteIndependentOfPinKeepStage(t *testing.T) {
	s := newSvc(t)
	ctx := context.Background()
	j, err := s.AddJob(ctx, NewJob{Title: "Kỹ sư AI", Company: "Duck Co"})
	if err != nil {
		t.Fatal(err)
	}
	if j.Favorite {
		t.Fatal("new job starts favorited")
	}
	got, err := s.ToggleFavorite(ctx, j.ID)
	if err != nil || !got.Favorite || got.Pinned || got.Keep || got.Status != "saved" {
		t.Fatalf("star on: %v %+v", err, got)
	}
	// Pin, keep and a stage move leave the star alone.
	if got, _ = s.TogglePin(ctx, j.ID); !got.Pinned || !got.Favorite {
		t.Fatalf("pin cleared favorite: %+v", got)
	}
	if got, _ = s.ToggleKeep(ctx, j.ID); !got.Keep || !got.Favorite {
		t.Fatalf("keep cleared favorite: %+v", got)
	}
	if got, err = s.SetStatus(ctx, j.ID, "applied"); err != nil || got.Status != "applied" || !got.Favorite {
		t.Fatalf("stage move cleared favorite: %v %+v", err, got)
	}
	// Unstarring leaves pin, keep and stage alone.
	if got, _ = s.ToggleFavorite(ctx, j.ID); got.Favorite || !got.Pinned || !got.Keep || got.Status != "applied" {
		t.Fatalf("star off touched pin/keep/stage: %+v", got)
	}
	// Setting it through a patch is the same flag.
	if got, err = s.UpdateJob(ctx, j.ID, Patch{Favorite: ptr(true)}); err != nil || !got.Favorite {
		t.Fatalf("patch favorite: %v %+v", err, got)
	}
	if _, err := s.ToggleFavorite(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("toggle missing = %v, want ErrNotFound", err)
	}
}

// The Favorites list spans stages, searches accent-insensitively like the
// board, and reports the unfiltered total beside the matches.
func TestFavoritesSearchAndCount(t *testing.T) {
	s := newSvc(t)
	ctx := context.Background()
	a, _ := s.AddJob(ctx, NewJob{Title: "Kỹ sư AI", Company: "Duck Co"})
	b, _ := s.AddJob(ctx, NewJob{Title: "Marketing Lead", Company: "Goose Co"})
	c, _ := s.AddJob(ctx, NewJob{Title: "Kỹ sư dữ liệu", Company: "Duck Co"})
	for _, id := range []int64{a.ID, b.ID} {
		if _, err := s.ToggleFavorite(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SetStatus(ctx, b.ID, "interview"); err != nil {
		t.Fatal(err)
	}
	_ = c // not starred: never listed

	list, total, err := s.Favorites(ctx, "")
	if err != nil || total != 2 || len(list) != 2 {
		t.Fatalf("favorites = %d/%d, %v", len(list), total, err)
	}
	list, total, err = s.Favorites(ctx, "ky su")
	if err != nil || total != 2 || len(list) != 1 || list[0].ID != a.ID {
		t.Fatalf("search 'ky su' = %+v total %d, %v", list, total, err)
	}
	list, total, err = s.Favorites(ctx, "khong co")
	if err != nil || total != 2 || len(list) != 0 {
		t.Fatalf("search miss = %d/%d, %v", len(list), total, err)
	}
	// Deleting a starred job removes it from Favorites with the job.
	if _, err := s.DeleteJob(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if list, total, _ = s.Favorites(ctx, ""); total != 1 || len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("after delete = %d/%d", len(list), total)
	}
}

// In hosted mode each account has its own database, so a star set on one
// account's board is invisible on another's — same scoping as pin/keep.
func TestFavoriteAccountIsolation(t *testing.T) {
	ctx := context.Background()
	one, two := newSvc(t), newSvc(t)
	j1, _ := one.AddJob(ctx, NewJob{Title: "Same posting", URL: "https://example.com/j/1"})
	j2, _ := two.AddJob(ctx, NewJob{Title: "Same posting", URL: "https://example.com/j/1"})
	if _, err := one.ToggleFavorite(ctx, j1.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := two.GetJob(ctx, j2.ID); got.Favorite {
		t.Fatal("favorite leaked across accounts")
	}
	if list, total, _ := two.Favorites(ctx, ""); total != 0 || len(list) != 0 {
		t.Fatalf("other account favorites = %d/%d", len(list), total)
	}
}

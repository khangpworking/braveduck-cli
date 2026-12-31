package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
)

// POST /favorite flips the star; GET /favorites lists, searches and counts.
func TestFavoriteEndpoints(t *testing.T) {
	ts, st := newTestServer(t)
	ctx := context.Background()
	id, err := st.Add(ctx, jobs.Job{Title: "Kỹ sư AI", Company: "Duck Co", URL: "https://example.com/j/1"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.Add(ctx, jobs.Job{Title: "Marketing Lead", Company: "Goose Co"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	decodeJob := func(resp *http.Response) jobs.Job {
		t.Helper()
		var j jobs.Job
		if err := json.NewDecoder(resp.Body).Decode(&j); err != nil {
			t.Fatal(err)
		}
		return j
	}
	resp := do(t, http.MethodPost, ts.URL+"/api/jobs/"+itoa(id)+"/favorite", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("toggle favorite = %d", resp.StatusCode)
	}
	if j := decodeJob(resp); !j.Favorite || j.Pinned || j.Keep || j.Status != "saved" {
		t.Fatalf("after star: %+v", j)
	}
	// PATCH can set it too, and only it.
	resp = do(t, http.MethodPatch, ts.URL+"/api/jobs/"+itoa(other), `{"favorite":true}`)
	if j := decodeJob(resp); !j.Favorite {
		t.Fatalf("patch favorite: %+v", j)
	}

	var reply FavoritesReply
	resp = do(t, http.MethodGet, ts.URL+"/api/favorites", "")
	if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
		t.Fatal(err)
	}
	if reply.Count != 2 || reply.Total != 2 || len(reply.Jobs) != 2 {
		t.Fatalf("favorites = %+v", reply)
	}
	resp = do(t, http.MethodGet, ts.URL+"/api/favorites?q=ky%20su", "")
	reply = FavoritesReply{}
	if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
		t.Fatal(err)
	}
	if reply.Count != 1 || reply.Total != 2 || reply.Jobs[0].ID != id {
		t.Fatalf("favorites search = %+v", reply)
	}
	// Unstar from the Favorites section: toggle again and it leaves the list.
	resp = do(t, http.MethodPost, ts.URL+"/api/jobs/"+itoa(id)+"/favorite", "")
	if j := decodeJob(resp); j.Favorite {
		t.Fatalf("unstar: %+v", j)
	}
	resp = do(t, http.MethodGet, ts.URL+"/api/favorites", "")
	reply = FavoritesReply{}
	if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
		t.Fatal(err)
	}
	if reply.Count != 1 || reply.Total != 1 {
		t.Fatalf("after unstar = %+v", reply)
	}
	resp = do(t, http.MethodPost, ts.URL+"/api/jobs/999/favorite", "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("toggle missing = %d, want 404", resp.StatusCode)
	}
}

func itoa(id int64) string { return strconv.FormatInt(id, 10) }

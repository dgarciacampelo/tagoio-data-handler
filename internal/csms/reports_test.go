package csms

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// reportsServer is a CSMS with total sessions, which serves at most a page of them, and fails from the session failAfter.
func reportsServer(t *testing.T, total, failAfter int) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, secret, ok := r.BasicAuth(); !ok || user != creds.User || secret != creds.Secret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/installations":
			_, _ = w.Write([]byte(`{"installations": [{"pool_code": 221006, "description": null, "stations": [{"station_name": "ST1", "last_boot_at": null}]}]}`))
		case "/api/sessions":
			after, _ := strconv.Atoi(r.URL.Query().Get("after"))
			limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
			if failAfter > 0 && after >= failAfter {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			var rows []string
			for id := after + 1; id <= total && len(rows) < limit; id++ {
				rows = append(rows, fmt.Sprintf(`{"transaction_id": %d}`, id))
			}
			_, _ = fmt.Fprintf(w, `{"sessions": [%s], "more": %v}`, strings.Join(rows, ","), after+len(rows) < total)
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestEveryPageOfSessionsComesFromTheSameCSMS(t *testing.T) {
	broken, up := reportsServer(t, 1200, sessionsPage), reportsServer(t, 1200, 0)

	sessions, failures, err := New([]string{broken, up}, creds, nil).Sessions(context.Background())

	if err != nil || len(sessions) != 1200 {
		t.Fatalf("%d sessions, %v; want 1200", len(sessions), err)
	}
	if len(failures) != 1 || failures[0].Source != broken {
		t.Errorf("failures = %+v; want the CSMS that broke halfway", failures)
	}
	for i, s := range sessions {
		if s.TransactionID != int64(i+1) {
			t.Fatalf("session %d has id %d: a page is repeated or missing", i, s.TransactionID)
		}
	}
}

func TestACSMSWithoutTheReportsIsAnError(t *testing.T) {
	health := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{}`)) }))
	t.Cleanup(health.Close)
	client := New([]string{health.URL}, creds, nil)

	if _, _, err := client.Sessions(context.Background()); err == nil {
		t.Error("an answer without sessions was accepted")
	}
	if _, _, err := client.Installations(context.Background()); err == nil {
		t.Error("an answer without installations was accepted")
	}
	if got, _, err := New([]string{health.URL, reportsServer(t, 0, 0)}, creds, nil).Installations(context.Background()); err != nil ||
		len(got) != 1 || got[0].Description != nil || got[0].Stations[0].LastBootAt != nil {
		t.Errorf("Installations = %+v, %v; want those of the other CSMS", got, err)
	}
}

func TestAllPaymentsSplitsWhatDoesNotFit(t *testing.T) {
	since := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	const total = 5000 // One a minute
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from, _ := time.Parse(time.RFC3339, r.URL.Query().Get("since"))
		until, _ := time.Parse(time.RFC3339, r.URL.Query().Get("until"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		payments := []Payment{}
		truncated := false
		for id := total - 1; id >= 0; id-- { // The newest first
			if at := since.Add(time.Duration(id) * time.Minute); at.Before(from) || !at.Before(until) {
				continue
			}
			if len(payments) == limit {
				truncated = true
				break
			}
			payments = append(payments, Payment{ID: int64(id)})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"payments": payments, "truncated": truncated})
	}))
	t.Cleanup(srv.Close)

	got, _, err := New([]string{srv.URL}, creds, nil).AllPayments(context.Background(), since, since.AddDate(1, 0, 0))

	if err != nil || len(got) != total {
		t.Fatalf("%d payments, %v; want %d", len(got), err, total)
	}
	for i, p := range got {
		if p.ID != int64(total-1-i) {
			t.Fatalf("payment %d is %d; want each once, the newest first", i, p.ID)
		}
	}
}

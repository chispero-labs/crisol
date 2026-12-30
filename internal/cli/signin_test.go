package cli

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSignIn(t *testing.T) {
	for _, tt := range []struct {
		name     string
		polls    []string // "" is a failed request
		page     string
		exchange int
		want     string // the key, or part of the error
	}{
		{"approved", []string{`{"status":"pending"}`, "", "", `{"status":"pending"}`, "", `{"status":"completed","exchange_token":"tok"}`}, "", 200, "the-key"},
		{"denied", []string{`{"status":"denied"}`}, "", 200, "denied"},
		{"expired", []string{`{"status":"expired"}`}, "", 200, "expired"},
		{"offline", []string{"", "", ""}, "", 200, "could not check"},
		{"unknown", []string{`{"status":"odd"}`}, "", 200, "failed"},
		{"workspace", []string{`{"status":"completed","exchange_token":"tok"}`}, "", 403, "choose another"},
		{"other site", nil, "https://evil.example/", 200, "unexpected reply"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var challenge string
			polls := tt.polls
			mux := http.NewServeMux()
			srv := httptest.NewServer(mux)
			defer srv.Close()
			body := func(r *http.Request) map[string]string {
				m := map[string]string{}
				_ = json.NewDecoder(r.Body).Decode(&m)
				return m
			}
			mux.HandleFunc("POST /api/vibe/sign-in", func(w http.ResponseWriter, r *http.Request) {
				challenge = body(r)["code_challenge"]
				page := tt.page
				if page == "" {
					page = srv.URL + "/approve"
				}
				fmt.Fprintf(w, `{"process_id":"p1","sign_in_url":%q,"poll_url":%q,"expires_at":%q}`,
					page, srv.URL+"/api/vibe/sign-in/p1", time.Now().Add(time.Minute).Format(time.RFC3339))
			})
			mux.HandleFunc("GET /api/vibe/sign-in/p1", func(w http.ResponseWriter, _ *http.Request) {
				if len(polls) == 0 || polls[0] == "" {
					w.WriteHeader(500)
				} else {
					fmt.Fprint(w, polls[0])
				}
				polls = polls[min(1, len(polls)):]
			})
			mux.HandleFunc("POST /api/vibe/sign-in/p1/exchange", func(w http.ResponseWriter, r *http.Request) {
				b := body(r)
				hash := sha256.Sum256([]byte(b["code_verifier"]))
				if b["exchange_token"] != "tok" || base64.RawURLEncoding.EncodeToString(hash[:]) != challenge {
					t.Errorf("bad exchange: %v", b)
				}
				w.WriteHeader(tt.exchange)
				fmt.Fprint(w, `{"api_key":"the-key"}`)
			})
			opened := ""
			s := newSignIn(srv.URL)
			s.wait, s.open = time.Millisecond, func(u string) { opened = u }
			key, err := s.key(context.Background(), io.Discard)
			if tt.want == "the-key" {
				if err != nil || key != tt.want || opened != srv.URL+"/approve" {
					t.Errorf("got %q, %v, opened %q", key, err, opened)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %q, %v", key, err)
			}
			if tt.page != "" && opened != "" {
				t.Errorf("opened %q", opened)
			}
		})
	}
}

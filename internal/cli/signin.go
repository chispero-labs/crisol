package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// signIn gets an API key by signing in to a console in the browser. It follows
// the steps of Mistral Vibe's own sign-in, which are not a documented API.
type signIn struct {
	console string // such as https://console.mistral.ai
	client  *http.Client
	open    func(url string)
	wait    time.Duration // between checks
}

func newSignIn(console string) signIn {
	return signIn{
		console: console,
		client: &http.Client{
			Timeout: 30 * time.Second,
			// The requests carry secrets, so they go to the console only.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		open: func(url string) {
			opener := "xdg-open"
			if runtime.GOOS == "darwin" {
				opener = "open"
			}
			_ = exec.Command(opener, url).Run()
		},
		wait: 3 * time.Second,
	}
}

// key returns the new key once the user has approved it in the browser.
func (s signIn) key(ctx context.Context, out io.Writer) (string, error) {
	// Only this process can collect the key: the console gets a hash now and
	// must see the verifier later (PKCE).
	random := make([]byte, 64)
	_, _ = rand.Read(random) // never fails
	verifier := base64.RawURLEncoding.EncodeToString(random)
	hash := sha256.Sum256([]byte(verifier))

	var process struct {
		ID      string    `json:"process_id"`
		Page    string    `json:"sign_in_url"`
		Poll    string    `json:"poll_url"`
		Expires time.Time `json:"expires_at"`
	}
	api := s.console + "/api"
	if _, err := s.call(ctx, http.MethodPost, api+"/vibe/sign-in", map[string]string{
		"code_challenge":        base64.RawURLEncoding.EncodeToString(hash[:]),
		"code_challenge_method": "S256",
	}, &process); err != nil {
		return "", fmt.Errorf("could not start the sign-in: %w", err)
	}
	if process.ID == "" || strings.ContainsAny(process.ID, "/?#%.") ||
		!strings.HasPrefix(process.Page, s.console+"/") || !strings.HasPrefix(process.Poll, api+"/") {
		return "", errors.New("could not start the sign-in: unexpected reply")
	}
	ctx, cancel := context.WithDeadline(ctx, process.Expires)
	defer cancel()

	fmt.Fprintf(out, "Approve the sign-in in your browser. If it does not open, go to:\n  %s\n", process.Page)
	s.open(process.Page)
	token, err := s.approval(ctx, process.Poll)
	if err != nil {
		return "", err
	}
	var reply struct {
		Key string `json:"api_key"`
	}
	status, err := s.call(ctx, http.MethodPost, api+"/vibe/sign-in/"+process.ID+"/exchange",
		map[string]string{"exchange_token": token, "code_verifier": verifier}, &reply)
	if status == http.StatusForbidden {
		return "", errors.New("this workspace cannot create a key; sign in again and choose another one in the browser")
	}
	if err != nil {
		return "", fmt.Errorf("signed in, but could not get a key: %w", err)
	}
	if reply.Key == "" {
		return "", errors.New("signed in, but got no key")
	}
	return reply.Key, nil
}

// approval waits until the user has approved the sign-in.
func (s signIn) approval(ctx context.Context, url string) (string, error) {
	expired := errors.New("the sign-in expired; try again")
	for failures := 0; ; {
		var reply struct {
			Status  string `json:"status"`
			Token   string `json:"exchange_token"`
			Message string `json:"message"`
		}
		status, err := s.call(ctx, http.MethodGet, url, nil, &reply)
		switch {
		case ctx.Err() != nil || status == http.StatusGone:
			return "", expired
		case err != nil:
			// The connection may drop for a moment.
			if failures++; failures == 3 {
				return "", fmt.Errorf("could not check the sign-in: %w", err)
			}
		default:
			failures = 0
			switch reply.Status {
			case "pending":
			case "completed":
				if reply.Token == "" {
					return "", errors.New("signed in, but the reply was incomplete; try again")
				}
				return reply.Token, nil
			case "expired":
				return "", expired
			case "denied":
				return "", errors.New("the sign-in was denied")
			default:
				return "", fmt.Errorf("the sign-in failed: %q %q", reply.Status, reply.Message)
			}
		}
		select {
		case <-ctx.Done():
			return "", expired
		case <-time.After(s.wait):
		}
	}
}

// call sends body as JSON and reads the reply. Errors never contain the reply,
// because it may hold a secret.
func (s signIn) call(ctx context.Context, method, url string, body, reply any) (int, error) {
	var data io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		data = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, data)
	if err != nil {
		return 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(reply); err != nil {
		return resp.StatusCode, errors.New("unexpected reply")
	}
	return resp.StatusCode, nil
}

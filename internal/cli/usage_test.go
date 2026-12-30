package cli

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestReadUsage(t *testing.T) {
	for _, c := range []struct{ provider, out, want string }{
		{"kiro", `403 {"message":"no"}
200 {"nextDateReset":1798761600.0,"subscriptionInfo":{"subscriptionTitle":"KIRO PRO"},"usageBreakdownList":[{"displayName":"Credit","currency":"USD","currentUsage":310,"currentUsageWithPrecision":310.25,"usageLimit":1000,"currentOverages":7,"overageCharges":0.3,"bonuses":[{"displayName":"Gift","usageLimit":500,"currentUsage":123,"expiresAt":1799000000}],"freeTrialInfo":{"freeTrialExpiry":1799000000,"currentUsage":0,"usageLimit":222}}]}
200 {"subscriptionInfo":{"subscriptionTitle":"REPEATED"}}`,
			"plan|KIRO PRO|;credit|310.25 of 1000 used|resets 1 Jan 2027;extra credit|7 used, 0.30 USD|resets 1 Jan 2027;welcome bonus|0 of 222 used|expires 3 Jan 2027;Gift|123 of 500 used|expires 3 Jan 2027"},
		{"mistral", `200 {"plan_name":"Pro","vibe_payg_enabled":true}
200 {"vibe_budget":{"usage_percentage":62,"included":true,"reset_at":"2027-01-01T00:00:00Z","windows":[{"name":"week","usage_percentage":18.4,"resets_at":null}]}}`,
			"plan|Pro, pay-as-you-go on|;Vibe week|18% used|;Vibe month|62% used|resets 1 Jan 2027"},
		{"mistral", "200 {\"plan_name\":\"Free\",\"vibe_payg_enabled\":null}\n403 {}", "plan|Free|"},
		{"openrouter", `200 {"data":{"limit":20,"limit_remaining":7.4,"limit_reset":"monthly","usage":30,"usage_daily":1,"usage_weekly":2.5,"usage_monthly":12.6}}`,
			"key limit|$7.40 left of $20.00|resets monthly;spent|$1.00 today, $2.50 this week, $12.60 this month, $30.00 in total|"},
		{"openrouter", `200 {"data":{"limit":null,"limit_remaining":null,"limit_reset":null,"usage":0}}`,
			"key limit|none|;spent|$0.00 today, $0.00 this week, $0.00 this month, $0.00 in total|"},
	} {
		qs, err := usageSources[c.provider].readUsage(c.out)
		var got []string
		for _, q := range qs {
			got = append(got, q.name+"|"+q.used+"|"+q.resets)
		}
		if s := strings.Join(got, ";"); err != nil || s != c.want {
			t.Errorf("%s: %v\ngot  %s\nwant %s", c.provider, err, s, c.want)
		}
	}
	for out, want := range map[string]string{"401 {}": "HTTP 401", "000 ": "no reply", "": "no reply", "200 <html>": "HTTP 200"} {
		if _, err := usageSources["openrouter"].readUsage(out); err == nil || err.Error() != want {
			t.Errorf("%q: got %v, want %s", out, err, want)
		}
	}
}

func TestParseClaude(t *testing.T) {
	qs, err := parseClaude(`{"is_error":false,"result":"You are using your subscription\n\nCurrent session: 4% used · 1h 11m of 5h · resets Dec 30, 9pm (Europe/Madrid)\nCurrent week (Fable): 0% used\n\nWhat's contributing to your usage?\nLast 24h · 131 requests\n  91%  Check your subagents\n  Top subagents: web-fetch 7%"}`)
	want := []quota{{"session", "4% used, 1h 11m of 5h", "resets Dec 30, 9pm (Europe/Madrid)"}, {"week (Fable)", "0% used", ""}}
	if err != nil || !slices.Equal(qs, want) {
		t.Errorf("got %v, %v", qs, err)
	}
	if _, err := parseClaude(`{"is_error":true,"result":"Not logged in\nmore"}`); err == nil || err.Error() != "Not logged in" {
		t.Errorf("got %v", err)
	}
	if _, err := parseClaude("oops"); err == nil {
		t.Error("want an error")
	}
}

func TestCurlPrintsOneLinePerReply(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/no" {
			w.WriteHeader(403)
		}
		fmt.Fprintf(w, "{\n  \"key\": %q\n}\n", r.Header.Get("Authorization"))
	}))
	defer srv.Close()
	cmd := exec.Command("sh", "-c", curl+"ask "+srv.URL+"/yes; ask "+srv.URL+"/no; ask http://127.0.0.1:1/")
	cmd.Env = append(cmd.Environ(), "KEY=k", "NO_PROXY=127.0.0.1", "no_proxy=127.0.0.1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], `200 {   "key": "Bearer k" }`) || !strings.HasPrefix(lines[1], "403 {") || !strings.HasPrefix(lines[2], "0") {
		t.Errorf("got %q", lines)
	}
}

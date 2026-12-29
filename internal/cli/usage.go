package cli

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/chispero-labs/crisol/internal/config"
	"github.com/chispero-labs/crisol/internal/project"
	"github.com/chispero-labs/crisol/internal/sandbox"
)

// quota is one line of a provider's usage. Providers report any number.
type quota struct{ name, used, resets string }

// usageSource asks a provider about the key in $KEY.
type usageSource struct {
	// script prints one reply per line, as an HTTP status, a space and JSON.
	script string
	parse  func(replies []json.RawMessage) ([]quota, error)
}

// curl prints a reply's status and its body on one line.
const curl = `ask() {
  out=$(curl -sS -m 20 -w '\n%{http_code}' -H "Authorization: Bearer $KEY" "$@") || out='
0'
  printf '%s %s\n' "${out##*
}" "$(printf %s "${out%
*}" | tr '\r\n' '  ')"
}
`

var usageSources = map[string]usageSource{
	"kiro": {
		// The key's account is in one of these regions.
		script: `for r in us-east-1 eu-central-1; do
  ask -X POST "https://management.$r.kiro.dev/?origin=KIRO_CLI&isEmailRequired=false" \
    -H 'Content-Type: application/x-amz-json-1.0' -H 'tokentype: API_KEY' \
    -H 'X-Amz-Target: AmazonCodeWhispererService.GetUsageLimits' \
    -d '{"origin":"KIRO_CLI","isEmailRequired":false}'
done`,
		parse: parseKiro,
	},
	"mistral": {
		script: `ask https://api.mistral.ai/v1/billing/subscription
ask https://api.mistral.ai/v1/billing/budget`,
		parse: parseMistral,
	},
	"openrouter": {
		script: `ask https://openrouter.ai/api/v1/key`,
		parse:  parseOpenRouter,
	},
}

func amount(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func money(f float64) string { return fmt.Sprintf("$%.2f", f) }

func day(seconds float64) string {
	if seconds <= 0 {
		return ""
	}
	return time.Unix(int64(seconds), 0).UTC().Format("2 Jan 2006")
}

func parseKiro(replies []json.RawMessage) ([]quota, error) {
	type credits struct {
		DisplayName string  `json:"displayName"`
		Used        float64 `json:"currentUsage"`
		UsedExact   float64 `json:"currentUsageWithPrecision"`
		Limit       float64 `json:"usageLimit"`
		LimitExact  float64 `json:"usageLimitWithPrecision"`
		ExpiresAt   float64 `json:"expiresAt"`
		TrialExpiry float64 `json:"freeTrialExpiry"`
	}
	type breakdown struct {
		credits
		NextReset float64   `json:"nextDateReset"`
		Overages  float64   `json:"currentOverages"`
		Charges   float64   `json:"overageCharges"`
		Currency  string    `json:"currency"`
		Bonuses   []credits `json:"bonuses"`
		Trial     *credits  `json:"freeTrialInfo"`
	}
	line := func(name string, c credits, resets string) quota {
		return quota{name, amount(cmp.Or(c.UsedExact, c.Used)) + " of " + amount(cmp.Or(c.LimitExact, c.Limit)) + " used", resets}
	}
	expires := func(at float64) string {
		if at <= 0 {
			return ""
		}
		return "expires " + day(at)
	}
	var out []quota
	for _, r := range replies {
		var u struct {
			NextReset    float64 `json:"nextDateReset"`
			Subscription struct {
				Title string `json:"subscriptionTitle"`
			} `json:"subscriptionInfo"`
			Breakdown []breakdown `json:"usageBreakdownList"`
		}
		if err := json.Unmarshal(r, &u); err != nil {
			return nil, err
		}
		if u.Subscription.Title != "" {
			out = append(out, quota{name: "plan", used: u.Subscription.Title})
		}
		for _, b := range u.Breakdown {
			resets := ""
			if d := day(cmp.Or(b.NextReset, u.NextReset)); d != "" {
				resets = "resets " + d
			}
			name := strings.ToLower(cmp.Or(b.DisplayName, "credit"))
			out = append(out, line(name, b.credits, resets))
			if b.Overages > 0 {
				out = append(out, quota{"extra " + name, fmt.Sprintf("%s used, %.2f %s", amount(b.Overages), b.Charges, cmp.Or(b.Currency, "USD")), resets})
			}
			if b.Trial != nil {
				out = append(out, line("welcome bonus", *b.Trial, expires(b.Trial.TrialExpiry)))
			}
			for _, c := range b.Bonuses {
				out = append(out, line(cmp.Or(c.DisplayName, "bonus"), c, expires(c.ExpiresAt)))
			}
		}
		if len(out) > 0 {
			break // Another region would only repeat it.
		}
	}
	return out, nil
}

func parseMistral(replies []json.RawMessage) ([]quota, error) {
	var out []quota
	for _, r := range replies {
		var u struct {
			Plan   string `json:"plan_name"`
			PAYG   *bool  `json:"vibe_payg_enabled"`
			Budget *struct {
				Used     float64 `json:"usage_percentage"`
				Included *bool   `json:"included"`
				Resets   string  `json:"reset_at"`
				Windows  []struct {
					Name   string  `json:"name"`
					Used   float64 `json:"usage_percentage"`
					Resets string  `json:"resets_at"`
				} `json:"windows"`
			} `json:"vibe_budget"`
		}
		if err := json.Unmarshal(r, &u); err != nil {
			return nil, err
		}
		if u.Plan != "" {
			extra := ""
			if u.PAYG != nil && *u.PAYG {
				extra = ", pay-as-you-go on"
			}
			out = append(out, quota{name: "plan", used: u.Plan + extra})
		}
		b := u.Budget
		if b == nil || b.Included != nil && !*b.Included {
			continue
		}
		month := false
		for _, w := range b.Windows {
			month = month || w.Name == "month"
			out = append(out, quota{"Vibe " + w.Name, fmt.Sprintf("%.0f%% used", w.Used), resetsAt(w.Resets)})
		}
		if !month {
			out = append(out, quota{"Vibe month", fmt.Sprintf("%.0f%% used", b.Used), resetsAt(b.Resets)})
		}
	}
	return out, nil
}

func resetsAt(s string) string {
	if s == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		s = t.UTC().Format("2 Jan 2006")
	}
	return "resets " + s
}

func parseOpenRouter(replies []json.RawMessage) ([]quota, error) {
	var out []quota
	for _, r := range replies {
		var u struct {
			Data struct {
				Limit     *float64 `json:"limit"`
				Remaining *float64 `json:"limit_remaining"`
				Reset     string   `json:"limit_reset"`
				Total     float64  `json:"usage"`
				Daily     float64  `json:"usage_daily"`
				Weekly    float64  `json:"usage_weekly"`
				Monthly   float64  `json:"usage_monthly"`
			} `json:"data"`
		}
		if err := json.Unmarshal(r, &u); err != nil {
			return nil, err
		}
		d := u.Data
		if d.Limit != nil && d.Remaining != nil {
			resets := ""
			if d.Reset != "" {
				resets = "resets " + d.Reset
			}
			out = append(out, quota{"key limit", money(*d.Remaining) + " left of " + money(*d.Limit), resets})
		} else {
			out = append(out, quota{name: "key limit", used: "none"})
		}
		out = append(out, quota{name: "spent", used: fmt.Sprintf("%s today, %s this week, %s this month, %s in total",
			money(d.Daily), money(d.Weekly), money(d.Monthly), money(d.Total))})
	}
	return out, nil
}

// readUsage turns a script's output into quotas. Some of a provider's replies
// may fail, for example for lack of a permission; the others still count.
func (s usageSource) readUsage(out string) ([]quota, error) {
	var good []json.RawMessage
	status := "no reply"
	for l := range strings.Lines(out) {
		code, body, _ := strings.Cut(strings.TrimSpace(l), " ")
		if code == "200" && json.Valid([]byte(body)) {
			good = append(good, json.RawMessage(body))
		} else if code != "" && code != "0" && code != "000" {
			status = "HTTP " + code
		}
	}
	if len(good) == 0 {
		return nil, errors.New(status)
	}
	return s.parse(good)
}

// usage shows what each stored key has used. Only sbx can read the keys, so the
// questions are asked from a sandbox of their own, where no agent runs.
func (a *app) usage(args []string, out io.Writer) error {
	if len(args) > 1 {
		return errors.New("usage: crisol usage [provider]")
	}
	store, err := a.loadKeys()
	if err != nil {
		return err
	}
	providers := slices.Sorted(maps.Keys(store))
	if len(args) == 1 {
		if len(store[args[0]]) == 0 {
			return fmt.Errorf("there is no %s key; see crisol key ls", args[0])
		}
		providers = args
	}
	if len(providers) == 0 {
		return a.listKeys()
	}
	var hosts []string
	for _, p := range providers {
		if _, ok := usageSources[p]; ok {
			for _, h := range config.Providers[p].Hosts {
				hosts = append(hosts, h+":443")
			}
		}
	}
	box := ""
	if len(hosts) > 0 {
		if box, err = a.usageBox(hosts); err != nil {
			return err
		}
		defer func() { _ = a.sbx.Stop(box) }()
	}
	w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	defer w.Flush()
	for _, p := range providers {
		for _, name := range slices.Sorted(maps.Keys(store[p])) {
			label := p + "/" + name
			source, ok := usageSources[p]
			if !ok {
				fmt.Fprintf(w, "%s\tnot reported by this provider for a normal key\n", label)
				continue
			}
			text, err := a.sbx.Output(box, curl+source.script, "KEY="+store[p][name])
			var quotas []quota
			if err == nil {
				quotas, err = source.readUsage(text)
			}
			if err != nil {
				fmt.Fprintf(w, "%s\tnot available: %v\n", label, err)
				continue
			}
			if len(quotas) == 0 {
				fmt.Fprintf(w, "%s\tnothing reported\n", label)
			}
			for _, q := range quotas {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", label, q.name, q.used, q.resets)
				label = ""
			}
		}
	}
	return nil
}

// usageBox prepares the sandbox that asks for usage. It shares an empty folder.
func (a *app) usageBox(hosts []string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, "crisol", "usage")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if dir, err = project.Resolve(dir, a.confDir); err != nil {
		return "", err
	}
	name := project.SandboxName("usage", dir)
	if err := a.sbx.Ensure(sandbox.Spec{Name: name, Agent: "shell", Project: dir, CPUs: 1, Memory: "1g"}); err != nil {
		return "", err
	}
	if err := a.sbx.AllowNetwork(name, hosts); err != nil {
		return "", err
	}
	// Starts the sandbox, and repairs a stale Docker session.
	return name, a.sbx.Script(name, "true")
}

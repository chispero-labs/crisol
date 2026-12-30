package config

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Subscription is the choice that uses no API key, only the agent's own login.
const Subscription = "subscription"

// Provider describes a service whose API keys sbx can add to requests. Agents
// only see a placeholder, in Env.
type Provider struct {
	Env   string
	Hosts []string
	// Help tells the user where to get a key.
	Help string
	// Extra holds NAME=value settings that agents need to use the key.
	Extra []string
	// Console is where the user can sign in with a browser to get a key that
	// uses their plan.
	Console string
}

// Providers are the services that crisol can keep several API keys for.
var Providers = map[string]Provider{
	"anthropic": {Env: "ANTHROPIC_API_KEY", Hosts: []string{"api.anthropic.com"}, Help: "at https://platform.claude.com/settings/keys"},
	"google":    {Env: "GOOGLE_GENERATIVE_AI_API_KEY", Hosts: []string{"generativelanguage.googleapis.com"}, Help: "at https://aistudio.google.com/apikey"},
	"groq":      {Env: "GROQ_API_KEY", Hosts: []string{"api.groq.com"}, Help: "at https://console.groq.com/keys"},
	// Kiro tries its service in each region to find the key's account.
	"kiro": {Env: "KIRO_API_KEY", Hosts: []string{"**.kiro.dev"}, Help: "in your account at https://app.kiro.dev (needs a paid plan)"},
	// Lumo lists models on one host and chats on the other.
	"lumo": {Env: "LUMO_API_KEY", Hosts: []string{"lumo.proton.me", "lumo-api.proton.me"}, Help: "in Lumo on the web, under API > Manage keys, or with: lumo keys create crisol --days 365"},
	// Models, settings that an organization manages, and the plan.
	"mistral": {Env: "MISTRAL_API_KEY", Hosts: []string{"api.mistral.ai", "chat.mistral.ai", "console.mistral.ai"}, Help: "at https://console.mistral.ai: under Code > Vibe Code CLI for one that uses your plan's Vibe allowance, or under API keys for API usage",
		// Once signed in, Vibe ignores keys from outside without this.
		Extra:   []string{"VIBE_AUTH_MECHANISM=api_key"},
		Console: "https://console.mistral.ai"},
	"openai":     {Env: "OPENAI_API_KEY", Hosts: []string{"api.openai.com"}, Help: "at https://platform.openai.com/api-keys"},
	"openrouter": {Env: "OPENROUTER_API_KEY", Hosts: []string{"openrouter.ai"}, Help: "at https://openrouter.ai/keys"},
	"xai":        {Env: "XAI_API_KEY", Hosts: []string{"api.x.ai"}, Help: "at https://console.x.ai"},
}

// ProviderNames lists the providers in order.
func ProviderNames() []string { return slices.Sorted(maps.Keys(Providers)) }

// CheckKeyName reports whether name can name a stored key.
func CheckKeyName(name string) error {
	if !agentName.MatchString(name) || name == Subscription {
		return fmt.Errorf("invalid key name %q (use up to 20 of a-z, 0-9 and -, but not %q)", name, Subscription)
	}
	return nil
}

func checkChoices(choices map[string]string) error {
	for provider, key := range choices {
		if _, ok := Providers[provider]; !ok {
			return fmt.Errorf("unknown provider %q; choose from %s", provider, strings.Join(ProviderNames(), ", "))
		}
		if key != Subscription {
			if err := CheckKeyName(key); err != nil {
				return err
			}
		}
	}
	return nil
}

// ChoicesFor returns the providers an agent uses and the key chosen for each,
// or "" where the configuration names none.
func (c *Config) ChoicesFor(a Agent) map[string]string {
	all := map[string]string{}
	for _, p := range a.Uses {
		all[p] = c.Providers[p]
	}
	maps.Copy(all, a.Providers)
	return all
}

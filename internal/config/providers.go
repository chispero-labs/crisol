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
}

// Providers are the services that crisol can keep several API keys for.
var Providers = map[string]Provider{
	"anthropic": {"ANTHROPIC_API_KEY", []string{"api.anthropic.com"}, "at https://platform.claude.com/settings/keys"},
	"google":    {"GOOGLE_GENERATIVE_AI_API_KEY", []string{"generativelanguage.googleapis.com"}, "at https://aistudio.google.com/apikey"},
	"groq":      {"GROQ_API_KEY", []string{"api.groq.com"}, "at https://console.groq.com/keys"},
	// Kiro tries its service in each region to find the key's account.
	"kiro": {"KIRO_API_KEY", []string{"**.kiro.dev"}, "in your account at https://app.kiro.dev (needs a paid plan)"},
	// Lumo lists models on one host and chats on the other.
	"lumo": {"LUMO_API_KEY", []string{"lumo.proton.me", "lumo-api.proton.me"}, "in Lumo on the web, under API > Manage keys, or with: lumo keys create crisol --days 365"},
	// Models, settings that an organization manages, and the plan.
	"mistral":    {"MISTRAL_API_KEY", []string{"api.mistral.ai", "chat.mistral.ai", "console.mistral.ai"}, "at https://console.mistral.ai/api-keys"},
	"openai":     {"OPENAI_API_KEY", []string{"api.openai.com"}, "at https://platform.openai.com/api-keys"},
	"openrouter": {"OPENROUTER_API_KEY", []string{"openrouter.ai"}, "at https://openrouter.ai/keys"},
	"xai":        {"XAI_API_KEY", []string{"api.x.ai"}, "at https://console.x.ai"},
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

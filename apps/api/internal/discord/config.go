// Package discord links a person's Discord account and keeps the Linked Roles
// metadata Discord holds in step with what the site knows: who is an accepted
// hacker, an approved judge or a volunteer, and which bloom a hacker has. There
// is no gateway bot; the roles come from the metadata, which only the person's
// own token can change, so the tokens are kept sealed in discord_link. When bot
// settings are present the application's bot user also adds and removes the
// server roles itself, through the REST API (bot.go).
package discord

import (
	"cmp"
	"regexp"

	"github.com/DataScience-GT/query/apps/api/internal/jstext"
)

// Config is the Discord application the site links against.
type Config struct {
	ClientID, ClientSecret, InviteURL string
}

// ConfigFromEnv is the Discord settings, or nil unless every variable is set and
// the invite is an https address. The feature hides itself then.
func ConfigFromEnv(getenv func(string) string) *Config {
	c := &Config{
		ClientID:     jstext.Trim(getenv("DISCORD_CLIENT_ID")),
		ClientSecret: jstext.Trim(getenv("DISCORD_CLIENT_SECRET")),
		InviteURL:    jstext.Trim(getenv("DISCORD_INVITE_URL")),
	}
	if c.ClientID == "" || c.ClientSecret == "" || c.InviteURL == "" {
		return nil
	}
	if !regexp.MustCompile(`^https://`).MatchString(c.InviteURL) {
		return nil
	}
	return c
}

// TokenSecret is the secret the stored tokens and the signed state are keyed
// from: the AUTH_SECRET the rest of the app reads. Empty when it is not set, and
// nothing then reads or writes a token.
func TokenSecret(getenv func(string) string) string {
	return cmp.Or(getenv("AUTH_SECRET"), getenv("NEXTAUTH_SECRET"))
}

// siteOrigin is the public origin: the one Auth.js is configured with, else the
// production site. It is the redirect URI's host.
func siteOrigin(getenv func(string) string) string {
	return cmp.Or(getenv("NEXTAUTH_URL"), getenv("AUTH_URL"), "https://datasciencegt.org")
}

// Bloom is a hacker's flower. Key is what the database stores, Number is what
// Discord's food_group metadata carries (the server's role Links requirement is
// "food_group equals <number>"), Name is what people read.
type Bloom struct {
	Key    string
	Number int32
	Name   string
}

// Blooms are the eight flowers, in one place. Keep the numbers stable once the
// server's roles point at them.
var Blooms = []Bloom{
	{"cherry_blossom", 1, "Cherry Blossom"},
	{"sunflower", 2, "Sunflower"},
	{"tulip", 3, "Tulip"},
	{"lily", 4, "Lily"},
	{"lotus", 5, "Lotus"},
	{"daisy", 6, "Daisy"},
	{"orchid", 7, "Orchid"},
	{"rose", 8, "Rose"},
}

// BloomByKey is the flower stored under key, or nil.
func BloomByKey(key *string) *Bloom {
	if key == nil {
		return nil
	}
	for i := range Blooms {
		if Blooms[i].Key == *key {
			return &Blooms[i]
		}
	}
	return nil
}

func bloomKeys() []string {
	keys := make([]string, len(Blooms))
	for i, b := range Blooms {
		keys[i] = b.Key
	}
	return keys
}

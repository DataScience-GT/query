package discord

import "testing"

func TestBotConfigNeedsGuildTokenAndEveryRolePairToParse(t *testing.T) {
	t.Parallel()
	env := func(guild, token, roles string) func(string) string {
		return func(k string) string {
			return map[string]string{"DISCORD_GUILD_ID": guild, "DISCORD_BOT_TOKEN": token, "DISCORD_ROLE_IDS": roles}[k]
		}
	}
	got := BotFromEnv(env(" 123 ", "tok", "hacker=1, judge = 2,rose=3,"))
	if got == nil || got.GuildID != "123" || got.Token != "tok" || len(got.Roles) != 3 || got.Roles[1] != (BotRole{"judge", "2"}) {
		t.Errorf("good value: got %+v", got)
	}
	if got := BotFromEnv(env("123", "tok", "hacker=1 judge=2  rose=3")); got == nil || len(got.Roles) != 3 {
		t.Errorf("spaces: got %+v", got)
	}
	for name, e := range map[string]func(string) string{
		"nothing set":   env("", "", ""),
		"missing token": env("123", "", "hacker=1"),
		"missing guild": env("", "tok", "hacker=1"),
		"no roles":      env("123", "tok", ""),
		"unknown key":   env("123", "tok", "hacker=1,hackr=2"),
		"bad snowflake": env("123", "tok", "hacker=1,judge=x2"),
		"no equals":     env("123", "tok", "hacker"),
		"repeated key":  env("123", "tok", "hacker=1,hacker=2"),
		"bad guild":     env("g", "tok", "hacker=1"),
	} {
		if BotFromEnv(e) != nil {
			t.Errorf("%s: the bot was taken", name)
		}
	}
}

func TestBotRolesFollowTheMetadata(t *testing.T) {
	t.Parallel()
	m := MetadataFor(Roles{Hacker: true}, &HackerPayload{Bloom: 8, Ramadan: 1})
	for key, want := range map[string]bool{"hacker": true, "ramadan": true, "rose": true, "lily": false, "judge": false, "volunteer": false} {
		if got := (BotRole{Key: key}).holds(m); got != want {
			t.Errorf("%s: got %v", key, got)
		}
	}
}

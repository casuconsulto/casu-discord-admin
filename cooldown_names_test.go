package main

import "testing"

func TestFormatUserLabel(t *testing.T) {
	cases := []struct {
		id, nick, global, user, want string
	}{
		{"1088151667297497218", "", "Ghosty", "just_dj49",
			"Ghosty (just_dj49, 1088151667297497218)"},
		{"1", "spooky", "Ghosty", "just_dj49", "spooky (just_dj49, 1)"},
		{"2", "", "", "plainuser", "plainuser (2)"},
		{"3", "", "", "", "user 3"}, // lookup failed / left server
	}
	for _, c := range cases {
		if got := formatUserLabel(c.id, c.nick, c.global, c.user); got != c.want {
			t.Errorf("formatUserLabel(%q,%q,%q,%q) = %q, want %q",
				c.id, c.nick, c.global, c.user, got, c.want)
		}
	}
}

func TestFormatChannelLabel(t *testing.T) {
	if got := formatChannelLabel("1581947239453171785", "bot-commands"); got != "#bot-commands (1581947239453171785)" {
		t.Errorf("got %q", got)
	}
	if got := formatChannelLabel("9", ""); got != "channel 9" {
		t.Errorf("fallback got %q", got)
	}
}

func TestNameCache(t *testing.T) {
	storeName("user:42", "Ghosty (just_dj49, 42)")
	if label, ok := cachedName("user:42"); !ok || label != "Ghosty (just_dj49, 42)" {
		t.Errorf("cache miss: %q %v", label, ok)
	}
	if _, ok := cachedName("user:nope"); ok {
		t.Error("unexpected cache hit")
	}
}

func TestResolveFromLists(t *testing.T) {
	members := []memberInfo{
		{"1088151667297497218", "just_dj49", "Ghosty", ""},
		{"2", "sam", "Sam", ""},
		{"3", "sam2", "Sam", ""},
		{"4", "bot-commands", "bc", ""},
	}
	chans := []guildChannel{{ID: "10", Name: "bot-commands"}, {ID: "11", Name: "general"}}
	cases := []struct{ q, scope, id, errSub string }{
		{"just_dj49", "user", "1088151667297497218", ""},
		{"GHOSTY", "user", "1088151667297497218", ""}, // global, case-insensitive
		{"@Ghosty", "user", "1088151667297497218", ""},
		{"#bot-commands", "channel", "10", ""},
		{"general", "channel", "11", ""},
		{"Sam", "", "", "ambiguous"},
		{"bot-commands", "", "", "ambiguous"}, // user + channel collide
		{"nobody", "", "", "no user or channel"},
		{"#nope", "", "", "no channel"},
	}
	for _, c := range cases {
		scope, id, errStr := resolveFromLists(members, chans, c.q)
		if scope != c.scope || id != c.id {
			t.Errorf("%q = %s/%s, want %s/%s (%s)", c.q, scope, id, c.scope, c.id, errStr)
		}
		if c.errSub != "" && !contains(errStr, c.errSub) {
			t.Errorf("%q err %q lacks %q", c.q, errStr, c.errSub)
		}
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 ||
		func() bool {
			for i := 0; i+len(sub) <= len(s); i++ {
				if s[i:i+len(sub)] == sub {
					return true
				}
			}
			return false
		}())
}

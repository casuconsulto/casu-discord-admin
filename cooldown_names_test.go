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

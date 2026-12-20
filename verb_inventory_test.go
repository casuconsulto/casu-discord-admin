package main

// tacitus verb inventory pin (casu-clown PLATFORM-SPEC.md §8.6,
// lane B extraction 2026-12-20): the 10 operator verbs once
// declared as TACITUS_COMMANDS in the clown repo's command table
// are declared + implemented here, and only here. this test pins
// that inventory so a verb cannot silently vanish, duplicate, or
// drift off its slash surface when the table is edited. cooldown
// rides along: write side is tacitus policy, mu keeps the
// read-only :cooldown twin + enforcement.

import (
	"strings"
	"testing"
)

// clown-declared name -> admin verb name. mu.ai and mu.purge
// collapsed into the single `mu` verb (action subcommands).
var tacitusVerbInventory = map[string]string{
	"plug":     "plug",
	"throttle": "throttle",
	"remind":   "remind",
	"say":      "say",
	"url":      "url",
	"mu.ai":    "mu",
	"mu.purge": "mu",
	"np":       "np",
	"acl":      "acl",
	"model":    "model",
	"cooldown": "cooldown",
}

// ops-group placement: operator verbs nest under /tacitus ops
// (25-subcommand cap); np stays top-level + anyone, model stays
// top-level but gated like every non-anyone verb.
var tacitusOpsVerbs = map[string]bool{
	"plug": true, "throttle": true, "remind": true, "say": true,
	"url": true, "mu": true, "acl": true, "cooldown": true,
}

func TestTacitusVerbInventory(t *testing.T) {
	byName := map[string][]verbDef{}
	slashSeen := map[string]string{}
	for _, v := range verbTable {
		byName[v.name] = append(byName[v.name], v)
		if prev, dup := slashSeen[v.slashName]; dup {
			t.Fatalf("slash name %q claimed by both %q and %q",
				v.slashName, prev, v.name)
		}
		slashSeen[v.slashName] = v.name
	}

	// slash placement as generated: /tacitus subs + ops group subs.
	topSlash := map[string]bool{}
	opsSlash := map[string]bool{}
	for _, def := range slashCommandDefs() {
		if def["name"] != "tacitus" {
			continue
		}
		for _, sub := range def["options"].([]map[string]any) {
			if sub["name"] == "ops" {
				for _, op := range sub["options"].([]map[string]any) {
					opsSlash[op["name"].(string)] = true
				}
				continue
			}
			topSlash[sub["name"].(string)] = true
		}
	}

	for clownName, adminName := range tacitusVerbInventory {
		defs := byName[adminName]
		if len(defs) != 1 {
			t.Fatalf("clown-declared %q -> admin verb %q: %d rows, want exactly 1",
				clownName, adminName, len(defs))
		}
		v := defs[0]
		if v.usage == "" || v.desc == "" || v.slashName == "" {
			t.Fatalf("verb %q missing usage/desc/slashName: %+v", adminName, v)
		}
		if got, _, ok := lookupVerb([]string{adminName}); !ok || got.name != adminName {
			t.Fatalf("lookupVerb(%q) = %q, %v", adminName, got.name, ok)
		}
		if tacitusOpsVerbs[adminName] {
			if !opsGroup[adminName] || !opsSlash[v.slashName] || topSlash[v.slashName] {
				t.Fatalf("verb %q should sit under /tacitus ops only (opsGroup=%v opsSlash=%v topSlash=%v)",
					adminName, opsGroup[adminName], opsSlash[v.slashName], topSlash[v.slashName])
			}
		} else if opsGroup[adminName] || !topSlash[v.slashName] || opsSlash[v.slashName] {
			t.Fatalf("verb %q should sit top-level under /tacitus only (opsGroup=%v topSlash=%v opsSlash=%v)",
				adminName, opsGroup[adminName], topSlash[v.slashName], opsSlash[v.slashName])
		}
		// np is the anyone verb; every other inventory verb is
		// operator-gated (not in anyoneSlash).
		if adminName == "np" {
			if !anyoneSlash[adminName] {
				t.Fatal("np must stay anyone on slash")
			}
		} else if anyoneSlash[adminName] {
			t.Fatalf("verb %q must stay operator-gated, not anyoneSlash", adminName)
		}
	}

	// the collapsed mu verb still covers both clown rows.
	mu := byName["mu"][0]
	for _, action := range []string{"mu ai", "mu purge"} {
		if !strings.Contains(mu.usage, action) {
			t.Fatalf("mu usage %q no longer covers %q", mu.usage, action)
		}
	}
}

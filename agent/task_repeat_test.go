//go:build windows

package main

import "testing"

func TestParseTaskRepeatMax(t *testing.T) {
	cases := map[string]int{
		"":    1,
		"1":   1,
		"5":   5,
		"99":  99,
		"0":   0,
		"-3":  1,
		"abc": 1,
	}
	for in, want := range cases {
		if got := parseTaskRepeatMax(in); got != want {
			t.Errorf("parseTaskRepeatMax(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestParseNextItems(t *testing.T) {
	items := parseNextItems([]string{
		"[JumpBack]Common_ClickConfirm",
		"Battle_Coop_Auto_OpenSettings",
		"[Anchor][JumpBack]SomeNode",
		"  ",
	})
	if len(items) != 3 {
		t.Fatalf("expected 3 items, got %d", len(items))
	}
	if items[0].Name != "Common_ClickConfirm" || !items[0].JumpBack || items[0].Anchor {
		t.Errorf("item[0] = %+v", items[0])
	}
	if items[1].Name != "Battle_Coop_Auto_OpenSettings" || items[1].JumpBack || items[1].Anchor {
		t.Errorf("item[1] = %+v", items[1])
	}
	if items[2].Name != "SomeNode" || !items[2].JumpBack || !items[2].Anchor {
		t.Errorf("item[2] = %+v", items[2])
	}
}

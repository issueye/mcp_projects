package app

import (
	"testing"

	"browseruse/internal/audit"

	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

func TestActivityItemsNewestFirst(t *testing.T) {
	entries := []audit.Entry{
		{Tool: "snapshot", Tab: "t1", URL: "https://example.com", OK: true, MS: 9},
		{Tool: "click", Tab: "t2", URL: "https://example.com/form", OK: false, Code: "not_found", MS: 3},
	}
	items := activityItems(entries)
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	if items[0].Label != "click" || !items[0].Danger {
		t.Fatalf("newest item = %+v, want the failed click", items[0])
	}
	if items[0].Description != "t2 · not_found" {
		t.Fatalf("failed description = %q, want the error code", items[0].Description)
	}
	if items[1].Label != "snapshot" || items[1].Danger {
		t.Fatalf("older item = %+v, want the successful snapshot", items[1])
	}
	if items[1].Description != "t1 · https://example.com" || items[1].Extra != "9ms" {
		t.Fatalf("successful item = %+v", items[1])
	}
}

func TestActivityIcon(t *testing.T) {
	if activityIcon(audit.Entry{OK: false}) != lucide.CircleX() {
		t.Fatal("a failed call should use the error icon")
	}
	if activityIcon(audit.Entry{OK: true, MS: 1500}) != lucide.Clock() {
		t.Fatal("a slow call should use the clock icon")
	}
	if activityIcon(audit.Entry{OK: true, MS: 4}) != lucide.CircleCheck() {
		t.Fatal("a quick call should use the check icon")
	}
}

func TestTabColorStable(t *testing.T) {
	if tabColor("t1") != tabColor("t1") {
		t.Fatal("the same tab id should keep its color")
	}
}

func TestHumanMS(t *testing.T) {
	if got := humanMS(7); got != "7ms" {
		t.Fatalf("humanMS(7) = %q", got)
	}
	if got := humanMS(1500); got != "1.5s" {
		t.Fatalf("humanMS(1500) = %q", got)
	}
}

func TestClip(t *testing.T) {
	if got := clip("abcdef", 4); got != "abc…" {
		t.Fatalf("clip = %q", got)
	}
	if got := clip("中文字符", 3); got != "中文…" {
		t.Fatalf("clip runes = %q", got)
	}
	if got := clip("abc", 10); got != "abc" {
		t.Fatalf("clip short = %q", got)
	}
}

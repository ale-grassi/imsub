package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"imsub/internal/transport/telegram/bot"
)

var galleryRefPattern = regexp.MustCompile(`gallery:([a-z0-9-]+)`)

func TestReferenceDocUpToDate(t *testing.T) {
	t.Parallel()

	root, err := findRepoRoot()
	if err != nil {
		t.Fatalf("find repo root: %v", err)
	}
	data, err := collectReferenceData(root)
	if err != nil {
		t.Fatalf("collect reference data: %v", err)
	}
	want := renderReferenceMarkdown(data)

	refPath := filepath.Join(root, "docs", "reference.md")
	got, err := os.ReadFile(refPath) // #nosec G304 -- test reads repository-owned docs/reference.md.
	if err != nil {
		t.Fatalf("read %s: %v", refPath, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("docs/reference.md is out of date; run `go run ./cmd/imsub-docgen` to regenerate")
	}
}

func TestFlowsDocCoversCodeSymbolsAndGalleryIDs(t *testing.T) {
	t.Parallel()

	root, err := findRepoRoot()
	if err != nil {
		t.Fatalf("find repo root: %v", err)
	}
	data, err := collectReferenceData(root)
	if err != nil {
		t.Fatalf("collect reference data: %v", err)
	}

	flowsBytes, err := os.ReadFile(filepath.Join(root, "docs", "flows.md")) // #nosec G304 -- test reads repository-owned docs/flows.md.
	if err != nil {
		t.Fatalf("read docs/flows.md: %v", err)
	}
	flowsText := string(flowsBytes)

	checkContains := func(kind string, values []string) {
		t.Helper()
		for _, val := range values {
			if !strings.Contains(flowsText, val) {
				t.Errorf("docs/flows.md is missing %s %q", kind, val)
			}
		}
	}

	verbs := make([]string, 0, len(data.callbackVerbs))
	for _, entry := range data.callbackVerbs {
		verbs = append(verbs, entry.Value)
	}
	checkContains("callback verb", verbs)

	jobs := make([]string, 0, len(data.schedules))
	for _, spec := range data.schedules {
		jobs = append(jobs, spec.Name)
	}
	checkContains("background job", jobs)

	policies := make([]string, 0, len(data.groupPolicies))
	for _, entry := range data.groupPolicies {
		policies = append(policies, entry.Value)
	}
	checkContains("group policy", policies)

	graces := make([]string, 0, len(data.subEndGraces))
	for _, entry := range data.subEndGraces {
		graces = append(graces, entry.Value)
	}
	checkContains("subscription-end grace", graces)

	eventTypes := make([]string, 0, len(data.eventSubTypes))
	for _, entry := range data.eventSubTypes {
		eventTypes = append(eventTypes, entry.Value)
	}
	checkContains("EventSub type", eventTypes)

	knownGalleryIDs := make(map[string]struct{}, len(bot.PreviewScenarios()))
	for _, scenario := range bot.PreviewScenarios() {
		knownGalleryIDs[scenario.ID] = struct{}{}
	}
	matches := galleryRefPattern.FindAllStringSubmatch(flowsText, -1)
	if len(matches) == 0 {
		t.Fatal("docs/flows.md contains no gallery:<id> references")
	}
	for _, match := range matches {
		id := match[1]
		if _, ok := knownGalleryIDs[id]; !ok {
			t.Errorf("docs/flows.md references unknown gallery scenario %q", id)
		}
	}
}

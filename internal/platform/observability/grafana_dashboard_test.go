package observability_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"imsub/internal/platform/observability"

	"github.com/prometheus/client_golang/prometheus"
)

type grafanaDashboard struct {
	UID        string         `json:"uid"`
	Version    int            `json:"version"`
	Panels     []grafanaPanel `json:"panels"`
	Templating struct {
		List []struct {
			Name string `json:"name"`
		} `json:"list"`
	} `json:"templating"`
}

type grafanaPanel struct {
	ID      int             `json:"id"`
	Title   string          `json:"title"`
	Type    string          `json:"type"`
	GridPos grafanaGridPos  `json:"gridPos"`
	Targets []grafanaTarget `json:"targets"`
	Options struct {
		ReduceOptions struct {
			Calcs []string `json:"calcs"`
		} `json:"reduceOptions"`
	} `json:"options"`
	Panels []grafanaPanel `json:"panels"`
}

type grafanaGridPos struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

type grafanaTarget struct {
	RefID     string `json:"refId"`
	Expr      string `json:"expr"`
	Query     string `json:"query"`
	QueryType string `json:"queryType"`
	Instant   *bool  `json:"instant"`
	Range     *bool  `json:"range"`
}

var (
	promMetricSelectorRe = regexp.MustCompile(`\b((?:imsub|go|process)_[a-zA-Z0-9_]+)(\{[^}]*\})?`)
	appLabelMatcherRe    = regexp.MustCompile(`\bapp\s*=~?`)
	partialFailureRe     = regexp.MustCompile(`result=~"[^"]*failed[^"]*\|`)
)

func TestGrafanaDashboardsLint(t *testing.T) {
	t.Parallel()

	registered := collectRegisteredImsubMetricNames(t)

	dashboards := []string{
		filepath.Join("..", "..", "..", "grafana", "imsub-canonical-dashboard.json"),
		filepath.Join("..", "..", "..", "grafana", "imsub-creator-dashboard.json"),
	}

	for _, relPath := range dashboards {
		t.Run(filepath.Base(relPath), func(t *testing.T) {
			t.Parallel()

			raw, err := os.ReadFile(relPath) // #nosec G304 -- fixed repo-relative test fixture path
			if err != nil {
				t.Fatalf("read dashboard %s: %v", relPath, err)
			}
			var dash grafanaDashboard
			if err := json.Unmarshal(raw, &dash); err != nil {
				t.Fatalf("unmarshal dashboard %s: %v", relPath, err)
			}

			hasAppVar := false
			for _, v := range dash.Templating.List {
				if v.Name == "app" {
					hasAppVar = true
				}
			}
			if !hasAppVar {
				t.Errorf("%s missing required $app template variable", relPath)
			}

			var allPanels []grafanaPanel
			var walk func([]grafanaPanel)
			walk = func(panels []grafanaPanel) {
				for _, p := range panels {
					allPanels = append(allPanels, p)
					if len(p.Panels) > 0 {
						walk(p.Panels)
					}
				}
			}
			walk(dash.Panels)

			seenIDs := make(map[int]string, len(allPanels))
			for i, p := range allPanels {
				if prev, dup := seenIDs[p.ID]; dup {
					t.Errorf("duplicate panel id %d (%q and %q)", p.ID, prev, p.Title)
				}
				seenIDs[p.ID] = p.Title

				gp := p.GridPos
				if gp.X < 0 || gp.W <= 0 || gp.H <= 0 || gp.X+gp.W > 24 {
					t.Errorf("panel %d (%q) has invalid gridPos %+v", p.ID, p.Title, gp)
				}
				for j := i + 1; j < len(allPanels); j++ {
					other := allPanels[j]
					if gridPosOverlaps(gp, other.GridPos) {
						t.Errorf("panel %d (%q, %+v) overlaps panel %d (%q, %+v)", p.ID, p.Title, gp, other.ID, other.Title, other.GridPos)
					}
				}

				for _, target := range p.Targets {
					expr := target.Expr
					if expr == "" {
						continue
					}

					isLogsQuery := strings.Contains(expr, "fly.app.name:") || strings.Contains(expr, "unpack_json")
					if isLogsQuery {
						if p.Type == "stat" && target.QueryType == "statsRange" && !slices.Contains(p.Options.ReduceOptions.Calcs, "sum") {
							t.Errorf("panel %d (%q) stat panel uses statsRange without sum reduce (calcs=%v); use queryType=stats or sum reduce", p.ID, p.Title, p.Options.ReduceOptions.Calcs)
						}
						continue
					}

					// Every imsub_*, go_*, process_* selector must scope on app and exist if imsub_*.
					for _, match := range promMetricSelectorRe.FindAllStringSubmatch(expr, -1) {
						metricName, labelBlock := match[1], match[2]
						if !appLabelMatcherRe.MatchString(labelBlock) {
							t.Errorf("panel %d (%q) ref %s metric %q missing app label matcher in expr: %s", p.ID, p.Title, target.RefID, metricName, expr)
						}
						if strings.HasPrefix(metricName, "imsub_") && !isRegisteredImsubMetric(metricName, registered) {
							t.Errorf("panel %d (%q) ref %s references unknown imsub metric %q", p.ID, p.Title, target.RefID, metricName)
						}
					}

					// Range timeseries must not evaluate [$__range] per step.
					isRangeChart := p.Type == "timeseries" || p.Type == "heatmap" || p.Type == "state-timeline"
					isRangeMode := target.Range == nil || *target.Range
					if isRangeChart && isRangeMode && (strings.Contains(expr, "[$__range]") || strings.Contains(expr, "[${__range_s}s]")) {
						t.Errorf("panel %d (%q) ref %s uses $__range in range-mode %s; use $__rate_interval: %s", p.ID, p.Title, target.RefID, p.Type, expr)
					}

					// Stat panels using [$__range] should be instant queries, not range evaluations.
					if p.Type == "stat" && (strings.Contains(expr, "[$__range]") || strings.Contains(expr, "[${__range_s}s]")) {
						if target.Instant == nil || !*target.Instant || (target.Range != nil && *target.Range) {
							t.Errorf("panel %d (%q) ref %s uses $__range in stat panel without instant=true,range=false", p.ID, p.Title, target.RefID)
						}
					}

					// Reject partial anchored failure regexes like result=~"failed|timeout|partial_failure".
					if partialFailureRe.MatchString(expr) {
						t.Errorf("panel %d (%q) ref %s uses anchored partial failure regex; use result!=\"ok\": %s", p.ID, p.Title, target.RefID, expr)
					}

					// Failed startups cannot be scraped from imsub_startup_count_total.
					if strings.Contains(expr, "imsub_startup_count_total") && strings.Contains(expr, `result!="ok"`) {
						t.Errorf("panel %d (%q) ref %s queries unscrapeable imsub_startup_count_total{result!=\"ok\"}; use VictoriaLogs", p.ID, p.Title, target.RefID)
					}
				}
			}
		})
	}
}

func gridPosOverlaps(a, b grafanaGridPos) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

func collectRegisteredImsubMetricNames(t *testing.T) map[string]struct{} {
	t.Helper()

	m := observability.New()
	ch := make(chan *prometheus.Desc, 256)
	go func() {
		m.Registry().Describe(ch)
		close(ch)
	}()

	fqNameRe := regexp.MustCompile(`fqName:\s*"([^"]+)"`)
	names := make(map[string]struct{})
	for desc := range ch {
		if match := fqNameRe.FindStringSubmatch(desc.String()); len(match) == 2 {
			names[match[1]] = struct{}{}
		}
	}
	if len(names) == 0 {
		t.Fatal("failed to collect registered metric names from observability.New()")
	}
	return names
}

func isRegisteredImsubMetric(metricName string, registered map[string]struct{}) bool {
	if _, ok := registered[metricName]; ok {
		return true
	}
	for _, suffix := range []string{"_bucket", "_sum", "_count"} {
		if base, trimmed := strings.CutSuffix(metricName, suffix); trimmed {
			if _, ok := registered[base]; ok {
				return true
			}
		}
	}
	return false
}

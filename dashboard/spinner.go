package dashboard

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
)

//go:embed spinners.json
var spinnersJSON []byte

type spinnerStyle struct {
	Verb     string   `json:"verb"`
	Interval int      `json:"interval"`
	Frames   []string `json:"frames"`
}

var spinnerStyles = mustParseSpinners(spinnersJSON)

func mustParseSpinners(b []byte) map[string]spinnerStyle {
	var styles map[string]spinnerStyle
	if err := json.Unmarshal(b, &styles); err != nil {
		panic(err)
	}
	return styles
}

func (s spinnerStyle) frameAt(tick int) string {
	ticksPerFrame := max(s.Interval/int(spinInterval/time.Millisecond), 1)
	return s.Frames[tick/ticksPerFrame%len(s.Frames)]
}

func (s spinnerStyle) loadingLine(tick int) string {
	return "  " + accentStyle().Render(s.frameAt(tick)) + " " + DimmedStyle().Render(s.Verb+"…")
}

func checkSpinner(name string) error {
	if _, ok := spinnerStyles[name]; !ok && name != "" {
		names := slices.Sorted(maps.Keys(spinnerStyles))
		return fmt.Errorf("unknown spinner %q, want one of: %s", name, strings.Join(names, ", "))
	}
	return nil
}

func isWide(frame string) bool { return lipgloss.Width(frame) > 1 }
